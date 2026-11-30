package economy

import (
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"

	"cherry/internal/opdata"
	"cherry/internal/room"
	"cherry/internal/store"
)

// A pet's summoning item is the `item` of its pets.json entry: the RUPI room item that places the pet (minipet.go). The
// Item names page changes it (SetPetItem), each change publishes a new pets.json version, and the players' room items
// follow the pairing in use (SyncMiniPetItems): at every start, after every publish or rollback of pets.json (the
// AfterSwap hook in pets.go) and after a SetPetItem.

// petItemsMu serializes SetPetItem: one edit of the pairing at a time.
var petItemsMu sync.Mutex

// petItemPairs is the pet -> RUPI pairing of a catalog: the pets that have an item.
func petItemPairs(c *PetCatalog) map[string]string {
	out := map[string]string{}
	for pet, spec := range c.Pets {
		if spec.Item != "" {
			out[pet] = spec.Item
		}
	}
	return out
}

// petMove is a room item whose code changed (the seq is kept): from is the old code, to the new one.
type petMove struct{ from, to string }

// petUndo is an account as it was before a sync changed it.
type petUndo struct {
	acc  *store.Account
	prev store.Account
}

// SyncMiniPetItems makes the players' room items follow the pairing of pets.json in use. The pairing the players were
// last moved to is recorded (store.AppliedPetItemsLocked); where a pet's item changed, every holder of the old item gets
// the new one in its place (same seq, same room spot, same Paid), unless the holder already holds the new item, which
// keeps the old one. A pet that lost its item leaves its holders the old item as plain furniture. An owned pet whose
// item its owner lacks is granted it (store.GiftPaid). The first run only records the pairing. Nothing is saved when
// nothing changed; a failed save restores every account it touched. The caller must not hold store.AccountsMu.
func SyncMiniPetItems() error {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	cur := petItemPairs(ActivePets())
	applied, recorded, err := store.AppliedPetItemsLocked()
	if err != nil {
		return err
	}
	remap := map[string]string{} // old item -> new item
	if recorded {
		for pet, a := range applied {
			if b := cur[pet]; b != "" && b != a {
				remap[a] = b
			}
		}
	}
	var (
		undo            []petUndo
		changed         []*store.Account
		moved, granted  int
		seen            = map[*store.Account]bool{}
		restoreAccounts = func() {
			for _, u := range undo {
				*u.acc = u.prev
			}
		}
	)
	for _, acc := range store.AllAccountsLocked() {
		if seen[acc] {
			continue
		}
		seen[acc] = true
		prev := *acc
		n := moveHeldPetItems(acc, remap)
		g, err := grantPetItems(acc, cur)
		if err != nil {
			*acc = prev
			restoreAccounts()
			return err
		}
		if n+g == 0 {
			continue
		}
		undo = append(undo, petUndo{acc, prev})
		changed = append(changed, acc)
		moved += n
		granted += g
	}
	if len(changed) == 0 && recorded && maps.Equal(applied, cur) {
		return nil
	}
	var detail map[string]any
	if len(changed) > 0 {
		detail = map[string]any{"remap": remap, "accounts": len(changed), "moved": moved, "granted": granted}
	}
	if err := store.SavePetItemsLocked(cur, detail, changed...); err != nil {
		restoreAccounts()
		return err
	}
	log.Printf("cherry: pet items: pairing of %d pets in use; %d accounts changed (%d room items moved, %d granted)", len(cur), len(changed), moved, granted)
	return nil
}

