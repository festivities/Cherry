package economy

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cherry/data"
)

func gachaCodesOf(p gachaPool) []string {
	var out []string
	for _, e := range append(slices.Clone(p.normal), p.rare...) {
		out = append(out, e.code)
	}
	slices.Sort(out)
	return out
}

// dropShopMemo forgets the kept values, for a test that edits an operator file in place.
func dropShopMemo() {
	shopMemoMu.Lock()
	defer shopMemoMu.Unlock()
	shopMemoNow = nil
}

// TestShopMemoFollowsItsInputs: the kept deals, clothing tabs and gacha pools stay for one game day and are the same as
// freshly built ones; a new game day, a forced season, a new price or gacha file and a new catalog each replace
// them at once.
func TestShopMemoFollowsItsInputs(t *testing.T) {
	dealFixture(t)
	now := dealAt(2026, time.October, 22, 12, 0)
	phaseEClock(t, now)
	t.Cleanup(func() { seasonOverride.Store(nil) })
	first := memoAt(now)
	if !maps.Equal(dealsOn(now), drawDeals(now)) {
		t.Fatalf("kept deals %v, fresh %v", dealsOn(now), drawDeals(now))
	}
	if memoAt(dealAt(2026, time.October, 23, 5, 59)) != first {
		t.Error("rebuilt within one game day")
	}

	// The next game day (06:00 JST) has its own deals, and every deal row in the tabs follows.
	next := dealAt(2026, time.October, 23, 6, 0)
	if memoAt(next) == first || !maps.Equal(dealsOn(next), drawDeals(next)) {
		t.Error("the next game day kept yesterday's deals")
	}

	tab := func() string { return fashionTab("MDRESS", false, now) }
	before := tab()
	if strings.Contains(before, "CUON004SR") {
		t.Fatal("the Halloween dress is on sale before its season")
	}
	name := "halloween"
	seasonOverride.Store(&name)
	if !strings.Contains(tab(), "CUON004SR") {
		t.Error("a forced season did not reach the kept tab")
	}
	seasonOverride.Store(nil)
	if got := tab(); got != before {
		t.Error("the tab did not return to normal after the forced season")
	}

	old := dealsOn(now)
	cheaper := strings.Replace(string(data.PricesJSON), `"deal_paid_percent": 70`, `"deal_paid_percent": 50`, 1)
	path := filepath.Join(t.TempDir(), "prices.json")
	if err := os.WriteFile(path, []byte(cheaper), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pricesFile.Reset)
	if err := pricesFile.LoadFrom(path); err != nil {
		t.Fatal(err)
	}
	if got := dealsOn(now); maps.Equal(got, old) || !maps.Equal(got, drawDeals(now)) {
		t.Errorf("deals after a new price file = %v, before %v", got, old)
	}
	m := memoAt(now)
	if err := gachaFile.LoadFrom(""); err != nil { // the same rows, a new file in use
		t.Fatal(err)
	}
	t.Cleanup(gachaFile.Reset)
	if memoAt(now) == m {
		t.Error("a new gacha file kept the old pools")
	}
	m = memoAt(now)
	catalogMu.Lock()
	catalog = nil
	catalogMu.Unlock()
	if memoAt(now) == m {
		t.Error("a new catalog kept the old values")
	}
}

// TestShopMemoKeepsSpeciesApart: a kept tab or pool never reaches the other species, and an unknown tab is not kept.
func TestShopMemoKeepsSpeciesApart(t *testing.T) {
	shopFixture(t, map[string][]string{
		"dress/225000001": {"dp.png"}, // CUTO00001
		"dress/235000001": {"dp.png"}, // CATO00001
	})
	now := NowFunc()
	for _, c := range []struct {
		cat    string
		animal bool
		want   string
	}{{"MTOPS", false, "CUTO00001"}, {"MTOPS", true, ""}, {"ATOPS", true, "CATO00001"}, {"ATOPS", false, ""}} {
		for range 2 { // built, then kept
			got := fashionTab(c.cat, c.animal, now)
			if c.want == "" && got != emptyItems || !strings.Contains(got, c.want) {
				t.Errorf("%s animal=%v = %s, want %q", c.cat, c.animal, got, c.want)
			}
		}
	}
	pools := memoAt(now).pools()
	if h, a := gachaCodesOf(pools.of(false)), gachaCodesOf(pools.of(true)); !slices.Equal(h, []string{"CUTO00001"}) || !slices.Equal(a, []string{"CATO00001"}) {
		t.Errorf("pools: human %v, animal %v", h, a)
	}
	kept := len(memoAt(now).tabs)
	for _, cat := range []string{"", "X", "MNOPE", "FSET", "all"} {
		if got := fashionTab(cat, false, now); got != emptyItems {
			t.Errorf("tab %q = %s", cat, got)
		}
	}
	if len(memoAt(now).tabs) != kept {
		t.Error("unknown tab names are kept: a caller could fill the memory")
	}
}

// TestShopMemoConcurrent: requests of two game days at once each get their own day's deals (run with -race).
func TestShopMemoConcurrent(t *testing.T) {
	dealFixture(t)
	days := []time.Time{dealAt(2026, time.October, 22, 12, 0), dealAt(2026, time.October, 23, 12, 0)}
	want := []dealSet{drawDeals(days[0]), drawDeals(days[1])}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for range 50 {
				if got := dealsOn(days[i%2]); !maps.Equal(got, want[i%2]) {
					t.Errorf("day %d got %v, want %v", i%2, got, want[i%2])
					return
				}
				fashionTab("MTOPS", false, days[i%2])
				gachaPoolNow()
			}
		})
	}
	wg.Wait()
}
