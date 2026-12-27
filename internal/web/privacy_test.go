package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// privacyAccounts: Ann (JP) with Friend (3, accepted), Bob (JP) and Tom (TH).
func privacyAccounts(t *testing.T) {
	t.Helper()
	installSocialTestAccounts(t, map[string]*store.Account{
		"p-ann":    {AccessToken: "p-ann", SessionKey: "sk-p-ann", Aid: "7101", Name: "Privann", Country: "JP"},
		"p-friend": {AccessToken: "p-friend", SessionKey: "sk-p-friend", Aid: "7102", Name: "Privfriend", Country: "TH"},
		"p-bob":    {AccessToken: "p-bob", SessionKey: "sk-p-bob", Aid: "7103", Name: "Privbob", Country: "JP"},
		"p-tom":    {AccessToken: "p-tom", SessionKey: "sk-p-tom", Aid: "7104", Name: "Privtom", Country: "TH"},
	})
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	store.SocialMu.Lock()
	store.Friendships = append(store.Friendships, store.Friendship{A: "7101", B: "7102", State: "accepted"})
	store.SocialMu.Unlock()
}

// setPrivacy saves switches as token's player does, through the client's route.
func setPrivacy(t *testing.T, token string, switches map[string]bool) {
	t.Helper()
	body, _ := json.Marshal(switches)
	if rec := decorReq(t, token, http.MethodPut, "/v4/setting/privacy", string(body)); rec.Code != http.StatusOK || rec.Body.String() != `{"result":1}` {
		t.Fatalf("save privacy = %d %s", rec.Code, rec.Body)
	}
}

