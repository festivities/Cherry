package lpn

import (
	"log"
	"math"
	"math/rand/v2"
	"time"
)

// LINE Stadium soccer ball (SQUARE agent 7; static RE %TEMP%\opencode\cherry\soccer-20261129\soccer-spec.md).
// The ball is an _SQInteriorNpc with NpcIndex 0x3010002 (50397186) in rc_room_enter_res.NpcList:
// NaWorldManager::AddNPCInfoList (0x18ff780) sends msg 12271 -> _InitSoccerball_2_0 (0x18720a8), which
// creates NaWorldSoccer / NaWorldSoccerBall at the NPC's PositionInfo (game px) with no map host object.
// Kicks arrive as cr_soccer_kickball (31), broadcast as rc_soccer_notify_kickball (34) to the whole room,
// and respawn at centre via rc_notify_teleport (22) after a goal.
//
// Pitch geometry (map 1511241826 worldcup.mworld, 180x180 tiles, [S] from msector + artsitem footprints):
//   - Pitch lines RUTD000J9 / RUTD000JA / corner flags RUGO001R6: tiles x = 89..124, y = 83..130.
//   - Centre circle RUTD000JC (12x12 at (101,101)): geometric centre (106.5, 106.5) -> px (7200, 2920).
//   - Upper-right goal (y <= 83, net RUGO001QJ/QK/QL at x 103..110, y 79..80): goal mouth x = 103..110, net (106.5, 81).
//   - Lower-left goal (y >= 130, net RUGO001QM/QN at x 103..110, y 131): goal mouth x = 103..110, net (106.5, 132).
//
// Angle convention ([S] SbActor::SearchDir4 0x2b1ea2c + NaWorldManager::_SendKickBall_2_0 0x18fcac4):
// standard math polar angles in Cocos2d-x game px (0 deg = +X, counter-clockwise, dx = cos, dy = sin).
// Physics (kick distances, speed, bounce damping, goal respawn delay, proximity cap) are Cherry-made.
const (
	squareStadiumThemeID     = 18
	squareStadiumMapFileName = "1511241826"
	squareStadiumSize        = 180

	squareSoccerBallNpcIndex = 0x3010002 // 50397186: _InitSoccerball_2_0 trigger
	squareSoccerBallSerial   = 18        // Cherry-made NPC serial (unique across Square NPCs)

	squareSoccerKickReq    = 31 // cr_soccer_kickball
	squareSoccerKickNotify = 34 // rc_soccer_notify_kickball
	squareSoccerTeleport   = 22 // rc_notify_teleport (ball respawn)

	// Valid KickType values accepted by NaWorldManager::_ReceiveKickBall_2_0 (0x18dafbc).
	// Never send a value outside {0,1,2,3,4,10,11,12}: any other triggers CCMessageBox("[ERR] iKick Type").
	squareSoccerKickNormal = 2 // kick action 125, normal bounce
	squareSoccerKickStrong = 3 // kick action 127, strong bounce
	squareSoccerKickGoal   = 4 // kick action 127, sets goal flag (+93 -> msg 12385 -> _SoccerGoalEvent_2_0)

	squareSoccerPitchMinX = 89.5
	squareSoccerPitchMaxX = 123.5
	squareSoccerPitchMinY = 83.0
	squareSoccerPitchMaxY = 130.0
	squareSoccerGoalMinX  = 102.5 // goal posts at x = 103..110 (+0.5 tile generosity on each post)
	squareSoccerGoalMaxX  = 110.5
	squareSoccerNetMinX   = 104.0
	squareSoccerNetMaxX   = 109.0
	squareSoccerNetTopY   = 81.0  // inside upper-right net (px Y > 3000)
	squareSoccerNetBotY   = 132.0 // inside lower-left net (px Y < 3000)

	squareSoccerCenterTileX = 106.5
	squareSoccerCenterTileY = 106.5
	squareSoccerCenterPX    = 7200 // tileFloatPx(180, 106.5, 106.5)
	squareSoccerCenterPY    = 2920

	squareSoccerKickMaxDistPx = 320.0 // generous proximity check around the client's +-102 px touch box
	squareSoccerMinDistPx     = 420.0
	squareSoccerMaxDistPx     = 680.0
	squareSoccerStrongDistPx  = 560.0
	squareSoccerSpeedPxPerSec = 550.0
	squareSoccerAnimTimeMs    = 400
	squareSoccerMinSegMs      = 180
	squareSoccerMaxBounces    = 3
)

