package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"cherry/internal/store"
	"cherry/internal/testutil"
	"cherry/internal/web"
)

// TestCountryLookupPostsOnlyUnknownPublicNetworks: a round asks the batch API only for public networks (never a private one, each
// once), whatever country the client sent, keeps the answers so the staff pages see them, and does not ask about the same network
// again.
func TestCountryLookupPostsOnlyUnknownPublicNetworks(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-a": {AccessToken: "tok-a", Aid: "701", Name: "NoCountry"},
		"tok-b": {AccessToken: "tok-b", Aid: "702", Name: "Lan"},
		"tok-c": {AccessToken: "tok-c", Aid: "703", Name: "Sent", Country: "th"},
		"tok-d": {AccessToken: "tok-d", Aid: "704", Name: "Unanswered"},
	})
	t.Cleanup(func() { store.SetGeoCountriesForTest(nil) })

	var mu sync.Mutex
	var asked [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var addrs []string
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&addrs) != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		mu.Lock()
		asked = append(asked, addrs)
		mu.Unlock()
		w.Write([]byte(`[{"ip":"203.0.113.0","country":"ID"},{"ip":"192.0.2.0","country":"JP"}]`)) // 198.51.100.0 has no answer: left out
	}))
	defer srv.Close()

	g := newGeoLookup(srv.URL)
	nets := map[string]string{"701": "203.0.113.0/24", "702": "10.0.2.0/24", "703": "192.0.2.0/24", "704": "198.51.100.0/24"}
	n, err := g.round(context.Background(), nets, time.Now())
	if err != nil || n != 2 {
		t.Fatalf("placed %d (%v), want 2", n, err)
	}
	if len(asked) != 1 || !slices.Equal(slices.Sorted(slices.Values(asked[0])), []string{"192.0.2.0", "198.51.100.0", "203.0.113.0"}) {
		t.Fatalf("asked %v, want one request for the three public networks", asked)
	}
	players := store.PlayersOfAids([]string{"701", "702", "703", "704"})
	for aid, want := range map[string]string{"701": "ID", "702": "", "703": "JP", "704": ""} { // 703's client sent "th"
		if got := players[aid].Country; got != want {
			t.Errorf("country of %s = %q, want %q", aid, got, want)
		}
	}
	if _, err := g.round(context.Background(), nets, time.Now()); err != nil || len(asked) != 1 {
		t.Fatalf("second round asked again (%d requests, %v)", len(asked), err)
	}
}

func TestCountryLookupRefreshesOnNetworkChange(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-a": {AccessToken: "tok-a", Aid: "711", Name: "Traveler"},
	})
	t.Cleanup(func() { store.SetGeoCountriesForTest(nil) })

	var mu sync.Mutex
	var asked [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var addrs []string
		if json.NewDecoder(r.Body).Decode(&addrs) != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		mu.Lock()
		asked = append(asked, addrs)
		mu.Unlock()
		resp := []map[string]string{}
		for _, a := range addrs {
			switch a {
			case "203.0.113.0":
				resp = append(resp, map[string]string{"ip": a, "country": "ID"})
			case "198.51.100.0":
				resp = append(resp, map[string]string{"ip": a, "country": "JP"})
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	g := newGeoLookup(srv.URL)
	if n, err := g.round(context.Background(), map[string]string{"711": "203.0.113.0/24"}, time.Now()); err != nil || n != 1 {
		t.Fatalf("round 1 = %d (%v), want 1", n, err)
	}
	if p := store.PlayersOfAids([]string{"711"})["711"]; p.Country != "ID" {
		t.Fatalf("after round 1 = %+v, want ID", p)
	}

	// Moving to a new /24 refreshes geo_countries to JP; staying on it does not re-ask.
	if n, err := g.round(context.Background(), map[string]string{"711": "198.51.100.0/24"}, time.Now()); err != nil || n != 1 {
		t.Fatalf("round 2 = %d (%v), want 1", n, err)
	}
	if p := store.PlayersOfAids([]string{"711"})["711"]; p.Country != "JP" {
		t.Fatalf("after round 2 = %+v, want JP", p)
	}
	if n, err := g.round(context.Background(), map[string]string{"711": "198.51.100.0/24"}, time.Now()); err != nil || n != 0 || len(asked) != 2 {
		t.Fatalf("round 3 = %d (%v), asked=%d, want 0 and 2 total requests", n, err, len(asked))
	}
}

// TestWebPlayersGetTheBrowsersCountry: a sign-in through the web bridge is placed by the address in X-Strawberry, on both
// session routes, and the loopback game sockets that follow keep it. The header of any other peer changes nothing.
func TestWebPlayersGetTheBrowsersCountry(t *testing.T) {
	testutil.UseWebBridge(t, "127.77.0.0/24")
	testutil.UseDatabase(t)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"tok-web":   {AccessToken: "tok-web", Aid: "721", Name: "Web"},
		"tok-back":  {AccessToken: "tok-back", Aid: "722", Name: "Back"},
		"tok-spoof": {AccessToken: "tok-spoof", Aid: "723", Name: "Spoof"},
	})
	t.Cleanup(func() { store.SetGeoCountriesForTest(nil) })
	mux := web.NewMux()
	signIn := func(path, cookie, token, remote, header string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Strawberry", header)
		r.AddCookie(&http.Cookie{Name: cookie, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	signIn("/v4/createSession?nationCode=JP", "cc", "tok-web", "127.77.0.7:4000", "ip=203.0.113.5")
	signIn("/v4/checkSession", "AV_AUTH", "tok-back", "127.77.0.8:4000", "aid=722 ip=2001:db8:1:2::3")
	signIn("/v4/checkSession", "AV_AUTH", "tok-spoof", "198.51.100.99:4000", "aid=723 ip=203.0.113.5")
	store.RecordPlayerIPByAid("721", "127.77.0.7:4001") // what :10000 and :10123 record at a login
	store.RecordPlayerIPByAid("722", "127.77.0.8:4001")

	nets := store.LastNetworks()
	want := map[string]string{"721": "203.0.113.0/24", "722": "2001:db8:1::/48", "723": "198.51.100.0/24"}
	if !maps.Equal(nets, want) {
		t.Fatalf("networks %v, want %v", nets, want)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"ip":"203.0.113.0","country":"ID"},{"ip":"2001:db8:1::","country":"TH"},{"ip":"198.51.100.0","country":"JP"}]`))
	}))
	defer srv.Close()
	if n, err := newGeoLookup(srv.URL).round(context.Background(), nets, time.Now()); err != nil || n != 3 {
		t.Fatalf("placed %d (%v), want 3", n, err)
	}
	players := store.PlayersOfAids([]string{"721", "722", "723"})
	for aid, want := range map[string]string{"721": "ID", "722": "TH", "723": "JP"} {
		if got := players[aid].Country; got != want {
			t.Errorf("country of %s = %q, want %q", aid, got, want)
		}
	}
}
