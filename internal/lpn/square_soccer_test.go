package lpn

import (
	"math"
	"testing"
	"time"

	"cherry/internal/testutil"
)

func soccerKickBody(serial, px, py uint64, dir uint64) []byte {
	b := pbVar(nil, 1, serial)
	b = pbLen(b, 2, pbVar(pbVar(nil, 1, px), 2, py))
	return pbVar(b, 3, dir)
}

type decodedKickNotify struct {
	aid, serial, goalTarget, speed, kickType, animTime uint64
	ballX, ballY                                       uint64
	ballPosCount                                       int
	pts                                                [][2]uint64
	moveMs                                             []uint64
}

func decodeKickNotify(t *testing.T, body []byte) decodedKickNotify {
	t.Helper()
	var out decodedKickNotify
	ok := pbScan(body, func(f, v uint64, d []byte) {
		switch f {
		case 1:
			out.aid = v
		case 2:
			out.serial = v
		case 3:
			if d == nil {
				t.Fatalf("field 3 BallPos must be length-delimited SQPos")
			}
			out.ballPosCount++
			pbScan(d, func(pf, pv uint64, _ []byte) {
				if pf == 1 {
					out.ballX = pv
				} else if pf == 2 {
					out.ballY = pv
				}
			})
		case 4:
			if d == nil {
				t.Fatalf("field 4 MoveInfo must be length-delimited SQPos")
			}
			var x, y uint64
			pbScan(d, func(pf, pv uint64, _ []byte) {
				if pf == 1 {
					x = pv
				} else if pf == 2 {
					y = pv
				}
			})
			out.pts = append(out.pts, [2]uint64{x, y})
		case 5:
			out.goalTarget = v
		case 6:
			out.speed = v
		case 7:
			out.kickType = v
		case 8:
			out.animTime = v
		case 9:
			out.moveMs = append(out.moveMs, v)
		}
	})
	if !ok {
		t.Fatalf("malformed rc_soccer_notify_kickball: %x", body)
	}
	return out
}

func TestSquareSoccerTilePxRoundTrip(t *testing.T) {
	px, py := tileFloatPx(squareStadiumSize, squareSoccerCenterTileX, squareSoccerCenterTileY)
	if px != squareSoccerCenterPX || py != squareSoccerCenterPY {
		t.Fatalf("centre = (%d,%d), want (%d,%d)", px, py, squareSoccerCenterPX, squareSoccerCenterPY)
	}
	for _, pt := range [][2]float64{
		{106.5, 106.5},
		{89.5, 83.0},
		{123.5, 130.0},
		{106.5, 81.0},
		{106.5, 132.0},
	} {
		x, y := tileFloatPx(squareStadiumSize, pt[0], pt[1])
		tx, ty := pxToTileFloat(squareStadiumSize, x, y)
		if math.Abs(tx-pt[0]) > 0.05 || math.Abs(ty-pt[1]) > 0.05 {
			t.Fatalf("round-trip %v -> (%d,%d) -> (%.2f,%.2f)", pt, x, y, tx, ty)
		}
	}
	// Upper goal must have Y > 3000 and lower goal Y < 3000 (matching EndSuperShootAni 0x1df3f3c).
	_, topY := tileFloatPx(squareStadiumSize, 106.5, squareSoccerNetTopY)
	_, botY := tileFloatPx(squareStadiumSize, 106.5, squareSoccerNetBotY)
	if topY <= 3000 || botY >= 3000 {
		t.Fatalf("goal net Ys: top=%d (want >3000), bot=%d (want <3000)", topY, botY)
	}
}

