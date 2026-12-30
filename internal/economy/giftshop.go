package economy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/store"
)

// Home menu Gift Shop (goSomewhere(giftShop)): buy an item for any player with an avatar, friend or not. Owner
// decision 2026-12-07; the original took gifts even from blocked players: their mail rows carry fromBlocked and show
// string 10226 "No message will be shown when blocked avatars send you gifts." (store.MailRow.PostRow). Client side (menu audit
// 2026-10-28, rows-b-spec.md section 2): ParseGiftTable 0x2adbe48 reads DRESS and ROOM only; the send reply
// ResGiftShopSendGift 0x1b2be6c takes result.errorCode into NaGiftShopSendDXTableLayer::ShowSendFailedMessage,
// which has its own boxes for 2014, 2015 and 62100 only (signup, email and friend-age gates); every other code
// shows "Please check your network." (10075). So a refused gift is answered with 200 and result.errorCode, and
// its text cannot say more than that box does.

const giftMessageMax = 500 // staff mail's bound (mailbox.go handleAdminMail)

// giftDress reports whether a Fashion Shop tab sells the code (the M and A tab sets of handleShopList).
func giftDress(code string) bool {
	for _, g := range []string{"M", "A"} {
		for _, tab := range []string{"DHAIR", "DRESS", "TOPS", "BTTM", "SHOE", "ACC"} {
			prefix, slots := fashionSlots(g + tab)
			if code[:2] == prefix && slices.Contains(slots, code[2:4]) {
				return true
			}
		}
	}
	return false
}

// giftCatalogItem is the catalog item a gift may carry now: a clothing or furniture item the shops sell on sale
// now, priced in Gems. Landscapes (Cash), pets, faces and anything unpriced are refused.
func giftCatalogItem(code string, now time.Time) (shopItem, bool) {
	it := loadCatalog().byCode[code]
	if it == nil || !onSale(code, now) {
		return shopItem{}, false
	}
	switch _, kind := classify(code); kind {
	case kindFashion:
		if !giftDress(code) {
			return shopItem{}, false
		}
	case kindInterior:
	default:
		return shopItem{}, false
	}
	if _, cash, _, ok := ItemPrice(code); !ok || cash {
		return shopItem{}, false
	}
	return *it, true
}

// giftPrice is what a gift charges now: the daily deal price when the item is on deal, else the table price (buy's rule).
func giftPrice(code string, deals dealSet) int64 {
	if d, deal := deals[code]; deal {
		return d
	}
	price, _, _, _ := ItemPrice(code)
	return price
}

// WishlistMax is the most codes one wish list holds: NaWishListDataContainer::IsFull is true at four rows, and
// CNaGiftShopLayer::OnTryRegistNewWishListItem refuses a fifth before it sends anything.
const WishlistMax = 4

// WishlistOK reports whether a code may join a wish list now: the gift rule (giftCatalogItem), a clothing or
// furniture item the shops sell now, priced in Gems. web/wishlist.go checks only the codes a save adds.
func WishlistOK(code string) bool {
	_, ok := giftCatalogItem(code, NowFunc())
	return ok
}

// WishRows are the wish-list rows the client parses (ParseWishListJsonData reads itemCode, itemType, selling and
// specialEffects). selling is WishlistOK; a code the shops no longer list keeps its row with selling false.
func WishRows(codes []string) []map[string]any {
	now := NowFunc()
	rows := make([]map[string]any, 0, len(codes))
	for _, code := range codes {
		_, selling := giftCatalogItem(code, now)
		effects := ""
		if it := loadCatalog().byCode[code]; it != nil && it.Animated {
			effects = "ANIMATION"
		}
		rows = append(rows, map[string]any{"itemCode": code, "itemType": itemTypeOf(code), "selling": selling,
			"specialEffects": effects})
	}
	return rows
}

func giftRow(it shopItem, host string, deals dealSet, now time.Time) map[string]any {
	row := priceKeys(it, deals, now)
	_, _, grade, _ := ItemPrice(it.Code)
	for k, v := range map[string]any{"name": ItemName(it.Code), "itemID": it.ID, "itemType": itemTypeOf(it.Code),
		"representImageURL": itemImageURL(it.Code, host), "grade": grade, "existInven": false,
		"sellingStart": "", "discountStart": "", "recycleReward": 0, "vipMessageType": 0} {
		row[k] = v
	}
	return row
}

