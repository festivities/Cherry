package store

import (
	"strconv"
)

const (
	MailTypeGems    = "gems"
	MailTypeCash    = "cash"
	MailTypeTickets = "faceTickets"
	MailTypeItem    = "item" // Item holds the code; the grant is economy's grantItemLocked
	mailTitle       = "Gift from Cherry"
)

// MailRow is one unclaimed mail; Created/Expires are epoch milliseconds.
type MailRow struct {
	Seq       int64  `json:"postSeq"`
	Type      string `json:"type"` // gems | cash | faceTickets | item
	Amount    int64  `json:"amount"`
	Item      string `json:"item,omitempty"` // item code when Type is item
	Message   string `json:"message"`
	Sender    string `json:"sender"`
	SenderAid string `json:"senderAid,omitempty"`
	Created   int64  `json:"created"`
	Expires   int64  `json:"expires"`
	Gift      bool   `json:"gift,omitempty"` // a player's Gift Shop item (economy HandleGiftSend): claiming it pays no sell-back
}

func (m MailRow) Deltas() LedgerDeltas {
	switch m.Type {
	case MailTypeCash:
		return LedgerDeltas{Cash: m.Amount}
	case MailTypeTickets:
		return LedgerDeltas{FaceTickets: m.Amount}
	case MailTypeItem:
		return LedgerDeltas{}
	}
	return LedgerDeltas{Gems: m.Amount}
}

// MailSenderAvatar is the live sender profile attached to a Postbox row (nil for system/staff mail with no sender
// avatar). Client [S] (libgame.so arm64): sDataPostList::Post::ParserJSON (0x1c0d378) parses senderAvatar via
// sDataAvatar::SetData (0x1c0a39c); NaPostBoxUpDownCell::InitUI (0x1a21d90) calls SetAvatarImage (0x19d450c) with
// (profile, obsProfileImagePath, bg) and SetUserName (0x19d2e34) with name; CButtonHandler case 25 (0x1a1fd44) calls
// NaShowProfilePopup(0, avatarId). Omitting bg avoids a 404 on /profilebg/N.jpg via DataLoaderNodeManager::AddCImageDataLoader
// (0x1b85d7c), and omitting profile/obsProfileImagePath when Picture is "" returns early in SetPNGImageWithURL (0x1b816a4)
// without touching GetLocalCachePath (leaving the default head texture).
type MailSenderAvatar struct {
	Aid     string
	Name    string
	Picture string // OBS head path "/lineplay/pr/<aid>_<ctime>", or "" when the sender has none
}

// PostRow is the native Post JSON; every string field is asString, ints asInt. fromBlocked: the receiver has blocked the
// sender, so the client shows string 10226 instead of the message (NaPostBoxUpDownCell::SetItemText 0x1a20d74) and the
// message is not sent; the stored row keeps it.
func (m MailRow) PostRow(fromBlocked bool, sender *MailSenderAvatar) map[string]any {
	postType, data, detail := "gem", strconv.FormatInt(m.Amount, 10), ""
	switch m.Type {
	case MailTypeCash:
		postType = "cash"
	case MailTypeTickets:
		postType, data, detail = "voucher", "0", strconv.FormatInt(m.Amount, 10)
	case MailTypeItem:
		postType, data = "item", m.Item // economy fills title, itemType, grade and the picture URL
	}
	content := m.Message
	if fromBlocked {
		content = ""
	}
	senderAvatar := map[string]any{"avatarId": "0", "name": m.Sender, "items": []any{}}
	if sender != nil && sender.Aid != "" && sender.Aid != "0" {
		senderAvatar["avatarId"] = sender.Aid
		if sender.Name != "" {
			senderAvatar["name"] = sender.Name
		}
		if sender.Picture != "" {
			senderAvatar["profile"] = sender.Picture
			senderAvatar["obsProfileImagePath"] = sender.Picture
		}
	}
	return map[string]any{
		"postSeq": strconv.FormatInt(m.Seq, 10), "postType": postType,
		"productData": data, "productDataDetail": detail, "productImageUrl": "",
		"title": mailTitle, "content": content,
		"expireDate": strconv.FormatInt(m.Expires, 10), "fromBlocked": fromBlocked,
		"itemType": "", "itemGradeType": "", "dyeType": 0, "itemSpecialEffects": "",
		"sent": strconv.FormatInt(m.Created, 10), "flagType": "", "recycleReward": 0,
		"canReply":     false,
		"senderAvatar": senderAvatar,
	}
}

