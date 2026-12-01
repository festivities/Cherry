// Package data embeds Cherry's own committed data files (go:embed cannot reach
// outside the package directory, so the embedding lives next to the data).
package data

import "embed"

// FaceCodes is the Face Shop catalog: whitespace-separated face item codes.
//
//go:embed face_codes.txt
var FaceCodes string

// AnimalFaceCodes is the animal Face Shop catalog of the 10.1 santi backup (generated once with itemcode.Code from
// type A folders that hold a 1409_iteminfo.artsitem): 114 EY/NO/MO faces (custom cat 41/42/43), 24 FA skins
// (custom 39), 19 EA ears and 15 TL tails (dress 57/58).
//
//go:embed animal_face_codes.txt
var AnimalFaceCodes string

// The operator-editable defaults (AGENTS "Operator-editable fabricated content"). Each is read by
// the economy package (or, for profiles, the web package) through internal/opdata. An operator file
// with the same name in %LOCALAPPDATA%\Cherry\config replaces the default entirely.

// RacingJSON is the Square Riding Pet Race: tickets, timings, track, grades and rewards (economy/racing.go).
//
//go:embed racing.json
var RacingJSON []byte

// RacingExchangeJSON is the Square Ride Point exchange shop: rows and the sale period (economy/racing_exchange.go).
//
//go:embed racing_exchange.json
var RacingExchangeJSON []byte

// AtelierJSON is the Garden Atelier recipe file (economy/atelier.go).
//
//go:embed atelier.json
var AtelierJSON []byte

// PricesJSON is the shop price rules, sell-back and deals, Face Shop tickets and item names.
//
//go:embed prices.json
var PricesJSON []byte

// GachaJSON is the gacha: price, odds, pool and duplicate refunds.
//
//go:embed gacha.json
var GachaJSON []byte

// GatheringJSON is the Garden gathering: drops, caps and rewards.
//
//go:embed gathering.json
var GatheringJSON []byte

// FishingJSON is the Square fishing: fish book, daily cap, rare chance and fish shop.
//
//go:embed fishing.json
var FishingJSON []byte

// FishbossJSON is the Square boss fishing: tries, reset cost, chart, boss and rewards (economy/fishboss.go).
//
//go:embed fishboss.json
var FishbossJSON []byte

// CalendarsJSON is the normal 7-day login calendar and the seasonal calendars.
//
//go:embed calendars.json
var CalendarsJSON []byte

// ExchangeJSON is the Square Boss Coin exchange office: standing rows and seasonal event rows (economy/exchange.go).
//
//go:embed exchange.json
var ExchangeJSON []byte

// RewardsJSON is the welcome gift, daily quests, hearts reward and mailbox rules.
//
//go:embed rewards.json
var RewardsJSON []byte

// ProfilesJSON is the synthetic friend and clone-avatar profiles, and the lab grant list (store/profiles.go).
//
//go:embed profiles.json
var ProfilesJSON []byte

// StarterJSON is the new-account room starter codes and the default pet name (room/starter.go).
//
//go:embed starter.json
var StarterJSON []byte

// DressupJSON is the creation dress-up look sets and the item lists each create tab shows (web/dressup.go).
//
//go:embed dressup.json
var DressupJSON []byte

// MenuJSON is the home menu labels (web/http.go).
//
//go:embed menu.json
var MenuJSON []byte

// SquaresJSON is the Square list: each Square's theme, names, map and spawn (lpn/squares.go).
//
//go:embed squares.json
var SquaresJSON []byte

// GardensJSON is the Garden map list: the default map and the maps an owner may choose (economy/gardens.go).
//
//go:embed gardens.json
var GardensJSON []byte

// MenuIcons is the home menu picture set: one PNG per icon, named by the "icons" map of menu.json and
// served at /cherry/menu/ (web/http.go). Rendered by scripts/render-menu-icons.py.
//
//go:embed menuicons/*.png
var MenuIcons embed.FS

// StreamingJSON is the on-demand asset streaming switch (internal/assets). Streaming also needs
// %LOCALAPPDATA%\Cherry\cloudflare.json; both are off by default.
//
//go:embed streaming.json
var StreamingJSON []byte

// ItemconvJSON is the operator switch for the converted iOS-only items (assets/items.go); default on.
//
//go:embed itemconv.json
var ItemconvJSON []byte

