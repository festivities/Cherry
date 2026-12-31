package economy

import (
	"slices"
	"strings"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

var choreNoon = time.Date(2027, time.March, 3, 12, 0, 0, 0, jst)

// choreAccount installs one account with 100 Gems and the chore file in body ("" = the default). The first kind is always
// the craving that comes.
func choreAccount(t *testing.T, body string) *store.Account {
	t.Helper()
	acc := &store.Account{AccessToken: "chore", SessionKey: "sk", Aid: "9801", Name: "C", Gems: 100}
	testutil.InstallAccounts(t, map[string]*store.Account{"chore": acc})
	testutil.SetLab(t, "9801", false)
	t.Cleanup(choresFile.Reset)
	if body != "" {
		if _, err := opdata.Swap("chores.json", 1, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	roll := choreRoll
	choreRoll = func(int) int { return 0 }
	t.Cleanup(func() { choreRoll = roll })
	return acc
}

func TestChoreOfFurniture(t *testing.T) {
	for item, want := range map[string]string{
		"RUTA0004S": ChoreClean, "RUPL0004M": ChoreWater, "RUFD000BH": ChoreEat, "RUCH0011X": ChoreSit, "RUBE000KH": ChoreLie, "RUTB000GB": ChoreWash,
		"RUWA000HR": "", "RUAB00002": "", "CUHA00001": "", "PUPE00001": "", "": "", "RUTA": "", "RUZZ00001": "",
	} {
		if got := ChoreOf(item); got != want {
			t.Errorf("ChoreOf(%q) = %q, want %q", item, got, want)
		}
	}
}

// Cleaning pays each time and the goal's bonus once; then the chore is over until the next game day.
func TestDailyChorePaysUpToItsGoal(t *testing.T) {
	acc := choreAccount(t, mutateDefault(t, data.ChoresJSON, `quest_symbol_01.png",
    "gems": 250,
    "goal": 20,
    "goal_gems": 0`, `quest_symbol_01.png",
    "gems": 70,
    "goal": 3,
    "goal_gems": 1000`))
	if got := OfferChores("9801", choreNoon); !slices.Equal(got, []string{ChoreClean, ChoreWater, ChoreEat}) {
		t.Fatalf("offer = %v", got)
	}
	for i := int64(1); i <= 3; i++ {
		r, ok := FinishChore("9801", ChoreClean, choreNoon)
		want := ChoreReward{Gems: 70, Count: i, Goal: 3}
		if i == 3 {
			want.GoalGems, want.Complete = 1000, true
		}
		if !ok || r != want {
			t.Fatalf("clean %d = %+v, %v, want %+v", i, r, ok, want)
		}
	}
	if acc.Gems != 100+3*70+1000 {
		t.Fatalf("Gems = %d", acc.Gems)
	}
	if r, ok := FinishChore("9801", ChoreClean, choreNoon); ok || acc.Gems != 1310 {
		t.Fatalf("clean past the goal = %+v, %v, Gems %d", r, ok, acc.Gems)
	}
	if got := OfferChores("9801", choreNoon); slices.Contains(got, ChoreClean) || !slices.Contains(got, ChoreWater) {
		t.Fatalf("offer after the goal = %v", got)
	}
	rows := ChoreRows("9801", choreNoon)
	if len(rows) != 2 || rows[0].Status != 2 || rows[0].Current != 3 || rows[0].Complete != 3 || rows[0].Gems != 1210 || rows[1].Gems != 5000 || rows[1].Status != 1 || rows[1].Current != 0 {
		t.Fatalf("quest rows = %+v", rows)
	}
	if row, ok := QuestDetailByID("9801", rows[0].ID, choreNoon); !ok || row.Name != "Clean up messy rooms" {
		t.Fatalf("detail = %+v, %v", row, ok)
	}
	next := choreNoon.Add(24 * time.Hour)
	if got := OfferChores("9801", next); !slices.Contains(got, ChoreClean) {
		t.Fatalf("offer on the next day = %v", got)
	}
	if r, ok := FinishChore("9801", ChoreClean, next); !ok || r.Count != 1 {
		t.Fatalf("clean on the next day = %+v, %v", r, ok)
	}
}

// A craving stays from room to room and over the day until its own furniture satisfies it; the next one comes on the next game day.
func TestCravingFollowsTheAvatar(t *testing.T) {
	acc := choreAccount(t, "")
	craving := func(at time.Time) string {
		for _, name := range OfferChores("9801", at) {
			if name != ChoreClean && name != ChoreWater {
				return name
			}
		}
		return ""
	}
	if got := craving(choreNoon); got != ChoreEat {
		t.Fatalf("first craving = %q", got)
	}
	choreRoll = func(int) int { return 1 } // SIT, were it rolled again
	choreNoon := choreNoon.Add(24 * time.Hour)
	if got := craving(choreNoon); got != ChoreEat {
		t.Fatalf("craving on the next day = %q, want it kept", got)
	}
	if _, ok := FinishChore("9801", ChoreSit, choreNoon); ok || acc.Gems != 100 {
		t.Fatal("a chair satisfied a hungry avatar")
	}
	if r, ok := FinishChore("9801", ChoreEat, choreNoon); !ok || r != (ChoreReward{Gems: 5000, Count: 1, Goal: 1}) || acc.Gems != 5100 {
		t.Fatalf("eat = %+v, %v, Gems %d", r, ok, acc.Gems)
	}
	if _, ok := FinishChore("9801", ChoreEat, choreNoon); ok {
		t.Fatal("the same craving paid twice")
	}
	if got := craving(time.Date(2027, time.March, 5, 5, 59, 0, 0, jst)); got != "" {
		t.Fatalf("second craving of the game day = %q", got)
	}
	next := time.Date(2027, time.March, 5, 6, 0, 0, 0, jst)
	if got := craving(next); got != ChoreSit {
		t.Fatalf("craving on the next game day = %q", got)
	}
	// The operator takes SIT out: the avatar wants something else instead of waiting for ever.
	if _, err := opdata.Swap("chores.json", 2, []byte(mutateDefault(t, data.ChoresJSON, `["EAT", "SIT", "LIE", "WASH"]`, `["LIE", "WASH"]`))); err != nil {
		t.Fatal(err)
	}
	if got := craving(next); got != ChoreWash {
		t.Fatalf("craving without SIT = %q", got)
	}
}

// The owner's amounts (2027-01-01): a whole day of rooms pays 10,000 Gems for cleaning and watering together, 250
// for each, and 5,000 for the one craving.
func TestDefaultChoresDayTotal(t *testing.T) {
	acc := choreAccount(t, "")
	for range 100 {
		for _, name := range OfferChores("9801", choreNoon) {
			if _, ok := FinishChore("9801", name, choreNoon); !ok {
				t.Fatalf("%s was shown and not taken", name)
			}
		}
	}
	if acc.Gems != 100+10_000+5000 || acc.Chores.Done[ChoreClean] != 20 || acc.Chores.Done[ChoreWater] != 20 || acc.Chores.Done[choreCraving] != 1 {
		t.Fatalf("Gems = %d, record %+v", acc.Gems, acc.Chores)
	}
}

// Switched off chores are neither shown nor paid nor listed, at once.
func TestChoresSwitchedOffLive(t *testing.T) {
	acc := choreAccount(t, "")
	OfferChores("9801", choreNoon)
	if _, err := opdata.Swap("chores.json", 2, []byte(strings.ReplaceAll(string(data.ChoresJSON), `"enabled": true`, `"enabled": false`))); err != nil {
		t.Fatal(err)
	}
	if got := OfferChores("9801", choreNoon); len(got) != 0 {
		t.Fatalf("offer = %v", got)
	}
	for _, name := range []string{ChoreClean, ChoreWater, ChoreEat, "HEART", ""} {
		if _, ok := FinishChore("9801", name, choreNoon); ok || acc.Gems != 100 {
			t.Fatalf("%q paid while everything is off", name)
		}
	}
	if rows := ChoreRows("9801", choreNoon); len(rows) != 0 {
		t.Fatalf("quest rows = %+v", rows)
	}
}

// Each payment has a ledger line of its own.
func TestChoreLedgerAndRecord(t *testing.T) {
	acc := choreAccount(t, mutateDefault(t, data.ChoresJSON, `quest_symbol_01.png",
    "gems": 250,
    "goal": 20,
    "goal_gems": 0`, `quest_symbol_01.png",
    "gems": 70,
    "goal": 1,
    "goal_gems": 1000`))
	testutil.UseDatabase(t)
	OfferChores("9801", choreNoon)
	FinishChore("9801", ChoreClean, choreNoon)
	FinishChore("9801", ChoreEat, choreNoon)
	if acc.Gems != 6170 {
		t.Fatalf("Gems = %d", acc.Gems)
	}
	ledger, err := testutil.LedgerText(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"chore:clean:20270303", "chore:clean:goal:20270303", "chore:eat:20270303"} {
		if strings.Count(string(ledger), `"`+reason+`"`) != 1 {
			t.Errorf("ledger has not one line %q:\n%s", reason, ledger)
		}
	}
	if rec := acc.Chores; rec.Done[ChoreClean] != 1 || rec.Craving != "" || rec.Done[choreCraving] != 1 {
		t.Fatalf("record = %+v", rec)
	}
}

// A failed save pays nothing, counts nothing and starts no craving.
func TestChoreFailedSave(t *testing.T) {
	acc := choreAccount(t, "")
	testutil.FailSaves(t)
	if got := OfferChores("9801", choreNoon); !slices.Equal(got, []string{ChoreClean, ChoreWater}) || acc.Chores != nil {
		t.Fatalf("offer = %v, record %+v", got, acc.Chores)
	}
	if _, ok := FinishChore("9801", ChoreClean, choreNoon); ok || acc.Gems != 100 || acc.Chores != nil {
		t.Fatalf("a failed save left Gems %d, record %+v", acc.Gems, acc.Chores)
	}
}

func TestChoresFileIsChecked(t *testing.T) {
	for _, c := range []struct{ old, new, want string }{
		{`"origin": "mixed"`, `"origin": "cherry"`, "origin"},
		{`"name": "Clean up messy rooms"`, `"name": " "`, "clean.name"},
		{`"name": "Water the thirsty plants"`, `"nome": "x"`, "unknown field"},
		{`"per_day": 1`, `"per_day": 0`, "cravings.per_day"},
		{`["EAT", "SIT", "LIE", "WASH"]`, `[]`, "cravings.kinds"},
		{`["EAT", "SIT", "LIE", "WASH"]`, `["EAT", "EAT"]`, "cravings.kinds"},
		{`["EAT", "SIT", "LIE", "WASH"]`, `["CLEAN"]`, "cravings.kinds"},
		{`cherry/quest/quest_symbol_01.png`, `../secret.png`, "clean.icon"},
	} {
		if err := opdata.Validate("chores.json", []byte(mutateDefault(t, data.ChoresJSON, c.old, c.new))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one naming %q", c.new, err, c.want)
		}
	}
	for _, c := range []struct{ old, new, want string }{
		{`"gems": 250`, `"gems": -1`, "gems and goal_gems"}, {`"goal": 20`, `"goal": 0`, "clean.goal"}, {`"goal_gems": 0`, `"goal_gems": 1000001`, "gems and goal_gems"},
	} {
		if err := opdata.Validate("chores.json", []byte(strings.Replace(string(data.ChoresJSON), c.old, c.new, 1))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one naming %q", c.new, err, c.want)
		}
	}
	// The ids of the two quest rows are taken.
	if err := opdata.Validate("rewards.json", []byte(strings.Replace(string(data.RewardsJSON), `"id": 9006`, `"id": 9391`, 1))); err == nil || !strings.Contains(err.Error(), "quest 9391: id must be unique") {
		t.Errorf("rewards.json with a chore's id: %v", err)
	}
}
