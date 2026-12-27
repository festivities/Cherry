package lpn

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"

	"cherry/internal/economy"
	"cherry/internal/store"
)

// PushBadgeInfo carries the eight badge counts inside params.badgeInfo of an LO 0x1B push
// notification (push-noti spec 3.2). All fields are always emitted so NaPushInfo::ParseOnlineInfo
// reads every count directly.
type PushBadgeInfo struct {
	NEWS int `json:"NEWS"`
	CHAT int `json:"CHAT"`
	NFRD int `json:"NFRD"`
	IFRD int `json:"IFRD"`
	GIFT int `json:"GIFT"`
	CSET int `json:"CSET"`
	FACE int `json:"FACE"`
	ROOM int `json:"ROOM"`
}

type pushNotiParams struct {
	PType     string        `json:"pType"`
	Ref       string        `json:"giftBoxId,omitempty"` // the entry a tap opens (diary, guestbook)
	BadgeInfo PushBadgeInfo `json:"badgeInfo"`
}

type pushNotiPayload struct {
	Catg          string         `json:"catg"`
	MsgID         string         `json:"msgid"`
	Sender        string         `json:"sender"`
	Content       string         `json:"content"`
	Badge         int            `json:"badge"`
	SID           string         `json:"sid"`
	CustomContent bool           `json:"customContent"`
	Params        pushNotiParams `json:"params"`
}

// noticeRoute is the push type of a staff notice (Broadcast, the restart banner, PushNotice) to aid; a tap on either does
// nothing. A player who switched notifications off gets "treasure_world"/"IPC" (push type 54), the one type the client
// shows without asking the master switch (IsValidShowPushBannerPopup 0x20eb178); everyone else keeps the type proven live.
func noticeRoute(aid string) (catg, pType string) {
	if store.NotiOn(aid, store.NotiOnline) {
		return "postbox", "PBO"
	}
	return "treasure_world", "IPC"
}

// PushNotice sends the in-game banner with text (at most BannerMaxRunes characters) to one player's live :10123 session, as
// BroadcastBanner does to everyone. No-op when targetAid is invalid or offline.
func PushNotice(targetAid, text string) bool {
	catg, pType := noticeRoute(targetAid)
	return sendPushNoti(pushNoti{catg: catg, to: targetAid, from: "0", content: text, pType: pType})
}

// PushHeartNoti sends an LO op 0x1B heart-received notification (catg "heart", params.pType "HTR")
// to targetAid's live :10123 session. No-op when targetAid is empty, self-targeted, invalid, or offline.
func PushHeartNoti(targetAid, senderAid, senderName string) bool {
	name := senderName
	if name == "" {
		name = "Someone"
	}
	return sendPushNoti(pushNoti{catg: "heart", to: targetAid, from: senderAid, content: fmt.Sprintf("%s sent you a Heart!", name),
		pType: "HTR", badge: 1, wants: store.NotiNews})
}

// PushFootprintNoti sends an LO op 0x1B footprint notification (catg "footprint", params.pType "GFR": push type 55, the
// client's footstep notification, push-noti spec section 2) to the Garden owner targetAid. The text is the client's own
// string 12041 "%s has left Footprints!". No-op when targetAid is empty, self-targeted, invalid, or offline.
func PushFootprintNoti(targetAid, senderAid, senderName string) bool {
	name := senderName
	if name == "" {
		name = "Someone"
	}
	return sendPushNoti(pushNoti{catg: "footprint", to: targetAid, from: senderAid, content: fmt.Sprintf("%s has left Footprints!", name),
		pType: "GFR", badge: 1, wants: store.NotiFootprint})
}

// PushFriendNoti sends an LO op 0x1B friend notification (catg "friend", params.pType "FRR" or "FRA")
// to targetAid's live :10123 session. No-op when targetAid is empty, self-targeted, invalid, or offline.
func PushFriendNoti(targetAid, senderAid, senderName, pType string, ifrd, nfrd int) bool {
	name := senderName
	if name == "" {
		name = "Someone"
	}
	var content string
	switch pType {
	case "FRR":
		content = fmt.Sprintf("%s sent you a friend request.", name)
	case "FRA":
		content = fmt.Sprintf("%s accepted your friend request.", name)
	default:
		return false
	}
	ifrd = max(0, ifrd)
	nfrd = max(0, nfrd)
	return sendPushNoti(pushNoti{catg: "friend", to: targetAid, from: senderAid, content: content, pType: pType,
		badge: max(1, ifrd+nfrd), info: PushBadgeInfo{NFRD: nfrd, IFRD: ifrd}, wants: store.NotiFriend})
}

// PushPetHeartNoti tells the owner of a pet that it was given a heart (params.pType "PHR"; the text is the client's string
// 6031). No-op as PushHeartNoti.
func PushPetHeartNoti(ownerAid, senderAid, petName string) bool {
	if petName == "" {
		petName = "Your pet"
	}
	return sendPushNoti(pushNoti{catg: "heart", to: ownerAid, from: senderAid, content: petName + " was given a Heart.",
		pType: "PHR", badge: 1, wants: store.NotiNews})
}

