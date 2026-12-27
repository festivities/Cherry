package store

import "maps"

// NotiConfig is what a player saved on Settings > Notifications: the client's own switch names (sDataNotiConfig::SetData
// 0x1a8b3b0) and the Do Not Disturb times ("HHMM").
type NotiConfig struct {
	On    map[string]bool `json:"on,omitempty"`
	Start string          `json:"start,omitempty"`
	End   string          `json:"end,omitempty"`
}

// The switches the server itself obeys: the client asks only for the master switches onlineNotiYn and ingameNotiYn before
// it shows a banner.
const (
	NotiOnline    = "onlineNotiYn" // the master switch: off, the client shows only a staff notice (lpn noticeRoute)
	NotiMessage   = "onlineMessageNotiYn"
	NotiFriend    = "onlineFriendNotiYn"
	NotiNews      = "onlineNewsNotiYn"
	NotiCircle    = "onlineCircleNotiYn"
	NotiFootprint = "onlineFootstepNotiYn"
	NotiSquare    = "squareInvtNotiYn"
)

// notiDefaults holds every switch the client reads. A switch missing from the reply counts as off there: until 2026-12-27
// that silenced the notices the phone schedules itself (pushNotiYn and petNotiYn gate the pet visits). gameNotiYn stays
// off: it also gates the client's "Your account will be deleted soon!" notices for long absent players, and Cherry
// deletes no account for that. A player can still switch it on.
var notiDefaults = map[string]bool{
	"pushNotiYn": true, "messageNotiYn": true, "messagePrevYn": true, "friendNotiYn": true, "roomPartyNotiYn": true,
	"gameNotiYn": false, "newsNotiYn": true, "giftNotiYn": true, "petNotiYn": true, NotiSquare: true, "circleNotiYn": true,
	"footstepNotiYn": true, "factoryNotiYn": true, "krNotiYn": false, NotiOnline: true, NotiMessage: true,
	NotiFriend: true, NotiNews: true, "ingameNotiYn": true, NotiCircle: true, NotiFootprint: true,
	"onlineFactoryNotiYn": true, "onlnKrNotiYn": false, "doNotDisturbYn": false,
}

// IsNotiSwitch reports whether the client has a notification switch called name.
func IsNotiSwitch(name string) bool {
	_, ok := notiDefaults[name]
	return ok
}

// NotiSettings is every switch with the player's choices applied, and the Do Not Disturb times. c may be nil.
func (c *NotiConfig) NotiSettings() (on map[string]bool, start, end string) {
	on, start, end = maps.Clone(notiDefaults), "0000", "0000"
	if c != nil {
		maps.Copy(on, c.On)
		if c.Start != "" {
			start = c.Start
		}
		if c.End != "" {
			end = c.End
		}
	}
	return on, start, end
}

// NotiOn reports whether aid wants the notifications of one switch. An unknown account has the default.
func NotiOn(aid, name string) bool {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	if acc := AccountByAidLocked(aid); acc != nil && acc.Noti != nil {
		if on, ok := acc.Noti.On[name]; ok {
			return on
		}
	}
	return notiDefaults[name]
}
