package store

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"
)

// The social lists hold every player's rows (114,000 friendships, 73,000 guestbook entries on 2026-12-30), and most
// requests want those of one avatar or one post. A rowIndex remembers where they are, so that nothing walks a whole list.
//
// It need not be told about a change. Rows are only ever added at one end of a list, so the row that was the newest must
// still be where the index expects it; then the rows past it are the new ones and are added. Anything else (the list
// replaced, a row removed by hand) moves that row, and the index is built again. takeRows removes rows without that: it tells
// the index first (forget). A row edited in place keeps its place. SocialMu guards it like the lists. Test builds compare it
// with a fresh one at every use.
//
// A row has a number for good, its place: the count of rows that were older when it came. gone are the places of removed
// rows, so the row at place p is the (p - gone below p)-th of those still there, counted from the old end.
type rowIndex[T any] struct {
	keys  func(*T) (a, b string) // what the row is found by; "" = nothing
	id    func(*T) [3]string     // names the row: its number and its keys, so that a number used again is another row
	front bool                   // new rows come first (posts, guestbook entries), so places are counted from the end

	n      int                // places given
	gone   []int32            // places of removed rows, ascending
	newest [3]string          // the row at the last place that is not gone
	at     map[string][]int32 // key -> places, oldest first; some may be gone
}

// maxGone is how many removed rows an index carries before it is built again.
const maxGone = 1024

var (
	friendRows = rowIndex[Friendship]{
		keys: func(f *Friendship) (string, string) { return f.A, f.B },
		id:   func(f *Friendship) [3]string { return [3]string{min(f.A, f.B), max(f.A, f.B)} }, // a new request can swap A and B
	}
	postRows = rowIndex[DiaryPost]{
		keys:  func(p *DiaryPost) (string, string) { return p.AvatarID, "" },
		id:    func(p *DiaryPost) [3]string { return [3]string{p.DiaryNo, p.AvatarID} },
		front: true,
	}
	entryRows = rowIndex[SavedGuestbookEntry]{
		keys:  func(e *SavedGuestbookEntry) (string, string) { return e.HostAvtNo, "" },
		id:    func(e *SavedGuestbookEntry) [3]string { return [3]string{e.GuestHistNo, e.HostAvtNo, e.GuestAvtNo} },
		front: true,
	}
	commentRows = rowIndex[DiaryComment]{
		keys: func(c *DiaryComment) (string, string) { return c.DiaryNo, "" },
		id:   commentID,
	}
	likeRows = rowIndex[DiaryLike]{
		keys: func(l *DiaryLike) (string, string) { return l.DiaryNo, "" },
		id:   likeID,
	}
	// The same lists by something else.
	postDayRows = rowIndex[DiaryPost]{
		keys:  func(p *DiaryPost) (string, string) { return postDay(p.RegDate), "" },
		id:    func(p *DiaryPost) [3]string { return [3]string{p.DiaryNo, p.AvatarID, p.RegDate} },
		front: true,
	}
	shareRows = rowIndex[DiaryPost]{
		keys: func(p *DiaryPost) (string, string) {
			if p.ScrapDiaryNo == "" {
				return "", ""
			}
			return p.ScrapAvatarID + "/" + p.ScrapDiaryNo, ""
		},
		id:    func(p *DiaryPost) [3]string { return [3]string{p.DiaryNo, p.ScrapAvatarID, p.ScrapDiaryNo} },
		front: true,
	}
	guestRows = rowIndex[SavedGuestbookEntry]{
		keys:  func(e *SavedGuestbookEntry) (string, string) { return e.GuestAvtNo, "" },
		id:    func(e *SavedGuestbookEntry) [3]string { return [3]string{e.GuestHistNo, e.HostAvtNo, e.GuestAvtNo} },
		front: true,
	}
	commenterRows = rowIndex[DiaryComment]{
		keys: func(c *DiaryComment) (string, string) { return c.CommentAvatarID, "" },
		id:   commentID,
	}
	likerRows = rowIndex[DiaryLike]{
		keys: func(l *DiaryLike) (string, string) { return l.LikeAvatarID, "" },
		id:   likeID,
	}
)

func commentID(c *DiaryComment) [3]string {
	return [3]string{c.CommentNo, c.DiaryNo, c.CommentAvatarID}
}
func likeID(l *DiaryLike) [3]string { return [3]string{l.LikeNo, l.DiaryNo, l.LikeAvatarID} }

const dayMs = 24 * 60 * 60 * 1000

// postDay is the UTC day number of a post's RegDate (Unix ms), "" when it is no number.
func postDay(regDate string) string {
	ms, err := strconv.ParseInt(regDate, 10, 64)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(ms/dayMs, 10)
}

// These lookups give the places of the rows in their list, in list order. The caller holds SocialMu and adds or removes
// no row of that list while it reads them.

// FriendRows are the places in Friendships of the rows that name aid.
func FriendRows(aid string) iter.Seq[int] { return friendRows.rows(Friendships, aid) }

