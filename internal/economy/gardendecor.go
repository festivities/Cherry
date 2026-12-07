package economy

import (
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"

	"cherry/internal/assets"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

// Garden decor items and Edit Garden (categories 82-99, excluding 84 LS which is landscape.go,
// 97 ES which has no archive items, and 98 SO which is not placed). Every player owns the 15
// starter items from data/gardens.json for free; other renderable original items in static/item/garden/
// are sold in the Interior Shop URCMD tab for garden_decor_cash Cash (prices.json, default 30).
//
// In Edit Garden (NaGardenSkinEditLayer, agent 10 idx 4 -> 5, idx 5 -> 6, idx 6 -> 7):
//   - hc_my_garden_item_list_res (5) lists all owned landscapes and Garden decor items with seq =
//     numeric item id and using = true for the currently equipped landscape and each NPC kind's item.
//   - MAP::GardenNpc f8 carries item_seq = the equipped item's numeric id, matching MyGardenItem.seq,
//     so NaGardenSkinEditCell::ChangeSelectItem (static(long long seq, uint itemId, bool), 0x1fac6c4)
//     swaps the object live and CheckChangedObject emits (beforeSeq, afterSeq) in idx 5.
//   - ch_change_garden_item_and_map_req (5) saves all changed landscapes and decor items atomically.

// GardenPlacedNPC is one resolved Garden NPC ready for MAP::NPCEnumList encoding in lpn.
type GardenPlacedNPC struct {
	Kind     string
	Category string
	NPCIndex uint64
	Serial   uint64
	Item     string
	ItemID   int64
	X, Y     int
}

// GardenEditItem is one MyGardenItem row for hc_my_garden_item_list_res (landscapes and decor).
type GardenEditItem struct {
	Code     string
	ID       int64
	Category string
	Using    bool
	Price    int64 // table price of a bought item (what a sale pays back); 0 for a free one
}

// isGardenDecorCode reports whether code is a canonical original GU* code in one of the 15 editable
// Garden NPC categories (excluding 84 LS landscapes and Cherry's generated item block).
func isGardenDecorCode(code string) (GardenNPCSpec, int64, bool) {
	if len(code) != 9 || code[:2] != "GU" {
		return GardenNPCSpec{}, 0, false
	}
	spec, ok := GardenNPCSpecByCategory(code[2:4])
	if !ok {
		return GardenNPCSpec{}, 0, false
	}
	id, ok := itemcode.ID(code)
	if !ok || assets.IsCherryItem(id) {
		return GardenNPCSpec{}, 0, false
	}
	return spec, id, true
}

// gardenDecorCatalog scans the store's original static/item/garden/ folders for all complete items
// in the 15 editable Garden decor categories. Every item's 1409_iteminfo.artsitem is parsed in
// parallel (as classifyPets does for pets) and every file NaSquareObjLoader::RequestObjectImage
// queues (all declared directions fr/br/bl/fl, layers l0/l1, a01, .aniproj + animation PNGs,
// BGM.ogg, INTER_SOUND.ogg, pattern_1/2.png) must exist in the originals index. Any missing file
// returns HTTP 404 and leaves the client permanently stuck on the "MY GARDEN" loading screen.
// Starter items are included when complete so ItemName, /items and catalog lookups know them;
// handleShopList omits any item the requester already owns.
func gardenDecorCatalog(archive *assets.Store, originals *assets.ItemIndex) (items []shopItem, complete map[string]bool, loaded bool) {
	complete = map[string]bool{}
	if archive == nil || originals == nil {
		return nil, complete, false
	}
	ids := originals.IDs("garden")
	if len(ids) == 0 {
		return nil, complete, false
	}
	type cand struct {
		code string
		id   int64
	}
	var cands []cand
	for _, id := range ids {
		if assets.IsCherryItem(id) {
			continue
		}
		code, ok := itemcode.Code(id)
		if !ok {
			continue
		}
		if _, _, ok := isGardenDecorCode(code); !ok {
			continue
		}
		if !originals.HasFile("garden", id, "1409_iteminfo.artsitem") {
			continue
		}
		cands = append(cands, cand{code: code, id: id})
	}
	if len(cands) == 0 {
		return nil, complete, true
	}

	type result struct {
		item    shopItem
		ok      bool
		missing []string
		badArt  bool
	}
	res := make([]result, len(cands))
	sem := make(chan struct{}, 16)
	var wg sync.WaitGroup
	for i, ca := range cands {
		wg.Add(1)
		go func(i int, ca cand) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			raw, err := archive.ReadItem("garden", ca.id, "1409_iteminfo.artsitem")
			if err != nil {
				res[i].badArt = true
				return
			}
			req, ok := thumbs.GardenRequiredFiles(ca.id, raw)
			if !ok {
				res[i].badArt = true
				return
			}
			var miss []string
			for _, name := range req {
				if !originals.HasFile("garden", ca.id, name) {
					miss = append(miss, name)
				}
			}
			if len(miss) > 0 {
				res[i].missing = miss
				return
			}
			animated := slices.ContainsFunc(originals.Names("garden", ca.id), func(name string) bool {
				return strings.HasSuffix(strings.ToLower(name), ".aniproj")
			})
			res[i] = result{item: shopItem{Code: ca.code, ID: ca.id, Animated: animated}, ok: true}
		}(i, ca)
	}
	wg.Wait()

	for i, r := range res {
		if !r.ok {
			if len(r.missing) > 0 {
				log.Printf("cherry: garden decor %s (%d) incomplete (missing %v); excluded", cands[i].code, cands[i].id, r.missing)
			} else if r.badArt {
				log.Printf("cherry: garden decor %s (%d) unreadable artsitem; excluded", cands[i].code, cands[i].id)
			}
			continue
		}
		complete[r.item.Code] = true
		items = append(items, r.item)
	}
	return items, complete, true
}

