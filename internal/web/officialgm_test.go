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
	"cherry/internal/lpn"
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

// TestGMAvatarListLabGuestIsEmpty: lab-guest accounts have no identities, so the GM list is an empty array.
func TestGMAvatarListLabGuestIsEmpty(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/avatar/gmAvatarList")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":[]}` {
		t.Fatalf("gmAvatarList = %d %s, want the empty array", rec.Code, rec.Body.String())
	}
	if rec := serve(t, http.MethodPost, "/v4/avatar/gmAvatarList"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST gmAvatarList = %d, want 404", rec.Code)
	}
}

// TestGMAvatarListStaffRoles: the GM list is the owner, the moderators, and the staff allowlist: not helpers, not banned or
// aid-0 accounts, in that order, as decimal strings.
func TestGMAvatarListStaffRoles(t *testing.T) {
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
	if want := `{"result":["5001","5002","5004"]}`; rec.Body.String() != want {
		t.Fatalf("gmAvatarList = %s, want %s", rec.Body.String(), want)
	}
}

// TestGMOwnerIdentityIsDiscord: the owner is configured as a Discord id and the account carries discord:<id>, the form the
// staff panel and the sign-in use; the GM list matches them.
func TestGMOwnerIdentityIsDiscord(t *testing.T) {
	testutil.UseDatabase(t)
	config.Activate(config.Config{AuthMode: config.AuthDiscord, StaffOwner: "123456789012345678"})
	t.Cleanup(func() { config.Activate(config.Config{}) })
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-owner": {AccessToken: "tok-owner", Aid: "5101", Name: "Owner", Identity: "discord:123456789012345678"},
	})
	if got := strings.Join(lpn.GMAids(), ","); got != "5101" {
		t.Fatalf("GM list = %s, want the owner's account 5101", got)
	}
}
