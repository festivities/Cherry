package lpn

import (
	"strings"
	"sync"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/economy"
	"cherry/internal/opdata"
	"cherry/internal/testutil"
)

func freezeCountdownNow(t *testing.T, initial time.Time) func(time.Time) {
	t.Helper()
	var mu sync.Mutex
	cur := initial
	get := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	oldEcon := economy.NowFunc
	oldCD := countdownNow
	economy.NowFunc = get
	countdownNow = get
	t.Cleanup(func() {
		economy.NowFunc = oldEcon
		countdownNow = oldCD
	})
	return func(next time.Time) {
		mu.Lock()
		cur = next
		mu.Unlock()
	}
}

func fastCountdownTick(t *testing.T) {
	t.Helper()
	old := countdownTickEvery
	countdownTickEvery = 10 * time.Millisecond
	t.Cleanup(func() { countdownTickEvery = old })
}

func decodeCountdownNpcValues(t *testing.T, npc []byte) (serial, npcIndex, interiorID, tellusID uint64, values []uint64) {
	t.Helper()
	serial = squareUint(t, npc, 1)
	interior := squareNested(t, npc, 2)
	npcIndex = squareUint(t, squareNested(t, interior, 1), 1)
	interiorID = squareUint(t, interior, 5)
	tellusID = squareUint(t, npc, 25)
	if !pbScan(npc, func(f, v uint64, _ []byte) {
		if f == 26 {
			values = append(values, v)
		}
	}) {
		t.Fatalf("malformed countdown NPC: %x", npc)
	}
	return serial, npcIndex, interiorID, tellusID, values
}

func decodeEventNotify(t *testing.T, body []byte) (eventType uint64, sound string) {
	t.Helper()
	if !pbScan(body, func(f, v uint64, d []byte) {
		switch f {
		case 1:
			eventType = v
		case 2:
			sound = string(d)
		}
	}) {
		t.Fatalf("malformed event notify: %x", body)
	}
	return eventType, sound
}

// TestCountdownValidation verifies data/countdown.json decodes cleanly and bad operator edits are refused.
func TestCountdownValidation(t *testing.T) {
	if _, err := opdata.Decode(data.CountdownJSON, checkCountdown); err != nil {
		t.Fatalf("embedded countdown.json refused: %v", err)
	}
	if !opdata.IsHot("countdown.json") {
		t.Fatal("countdown.json should be hot-reloadable")
	}
	base := string(data.CountdownJSON)
	for name, bad := range map[string]string{
		"empty maps":        strings.Replace(base, `["1912269000", "2212209000"]`, `[]`, 1),
		"path in map":       strings.Replace(base, `"1912269000"`, `"../1912269000"`, 1),
		"hours over 99":     strings.Replace(base, `"countdown_hours": 96`, `"countdown_hours": 100`, 1),
		"hours zero":        strings.Replace(base, `"countdown_hours": 96`, `"countdown_hours": 0`, 1),
		"lead under 11":     strings.Replace(base, `"lead_sec": 15`, `"lead_sec": 10`, 1),
		"firework under 8":  strings.Replace(base, `"firework_sec": 12`, `"firework_sec": 7`, 1),
		"empty sound":       strings.Replace(base, `"fx_happynewyear.ogg"`, `""`, 1),
		"bad override date": strings.Replace(base, `"override_target_utc": ""`, `"override_target_utc": "not-a-date"`, 1),
		"wrong origin":      strings.Replace(base, `"origin": "mixed"`, `"origin": "cherry"`, 1),
	} {
		if _, err := opdata.Decode([]byte(bad), checkCountdown); err == nil {
			t.Fatalf("%s accepted: %s", name, bad)
		}
	}
	// Valid RFC3339 override_target_utc is accepted and parsed.
	okOverride := strings.Replace(base, `"override_target_utc": ""`, `"override_target_utc": "2027-01-01T05:00:00Z"`, 1)
	cfg, err := opdata.Decode([]byte(okOverride), checkCountdown)
	if err != nil {
		t.Fatalf("valid override refused: %v", err)
	}
	want := time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC)
	if got := cfg.TargetTime(time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)); !got.Equal(want) {
		t.Fatalf("override TargetTime = %v, want %v", got, want)
	}
}

