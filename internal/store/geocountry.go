package store

import (
	"database/sql"
	"net/netip"
	"sync"
	"time"
)

// The country of every avatar on the staff pages (Geography, Online now, the player page), looked up from the network of its last
// connection (schema v12 geo_countries; the lookup is cmd/cherry geocountry.go). Since 2026-12-07 (owner) this is the only
// source there: Account.Country, which the client sends from the phone's settings, stays with the game, and the game never sees a
// looked-up country. The table is read into memory at start; geoMu comes after AccountsMu.
var (
	geoMu        sync.Mutex
	geoCountries = map[string]string{} // avatar id -> ISO 3166-1 alpha-2 code
	geoNetworks  = map[string]string{} // avatar id -> /24 or /48 network address last looked up ("" for pre-v14 rows)
)

// loadGeoCountries reads the looked-up countries of d into memory (OpenStore).
func loadGeoCountries(d *DB) error {
	got := map[string]string{}
	nets := map[string]string{}
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT aid, country, network FROM geo_countries`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var aid, code, network string
			if err := rows.Scan(&aid, &code, &network); err != nil {
				return err
			}
			got[aid] = code
			if network != "" {
				nets[aid] = network
			}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	geoMu.Lock()
	geoCountries = got
	geoNetworks = nets
	geoMu.Unlock()
	return nil
}

// LastNetworks is the network (a /24, or a /48 for IPv6, never the full address) of the last connection of every account with an
// avatar, by avatar id. An account that has not connected since addresses are kept (2026-11-30) is missing.
func LastNetworks() map[string]string {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	out := map[string]string{}
	for _, acc := range accountList {
		addr, err := netip.ParseAddr(lastIPOf(accountRows[acc].id))
		if err != nil || acc.Aid == "" || acc.Aid == "0" {
			continue
		}
		bits := 24
		if addr.Is6() {
			bits = 48
		}
		if p, err := addr.Prefix(bits); err == nil {
			out[acc.Aid] = p.String()
		}
	}
	return out
}

// CountryLookupAids returns those avatar ids of netOf (avatar id -> network address) that have no looked-up country yet or
// connected from a different network than the one last looked up.
func CountryLookupAids(netOf map[string]string) []string {
	geoMu.Lock()
	defer geoMu.Unlock()
	var out []string
	for aid, net := range netOf {
		if geoCountries[aid] == "" || geoNetworks[aid] != net {
			out = append(out, aid)
		}
	}
	return out
}

// SetGeoCountriesWithNetworks keeps looked-up countries (avatar id -> ISO code) together with the /24 or /48 network
// each lookup used (networks may be nil), so later rounds refresh only when the player's network changes.
func SetGeoCountriesWithNetworks(found, networks map[string]string, now time.Time) error {
	if len(found) == 0 {
		return nil
	}
	if d := attachedDB(); d != nil {
		stamp := now.UTC().Format(time.RFC3339)
		if err := d.Update(func(tx *sql.Tx) error {
			for aid, code := range found {
				if _, err := tx.Exec(`INSERT OR REPLACE INTO geo_countries (aid, country, updated, network) VALUES (?, ?, ?, ?)`, aid, code, stamp, networks[aid]); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	geoMu.Lock()
	for aid, code := range found {
		geoCountries[aid] = code
		if net := networks[aid]; net != "" {
			geoNetworks[aid] = net
		} else {
			delete(geoNetworks, aid)
		}
	}
	geoMu.Unlock()
	return nil
}

// SetGeoCountriesForTest replaces the looked-up countries in memory (nil = none). Tests only.
func SetGeoCountriesForTest(m map[string]string) {
	geoMu.Lock()
	defer geoMu.Unlock()
	geoCountries = map[string]string{}
	geoNetworks = map[string]string{}
	for aid, code := range m {
		geoCountries[aid] = code
	}
}

// geoCountryOf is the looked-up country of avatar aid, "" when there is none yet.
func geoCountryOf(aid string) string {
	geoMu.Lock()
	defer geoMu.Unlock()
	return geoCountries[aid]
}
