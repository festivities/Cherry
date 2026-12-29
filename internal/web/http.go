// Package web is the HTTP layer: the mux, boot/patcher and guest/session routes,
// avatar creation and Closet, Diary/guestbook/friends, OBS media and Delete Avatar.
package web

import (
	"compress/gzip"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/auth"
	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/lpn"
	"cherry/internal/opdata"
	"cherry/internal/room"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

const setInitConfBody = `{"result":{"sessionServerInfo":"XPN:/p=XTCP;ip=session.play.naver.jp;port=10123","staticDomain":"https://play-static.line-scdn.net/","nationCode":"JP","isGdprNation":false,"snsLoginUIList":["LD_GUEST"],"snsSignUpUIList":["LD_GUEST"]}}`

// checkResource2Body is the checkresource2.json served when streaming is off. ch is the chat action icon version
// (arts_chatting_<ch>/ and cache/action/<ch>_...), read raw by the client, not a patcher category: "00005" names
// the santi icon files. Keep it a JSON string. The iOS 10.1.0 client reads root["ios"]["10.1.0"] (Raspberry CONTRACT
// §4, 2026-11-19) and is served the same resource tree (its robo cache has the Android files/ layout).
const checkResource2Body = `{"adr":{"10.1.0.0":"1"},"ios":{"10.1.0":"1"},"resource":{"1":{"animation":"531","he":"0","ch":"00005","sound":"530","subui":"0","tx":"543","squareui":"0","ui":"540"}}}`

const splashSkipBody = `{"result":{"update":false,"resourceID":-1,"resourceImageCount":0,"resourceImages":[]}}`

const emptyUpdateIniBody = `[]`

const tx543UpdateIniBody = `[start=1,end=1,size=454656,/arts_strings.ast:version=1492F278EC281078AC7F35479A85F197]`

const skinFileIniBody = `[empty]`

// diarySkinListBody returns the skin_file.ini body for a known diary skin directory under any 2-letter
// lowercase ASCII language at version 00007: common lists avatar_photo_bg.png and the original
// skins list skin_info.json. Every other diary skin list falls back to skinFileIniBody.
func diarySkinListBody(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/arts_diaryskin_")
	if !ok {
		return "", false
	}
	lang, tail, ok := strings.Cut(rest, "_00007/")
	if !ok || len(lang) != 2 || lang[0] < 'a' || lang[0] > 'z' || lang[1] < 'a' || lang[1] > 'z' {
		return "", false
	}
	dir, file, ok := strings.Cut(tail, "/")
	if !ok || file != "UIImage_hd/skin_file.ini" {
		return "", false
	}
	switch dir {
	case "common":
		return "[avatar_photo_bg.png]", true
	case "00001", "00002", "00003", "00005", "00007", "00009", "00010", "00012", "00013", "00014", "00015", "00016":
		return "[skin_info.json]", true
	default:
		return "", false
	}
}

const eventFlagListBody = `{"result":[]}`

const snsTermsBody = `{"result":true}`

const termAllBody = `{"result":{"1":true}}`

const profileBody = `{"result":{"name":"guest","newbie":true}}`

const (
	inviteMissionBody = `{"result":{"inviteCount":0,"achievementList":[]}}`
	inviteListBody    = `{"result":{"items":[]}}`
	badgeSetAckBody   = `{"result":{}}`
)

const badgeInfosBody = `{"result":{"NEWS":0,"CHAT":0,"NFRD":0,"IFRD":0,"GIFT":0,"POSTBOX":0,"CSET":0,"FACE":0,"ROOM":0,"ALERT":0}}`

// menuLinks is the home menu in display order: the original MENU (the owner's screenshots, 2026-12-28) without the cells the
// owner left out (Charge, VIP, Cherry's Special Lesson, Notices, LINE Official Account), then four screens no other button
// of the client opens (a fifth, the VIP Lounge, is an empty room here: dropped by the owner). The link type selects the client's screen and the row id is its position, so both stay in
// code; labels and pictures are operator data (data/menu.json). The client puts its own Profile cell first.
var menuLinks = []string{
	"goSomewhere(diary)",
	"goSomewhere(myfriends)",
	"goSomewhere(avatarChat)",
	"goSomewhere(subMoreShop)", // the SHOP screen (moreShopLinks)
	"goSomewhere(gachaShop)",
	"goSomewhere(closet)",
	"goSomewhere(bag)",
	"goSomewhere(factory)",
	"goSomewhere(gardenedit)",
	"goSomewhere(subMoreEvent)", // the EVENT screen (moreEventRows)
	"goSomewhere(fashionista)",
	"goSomewhere(square)",
	"goSomewhere(butlerBook)", // its cards of butlers not under contract open the Butler Shop
	"goSomewhere(circle)",
	"goSomewhere(cherrytip)",
	"goSomewhere(setting)",
	"goSomewhere(recommendPostList)",
	"goSomewhere(luckyspin)",
	"goSomewhere(jackpotspin)",
	"goSomewhere(loungeChat)",
	"goSomewhere(randomRoom)",
}

// homeLinks are the screens Cherry can open by link type: the MENU, SHOP and EVENT cells and the staff Garden buttons
// (MenuLinks) choose from them, and each has a label. Link types that cannot work, are not implemented yet, or are real
// money/ads were removed on 2026-10-28 (user decision); REFERENCE "Home menu" -> "Removed MENU rows" lists each with its reason.
var homeLinks = []string{
	"goSomewhere(closet)",
	"goSomewhere(myfriends)",
	"goSomewhere(diary)",
	"goSomewhere(myRoom)",
	"goSomewhere(otherRoom)",
	"goSomewhere(interiorShop)",
	"goSomewhere(fashionShop)",
	"goSomewhere(gachaShop)",
	"goSomewhere(giftShop)",
	"goSomewhere(modelhouse)",
	"goSomewhere(faceShop)",
	"goSomewhere(profileedit)",
	"goSomewhere(addfriends)",
	"goSomewhere(invitation)",
	"goSomewhere(roomEdit)",
	"goSomewhere(setting)",
	"goSomewhere(square)",
	"goSomewhere(postbox)",
	"goSomewhere(randomRoom)",
	"goSomewhere(subMoreShop)",
	"goSomewhere(subMoreGacha)",
	"goSomewhere(subMoreEvent)",
	"goSomewhere(subMoreGame)",
	"goSomewhere(gachaCatg)",
	"goSomewhere(gachaCatgNotap)",
	"goSomewhere(gachaDetail)",
	"goSomewhere(gachaTop)",
	"goSomewhere(gachaNew)",
	"goSomewhere(minipetShop)",
	"goSomewhere(minipetBook)",
	"goSomewhere(viplounge)",
	"goSomewhere(remodelingShop)",
	"goSomewhere(quest)",
	"goSomewhere(attendance)",
	"goSomewhere(roompartyInvite)",
	"goSomewhere(cherrytip)",
	"goSomewhere(recommendPostList)",
	"goSomewhere(gachaMain)",
	"goSomewhere(gachaSearch)",
	"goSomewhere(gardenedit)",
	"goSomewhere(gardeneditcloud)",
	"goSomewhere(bag)",
	"goSomewhere(factory)",
	"goSomewhere(randomGarden)",
	"goSomewhere(butlerShop)",
	"goSomewhere(butlerBook)",
	"goSomewhere(butlerSkinSelect)",
	"goSomewhere(colorantShop)",
	"goSomewhere(colorantInven)",
	"goSomewhere(luckyspin)",
	"goSomewhere(jackpotspin)",
	"goSomewhere(loungeChat)",
	"goSomewhere(colorantBaseShop)",
	"goSomewhere(circle)",
	"goSomewhere(treasureWorld)",
	"goSomewhere(avatarChat)",
	"goSomewhere(fashionista)",
}

// homeMenuIconPrefix is the picture path of a home menu row. It is RELATIVE on purpose: the client's
// ReqDownloadImage (NaDispatcherDownload 0x1b81360) fetches any URL without http(s):// from the static
// base (staticResourceURLWithPath), like the fishing pictures.
const homeMenuIconPrefix = "cherry/menu/"

// Menu is data/menu.json: the home menu labels and pictures, keyed by the link type of each row in homeLinks.
//
//	labels     {link type: name}: one non-empty name per home menu row; a key that no row uses is refused
//	icons      {link type: file}: optional; a file name in data/menuicons (a row without one keeps the placeholder)
//	originals  {link type: folder/file}: optional; an original picture under static/cache/ of the store, shown instead of
//	           the icon when the store has it (menuPicture)
type Menu struct {
	opdata.Provenance
	Labels    map[string]string `json:"labels"`
	Icons     map[string]string `json:"icons"`
	Originals map[string]string `json:"originals"`
}

// The original pictures of the Treasure World row of the EVENT screen, under static/cache/ like the MENU's.
const (
	treasureEventIcon   = "event_icon/icon_3_en.png"
	treasureEventBanner = "banner/20221005002530764.png"
)

// menuArtFS holds the original MENU, SHOP and EVENT pictures: the device cache folders of the store.
var menuArtFS fs.FS = assets.DeviceFiles("cache")

// menuArt is the set of original pictures the store holds, looked up once at startup (warmMenuArt): a host without the
// donated caches shows the embedded icons instead of the client's error picture.
var menuArt atomic.Pointer[map[string]bool]

// warmMenuArt looks the original pictures up in the store. Pictures added later show after a restart.
func warmMenuArt() {
	names := slices.Collect(maps.Values(menuFile.Get().Originals))
	have, missing := map[string]bool{}, 0
	for _, name := range append(names, treasureEventIcon, treasureEventBanner) {
		if _, err := fs.Stat(menuArtFS, name); err != nil {
			missing++
			continue
		}
		have[name] = true
	}
	menuArt.Store(&have)
	if missing > 0 {
		log.Printf("cherry: %d original menu pictures are not in the store; the embedded icons stand in", missing)
	}
}

// menuPicture is the path the client fetches for a picture: the original when the store has it, else the embedded icon,
// "" without either.
func menuPicture(original, icon string) string {
	if have := menuArt.Load(); have != nil && (*have)[original] {
		return homeMenuIconPrefix + original
	}
	if icon == "" {
		return ""
	}
	return homeMenuIconPrefix + icon
}

var menuFile = opdata.New("menu.json", data.MenuJSON, checkMenu, nil)

// LoadOperatorData loads the web layer's operator data files (menu.json, dressup.json, itemconv.json) at startup.
// The asset store is opened by assets.LoadArchive, before this.
func LoadOperatorData() error {
	for _, load := range []func() error{menuFile.Load, dressupFile.Load, assets.LoadItemConv} {
		if err := load(); err != nil {
			return err
		}
	}
	return nil
}

// WarmArchive reads the stock string table now (loadArtsStrings), so the first request that needs it does not fetch it.
// WarmArchive reads the original string table before the listeners open, and builds the merged tw string table when
// streaming is on and static/tx-tw/arts_strings.ast is present.
func WarmArchive() {
	loadArtsStrings()
	warmTwArtsStrings()
	warmMenuArt()
}

func checkMenu(m *Menu) error {
	if err := m.CheckOrigin("mixed"); err != nil {
		return err
	}
	for _, link := range slices.Sorted(maps.Keys(m.Labels)) {
		if !slices.Contains(homeLinks, link) {
			return fmt.Errorf("label %q: no home menu row has that link type", link)
		}
	}
	for _, link := range homeLinks {
		name, ok := m.Labels[link]
		switch {
		case !ok:
			return fmt.Errorf("no label for the home menu row %s", link)
		case strings.TrimSpace(name) == "":
			return fmt.Errorf("label for %s must not be empty", link)
		}
	}
	for _, link := range slices.Sorted(maps.Keys(m.Icons)) {
		if !slices.Contains(homeLinks, link) {
			return fmt.Errorf("icon %q: no home menu row has that link type", link)
		}
		if _, err := fs.ReadFile(data.MenuIcons, "menuicons/"+m.Icons[link]); err != nil {
			return fmt.Errorf("icon for %s: %q is not a picture in data/menuicons", link, m.Icons[link])
		}
	}
	for _, link := range slices.Sorted(maps.Keys(m.Originals)) {
		if !slices.Contains(homeLinks, link) {
			return fmt.Errorf("original %q: no home menu row has that link type", link)
		}
		if name := m.Originals[link]; !fs.ValidPath(name) || !strings.Contains(name, "/") || !strings.HasSuffix(name, ".png") {
			return fmt.Errorf("original for %s: %q is not <folder>/<file>.png", link, name)
		}
	}
	return nil
}

type homeIconRow struct {
	Name     string
	LinkType string
	Image    string // the picture path, "" when the row has none
}

// iconRows pairs each link type with its label and picture in the menu file in use.
func iconRows(links []string) []homeIconRow {
	menu := menuFile.Get()
	rows := make([]homeIconRow, len(links))
	for i, link := range links {
		rows[i] = homeIconRow{Name: menu.Labels[link], LinkType: link, Image: menuPicture(menu.Originals[link], menu.Icons[link])}
	}
	return rows
}

// homeIconRows is the MENU.
func homeIconRows() []homeIconRow { return iconRows(menuLinks) }

// MenuLink is one screen as a Garden button action: the link type, its menu label and the detail it sends.
type MenuLink struct{ Link, Label, Detail string }

// MenuLinks lists the screens a Garden button may open (the staff Garden buttons page): every link type Cherry serves,
// also those the MENU does not show. A Garden button goes through the same SceneChangeByLinkType call as a MENU cell.
func MenuLinks() []MenuLink {
	rows := iconRows(homeLinks)
	out := make([]MenuLink, len(rows))
	for i, row := range rows {
		out[i] = MenuLink{Link: row.LinkType, Label: row.Name, Detail: gachaHomeLink(row.LinkType)}
	}
	return out
}

type homeIconEntry struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Image          string `json:"image"`
	Flag           string `json:"flag"`
	Link           string `json:"link"`
	NMarkTimestamp string `json:"nMarkTimestamp"`
	NMark          bool   `json:"nMark"`
	Delimiter      bool   `json:"delimiter"`
	LinkType       string `json:"linkType"`
	ShowMeOnly     bool   `json:"showMeOnly"`
}

