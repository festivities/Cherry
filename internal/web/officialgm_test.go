package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestBrandListRows: the listed official accounts that are live are served in document order, with their order as
// displayWeight, hasDiary from their Diary posts and dates in Unix milliseconds. Missing and banned accounts are skipped.
func TestBrandListRows(t *testing.T) {
	testutil.UseDatabase(t)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-4001": {AccessToken: "tok-4001", Aid: "4001", Name: "Official One"},
		"tok-4002": {AccessToken: "tok-4002", Aid: "4002", Name: "Official Two"},
		"tok-4004": {AccessToken: "tok-4004", Aid: "4004", Name: "Banned", Ban: &store.Ban{Reason: "test", By: "dev-owner", At: "2026-11-01T00:00:00Z"}},
	})
	store.SocialMu.Lock()
	oldPosts := store.DiaryPosts
	store.DiaryPosts = []store.DiaryPost{{DiaryNo: "1", AvatarID: "4001", Title: "hello"}}
	store.SocialMu.Unlock()
	t.Cleanup(func() {
		store.SocialMu.Lock()
		store.DiaryPosts = oldPosts
		store.SocialMu.Unlock()
	})
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[` +
		`{"aid":"4001","order":2,"homepage":"https://example.com/one"},` +
		`{"aid":"4002","order":1,"homepage":""},` +
		`{"aid":"4003","order":3,"homepage":""},` +
		`{"aid":"4004","order":4,"homepage":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)

	before := time.Now().UnixMilli()
	rec := serve(t, http.MethodGet, "/v4/brand/list")
	if rec.Code != http.StatusOK {
		t.Fatalf("brand list = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Result []brandRow `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("brand list is not an array: %v: %s", err, rec.Body.String())
	}
	if len(body.Result) != 2 {
		t.Fatalf("rows = %+v, want 4001 and 4002 (4003 is missing, 4004 banned)", body.Result)
	}
	one, two := body.Result[0], body.Result[1]
	if one.AvatarID != "4001" || one.BrandID != "4001" || one.AvatarName != "Official One" || one.DisplayWeight != 2 || !one.HasDiary ||
		one.HomepageURL != "https://example.com/one" || !one.Display || one.UseBrthYn || one.BirthDayTime != "" || one.ServiceUserHash != "" {
		t.Fatalf("row 4001 = %+v", one)
	}
	if two.AvatarID != "4002" || two.DisplayWeight != 1 || two.HasDiary || two.HomepageURL != "" {
		t.Fatalf("row 4002 = %+v", two)
	}
	stamp, err := strconv.ParseInt(one.CreateDate, 10, 64)
	if err != nil || stamp < before || one.ModifyDate != one.CreateDate {
		t.Fatalf("createDate = %q (%v), modifyDate = %q: want Unix milliseconds now, the same for modifyDate", one.CreateDate, err, one.ModifyDate)
	}
	if !strings.Contains(rec.Body.String(), `"hasDiary":true`) || !strings.Contains(rec.Body.String(), `"useBrthYn":false`) {
		t.Fatalf("brand list lacks the boolean keys: %s", rec.Body.String())
	}
}

// TestBrandListEmptyIsArray: with no official account the reply is the empty array.
func TestBrandListEmptyIsArray(t *testing.T) {
	if rec := serve(t, http.MethodGet, "/v4/brand/list"); rec.Body.String() != `{"result":[]}` {
		t.Fatalf("brand list = %s, want the empty array", rec.Body.String())
	}
}

// TestGMAvatarListLabGuestIsEmpty: the GM list is always the empty array, and only GET is served.
func TestGMAvatarListLabGuestIsEmpty(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/avatar/gmAvatarList")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":[]}` {
		t.Fatalf("gmAvatarList = %d %s, want the empty array", rec.Code, rec.Body.String())
	}
	if rec := serve(t, http.MethodPost, "/v4/avatar/gmAvatarList"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST gmAvatarList = %d, want 404", rec.Code)
	}
}

// TestGMAvatarListStaffIsNotListed: in identity mode the owner, the moderators and the allowlisted staff have live accounts,
// yet the GM list stays the empty array (owner decision 2026-12-01: staff are not tagged).
func TestGMAvatarListStaffIsNotListed(t *testing.T) {
	testutil.UseDatabase(t)
	allow := filepath.Join(t.TempDir(), "staff-allow.txt")
	if err := os.WriteFile(allow, []byte("# the allowlist\ndev-allow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.Activate(config.Config{AuthMode: config.AuthDevFake, StaffOwner: "dev-owner", StaffAllowlistFile: allow})
	t.Cleanup(func() { config.Activate(config.Config{}) })
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-owner":  {AccessToken: "tok-owner", Aid: "5001", Name: "Owner", Identity: "dev-owner"},
		"tok-mod":    {AccessToken: "tok-mod", Aid: "5002", Name: "Mod", Identity: "dev-mod"},
		"tok-help":   {AccessToken: "tok-help", Aid: "5003", Name: "Helper", Identity: "dev-help"},
		"tok-allow":  {AccessToken: "tok-allow", Aid: "5004", Name: "Allowed", Identity: "dev-allow"},
		"tok-banned": {AccessToken: "tok-banned", Aid: "5005", Name: "Banned", Identity: "dev-banned", Ban: &store.Ban{Reason: "test", By: "dev-owner", At: "2026-11-01T00:00:00Z"}},
		"tok-player": {AccessToken: "tok-player", Aid: "5006", Name: "Player", Identity: "dev-player"},
	})
	now := time.Now()
	for _, m := range []struct{ identity, role string }{{"dev-mod", store.StaffRoleModerator}, {"dev-help", store.StaffRoleHelper}, {"dev-banned", store.StaffRoleModerator}} {
		if err := store.AddStaffMember(m.identity, m.role, "", "dev-owner", now, true); err != nil {
			t.Fatal(err)
		}
	}
	rec := serve(t, http.MethodGet, "/v4/avatar/gmAvatarList")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":[]}` {
		t.Fatalf("gmAvatarList = %d %s, want the empty array", rec.Code, rec.Body.String())
	}
}

