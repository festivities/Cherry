package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// wornSetup adds a friend to shopSetup's shopper: she wears a shop top, an animated one-piece the shopper owns, a face and
// the base shoes.
func wornSetup(t *testing.T) (viewer, friend *store.Account) {
	t.Helper()
	viewer = shopSetup(t, 400, 0)
	viewer.InventoryCodes = append(viewer.InventoryCodes, "CUON004TV")
	friend = &store.Account{Aid: "9502", Name: "Friend", Gender: "FEMALE", Skin: "007",
		ItemCodes: []string{"CUTO00001", "CUON004TV", "CUEY000K3", "CUSH0009Q"}, InventoryCodes: []string{"CUTO00001", "CUON004TV", "CUEY000K3"},
		DyeColors: map[string][]store.DyeColor{"CUTO00001": {{ColorCode: "#112233"}}},
		StyleSlots: []store.StyleSlot{
			{ID: 1, Name: "private name", Bookmark: true, Items: []store.StyleItem{{ItemCode: "CUTO00001"}, {ItemCode: "CUPA000LO"}}},
			{ID: 2, Name: "second", Items: []store.StyleItem{{ItemCode: "CUON004TV"}}},
		}, StyleNextID: 2}
	installSocialTestAccounts(t, map[string]*store.Account{"stok": viewer, "ftok": friend})
	testutil.SetLab(t, "9502", false)
	return viewer, friend
}

func wornRows(t *testing.T, target string) []map[string]any {
	t.Helper()
	rec := decorReq(t, "stok", http.MethodGet, target, "")
	var rows []map[string]any
	stylingResult(t, rec, &rows)
	return rows
}

func rowCodes(rows []map[string]any) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r["itemCode"].(string))
	}
	return out
}

// TestWornItems: the "Worn items" list shows what the other avatar wears, without the base clothes; what the shops sell can be
// bought with the body the client sends, and is then owned.
func TestWornItems(t *testing.T) {
	viewer, _ := wornSetup(t)
	const target = "/v4/avatar/wearitem/9502/en"
	rows := wornRows(t, target)
	if got := rowCodes(rows); !slices.Equal(got, []string{"CUTO00001", "CUON004TV", "CUEY000K3"}) {
		t.Fatalf("worn = %v", got)
	}
	top, dress, eye := rows[0], rows[1], rows[2]
	if top["selling"] != true || top["existInven"] != false || top["display"] != true || top["soldout"] != false ||
		top["paymentType"] != "GEM" || top["price"] != 150.0 || top["discountedPrice"] != 105.0 || top["discount"] != true ||
		top["itemId"] != 225000001.0 || top["name"] == "" || top["dyeType"] != 0.0 {
		t.Errorf("top = %v", top)
	}
	if dress["existInven"] != true || dress["grade"] != "R" || dress["specialEffects"] != "ANIMATION" {
		t.Errorf("owned one-piece = %v", dress)
	}
	if eye["selling"] != false || eye["existInven"] != false {
		t.Errorf("face = %v, want it listed but not for sale here", eye)
	}
	// ReqFollowFashionBuy 0x1be3bd8: the price is a string, itemType and cpId come from the row.
	code, out := shopCall(t, http.MethodPost, "/v4/purchase/dress/buy", fmt.Sprintf(`{"brandShopId":"","brandShopNo":"","coinUnit":"GEM",`+
		`"cpId":"","deviceType":"ANDROID","itemType":%q,"items":[{"itemCode":"CUTO00001","price":"%.0f"}],"language":"en"}`+"\x00", top["itemType"], top["discountedPrice"]))
	if code != 200 || viewer.Gems != 295 {
		t.Fatalf("buy = %d %v, gems %d", code, out, viewer.Gems)
	}
	if top = wornRows(t, target)[0]; top["existInven"] != true {
		t.Errorf("bought top = %v, want existInven", top)
	}

	viewer.Gender = "ANIMAL" // cannot wear a human face or hair, may wear the rest: as handleShopBuy
	if rows = wornRows(t, target); rows[0]["selling"] != true {
		t.Errorf("animal viewer: top = %v", rows[0])
	}
	for _, c := range []struct {
		method, target string
	}{{http.MethodPost, target}, {http.MethodGet, "/v4/avatar/wearitem/x/en"}, {http.MethodGet, "/v4/avatar/wearitem/9502"}} {
		if rec := decorReq(t, "stok", c.method, c.target, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", c.method, c.target, rec.Code)
		}
	}
	if got := wornRows(t, "/v4/avatar/wearitem/"+store.FriendAID+"/zh_ch"); len(got) == 0 {
		t.Error("the synthetic Friend wears nothing")
	}
	if got := wornRows(t, "/v4/avatar/wearitem/999999/en"); len(got) != 0 {
		t.Errorf("unknown avatar = %v", got)
	}
}

