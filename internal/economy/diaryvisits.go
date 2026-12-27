package economy

import (
	"log"
	"slices"
	"time"

	"cherry/internal/store"
)

// DiaryVisitors is the Today and Total of ownerAid's Diary header at now. The client asks for them (GET diary2/intro)
// each time a Diary is opened, so the call also counts viewerAid's visit: once per viewer per game day (06:00 JST, a
// Cherry-made rule), never the owner's own. An empty viewerAid only reads.
func DiaryVisitors(viewerAid, ownerAid string, now time.Time) (today, total int64) {
	if ownerAid == "" || ownerAid == "0" {
		return 0, 0
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	owner := store.AccountByAidLocked(ownerAid)
	if owner == nil {
		return 0, 0
	}
	prev := owner.DiaryVisits
	v := store.DiaryVisits{Total: owner.GardenStats.Footprints}
	if prev != nil {
		v = *prev
	}
	if day := AttendDayKey(now); v.Day != day {
		v.Day, v.Seen = day, nil
	}
	if viewerAid == "" || viewerAid == ownerAid || slices.Contains(v.Seen, viewerAid) {
		return int64(len(v.Seen)), v.Total
	}
	// ponytail: the day's visitors are a list in the account row; give them a table if one Diary draws many thousands a day
	next := store.DiaryVisits{Total: v.Total + 1, Day: v.Day, Seen: append(slices.Clone(v.Seen), viewerAid)}
	owner.DiaryVisits = &next
	if err := store.SaveLocked(nil, owner); err != nil {
		owner.DiaryVisits = prev
		log.Printf("diary visit save aid=%s err=%v", ownerAid, err)
		return int64(len(v.Seen)), v.Total
	}
	return int64(len(next.Seen)), next.Total
}
