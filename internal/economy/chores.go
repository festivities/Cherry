package economy

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"cherry/data"
	"cherry/internal/itemcode"
	"cherry/internal/opdata"
	"cherry/internal/store"
)

// Room chores (2027-01-01): cleaning and watering in any My Room, and the avatar's own cravings. The client has all of it:
// the server names a chore, the client puts its icon on a random piece of furniture of the right kind, and reports the
// piece when the avatar has done it (lpn/chores.go). Evidence:
// %TEMP%\opencode\cherry\roomcare-20270101\room-chores-spec.md.

// The chores by the client's names (NaQuestManager::GetQuestTypeViaName 0x2219ddc).
const (
	ChoreClean = "CLEAN"
	ChoreWater = "WATER"
	ChoreEat   = "EAT"
	ChoreSit   = "SIT"
	ChoreLie   = "LIE"
	ChoreWash  = "WASH"

	choreCraving = "CRAVING" // counts the satisfied cravings of the day in store.Chores.Done
)

// choreFurniture is the chore of each room item category, the client's table (GetQuestTypeViaItemCode 0x2219f54). It
// agrees with the interaction type in the item file of all 849 original items that have one. Other categories have none.
var choreFurniture = map[string]string{
	"TA": ChoreClean, "CL": ChoreClean, "DR": ChoreClean, "KI": ChoreClean, "BA": ChoreClean, "EL": ChoreClean, "PR": ChoreClean, "GO": ChoreClean,
	"PL": ChoreWater, "FD": ChoreEat, "CH": ChoreSit, "BE": ChoreLie, "TB": ChoreWash,
}

// The quest rows of the two daily chores in the Garden quest list. rewards.json may not use these ids (checkRewards).
const (
	choreCleanQuestID int64 = 9391
	choreWaterQuestID int64 = 9392
)

const (
	maxChoreGems = 1_000_000
	maxChoreGoal = 1000 // cravings.per_day too
)

// Chores is data/chores.json.
type Chores struct {
	opdata.Provenance
	Clean    DailyChore `json:"clean"`
	Water    DailyChore `json:"water"`
	Cravings Cravings   `json:"cravings"`
}

// DailyChore is cleaning or watering: Gems each time, and GoalGems on top once a day for the Goal-th.
type DailyChore struct {
	Enabled  bool   `json:"enabled"`
	Name     string `json:"name"`
	Desc     string `json:"desc"`
	Icon     string `json:"icon"`
	Gems     int64  `json:"gems"`
	Goal     int64  `json:"goal"`
	GoalGems int64  `json:"goal_gems"`
}

// Cravings are the avatar's own wishes: one of Kinds at a time, at most PerDay satisfied on a game day.
type Cravings struct {
	Enabled bool     `json:"enabled"`
	Kinds   []string `json:"kinds"`
	Gems    int64    `json:"gems"`
	PerDay  int64    `json:"per_day"`
}

// choresFile is hot: every reader takes it once per request.
var choresFile = opdata.NewHot("chores.json", data.ChoresJSON, checkChores, nil)

// ActiveChores is the chore file in use.
func ActiveChores() *Chores { return choresFile.Get() }

func checkChores(c *Chores) error {
	if err := c.CheckOrigin(opdata.OriginMixed); err != nil {
		return err
	}
	for _, d := range []struct {
		key   string
		chore DailyChore
	}{{"clean", c.Clean}, {"water", c.Water}} {
		switch {
		case strings.TrimSpace(d.chore.Name) == "":
			return fmt.Errorf("%s.name must not be empty", d.key)
		case d.chore.Gems < 0 || d.chore.Gems > maxChoreGems || d.chore.GoalGems < 0 || d.chore.GoalGems > maxChoreGems:
			return fmt.Errorf("%s: gems and goal_gems must be 0 to %d", d.key, maxChoreGems)
		case d.chore.Goal < 1 || d.chore.Goal > maxChoreGoal:
			return fmt.Errorf("%s.goal must be 1 to %d", d.key, maxChoreGoal)
		}
		if name, ok := strings.CutPrefix(d.chore.Icon, "cherry/quest/"); !ok || !safeQuestArtName(name) {
			return fmt.Errorf("%s.icon %q must be cherry/quest/<file>.png", d.key, d.chore.Icon)
		}
	}
	cr := c.Cravings
	switch {
	case cr.Gems < 0 || cr.Gems > maxChoreGems:
		return fmt.Errorf("cravings.gems must be 0 to %d", maxChoreGems)
	case cr.PerDay < 1 || cr.PerDay > maxChoreGoal:
		return fmt.Errorf("cravings.per_day must be 1 to %d", maxChoreGoal)
	case cr.Enabled && len(cr.Kinds) == 0:
		return errors.New("cravings.kinds must name at least one craving (or set enabled to false)")
	}
	for i, k := range cr.Kinds {
		if !slices.Contains([]string{ChoreEat, ChoreSit, ChoreLie, ChoreWash}, k) || slices.Contains(cr.Kinds[:i], k) {
			return fmt.Errorf("cravings.kinds: %q must be %s, %s, %s or %s, once each", k, ChoreEat, ChoreSit, ChoreLie, ChoreWash)
		}
	}
	return nil
}

// dayGems is the most a player gets from d on one day.
func (d *DailyChore) dayGems() int64 { return d.Gems*d.Goal + d.GoalGems }

// daily returns the daily chore with that name, nil for a craving.
func (c *Chores) daily(name string) *DailyChore {
	switch name {
	case ChoreClean:
		return &c.Clean
	case ChoreWater:
		return &c.Water
	}
	return nil
}

