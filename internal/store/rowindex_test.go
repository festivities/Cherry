package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// walkRows is what rows must give: the places a walk over the whole list finds.
func walkRows[T any](x *rowIndex[T], list []T, key string) (places []int) {
	for i := range list {
		if a, b := x.keys(&list[i]); key != "" && (a == key || b == key) {
			places = append(places, i)
		}
	}
	return places
}

// testRowIndex changes a list at random the way the handlers do and compares the index with a walk: rows added at the new
// end, rows removed anywhere, a row added and taken back (a failed save) whose number another avatar gets, several changes
// between two reads, a list that is cloned, and one that is replaced.
func testRowIndex[T any](t *testing.T, x rowIndex[T], row func(no int, a, b string) T) {
	rng := rand.New(rand.NewPCG(5, 6))
	key := func() string { return fmt.Sprint(rng.IntN(9)) } // few, so that they meet; "0" to "8"
	var list []T
	no := 0
	add := func(r T) {
		if x.front {
			list = append([]T{r}, list...)
		} else {
			list = append(list, r)
		}
	}
	for step := range 20000 {
		for range 1 + rng.IntN(3) {
			switch k := rng.IntN(20); {
			case k < 11:
				no++
				add(row(no, key(), key()))
			case k < 16 && len(list) > 0:
				i := rng.IntN(len(list))
				list = slices.Delete(slices.Clone(list), i, i+1)
			case k == 16: // a failed save: the index may have seen the row; its number is used again
				prev := list
				add(row(no+1, key(), key()))
				if rng.IntN(2) == 0 {
					x.rows(list, "1")
				}
				list = prev
			case k == 17:
				list = slices.Clone(list)
			case k == 18 && rng.IntN(50) == 0:
				list = nil
			}
		}
		k := key()
		if got, want := slices.Collect(x.rows(list, k)), walkRows(&x, list, k); !slices.Equal(got, want) {
			t.Fatalf("step %d, key %s: %v, want %v", step, k, got, want)
		}
	}
	if got := slices.Collect(x.rows(list, "")); len(got) != 0 {
		t.Errorf("no key = %v, want nothing", got)
	}
}

func TestRowIndex(t *testing.T) {
	t.Run("new rows last", func(t *testing.T) {
		x := friendRows
		x.at, x.id = nil, func(f *Friendship) [3]string { return [3]string{f.State, f.A, f.B} } // pairs repeat here, so they have a number
		testRowIndex(t, x, func(no int, a, b string) Friendship { return Friendship{A: a, B: b, State: fmt.Sprint(no)} })
	})
	t.Run("new rows first", func(t *testing.T) {
		x := entryRows
		x.at = nil
		testRowIndex(t, x, func(no int, a, b string) SavedGuestbookEntry {
			return SavedGuestbookEntry{GuestHistNo: fmt.Sprint(no), HostAvtNo: a, GuestAvtNo: b}
		})
	})
}

// TestAccountByAid: a remembered account counts only while it is in the store and has the aid.
func TestAccountByAid(t *testing.T) {
	restore := ClearMemoryForTest()
	defer restore()
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	a, b := &Account{Aid: "7001"}, &Account{Aid: "0"}
	for _, acc := range []*Account{a, b} {
		accountList = append(accountList, acc)
		accountRows[acc] = &rowState{}
	}
	for range 2 {
		if AccountByAidLocked("7001") != a || AccountByAidLocked("7002") != nil || AccountByAidLocked("0") != b {
			t.Fatal("wrong account")
		}
	}
	a.Aid, b.Aid = "0", "7001" // deleted, and the number given to another row (a restore)
	if AccountByAidLocked("7001") != b || AccountByAidLocked("0") != a {
		t.Fatal("the old account answers for the aid")
	}
	forgetAccountLocked(b)
	if AccountByAidLocked("7001") != nil {
		t.Fatal("an account that left the store is found")
	}
}