type homeListExtResult struct {
	HomeIconList  []homeIconEntry `json:"homeIconList"`
	EventIconList []homeIconEntry `json:"eventIconList"`
}

// gachaHomeLink is the link value of a gacha home row (spec gacha-pages section 6): gachaDetail reads it as the gacha id,
// gachaCatg and gachaCatgNotap as the category id. The other rows send no value.
func gachaHomeLink(linkType string) string {
	switch linkType {
	case "goSomewhere(gachaDetail)":
		return strconv.FormatInt(economy.ActiveGacha().ID, 10)
	case "goSomewhere(gachaCatg)", "goSomewhere(gachaCatgNotap)":
		return strconv.FormatInt(economy.ActiveGacha().Category.ID, 10)
	}
	return ""
}

func buildHomeListExtBody() string {
	rows := homeIconRows()
	icons := make([]homeIconEntry, len(rows))
	for i, row := range rows {
		icons[i] = homeIconEntry{ID: i + 1, Name: row.Name, Image: row.Image, LinkType: row.LinkType, Link: gachaHomeLink(row.LinkType)}
	}
	payload, _ := json.Marshal(struct {
		Result homeListExtResult `json:"result"`
	}{Result: homeListExtResult{HomeIconList: icons, EventIconList: []homeIconEntry{}}})
	return string(payload)
}

const storageDisplayBody = `{"result":false}`

// Empty questProgress maps to enum 0 (no active quest), avoiding the client's per-frame status retry.
const questStatusBody = `{"result":{"heart":0,"heartBase":0,"heartRewardCoin":0,"questProgress":"","toExpire":"0"}}`

// Parser-valid empty inventory counts; ResGetInventoryItemCountInfo @0x1b2afe0 defaults every field.
const invenCountsBody = `{"result":{}}`

const playDetailLPRmchatBody = `{"result":{"gameInfo":{"gameId":"lp_rmchat","executable":true,"underMaintenance":false,"minLinePlayVersion":"","startDate":"1577836800000","endDate":"4102444800000"}}}`

