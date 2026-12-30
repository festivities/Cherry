package store

import (
	"slices"
	"time"
)

// Reads for the Suggested tab and the official brand list (internal/web/suggested.go, officialgm.go). Lock order:
// AccountsMu, then lastIPMu, then SocialMu; no function here calls another one that takes a lock it holds.

// SuggestCandidate is one live account the Suggested tab may offer: its row fields, its creation time (Unix ms, 0 when
// unknown), its country and its last connection (zero when none is known).
type SuggestCandidate struct {
	Aid       string
	Name      string
	Country   string
	Created   int64
	Connected time.Time
	Profile   ProfileImage
	Blocked   []string // whom it blocked
}

// SuggestPool returns every live account (a real avatar, not banned) that may be suggested, in account table order.
func SuggestPool() []SuggestCandidate {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	out := make([]SuggestCandidate, 0, len(accountList))
	for _, acc := range accountList {
		if acc.Aid == "0" || acc.Aid == "" || acc.Ban != nil || !PrivacyOnLocked(acc, PrivacySearch) || !PrivacyOnLocked(acc, PrivacyFriendApply) {
			continue // also anyone who does not want to be found or asked
		}
		var connected time.Time
		if rs := accountRows[acc]; rs != nil {
			connected = lastSeenOf(rs.id)
		}
		out = append(out, SuggestCandidate{
			Aid: acc.Aid, Name: acc.Name, Country: acc.Country, Created: acc.AvatarCreated,
			Connected: connected, Profile: acc.ProfileImage, Blocked: acc.Blocked, // replaced as a whole, never edited
		})
	}
	return out
}

// AcceptedEdges copies every accepted friendship as its pair of avatar ids.
func AcceptedEdges() [][2]string {
	SocialMu.Lock()
	defer SocialMu.Unlock()
	var out [][2]string
	for _, f := range Friendships {
		if f.State == "accepted" {
			out = append(out, [2]string{f.A, f.B})
		}
	}
	return out
}

// SuggestRelations is the viewer's live social state for the Suggested tab.
type SuggestRelations struct {
	Friends  []string        // the viewer's accepted friends
	Excluded map[string]bool // the viewer, any avatar with a friendship row with the viewer (any state), whom the viewer blocked, the synthetic friend and the retired ids
}

// SuggestRelationsOf reads the viewer's relations as they are now.
func SuggestRelationsOf(viewer string) SuggestRelations {
	rel := SuggestRelations{Excluded: map[string]bool{viewer: true, FriendAID: true}}
	for _, aid := range RetiredAvatarIDs {
		rel.Excluded[aid] = true
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	if acc := AccountByAidLocked(viewer); acc != nil {
		for _, aid := range acc.Blocked {
			rel.Excluded[aid] = true
		}
	}
	SocialMu.Lock()
	defer SocialMu.Unlock()
	for i := range FriendRows(viewer) {
		f := &Friendships[i]
		var other string
		switch viewer {
		case f.A:
			other = f.B
		case f.B:
			other = f.A
		default:
			continue
		}
		rel.Excluded[other] = true
		if f.State == "accepted" {
			rel.Friends = append(rel.Friends, other)
		}
	}
	return rel
}

// SuggestLive returns the avatar ids among aids that are live accounts now (a real avatar, not banned) and have not blocked
// viewer ("" = nobody).
func SuggestLive(viewer string, aids []string) map[string]bool {
	out := make(map[string]bool, len(aids))
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	for _, aid := range aids {
		if aid == "0" || aid == "" {
			continue
		}
		if acc := AccountByAidLocked(aid); acc != nil && acc.Ban == nil && (viewer == "" || !slices.Contains(acc.Blocked, viewer)) {
			out[aid] = true
		}
	}
	return out
}

// DiaryAuthors returns which of aids has written a Diary post (any visibility).
func DiaryAuthors(aids []string) map[string]bool {
	out := map[string]bool{}
	SocialMu.Lock()
	defer SocialMu.Unlock()
	for _, aid := range aids {
		for range PostRows(aid) {
			out[aid] = true
			break
		}
	}
	return out
}
