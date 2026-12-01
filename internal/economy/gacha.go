package economy

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"cherry/data"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/opdata"
	"cherry/internal/room"
	"cherry/internal/store"
)

// Gacha v1 (Phase C second pass): one normal Gem gacha over the shop's clothing and furniture.
// Protocol: .agents/PLAN.md "Economy", static spec economy-20261006/gacha-phaseC.md. Reply key
// types were checked against the native parsers in libgame.so (arm64, IDA, read-only): reward
// logs sDataGachaRewardLogs::ParseJson 0x259a744, rows GachaItemInfo::SetData 0x2607950,
// collection GachaCollectionInfo::SetData 0x260c7c8, lists sDataGachaShopList::SetData 0x2608bc0,
// detail sDataGachaShopCollectionList::SetData 0x260cd6c, replies ResGachaPurchaseCoin 0x1b437f4,
// ResGachaPurchaseBundle 0x1b4d1a4, ResGachaBonusInfo 0x1a57b94, ResGachaKeywords 0x1b4c43c (an
// array), ResGachaBannerList 0x1aac350 (result object), ResGachaCategroy 0x1b17224 (result array),
// ResGachaCategroy_Detail 0x1aab120 (list object), ResGachaLikeItemList 0x1b51bb8 (result array).

// Gacha is data/gacha.json: the one Gem gacha over the shop's clothing and furniture.
//
//	id, name          the gacha's id and title (the client's gachaId and banner text)
//	coin_price        Gems per pull; bundle_price buys bundle_size pulls (1 to 50)
//	rare_percent      RARE (animated) odds per pull, 0 to 100; a bundle always includes one RARE
//	refund_percent    a duplicate refunds this percent of its price in Gems, rounded up
//	collection_max    rows served on the detail page
//	kinds             the pool: "fashion" (clothing) and/or "interior" (furniture); pets and faces never
//	exclude           item codes never drawn (each must be a sellable code)
//	category          the Category section's one tile (id, name, desc); its detail page lists this gacha
//	keyword           the one search keyword (id, name); the New link asks for id 2
//	extra             More gachas over a fixed item list (ExtraGacha), listed after this one
type Gacha struct {
	opdata.Provenance
	ID            int64         `json:"id"`
	Name          string        `json:"name"`
	CoinPrice     int64         `json:"coin_price"`
	BundlePrice   int64         `json:"bundle_price"`
	BundleSize    int           `json:"bundle_size"`
	RarePercent   int           `json:"rare_percent"`
	RefundPercent int64         `json:"refund_percent"`
	CollectionMax int           `json:"collection_max"`
	Kinds         []string      `json:"kinds"`
	Exclude       []string      `json:"exclude"`
	Category      gachaCategory `json:"category"`
	Keyword       gachaKeyword  `json:"keyword"`
	Extra         []ExtraGacha  `json:"extra,omitempty"`
}

// ExtraGacha is one more gacha: its own id (in the Cherry block), name, prices and odds, over a fixed list of
// items. rare lists the items of the RARE tier (each one of items); a bundle always includes one of them. refund_percent and
// collection_max default to the main gacha's when 0.
type ExtraGacha struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	CoinPrice     int64    `json:"coin_price"`
	BundlePrice   int64    `json:"bundle_price"`
	BundleSize    int      `json:"bundle_size"`
	RarePercent   int      `json:"rare_percent"`
	RefundPercent int64    `json:"refund_percent,omitempty"`
	CollectionMax int      `json:"collection_max,omitempty"`
	Items         []string `json:"items"`
	Rare          []string `json:"rare"`
}

// gachaDef is one gacha the client sees: the main one of gacha.json (items nil: its kinds) or one of its extra gachas.
type gachaDef struct {
	ID, CoinPrice, BundlePrice, RefundPercent int64
	Name                                      string
	BundleSize, RarePercent, CollectionMax    int
	items                                     []string
	rare                                      map[string]bool
}

// gachaDefs are the gachas in list order: the main one, then the extra ones.
func gachaDefs() []gachaDef {
	g := ActiveGacha()
	defs := []gachaDef{{ID: g.ID, Name: g.Name, CoinPrice: g.CoinPrice, BundlePrice: g.BundlePrice, BundleSize: g.BundleSize,
		RarePercent: g.RarePercent, RefundPercent: g.RefundPercent, CollectionMax: g.CollectionMax}}
	for _, x := range g.Extra {
		d := gachaDef{ID: x.ID, Name: x.Name, CoinPrice: x.CoinPrice, BundlePrice: x.BundlePrice, BundleSize: x.BundleSize,
			RarePercent: x.RarePercent, RefundPercent: x.RefundPercent, CollectionMax: x.CollectionMax,
			items: x.Items, rare: map[string]bool{}}
		if d.RefundPercent == 0 {
			d.RefundPercent = g.RefundPercent
		}
		if d.CollectionMax == 0 {
			d.CollectionMax = g.CollectionMax
		}
		for _, c := range x.Rare {
			d.rare[c] = true
		}
		defs = append(defs, d)
	}
	return defs
}

// gachaDefByID is the gacha with id.
func gachaDefByID(id int64) (gachaDef, bool) {
	for _, d := range gachaDefs() {
		if d.ID == id {
			return d, true
		}
	}
	return gachaDef{}, false
}

// poolNow is d's pool: the main gacha's kinds, or an extra gacha's items that the shop can grant (an item without art or
// price is left out, so a pull never draws what the client cannot show).
func (d gachaDef) poolNow() gachaPool {
	if d.items == nil {
		return gachaPoolNow()
	}
	var p gachaPool
	for _, code := range d.items {
		price, _, _, ok := ItemPrice(code)
		_, kind := classify(code)
		if !ok || (kind != kindFashion && kind != kindInterior) || !itemAvailable(code) {
			continue
		}
		e := gachaEntry{code: code, kind: kind, price: price, rare: d.rare[code]}
		if e.rare {
			p.rare = append(p.rare, e)
		} else {
			p.normal = append(p.normal, e)
		}
	}
	return p
}

