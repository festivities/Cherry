package lpn

import (
	"bytes"
	"io"
	"log"
	"testing"
	"time"

	"cherry/internal/testutil"
)

func partyLoginExpect(t *testing.T, h *partyHub, aid uint64, sid byte, want []byte) *pc {
	t.Helper()
	c := newSqClient(t, &squareRoom{}, sid)
	p := &pc{c, &roomPartySession{conn: c.sess.conn, logger: log.New(io.Discard, "", 0), hub: h}}
	p.send(0, loginBody(aid))
	c.expect(0, want)
	t.Cleanup(p.s.close)
	return p
}

func sqReadID(t *testing.T, c *sqClient, want uint16) []byte {
	t.Helper()
	id, body := c.read()
	if id != want {
		t.Fatalf("msgid = %d, want %d (body %x)", id, want, body)
	}
	return body
}

func sqLoginResult(t *testing.T, c *sqClient, aid uint64) uint64 {
	t.Helper()
	c.send(0, loginBody(aid))
	body := sqReadID(t, c, 0)
	res, ok := protobufUintField(body, 1)
	if !ok {
		t.Fatalf("login reply missing result: %x", body)
	}
	return res
}

func sqSelfPos(t *testing.T, roster []byte, aid uint64) (x, y, d uint64) {
	t.Helper()
	var found bool
	pbScan(roster, func(f, _ uint64, b []byte) {
		if f != 2 || b == nil {
			return
		}
		id, _ := protobufUintField(b, 1)
		if id != aid {
			return
		}
		pos, ok, _ := pbBytesField(b, 3)
		if !ok {
			return
		}
		x, _ = protobufUintField(pos, 1)
		y, _ = protobufUintField(pos, 2)
		d, _ = protobufUintField(pos, 5)
		found = true
	})
	if !found {
		t.Fatalf("aid %d not found in roster %x", aid, roster)
	}
	return x, y, d
}

