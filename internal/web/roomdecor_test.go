package web

import (
	"bytes"
	"cherry/internal/testutil"
	"encoding/json"
	"fmt"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cherry/internal/room"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

func decorReq(t *testing.T, token, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	}
	rec := httptest.NewRecorder()
	NewMux().ServeHTTP(rec, req)
	return rec
}

func decorSetup(t *testing.T) *store.Account {
	t.Helper()
	acc := &store.Account{Aid: "9101", Name: "Decor"}
	installSocialTestAccounts(t, map[string]*store.Account{"dtok": acc})
	return acc
}

// seqOf returns the seq of the owned copy of cd (fatal if absent).
func seqOf(t *testing.T, acc *store.Account, cd string) int64 {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	for _, it := range acc.RoomItems {
		if it.Cd == cd {
			return it.Seq
		}
	}
	t.Fatalf("no owned %s", cd)
	return 0
}

func decorRoomInfo(t *testing.T, path, token string) map[string]any {
	t.Helper()
	rec := decorReq(t, token, http.MethodGet, path, "")
	var b struct {
		Result struct {
			RoomInfo map[string]any `json:"roomInfo"`
		} `json:"result"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &b) != nil {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	return b.Result.RoomInfo
}

func rowJSON(seq int64, cd string, x, y, z int, dir string) string {
	return fmt.Sprintf(`{"x":%d,"y":%d,"z":%d,"direction":%q,"seq":%d,"cd":%q}`, x, y, z, dir, seq, cd)
}

func saveRoom(t *testing.T, body string) string {
	t.Helper()
	rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/save/new", body+"\x00")
	if rec.Code != 200 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestRoomShowcaseSeedAndInventory(t *testing.T) {
	acc := decorSetup(t)
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all?isFull=false&usePurchasePrice=true", "")
	var b struct {
		Result []map[string]any `json:"result"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &b) != nil || len(b.Result) != len(room.RoomShowcaseCodes) {
		t.Fatalf("inventory = %d %s", rec.Code, rec.Body.String())
	}
	first := b.Result[0]
	if first["seq"] != "100000" || first["cd"] != "RUWA000HR" || first["grade"] != "N" || first["categoryCode"] != "UWLPP" ||
		first["price"] != float64(100) || first["newArrival"] != false || first["specialEffects"] != "" {
		t.Fatalf("row shape = %v", first)
	}
	cats := map[string]string{}
	for _, r := range b.Result {
		cats[r["cd"].(string)] = r["categoryCode"].(string)
	}
	if cats["RUTI000EW"] != "UFLOR" || cats["RUCH0011X"] != "UCHAIR" || cats["RUTD003K2"] != "UFLDC" {
		t.Fatalf("categories = %v", cats)
	}
	store.AccountsMu.Lock()
	lay := acc.Rooms[room.DefaultLevel]
	next := acc.NextRoomSeq
	invCodes := len(acc.InventoryCodes)
	store.AccountsMu.Unlock()
	if lay.Floor.Cd != "RUTI000EW" || lay.Floor.Seq != seqOf(t, acc, "RUTI000EW") || lay.Wall.Cd != "RUWA000HR" || lay.Wall.Seq != 100000 || next != 100056 || len(lay.Placed) != 2 || invCodes != 0 {
		t.Fatalf("layout = %+v next=%d inv=%d", lay, next, invCodes)
	}
	if rec := decorReq(t, "", http.MethodGet, "/v4/inven/interior/items/all", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("anonymous inventory = %d", rec.Code)
	}
	// second request must not reseed
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	store.AccountsMu.Lock()
	n := len(acc.RoomItems)
	store.AccountsMu.Unlock()
	if n != len(room.RoomShowcaseCodes) {
		t.Fatalf("reseeded: %d", n)
	}
}