// poolFor is d's pool as a request sees it (gachaPoolFor's animal rule).
func (d gachaDef) poolFor(r *http.Request) gachaPool {
	p := d.poolNow()
	if requesterAnimal(r) {
		p = p.animalPool()
	}
	return p
}

// gachaCategory is the Category section's one tile; catg/all/<id> lists the gacha when id is this one.
type gachaCategory struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
}

// gachaKeyword is the one search keyword; keyword/<id> lists the gacha when id is this one.
type gachaKeyword struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

var gachaFile = opdata.New("gacha.json", data.GachaJSON, checkGacha, nil)

// ActiveGacha is the gacha file in use.
func ActiveGacha() *Gacha { return gachaFile.Get() }

// CherryGachaFirst and CherryGachaLast bound the gacha ids Cherry makes (gacha.json). No archive holds an
// original gacha id: the gacha list is server-side, and the banner files in cache/gacha_banner_0 are named by
// banner ids (3699 to 5593 in the names seen), outside this block. The block shares its numbers with the Boss Coin exchange rows
// (CherryExchangeRowFirst), a different request on the wire.
const (
	CherryGachaFirst int64 = 1001
	CherryGachaLast  int64 = 2999
)

func checkGacha(g *Gacha) error {
	if err := g.CheckOrigin("cherry"); err != nil {
		return err
	}
	switch {
	case !inCherryBlock(g.ID, CherryGachaFirst, CherryGachaLast):
		return fmt.Errorf("id %d is outside the Cherry block %d-%d", g.ID, CherryGachaFirst, CherryGachaLast)
	case g.Name == "":
		return errors.New("name must not be empty")
	case g.Category.ID < 1 || strings.TrimSpace(g.Category.Name) == "":
		return errors.New("category needs an id of at least 1 and a name")
	case g.Keyword.ID < 1 || strings.TrimSpace(g.Keyword.Name) == "":
		return errors.New("keyword needs an id of at least 1 and a name")
	case g.CoinPrice < 0 || g.BundlePrice < 0:
		return errors.New("coin_price and bundle_price must not be negative")
	case g.BundleSize < 1 || g.BundleSize > 50:
		return errors.New("bundle_size must be 1 to 50")
	case g.RarePercent < 0 || g.RarePercent > 100:
		return errors.New("rare_percent must be 0 to 100")
	case g.RefundPercent < 0 || g.RefundPercent > 100:
		return errors.New("refund_percent must be 0 to 100")
	case g.CollectionMax < 1:
		return errors.New("collection_max must be at least 1")
	case len(g.Kinds) == 0:
		return errors.New("kinds must name fashion or interior")
	}
	for i, k := range g.Kinds {
		if k != "fashion" && k != "interior" || slices.Contains(g.Kinds[:i], k) {
			return fmt.Errorf("kinds: %q must be fashion or interior, once each", k)
		}
	}
	for _, code := range g.Exclude {
		if _, kind := classify(code); kind == 0 {
			return fmt.Errorf("exclude: %q is not a sellable item code", code)
		}
	}
	ids := map[int64]bool{g.ID: true}
	for i, x := range g.Extra {
		at := fmt.Sprintf("extra[%d]", i)
		switch {
		case !inCherryBlock(x.ID, CherryGachaFirst, CherryGachaLast) || ids[x.ID]:
			return fmt.Errorf("%s: id %d must be unique and inside the Cherry block %d-%d", at, x.ID, CherryGachaFirst, CherryGachaLast)
		case strings.TrimSpace(x.Name) == "":
			return fmt.Errorf("%s: name must not be empty", at)
		case x.CoinPrice < 0 || x.BundlePrice < 0:
			return fmt.Errorf("%s: coin_price and bundle_price must not be negative", at)
		case x.BundleSize < 1 || x.BundleSize > 50:
			return fmt.Errorf("%s: bundle_size must be 1 to 50", at)
		case x.RarePercent < 0 || x.RarePercent > 100 || x.RefundPercent < 0 || x.RefundPercent > 100:
			return fmt.Errorf("%s: rare_percent and refund_percent must be 0 to 100", at)
		case x.CollectionMax < 0:
			return fmt.Errorf("%s: collection_max must not be negative", at)
		case len(x.Items) == 0:
			return fmt.Errorf("%s: items must not be empty", at)
		}
		ids[x.ID] = true
		for j, code := range x.Items {
			if _, kind := classify(code); kind != kindFashion && kind != kindInterior || slices.Contains(x.Items[:j], code) {
				return fmt.Errorf("%s: items: %q must be a clothing or furniture code, once", at, code)
			}
		}
		for _, code := range x.Rare {
			if !slices.Contains(x.Items, code) {
				return fmt.Errorf("%s: rare: %q is not one of its items", at, code)
			}
		}
	}
	return nil
}

// gachaRoll returns a uniform index in [0, n). Tests replace it with a seeded or scripted source.
var gachaRoll = func(n int) int { return rand.IntN(n) }

// gachaRewardSeq numbers reward logs. ponytail: process-local; a restart can reuse numbers
// (the client's use of rewardLogSeq is unverified).
var gachaRewardSeq atomic.Int64

type gachaEntry struct {
	code  string
	kind  byte // kindFashion or kindInterior
	price int64
	rare  bool // ItemPrice grade "R": animated
}

