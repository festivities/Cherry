package web

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
)

// The Suggested tab of Add Friends: newbieRecommendList of the buddy sync reply (client facts: spec 2.2). Rows are friends of
// friends first (most accepted friends in common; at most suggested.mutual_max rows; intro = mutual_text with the count), then
// players connected within active_hours (accounts created within new_account_days first, then the viewer's country when
// same_country_first, then the most recent connection). The order rotates every rotate_minutes. Rows carry status -1: the
// client drops status 2 and 4 rows from this list. Never suggested: the viewer, anyone with any friendship row with the viewer,
// anyone the viewer blocked or who blocked the viewer, banned or deleted accounts, the synthetic friend, the retired ids and
// the official accounts (economy/official.go). The settings are data/friends.json (hot).

// newbieRow is one row of newbieRecommendList: a buddy row plus the intro and birthDayTime keys of a recommendation.
type newbieRow struct {
	buddyRow
	Intro        string `json:"intro"`
	BirthDayTime string `json:"birthDayTime"`
}

// suggestSnapshot is what the Suggested tab reads from the whole server: the live accounts (profile, creation, country,
// last connection) and the accepted friendships. It is rebuilt at most once a minute; the viewer's own relations and the rows
// it returns are read live (store.SuggestRelationsOf, store.SuggestLive).
//
// ponytail: a friendship or a ban that changed in the last 60 s can still be in the 2-hop walk or the fill pool. The rows
// are checked against the live accounts, so a banned or deleted player is never shown; a new friendship only shows up after
// the next rebuild.
type suggestSnapshot struct {
	built    time.Time
	accounts []store.SuggestCandidate // the last connected first
	index    map[string]int           // avatar id -> position in accounts
	friends  map[string][]string      // accepted friendships, both directions
	blockers map[string][]string      // avatar id -> who blocked it
}

// suggestStale is how old a snapshot may be before the next request rebuilds it.
const suggestStale = time.Minute

var (
	suggestCur      atomic.Pointer[suggestSnapshot]
	suggestBuilding sync.Mutex   // one rebuild at a time; requests wait for it and then use the new snapshot
	suggestBuilds   atomic.Int64 // rebuilds since start (the tests check the cadence)
)

// suggestSnapshotAt returns the snapshot for now, rebuilding it when it is older than suggestStale.
func suggestSnapshotAt(now time.Time) *suggestSnapshot {
	if s := suggestCur.Load(); s != nil && now.Sub(s.built) < suggestStale {
		return s
	}
	suggestBuilding.Lock()
	defer suggestBuilding.Unlock()
	if s := suggestCur.Load(); s != nil && now.Sub(s.built) < suggestStale {
		return s
	}
	s := buildSuggestSnapshot(now)
	suggestBuilds.Add(1)
	suggestCur.Store(s)
	return s
}

// buildSuggestSnapshot copies the accounts and the friendship pairs, each under its own lock, and builds the maps outside them.
func buildSuggestSnapshot(now time.Time) *suggestSnapshot {
	pool := store.SuggestPool()
	edges := store.AcceptedEdges()
	s := &suggestSnapshot{
		built:    now,
		accounts: pool,
		index:    make(map[string]int, len(pool)),
		friends:  make(map[string][]string, 2*len(edges)),
		blockers: map[string][]string{},
	}
	slices.SortStableFunc(pool, func(a, b store.SuggestCandidate) int { return b.Connected.Compare(a.Connected) })
	for i, c := range pool {
		s.index[c.Aid] = i
		for _, b := range c.Blocked {
			s.blockers[b] = append(s.blockers[b], c.Aid)
		}
	}
	for _, e := range edges {
		s.friends[e[0]] = append(s.friends[e[0]], e[1])
		s.friends[e[1]] = append(s.friends[e[1]], e[0])
	}
	return s
}

// suggestPick is a candidate with its ranking keys.
type suggestPick struct {
	c     *store.SuggestCandidate // in the snapshot; small to move in the sorts
	mut   int                     // accepted friends in common with the viewer
	conn  int64                   // the rotation window of the last connection
	hash  uint64                  // the rotation hash for this window
	fresh bool                    // created within new_account_days
	same  bool                    // in the viewer's country
}

