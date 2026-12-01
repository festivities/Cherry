package web

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// friendBadgeFixture: a database with two catalog badges (Fan, Star) and two players. dp-badge (aid 1301, "Hana") owns both
// and wears Star; dp-plain (aid 1302, "Hanako") owns Fan and wears nothing. It returns Star.
func friendBadgeFixture(t *testing.T) store.Badge {
	t.Helper()
	testutil.UseDatabase(t)
	when := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	fan, err := store.AddBadge("Fan", badgeWebPNG(t, 1), "owner", when)
	if err != nil {
		t.Fatal(err)
	}
	star, err := store.AddBadge("Star", badgeWebPNG(t, 2), "owner", when)
	if err != nil {
		t.Fatal(err)
	}
	testutil.InstallAccounts(t, map[string]*store.Account{
		"dp-badge": {AccessToken: "dp-badge", SessionKey: "sk", Aid: "1301", Name: "Hana",
			Badges: []store.OwnedBadge{
				{Seq: 1, ID: star.ID, Got: "2026-12-01T09:00:00Z"},
				{Seq: 2, ID: fan.ID, Got: "2026-12-01T09:01:00Z"},
			},
			BadgeWorn: 1, BadgeNextSeq: 2},
		"dp-plain": {AccessToken: "dp-plain", SessionKey: "sk", Aid: "1302", Name: "Hanako",
			Badges: []store.OwnedBadge{{Seq: 1, ID: fan.ID, Got: "2026-12-01T09:00:00Z"}}, BadgeNextSeq: 1},
	})
	return star
}

// badgeOf reads the badgeIcon key of the result object of a reply: its value, and whether the key is there at all.
func badgeOf(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var out struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	v, present := out.Result["badgeIcon"]
	if !present {
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("badgeIcon is %T, want a string", v)
	}
	return s, true
}

// TestFriendRepliesCarryTheRequesterBadge: the friend sync (both of its paths) and the LINE buddy list name the requester's
// worn badge at the top level, always as a key: the path when one is worn, "" when none is.
func TestFriendRepliesCarryTheRequesterBadge(t *testing.T) {
	star := friendBadgeFixture(t)
	want := store.BadgePath(star)

	for _, path := range []string{"/v4/sync/friends/0", "/v4/buddy/list/type/0", "/v4/line/buddy/v4/list"} {
		rec := socialTestRequestAs(t, "dp-badge", http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		if got, present := badgeOf(t, rec.Body.Bytes()); !present || got != want {
			t.Fatalf("GET %s badgeIcon = %q (present %v), want %q", path, got, present, want)
		}

		// dp-plain wears nothing: the key stays, empty.
		rec = socialTestRequestAs(t, "dp-plain", http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s as dp-plain = %d %s", path, rec.Code, rec.Body.String())
		}
		if got, present := badgeOf(t, rec.Body.Bytes()); !present || got != "" {
			t.Fatalf("GET %s as dp-plain badgeIcon = %q (present %v), want an empty key", path, got, present)
		}
	}

	// Anonymous: no requester, so the key is there and empty.
	if got, present := badgeOf(t, socialTestRequest(t, http.MethodGet, "/v4/line/buddy/v4/list", "").Body.Bytes()); !present || got != "" {
		t.Fatalf("anonymous line buddy badgeIcon = %q (present %v)", got, present)
	}
}

// TestFriendSearchRowsCarryEachPlayersBadge: each search row names that player's own worn badge: Hana wears Star, Hanako
// owns Fan but wears nothing, so her row is "".
func TestFriendSearchRowsCarryEachPlayersBadge(t *testing.T) {
	star := friendBadgeFixture(t)
	rec := socialTestRequestAs(t, "dp-badge", http.MethodPost, "/v4/square/friends/search", `{"caricNickName":"Han","searchType":"NICK","country":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Result struct {
			Items []struct {
				AvatarID  string `json:"avatarId"`
				BadgeIcon string `json:"badgeIcon"`
			} `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	got := map[string]string{}
	for _, it := range out.Result.Items {
		got[it.AvatarID] = it.BadgeIcon
	}
	if len(got) != 2 {
		t.Fatalf("search rows = %v, want Hana and Hanako", got)
	}
	if got["1301"] != store.BadgePath(star) {
		t.Fatalf("Hana's row badgeIcon = %q, want %q", got["1301"], store.BadgePath(star))
	}
	if v, ok := got["1302"]; !ok || v != "" {
		t.Fatalf("Hanako's row badgeIcon = %q (present %v), want an empty value", v, ok)
	}
}