// gachaPool is the RARE and normal tiers of the shop catalog (fashion + interior; no pets, no faces).
type gachaPool struct{ normal, rare []gachaEntry }

func gachaPoolNow() gachaPool {
	var p gachaPool
	g := ActiveGacha()
	c := loadCatalog()
	for _, src := range []struct {
		items []shopItem
		kind  byte
		name  string
	}{{c.fashion, kindFashion, "fashion"}, {c.interior, kindInterior, "interior"}} {
		if !slices.Contains(g.Kinds, src.name) {
			continue
		}
		for _, it := range src.items {
			price, _, grade, ok := ItemPrice(it.Code)
			if !ok || slices.Contains(g.Exclude, it.Code) {
				continue
			}
			e := gachaEntry{code: it.Code, kind: src.kind, price: price, rare: grade == "R"}
			if e.rare {
				p.rare = append(p.rare, e)
			} else {
				p.normal = append(p.normal, e)
			}
		}
	}
	return p
}

// pick draws one item from the RARE tier when rare is set (the normal tier if the RARE tier is
// empty), otherwise from the normal tier. The caller guarantees the pool is not empty.
func (p gachaPool) pick(rare bool) gachaEntry {
	tier := p.normal
	if rare && len(p.rare) > 0 || len(p.normal) == 0 {
		tier = p.rare
	}
	return tier[gachaRoll(len(tier))]
}

// animalPool is the pool an animal avatar draws from: both tiers without the hair and human-face items (itemcode.HumanOnly).
func (p gachaPool) animalPool() gachaPool {
	keep := func(es []gachaEntry) []gachaEntry {
		var out []gachaEntry
		for _, e := range es {
			if !itemcode.HumanOnly(e.code) {
				out = append(out, e)
			}
		}
		return out
	}
	return gachaPool{normal: keep(p.normal), rare: keep(p.rare)}
}

// rollGacha draws n pulls: each is RARE with rare_percent odds, then uniform in its tier.
// guaranteed (the 10-pull) re-rolls the last pull from the RARE tier when no pull was RARE.
func rollGacha(p gachaPool, n int, guaranteed bool) []gachaEntry {
	return rollGachaAt(p, n, guaranteed, ActiveGacha().RarePercent)
}

// rollGachaAt is rollGacha with rare percent odds of RARE per pull (the gacha's own).
func rollGachaAt(p gachaPool, n int, guaranteed bool, rare int) []gachaEntry {
	out := make([]gachaEntry, n)
	anyRare := false
	for i := range out {
		out[i] = p.pick(gachaRoll(100) < rare)
		anyRare = anyRare || out[i].rare
	}
	if guaranteed && !anyRare && n > 0 {
		out[n-1] = p.pick(true)
	}
	return out
}

// gachaRefund is the Gem refund for a duplicate: refund_percent of the price, rounded up.
func gachaRefund(price int64) int64 {
	return gachaRefundAt(price, ActiveGacha().RefundPercent)
}

// gachaRefundAt is gachaRefund with the gacha's own refund percent.
func gachaRefundAt(price, percent int64) int64 {
	return (price*percent + 99) / 100
}

// gachaRowFor is the one gacha row: the thumbnail is the first RARE item (any item if none).
// GachaType "S" makes the client price the gacha in Gems: GachaItemInfo::SetData (0x2607950) sets
// the price type to (gachaType != "S") = Cash, read by NaGachaManager::GetPriceTypeWithBuyPopupType
// (0x25c0218), 0 = Gem. FirstBuyPrice equals the price: the client offers the first-purchase price
// (GachaPriceData kind 1, "First purchase") only when firstBuyPrice < price and the collection's
// gatheringCount is 0 (GetCurrentGachaPriceData 0x2618fb4, caller 0x261a890). off is the requester's birthday discount
// (birthday.go): the discounted prices (DiscountedPrice, RetryPrice, BundleDiscountedPrice) are the discounted ones; Price
// and BundlePrice stay the table prices, and FirstBuyPrice stays the table price so no first-purchase offer appears.
func gachaRowFor(p gachaPool, off birthdayOffer) gachaRow {
	return gachaRowOf(gachaDefs()[0], p, off)
}

// gachaRowOf is gachaRowFor for the gacha d.
func gachaRowOf(g gachaDef, p gachaPool, off birthdayOffer) gachaRow {
	code := ""
	if len(p.rare) > 0 {
		code = p.rare[0].code
	} else if len(p.normal) > 0 {
		code = p.normal[0].code
	}
	coin, disc := int(g.CoinPrice), int(birthdayPriceOff(g.CoinPrice, off.Percent))
	row := gachaRow{
		ItemCode: code, ItemID: int(g.ID), GachaID: int(g.ID), GachaName: g.Name, GachaMainBannerImageURL: gachaCardURL(code),
		GachaDesc: fmt.Sprintf("%d%% normal / %d%% RARE", 100-g.RarePercent, g.RarePercent), GachaType: "S",
		Price: coin, DiscountedPrice: disc, FirstBuyPrice: coin, RetryPrice: disc,
		BundleGachaEnabled: true, BundleGachaQuantity: g.BundleSize, BundlePrice: int(g.BundlePrice),
		BundleDiscountedPrice: int(birthdayPriceOff(g.BundlePrice, off.Percent)), BundleGachaGuarantee: 1,
		Selling: true, Display: true,
		GachaKindFlagNewTypes: []string{}, GachaKeywords: []string{},
	}
	if off.active() {
		row.Discount, row.DiscountStart, row.DiscountEnd = true, strconv.FormatInt(off.Start, 10), strconv.FormatInt(off.End, 10)
	}
	return row
}

