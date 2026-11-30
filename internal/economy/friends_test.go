package economy

import (
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/opdata"
)

// friendsDoc is a friends.json body with the suggested object's text given by settings.
func friendsDoc(settings string) string {
	return `{"origin":"cherry","note":"test","suggested":{` + settings + `}}`
}

const friendsGood = `"max_rows":30,"mutual_max":20,"active_hours":24,"new_account_days":7,"same_country_first":true,"rotate_minutes":60,"mutual_text":"%d mutual friends"`

// TestFriendsEmbeddedDefault: the shipped Suggested settings load and are what the server runs on before any publish.
func TestFriendsEmbeddedDefault(t *testing.T) {
	want := SuggestRules{MaxRows: 30, MutualMax: 20, ActiveHours: 24, NewAccountDays: 7, SameCountryFirst: true, RotateMinutes: 60, MutualText: "%d mutual friends"}
	if got := SuggestRulesInUse(); got != want {
		t.Fatalf("embedded friends.json rules = %+v, want %+v", got, want)
	}
	if err := opdata.Validate("friends.json", data.FriendsJSON); err != nil {
		t.Fatalf("embedded friends.json does not validate: %v", err)
	}
}

// TestFriendsValidation: good and bad friends.json documents. A missing key is an error (the numbers are pointers), and the
// mutual text must hold exactly one %d.
func TestFriendsValidation(t *testing.T) {
	good := map[string]string{
		"embedded":  string(data.FriendsJSON),
		"zero-caps": friendsDoc(`"max_rows":1,"mutual_max":0,"active_hours":168,"new_account_days":0,"same_country_first":false,"rotate_minutes":1440,"mutual_text":"%d"`),
	}
	for name, raw := range good {
		if err := opdata.Validate("friends.json", []byte(raw)); err != nil {
			t.Errorf("%s: %v, want valid", name, err)
		}
	}
	bad := map[string]string{
		"no origin":          `{"note":"test","suggested":{` + friendsGood + `}}`,
		"origin mixed":       `{"origin":"mixed","note":"test","suggested":{` + friendsGood + `}}`,
		"blank note":         `{"origin":"cherry","note":" ","suggested":{` + friendsGood + `}}`,
		"unknown key":        `{"origin":"cherry","note":"test","extra":1,"suggested":{` + friendsGood + `}}`,
		"no suggested":       `{"origin":"cherry","note":"test"}`,
		"missing max_rows":   friendsDoc(`"mutual_max":20,"active_hours":24,"new_account_days":7,"same_country_first":true,"rotate_minutes":60,"mutual_text":"%d mutual"`),
		"missing mutual_max": friendsDoc(`"max_rows":30,"active_hours":24,"new_account_days":7,"same_country_first":true,"rotate_minutes":60,"mutual_text":"%d mutual"`),
		"max_rows 0":         friendsDoc(strings.Replace(friendsGood, `"max_rows":30`, `"max_rows":0`, 1)),
		"max_rows 101":       friendsDoc(strings.Replace(friendsGood, `"max_rows":30`, `"max_rows":101`, 1)),
		"mutual_max 101":     friendsDoc(strings.Replace(friendsGood, `"mutual_max":20`, `"mutual_max":101`, 1)),
		"active_hours 0":     friendsDoc(strings.Replace(friendsGood, `"active_hours":24`, `"active_hours":0`, 1)),
		"active_hours 169":   friendsDoc(strings.Replace(friendsGood, `"active_hours":24`, `"active_hours":169`, 1)),
		"new days 91":        friendsDoc(strings.Replace(friendsGood, `"new_account_days":7`, `"new_account_days":91`, 1)),
		"rotate 0":           friendsDoc(strings.Replace(friendsGood, `"rotate_minutes":60`, `"rotate_minutes":0`, 1)),
		"no same_country":    friendsDoc(strings.Replace(friendsGood, `"same_country_first":true,`, ``, 1)),
		"text no %d":         friendsDoc(strings.Replace(friendsGood, `"%d mutual friends"`, `"mutual friends"`, 1)),
		"text two %d":        friendsDoc(strings.Replace(friendsGood, `"%d mutual friends"`, `"%d of %d"`, 1)),
		"text other verb":    friendsDoc(strings.Replace(friendsGood, `"%d mutual friends"`, `"%d%%s"`, 1)),
		"text blank":         friendsDoc(strings.Replace(friendsGood, `"%d mutual friends"`, `"  "`, 1)),
		"text too long":      friendsDoc(strings.Replace(friendsGood, `"%d mutual friends"`, `"%d `+strings.Repeat("x", 60)+`"`, 1)),
		"trailing data":      `{"origin":"cherry","note":"test","suggested":{` + friendsGood + `}} {}`,
	}
	for name, raw := range bad {
		if err := opdata.Validate("friends.json", []byte(raw)); err == nil {
			t.Errorf("%s: valid, want an error", name)
		}
	}
}

// TestFriendsPublishIsLive: friends.json is hot. A publish changes the rules at once, and the fallback brings the defaults
// back.
func TestFriendsPublishIsLive(t *testing.T) {
	restore, err := SetFriendsForTest(friendsDoc(strings.Replace(friendsGood, `"max_rows":30`, `"max_rows":7`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if got := SuggestRulesInUse().MaxRows; got != 7 {
		t.Fatalf("after publish MaxRows = %d, want 7 at once", got)
	}
	restore()
	if got := SuggestRulesInUse().MaxRows; got != 30 {
		t.Fatalf("after restore MaxRows = %d, want the default 30", got)
	}
}