// TestCountdownTargetAndSchedule verifies auto-yearly Jan 1 05:00 UTC targeting, 4 city midnights, and status phases.
func TestCountdownTargetAndSchedule(t *testing.T) {
	cfg := ActiveCountdown()
	want2027 := time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC)
	for _, ts := range []time.Time{
		time.Date(2026, time.December, 27, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC),
		time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2027, time.January, 5, 20, 0, 0, 0, time.UTC),
	} {
		if got := cfg.TargetTime(ts); !got.Equal(want2027) {
			t.Fatalf("TargetTime(%v) = %v, want %v", ts, got, want2027)
		}
	}
	// Verify all 4 client timezone midnights: Tokyo +9, Taipei +8, Bangkok +7, New York -5.
	mids := cfg.TimezoneMidnights(want2027)
	wantMids := [4]time.Time{
		time.Date(2026, time.December, 31, 15, 0, 0, 0, time.UTC), // Tokyo 00:00 JST
		time.Date(2026, time.December, 31, 16, 0, 0, 0, time.UTC), // Taipei 00:00 UTC+8
		time.Date(2026, time.December, 31, 17, 0, 0, 0, time.UTC), // Bangkok 00:00 UTC+7
		time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC),    // New York 00:00 EST
	}
	for i := range wantMids {
		if !mids[i].Equal(wantMids[i]) {
			t.Fatalf("tz[%d] midnight = %v, want %v", i, mids[i], wantMids[i])
		}
	}

	// Status transitions: 0 before target-96h, 1 during [target-96h, target+12s), 2 at/after target+12s.
	cases := []struct {
		at   time.Time
		want uint64
	}{
		{want2027.Add(-96*time.Hour - time.Second), squareCountdownStatusBefore},
		{want2027.Add(-96 * time.Hour), squareCountdownStatusActive},
		{want2027.Add(-14 * time.Hour), squareCountdownStatusActive}, // Tokyo midnight
		{want2027.Add(11 * time.Second), squareCountdownStatusActive},
		{want2027.Add(12 * time.Second), squareCountdownStatusHappy},
	}
	for _, tc := range cases {
		if got, _ := cfg.StatusAt(tc.at); got != tc.want {
			t.Fatalf("StatusAt(%v) = %d, want %d", tc.at, got, tc.want)
		}
	}
}

// TestCountdownNpcWireAndMapGating verifies rc_room_enter_res appends the countdown NPC on 1912269000 only,
// with exact TellusEventID=1 and 4 TellusEventValue fields, and omits it on non-countdown map 2401039000.
func TestCountdownNpcWireAndMapGating(t *testing.T) {
	now := time.Date(2026, time.December, 31, 14, 0, 0, 0, time.UTC)
	freezeCountdownNow(t, now)
	rs := &squareRooms{}

	plain := rs.npcList(Square{Theme: squareCityThemeID, Map: "2401039000"}, 1, false)
	if n := len(squareRepeated(t, plain, 1)); n != 2 {
		t.Fatalf("2401039000 NPC count = %d, want 2 (no countdown billboard)", n)
	}

	ny := rs.npcList(Square{Theme: squareCityThemeID, Map: "1912269000"}, 1, false)
	if n := len(squareRepeated(t, ny, 1)); n != 3 {
		t.Fatalf("1912269000 NPC count = %d, want 3 (race + Ride Shop + countdown)", n)
	}
	npc := squareFirstInteriorNpc(t, ny, 2)
	serial, npcIndex, interiorID, tellusID, vals := decodeCountdownNpcValues(t, npc)
	wantTarget := uint64(time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC).Unix())
	if serial != squareCountdownNpcSerial || npcIndex != squareCountdownNpcIndex || interiorID != squareCountdownInteriorID || tellusID != squareCountdownTellusEvent {
		t.Fatalf("countdown NPC header = serial:%d idx:%#x interior:%d tellus:%d", serial, npcIndex, interiorID, tellusID)
	}
	if len(vals) != 4 || vals[0] != squareCountdownStatusActive || vals[1] != uint64(now.Unix()) || vals[2] != 0 || vals[3] != wantTarget {
		t.Fatalf("TellusEventValue = %v, want [1 %d 0 %d]", vals, now.Unix(), wantTarget)
	}
}