// ChoreOf is the chore a piece of furniture is for, "" for none.
func ChoreOf(item string) string {
	if _, ok := itemcode.ID(item); !ok || item[0] != 'R' {
		return ""
	}
	return choreFurniture[item[2:4]]
}

// choreRecord returns a copy of acc's chore record at day: another day's counts are gone, the craving stays.
func choreRecord(acc *store.Account, day int64) store.Chores {
	if acc.Chores == nil {
		return store.Chores{Day: day}
	}
	rec := *acc.Chores
	if rec.Day != day {
		rec.Day, rec.Done = day, nil
	}
	rec.Done = maps.Clone(rec.Done)
	return rec
}

// choreRoll picks the next craving; tests replace it.
var choreRoll = rand.IntN

// OfferChores lists the chores to show aid in the room it entered: each daily chore under its goal, and the craving the
// avatar has. While the day has a craving left, one starts here and is saved, because it follows the avatar to the next rooms.
func OfferChores(aid string, now time.Time) []string {
	c := ActiveChores()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return nil
	}
	rec := choreRecord(acc, AttendDayKey(now))
	var out []string
	for _, name := range []string{ChoreClean, ChoreWater} {
		if d := c.daily(name); d.Enabled && rec.Done[name] < d.Goal {
			out = append(out, name)
		}
	}
	if !c.Cravings.Enabled || rec.Done[choreCraving] >= c.Cravings.PerDay {
		return out
	}
	if !slices.Contains(c.Cravings.Kinds, rec.Craving) { // none, or one the operator took out
		rec.Craving = c.Cravings.Kinds[choreRoll(len(c.Cravings.Kinds))]
		prev := acc.Chores
		acc.Chores = &rec
		if err := store.SaveLocked(nil, acc); err != nil {
			acc.Chores = prev
			log.Printf("cherry: craving save failed aid=%s err=%v", aid, err)
			return out
		}
	}
	return append(out, rec.Craving)
}

// ChoreReward is what one chore paid: Gems, and GoalGems on top. Count of Goal is the day's progress (1 of 1 for a craving);
// Complete marks the one that reached a daily chore's goal.
type ChoreReward struct {
	Gems, GoalGems, Count, Goal int64
	Complete                    bool
}

// FinishChore pays aid for the chore name at now. ok is false, and nothing changes, for a chore that is switched off or has
// reached its goal, a craving the avatar does not have or the day has no more of, and a failed save.
func FinishChore(aid, name string, now time.Time) (r ChoreReward, ok bool) {
	c := ActiveChores()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return r, false
	}
	day := AttendDayKey(now)
	rec := choreRecord(acc, day)
	if rec.Done == nil {
		rec.Done = map[string]int64{}
	}
	if d := c.daily(name); d != nil {
		if !d.Enabled || rec.Done[name] >= d.Goal {
			return r, false
		}
		rec.Done[name]++
		r = ChoreReward{Gems: d.Gems, Count: rec.Done[name], Goal: d.Goal}
		if r.Count == d.Goal {
			r.GoalGems, r.Complete = d.GoalGems, true
		}
	} else {
		if !c.Cravings.Enabled || rec.Craving == "" || rec.Craving != name || rec.Done[choreCraving] >= c.Cravings.PerDay {
			return r, false
		}
		rec.Craving = ""
		rec.Done[choreCraving]++
		r = ChoreReward{Gems: c.Cravings.Gems, Count: 1, Goal: 1}
	}
	prev := *acc
	var lines []store.LedgerLine
	reason := "chore:" + strings.ToLower(name)
	for _, pay := range []struct {
		gems   int64
		reason string
	}{{r.Gems, reason + ":" + questDate(day)}, {r.GoalGems, reason + ":goal:" + questDate(day)}} {
		if pay.gems == 0 {
			continue
		}
		l, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: pay.gems}, pay.reason)
		if err != nil {
			*acc = prev
			log.Printf("cherry: chore reward failed aid=%s chore=%s err=%v", aid, name, err)
			return ChoreReward{}, false
		}
		lines = append(lines, l...)
	}
	acc.Chores = &rec
	if err := store.SaveLocked(lines, acc); err != nil {
		*acc = prev
		log.Printf("cherry: chore save failed aid=%s chore=%s err=%v", aid, name, err)
		return ChoreReward{}, false
	}
	return r, true
}

// ChoreProgress is how often aid did the daily chore name today and what the client's quest list shows beside it: the goal and
// the day's Gems. on is false while the chore is switched off.
func ChoreProgress(aid, name string, now time.Time) (count, goal, dayGems int64, on bool) {
	d := ActiveChores().daily(name)
	if d == nil || !d.Enabled {
		return 0, 0, 0, false
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	if acc := store.AccountByAidLocked(aid); acc != nil {
		count = min(choreRecord(acc, AttendDayKey(now)).Done[name], d.Goal)
	}
	return count, d.Goal, d.dayGems(), true
}

// ChoreRows are the daily chores as rows of the Garden quest list: in progress (1) or paid (2). They are never claimable:
// FinishChore pays at once.
func ChoreRows(aid string, now time.Time) []EpisodeRow {
	var out []EpisodeRow
	c := ActiveChores()
	for _, q := range []struct {
		id   int64
		name string
	}{{choreCleanQuestID, ChoreClean}, {choreWaterQuestID, ChoreWater}} {
		count, goal, gems, on := ChoreProgress(aid, q.name, now)
		if !on {
			continue
		}
		status := uint64(1)
		if count >= goal {
			status = 2
		}
		d := c.daily(q.name)
		out = append(out, EpisodeRow{QuestRow: QuestRow{ID: q.id, Name: d.Name, Desc: d.Desc, Icon: d.Icon, Gems: gems,
			Status: status, Current: uint64(count), Complete: uint64(goal)}})
	}
	return out
}
