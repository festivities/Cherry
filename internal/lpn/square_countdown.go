package lpn

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cherry/data"
	"cherry/internal/opdata"
)

// LINE City New Year countdown (SQUARE agent 7; static RE of libgame.so arm64, 2026-12-31).
//
// Wire protocol and client behavior [S]:
//   - Map pack 1912269000.mworldpack (LINE City global.mworld Dec 2019 revision, 160x160, identical spawn/race/Ride
//     Shop hosts to 2401039000) holds the countdown billboard RUGO002LA (122003358), the Hip-Hop building "HAPPY NEW
//     YEAR!" sign RUGO0040N (122005207), and registers fx_happynewyear.ogg (soundType=1, non-looping) in global.mworld's
//     MpInfoSoundProperty table (required by NaLogicWorldMap::OnPlaySquareSound 0x18867d8).
//   - Countdown NPC: an _SQInteriorNpc in rc_room_enter_res.NpcList (and updated live by rc_notify_npc_update msgid 44,
//     {1: repeated NPCEnum}) with TellusEventID (field 25) = 1 (QuestEvent_HappyNewYearCount) and 4 unpacked varint64
//     TellusEventValue (field 26) entries: [status, currentTime, prevCount(0), targetTime]. The client finds the
//     billboard itself, by the fixed item id 122003358 (Init 0x2263dec). msgid 44 reaches the handler through
//     NaWorldInteriorManager::MsgProc 12552 -> QuestEventInteriorMap::UpdateQuestEventInterior (0x2262f9c).
//   - The fields sit on the race pole's NPC (squareRacingNpc) because its NpcIndex makes a NaObjectInterior. Placing the
//     pole and the Ride Point shop after the map load (PlacedInterior 0x1865de4 -> AddMapObjectByServer) sorts the map
//     again, and MpObjManager::DepthSort (0x2bd50f0) makes every map object anew, so the billboard loses its timer.
//     ActiveQuestEventInterior (0x1865e84) then makes the timer again, but only for the events of NaObjectInterior NPCs.
//     Until 2026-12-31 the event had an NPC of its own with NpcIndex 0x3010005, which makes none: the billboard stayed
//     black, and a later update wrote through the event manager's pointer to the deleted timer.
//   - Status values (QuestEvent_HappyNewYearCount::Active 0x21ca930):
//     0 = looping "3rd_anniversary/02_newyear_display_1" ("Get Ready! New Year's Countdown")
//     1 = live 4-city ticking timers (UIResource/square_event_2016.plist)
//     2 = looping "3rd_anniversary/03_newyear_display_2" (flashing "HAPPY NEW YEAR!")
//   - Timezones hardcoded in NaWorldTimerDisplay (0x1df6c3c, 0x1e52904):
//     [+9 Tokyo/Seoul, +8 Taipei/Beijing, +7 Bangkok, -5 New York].
//     Each city computes remaining = (targetTime - currentTime) - elapsed - 3600*(tz + 5), so targetTime is New York
//     midnight (Jan 1 00:00:00 EST = Jan 1 05:00:00 UTC). Hours are 2 digits (00..99).
//   - elapsed is frame time summed by NaWorldTimerDisplay::update since the billboard was made, which is after the map
//     load, from the currentTime of the enter before it; it also stands still while the app is in the background. So the
//     timer runs late by the load, and the server's EndEvent would cut the show short or come before it. The clock is
//     sent again after the relaystart (ReceiveMapLoadComplete 0x18ffe94 makes the NPCs, then sends it) and before every
//     countdown (squareCountdownResync). targetTime is read only when the billboard is made: after a changed target a
//     player must enter again.
//   - NaCountDownLayer (event 9) covers the screen with an effect, and only the client's own timer reaching 0 takes it
//     away; EndEvent(9) does not. So BeginEvent(9) goes only to a client whose billboard timer runs to the same target
//     (squarePlayer.billboard), and never in the last countdownMinLead. It takes no touches: nothing in this client calls
//     its InitTouchLockButton (0x1df5a08).
//   - Per-timezone celebration sequence (dispatch_tables.tsv: 37 rc_notify_begin_event, 38 rc_notify_end_event):
//     1. At midnight - leadSec (default T-15s): broadcast BeginEvent(EventType=9 NaCountDownEvent, SoundName).
//     Client creates NaCountDownLayer (looping firework_3rd_hny/07_count_bg_ef) and stores SoundName.
//     2. At T-10..T-1: NaWorldTimerDisplay::update automatically fires internal msg 12314(10..1) -> plays voice
//     fx_count_10..01.ogg (dword_2F8BF30 ids 322..313) and firework_3rd_hny/06_count_%02d.
//     3. At T=0: NaWorldTimerDisplay::update fires 12314(0) -> NaCountDownLayer::PlayCountDown(0) (0x1ed687c) hides
//     NaCountDownLayer and locally starts BeginEvent(EventType=4 NaHappyNewyearFireworkEvent, SoundName), which
//     plays firework_3rd_hny/05_firework_2016 (7.80s) and OnPlaySquareSound(SoundName, 1) (8.19s, pauses BGM).
//     The server sends BeginEvent(4) to everyone at T=0 too: a client that has the event ignores it
//     (IsEnableWorldSquareEvent 0x18bf950), one that joined in the last seconds gets its fireworks.
//     4. At midnight + fireworkSec (default T+12s): broadcast EndEvent(9, SoundName) + EndEvent(4, SoundName) so
//     NaFireworkLayer::StopFireWorkAnimaion calls OnPlaySquareSound(SoundName, 0) and restores Square BGM
//     (covering both players who started in countdown and late joiners who received BeginEvent(4) directly).
//     5. After New York's fireworks finish: broadcast rc_notify_npc_update (44) with status = 2.
const (
	squareCountdownTellusEvent = 1 // TLUP::QuestEventType = 1 (QuestEvent_HappyNewYearCount)

	squareCountdownStatusBefore = 0 // "Get Ready! New Year's Countdown"
	squareCountdownStatusActive = 1 // live 4-city countdown timers
	squareCountdownStatusHappy  = 2 // flashing "HAPPY NEW YEAR!"

	squareRcNotifyBeginEvent = 37 // SQUARE::rc_notify_begin_event
	squareRcNotifyEndEvent   = 38 // SQUARE::rc_notify_end_event
	squareRcNotifyNpcUpdate  = 44 // SQUARE::rc_notify_npc_update

	squareEventFireworkNewYear = 4 // NaHappyNewyearFireworkEvent
	squareEventCountDown       = 9 // NaCountDownEvent
)

