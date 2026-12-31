package economy

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/opdata"
	"cherry/internal/room"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

// Economy Phase C (first pass): Fashion / Interior / Pet shops and sell-back, priced from
// Cherry's own table. Protocol notes: .agents/PLAN.md "Economy", static research
// shops-phaseC.md (NaFashionShopLayer, ResShopItemWithShopType @0x1a87c30, buy replies
// @0x1b36238 / @0x1b2b7d8 / @0x1b2bba0, ResRecycleCloset @0x1c1f1e4).

// ---- price table ----

// Prices is data/prices.json: the shops' price rules, sell-back and daily deals, the Face Shop ticket
// packs and the item names Cherry shows. Keys are the category letters of an item code (code[2:4])
// or a room category code, as the client sends them.
//
//	clothing_prices    {letters: Gems}: base price of clothing (CU and CA codes)
//	interior_price     Gems for furniture; interior_prices {letters: Gems} overrides it per category
//	pet_price          Gems for a pet; animated_pet_cash is the Cash price of an animated pet
//	landscape_cash     Cash price of every Garden landscape (gardens.json, landscape.go)
//	garden_decor_cash  Cash price of non-starter Garden decor items (gardendecor.go); omitted = landscape_cash
//	animated_percent   animated (RARE) clothing and furniture cost this percent of base, halves up
//	sell_back_percent  an owned item pays back this percent of what it cost (0 to 100); a deal item
//	                   counts what it was bought for
//	face_ticket_cost   Face Shop tickets one face change costs (0 or more)
//	deal_paid_percent  a daily deal charges this percent of the table price (1 to 100; 70 = 30% off)
//	deals_per_kind     daily deals per shop kind (clothing, furniture)
//	gift_shop          {best, premium, daily}: Gift Shop rows per tab (giftshop.go), each 0 to 500: the most-wished
//	                   items (BEST tab), a daily pick of animated items (PREMIUM tab) and a daily pick of the rest,
//	                   after the day's deals; absent = 20/40/120 (an older override file)
//	exclude            optional list of sellable item codes hidden from all shops, daily deals, wishlists and buy
//	                   endpoints (still priceable for recycle/inventory and grantable via staff mail or calendars)
//	clothing_names     {letters: name}, room_names {category code: name}: the names Cherry shows
//	face_tickets[]     {code, tickets, standard, price, name}: Face Shop ticket packs sold for Gems
//	                   (price 0 to standard; standard at least 1)
type Prices struct {
	opdata.Provenance
	Exclude         []string          `json:"exclude,omitempty"`
	ClothingPrices  map[string]int64  `json:"clothing_prices"`
	InteriorPrice   int64             `json:"interior_price"`
	InteriorPrices  map[string]int64  `json:"interior_prices"`
	PetPrice        int64             `json:"pet_price"`
	AnimatedPercent int64             `json:"animated_percent"`
	AnimatedPetCash int64             `json:"animated_pet_cash"`
	LandscapeCash   int64             `json:"landscape_cash"`
	GardenDecorCash *int64            `json:"garden_decor_cash,omitempty"`
	SellBackPercent int64             `json:"sell_back_percent"`
	FaceTicketCost  int64             `json:"face_ticket_cost"`
	DealPaidPercent int64             `json:"deal_paid_percent"`
	DealsPerKind    int               `json:"deals_per_kind"`
	GiftShop        *GiftShopRows     `json:"gift_shop,omitempty"`
	ClothingNames   map[string]string `json:"clothing_names"`
	RoomNames       map[string]string `json:"room_names"`
	FaceTickets     []FaceTicket      `json:"face_tickets"`
	excludeSet      map[string]bool
}

// FaceTicket is one Face Shop ticket pack, bought with Gems (the client never sends a price).
type FaceTicket struct {
	Code     string `json:"code"`
	Tickets  int    `json:"tickets"`
	Standard int64  `json:"standard"` // list price, Gems
	Price    int64  `json:"price"`    // charged, Gems
	Name     string `json:"name"`
}

// pricesFile is hot: what the shops derive from it follows (shopKey, itemCatalogSnapshot).
var pricesFile = opdata.NewHot("prices.json", data.PricesJSON, checkPrices, nil)

// clothingCategories are the clothing category letters of the Fashion Shop tabs (fashionSlots). prices.json must price each:
// without its price a category cannot be sold, and exchange.json, spin.json and others that name such an item are refused at
// the next start.
var clothingCategories = []string{"HA", "ON", "TO", "PA", "SH", "AH", "AE", "FE"}

// ActivePrices is the price file in use.
func ActivePrices() *Prices { return pricesFile.Get() }

