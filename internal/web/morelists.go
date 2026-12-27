package web

import (
	"net/http"
	"strconv"
	"strings"

	"cherry/internal/httpx"
	"cherry/internal/lpn"
	"cherry/internal/store"
)

// Replies behind the home menu's More Games, More Shop and More Events popups, the Invitation tab, the Settings
// time-machine count and the friend session status. Keys and JSON types follow the native parsers
// (ResGameMenuList 0x1b40bc4, ResShopMenuList 0x1c1383c, ResEventMenuList 0x1c14310, ResInviteFriendLinkUrl
// 0x1a585a8, ResTimemachineGachaMagicPowderCount 0x1b2a01c, ResFriendSessionStatusWithAIDs 0x1b5d438); see
// rows-c-spec.md (audit 2026-10-28).

// inviteInfoBody leaves inviteUrl empty. NaFriendsBestFriendInviteCell::CButtonHandler (0x1ce06e4, tag 29) then shows
// "Invite Url is Empty" instead of sharing through LINE (PfSNSInviteBridge::InviteLineMessage). Cherry serves no
// invite link; choose one before the Invite button can share.
const inviteInfoBody = `{"result":{"inviteUrl":""}}`

const timemagicCountBody = `{"result":{"magicPowderCount":0,"stampCount":0}}`

// Fashionistas Unite! is not built (owner, 2026-12-28: later); its MENU cell opens the client's own intro screen. The
// replies are a player without points and no contest, so the client says so itself: strings 1436 "There are no contests
// running at the moment. But stay tuned for new contests coming soon!" (NaFashionistaListLayer::MsgProc 11766) and 1439
// (Hall of Fame, NaFashionistaMainLayer::MsgProc 11774). Keys: ParseIntroInfo 0x1846610, NaFashionistaTotalPointLayer
// ParseUserInfo and ParseRewardInfo (an empty reward list draws no cell). contest/fashionista/hint/flag/list stays 404:
// a reply without the real item fields crashed the client (2026-09-27).
const (
	fashionistaIntroBody  = `{"result":{"grade":0,"point":"0"}}`
	fashionistaListBody   = `{"result":[]}`
	fashionistaPointsBody = `{"result":{"pointInfo":{"grade":0,"point":"0"},"rewardInfoList":[]}}`
)

// roomPartyGameName is the More Games name of lp_rmchat. No home menu row carries that label.
const roomPartyGameName = "Room Party"

// moreShopLinks is the SHOP screen, three cells a row, in the order of the original (the owner's screenshot, 2026-12-28)
// without Story and Select, which have no content (owner). The gacha cell is subMoreGacha, the link type the client's shop
// cell knows as its gacha (NaShopListCell::ClickCell 0x2595ce4).
var moreShopLinks = []string{
	"goSomewhere(subMoreGacha)",
	"goSomewhere(colorantShop)",
	"goSomewhere(colorantBaseShop)",
	"goSomewhere(giftShop)",
	"goSomewhere(minipetShop)",
	"goSomewhere(fashionShop)",
	"goSomewhere(faceShop)",
	"goSomewhere(interiorShop)",
	"goSomewhere(modelhouse)",
	"goSomewhere(remodelingShop)",
}

// moreGame is one More Games row. id is a JSON string: the client hashes it and sends it back as the playhome/games
// link. fileSize is a JSON number. Pictures and descriptions stay empty.
type moreGame struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Image      string `json:"image"`
	Flag       string `json:"flag"`
	GameType   string `json:"gameType"`
	Desc       string `json:"desc"`
	DispPeriod string `json:"dispPeriod"`
	FileSize   int    `json:"fileSize"`
}

// moreShop is one More Shop row. id is a JSON number. nMarkTimestamp is the extra argument of the row's link; it stays
// empty, as the home rows send an empty extra.
type moreShop struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Image          string `json:"image"`
	Flag           string `json:"flag"`
	LinkType       string `json:"linkType"`
	Link           string `json:"link"`
	NMarkTimestamp string `json:"nMarkTimestamp"`
	NMark          bool   `json:"nMark"`
	Delimiter      bool   `json:"delimiter"`
	Desc           string `json:"desc"`
}

// moreEvent is one EVENT row (ResEventMenuList 0x1c14310): id a JSON number, the rest strings. icnImage is the round
// picture beside the title, image the banner below it (320 units wide; never empty, or the client shows its error banner).
// Start and end "0" draw no period.
type moreEvent struct {
	ID                   int    `json:"id"`
	Title                string `json:"title"`
	Description          string `json:"description"`
	Image                string `json:"image"`
	EventPeriodTxt       string `json:"eventPeriodTxt"`
	LinkType             string `json:"linkType"`
	Link                 string `json:"link"`
	IcnImage             string `json:"icnImage"`
	DispStartYmdt        string `json:"dispStartYmdt"`
	EventPeriodStartYmdt string `json:"eventPeriodStartYmdt"`
	EventPeriodEndYmdt   string `json:"eventPeriodEndYmdt"`
}

// moreEventRows is the EVENT screen: Treasure World (owner, 2026-12-28). The client closes the list itself when it opens
// Treasure World. Never use link type event here: it opens a WebView on the NAVER event host, which is sunk.
func moreEventRows() []moreEvent {
	const link = "goSomewhere(treasureWorld)"
	menu := menuFile.Get()
	return []moreEvent{{
		ID: 1, Title: menu.Labels[link], LinkType: link,
		Image:         menuPicture(treasureEventBanner, menu.Icons[link]),
		IcnImage:      menuPicture(treasureEventIcon, menu.Icons[link]),
		DispStartYmdt: "0", EventPeriodStartYmdt: "0", EventPeriodEndYmdt: "0",
	}}
}