// TestGMOwnerIdentityIsDiscordNotListed: the owner configured as a Discord id, with a live account, is not on the GM list.
func TestGMOwnerIdentityIsDiscordNotListed(t *testing.T) {
	testutil.UseDatabase(t)
	config.Activate(config.Config{AuthMode: config.AuthDiscord, StaffOwner: "123456789012345678"})
	t.Cleanup(func() { config.Activate(config.Config{}) })
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-owner": {AccessToken: "tok-owner", Aid: "5101", Name: "Owner", Identity: "discord:123456789012345678"},
	})
	if rec := serve(t, http.MethodGet, "/v4/avatar/gmAvatarList"); rec.Body.String() != `{"result":[]}` {
		t.Fatalf("gmAvatarList = %s, want the empty array", rec.Body.String())
	}
}

// TestOfficialProfileFlags verifies GET /v4/profile/<aid> sets result.bot and result.useBrthYn according to official.json:
// omitted booleans default to official_profile=true (showing the Homepage button), official_own_profile=true and
// show_birthday=true.
func TestOfficialProfileFlags(t *testing.T) {
	testutil.UseDatabase(t)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-def":    {AccessToken: "tok-def", Aid: "6001", Name: "Default Official"},
		"tok-ownoff": {AccessToken: "tok-ownoff", Aid: "6002", Name: "Normal Own"},
		"tok-off":    {AccessToken: "tok-off", Aid: "6003", Name: "Profile Off"},
		"tok-bday":   {AccessToken: "tok-bday", Aid: "6004", Name: "Hide Birthday"},
		"tok-viewer": {AccessToken: "tok-viewer", Aid: "6010", Name: "Viewer"},
	})
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[` +
		`{"aid":"6001","order":1,"homepage":"https://example.com/1"},` +
		`{"aid":"6002","order":2,"homepage":"https://example.com/2","official_own_profile":false},` +
		`{"aid":"6003","order":3,"homepage":"https://example.com/3","official_profile":false},` +
		`{"aid":"6004","order":4,"homepage":"https://example.com/4","show_birthday":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)

	getProfile := func(token, aid string) map[string]any {
		t.Helper()
		rec := socialTestRequestAs(t, token, http.MethodGet, "/v4/profile/"+aid, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /v4/profile/%s = %d %s", aid, rec.Code, rec.Body.String())
		}
		var out struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode /v4/profile/%s: %v", aid, err)
		}
		return out.Result
	}

	// Default official (6001): bot=true for both other viewer and self, useBrthYn=true.
	if p := getProfile("tok-viewer", "6001"); p["bot"] != true || p["useBrthYn"] != true {
		t.Fatalf("other viewing default official 6001: bot=%v useBrthYn=%v, want true/true", p["bot"], p["useBrthYn"])
	}
	if p := getProfile("tok-def", "6001"); p["bot"] != true || p["useBrthYn"] != true {
		t.Fatalf("self viewing default official 6001: bot=%v useBrthYn=%v, want true/true", p["bot"], p["useBrthYn"])
	}
	// official_own_profile=false (6002): bot=true for other viewer, bot=false for self.
	if p := getProfile("tok-viewer", "6002"); p["bot"] != true {
		t.Fatalf("other viewing 6002: bot=%v, want true", p["bot"])
	}
	if p := getProfile("tok-ownoff", "6002"); p["bot"] != false {
		t.Fatalf("self viewing 6002: bot=%v, want false", p["bot"])
	}
	// official_profile=false (6003): bot=false for both other viewer and self.
	if p := getProfile("tok-viewer", "6003"); p["bot"] != false {
		t.Fatalf("other viewing 6003: bot=%v, want false", p["bot"])
	}
	if p := getProfile("tok-off", "6003"); p["bot"] != false {
		t.Fatalf("self viewing 6003: bot=%v, want false", p["bot"])
	}
	// show_birthday=false (6004): bot=true and useBrthYn=false.
	if p := getProfile("tok-viewer", "6004"); p["bot"] != true || p["useBrthYn"] != false {
		t.Fatalf("other viewing 6004: bot=%v useBrthYn=%v, want true/false", p["bot"], p["useBrthYn"])
	}
	// Ordinary account (6010): bot=false.
	if p := getProfile("tok-def", "6010"); p["bot"] != false {
		t.Fatalf("viewing ordinary 6010: bot=%v, want false", p["bot"])
	}
}