// isStarterGardenItem reports whether code is one of the active starter items in gardens.json.
func isStarterGardenItem(code string) bool {
	for _, s := range starterGardenItems() {
		if s == code {
			return true
		}
	}
	return false
}

// gardenDecorComplete reports whether code can safely be sent to a client without hanging Garden
// loading. Starter items are always allowed; when no Garden archive is mounted (offline tests),
// any valid code is allowed; otherwise code must have passed artsitem file-completeness validation.
func (c *shopCatalog) gardenDecorComplete(code string) bool {
	if isStarterGardenItem(code) {
		return true
	}
	if c == nil || !c.gardenArchiveLoaded {
		return true
	}
	return c.gardenDecorSet[code]
}

// starterGardenItems returns kind -> starter item code from the active gardens.json (or embedded default).
func starterGardenItems() map[string]string {
	g := gardensFile.Get()
	npcs := activeGardenNPCs(g)
	out := make(map[string]string, len(npcs))
	for _, n := range npcs {
		out[n.NPC] = n.Item
	}
	return out
}

// equippedGardenDecorLocked returns kind -> equipped item code for all 15 kinds on acc (acc may be nil).
// Invalid, stale, or asset-incomplete codes fall back to the starter item from gardens.json so a
// broken decor item can never lock a player on the Garden loading screen. The caller holds AccountsMu.
func equippedGardenDecorLocked(acc *store.Account, c *shopCatalog) map[string]string {
	equipped := starterGardenItems()
	if acc == nil || len(acc.GardenDecor) == 0 {
		return equipped
	}
	for kind, code := range acc.GardenDecor {
		spec, _, ok := isGardenDecorCode(code)
		if ok && spec.Kind == kind && c.gardenDecorComplete(code) {
			equipped[kind] = code
		}
	}
	return equipped
}

// ownedGardenDecorLocked returns the set of all Garden decor item codes owned by acc: the 15 starter
// items, any currently equipped item, and all bought/granted acc.GardenItems. The caller holds AccountsMu.
func ownedGardenDecorLocked(acc *store.Account) map[string]bool {
	owned := map[string]bool{}
	for _, code := range starterGardenItems() {
		owned[code] = true
	}
	if acc == nil {
		return owned
	}
	for kind, code := range acc.GardenDecor {
		if spec, _, ok := isGardenDecorCode(code); ok && spec.Kind == kind {
			owned[code] = true
		}
	}
	for _, code := range acc.GardenItems {
		if _, _, ok := isGardenDecorCode(code); ok {
			owned[code] = true
		}
	}
	return owned
}