// ResPlayDetailWithGameID @0x1a84e5c needs a nonempty gameInfo object; dates are ms strings.
const playDetailLPSquareBody = `{"result":{"gameInfo":{"gameId":"lp_sq","executable":true,"underMaintenance":false,"minLinePlayVersion":"","startDate":"1577836800000","endDate":"4102444800000"}}}`

// lp_cir is the Circle game info (spec circle-spec.md 3.4-3.6): CheckCircleCondition needs executable true,
// underMaintenance false and a minLinePlayVersion the client meets (empty here), then the video step is skipped.
const playDetailLPCircleBody = `{"result":{"gameInfo":{"gameId":"lp_cir","executable":true,"underMaintenance":false,"minLinePlayVersion":"","startDate":"1577836800000","endDate":"4102444800000"}}}`

const artsStringsMD5 = "1492F278EC281078AC7F35479A85F197"

// artsStringsKey is the stock string table, an original of the tx category (static/tx/arts_strings.ast). It must match
// artsStringsMD5, which update.ini advertises to the patcher.
const artsStringsKey = "static/tx/arts_strings.ast"

var artsStrings struct {
	sync.Mutex
	b      []byte
	logged bool
}

// loadArtsStrings reads and MD5-checks the string table from the store; nil while it is missing or changed. A good
// copy is kept; a failed read is tried again on the next request and logged once.
func loadArtsStrings() []byte {
	artsStrings.Lock()
	defer artsStrings.Unlock()
	if artsStrings.b != nil {
		return artsStrings.b
	}
	b, err := assets.Archive.ReadFile(artsStringsKey)
	if err == nil {
		if sum := md5.Sum(b); !strings.EqualFold(hex.EncodeToString(sum[:]), artsStringsMD5) {
			err = fmt.Errorf("md5 %x does not match %s", sum, artsStringsMD5)
		}
	}
	if err != nil {
		if !artsStrings.logged {
			log.Printf("cherry: arts_strings.ast unavailable: %v", err)
			artsStrings.logged = true
		}
		return nil
	}
	artsStrings.b = b
	return b
}

// NewMux returns the routes. ServeMux redirects a path with a ".." segment to its cleaned form before any route
// runs, so a streamed map pack request in the un-normalised form is answered first.
// NewMux is the game mux without the sign-in and discovery routes: the plain HTTP port and the tests use it.
func NewMux() http.Handler { return newMux(nil) }

// NewGameMux is the game HTTPS mux: NewMux plus the sign-in and discovery routes of svc (CONTRACT §3, §4), behind the
// request limits of config limits.* (edge.go). Static/manifest paths under /img/read/ (the iOS static base, allowed by
// plainPathAllowed) reach the mux without that prefix, matching NewPlainMux so a CDN or HTTPS-upgraded iOS client works
// cleanly over HTTPS too.
func NewGameMux(svc *auth.Service) http.Handler {
	mux := newMux(svc)
	strip := http.StripPrefix("/img/read", mux)
	return newLimited(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/img/read/") && !strings.HasPrefix(r.URL.Path, "/img/read/arts_item_") && plainPathAllowed(r.URL.Path) {
			strip.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}), config.Current())
}