// moveHeldPetItems moves acc's room items whose code remap changes, and the placed rows of those items on its floors and
// in its presets. It returns how many room items moved. acc's slices and maps are replaced, never written in place, so
// a copy taken before the call keeps the old values.
func moveHeldPetItems(acc *store.Account, remap map[string]string) int {
	if len(remap) == 0 || len(acc.RoomItems) == 0 {
		return 0
	}
	kept := map[string]bool{} // codes held that no remap moves away
	for _, it := range acc.RoomItems {
		if _, ok := remap[it.Cd]; !ok {
			kept[it.Cd] = true
		}
	}
	items := slices.Clone(acc.RoomItems)
	moves := map[int64]petMove{} // seq -> the move of that room item
	for i, it := range items {
		to, ok := remap[it.Cd]
		if !ok || kept[to] {
			continue
		}
		moves[it.Seq] = petMove{from: it.Cd, to: to}
		items[i].Cd = to
	}
	if len(moves) == 0 {
		return 0
	}
	acc.RoomItems = items
	if rooms := maps.Clone(acc.Rooms); rooms != nil {
		for lvl, lay := range rooms {
			if placed, ok := movePlacedRows(lay.Placed, moves); ok {
				lay.Placed = placed
				rooms[lvl] = lay
			}
		}
		acc.Rooms = rooms
	}
	if presets := maps.Clone(acc.Presets); presets != nil {
		for name, pr := range presets {
			if placed, ok := movePlacedRows(pr.Layout.Placed, moves); ok {
				pr.Layout.Placed = placed
				presets[name] = pr
			}
		}
		acc.Presets = presets
	}
	return len(moves)
}

// movePlacedRows returns placed with the rows that sit on a moved room item (same seq, old code) carrying the new code;
// ok is false when no row changed (placed is then returned as it is).
func movePlacedRows(placed []store.RoomPlaced, moves map[int64]petMove) (out []store.RoomPlaced, ok bool) {
	for i, p := range placed {
		m, moved := moves[p.Seq]
		if !moved || p.Cd != m.from {
			continue
		}
		if out == nil {
			out = slices.Clone(placed)
		}
		out[i].Cd = m.to
	}
	if out == nil {
		return placed, false
	}
	return out, true
}

// grantPetItems gives acc the summoning item of each pet it owns that it does not hold yet (store.GiftPaid, so it cannot
// be recycled for Gems), seeding the starter room first when acc has no room items. It returns how many were granted.
func grantPetItems(acc *store.Account, cur map[string]string) (int, error) {
	owned := ownedRoomItemSet(acc)
	var missing []string
	for _, p := range acc.Pets {
		if item := cur[p.Cd]; item != "" && !owned[item] {
			owned[item] = true
			missing = append(missing, item)
		}
	}
	if len(missing) == 0 {
		return 0, nil
	}
	if len(acc.RoomItems) == 0 {
		// EnsureRoomLocked writes the layout maps in place: give acc its own copies first, so a restore keeps the old ones.
		acc.Rooms, acc.Presets = maps.Clone(acc.Rooms), maps.Clone(acc.Presets)
		if err := room.EnsureRoomLocked(acc); err != nil {
			return 0, err
		}
	}
	items := slices.Clone(acc.RoomItems)
	seq := max(acc.NextRoomSeq, store.FirstRoomSeq)
	for _, it := range items {
		seq = max(seq, it.Seq+1)
	}
	for _, code := range missing {
		items = append(items, store.RoomItem{Seq: seq, Cd: code, Paid: store.GiftPaid})
		seq++
	}
	acc.RoomItems, acc.NextRoomSeq = items, seq
	return len(missing), nil
}

// PetItemChange is one pet whose summoning item changed. Item is "" when the pet has none after the change.
type PetItemChange struct {
	Pet      string `json:"pet"`
	PetName  string `json:"pet_name"`
	OldItem  string `json:"old_item"`
	Item     string `json:"item"`
	ItemName string `json:"item_name"`
}

// PetItemResult is the reply of SetPetItem: the pets.json version published (the one already live when nothing changed),
// every pet whose item changed, and a warning when the players' items could not be moved yet.
type PetItemResult struct {
	Version int             `json:"version"`
	Changes []PetItemChange `json:"changes"`
	Warning string          `json:"warning"`
}