// PostRows are the places in DiaryPosts of the posts of aid, newest first.
func PostRows(aid string) iter.Seq[int] { return postRows.rows(DiaryPosts, aid) }

// EntryRows are the places in GuestbookEntries of the entries in the guestbook of host, newest first.
func EntryRows(host string) iter.Seq[int] { return entryRows.rows(GuestbookEntries, host) }

// CommentRows are the places in DiaryComments of the comments on the post diaryNo.
func CommentRows(diaryNo string) iter.Seq[int] { return commentRows.rows(DiaryComments, diaryNo) }

// LikeRows are the places in DiaryLikes of the likes of the post diaryNo.
func LikeRows(diaryNo string) iter.Seq[int] { return likeRows.rows(DiaryLikes, diaryNo) }

// GuestRows are the places in GuestbookEntries of the entries that guest wrote, newest first.
func GuestRows(guest string) iter.Seq[int] { return guestRows.rows(GuestbookEntries, guest) }

// CommenterRows are the places in DiaryComments of the comments that aid wrote.
func CommenterRows(aid string) iter.Seq[int] { return commenterRows.rows(DiaryComments, aid) }

// LikerRows are the places in DiaryLikes of the likes that aid gave.
func LikerRows(aid string) iter.Seq[int] { return likerRows.rows(DiaryLikes, aid) }

// ShareRows are the places in DiaryPosts of the posts that share owner's post diaryNo, newest first.
func ShareRows(owner, diaryNo string) iter.Seq[int] {
	return shareRows.rows(DiaryPosts, owner+"/"+diaryNo)
}

// PostsSince are the places in DiaryPosts of the posts made from the day of since (Unix ms) to tomorrow, day by day, the
// newest day first. The first day is whole: the caller still compares the time. since 0 = every post.
func PostsSince(since int64) iter.Seq[int] {
	return func(yield func(int) bool) {
		if since <= 0 {
			for i := range DiaryPosts {
				if !yield(i) {
					return
				}
			}
			return
		}
		for day := time.Now().UnixMilli()/dayMs + 1; day >= since/dayMs; day-- {
			for i := range postDayRows.rows(DiaryPosts, strconv.FormatInt(day, 10)) {
				if !yield(i) {
					return
				}
			}
		}
	}
}

func (x *rowIndex[T]) rows(list []T, key string) iter.Seq[int] {
	x.sync(list)
	return func(yield func(int) bool) {
		one := func(p int32) bool {
			i, removed := slices.BinarySearch(x.gone, p)
			return removed || yield(x.index(list, int(p)-i))
		}
		if x.front {
			for _, p := range slices.Backward(x.at[key]) {
				if !one(p) {
					return
				}
			}
			return
		}
		for _, p := range x.at[key] {
			if !one(p) {
				return
			}
		}
	}
}

// index is where the n-th row from the old end is in list.
func (x *rowIndex[T]) index(list []T, n int) int {
	if x.front {
		return len(list) - 1 - n
	}
	return n
}

// sync brings the index to list.
func (x *rowIndex[T]) sync(list []T) {
	have := x.n - len(x.gone)
	if x.at == nil || len(x.gone) > maxGone || have > len(list) || have > 0 && x.id(&list[x.index(list, have-1)]) != x.newest {
		x.n, x.gone, x.at, have = 0, nil, map[string][]int32{}, 0
	}
	if have < len(list) {
		for ; have < len(list); have++ {
			a, b := x.keys(&list[x.index(list, have)])
			if a != "" {
				x.at[a] = append(x.at[a], int32(x.n))
			}
			if b != "" && b != a {
				x.at[b] = append(x.at[b], int32(x.n))
			}
			x.n++
		}
		x.newest = x.id(&list[x.index(list, have-1)])
	}
	if testing.Testing() {
		x.check(list)
	}
}

// forget takes the rows at places (ascending) of list out of the index. The caller then takes them out of the list.
func (x *rowIndex[T]) forget(list []T, places []int) {
	x.sync(list)
	order := slices.Clone(places) // counted from the old end, ascending
	if x.front {
		slices.Reverse(order)
	}
	gone := make([]int32, 0, len(x.gone)+len(order))
	at := 0
	for i, n := range order {
		order[i] = x.index(list, n) // index is its own inverse
		place := int32(order[i] + at)
		for at < len(x.gone) && x.gone[at] <= place { // rows removed before it
			gone = append(gone, x.gone[at])
			place++
			at++
		}
		gone = append(gone, place)
	}
	x.gone = append(gone, x.gone[at:]...)
	for n := len(list) - 1; n >= 0; n-- { // the newest that stays
		if i := len(order) - 1; i >= 0 && order[i] == n {
			order = order[:i]
			continue
		}
		x.newest = x.id(&list[x.index(list, n)])
		break
	}
}