func TestRoomDivideFloor(t *testing.T) {
	acc := decorSetup(t)
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/inven/use/list/interior/dividefloor", "")
	var b struct {
		Result [][]string `json:"result"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &b) != nil || len(b.Result) != room.RoomPartyFloors || len(b.Result[0]) != 4 || len(b.Result[1]) != 0 { // floor, wall, default door + diary
		t.Fatalf("dividefloor = %d %s", rec.Code, rec.Body.String())
	}
	chair := seqOf(t, acc, "RUCH0011X")
	saveRoom(t, `{"additionItems":[`+rowJSON(chair, "RUCH0011X", 3, 4, 0, "FR")+`],"groundLevel":"LEVEL_1"}`)
	rec = decorReq(t, "dtok", http.MethodGet, "/v4/inven/use/list/interior/dividefloor", "")
	if !strings.Contains(rec.Body.String(), fmt.Sprintf(`"%d"`, chair)) || !strings.Contains(rec.Body.String(), `"100000"`) {
		t.Fatalf("dividefloor after place = %s", rec.Body.String())
	}
}

func TestRoomSaveFlow(t *testing.T) {
	acc := decorSetup(t)
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	chair, td, wd := seqOf(t, acc, "RUCH0011X"), seqOf(t, acc, "RUTD003K2"), seqOf(t, acc, "RUWD0000S")
	add := `{"additionItems":[` + rowJSON(chair, "RUCH0011X", 3, 4, 0, "FR") + `,` + rowJSON(td, "RUTD003K2", 5, 5, 0, "BL") + `,` + rowJSON(wd, "RUWD0000S", 0, 2, 7, "BR") + `],"groundLevel":"LEVEL_1"}`
	if got := saveRoom(t, add); got != `{"result":true}` {
		t.Fatalf("add = %s", got)
	}
	info := decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok")
	item, floorItem, wallItem := info["item"].([]any), info["floorItem"].([]any), info["wallItem"].([]any)
	if len(item) != 2 || len(floorItem) != 1 || len(wallItem) != 2 { // + default diary (item) and door (wallItem)
		t.Fatalf("split = %v", info)
	}
	row := item[1].(map[string]any)
	if row["seq"] != fmt.Sprint(chair) || row["cd"] != "RUCH0011X" || row["direction"] != "FR" || row["x"] != float64(3) {
		t.Fatalf("item row = %v", row)
	}
	if wr := wallItem[1].(map[string]any); wr["z"] != float64(7) || wr["y"] != float64(2) || floorItem[0].(map[string]any)["cd"] != "RUTD003K2" {
		t.Fatalf("wall/floor rows = %v %v", wallItem, floorItem)
	}
	// guest view via enter/<aid>
	if g := decorRoomInfo(t, "/v4/room/enter/9101/LEVEL_1", ""); len(g["item"].([]any)) != 2 {
		t.Fatalf("enter view = %v", g)
	}
	// move chair, delete td
	mod := `{"modifiedItems":[` + rowJSON(chair, "RUCH0011X", 6, 6, 0, "FL") + `],"deleteItems":[` + fmt.Sprint(td) + `],"groundLevel":"LEVEL_1"}`
	if got := saveRoom(t, mod); got != `{"result":true}` {
		t.Fatalf("mod = %s", got)
	}
	info = decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok")
	row = info["item"].([]any)[1].(map[string]any)
	if row["x"] != float64(6) || row["direction"] != "FL" || len(info["floorItem"].([]any)) != 0 {
		t.Fatalf("after move = %v", info)
	}
	// wall + floor swap; old serials in deleteItems are not furniture deletes
	oldFloor, oldWall := seqOf(t, acc, "RUTI000EW"), seqOf(t, acc, "RUWA000HR")
	newFloor, newWall := seqOf(t, acc, "RUTI0007H"), seqOf(t, acc, "RUWA000IC")
	swap := fmt.Sprintf(`{"deleteItems":[%d,%d],"additionItems":[%s,%s],"groundLevel":"LEVEL_1"}`, oldFloor, oldWall,
		fmt.Sprintf(`{"seq":%d,"cd":"RUTI0007H"}`, newFloor), fmt.Sprintf(`{"seq":%d,"cd":"RUWA000IC"}`, newWall)) // native bare tile rows
	if got := saveRoom(t, swap); got != `{"result":true}` {
		t.Fatalf("swap = %s", got)
	}
	info = decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok")
	if info["floor"].(map[string]any)["cd"] != "RUTI0007H" || info["wall"].(map[string]any)["seq"] != fmt.Sprint(newWall) || len(info["item"].([]any)) != 2 {
		t.Fatalf("after swap = %v", info)
	}
}

func TestRoomSaveRejectsWithoutMutation(t *testing.T) {
	acc := decorSetup(t)
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	chair, chair2 := seqOf(t, acc, "RUCH0011X"), seqOf(t, acc, "RUCH0011Y")
	saveRoom(t, `{"additionItems":[`+rowJSON(chair, "RUCH0011X", 1, 1, 0, "FR")+`],"groundLevel":"LEVEL_1"}`)
	snap := func() string {
		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		b, _ := json.Marshal(acc.Rooms)
		return string(b)
	}
	before := snap()
	good := rowJSON(chair2, "RUCH0011Y", 2, 2, 0, "FR")
	for name, body := range map[string]string{
		"unowned seq":     `{"additionItems":[` + rowJSON(5, "RUCH0011Y", 2, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"cd mismatch":     `{"additionItems":[` + rowJSON(chair2, "RUCH0011X", 2, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"double place":    `{"additionItems":[` + rowJSON(chair, "RUCH0011X", 2, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"dup in request":  `{"additionItems":[` + good + `,` + good + `],"groundLevel":"LEVEL_1"}`,
		"bad direction":   `{"additionItems":[` + rowJSON(chair2, "RUCH0011Y", 2, 2, 0, "XX") + `],"groundLevel":"LEVEL_1"}`,
		"out of bounds":   `{"additionItems":[` + rowJSON(chair2, "RUCH0011Y", 5000, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"negative":        `{"additionItems":[` + rowJSON(chair2, "RUCH0011Y", -1, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"delete unplaced": `{"deleteItems":[` + fmt.Sprint(chair2) + `],"groundLevel":"LEVEL_1"}`,
		"modify unplaced": `{"modifiedItems":[` + good + `],"groundLevel":"LEVEL_1"}`,
		"unknown level":   `{"additionItems":[` + good + `],"groundLevel":"LEVEL_9"}`,
		"valid then bad":  `{"additionItems":[` + good + `,` + rowJSON(7, "RUCH0011Y", 2, 2, 0, "FR") + `],"groundLevel":"LEVEL_1"}`,
		"bad superpose":   `{"additionItems":[{"x":1,"y":1,"z":0,"direction":"FR","seq":` + fmt.Sprint(chair2) + `,"cd":"RUCH0011Y","superpose":{"seq":[9]}}],"groundLevel":"LEVEL_1"}`,
		"malformed json":  `{"additionItems":`,
	} {
		if got := saveRoom(t, body); got != `{"result":false}` {
			t.Errorf("%s = %s", name, got)
		}
		if snap() != before {
			t.Fatalf("%s mutated layout", name)
		}
	}
	if rec := decorReq(t, "nope", http.MethodPost, "/v4/room/save/new", `{}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown credentials = %d", rec.Code)
	}
}

func TestRoomHandleRoomDefaultsAndFriend(t *testing.T) {
	decorSetup(t)
	info := decorRoomInfo(t, "/v4/room/myroom/LEVEL_2", "dtok") // no layout for this level
	if info["floor"].(map[string]any)["cd"] != room.RoomFloorCode || len(info["item"].([]any)) != 0 {
		t.Fatalf("level 2 = %v", info)
	}
	info = decorRoomInfo(t, "/v4/room/enter/"+store.FriendAID+"/LEVEL_1", "dtok")
	if info["floor"].(map[string]any)["seq"] != "1" {
		t.Fatalf("friend room = %v", info)
	}
}

func TestRoomPersistenceRoundTrip(t *testing.T) {
	testutil.InstallAccounts(t, nil)
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID = 0
	store.AccountsMu.Unlock()
	t.Cleanup(func() {
		store.AccountsMu.Lock()
		store.AccountsMu.Unlock()
	})
	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	acc, _ := store.NewAccount()
	setLab(t, acc.Aid, true)
	store.AccountsMu.Lock()
	store.LatestAcc = acc
	store.AccountsMu.Unlock()
	testutil.UseDatabase(t)
	tok := acc.AccessToken
	decorReq(t, tok, http.MethodGet, "/v4/inven/interior/items/all", "")
	chair := seqOf(t, acc, "RUCH0011X")
	body := `{"additionItems":[` + rowJSON(chair, "RUCH0011X", 3, 4, 0, "FR") + `],"groundLevel":"LEVEL_1"}`
	if rec := decorReq(t, tok, http.MethodPost, "/v4/room/save/new", body+"\n"); rec.Body.String() != `{"result":true}` {
		t.Fatalf("save = %s", rec.Body.String())
	}
	testutil.ClearAccounts(t)
	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	store.AccountsMu.Lock()
	got := store.AccountByTokenLocked(tok)
	store.AccountsMu.Unlock()
	if got == nil || len(got.RoomItems) != 56 || got.NextRoomSeq != 100056 || len(got.Rooms[room.DefaultLevel].Placed) != 3 || got.Rooms[room.DefaultLevel].Placed[2].Seq != chair {
		t.Fatalf("round trip lost layout: %+v", got)
	}
	// failed persistence rolls the layout back
	testutil.FailSaves(t)
	chair2 := seqOf(t, got, "RUCH0011Y")
	rec := decorReq(t, tok, http.MethodPost, "/v4/room/save/new", `{"additionItems":[`+rowJSON(chair2, "RUCH0011Y", 1, 1, 0, "FR")+`],"groundLevel":"LEVEL_1"}`)
	store.AccountsMu.Lock()
	n := len(got.Rooms[room.DefaultLevel].Placed)
	store.AccountsMu.Unlock()
	if rec.Code != http.StatusInternalServerError || n != 3 {
		t.Fatalf("rollback: %d placed=%d", rec.Code, n)
	}
}

func TestRoomOldStoreLoadsUnchanged(t *testing.T) {
	// A legacy account file without room fields imports; the account has no room fields, and the row a save writes has none.
	restore, err := store.SwapAccountsForTest(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	dir := t.TempDir()
	old := `{"version":1,"accounts":{"t1":{"accessToken":"t1","sessionKey":"k","mid":"1","avatarUserId":"u","aid":"10","name":"Old","gender":"MALE","skin":"1","country":"JP","itemCodes":["CUON00164"],"inventoryCodes":["CUON00164"]}},"aliases":{"t1":"t1"},"latest":"t1","nextAvatarId":10}`
	if err := os.WriteFile(filepath.Join(dir, "accounts.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, store.DBFileName)
	d, err := store.OpenDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportDir(d, dir); err != nil {
		d.Close()
		t.Fatal(err)
	}
	d.Close()
	if err := store.OpenStore(dbPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.CloseStore() })
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked("t1")
	store.AccountsMu.Unlock()
	if acc == nil || acc.Name != "Old" || len(acc.RoomItems) != 0 || acc.Rooms != nil || acc.NextRoomSeq != store.FirstRoomSeq {
		t.Fatalf("old store = %+v", acc)
	}
	store.AccountsMu.Lock()
	err = store.SaveLocked(nil, acc)
	store.AccountsMu.Unlock()
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	rd, err := store.OpenDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	var data string
	if err := rd.View(func(q store.Querier) error {
		return q.QueryRow(`SELECT data FROM accounts WHERE aid = '10'`).Scan(&data)
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(data, "roomItems") || strings.Contains(data, `"rooms"`) {
		t.Fatalf("unseeded account must stay additive-free: %s", data)
	}
}

func TestRoomThumbnailRouting(t *testing.T) {
	for path, want := range map[string][2]string{
		"/img/read/arts_item_interior_120300837/dp.png": {"interior", "120300837"},
		"/arts_item_interior_121400639/dp.png":          {"interior", "121400639"},
		"/img/read/arts_item_tile_121500536/dp.png":     {"tile", "121500536"},
		"/arts_item_tile_121500193/dp.png":              {"tile", "121500193"},
	} {
		if k, id, ok := thumbs.ParseDpPath(path); !ok || k != want[0] || id != want[1] {
			t.Errorf("%s -> %s %s %v", path, k, id, ok)
		}
	}
	for _, bad := range []string{"/arts_item_interior_x/dp.png", "/arts_item_tile_1/other.png", "/arts_item_room_1/dp.png"} {
		if _, _, ok := thumbs.ParseDpPath(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
	root, cache := thumbFixture(t)
	big := solidThumbPNG(t, 400, 200, color.RGBA{200, 10, 10, 255})
	writeThumbItem(t, root, "interior", "122000001", "fl_l0_a00.png", big)
	writeThumbItem(t, root, "interior", "121400639", "wall_l_1.png", big)
	writeThumbItem(t, root, "tile", "121500536", "tile_1.png", big)
	writeThumbItem(t, root, "interior", "122000002", "dp.png", solidThumbPNG(t, 8, 8, color.RGBA{1, 2, 3, 255}))
	for _, c := range []struct {
		path string
		w, h int
	}{
		{"/arts_item_interior_122000001/dp.png", 128, 64},
		{"/img/read/arts_item_interior_121400639/dp.png", 128, 64},
		{"/img/read/arts_item_tile_121500536/dp.png", 128, 64},
		{"/arts_item_interior_122000002/dp.png", 8, 8},
	} {
		rec := serve(t, http.MethodGet, c.path)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("%s = %d", c.path, rec.Code)
		}
		cfg := pngSize(t, rec.Body.Bytes())
		if cfg[0] != c.w || cfg[1] != c.h {
			t.Errorf("%s size = %v", c.path, cfg)
		}
	}
	if _, err := os.Stat(filepath.Join(cache, "v3_interior_122000001.png")); err != nil {
		t.Errorf("generated thumbnail not cached: %v", err)
	}
	if rec := serve(t, http.MethodGet, "/arts_item_interior_999/dp.png"); rec.Code != http.StatusNotFound {
		t.Errorf("missing art = %d", rec.Code)
	}
}

func pngSize(t *testing.T, b []byte) [2]int {
	t.Helper()
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return [2]int{cfg.Width, cfg.Height}
}

func TestRoomSecondFloor(t *testing.T) {
	acc := decorSetup(t)
	ri := decorRoomInfo(t, "/v4/room/myroom/LEVEL_2", "dtok")
	if ri["groundLevel"] != "LEVEL_2" || ri["floor"].(map[string]any)["seq"] != "0" {
		t.Fatalf("LEVEL_2 default = %v", ri)
	}
	chair := seqOf(t, acc, "RUCH0011X")
	tile := seqOf(t, acc, "RUTI0007H")
	body := `{"deleteItems":[0],"additionItems":[` + rowJSON(chair, "RUCH0011X", 3, 3, 0, "FR") +
		`,{"seq":` + fmt.Sprint(tile) + `,"cd":"RUTI0007H"}],"groundLevel":"LEVEL_2"}`
	if got := saveRoom(t, body); got != `{"result":true}` {
		t.Fatalf("LEVEL_2 save = %s", got)
	}
	ri = decorRoomInfo(t, "/v4/room/enter/9101/LEVEL_2", "")
	if len(ri["item"].([]any)) != 1 || ri["floor"].(map[string]any)["cd"] != "RUTI0007H" {
		t.Fatalf("LEVEL_2 after save = %v", ri)
	}
	// The chair is placed on LEVEL_2, so LEVEL_1 cannot reuse it.
	if got := saveRoom(t, `{"additionItems":[`+rowJSON(chair, "RUCH0011X", 2, 2, 0, "FR")+`],"groundLevel":"LEVEL_1"}`); got != room.RoomSaveFalse {
		t.Fatalf("cross-level reuse = %s", got)
	}
	if got := saveRoom(t, `{"groundLevel":"LEVEL_3"}`); got != room.RoomSaveFalse {
		t.Fatalf("LEVEL_3 = %s", got)
	}
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/inven/use/list/interior/dividefloor", "")
	var d struct{ Result [][]string }
	if json.Unmarshal(rec.Body.Bytes(), &d) != nil || len(d.Result) != 2 || len(d.Result[1]) != 2 {
		t.Fatalf("dividefloor = %s", rec.Body.String())
	}
}

func TestRoomNoRefillAfterSeed(t *testing.T) {
	acc := decorSetup(t)
	store.AccountsMu.Lock()
	for i, cd := range room.RoomShowcaseCodes[:55] { // pre-diary grant, already seeded with nothing placed
		acc.RoomItems = append(acc.RoomItems, store.RoomItem{Seq: int64(store.FirstRoomSeq + i), Cd: cd})
	}
	acc.NextRoomSeq = store.FirstRoomSeq + 55
	acc.Rooms = map[string]store.RoomLayout{room.DefaultLevel: {Floor: store.RoomItem{Seq: 100013, Cd: "RUTI000EW"}, Placed: []store.RoomPlaced{}}}
	store.AccountsMu.Unlock()
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	store.AccountsMu.Lock()
	lay, n, next := acc.Rooms[room.DefaultLevel], len(acc.RoomItems), acc.NextRoomSeq
	store.AccountsMu.Unlock()
	// A seeded room is never refilled (sold items must stay sold), so the missing diary is not granted;
	// the owned door is still auto-placed.
	if n != 55 || next != 100055 || len(lay.Placed) != 1 || lay.Floor.Seq != 100013 || lay.Placed[0].Cd != "RUDO0002Z" {
		t.Fatalf("top-up = %+v n=%d next=%d", lay, n, next)
	}
	// idempotent: a second read changes nothing
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	store.AccountsMu.Lock()
	again := len(acc.Rooms[room.DefaultLevel].Placed)
	store.AccountsMu.Unlock()
	if again != 1 {
		t.Fatalf("second ensure placed %d", again)
	}
}

func TestRoomPresetList(t *testing.T) {
	decorSetup(t)
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/list", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":{"availableSlotCount":9,"slots":[]}}` {
		t.Fatalf("preset list = %d %s", rec.Code, rec.Body.String())
	}
	if rec := decorReq(t, "nobody", http.MethodGet, "/v4/room/preset/list", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d", rec.Code)
	}
}

func TestRoomPresetSaveListRemove(t *testing.T) {
	testutil.UseDatabase(t)
	acc := decorSetup(t)
	recordPicture(t, store.MediaRoom, acc.Aid, "u1", "5", "o1")
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "") // seeds the showcase
	chair := seqOf(t, acc, "RUCH0011X")
	wall := seqOf(t, acc, "RUWA000IC")
	img := "https://obs.line-apps.com/lineplay/r/download.nhn?oid=o1&ctime=5&userid=u1"
	liveItems := len(decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok")["item"].([]any))
	body := fmt.Sprintf(`{"tileSize":12,"representImagePath":%q,"groundLevel":"LEVEL_1","additionItems":[{"seq":%d,"cd":"RUWA000IC"},%s]}`,
		img, wall, rowJSON(chair, "RUCH0011X", 3, 4, 0, "FR"))
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/save/1", body); rec.Body.String() != `{"result":true}` {
		t.Fatalf("preset save = %d %s", rec.Code, rec.Body.String())
	}
	store.AccountsMu.Lock()
	p := acc.Presets["1"]
	store.AccountsMu.Unlock()
	if p.Layout.Wall.Seq != wall || len(p.Layout.Placed) != 1 || p.Layout.Placed[0].X != 3 || p.TileSize != 12 {
		t.Fatalf("snapshot = %+v", p)
	}
	if got := len(decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok")["item"].([]any)); got != liveItems {
		t.Fatalf("preset save changed the live room: items %d -> %d", liveItems, got)
	}
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/list", "")
	want := fmt.Sprintf(`{"result":{"availableSlotCount":9,"slots":[{"presetSeq":1,"representImagePath":%q,"tileSize":12,"openable":true}]}}`, img)
	if strings.ReplaceAll(rec.Body.String(), "\\u0026", "&") != want {
		t.Fatalf("list = %s", rec.Body.String())
	}
	// Load: roomInfo-shaped body plus tileSize; missing slot and bad index.
	rec = decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/find/1", "")
	var found struct {
		Result struct {
			TileSize  int              `json:"tileSize"`
			Wall      map[string]any   `json:"wall"`
			Item      []map[string]any `json:"item"`
			FloorItem []any            `json:"floorItem"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil || found.Result.TileSize != 12 ||
		found.Result.Wall["cd"] != "RUWA000IC" || len(found.Result.Item) != 1 || found.Result.Item[0]["cd"] != "RUCH0011X" || found.Result.FloorItem == nil {
		t.Fatalf("find = %s", rec.Body.String())
	}
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/find/2", ""); rec.Body.String() != `{"errorCode":"404"}` {
		t.Fatalf("find empty slot = %s", rec.Body.String())
	}
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/find/10", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("find slot 10 = %d", rec.Code)
	}
	// Overwrite after remove, and rejects: slot out of range, unowned seq, unknown session.
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/remove/1", ""); rec.Body.String() != `{"result":true}` {
		t.Fatalf("remove = %s", rec.Body.String())
	}
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/preset/list", ""); !strings.Contains(rec.Body.String(), `"slots":[]`) {
		t.Fatalf("list after remove = %s", rec.Body.String())
	}
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/save/10", body); rec.Code != http.StatusNotFound {
		t.Fatalf("slot 10 = %d", rec.Code)
	}
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/save/setitem/1", body); rec.Code != http.StatusNotFound {
		t.Fatalf("setitem = %d", rec.Code)
	}
	bad := `{"groundLevel":"LEVEL_1","additionItems":[` + rowJSON(999, "RUCH0011X", 1, 1, 0, "FR") + `]}`
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/save/1", bad); rec.Body.String() != room.RoomSaveFalse {
		t.Fatalf("unowned = %s", rec.Body.String())
	}
	if rec := decorReq(t, "nobody", http.MethodPost, "/v4/room/preset/save/1", body); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d", rec.Code)
	}
	store.AccountsMu.Lock()
	n := len(acc.Presets)
	store.AccountsMu.Unlock()
	if n != 0 {
		t.Fatalf("failed saves left %d presets", n)
	}
}

func TestRoomImageUploadDownload(t *testing.T) {
	testutil.UseDatabase(t)
	dir := filepath.Join(t.TempDir(), "room-media")
	const userID, ctime, oid = "u1", "1760000000", "abc_def" // oid need not be userid_ctime
	params, _ := json.Marshal(diaryImageUploadParams{Version: "1.0", Type: "image", Name: oid, UserID: userID, OID: oid, CTime: ctime})
	data := clientRoom(t, 7)
	rec := httptest.NewRecorder()
	handleMediaUpload(rec, pictureRequest(t, "/lineplay/r/upload.nhn", obsBoundary, params, data), dir, maxDiaryMediaStorage, mediaRoom)
	if rec.Code != http.StatusOK || rec.Body.String() != "x-obs-oid: "+oid+"\r\n" || rec.Header()["x-obs-oid"][0] != oid {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	get := func(path string) *httptest.ResponseRecorder {
		g := httptest.NewRecorder()
		handleMediaDownload(g, httptest.NewRequest(http.MethodGet, path+"?oid="+oid+"&ctime="+ctime+"&userid="+userID, nil), dir, true)
		return g
	}
	if g := get(roomDownloadPath); g.Code != 200 || !bytes.Equal(g.Body.Bytes(), data) {
		t.Fatalf("download = %d", g.Code)
	}
	if g := get(store.DiaryDownloadPath); g.Code != http.StatusNotFound {
		t.Fatalf("wrong path = %d", g.Code)
	}
	// Routed through the mux the diary handler still rejects this non-diary oid.
	bad := httptest.NewRecorder()
	handleDiaryImageUploadAt(bad, diaryUploadRequest(t, params, data, "image/png"), t.TempDir())
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("diary mode accepted room oid: %d", bad.Code)
	}
}

// TestRoomImageDownloadWithoutCTime: the client sometimes drops ctime from a My Room download (2026-12-07). The oid
// carries it, so the picture comes back as with ctime; any other shape, userid, or ctime value stays 400.
func TestRoomImageDownloadWithoutCTime(t *testing.T) {
	testutil.UseDatabase(t)
	dir := filepath.Join(t.TempDir(), "room-media")
	const userID, ctime = "7697", "1796188811" // 6b0faa8b in hex
	const oid = "200x200" + userID + "6b0faa8b_tffffffff"
	params, _ := json.Marshal(diaryImageUploadParams{Version: "1.0", Type: "image", Name: oid, UserID: userID, OID: oid, CTime: ctime})
	data := clientRoom(t, 7)
	rec := httptest.NewRecorder()
	handleMediaUpload(rec, pictureRequest(t, "/lineplay/r/upload.nhn", obsBoundary, params, data), dir, maxDiaryMediaStorage, mediaRoom)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	get := func(path, query string, room bool) *httptest.ResponseRecorder {
		g := httptest.NewRecorder()
		handleMediaDownload(g, httptest.NewRequest(http.MethodGet, path+"?"+query, nil), dir, room)
		return g
	}
	with := get(roomDownloadPath, "oid="+oid+"&ctime="+ctime+"&userid="+userID, true)
	without := get(roomDownloadPath, "oid="+oid+"&userid="+userID, true)
	if with.Code != http.StatusOK || !bytes.Equal(with.Body.Bytes(), data) || without.Code != http.StatusOK || !bytes.Equal(without.Body.Bytes(), data) {
		t.Fatalf("download with ctime = %d, without = %d, want the same picture", with.Code, without.Code)
	}
	refused := []struct{ name, query string }{
		{"wrong-shaped oid", "oid=200x200" + userID + "6b0faa8b_tfffffff&userid=" + userID},
		{"upper-case hex", "oid=200x200" + userID + "6B0FAA8B_tffffffff&userid=" + userID},
		{"other userid", "oid=" + oid + "&userid=7698"},
		{"empty ctime", "oid=" + oid + "&ctime=&userid=" + userID},
		{"repeated ctime", "oid=" + oid + "&ctime=" + ctime + "&ctime=" + ctime + "&userid=" + userID},
	}
	for _, c := range refused {
		if g := get(roomDownloadPath, c.query, true); g.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", c.name, g.Code)
		}
	}
	if g := get(store.DiaryDownloadPath, "oid="+oid+"&userid="+userID, false); g.Code != http.StatusBadRequest {
		t.Errorf("diary download without ctime = %d, want 400", g.Code)
	}
}

func TestRoomPresetSecondFloorDefaults(t *testing.T) {
	testutil.UseDatabase(t)
	acc := decorSetup(t)
	recordPicture(t, store.MediaRoom, acc.Aid, "9101", "1", "x")
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	chair := seqOf(t, acc, "RUCH0011X")
	// Floor 2 keeps the client's default wall/floor, sent as seq 0 rows.
	body := `{"tileSize":12,"representImagePath":"lineplay/r/download.nhn?oid=x&ctime=1&userid=9101","groundLevel":"LEVEL_2","additionItems":[` +
		`{"seq":0,"cd":"RUWA0006D"},{"seq":0,"cd":"RUTI0005D"},` + rowJSON(chair, "RUCH0011X", 3, 3, 0, "FR") + `]}`
	rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/preset/save/1", body)
	if rec.Body.String() != `{"result":true}` {
		t.Fatalf("LEVEL_2 preset save = %s", rec.Body.String())
	}
	store.AccountsMu.Lock()
	p := acc.Presets["1"]
	store.AccountsMu.Unlock()
	if p.Layout.Wall.Seq != 0 || p.Layout.Floor.Seq != 0 || len(p.Layout.Placed) != 1 {
		t.Fatalf("preset = %+v", p)
	}
	if rec := decorReq(t, "", http.MethodPost, "/lineplay/r/delete.nhn?oid=x", ""); rec.Code != 200 {
		t.Fatalf("delete = %d", rec.Code)
	}
}

// TestRoomRemodelThirdFloorAndTileSize exercises the full flow across HTTP routes: default LEVEL_2 + tileSize 12,
// buying 1F expansion (24x24) and 3F unlock (36x36) via /v4/purchase/interior/buy, checking groundlevel/status,
// dividefloor (3 arrays), myroom/enter per-floor tileSize, and saving furniture on LEVEL_3.
func TestRoomRemodelThirdFloorAndTileSize(t *testing.T) {
	testutil.UseDatabase(t)
	acc := decorSetup(t)
	store.AccountsMu.Lock()
	acc.Gems = 25000
	if err := store.SaveLocked(nil, acc); err != nil {
		store.AccountsMu.Unlock()
		t.Fatal(err)
	}
	store.AccountsMu.Unlock()

	// Default groundlevel status is LEVEL_2 and LEVEL_3 save is refused.
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/groundlevel/status/9101", ""); !strings.Contains(rec.Body.String(), `"LEVEL_2"`) {
		t.Fatalf("default groundlevel = %s", rec.Body)
	}
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/save/new", `{"groundLevel":"LEVEL_3"}`); rec.Body.String() != room.RoomSaveFalse {
		t.Fatalf("locked LEVEL_3 save = %s", rec.Body)
	}

	// Buy 1F 24x24 (4000 Gems) and 3F 36x36 (10000 Gems).
	buy1 := `{"itemType":"ROOM","items":[{"itemCode":"RULA0001H","price":4000,"cpId":"avtplay"}]}`
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/purchase/interior/buy", buy1); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"balance":21000`) {
		t.Fatalf("buy 1F 24x24 = %d %s", rec.Code, rec.Body)
	}
	buy3 := `{"itemType":"ROOM","items":[{"itemCode":"RULA024MG","price":10000,"cpId":"avtplay"}]}`
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/purchase/interior/buy", buy3); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"balance":11000`) {
		t.Fatalf("buy 3F 36x36 = %d %s", rec.Code, rec.Body)
	}

	// Groundlevel status is now LEVEL_3, dividefloor has 3 floor arrays, and myroom/enter report LEVEL_3 + per-floor tileSize.
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/groundlevel/status/9101", ""); !strings.Contains(rec.Body.String(), `"LEVEL_3"`) {
		t.Fatalf("unlocked groundlevel = %s", rec.Body)
	}
	var div struct {
		Result [][]string `json:"result"`
	}
	rec := decorReq(t, "dtok", http.MethodGet, "/v4/inven/use/list/interior/dividefloor", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &div); err != nil || len(div.Result) != 3 {
		t.Fatalf("dividefloor = %s (err=%v)", rec.Body, err)
	}
	for path, wantSize := range map[string]float64{
		"/v4/room/myroom/LEVEL_1":     24,
		"/v4/room/myroom/LEVEL_2":     12,
		"/v4/room/myroom/LEVEL_3":     36,
		"/v4/room/enter/9101/LEVEL_3": 36,
	} {
		rec := decorReq(t, "dtok", http.MethodGet, path, "")
		var env struct {
			Result struct {
				OwnMax   string         `json:"ownMaxGroundLevel"`
				AvailMax string         `json:"availMaxGroundLevel"`
				RoomInfo map[string]any `json:"roomInfo"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		if env.Result.OwnMax != "LEVEL_3" || env.Result.AvailMax != "LEVEL_3" || env.Result.RoomInfo["tileSize"] != wantSize {
			t.Fatalf("%s = max:%s/%s tileSize:%v, want LEVEL_3 / %v", path, env.Result.OwnMax, env.Result.AvailMax, env.Result.RoomInfo["tileSize"], wantSize)
		}
	}

	// Saving furniture on LEVEL_3 works at expanded coordinates (30, 30).
	chair := seqOf(t, acc, "RUCH0011X")
	save3 := `{"additionItems":[` + rowJSON(chair, "RUCH0011X", 30, 30, 0, "FR") + `],"groundLevel":"LEVEL_3"}`
	if rec := decorReq(t, "dtok", http.MethodPost, "/v4/room/save/new", save3); rec.Body.String() != `{"result":true}` {
		t.Fatalf("LEVEL_3 save = %s", rec.Body)
	}
	ri := decorRoomInfo(t, "/v4/room/enter/9101/LEVEL_3", "")
	if items := ri["item"].([]any); len(items) != 1 || items[0].(map[string]any)["x"] != float64(30) {
		t.Fatalf("LEVEL_3 enter after save = %v", ri)
	}
	// Apply owned starter 1F 12x12 through the full mux (/v4/room/inventory/change/<invenSeq> beats /v4/room/).
	if rec := decorReq(t, "dtok", http.MethodGet, "/v4/room/inventory/change/122300054", ""); rec.Code != 200 || rec.Body.String() != `{"result":true}` {
		t.Fatalf("apply 1F 12x12 via mux = %d %s", rec.Code, rec.Body)
	}
	if ri := decorRoomInfo(t, "/v4/room/myroom/LEVEL_1", "dtok"); ri["tileSize"] != float64(12) {
		t.Fatalf("LEVEL_1 tileSize after apply = %v, want 12", ri["tileSize"])
	}
}

func TestRoomSaveDefaultWallFloorSeqZero(t *testing.T) {
	acc := decorSetup(t)
	decorReq(t, "dtok", http.MethodGet, "/v4/inven/interior/items/all", "")
	// LEVEL_2 is unlocked by default; put LEVEL_1 on default floor & wall (seq 0) to verify elsewhere ignores seq 0.
	store.AccountsMu.Lock()
	acc.Rooms["LEVEL_1"] = store.RoomLayout{Placed: []store.RoomPlaced{}}
	store.AccountsMu.Unlock()

	chair := seqOf(t, acc, "RUCH0011X")
	wall := seqOf(t, acc, "RUWA000HR")
	floor := seqOf(t, acc, "RUTI0007H")

	// 1. Saving on LEVEL_2 while LEVEL_1 uses default seq 0 wall/floor, including default seq 0 rows in
	// additionItems / deleteItems, must succeed (elsewhere must not contain seq 0).
	body := `{"additionItems":[{"seq":0,"cd":"` + room.RoomFloorCode + `"},{"seq":0,"cd":"` + room.RoomWallCode + `"},` +
		rowJSON(chair, "RUCH0011X", 2, 2, 0, "FR") + `],"deleteItems":[0],"groundLevel":"LEVEL_2"}`
	if got := saveRoom(t, body); got != `{"result":true}` {
		t.Fatalf("LEVEL_2 save with default seq 0 = %s, want true", got)
	}
	info := decorRoomInfo(t, "/v4/room/myroom/LEVEL_2", "dtok")
	if info["floor"].(map[string]any)["seq"] != "0" || info["wall"].(map[string]any)["seq"] != "0" || len(info["item"].([]any)) != 1 {
		t.Fatalf("LEVEL_2 after save = %v", info)
	}

	// 2. Equip a custom wall/floor on LEVEL_2, then reset both back to default (seq 0) while deleting old seqs and 0.
	equip := `{"additionItems":[{"seq":` + fmt.Sprint(wall) + `,"cd":"RUWA000HR"},{"seq":` + fmt.Sprint(floor) + `,"cd":"RUTI0007H"}],"groundLevel":"LEVEL_2"}`
	if got := saveRoom(t, equip); got != `{"result":true}` {
		t.Fatalf("equip wall/floor = %s", got)
	}
	reset := `{"additionItems":[{"seq":0,"cd":"` + room.RoomWallCode + `"},{"seq":0,"cd":"` + room.RoomFloorCode + `"}],"deleteItems":[0,` + fmt.Sprint(wall) + `,` + fmt.Sprint(floor) + `],"groundLevel":"LEVEL_2"}`
	if got := saveRoom(t, reset); got != `{"result":true}` {
		t.Fatalf("reset wall/floor to default seq 0 = %s, want true", got)
	}
	info = decorRoomInfo(t, "/v4/room/myroom/LEVEL_2", "dtok")
	if info["floor"].(map[string]any)["seq"] != "0" || info["wall"].(map[string]any)["seq"] != "0" {
		t.Fatalf("LEVEL_2 after reset = %v", info)
	}

	// 3. Seq 0 with a non-wall/non-tile furniture code is still rejected.
	bad := `{"additionItems":[` + rowJSON(0, "RUCH0011X", 3, 3, 0, "FR") + `],"groundLevel":"LEVEL_2"}`
	if got := saveRoom(t, bad); got != `{"result":false}` {
		t.Fatalf("seq 0 furniture = %s, want false", got)
	}
}
