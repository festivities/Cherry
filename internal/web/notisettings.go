package web

import (
	"encoding/json"
	"maps"
	"net/http"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// handleSettingAll is GET /v4/setting/all (ResSettingAll_PL 0x1b2f8a0), read once at every start. notiConfig carries every
// switch: one that is missing counts as off (store.notiDefaults), and onlineNotiYn off drops every session push.
func handleSettingAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	var saved *store.NotiConfig
	store.AccountsMu.Lock()
	if acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH")); acc != nil {
		saved = acc.Noti
	}
	store.AccountsMu.Unlock()
	on, start, end := saved.NotiSettings()
	noti := map[string]any{"doNotDisturbStart": start, "doNotDisturbEnd": end}
	for name, v := range on {
		noti[name] = v
	}
	httpx.WriteObj(w, map[string]any{"result": map[string]any{
		"notiFlag": false, "changeCountry": false, "countryName": "", "soundConfig": false,
		"notiConfig": noti, "privacyConfig": map[string]any{}, "roomSize": map[string]any{"max": 0, "cur": 0},
	}})
}

// handleSettingNotification is PUT /v4/setting/notification (ReqSettingSaveNotification 0x1bdb568), sent on leaving
// Settings > Notifications after a change. The body holds every switch as a bool, the Do Not Disturb times and avatarId
// (ignored: the token names the account). The reply is asInt.
func handleSettingNotification(w http.ResponseWriter, r *http.Request) {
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
	next := store.NotiConfig{On: map[string]bool{}}
	if acc.Noti != nil {
		next.Start, next.End = acc.Noti.Start, acc.Noti.End
		maps.Copy(next.On, acc.Noti.On)
	}
	for name, v := range body {
		var on bool
		if store.IsNotiSwitch(name) && json.Unmarshal(v, &on) == nil {
			next.On[name] = on
		}
	}
	for name, to := range map[string]*string{"doNotDisturbStart": &next.Start, "doNotDisturbEnd": &next.End} {
		var hhmm string
		if json.Unmarshal(body[name], &hhmm) == nil && len(hhmm) == 4 && httpx.IsAllDigits(hhmm) {
			*to = hhmm
		}
	}
	prev := acc.Noti
	acc.Noti = &next
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.Noti = prev
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":1}`)
}
