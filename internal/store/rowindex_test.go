package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"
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
// end, rows removed by hand and with takeRows, one or several, some of them put back (a failed save), a row added and taken
// back whose number another avatar gets, several changes between two reads, a list that is cloned, and one that is replaced.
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
	for step := range 5000 {
		for range 1 + rng.IntN(3) {
			switch k := rng.IntN(20); {
			case k < 11:
				no++
				add(row(no, key(), key()))
			case k == 11 && len(list) > 0:
				i := rng.IntN(len(list))
				list = slices.Delete(slices.Clone(list), i, i+1)
			case k < 16 && len(list) > 0:
				before := slices.Clone(list)
				var places []int
				for range 1 + rng.IntN(4) {
					i := rng.IntN(len(list))
					if near := rng.IntN(len(list)); rng.IntN(2) == 0 && near < 6 { // often a new row, as players do
						if i = near; !x.front {
							i = len(list) - 1 - near
						}
					}
					places = append(places, i)
				}
				slices.Sort(places)
				places = slices.Compact(places)
				rows, undo := takeRows(&list, places, &x)
				var left []T
				for i, v := range before {
					if n, gone := slices.BinarySearch(places, i); !gone {
						left = append(left, v)
					} else if x.id(&v) != x.id(&rows[n]) {
						t.Fatalf("step %d: row %d of the taken ones is another", step, n)
					}
				}
				same := func(a, b T) bool { return x.id(&a) == x.id(&b) }
				if !slices.EqualFunc(list, left, same) {
					t.Fatalf("step %d: taking %v of %d rows left the wrong ones", step, places, len(before))
				}
				if rng.IntN(4) == 0 {
					undo()
					if !slices.EqualFunc(list, before, same) {
						t.Fatalf("step %d: the undo of %v gives another list", step, places)
					}
				}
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
		x.at, x.gone, x.n, x.id = nil, nil, 0, func(f *Friendship) [3]string { return [3]string{f.State, f.A, f.B} } // pairs repeat here, so they have a number
		testRowIndex(t, x, func(no int, a, b string) Friendship { return Friendship{A: a, B: b, State: fmt.Sprint(no)} })
	})
	t.Run("new rows first", func(t *testing.T) {
		x := entryRows
		x.at, x.gone, x.n = nil, nil, 0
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

// TestAddInFront: rows added in front, taken back (a failed save), removed and added again always give the list a plain copy
// gives, an older view of the list never changes, and most adds copy nothing.
func TestAddInFront(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	var room roomAhead[int]
	var list, want []int
	copies := 0
	for n := range 5000 {
		old, oldWant := list, slices.Clone(want)
		buf := len(room.buf)
		var first *int
		if buf > 0 {
			first = &room.buf[0]
		}
		list, want = room.add(list, n), append([]int{n}, want...)
		if first == nil || &room.buf[0] != first {
			copies++
		}
		if !slices.Equal(old, oldWant) {
			t.Fatalf("add %d changed the list as it was", n)
		}
		switch k := rng.IntN(100); {
		case k < 10: // the save failed
			list, want = list[1:], want[1:]
		case k == 10 && len(list) > 5: // a row in the middle goes
			i := rng.IntN(len(list))
			list, want = slices.Delete(slices.Clone(list), i, i+1), slices.Delete(want, i, i+1)
		}
		if len(want) > 600 {
			list, want = slices.Clone(list[:300]), want[:300]
		}
		if !slices.Equal(list, want) {
			t.Fatalf("after add %d: %v, want %v", n, list, want)
		}
	}
	if copies > 150 { // about one per removal and per shortened list
		t.Errorf("%d of 5000 adds copied the list", copies)
	}
}

// TestUndoFriend: the undo puts a changed row back and takes an added one off.
func TestUndoFriend(t *testing.T) {
	SocialMu.Lock()
	defer SocialMu.Unlock()
	defer func(old []Friendship) { Friendships = old; resetRowIndexesLocked() }(Friendships)
	was := []Friendship{{"1", "2", "accepted"}, {"3", "1", "pending"}}
	Friendships = slices.Clone(was)
	undo := UndoFriendLocked(1)
	Friendships[1] = Friendship{"1", "3", "accepted"}
	undo()
	undo = UndoFriendLocked(-1)
	Friendships = append(Friendships, Friendship{"4", "5", "pending"})
	if FriendshipIndex("5", "4", "pending") != 2 {
		t.Error("the new row is not found")
	}
	undo()
	if !slices.Equal(Friendships, was) || FriendshipIndex("5", "4", "") != -1 {
		t.Errorf("after the undo: %v", Friendships)
	}
}

// TestPostsSince: the posts of the window's days, whatever place an old post has (a restored avatar's come first).
func TestPostsSince(t *testing.T) {
	SocialMu.Lock()
	defer SocialMu.Unlock()
	defer func(old []DiaryPost) { DiaryPosts = old; resetRowIndexesLocked() }(DiaryPosts)
	now := time.Now().UnixMilli()
	at := func(days int64) string { return fmt.Sprint(now - days*dayMs) }
	DiaryPosts = []DiaryPost{{DiaryNo: "1", RegDate: at(40)}, {DiaryNo: "9", RegDate: at(0)}, {DiaryNo: "8", RegDate: at(2)}, {DiaryNo: "7", RegDate: "x"}, {DiaryNo: "6", RegDate: at(9)}}
	nos := func(since int64) (out []string) {
		for i := range PostsSince(since) {
			out = append(out, DiaryPosts[i].DiaryNo)
		}
		slices.Sort(out)
		return out
	}
	if got := nos(now - 3*dayMs); !slices.Equal(got, []string{"8", "9"}) {
		t.Errorf("three days = %v, want 8 and 9", got)
	}
	if got := nos(0); len(got) != 5 {
		t.Errorf("no window = %v, want all five", got)
	}
}

// TestRandomAccount: only accounts that fit come, all of them do, and none is found when none fits.
func TestRandomAccount(t *testing.T) {
	restore := ClearMemoryForTest()
	defer restore()
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	if RandomAccountLocked(func(*Account) bool { return true }) != nil {
		t.Fatal("an account from an empty store")
	}
	for i := range 3000 {
		accountList = append(accountList, &Account{Aid: fmt.Sprint(i)})
	}
	for _, fit := range []int{1500, 2} { // easy to hit, and hardly ever
		seen := map[string]bool{}
		for range 200 {
			acc := RandomAccountLocked(func(a *Account) bool { n, _ := strconv.Atoi(a.Aid); return n < fit })
			if n, _ := strconv.Atoi(acc.Aid); n >= fit {
				t.Fatalf("%s does not fit", acc.Aid)
			}
			seen[acc.Aid] = true
		}
		if len(seen) < min(fit, 100) {
			t.Errorf("%d different accounts of %d", len(seen), fit)
		}
	}
	if RandomAccountLocked(func(*Account) bool { return false }) != nil {
		t.Error("an account that does not fit")
	}
}

// TestGoneAids: an aid without an account is searched once; a number not given yet, a restored avatar and the undo of a
// failed delete are found all the same.
func TestGoneAids(t *testing.T) {
	restore := ClearMemoryForTest()
	defer restore()
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	defer func(n uint64) { NextAvatarID = n }(NextAvatarID)
	NextAvatarID = 7002
	acc, err := insertAccountLocked(&Account{AccessToken: "gone-tok", Aid: "0", Identity: "dev:gone"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if AccountByAidLocked("7002") != nil || AccountByAidLocked("7003") != nil {
			t.Fatal("an account for an aid nobody has")
		}
	}
	if !goneAids["7002"] || goneAids["7003"] {
		t.Fatalf("gone = %v, want 7002 only: 7003 is not given yet", goneAids)
	}
	NextAvatarID, acc.Aid = 7003, "7003" // as create/avatar gives it
	if AccountByAidLocked("7003") != acc {
		t.Fatal("the new avatar is not found")
	}
	undo, err := ResetIdentityLocked(acc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if AccountByAidLocked("7003") != nil || !goneAids["7003"] {
		t.Fatal("the deleted avatar is still there")
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if AccountByAidLocked("7003") != acc {
		t.Fatal("the avatar of an undone delete is not found")
	}
}