// GardenNPCsFor resolves the 15 editable Garden NPCs for ownerAid on map stem: default layout from
// gardens.json, per-map tile overrides for stem, and ownerAid's equipped item overrides.
func GardenNPCsFor(ownerAid, stem string) []GardenPlacedNPC {
	c := loadCatalog()
	g := gardensFile.Get()
	defs := activeGardenNPCs(g)
	byKind := make(map[string]GardenNPC, len(defs))
	for _, n := range defs {
		byKind[n.NPC] = n
	}
	if i := slices.IndexFunc(g.Gardens, func(e GardenEntry) bool { return e.Map == stem }); i >= 0 {
		for _, ov := range g.Gardens[i].NPCs {
			if cur, ok := byKind[ov.NPC]; ok {
				cur.X, cur.Y = ov.X, ov.Y
				byKind[ov.NPC] = cur
			}
		}
	}
	store.AccountsMu.Lock()
	equipped := equippedGardenDecorLocked(store.AccountByAidLocked(ownerAid), c)
	store.AccountsMu.Unlock()

	out := make([]GardenPlacedNPC, 0, len(gardenNPCSpecs))
	for _, spec := range gardenNPCSpecs {
		n, ok := byKind[spec.Kind]
		if !ok {
			continue
		}
		code := equipped[spec.Kind]
		if code == "" {
			code = n.Item
		}
		id, ok := itemcode.ID(code)
		if !ok {
			code = n.Item
			id, _ = itemcode.ID(code)
		}
		out = append(out, GardenPlacedNPC{
			Kind:     spec.Kind,
			Category: spec.Category,
			NPCIndex: spec.NPCIndex,
			Serial:   spec.Serial,
			Item:     code,
			ItemID:   id,
			X:        n.X,
			Y:        n.Y,
		})
	}
	return out
}

// OwnedGardenEditItems returns all items for hc_my_garden_item_list_res for aid: owned landscapes
// first (in gardens.json order), then owned Garden decor items sorted by category and code.
func OwnedGardenEditItems(aid string) []GardenEditItem {
	c := loadCatalog()
	store.AccountsMu.Lock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		store.AccountsMu.Unlock()
		return nil
	}
	lands := ownedLandscapesLocked(acc)
	currentMap := gardenMapLocked(acc)
	ownedDecor := ownedGardenDecorLocked(acc)
	equipped := equippedGardenDecorLocked(acc, c)
	price := func(code string) int64 { // the editor shows the sale payout: bought items only
		if !slices.Contains(acc.Landscapes, code) && !slices.Contains(acc.GardenItems, code) {
			return 0
		}
		p, _, _, _ := ItemPrice(code)
		return p
	}

	out := make([]GardenEditItem, 0, len(lands)+len(ownedDecor))
	for _, l := range lands {
		out = append(out, GardenEditItem{
			Code:     l.Code,
			ID:       l.ID,
			Category: "LS",
			Using:    l.Map == currentMap,
			Price:    price(l.Code),
		})
	}
	decor := make([]GardenEditItem, 0, len(ownedDecor))
	for code := range ownedDecor {
		spec, id, ok := isGardenDecorCode(code)
		if !ok || !c.gardenDecorComplete(code) {
			continue
		}
		decor = append(decor, GardenEditItem{
			Code:     code,
			ID:       id,
			Category: spec.Category,
			Using:    equipped[spec.Kind] == code,
			Price:    price(code),
		})
	}
	store.AccountsMu.Unlock()
	sort.Slice(decor, func(i, j int) bool {
		if decor[i].Category != decor[j].Category {
			return decor[i].Category < decor[j].Category
		}
		return decor[i].Code < decor[j].Code
	})
	return append(out, decor...)
}