// suggestedRows is newbieRecommendList for viewer at now: at most rules.MaxRows rows, friends of friends first. It returns a
// non-nil slice (the client needs an array, never an object).
func suggestedRows(viewer store.AccountSnapshot, now time.Time) []newbieRow {
	rules := economy.SuggestRulesInUse()
	snap := suggestSnapshotAt(now)
	rel := store.SuggestRelationsOf(viewer.Aid)
	for _, aid := range snap.blockers[viewer.Aid] {
		rel.Excluded[aid] = true
	}
	official := economy.OfficialAidSet()
	excluded := func(aid string) bool { return rel.Excluded[aid] || official[aid] }
	windowSecs := int64(rules.RotateMinutes * 60)
	window := now.Unix() / windowSecs
	rotation := func(cand string) uint64 { return suggestRotation(viewer.Aid, cand, window) }
	// Connection times are compared by rotation window: exact times almost never tie, so the rotation hash would never
	// apply. Players connected in the same window are ordered by the hash, which changes once per window.
	connected := func(c *store.SuggestCandidate) int64 {
		if c.Connected.IsZero() {
			return 0
		}
		return c.Connected.Unix() / windowSecs
	}

	// Friends of friends: the candidates with the most accepted friends in common with the viewer.
	mutual := map[string]int{}
	for _, f := range rel.Friends {
		for _, c := range snap.friends[f] {
			if !excluded(c) {
				mutual[c]++
			}
		}
	}
	var fof []suggestPick
	for aid, n := range mutual {
		if i, ok := snap.index[aid]; ok {
			fof = append(fof, suggestPick{c: &snap.accounts[i], mut: n, conn: connected(&snap.accounts[i]), hash: rotation(aid)})
		}
	}
	sort.Slice(fof, func(i, j int) bool {
		a, b := &fof[i], &fof[j]
		switch {
		case a.mut != b.mut:
			return a.mut > b.mut
		case a.conn != b.conn:
			return a.conn > b.conn
		case a.hash != b.hash:
			return a.hash < b.hash
		}
		return a.c.Aid < b.c.Aid
	})
	if len(fof) > rules.MutualMax {
		fof = fof[:rules.MutualMax]
	}
	if len(fof) > rules.MaxRows {
		fof = fof[:rules.MaxRows]
	}
	taken := make(map[string]bool, len(fof))
	for _, p := range fof {
		taken[p.c.Aid] = true
	}

	// Fill-up: players connected within the active window, ranked by the account rules.
	var fill []suggestPick
	if need := rules.MaxRows - len(fof); need > 0 {
		activeSince := now.Add(-time.Duration(rules.ActiveHours) * time.Hour)
		newSince := now.Add(-time.Duration(rules.NewAccountDays) * 24 * time.Hour).UnixMilli()
		for i := range snap.accounts {
			c := &snap.accounts[i]
			if c.Connected.IsZero() || c.Connected.Before(activeSince) {
				break // so are all after it
			}
			if taken[c.Aid] || excluded(c.Aid) {
				continue
			}
			fill = append(fill, suggestPick{
				c:     c,
				conn:  connected(c),
				hash:  rotation(c.Aid),
				fresh: rules.NewAccountDays > 0 && c.Created > 0 && c.Created >= newSince,
				same:  rules.SameCountryFirst && viewer.Country != "" && c.Country == viewer.Country,
			})
		}
		sort.Slice(fill, func(i, j int) bool {
			a, b := &fill[i], &fill[j]
			switch {
			case a.fresh != b.fresh:
				return a.fresh
			case a.same != b.same:
				return a.same
			case a.conn != b.conn:
				return a.conn > b.conn
			case a.hash != b.hash:
				return a.hash < b.hash
			}
			return a.c.Aid < b.c.Aid
		})
		if len(fill) > need {
			fill = fill[:need]
		}
	}

	// The rows are checked against the live accounts now (a ban or a deleted account since the snapshot is dropped).
	aids := make([]string, 0, len(fof)+len(fill))
	for _, p := range fof {
		aids = append(aids, p.c.Aid)
	}
	for _, p := range fill {
		aids = append(aids, p.c.Aid)
	}
	live := store.SuggestLive(viewer.Aid, aids) // also drops who blocked the viewer since the snapshot
	rows := make([]newbieRow, 0, len(aids))
	for _, p := range fof {
		if live[p.c.Aid] {
			rows = append(rows, newSuggestRow(p.c, fmt.Sprintf(rules.MutualText, p.mut)))
		}
	}
	for _, p := range fill {
		if live[p.c.Aid] {
			rows = append(rows, newSuggestRow(p.c, ""))
		}
	}
	return rows
}

// newSuggestRow is one newbieRecommendList row: sDataBuddy fields with status -1 and birthDayTime "".
func newSuggestRow(c *store.SuggestCandidate, intro string) newbieRow {
	img, _, bg := c.Profile.Fields()
	return newbieRow{
		buddyRow: buddyRow{
			AvatarNo: c.Aid, AvatarName: c.Name, BuddyAvatarNo: c.Aid, Status: -1, FriendStatus: -1,
			LineBuddyYn: "N", Mid: c.Aid, ProfileImageURL: img, ObsProfileImagePath: img, Bg: bg,
		},
		Intro: intro,
	}
}

// suggestRotation orders candidates within one rotation window: FNV-1a of the viewer, the candidate and the window number,
// then a splitmix64 finaliser. Plain FNV with the window last barely moved the order of similar avatar ids (the window only
// reaches the low bits); the finaliser spreads every bit of the window over the whole value.
func suggestRotation(viewer, cand string, window int64) uint64 {
	h := fnv.New64a()
	var w [8]byte
	binary.BigEndian.PutUint64(w[:], uint64(window))
	h.Write(w[:])
	h.Write([]byte(viewer))
	h.Write([]byte{0})
	h.Write([]byte(cand))
	x := h.Sum64()
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