func TestSquareSoccerPolarDirectionsAndBounce(t *testing.T) {
	// Standard polar convention [S]: 0 deg = +X, 90 deg = +Y, 180 deg = -X, 270 deg = -Y.
	s0 := computeSoccerShot(squareSoccerCenterPX, squareSoccerCenterPY, 0, 450)
	if s0.endX <= squareSoccerCenterPX || math.Abs(float64(s0.endY)-squareSoccerCenterPY) > 5 {
		t.Fatalf("dir 0 shot = (%d,%d), want +X", s0.endX, s0.endY)
	}
	if s0.kickType != squareSoccerKickNormal || s0.goalTarget != 0 {
		t.Fatalf("dir 0 shot type=%d goal=%d, want normal/0", s0.kickType, s0.goalTarget)
	}

	s90 := computeSoccerShot(squareSoccerCenterPX, squareSoccerCenterPY, 90, 600)
	if s90.endY <= squareSoccerCenterPY || math.Abs(float64(s90.endX)-squareSoccerCenterPX) > 5 {
		t.Fatalf("dir 90 shot = (%d,%d), want +Y", s90.endX, s90.endY)
	}
	if s90.kickType != squareSoccerKickStrong {
		t.Fatalf("dir 90 strong shot type=%d, want %d", s90.kickType, squareSoccerKickStrong)
	}

	// Kick from near touchline tx=90.5 straight toward tx=89.5 (dir 153 deg = -tx) -> must bounce back onto pitch.
	startX, startY := tileFloatPx(squareStadiumSize, 90.5, 106.5)
	sb := computeSoccerShot(startX, startY, 153, 500)
	if len(sb.points) < 2 {
		t.Fatalf("touchline bounce points = %d, want >= 2", len(sb.points))
	}
	endTx, endTy := pxToTileFloat(squareStadiumSize, sb.endX, sb.endY)
	if endTx < squareSoccerPitchMinX-0.1 || endTx > squareSoccerPitchMaxX+0.1 || endTy < squareSoccerPitchMinY-0.1 || endTy > squareSoccerPitchMaxY+0.1 {
		t.Fatalf("bounce ended outside pitch: tile (%.2f,%.2f)", endTx, endTy)
	}
}

func TestSquareSoccerGoalsBothEnds(t *testing.T) {
	// Upper-right goal: from tile (106.5, 88) kicked at ~27 deg (decreasing ty -> upper goal y=83).
	upX, upY := tileFloatPx(squareStadiumSize, 106.5, 88.0)
	up := computeSoccerShot(upX, upY, 27, 500)
	if up.goalTarget != 1 || up.kickType != squareSoccerKickGoal {
		t.Fatalf("upper goal shot = goal %d type %d, want 1/%d", up.goalTarget, up.kickType, squareSoccerKickGoal)
	}
	if up.endY <= 3000 {
		t.Fatalf("upper goal net Y = %d, want > 3000", up.endY)
	}

	// Lower-left goal: from tile (106.5, 125) kicked at ~207 deg (increasing ty -> lower goal y=130).
	loX, loY := tileFloatPx(squareStadiumSize, 106.5, 125.0)
	lo := computeSoccerShot(loX, loY, 207, 500)
	if lo.goalTarget != 2 || lo.kickType != squareSoccerKickGoal {
		t.Fatalf("lower goal shot = goal %d type %d, want 2/%d", lo.goalTarget, lo.kickType, squareSoccerKickGoal)
	}
	if lo.endY >= 3000 {
		t.Fatalf("lower goal net Y = %d, want < 3000", lo.endY)
	}

	// Non-goal endline shot (tx=95, ty=86 -> hits y=83 outside goal mouth 102.5..110.5): must bounce, not score.
	missX, missY := tileFloatPx(squareStadiumSize, 95.0, 86.0)
	miss := computeSoccerShot(missX, missY, 27, 500)
	if miss.goalTarget != 0 || miss.kickType == squareSoccerKickGoal {
		t.Fatalf("off-target endline shot scored: goal=%d type=%d", miss.goalTarget, miss.kickType)
	}
}

