package web

import (
	"strconv"
	"sync/atomic"
	"time"

	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// What one player may write in a game day and hold (PLAN 8.6b part 5): the player limits of store.Limits, which the owner
// changes on Owner Settings ("Player limits"). They apply in identity modes only: the lab keeps every write. Active players
// do come near them (200 guestbook entries a day were reached on 2026-12-27). Each count scans the in-memory list it
// counts, O(n) per write; ponytail: per-player counters if the lists grow. Over a cap the route's own refusal answers, which
// is the shape the client already handles there. Callers hold store.SocialMu (the counts) or store.AccountsMu (the pins).

// liveLimits is what ApplyLimits made live last, so a check under a lock never waits for the database. nil (the tests'
// default) means the configured set.
var liveLimits atomic.Pointer[store.Limits]

// playerCaps is the player limits in effect: all 0 (off) outside the identity modes.
func playerCaps() store.Limits {
	if !config.IdentityMode() {
		return store.Limits{}
	}
	if l := liveLimits.Load(); l != nil {
		return *l
	}
	return store.ConfiguredLimits(config.Current())
}

// reached reports whether n uses up limit; a limit of 0 is off.
func reached(n, limit int) bool { return limit > 0 && n >= limit }

// onGameDay reports whether the millisecond timestamp ms falls in game day (economy.AttendDayKey, the day starts at 06:00 JST).
func onGameDay(ms string, day int64) bool {
	n, err := strconv.ParseInt(ms, 10, 64)
	return err == nil && economy.AttendDayKey(time.UnixMilli(n)) == day
}

// todayKey is the game day of the current time.
func todayKey() int64 { return economy.AttendDayKey(time.Now()) }

// postsToday counts the diary posts aid wrote on day. Caller holds SocialMu.
func postsToday(aid string, day int64) int {
	n := 0
	for i := range store.PostRows(aid) {
		p := &store.DiaryPosts[i]
		if p.AvatarID == aid && onGameDay(p.RegDate, day) {
			n++
		}
	}
	return n
}

// entriesToday counts the guestbook entries aid wrote on day. Caller holds SocialMu.
func entriesToday(aid string, day int64) int {
	n := 0
	for i := range store.GuestRows(aid) {
		e := &store.GuestbookEntries[i]
		if e.GuestAvtNo == aid && onGameDay(e.RegYmdt, day) {
			n++
		}
	}
	return n
}

// commentsToday counts the diary comments aid wrote on day. Caller holds SocialMu.
func commentsToday(aid string, day int64) int {
	n := 0
	for i := range store.CommenterRows(aid) {
		c := &store.DiaryComments[i]
		if c.CommentAvatarID == aid && onGameDay(c.Date, day) {
			n++
		}
	}
	return n
}

// likesToday counts the diary likes aid made on day. Caller holds SocialMu.
func likesToday(aid string, day int64) int {
	n := 0
	for i := range store.LikerRows(aid) {
		l := &store.DiaryLikes[i]
		if l.LikeAvatarID == aid && onGameDay(l.Date, day) {
			n++
		}
	}
	return n
}

// friendCountLocked counts aid's friendships in state; outgoing counts only the applications aid sent (state pending).
// Caller holds SocialMu.
func friendCountLocked(aid, state string, outgoing bool) int {
	n := 0
	for i := range store.FriendRows(aid) {
		f := &store.Friendships[i]
		switch {
		case f.State != state:
		case outgoing && f.A == aid, !outgoing && (f.A == aid || f.B == aid):
			n++
		}
	}
	return n
}

// Protocol caps, all modes: a count the stock client never exceeds (the sizes are its own, see each comment).
const (
	sessionStatusMax     = 200 // aids in one /v4/session/status request: the client sends chunks of 200
	createAvatarMaxItems = 64  // item codes in one /v4/create/avatar: a creation names a handful of parts
	avatarSaveMaxItems   = 128 // items in one /v4/avatar/save/v2 outfit: the worn set, a few dozen at most
)

// The refusals of a friend step at the friend limit. The friend lists, the search and Suggested show the client's own text for
// them on a request and on an accept (NaRecommendListPopup::showFriendApplyError 0x19f8b54); the profile card has one fixed
// text for every refusal but 19500 and 19501.
const (
	friendOtherFullBody = `{"errorCode":"19503"}` // string 4045 "Cannot send Friend Request as this avatar has reached the max no. of friends."
	friendSelfFullBody  = `{"errorCode":"19504"}` // string 4046 "Cannot send Friend Request as you have reached the max no. of friends."
)

// friendRefusalLocked is the reply body that refuses a friend step past a player's limit, "" when there is room: a new friend
// needs room on both sides, already when the request is sent, and a new request room for one more unanswered one (no text of
// the client fits that: "Network Error"). accept is the accept route; i is the friendship's index (-1 for none). Caller
// holds SocialMu.
func friendRefusalLocked(actor, other string, accept bool, i int) string {
	state, incoming := "removed", false // no row is like a removed one
	if i >= 0 {
		state = store.Friendships[i].State
		incoming = state == "pending" && store.Friendships[i].B == actor
	}
	if !incoming && (accept || state != "removed") {
		return "" // nothing to accept, already friends, or already asked: no new row
	}
	caps := playerCaps()
	switch {
	case reached(friendCountLocked(actor, "accepted", false), caps.Friends):
		return friendSelfFullBody
	case reached(friendCountLocked(other, "accepted", false), caps.Friends):
		return friendOtherFullBody
	case !incoming && reached(friendCountLocked(actor, "pending", true), caps.FriendRequests):
		return httpx.BadRequestBody
	}
	return ""
}
