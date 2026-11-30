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

// gmKickFixture: a database, the dev-fake owner dev-owner, and six accounts. Host 11 (dev-host) is friends with everyone.
// 12 is the owner and 15 a moderator, so both are on the GM list; 16 is an official account; 13 and 14 are ordinary guests.
func gmKickFixture(t *testing.T) *partyHub {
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
	})
	if err := store.AddStaffMember("dev-mod", store.StaffRoleModerator, "", "dev-owner", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	store.SocialMu.Lock()
	oldFriends := store.Friendships
	store.Friendships = []store.Friendship{
		{A: "11", B: "12", State: "accepted"}, {A: "11", B: "13", State: "accepted"}, {A: "11", B: "14", State: "accepted"},
		{A: "11", B: "15", State: "accepted"}, {A: "11", B: "16", State: "accepted"},
	}
	store.SocialMu.Unlock()
	t.Cleanup(func() { store.SocialMu.Lock(); store.Friendships = oldFriends; store.SocialMu.Unlock() })
	restore, err := economy.SetOfficialForTest(`{"origin":"cherry","note":"test","accounts":[{"aid":"16","order":1,"homepage":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	return &partyHub{}
}

// gmKickParty logs the six accounts in and seats the guests in the host's party on floor 1.
func gmKickParty(t *testing.T, h *partyHub) (a, b, c, d, e, f *pc) {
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

// TestPartyGMKickFromGuest: a GM-list account that is a guest removes an ordinary guest; the kicked guest is told, the
// rest of the room sees it leave, and one audit row names the actor, the host, the kicked aid and the role.
func TestPartyGMKickFromGuest(t *testing.T) {
	h := gmKickFixture(t)
	a, b, c, d, _, _ := gmKickParty(t, h)
	b.send(4, pbVar(pbVar(nil, 1, 13), 2, 0))
	b.expect(4, nil)
	c.expect(2, pbVar(pbVar(nil, 1, 13), 2, partyExitEnded))
	for _, p := range []*pc{a, b, c, d} {
		for p.drain() {
		}
	}
	if roomHas(h, 11, 13) {
		t.Fatal("GM kick left the guest in the room")
	}
	rows := kickAudits(t)
	if len(rows) != 1 {
		t.Fatalf("room-kick audit rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.Actor != "dev-owner" || !strings.HasPrefix(r.Target, "player:") {
		t.Fatalf("audit actor %q target %q, want dev-owner and player:<id>", r.Actor, r.Target)
	}
	for _, want := range []string{`"role":"gm"`, `"kicked":"13"`, `"requester":"12"`, `"host":"11"`} {
		if !strings.Contains(r.Detail, want) {
			t.Fatalf("audit detail %s lacks %s", r.Detail, want)
		}
	}
}

// TestPartyOfficialKickFromGuest: an official account may do the same, and its audit row has role official and the
// identity as actor.
func TestPartyOfficialKickFromGuest(t *testing.T) {
	h := gmKickFixture(t)
	a, _, _, d, _, f := gmKickParty(t, h)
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
}

// TestPartyOrdinaryGuestKickIgnored: a guest that is neither on the GM list nor official gets an empty reply and removes
// nobody, and no audit row is written.
func TestPartyOrdinaryGuestKickIgnored(t *testing.T) {
	h := gmKickFixture(t)
	_, _, c, d, _, _ := gmKickParty(t, h)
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

// TestPartyGuestBanishAllIgnored: banishAll (end party) from a GM guest is the host's alone: the party stays.
func TestPartyGuestBanishAllIgnored(t *testing.T) {
	h := gmKickFixture(t)
	a, b, _, _, _, _ := gmKickParty(t, h)
	b.send(4, pbVar(nil, 2, 1))
	b.expect(4, nil)
	for _, p := range []*pc{a, b} {
		for p.drain() {
		}
	}
	h.mu.Lock()
	r := h.rooms[11]
	open := r != nil && len(r.members) == 6
	h.mu.Unlock()
	if !open {
		t.Fatal("a guest's banishAll ended the party")
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("banishAll wrote audit rows: %+v", rows)
	}
}

// TestPartyGMKickProtectedTargets: the host, the requester, another GM-list account and an official account are never
// kicked by a GM guest; nothing is removed and nothing is audited.
func TestPartyGMKickProtectedTargets(t *testing.T) {
	h := gmKickFixture(t)
	a, b, _, _, e, f := gmKickParty(t, h)
	b.send(4, pbVar(pbVar(pbVar(pbVar(nil, 1, 11), 1, 12), 1, 15), 1, 16))
	b.expect(4, nil)
	for _, p := range []*pc{a, b, e, f} {
		for p.drain() {
		}
	}
	for _, aid := range []uint64{11, 12, 15, 16} {
		if !roomHas(h, 11, aid) {
			t.Fatalf("protected aid %d was removed", aid)
		}
	}
	if rows := kickAudits(t); len(rows) != 0 {
		t.Fatalf("protected kicks wrote audit rows: %+v", rows)
	}
}

// TestPartyHostKickUnchangedWithGMs: the host's own kick still removes a GM-list guest.
func TestPartyHostKickUnchangedWithGMs(t *testing.T) {
	h := gmKickFixture(t)
	a, b, _, _, _, _ := gmKickParty(t, h)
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