// gachaPoolFor is the pool a request sees: an animal requester gets animalPool, anyone else the whole pool.
func gachaPoolFor(r *http.Request) gachaPool {
	p := gachaPoolNow()
	if requesterAnimal(r) {
		p = p.animalPool()
	}
	return p
}

// gachaCollectionFor lists the RARE tier, then a normal sample, up to collection_max rows.
func gachaCollectionFor(p gachaPool) gachaCollection {
	return gachaCollectionOf(gachaDefs()[0], p)
}

// gachaCollectionOf is gachaCollectionFor for the gacha g.
func gachaCollectionOf(g gachaDef, p gachaPool) gachaCollection {
	items := []gachaCollectionItem{}
	for _, e := range p.rare {
		if len(items) < g.CollectionMax {
			items = append(items, gachaCollectionItem{ItemCode: e.code, Grade: "R"})
		}
	}
	for _, e := range p.normal {
		if len(items) < g.CollectionMax {
			items = append(items, gachaCollectionItem{ItemCode: e.code})
		}
	}
	return gachaCollection{CollectionNo: int(g.ID), CollectionName: g.Name, TotalLikesCount: "0", CollectionItems: items}
}

// ---- reply shapes (JSON key types as verified above) ----

type gachaResult[T any] struct {
	Result T `json:"result"`
}

// gachaRow is GachaItemInfo: one gacha in the list, and items[0] of the detail reply.
type gachaRow struct {
	ItemCode                        string   `json:"itemCode"`
	RepresentImageURL               string   `json:"representImageUrl"`
	Grade                           string   `json:"grade"`
	GachaDetailBannerImageURL       string   `json:"gachaDetailBannerImageUrl"`
	GachaMainBannerImageURL         string   `json:"gachaMainBannerImageUrl"`
	GachaPurchaseRewardBannerImgURL string   `json:"gachaPurchaseRewardBannerImgUrl"`
	VipGachaMainBannerImageURL      string   `json:"vipGachaMainBannerImageUrl"`
	GachaName                       string   `json:"gachaName"`
	GachaDesc                       string   `json:"gachaDesc"`
	GachaType                       string   `json:"gachaType"`
	GachaEffectType                 string   `json:"gachaEffectType"`
	GachaVipTitle                   string   `json:"gachaVipTitle"`
	VipGachaDesc                    string   `json:"vipGachaDesc"`
	VipGachaTarget                  string   `json:"vipGachaTarget"`
	SellingIconType                 string   `json:"sellingIconType"`
	SellingStart                    string   `json:"sellingStart"`
	SellingEnd                      string   `json:"sellingEnd"`
	DiscountStart                   string   `json:"discountStart"`
	DiscountEnd                     string   `json:"discountEnd"`
	SpecialEffects                  string   `json:"specialEffects"`
	LikesCount                      string   `json:"likesCount"`
	BottomMessage                   string   `json:"bottomMessage"`
	BotAvatarID1                    string   `json:"botAvatarId1"`
	BotAvatarID2                    string   `json:"botAvatarId2"`
	ItemID                          int      `json:"itemId"`
	GachaID                         int      `json:"gachaId"`
	Price                           int      `json:"price"`
	DiscountedPrice                 int      `json:"discountedPrice"`
	RetryPrice                      int      `json:"retryPrice"`
	FirstBuyPrice                   int      `json:"firstBuyPrice"`
	BuyCountForFree                 int      `json:"buyCountForFree"`
	CurrentBuyCount                 int      `json:"currentBuyCount"`
	BundleGachaQuantity             int      `json:"bundleGachaQuantity"`
	BundlePrice                     int      `json:"bundlePrice"`
	BundleDiscountedPrice           int      `json:"bundleDiscountedPrice"`
	BundleGachaGuarantee            int      `json:"bundleGachaGuarantee"`
	VipPrice                        int      `json:"vipPrice"`
	VipBundlePrice                  int      `json:"vipBundlePrice"`
	BundleGachaEnabled              bool     `json:"bundleGachaEnabled"`
	Selling                         bool     `json:"selling"`
	Display                         bool     `json:"display"`
	Soldout                         bool     `json:"soldout"`
	Discount                        bool     `json:"discount"`
	New                             bool     `json:"new"`
	Hidden                          bool     `json:"hidden"`
	NoDuplYn                        bool     `json:"noDuplYn"`
	GachaKindFlagNewTypes           []string `json:"gachaKindFlagNewTypes"`
	GachaKeywords                   []string `json:"gachaKeywords"`
}

type gachaListReply struct {
	NextCursor           string     `json:"nextCursor"`
	PreviousCursor       string     `json:"previousCursor"`
	TotalCount           string     `json:"totalCount"`
	VipGrade             string     `json:"vipGrade"`
	KeywordNm            string     `json:"keywordNm"`
	CategroyNm           string     `json:"categroyNm"`
	VipGachaDiscountRate int        `json:"vipGachaDiscountRate"`
	Items                []gachaRow `json:"items"`
	BannerList           []any      `json:"bannerList"`
}

// gachaCollection is GachaCollectionInfo; collectionItems entries are GachaItemInfo rows, of
// which only these keys are sent (missing keys take the parser's defaults).
type gachaCollection struct {
	GatheringCount  int                   `json:"gatheringCount"`
	CollectionNo    int                   `json:"collectionNo"`
	CollectionName  string                `json:"collectionName"`
	BannerImgPath   string                `json:"bannerImgPath"`
	Bg              string                `json:"bg"`
	BgColor         string                `json:"bgColor"`
	FontColor       string                `json:"fontColor"`
	TotalLikesCount string                `json:"totalLikesCount"`
	CollectionItems []gachaCollectionItem `json:"collectionItems"`
}