func checkPrices(p *Prices) error {
	if err := p.CheckOrigin("mixed"); err != nil {
		return err
	}
	if err := checkCategoryMap("clothing_prices", p.ClothingPrices); err != nil {
		return err
	}
	for _, k := range clothingCategories {
		if _, ok := p.ClothingPrices[k]; !ok {
			return fmt.Errorf("clothing_prices: %s has no price", k)
		}
	}
	if err := checkCategoryMap("interior_prices", p.InteriorPrices); err != nil {
		return err
	}
	for _, v := range []struct {
		key string
		val int64
	}{{"interior_price", p.InteriorPrice}, {"pet_price", p.PetPrice}, {"animated_percent", p.AnimatedPercent}, {"animated_pet_cash", p.AnimatedPetCash}, {"landscape_cash", p.LandscapeCash}} {
		if v.val < 0 {
			return fmt.Errorf("%s must not be negative", v.key)
		}
	}
	if p.GardenDecorCash != nil && *p.GardenDecorCash < 0 {
		return errors.New("garden_decor_cash must not be negative")
	}
	if p.SellBackPercent < 0 || p.SellBackPercent > 100 {
		return errors.New("sell_back_percent must be 0 to 100")
	}
	if p.DealPaidPercent < 1 || p.DealPaidPercent > 100 {
		return errors.New("deal_paid_percent must be 1 to 100")
	}
	if p.FaceTicketCost < 0 {
		return errors.New("face_ticket_cost must not be negative")
	}
	if p.DealsPerKind < 0 {
		return errors.New("deals_per_kind must not be negative")
	}
	if g := p.GiftShop; g != nil && (g.Best < 0 || g.Premium < 0 || g.Daily < 0 || max(g.Best, g.Premium, g.Daily) > giftShopRowsMax) {
		return fmt.Errorf("gift_shop counts must be 0 to %d", giftShopRowsMax)
	}
	for _, names := range []map[string]string{p.ClothingNames, p.RoomNames} {
		for _, code := range slices.Sorted(maps.Keys(names)) {
			if names[code] == "" {
				return fmt.Errorf("name for %s must not be empty", code)
			}
		}
	}
	seen := map[string]bool{}
	for _, t := range p.FaceTickets {
		switch {
		case t.Code == "" || seen[t.Code]:
			return fmt.Errorf("face ticket %q: code must be unique and not empty", t.Code)
		case t.Tickets < 1:
			return fmt.Errorf("face ticket %s: tickets must be at least 1", t.Code)
		case t.Standard < 1 || t.Price < 0 || t.Price > t.Standard:
			return fmt.Errorf("face ticket %s: price must be from 0 to standard, and standard at least 1", t.Code)
		case t.Name == "":
			return fmt.Errorf("face ticket %s: name must not be empty", t.Code)
		}
		seen[t.Code] = true
	}
	p.excludeSet = make(map[string]bool, len(p.Exclude))
	for _, code := range p.Exclude {
		if _, ok := itemcode.ID(code); !ok {
			return fmt.Errorf("exclude: %q is not a sellable item code", code)
		}
		if _, kind := classifyWith(p, code); kind == 0 {
			return fmt.Errorf("exclude: %q is not a sellable item code", code)
		}
		p.excludeSet[code] = true
	}
	return nil
}

// shopExcluded reports whether code is in prices.json's exclude list (hidden from shops and daily deals).
func shopExcluded(code string) bool {
	p := ActivePrices()
	if p.excludeSet != nil {
		return p.excludeSet[code]
	}
	return slices.Contains(p.Exclude, code)
}

// checkCategoryMap checks a {letters: Gems} table: two capital letters per key, no negative price.
func checkCategoryMap(key string, m map[string]int64) error {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if len(k) != 2 || k != strings.ToUpper(k) {
			return fmt.Errorf("%s: key %q must be two capital letters", key, k)
		}
		if m[k] < 0 {
			return fmt.Errorf("%s: %s must not be negative", key, k)
		}
	}
	return nil
}

const (
	kindFashion  = 'F'
	kindInterior = 'I'
	kindPet      = 'P'
	kindGarden   = 'G' // Garden landscapes (landscape.go): Cash, bought through purchase/interior/buy
)

// classify returns the Gem base price and shop kind of a code (kind 0 = not sellable:
// faces, which the Face Shop sells, and anything the server cannot classify).
func classify(code string) (base int64, kind byte) {
	return classifyWith(ActivePrices(), code)
}

func classifyWith(p *Prices, code string) (base int64, kind byte) {
	if len(code) != 9 {
		return 0, 0
	}
	switch code[:2] {
	case "CU", "CA":
		if v, ok := p.ClothingPrices[code[2:4]]; ok {
			return v, kindFashion
		}
	case "RU":
		if v, ok := p.InteriorPrices[code[2:4]]; ok {
			return v, kindInterior
		}
		return p.InteriorPrice, kindInterior
	case "PU":
		if code[2:4] == "PE" {
			return p.PetPrice, kindPet
		}
	case "GU": // landscapes listed in gardens.json and original Garden decor items (gardendecor.go)
		if _, ok := listedLandscape(code); ok {
			return p.LandscapeCash, kindGarden
		}
		if _, _, ok := isGardenDecorCode(code); ok {
			if p.GardenDecorCash != nil {
				return *p.GardenDecorCash, kindGarden
			}
			return p.LandscapeCash, kindGarden
		}
	}
	return 0, 0
}

// ItemPrice is the one server price table (catalog, buy, inventory rows, recycle).
// Animated items (an .aniproj in the item dir) are premium: grade "R", animated_percent of the base
// price for clothing and furniture, animated_pet_cash for pets. Landscapes cost landscape_cash Cash.
// Unsellable codes return ok=false, price 0.
// Items without art keep their price here so that owned ones still sell back; the catalog
// (scanCatalog) is what keeps them out of shops, gacha, mail and season rewards.
func ItemPrice(code string) (price int64, cash bool, grade string, ok bool) {
	return itemPriceWith(ActivePrices(), code)
}

func itemPriceWith(p *Prices, code string) (price int64, cash bool, grade string, ok bool) {
	base, kind := classifyWith(p, code)
	if kind == 0 {
		return 0, false, "N", false
	}
	if kind == kindGarden {
		return base, true, "N", true
	}
	animated := loadCatalog().animated[code]
	if kind == kindPet {
		grade = "N"
		if animated {
			grade = "R"
		}
		if spec, ok := PetSpecOf(code); ok && spec.Price > 0 {
			return spec.Price, spec.Currency == "CASH", grade, true
		}
		if animated {
			return p.AnimatedPetCash, true, "R", true
		}
		return base, false, "N", true
	}
	if animated {
		return (base*p.AnimatedPercent + 50) / 100, false, "R", true
	}
	return base, false, "N", true
}

// ---- catalog (item dirs the client has) ----

type shopItem struct {
	Code     string
	ID       int64
	Animated bool
	Catg     string // pets only: the client's pet categories UDOG, UCAT, UTOY, URIDE
}