func searchAids(t *testing.T, token, query, kind string) []string {
	t.Helper()
	rec := socialTestRequestAs(t, token, http.MethodPost, "/v4/square/friends/search", fmt.Sprintf(`{"caricNickName":%q,"searchType":%q,"country":""}`, query, kind))
	var out struct {
		Result struct {
			Items []struct{ AvatarID string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body)
	}
	aids := []string{}
	for _, it := range out.Result.Items {
		aids = append(aids, it.AvatarID)
	}
	return aids
}

// TestPrivacySettingsSave: setting/all names all fifteen switches, on except "nearby", and gives back what was saved.
func TestPrivacySettingsSave(t *testing.T) {
	privacyAccounts(t)
	get := func(token string) map[string]any {
		t.Helper()
		var out struct {
			Result struct{ PrivacyConfig map[string]any }
		}
		if err := json.Unmarshal(decorReq(t, token, http.MethodGet, "/v4/setting/all", "").Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Result.PrivacyConfig
	}
	p := get("p-ann")
	if len(p) != 15 {
		t.Fatalf("%d switches: %v", len(p), p)
	}
	for name, on := range p {
		if on != (name != "nearbyFriendsYn") {
			t.Errorf("default %s = %v", name, on)
		}
	}
	setPrivacy(t, "p-ann", map[string]bool{"searchYn": false, "nearbyFriendsYn": true, "evil": true})
	p = get("p-ann")
	if _, evil := p["evil"]; evil || p["searchYn"] != false || p["nearbyFriendsYn"] != true || p["friendApplyYn"] != true {
		t.Fatalf("after the save: %v", p)
	}
	if get("p-bob")["searchYn"] != true {
		t.Fatal("one player's save changed another's")
	}
}

// TestPrivacySearch: Allow Search hides a player from strangers, by name and by code, and from Suggested, but not from
// friends; the Global switches do so between countries only.
func TestPrivacySearch(t *testing.T) {
	privacyAccounts(t)
	has := func(token, aid string) bool {
		t.Helper()
		return slices.Contains(searchAids(t, token, "priv", "NICK"), aid)
	}
	suggested := func(aid string) bool {
		return slices.ContainsFunc(store.SuggestPool(), func(c store.SuggestCandidate) bool { return c.Aid == aid })
	}
	if !has("p-bob", "7101") || !has("p-tom", "7101") || !suggested("7101") {
		t.Fatal("Ann is not found with the defaults")
	}
	setPrivacy(t, "p-ann", map[string]bool{"searchYn": false})
	if has("p-bob", "7101") || len(searchAids(t, "p-bob", store.AvatarCodeForID("7101"), "CODE")) != 0 || suggested("7101") {
		t.Error("Ann is still found with Allow Search off")
	}
	if !has("p-friend", "7101") || !has("p-ann", "7101") {
		t.Error("a friend, or Ann herself, no longer finds her")
	}
	setPrivacy(t, "p-ann", map[string]bool{"searchYn": true, "myGlobalSearchYn": false})
	if has("p-tom", "7101") || !has("p-bob", "7101") || !has("p-friend", "7101") {
		t.Error("Display on Global Search off must hide Ann from strangers abroad only")
	}
	setPrivacy(t, "p-bob", map[string]bool{"globalSearchYn": false})
	if has("p-bob", "7104") || !has("p-bob", "7101") {
		t.Error("Search Others Globally off must leave Bob the players of his country only")
	}
}

// TestPrivacyFriendRequests: a refused request answers 19500 (string 4042), the profile says so first, and accepting by
// asking back still works.
func TestPrivacyFriendRequests(t *testing.T) {
	privacyAccounts(t)
	apply := func(token, aid string) (int, string) {
		rec := socialTestRequestAs(t, token, http.MethodPost, "/v4/friend/apply/", fmt.Sprintf(`{"applyAvatarId":%q,"applyMsg":""}`, aid))
		return rec.Code, rec.Body.String()
	}
	setPrivacy(t, "p-ann", map[string]bool{"friendApplyYn": false})
	if code, body := apply("p-bob", "7101"); code != http.StatusBadRequest || body != `{"errorCode":"19500"}` {
		t.Fatalf("request to Ann = %d %s", code, body)
	}
	if rec := socialTestRequestAs(t, "p-bob", http.MethodGet, "/v4/profile/7101", ""); !strings.Contains(rec.Body.String(), `"friendApplyYn":false`) {
		t.Errorf("profile = %s", rec.Body)
	}
	if code, body := apply("p-ann", "7103"); code != http.StatusOK {
		t.Fatalf("Ann's own request = %d %s", code, body)
	}
	if code, body := apply("p-bob", "7101"); code != http.StatusOK {
		t.Fatalf("Bob asking back = %d %s", code, body)
	}
	store.SocialMu.Lock()
	defer store.SocialMu.Unlock()
	if store.FriendshipIndex("7101", "7103", "accepted") < 0 {
		t.Error("asking back did not accept Ann's request")
	}
}

// TestPrivacyVisits: Allow everyone to visit off closes the room to strangers (string 4047) and takes the player out of
// random visits; the Global switches keep random visits inside the country.
func TestPrivacyVisits(t *testing.T) {
	privacyAccounts(t)
	enter := func(token string) int {
		rec := socialTestRequestAs(t, token, http.MethodGet, "/v4/room/enter/7101/LEVEL_1", "")
		if rec.Code != http.StatusOK && !strings.Contains(rec.Body.String(), `"errorCode":"403"`) {
			t.Fatalf("refusal = %d %s", rec.Code, rec.Body)
		}
		return rec.Code
	}
	setPrivacy(t, "p-ann", map[string]bool{"friendNotOnlyVisit": false})
	if enter("p-bob") != http.StatusBadRequest || enter("p-friend") != http.StatusOK || enter("p-ann") != http.StatusOK {
		t.Error("the room must open for friends and Ann only")
	}
	if rec := socialTestRequestAs(t, "p-bob", http.MethodGet, "/v4/profile/7101", ""); !strings.Contains(rec.Body.String(), `"friendOnlyVisit":true`) {
		t.Errorf("profile = %s", rec.Body)
	}
	hosts := func(token string) map[string]bool {
		t.Helper()
		got := map[string]bool{}
		for range 80 {
			var out struct{ Result struct{ HostAvatarID string } }
			if err := json.Unmarshal(socialTestRequestAs(t, token, http.MethodGet, "/v4/room/random/hostaid", "").Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			got[out.Result.HostAvatarID] = true
		}
		return got
	}
	if h := hosts("p-bob"); h["7101"] || !h["7102"] || !h["7104"] {
		t.Errorf("random hosts for Bob = %v, want 7102 and 7104", h)
	}
	setPrivacy(t, "p-tom", map[string]bool{"myGlobalVisitYn": false})
	if h := hosts("p-bob"); h["7104"] || !h["7102"] {
		t.Errorf("random hosts for Bob = %v, want 7102 only", h)
	}
	if h := hosts("p-friend"); !h["7104"] {
		t.Errorf("Tom is not visited from his own country: %v", h)
	}
	setPrivacy(t, "p-bob", map[string]bool{"globalVisitYn": false}) // only Ann is in his country, and hers is closed
	if rec := socialTestRequestAs(t, "p-bob", http.MethodGet, "/v4/room/random", ""); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"errorCode":"140001"`) {
		t.Errorf("random room with nobody left = %d %s", rec.Code, rec.Body)
	}
}

// TestPrivacyDiary: sharing can be switched off, and a public post shows a banner to friends who are online and want it.
func TestPrivacyDiary(t *testing.T) {
	privacyAccounts(t)
	startTestSessionConn(t, "sk-p-friend", 7102)
	startTestSessionConn(t, "sk-p-bob", 7103)
	banners := testutil.CaptureBanners(t)
	post := func(state string) (no string, shown []string) {
		t.Helper()
		*banners = nil
		no = diaryPost(t, "p-ann", "7101", state)
		return no, *banners
	}
	no, shown := post("public")
	if !slices.Equal(shown, []string{"7102 DIARY_WRITE_SAVE " + no}) {
		t.Fatalf("banners %q, want one for the friend", shown)
	}
	if _, shown := post("private"); len(shown) != 0 {
		t.Errorf("a private post showed %q", shown)
	}
	for _, c := range []struct{ token, name string }{{"p-friend", store.PrivacyFriendPosts}, {"p-ann", store.PrivacyMyPosts}} {
		setPrivacy(t, c.token, map[string]bool{c.name: false})
		if _, shown := post("public"); len(shown) != 0 {
			t.Errorf("%s off, yet %q", c.name, shown)
		}
		setPrivacy(t, c.token, map[string]bool{c.name: true})
	}

	check := func() string {
		return diaryCall(t, "p-bob", dsPost, "/v4/diary/scrap/check", fmt.Sprintf(`{"scrapDiaryAvatarId":"7101","scrapDiaryNo":%q}`, no)).Body.String()
	}
	if got := check(); got != `{"result":true}` {
		t.Fatalf("share check = %s", got)
	}
	setPrivacy(t, "p-ann", map[string]bool{store.PrivacyShare: false})
	if got := check(); got != `{"result":false}` {
		t.Errorf("sharing is off, yet the check says %s", got)
	}
}

// TestCircleCodes: a circle's code has the form of the client's sample and is found however it is typed, and by its old number.
func TestCircleCodes(t *testing.T) {
	const id = economy.CherryCircleFirst + 12
	code := economy.CircleCodeOf(id)
	if len(code) != 12 || code[2] != '-' || code[7] != '-' || code == economy.CircleCodeOf(id+1) {
		t.Fatalf("code %q", code)
	}
	for _, typed := range []string{code, strings.ToLower(code), strings.ReplaceAll(code, "-", ""), " " + code + " ", "000012"} {
		if !economy.CircleHasCode(id, typed) {
			t.Errorf("%q does not find circle 12", typed)
		}
	}
	for _, typed := range []string{"", "12", "000013", economy.CircleCodeOf(id + 1)} {
		if economy.CircleHasCode(id, typed) {
			t.Errorf("%q finds circle 12", typed)
		}
	}
}