// ApplyGardenChanges applies one Edit Garden save (ch_change_garden_item_and_map_req) atomically:
// each seq in afterSeqs is the MyGardenItem.seq (= numeric item id) of a changed landscape or decor
// item. When afterSeqs is empty and previewStem is set (legacy landscape-only save), previewStem is
// applied instead. Refuses any unowned, incomplete, or unknown item without mutating the account.
func ApplyGardenChanges(aid string, afterSeqs []int64, previewStem string) (string, error) {
	c := loadCatalog()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return "", errors.New("unknown account " + aid)
	}
	lands := ownedLandscapesLocked(acc)
	ownedDecor := ownedGardenDecorLocked(acc)

	newMap := gardenMapLocked(acc)
	newDecor := maps.Clone(acc.GardenDecor)
	changed := false

	if len(afterSeqs) > 0 {
		for _, seq := range afterSeqs {
			code, ok := itemcode.Code(seq)
			if !ok {
				return "", errors.New("unknown garden item seq")
			}
			if strings.HasPrefix(code, "GULS") {
				i := slices.IndexFunc(lands, func(l Landscape) bool { return l.Code == code })
				if i < 0 {
					return "", errors.New("landscape " + code + " not owned")
				}
				newMap = lands[i].Map
				changed = true
				continue
			}
			spec, _, ok := isGardenDecorCode(code)
			if !ok || !ownedDecor[code] {
				return "", errors.New("garden item " + code + " not owned")
			}
			if !c.gardenDecorComplete(code) {
				return "", errors.New("garden item " + code + " has incomplete assets")
			}
			if newDecor == nil {
				newDecor = map[string]string{}
			}
			newDecor[spec.Kind] = code
			changed = true
		}
	} else if previewStem != "" {
		i := slices.IndexFunc(lands, func(l Landscape) bool { return l.Map == previewStem })
		if i < 0 || !gardenListed(gardensFile.Get(), previewStem) {
			return "", errors.New("garden map " + previewStem + " not owned")
		}
		newMap = previewStem
		changed = true
	}

	if !changed {
		return "", errors.New("no garden changes to apply")
	}
	prevMap, prevDecor := acc.GardenMap, acc.GardenDecor
	acc.GardenMap = newMap
	acc.GardenDecor = newDecor
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.GardenMap, acc.GardenDecor = prevMap, prevDecor
		return "", err
	}
	return newMap, nil
}

// handleGardenRecycle serves inven/recycle/garden, the Edit Garden sell-back. A bought landscape or decor
// item (acc.Landscapes, acc.GardenItems) leaves the account and pays soldPrice in Gems. The default
// map's landscape and the starter decor, when not bought, are accepted for 0 and stay owned. An item in
// use is refused with 50024; any other bad row refuses the whole batch with 50001.
func handleGardenRecycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var req struct {
		RecycleItems []struct {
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
	c := loadCatalog()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	previous := *acc
	lands := ownedLandscapesLocked(acc)
	decor := ownedGardenDecorLocked(acc)
	equipped := equippedGardenDecorLocked(acc, c)
	gardenMap := gardenMapLocked(acc)
	seen := map[string]bool{}
	var sold []string // bought items that leave the account
	var total int64
	for _, it := range req.RecycleItems {
		count := int64(1)
		if len(it.Count) > 0 {
			count, _ = lenientInt(it.Count)
		}
		code := it.ItemCode
		if count != 1 || seen[code] {
			shopError(w, r, raw, errRecycle, "bad item")
			return
		}
		seen[code] = true
		var inUse, bought bool
		if strings.HasPrefix(code, "GULS") {
			i := slices.IndexFunc(lands, func(l Landscape) bool { return l.Code == code })
			if i < 0 {
				shopError(w, r, raw, errRecycle, "not owned")
				return
			}
			inUse = lands[i].Map == gardenMap
			bought = slices.Contains(acc.Landscapes, code)
		} else {
			spec, _, ok := isGardenDecorCode(code)
			if !ok || !decor[code] {
				shopError(w, r, raw, errRecycle, "not owned")
				return
			}
			inUse = equipped[spec.Kind] == code || acc.GardenDecor[spec.Kind] == code
			bought = slices.Contains(acc.GardenItems, code)
		}
		if inUse {
			shopError(w, r, raw, errInUse, "item in use")
			return
		}
		if bought {
			sold = append(sold, code)
			total += soldPrice(code, 0)
		}
	}
	if len(sold) > 0 { // only free items: nothing changes and nothing is written
		lines, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: total}, "recycle:garden:"+strings.Join(sold, ","))
		if err != nil {
			shopError(w, r, raw, errTooMany, "balance limit")
			return
		}
		drop := func(s string) bool { return slices.Contains(sold, s) }
		acc.Landscapes = slices.DeleteFunc(slices.Clone(acc.Landscapes), drop)
		acc.GardenItems = slices.DeleteFunc(slices.Clone(acc.GardenItems), drop)
		if err := store.SaveLocked(lines, acc); err != nil {
			*acc = previous
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
	}
	body, _ := json.Marshal(map[string]any{"result": map[string]any{"balance": acc.Gems, "invalidItems": []any{}}})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}
