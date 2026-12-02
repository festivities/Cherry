package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// suggestNow is the fixed clock of the Suggested tests (a rotation window starts on the hour).
var suggestNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// suggestAcc is a test account: aid, country, created and connected (zero = never), blocked and ban are optional.
type suggestAcc struct {
	aid, country string
	created      time.Time // zero = unknown (AvatarCreated 0)
	connected    time.Time // zero = never connected
	blocked      []string
	banned       bool
}

// suggestFixture installs the accounts on a fresh database (the token of each is "tok-<aid>"), sets the friendships and
// the official list, resets the snapshot, and returns the viewer snapshot of viewerAid. Everything is undone at cleanup.
func suggestFixture(t *testing.T, accs []suggestAcc, friendships []store.Friendship, official string, viewerAid string) store.AccountSnapshot {
	t.Helper()
	testutil.UseDatabase(t)
	entries := map[string]*store.Account{}
	for _, a := range accs {
		acc := &store.Account{AccessToken: "tok-" + a.aid, Aid: a.aid, Name: "P" + a.aid, Country: a.country, Blocked: a.blocked}
		if !a.created.IsZero() {
			acc.AvatarCreated = a.created.UnixMilli()
		}
		if a.banned {
			acc.Ban = &store.Ban{Reason: "test", By: "dev-owner", At: "2026-11-01T00:00:00Z"}
		}
		entries["tok-"+a.aid] = acc
	}
	testutil.InstallAccounts(t, entries)
	for _, a := range accs {
		if !a.connected.IsZero() {
			store.SetLastConnectForTest(a.aid, a.connected)
		}
	}
	store.SocialMu.Lock()
	oldFriends := store.Friendships
	store.Friendships = friendships
	store.SocialMu.Unlock()
	t.Cleanup(func() {
		store.SocialMu.Lock()
		store.Friendships = oldFriends
		store.SocialMu.Unlock()
	})
	if official != "" {
		restore, err := economy.SetOfficialForTest(official)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(restore)
	}
	suggestCur.Store(nil)
	t.Cleanup(func() { suggestCur.Store(nil) })
	viewer, ok := store.AccountByAvatarID(viewerAid)
	if !ok {
		t.Fatalf("viewer %s is not an account", viewerAid)
	}
	return viewer
}

// suggestOpen is the accepted friendship a-b.
func suggestOpen(a, b string) store.Friendship {
	return store.Friendship{A: a, B: b, State: "accepted"}
}

// suggestRows is suggestedRows at suggestNow with its aids and intros in order.
func suggestRows(t *testing.T, viewer store.AccountSnapshot) []newbieRow {
	t.Helper()
	rows := suggestedRows(viewer, suggestNow)
	if rows == nil {
		t.Fatal("suggestedRows returned nil, want an array")
	}
	return rows
}

func rowAids(rows []newbieRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.AvatarNo)
	}
	return out
}

// TestSuggestedFriendsOfFriendsRanking: candidates with more accepted friends in common come first, with the count as the
// intro; the viewer's own friends are never suggested.
func TestSuggestedFriendsOfFriendsRanking(t *testing.T) {
	recent := suggestNow.Add(-time.Hour)
	accs := []suggestAcc{
		{aid: "2001", country: "JP", created: suggestNow.AddDate(-1, 0, 0)},
		{aid: "2002", connected: recent}, {aid: "2003", connected: recent}, {aid: "2004", connected: recent},
		{aid: "2010", connected: suggestNow.Add(-2 * time.Hour)},
		{aid: "2011", connected: recent},
		{aid: "2012", connected: suggestNow.Add(-30 * time.Minute)},
	}
	viewer := suggestFixture(t, accs, []store.Friendship{
		suggestOpen("2001", "2002"), suggestOpen("2001", "2003"), suggestOpen("2001", "2004"),
		suggestOpen("2002", "2010"), suggestOpen("2003", "2010"), suggestOpen("2004", "2010"),
		suggestOpen("2002", "2011"), suggestOpen("2003", "2011"),
		suggestOpen("2002", "2012"),
	}, "", "2001")
	rows := suggestRows(t, viewer)
	if got := strings.Join(rowAids(rows), ","); got != "2010,2011,2012" {
		t.Fatalf("rows = %s, want 2010,2011,2012 (3, 2 and 1 mutual friends)", got)
	}
	wantIntro := []string{"3 mutual friends", "2 mutual friends", "1 mutual friends"}
	for i, r := range rows {
		if r.Intro != wantIntro[i] || r.BirthDayTime != "" || r.Status != -1 || r.FriendStatus != -1 || r.LineBuddyYn != "N" {
			t.Fatalf("row %d = %+v, want intro %q, status -1, birthDayTime \"\"", i, r, wantIntro[i])
		}
	}
}

