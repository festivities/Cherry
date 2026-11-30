package economy

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// setPetPairs makes the live pets.json pair the pets in pairs (pet -> RUPI item) and no other pet. The file is loaded from a
// temp folder, so nothing is published and the AfterSwap hook does not run; cleanup puts the embedded default back.
func setPetPairs(t *testing.T, pairs map[string]string) {
	t.Helper()
	c, err := opdata.Decode[PetCatalog](data.PetsJSON, nil)
	if err != nil {
		t.Fatal(err)
	}
	for code, spec := range c.Pets {
		spec.Item = pairs[code]
		c.Pets[code] = spec
	}
	raw, err := EncodePetCatalog(c)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pets.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := petsFile.LoadFrom(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(petsFile.Reset)
}

// failPetItemAudit makes the audit row of a pet item sync fail, so its save is refused (the publish itself still works).
func failPetItemAudit(t *testing.T, d *store.DB) {
	t.Helper()
	if err := d.Update(func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER pet_items_refused BEFORE INSERT ON audit WHEN NEW.action = 'pet-items-sync'
			BEGIN SELECT RAISE(ABORT, 'refused'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func allowPetItemAudit(t *testing.T, d *store.DB) {
	t.Helper()
	if err := d.Update(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DROP TRIGGER pet_items_refused`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// petItemSyncRows counts the audit rows of pet item syncs.
func petItemSyncRows(t *testing.T, d *store.DB) int {
	t.Helper()
	var n int
	if err := d.View(func(q store.Querier) error {
		return q.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'pet-items-sync'`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// appliedPairs is the pairing the players were last moved to (the store's record), read under AccountsMu.
func appliedPairs(t *testing.T) map[string]string {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	applied, ok, err := store.AppliedPetItemsLocked()
	if err != nil || !ok {
		t.Fatalf("applied pairing: recorded=%v err=%v", ok, err)
	}
	return applied
}

// TestEncodePetCatalogRoundTrip: data/pets.json decodes and encodes back to the same bytes, so a publish from the Item
// names page writes the file in its own layout.
func TestEncodePetCatalogRoundTrip(t *testing.T) {
	c, err := opdata.Decode[PetCatalog](data.PetsJSON, checkPets)
	if err != nil {
		t.Fatal(err)
	}
	out, err := EncodePetCatalog(c)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, data.PetsJSON) {
		i := 0
		for i < len(out) && i < len(data.PetsJSON) && out[i] == data.PetsJSON[i] {
			i++
		}
		lo := max(0, i-40)
		t.Fatalf("round trip differs at byte %d (len %d vs %d):\nwant %q\ngot  %q", i, len(data.PetsJSON), len(out),
			data.PetsJSON[lo:min(len(data.PetsJSON), i+40)], out[lo:min(len(out), i+40)])
	}
}

// TestSyncMiniPetItemsFirstRunRecordsAndGrants: the first sync records the pairing and moves nothing; an owned pet whose
// item its owner lacks gets it (GiftPaid, starter room seeded when the owner has no room items). A holder who does not
// own the pet keeps its item, and the audit row names the grant.
func TestSyncMiniPetItemsFirstRunRecordsAndGrants(t *testing.T) {
	d := testutil.UseDatabase(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008"})
	owner := &store.Account{Aid: "8001", Pets: []store.PetItem{{ID: 800101, Cd: "PUPE0000G", Name: "G"}}, RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUCH0011X"}}}
	empty := &store.Account{Aid: "8002", Pets: []store.PetItem{{ID: 800201, Cd: "PUPE0000H", Name: "H"}}}
	holder := &store.Account{Aid: "8003", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"sync-owner": owner, "sync-empty": empty, "sync-holder": holder})
	for _, aid := range []string{"8001", "8002", "8003"} {
		testutil.SetLab(t, aid, false)
	}

	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008"}
	if got := appliedPairs(t); len(got) != 2 || got["PUPE0000G"] != want["PUPE0000G"] || got["PUPE0000H"] != want["PUPE0000H"] {
		t.Fatalf("recorded pairing = %v, want %v", got, want)
	}
	if len(owner.RoomItems) != 2 || owner.RoomItems[1].Cd != "RUPI00007" || owner.RoomItems[1].Paid != store.GiftPaid {
		t.Fatalf("owner items = %+v, want RUPI00007 granted as a gift", owner.RoomItems)
	}
	if len(empty.RoomItems) == 0 {
		t.Fatal("starter room was not seeded before the grant")
	}
	if !hasRoomItem(empty, "RUPI00008") {
		t.Fatalf("pet owner without room items got no RUPI00008: %+v", empty.RoomItems)
	}
	if len(holder.RoomItems) != 1 || holder.RoomItems[0].Seq != 100001 || holder.RoomItems[0].Cd != "RUPI00007" {
		t.Fatalf("holder changed on the first run: %+v", holder.RoomItems)
	}
	if n := petItemSyncRows(t, d); n != 1 {
		t.Fatalf("audit rows = %d, want 1 (the grant)", n)
	}
}

// TestSyncMiniPetItemsMovesHolders: when a pet's item changes, every holder of the old item gets the new one in its place
// (seq, Paid, room spot and presets kept); a holder who already has the new item keeps the old one.
func TestSyncMiniPetItemsMovesHolders(t *testing.T) {
	d := testutil.UseDatabase(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008"})
	holder := &store.Account{
		Aid:       "8010",
		RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007", Paid: 42}, {Seq: 100002, Cd: "RUCH0011X"}},
		Rooms:     map[string]store.RoomLayout{"LEVEL_1": {Placed: []store.RoomPlaced{{Seq: 100001, Cd: "RUPI00007", X: 3, Y: 4, Dir: "S"}}}},
		Presets:   map[string]store.RoomPreset{"p1": {Layout: store.RoomLayout{Placed: []store.RoomPlaced{{Seq: 100001, Cd: "RUPI00007", X: 1}}}}},
	}
	already := &store.Account{Aid: "8011", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}, {Seq: 100002, Cd: "RUPI0000C"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"mv-holder": holder, "mv-already": already})
	testutil.SetLab(t, "8010", false)
	testutil.SetLab(t, "8011", false)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}

	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI0000C", "PUPE0000H": "RUPI00008"})
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	if got := holder.RoomItems[0]; got.Seq != 100001 || got.Cd != "RUPI0000C" || got.Paid != 42 {
		t.Fatalf("holder item = %+v, want RUPI0000C at seq 100001 with Paid 42", got)
	}
	if got := holder.Rooms["LEVEL_1"].Placed[0]; got.Seq != 100001 || got.Cd != "RUPI0000C" || got.X != 3 || got.Y != 4 || got.Dir != "S" {
		t.Fatalf("placed row = %+v, want RUPI0000C on the same spot", got)
	}
	if got := holder.Presets["p1"].Layout.Placed[0]; got.Cd != "RUPI0000C" || got.X != 1 {
		t.Fatalf("preset row = %+v, want RUPI0000C", got)
	}
	if got := already.RoomItems[0].Cd; got != "RUPI00007" {
		t.Fatalf("holder of both kept %s at seq 100001, want RUPI00007", got)
	}
	if n := petItemSyncRows(t, d); n != 1 {
		t.Fatalf("audit rows = %d, want 1 (the move)", n)
	}
}

// TestSyncMiniPetItemsSwapsTwoPets: when two pets trade items, holders of each item get the other one; a holder of both
// keeps both.
func TestSyncMiniPetItemsSwapsTwoPets(t *testing.T) {
	testutil.UseDatabase(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008"})
	both := &store.Account{Aid: "8020", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}, {Seq: 100002, Cd: "RUPI00008"}}}
	onlyA := &store.Account{Aid: "8021", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"sw-both": both, "sw-only": onlyA})
	testutil.SetLab(t, "8020", false)
	testutil.SetLab(t, "8021", false)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}

	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00008", "PUPE0000H": "RUPI00007"})
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	if both.RoomItems[0] != (store.RoomItem{Seq: 100001, Cd: "RUPI00008"}) || both.RoomItems[1] != (store.RoomItem{Seq: 100002, Cd: "RUPI00007"}) {
		t.Fatalf("holder of both = %+v, want both items swapped in place", both.RoomItems)
	}
	if onlyA.RoomItems[0].Cd != "RUPI00008" {
		t.Fatalf("holder of one = %+v, want RUPI00008", onlyA.RoomItems)
	}
}

// TestSyncMiniPetItemsLostItemLeavesFurniture: a pet that loses its item leaves its holders the old item as plain
// furniture, and the pairing is recorded without an audit row when no account changed.
func TestSyncMiniPetItemsLostItemLeavesFurniture(t *testing.T) {
	d := testutil.UseDatabase(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008"})
	holder := &store.Account{Aid: "8030", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"lost-holder": holder})
	testutil.SetLab(t, "8030", false)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	setPetPairs(t, map[string]string{"PUPE0000H": "RUPI00008"})
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	if holder.RoomItems[0].Cd != "RUPI00007" {
		t.Fatalf("holder item = %+v, want RUPI00007 kept as furniture", holder.RoomItems)
	}
	if got := appliedPairs(t); len(got) != 1 || got["PUPE0000H"] != "RUPI00008" {
		t.Fatalf("recorded pairing = %v, want only PUPE0000H", got)
	}
	if n := petItemSyncRows(t, d); n != 0 {
		t.Fatalf("audit rows = %d, want 0 (no account changed)", n)
	}
}

// TestSyncMiniPetItemsSavesOnlyWhenChanged: a second sync with the same pairing saves nothing (a refusing audit trigger
// would fail any save), and a failed save puts every account back and records nothing.
func TestSyncMiniPetItemsSavesOnlyWhenChanged(t *testing.T) {
	d := testutil.UseDatabase(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007"})
	holder := &store.Account{Aid: "8040", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}},
		Rooms: map[string]store.RoomLayout{"LEVEL_1": {Placed: []store.RoomPlaced{{Seq: 100001, Cd: "RUPI00007", X: 2}}}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"save-holder": holder})
	testutil.SetLab(t, "8040", false)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}

	failPetItemAudit(t, d)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatalf("a second sync with the same pairing saved: %v", err)
	}

	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI0000C"})
	if err := SyncMiniPetItems(); err == nil {
		t.Fatal("a refused save reported success")
	}
	if holder.RoomItems[0].Cd != "RUPI00007" || holder.Rooms["LEVEL_1"].Placed[0].Cd != "RUPI00007" {
		t.Fatalf("holder not restored after the failed save: %+v %+v", holder.RoomItems, holder.Rooms)
	}
	if got := appliedPairs(t); got["PUPE0000G"] != "RUPI00007" {
		t.Fatalf("recorded pairing moved on a failed save: %v", got)
	}
	allowPetItemAudit(t, d)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatalf("retry after the refusal lifted: %v", err)
	}
	if holder.RoomItems[0].Cd != "RUPI0000C" || holder.Rooms["LEVEL_1"].Placed[0].Cd != "RUPI0000C" {
		t.Fatalf("retry did not move the holder: %+v %+v", holder.RoomItems, holder.Rooms)
	}
}