var (
	soccerNow         = time.Now
	soccerRespawnWait = func(flight time.Duration) time.Duration {
		return flight + 2500*time.Millisecond
	}
	soccerKickDist = func() float64 {
		return squareSoccerMinDistPx + rand.Float64()*(squareSoccerMaxDistPx-squareSoccerMinDistPx)
	}
)

// squareSoccerBall holds the per-room ball position and flight/respawn state for a LINE Stadium room.
// Guarded by squareRoom.mu.
type squareSoccerBall struct {
	px, py      uint64
	movingUntil time.Time
	gen         uint64
	respawn     *time.Timer
}

// soccerBallLocked returns the room's ball state, initialising it at centre on first use. Caller holds r.mu.
func (r *squareRoom) soccerBallLocked() *squareSoccerBall {
	if r.soccer == nil {
		r.soccer = &squareSoccerBall{px: squareSoccerCenterPX, py: squareSoccerCenterPY}
	}
	return r.soccer
}

// stopSoccerLocked cancels any pending post-goal respawn timer when a room is emptied. Caller holds r.mu.
func (r *squareRoom) stopSoccerLocked() {
	if r.soccer == nil {
		return
	}
	r.soccer.gen++
	if r.soccer.respawn != nil {
		r.soccer.respawn.Stop()
		r.soccer.respawn = nil
	}
}

// squareStadiumNpcList is rc_room_enter_res.NpcList (field 2) of LINE Stadium: the soccer ball NPC at (px, py).
func squareStadiumNpcList(px, py uint64) []byte {
	npc := squareInteriorNpc(squareSoccerBallSerial, squareSoccerBallNpcIndex, 0, px, py)
	return pbLen(nil, 1, pbLen(nil, 2, npc))
}

// tileFloatPx converts continuous map tile coordinates (tx, ty) on an n-tile map to game px.
func tileFloatPx(n float64, tx, ty float64) (uint64, uint64) {
	px := math.Round(40.0 * (tx - ty + n))
	py := math.Round(20.0 * (2.0*n - 1.0 - tx - ty))
	if px < 0 {
		px = 0
	}
	if py < 0 {
		py = 0
	}
	return uint64(px), uint64(py)
}

// pxToTileFloat is the exact inverse of tileFloatPx on an n-tile map.
func pxToTileFloat(n float64, px, py uint64) (tx, ty float64) {
	u := float64(px)/40.0 - n
	v := 2.0*n - 1.0 - float64(py)/20.0
	return (u + v) / 2.0, (v - u) / 2.0
}

type soccerPoint struct {
	x, y uint64
	ms   uint32
}

type soccerShot struct {
	points         []soccerPoint
	endX, endY     uint64
	goalTarget     uint64 // 0 none, 1 upper goal (y <= 83), 2 lower goal (y >= 130)
	kickType       uint64 // 2 normal, 3 strong, 4 goal
	ballMovingTime uint64 // ms (accounts for SetProperty's 1.6x bounce on the final segment)
}