func newMux(svc *auth.Service) http.Handler {
	mux := http.NewServeMux()
	if svc != nil {
		svc.Register(mux)
	}
	mux.HandleFunc("/v4/account/guest/generate", handleGuestGenerate)
	mux.HandleFunc("/v4/createSession", handleCreateSession)
	mux.HandleFunc("/v4/checkSession", handleCheckSession)
	mux.HandleFunc("/v4/sessionout", handleSessionOut)
	mux.HandleFunc("/v4/create/avatar", handleCreateAvatar)
	mux.HandleFunc("/v4/create/all/items", handleCreateAllItems)
	mux.HandleFunc("/v4/create/face/setitems/roll", handleCreateFaceSetItemsRoll)
	mux.HandleFunc("/v2/create/face/analyze", handleCreateFaceAnalyze)
	mux.HandleFunc("/v4/create/complete", handleCreateComplete)
	mux.HandleFunc("/arts_session/sckey.enc", lpn.HandleSckeyEnc)
	mux.HandleFunc("/cherry/fish/", economy.HandleFishImage)
	mux.HandleFunc("/fishing/", economy.HandleFishImage) // the boss lobby's picture (economy.BossImageURL)
	mux.HandleFunc("/cherry/fishing/", economy.HandleFishingItemImage)
	mux.HandleFunc("/cherry/butler/", economy.HandleButlerImage)
	mux.HandleFunc("/butler_voice_master/", economy.HandleButlerVoiceZip) // a voice pack zip (butler-robo-spec 1.4)
	mux.HandleFunc("/cherry/spin/", economy.HandleSpinImage)
	mux.HandleFunc("/cherry/dye/", economy.HandleDyeImage)
	mux.HandleFunc("/cherry/menu/", handleMenuIcon)
	mux.HandleFunc("/v4/contest/fashionista/intro", httpx.HandleJSONBody(fashionistaIntroBody))
	mux.HandleFunc("/v4/contest/fashionista/info/{lang}", httpx.HandleJSONBody(fashionistaListBody))
	mux.HandleFunc("/v4/contest/fashionista/honor/list/{lang}", httpx.HandleJSONBody(fashionistaListBody))
	mux.HandleFunc("/v4/contest/fashionista/point/detail", httpx.HandleJSONBody(fashionistaPointsBody))
	mux.HandleFunc("/cherry/garden/items/", economy.HandleGatherImage)
	mux.HandleFunc("/v4/setInitConf", handleSetInitConf) // serverfull.go
	mux.HandleFunc("/notice/notice.json2", handleMaintenanceNotice)
	mux.HandleFunc("/v4/maintenance/whitelist/lineplay", handleMaintenanceWhitelist)
	mux.HandleFunc("/v4/resource/splash/", handleSplash)
	mux.HandleFunc("/notice/adr/checkresource2.json", handleCheckResource2)
	mux.HandleFunc("/notice/ios/checkresource2.json", handleCheckResource2) // iOS: plain /img/read/notice/ios/…, NewPlainMux strips /img/read
	mux.HandleFunc("/v4/popup/isExists", economy.HandlePopupIsExists)
	mux.HandleFunc("/v4/popup/list", economy.HandlePopupList)
	mux.HandleFunc("/cherry/event/", economy.HandleEventPopupImage)
	mux.HandleFunc("/cherry/popup/", economy.HandlePopupImage)
	mux.HandleFunc("/cherry/news/", economy.HandleNewsImage)
	mux.HandleFunc("/cherry/badge/", handleBadgeImage)
	mux.HandleFunc(avatarPictureRoute, handleAvatarPicture)
	mux.HandleFunc("/v4/home/integrated/info", economy.HandleHomeIntegratedInfo)
	mux.HandleFunc("/v4/birthday/info/year", economy.HandleBirthdayInfoYear)
	mux.HandleFunc("/v4/birthday/info/day", economy.HandleBirthdayInfoDay)
	mux.HandleFunc("/v4/birthday/home", economy.HandleBirthdayHome)
	mux.HandleFunc("/v4/birthday/reward/year/", economy.HandleBirthdayRewardYear)
	mux.HandleFunc("/v4/eventFlag/flagList", httpx.HandleJSONBody(eventFlagListBody))
	mux.HandleFunc("/v4/social/terms/sns", handleSnsTerms)
	mux.HandleFunc("/v4/setting/term/all", httpx.HandleJSONBody(termAllBody))
	mux.HandleFunc("/v4/setting/all", handleSettingAll)
	mux.HandleFunc("/v4/setting/notification", handleSettingNotification)
	mux.HandleFunc("/v4/setting/privacy", handleSettingPrivacy)
	mux.HandleFunc("/v4/setting/{platform}/{n}", handleSettingMain)
	mux.HandleFunc("/v4/sync/friends/", handleFriendSync)
	mux.HandleFunc("/v4/buddy/list/type/0", handleFriendSync)
	mux.HandleFunc("/v4/square/friends/search", handleFriendSearch)
	mux.HandleFunc("/v4/line/buddy/v4/list", handleLineBuddyList)
	mux.HandleFunc("/v4/badge/infos/", handleBadgeInfos)
	mux.HandleFunc("/v4/friends/invitation/mission/info", httpx.HandleJSONBody(inviteMissionBody))
	mux.HandleFunc("/v4/friends/invitation/list", httpx.HandleJSONBody(inviteListBody))
	mux.HandleFunc("/v4/recommend/code", handleRecommendCode)
	mux.HandleFunc("/v4/badge/IFRD/", handleBadgeSetAck)
	// POST badge/nopush/CHAT/<n> is the client's write-back of its own CHAT count: acknowledged, the number is ignored (the server counts).
	mux.HandleFunc("/v4/badge/nopush/", handleBadgeSetAck)
	mux.HandleFunc("/v4/friend/bookmark/", handleFriendBookmark)
	mux.HandleFunc("/v4/friend/remove/", handleFriendRemove)
	mux.HandleFunc("/v4/r/friend/remove/", handleFriendRemove)
	mux.HandleFunc("/v4/friend/defer/", handleFriendDefer)
	mux.HandleFunc("/v4/friend/status/", handleFriendStatus)
	mux.HandleFunc("/v4/friend/relationship/", handleFriendRelationship)
	mux.HandleFunc("/v4/friend/apply/", handleFriendApply)
	mux.HandleFunc("/v4/friend/accept/", handleFriendAccept)
	mux.HandleFunc("/v4/chat/block/remove/", handleChatUnblock)
	mux.HandleFunc("/v4/chat/block/", handleChatBlock)
	mux.HandleFunc("/v4/pin/list", handlePinList)
	mux.HandleFunc("/v4/pin/add/", handlePinAdd)
	mux.HandleFunc("/v4/pin/delete", handlePinDelete)
	mux.HandleFunc("/v4/diary2/ext/checkExist/", handleDiaryCheckExist)
	mux.HandleFunc("/v4/diary2/intro", handleDiaryIntroSave)
	mux.HandleFunc("/v4/diary2/intro/", handleDiaryIntro)
	mux.HandleFunc("/v4/diary2/skinListWithVersionOS/", handleDiarySkinList)
	mux.HandleFunc("/v4/diary2/skinInfo/", handleDiarySkinInfo)
	mux.HandleFunc("/v4/diary2/ext/write", handleDiaryWrite)
	mux.HandleFunc("/v4/diary2/ext/modify", handleDiaryModify)
	mux.HandleFunc("/v4/achieve/write", handleAchieveWrite)
	mux.HandleFunc("/v4/diary/scrap/check", handleScrapCheck)
	mux.HandleFunc("/v4/diary/scrap/post", handleScrapPost)
	mux.HandleFunc("/v4/diary/scrap/achieve", handleScrapPost)
	mux.HandleFunc("/v4/diary/scrap/list/", handleScrapList)
	mux.HandleFunc("/v4/diary2/ext/unfold/photo/", handleDiaryPhotoAlbum)
	mux.HandleFunc("/v4/diary2/ext/unfold/", handleDiaryUnfold)
	mux.HandleFunc("/v4/diary2/ext/look/", handleDiaryLook)
	mux.HandleFunc("/v4/diary2/erase/", handleDiaryErase)
	mux.HandleFunc("/v4/guestbook/write", handleGuestbookWrite)
	mux.HandleFunc("/v4/guestbook/erase/", handleGuestbookErase)
	mux.HandleFunc("/v4/guestbook3/list/", handleGuestbookList)
	mux.HandleFunc("/v4/guestbook3/count/", handleGuestbookCount)
	mux.HandleFunc("/v4/guestbookcount/clear/", handleGuestbookCountClear)
	mux.HandleFunc("/v4/guestbook/isErased/", handleGuestbookIsErased)
	mux.HandleFunc("/v4/guestbookreply/write", handleGuestbookReplyWrite)
	mux.HandleFunc("/v4/guestbookreply/erase/", handleGuestbookReplyErase)
	mux.HandleFunc("/v4/guestbookreply/isErased/", handleGuestbookReplyIsErased)
	mux.HandleFunc("/v4/diary2/comment/write/", handleDiaryCommentWrite)
	mux.HandleFunc("/v4/diary2/comment/search/", handleDiaryCommentSearch)
	mux.HandleFunc("/v4/diary2/comment/erase/", handleDiaryCommentErase)
	mux.HandleFunc("/v4/diary2/like/save/", handleDiaryLikeSave)
	mux.HandleFunc("/v4/diary2/like/search/", handleDiaryLikeSearch)
	mux.HandleFunc("/v4/report", handleChatReport)
	mux.HandleFunc("/v4/report/diary", handleDiaryReport("diary"))
	mux.HandleFunc("/v4/report/diary/comment", handleDiaryReport("diary/comment"))
	mux.HandleFunc("/v4/report/guestbook", handleDiaryReport("guestbook"))
	mux.HandleFunc("/v4/report/guestbookreply", handleDiaryReport("guestbookreply"))
	mux.HandleFunc("/v4/brand/list", handleBrandList)
	mux.HandleFunc("/v4/avatar/gmAvatarList", handleGMAvatarList)
	mux.HandleFunc("/v4/quest/status", handleQuestStatus)
	mux.HandleFunc("/v4/quest/labor/status", handleQuestStatus)
	mux.HandleFunc("/v4/admob/0", handleAdmobInit)
	mux.HandleFunc("/v4/heart/", handleHeart)
	mux.HandleFunc("/v4/noti/lists", handleNewsList)
	mux.HandleFunc("/v4/noti/banner/view/", handleNewsBannerView)
	mux.HandleFunc("/v4/noti/heart/receive/list/", handleHeartSenderList)
	mux.HandleFunc("/v4/inven/counts", httpx.HandleJSONBody(invenCountsBody))
	mux.HandleFunc("/lineplay/d/upload.nhn", handleDiaryImageUpload)
	mux.HandleFunc("/lineplay/d/download.nhn", handleDiaryImageDownload)
	mux.HandleFunc("/lineplay/d/download.nhn/", handleDiaryImageDownload)
	mux.HandleFunc("/lineplay/p/upload.nhn", handleDiaryImageUpload) // the Diary's Profile tab
	mux.HandleFunc(store.PhotoDownloadPath, handleDiaryImageDownload)
	mux.HandleFunc("/lineplay/r/upload.nhn", handleRoomImageUpload)
	mux.HandleFunc("/lineplay/r/download.nhn", handleRoomImageDownload)
	mux.HandleFunc("/lineplay/r/delete.nhn", handleRoomImageDelete)
	mux.HandleFunc("/lineplay/pr/upload.nhn", handleProfileImageUpload)
	mux.HandleFunc("/lineplay/pr/", handleProfileImageDownload)
	mux.HandleFunc("/r/lineplay/pr/", handleProfileImageDownload)
	mux.HandleFunc("/v4/avatar/profile/image", handleProfileImageSave)
	mux.HandleFunc("/v4/home/list/ext/", handleHomeListExt)
	mux.HandleFunc("/v4/inven/closet/items/all", handleClosetItemsAll)
	mux.HandleFunc("/v4/storage/display", httpx.HandleJSONBody(storageDisplayBody))
	mux.HandleFunc("/v4/style/slot/", economy.HandleStyleSlot)
	mux.HandleFunc("/v4/style/magazine/", economy.HandleStyleMagazine)
	mux.HandleFunc("/v4/avatar/save/v2", handleAvatarSaveV2)
	mux.HandleFunc("/v4/photozone/shop/info/", economy.HandlePhotoZoneShopInfo)
	mux.HandleFunc("/v4/r/badge/reset/", handleBadgeReset)
	mux.HandleFunc("/v4/faceshop/v2/shop/", economy.HandleFaceShopData)
	mux.HandleFunc("/v4/faceshop/saveAndPurchase/v2", economy.HandleFaceShopPurchase)
	mux.HandleFunc("/v4/shop/gift/list/", economy.HandleGiftShopList)
	mux.HandleFunc("/v4/gift/send", economy.HandleGiftSend)
	mux.HandleFunc("/v4/shop/gift/item/detail/", economy.HandleGiftItemDetail)
	economy.RegisterEconomyRoutes(mux)
	economy.RegisterModelHouseRoutes(mux)
	economy.RegisterDyeRoutes(mux)
	economy.RegisterSpinRoutes(mux)
	economy.RegisterRemodelRoutes(mux)
	registerDeleteAccountRoutes(mux)
	mux.HandleFunc("/v4/items/dress/some", economy.HandleItemsSome)
	mux.HandleFunc("/v4/items/room/some", economy.HandleItemsSome)
	mux.HandleFunc("/v4/playhome/games/lp_rmchat", handlePlayDetailLPRmchat)
	mux.HandleFunc("/v4/playhome/games/lp_sq", httpx.HandleJSONBody(playDetailLPSquareBody))
	mux.HandleFunc("/v4/playhome/games/lp_cir", httpx.HandleJSONBody(playDetailLPCircleBody))
	economy.RegisterCircleRoutes(mux)
	economy.RegisterTreasureRoutes(mux)
	mux.HandleFunc("/v4/home/sublist/game/Android", handleMoreGameList)
	mux.HandleFunc("/v4/home/sublist/shop/10.1.0.0/Android.nhn", handleMoreShopList)
	// The iOS 10.1.0 spellings (Raspberry CONTRACT §4, 2026-11-17, static builder findings; not yet seen on the wire).
	mux.HandleFunc("/v4/home/sublist/game/iPhone", handleMoreGameList)
	mux.HandleFunc("/v4/home/sublist/shop/10.1.0/iPhone.nhn", handleMoreShopList)
	mux.HandleFunc("/v4/noti/event/", handleMoreEventList)
	mux.HandleFunc("/v4/friends/invitation/info", httpx.HandleJSONBody(inviteInfoBody))
	mux.HandleFunc("/v4/timemagic/count", httpx.HandleJSONBody(timemagicCountBody))
	mux.HandleFunc("/v4/session/status", handleSessionStatus)
	mux.HandleFunc("/v4/inven/interior/items/all", room.InvenInteriorHandlerWithCategory(economy.RoomItemPrice, economy.RoomItemCategory))
	mux.HandleFunc("/v4/inven/use/list/interior/dividefloor", room.HandleInvenDivideFloor)
	mux.HandleFunc("/v4/room/save/new", room.HandleRoomSaveNew)
	mux.HandleFunc("/v4/room/preset/list", room.HandleRoomPresetList)
	mux.HandleFunc("/v4/room/preset/save/", room.HandleRoomPresetSave)
	mux.HandleFunc("/v4/room/preset/remove/", room.HandleRoomPresetRemove)
	mux.HandleFunc("/v4/room/preset/find/", room.HandleRoomPresetFind)
	mux.HandleFunc("/v4/pet/book/race/list/", economy.HandlePetBook)
	mux.HandleFunc("/v4/pet/", economy.HandlePet)
	mux.HandleFunc("/v4/room/groundlevel/status/", room.HandleGroundLevelStatus)
	mux.HandleFunc("/v4/room/random", lpn.HandleRoomRandom)
	mux.HandleFunc("/v4/room/random/hostaid", lpn.HandleRandomGardenHost)
	mux.HandleFunc("/v4/room/", lpn.HandleRoom)
	mux.HandleFunc("/v4/chat/roomlist/sync/", lpn.HandleAvatarChatRoomList)
	mux.HandleFunc("/v4/cherrytip/list/", economy.HandleCherryTipList)
	mux.HandleFunc("/v4/diary/profile/image/", handleDiaryProfileImage)
	mux.HandleFunc("/v4/diary/profile/", handleDiaryProfile)
	mux.HandleFunc("/v4/diary/wish/list/", handleWishList)
	mux.HandleFunc("/v4/diary/wish/save", handleWishSave)
	mux.HandleFunc("/v4/mileage/inven/items", handleMileageInven)
	mux.HandleFunc("/v4/profile/intro/", handleProfileIntroSave)
	mux.HandleFunc("/v4/profile/image", handleProfilePhotoSave)
	mux.HandleFunc("/v4/profile/", handleProfile)
	mux.HandleFunc("/v4/avatar/{aid}/profile", handleAvatarProfileSave)
	mux.HandleFunc("GET /v4/avatar/wearitem/{aid}/{lang}", handleWornItems)
	mux.HandleFunc("GET /v4/avatar/generatelink/{type}/{aid}", handleGenerateLink)
	mux.HandleFunc("POST /v4/avatar/wearitem/checkgacha", economy.HandleWornItemGacha)
	mux.HandleFunc("/v4/avatar/", handleAvatarInfo)
	mux.HandleFunc("/v4/banned/keyword", handleBannedKeyword)
	mux.HandleFunc("/v4/rcmdpost/list", handleRecommendPostList)
	mux.HandleFunc("/v4/storybook/list", httpx.HandleJSONBody(storyEmptyListBody))
	mux.HandleFunc("/v4/shop/storygacha/list", httpx.HandleJSONBody(storyEmptyListBody))
	mux.HandleFunc("/v4/line/event/invite/validate", httpx.HandleJSONBody(lineEventValidBody))
	mux.HandleFunc("/v4/line/event/invite/friend/list", httpx.HandleJSONBody(lineEventFriendListBody))
	mux.HandleFunc("/", handleRoot)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some screens put their static base in front of an absolute picture URL (the boss result asked
		// "/https://play-static.line-scdn.net/cherry/fish/4901.png" and hung): serve the URL's own path.
		for _, scheme := range []string{"/https://", "/http://"} {
			if rest, ok := strings.CutPrefix(r.URL.Path, scheme); ok {
				if _, p, ok := strings.Cut(rest, "/"); ok {
					r.URL.Path, r.URL.RawPath = "/"+p, ""
				}
			}
		}
		if strings.Contains(r.URL.Path, "/../") && assets.Archive.ServeRoute(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// handleBadgeInfos serves GET /v4/badge/infos/. POSTBOX is the account's unread mail count, CHAT its unread 1:1 chat
// messages, and IFRD its incoming pending friend requests (all 0 without a session); every other key stays as
// badgeInfosBody has it.
func handleBadgeInfos(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	postbox, aid, aidStr := 0, uint64(0), ""
	if acc := store.SessionAccountLocked(r); acc != nil {
		postbox = economy.UnreadMail(acc, economy.NowFunc())
		aidStr = acc.Aid
		aid, _ = strconv.ParseUint(acc.Aid, 10, 64)
	}
	store.AccountsMu.Unlock()
	// The chat and friend-request counts are read with no account lock held: the talk list takes its own lock and the account lookups.
	chat := lpn.AvatarChatUnread(aid)
	store.SocialMu.Lock()
	ifrd := incomingFriendRequestsLocked(aidStr)
	store.SocialMu.Unlock()
	newsUnread, alertUnread := newsBadgeCounts(aidStr, economy.NowFunc())
	body := strings.Replace(badgeInfosBody, `"POSTBOX":0`, `"POSTBOX":`+strconv.Itoa(postbox), 1)
	body = strings.Replace(body, `"CHAT":0`, `"CHAT":`+strconv.Itoa(chat), 1)
	body = strings.Replace(body, `"IFRD":0`, `"IFRD":`+strconv.Itoa(ifrd), 1)
	body = strings.Replace(body, `"NEWS":0`, `"NEWS":`+strconv.Itoa(newsUnread), 1)
	httpx.WriteJSON(w, http.StatusOK, strings.Replace(body, `"ALERT":0`, `"ALERT":`+strconv.Itoa(alertUnread), 1))
}

// handleBadgeReset acknowledges POST /v4/r/badge/reset/<BADGE> (e.g. CSET, FACE after a
// Face Shop purchase) and persists NEWS/ALERT read watermarks.
func handleBadgeReset(w http.ResponseWriter, r *http.Request) {
	badge := strings.TrimPrefix(r.URL.Path, "/v4/r/badge/reset/")
	if r.Method != http.MethodPost || badge == "" || strings.Contains(badge, "/") {
		httpx.ServeNotFound(w)
		return
	}
	if badge == "NEWS" || badge == "ALERT" {
		resetNewsBadge(r, badge)
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":{}}`)
}

// handleMenuIcon serves GET /cherry/menu/<file>, a picture embedded from data/menuicons, and /cherry/menu/<folder>/<file>,
// one of the original pictures warmMenuArt found (no other file of the store).
func handleMenuIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/cherry/menu/")
	var b []byte
	var err error
	if have := menuArt.Load(); have != nil && (*have)[name] {
		b, err = fs.ReadFile(menuArtFS, name)
	} else {
		b, err = fs.ReadFile(data.MenuIcons, "menuicons/"+name)
	}
	if err != nil || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}

func handleHomeListExt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, buildHomeListExtBody())
}

type closetInventoryItem struct {
	ItemCode       string `json:"itemCode"`
	InvenSeq       string `json:"invenSeq"`
	Count          int    `json:"count"`
	Price          int    `json:"price"`
	NewArrival     bool   `json:"newArrival"`
	SpecialEffects string `json:"specialEffects"`
	Grade          string `json:"grade"`
	DyeType        int    `json:"dyeType"`
	// ColorAndTransparencies is set for a dyed garment only (omitted otherwise, so undyed rows stay as they were).
	ColorAndTransparencies []store.DyeColor `json:"colorAndTransparencies,omitempty"`
}

type closetBasicFaceItem struct {
	ItemCode string `json:"itemCode"`
}

type closetItemsResult struct {
	BasicFaceList []closetBasicFaceItem `json:"basicFaceList"`
	InventoryList []closetInventoryItem `json:"inventoryList"`
}

func handleClosetItemsAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	var codes []string
	animal := false
	var paid map[string]int64            // copy-on-write, safe to read after unlock
	var dyes map[string][]store.DyeColor // copy-on-write, safe to read after unlock
	if acc != nil {
		codes = store.AccountOwnedCodes(acc)
		animal = acc.Gender == "ANIMAL"
		paid = acc.PaidPrices
		dyes = acc.DyeColors
	}
	store.AccountsMu.Unlock()
	basicFaceItems := make([]closetBasicFaceItem, 0, len(codes))
	seenFaceCategories := make(map[string]struct{}, 5)
	for _, code := range codes {
		if store.IsBasicFaceItemCode(code) {
			category := code[2:4]
			if _, seen := seenFaceCategories[category]; !seen {
				basicFaceItems = append(basicFaceItems, closetBasicFaceItem{ItemCode: code})
				seenFaceCategories[category] = struct{}{}
			}
		}
	}
	order := store.ClosetOrder(codes)
	items := make([]closetInventoryItem, 0, len(order))
	for i, code := range order {
		if !itemcode.Fits(animal, code) {
			continue // owned but hidden (owner, 2026-12-29); invenSeq still counts it, as every other reader of ClosetOrder does
		}
		price, grade := economy.ClosetPrice(paid, code) // faces and unclassified codes: price 0, grade N
		item := closetInventoryItem{ItemCode: code, InvenSeq: strconv.Itoa(i + 1), Count: 1, Price: int(price), Grade: grade}
		if colors, ok := dyes[code]; ok {
			item.DyeType, item.ColorAndTransparencies = store.DyeTypeTwoLayers, store.DyeLayers(colors)
		}
		items = append(items, item)
	}
	payload, _ := json.Marshal(struct {
		Result closetItemsResult `json:"result"`
	}{Result: closetItemsResult{BasicFaceList: basicFaceItems, InventoryList: items}})
	httpx.WriteJSON(w, http.StatusOK, string(payload))
}