// ModelHouseJSON is the Model House set list: Cherry-made furniture sets, their elements and prices (economy/modelhouse.go).
//
//go:embed modelhouse.json
var ModelHouseJSON []byte

// RemodelJSON is the Remodeling Shop rows: the owned floors under Cherry-made names with real room item codes (economy/remodel.go).
//
//go:embed remodel.json
var RemodelJSON []byte

// CherryTipsJSON is the Cherry Tip list: Cherry-made gameplay tips (economy/cherrytip.go).
//
//go:embed cherrytips.json
var CherryTipsJSON []byte

// ButlersJSON is the Garden butler roster: the original butlers (names, abilities, portraits, outfit items, profile
// texts) with Cherry-made ids, skin codes, hire prices and gathering amounts (economy/butler.go).
//
//go:embed butlers.json
var ButlersJSON []byte

// DyesJSON is the Colorant (dye) catalog: the dye shop items, the random and custom colours and the dyeable garments
// (economy/dye.go).
//
//go:embed dyes.json
var DyesJSON []byte

// SpinJSON is the Lucky Spin and Jackpot Spin: ids, prices, the free play, the wheel slots and their odds (economy/spin.go).
//
//go:embed spin.json
var SpinJSON []byte

// LoungeJSON is the Lounge Chat category and its rooms, the history limit and the text limit (economy/lounge.go).
//
//go:embed lounge.json
var LoungeJSON []byte

// CircleJSON is the Circle creation product, its price and member cap, and the logo and background ids with their
// original pictures (economy/circle.go).
//
//go:embed circle.json
var CircleJSON []byte

// TreasureJSON is the Treasure World board: the season, its names, the tickets, the ring and the rewards
// (economy/treasure.go).
//
//go:embed treasure.json
var TreasureJSON []byte

// PetsJSON is the Minipet catalog: display names, shop prices and currencies, cuddles requirements and Riding Pet
// racing stats (economy/pets.go).
//
//go:embed pets.json
var PetsJSON []byte

// StylingJSON is the Closet styling slots: the free slots, the most an account can hold and the price of one extra slot
// (economy/styling.go).
//
//go:embed styling.json
var StylingJSON []byte

// PopupsJSON is the operator login popup list: a banner, two text lines and a button each, shown once per game day in the
// Garden (economy/popups.go). The embedded list is empty.
//
//go:embed popups.json
var PopupsJSON []byte

// NewsJSON is the What's NEW feed configuration and operator banner list (economy/news.go). The embedded banner list is empty.
//
//go:embed news.json
var NewsJSON []byte

// BannedWordsJSON is the operator's banned word list (economy/bannedwords.go). The embedded list is empty.
//
//go:embed bannedwords.json
var BannedWordsJSON []byte

// FriendsJSON is the Suggested tab of Add Friends: its row count, friends-of-friends cap, activity window and rotation
// (economy/friends.go).
//
//go:embed friends.json
var FriendsJSON []byte

// OfficialJSON is the owner's official account list: the Official tab's rows and the GM rule (economy/official.go). The
// embedded list is empty.
//
//go:embed official.json
var OfficialJSON []byte

// ItemNamesJSON is the community-contributed built-in item display name table (internal/store/itemnames.go). Exported
// from the staff panel (/items/export.json) and promoted here so every Cherry server starts with proper item names.
//
//go:embed item_names.json
var ItemNamesJSON []byte

// StringsTWJSON, StringsJAJSON, StringsKOJSON and StringsTHJSON are Cherry's zh-TW, Japanese, Korean and Thai
// translations of the client string table by stridx (internal/web/strings.go): the rows each language's official APK
// bootstrap table does not have.
//
//go:embed strings_tw.json
var StringsTWJSON []byte

//go:embed strings_ja.json
var StringsJAJSON []byte

//go:embed strings_ko.json
var StringsKOJSON []byte

//go:embed strings_th.json
var StringsTHJSON []byte

// ItemLabelsJSON translates the category words of Cherry's placeholder item names (economy/itemlabels.go).
//
//go:embed item_labels.json
var ItemLabelsJSON []byte

// TextI18nJSON translates Cherry's own player-facing English (the operator data files) by exact string (web/texti18n.go).
//
//go:embed text_i18n.json
var TextI18nJSON []byte
