package lpn

import (
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// PLAN 8.6b part 4, target checks: a Garden visit counts only for an owner with an avatar, and a Room Party invitation
// cancel changes only the host's own room.

func TestCreditGardenVisitNeedsAnAvatar(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"viewer": {AccessToken: "viewer", Aid: "21", Name: "Viv"},
		"owner":  {AccessToken: "owner", Aid: "22", Name: "Owe"},
	})
	testutil.UseDatabase(t)
	if creditGardenVisit(21, 999) {
		t.Fatal("a visit to an aid with no account counted")
	}
	if !creditGardenVisit(21, 22) {
		t.Fatal("a visit to an existing avatar did not count")
	}
	// A visit alone never leaves a footprint: the visitor taps the pad for that (garden_footprint.go).
	if !creditGardenVisit(21, 22) {
		t.Fatal("repeat visit returned false")
	}
	snap, ok := store.AccountByAvatarID("22")
	if !ok || snap.GardenStats.Footprints != 0 || snap.GardenStats.TodayVisits != 0 {
		t.Fatalf("owner stats after creditGardenVisit = %+v (ok=%v), want no footprints", snap.GardenStats, ok)
	}
}

// TestPartyInviteCancelNeedsHost: a member who joined another room cannot drop the host's invitations; the host can.
func TestPartyInviteCancelNeedsHost(t *testing.T) {
	h := partySetup(t)
	host := partyLogin(t, h, 11, 1)
	member := partyLogin(t, h, 14, 2)
	h.mu.Lock()
	h.rooms = map[uint64]*partyRoom{11: {host: 11, invited: map[uint64]bool{12: true}}}
	h.mu.Unlock()
	cancel := pbLen(nil, 1, []byte{12})

	// The member's session is bound to the host's room (s.host = 11): its cancel is answered but changes nothing.
	member.s.host = 11
	frame := member.req(18, cancel)
	done := make(chan error, 1)
	go func() { done <- member.s.inviteCancel(frame, cancel) }()
	member.read()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	stillInvited := h.rooms[11].invited[12]
	h.mu.Unlock()
	if !stillInvited {
		t.Fatal("a member of another room cancelled the host's invitation")
	}

	// The host's own cancel (s.host 0: its own room) drops the invitation.
	host.s.host = 0
	frame = host.req(18, cancel)
	go func() { done <- host.s.inviteCancel(frame, cancel) }()
	host.read()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	gone := !h.rooms[11].invited[12]
	h.mu.Unlock()
	if !gone {
		t.Fatal("the host's cancel did not drop the invitation")
	}
}

// TestRawDataLine: the raw "OBS data" line is kept only for frames nothing else logs (2026-11-30 log trim).
func TestRawDataLine(t *testing.T) {
	for _, c := range []struct {
		agent int
		msgid uint16
		want  bool
	}{
		{squareAgent, 6, false}, {roomPartyAgent, 8, false}, // their handlers log unknown requests themselves
		{10, 0, false}, {10, 1, false}, {10, 3, false}, {10, 15, false}, {10, gardenFootprintReq, false}, {10, gardenEnterValidateReq, false},
		{10, 7, true}, // a Garden request Cherry does not answer
		{circleAgent, 1, true}, {treasureAgent, 1, true}, {5, 0, true},
	} {
		if got := rawDataLine(c.agent, c.msgid); got != c.want {
			t.Errorf("rawDataLine(%d, %d) = %v, want %v", c.agent, c.msgid, got, c.want)
		}
	}
}
