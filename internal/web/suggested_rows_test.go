package web

import (
	"strings"
	"testing"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
)

// TestSuggestedMaxRowsCaps: max_rows bounds the whole list, friends of friends included.
func TestSuggestedMaxRowsCaps(t *testing.T) {
	recent := suggestNow.Add(-time.Hour)
	accs := []suggestAcc{
		{aid: "3401", country: "JP", created: suggestNow.AddDate(-1, 0, 0)},
		{aid: "3402", connected: recent},
		{aid: "3410", connected: recent}, {aid: "3411", connected: recent}, {aid: "3412", connected: recent},
	}
	friendships := []store.Friendship{
		suggestOpen("3401", "3402"),
		suggestOpen("3402", "3410"), suggestOpen("3402", "3411"), suggestOpen("3402", "3412"),
	}
	restore, err := economy.SetFriendsForTest(`{"origin":"cherry","note":"test","suggested":{"max_rows":2,"mutual_max":20,"active_hours":24,"new_account_days":7,"same_country_first":true,"rotate_minutes":60,"mutual_text":"%d mutual friends"}}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	viewer := suggestFixture(t, accs, friendships, "", "3401")
	rows := suggestRows(t, viewer)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want two (max_rows)", rowAids(rows))
	}
	for _, r := range rows {
		if !strings.HasPrefix(r.AvatarNo, "341") {
			t.Fatalf("row %s is not a friend of a friend of 3401", r.AvatarNo)
		}
	}
}
