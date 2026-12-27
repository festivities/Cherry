package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestNotificationSettings: setting/all names every switch the client reads (a missing one counts as off), with the pet
// notices on and the "account will be deleted" ones off; what the player saves comes back, junk does not.
func TestNotificationSettings(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{"ntok": {AccessToken: "ntok", Aid: "9661", Name: "Nora"}})
	get := func(token string) map[string]any {
		t.Helper()
		rec := decorReq(t, token, http.MethodGet, "/v4/setting/all", "")
		var out struct {
			Result struct{ NotiConfig map[string]any }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("setting/all = %d %s", rec.Code, rec.Body)
		}
		return out.Result.NotiConfig
	}
	for _, token := range []string{"", "ntok"} {
		n := get(token)
		if len(n) != 26 || n["onlineNotiYn"] != true || n["ingameNotiYn"] != true || n["pushNotiYn"] != true || n["petNotiYn"] != true ||
			n["gameNotiYn"] != false || n["doNotDisturbYn"] != false || n["doNotDisturbStart"] != "0000" {
			t.Fatalf("defaults (token %q): %d keys %v", token, len(n), n)
		}
	}

	body := `{"avatarId":"9661","petNotiYn":false,"onlineNewsNotiYn":false,"gameNotiYn":"yes","evil":true,"doNotDisturbYn":true,"doNotDisturbStart":"2200","doNotDisturbEnd":"7am"}`
	if rec := decorReq(t, "ntok", http.MethodPut, "/v4/setting/notification", body); rec.Code != http.StatusOK || rec.Body.String() != `{"result":1}` {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	n := get("ntok")
	if _, evil := n["evil"]; evil || n["petNotiYn"] != false || n["onlineNewsNotiYn"] != false || n["gameNotiYn"] != false ||
		n["doNotDisturbYn"] != true || n["doNotDisturbStart"] != "2200" || n["doNotDisturbEnd"] != "0000" || n["onlineNotiYn"] != true {
		t.Fatalf("after the save: %v", n)
	}
	if store.NotiOn("9661", store.NotiNews) || !store.NotiOn("9661", store.NotiCircle) || !store.NotiOn("404404", store.NotiNews) {
		t.Fatal("NotiOn does not follow the save")
	}
	if get("")["petNotiYn"] != true {
		t.Fatal("one player's save changed the defaults")
	}
	if rec := decorReq(t, "nobody", http.MethodPut, "/v4/setting/notification", body); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token = %d", rec.Code)
	}
}
