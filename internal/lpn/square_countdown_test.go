package lpn

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/economy"
	"cherry/internal/opdata"
	"cherry/internal/testutil"
)

// Tests run off season whatever today is, so a LINE City joiner gets no countdown frames; the tests below set their own time.
func init() {
	countdownNow = func() time.Time { return time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC) }
}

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

// expectCountdownResync reads the update that sets a running billboard timer: status 0, then 1 with the same time.
func (c *sqClient) expectCountdownResync(now, target time.Time) {
	c.t.Helper()
	id, body := c.read()
	if id != squareRcNotifyNpcUpdate {
		c.t.Fatalf("resync msgid = %d, want %d", id, squareRcNotifyNpcUpdate)
	}
	if n := len(squareRepeated(c.t, body, 1)); n != 2 {
		c.t.Fatalf("resync has %d NPCs, want 2", n)
	}
	for i := range 2 {
		_, _, _, _, vals := decodeCountdownNpcValues(c.t, squareFirstInteriorNpc(c.t, body, i))
		if want := []uint64{uint64(i), uint64(now.Unix()), 0, uint64(target.Unix())}; !slices.Equal(vals, want) {
			c.t.Fatalf("resync NPC %d = %v, want %v", i, vals, want)
		}
	}
}

// expectEvent reads one begin (37) or end (38) event.
func (c *sqClient) expectEvent(msgid uint16, event uint64) {
	c.t.Helper()
	id, body := c.read()
	if id != msgid {
		c.t.Fatalf("event msgid = %d, want %d", id, msgid)
	}
	if ev, snd := decodeEventNotify(c.t, body); ev != event || snd != "fx_happynewyear.ogg" {
		c.t.Fatalf("event %d = (%d, %q), want (%d, fx_happynewyear.ogg)", msgid, ev, snd, event)
	}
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
		"empty maps":           strings.Replace(base, `["1912269000", "2212209000"]`, `[]`, 1),
		"path in map":          strings.Replace(base, `"1912269000"`, `"../1912269000"`, 1),
		"hours over 99":        strings.Replace(base, `"countdown_hours": 96`, `"countdown_hours": 100`, 1),
		"hours zero":           strings.Replace(base, `"countdown_hours": 96`, `"countdown_hours": 0`, 1),
		"lead under 11":        strings.Replace(base, `"lead_sec": 15`, `"lead_sec": 10`, 1),
		"firework under 8":     strings.Replace(base, `"firework_sec": 12`, `"firework_sec": 7`, 1),
		"empty sound":          strings.Replace(base, `"fx_happynewyear.ogg"`, `""`, 1),
		"bad override date":    strings.Replace(base, `"override_target_utc": ""`, `"override_target_utc": "not-a-date"`, 1),
		"wrong origin":         strings.Replace(base, `"origin": "mixed"`, `"origin": "cherry"`, 1),
		"empty listed square":  strings.Replace(base, `"listed_squares": []`, `"listed_squares": [""]`, 1),
		"unknown square name":  strings.Replace(base, `"listed_squares": []`, `"listed_squares": ["Atlantis"]`, 1),
		"unknown theme number": strings.Replace(base, `"listed_squares": []`, `"listed_squares": ["99"]`, 1),
		"duplicate name + id":  strings.Replace(base, `"listed_squares": []`, `"listed_squares": ["LINE City", "1"]`, 1),
		"duplicate accent":     strings.Replace(base, `"listed_squares": []`, `"listed_squares": ["LINE Café", "line cafe"]`, 1),
	} {
		if _, err := opdata.Decode([]byte(bad), checkCountdown); err == nil {
			t.Fatalf("%s accepted: %s", name, bad)
		}
	}
	// Valid listed_squares entries (by name, accent-folded name, or theme id string) are accepted.
	okListed := strings.Replace(base, `"listed_squares": []`, `"listed_squares": ["LINE City", "line cafe", "6"]`, 1)
	if cfg, err := opdata.Decode([]byte(okListed), checkCountdown); err != nil {
		t.Fatalf("valid listed_squares refused: %v", err)
	} else if themes, err := cfg.listedThemes(squaresFile.Get().listed()); err != nil || !themes[squareCityThemeID] || !themes[3] || !themes[squareThemeID] || len(themes) != 3 {
		t.Fatalf("listedThemes = %v, %v, want {1, 3, 6}", themes, err)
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

// TestCountdownNpcWireAndMapGating verifies rc_room_enter_res puts the countdown on the race pole on 1912269000 only,
// with exact TellusEventID=1 and 4 TellusEventValue fields, and omits it on non-countdown map 2401039000. The NPC must be
// one that makes a NaObjectInterior (0x3010035): with any other the client drops the timer when it sorts the map again.
func TestCountdownNpcWireAndMapGating(t *testing.T) {
	now := time.Date(2026, time.December, 31, 14, 0, 0, 0, time.UTC)
	freezeCountdownNow(t, now)
	rs := &squareRooms{}

	plain := rs.npcList(Square{Theme: squareCityThemeID, Map: "2401039000"}, 1, false)
	if n := len(squareRepeated(t, plain, 1)); n != 2 {
		t.Fatalf("2401039000 NPC count = %d, want 2", n)
	}
	if _, found := protobufUintField(squareFirstInteriorNpc(t, plain, 0), 25); found {
		t.Fatal("2401039000 race pole carries the countdown")
	}

	ny := rs.npcList(Square{Theme: squareCityThemeID, Map: "1912269000"}, 1, false)
	if n := len(squareRepeated(t, ny, 1)); n != 2 {
		t.Fatalf("1912269000 NPC count = %d, want 2 (race pole with the countdown, Ride Shop)", n)
	}
	if got := squareUint(t, squareNested(t, squareFirstInteriorNpc(t, ny, 1), 2), 5); got != squareRideShopInteriorID {
		t.Fatalf("second NPC host = %d, want the Ride Point shop", got)
	}
	npc := squareFirstInteriorNpc(t, ny, 0)
	serial, npcIndex, interiorID, tellusID, vals := decodeCountdownNpcValues(t, npc)
	wantTarget := uint64(time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC).Unix())
	if serial != squareRacingNpcSerial || npcIndex != 0x3010035 || interiorID != squareRacingInteriorID || tellusID != 1 {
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
		a.expectCountdownResync(mid.Add(-15*time.Second), target)
		a.expectEvent(squareRcNotifyBeginEvent, squareEventCountDown)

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
			// Late joiner b gets the time after its map load and BeginEvent(9) right after relaystart/highfive.
			b.expectCountdownResync(mid.Add(-5*time.Second), target)
			b.expectEvent(squareRcNotifyBeginEvent, squareEventCountDown)
		}

		// Enter fireworks window [mid, mid + 12s): BeginEvent(4) for everyone; a late joiner during Taipei gets it too.
		setNow(mid.Add(2 * time.Second))
		a.expectEvent(squareRcNotifyBeginEvent, squareEventFireworkNewYear)
		if b != nil {
			b.expectEvent(squareRcNotifyBeginEvent, squareEventFireworkNewYear)
		}
		var c *sqClient
		if i == 1 {
			c = newSqClientIn(t, rooms, 3)
			c.joinTheme(7103, squareCityThemeID)
			if aid, _ := a.read(); aid != 2 {
				t.Fatalf("adduser on a = %d, want 2", aid)
			}
			if hid, _ := a.read(); hid != squareRcHighFiveTargetList {
				t.Fatalf("highfive on a = %d, want %d", hid, squareRcHighFiveTargetList)
			}
			c.expectCountdownResync(mid.Add(2*time.Second), target)
			c.expectEvent(squareRcNotifyBeginEvent, squareEventFireworkNewYear)
		}

		// Finish fireworks at mid + 12s: EndEvent(9) + EndEvent(4) broadcast to everyone in the room.
		setNow(mid.Add(12 * time.Second))
		expectEnd := func(cl *sqClient) {
			cl.expectEvent(squareRcNotifyEndEvent, squareEventCountDown)
			cl.expectEvent(squareRcNotifyEndEvent, squareEventFireworkNewYear)
		}
		expectEnd(a)
		if b != nil {
			expectEnd(b)
			b.send(4, nil)
			b.expect(4, pbVar(nil, 1, 0))
			if did, _ := a.read(); did != 3 {
				t.Fatalf("deluser b on a = %d, want 3", did)
			}
		}
		if c != nil {
			expectEnd(c)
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

// TestCountdownLayerNeverLocksAClient: the countdown layer locks the whole screen until the client's own timer reaches 0,
// so a player who joins in the last seconds, or whose billboard runs to another target, gets no BeginEvent(9).
func TestCountdownLayerNeverLocksAClient(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 7201, 7202))
	fastCountdownTick(t)
	target := time.Date(2027, time.January, 1, 5, 0, 0, 0, time.UTC)
	tokyo := ActiveCountdown().TimezoneMidnights(target)[0]

	// Joined 4 s before Tokyo's midnight: the time, no countdown layer, then the fireworks at 0.
	setNow := freezeCountdownNow(t, tokyo.Add(-4*time.Second))
	late := newSqClientIn(t, &squareRooms{}, 1)
	late.joinTheme(7201, squareCityThemeID)
	late.expectCountdownResync(tokyo.Add(-4*time.Second), target)
	setNow(tokyo)
	late.expectEvent(squareRcNotifyBeginEvent, squareEventFireworkNewYear)

	// A target published while the player is in the room: that client's timer still runs to the old one.
	setNow(tokyo.Add(-time.Hour))
	old := newSqClientIn(t, &squareRooms{}, 2)
	old.joinTheme(7202, squareCityThemeID)
	old.expectCountdownResync(tokyo.Add(-time.Hour), target)
	moved := target.Add(-time.Hour + 14*time.Second) // Tokyo's midnight comes in 14 s
	raw := strings.Replace(string(data.CountdownJSON), `"override_target_utc": ""`, `"override_target_utc": "`+moved.Format(time.RFC3339)+`"`, 1)
	if _, err := opdata.Swap("countdown.json", 1, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(countdownFile.Reset)
	if id, _ := old.read(); id != squareRcNotifyNpcUpdate {
		t.Fatalf("changed target msgid = %d, want %d", id, squareRcNotifyNpcUpdate)
	}
	setNow(tokyo.Add(-time.Hour + 14*time.Second)) // the new target's fireworks
	old.none()
}

// TestCountdownListedSquaresFilter verifies that hot-swapping listed_squares in countdown.json filters
// rc_themelist_res immediately while keeping direct entry and disconnect resume working for hidden Squares.
func TestCountdownListedSquaresFilter(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 7301, 7302))
	t.Cleanup(countdownFile.Reset)

	rooms := &squareRooms{}
	readThemes := func(cl *sqClient) []uint64 {
		cl.send(1, nil)
		id, body := cl.read()
		if id != 1 {
			t.Fatalf("themelist msgid = %d, want 1", id)
		}
		var got []uint64
		for _, raw := range squareRepeated(t, body, 1) {
			got = append(got, squareUint(t, raw, 1))
		}
		return got
	}

	a := newSqClientIn(t, rooms, 1)
	a.send(0, pbVar(pbLen(nil, 1, []byte(testSessionKey)), 2, 7301))
	a.expect(0, pbVar(nil, 1, squareLoginResult))

	// Default: all 20 Squares are listed.
	if got := readThemes(a); len(got) != 20 {
		t.Fatalf("default themelist len = %d, want 20", len(got))
	}

	// Hot-swap to LINE City only.
	cityOnly := strings.Replace(string(data.CountdownJSON), `"listed_squares": []`, `"listed_squares": ["LINE City"]`, 1)
	if _, err := opdata.Swap("countdown.json", 1, []byte(cityOnly)); err != nil {
		t.Fatal(err)
	}
	if got := readThemes(a); !slices.Equal(got, []uint64{squareCityThemeID}) {
		t.Fatalf("city-only themelist = %v, want [%d]", got, squareCityThemeID)
	}

	// Hidden Square (LINE Café, theme 3) can still be entered and resumed without stranding players.
	b := newSqClientIn(t, rooms, 2)
	b.joinTheme(7302, 3)
	if b.sess.square.Theme != 3 {
		t.Fatalf("hidden Square enter theme = %d, want 3", b.sess.square.Theme)
	}
	// Unexpected disconnect reserves theme 3; reconnect resumes it even while theme 3 is hidden in the list.
	b.sess.close()
	b2 := newSqClientIn(t, rooms, 3)
	b2.send(0, pbVar(pbLen(nil, 1, []byte(testSessionKey)), 2, 7302))
	b2.expect(0, pbVar(nil, 1, squareLoginResume))
	b2.send(3, nil)
	id, body := b2.read()
	if id != 6 || squareUint(t, body, 1) != squareEnterResult || squareUint(t, body, 4) != 3 {
		t.Fatalf("resume hidden Square = msgid %d res %d theme %d", id, squareUint(t, body, 1), squareUint(t, body, 4))
	}

	// Hot-swap to multiple Squares (accent-folded name + numeric theme id string) preserves squares.json index order.
	pair := strings.Replace(string(data.CountdownJSON), `"listed_squares": []`, `"listed_squares": ["6", "line cafe"]`, 1)
	if _, err := opdata.Swap("countdown.json", 2, []byte(pair)); err != nil {
		t.Fatal(err)
	}
	if got := readThemes(a); !slices.Equal(got, []uint64{3, squareThemeID}) {
		t.Fatalf("pair themelist = %v, want [3, 6]", got)
	}

	// Hot-swap back to empty restores all 20 Squares immediately.
	if _, err := opdata.Swap("countdown.json", 3, data.CountdownJSON); err != nil {
		t.Fatal(err)
	}
	if got := readThemes(a); len(got) != 20 {
		t.Fatalf("restored themelist len = %d, want 20", len(got))
	}
}