// petItemFixture is the archive the Item names picker sees: PUPE0000G, H and I with their room items (the pairing is
// G = RUPI00007, H = RUPI00008, I = RUPI0000C), RUPI00009 with art and no pet, and RUPI00041 without art.
func petItemFixture(t *testing.T) {
	t.Helper()
	shopFixture(t, map[string][]string{
		"interior/122900007": {"dp.png"},
		"interior/122900008": {"dp.png"},
		"interior/122900009": {"dp.png"},
		"interior/122900012": {"dp.png"},
		"pet/326400016":      {"skeleton.xml", "dp.png", "behavior.xml"},
		"pet/326400017":      {"skeleton.xml", "dp.png", "behavior.xml"},
		"pet/326400018":      {"skeleton.xml", "dp.png", "behavior.xml"},
	})
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007", "PUPE0000H": "RUPI00008", "PUPE0000I": "RUPI0000C"})
	// The startup sync records the pairing the players follow; a publish then moves them from it.
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
}

// TestSetPetItemFreeItemMovesPlayers: a free item (no pet) goes to the pet; the new item is in the Minipet Shop and the
// pet's old item is no longer paired; the players who hold the old item follow.
func TestSetPetItemFreeItemMovesPlayers(t *testing.T) {
	d := testutil.UseDatabase(t)
	petItemFixture(t)
	holder := &store.Account{Aid: "8050", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"set-holder": holder})
	testutil.SetLab(t, "8050", false)

	res, err := SetPetItem("PUPE0000G", "RUPI00009", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != 1 || res.Warning != "" {
		t.Fatalf("result = %+v, want version 1 and no warning", res)
	}
	if len(res.Changes) != 1 || res.Changes[0] != (PetItemChange{Pet: "PUPE0000G", PetName: "Mixed Breed", OldItem: "RUPI00007", Item: "RUPI00009", ItemName: "Mixed Breed"}) {
		t.Fatalf("changes = %+v", res.Changes)
	}
	if item, _ := MiniPetItem("PUPE0000G"); item != "RUPI00009" {
		t.Fatalf("MiniPetItem = %s, want RUPI00009", item)
	}
	if pet, ok := MiniPetOfItem("RUPI00009"); !ok || pet != "PUPE0000G" {
		t.Fatalf("MiniPetOfItem(RUPI00009) = %s %v", pet, ok)
	}
	if _, ok := MiniPetOfItem("RUPI00007"); ok {
		t.Fatal("the old item still places a pet")
	}
	if !hasRoomItem(holder, "RUPI00009") || hasRoomItem(holder, "RUPI00007") {
		t.Fatalf("holder items = %+v, want RUPI00009 in place of RUPI00007", holder.RoomItems)
	}
	if holder.RoomItems[0].Seq != 100001 {
		t.Fatalf("holder seq = %d, want 100001", holder.RoomItems[0].Seq)
	}
	found := false
	for _, mp := range loadCatalog().miniPetPairs() {
		if mp.pet.Code == "PUPE0000G" && mp.item.Code == "RUPI00009" {
			found = true
		}
	}
	if !found {
		t.Fatal("the Minipet Shop does not list PUPE0000G with RUPI00009")
	}
	if n := petItemSyncRows(t, d); n != 1 {
		t.Fatalf("audit rows = %d, want 1 (the move)", n)
	}
	if h := historyLen(t, "pets.json"); h != 1 {
		t.Fatalf("pets.json versions = %d, want 1", h)
	}
}

