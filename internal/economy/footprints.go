package economy

import (
	"log"
	"math/rand/v2"
	"slices"
	"time"

	"cherry/internal/store"
)

// Garden footprints (the footprint pad, GUFS00002): a visitor taps the pad in someone else's Garden and leaves one
// footprint there, at most once per Garden per game day (06:00 JST). The owner taps their own pad to read the visitor
// list. The counter feeds the profile's footprintCount; the Diary counts its own visitors (diaryvisits.go). Wire format
// and client behaviour: lpn garden_footprint.go.

// FootprintResult is what a tap on someone else's pad did.
type FootprintResult int

const (
	FootprintLeft    FootprintResult = iota // a new footprint
	FootprintAlready                        // this visitor already left one today
	FootprintRefused                        // no such owner, the viewer's own Garden, or a failed save
)

// footprintMessages are the greetings a footprint carries, as FootprintInfo.message_id: the client shows string
// message_id - 1, and strings 12034-12036 are its three visitor greetings ("Thump! Thump! Won't you leave Footprints on
// my Garden too?" and two more). Which greeting a footprint gets is Cherry's random pick.
var footprintMessages = []int{12035, 12036, 12037}

// maxFootprints is how many footprints a Garden keeps for its visitor list; older ones drop off (Cherry-made cap).
const maxFootprints = 50

// FootprintResetUnix is when the visitor can leave the next footprint (the next game day), in Unix seconds:
// FootprintIconInfo.footprint_reset_time, which the client shows as a local HH:MM.
func FootprintResetUnix(now time.Time) int64 { return QuestResetMillis(now) / 1000 }

// LeaveFootprint records viewerAid's footprint on ownerAid's pad at now.
func LeaveFootprint(viewerAid, ownerAid string, now time.Time) FootprintResult {
	if viewerAid == "" || ownerAid == "" || viewerAid == ownerAid {
		return FootprintRefused
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	owner := store.AccountByAidLocked(ownerAid)
	if owner == nil {
		return FootprintRefused
	}
	stats := owner.GardenStats
	if day := AttendDayKey(now); stats.TodayDay != day {
		stats.TodayDay, stats.TodayVisits, stats.TodaySeen = day, 0, nil
	}
	if slices.Contains(stats.TodaySeen, viewerAid) {
		return FootprintAlready
	}
	prev := *owner
	stats.TodaySeen = append(slices.Clone(stats.TodaySeen), viewerAid)
	stats.TodayVisits++
	stats.Footprints++
	visits := append(slices.Clone(stats.Visits), store.GardenFootprint{
		Aid: viewerAid, Time: now.Unix(), Msg: footprintMessages[rand.IntN(len(footprintMessages))], New: true,
	})
	stats.Visits = visits[max(0, len(visits)-maxFootprints):]
	owner.GardenStats = stats
	if err := store.SaveLocked(nil, owner); err != nil {
		*owner = prev
		log.Printf("garden footprint save aid=%s err=%v", ownerAid, err)
		return FootprintRefused
	}
	return FootprintLeft
}

// OpenFootprints is ownerAid's visitor list, newest first, with each footprint's New flag as it was; opening the list
// marks every footprint seen.
func OpenFootprints(ownerAid string) []store.GardenFootprint {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	owner := store.AccountByAidLocked(ownerAid)
	if owner == nil {
		return nil
	}
	list := slices.Clone(owner.GardenStats.Visits)
	slices.Reverse(list)
	if !slices.ContainsFunc(list, func(f store.GardenFootprint) bool { return f.New }) {
		return list
	}
	prev := *owner
	seen := slices.Clone(owner.GardenStats.Visits)
	for i := range seen {
		seen[i].New = false
	}
	owner.GardenStats.Visits = seen
	if err := store.SaveLocked(nil, owner); err != nil {
		*owner = prev
		log.Printf("garden footprint seen save aid=%s err=%v", ownerAid, err)
	}
	return list
}

// FootprintPad is the pad's state in ownerAid's Garden: whether viewerAid already left a footprint today (never for
// the owner), and for the owner's icon the unseen footprints and the newest unseen visitor.
func FootprintPad(ownerAid, viewerAid string, now time.Time) (stamped bool, unseen int, last string) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	owner := store.AccountByAidLocked(ownerAid)
	if owner == nil {
		return false, 0, ""
	}
	stats := owner.GardenStats
	stamped = viewerAid != ownerAid && stats.TodayDay == AttendDayKey(now) && slices.Contains(stats.TodaySeen, viewerAid)
	for _, f := range stats.Visits {
		if f.New {
			unseen++
			last = f.Aid
		}
	}
	return stamped, unseen, last
}