// countdownTZOffsets matches NaWorldTimerDisplay+304 ([+9 Tokyo, +8 Taipei, +7 Bangkok, -5 New York]).
var countdownTZOffsets = [4]int{9, 8, 7, -5}

// countdownMinLead is the least time left at which a client still gets the countdown layer: a slow first frame after the map
// load may skip its last seconds, and then nothing would take the layer away.
const countdownMinLead = 5 * time.Second

// countdownTickEvery is how often a LINE City countdown room checks for phase/status edges. Tests shorten it.
var (
	countdownTickEvery = 250 * time.Millisecond
	countdownNow       = time.Now
)

// Countdown is data/countdown.json: operator-editable settings for the LINE City New Year countdown
// and hot control over which Squares appear in the Square list (listed_squares).
type Countdown struct {
	opdata.Provenance
	Enabled           bool     `json:"enabled"`
	ListedSquares     []string `json:"listed_squares"`
	Maps              []string `json:"maps"`
	CountdownHours    int      `json:"countdown_hours"`
	LeadSec           int      `json:"lead_sec"`
	FireworkSec       int      `json:"firework_sec"`
	Sound             string   `json:"sound"`
	OverrideTargetUTC string   `json:"override_target_utc,omitempty"`

	overrideTarget time.Time
}

var countdownFile = opdata.NewHot("countdown.json", data.CountdownJSON, checkCountdown, nil)

// ActiveCountdown returns the live countdown configuration.
func ActiveCountdown() *Countdown { return countdownFile.Get() }