func TestSquareReservationResumeAndSeatHold(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 11, 12, 13, 14, 15, 16))
	useRoomCap(t, 2)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rooms := &squareRooms{now: func() time.Time { return now }}

	// Players 11 and 12 fill room 1 (cap=2); players 13 and 14 fill room 2. Player 14 walks to (3120, 2140, dir=3).
	joinCity := func(aid uint64, sid byte) *sqClient {
		c := newSqClientIn(t, rooms, sid)
		if got := sqLoginResult(t, c, aid); got != squareLoginResult {
			t.Fatalf("aid %d login = %d, want %d", aid, got, squareLoginResult)
		}
		c.send(2, pbVar(nil, 1, squareCityThemeID))
		sqReadID(t, c, 6)
		c.send(5, nil)
		sqReadID(t, c, 8)
		return c
	}

	a1 := joinCity(11, 1)
	a2 := joinCity(12, 2)
	a1.read() // adduser of 12
	sqReadID(t, a1, 26)
	sqReadID(t, a2, 26)
	b1 := joinCity(13, 3)
	b2 := joinCity(14, 4)
	b1.read() // adduser of 14
	sqReadID(t, b1, 26)
	sqReadID(t, b2, 26)
	if b2.sess.roomNo != 2 {
		t.Fatalf("b2 roomNo = %d, want 2", b2.sess.roomNo)
	}
	b2.send(6, pbLen(nil, 1, squarePositionInfo(3120, 2140, 3)))
	b1.read() // move of 14

	// Unexpected disconnect of player 14 reserves their seat in room 2 (1 live + 1 hold = 2/2 full).
	b2.sess.close()
	b1.read() // deluser of 14

	// Newcomer 15 cannot steal player 14's reserved seat in room 2 (room 1 is also 2/2) -> overflows to room 3.
	c := joinCity(15, 5)
	if c.sess.roomNo != 3 {
		t.Fatalf("c roomNo = %d, want 3 (room 2 must stay held for aid 14)", c.sess.roomNo)
	}

	// Player 11 leaves room 1 so room 1 now has a free seat, proving resume targets room 2 specifically.
	a1.send(4, nil)
	sqReadID(t, a1, 4)
	a2.read() // deluser of 11

	// Player 14 reconnects within 3 minutes: rc_login_res returns 131074 (both initial check and ReqResumeSquare).
	now = now.Add(2 * time.Minute)
	b2r := newSqClientIn(t, rooms, 6)
	if got := sqLoginResult(t, b2r, 14); got != squareLoginResume {
		t.Fatalf("b2r first login = %d, want %d", got, squareLoginResume)
	}
	if got := sqLoginResult(t, b2r, 14); got != squareLoginResume {
		t.Fatalf("b2r ReqResumeSquare login = %d, want %d", got, squareLoginResume)
	}

	// Tap YES -> cr_room_enter_resume_req (3) -> rc_room_enter_res (6), then cr5 joins room 2 at saved position.
	b2r.send(3, pbVar(nil, 1, 1))
	enterBody := sqReadID(t, b2r, 6)
	if got, _ := protobufUintField(enterBody, 1); got != squareEnterResult {
		t.Fatalf("resume enter result = %d, want %d", got, squareEnterResult)
	}
	if got, _ := protobufUintField(enterBody, 4); got != squareCityThemeID {
		t.Fatalf("resume enter theme = %d, want %d", got, squareCityThemeID)
	}
	if _, hasCode := protobufUintField(enterBody, 3); hasCode {
		t.Fatalf("public room resume unexpectedly set SquareCode: %x", enterBody)
	}

	b2r.send(5, nil)
	roster := sqReadID(t, b2r, 8)
	sqReadID(t, b2r, 26)
	b1.read() // adduser of 14 back in room 2
	sqReadID(t, b1, 26)
	if b2r.sess.roomNo != 2 {
		t.Fatalf("b2r resumed into room %d, want 2", b2r.sess.roomNo)
	}
	gx, gy, gd := sqSelfPos(t, roster, 14)
	if gx != 3120 || gy != 2140 || gd != 3 {
		t.Fatalf("resumed pos = (%d,%d,%d), want (3120,2140,3)", gx, gy, gd)
	}

	// Reservation was consumed on relaystart; explicit exit does not re-create it.
	b2r.send(4, nil)
	sqReadID(t, b2r, 4)
	b3 := newSqClientIn(t, rooms, 7)
	if got := sqLoginResult(t, b3, 14); got != squareLoginResult {
		t.Fatalf("after explicit exit login = %d, want %d", got, squareLoginResult)
	}
	_ = a2
}

func TestSquareReservationSecretRoomAndDecline(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 21))

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rooms := &squareRooms{now: func() time.Time { return now }}

	// Enter secret code room [5032] of LINE City, move, then drop unexpectedly.
	a := newSqClientIn(t, rooms, 1)
	sqLoginResult(t, a, 21)
	a.send(2, pbVar(pbVar(nil, 1, squareCityThemeID), 2, 5032))
	sqReadID(t, a, 6)
	a.send(5, nil)
	sqReadID(t, a, 8)
	a.send(6, pbLen(nil, 1, squarePositionInfo(4200, 1800, 2)))
	a.sess.close()

	// Secret room stays alive while reserved.
	if exists, _ := rooms.roomStateFor(squareCityThemeID, 21, 5032, 30, true); !exists {
		t.Fatal("secret room 5032 pruned while reservation still active")
	}

	// Reconnect and resume: SquareCode 5032 is preserved.
	a2 := newSqClientIn(t, rooms, 2)
	if got := sqLoginResult(t, a2, 21); got != squareLoginResume {
		t.Fatalf("a2 login = %d, want %d", got, squareLoginResume)
	}
	a2.send(3, nil)
	enterBody := sqReadID(t, a2, 6)
	if got, _ := protobufUintField(enterBody, 1); got != squareEnterResult {
		t.Fatalf("secret resume result = %d, want %d", got, squareEnterResult)
	}
	if code, _ := protobufUintField(enterBody, 3); code != 5032 {
		t.Fatalf("secret resume SquareCode = %d, want 5032", code)
	}
	a2.send(5, nil)
	roster := sqReadID(t, a2, 8)
	if !a2.sess.roomSecret || a2.sess.roomNo != 5032 {
		t.Fatalf("a2 room = secret:%v no:%d, want secret:true no:5032", a2.sess.roomSecret, a2.sess.roomNo)
	}
	if gx, gy, gd := sqSelfPos(t, roster, 21); gx != 4200 || gy != 1800 || gd != 2 {
		t.Fatalf("secret resumed pos = (%d,%d,%d), want (4200,1800,2)", gx, gy, gd)
	}

	// Drop again, reconnect, and tap NO (cr_room_exit_req msgid 4): clears reservation and prunes empty secret room.
	a2.sess.close()
	a3 := newSqClientIn(t, rooms, 3)
	if got := sqLoginResult(t, a3, 21); got != squareLoginResume {
		t.Fatalf("a3 login = %d, want %d", got, squareLoginResume)
	}
	a3.send(4, nil)
	sqReadID(t, a3, 4)
	if exists, _ := rooms.roomStateFor(squareCityThemeID, 21, 5032, 30, true); exists {
		t.Fatal("secret room 5032 still exists after NO decline")
	}
	a4 := newSqClientIn(t, rooms, 4)
	if got := sqLoginResult(t, a4, 21); got != squareLoginResult {
		t.Fatalf("after NO login = %d, want %d", got, squareLoginResult)
	}
}