type shopCatalog struct {
	archive                *assets.Store        // the store the catalog was scanned with (a test swaps it)
	originals              *assets.ItemIndex    // the original item folders of that store (nil: none)
	generated              *assets.ItemIndex    // the converted items the catalog was scanned with (nil: switched off)
	gardens                *Gardens             // the gardens.json the landscape rows came from
	fashion, interior, pet []shopItem           // sellable: art, so listed, pooled and granted
	landscape              []shopItem           // Garden landscapes gardens.json lists (no archive folder; landscape.go)
	gardenDecor            []shopItem           // original complete Garden decor items (gardendecor.go)
	gardenDecorSet         map[string]bool      // membership for complete original Garden decor items
	gardenArchiveLoaded    bool                 // true when originals holds any static/item/garden/ folders
	petItems               map[string]*shopItem // Minipet room items (RUPI, catIdx 29) with art, paired or not: sold only in the Minipet Shop (miniPetPairs)
	byCode                 map[string]*shopItem // the same items by code
	animated               map[string]bool      // every priced code, art or not (ItemPrice; sell-back needs it)
	origHumanFaces         []string             // renderable original human face codes discovered from originals (sorted)
	origAnimalFaces        []string             // renderable original animal face/skin/ear/tail codes discovered from originals (sorted)
	origFaceSet            map[string]bool      // membership for origHumanFaces ∪ origAnimalFaces
}

// miniPetPair is one Minipet for sale: a pet with art and its room item with art.
type miniPetPair struct{ pet, item shopItem }

// minipetItem is the listed Minipet room item with that code, or nil.
func (c *shopCatalog) minipetItem(code string) *shopItem { return c.petItems[code] }

// miniPetPairs is the Minipet Shop: each pet with art whose pets.json item is listed, in pet code order. It is derived on
// every call, not cached: pets.json is hot, so a publish changes the pairs at once.
func (c *shopCatalog) miniPetPairs() []miniPetPair {
	var out []miniPetPair
	for _, pet := range c.pet {
		if item, ok := MiniPetItem(pet.Code); ok {
			if it := c.petItems[item]; it != nil {
				out = append(out, miniPetPair{pet: pet, item: *it})
			}
		}
	}
	return out
}

var (
	catalogMu sync.Mutex
	catalog   *shopCatalog
)

// loadCatalog returns the catalog, scanning the store once. A scan happens again only when one of its inputs changed
// (a test swaps the store; startup loads an operator file after a check built the catalog). Requests only read it:
// WarmArchive builds it at startup, so no request waits for a scan or reads the store to build it.
func loadCatalog() *shopCatalog {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	if archive := assets.Archive; catalog == nil || catalog.archive != archive || catalog.generated != assets.GeneratedItems() || catalog.gardens != gardensFile.Get() {
		catalog = scanCatalog(archive)
	}
	return catalog
}

// WarmArchive builds the shop catalog and reads what the first shop, gacha, Pet Book or fish-picture request would
// otherwise fetch from the store. cmd/cherry calls it after every operator file is loaded and before the listeners open,
// so the catalog requests use is the one built then. A store whose original index cannot be read is an error: the
// catalog would stay empty until a restart.
func WarmArchive() error {
	if assets.Archive != nil && assets.Archive.Items() == nil {
		return errors.New("the original item index cannot be read")
	}
	loadCatalog()
	if assets.Archive != nil {
		if _, err := assets.Archive.ReadFile(fishSilhouette); err != nil {
			log.Printf("cherry: fish silhouette: %v", err)
		}
	}
	return nil
}

// PetSpecies is the Minipet Shop catalog (the paired pets with art and item art) for the Pet Book.
func PetSpecies() []room.PetSpecies {
	c := loadCatalog()
	pairs := c.miniPetPairs()
	out := make([]room.PetSpecies, 0, len(pairs))
	for _, mp := range pairs {
		out = append(out, room.PetSpecies{
			Code: mp.pet.Code, ID: mp.pet.ID, Catg: mp.pet.Catg, Item: mp.item.Code,
			Name: PetDisplayName(mp.pet.Code), MaxExp: miniPetMaxExp(mp.pet.Code),
		})
	}
	return out
}

// itemCodeFromID is the item code of numeric id n (itemcode.Code: SbItemTable::GetIntIdx inverted).
func itemCodeFromID(n int64) (string, bool) { return itemcode.Code(n) }

var sndIndexRE = regexp.MustCompile(`"sndindex":\s*(\d+)`)

// petCategory classifies a pet folder. The item data has no category field, but the pet's
// behavior.xml plays its species sound: sndindex 214 = fx_pet_cat, 215 = fx_pet_dog (adjacent
// entries of the sound table, cat first; 36 cats and 20 dogs in the santi dump, e.g. 326400031
// is a cat, 326400016 a dog). Rides carry .aniproj animations; the 41 pets left over with no
// sound are toys (teddy bears and the like). The category codes are the pet book's table at
// 0x3bed130: MYPET, UDOG, UCAT, UTOY, URIDE.
func petCategory(kind string, n int64, ride bool) string {
	if ride {
		return "URIDE"
	}
	if b, err := assets.Archive.ReadItem(kind, n, "behavior.xml"); err == nil {
		for _, m := range sndIndexRE.FindAllSubmatch(b, -1) {
			switch string(m[1]) {
			case "214":
				return "UCAT"
			case "215":
				return "UDOG"
			}
		}
	}
	return "UTOY"
}

// PetCategoryCode returns the client pet category code ("UDOG", "UCAT", "UTOY", "URIDE") for a pet skin code,
// defaulting to "UTOY" when the catalog does not list it.
func PetCategoryCode(code string) string {
	if it := loadCatalog().byCode[code]; it != nil && it.Catg != "" {
		return it.Catg
	}
	return "UTOY"
}

func scanCatalog(archive *assets.Store) *shopCatalog {
	c := &shopCatalog{archive: archive, originals: archive.Items(), generated: assets.GeneratedItems(), gardens: gardensFile.Get(), byCode: map[string]*shopItem{}, animated: map[string]bool{}, petItems: map[string]*shopItem{}, origFaceSet: map[string]bool{}}
	for _, sub := range []string{"custom", "dress", "interior", "tile", "pet"} {
		for _, n := range c.originals.IDs(sub) {
			c.add(sub, n, true)
		}
		// Converted iOS-only items (assets.GeneratedItems): Cherry-made, with art by construction, and no original folder.
		for _, n := range c.generated.IDs(sub) {
			c.add(sub, n, false)
		}
	}
	c.landscape = landscapeCatalog()
	c.gardenDecor, c.gardenDecorSet, c.gardenArchiveLoaded = gardenDecorCatalog(archive, c.originals)
	for _, list := range []*[]shopItem{&c.fashion, &c.interior, &c.pet, &c.landscape, &c.gardenDecor} {
		sort.Slice(*list, func(i, j int) bool { return (*list)[i].Code < (*list)[j].Code })
		for i := range *list {
			c.byCode[(*list)[i].Code] = &(*list)[i]
		}
	}
	slices.Sort(c.origHumanFaces)
	slices.Sort(c.origAnimalFaces)
	c.classifyPets()
	return c
}

