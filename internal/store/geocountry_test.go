package store

import (
	"maps"
	"testing"
	"time"
)

// TestGeographyUsesLookedUpCountries: an avatar counts under the country looked up from its network; the country its client sent
// never counts, so one without a lookup stays Unset.
func TestGeographyUsesLookedUpCountries(t *testing.T) {
	restore, err := SwapAccountsForTest(map[string]*Account{
		"t1": {AccessToken: "t1", Aid: "801", Name: "A"},
		"t2": {AccessToken: "t2", Aid: "802", Name: "B"},
		"t3": {AccessToken: "t3", Aid: "803", Name: "C", Country: "kr"},
		"t4": {AccessToken: "t4", Aid: "804", Name: "D", Country: "kr"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	SetGeoCountriesForTest(map[string]string{"801": "JP", "803": "US"})
	t.Cleanup(func() { SetGeoCountriesForTest(nil) })

	rep := GeographySummary(map[string]bool{}, time.Now())
	if rep.UnknownCount != 2 {
		t.Fatalf("unknown %d, want 2", rep.UnknownCount)
	}
	got := map[string]int{}
	for _, c := range rep.Countries {
		got[c.Code] = c.Total
	}
	if got["JP"] != 1 || got["US"] != 1 || got["KR"] != 0 {
		t.Fatalf("countries %v, want JP 1 and US 1 (looked up), no KR (sent)", got)
	}
}

// TestLastNetworks: the last address of each account, online or not, as its /24 or /48; none for an account without an avatar or
// an address.
func TestLastNetworks(t *testing.T) {
	attachTestDB(t)
	_, v4 := staffAccount(t, "dev-n1", "811", "Four", 0)
	_, v6 := staffAccount(t, "dev-n2", "812", "Six", 0)
	_, bare := staffAccount(t, "dev-n3", "0", "NoAvatar", 0)
	staffAccount(t, "dev-n4", "813", "Never", 0)
	SetPlayerIPForTest(v4, "203.0.113.77:5000")
	SetPlayerIPForTest(v6, "[2001:db8:1:2::3]:5000")
	SetPlayerIPForTest(bare, "203.0.113.78:5000")
	want := map[string]string{"811": "203.0.113.0/24", "812": "2001:db8:1::/48"}
	if got := LastNetworks(); !maps.Equal(got, want) {
		t.Fatalf("networks %v, want %v", got, want)
	}
}