type PetItem struct {
	ID     int64  `json:"id"`
	Cd     string `json:"cd"`
	Name   string `json:"name"`
	Memo   string `json:"memo,omitempty"`
	Rep    bool   `json:"rep,omitempty"`    // follows the owner (Garden, My Room)
	Room   string `json:"room,omitempty"`   // "LEVEL_n" when arranged on that My Room floor
	Hearts int64  `json:"hearts,omitempty"` // hearts received, all days (economy.PetHeartSend)
}

// GiftPaid is the paid marker of an item the player did not pay for: a Gift Shop gift, and in identity mode the creation
// and starter kits. Negative, so soldPrice pays nothing for it when it is recycled (economy/deals.go). It sits on
// Account.PaidPrices (clothing) and RoomItem.Paid (furniture).
const GiftPaid int64 = -1

type RoomItem struct {
	Seq  int64  `json:"seq"`
	Cd   string `json:"cd"`
	Paid int64  `json:"paid,omitempty"` // economy/deals.go: >0 the Gems paid at a daily deal, <0 a player's gift (sells for nothing, GiftPaid), 0 no record; sell-back pays it
}

// MiniPetState is the account's state for one Minipet whose room item it has been visited through (economy/minipet.go):
// friendship, the free-call cooldown, the current visit and whether it was petted in that visit. Replaced, never edited
// in place. An adopted pet also sits in Account.Pets (owned); its friendship, adoption present and timestamps stay here.
type MiniPetState struct {
	Cd         string `json:"cd"`                   // the PUPE pet code
	Exp        int64  `json:"exp,omitempty"`        // friendship points (maxExp: the pet's cuddles, data/pets.json)
	NextCall   int64  `json:"nextCall,omitempty"`   // unix seconds the next free call is allowed (0 = at once)
	VisitEnd   int64  `json:"visitEnd,omitempty"`   // unix seconds the current visit ends (0 = no visit)
	Petted     bool   `json:"petted,omitempty"`     // petted during the current visit
	Memo       string `json:"memo,omitempty"`       // owner's Pet Book memo
	Gift       string `json:"gift,omitempty"`       // clothing item code gifted on adoption
	FirstVisit int64  `json:"firstVisit,omitempty"` // unix seconds of the first visit (or adoption)
	AdoptedAt  int64  `json:"adoptedAt,omitempty"`  // unix seconds when the pet was adopted
}

type RoomPlaced struct {
	Seq       int64   `json:"seq"`
	Cd        string  `json:"cd"`
	X         int     `json:"x"`
	Y         int     `json:"y"`
	Z         int     `json:"z"`
	Dir       string  `json:"dir"`
	Superpose []int64 `json:"superpose,omitempty"`
}

type RoomLayout struct {
	Floor  RoomItem     `json:"floor"`
	Wall   RoomItem     `json:"wall"`
	Placed []RoomPlaced `json:"placed"`
}

// roomNextSeq keeps the allocator above every owned seq after a load.
func roomNextSeq(items []RoomItem, next int64) int64 {
	next = max(next, FirstRoomSeq)
	for _, it := range items {
		next = max(next, it.Seq+1)
	}
	return next
}

// RoomPreset is one saved quick-pick slot: a snapshot of a level layout plus the
// uploaded thumbnail URL the client sent as representImagePath.
type RoomPreset struct {
	Layout   RoomLayout `json:"layout"`
	Level    string     `json:"level"`
	Image    string     `json:"image"`
	TileSize int        `json:"tileSize"`
}

const FirstRoomSeq = 100000

// GardenBagStack is one stack of Garden materials in the Bag (economy/gathering.go). Item is the
// material's item id, which is also the stack's InvenItem serial. Updated is epoch milliseconds
// of the last gain.
type GardenBagStack struct {
	Item    int64 `json:"item"`
	Count   int64 `json:"count"`
	Updated int64 `json:"updated,omitempty"`
}

// GatherDay is one game day (06:00 JST boundary) of Garden gathering. Own counts gathers in the
// account's own Garden; Gardens counts gathers per other Garden, keyed by owner aid (its length is
// the friend Gardens used today). Gems is the gathering Gem bonus paid. A record from another day
// counts as empty.
type GatherDay struct {
	Day     int64            `json:"day"`
	Own     int64            `json:"own,omitempty"`
	Gardens map[string]int64 `json:"gardens,omitempty"`
	Gems    int64            `json:"gems,omitempty"`
}