func TestSquareReservationExpiryAndCloseAid(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 31, 32))

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rooms := &squareRooms{now: func() time.Time { return now }}

	a := newSqClientIn(t, rooms, 1)
	sqLoginResult(t, a, 31)
	a.send(2, pbVar(nil, 1, squareCityThemeID))
	sqReadID(t, a, 6)
	a.send(5, nil)
	sqReadID(t, a, 8)
	a.sess.close()

	// Still valid at 2m59s.
	now = now.Add(squareReserveTTL - time.Second)
	a2 := newSqClientIn(t, rooms, 2)
	if got := sqLoginResult(t, a2, 31); got != squareLoginResume {
		t.Fatalf("at 2m59s login = %d, want %d", got, squareLoginResume)
	}

	// Expired at 3m00s: login returns normal 131073, stale cr3 returns unavailable (196630), room pruned.
	now = now.Add(time.Second)
	a3 := newSqClientIn(t, rooms, 3)
	if got := sqLoginResult(t, a3, 31); got != squareLoginResult {
		t.Fatalf("at 3m00s login = %d, want %d", got, squareLoginResult)
	}
	a3.send(3, nil)
	if got, _ := protobufUintField(sqReadID(t, a3, 6), 1); got != squareEnterUnavailable {
		t.Fatalf("expired resume result = %d, want %d", got, squareEnterUnavailable)
	}
	if exists, _ := rooms.roomStateFor(squareCityThemeID, 31, 1, 30, false); exists {
		t.Fatal("expired public room 1 not pruned")
	}

	// Administrative disconnect (noReserve = true, as set by CloseAid) must not create a reservation.
	b := newSqClientIn(t, rooms, 4)
	sqLoginResult(t, b, 32)
	b.send(2, pbVar(nil, 1, squareCityThemeID))
	sqReadID(t, b, 6)
	b.send(5, nil)
	sqReadID(t, b, 8)
	b.sess.conn.noReserve.Store(true)
	b.sess.close()

	b2 := newSqClientIn(t, rooms, 5)
	if got := sqLoginResult(t, b2, 32); got != squareLoginResult {
		t.Fatalf("after noReserve close login = %d, want %d", got, squareLoginResult)
	}
}

