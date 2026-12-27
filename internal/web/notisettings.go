package web

import (
	"encoding/json"
	"maps"
	"net/http"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// handleSettingAll is GET /v4/setting/all (ResSettingAll_PL 0x1b2f8a0), read once at every start. notiConfig and
// privacyConfig carry every switch: one that is missing counts as off (store.notiDefaults, store.privacyDefaults), and
// onlineNotiYn off drops every session push.
func handleSettingAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	var saved *store.NotiConfig
	var privacy map[string]bool
	store.AccountsMu.Lock()
	if acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH")); acc != nil {
		saved, privacy = acc.Noti, acc.Privacy
	}
	store.AccountsMu.Unlock()
	on, start, end := saved.NotiSettings()
	noti := map[string]any{"doNotDisturbStart": start, "doNotDisturbEnd": end}
	for name, v := range on {
		noti[name] = v
	}
	httpx.WriteObj(w, map[string]any{"result": map[string]any{
		"notiFlag": false, "changeCountry": false, "countryName": "", "soundConfig": false,
		"notiConfig": noti, "privacyConfig": store.PrivacySettings(privacy), "roomSize": map[string]any{"max": 0, "cur": 0},
	}})
}

// settingSave runs one PUT of the Settings screens: it reads the body's fields, applies them to the requester's account and
// saves it. The reply is asInt.
func settingSave(w http.ResponseWriter, r *http.Request, apply func(acc *store.Account, body map[string]json.RawMessage)) {
	if r.Method != http.MethodPut {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var body map[string]json.RawMessage
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &body)
	}
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	prev := *acc
	apply(acc, body)
	if err := store.SaveLocked(nil, acc); err != nil {
		*acc = prev
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":1}`)
}

// withSwitches is a copy of saved with the body's bools for the switches known names.
func withSwitches(saved map[string]bool, body map[string]json.RawMessage, known func(string) bool) map[string]bool {
	out := map[string]bool{}
	maps.Copy(out, saved)
	for name, v := range body {
		var on bool
		if known(name) && json.Unmarshal(v, &on) == nil {
			out[name] = on
		}
	}
	return out
}

// handleSettingPrivacy is PUT /v4/setting/privacy (ReqSettingSetPrivacyWithData 0x1bdc19c): all fifteen switches as bools,
// sent on leaving Settings > Privacy or one of its pages after a change.
func handleSettingPrivacy(w http.ResponseWriter, r *http.Request) {
	settingSave(w, r, func(acc *store.Account, body map[string]json.RawMessage) {
		acc.Privacy = withSwitches(acc.Privacy, body, store.IsPrivacySwitch)
	})
}

// handleSettingNotification is PUT /v4/setting/notification (ReqSettingSaveNotification 0x1bdb568), sent on leaving
// Settings > Notifications after a change. The body holds every switch as a bool, the Do Not Disturb times and avatarId
// (ignored: the token names the account).
func handleSettingNotification(w http.ResponseWriter, r *http.Request) {
	settingSave(w, r, func(acc *store.Account, body map[string]json.RawMessage) {
		var next store.NotiConfig
		if acc.Noti != nil {
			next = *acc.Noti
		}
		next.On = withSwitches(next.On, body, store.IsNotiSwitch)
		for name, to := range map[string]*string{"doNotDisturbStart": &next.Start, "doNotDisturbEnd": &next.End} {
			var hhmm string
			if json.Unmarshal(body[name], &hhmm) == nil && len(hhmm) == 4 && httpx.IsAllDigits(hhmm) {
				*to = hhmm
			}
		}
		acc.Noti = &next
	})
}