// TestCountdownFullLifecycle drives a LINE City New Year room through status 0 -> 1, all 4 timezone midnights
// (Tokyo, Taipei, Bangkok, New York), late joiners in countdown and fireworks, status 1 -> 2, and clean goroutine stop.
func TestCountdownFullLifecycle(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 7101, 7102, 7103))
	fastCountdownTick(t)
	target := time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC)
	setNow := freezeCountdownNow(t, target.Add(-96*time.Hour-time.Minute)) // status 0 on Dec 28 04:59 UTC (game day 12-28 -> map 1912269000)

	rooms := &squareRooms{}
	a := newSqClientIn(t, rooms, 1)
	a.joinTheme(7101, squareCityThemeID)
	if a.sess.square.Map != "1912269000" {
		t.Fatalf("joined map = %s, want 1912269000", a.sess.square.Map)
	}
	room := a.sess.room
	room.mu.Lock()
	sc := room.countdown
	room.mu.Unlock()
	if sc == nil {
		t.Fatal("countdown scheduler did not start on LINE City 1912269000")
	}

	// 1. Cross target - 96h -> status 0 -> 1 broadcast via rc_notify_npc_update (44).
	tOpen := target.Add(-96 * time.Hour)
	setNow(tOpen)
	id, body := a.read()
	if id != squareRcNotifyNpcUpdate {
		t.Fatalf("status 0->1 msgid = %d, want %d", id, squareRcNotifyNpcUpdate)
	}
	_, _, _, _, vals := decodeCountdownNpcValues(t, squareFirstInteriorNpc(t, body, 0))
	if len(vals) != 4 || vals[0] != squareCountdownStatusActive || vals[3] != uint64(target.Unix()) {
		t.Fatalf("status 0->1 values = %v", vals)
	}

	// 2. Drive all 4 timezone midnights: Tokyo, Taipei, Bangkok, New York.
	mids := ActiveCountdown().TimezoneMidnights(target)
	for i, mid := range mids {
		// Enter countdown window [mid - 15s, mid): BeginEvent(9, fx_happynewyear.ogg).
		setNow(mid.Add(-15 * time.Second))
		id, body = a.read()
		if id != squareRcNotifyBeginEvent {
			t.Fatalf("tz[%d] begin msgid = %d, want %d", i, id, squareRcNotifyBeginEvent)
		}
		ev, snd := decodeEventNotify(t, body)
		if ev != squareEventCountDown || snd != "fx_happynewyear.ogg" {
			t.Fatalf("tz[%d] begin = (%d, %q), want (9, fx_happynewyear.ogg)", i, ev, snd)
		}

		// Late joiner during Tokyo countdown gets BeginEvent(9) right after relaystart (+ highfive).
		var b *sqClient
		if i == 0 {
			setNow(mid.Add(-5 * time.Second))
			b = newSqClientIn(t, rooms, 2)
			b.joinTheme(7102, squareCityThemeID)
			// Drain adduser broadcast on a.
			if aid, _ := a.read(); aid != 2 {
				t.Fatalf("adduser on a = %d, want 2", aid)
			}
			if hid, _ := a.read(); hid != squareRcHighFiveTargetList {
				t.Fatalf("highfive on a = %d, want %d", hid, squareRcHighFiveTargetList)
			}
			// Late joiner b receives BeginEvent(9) right after relaystart/highfive.
			bid, bbody := b.read()
			if bid != squareRcNotifyBeginEvent {
				t.Fatalf("late countdown joiner msgid = %d, want %d", bid, squareRcNotifyBeginEvent)
			}
			if bev, bsnd := decodeEventNotify(t, bbody); bev != squareEventCountDown || bsnd != "fx_happynewyear.ogg" {
				t.Fatalf("late countdown joiner = (%d, %q)", bev, bsnd)
			}
		}

		// Enter fireworks window [mid, mid + 12s): no extra BeginEvent for existing players; late joiner during Taipei gets BeginEvent(4).
		setNow(mid.Add(2 * time.Second))
		var c *sqClient
		if i == 1 {
			// Wait a tick so scheduler advances phase[1] -> fireworks before c joins.
			time.Sleep(30 * time.Millisecond)
			c = newSqClientIn(t, rooms, 3)
			c.joinTheme(7103, squareCityThemeID)
			if aid, _ := a.read(); aid != 2 {
				t.Fatalf("adduser on a = %d, want 2", aid)
			}
			if hid, _ := a.read(); hid != squareRcHighFiveTargetList {
				t.Fatalf("highfive on a = %d, want %d", hid, squareRcHighFiveTargetList)
			}
			cid, cbody := c.read()
			if cid != squareRcNotifyBeginEvent {
				t.Fatalf("late firework joiner msgid = %d, want %d", cid, squareRcNotifyBeginEvent)
			}
			if cev, csnd := decodeEventNotify(t, cbody); cev != squareEventFireworkNewYear || csnd != "fx_happynewyear.ogg" {
				t.Fatalf("late firework joiner = (%d, %q)", cev, csnd)
			}
		}

		// Finish fireworks at mid + 12s: EndEvent(9) + EndEvent(4) broadcast to everyone in the room.
		setNow(mid.Add(12 * time.Second))
		expectEnd := func(cl *sqClient, who string) {
			for _, wantEv := range []uint64{squareEventCountDown, squareEventFireworkNewYear} {
				eid, ebody := cl.read()
				if eid != squareRcNotifyEndEvent {
					t.Fatalf("tz[%d] %s end msgid = %d, want %d", i, who, eid, squareRcNotifyEndEvent)
				}
				if ev, snd := decodeEventNotify(t, ebody); ev != wantEv || snd != "fx_happynewyear.ogg" {
					t.Fatalf("tz[%d] %s end = (%d, %q), want (%d, fx_happynewyear.ogg)", i, who, ev, snd, wantEv)
				}
			}
		}
		expectEnd(a, "a")
		if b != nil {
			expectEnd(b, "b")
			b.send(4, nil)
			b.expect(4, pbVar(nil, 1, 0))
			if did, _ := a.read(); did != 3 {
				t.Fatalf("deluser b on a = %d, want 3", did)
			}
		}
		if c != nil {
			expectEnd(c, "c")
			c.send(4, nil)
			c.expect(4, pbVar(nil, 1, 0))
			if did, _ := a.read(); did != 3 {
				t.Fatalf("deluser c on a = %d, want 3", did)
			}
		}
	}

	// 3. Right after New York's fireworks end, status transitions 1 -> 2 ("HAPPY NEW YEAR!" flashing board).
	id, body = a.read()
	if id != squareRcNotifyNpcUpdate {
		t.Fatalf("status 1->2 msgid = %d, want %d", id, squareRcNotifyNpcUpdate)
	}
	_, _, _, _, vals = decodeCountdownNpcValues(t, squareFirstInteriorNpc(t, body, 0))
	if len(vals) != 4 || vals[0] != squareCountdownStatusHappy || vals[3] != uint64(target.Unix()) {
		t.Fatalf("status 1->2 values = %v", vals)
	}

	// 4. Leaving stops the countdown goroutine cleanly with no leak.
	a.send(4, nil)
	a.expect(4, pbVar(nil, 1, 0))
	select {
	case <-sc.done:
	case <-time.After(time.Second):
		t.Fatal("countdown goroutine did not stop when room emptied")
	}
}
