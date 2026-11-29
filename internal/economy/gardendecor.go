package economy

import (
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"

	"cherry/internal/assets"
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

// gardenDecorCatalog scans the store's original static/item/garden/ folders for all renderable
// items in the 15 editable Garden decor categories. Starter items are included so ItemName, /items
// and catalog lookups know them; handleShopList omits any item the requester already owns.
func gardenDecorCatalog(originals *assets.ItemIndex) []shopItem {
	if originals == nil {
		return nil
	}
	var items []shopItem
	for _, id := range originals.IDs("garden") {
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
		if !thumbs.HasArt("garden", id) {
			continue
		}
		animated := slices.ContainsFunc(originals.Names("garden", id), func(name string) bool {
			return strings.HasSuffix(strings.ToLower(name), ".aniproj")
		})
		items = append(items, shopItem{Code: code, ID: id, Animated: animated})
	}
	return items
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
// Invalid or stale codes fall back to the starter item from gardens.json. The caller holds AccountsMu.
func equippedGardenDecorLocked(acc *store.Account) map[string]string {
	equipped := starterGardenItems()
	if acc == nil || len(acc.GardenDecor) == 0 {
		return equipped
	}
	for kind, code := range acc.GardenDecor {
		spec, _, ok := isGardenDecorCode(code)
		if ok && spec.Kind == kind {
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
	equipped := equippedGardenDecorLocked(store.AccountByAidLocked(ownerAid))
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
	store.AccountsMu.Lock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		store.AccountsMu.Unlock()
		return nil
	}
	lands := ownedLandscapesLocked(acc)
	currentMap := gardenMapLocked(acc)
	ownedDecor := ownedGardenDecorLocked(acc)
	equipped := equippedGardenDecorLocked(acc)
	store.AccountsMu.Unlock()

	out := make([]GardenEditItem, 0, len(lands)+len(ownedDecor))
	for _, l := range lands {
		out = append(out, GardenEditItem{
			Code:     l.Code,
			ID:       l.ID,
			Category: "LS",
			Using:    l.Map == currentMap,
		})
	}
	decor := make([]GardenEditItem, 0, len(ownedDecor))
	for code := range ownedDecor {
		spec, id, ok := isGardenDecorCode(code)
		if !ok {
			continue
		}
		decor = append(decor, GardenEditItem{
			Code:     code,
			ID:       id,
			Category: spec.Category,
			Using:    equipped[spec.Kind] == code,
		})
	}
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
// applied instead. Refuses any unowned or unknown item without mutating the account.
func ApplyGardenChanges(aid string, afterSeqs []int64, previewStem string) (string, error) {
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