// computeSoccerShot simulates a kick from (startPX, startPY) in polar pixel direction deg (0 = +X, CCW)
// over distPx game pixels on LINE Stadium's pitch, bouncing off touchlines/non-goal endlines and scoring
// when the ball crosses either goal mouth (x in [102.5, 110.5] at y = 83 or y = 130).
func computeSoccerShot(startPX, startPY uint64, deg int64, distPx float64) soccerShot {
	tx, ty := pxToTileFloat(squareStadiumSize, startPX, startPY)
	tx = min(max(tx, squareSoccerPitchMinX), squareSoccerPitchMaxX)
	ty = min(max(ty, squareSoccerPitchMinY), squareSoccerPitchMaxY)

	normDeg := ((deg % 360) + 360) % 360
	rad := float64(normDeg) * math.Pi / 180.0
	ux, uy := math.Cos(rad), math.Sin(rad)
	// Convert unit pixel vector (ux, uy) into continuous tile-space velocity.
	vtx := (ux/40.0 - uy/20.0) / 2.0
	vty := (-uy/20.0 - ux/40.0) / 2.0

	rem := distPx
	curX, curY := startPX, startPY
	var pts []soccerPoint
	var goalTarget uint64

	for bounces := 0; bounces <= squareSoccerMaxBounces && rem > 1.0; bounces++ {
		stepPx := math.Hypot(40.0*(vtx-vty), -20.0*(vtx+vty))
		if stepPx < 1e-6 {
			break
		}
		tMax := rem / stepPx

		const eps = 1e-6
		tHit := tMax
		hitEdge := 0 // 1: minX, 2: maxX, 3: minY (goal 1), 4: maxY (goal 2)
		if vtx < -eps {
			if t := (squareSoccerPitchMinX - tx) / vtx; t >= 0 && t < tHit {
				tHit, hitEdge = t, 1
			}
		} else if vtx > eps {
			if t := (squareSoccerPitchMaxX - tx) / vtx; t >= 0 && t < tHit {
				tHit, hitEdge = t, 2
			}
		}
		if vty < -eps {
			if t := (squareSoccerPitchMinY - ty) / vty; t >= 0 && t < tHit {
				tHit, hitEdge = t, 3
			}
		} else if vty > eps {
			if t := (squareSoccerPitchMaxY - ty) / vty; t >= 0 && t < tHit {
				tHit, hitEdge = t, 4
			}
		}

		if hitEdge == 0 {
			tx += tMax * vtx
			ty += tMax * vty
			px, py := tileFloatPx(squareStadiumSize, tx, ty)
			segDist := math.Hypot(float64(px)-float64(curX), float64(py)-float64(curY))
			pts = append(pts, soccerPoint{x: px, y: py, ms: soccerSegMs(segDist)})
			curX, curY = px, py
			break
		}

		hx := tx + tHit*vtx
		hy := ty + tHit*vty
		rem -= tHit * stepPx

		// Goal mouth check on the two endlines.
		if (hitEdge == 3 || hitEdge == 4) && hx >= squareSoccerGoalMinX && hx <= squareSoccerGoalMaxX {
			netX := min(max(hx, squareSoccerNetMinX), squareSoccerNetMaxX)
			netY := squareSoccerNetTopY
			goalTarget = 1
			if hitEdge == 4 {
				netY = squareSoccerNetBotY
				goalTarget = 2
			}
			px, py := tileFloatPx(squareStadiumSize, netX, netY)
			segDist := math.Hypot(float64(px)-float64(curX), float64(py)-float64(curY))
			pts = append(pts, soccerPoint{x: px, y: py, ms: soccerSegMs(segDist)})
			curX, curY = px, py
			break
		}

		// Non-goal wall bounce: record waypoint if we moved meaningfully, then reflect.
		px, py := tileFloatPx(squareStadiumSize, hx, hy)
		segDist := math.Hypot(float64(px)-float64(curX), float64(py)-float64(curY))
		if segDist >= 10.0 {
			pts = append(pts, soccerPoint{x: px, y: py, ms: soccerSegMs(segDist)})
			curX, curY = px, py
		}
		tx, ty = hx, hy
		switch hitEdge {
		case 1:
			tx = squareSoccerPitchMinX
			vtx = -vtx
		case 2:
			tx = squareSoccerPitchMaxX
			vtx = -vtx
		case 3:
			ty = squareSoccerPitchMinY
			vty = -vty
		case 4:
			ty = squareSoccerPitchMaxY
			vty = -vty
		}
		rem *= 0.75
		if rem < 30.0 {
			break
		}
	}

	if len(pts) == 0 {
		px, py := tileFloatPx(squareStadiumSize, tx, ty)
		pts = append(pts, soccerPoint{x: px, y: py, ms: squareSoccerMinSegMs})
		curX, curY = px, py
	}

	var totalMs uint64
	for i, pt := range pts {
		if i == len(pts)-1 {
			// NaWorldSoccerBall::SetProperty (0x1e06198) + PattenInit case 2 runs 3 bounces: 0.7 + 0.45 + 0.45 = 1.6x.
			totalMs += uint64(math.Round(float64(pt.ms) * 1.6))
		} else {
			totalMs += uint64(pt.ms)
		}
	}

	kickType := uint64(squareSoccerKickNormal)
	if goalTarget != 0 {
		kickType = squareSoccerKickGoal
	} else if distPx >= squareSoccerStrongDistPx {
		kickType = squareSoccerKickStrong
	}

	return soccerShot{
		points:         pts,
		endX:           curX,
		endY:           curY,
		goalTarget:     goalTarget,
		kickType:       kickType,
		ballMovingTime: totalMs,
	}
}

