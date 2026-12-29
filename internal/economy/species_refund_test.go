package economy

import (
	"slices"
	"testing"

	"cherry/internal/assets"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestMigrateSpeciesItemsRefundsAndCleans verifies that MigrateSpeciesItems removes every other-species clothing item
// from inventories (and cleans equipped outfits, PaidPrices, DyeColors, StyleSlots and Wishes), refunds normal, animated
// (2.5x) and deal items directly to Gems with ledger lines while paying 0 for GiftPaid gifts and faces, persists cleanly
// to SQLite, and is a no-op on subsequent runs.
func TestMigrateSpeciesItemsRefundsAndCleans(t *testing.T) {
	shopFixture(t, map[string][]string{
		"dress/235000001":  {"dp.png"},                      // CATO00001: normal animal top (150)
		"dress/235100001":  {"dp.png", "235100001.aniproj"}, // CAON00001: animated animal dress (250 * 2.5 = 625)
		"dress/235200001":  {"dp.png"},                      // CAPA00001: normal animal pants (150), bought on deal (105)
		"dress/235300001":  {"dp.png"},                      // CASH00001: animal shoes (120), gifted (-1 -> 0)
		"custom/224400001": {"dp.png"},                      // CUHA00001: human hair (200)
		"dress/225000001":  {"dp.png"},                      // CUTO00001: human top (150)
		"custom/224100001": {"dp.png"},                      // CUEY00001: human eyes (face -> 0)
	})

	human := &store.Account{
		AccessToken:    "htok",
		SessionKey:     "hkey",
		Aid:            "9101",
		Name:           "Human",
		Gender:         "FEMALE",
		Gems:           500,
		ItemCodes:      []string{"CUTO00001", "CATO00001", "CAON00001"},
		InventoryCodes: []string{"CUTO00001", "CATO00001", "CAON00001", "CAPA00001", "CASH00001"},
		PaidPrices:     map[string]int64{"CUTO00001": 105, "CAPA00001": 105, "CASH00001": store.GiftPaid},
		DyeColors: map[string][]store.DyeColor{
			"CUTO00001": {{ColorCode: "#112233"}},
			"CATO00001": {{ColorCode: "#445566"}},
		},
		StyleSlots: []store.StyleSlot{
			{ID: 1, Name: "Mix", Items: []store.StyleItem{{ItemCode: "CUTO00001"}, {ItemCode: "CATO00001"}}},
			{ID: 2, Name: "Clean", Items: []store.StyleItem{{ItemCode: "CUTO00001"}}},
		},
		Wishes: []string{"CATO00001", "CUTO00001"},
	}
	animal := &store.Account{
		AccessToken:    "atok",
		SessionKey:     "akey",
		Aid:            "9102",
		Name:           "Bear",
		Gender:         "ANIMAL",
		Gems:           100,
		ItemCodes:      []string{"CATO00001", "CUHA00001"},
		InventoryCodes: []string{"CATO00001", "CUHA00001", "CUEY00001"},
	}
	giftOnly := &store.Account{
		AccessToken:    "gtok",
		SessionKey:     "gkey",
		Aid:            "9103",
		Name:           "GiftOnly",
		Gender:         "MALE",
		Gems:           50,
		InventoryCodes: []string{"CATO00001", "CUTO00001"},
		PaidPrices:     map[string]int64{"CATO00001": store.GiftPaid},
	}
	clean := &store.Account{
		AccessToken:    "ctok",
		SessionKey:     "ckey",
		Aid:            "9104",
		Name:           "Clean",
		Gender:         "FEMALE",
		Gems:           200,
		ItemCodes:      []string{"CUTO00001"},
		InventoryCodes: []string{"CUTO00001"},
	}
	uncreated := &store.Account{
		AccessToken: "utok",
		SessionKey:  "ukey",
		Aid:         "0",
	}
	testutil.InstallAccounts(t, map[string]*store.Account{
		"htok": human, "atok": animal, "gtok": giftOnly, "ctok": clean, "utok": uncreated,
	})
	testutil.UseDatabase(t)

	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("MigrateSpeciesItems: %v", err)
	}
	if err := store.ReloadAccounts(); err != nil {
		t.Fatalf("ReloadAccounts: %v", err)
	}

	// Human: CATO00001 (150) + CAON00001 (625) + CAPA00001 (105 deal) + CASH00001 (0 gift) = +880 Gems -> 1380.
	store.AccountsMu.Lock()
	h := store.AccountByAidLocked("9101")
	a := store.AccountByAidLocked("9102")
	g := store.AccountByAidLocked("9103")
	c := store.AccountByAidLocked("9104")
	store.AccountsMu.Unlock()

	if h.Gems != 500+150+625+105 {
		t.Errorf("human Gems = %d, want %d", h.Gems, 500+150+625+105)
	}
	if !slices.Equal(h.InventoryCodes, []string{"CUTO00001"}) {
		t.Errorf("human InventoryCodes = %v, want [CUTO00001]", h.InventoryCodes)
	}
	if !slices.Equal(h.ItemCodes, []string{"CUTO00001"}) {
		t.Errorf("human ItemCodes = %v, want [CUTO00001]", h.ItemCodes)
	}
	if len(h.PaidPrices) != 1 || h.PaidPrices["CUTO00001"] != 105 {
		t.Errorf("human PaidPrices = %v, want {CUTO00001: 105}", h.PaidPrices)
	}
	if len(h.DyeColors) != 1 || len(h.DyeColors["CUTO00001"]) != 1 {
		t.Errorf("human DyeColors = %v, want CUTO00001 only", h.DyeColors)
	}
	if len(h.StyleSlots) != 2 || len(h.StyleSlots[0].Items) != 1 || h.StyleSlots[0].Items[0].ItemCode != "CUTO00001" {
		t.Errorf("human StyleSlots = %+v", h.StyleSlots)
	}
	if !slices.Equal(h.Wishes, []string{"CUTO00001"}) {
		t.Errorf("human Wishes = %v, want [CUTO00001]", h.Wishes)
	}

	// Animal: CUHA00001 (200) + CUEY00001 (0 face) = +200 Gems -> 300.
	if a.Gems != 300 || !slices.Equal(a.InventoryCodes, []string{"CATO00001"}) || !slices.Equal(a.ItemCodes, []string{"CATO00001"}) {
		t.Errorf("animal = gems %d inv %v eq %v", a.Gems, a.InventoryCodes, a.ItemCodes)
	}

	// Gift-only: removed with 0 Gems.
	if g.Gems != 50 || !slices.Equal(g.InventoryCodes, []string{"CUTO00001"}) || len(g.PaidPrices) != 0 {
		t.Errorf("giftOnly = gems %d inv %v paid %v", g.Gems, g.InventoryCodes, g.PaidPrices)
	}

	// Clean account untouched.
	if c.Gems != 200 || !slices.Equal(c.InventoryCodes, []string{"CUTO00001"}) {
		t.Errorf("clean = gems %d inv %v", c.Gems, c.InventoryCodes)
	}

	// Ledger: exactly two refund lines (human + animal; giftOnly had 0 Gems).
	lines, err := store.LedgerLines()
	if err != nil {
		t.Fatalf("LedgerLines: %v", err)
	}
	if len(lines) != 2 {
		t.Fatalf("ledger lines = %+v, want 2", lines)
	}
	byAid := map[string]store.LedgerLine{}
	for _, l := range lines {
		byAid[l.Aid] = l
	}
	if l := byAid["9101"]; l.Delta != 880 || l.Reason != "species:refund:4" || l.Currency != "gems" {
		t.Errorf("human ledger = %+v", l)
	}
	if l := byAid["9102"]; l.Delta != 200 || l.Reason != "species:refund:2" || l.Currency != "gems" {
		t.Errorf("animal ledger = %+v", l)
	}

	// Second run is a no-op: does not even touch the database (passes under FailSaves).
	testutil.FailSaves(t)
	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("second MigrateSpeciesItems wrote to DB: %v", err)
	}
}