func checkCountdown(c *Countdown) error {
	if err := c.CheckOrigin("mixed"); err != nil {
		return err
	}
	if len(c.Maps) == 0 {
		return errors.New("maps must list at least one map folder name")
	}
	for _, m := range c.Maps {
		if m == "" || strings.ContainsAny(m, `/\.`) {
			return fmt.Errorf("maps: %q must be a map folder name", m)
		}
	}
	if c.CountdownHours < 1 || c.CountdownHours > 99 {
		return errors.New("countdown_hours must be 1 to 99 (the billboard displays 2-digit hours)")
	}
	if c.LeadSec < 11 || c.LeadSec > 60 {
		return errors.New("lead_sec must be 11 to 60 (must start before the client's 10-second countdown)")
	}
	if c.FireworkSec < 8 || c.FireworkSec > 60 {
		return errors.New("firework_sec must be 8 to 60 (covers the 7.8s firework animation and 8.2s audio)")
	}
	if strings.TrimSpace(c.Sound) == "" {
		return errors.New("sound must not be empty")
	}
	if s := strings.TrimSpace(c.OverrideTargetUTC); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return fmt.Errorf("override_target_utc must be RFC3339 (e.g. 2027-01-01T05:00:00Z): %w", err)
		}
		c.overrideTarget = t.UTC()
	}
	return countdownFitsSquares(c, squaresFile.Get())
}

// countdownFitsSquares: every listed_squares entry names a visible Square of squares.json, each Square once.
func countdownFitsSquares(c *Countdown, squares *Squares) error {
	_, err := c.listedThemes(squares.listed())
	return err
}

// listedThemes are the themes listed_squares names among the visible Squares (empty: no filter). Both files are hot, so it is
// derived at every use.
func (c *Countdown) listedThemes(visible []Square) (map[uint64]bool, error) {
	themes := make(map[uint64]bool, len(c.ListedSquares))
	for _, raw := range c.ListedSquares {
		s := strings.TrimSpace(raw)
		if s == "" {
			return nil, errors.New(`listed_squares: empty entry (use a Square name like "LINE City" or theme id like "1")`)
		}
		sq, ok := matchListedSquare(s, visible)
		if !ok {
			return nil, fmt.Errorf("listed_squares: unknown Square %q (must match a visible Square name or theme id in squares.json)", raw)
		}
		if themes[sq.Theme] {
			return nil, fmt.Errorf("listed_squares: %q duplicates Square %q (theme %d)", raw, sq.Name, sq.Theme)
		}
		themes[sq.Theme] = true
	}
	return themes, nil
}

// foldSquareName normalizes a Square name for case- and accent-insensitive matching ("LINE Cafe" matches "LINE Café").
func foldSquareName(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "é", "e")
}

func matchListedSquare(s string, listed []Square) (Square, bool) {
	if id, err := strconv.ParseUint(s, 10, 64); err == nil {
		for _, sq := range listed {
			if sq.Theme == id {
				return sq, true
			}
		}
		return Square{}, false
	}
	want := foldSquareName(s)
	for _, sq := range listed {
		if foldSquareName(sq.Name) == want || foldSquareName(sq.ListName) == want {
			return sq, true
		}
	}
	return Square{}, false
}

// listedSquares returns the Squares shown in rc_themelist_res: every visible Square of squares.json, narrowed
// to countdown.json's listed_squares when non-empty. Entering, resuming and invites keep using squaresFile.Get().current()
// so players already in or invited to another Square are never stranded.
func listedSquares() []Square {
	all := squaresFile.Get().listed()
	themes, err := ActiveCountdown().listedThemes(all)
	if err != nil || len(themes) == 0 { // an error only in the moment between the publishes of the two files
		return all
	}
	return slices.DeleteFunc(all, func(sq Square) bool { return !themes[sq.Theme] })
}

// ActiveForMap reports whether the countdown is enabled and mapStem carries billboard 122003358.
func (c *Countdown) ActiveForMap(mapStem string) bool {
	return c != nil && c.Enabled && slices.Contains(c.Maps, mapStem)
}