// moreGameRows lists the games Cherry serves. Square takes its label from the home menu; the game id is the link.
func moreGameRows() []moreGame {
	labels := menuFile.Get().Labels
	return []moreGame{
		{ID: "lp_sq", Name: labels["goSomewhere(square)"], GameType: "gamelink"},
		{ID: "lp_rmchat", Name: roomPartyGameName, GameType: "gamelink"},
	}
}

// handleMoreGameList serves GET /v4/home/sublist/game/Android (the builder has no version or .nhn segment).
func handleMoreGameList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteObj(w, struct {
		Result []moreGame `json:"result"`
	}{moreGameRows()})
}

// handleMoreShopList serves GET /v4/home/sublist/shop/10.1.0.0/Android.nhn?parentIconId= (the SHOP screen).
func handleMoreShopList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	rows := make([]moreShop, len(moreShopLinks))
	for i, row := range iconRows(moreShopLinks) {
		rows[i] = moreShop{ID: i + 1, Name: row.Name, Image: row.Image, LinkType: row.LinkType}
	}
	httpx.WriteObj(w, struct {
		Result []moreShop `json:"result"`
	}{rows})
}

// handleMoreEventList serves GET /v4/noti/event/<lang>/10.1.0.0/Android.nhn, and the iOS spelling
// /v4/noti/event/<lang>/10.1.0/iPhone.nhn (Raspberry CONTRACT §4, 2026-11-19): the EVENT screen.
func handleMoreEventList(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v4/noti/event/")
	if count, ok := strings.CutPrefix(rest, "reddot/count/"); ok {
		handleEventReddotCount(w, r, count)
		return
	}
	lang, ok := strings.CutSuffix(rest, "/10.1.0.0/Android.nhn")
	if !ok {
		lang, ok = strings.CutSuffix(rest, "/10.1.0/iPhone.nhn")
	}
	if r.Method != http.MethodGet || !ok || lang == "" || strings.Contains(lang, "/") {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteObj(w, struct {
		Result []moreEvent `json:"result"`
	}{moreEventRows()})
}

// eventReddotBody: no new events (ResEventMenuReddotCount 0x1a56f98: result asInt = the More Events dot count, timestamp
// asString = what the client sends back next time). birthday-reddot-20261121/spec.md section 2.
const eventReddotBody = `{"result":0,"timestamp":"0"}`

// handleEventReddotCount serves GET /v4/noti/event/reddot/count/<lang>/10.1.0.0/Android/<ts>.nhn (eventMenuReddot
// 0x1b7ee04, every 600 s) and the iOS spelling ending /iPhone/<ts>.nhn. rest is the path after "reddot/count/".
func handleEventReddotCount(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.TrimSuffix(rest, ".nhn"), "/")
	n := len(parts)
	if r.Method != http.MethodGet || !strings.HasSuffix(rest, ".nhn") || n < 2 || !platformWord(parts[n-2]) || !httpx.IsAllDigits(parts[n-1]) {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, eventReddotBody)
}

// settingMainBody is the badge-tick settings reply (ResSettingMainWithTimeStamp 0x1a8b794). The client keeps only
// countryName from it (InitSettingMainFromServer; game sound comes from setting/all), so every value is the neutral one.
// birthday-reddot-20261121/spec.md sections 3 and 4.5.
const settingMainBody = `{"result":{"notiFlag":false,"noticeCount":"0","soundConfig":true,"changeCountry":false,"countryName":"","clover":0,"heart":0,"coin":0,"notiConfig":{"onlineNotiYn":true,"ingameNotiYn":true,"squareInvtNotiYn":true}}}`

// handleSettingMain serves GET /v4/setting/Android/<n> and /v4/setting/iPhone/<n> (settingMainURLWithTimeStamp
// 0x1acbf78; n is the client's stored time stamp, "0" on a fresh install).
func handleSettingMain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !platformWord(r.PathValue("platform")) || !httpx.IsAllDigits(r.PathValue("n")) {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settingMainBody)
}

// platformWord: the client's platform path segment, Android or (the iOS build) iPhone.
func platformWord(s string) bool { return s == "Android" || s == "iPhone" }

// handleSessionStatus serves POST /v4/session/status. The body is a bare JSON array of avatar id strings (chunks of
// at most 200). The reply echoes each id in order; online = a live :10123 session (lpn.SessionOnline), busy is
// always false.
func handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var aids []string
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &aids)
	}
	if err != nil || aids == nil || len(aids) > sessionStatusMax {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	type status struct {
		AvatarID string `json:"avatarId"`
		Busy     bool   `json:"busy"`
		Online   bool   `json:"online"`
	}
	actor, actorOK := store.AccountForRequest(r)
	result := make([]status, 0, len(aids))
	for _, aid := range aids {
		if !store.ValidAvatarID(aid) {
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		online := false
		if !actorOK || !store.BlockedBetween(actor.Aid, aid) {
			n, _ := strconv.ParseUint(aid, 10, 64)
			online = lpn.SessionOnline(n)
		}
		result = append(result, status{AvatarID: aid, Online: online})
	}
	httpx.WriteObj(w, struct {
		Result []status `json:"result"`
	}{result})
}