// check panics when the index does not give what a walk over the list gives (test builds).
func (x *rowIndex[T]) check(list []T) {
	want, got := map[string][]int{}, map[string][]int{}
	for n := range list {
		i := x.index(list, n)
		a, b := x.keys(&list[i])
		for j, k := range []string{a, b} {
			if k != "" && (j == 0 || b != a) {
				want[k] = append(want[k], i)
			}
		}
	}
	for k, places := range x.at {
		for _, p := range places {
			if i, removed := slices.BinarySearch(x.gone, p); !removed {
				got[k] = append(got[k], x.index(list, int(p)-i))
			}
		}
	}
	if !maps.EqualFunc(want, got, slices.Equal[[]int]) {
		panic(fmt.Sprintf("store: the row index of %T is stale: %v, want %v", list, got, want))
	}
}

// takeRows takes the rows at places (ascending) out of *list and out of its indexes, which are all of that list's. It returns
// them and what puts them back, for a save that fails. The rows between the gaps and the new end move over the gaps, in place
// and once: few for the rows players remove, and never more than the list.
func takeRows[T any](list *[]T, places []int, xs ...*rowIndex[T]) (rows []T, undo func()) {
	if len(places) == 0 {
		return nil, func() {}
	}
	l := *list
	for _, i := range places {
		rows = append(rows, l[i])
	}
	for _, x := range xs {
		x.forget(l, places)
	}
	if n := len(places); xs[0].front {
		to := places[n-1] + 1 // rows from here on are in place
		for k := n - 1; k >= 0; k-- {
			from := 0
			if k > 0 {
				from = places[k-1] + 1
			}
			part := l[from:places[k]]
			copy(l[to-len(part):to], part)
			to -= len(part)
		}
		*list = l[n:]
	} else {
		to := places[0] // rows up to here are in place
		for k, i := range places {
			end := len(l)
			if k+1 < n {
				end = places[k+1]
			}
			to += copy(l[to:], l[i+1:end])
		}
		*list = l[:to]
	}
	left := *list
	return rows, func() { // rare, so simply a new list, and new indexes
		whole, from := make([]T, 0, len(left)+len(rows)), 0
		for n, i := range places {
			next := from + i - len(whole)
			whole = append(append(whole, left[from:next]...), rows[n])
			from = next
		}
		*list = append(whole, left[from:]...)
		for _, x := range xs {
			x.at = nil
		}
	}
}

// These take the rows at places (ascending, each once) out of their list and return them, with what puts them back for a
// save that fails. The rows after them move, so a place read before is not good any more. Caller holds SocialMu.

func TakePostsLocked(places ...int) ([]DiaryPost, func()) {
	return takeRows(&DiaryPosts, places, &postRows, &postDayRows, &shareRows)
}

func TakeEntriesLocked(places ...int) ([]SavedGuestbookEntry, func()) {
	return takeRows(&GuestbookEntries, places, &entryRows, &guestRows)
}

func TakeCommentsLocked(places ...int) ([]DiaryComment, func()) {
	return takeRows(&DiaryComments, places, &commentRows, &commenterRows)
}

func TakeLikesLocked(places ...int) ([]DiaryLike, func()) {
	return takeRows(&DiaryLikes, places, &likeRows, &likerRows)
}

// resetRowIndexesLocked forgets the indexes when the lists are replaced as a whole. Caller holds SocialMu.
func resetRowIndexesLocked() {
	friendRows.at, postRows.at, entryRows.at, commentRows.at, likeRows.at = nil, nil, nil, nil, nil
	postDayRows.at, shareRows.at, guestRows.at, commenterRows.at, likerRows.at = nil, nil, nil, nil, nil
	postRoom.buf, entryRoom.buf = nil, nil
}

// roomAhead adds rows at the front of a list without copying the list each time: the list is the end of buf, and the places
// before it are free.
type roomAhead[T any] struct{ buf []T }

var (
	postRoom  roomAhead[DiaryPost]
	entryRoom roomAhead[SavedGuestbookEntry]
)

// add returns list with row in front. A list that is not the end of buf (a row was removed, or no place is left) is copied
// once, with room for an eighth more.
func (r *roomAhead[T]) add(list []T, row T) []T {
	at := len(r.buf) - len(list)
	if at < 1 || len(list) == 0 || &r.buf[at] != &list[0] {
		at = max(256, len(list)/8)
		r.buf = make([]T, at+len(list))
		copy(r.buf[at:], list)
	}
	r.buf[at-1] = row
	return r.buf[at-1:]
}

// AddPostLocked puts post first in DiaryPosts, AddEntryLocked e first in GuestbookEntries. DiaryPosts[1:] is the list as it
// was, for a save that fails. Caller holds SocialMu.
func AddPostLocked(post DiaryPost) { DiaryPosts = postRoom.add(DiaryPosts, post) }

// AddEntryLocked: see AddPostLocked.
func AddEntryLocked(e SavedGuestbookEntry) { GuestbookEntries = entryRoom.add(GuestbookEntries, e) }

// UndoFriendLocked returns what puts the friendship row at place i back as it is now, or, for i < 0, takes off the row that
// is about to be added: for a save that fails. Caller holds SocialMu.
func UndoFriendLocked(i int) func() {
	if n := len(Friendships); i < 0 {
		return func() { Friendships = Friendships[:n] }
	}
	row := Friendships[i]
	return func() { Friendships[i] = row }
}
