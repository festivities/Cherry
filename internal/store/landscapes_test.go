package store

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"cherry/data"
)

// TestRetiredLandscapesBecomeOriginals: an account that bought a retired generated landscape owns its original after a
// load (once, even when it holds both), an attached one in the mailbox follows, and other codes are left alone. Every
// replacement is listed in gardens.json and no retired code is.
func TestRetiredLandscapesBecomeOriginals(t *testing.T) {
	acc := accountFromStored(StoredAccount{
		Landscapes: []string{"GULS0255R", "GULS0255O", "GULS0000I", "GULS0255L"},
		Mail:       []MailRow{{Type: MailTypeItem, Item: "GULS0255K"}, {Type: MailTypeItem, Item: "GUHO0000A"}, {Type: "gems", Amount: 5}},
	})
	if want := []string{"GULS0255R", "GULS00018", "GULS0000I"}; !slices.Equal(acc.Landscapes, want) {
		t.Errorf("landscapes %v, want %v", acc.Landscapes, want)
	}
	if acc.Mail[0].Item != "GULS00020" || acc.Mail[1].Item != "GUHO0000A" || acc.Mail[2].Amount != 5 {
		t.Errorf("mail %+v", acc.Mail)
	}

	var g struct {
		Gardens []struct{ Landscape string } `json:"gardens"`
	}
	if err := json.Unmarshal([]byte(data.GardensJSON), &g); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, e := range g.Gardens {
		listed[e.Landscape] = true
	}
	for old, now := range retiredLandscapes {
		if !strings.HasPrefix(old, "GULS0255") || listed[old] || !listed[now] {
			t.Errorf("%s -> %s: retired listed %v, original listed %v", old, now, listed[old], listed[now])
		}
	}
}