// SetPetItem makes item the summoning item of pet and publishes the change as a new pets.json version. item must be a RUPI
// room item with art (the Minipet Shop lists it) and pet a pet of the Minipet catalog or of pets.json. When another pet had
// item, that pet takes pet's old item (none when pet had none: it then leaves the Minipet Shop). The publish moves the
// players' items at once (the AfterSwap hook runs SyncMiniPetItems). actor is the audit actor. Errors that the input causes
// wrap store.ErrBadInput.
func SetPetItem(pet, item, actor string) (PetItemResult, error) {
	petItemsMu.Lock()
	defer petItemsMu.Unlock()
	cat := loadCatalog()
	if err := checkPetItem(item); err != nil {
		return PetItemResult{}, fmt.Errorf("%w: %v", store.ErrBadInput, err)
	}
	if cat.petItems[item] == nil {
		return PetItemResult{}, fmt.Errorf("%w: %s has no art, so it cannot be a Minipet item", store.ErrBadInput, item)
	}
	// The version first, then the catalog: a publish between the two reads then fails the base check instead of being
	// overwritten by a body built from the older catalog.
	base := liveDatabaseVersion("pets.json")
	cur := ActivePets()
	spec, listed := cur.Pets[pet]
	if !listed {
		if !slices.ContainsFunc(cat.pet, func(it shopItem) bool { return it.Code == pet }) {
			return PetItemResult{}, fmt.Errorf("%w: %s is not a pet", store.ErrBadInput, pet)
		}
		spec = PetSpec{Name: ItemName(pet)}
	}
	old := spec.Item
	if old == item {
		return PetItemResult{Version: base, Changes: []PetItemChange{}}, nil
	}
	next := clonePetCatalog(cur)
	other := "" // the pet that had item: it takes old
	for code, s := range next.Pets {
		if s.Item == item && code != pet {
			other = code
		}
	}
	spec.Item = item
	next.Pets[pet] = spec
	changes := []PetItemChange{{Pet: pet, OldItem: old, Item: item}}
	if other != "" {
		q := next.Pets[other]
		q.Item = old
		next.Pets[other] = q
		changes = append(changes, PetItemChange{Pet: other, OldItem: item, Item: old})
	}
	if err := checkPets(next); err != nil {
		return PetItemResult{}, fmt.Errorf("%w: %v", store.ErrBadInput, err)
	}
	body, err := EncodePetCatalog(next)
	if err != nil {
		return PetItemResult{}, err
	}
	parts := make([]string, 0, len(changes))
	for _, c := range changes {
		parts = append(parts, c.Pet+" "+orNone(c.OldItem)+" → "+orNone(c.Item))
	}
	res, err := store.PublishDocument("pets.json", body, actor, "Item names: "+strings.Join(parts, "; "), base)
	if err != nil {
		return PetItemResult{}, err
	}
	// Names are read after the publish: the item of a swapped pet now belongs to the other pet.
	for i := range changes {
		changes[i].PetName = PetDisplayName(changes[i].Pet)
		if changes[i].Item != "" {
			changes[i].ItemName = ItemName(changes[i].Item)
		}
	}
	warning := ""
	store.AccountsMu.Lock()
	applied, recorded, err := store.AppliedPetItemsLocked()
	store.AccountsMu.Unlock()
	if err != nil {
		log.Printf("cherry: pet items: reading the applied pairing failed: %v", err)
	}
	if err != nil || !recorded || !maps.Equal(applied, petItemPairs(ActivePets())) {
		warning = "Published, but players' items could not be moved yet; they move at the next restart."
	}
	return PetItemResult{Version: res.Version, Changes: changes, Warning: warning}, nil
}

// MiniPetItemCodes lists the Minipet room items with art, paired or not (the codes SetPetItem accepts), sorted.
func MiniPetItemCodes() []string {
	return slices.Sorted(maps.Keys(loadCatalog().petItems))
}

// clonePetCatalog copies c for an edit: the pet entries and the presents are copies; the racing stats are shared and
// never written.
func clonePetCatalog(c *PetCatalog) *PetCatalog {
	next := *c
	next.Pets = maps.Clone(c.Pets)
	next.Minipet.Presents = slices.Clone(c.Minipet.Presents)
	return &next
}

// liveDatabaseVersion is the version of document name the process runs from the database, 0 when it runs from a file or
// the embedded default. A publish is checked against it.
func liveDatabaseVersion(name string) int {
	for _, s := range opdata.Live() {
		if s.Name == name && strings.HasPrefix(s.Source, "database v") {
			return s.Version
		}
	}
	return 0
}

func orNone(code string) string {
	if code == "" {
		return "none"
	}
	return code
}