func TestRoomPartyReservationResumeAndFloor(t *testing.T) {
	h := partySetup(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	a := partyLogin(t, h, 11, 1)
	b := partyLogin(t, h, 12, 2)
	a.enterHost(11)
	a.start(pbVar(nil, 1, 5))
	a.read() // floor roster

	b.enter(11)
	b.read()
	b.start(pbVar(nil, 1, 9))
	b.read() // room adduser of host
	b.read() // floor roster
	a.read() // room adduser of guest
	a.read() // floor adduser of guest

	// Guest moves up to floor 2 and walks to a custom position.
	b.send(24, pbVar(nil, 1, 2))
	b.expect(28, pbVar(pbVar(nil, 1, 0), 2, 2))
	b.send(25, pbLen(pbVar(nil, 1, 2), 2, pbVar(nil, 1, 9)))
	b.read() // floor roster on 2F
	a.read() // floor deluser on 1F
	a.read() // leave floor 1 notice
	a.read() // enter floor 2 notice
	customMove := pbVar(pbVar(pbVar(pbVar(pbVar(pbVar(nil, 1, 520), 2, 260), 3, 520), 4, 260), 5, 3), 6, 1)
	b.send(8, pbLen(nil, 1, customMove))

	// Guest disconnects unexpectedly (e.g. notification drawer).
	b.s.close()
	a.expect(2, []byte{0x08, 12, 0x10, 0})

	// Guest reconnects within 3 minutes -> rc_login_res Result = 1 (partyLoginResume).
	now = now.Add(time.Minute)
	b2 := partyLoginExpect(t, h, 12, 3, pbVar(nil, 1, partyLoginResume))

	// Client in scene 303 auto-sends cr_room_enter_resume_req (2) -> Result = 6 + FormerFloor = 2.
	b2.send(2, pbVar(nil, 1, 4))
	b2.expect(5, partyEnterResumeBody(11, 2))

	// Relaystart on floor 2 restores customMove.
	b2.send(5, pbVar(pbLen(nil, 1, pbVar(nil, 1, 9)), 2, 2))
	b2.read() // idx6 room roster
	b2.read() // idx1 host chat info
	id, floorBody := b2.read()
	if id != 29 {
		t.Fatalf("expected floor roster idx29, got %d", id)
	}
	if !bytes.Contains(floorBody, customMove) {
		t.Fatalf("resumed floor roster did not restore saved move: %x", floorBody)
	}
	a.read() // idx1 guest rejoined

	// Guest declines from Garden (cr_room_exit_req msgid 3 after disconnect): clears reservation.
	b2.s.close()
	a.expect(2, []byte{0x08, 12, 0x10, 0})
	b3 := partyLoginExpect(t, h, 12, 4, pbVar(nil, 1, partyLoginResume))
	b3.send(3, nil)
	b3.expect(3, nil)
	b3.s.close()

	b4 := partyLogin(t, h, 12, 5) // Result = 0 (normal login, reservation cleared)
	_ = b4

	// Host disconnects alone: room stays alive for 3 minutes and host resumes with MyroomExist=1.
	a.s.close()
	h.mu.Lock()
	_, alive := h.rooms[11]
	h.mu.Unlock()
	if !alive {
		t.Fatal("host room deleted while host reservation still active")
	}

	a2 := partyLoginExpect(t, h, 11, 6, pbVar(pbVar(pbVar(nil, 1, partyLoginResume), 2, 1), 3, partyStatusTimeout))
	a2.send(2, pbVar(nil, 1, 4))
	a2.expect(5, partyEnterResumeBody(11, 1))
	a2.expect(23, statusBody)
	a2.start(pbVar(nil, 1, 5))
	a2.read() // floor roster

	// Expiry after 3 minutes drops reservation and prunes empty room.
	a2.s.close()
	now = now.Add(partyReserveTTL)
	a3 := partyLogin(t, h, 11, 7) // expects Result = 0 (no resume, no MyroomExist)
	_ = a3
	h.mu.Lock()
	_, stillThere := h.rooms[11]
	h.mu.Unlock()
	if stillThere {
		t.Fatal("expired empty host room not pruned")
	}
}

func TestRoomPartyReservationClearedOnExplodeAndBanish(t *testing.T) {
	h := partySetup(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }

	a := partyLogin(t, h, 11, 1)
	b := partyLogin(t, h, 12, 2)
	a.enterHost(11)
	a.start(pbVar(nil, 1, 5))
	a.read()
	b.enter(11)
	b.read()
	b.start(pbVar(nil, 1, 9))
	b.read()
	b.read()
	a.read()
	a.read()

	// Guest disconnects -> reserved; host kicks guest -> reservation cleared.
	b.s.close()
	a.expect(2, []byte{0x08, 12, 0x10, 0})
	a.expect(31, []byte{0x08, 12})
	a.send(4, pbVar(nil, 1, 12)) // banish aid 12
	a.expect(4, nil)
	b2 := partyLogin(t, h, 12, 3) // Result = 0 (reservation cleared by banish)
	_ = b2

	// Re-invite guest, guest joins and disconnects, then host ends party (Explode=true).
	a.send(7, pbVar(nil, 1, 12))
	a.expect(7, pbVar(nil, 1, 12))
	a.expect(23, statusBody)
	b2.read() // invite push
	b2.enter(11)
	b2.read()
	b2.start(pbVar(nil, 1, 9))
	b2.read()
	b2.read()
	a.read()
	a.read()
	b2.s.close()
	a.expect(2, []byte{0x08, 12, 0x10, 0})
	a.expect(31, []byte{0x08, 12})

	a.send(4, pbVar(nil, 2, 1)) // Explode=true
	a.expect(4, nil)
	a.expect(23, partyStatusEndedBody())
	a.read()                      // deluser EXIT_REASON=2
	b3 := partyLogin(t, h, 12, 4) // Result = 0 (reservation cleared by explode)
	_ = b3
}

func TestCircleReservationResumeAndExpiry(t *testing.T) {
	cirScene(t)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rooms := &circleRooms{now: func() time.Time { return now }}
	chats := &circleChats{}

	m := newCirClient(t, rooms, chats, 1103, 1)
	m.joined()

	// Walk to (1200, 900, dir=4) and drop unexpectedly.
	m.send(circleCsPlayerMove, pbLen(nil, 1, squarePositionInfo(1200, 900, 4)))
	m.sess.close()

	// Reconnect within 3 minutes -> sc_login_res returns circleLoginResume (131074).
	now = now.Add(time.Minute)
	m2 := newCirClient(t, rooms, chats, 1103, 2)
	m2.send(circleCsLogin, cirLoginBody(1103))
	m2.expect(circleRcLogin, pbVar(nil, 1, circleLoginResume))
	m2.send(circleCsRoomEnterResume, pbVar(nil, 1, 1))
	enterBody := m2.expectID(circleRcRoomEnter)
	if got, _ := protobufUintField(enterBody, 1); got != circleEnterResult {
		t.Fatalf("circle resume enter result = %d, want %d", got, circleEnterResult)
	}
	roster := m2.relay()
	if gx, gy, gd := sqSelfPos(t, roster, 1103); gx != 1200 || gy != 900 || gd != 4 {
		t.Fatalf("circle resumed pos = (%d,%d,%d), want (1200,900,4)", gx, gy, gd)
	}

	// Explicit exit (cs_room_exit_req) does NOT create a reservation.
	m2.send(circleCsRoomExit, nil)
	m2.expect(circleRcRoomExit, nil)
	readFullDeadline(t, m2.peer, 22)
	m3 := newCirClient(t, rooms, chats, 1103, 3)
	m3.joined()

	// Disconnect unexpectedly, then let the 3-minute TTL expire.
	m3.sess.close()
	now = now.Add(circleReserveTTL)
	m4 := newCirClient(t, rooms, chats, 1103, 4)
	m4.joined()

	// Disconnect unexpectedly, then leader fires member -> reservation cleared.
	m4.sess.close()
	leader := newCirClient(t, rooms, chats, 1101, 5)
	leader.login()
	leader.send(circleCsFire, pbVar(nil, 1, 1103))
	leader.expectID(circleRcFire)

	m5 := newCirClient(t, rooms, chats, 1103, 6)
	m5.login()
}