type gachaCollectionItem struct {
	ItemCode          string `json:"itemCode"`
	RepresentImageURL string `json:"representImageUrl"`
	Grade             string `json:"grade"`
	Gather            bool   `json:"gather"`
	Hidden            bool   `json:"hidden"`
	ArchiveItem       bool   `json:"archiveItem"`
}

// gachaDetailItem is items[0] of the detail reply: the row, its collection and the per-item keys the parser reads
// from the item (sDataGachaShopCollectionList::SetData, spec section 5b). newUpgradeItems stays an array.
type gachaDetailItem struct {
	gachaRow
	PreviewImageURL       string          `json:"previewImageUrl"`
	PreviewGardenImageURL string          `json:"previewGardenImageUrl"`
	NewUpgradeItems       []any           `json:"newUpgradeItems"`
	SimilarGachas         []any           `json:"similarGachas"`
	Collection            gachaCollection `json:"collection"`
}

type gachaDetailReply struct {
	NextCursor           string            `json:"nextCursor"`
	PreviousCursor       string            `json:"previousCursor"`
	TotalCount           string            `json:"totalCount"`
	Items                []gachaDetailItem `json:"items"`
	VipGachaDiscountRate int               `json:"vipGachaDiscountRate"`
}

// gachaCategoryRow is one row of the Category section (sDataGachaShopCategoryList: result is an array of these).
type gachaCategoryRow struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	Image          string          `json:"image"`
	Flag           string          `json:"flag"`
	Link           string          `json:"link"`
	NMarkTimestamp string          `json:"nMarkTimestamp"`
	NMark          bool            `json:"nMark"`
	Delimiter      bool            `json:"delimiter"`
	LinkType       string          `json:"linkType"`
	Desc           string          `json:"desc"`
	NewGachaNames  []string        `json:"newGachaNames"`
	RepGachaList   []gachaRepGacha `json:"repGachaList"`
}

// gachaRepGacha is one tile picture of a category: the gacha's name, its colour and its card picture.
type gachaRepGacha struct {
	GachaName string `json:"gachaName"`
	BgColor   string `json:"bgColor"`
	ImgURL    string `json:"imgUrl"`
}

// gachaKeywordRow is one search keyword (sDataGachaListKeyword: the keyword list is an array of these).
type gachaKeywordRow struct {
	KeywordID  int64  `json:"keywordId"`
	KeywordGrp string `json:"keywordGrp"`
	KeywordSeq int    `json:"keywordSeq"`
	KeywordNm  string `json:"keywordNm"`
	SpecialYn  bool   `json:"specialYn"`
	LikeYn     bool   `json:"likeYn"`
}

// gachaLikeGroup and gachaLikeItem are ResGachaLikeItemList's result: one group per category, its items the gacha's RARE rows.
type gachaLikeGroup struct {
	CategoryName string          `json:"categoryName"`
	Items        []gachaLikeItem `json:"items"`
}

type gachaLikeItem struct {
	GachaID                int64  `json:"gachaId"`
	Grade                  string `json:"grade"`
	ItemID                 int64  `json:"itemId"`
	ItemCode               string `json:"itemCode"`
	BgColor                string `json:"bgColor"`
	ItemSpecialEffectsType string `json:"itemSpecialEffectsType"`
	RepresentImagePath     string `json:"representImagePath"`
}

// gachaRewardLog is sDataGachaRewardLogs: the single-pull keys, and each gachaRewardLogs entry.
type gachaRewardLog struct {
	RewardLogSeq    string `json:"rewardLogSeq"`
	AvatarID        string `json:"avatarId"`
	GachaID         int    `json:"gachaId"`
	ItemCode        string `json:"itemCode"`
	RewardedCoin    string `json:"rewardedCoin"`
	Rewarded        bool   `json:"rewarded"`
	DisplayImageURL string `json:"displayImageUrl"`
	ItemName        string `json:"itemName"`
	SetItem         bool   `json:"setitem"`
	Grade           string `json:"grade"`
	SpecialEffects  string `json:"specialEffects"`
	DyeType         int    `json:"dyeType"`
}

type gachaSingleReply struct {
	Purchasable           bool  `json:"purchasable"`
	GainCirclePoint       int   `json:"gainCirclePoint"`
	Balance               int64 `json:"balance"`
	PurchaseRewardLogList []any `json:"purchaseRewardLogList"` // extra event rewards ("BONUS EVENT!" popup): none
	gachaRewardLog
}

type gachaBundleReply struct {
	Balance               int64            `json:"balance"`
	GainCirclePoint       int              `json:"gainCirclePoint"`
	GachaRewardLogs       []gachaRewardLog `json:"gachaRewardLogs"`
	PurchaseRewardLogList []any            `json:"purchaseRewardLogList"` // extra event rewards ("BONUS EVENT!" popup): none
}

// gachaOutcome is one pull: the item, whether it was a duplicate, and the refund for it.
type gachaOutcome struct {
	entry  gachaEntry
	dup    bool
	refund int64
}

func (o gachaOutcome) grade() string {
	if o.entry.rare {
		return "R"
	}
	return ""
}

func (o gachaOutcome) specialEffects() string {
	if o.entry.rare {
		return "ANIMATION"
	}
	return ""
}

func (o gachaOutcome) rewardLog(aid string, seq, gachaID int64) gachaRewardLog {
	return gachaRewardLog{RewardLogSeq: strconv.FormatInt(seq, 10), AvatarID: aid, GachaID: int(gachaID),
		ItemCode: o.entry.code, RewardedCoin: strconv.FormatInt(o.refund, 10), Rewarded: true,
		ItemName: ItemName(o.entry.code), Grade: o.grade(), SpecialEffects: o.specialEffects()}
}