// TargetTime returns New York's New Year midnight (Jan 1 00:00:00 EST = Jan 1 05:00:00 UTC) for the
// cycle surrounding now, or override_target_utc when configured for staff/lab testing.
func (c *Countdown) TargetTime(now time.Time) time.Time {
	if !c.overrideTarget.IsZero() {
		return c.overrideTarget
	}
	utc := now.UTC()
	year := utc.Year()
	if utc.Month() >= time.July {
		year++
	}
	return time.Date(year, time.January, 1, 5, 0, 0, 0, time.UTC)
}

// TimezoneMidnights returns the UTC instant of midnight in each of the 4 client timezones
// ([Tokyo +9, Taipei +8, Bangkok +7, New York -5]) relative to target (New York midnight).
func (c *Countdown) TimezoneMidnights(target time.Time) [4]time.Time {
	var out [4]time.Time
	for i, tz := range countdownTZOffsets {
		out[i] = target.Add(-time.Duration(tz+5) * time.Hour)
	}
	return out
}

// StatusAt computes the billboard status (0=before, 1=live timers, 2=Happy New Year) and target time at now.
func (c *Countdown) StatusAt(now time.Time) (status uint64, target time.Time) {
	target = c.TargetTime(now)
	start := target.Add(-time.Duration(c.CountdownHours) * time.Hour)
	done := target.Add(time.Duration(c.FireworkSec) * time.Second)
	switch {
	case now.Before(start):
		return squareCountdownStatusBefore, target
	case now.Before(done):
		return squareCountdownStatusActive, target
	default:
		return squareCountdownStatusHappy, target
	}
}

type countdownTZPhase int

const (
	countdownPhaseIdle      countdownTZPhase = iota // before midnight - leadSec
	countdownPhaseCountdown                         // [midnight - leadSec, midnight)
	countdownPhaseFireworks                         // [midnight, midnight + fireworkSec)
	countdownPhaseDone                              // >= midnight + fireworkSec
)

func (c *Countdown) tzPhaseAt(now, midnight time.Time) countdownTZPhase {
	lead := time.Duration(c.LeadSec) * time.Second
	fw := time.Duration(c.FireworkSec) * time.Second
	switch {
	case now.Before(midnight.Add(-lead)):
		return countdownPhaseIdle
	case now.Before(midnight):
		return countdownPhaseCountdown
	case now.Before(midnight.Add(fw)):
		return countdownPhaseFireworks
	default:
		return countdownPhaseDone
	}
}

// squareCountdownNpc is the race pole's _SQInteriorNpc with QuestEvent_HappyNewYearCount (TellusEventID = 1) on it.
// TellusEventValue (field 26) carries 4 unpacked varint64 values: [status, currentTime, 0, targetTime].
func squareCountdownNpc(status uint64, currentTime, targetTime int64) []byte {
	npc := pbVar(squareRacingNpc(), 25, squareCountdownTellusEvent)
	npc = pbVar(npc, 26, status)
	npc = pbVar(npc, 26, uint64(currentTime))
	npc = pbVar(npc, 26, 0)
	npc = pbVar(npc, 26, uint64(targetTime))
	return npc
}

// squareNpcEntry is one {1: NPCEnum{2: npc}}: an entry of rc_room_enter_res.NpcList and of rc_notify_npc_update (msgid 44).
func squareNpcEntry(npc []byte) []byte { return pbLen(nil, 1, pbLen(nil, 2, npc)) }

// squareCountdownResync is the rc_notify_npc_update that sets a running billboard timer to now. The client reads the clock
// only when the status changes (QuestEvent_HappyNewYearCount::UpdateInfo 0x21c42e4; twice at most without a change), so
// the update holds status 0 and then 1: both are applied in one pass, before the next frame.
func squareCountdownResync(now time.Time, target int64) []byte {
	return append(squareNpcEntry(squareCountdownNpc(squareCountdownStatusBefore, now.Unix(), target)),
		squareNpcEntry(squareCountdownNpc(squareCountdownStatusActive, now.Unix(), target))...)
}