// TestOfficialFriendSyncBotFlag verifies /v4/sync/friends/ and /v4/buddy/list/type/0 mark official friends with bot=true
// and normal friends with bot=false, and flip back to bot=false when removed from official.json.
func TestOfficialFriendSyncBotFlag(t *testing.T) {
	testutil.UseDatabase(t)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-6101": {AccessToken: "tok-6101", Aid: "6101", Name: "Viewer"},
		"tok-6102": {AccessToken: "tok-6102", Aid: "6102", Name: "Official"},
		"tok-6103": {AccessToken: "tok-6103", Aid: "6103", Name: "Normal"},
	})
	store.SocialMu.Lock()
	oldFriends := store.Friendships
	store.Friendships = []store.Friendship{
		{A: "6101", B: "6102", State: "accepted"},
		{A: "6101", B: "6103", State: "accepted"},
	}
	store.SocialMu.Unlock()
	t.Cleanup(func() {
		store.SocialMu.Lock()
		store.Friendships = oldFriends
		store.SocialMu.Unlock()
	})
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[{"aid":"6102","order":1,"homepage":"https://example.com"}]}`)
	if err != nil {
		t.Fatal(err)
	}

	readBots := func(path string) map[string]bool {
		t.Helper()
		rec := socialTestRequestAs(t, "tok-6101", http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		var out struct {
			Result struct {
				Buddies []buddyRow `json:"buddyList"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		got := map[string]bool{}
		for _, b := range out.Result.Buddies {
			got[b.AvatarNo] = b.Bot
		}
		return got
	}

	for _, path := range []string{"/v4/sync/friends/0", "/v4/buddy/list/type/0"} {
		bots := readBots(path)
		if !bots["6102"] || bots["6103"] {
			t.Fatalf("%s: bot flags = 6102:%v 6103:%v, want true/false", path, bots["6102"], bots["6103"])
		}
	}
	restore()
	if bots := readBots("/v4/sync/friends/0"); bots["6102"] {
		t.Fatalf("after removing 6102 from official.json, bot flag = true, want false")
	}
}

