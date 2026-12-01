package economy

import (
	"fmt"
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/opdata"
)

func officialDoc(accounts string) string {
	return `{"origin":"cherry","note":"test","accounts":[` + accounts + `]}`
}

// TestOfficialValidation: good and bad official.json documents. The list is checked for shape, not for accounts that exist
// (a deleted account never stops a start).
func TestOfficialValidation(t *testing.T) {
	good := map[string]string{
		"embedded":    string(data.OfficialJSON),
		"one":         officialDoc(`{"aid":"10","order":5,"homepage":"https://example.com"}`),
		"no homepage": officialDoc(`{"aid":"10","order":1,"homepage":""}`),
		"order 10":    officialDoc(`{"aid":"10","order":10,"homepage":""}`),
		"no account":  officialDoc(`{"aid":"9999999","order":3,"homepage":""}`),
		"all flags":   officialDoc(`{"aid":"10","order":5,"homepage":"https://example.com","official_profile":false,"official_own_profile":false,"show_birthday":true,"auto_accept":true}`),
	}
	for name, raw := range good {
		if err := opdata.Validate("official.json", []byte(raw)); err != nil {
			t.Errorf("%s: %v, want valid", name, err)
		}
	}
	var fifty, fiftyOne []string
	for i := 0; i < 51; i++ {
		entry := fmt.Sprintf(`{"aid":"%d","order":1,"homepage":""}`, 100+i)
		fiftyOne = append(fiftyOne, entry)
		if i < 50 {
			fifty = append(fifty, entry)
		}
	}
	bad := map[string]string{
		"no origin":              `{"note":"test","accounts":[]}`,
		"origin mixed":           `{"origin":"mixed","note":"test","accounts":[]}`,
		"unknown key":            `{"origin":"cherry","note":"test","accounts":[],"extra":1}`,
		"aid not digits":         officialDoc(`{"aid":"abc","order":1,"homepage":""}`),
		"aid empty":              officialDoc(`{"aid":"","order":1,"homepage":""}`),
		"aid zero":               officialDoc(`{"aid":"0","order":1,"homepage":""}`),
		"aid too long":           officialDoc(`{"aid":"123456789012345678901","order":1,"homepage":""}`),
		"duplicate aid":          officialDoc(`{"aid":"10","order":1,"homepage":""},{"aid":"10","order":2,"homepage":""}`),
		"order 0":                officialDoc(`{"aid":"10","order":0,"homepage":""}`),
		"order 11":               officialDoc(`{"aid":"10","order":11,"homepage":""}`),
		"http homepage":          officialDoc(`{"aid":"10","order":1,"homepage":"http://example.com"}`),
		"javascript":             officialDoc(`{"aid":"10","order":1,"homepage":"javascript:alert(1)"}`),
		"relative url":           officialDoc(`{"aid":"10","order":1,"homepage":"/home"}`),
		"more than 50":           officialDoc(strings.Join(fiftyOne, ",")),
		"no order key":           officialDoc(`{"aid":"10","homepage":""}`),
		"unknown key in account": officialDoc(`{"aid":"10","order":1,"homepage":"","bogus":1}`),
	}
	for name, raw := range bad {
		if err := opdata.Validate("official.json", []byte(raw)); err == nil {
			t.Errorf("%s: valid, want an error", name)
		}
	}
	if err := opdata.Validate("official.json", []byte(officialDoc(strings.Join(fifty, ",")))); err != nil {
		t.Errorf("exactly 50 entries: %v, want valid", err)
	}
}

// TestOfficialPublishIsLive: official.json is hot. The list changes at once and the set of aids follows it.
func TestOfficialPublishIsLive(t *testing.T) {
	if got := OfficialAccounts(); len(got) != 0 {
		t.Fatalf("embedded official list = %+v, want empty", got)
	}
	restore, err := SetOfficialForTest(officialDoc(`{"aid":"4001","order":2,"homepage":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if set := OfficialAidSet(); !set["4001"] || len(set) != 1 {
		t.Fatalf("after publish OfficialAidSet = %v, want {4001}", set)
	}
	acc, ok := OfficialAccountByAid("4001")
	if !ok || !acc.OfficialProfile || !acc.OfficialOwnProfile || !acc.ShowBirthday || !acc.AutoAccept {
		t.Fatalf("defaults for 4001 = %+v (ok=%v), want all four true", acc, ok)
	}
	restore()
	if got := OfficialAccounts(); len(got) != 0 {
		t.Fatalf("after restore OfficialAccounts = %+v, want empty", got)
	}
	if _, ok := OfficialAccountByAid("4001"); ok {
		t.Fatal("after restore OfficialAccountByAid(4001) still true")
	}
}

// TestOfficialBooleanOverrides verifies an explicit false on each boolean overrides its default true, and an explicit true
// is kept.
func TestOfficialBooleanOverrides(t *testing.T) {
	restore, err := SetOfficialForTest(officialDoc(
		`{"aid":"4010","order":1,"homepage":"https://example.com","official_profile":false,"official_own_profile":false,"show_birthday":false,"auto_accept":false},` +
			`{"aid":"4011","order":2,"homepage":"","auto_accept":true}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	acc, ok := OfficialAccountByAid("4010")
	if !ok || acc.OfficialProfile || acc.OfficialOwnProfile || acc.ShowBirthday || acc.AutoAccept {
		t.Fatalf("explicit false = %+v (ok=%v), want all four false", acc, ok)
	}
	acc, ok = OfficialAccountByAid("4011")
	if !ok || !acc.AutoAccept || !acc.OfficialProfile {
		t.Fatalf("explicit auto_accept true = %+v (ok=%v), want auto_accept and the default profile true", acc, ok)
	}
}

// TestOfficialBooleanNullKeepsDefault: an explicit null is not a value for a bool, so the default true stays.
func TestOfficialBooleanNullKeepsDefault(t *testing.T) {
	raw := officialDoc(`{"aid":"4020","order":1,"homepage":"","official_profile":null,"official_own_profile":null,"show_birthday":null,"auto_accept":null}`)
	if err := opdata.Validate("official.json", []byte(raw)); err != nil {
		t.Fatalf("null booleans: %v, want valid", err)
	}
	restore, err := SetOfficialForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	acc, ok := OfficialAccountByAid("4020")
	if !ok || !acc.OfficialProfile || !acc.OfficialOwnProfile || !acc.ShowBirthday || !acc.AutoAccept {
		t.Fatalf("null booleans = %+v (ok=%v), want all four true", acc, ok)
	}
}

// TestOfficialDraftShowsEveryKey: the staff editor starts from every key the type writes (FullDrafts), so an account that
// omits its booleans shows them with the default true, and an explicit false shows as false.
func TestOfficialDraftShowsEveryKey(t *testing.T) {
	body := string(opdata.DraftBody("official.json", []byte(officialDoc(`{"aid":"4030","order":1,"homepage":""}`))))
	for _, want := range []string{`"official_profile": true`, `"official_own_profile": true`, `"show_birthday": true`, `"auto_accept": true`} {
		if !strings.Contains(body, want) {
			t.Errorf("draft of an account with no booleans lacks %s:\n%s", want, body)
		}
	}
	body = string(opdata.DraftBody("official.json", []byte(officialDoc(`{"aid":"4030","order":1,"homepage":"","auto_accept":false}`))))
	if !strings.Contains(body, `"auto_accept": false`) {
		t.Errorf("draft with auto_accept false lacks it:\n%s", body)
	}
}