// TestSetPetItemSwapsWithTheHolder: when the item belongs to another pet, that pet takes the old item.
func TestSetPetItemSwapsWithTheHolder(t *testing.T) {
	testutil.UseDatabase(t)
	petItemFixture(t)
	res, err := SetPetItem("PUPE0000G", "RUPI00008", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 2 || res.Changes[1] != (PetItemChange{Pet: "PUPE0000H", PetName: "Shih Tzu", OldItem: "RUPI00008", Item: "RUPI00007", ItemName: "Shih Tzu"}) {
		t.Fatalf("changes = %+v, want the other pet taking RUPI00007", res.Changes)
	}
	if item, _ := MiniPetItem("PUPE0000H"); item != "RUPI00007" {
		t.Fatalf("PUPE0000H item = %s, want RUPI00007", item)
	}
	if pet, _ := MiniPetOfItem("RUPI00008"); pet != "PUPE0000G" {
		t.Fatalf("RUPI00008 places %s, want PUPE0000G", pet)
	}
}

// TestSetPetItemRemovesTheItemFromAPetWithoutOne: a pet with no item takes one from the pet that had it, and the other
// pet is left with none (it leaves the Minipet Shop, the result says so).
func TestSetPetItemRemovesTheItemFromAPetWithoutOne(t *testing.T) {
	testutil.UseDatabase(t)
	petItemFixture(t)
	setPetPairs(t, map[string]string{"PUPE0000G": "RUPI00007"})
	res, err := SetPetItem("PUPE0000H", "RUPI00007", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 2 || res.Changes[1] != (PetItemChange{Pet: "PUPE0000G", PetName: "Mixed Breed", OldItem: "RUPI00007", Item: ""}) {
		t.Fatalf("changes = %+v, want PUPE0000G left with no item", res.Changes)
	}
	if item, ok := MiniPetItem("PUPE0000G"); ok {
		t.Fatalf("PUPE0000G still has %s", item)
	}
}

// TestSetPetItemRefusesBadInput: an item without art, a code that is not a RUPI room item and a code that is not a pet
// are refused before anything is published; choosing the current item publishes nothing.
func TestSetPetItemRefusesBadInput(t *testing.T) {
	testutil.UseDatabase(t)
	petItemFixture(t)
	cases := []struct{ pet, item string }{
		{"PUPE0000G", "RUPI00041"}, // no art
		{"PUPE0000G", "CUHA0066I"}, // a cosmetic, not a room item
		{"CUHA0066I", "RUPI00009"}, // not a pet
	}
	for _, c := range cases {
		if _, err := SetPetItem(c.pet, c.item, "tester"); !errors.Is(err, store.ErrBadInput) {
			t.Fatalf("SetPetItem(%s, %s) = %v, want ErrBadInput", c.pet, c.item, err)
		}
	}
	if item, _ := MiniPetItem("PUPE0000G"); item != "RUPI00007" {
		t.Fatalf("refused edits changed PUPE0000G to %s", item)
	}
	res, err := SetPetItem("PUPE0000G", "RUPI00007", "tester")
	if err != nil || len(res.Changes) != 0 || res.Version != 0 {
		t.Fatalf("same item = %+v, %v; want a no-op", res, err)
	}
	if h := historyLen(t, "pets.json"); h != 0 {
		t.Fatalf("pets.json versions = %d after no-op edits, want 0", h)
	}
}

// TestSetPetItemPublishFailureChangesNothing: when the publish cannot be written the live pairing and the players stay.
func TestSetPetItemPublishFailureChangesNothing(t *testing.T) {
	testutil.UseDatabase(t)
	petItemFixture(t)
	testutil.FailSaves(t)
	if _, err := SetPetItem("PUPE0000G", "RUPI00009", "tester"); err == nil {
		t.Fatal("SetPetItem succeeded with the database closed")
	}
	if item, _ := MiniPetItem("PUPE0000G"); item != "RUPI00007" {
		t.Fatalf("failed publish changed PUPE0000G to %s", item)
	}
}

// TestSetPetItemWarnsWhenPlayersCannotMove: the publish is live, but its players' move was refused: the result warns, and
// the next sync (the next start) moves them.
func TestSetPetItemWarnsWhenPlayersCannotMove(t *testing.T) {
	d := testutil.UseDatabase(t)
	petItemFixture(t)
	holder := &store.Account{Aid: "8060", RoomItems: []store.RoomItem{{Seq: 100001, Cd: "RUPI00007"}}}
	testutil.InstallAccounts(t, map[string]*store.Account{"warn-holder": holder})
	testutil.SetLab(t, "8060", false)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	failPetItemAudit(t, d)

	res, err := SetPetItem("PUPE0000G", "RUPI00009", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if res.Warning == "" {
		t.Fatal("no warning although the players could not be moved")
	}
	if item, _ := MiniPetItem("PUPE0000G"); item != "RUPI00009" {
		t.Fatalf("the publish is not live: PUPE0000G has %s", item)
	}
	if holder.RoomItems[0].Cd != "RUPI00007" {
		t.Fatalf("holder moved despite the refused save: %+v", holder.RoomItems)
	}
	allowPetItemAudit(t, d)
	if err := SyncMiniPetItems(); err != nil {
		t.Fatal(err)
	}
	if holder.RoomItems[0].Cd != "RUPI00009" {
		t.Fatalf("the next sync did not move the holder: %+v", holder.RoomItems)
	}
}

// hasRoomItem reports whether acc holds code in a room item.
func hasRoomItem(acc *store.Account, code string) bool {
	for _, it := range acc.RoomItems {
		if it.Cd == code {
			return true
		}
	}
	return false
}

// historyLen is the number of stored versions of document name.
func historyLen(t *testing.T, name string) int {
	t.Helper()
	h, err := store.History(name)
	if err != nil {
		t.Fatal(err)
	}
	return len(h)
}