// classifyPets sets each pet's category. It reads every pet's behavior.xml from the store: a network read per pet on a
// cold cache (2026-11-02: 97 reads, about 0.38 s each, took the first Fashion Shop request 37 s). It runs inside the scan,
// eight reads at a time, so it costs the startup a few seconds on a cold cache and nothing once the cache has the files.
func (c *shopCatalog) classifyPets() {
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range c.pet {
		wg.Add(1)
		sem <- struct{}{}
		go func(it *shopItem) {
			defer wg.Done()
			defer func() { <-sem }()
			it.Catg = petCategory("pet", it.ID, it.Animated)
		}(&c.pet[i])
	}
	wg.Wait()
}

// add lists one item: an original folder (original true) or a converted item. Faces, unclassifiable ids, duplicates
// and pets without render assets are not listed; a folder without art is priced but not listed.
func (c *shopCatalog) add(sub string, n int64, original bool) {
	code, ok := itemCodeFromID(n)
	if !ok {
		return
	}
	// Discover renderable original faces and animal parts from the asset index so future donated backups
	// automatically appear in the Face Shop and the staff Item names catalog without editing face_codes.txt.
	if original && (sub == "custom" || sub == "dress") && !c.origFaceSet[code] {
		switch {
		case sub == "custom" && isHumanFace(code) && thumbs.HasArt(sub, n):
			c.origFaceSet[code] = true
			c.origHumanFaces = append(c.origHumanFaces, code)
		case isAnimalPart(code) && thumbs.HasArt(sub, n):
			c.origFaceSet[code] = true
			c.origAnimalFaces = append(c.origAnimalFaces, code)
		}
	}
	_, kind := classify(code)
	if kind == 0 || c.byCode[code] != nil || kind == kindPet && !(original && c.originals.HasFile(sub, n, "skeleton.xml")) {
		return // faces, unclassifiable, duplicate, or a pet with no render assets
	}
	it := shopItem{Code: code, ID: n}
	if original {
		it.Animated = slices.ContainsFunc(c.originals.Names(sub, n), func(name string) bool {
			return strings.HasSuffix(strings.ToLower(name), ".aniproj")
		})
	}
	// Priced whether or not it has art, so an owned copy sells back at its real price.
	c.animated[code] = it.Animated
	if kind == kindInterior && code[2:4] == "PI" {
		// A Minipet room item is sold only in the Minipet Shop, with its pet (miniPetPairs, minipet.go); no other shop
		// lists it. Paired or not: the Item names picker assigns unpaired items too.
		if !original || thumbs.HasArt(sub, n) {
			c.petItems[code] = &it
		}
		return
	}
	if kind == kindInterior && code[2:4] == "LA" {
		// Room remodeling layout items (RULA..., catIdx 23) are sold only in the Remodeling Shop (remodel.go).
		return
	}
	if original && !thumbs.HasArt(sub, n) {
		// No art: the client would show the grey placeholder, so it is not listed, pooled or granted.
		return
	}
	switch kind {
	case kindFashion:
		c.fashion = append(c.fashion, it)
	case kindInterior:
		c.interior = append(c.interior, it)
	default:
		c.pet = append(c.pet, it)
	}
}

// ---- catalog routes ----

const emptyItems = `{"result":{"items":[]}}`

func itemsBody(rows []map[string]any) string {
	if rows == nil {
		rows = []map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"result": map[string]any{"items": rows}})
	return string(b)
}

// priceKeys are the keys every row kind shares; deals and limited items add their sale keys (deals.go).
func priceKeys(it shopItem, deals dealSet, now time.Time) map[string]any {
	price, cash, _, _ := ItemPrice(it.Code)
	row := map[string]any{
		"itemCode": it.Code, "name": "", "price": price, "discount": false, "discountedPrice": price,
		"paymentType": "GEM", "sellingIconType": "", "specialEffects": "",
		"soldout": false, "selling": true, "display": true, "sellingEnd": "", "discountEnd": "",
	}
	if cash {
		row["paymentType"] = "CASH"
	}
	if it.Animated {
		row["sellingIconType"], row["specialEffects"] = "RARE", "ANIMATION"
	}
	saleKeys(row, it.Code, deals, now)
	return row
}

// fashionSlots maps a fashion tab (M|F|A + DHAIR/HAIR, DRESS, TOPS, BTTM, SHOE, ACC, PTRN)
// to the code prefix and category letters. Anything else, including SET and all, is empty.
func fashionSlots(cat string) (prefix string, slots []string) {
	if len(cat) < 2 || !strings.Contains("MFA", cat[:1]) {
		return "", nil
	}
	prefix = "CU"
	if cat[0] == 'A' {
		prefix = "CA"
	}
	switch cat[1:] {
	case "DHAIR", "HAIR":
		return prefix, []string{"HA"}
	case "DRESS":
		return prefix, []string{"ON"}
	case "TOPS":
		return prefix, []string{"TO"}
	case "BTTM":
		return prefix, []string{"PA"}
	case "SHOE":
		return prefix, []string{"SH"}
	case "ACC":
		return prefix, []string{"AH", "AE", "FE"}
	}
	return "", nil // PTRN: animal category 57/58 letters are unverified
}