func soccerSegMs(distPx float64) uint32 {
	ms := math.Round(distPx / squareSoccerSpeedPxPerSec * 1000.0)
	if ms < squareSoccerMinSegMs {
		return squareSoccerMinSegMs
	}
	return uint32(ms)
}

// squareSoccerKickNotifyBody encodes rc_soccer_notify_kickball (inbound idx 34).
// Wire schema ([S] SQUARE::rc_soccer_notify_kickball::MergePartialFromCodedStream 0x2412ff0):
//
//	1 Aid (varint64), 2 BallSerial (varint64), 3 BallPos (single SQPos),
//	4 MoveInfo (repeated SQPos, path waypoints), 5 GoalTarget (varint32),
//	6 Speed (varint32), 7 KickType (varint32), 8 AnimationTime (varint32),
//	9 BallMovingTime (repeated uint32, one duration in ms per MoveInfo point).
func squareSoccerKickNotifyBody(aid, startX, startY uint64, shot soccerShot) []byte {
	body := pbVar(nil, 1, aid)
	body = pbVar(body, 2, squareSoccerBallSerial)
	body = pbLen(body, 3, pbVar(pbVar(nil, 1, startX), 2, startY))
	for _, pt := range shot.points {
		body = pbLen(body, 4, pbVar(pbVar(nil, 1, pt.x), 2, pt.y))
	}
	body = pbVar(body, 5, shot.goalTarget)
	body = pbVar(body, 6, uint64(squareSoccerSpeedPxPerSec))
	body = pbVar(body, 7, shot.kickType)
	body = pbVar(body, 8, squareSoccerAnimTimeMs)
	for _, pt := range shot.points {
		body = pbVar(body, 9, uint64(pt.ms))
	}
	return body
}

// squareSoccerTeleportBody encodes rc_notify_teleport (inbound idx 22) for a ball respawn.
func squareSoccerTeleportBody(x, y uint64) []byte {
	body := pbVar(nil, 1, squareSoccerBallSerial)
	body = pbVar(body, 2, 0) // ActorType
	body = pbVar(body, 3, x)
	return pbVar(body, 4, y)
}