func TestSquareSoccerMultiplayerKickLateJoinAndRespawn(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 11, 22, 33))

	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	origNow, origDist, origWait := soccerNow, soccerKickDist, soccerRespawnWait
	soccerNow = func() time.Time { return now }
	soccerKickDist = func() float64 { return 500 }
	soccerRespawnWait = func(time.Duration) time.Duration { return 30 * time.Millisecond }
	t.Cleanup(func() {
		soccerNow, soccerKickDist, soccerRespawnWait = origNow, origDist, origWait
	})

	rooms := &squareRooms{}
	a := newSqClientIn(t, rooms, 1)
	b := newSqClientIn(t, rooms, 2)

	// Enter LINE Stadium: verify NpcList carries ball NPC 0x3010002 at centre.
	a.send(0, loginBody(11))
	a.read()
	a.send(2, pbVar(nil, 1, squareStadiumThemeID))
	id, enterA := a.read()
	if id != 6 || !a.checkEnter(enterA, squareStadiumThemeID, squareStadiumMapFileName) {
		t.Fatalf("enter A = %d/%x", id, enterA)
	}
	ballNpc := squareFirstInteriorNpc(t, squareNested(t, enterA, 2), 0)
	if got := squareUint(t, ballNpc, 1); got != squareSoccerBallSerial {
		t.Fatalf("ball serial = %d, want %d", got, squareSoccerBallSerial)
	}
	if got := squareUint(t, squareNested(t, squareNested(t, ballNpc, 2), 1), 1); got != squareSoccerBallNpcIndex {
		t.Fatalf("ball NpcIndex = %#x, want %#x", got, squareSoccerBallNpcIndex)
	}
	if squareUint(t, ballNpc, 10) != squareSoccerCenterPX || squareUint(t, ballNpc, 11) != squareSoccerCenterPY {
		t.Fatalf("initial ball px = (%d,%d)", squareUint(t, ballNpc, 10), squareUint(t, ballNpc, 11))
	}
	a.send(5, nil)
	a.read() // relaystart

	b.joinTheme(22, squareStadiumThemeID)
	a.read() // adduser 22
	a.expect(squareRcHighFiveTargetList, squareHighFiveTargetList([]uint64{22}))

	// Kick from too far away is ignored.
	a.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, 1000, 1000, 0))
	a.none()
	b.none()

	// Wrong serial is ignored.
	a.send(squareSoccerKickReq, soccerKickBody(999, squareSoccerCenterPX, squareSoccerCenterPY, 0))
	a.none()

	// Valid normal kick near ball -> broadcast rc 34 to both A and B.
	a.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, squareSoccerCenterPX+20, squareSoccerCenterPY, 27))
	idA, bodyA := a.read()
	idB, bodyB := b.read()
	if idA != squareSoccerKickNotify || idB != squareSoccerKickNotify {
		t.Fatalf("kick notify msgids = %d, %d; want %d", idA, idB, squareSoccerKickNotify)
	}
	kick := decodeKickNotify(t, bodyA)
	if kick.aid != 11 || kick.serial != squareSoccerBallSerial || kick.kickType != squareSoccerKickNormal || kick.goalTarget != 0 {
		t.Fatalf("kick = %+v", kick)
	}
	if kick.ballPosCount != 1 || kick.ballX != squareSoccerCenterPX || kick.ballY != squareSoccerCenterPY {
		t.Fatalf("kick BallPos = count %d (%d,%d), want 1 (%d,%d)", kick.ballPosCount, kick.ballX, kick.ballY, squareSoccerCenterPX, squareSoccerCenterPY)
	}
	if len(kick.pts) == 0 || len(kick.pts) != len(kick.moveMs) || string(bodyA) != string(bodyB) {
		t.Fatalf("kick pts/move mismatch: %+v", kick)
	}
	newX, newY := kick.pts[len(kick.pts)-1][0], kick.pts[len(kick.pts)-1][1]

	// Second kick while ball is still moving is ignored.
	a.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, newX, newY, 27))
	a.none()
	b.none()

	// Late joiner C sees the ball at its updated position (newX, newY) in NpcList.
	c := newSqClientIn(t, rooms, 3)
	c.send(0, loginBody(33))
	c.read()
	c.send(2, pbVar(nil, 1, squareStadiumThemeID))
	_, enterC := c.read()
	npcC := squareFirstInteriorNpc(t, squareNested(t, enterC, 2), 0)
	if squareUint(t, npcC, 10) != newX || squareUint(t, npcC, 11) != newY {
		t.Fatalf("late joiner ball px = (%d,%d), want (%d,%d)", squareUint(t, npcC, 10), squareUint(t, npcC, 11), newX, newY)
	}

	// Advance clock past flight duration, move ball close to upper goal, and kick a GOAL -> triggers rc 22 teleport respawn.
	now = now.Add(5 * time.Second)
	a.sess.room.mu.Lock()
	goalStartX, goalStartY := tileFloatPx(squareStadiumSize, 106.5, 87.0)
	a.sess.room.soccer.px, a.sess.room.soccer.py = goalStartX, goalStartY
	a.sess.room.mu.Unlock()

	b.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, goalStartX, goalStartY, 27))
	idA, bodyA = a.read()
	idB, _ = b.read()
	if idA != squareSoccerKickNotify || idB != squareSoccerKickNotify {
		t.Fatalf("goal notify msgids = %d, %d", idA, idB)
	}
	goal := decodeKickNotify(t, bodyA)
	if goal.aid != 22 || goal.kickType != squareSoccerKickGoal || goal.goalTarget != 1 {
		t.Fatalf("goal = %+v, want aid 22 type 4 goalTarget 1", goal)
	}

	// Respawn timer fires -> both A and B receive rc_notify_teleport (22) to centre.
	idA, tpA := a.read()
	idB, tpB := b.read()
	if idA != squareSoccerTeleport || idB != squareSoccerTeleport || string(tpA) != string(tpB) {
		t.Fatalf("respawn = %d/%x, %d/%x", idA, tpA, idB, tpB)
	}
	if squareUint(t, tpA, 1) != squareSoccerBallSerial || squareUint(t, tpA, 3) != squareSoccerCenterPX || squareUint(t, tpA, 4) != squareSoccerCenterPY {
		t.Fatalf("respawn payload = %x", tpA)
	}

	// After respawn, the ball is back at centre and kickable again.
	a.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, squareSoccerCenterPX, squareSoccerCenterPY, 0))
	if id, _ := a.read(); id != squareSoccerKickNotify {
		t.Fatalf("post-respawn kick msgid = %d", id)
	}
	b.read()
}