// squareEventNotifyBody encodes SQUARE::rc_notify_begin_event (37) and rc_notify_end_event (38):
// {1: EventType, 2: SoundName}.
func squareEventNotifyBody(eventType uint64, soundName string) []byte {
	return pbLen(pbVar(nil, 1, eventType), 2, []byte(soundName))
}

// squareCountdown drives the live New Year countdown broadcasts for one LINE City room.
type squareCountdown struct {
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once

	mu         sync.Mutex
	status     uint64
	targetUnix int64
	phases     [4]countdownTZPhase
}

func (sc *squareCountdown) halt() {
	if sc == nil {
		return
	}
	sc.stopOnce.Do(func() { close(sc.stop) })
}

// stopCountdownLocked halts any running countdown goroutine on r without blocking. Caller holds r.mu.
func (r *squareRoom) stopCountdownLocked() {
	if r.countdown != nil {
		r.countdown.halt()
		r.countdown = nil
	}
}

// npcList is squareRooms.npcList for this session's enter. It notes the target of the countdown billboard in the list.
func (s *squareSession) npcList(sq Square, roomNo uint64, secret bool) []byte {
	s.billboard = 0
	if cfg := ActiveCountdown(); sq.Theme == squareCityThemeID && cfg.ActiveForMap(sq.Map) {
		s.billboard = cfg.TargetTime(countdownNow()).Unix()
	}
	return s.rooms.npcList(sq, roomNo, secret)
}

// countdownRelayStarted starts the room's countdown scheduler (when on a countdown-capable LINE City map), sets the
// player's billboard timer to the time after the map load and catches up a late joiner who arrived after a timezone's
// BeginEvent was already broadcast.
func (s *squareSession) countdownRelayStarted() {
	if s.room == nil || s.player == nil || s.room.theme != squareCityThemeID || s.player.billboard == 0 {
		return
	}
	cfg := ActiveCountdown()
	mapStem := s.square.Map
	if !cfg.ActiveForMap(mapStem) {
		return
	}
	now := countdownNow()
	sc := s.room.ensureCountdown(s.logger, cfg, mapStem, now)
	if sc == nil {
		return
	}
	// The scheduler may send the same BeginEvent at the same moment; the client ignores the second one.
	sc.mu.Lock()
	phases, status, target := sc.phases, sc.status, sc.targetUnix
	sc.mu.Unlock()
	if status != squareCountdownStatusActive || s.player.billboard != target {
		return
	}
	s.player.send(s.logger, squareRcNotifyNpcUpdate, squareCountdownResync(now, target))
	mids := cfg.TimezoneMidnights(time.Unix(target, 0))
	for i, ph := range phases {
		switch ph {
		case countdownPhaseCountdown:
			if mids[i].Sub(now) >= countdownMinLead {
				s.player.send(s.logger, squareRcNotifyBeginEvent, squareEventNotifyBody(squareEventCountDown, cfg.Sound))
			}
			return
		case countdownPhaseFireworks:
			s.player.send(s.logger, squareRcNotifyBeginEvent, squareEventNotifyBody(squareEventFireworkNewYear, cfg.Sound))
			return
		}
	}
}

// ensureCountdown starts the per-room countdown scheduler if not already running and returns it.
func (r *squareRoom) ensureCountdown(logger *log.Logger, cfg *Countdown, mapStem string, now time.Time) *squareCountdown {
	r.mu.Lock()
	if r.countdown != nil {
		sc := r.countdown
		r.mu.Unlock()
		return sc
	}
	if len(r.players) == 0 {
		r.mu.Unlock()
		return nil
	}
	status, target := cfg.StatusAt(now)
	sc := &squareCountdown{
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
		status:     status,
		targetUnix: target.Unix(),
	}
	if status == squareCountdownStatusActive {
		mids := cfg.TimezoneMidnights(target)
		for i, mid := range mids {
			sc.phases[i] = cfg.tzPhaseAt(now, mid)
		}
	} else if status == squareCountdownStatusHappy {
		for i := range sc.phases {
			sc.phases[i] = countdownPhaseDone
		}
	}
	r.countdown = sc
	r.mu.Unlock()
	go r.runCountdown(logger, sc, mapStem)
	return sc
}