func handlePlayDetailLPRmchat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, playDetailLPRmchatBody)
}

func handleSnsTerms(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, snsTermsBody)
}

func handleArtsStrings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	ast := loadArtsStrings()
	if ast == nil {
		httpx.ServeNotFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(ast)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ast)
}

func handleCheckResource2(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if assets.Archive.Streaming() {
		assets.Archive.WriteCheckResource2(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, checkResource2Body)
}

func handleSplash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !validSplashPath(r.URL.Path) {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, splashSkipBody)
}

// guestSecret keys the guest header (AGENTS Auth): X-LINEPLAY-ACNT = md5hex(uniqueCode + guestSecret).
const guestSecret = "vocky7dkd722i1u8ak84o"

// handleGuestGenerate: a device's uniqueCode is its UUID, so a device that lost its login gets its own
// account back (store.GuestLogin). A body or header that does not check out is refused with 400.
func handleGuestGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	var req struct {
		UniqueCode string `json:"uniqueCode"`
	}
	raw, err := httpx.ReadNativeBody(r)
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	if err != nil || !store.ValidGuestCode(req.UniqueCode) || !guestHeaderOK(r, req.UniqueCode) {
		log.Printf("cherry: guest generate refused")
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	token, err := guestToken(req.UniqueCode)
	if errors.Is(err, store.ErrUnknownCode) || errors.Is(err, store.ErrBanned) {
		log.Printf("cherry: guest generate refused")
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":{"provider":"lineplay","accessToken":"`+token+`"}}`)
}

// guestToken is the account token for a device code. In discord and dev-fake only a code the sign-in minted is accepted
// (store.ErrUnknownCode for any other); lab-guest keeps the device-bound guests.
func guestToken(code string) (string, error) {
	switch config.Current().AuthMode {
	case config.AuthDiscord, config.AuthDevFake:
		return store.CodeLogin(code)
	}
	return store.GuestLogin(code)
}

func guestHeaderOK(r *http.Request, uniqueCode string) bool {
	sum := md5.Sum([]byte(uniqueCode + guestSecret))
	want := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-LINEPLAY-ACNT")), []byte(want)) == 1
}

func handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	acc := store.CurrentAccount(r) // identity mode: nil without a known token (no fallback)
	if acc == nil {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	store.RecordPlayerIPLocked(acc, httpx.PlayerAddr(r))
	token, err := store.MintAliasLocked(acc)
	store.AccountsMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	w.Header().Add("Set-Cookie", avAuthSetCookie(token, r))
	httpx.WriteJSON(w, http.StatusOK, `{"result":`+sessionResultBody(acc)+`}`)
}

func handleCheckSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	store.RecordPlayerIPLocked(acc, httpx.PlayerAddr(r))
	token, err := store.MintAliasLocked(acc)
	store.AccountsMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	w.Header().Add("Set-Cookie", avAuthSetCookie(token, r))
	httpx.WriteJSON(w, http.StatusOK, fmt.Sprintf(`{"Timestamp":"%d","result":%s}`, time.Now().Unix(), sessionResultBody(acc)))
}