// requesterOwned returns the requester's room item codes, pet codes and landscape codes (empty if unknown).
func requesterOwned(r *http.Request) (rooms, pets, landscapes map[string]bool) {
	rooms, pets, landscapes = map[string]bool{}, map[string]bool{}, map[string]bool{}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc != nil {
		for _, it := range acc.RoomItems {
			rooms[it.Cd] = true
		}
		for _, p := range acc.Pets {
			pets[p.Cd] = true
		}
		for _, l := range ownedLandscapesLocked(acc) {
			landscapes[l.Code] = true
		}
	}
	for code := range ownedGardenDecorLocked(acc) {
		landscapes[code] = true
	}
	return
}

// requesterAnimal reports whether the request's account is an ANIMAL avatar (false without an account).
func requesterAnimal(r *http.Request) bool {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	return acc != nil && acc.Gender == "ANIMAL"
}

func handleShopList(kind byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpx.ServeNotFound(w)
			return
		}
		cat := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if kind == kindFashion {
			animal := requesterAnimal(r) // it can wait for the accounts lock, so the time is read after it
			httpx.WriteJSON(w, http.StatusOK, fashionTab(cat, animal, NowFunc()))
			return
		}
		now := NowFunc()
		c := loadCatalog()
		deals := dealsOn(now)
		var rows []map[string]any
		switch kind {
		case kindInterior:
			owned, _, landscapes := requesterOwned(r)
			if cat == "URCMD" { // the stock client has no Garden tab: landscapes and Garden decor lead the default tab
				for _, it := range c.landscape {
					// The Interior Shop ignores soldout/purchased (furniture can be bought twice), so an owned
					// landscape is left out; the editor lists it, and a stale buy is refused with 61009.
					if landscapes[it.Code] || !onSale(it.Code, now) {
						continue
					}
					rows = append(rows, interiorRow(it, false, deals, now))
				}
				for _, it := range c.gardenDecor {
					if landscapes[it.Code] || !onSale(it.Code, now) {
						continue
					}
					rows = append(rows, interiorRow(it, false, deals, now))
				}
			}
			for _, it := range c.interior {
				if cat == "URCMD" && !slices.Contains(room.RoomShowcaseCodes, it.Code) || cat != "URCMD" && room.RoomCategoryCode(it.Code) != cat || !onSale(it.Code, now) {
					continue
				}
				rows = append(rows, interiorRow(it, owned[it.Code], deals, now))
			}
		default:
			// A Minipet row is the room item (RUPI itemCode) at its pet's price; the client's three tabs (button ids
			// 101/1/46 select UDOGINT/UCATINT/URIDEINT, @0x1cf5690) list the pets of their category. UPETINT is only
			// reachable by a link argument and lists everything. ponytail: the toys (UTOY) ride in the Dog tab.
			owned, _, _ := requesterOwned(r)
			for _, mp := range c.miniPetPairs() {
				if shopExcluded(mp.pet.Code) || shopExcluded(mp.item.Code) {
					continue
				}
				if cat == "UPETINT" || cat == "UDOGINT" && (mp.pet.Catg == "UDOG" || mp.pet.Catg == "UTOY") ||
					cat == "UCATINT" && mp.pet.Catg == "UCAT" || cat == "URIDEINT" && mp.pet.Catg == "URIDE" {
					rows = append(rows, miniPetRow(mp, owned[mp.item.Code], deals, now))
				}
			}
		}
		featuredFirst(rows)
		httpx.WriteJSON(w, http.StatusOK, itemsBody(rows))
	}
}

// featuredFirst moves deals and limited items to the top of their tab: a tab can hold over 20,000 rows.
func featuredFirst(rows []map[string]any) {
	featured := func(row map[string]any) bool {
		return row["sellingIconType"] == "SALE" || row["sellingIconType"] == "LIMIT"
	}
	slices.SortStableFunc(rows, func(a, b map[string]any) int {
		switch fa, fb := featured(a), featured(b); {
		case fa && !fb:
			return -1
		case fb && !fa:
			return 1
		}
		return 0
	})
}

// fashionTab is the reply of one clothing tab for a viewer's species. Its rows carry nothing of the player's own, so
// it is built once per game day (shopmemo.go) and sent to everyone. The other species' tabs are empty.
func fashionTab(cat string, animal bool, now time.Time) string {
	prefix, slots := fashionSlots(cat)
	if len(slots) == 0 {
		return emptyItems
	}
	memo := memoAt(now)
	return memo.tab(fmt.Sprint(prefix, slots, animal), func() string {
		deals := memo.deals()
		var rows []map[string]any
		for _, it := range loadCatalog().fashion {
			if it.Code[:2] == prefix && slices.Contains(slots, it.Code[2:4]) && onSale(it.Code, now) && itemcode.Fits(animal, it.Code) {
				row := priceKeys(it, deals, now)
				row["itemID"], row["representImageURL"], row["bigRepresentImageURL"] = it.ID, "", ""
				rows = append(rows, row)
			}
		}
		featuredFirst(rows)
		return itemsBody(rows)
	})
}

// miniPetRow is one Minipet Shop row (sShopInteriorItem + sShopPetItem, spec 3 section 4): the room item's code and
// itemType ROOM, at the pet's price and currency, with the pet's skin code and ride stats.
func miniPetRow(mp miniPetPair, owned bool, deals dealSet, now time.Time) map[string]any {
	pet := mp.pet.Code
	item := mp.item
	item.Animated = mp.pet.Animated
	row := priceKeys(item, deals, now)
	price, cash := miniPetPrice(pet)
	payment := "GEM"
	if cash {
		payment = "CASH"
	}
	for k, v := range map[string]any{
		"name": PetDisplayName(pet), "price": price, "discountedPrice": price, "paymentType": payment,
		"itemId": item.ID, "description": "", "itemType": "ROOM", "existInven": owned, "purchased": owned, "purchasedYn": owned,
		"sellingStart": "", "discountStart": "", "raceId": 1, "catgCd": mp.pet.Catg, "petSkinId": room.PetSkinID(pet),
		"petSkinCode": pet, "linkPosX": 0, "linkPosY": 0, "linkScale": 100, "linkPosScale": 100,
		"speed": 0, "power": 0, "stamina": 0, "itemSlot": 0,
	} {
		row[k] = v
	}
	if mp.pet.Catg == "URIDE" {
		st := PetRaceStat(pet)
		row["speed"], row["power"], row["stamina"], row["itemSlot"] = st.Speed, st.Power, st.Stamina, st.ItemSlot
	}
	return row
}

