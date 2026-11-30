package store

import (
	"database/sql"
	"net/netip"
	"strings"
	"sync"
	"time"

	"cherry/internal/httpx"
)

// Last connected IP per account (schema v14 player_ips; owner decision 2026-11-30, staff panel /players/{id} only).
// Connections and sign-ins update memory immediately and mark changed entries pending; FlushPlayerIPs writes them in
// one transaction on the maintenance timer and at shutdown so hot-path requests never block on SQLite.
// Lock order: AccountsMu -> lastIPMu (never the reverse).
type pendingIP struct {
	ip string
	at time.Time
}

var (
	lastIPMu   sync.Mutex
	lastIPs    = map[int64]string{}
	pendingIPs = map[int64]pendingIP{}
)

// cleanIPAddr strips any port from remote and returns the canonical unmapped IP string ("203.0.113.77", "2001:db8::1"),
// or "" when remote does not hold a valid IP address (e.g. test harnesses passing "test" or "pipe").
func cleanIPAddr(remote string) string {
	host := strings.TrimSpace(httpx.RemoteHost(remote))
	if host == "" {
		return ""
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return addr.Unmap().String()
}

// loadPlayerIPs reads player_ips from d into memory (OpenStore).
func loadPlayerIPs(d *DB) error {
	got := map[int64]string{}
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT account_id, ip FROM player_ips`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var ip string
			if err := rows.Scan(&id, &ip); err != nil {
				return err
			}
			got[id] = ip
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	lastIPMu.Lock()
	lastIPs = got
	pendingIPs = map[int64]pendingIP{}
	lastIPMu.Unlock()
	return nil
}

// clearPlayerIPs empties the in-memory IP maps (used when swapping/closing stores in tests).
func clearPlayerIPs() {
	lastIPMu.Lock()
	lastIPs = map[int64]string{}
	pendingIPs = map[int64]pendingIP{}
	lastIPMu.Unlock()
}

// RecordPlayerIPLocked records remote as the last connected IP for acc. Caller holds AccountsMu.
func RecordPlayerIPLocked(acc *Account, remote string) {
	if acc == nil {
		return
	}
	rs := accountRows[acc]
	if rs == nil || rs.id < 1 {
		return
	}
	recordPlayerIPByID(rs.id, remote, time.Now())
}

// RecordPlayerIPByAid records remote as the last connected IP for the account holding avatar id aid.
func RecordPlayerIPByAid(aid, remote string) {
	if aid == "" || aid == "0" || remote == "" {
		return
	}
	ip := cleanIPAddr(remote)
	if ip == "" {
		return
	}
	AccountsMu.Lock()
	acc := AccountByAidLocked(aid)
	var id int64
	if acc != nil {
		if rs := accountRows[acc]; rs != nil {
			id = rs.id
		}
	}
	AccountsMu.Unlock()
	if id < 1 {
		return
	}
	recordPlayerIPCanonical(id, ip, time.Now())
}

func recordPlayerIPByID(id int64, remote string, now time.Time) {
	ip := cleanIPAddr(remote)
	if ip == "" {
		return
	}
	recordPlayerIPCanonical(id, ip, now)
}

func recordPlayerIPCanonical(id int64, ip string, now time.Time) {
	lastIPMu.Lock()
	defer lastIPMu.Unlock()
	if lastIPs[id] == ip {
		return
	}
	lastIPs[id] = ip
	pendingIPs[id] = pendingIP{ip: ip, at: now}
}

// lastIPOf returns the last recorded IP of account row id ("" when none).
func lastIPOf(id int64) string {
	if id < 1 {
		return ""
	}
	lastIPMu.Lock()
	defer lastIPMu.Unlock()
	return lastIPs[id]
}

// FlushPlayerIPs writes pending player_ips updates to the attached database in one transaction.
func FlushPlayerIPs() error {
	d := attachedDB()
	lastIPMu.Lock()
	if d == nil || len(pendingIPs) == 0 {
		lastIPMu.Unlock()
		return nil
	}
	batch := pendingIPs
	pendingIPs = map[int64]pendingIP{}
	lastIPMu.Unlock()

	err := d.Update(func(tx *sql.Tx) error {
		for id, rec := range batch {
			if _, err := tx.Exec(
				`INSERT OR REPLACE INTO player_ips (account_id, ip, updated)
				 SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM accounts WHERE id = ?)`,
				id, rec.ip, rec.at.UTC().Format(time.RFC3339), id,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		lastIPMu.Lock()
		for id, rec := range batch {
			if _, newer := pendingIPs[id]; !newer {
				pendingIPs[id] = rec
			}
		}
		lastIPMu.Unlock()
	}
	return err
}

// SetPlayerIPForTest sets account row id's last connected IP in memory (and pending for flush). Tests only.
func SetPlayerIPForTest(id int64, remote string) {
	recordPlayerIPByID(id, remote, time.Now())
}
