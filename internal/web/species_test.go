package web

import (
	"net/http"
	"slices"
	"testing"

	"cherry/internal/store"
)

// TestOtherSpeciesItems: a human who bought and wears an animal item (Cherry allowed it until 2026-12-27) is shown without it, with
// the base clothes in its place; a Closet save leaves it out and keeps the rest; its styles skip it; and it still sells back
// at its price, even while the stored outfit names it.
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

	code, out := shopCall(t, http.MethodPost, "/v4/inven/recycle/closet/v2",
		`{"usePurchasePrice":true,"appliedRecycleMultiple":1.0,"recycleItems":[{"invenSeq":2,"itemCode":"CATO000GR","count":1,"price":"150"}]}`)
	if code != 200 || acc.Gems != 250 || slices.Contains(acc.InventoryCodes, "CATO000GR") {
		t.Errorf("sell-back = %d %v, gems %d, owned %v", code, out, acc.Gems, acc.InventoryCodes)
	}

	acc.InventoryCodes = append(acc.InventoryCodes, "CATO000GR")
	rec := decorReq(t, "stok", http.MethodPut, "/v4/avatar/save/v2", `[{"itemCode":"CUON004TV"},{"itemCode":"CATO000GR"}]`)
	if rec.Code != http.StatusOK || !slices.Equal(acc.ItemCodes, []string{"CUON004TV"}) {
		t.Errorf("save = %d %s, stored %v", rec.Code, rec.Body, acc.ItemCodes)
	}
}