// TestSuggestedMutualCap: friends-of-friends rows stop at mutual_max; a friend of a friend beyond the cap can still come
// through the fill-up, without an intro.
func TestSuggestedMutualCap(t *testing.T) {
	recent := suggestNow.Add(-time.Hour)
	accs := []suggestAcc{
		{aid: "2101", country: "JP", created: suggestNow.AddDate(-1, 0, 0)},
		{aid: "2102", connected: recent}, {aid: "2103", connected: recent},
		{aid: "2110", connected: recent}, {aid: "2111", connected: recent}, {aid: "2112", connected: recent},
	}
	friendships := []store.Friendship{
		suggestOpen("2101", "2102"), suggestOpen("2101", "2103"),
		suggestOpen("2102", "2110"), suggestOpen("2103", "2110"),
		suggestOpen("2102", "2111"), suggestOpen("2103", "2111"),
		suggestOpen("2102", "2112"),
	}
	restore, err := economy.SetFriendsForTest(`{"origin":"cherry","note":"test","suggested":{"max_rows":30,"mutual_max":2,"active_hours":24,"new_account_days":7,"same_country_first":true,"rotate_minutes":60,"mutual_text":"%d mutual friends"}}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	viewer := suggestFixture(t, accs, friendships, "", "2101")
	rows := suggestRows(t, viewer)
	if len(rows) != 3 || rows[2].AvatarNo != "2112" || !(rows[0].AvatarNo == "2110" && rows[1].AvatarNo == "2111" || rows[0].AvatarNo == "2111" && rows[1].AvatarNo == "2110") {
		t.Fatalf("rows = %v, want 2110 and 2111 (two friends of friends, in either order), then 2112 from the fill-up", rowAids(rows))
	}
	if rows[0].Intro != "2 mutual friends" || rows[1].Intro != "2 mutual friends" || rows[2].Intro != "" {
		t.Fatalf("intros = %q, %q, %q", rows[0].Intro, rows[1].Intro, rows[2].Intro)
	}
}

// TestSuggestedExclusions: every category that must never be suggested is absent, even when it is two steps away and
// connected now.
func TestSuggestedExclusions(t *testing.T) {
	recent := suggestNow.Add(-time.Hour)
	accs := []suggestAcc{
		{aid: "2001", country: "JP", created: suggestNow.AddDate(-1, 0, 0), blocked: []string{"2023"}},
		{aid: "2002", connected: recent},
		{aid: "2020", connected: recent}, // viewer applied to it: pending
		{aid: "2021", connected: recent}, // it applied to the viewer: pending
		{aid: "2022", connected: recent}, // removed
		{aid: "2023", connected: recent}, // the viewer blocked it
		{aid: "2024", connected: recent, blocked: []string{"2001"}},
		{aid: "2025", connected: recent, banned: true},
		{aid: "2026", connected: recent}, // official
		{aid: "2030", connected: recent},
	}
	friendships := []store.Friendship{
		suggestOpen("2001", "2002"),
		{A: "2001", B: "2020", State: "pending"},
		{A: "2021", B: "2001", State: "pending"},
		{A: "2001", B: "2022", State: "removed"},
		suggestOpen("2002", "2020"), suggestOpen("2002", "2021"), suggestOpen("2002", "2022"),
		suggestOpen("2002", "2023"), suggestOpen("2002", "2024"), suggestOpen("2002", "2025"),
		suggestOpen("2002", "2026"), suggestOpen("2002", "2030"),
		suggestOpen("2002", "2099"),   // no account
		suggestOpen("2002", "1"),      // retired id
		suggestOpen("2002", "100000"), // synthetic friend
	}
	official := `{"origin":"cherry","note":"test","accounts":[{"aid":"2026","order":1,"homepage":""}]}`
	viewer := suggestFixture(t, accs, friendships, official, "2001")
	rows := suggestRows(t, viewer)
	if got := strings.Join(rowAids(rows), ","); got != "2030" {
		t.Fatalf("rows = %s, want only 2030", got)
	}
}

// TestSuggestedFillOrder: accounts created within new_account_days come first, then the viewer's country, then the most
// recent connection; accounts connected outside active_hours or never are not offered.
func TestSuggestedFillOrder(t *testing.T) {
	old := suggestNow.AddDate(-1, 0, 0)
	accs := []suggestAcc{
		{aid: "3001", country: "JP", created: old},
		{aid: "3011", country: "US", created: suggestNow.Add(-48 * time.Hour), connected: suggestNow.Add(-5 * time.Hour)},
		{aid: "3012", country: "JP", created: old, connected: suggestNow.Add(-time.Hour)},
		{aid: "3013", country: "US", created: old, connected: suggestNow.Add(-10 * time.Minute)},
		{aid: "3014", country: "US", created: old, connected: suggestNow.Add(-30 * time.Hour)},
		{aid: "3015", country: "US", created: old, connected: suggestNow.Add(-20 * time.Minute)},
		{aid: "3016", country: "US", created: old},
	}
	viewer := suggestFixture(t, accs, nil, "", "3001")
	rows := suggestRows(t, viewer)
	if got := strings.Join(rowAids(rows), ","); got != "3011,3012,3013,3015" {
		t.Fatalf("rows = %s, want 3011 (new), 3012 (same country), 3013, 3015 (recency)", got)
	}
	for _, r := range rows {
		if r.Intro != "" {
			t.Fatalf("fill row %s has intro %q, want none", r.AvatarNo, r.Intro)
		}
	}
}

// TestSuggestedRotation: within one rotation window the order is the same; in later windows it changes for some of them.
func TestSuggestedRotation(t *testing.T) {
	old := suggestNow.AddDate(-1, 0, 0)
	// Distinct connection times inside one rotation window (the previous hour): exact times differ, so only the rotation
	// hash can reorder them; comparing exact times would freeze the order.
	recent := time.Unix((suggestNow.Unix()/3600-1)*3600+60, 0)
	accs := []suggestAcc{{aid: "3101", country: "JP", created: old}}
	for i, aid := range []string{"3111", "3112", "3113", "3114", "3115", "3116"} {
		accs = append(accs, suggestAcc{aid: aid, country: "US", created: old, connected: recent.Add(time.Duration(i) * time.Minute)})
	}
	viewer := suggestFixture(t, accs, nil, "", "3101")
	first := strings.Join(rowAids(suggestedRows(viewer, suggestNow.Add(5*time.Second))), ",")
	if n := len(strings.Split(first, ",")); n != 6 {
		t.Fatalf("rows = %s, want six", first)
	}
	if again := strings.Join(rowAids(suggestedRows(viewer, suggestNow.Add(30*time.Minute))), ","); again != first {
		t.Fatalf("order changed inside one window: %s, then %s", first, again)
	}
	changed := false
	for h := 1; h <= 6 && !changed; h++ {
		if later := strings.Join(rowAids(suggestedRows(viewer, suggestNow.Add(time.Duration(h)*time.Hour+5*time.Second))), ","); later != first {
			changed = true
		}
	}
	if !changed {
		t.Fatalf("order never rotated over six windows: %s", first)
	}
}

// TestSuggestedSnapshotCadence: the snapshot is rebuilt once a minute at most: a request within the minute uses the
// snapshot it has, and one after it builds a new one.
func TestSuggestedSnapshotCadence(t *testing.T) {
	suggestFixture(t, []suggestAcc{{aid: "3201", country: "JP"}}, nil, "", "3201")
	before := suggestBuilds.Load()
	suggestSnapshotAt(suggestNow)
	if got := suggestBuilds.Load() - before; got != 1 {
		t.Fatalf("first request built %d snapshots, want 1", got)
	}
	suggestSnapshotAt(suggestNow.Add(59 * time.Second))
	if got := suggestBuilds.Load() - before; got != 1 {
		t.Fatalf("a request 59 s later rebuilt the snapshot (%d builds)", got)
	}
	suggestSnapshotAt(suggestNow.Add(61 * time.Second))
	if got := suggestBuilds.Load() - before; got != 2 {
		t.Fatalf("a request 61 s later built %d snapshots in total, want 2", got)
	}
}

// TestSuggestedSyncReplyIsArray: newbieRecommendList is an array on both buddy routes, [] when there is nobody to suggest,
// and empty for an anonymous request.
func TestSuggestedSyncReplyIsArray(t *testing.T) {
	// The route reads the real clock (social.go: suggestedRows(actor, time.Now())), so the times here are relative to it;
	// a fixed suggestNow made this test fail once the clock passed active_hours after it (2026-12-02).
	now := time.Now()
	recent := now.Add(-time.Hour)
	suggestFixture(t, []suggestAcc{
		{aid: "3301", country: "JP", created: now.AddDate(-1, 0, 0)},
		{aid: "3302", country: "JP", created: now.AddDate(-1, 0, 0), connected: recent},
	}, nil, "", "3301")
	rec := socialTestRequestAs(t, "tok-3301", http.MethodGet, "/v4/sync/friends/0", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"newbieRecommendList":[{"avatarNo":"3302"`) {
		t.Fatalf("sync = %d %s, want one suggested row first", rec.Code, rec.Body.String())
	}
	var body struct {
		Result struct {
			Newbie []json.RawMessage `json:"newbieRecommendList"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Result.Newbie) != 1 {
		t.Fatalf("newbieRecommendList = %v (%v), want one row", body.Result.Newbie, err)
	}
	for _, path := range []string{"/v4/buddy/list/type/0", "/v4/sync/friends/0"} {
		lonely := socialTestRequestAs(t, "tok-3302", http.MethodGet, path, "")
		if !strings.Contains(lonely.Body.String(), `"newbieRecommendList":[]`) {
			t.Fatalf("%s for a player with no one to suggest: %s", path, lonely.Body.String())
		}
	}
	anon := serve(t, http.MethodGet, "/v4/sync/friends/0")
	if !strings.Contains(anon.Body.String(), `"newbieRecommendList":[]`) {
		t.Fatalf("anonymous sync: %s, want an empty array", anon.Body.String())
	}
}
