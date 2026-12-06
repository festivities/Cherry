package economy

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestCircleSkinsDataAndArt: data/circle.json ships 12 original Circle rooms (1 default Cozy Library + 11 purchasable),
// ReferencedCirclePacks lists all 12 circle/*.mworldpack files, and every skin's thumbnail and preview exist in the
// original archive and are served by HandleCircleArt at /cherry/circle/<basename>.
func TestCircleSkinsDataAndArt(t *testing.T) {
	d := ActiveCircleData()
	if d.Room.Map != "1804191437" || d.Room.MapSize != 40 {
		t.Fatalf("default room = %+v, want Cozy Library 1804191437 (40x40)", d.Room)
	}
	if len(d.Skins) != 12 {
		t.Fatalf("skins = %d, want 12", len(d.Skins))
	}
	packs := ReferencedCirclePacks()
	if len(packs) != 12 {
		t.Fatalf("ReferencedCirclePacks = %d (%v), want 12", len(packs), packs)
	}
	for _, s := range d.Skins {
		wantPack := "circle/" + s.Map + ".mworldpack"
		if !slices.Contains(packs, wantPack) {
			t.Errorf("ReferencedCirclePacks missing %s for skin %s", wantPack, s.Code)
		}
	}

	testutil.RequireArchive(t)
	for _, s := range d.Skins {
		for _, art := range []string{s.Thumb, s.Preview} {
			if _, err := fs.Stat(circleArtFS, art); err != nil {
				t.Errorf("%s (%s): %v", s.Code, art, err)
			}
			req := httptest.NewRequest(http.MethodGet, "/cherry/circle/"+path.Base(art), nil)
			rec := httptest.NewRecorder()
			HandleCircleArt(rec, req)
			if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Errorf("GET /cherry/circle/%s: status=%d len=%d", path.Base(art), rec.Code, rec.Body.Len())
			}
		}
	}
}

// TestCircleSkinDataValidation: checkCircleSkins refuses invalid codes, duplicates, bad sizes, bad art paths,
// duplicate art basenames, missing/multiple defaults, default map mismatch and zero-priced purchasable skins.
func TestCircleSkinDataValidation(t *testing.T) {
	base := string(data.CircleJSON)
	for _, tc := range []struct{ name, old, new, want string }{
		{"bad code", `"code": "circle_skin_school"`, `"code": "bad code"`, "code must be"},
		{"duplicate code", `"code": "circle_skin_school"`, `"code": "circle_skin_default"`, "used twice"},
		{"blank name", `"name": "Classroom"`, `"name": "  "`, "name must not be empty"},
		{"bad size_type", `"size_type": 2`, `"size_type": 4`, "size_type"},
		{"bad thumb path", `"thumb": "cache/circleskin/circle_item_image_0/circle_roomskin_3.png"`, `"thumb": "cache/other/circle_roomskin_3.png"`, "thumb and preview"},
		{"duplicate basename", `"thumb": "cache/circleskin/circle_item_image_0/circle_roomskin_3.png"`, `"thumb": "cache/circleskin/circle_item_image_0/circle_roomskin_1.png"`, "listed twice"},
		{"no default", `"price_gems": 0, "gain_point": 0, "default": true`, `"price_gems": 5000, "gain_point": 0`, "exactly one default"},
		{"two defaults", `"code": "circle_skin_school",`, `"code": "circle_skin_school", "default": true,`, "default skin map"},
		{"zero price on purchasable", `"code": "circle_skin_school", "name": "Classroom", "map": "1804191452", "map_size": 40, "spawn": {"x": 26, "y": 14}, "size_type": 1, "thumb": "cache/circleskin/circle_item_image_0/circle_roomskin_3.png", "preview": "cache/circleskin/circle_item_image_0/circle_roomskin_dp_3.png", "price_gems": 5000,`, `"code": "circle_skin_school", "name": "Classroom", "map": "1804191452", "map_size": 40, "spawn": {"x": 26, "y": 14}, "size_type": 1, "thumb": "cache/circleskin/circle_item_image_0/circle_roomskin_3.png", "preview": "cache/circleskin/circle_item_image_0/circle_roomskin_dp_3.png", "price_gems": 0,`, "price_gems must be at least 1"},
	} {
		raw := strings.Replace(base, tc.old, tc.new, 1)
		if raw == base {
			t.Fatalf("%s: pattern not found in data/circle.json", tc.name)
		}
		if _, err := opdata.Decode([]byte(raw), checkCircleData); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want mentioning %q", tc.name, err, tc.want)
		}
	}
}

