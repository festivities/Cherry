package lpn

import (
	"strings"
	"testing"
	"time"

	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// kickFixture: a database, the dev-fake owner dev-owner, and seven accounts. Host 11 (dev-host) is friends with everyone.
// 12 is the owner and 15 a moderator: staff are not official (owner decision 2026-12-01), so neither may kick from another
// host's party. 16 and 17 are official accounts (official.json) and may. 13 and 14 are ordinary guests.
func kickFixture(t *testing.T) *partyHub {
	t.Helper()
	testutil.UseDatabase(t)
	config.Activate(config.Config{AuthMode: config.AuthDevFake, StaffOwner: "dev-owner"})
	t.Cleanup(func() { config.Activate(config.Config{}) })
	testutil.InstallAccounts(t, map[string]*store.Account{
		"a": {Aid: "11", Name: "Ann", Identity: "dev-host", SessionKey: testSessionKey},
		"b": {Aid: "12", Name: "Owner", Identity: "dev-owner", SessionKey: testSessionKey},
		"c": {Aid: "13", Name: "Cy", SessionKey: testSessionKey},
		"d": {Aid: "14", Name: "Di", SessionKey: testSessionKey},
		"e": {Aid: "15", Name: "Mo", Identity: "dev-mod", SessionKey: testSessionKey},
		"f": {Aid: "16", Name: "Off", Identity: "dev-off", SessionKey: testSessionKey},
		"g": {Aid: "17", Name: "Off Two", Identity: "dev-off2", SessionKey: testSessionKey},
	})
	if err := store.AddStaffMember("dev-mod", store.StaffRoleModerator, "", "dev-owner", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	store.SocialMu.Lock()
	oldFriends := store.Friendships
	store.Friendships = []store.Friendship{
		{A: "11", B: "12", State: "accepted"}, {A: "11", B: "13", State: "accepted"}, {A: "11", B: "14", State: "accepted"},
		{A: "11", B: "15", State: "accepted"}, {A: "11", B: "16", State: "accepted"}, {A: "11", B: "17", State: "accepted"},
	}
	store.SocialMu.Unlock()
	t.Cleanup(func() { store.SocialMu.Lock(); store.Friendships = oldFriends; store.SocialMu.Unlock() })
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[{"aid":"16","order":1,"homepage":""},{"aid":"17","order":2,"homepage":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	return &partyHub{}
}

// kickParty logs the six accounts of the fixture in and seats the guests in the host's party on floor 1.
func kickParty(t *testing.T, h *partyHub) (a, b, c, d, e, f *pc) {
	t.Helper()
	a = partyLogin(t, h, 11, 1)
	b = partyLogin(t, h, 12, 2)
	c = partyLogin(t, h, 13, 3)
	d = partyLogin(t, h, 14, 4)
	e = partyLogin(t, h, 15, 5)
	f = partyLogin(t, h, 16, 6)
	a.enterHost(11)
	a.start(nil)
	for _, p := range []*pc{b, c, d, e, f} {
		p.enter(11)
		p.read()
		p.start(nil)
	}
	for _, p := range []*pc{a, b, c, d, e, f} {
		for p.drain() {
		}
	}
	return a, b, c, d, e, f
}

func roomHas(h *partyHub, host, aid uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.rooms[host]
	return r != nil && r.has(aid)
}

// kickAudits returns the room-kick audit rows, newest first.
func kickAudits(t *testing.T) []store.AuditRow {
	t.Helper()
	rows, err := store.AuditRows(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.AuditRow
	for _, r := range rows {
		if r.Action == "room-kick" {
			out = append(out, r)
		}
	}
	return out
}

// TestPartyStaffKickFromGuestRefused: the owner and a moderator are only guests in another host's party, so their kicks get
// an empty reply, remove nobody and write no audit row.
func TestPartyStaffKickFromGuestRefused(t *testing.T) {
	h := kickFixture(t)
	a, b, c, d, e, _ := kickParty(t, h)
	for _, p := range []*pc{b, e} {
		p.send(4, pbVar(pbVar(nil, 1, 13), 2, 0))
		p.expect(4, nil)
	}
	for _, p := range []*pc{a, b, c, d, e} {
		for p.drain() {
		}
	}
	if !roomHas(h, 11, 13) {
		t.Fatal("a staff guest's kick removed another guest")
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("refused staff kicks wrote audit rows: %+v", rows)
	}
}

// TestPartyOfficialKickFromGuest: an official account removes an ordinary guest; the kicked guest is told, the rest of the
// room sees it leave, and one audit row names the actor, the host, the kicked aid and the role.
func TestPartyOfficialKickFromGuest(t *testing.T) {
	h := kickFixture(t)
	a, _, _, d, _, f := kickParty(t, h)
	f.send(4, pbVar(pbVar(nil, 1, 14), 2, 0))
	f.expect(4, nil)
	d.expect(2, pbVar(pbVar(nil, 1, 14), 2, partyExitEnded))
	for _, p := range []*pc{a, d, f} {
		for p.drain() {
		}
	}
	if roomHas(h, 11, 14) {
		t.Fatal("official kick left the guest in the room")
	}
	rows := kickAudits(t)
	if len(rows) != 1 || rows[0].Actor != "dev-off" || !strings.Contains(rows[0].Detail, `"role":"official"`) {
		t.Fatalf("audit rows = %+v, want one official kick by dev-off", rows)
	}
	for _, want := range []string{`"kicked":"14"`, `"requester":"16"`, `"host":"11"`} {
		if !strings.Contains(rows[0].Detail, want) {
			t.Fatalf("audit detail %s lacks %s", rows[0].Detail, want)
		}
	}
}

// TestPartyOrdinaryGuestKickIgnored: a guest that is not an official account gets an empty reply and removes nobody, and no
// audit row is written.
func TestPartyOrdinaryGuestKickIgnored(t *testing.T) {
	h := kickFixture(t)
	_, _, c, d, _, _ := kickParty(t, h)
	c.send(4, pbVar(pbVar(nil, 1, 14), 2, 0))
	c.expect(4, nil)
	for _, p := range []*pc{c, d} {
		for p.drain() {
		}
	}
	if !roomHas(h, 11, 14) {
		t.Fatal("an ordinary guest removed another guest")
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("refused kick wrote audit rows: %+v", rows)
	}
}

// TestPartyOfficialBanishAllIgnored: banishAll (end party) from an official guest is the host's alone: the party stays.
func TestPartyOfficialBanishAllIgnored(t *testing.T) {
	h := kickFixture(t)
	a, _, _, _, _, f := kickParty(t, h)
	f.send(4, pbVar(nil, 2, 1))
	f.expect(4, nil)
	for _, p := range []*pc{a, f} {
		for p.drain() {
		}
	}
	h.mu.Lock()
	r := h.rooms[11]
	open := r != nil && len(r.members) == 6
	h.mu.Unlock()
	if !open {
		t.Fatal("an official guest's banishAll ended the party")
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("banishAll wrote audit rows: %+v", rows)
	}
}

// TestPartyOfficialKickProtectedTargets: an official guest never kicks the host, itself or another official account. Account
// 17 is official but not seated (the party is full at five visitors), so only the audit rows show it was skipped: an
// unprotected aid would be audited before the kick. The owner and the moderator are ordinary targets: kicked, as official.
func TestPartyOfficialKickProtectedTargets(t *testing.T) {
	h := kickFixture(t)
	a, b, _, _, e, f := kickParty(t, h)
	f.send(4, pbVar(pbVar(pbVar(pbVar(pbVar(nil, 1, 11), 1, 16), 1, 17), 1, 12), 1, 15))
	f.expect(4, nil)
	for _, p := range []*pc{a, b, e, f} {
		for p.drain() {
		}
	}
	for _, aid := range []uint64{11, 16} {
		if !roomHas(h, 11, aid) {
			t.Fatalf("protected aid %d was removed", aid)
		}
	}
	for _, aid := range []uint64{12, 15} {
		if roomHas(h, 11, aid) {
			t.Fatalf("unprotected aid %d was not removed", aid)
		}
	}
	rows := kickAudits(t)
	if len(rows) != 2 {
		t.Fatalf("official kick audit rows = %+v, want the two unprotected kicks", rows)
	}
	for _, r := range rows {
		if r.Actor != "dev-off" || !strings.Contains(r.Detail, `"role":"official"`) {
			t.Fatalf("audit row %+v, want an official kick by dev-off", r)
		}
		if !strings.Contains(r.Detail, `"kicked":"12"`) && !strings.Contains(r.Detail, `"kicked":"15"`) {
			t.Fatalf("audit row %s names a protected aid", r.Detail)
		}
	}
}

// TestPartyHostKickUnchanged: the host's own kick still removes any guest, the owner included.
func TestPartyHostKickUnchanged(t *testing.T) {
	h := kickFixture(t)
	a, b, _, _, _, _ := kickParty(t, h)
	a.send(4, pbVar(pbVar(nil, 1, 12), 2, 0))
	a.expect(4, nil)
	b.expect(2, pbVar(pbVar(nil, 1, 12), 2, partyExitEnded))
	for _, p := range []*pc{a, b} {
		for p.drain() {
		}
	}
	if roomHas(h, 11, 12) {
		t.Fatal("the host's kick did not remove the guest")
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("a host kick wrote room-kick audit rows: %+v", rows)
	}
}