// TestSquaresPublishIsLive: a published squares.json changes the Square list and new enters at once, an open room keeps its
// map, and a Square countdown.json lists cannot be hidden or renamed while it is listed there.
func TestSquaresPublishIsLive(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 7311, 7312, 7313))
	t.Cleanup(squaresFile.Reset)
	rooms := &squareRooms{}
	themes := func() (out []uint64) {
		for _, sq := range listedSquares() {
			out = append(out, sq.Theme)
		}
		return out
	}
	enter := func(aid uint64, sid byte) *sqClient {
		c := newSqClientIn(t, rooms, sid)
		c.joinTheme(aid, 3)
		return c
	}
	swap := func(version int, body string) {
		t.Helper()
		if hot, err := opdata.Swap("squares.json", version, []byte(body)); !hot || err != nil {
			t.Fatalf("Swap = %v, %v", hot, err)
		}
	}
	all := string(data.SquaresJSON)
	own := squaresFile.Get().current(3).Map
	first := enter(7311, 1)

	swap(1, strings.ReplaceAll(all, `"`+own+`"`, `"9912312359"`))
	second := enter(7312, 2)
	if first.sess.square.Map != own || second.sess.square.Map != "9912312359" || first.sess.room == second.sess.room {
		t.Fatalf("maps = %s (open room), %s (newcomer), same room = %v; want %s and the new map in rooms of their own",
			first.sess.square.Map, second.sess.square.Map, first.sess.room == second.sess.room, own)
	}

	var doc map[string]any
	if err := json.Unmarshal(data.SquaresJSON, &doc); err != nil {
		t.Fatal(err)
	}
	for _, e := range doc["squares"].([]any) {
		if sq := e.(map[string]any); sq["theme"] == float64(3) {
			sq["visible"] = false
		}
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	hidden := string(b)
	swap(2, hidden)
	if got := themes(); len(got) != 19 || slices.Contains(got, 3) {
		t.Fatalf("list without theme 3 = %v", got)
	}
	third := newSqClientIn(t, rooms, 3)
	third.send(0, loginBody(7313))
	third.read()
	third.send(2, pbVar(nil, 1, 3))
	if id, body := third.read(); id != 6 || squareUint(t, body, 4) != squareThemeID {
		t.Fatalf("enter of a hidden Square = msgid %d theme %d, want Treasure Island", id, squareUint(t, body, 4))
	}

	listsCafe := strings.Replace(string(data.CountdownJSON), `"listed_squares": []`, `"listed_squares": ["LINE Café"]`, 1)
	if err := opdata.CheckLinks("squares.json", map[string][]byte{"squares.json": []byte(hidden), "countdown.json": []byte(listsCafe)}); err == nil || !strings.Contains(err.Error(), `unknown Square "LINE Café"`) {
		t.Fatalf("hiding a Square countdown.json lists: %v", err)
	}
	if err := opdata.CheckLinks("squares.json", map[string][]byte{"squares.json": []byte(hidden)}); err != nil {
		t.Fatalf("hiding a Square nothing lists: %v", err)
	}
}