func interiorRow(it shopItem, owned bool, deals dealSet, now time.Time) map[string]any {
	row := priceKeys(it, deals, now)
	for k, v := range map[string]any{"itemId": it.ID, "description": "", "itemType": "ROOM", "existInven": owned, "purchased": owned,
		"sellingStart": "", "discountStart": ""} {
		row[k] = v
	}
	return row
}

// postJSON answers a POST with a fixed body.
func postJSON(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.ServeNotFound(w)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, body)
	}
}

// ---- buy ----

const (
	errUnknown   = "61001" // "Incorrect purchase information"
	errUpdated   = "61003" // "The shop has been updated"
	errOwned     = "61009" // "Item already purchased"
	errNoGemsFas = "71001" // fashion: "Error with gems" (the client pre-checks, so this is a backstop)
	errNoMoney   = "60001" // interior/pet: native "Not enough gems/Cash"
	errRecycle   = "50001" // "refund price changed"
	errInUse     = "50024" // "in use"
	errTooMany   = "50025"
	maxShopBatch = 100
)

func shopError(w http.ResponseWriter, r *http.Request, raw []byte, code, msg string) {
	log.Printf("cherry: shop reject %s errorCode=%s (%s) body=%q", r.URL.Path, code, msg, raw) // item codes and seqs only
	httpx.WriteJSON(w, http.StatusBadRequest, fmt.Sprintf(`{"errorCode":%q,"errorMessage":"cherry: %s"}`, code, msg))
}

type shopBuyReq struct {
	Items []struct {
		ItemCode string          `json:"itemCode"`
		Price    json.RawMessage `json:"price"`
	} `json:"items"`
	GiveNo json.RawMessage `json:"giveNo"`
}

func firstCode(req shopBuyReq) string {
	if len(req.Items) == 0 {
		return ""
	}
	return req.Items[0].ItemCode
}

