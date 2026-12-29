package web

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"cherry/internal/store"
)

// TestOtherSpeciesItems: a human who bought and wears an animal item (Cherry allowed it until 2026-12-29) is shown without it, with
// the base clothes in its place. The Closet, the styles and the wish list leave it out, the Closet without renumbering the
// rest; a save drops it from the outfit; and it stays owned (owner: hidden, not refunded, nothing deleted).
func TestOtherSpeciesItems(t *testing.T) {
	acc := shopSetup(t, 100, 0)
	writeThumbItem(t, thumbFixtureRoot, "dress", "235000603", "a.png", []byte("x")) // CATO000GR
	acc.InventoryCodes = []string{"CUHA00001", "CATO000GR", "CUON004TV"}
	acc.ItemCodes = []string{"CATO000GR"}
	acc.StyleSlots = []store.StyleSlot{{ID: 1, Items: []store.StyleItem{{ItemCode: "CATO000GR"}, {ItemCode: "CUON004TV"}}}}

	shown := func() []string {
		info, _ := store.AccountByAvatarID("9501")
		return info.ItemCodes
	}
	if got := shown(); slices.Contains(got, "CATO000GR") || !slices.Contains(got, "CUTO0011X") {
		t.Errorf("shown = %v, want the base top instead of the animal top", got)
	}
	if got := shopItems(t, "/v4/shop/fashion/itemlist/ATOPS"); len(got) != 0 {
		t.Errorf("a human's animal tab = %v", codesOf(got))
	}
	var detail stylingDetail
	stylingResult(t, decorReq(t, "stok", http.MethodGet, "/v4/style/slot/detail/1", ""), &detail)
	if items := detail.Detail.StyleSlotItems; len(items) != 1 || items[0].ItemCode != "CUON004TV" {
		t.Errorf("style = %+v", items)
	}

	acc.Wishes = []string{"CATO000GR", "CUON004TV"}
	if got := wishesOf("9501"); !slices.Equal(got, []string{"CUON004TV"}) {
		t.Errorf("wish list = %v", got)
	}

	closet := func() map[string]string { // code -> invenSeq
		var body struct{ Result closetItemsResult }
		rec := decorReq(t, "stok", http.MethodPost, "/v4/inven/closet/items/all", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		seqs := map[string]string{}
		for _, it := range body.Result.InventoryList {
			seqs[it.ItemCode] = it.InvenSeq
		}
		return seqs
	}
	serials := store.ItemSerials(store.ClosetOrder(acc.InventoryCodes))
	want := map[string]string{"CUHA00001": serials["CUHA00001"], "CUON004TV": serials["CUON004TV"]}
	if got := closet(); !maps.Equal(got, want) {
		t.Errorf("a human's closet = %v, want %v", got, want)
	}
	acc.Gender = "ANIMAL"
	if got := closet(); len(got) != 1 || got["CATO000GR"] != serials["CATO000GR"] {
		t.Errorf("an animal's closet = %v, want CATO000GR only", got)
	}
	acc.Gender = "FEMALE"

	rec := decorReq(t, "stok", http.MethodPut, "/v4/avatar/save/v2", `[{"itemCode":"CUON004TV"},{"itemCode":"CATO000GR"}]`)
	if rec.Code != http.StatusOK || !slices.Equal(acc.ItemCodes, []string{"CUON004TV"}) {
		t.Errorf("save = %d %s, stored %v", rec.Code, rec.Body, acc.ItemCodes)
	}
	if !slices.Contains(acc.InventoryCodes, "CATO000GR") {
		t.Errorf("owned = %v, want the hidden item kept", acc.InventoryCodes)
	}
}