// GiftShopRows is prices.json gift_shop (Cherry-made): the Gift Shop rows of each tab after the day's deals.
type GiftShopRows struct {
	Best    int `json:"best"`    // the most-wished giftable items, grade BEST
	Premium int `json:"premium"` // a daily pick of animated items, grade PREMIUM
	Daily   int `json:"daily"`   // a daily pick of the other items
}

const giftShopRowsMax = 500 // per count: keeps the reply far below what timed out (19,385 rows, 9.2 MB)

// giftShopRows is the gift_shop counts in use; an override file written before they existed gets 20/40/120.
func giftShopRows() GiftShopRows {
	if g := ActivePrices().GiftShop; g != nil {
		return *g
	}
	return GiftShopRows{Best: 20, Premium: 40, Daily: 120}
}

// Gift Shop grades: CNaGiftShopLayer::SetTableViewData 0x2289f3c fills the PREMIUM and BEST tabs with the rows whose
// grade (sShopItem+88) is exactly that word; the ALL tab shows every row [S].
const (
	giftGradeBest    = "BEST"
	giftGradePremium = "PREMIUM"
	giftGradeNormal  = "N"
)

// giftDay is what one category's Gift Shop has for one species on one game day: every item that may be given, where each is
// in the catalog, and the items in the day's draw (dayRank), animated and not. Shared by every request: read only.
type giftDay struct {
	giftable      []shopItem
	at            map[string]int
	premium, rest []shopItem
}

// giftDayOf is the day of category cat ("DRESS", "ROOM") for a species, kept with the other shop values (shopmemo.go).
func giftDayOf(cat string, animal bool, now time.Time) giftDay {
	return memoAt(now).gift(fmt.Sprint(cat, animal), func() giftDay {
		list := loadCatalog().fashion
		if cat == "ROOM" {
			list = loadCatalog().interior
		}
		day := AttendDayKey(now)
		g := giftDay{at: map[string]int{}}
		var ranked []dealRanked
		for _, it := range list {
			if !itemcode.Fits(animal, it.Code) {
				continue // a shop shows the viewer's own species; the other's gifts go through its wish list
			}
			if _, ok := giftCatalogItem(it.Code, now); ok {
				g.at[it.Code] = len(g.giftable)
				g.giftable = append(g.giftable, it)
				ranked = append(ranked, dealRanked{code: it.Code, rank: dayRank(day, it.Code)})
			}
		}
		slices.SortFunc(ranked, func(a, b dealRanked) int { return cmp.Compare(a.rank, b.rank) })
		for _, d := range ranked {
			if it := g.giftable[g.at[d.code]]; it.Animated {
				g.premium = append(g.premium, it)
			} else {
				g.rest = append(g.rest, it)
			}
		}
		return g
	})
}

// giftShopSelection is one category's Gift Shop: the giftable deals of the day, the most-wished items (BEST), a daily
// pick of animated items (PREMIUM) and a daily pick of the rest, each item once. The whole catalog went out until
// 2026-11-28 (19,385 clothing rows, 9.2 MB, 1 to 8 s to build): phones timed out and the shop stayed empty. The client
// has no paging for this list (ReqGiftShopItemList 0x1b97f60 sends only the category and tab).
func giftShopSelection(g giftDay, deals dealSet) ([]shopItem, map[string]string) {
	counts := giftShopRows()
	wished := wishCounts()
	grades := map[string]string{}
	var out []shopItem
	take := func(cands []shopItem, n int, grade func(shopItem) string) {
		for _, it := range cands {
			if n == 0 {
				return
			}
			if _, dup := grades[it.Code]; dup {
				continue
			}
			grades[it.Code] = grade(it)
			out = append(out, it)
			n--
		}
	}
	byAnimation := func(it shopItem) string {
		if it.Animated {
			return giftGradePremium
		}
		return giftGradeNormal
	}
	var onDeal, best []shopItem
	for code := range deals {
		if i, ok := g.at[code]; ok {
			onDeal = append(onDeal, g.giftable[i])
		}
	}
	for code := range wished {
		if i, ok := g.at[code]; ok {
			best = append(best, g.giftable[i])
		}
	}
	catalogOrder := func(a, b shopItem) int { return cmp.Compare(g.at[a.Code], g.at[b.Code]) }
	slices.SortFunc(onDeal, catalogOrder)
	slices.SortFunc(best, func(a, b shopItem) int {
		return cmp.Or(cmp.Compare(wished[b.Code], wished[a.Code]), catalogOrder(a, b))
	})
	take(onDeal, len(deals), byAnimation)
	take(best, counts.Best, func(shopItem) string { return giftGradeBest })
	take(g.premium, counts.Premium, byAnimation)
	take(g.rest, counts.Daily, byAnimation)
	return out, grades
}

