package store

import (
	"maps"
	"strings"
)

// The switches of Settings > Privacy, by the client's names (ResSettingAll_PL 0x1b2f8a0), that Cherry obeys. All count as
// on until the player switches one off.
const (
	PrivacySearch         = "searchYn"           // Allow Search: found by name or Avatar Code, shown in Suggested
	PrivacyFriendApply    = "friendApplyYn"      // Allow Friend Requests
	PrivacyVisit          = "friendNotOnlyVisit" // Allow everyone to visit: off, only friends enter the room and the Garden
	PrivacyGlobalSearch   = "globalSearchYn"     // Search Others Globally
	PrivacyOnGlobalSearch = "myGlobalSearchYn"   // Display on Global Search
	PrivacyGlobalVisit    = "globalVisitYn"      // Visit Others Globally
	PrivacyOnGlobalVisit  = "myGlobalVisitYn"    // Allow Random Global Visits
	PrivacyShare          = "myDiaryScrapYn"     // Allow your posts to be shared
	PrivacyFriendPosts    = "frndDiaryRcvYn"     // Diary Entry Notifications: Posts from Friends
	PrivacyOfficialPosts  = "brndDiaryRcvYn"     // Posts from Official Avatars
	PrivacyMyPosts        = "myDiaryNotiYn"      // When You Post
)

// privacyDefaults holds every privacy switch the client reads; one that is missing from setting/all counts as off there.
// notOnlyLineYn (Allow Non-LINE friends), nearbyFriendsYn (its feature ended with the original game), gameApplyYn and
// foafSearchYn (neither is on the screen) are kept for the player and do nothing.
var privacyDefaults = map[string]bool{
	PrivacySearch: true, PrivacyFriendApply: true, PrivacyVisit: true, PrivacyGlobalSearch: true, PrivacyOnGlobalSearch: true,
	PrivacyGlobalVisit: true, PrivacyOnGlobalVisit: true, PrivacyShare: true, PrivacyFriendPosts: true, PrivacyOfficialPosts: true,
	PrivacyMyPosts: true, "notOnlyLineYn": true, "nearbyFriendsYn": false, "gameApplyYn": true, "foafSearchYn": true,
}

// IsPrivacySwitch reports whether the client has a privacy switch called name.
func IsPrivacySwitch(name string) bool {
	_, ok := privacyDefaults[name]
	return ok
}

// PrivacySettings is every privacy switch with the player's saved choices applied.
func PrivacySettings(saved map[string]bool) map[string]bool {
	out := maps.Clone(privacyDefaults)
	maps.Copy(out, saved)
	return out
}

// PrivacyOnLocked reports whether acc has the switch name on. Caller holds AccountsMu.
func PrivacyOnLocked(acc *Account, name string) bool {
	if acc != nil {
		if on, ok := acc.Privacy[name]; ok {
			return on
		}
	}
	return privacyDefaults[name]
}

// PrivacyOn is PrivacyOnLocked for an avatar id; an unknown one has the defaults.
func PrivacyOn(aid, name string) bool {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	return PrivacyOnLocked(AccountByAidLocked(aid), name)
}

// MayMeetGlobally applies the Global switches to a pair of players: always true within one country (a player whose country
// is not known counts as the same), else the viewer must have its own switch on and the other one theirs. Caller holds
// AccountsMu; viewer may be nil.
func MayMeetGlobally(viewer, other *Account, viewerSwitch, otherSwitch string) bool {
	if viewer == nil || viewer.Country == "" || other.Country == "" || strings.EqualFold(viewer.Country, other.Country) {
		return true
	}
	return PrivacyOnLocked(viewer, viewerSwitch) && PrivacyOnLocked(other, otherSwitch)
}

// MayVisit reports whether viewer may enter owner's room and Garden: the owner lets everyone in, or they are friends. It
// takes AccountsMu and SocialMu, one after the other.
func MayVisit(viewer, owner string) bool {
	if viewer == owner || PrivacyOn(owner, PrivacyVisit) {
		return true
	}
	SocialMu.Lock()
	defer SocialMu.Unlock()
	return FriendshipIndex(viewer, owner, "accepted") >= 0
}