// TestWornItemGacha: an item in the gacha names it; "none" is an error status, never a 200 without gachaId.
func TestWornItemGacha(t *testing.T) {
	wornSetup(t)
	const target = "/v4/avatar/wearitem/checkgacha?language=en&itemNo="
	var got struct{ GachaID int64 }
	stylingResult(t, decorReq(t, "stok", http.MethodPost, target+"225000001", "null"), &got)
	if got.GachaID == 0 {
		t.Error("the top is in the gacha pool, but no gacha was named")
	}
	for _, no := range []string{"224200723", "0", "-5", "x"} {
		if rec := decorReq(t, "stok", http.MethodPost, target+no, "null"); rec.Code != http.StatusBadRequest {
			t.Errorf("itemNo=%s = %d %s, want 400", no, rec.Code, rec.Body)
		}
	}
}

type magazineReply struct {
	EditableYn, WearItemViewableYn           bool
	MagazineAvatarGender, MagazineAvatarSkin string
	BasicFaceList                            []struct{ ItemCode string }
	StyleSlotResponses                       []stylingSlot
}

func magazine(t *testing.T, token string) (m magazineReply) {
	t.Helper()
	stylingResult(t, decorReq(t, token, http.MethodGet, "/v4/style/magazine/list/9502", ""), &m)
	return m
}

// TestStyleMagazine: the owner registers styles, visitors see them without their names, and only them.
func TestStyleMagazine(t *testing.T) {
	_, friend := wornSetup(t)
	save := func(token, body string) int {
		return decorReq(t, token, http.MethodPost, "/v4/style/magazine/save", body+"\x00").Code
	}
	items := func(slot string) int {
		return decorReq(t, "stok", http.MethodGet, "/v4/style/magazine/wearitem/9502/"+slot, "").Code
	}
	if m := magazine(t, "stok"); m.EditableYn || len(m.StyleSlotResponses) != 0 {
		t.Fatalf("visitor, nothing registered = %+v", m)
	}
	if m := magazine(t, "ftok"); !m.EditableYn {
		t.Fatalf("owner cannot edit: %+v", m)
	}
	if items("1") != http.StatusNotFound {
		t.Error("an unregistered style shows its items")
	}
	if code := save("ftok", "[1]"); code != http.StatusOK {
		t.Fatalf("save = %d", code)
	}
	m := magazine(t, "stok")
	if m.EditableYn || !m.WearItemViewableYn || m.MagazineAvatarGender != "FEMALE" || m.MagazineAvatarSkin != "007" ||
		len(m.BasicFaceList) != 1 || m.BasicFaceList[0].ItemCode != "CUEY000K3" || len(m.StyleSlotResponses) != 1 {
		t.Fatalf("visitor = %+v", m)
	}
	if s := m.StyleSlotResponses[0]; s.SlotID != 1 || s.StyleName != "" || s.BookmarkYn || len(s.StyleSlotItems) != 2 || s.StyleSlotItems[0].DyeType != 2 {
		t.Errorf("style = %+v, want slot 1 dyed, without name and bookmark", s)
	}
	if got := rowCodes(wornRows(t, "/v4/style/magazine/wearitem/9502/1")); !slices.Equal(got, []string{"CUTO00001"}) {
		t.Errorf("style items = %v", got)
	}
	// Editing the style keeps it registered, and its name and bookmark stay the owner's.
	rec := decorReq(t, "ftok", http.MethodPost, "/v4/style/slot/modify", `{"slotId":1,"styleName":"new","items":[{"itemCode":"CUON004TV"}]}`+"\x00")
	if s := friend.StyleSlots[0]; rec.Code != http.StatusOK || !s.Magazine || !s.Bookmark || s.Name != "new" || s.Items[0].ItemCode != "CUON004TV" {
		t.Errorf("modify = %d, slot %+v", rec.Code, s)
	}
	for body, want := range map[string]int{"[1,99]": 400, `{"a":1}`: 400, "[" + strings.Repeat("1,", 100) + "1]": 400} {
		if code := save("ftok", body); code != want {
			t.Errorf("save %.20s = %d, want %d", body, code, want)
		}
	}
	if code := save("", "[1]"); code != http.StatusNotFound {
		t.Errorf("save without a session = %d", code)
	}
	if m = magazine(t, "stok"); len(m.StyleSlotResponses) != 1 {
		t.Errorf("a refused save changed the magazine: %+v", m)
	}
	// The save is the whole choice; the client sends null for none.
	if code := save("ftok", "[2]"); code != http.StatusOK || magazine(t, "stok").StyleSlotResponses[0].SlotID != 2 {
		t.Errorf("second save = %d", code)
	}
	if code := save("ftok", "null"); code != http.StatusOK || len(magazine(t, "stok").StyleSlotResponses) != 0 {
		t.Errorf("clearing save = %d", code)
	}
}

// TestStyleMagazineSaveFailure: a failed save leaves the magazine as it was.
func TestStyleMagazineSaveFailure(t *testing.T) {
	_, friend := wornSetup(t)
	testutil.FailSaves(t)
	if rec := decorReq(t, "ftok", http.MethodPost, "/v4/style/magazine/save", "[1]"); rec.Code != http.StatusInternalServerError || friend.StyleSlots[0].Magazine {
		t.Fatalf("status %d, slot %+v", rec.Code, friend.StyleSlots[0])
	}
}