// grantRoomItemsLocked adds one owned room item per code with the next free seq (the interior
// branch of handleShopBuy uses the same rule).
func grantRoomItemsLocked(acc *store.Account, codes []string) {
	if len(codes) == 0 {
		return
	}
	items := slices.Clone(acc.RoomItems)
	seq := max(acc.NextRoomSeq, store.FirstRoomSeq)
	for _, it := range items {
		seq = max(seq, it.Seq+1)
	}
	for _, code := range codes {
		items = append(items, store.RoomItem{Seq: seq, Cd: code})
		seq++
	}
	acc.RoomItems, acc.NextRoomSeq = items, seq
}

// ---- routes ----

// gachaListEmpty is the list object with no rows.
func gachaListEmpty() gachaListReply {
	return gachaListReply{NextCursor: "0", PreviousCursor: "0", TotalCount: "0", VipGrade: "NONE",
		Items: []gachaRow{}, BannerList: []any{}}
}

// gachaRowsFor are the rows of every gacha with a non-empty pool, in list order.
func gachaRowsFor(r *http.Request) []gachaRow {
	off := gachaOfferFor(r)
	var rows []gachaRow
	for i, d := range gachaDefs() {
		p := d.poolFor(r)
		if i > 0 && len(p.normal)+len(p.rare) == 0 {
			continue // an extra gacha whose items the archive lacks: not listed
		}
		rows = append(rows, gachaRowOf(d, p, off))
	}
	return rows
}

// handleGachaList serves top/all (the gacha rows) and new/all (no rows).
func handleGachaList(top bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpx.ServeNotFound(w)
			return
		}
		rep := gachaListEmpty()
		if top {
			rep.Items = gachaRowsFor(r)
			rep.TotalCount = strconv.Itoa(len(rep.Items))
		}
		httpx.WriteObj(w, gachaResult[gachaListReply]{rep})
	}
}

// handleGachaCategory serves catg/all/<id>: the gacha row when <id> is the Cherry category, the empty list otherwise.
func handleGachaCategory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	g := ActiveGacha()
	rep := gachaListEmpty()
	if strings.TrimPrefix(r.URL.Path, "/v4/shop/gachaList2/catg/all/") == strconv.FormatInt(g.Category.ID, 10) {
		rep.Items, rep.CategroyNm = gachaRowsFor(r), g.Category.Name
		rep.TotalCount = strconv.Itoa(len(rep.Items))
	}
	httpx.WriteObj(w, gachaResult[gachaListReply]{rep})
}

// handleGachaKeywordList serves keyword/<n>: the gacha row when <n> is the Cherry keyword, the empty list otherwise.
func handleGachaKeywordList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	g := ActiveGacha()
	rep := gachaListEmpty()
	if strings.TrimPrefix(r.URL.Path, "/v4/shop/gachaList2/keyword/") == strconv.FormatInt(g.Keyword.ID, 10) {
		rep.Items, rep.KeywordNm = gachaRowsFor(r), g.Keyword.Name
		rep.TotalCount = strconv.Itoa(len(rep.Items))
	}
	httpx.WriteObj(w, gachaResult[gachaListReply]{rep})
}

// handleGachaKeywords serves the keyword list: the one keyword row. Its group is "Etc", the group the client passes
// for keyword 2 itself (specificGachaKeyword("2","Etc"), spec section 6).
func handleGachaKeywords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	g := ActiveGacha()
	row := gachaKeywordRow{KeywordID: g.Keyword.ID, KeywordGrp: "Etc", KeywordSeq: 1, KeywordNm: g.Keyword.Name}
	httpx.WriteObj(w, gachaResult[[]gachaKeywordRow]{[]gachaKeywordRow{row}})
}

// handleGachaCategories serves home/sublist/gacha: the Category section's array with the one category row. Its link and
// linkType name the category page (goSomewhere(gachaCatg), as the home rows do), for a parser that reads them (the More
// Gacha list is not traced; see the report).
func handleGachaCategories(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	g := ActiveGacha()
	reps := []gachaRepGacha{}
	for _, row := range gachaRowsFor(r) {
		reps = append(reps, gachaRepGacha{GachaName: row.GachaName, ImgURL: row.GachaMainBannerImageURL})
	}
	row := gachaCategoryRow{ID: g.Category.ID, Name: g.Category.Name, Link: strconv.FormatInt(g.Category.ID, 10),
		LinkType: "goSomewhere(gachaCatg)", NMarkTimestamp: "0", Desc: g.Category.Desc, NewGachaNames: []string{},
		RepGachaList: reps}
	httpx.WriteObj(w, gachaResult[[]gachaCategoryRow]{[]gachaCategoryRow{row}})
}

// gachaLikeMax caps the most-liked list. ponytail: the list is the RARE tier, not real like counts (Cherry keeps none);
// add ranking by counted likes when they exist.
const gachaLikeMax = 10

// gachaLikesFor is the most-liked group: the first gachaLikeMax RARE items of the pool the request sees, named for the
// category. A pool with no RARE item gives an empty result.
func gachaLikesFor(p gachaPool) []gachaLikeGroup {
	if len(p.rare) == 0 {
		return []gachaLikeGroup{}
	}
	g := ActiveGacha()
	items := []gachaLikeItem{}
	for _, e := range p.rare[:min(len(p.rare), gachaLikeMax)] {
		items = append(items, gachaLikeItem{GachaID: g.ID, Grade: "R", ItemID: g.ID, ItemCode: e.code})
	}
	return []gachaLikeGroup{{CategoryName: g.Category.Name, Items: items}}
}