// TestMigrateSpeciesItemsRollback verifies that a save failure restores every modified account and leaves slices/maps intact.
func TestMigrateSpeciesItemsRollback(t *testing.T) {
	shopFixture(t, map[string][]string{"dress/235000001": {"dp.png"}})
	acc := &store.Account{
		AccessToken:    "rtok",
		SessionKey:     "rkey",
		Aid:            "9201",
		Gender:         "FEMALE",
		Gems:           10,
		ItemCodes:      []string{"CATO00001"},
		InventoryCodes: []string{"CATO00001"},
		PaidPrices:     map[string]int64{"CATO00001": 100},
		DyeColors:      map[string][]store.DyeColor{"CATO00001": {{ColorCode: "#FFFFFF"}}},
		StyleSlots:     []store.StyleSlot{{ID: 1, Items: []store.StyleItem{{ItemCode: "CATO00001"}}}},
		Wishes:         []string{"CATO00001"},
	}
	testutil.InstallAccounts(t, map[string]*store.Account{"rtok": acc})
	testutil.UseDatabase(t)
	testutil.FailSaves(t)

	if err := MigrateSpeciesItems(); err == nil {
		t.Fatal("want save failure")
	}
	if acc.Gems != 10 || !slices.Equal(acc.InventoryCodes, []string{"CATO00001"}) || !slices.Equal(acc.ItemCodes, []string{"CATO00001"}) ||
		acc.PaidPrices["CATO00001"] != 100 || len(acc.DyeColors["CATO00001"]) != 1 ||
		len(acc.StyleSlots[0].Items) != 1 || !slices.Equal(acc.Wishes, []string{"CATO00001"}) {
		t.Fatalf("rollback did not restore account: %+v", acc)
	}
}

