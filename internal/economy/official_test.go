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
		"no origin":      `{"note":"test","accounts":[]}`,
		"origin mixed":   `{"origin":"mixed","note":"test","accounts":[]}`,
		"unknown key":    `{"origin":"cherry","note":"test","accounts":[],"extra":1}`,
		"aid not digits": officialDoc(`{"aid":"abc","order":1,"homepage":""}`),
		"aid empty":      officialDoc(`{"aid":"","order":1,"homepage":""}`),
		"aid zero":       officialDoc(`{"aid":"0","order":1,"homepage":""}`),
		"aid too long":   officialDoc(`{"aid":"123456789012345678901","order":1,"homepage":""}`),
		"duplicate aid":  officialDoc(`{"aid":"10","order":1,"homepage":""},{"aid":"10","order":2,"homepage":""}`),
		"order 0":        officialDoc(`{"aid":"10","order":0,"homepage":""}`),
		"order 11":       officialDoc(`{"aid":"10","order":11,"homepage":""}`),
		"http homepage":  officialDoc(`{"aid":"10","order":1,"homepage":"http://example.com"}`),
		"javascript":     officialDoc(`{"aid":"10","order":1,"homepage":"javascript:alert(1)"}`),
		"relative url":   officialDoc(`{"aid":"10","order":1,"homepage":"/home"}`),
		"more than 50":   officialDoc(strings.Join(fiftyOne, ",")),
		"no order key":   officialDoc(`{"aid":"10","homepage":""}`),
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
	if !ok || !acc.OfficialProfileEnabled() || !acc.OfficialOwnProfileEnabled() || !acc.ShowBirthdayEnabled() || acc.AutoAccept {
		t.Fatalf("defaults for 4001 = %+v (ok=%v), want profile=true own=true birthday=true auto_accept=false", acc, ok)
	}
	restore()
	if got := OfficialAccounts(); len(got) != 0 {
		t.Fatalf("after restore OfficialAccounts = %+v, want empty", got)
	}
	if _, ok := OfficialAccountByAid("4001"); ok {
		t.Fatal("after restore OfficialAccountByAid(4001) still true")
	}
}

// TestOfficialBooleanOverrides verifies explicit false/true values override the defaults.
func TestOfficialBooleanOverrides(t *testing.T) {
	restore, err := SetOfficialForTest(officialDoc(
		`{"aid":"4010","order":1,"homepage":"https://example.com","official_profile":false,"official_own_profile":false,"show_birthday":false,"auto_accept":true}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	acc, ok := OfficialAccountByAid("4010")
	if !ok || acc.OfficialProfileEnabled() || acc.OfficialOwnProfileEnabled() || acc.ShowBirthdayEnabled() || !acc.AutoAccept {
		t.Fatalf("overrides = %+v (ok=%v)", acc, ok)
	}
}