// wishCountsKeep is how long wishCounts keeps its count: the BEST tab may be that much behind. The tests set 0.
var wishCountsKeep = time.Minute

var wishCounted struct {
	sync.Mutex
	at     time.Time
	counts map[string]int
}

// wishCounts counts every account's wish list codes (Account.Wishes, at most four each), once a minute. Read only.
func wishCounts() map[string]int {
	wishCounted.Lock()
	defer wishCounted.Unlock()
	if wishCounted.counts == nil || time.Since(wishCounted.at) >= wishCountsKeep {
		wishCounted.counts, wishCounted.at = countWishes(), time.Now()
	}
	return wishCounted.counts
}

func countWishes() map[string]int {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	counts := map[string]int{}
	for _, acc := range store.AllAccountsLocked() {
		for _, code := range acc.Wishes {
			counts[code]++
		}
	}
	return counts
}

// HandleGiftShopList serves GET /v4/shop/gift/list/<CAT>/<SPECIAL>. DRESS and ROOM list giftShopSelection; FACE,
// GARDEN and any other category get an empty list (the client never parses them). SPECIAL is ALL, PREMIUM or
// BEST (GetSpecialCategoryName 0x222c3f8); every tab gets the same rows and the client filters them by grade.
func HandleGiftShopList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	cat, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v4/shop/gift/list/"), "/")
	if cat != "DRESS" && cat != "ROOM" {
		httpx.WriteJSON(w, http.StatusOK, emptyItems)
		return
	}
	animal := requesterAnimal(r)
	now := NowFunc()
	deals := dealsOn(now)
	items, grades := giftShopSelection(giftDayOf(cat, animal, now), deals)
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		row := giftRow(it, r.Host, deals, now)
		row["grade"] = grades[it.Code]
		rows = append(rows, row)
	}
	httpx.WriteJSON(w, http.StatusOK, itemsBody(rows))
}

// HandleGiftItemDetail serves GET /v4/shop/gift/item/detail/<code> (singleItemInfoURL 0x1adcd2c): the request behind
// a wish list's gift button (the Diary wish list cell, msg 10624, and the Gift Shop wish list popup, button 11). Its
// reply (ResSingleItemInfo 0x1c2db30 [S]: result.itemId, itemCode, representImagePath, price, itemName,
// sellingIconType, soldout, discount, selling, display, specialEffects, paymentType, recycleReward, discountedPrice,
// vipMessageType; top-level localeItems optional) posts 10767, which opens the gift send popup for the wish list's
// owner. It was 404 until 2026-11-28: the error path (10768) only hides the indicator, so the tap "went nowhere". An
// item that cannot be gifted (giftCatalogItem) stays 404: its wish row already says selling false.
func HandleGiftItemDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	code := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/shop/gift/item/detail/"), "/")
	now := NowFunc()
	it, ok := giftCatalogItem(code, now)
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	row := priceKeys(it, dealsOn(now), now)
	for k, v := range map[string]any{"itemId": it.ID, "itemName": ItemName(it.Code), "representImagePath": "",
		"recycleReward": 0, "vipMessageType": 0} {
		row[k] = v
	}
	httpx.WriteObj(w, map[string]any{"result": row})
}

type giftSendReq struct {
	ReceiveUser struct {
		Aid json.RawMessage `json:"aid"`
	} `json:"receiveUser"`
	CoinUnit    string `json:"coinUnit"`
	GiftMessage string `json:"giftMessage"`
	Items       []struct {
		ItemCode string          `json:"itemCode"`
		Price    json.RawMessage `json:"price"`
	} `json:"items"`
}