// TestMigrateSpeciesItemsSkipsWithoutArchive verifies that without an asset store, no refund runs (avoiding underpaying animated items).
func TestMigrateSpeciesItemsSkipsWithoutArchive(t *testing.T) {
	old := assets.Archive
	assets.Archive = nil
	t.Cleanup(func() { assets.Archive = old })
	acc := &store.Account{AccessToken: "ntok", SessionKey: "nkey", Aid: "9202", Gender: "FEMALE", Gems: 10, InventoryCodes: []string{"CATO00001"}}
	testutil.InstallAccounts(t, map[string]*store.Account{"ntok": acc})
	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("MigrateSpeciesItems: %v", err)
	}
	if acc.Gems != 10 || !slices.Equal(acc.InventoryCodes, []string{"CATO00001"}) {
		t.Fatalf("modified without archive: gems=%d inv=%v", acc.Gems, acc.InventoryCodes)
	}
}

// TestMigrateSpeciesItemsClampsMaxBalance verifies an account near MaxBalance is clamped instead of failing the migration.
func TestMigrateSpeciesItemsClampsMaxBalance(t *testing.T) {
	shopFixture(t, map[string][]string{"dress/235000001": {"dp.png"}})
	acc := &store.Account{
		AccessToken:    "mtok",
		SessionKey:     "mkey",
		Aid:            "9203",
		Gender:         "FEMALE",
		Gems:           store.MaxBalance - 50,
		InventoryCodes: []string{"CATO00001"}, // 150 Gems
	}
	testutil.InstallAccounts(t, map[string]*store.Account{"mtok": acc})
	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("MigrateSpeciesItems: %v", err)
	}
	if acc.Gems != store.MaxBalance || len(acc.InventoryCodes) != 0 {
		t.Fatalf("gems=%d inv=%v", acc.Gems, acc.InventoryCodes)
	}
}

// TestMigrateSpeciesItemsNilInventoryAndMetadataOnly covers an account with nil InventoryCodes (falling back to ItemCodes)
// and an account whose inventory is already clean but whose Wishes/StyleSlots still mention other-species items.
func TestMigrateSpeciesItemsNilInventoryAndMetadataOnly(t *testing.T) {
	shopFixture(t, map[string][]string{"dress/235000001": {"dp.png"}, "dress/225000001": {"dp.png"}})
	nilInv := &store.Account{
		AccessToken: "ltok",
		SessionKey:  "lkey",
		Aid:         "9204",
		Gender:      "FEMALE",
		Gems:        10,
		ItemCodes:   []string{"CATO00001"},
	}
	wishOnly := &store.Account{
		AccessToken:    "wtok",
		SessionKey:     "wkey",
		Aid:            "9205",
		Gender:         "FEMALE",
		Gems:           25,
		InventoryCodes: []string{"CUTO00001"},
		Wishes:         []string{"CATO00001"},
		StyleSlots:     []store.StyleSlot{{ID: 1, Items: []store.StyleItem{{ItemCode: "CATO00001"}}}},
	}
	testutil.InstallAccounts(t, map[string]*store.Account{"ltok": nilInv, "wtok": wishOnly})
	testutil.UseDatabase(t)

	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("MigrateSpeciesItems: %v", err)
	}
	if nilInv.Gems != 160 || nilInv.InventoryCodes == nil || len(nilInv.InventoryCodes) != 0 || len(nilInv.ItemCodes) != 0 {
		t.Fatalf("nilInv = gems %d inv %#v eq %#v", nilInv.Gems, nilInv.InventoryCodes, nilInv.ItemCodes)
	}
	if wishOnly.Gems != 25 || len(wishOnly.Wishes) != 0 || len(wishOnly.StyleSlots[0].Items) != 0 {
		t.Fatalf("wishOnly = gems %d wishes %v slots %+v", wishOnly.Gems, wishOnly.Wishes, wishOnly.StyleSlots)
	}
	lines, err := store.LedgerLines()
	if err != nil || len(lines) != 1 || lines[0].Aid != "9204" || lines[0].Delta != 150 {
		t.Fatalf("ledger lines = %+v, err = %v", lines, err)
	}
	// Second run must be a no-op even when the cleaned account had empty slices.
	testutil.FailSaves(t)
	if err := MigrateSpeciesItems(); err != nil {
		t.Fatalf("second run wrote: %v", err)
	}
}