// handleShopBuy serves purchase/dress/buy, purchase/interior/buy and purchase/pet/buy. The server
// price is authoritative and the currency comes from the table, never from coinUnit.
func handleShopBuy(kind byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.ServeNotFound(w)
			return
		}
		raw, err := httpx.ReadNativeBody(r)
		var req shopBuyReq
		if err == nil {
			_, err = httpx.UnmarshalNativeJSON(raw, &req)
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		kind := kind
		if _, k := classify(firstCode(req)); kind == kindInterior && k == kindGarden {
			kind = k // the landscapes buy through purchase/interior/buy
		}
		give := strings.Trim(strings.TrimSpace(string(req.GiveNo)), `"`)
		if kind == kindPet { // the Minipet Shop buys its RUPI room items through purchase/interior/buy (minipet.go)
			shopError(w, r, raw, errUnknown, "unknown item")
			return
		}
		if _, paired := MiniPetOfItem(firstCode(req)); paired && kind == kindInterior {
			miniPetBuy(w, r, raw, req, give)
			return
		}
		if _, _, ok := remodelByCode(firstCode(req)); ok && kind == kindInterior {
			remodelBuy(w, r, raw, req)
			return
		}
		if len(req.Items) == 0 || len(req.Items) > maxShopBatch {
			shopError(w, r, raw, errUnknown, "bad product")
			return
		}
		c := loadCatalog()
		now := NowFunc()
		deals := dealsOn(now)
		codes := make([]string, 0, len(req.Items))
		paid := map[string]int64{} // deal items bought below their table price: the Gems paid
		var total int64
		cash := false
		for i, it := range req.Items {
			price, c2, _, ok := ItemPrice(it.ItemCode)
			if _, k := classify(it.ItemCode); !ok || k != kind || c.byCode[it.ItemCode] == nil || !onSale(it.ItemCode, now) || i > 0 && c2 != cash {
				shopError(w, r, raw, errUnknown, "unknown item")
				return
			}
			// A daily deal takes exactly its deal price; any other item exactly the table price (deals.go).
			want := price
			if d, deal := deals[it.ItemCode]; deal {
				want = d
			}
			if cp, ok := lenientInt(it.Price); !ok || cp != want {
				shopError(w, r, raw, errUpdated, "shop updated")
				return
			}
			if want < price {
				paid[it.ItemCode] = want
			}
			cash = c2
			total += want
			codes = append(codes, it.ItemCode)
		}
		noMoney, label := errNoMoney, "interior"
		switch kind {
		case kindFashion:
			noMoney, label = errNoGemsFas, "dress"
		case kindGarden:
			label = "landscape"
			for _, code := range codes {
				if !strings.HasPrefix(code, "GULS") {
					label = "garden"
					break
				}
			}
		}

		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
		if acc == nil {
			httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
			return
		}
		if kind == kindInterior { // lab accounts get their showcase seeded first, new accounts their starter room
			err = room.EnsureRoomLocked(acc)
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		previous := *acc
		switch kind {
		case kindFashion:
			owned := store.AccountOwnedCodes(acc)
			for i, code := range codes {
				// An item of the other species is refused as an unknown item, before any spend.
				if !itemcode.Fits(acc.Gender == "ANIMAL", code) {
					shopError(w, r, raw, errUnknown, "unknown item")
					return
				}
				if slices.Contains(owned, code) || slices.Contains(codes[:i], code) {
					shopError(w, r, raw, errOwned, "already owned")
					return
				}
			}
		case kindGarden:
			for i, code := range codes {
				if itemOwnedLocked(acc, code) || slices.Contains(codes[:i], code) {
					shopError(w, r, raw, errOwned, "already owned")
					return
				}
			}
		}
		deltas := store.LedgerDeltas{Gems: -total}
		if cash {
			deltas = store.LedgerDeltas{Cash: -total}
		}
		lines, err := store.SpendLocked(acc, deltas, "shop:"+label+":"+strings.Join(codes, ","))
		if err != nil {
			shopError(w, r, raw, noMoney, "insufficient balance")
			return
		}
		switch kind {
		case kindFashion:
			acc.InventoryCodes = store.AppendUniqueItemCodes(store.AccountInventoryCodes(acc), codes)
			acc.PaidPrices = withPaid(acc.PaidPrices, paid)
		case kindInterior:
			items := slices.Clone(acc.RoomItems)
			seq := max(acc.NextRoomSeq, store.FirstRoomSeq)
			for _, it := range items {
				seq = max(seq, it.Seq+1)
			}
			for _, code := range codes {
				items = append(items, store.RoomItem{Seq: seq, Cd: code, Paid: paid[code]})
				seq++
			}
			acc.RoomItems, acc.NextRoomSeq = items, seq
		case kindGarden:
			var lands, decor []string
			for _, code := range codes {
				if strings.HasPrefix(code, "GULS") {
					lands = append(lands, code)
				} else {
					decor = append(decor, code)
				}
			}
			if len(lands) > 0 {
				acc.Landscapes = append(slices.Clone(acc.Landscapes), lands...)
			}
			if len(decor) > 0 {
				acc.GardenItems = append(slices.Clone(acc.GardenItems), decor...)
			}
		}
		if err := store.SaveLocked(lines, acc); err != nil {
			*acc = previous
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		balance := acc.Gems
		if cash {
			balance = acc.Cash
		}
		result := map[string]any{"balance": balance}
		if kind != kindInterior {
			result["resultCode"], result["buyItems"] = 0, codes
		}
		body, _ := json.Marshal(map[string]any{"result": result})
		httpx.WriteJSON(w, http.StatusOK, string(body))
	}
}

// ---- sell-back ----

// recycleCfgBody is the sell-back table: every grade of every kind at the sell-back rate (prices.json).
func recycleCfgBody() string {
	var rows []map[string]any
	for _, typ := range []string{"DRESS", "ROOM", "GARDEN"} {
		for _, g := range []string{"NORMAL", "RARE", "SUPER_RARE", "ULTRA_RARE", "EPIC", "SUPER_EPIC", "ULTRA_EPIC"} {
			rows = append(rows, map[string]any{"itemType": typ, "grade": g, "rate": ActivePrices().SellBackPercent})
		}
	}
	b, _ := json.Marshal(map[string]any{"result": map[string]any{
		"recycleMultiple": 1.0, "multipledRecycleLimit": 0, "vipGrade": "NONE", "config": rows}})
	return string(b)
}

// handleRecycle serves inven/recycle/closet/v2 and inven/recycle/interior. Payout is 100% of the
// table price per item (the client's exepectedPrice is ignored). The reply must never carry
// config: rates that differ from the cached ones make the client drop the credit (msg 1028).
// Garden recycle is handleGardenRecycle (gardendecor.go).
// ponytail: closet invenSeq is an ordinal that shifts after each sale (the client sends several
// requests with its stale list), so clothing is matched by itemCode only; room items match by seq
// (the interior request carries no itemCode).
func handleRecycle(interior bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.ServeNotFound(w)
			return
		}
		raw, err := httpx.ReadNativeBody(r)
		var req struct {
			RecycleItems []struct {
				InvenSeq json.RawMessage `json:"invenSeq"`
				ItemCode string          `json:"itemCode"`
				Count    json.RawMessage `json:"count"`
			} `json:"recycleItems"`
		}
		if err == nil {
			_, err = httpx.UnmarshalNativeJSON(raw, &req)
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		if len(req.RecycleItems) == 0 || len(req.RecycleItems) > maxShopBatch {
			shopError(w, r, raw, errRecycle, "bad recycle list")
			return
		}
		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
		if acc == nil {
			httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
			return
		}
		if interior {
			if err := room.EnsureRoomLocked(acc); err != nil {
				httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
				return
			}
		}
		previous := *acc
		inUse := map[int64]bool{} // placed room seqs
		for _, lay := range acc.Rooms {
			inUse[lay.Floor.Seq], inUse[lay.Wall.Seq] = true, true
			for _, p := range lay.Placed {
				inUse[p.Seq] = true
				for _, s := range p.Superpose {
					inUse[s] = true
				}
			}
		}
		sellCodes, sellSeqs := map[string]bool{}, map[int64]bool{}
		var total int64
		var names []string
		for _, it := range req.RecycleItems {
			seq, seqOK := lenientInt(it.InvenSeq)
			count := int64(1)
			if len(it.Count) > 0 {
				count, _ = lenientInt(it.Count)
			}
			if !seqOK || count != 1 {
				shopError(w, r, raw, errRecycle, "bad item")
				return
			}
			var paid int64 // the Gems the item was bought for at a deal (0 = none): pays back instead of the table price
			if interior {
				// ReqRecycleInterior @0x1bdeab0 sends only invenSeq, exepectedPrice and price per row
				// (no itemCode, no count): the item is found by seq alone. A code, if present, must match.
				i := slices.IndexFunc(acc.RoomItems, func(ri store.RoomItem) bool { return ri.Seq == seq })
				if sellSeqs[seq] || i < 0 || it.ItemCode != "" && acc.RoomItems[i].Cd != it.ItemCode {
					shopError(w, r, raw, errRecycle, "unknown item")
					return
				}
				it.ItemCode = acc.RoomItems[i].Cd
				paid = acc.RoomItems[i].Paid
				sellSeqs[seq] = true
			} else {
				if sellCodes[it.ItemCode] || !slices.Contains(store.AccountInventoryCodes(acc), it.ItemCode) {
					shopError(w, r, raw, errRecycle, "unknown item")
					return
				}
				sellCodes[it.ItemCode] = true
				paid = acc.PaidPrices[it.ItemCode]
			}
			if interior && inUse[seq] || !interior && slices.Contains(acc.ItemCodes, it.ItemCode) {
				shopError(w, r, raw, errInUse, "item in use")
				return
			}
			price := soldPrice(it.ItemCode, paid)
			// A 0-Gem item (a player's gift, a face part, an unpriced item) is sold for 0 like any sale: the
			// client shows the 0 before it confirms, and reporting the item in invalidItems made it re-send
			// the recycle without end (device 2026-11-11: gift ~14 requests a second, face part ~16).
			total += price
			names = append(names, it.ItemCode)
		}
		label := "dress"
		if interior {
			label = "interior"
		}
		lines, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: total}, "recycle:"+label+":"+strings.Join(names, ","))
		if err != nil {
			shopError(w, r, raw, errTooMany, "balance limit")
			return
		}
		if interior {
			acc.RoomItems = slices.DeleteFunc(slices.Clone(acc.RoomItems), func(it store.RoomItem) bool { return sellSeqs[it.Seq] })
		} else {
			kept := make([]string, 0, len(acc.ItemCodes))
			for _, c := range store.AccountInventoryCodes(acc) {
				if !sellCodes[c] {
					kept = append(kept, c)
				}
			}
			acc.InventoryCodes = kept
			if len(acc.PaidPrices) > 0 { // a sold item's paid price goes with it
				left := make(map[string]int64, len(acc.PaidPrices))
				for code, p := range acc.PaidPrices {
					if !sellCodes[code] {
						left[code] = p
					}
				}
				acc.PaidPrices = left
			}
		}
		if err := store.SaveLocked(lines, acc); err != nil {
			*acc = previous
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		body, _ := json.Marshal(map[string]any{"result": map[string]any{"balance": acc.Gems, "invalidItems": []any{}}})
		httpx.WriteJSON(w, http.StatusOK, string(body))
	}
}

func registerShopRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v4/shop/fashion/itemlist/", handleShopList(kindFashion))
	mux.HandleFunc("/v4/shop/interior/itemlist/", handleShopList(kindInterior))
	mux.HandleFunc("/v4/shop/interior/petitemlist/", handleShopList(kindPet))
	for _, p := range []string{"fashion/cart/", "fashion/SET/cart/", "interior/cart/", "pet/cart/"} {
		mux.HandleFunc("/v4/shop/"+p, postJSON(emptyItems)) // last-viewed lists; nothing is tracked
	}
	mux.HandleFunc("/v4/shop/status", postJSON(`{"result":[]}`))
	mux.HandleFunc("/v4/items/modified/list/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpx.ServeNotFound(w)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, fmt.Sprintf(`{"result":{"modifiedItemList":[],"lastTimestamp":"%d"}}`, time.Now().UnixMilli()))
	})
	mux.HandleFunc("/v4/purchase/dress/buy", handleShopBuy(kindFashion))
	mux.HandleFunc("/v4/purchase/interior/buy", handleShopBuy(kindInterior))
	mux.HandleFunc("/v4/purchase/pet/buy", handleShopBuy(kindPet))
	mux.HandleFunc("/v4/inven/recycle/cfg", httpx.HandleJSONBody(recycleCfgBody()))
	mux.HandleFunc("/v4/inven/recycle/closet/v2", handleRecycle(false))
	mux.HandleFunc("/v4/inven/recycle/interior", handleRecycle(true))
	mux.HandleFunc("/v4/inven/recycle/garden", handleGardenRecycle)
	registerGachaRoutes(mux)
}

// ---- item names ----

// ItemName returns the display name of an item code in 3-tier precedence:
//  1. Live DB override (item_names table) or built-in community default (data/item_names.json)
//  2. Paired pet's live display name for Minipet room items (RUPI*)
//  3. Synthetic / operator-file fallback (FallbackItemName)
func ItemName(code string) string {
	if len(code) != 9 {
		return "Item"
	}
	if custom, ok := store.ItemNameOverride(code); ok {
		return custom
	}
	if pet, ok := MiniPetOfItem(code); ok {
		return PetDisplayName(pet)
	}
	return FallbackItemName(code)
}

// DefaultItemName is the display name an item falls back to when no live DB override is set: the built-in community
// default in data/item_names.json when present, else FallbackItemName.
func DefaultItemName(code string) string {
	if len(code) != 9 {
		return "Item"
	}
	if builtin, ok := store.BuiltinItemName(code); ok {
		return builtin
	}
	return FallbackItemName(code)
}

// FallbackItemName is the synthetic / operator-file display name of an item code before data/item_names.json and
// before any live DB override ("Top 00001", or the name from gardens.json / pets.json / remodel.json).
func FallbackItemName(code string) string {
	if len(code) != 9 {
		return "Item"
	}
	if l, ok := defaultLandscape(code); ok {
		return l.Name
	}
	if pet, ok := MiniPetOfItem(code); ok {
		return DefaultPetDisplayName(pet)
	}
	if name, ok := defaultRemodelItemName(code); ok {
		return name
	}
	label := "Item"
	switch code[:2] {
	case "CU", "CA":
		if n, ok := ActivePrices().ClothingNames[code[2:4]]; ok {
			label = n
		}
	case "RU":
		label = "Room Item"
		if n, ok := ActivePrices().RoomNames[room.RoomCategoryCode(code)]; ok {
			label = n
		}
	case "PU":
		if name := DefaultPetDisplayName(code); name != "" {
			return name
		}
		label = "Pet"
	case "GU":
		if spec, _, ok := isGardenDecorCode(code); ok {
			label = spec.Label
		}
	}
	return label + " " + code[4:]
}

// HandleItemsSome serves POST items/dress/some and items/room/some: body ["<itemCode>", ...],
// reply result[{cd, names{lang: text}, isRare}] (ResItemInfoWithType @0x1b7e48c reads names[ja]
// for Japanese and names[en] otherwise; isRare marks the item rare).
func HandleItemsSome(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var codes []string
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &codes)
	}
	if err != nil || len(codes) > maxShopBatch {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	rows := []map[string]any{}
	for _, code := range codes {
		if len(code) != 9 || strings.ContainsFunc(code, func(c rune) bool { return c < '0' || c > 'Z' || c > '9' && c < 'A' }) {
			continue
		}
		name := ItemName(code)
		_, _, grade, _ := ItemPrice(code)
		rows = append(rows, map[string]any{"cd": code, "names": map[string]string{"en": name, "ja": name}, "isRare": grade != "N"})
	}
	body, _ := json.Marshal(map[string]any{"result": rows})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}
