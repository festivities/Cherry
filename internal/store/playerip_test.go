package store

import (
	"path/filepath"
	"testing"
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
}