func TestSquareSoccerGatedOutsideStadiumAndSeparateSecretRoom(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 11, 22))
	rooms := &squareRooms{}

	// Kick in LINE City or Treasure Island is refused (no broadcast).
	for _, theme := range []uint64{squareCityThemeID, squareThemeID, 3} {
		c := newSqClientIn(t, rooms, byte(theme))
		c.joinTheme(11, theme)
		c.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, squareSoccerCenterPX, squareSoccerCenterPY, 0))
		c.none()
	}

	// Public room 1 and secret room 0042 have independent balls.
	origDist := soccerKickDist
	soccerKickDist = func() float64 { return 480 }
	t.Cleanup(func() { soccerKickDist = origDist })

	pub := newSqClientIn(t, rooms, 10)
	pub.joinTheme(11, squareStadiumThemeID)
	pub.send(squareSoccerKickReq, soccerKickBody(squareSoccerBallSerial, squareSoccerCenterPX, squareSoccerCenterPY, 0))
	pub.read()

	sec := newSqClientIn(t, rooms, 11)
	sec.send(0, loginBody(22))
	sec.read()
	sec.send(2, pbVar(pbVar(nil, 1, squareStadiumThemeID), 2, 42))
	_, enterSec := sec.read()
	npcSec := squareFirstInteriorNpc(t, squareNested(t, enterSec, 2), 0)
	if squareUint(t, npcSec, 10) != squareSoccerCenterPX || squareUint(t, npcSec, 11) != squareSoccerCenterPY {
		t.Fatalf("secret room ball moved by public room: (%d,%d)", squareUint(t, npcSec, 10), squareUint(t, npcSec, 11))
	}
}