// alertBanners is the banner of each News alert type (push-noti spec section 2). text gets the actor's name; the texts with
// a number are the client's own strings. A tap opens the entry (diary, guestbook) or the Mailbox (postbox, except "PBO");
// a Circle banner does nothing on a tap (ProcPushCommand 0x20f0950 has no case for it). Hearts, friends and invites are
// not here: they send their own push.
var alertBanners = map[string]struct{ catg, pType, text, wants string }{
	"DIARY_COMMENT_SAVE":       {"diary", "DCS", "%s left a comment in your Diary.", store.NotiNews},            // 6033
	"DIARY_STICKER_SAVE":       {"diary", "DSS", "%s left a sticker on your Diary.", store.NotiNews},            // 6034
	"DIARY_WRITE_SAVE":         {"diary", "DWS", "%s posted a new Diary entry.", store.NotiNews},                // no News row: the feed lists friends' posts itself; opens the actor's post
	"DIARY_SCRAP":              {"diary", "DSC", "%s shared your post.", store.NotiNews},                        // 3294; opens the actor's post
	"GUESTBOOK_WRITE_SAVE":     {"guestbook", "GWS", "%s left a message in your Guestbook.", store.NotiNews},    // 6035
	"GUESTBOOK_COMMENT_SAVE":   {"guestbook", "GCS", "%s commented on your guestbook message.", store.NotiNews}, // opens the actor's guestbook
	"POSTBOX_RECEIVE":          {"postbox", "PBR", "%s sent you a gift.", store.NotiNews},                       // 6050
	"POSTBOX_OPEN":             {"postbox", "PBO", "%s opened your gift.", store.NotiNews},                      // 6049
	"CIRCLE_APPLY_JOIN":        {"circle", "CAJ", "%s wants to join your Circle.", store.NotiCircle},            // Cherry's text, as all below
	"CIRCLE_INVITE_AVATAR":     {"circle", "CIA", "%s invited you to a Circle.", store.NotiCircle},
	"CIRCLE_MEMBER_JOIN":       {"circle", "CMJ", "You're now a member of this Circle!", store.NotiCircle}, // 5243
	"CIRCLE_ACCEPT_INVITATION": {"circle", "CAI", "%s joined your Circle.", store.NotiCircle},
	"CIRCLE_CHANGE_MASTER":     {"circle", "CCM", "You are now the new Circle leader.", store.NotiCircle}, // 5284
}

func init() { store.OnNewsAlert = pushAlert }

// pushAlert shows a News alert as a banner (store.OnNewsAlert).
func pushAlert(targetAid string, a store.NewsAlert) {
	b, ok := alertBanners[a.Type]
	if target, err := strconv.ParseUint(targetAid, 10, 64); !ok || err != nil || !SessionOnline(target) {
		return // most targets of a mail to everyone or of a post are offline: no log line for each
	}
	ref, text := a.Ref, b.text
	if a.Type == "GUESTBOOK_COMMENT_SAVE" && a.Tap != "" { // a guest answered in the target's own guestbook: open that entry
		b.pType, text = "GWS", "%s commented on a message in your Guestbook." // 6036
	}
	if a.Tap != "" {
		ref = a.Tap
	}
	if b.catg != "diary" && b.catg != "guestbook" {
		ref = ""
	}
	if strings.Contains(text, "%s") {
		name := a.ActorName
		if name == "" {
			name = "Someone"
		}
		text = fmt.Sprintf(text, name)
	}
	from := a.Actor
	if from == "" {
		from = "0" // staff mail
	}
	sendPushNoti(pushNoti{catg: b.catg, to: targetAid, from: from, content: text, pType: b.pType, ref: ref, badge: 1, wants: b.wants})
}

// pushNoti is one notification push. wants is the switch (store.Noti…) the target can turn it off with; "" is always shown.
type pushNoti struct {
	catg, to, from, content, pType, ref, wants string
	badge                                      int
	info                                       PushBadgeInfo
}

func sendPushNoti(p pushNoti) bool {
	if p.to == "" || p.to == p.from {
		return false
	}
	target, err := strconv.ParseUint(p.to, 10, 64)
	if err != nil || target == 0 {
		return false
	}
	if p.wants != "" && !store.NotiOn(p.to, p.wants) {
		p.content = "" // no banner (IsValidShowPushBannerPopup 0x20eb178), but the client still refreshes its badges
	}
	payload, err := json.Marshal(pushNotiPayload{
		Catg:          p.catg,
		MsgID:         strconv.FormatInt(economy.NowFunc().UnixMilli(), 10),
		Sender:        p.from,
		Content:       p.content,
		Badge:         p.badge,
		SID:           "",
		CustomContent: false,
		Params: pushNotiParams{
			PType:     p.pType,
			Ref:       p.ref,
			BadgeInfo: p.info,
		},
	})
	if err != nil {
		return false
	}
	sent, err := sessionPush(target, loOpPush, payload)
	if err != nil {
		log.Printf("SESSION push %s pType=%s from=%s to=%s sent=%v err=%v", p.catg, p.pType, p.from, p.to, sent, err)
		return false
	}
	log.Printf("SESSION push %s pType=%s from=%s to=%s sent=%v", p.catg, p.pType, p.from, p.to, sent)
	return sent
}

func accountDisplayName(aid string) string {
	if acc, ok := store.AccountByAvatarID(aid); ok {
		return acc.Name
	}
	return ""
}
