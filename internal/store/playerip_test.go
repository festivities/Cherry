package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPlayerIPRecordFlushAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cherry.db")
	if err := OpenStore(path); err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = CloseStore() })

	if _, _, err := MintIdentityCode("dev-ip1", CodeHash("ip1-code"), true); err != nil {
		t.Fatalf("MintIdentityCode: %v", err)
	}
	AccountsMu.Lock()
	acc := IdentityAccountLocked("dev-ip1")
	acc.Aid, acc.Name = "7201", "NetTest"
	if err := SaveLocked(nil, acc); err != nil {
		AccountsMu.Unlock()
		t.Fatalf("SaveLocked: %v", err)
	}
	RecordPlayerIPLocked(acc, "[::ffff:203.0.113.77]:54321")
	id := accountRows[acc].id
	AccountsMu.Unlock()

	if p, ok := PlayerByID(id); !ok || p.LastIP != "203.0.113.77" {
		t.Fatalf("after IPv4-mapped record: player = %+v (ok=%v), want LastIP 203.0.113.77", p, ok)
	}

	// Invalid addresses are ignored and keep the previous IP.
	RecordPlayerIPByAid("7201", "not-an-ip")
	if p, _ := PlayerByID(id); p.LastIP != "203.0.113.77" {
		t.Fatalf("invalid remote overwrote LastIP: %q", p.LastIP)
	}

	// IPv6 update by aid + flush + full DB reopen persists the latest IP.
	RecordPlayerIPByAid("7201", "[2001:db8::9]:443")
	if err := FlushPlayerIPs(); err != nil {
		t.Fatalf("FlushPlayerIPs: %v", err)
	}
	if err := CloseStore(); err != nil {
		t.Fatalf("CloseStore: %v", err)
	}
	if err := OpenStore(path); err != nil {
		t.Fatalf("reopen OpenStore: %v", err)
	}
	if p, ok := PlayerByID(id); !ok || p.LastIP != "2001:db8::9" {
		t.Fatalf("after reopen: player = %+v (ok=%v), want LastIP 2001:db8::9", p, ok)
	}
	// The last connection time is the row's updated column: it survives the reopen (the Suggested tab needs it at start).
	AccountsMu.Lock()
	seen := lastSeenOf(id)
	AccountsMu.Unlock()
	if seen.IsZero() || time.Since(seen) > time.Hour {
		t.Fatalf("after reopen: last connection time = %v, want the time of the last record", seen)
	}
}

// TestPlayerLastSeenMarksSameIP: every connection counts as a connection, also one from the IP the account used last; the
// time moves and the account is marked for the next flush.
func TestPlayerLastSeenMarksSameIP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cherry.db")
	if err := OpenStore(path); err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = CloseStore() })
	if _, _, err := MintIdentityCode("dev-ip2", CodeHash("ip2-code"), true); err != nil {
		t.Fatalf("MintIdentityCode: %v", err)
	}
	AccountsMu.Lock()
	acc := IdentityAccountLocked("dev-ip2")
	acc.Aid, acc.Name = "7202", "SameIP"
	if err := SaveLocked(nil, acc); err != nil {
		AccountsMu.Unlock()
		t.Fatalf("SaveLocked: %v", err)
	}
	id := accountRows[acc].id
	RecordPlayerIPLocked(acc, "203.0.113.9:1000")
	AccountsMu.Unlock()
	if err := FlushPlayerIPs(); err != nil {
		t.Fatalf("FlushPlayerIPs: %v", err)
	}
	first := lastSeenOf(id)
	SetLastConnectForTest("7202", first.Add(-time.Hour))
	RecordPlayerIPByAid("7202", "203.0.113.9:1000")
	if got := lastSeenOf(id); !got.After(first.Add(-time.Hour)) {
		t.Fatalf("same-IP connection did not move the last connection time: %v", got)
	}
	lastIPMu.Lock()
	_, pending := pendingIPs[id]
	lastIPMu.Unlock()
	if !pending {
		t.Fatal("same-IP connection is not marked for the next flush")
	}
}

// TestLoopbackNeverReplacesAPlayerIP: the web client's game sockets come from this host. They count as a connection but keep
// the address of the sign-in; a loopback address is recorded only while nothing better is known.
func TestLoopbackNeverReplacesAPlayerIP(t *testing.T) {
	attachTestDB(t)
	_, id := staffAccount(t, "dev-ip3", "7203", "Web", 0)
	record := func(remote, want string) {
		t.Helper()
		RecordPlayerIPByAid("7203", remote)
		if got := lastIPOf(id); got != want {
			t.Fatalf("after %s: IP %q, want %q", remote, got, want)
		}
	}
	record("127.77.0.5:4000", "127.77.0.5")
	record("203.0.113.9:1000", "203.0.113.9")
	SetLastConnectForTest("7203", time.Now().Add(-time.Hour))
	record("127.77.0.5:4001", "203.0.113.9")
	if seen := lastSeenOf(id); time.Since(seen) > time.Minute {
		t.Fatalf("a loopback connection did not move the last connection time: %v", seen)
	}
	record("[::1]:4001", "203.0.113.9")
	record("[2001:db8::9]:443", "2001:db8::9")
	record("127.0.0.1:4002", "2001:db8::9")
	if err := FlushPlayerIPs(); err != nil {
		t.Fatal(err)
	}
	if err := loadPlayerIPs(attachedDB()); err != nil {
		t.Fatal(err)
	}
	if got := lastIPOf(id); got != "2001:db8::9" {
		t.Fatalf("the database has %q, want 2001:db8::9", got)
	}
}