// handleSessionOut serves PUT /v4/sessionout, the settings Logout and the terms popup's X (ReqLogoutWithCachePolicy
// 0x1bda75c, body "null"). The account of the AV_AUTH cookie loses every login and code (store.Logout), so it signs in with
// Discord again. The client logs out locally only on 200 with result true (ResLogoutWithCachePolicy 0x1b6a4e8, asBool);
// any error is its "Network Error". A request whose login is already gone gets true too: the device has nothing to keep.
func handleSessionOut(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		httpx.ServeNotFound(w)
		return
	}
	if _, err := store.Logout(httpx.CookieValue(r, "AV_AUTH")); err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

const maxCreateAvatarBody = httpx.MaxJSONBody

type createAvatarRequest struct {
	Name       string            `json:"name"`
	AvatarType string            `json:"avatarType"`
	NationCode string            `json:"nationCode"`
	SkinColor  json.RawMessage   `json:"skinColor"`
	ItemCodes  []json.RawMessage `json:"itemCodes"`
}

// itemCodesFromJSON accepts the client's item code strings and the legacy
// numeric base/skin codes; anything else (objects/arrays/bools/null) is
// rejected before the account is touched. On rejection it also reports the
// JSON kind of the offending element for diagnostics, never its value.
func itemCodesFromJSON(raws []json.RawMessage) ([]string, string, bool) {
	codes := make([]string, 0, len(raws))
	for _, raw := range raws {
		if string(raw) == "null" {
			return nil, "null", false
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			codes = append(codes, s)
			continue
		}
		var n json.Number
		if err := json.Unmarshal(raw, &n); err == nil {
			codes = append(codes, n.String())
			continue
		}
		return nil, jsonValueKind(raw), false
	}
	return codes, "", true
}