// ButlerBook is one account's Garden butlers (economy/butler.go): the butlers under contract, the chief the
// Garden shows, whether the account's free first hire (once per account) is used, and the butler gathering of one
// game day (Day). Gathering holds the gatherings running or waiting to be collected, one per butler. Replaced, never
// edited in place. Free is the list of the per-butler free hires written before the account-wide flag: a non-empty
// list counts as used, and it is never written again (butlerBookOf drops it).
type ButlerBook struct {
	Hired     []ButlerHire      `json:"hired,omitempty"`
	Leader    int64             `json:"leader,omitempty"`
	FreeUsed  bool              `json:"freeUsed,omitempty"`
	Free      []int64           `json:"free,omitempty"`
	Day       int64             `json:"day,omitempty"`
	Gems      int64             `json:"gems,omitempty"`    // Gems reserved by butler gathering started on Day
	Gathers   int64             `json:"gathers,omitempty"` // butler gathers started on Day
	Gathering []ButlerGather    `json:"gathering,omitempty"`
	Skins     []ButlerSkinOwned `json:"skins,omitempty"`     // bought skins (economy/butler_skin.go); a butler's default skin is always owned
	Orders    []ButlerOrder     `json:"orders,omitempty"`    // open special orders (economy/butler_order.go), at most one per butler
	OrderDay  int64             `json:"orderDay,omitempty"`  // the game day OrderDone counts
	OrderDone int64             `json:"orderDone,omitempty"` // special orders delivered on OrderDay
}

// ButlerOrder is one open butler special order (economy/butler_order.go): the butler, the star grade (1 to 3) and the
// count of materials it asks for, the order id the client echoes back, the game day it was given on and its end (epoch
// milliseconds, the day's 06:00 JST boundary). A delivered order leaves the book.
type ButlerOrder struct {
	ID     int64 `json:"id"`
	Butler int64 `json:"butler"`
	Grade  int64 `json:"grade"`
	Count  int64 `json:"count"`
	Day    int64 `json:"day"`
	End    int64 `json:"end"`
}

// ButlerHire is one butler's contract: Begin and End are epoch milliseconds, and the butler leaves the
// book at End.
type ButlerHire struct {
	ID    int64 `json:"id"`
	Begin int64 `json:"begin"`
	End   int64 `json:"end"`
}

// ButlerSkinOwned is one skin an account bought: the butler, the skin id and whether the butler wears it now. At most
// one skin per butler is Equipped; none means the butler wears its default skin.
type ButlerSkinOwned struct {
	Butler   int64 `json:"butler"`
	Skin     int64 `json:"skin"`
	Equipped bool  `json:"equipped,omitempty"`
}

// ButlerGather is one butler's gathering (economy/butler.go). Begin is when it started and End when it is ready to
// collect, both epoch milliseconds. Items and Gems are the reward, rolled at the start and paid once, at the claim.
// A butler with no record is idle; the record goes when the reward is paid or the gathering is stopped.
type ButlerGather struct {
	ID    int64              `json:"id"`
	Begin int64              `json:"begin"`
	End   int64              `json:"end"`
	Items []ButlerGatherItem `json:"items"`
	Gems  int64              `json:"gems,omitempty"`
}

// ButlerGatherItem is one material of a butler gathering's reward: the item id and its name.
type ButlerGatherItem struct {
	Item int64  `json:"item"`
	Name string `json:"name"`
}

// AtelierState is one account's Garden Atelier state (economy/atelier.go): Stamina points as of
// StaminaAt (epoch milliseconds, the regen timer base; only set while stamina is below full), and the
// design ids of the blueprints bought with Smiles. A missing record means full stamina and none bought.
type AtelierState struct {
	Stamina    int64   `json:"stamina,omitempty"`
	StaminaAt  int64   `json:"staminaAt,omitempty"`
	Blueprints []int64 `json:"blueprints,omitempty"`
}

// RacingRecord is one account's Riding Pet Race state (economy/racing.go). Day, Used (tickets spent)
// and GemsDay (Gems paid) belong to one game day; Exp, Mmr and Points are career totals that a new day
// keeps. Replaced, never edited in place.
type RacingRecord struct {
	Day     int64 `json:"day"`
	Used    int64 `json:"used,omitempty"`
	GemsDay int64 `json:"gemsDay,omitempty"`
	Exp     int64 `json:"exp,omitempty"`
	Mmr     int64 `json:"mmr,omitempty"`
	Points  int64 `json:"points,omitempty"` // racing store points (for a later exchange)
}