// TestCircleSkinBuyAndApplyRules: any member may buy a skin with Gems (+GainPoint Circle points to the current
// season); only the leader may apply/switch the active room skin; refusals return the client's specific codes; state
// persists across a database reload.
func TestCircleSkinBuyAndApplyRules(t *testing.T) {
	circFixture(t, map[string]int64{"1101": 10000, "1102": 10000, "1103": 12000, "1106": 20000})
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)

	c, err := CreateCircle("ctok-1101", circValidCreate("Skin Club"), now)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, aid := range []string{"1102", "1103"} {
		if err := circleJoin("ctok-"+aid, c.ID, now); err != nil {
			t.Fatalf("join %s: %v", aid, err)
		}
	}
	if _, err := CircleChangeAuth("1101", c.ID, []string{"1102"}, true); err != nil {
		t.Fatalf("promote vice: %v", err)
	}

	// Default active room is Cozy Library, and inventory starts with only the default skin in use.
	room, active, ok := CircleActiveRoom(c.ID)
	if !ok || room.Map != "1804191437" || active.Code != "circle_skin_default" || !active.InUse {
		t.Fatalf("initial active = %+v / %+v (%v)", room, active, ok)
	}
	inv, err := CircleSkinInvenList("1103")
	if err != nil || len(inv) != 1 || inv[0].Code != "circle_skin_default" || !inv[0].InUse {
		t.Fatalf("initial inven = %+v, err=%v", inv, err)
	}
	shop, err := CircleSkinShopList("1103")
	if err != nil || len(shop) != 11 {
		t.Fatalf("initial shop len=%d err=%v", len(shop), err)
	}
	for _, row := range shop {
		if row.Owned {
			t.Fatalf("unexpected owned skin %s before purchase", row.Code)
		}
	}

	// Stranger cannot list or buy.
	if _, err := CircleSkinShopList("1106"); err == nil {
		t.Fatal("stranger listed skin shop")
	}
	if _, err := BuyCircleSkin("1106", "circle_skin_school", "GEM", CircleCpID, 5000, now); err == nil {
		t.Fatal("stranger bought skin")
	}

	// Foreign cpId, non-GEM unit, wrong price, unknown/default code are refused cleanly.
	if _, err := BuyCircleSkin("1103", "circle_skin_school", "GEM", "cp-real", 5000, now); err == nil || CircleErrorCode(err) != circleErrBadRequest {
		t.Fatalf("foreign cpId err = %v", err)
	}
	if _, err := BuyCircleSkin("1103", "circle_skin_school", "CASH", CircleCpID, 5000, now); err == nil || CircleErrorCode(err) != circleErrBadRequest {
		t.Fatalf("CASH unit err = %v", err)
	}
	if _, err := BuyCircleSkin("1103", "circle_skin_school", "GEM", CircleCpID, 1234, now); err == nil || CircleErrorCode(err) != CircleSkinErrUpdated {
		t.Fatalf("wrong price err = %v, want %d", err, CircleSkinErrUpdated)
	}
	if _, err := BuyCircleSkin("1103", "circle_skin_default", "GEM", CircleCpID, 0, now); err == nil || CircleErrorCode(err) != CircleSkinErrUpdated {
		t.Fatalf("buy default err = %v, want %d", err, CircleSkinErrUpdated)
	}
	if _, err := BuyCircleSkin("1103", "no_such_skin", "GEM", CircleCpID, 5000, now); err == nil || CircleErrorCode(err) != CircleSkinErrUpdated {
		t.Fatalf("buy unknown err = %v, want %d", err, CircleSkinErrUpdated)
	}

	// Regular member 1103 buys Classroom (5,000 Gems, +50 Circle points).
	res, err := BuyCircleSkin("1103", "circle_skin_school", "GEM", CircleCpID, 5000, now)
	if err != nil {
		t.Fatalf("member buy failed: %v", err)
	}
	if res.CircleID != c.ID || res.Balance != 7000 || res.GainPoint != 50 {
		t.Fatalf("buy result = %+v, want circle=%d balance=7000 gainPoint=50", res, c.ID)
	}
	if g := gemsOf(t, "1103"); g != 7000 {
		t.Fatalf("1103 gems = %d, want 7000", g)
	}
	if pt := CirclePointInfoOf("1101", now); pt.CurrentCirclePoint != 50 {
		t.Fatalf("circle points after skin buy = %d, want 50", pt.CurrentCirclePoint)
	}

	// Buying the same skin again returns CircleSkinErrAlreadyOwned (524290) without debiting Gems.
	if _, err := BuyCircleSkin("1101", "circle_skin_school", "GEM", CircleCpID, 5000, now); CircleErrorCode(err) != CircleSkinErrAlreadyOwned {
		t.Fatalf("duplicate buy err = %v, want code %d", err, CircleSkinErrAlreadyOwned)
	}
	if g := gemsOf(t, "1101"); g != 5000 { // 10000 - 5000 creation cost
		t.Fatalf("1101 gems changed on refused duplicate buy: %d", g)
	}

	// Buying a 10,000 Gem M room when short on Gems (1103 has 7,000) fails without mutating owned skins.
	if _, err := BuyCircleSkin("1103", "circle_skin_mazeland", "GEM", CircleCpID, 10000, now); !isRefusal(err, circleErrNoGems) {
		t.Fatalf("short gems err = %v, want circleErrNoGems", err)
	}

	// Shop now marks Classroom as Owned; inventory lists Default (in use) + Classroom (not in use).
	shop, err = CircleSkinShopList("1101")
	if err != nil {
		t.Fatal(err)
	}
	var schoolOwned bool
	for _, row := range shop {
		if row.Code == "circle_skin_school" {
			schoolOwned = row.Owned
		}
	}
	if !schoolOwned {
		t.Fatal("shop did not mark circle_skin_school as owned")
	}

	// Member and vice cannot apply; leader cannot apply an unowned skin.
	if _, _, _, err := ApplyCircleSkin("1103", "circle_skin_school", now); !isRefusal(err, circleErrRights) {
		t.Fatalf("member apply err = %v, want circleErrRights", err)
	}
	if _, _, _, err := ApplyCircleSkin("1102", "circle_skin_school", now); !isRefusal(err, circleErrRights) {
		t.Fatalf("vice apply err = %v, want circleErrRights", err)
	}
	if _, _, _, err := ApplyCircleSkin("1101", "circle_skin_mazeland", now); !isRefusal(err, circleErrBadRequest) {
		t.Fatalf("apply unowned err = %v, want circleErrBadRequest", err)
	}

	// Leader applies Classroom.
	cid, newRoom, applied, err := ApplyCircleSkin("1101", "circle_skin_school", now)
	if err != nil {
		t.Fatalf("leader apply: %v", err)
	}
	if cid != c.ID || newRoom.Map != "1804191452" || applied.Code != "circle_skin_school" || !applied.InUse {
		t.Fatalf("applied = cid=%d room=%+v skin=%+v", cid, newRoom, applied)
	}

	// Reload the circle book from SQLite to prove OwnedSkins and ActiveSkin survive restart.
	store.ResetCircles()
	if err := store.ReloadStores(); err != nil {
		t.Fatalf("ReloadStores: %v", err)
	}
	room, active, ok = CircleActiveRoom(c.ID)
	if !ok || room.Map != "1804191452" || active.Code != "circle_skin_school" || !active.InUse {
		t.Fatalf("after reload active = %+v / %+v (%v)", room, active, ok)
	}
	inv, err = CircleSkinInvenList("1101")
	if err != nil || len(inv) != 2 || inv[0].InUse || !inv[1].InUse || inv[1].Code != "circle_skin_school" {
		t.Fatalf("after reload inven = %+v, err=%v", inv, err)
	}

	// Leader can switch back to the default Cozy Library skin.
	if _, backRoom, backSkin, err := ApplyCircleSkin("1101", "circle_skin_default", now); err != nil || backRoom.Map != "1804191437" || backSkin.Code != "circle_skin_default" {
		t.Fatalf("switch back to default = room=%+v skin=%+v err=%v", backRoom, backSkin, err)
	}
}