// fitSpecies drops the creation codes the sex cannot wear, instead of failing the creation: each species keeps
// only its own items (itemcode.Fits). The creation
// catalogs in data/dressup.json offer each sex only its own parts, so a real client should not send any of these.
func fitSpecies(gender string, codes []string) []string {
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if !itemcode.Fits(gender == "ANIMAL", c) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// jsonValueKind names the top-level JSON kind of raw without decoding it.
func jsonValueKind(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return "empty"
	}
	switch s[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "bool"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

// logCreateAvatarReject emits the diagnostic line for a rejected
// /v4/create/avatar request. It must never carry request headers, cookie,
// name, item codes or raw JSON. bodyBytes is bounded by maxJSONBody+1.
func logCreateAvatarReject(stage string, bodyBytes int, detail string) {
	if detail == "" {
		log.Printf("CREATE avatar rejected stage=%s bytes=%d", stage, bodyBytes)
		return
	}
	log.Printf("CREATE avatar rejected stage=%s bytes=%d %s", stage, bodyBytes, detail)
}

func handleCreateAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	body := io.Reader(r.Body)
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			logCreateAvatarReject("gzip", 0, "")
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		defer zr.Close()
		body = zr
	}
	raw, err := io.ReadAll(io.LimitReader(body, httpx.MaxJSONBody+1))
	if err != nil {
		logCreateAvatarReject("read", len(raw), "")
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if len(raw) > httpx.MaxJSONBody {
		logCreateAvatarReject("size", len(raw), "")
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	var req createAvatarRequest
	nativeTerminator, err := httpx.UnmarshalNativeJSON(raw, &req)
	if err != nil {
		stage := "json"
		if errors.Is(err, httpx.ErrUnsafeText) {
			stage = "text"
		}
		logCreateAvatarReject(stage, len(raw), fmt.Sprintf("nativeTerminator=%t", nativeTerminator))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if !validNickname(req.Name) { // the stock client checks the same before sending (NaCreateLayer::CheckValidNickName)
		logCreateAvatarReject("name", len(raw), fmt.Sprintf("nameBytes=%d", len(req.Name)))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	name := economy.MaskBannedWords(req.Name)
	gender := normalizeAvatarType(req.AvatarType)
	if gender == "" {
		logCreateAvatarReject("avatarType", len(raw), "typeLen="+strconv.Itoa(len(req.AvatarType)))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	itemCodes, badKind, ok := itemCodesFromJSON(req.ItemCodes)
	if !ok {
		logCreateAvatarReject("itemCodes", len(raw), fmt.Sprintf("count=%d firstType=%s", len(req.ItemCodes), badKind))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if len(itemCodes) > createAvatarMaxItems {
		logCreateAvatarReject("itemCodes", len(raw), fmt.Sprintf("count=%d max=%d", len(itemCodes), createAvatarMaxItems))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if unknown := unlistedCreationCodes(itemCodes); unknown > 0 && config.IdentityMode() {
		// Identity modes grant only codes the creation catalogue serves (a creation's items are gifts there, so any other
		// code would be a free item); a code outside it gets the same 400 as any other malformed creation. The lab keeps any code.
		logCreateAvatarReject("itemCodes", len(raw), fmt.Sprintf("count=%d unlisted=%d", len(itemCodes), unknown))
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	itemCodes = fitSpecies(gender, itemCodes)
	skin, ok := skinColorString(req.SkinColor)
	if !ok {
		logCreateAvatarReject("skinColor", len(raw), "")
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if skin == "" {
		skin = "1"
	}

	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	store.AccountsMu.Lock()
	previous, previousID := *acc, store.NextAvatarID
	if acc.Aid == "0" {
		// libgame's Room Party cells blank any friend whose avatarNo is a single character (NaRoomPartySearchCell/NormalCell::InitUI), so aids start at 10.
		store.NextAvatarID = max(store.NextAvatarID, store.MinAvatarID-1) + 1
		if strconv.FormatUint(store.NextAvatarID, 10) == store.FriendAID {
			store.NextAvatarID++
		}
		acc.Aid = strconv.FormatUint(store.NextAvatarID, 10)
		acc.AvatarCreated = time.Now().UnixMilli() // the profile's "Avatar Birthday"
	}
	acc.Name = name
	acc.Gender = gender
	acc.Skin = skin
	acc.Country = req.NationCode
	owned := store.AccountInventoryCodes(acc)
	acc.InventoryCodes = store.AppendUniqueItemCodes(owned, itemCodes)
	if config.IdentityMode() { // the creation items are granted on every creation, and are gifts: they sell for nothing
		acc.PaidPrices = creationGifts(acc.PaidPrices, owned, itemCodes)
	}
	acc.ItemCodes = append([]string(nil), itemCodes...)
	aid, sessionKey := acc.Aid, acc.SessionKey
	token := store.AddAliasLocked(acc)
	err = store.SaveLocked(nil, acc)
	if err != nil {
		*acc, store.NextAvatarID = previous, previousID
		store.RemoveAliasLocked(token)
	}
	store.AccountsMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}

	w.Header().Add("Set-Cookie", avAuthSetCookie(token, r))
	payload, _ := json.Marshal(struct {
		Result store.AvatarResult `json:"result"`
	}{store.AvatarResult{
		AvatarID:    aid,
		Name:        name,
		Gender:      req.AvatarType,
		SessionKey:  sessionKey,
		AvatarCode:  store.AvatarCodeForID(aid),
		Items:       store.AvatarItemsFromCodes(itemCodes),
		PetProfiles: []string{},
	}})
	httpx.WriteJSON(w, http.StatusOK, string(payload))
}

// creationGifts returns paid with store.GiftPaid set for each of codes the account did not own before the creation
// (copy-on-write: the rollback of a failed save keeps the old map). Owned codes keep the price they were paid.
func creationGifts(paid map[string]int64, owned, codes []string) map[string]int64 {
	next := maps.Clone(paid)
	for _, c := range codes {
		if slices.Contains(owned, c) {
			continue
		}
		if next == nil {
			next = map[string]int64{}
		}
		next[c] = store.GiftPaid
	}
	return next
}

// skinColorString accepts only a scalar string or number (or absent/null);
// objects, arrays and bools are rejected before the account is touched.
func skinColorString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String(), true
	}
	return "", false
}

func handleCreateComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	economy.HandleWelcomeGift(w, r)
}

func handleAvatarSaveV2(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, httpx.MaxJSONBody+1))
	if err != nil || len(raw) > httpx.MaxJSONBody {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	var req []store.AvatarSaveItem
	if _, err := httpx.UnmarshalNativeJSON(raw, &req); err != nil || req == nil || len(req) > avatarSaveMaxItems {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	for _, item := range req {
		if item.ItemCode == nil || *item.ItemCode == "" {
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		if len(item.InvenSeq) > 0 {
			var seq int
			if strings.TrimSpace(string(item.InvenSeq)) == "null" || json.Unmarshal(item.InvenSeq, &seq) != nil {
				httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
				return
			}
		}
	}

	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	outfit := make([]string, 0, len(req))
	for _, item := range req {
		outfit = append(outfit, *item.ItemCode)
	}
	previous := *acc
	if err := store.SetAvatarOutfitLocked(acc, outfit); err != nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	err = store.SaveLocked(nil, acc)
	if err != nil {
		*acc = previous
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	info := store.AvatarInfoForAccount(store.AccountSnapshot{
		Aid: acc.Aid, Name: acc.Name, Gender: acc.Gender, Skin: acc.Skin,
		Country: acc.Country, ItemCodes: append([]string(nil), acc.ItemCodes...),
		InventoryCodes: store.AccountOwnedCodes(acc), DyeColors: acc.DyeColors,
	})
	store.AccountsMu.Unlock()
	payload, _ := json.Marshal(struct {
		Result store.AvatarInfoResult `json:"result"`
	}{Result: info})
	httpx.WriteJSON(w, http.StatusOK, string(payload))
}

func handleAvatarInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/v4/avatar/")
	if !ok || id == "" || strings.Contains(id, "/") || !httpx.IsAllDigits(id) {
		httpx.ServeNotFound(w)
		return
	}
	payload, _ := json.Marshal(struct {
		Result store.AvatarInfoResult `json:"result"`
	}{Result: avatarInfoOf(id)})
	httpx.WriteJSON(w, http.StatusOK, string(payload))
}

// handleWornItems is GET /v4/avatar/wearitem/<aid>/<lang>, the "Worn items" button of a profile (NaProfilePopup button 15,
// ReqFollowFashionItemList 0x1bdd02c): the items the avatar wears, as handleAvatarInfo shows it.
func handleWornItems(w http.ResponseWriter, r *http.Request) {
	aid := r.PathValue("aid")
	if !httpx.IsAllDigits(aid) {
		httpx.ServeNotFound(w)
		return
	}
	info := avatarInfoOf(aid)
	codes := make([]string, 0, len(info.Items))
	for _, it := range info.Items {
		codes = append(codes, it.CD)
	}
	httpx.WriteObj(w, map[string]any{"result": economy.WornItemRows(r, info.Gender, codes)})
}

// avatarInfoOf is the public look of avatar id: a player, the synthetic Friend, a create-flow clone, else an empty avatar.
func avatarInfoOf(id string) store.AvatarInfoResult {
	info := store.AvatarInfoResult{
		AvatarID:    id,
		Gender:      "FEMALE",
		SType:       "NORMAL",
		Skin:        "1",
		Country:     "JP",
		Items:       []store.AvatarItem{},
		PetProfiles: []string{},
	}
	if acc, ok := store.AccountByAvatarID(id); ok {
		info = store.AvatarInfoForAccount(acc)
	} else if id == store.FriendAID {
		info.Name = store.FriendName()
		info.Items = store.AvatarItemsFromCodes(workableLook("FEMALE"))
	} else if sex, ok := store.ActiveProfiles().CloneAvatars[id]; ok {
		// The four clone avatars the create flow asks for (NaCreateLayer::InitCloneAvatars); their
		// synthesized appearance is operator data (profiles.json): clone_looks where given, else the sex's look.
		info.Name = store.ActiveProfiles().CloneName
		info.Gender = sex
		codes := workableLook(sex)
		if look, ok := store.CloneLookOf(id); ok {
			info.Skin = look.Skin
			codes = look.Codes
		}
		info.Items = store.AvatarItemsFromCodes(codes)
	}
	return info
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	// A generated landscape has no archive folder, so its item files are answered before the stream could look.
	if economy.ServeLandscapeFile(w, r) {
		return
	}
	// Cherry-made 2F/3F remodeling items alias the original yellow room-grid art (remodel.go).
	if economy.ServeRemodelFile(w, r) {
		return
	}
	// A streamed file (or dp.png) wins; a miss falls through to the generated thumbnail below.
	if assets.Archive.ServeRoute(w, r) {
		return
	}
	// The diary skin originals (the skin_file.ini lists above name them), with or without streaming.
	if assets.Archive.ServeDiarySkin(w, r) {
		return
	}
	// Streaming off: the static-base craft art and photozone frames are read from the store's originals
	// (streaming on: R2 alone answers them).
	if !assets.Archive.Streaming() && economy.ServeGardenCraftArt(w, r) {
		return
	}
	// A converted iOS-only item (cmd/cherry-assets convert) answers from the local generated tree when R2 did not.
	if assets.ServeGeneratedItem(w, r) {
		return
	}
	// A dyeable garment's dye preview mask that the stream lacks (economy.ServeDyeMask); the dp.png generator follows.
	if economy.ServeDyeMask(w, r) {
		return
	}
	// A furniture facing the backups lack (Room Deco rotation / Interior Shop preview): mirror, opposite facing,
	// or transparent foreground overlay (thumbs.ServeMirroredFacing).
	if r.Method == http.MethodGet {
		if kind, id, file, ok := assets.ItemRoute(r.URL.Path); ok && thumbs.ServeMirroredFacing(w, kind, id, file) {
			return
		}
	}
	// Missing Interior Shop preview sprites (tile/mood/weather ex.png, original landscape fl_l0_a00.png).
	if r.Method == http.MethodGet {
		if kind, id, file, ok := assets.ItemRoute(r.URL.Path); ok && thumbs.ServeItemPreview(w, kind, id, file) {
			return
		}
	}
	if r.Method == http.MethodGet {
		if kind, id, ok := thumbs.ParseDpPath(r.URL.Path); ok {
			thumbs.ServeDpPNG(w, kind, id)
			return
		}
	}
	if r.Method == http.MethodGet && economy.ServeAttendanceSkin(w, r.URL.Path) {
		return
	}
	if r.Method == http.MethodGet && isUpdateIniPath(r.URL.Path) {
		body := emptyUpdateIniBody
		if isTx543UpdateIniPath(r.URL.Path) {
			body = tx543UpdateIniBody
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
		return
	}
	if r.Method == http.MethodGet && isSkinFileIniPath(r.URL.Path) {
		body, ok := diarySkinListBody(r.URL.Path)
		if !ok {
			body = skinFileIniBody
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
		return
	}
	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "arts_strings.ast") {
		handleArtsStrings(w, r)
		return
	}
	httpx.ServeNotFound(w)
}

func validSplashPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/v4/resource/splash/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	return httpx.IsAllDigits(parts[0]) && httpx.IsAllDigits(parts[1])
}

func isSkinFileIniPath(path string) bool {
	return strings.HasPrefix(path, "/arts_diaryskin_") && strings.HasSuffix(path, "/skin_file.ini")
}

func isUpdateIniPath(path string) bool {
	name := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		name = path[i+1:]
	}
	switch name {
	case "update_en.ini", "update_jp.ini", "update_ja.ini":
	default:
		return false
	}
	dir := path[:len(path)-len(name)]
	prefixes := []string{
		"/arts_animation_ini_00531/",
		"/arts_sound_ini_00530/",
		"/arts_tx_ini_00540/",
		"/arts_tx_ini_00541/",
		"/arts_tx_ini_00542/",
		"/arts_tx_ini_00543/",
		"/arts_ui_ini_00540/",
		"/arts_subui_ini_00000/",
	}
	for _, p := range prefixes {
		if dir == p {
			return true
		}
	}
	return false
}

func isTx543UpdateIniPath(path string) bool {
	switch path {
	case "/arts_tx_ini_00543/update_en.ini", "/arts_tx_ini_00543/update_jp.ini":
		return true
	}
	return false
}

func sessionResultBody(acc *store.Account) string {
	store.AccountsMu.Lock()
	sessionKey, mid, avatarUserID, aid := acc.SessionKey, acc.Mid, acc.AvatarUserID, acc.Aid
	store.AccountsMu.Unlock()
	return fmt.Sprintf(`{"sessionKey":"%s","mid":"%s","avatarUserId":"%s","aid":"%s","lineId":"%s","lineName":"","termAge":false}`,
		sessionKey, mid, avatarUserID, aid, guestLineID(aid))
}

// guestLineID is the lineId of a guest account. The client checks saves for the LINE ID with find(lineId) and
// no empty guard (NaDiaryProfileEditView::SubmitChanges 0x1e13ff4, NaDiaryIntroEditView::Submit 0x1e13d14,
// NaClosetStylingNamePopup 0x1ff24a8), and find("") always hits, so an empty lineId refuses every save. No
// reader treats a non-empty value as a LINE-linked account (lineid-spec.md, 2026-10-28). It is longer than
// any text those fields accept (status 50, nickname 20 runes), so it can never match. lineName stays "":
// creation would pre-fill the nickname with it.
func guestLineID(aid string) string {
	return fmt.Sprintf("cherry-guest-%010s-%s", aid, strings.Repeat("0", 40))
}

// avAuthSetCookie is the AV_AUTH Set-Cookie of an answer to r. HttpOnly keeps script in a WebView from reading it;
// SameSite=Lax keeps a cross-site subresource request from carrying it (the GET writes of the guestbook and pins need
// the same origin or a top-level navigation); Secure is set only on a TLS request, so the plain port never sends one.
// Whether the native parser stops at the closing quote (it already tolerates "; Path=/") is not verified here: the
// device test of PLAN 8.6b part 4 must confirm sign-in after the change.
func avAuthSetCookie(token string, r *http.Request) string {
	c := `AV_AUTH="` + token + `"; Path=/; HttpOnly; SameSite=Lax`
	if r.TLS != nil {
		c += "; Secure"
	}
	return c
}