// giftError answers 200 with result.errorCode, the reply the send path reads (11243). A 4xx would post 11244, which
// shows nothing and leaves the system indicator up.
func giftError(w http.ResponseWriter, r *http.Request, code, msg string) {
	log.Printf("cherry: gift reject %s errorCode=%s (%s)", r.URL.Path, code, msg) // codes and text only
	httpx.WriteJSON(w, http.StatusOK, fmt.Sprintf(`{"result":{"errorCode":%q,"errorMessage":"cherry: %s"}}`, code, msg))
}

// HandleGiftSend serves POST /v4/gift/send. Gems only: the price must be the item's current price, the receiver a
// player with an avatar (no friendship needed: owner decision 2026-12-07, string 10226 at the top of the file; aid ""
// and "0" never made one). The item goes to the receiver's mailbox as an item mail carrying the sender's
// name and gift message, flagged Gift: on claim an item the receiver already owns pays no sell-back Gems, and a new
// one is granted marked as a gift, so it sells for nothing later (grantItemLocked, deals.go soldPrice).
func HandleGiftSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var req giftSendReq
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	if err != nil || len(req.Items) == 0 || len(req.Items) > maxShopBatch {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if strings.EqualFold(req.CoinUnit, "CASH") {
		giftError(w, r, errUnknown, "gifts are Gems only")
		return
	}
	if len(req.GiftMessage) > giftMessageMax {
		giftError(w, r, errUnknown, "message too long")
		return
	}
	aid := strings.Trim(strings.TrimSpace(string(req.ReceiveUser.Aid)), `"`)
	now := NowFunc()
	deals := dealsOn(now)
	codes := make([]string, 0, len(req.Items))
	var total int64
	for _, it := range req.Items {
		item, ok := giftCatalogItem(it.ItemCode, now)
		if !ok {
			giftError(w, r, errUnknown, "item cannot be gifted")
			return
		}
		want := giftPrice(item.Code, deals)
		if cp, ok := lenientInt(it.Price); !ok || cp != want {
			giftError(w, r, errUpdated, "shop updated")
			return
		}
		total += want
		codes = append(codes, item.Code)
	}

	var banner store.NewsAlert
	defer func() { // runs after the unlock below
		if banner.Type != "" {
			store.PushNewsAlert(aid, banner)
		}
	}()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	recv := store.AccountByAidLocked(aid) // the synthetic friend (store.FriendAID) has no account: refused here
	// "" and "0" are accounts that never created an avatar (about 800 in production): no receiver.
	if recv == nil || recv.Aid == acc.Aid || recv.Aid == "" || recv.Aid == "0" {
		giftError(w, r, errUnknown, "no such player")
		return
	}
	for _, code := range codes { // refused before any Gem moves
		if !itemcode.Fits(recv.Gender == "ANIMAL", code) {
			giftError(w, r, errUnknown, "receiver cannot wear item")
			return
		}
	}

	prevSender, prevRecv := *acc, *recv
	lines, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: -total}, "gift send to "+recv.Aid+" "+strings.Join(codes, ","))
	if err != nil {
		giftError(w, r, errNoMoney, "insufficient balance")
		return
	}
	for _, code := range codes {
		row := store.MailRow{Type: store.MailTypeItem, Item: code, Message: MaskBannedWords(req.GiftMessage), Sender: acc.Name, SenderAid: acc.Aid, Gift: true}
		if !addMailLocked(recv, row, ActiveRewards().Mail.DefaultDays, now) {
			*acc, *recv = prevSender, prevRecv
			giftError(w, r, errUnknown, "receiver mailbox is full")
			return
		}
	}
	if err := store.SaveLocked(lines, acc, recv); err != nil {
		*acc, *recv = prevSender, prevRecv
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	if !store.BlockedBetweenLocked(acc.Aid, recv.Aid) { // a blocked sender's gift arrives without a word, as its message does
		banner = store.NewsAlert{Type: "POSTBOX_RECEIVE", Actor: acc.Aid, ActorName: acc.Name}
	}
	httpx.WriteJSON(w, http.StatusOK, fmt.Sprintf(`{"result":{"balance":%d,"balanceUnit":"GEM"}}`, acc.Gems))
}