// handleSoccerKick answers cr_soccer_kickball (outbound idx 31) in LINE Stadium.
func (s *squareSession) handleSoccerKick(data []byte) error {
	var serial, dirRaw uint64
	var posX, posY uint64
	var hasPos bool
	ok := pbScan(data, func(f, v uint64, d []byte) {
		switch f {
		case 1:
			serial = v
		case 2:
			if d != nil {
				pbScan(d, func(pf, pv uint64, _ []byte) {
					switch pf {
					case 1:
						posX, hasPos = pv, true
					case 2:
						posY, hasPos = pv, true
					}
				})
			}
		case 3:
			dirRaw = v
		}
	})
	if !ok || serial != squareSoccerBallSerial {
		s.logger.Printf("SQUARE soccer kick ignored aid=%d serial=%d ok=%v", s.aid, serial, ok)
		return nil
	}

	now := soccerNow()
	room := s.room
	room.mu.Lock()
	ball := room.soccerBallLocked()
	if now.Before(ball.movingUntil) {
		room.mu.Unlock()
		return nil
	}
	kickerX, kickerY := s.player.x, s.player.y
	if hasPos {
		kickerX, kickerY = posX, posY
	}
	if math.Hypot(float64(kickerX)-float64(ball.px), float64(kickerY)-float64(ball.py)) > squareSoccerKickMaxDistPx {
		room.mu.Unlock()
		s.logger.Printf("SQUARE soccer kick too far aid=%d kicker=(%d,%d) ball=(%d,%d)", s.aid, kickerX, kickerY, ball.px, ball.py)
		return nil
	}

	startX, startY := ball.px, ball.py
	shot := computeSoccerShot(startX, startY, int64(int32(dirRaw)), soccerKickDist())
	flightDur := time.Duration(squareSoccerAnimTimeMs+shot.ballMovingTime) * time.Millisecond
	ball.px, ball.py = shot.endX, shot.endY
	ball.gen++
	gen := ball.gen
	if ball.respawn != nil {
		ball.respawn.Stop()
		ball.respawn = nil
	}
	var respawnWait time.Duration
	if shot.goalTarget != 0 {
		respawnWait = soccerRespawnWait(flightDur)
		ball.movingUntil = now.Add(respawnWait)
	} else {
		ball.movingUntil = now.Add(flightDur)
	}
	room.mu.Unlock()

	s.logger.Printf("SQUARE soccer kick aid=%d room=%d dir=%d type=%d goal=%d pts=%d to=(%d,%d)",
		s.aid, room.number, int32(dirRaw), shot.kickType, shot.goalTarget, len(shot.points), shot.endX, shot.endY)
	room.broadcast(s.logger, nil, squareSoccerKickNotify, squareSoccerKickNotifyBody(s.aid, startX, startY, shot))

	// Schedule post-goal respawn AFTER broadcasting the kick so rc_notify_teleport can never race ahead of rc_soccer_notify_kickball.
	if shot.goalTarget != 0 {
		logger := s.logger
		room.mu.Lock()
		if room.soccer != nil && room.soccer.gen == gen && len(room.players) > 0 {
			room.soccer.respawn = time.AfterFunc(respawnWait, func() {
				room.respawnSoccerBall(logger, gen)
			})
		}
		room.mu.Unlock()
	}
	return nil
}

// respawnSoccerBall resets the room's ball to centre and broadcasts rc_notify_teleport (22) if gen is still current
// and players remain in the room.
func (r *squareRoom) respawnSoccerBall(logger *log.Logger, gen uint64) {
	r.mu.Lock()
	if r.soccer == nil || r.soccer.gen != gen || len(r.players) == 0 {
		r.mu.Unlock()
		return
	}
	r.soccer.px, r.soccer.py = squareSoccerCenterPX, squareSoccerCenterPY
	r.soccer.movingUntil = time.Time{}
	r.soccer.respawn = nil
	r.mu.Unlock()

	logger.Printf("SQUARE soccer respawn room=%d to=(%d,%d)", r.number, squareSoccerCenterPX, squareSoccerCenterPY)
	r.broadcast(logger, nil, squareSoccerTeleport, squareSoccerTeleportBody(squareSoccerCenterPX, squareSoccerCenterPY))
}