// TestOfficialFriendApplyAutoAccept verifies POST /v4/friend/apply/ auto-accepts toward an official account whose auto_accept
// is omitted (default true, owner decision 2026-12-01) or true, stays pending with an explicit auto_accept=false, and that
// re-apply is idempotent, blocks and self-add still refuse.
func TestOfficialFriendApplyAutoAccept(t *testing.T) {
	testutil.UseDatabase(t)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-6201": {AccessToken: "tok-6201", Aid: "6201", Name: "Player"},
		"tok-6202": {AccessToken: "tok-6202", Aid: "6202", Name: "Manual Official"},
		"tok-6203": {AccessToken: "tok-6203", Aid: "6203", Name: "Auto Official"},
		"tok-6204": {AccessToken: "tok-6204", Aid: "6204", Name: "Blocked Official", Blocked: []string{"6201"}},
		"tok-6205": {AccessToken: "tok-6205", Aid: "6205", Name: "Default Official"},
	})
	store.SocialMu.Lock()
	oldFriends := store.Friendships
	store.Friendships = nil
	store.SocialMu.Unlock()
	t.Cleanup(func() {
		store.SocialMu.Lock()
		store.Friendships = oldFriends
		store.SocialMu.Unlock()
	})
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[` +
		`{"aid":"6202","order":1,"homepage":"","auto_accept":false},` +
		`{"aid":"6203","order":2,"homepage":"","auto_accept":true},` +
		`{"aid":"6204","order":3,"homepage":"","auto_accept":true},` +
		`{"aid":"6205","order":4,"homepage":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)

	// Explicit auto_accept=false: stays pending.
	if rec := socialTestRequestAs(t, "tok-6201", http.MethodPost, "/v4/friend/apply/", `{"applyAvatarId":"6202"}`); rec.Code != http.StatusOK || rec.Body.String() != `{"result":1}` {
		t.Fatalf("apply 6202 = %d %s", rec.Code, rec.Body.String())
	}
	store.SocialMu.Lock()
	iManual := store.FriendshipIndex("6201", "6202", "")
	stateManual := ""
	if iManual >= 0 {
		stateManual = store.Friendships[iManual].State
	}
	store.SocialMu.Unlock()
	if stateManual != "pending" {
		t.Fatalf("6202 friendship state = %q, want pending", stateManual)
	}

	// auto_accept=true: accepted immediately, and idempotent on repeat.
	for attempt := 1; attempt <= 2; attempt++ {
		if rec := socialTestRequestAs(t, "tok-6201", http.MethodPost, "/v4/friend/apply/", `{"applyAvatarId":"6203"}`); rec.Code != http.StatusOK || rec.Body.String() != `{"result":1}` {
			t.Fatalf("apply 6203 attempt %d = %d %s", attempt, rec.Code, rec.Body.String())
		}
	}
	store.SocialMu.Lock()
	iAuto := store.FriendshipIndex("6201", "6203", "")
	stateAuto := ""
	if iAuto >= 0 {
		stateAuto = store.Friendships[iAuto].State
	}
	store.SocialMu.Unlock()
	if stateAuto != "accepted" {
		t.Fatalf("6203 friendship state = %q, want accepted", stateAuto)
	}

	// auto_accept omitted (default true): accepted immediately.
	if rec := socialTestRequestAs(t, "tok-6201", http.MethodPost, "/v4/friend/apply/", `{"applyAvatarId":"6205"}`); rec.Code != http.StatusOK || rec.Body.String() != `{"result":1}` {
		t.Fatalf("apply 6205 = %d %s", rec.Code, rec.Body.String())
	}
	store.SocialMu.Lock()
	iDefault := store.FriendshipIndex("6201", "6205", "")
	stateDefault := ""
	if iDefault >= 0 {
		stateDefault = store.Friendships[iDefault].State
	}
	store.SocialMu.Unlock()
	if stateDefault != "accepted" {
		t.Fatalf("6205 (auto_accept omitted) friendship state = %q, want accepted", stateDefault)
	}

	// Blocked official still refuses with 19500.
	if rec := socialTestRequestAs(t, "tok-6201", http.MethodPost, "/v4/friend/apply/", `{"applyAvatarId":"6204"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"19500"`) {
		t.Fatalf("apply blocked 6204 = %d %s, want 400 19500", rec.Code, rec.Body.String())
	}

	// Self-add still refuses with 400.
	if rec := socialTestRequestAs(t, "tok-6203", http.MethodPost, "/v4/friend/apply/", `{"applyAvatarId":"6203"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("self apply 6203 = %d %s, want 400", rec.Code, rec.Body.String())
	}
}