func (r *squareRoom) runCountdown(logger *log.Logger, sc *squareCountdown, mapStem string) {
	defer close(sc.done)
	tick := time.NewTicker(countdownTickEvery)
	defer tick.Stop()
	for {
		select {
		case <-sc.stop:
			return
		case <-tick.C:
			if len(r.members(nil)) == 0 {
				return
			}
			cfg := ActiveCountdown()
			if !cfg.ActiveForMap(mapStem) {
				continue
			}
			now := countdownNow()
			status, target := cfg.StatusAt(now)
			targetUnix := target.Unix()

			type broadcastFrame struct {
				msgid uint16
				body  []byte
				all   bool // to the whole room, not only to the players whose timer runs to the current target
			}
			var sends []broadcastFrame

			sc.mu.Lock()
			if targetUnix != sc.targetUnix {
				// Hot-reloaded countdown.json changed the target timestamp: reset phases and push NPC update.
				sc.targetUnix = targetUnix
				sc.status = status
				mids := cfg.TimezoneMidnights(target)
				for i, mid := range mids {
					if status == squareCountdownStatusActive {
						sc.phases[i] = cfg.tzPhaseAt(now, mid)
					} else if status == squareCountdownStatusHappy {
						sc.phases[i] = countdownPhaseDone
					} else {
						sc.phases[i] = countdownPhaseIdle
					}
				}
				npc := squareCountdownNpc(status, now.Unix(), targetUnix)
				sends = append(sends, broadcastFrame{squareRcNotifyNpcUpdate, squareNpcEntry(npc), true})
			} else {
				mids := cfg.TimezoneMidnights(target)
				for i, mid := range mids {
					next := cfg.tzPhaseAt(now, mid)
					prev := sc.phases[i]
					if next == prev {
						continue
					}
					sc.phases[i] = next
					switch next {
					case countdownPhaseCountdown:
						if status == squareCountdownStatusActive && mid.Sub(now) >= countdownMinLead {
							logger.Printf("SQUARE countdown begin room=%d tz=%+d sound=%s", r.number, countdownTZOffsets[i], cfg.Sound)
							sends = append(sends,
								broadcastFrame{squareRcNotifyNpcUpdate, squareCountdownResync(now, targetUnix), false},
								broadcastFrame{squareRcNotifyBeginEvent, squareEventNotifyBody(squareEventCountDown, cfg.Sound), false},
							)
						}
					case countdownPhaseFireworks:
						if status == squareCountdownStatusActive {
							logger.Printf("SQUARE countdown firework room=%d tz=%+d sound=%s", r.number, countdownTZOffsets[i], cfg.Sound)
							sends = append(sends, broadcastFrame{squareRcNotifyBeginEvent, squareEventNotifyBody(squareEventFireworkNewYear, cfg.Sound), false})
						}
					case countdownPhaseDone:
						if prev == countdownPhaseCountdown || prev == countdownPhaseFireworks {
							logger.Printf("SQUARE countdown end room=%d tz=%+d sound=%s", r.number, countdownTZOffsets[i], cfg.Sound)
							sends = append(sends,
								broadcastFrame{squareRcNotifyEndEvent, squareEventNotifyBody(squareEventCountDown, cfg.Sound), true},
								broadcastFrame{squareRcNotifyEndEvent, squareEventNotifyBody(squareEventFireworkNewYear, cfg.Sound), true},
							)
						}
					}
				}
				if status != sc.status {
					sc.status = status
					logger.Printf("SQUARE countdown status room=%d status=%d target=%d", r.number, status, targetUnix)
					npc := squareCountdownNpc(status, now.Unix(), targetUnix)
					sends = append(sends, broadcastFrame{squareRcNotifyNpcUpdate, squareNpcEntry(npc), true})
				}
			}
			sc.mu.Unlock()

			for _, f := range sends {
				for _, p := range r.members(nil) {
					if f.all || p.billboard == targetUnix {
						p.send(logger, f.msgid, f.body)
					}
				}
			}
		}
	}
}