// handleGachaLikes serves likes/popular/item.
func handleGachaLikes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	httpx.WriteObj(w, gachaResult[[]gachaLikeGroup]{gachaLikesFor(gachaPoolFor(r))})
}

func handleGachaDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	rep := gachaDetailReply{NextCursor: "0", PreviousCursor: "0", TotalCount: "0", Items: []gachaDetailItem{}}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/v4/shop/gacha/detail/target/"), 10, 64)
	if d, ok := gachaDefByID(id); err == nil && ok {
		p := d.poolFor(r)
		rep.TotalCount = "1"
		rep.Items = []gachaDetailItem{{gachaRow: gachaRowOf(d, p, gachaOfferFor(r)), Collection: gachaCollectionOf(d, p),
			NewUpgradeItems: []any{}, SimilarGachas: []any{}}}
	}
	httpx.WriteObj(w, gachaResult[gachaDetailReply]{rep})
}

// gachaOddsHTML is the odds page the thumbnail button opens in a webview.
func gachaOddsHTML(p gachaPool) string { return gachaOddsHTMLOf(gachaDefs()[0], p) }

// gachaOddsHTMLOf is gachaOddsHTML for the gacha g.
func gachaOddsHTMLOf(g gachaDef, p gachaPool) string {
	share := func(n, pct int) string {
		if n == 0 {
			return "no items"
		}
		return fmt.Sprintf("%d items, each about %.2f%%", n, float64(pct)/float64(n))
	}
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Cherry Gacha odds</title></head>
<body>
<h1>%s</h1>
<p>Price: %d Gems per pull, or %d Gems for %d pulls. The %d-pull always includes at least one RARE item.</p>
<h2>Odds</h2>
<ul>
<li>Normal: %d%% in total, %s</li>
<li>RARE (animated): %d%% in total, %s</li>
</ul>
<h2>Duplicates</h2>
<p>An item you already own, or one that repeats within the same %d-pull, is not given again. You get %d%% of its price back in Gems (rounded up).</p>
</body>
</html>
`, g.Name, g.CoinPrice, g.BundlePrice, g.BundleSize, g.BundleSize,
		100-g.RarePercent, share(len(p.normal), 100-g.RarePercent),
		g.RarePercent, share(len(p.rare), g.RarePercent), g.BundleSize, g.RefundPercent)
}

func handleGachaOdds(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/web/probability/item/gacha/"), 10, 64)
	d, ok := gachaDefByID(id)
	if r.Method != http.MethodGet || err != nil || !ok {
		httpx.ServeNotFound(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(gachaOddsHTMLOf(d, d.poolFor(r))))
}

type gachaPurchaseReq struct {
	GachaID json.RawMessage `json:"gachaId"`
	Price   json.RawMessage `json:"price"`
}

// handleGachaPurchase serves purchase/gacha/coin (one pull) and purchase/gacha/multi (ten pulls).
// The gachaId and price are checked against this gacha's table (or its birthday-discounted price, birthday.go); the Gem
// balance is the server's.
// timeMagicYn and adFreeYn are not offered and are ignored (the price stays the table price).
func handleGachaPurchase(bundle bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.ServeNotFound(w)
			return
		}
		raw, err := httpx.ReadNativeBody(r)
		var req gachaPurchaseReq
		if err == nil {
			_, err = httpx.UnmarshalNativeJSON(raw, &req)
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		id, idOK := lenientInt(req.GachaID)
		g, known := gachaDefByID(id)
		if !idOK || !known {
			shopError(w, r, raw, errUpdated, "unknown gacha")
			return
		}
		table, draws := g.CoinPrice, 1
		if bundle {
			table, draws = g.BundlePrice, g.BundleSize
		}
		// While the requester's birthday discount lasts (birthday.go), the discounted price is charged and the table price
		// is accepted as well; outside it only the table price is accepted and charged.
		// A duplicate's refund is cut by the same percent, so a discounted pull refunds in the same ratio as a full one (a refund is
		// 50 % of the item's shop price, near the pull price already; uncut, a big collection would earn Gems on discounted pulls).
		cost, off := table, gachaOfferFor(r)
		if off.active() {
			cost = birthdayPriceOff(table, off.Percent)
		}
		if price, ok := lenientInt(req.Price); !ok || (price != table && price != cost) {
			shopError(w, r, raw, errUpdated, "shop updated")
			return
		}
		pool := g.poolNow()
		if len(pool.normal)+len(pool.rare) == 0 {
			shopError(w, r, raw, errUpdated, "shop updated")
			return
		}

		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
		if acc == nil {
			httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
			return
		}
		if acc.Gender == "ANIMAL" { // an animal never draws hair or a human face; refused before any charge if none is left
			pool = pool.animalPool()
			if len(pool.normal)+len(pool.rare) == 0 {
				shopError(w, r, raw, errUpdated, "shop updated")
				return
			}
		}
		if acc.Gems < cost {
			shopError(w, r, raw, errNoMoney, "insufficient balance")
			return
		}
		if err := room.EnsureRoomLocked(acc); err != nil { // furniture duplicates need the starter room
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		previous := *acc

		// Ownership: clothing from AccountOwnedCodes, furniture from any RoomItem with the code.
		// A code rolled earlier in this pull counts as owned too.
		owned := map[string]bool{}
		for _, c := range store.AccountOwnedCodes(acc) {
			owned[c] = true
		}
		for _, it := range acc.RoomItems {
			owned[it.Cd] = true
		}
		picks := rollGachaAt(pool, draws, bundle, g.RarePercent)
		outcomes := make([]gachaOutcome, len(picks))
		var refund int64
		var codes, clothing, furniture []string
		for i, e := range picks {
			o := gachaOutcome{entry: e}
			codes = append(codes, e.code)
			if owned[e.code] {
				o.dup, o.refund = true, birthdayPriceOff(gachaRefundAt(e.price, g.RefundPercent), off.Percent)
				refund += o.refund
			} else {
				owned[e.code] = true
				if e.kind == kindFashion {
					clothing = append(clothing, e.code)
				} else {
					furniture = append(furniture, e.code)
				}
			}
			outcomes[i] = o
		}

		lines, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: refund - cost},
			"gacha:"+strconv.FormatInt(g.ID, 10)+":"+strings.Join(codes, ","))
		if err != nil { // only the balance ceiling can refuse here; nothing changed
			shopError(w, r, raw, errTooMany, "balance limit")
			return
		}
		if len(clothing) > 0 {
			acc.InventoryCodes = store.AppendUniqueItemCodes(store.AccountInventoryCodes(acc), clothing)
		}
		grantRoomItemsLocked(acc, furniture)
		if err := store.SaveLocked(lines, acc); err != nil {
			*acc = previous
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		TreasureGachaPulled(acc.Aid, int64(len(outcomes))) // Treasure World's secret quest counts the pulls (AccountsMu held)

		logs := make([]gachaRewardLog, len(outcomes))
		for i, o := range outcomes {
			logs[i] = o.rewardLog(acc.Aid, gachaRewardSeq.Add(1), g.ID)
		}
		if bundle {
			httpx.WriteObj(w, gachaResult[gachaBundleReply]{gachaBundleReply{Balance: acc.Gems,
				GainCirclePoint: 0, GachaRewardLogs: logs, PurchaseRewardLogList: []any{}}})
			return
		}
		httpx.WriteObj(w, gachaResult[gachaSingleReply]{gachaSingleReply{Purchasable: true,
			GainCirclePoint: 0, Balance: acc.Gems, PurchaseRewardLogList: []any{}, gachaRewardLog: logs[0]}})
	}
}

// handleGachaRetired answers the pull variants this gacha does not sell with "shop updated".
func handleGachaRetired(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, _ := httpx.ReadNativeBody(r)
	shopError(w, r, raw, errUpdated, "shop updated")
}

func registerGachaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v4/shop/gachaList2/top/all", handleGachaList(true))
	// ReqGachaCategroy (catg/all/-1) parses result as an array (sDataGachaShopCategoryList::SetData); it stays empty.
	// ReqGachaCategroy_Detail (catg/all/<id>, incl. 0) parses the list object: one row for the Cherry category.
	mux.HandleFunc("/v4/shop/gachaList2/catg/all/-1", httpx.HandleJSONBody(`{"result":[]}`))
	mux.HandleFunc("/v4/shop/gachaList2/catg/all/", handleGachaCategory)
	mux.HandleFunc("/v4/shop/gachaList2/new/all", handleGachaList(false))
	// banner/all, banner/top and banner/promotion all parse as sDataGachaBannerAll (result object).
	mux.HandleFunc("/v4/shop/gachaList2/banner/", httpx.HandleJSONBody(`{"result":{"mainTopBannerList":[],"mainPromotionBannerList":[],"mainVipLeftList":[],"mainVipRightList":[],"moreVipCategoryId":0}}`))
	// The exact path is the keyword list (ReqGachaKeywords 0x1b999a0 → ResGachaKeywords 0x1b4c43c walks result
	// as an array). keyword/<n> is the search result list (ReqGachaList_By_Keyword 0x1b99224 → sDataGachaShopList
	// ::SetData 0x2608bc0, the object shape of catg/all/<id>). The client's gachaNew link asks keyword/2.
	mux.HandleFunc("/v4/shop/gachaList2/keyword", handleGachaKeywords)
	mux.HandleFunc("/v4/shop/gachaList2/keyword/", handleGachaKeywordList)
	mux.HandleFunc("/v4/shop/gacha/detail/target/", handleGachaDetail)
	// ResGachaLikeItemList: result is an array of {categoryName, items} (walked with size()).
	mux.HandleFunc("/v4/likes/popular/item", handleGachaLikes)
	// Action 3/8 (home sub-list, .nhn URL) feeds the shop's Category section through ResGachaCategroy
	// (sDataGachaShopCategoryList walks result as an array). Runtime 2026-10-11: a list object here
	// crashed the client (SIGSEGV in SetData, Json::Value::operator[](unsigned)); a 404 showed
	// "Unable to load data.".
	mux.HandleFunc("/v4/home/sublist/gacha/", handleGachaCategories)
	// The gacha card picture: a relative path the client prefixes with its static base (like /cherry/fishing/).
	mux.HandleFunc("/cherry/gacha/", HandleGachaCardImage)
	// ResGachaBonusInfo parses (and may pop up) only when result has gachaNo: no bonus = empty result.
	mux.HandleFunc("/v4/gacha/bonus/info", httpx.HandleJSONBody(`{"result":{}}`))
	mux.HandleFunc("/v4/purchase/gacha/coin", handleGachaPurchase(false))
	mux.HandleFunc("/v4/purchase/gacha/multi", handleGachaPurchase(true))
	// The result screen always offers a retry button priced retryPrice (NaGachaBuyPopup::
	// SetResultUIState 0x261e8e4); a retry is an ordinary pull at the same price.
	mux.HandleFunc("/v4/purchase/gacha/coinretry", handleGachaPurchase(false))
	for _, v := range []string{"coinfirst", "coinfree", "ticket", "categoryticket", "clover"} {
		mux.HandleFunc("/v4/purchase/gacha/"+v, handleGachaRetired)
	}
	mux.HandleFunc("/web/probability/item/gacha/", handleGachaOdds)
}
