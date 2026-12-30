package store

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"testing"
)

// The social lists hold every player's rows (114,000 friendships, 73,000 guestbook entries on 2026-12-30), and most
// requests want those of one avatar or one post. A rowIndex remembers where they are, so that nothing walks a whole list.
//
// It is never told about a change. Rows are only ever added at one end of a list, so the row that was the newest must still
// be where the index expects it; then the rows past it are the new ones and are added. Anything else (a row removed, the
// list replaced) moves that row, and the index is built again. A row edited in place keeps its place. SocialMu guards it
// like the lists. Test builds compare it with a fresh one at every use.
type rowIndex[T any] struct {
	keys  func(*T) (a, b string) // what the row is found by; "" = nothing
	id    func(*T) [3]string     // names the row: its number and its keys, so that a number used again is another row
	front bool                   // new rows come first (posts, guestbook entries), so places are counted from the end

	n      int                // rows indexed
	newest [3]string          // the last of them
	at     map[string][]int32 // key -> places, oldest first
}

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
		id:   func(c *DiaryComment) [3]string { return [3]string{c.CommentNo, c.DiaryNo, c.CommentAvatarID} },
	}
	likeRows = rowIndex[DiaryLike]{
		keys: func(l *DiaryLike) (string, string) { return l.DiaryNo, "" },
		id:   func(l *DiaryLike) [3]string { return [3]string{l.LikeNo, l.DiaryNo, l.LikeAvatarID} },
	}
)

// The five lookups give the places of the rows in their list, in list order. The caller holds SocialMu and adds or removes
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

func (x *rowIndex[T]) rows(list []T, key string) iter.Seq[int] {
	x.sync(list)
	places, last := x.at[key], len(list)-1
	return func(yield func(int) bool) {
		if x.front {
			for _, p := range slices.Backward(places) {
				if !yield(last - int(p)) {
					return
				}
			}
			return
		}
		for _, p := range places {
			if !yield(int(p)) {
				return
			}
		}
	}
}

// index is where the row at a place is in list.
func (x *rowIndex[T]) index(list []T, place int) int {
	if x.front {
		return len(list) - 1 - place
	}
	return place
}

// sync brings the index to list.
func (x *rowIndex[T]) sync(list []T) {
	if x.at == nil || x.n > len(list) || x.n > 0 && x.id(&list[x.index(list, x.n-1)]) != x.newest {
		x.n, x.at = 0, map[string][]int32{}
	}
	if x.n < len(list) {
		for p := x.n; p < len(list); p++ {
			a, b := x.keys(&list[x.index(list, p)])
			if a != "" {
				x.at[a] = append(x.at[a], int32(p))
			}
			if b != "" && b != a {
				x.at[b] = append(x.at[b], int32(p))
			}
		}
		x.n = len(list)
		x.newest = x.id(&list[x.index(list, x.n-1)])
	}
	if testing.Testing() {
		x.check(list)
	}
}

// check panics when the index is not what a fresh one would be (test builds).
func (x *rowIndex[T]) check(list []T) {
	fresh := map[string][]int32{}
	for p := range list {
		a, b := x.keys(&list[x.index(list, p)])
		for i, k := range []string{a, b} {
			if k != "" && (i == 0 || b != a) {
				fresh[k] = append(fresh[k], int32(p))
			}
		}
	}
	if !maps.EqualFunc(fresh, x.at, slices.Equal[[]int32]) {
		panic(fmt.Sprintf("store: the row index of %T is stale: %v, want %v", list, x.at, fresh))
	}
}

// resetRowIndexesLocked forgets the indexes when the lists are replaced as a whole. Caller holds SocialMu.
func resetRowIndexesLocked() {
	friendRows.at, postRows.at, entryRows.at, commentRows.at, likeRows.at = nil, nil, nil, nil, nil
}
