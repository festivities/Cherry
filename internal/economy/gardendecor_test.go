package economy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestGardensNPCLayoutAndNudges verifies the shipped gardens.json holds all 15 starter NPCs and
// applies the four per-map scenery nudges cleanly.
func TestGardensNPCLayoutAndNudges(t *testing.T) {
	var g Gardens
	if err := json.Unmarshal(data.GardensJSON, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.NPCs) != len(gardenNPCSpecs) {
		t.Fatalf("shipped gardens.json npcs = %d, want %d", len(g.NPCs), len(gardenNPCSpecs))
	}
	if err := checkGardens(&g); err != nil {
		t.Fatalf("checkGardens: %v", err)
	}
	byKind := func(stem string) map[string]GardenPlacedNPC {
		out := map[string]GardenPlacedNPC{}
		for _, n := range GardenNPCsFor("0", stem) {
			out[n.Kind] = n
		}
		return out
	}
	def := byKind("1908231803")
	if len(def) != 15 {
		t.Fatalf("default NPCs = %d, want 15", len(def))
	}
	if def["house"].Item != "GUHO00005" || def["house"].X != 25 || def["house"].Y != 30 {
		t.Fatalf("default house = %+v", def["house"])
	}
	if def["essence"].Item != "GUET00001" || def["essence"].X != 52 || def["essence"].Y != 35 {
		t.Fatalf("default essence = %+v", def["essence"])
	}
	if def["ore"].Item != "GUOR00004" || def["ore"].X != 53 || def["ore"].Y != 44 {
		t.Fatalf("default ore = %+v", def["ore"])
	}
	if def["music"].Item != "GUMG00004" || def["weather"].Item != "GUEF00004" || def["mood"].Item != "GUBP00005" {
		t.Fatalf("default atmosphere = %+v %+v %+v", def["music"], def["weather"], def["mood"])
	}
	if m := byKind("2006231324"); m["workshop"].X != 29 || m["workshop"].Y != 46 || m["mailbox"].X != 30 || m["mailbox"].Y != 41 {
		t.Fatalf("2006231324 overrides = workshop %+v mailbox %+v", m["workshop"], m["mailbox"])
	}
	for _, stem := range []string{"2009101706", "2107061752", "2206280841"} {
		m := byKind(stem)
		if m["workshop"].X != def["workshop"].X || m["workshop"].Y != def["workshop"].Y ||
			m["house"].X != def["house"].X || m["house"].Y != def["house"].Y ||
			m["bench"].X != def["bench"].X || m["bench"].Y != def["bench"].Y {
			t.Fatalf("%s unexpectedly overrides default layout: workshop=%+v house=%+v bench=%+v", stem, m["workshop"], m["house"], m["bench"])
		}
	}
}

// TestCheckGardensRejectsBadNPCs checks that missing kinds, duplicate kinds, wrong item categories,
// out-of-bounds footprints, overlapping ground NPCs, and spawn collisions are all refused.
func TestCheckGardensRejectsBadNPCs(t *testing.T) {
	cloneShipped := func(t *testing.T) *Gardens {
		t.Helper()
		var g Gardens
		if err := json.Unmarshal(data.GardensJSON, &g); err != nil {
			t.Fatal(err)
		}
		return &g
	}
	// Missing a required kind
	g := cloneShipped(t)
	g.NPCs = g.NPCs[:len(g.NPCs)-1]
	if err := checkGardens(g); err == nil {
		t.Error("accepted npcs missing a required kind")
	}
	// Duplicate kind
	g = cloneShipped(t)
	g.NPCs = append(g.NPCs, g.NPCs[0])
	if err := checkGardens(g); err == nil {
		t.Error("accepted duplicate npc kind")
	}
	// Wrong category for kind
	g = cloneShipped(t)
	g.NPCs[0].Item = "GUMB00001" // house with mailbox code
	if err := checkGardens(g); err == nil {
		t.Error("accepted mismatched category item")
	}
	// Overlap between two ground NPCs
	g = cloneShipped(t)
	g.NPCs[1].X, g.NPCs[1].Y = g.NPCs[0].X, g.NPCs[0].Y
	if err := checkGardens(g); err == nil {
		t.Error("accepted overlapping ground NPCs")
	}
	// Covering owner spawn (30,39)
	g = cloneShipped(t)
	g.NPCs[1].X, g.NPCs[1].Y = 30, 39
	if err := checkGardens(g); err == nil {
		t.Error("accepted NPC covering owner spawn")
	}
	// Footprint outside 0..59
	g = cloneShipped(t)
	g.NPCs[0].X, g.NPCs[0].Y = 55, 30 // 8x8 at x=55 exceeds 60
	if err := checkGardens(g); err == nil {
		t.Error("accepted NPC footprint extending past 59")
	}
	// Per-map override without top-level npcs
	g = &Gardens{
		Provenance: opdata.Provenance{Origin: "mixed", Note: "test"},
		Default:    "1908231803",
		Gardens:    []GardenEntry{{Map: "1908231803", NPCs: []GardenNPCOverride{{NPC: "house", X: 25, Y: 30}}}},
	}
	if err := checkGardens(g); err == nil {
		t.Error("accepted per-map npc overrides without top-level npcs")
	}
}

// minimalGardenArtsitem builds a valid minimal v3 1409_iteminfo.artsitem for Garden fixture tests.
const (
	fixtureGardenFlOnly     = "0;0;3;0;2;2;2;0;0;0;0;2;0;0;0;0;0;0;64;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;1;0;0;0;0;0;0;0;0;0;0;0;0;"
	fixtureGardenFlFr2Layer = "0;0;3;0;8;8;7;0;0;0;1;2;0;0;0;0;0;0;195;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;1;0;0;0;0;0;0;0;0;0;0;0;0;"
	fixtureGardenMusic      = "0;0;3;0;3;3;3;0;0;0;0;2;0;0;0;0;0;0;64;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;1;0;0;0;0;0;0;0;0;0;1;0;0;"
	fixtureGardenMoodPat    = "0;0;3;42;86;59;1;1;240;640;0;255;255;255;0;0;0;0;0;0;0;0;"
)

// gardenDecorFixture installs a minimal in-memory archive with complete and incomplete original Garden
// decor items alongside their starter items, so tests run without the external archive.
func gardenDecorFixture(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	writeData := func(id, name, content string) {
		dir := filepath.Join(root, "item", "garden", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Complete items: starter house, non-starter house (83), music player (99), weather (82), mood (93)
	writeData("428300005", "1409_iteminfo.artsitem", fixtureGardenFlOnly)
	writeData("428300005", "fl_l0_a00.png", "x")
	writeData("428300010", "1409_iteminfo.artsitem", fixtureGardenFlOnly) // GUHO0000A
	writeData("428300010", "fl_l0_a00.png", "x")
	writeData("429900010", "1409_iteminfo.artsitem", fixtureGardenMusic) // GUMG0000A
	writeData("429900010", "fl_l0_a00.png", "x")
	writeData("429900010", "BGM.ogg", "OggS")
	writeData("428200011", "1409_iteminfo.artsitem", fixtureGardenFlOnly) // GUEF0000B
	writeData("428200011", "fl_l0_a00.png", "x")
	writeData("429300021", "1409_iteminfo.artsitem", fixtureGardenMoodPat) // GUBP0000L
	writeData("429300021", "pattern_1.png", "x")

	// Incomplete items that would hang Garden loading on 404:
	writeData("428300011", "1409_iteminfo.artsitem", fixtureGardenFlOnly)     // GUHO0000B: missing fl_l0_a00.png
	writeData("428300250", "1409_iteminfo.artsitem", fixtureGardenFlFr2Layer) // GUHO0006Y: has fl_l0/l1, missing fr_l0/l1
	writeData("428300250", "fl_l0_a00.png", "x")
	writeData("428300250", "fl_l1_a00.png", "x")
	writeData("428200061", "1409_iteminfo.artsitem", fixtureGardenFlOnly) // GUEF0001P: dp.png only, missing fl_l0
	writeData("428200061", "dp.png", "x")
	writeData("429300026", "1409_iteminfo.artsitem", fixtureGardenMoodPat) // GUBP0000Q: dp.png only, missing pattern_1
	writeData("429300026", "dp.png", "x")

	testutil.SetArchive(t, map[string][]string{"static/item/": {filepath.Join(root, "item")}})
}

// TestGardenDecorShopAndBuy verifies that non-starter renderable Garden decor items appear in the
// Interior Shop URCMD tab at 30 Cash, starter items are hidden (already owned), artless items are
// excluded, buying credits acc.GardenItems with a Cash ledger line, and duplicate buys are refused.
func TestGardenDecorShopAndBuy(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 0, nil)
	acc.Cash = 90

	listURCMD := func() map[string]map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/v4/shop/interior/itemlist/URCMD", nil)
		req.Header.Set("Cookie", `AV_AUTH="ptok"`)
		rec := httptest.NewRecorder()
		handleShopList(kindInterior)(rec, req)
		var out struct {
			Result struct {
				Items []map[string]any `json:"items"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		rows := map[string]map[string]any{}
		for _, r := range out.Result.Items {
			if code, _ := r["itemCode"].(string); strings.HasPrefix(code, "GU") && !strings.HasPrefix(code, "GULS") {
				rows[code] = r
			}
		}
		return rows
	}

	rows := listURCMD()
	for _, want := range []string{"GUHO0000A", "GUMG0000A", "GUEF0000B", "GUBP0000L"} {
		r, ok := rows[want]
		if !ok {
			t.Fatalf("missing Garden decor row %s in URCMD (got %v)", want, rows)
		}
		if r["price"] != float64(30) || r["paymentType"] != "CASH" {
			t.Fatalf("%s row = %v, want 30 CASH", want, r)
		}
	}
	for _, excluded := range []string{"GUHO00005", "GUHO0000B", "GUHO0006Y", "GUEF0001P", "GUBP0000Q"} {
		if _, ok := rows[excluded]; ok {
			t.Errorf("%s should not be listed in URCMD", excluded)
		}
	}

	buy := handleShopBuy(kindInterior)
	if rec := postAs(buy, buyBody("GUHO0000A", 30)); rec.Code != http.StatusOK || acc.Cash != 60 {
		t.Fatalf("buy GUHO0000A = %d %s cash=%d", rec.Code, rec.Body.String(), acc.Cash)
	}
	if !slices.Equal(acc.GardenItems, []string{"GUHO0000A"}) {
		t.Fatalf("GardenItems = %v, want [GUHO0000A]", acc.GardenItems)
	}
	if lines := gachaLedger(t, dir); len(lines) != 1 || lines[0].Currency != "cash" || lines[0].Delta != -30 || lines[0].Reason != "shop:garden:GUHO0000A" {
		t.Fatalf("ledger = %+v", lines)
	}
	// Owned decor disappears from URCMD and duplicate/starter buys are refused with 61009.
	if _, ok := listURCMD()["GUHO0000A"]; ok {
		t.Error("owned GUHO0000A still listed in URCMD")
	}
	for _, code := range []string{"GUHO0000A", "GUHO00005"} {
		if rec := postAs(buy, buyBody(code, 30)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errOwned) {
			t.Fatalf("owned buy %s = %d %s, want %s", code, rec.Code, rec.Body.String(), errOwned)
		}
	}
	if got := FallbackItemName("GUHO0000A"); got != "Garden House 0000A" {
		t.Errorf("FallbackItemName(GUHO0000A) = %q", got)
	}
}

// TestApplyGardenChangesAtomic checks that saving multiple Garden decor changes plus a landscape
// updates acc.GardenMap and acc.GardenDecor atomically, refuses unowned items with zero mutation,
// and survives a DB reload.
func TestApplyGardenChangesAtomic(t *testing.T) {
	gardenDecorFixture(t)
	acc := &store.Account{
		AccessToken: "gdtok", SessionKey: "sk", Aid: "9611", Name: "Editor",
		Landscapes:  []string{"GULS0255R"},
		GardenItems: []string{"GUHO0000A", "GUMG0000A", "GUEF0000B", "GUBP0000L"},
	}
	testutil.InstallAccounts(t, map[string]*store.Account{"gdtok": acc})
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID = 9999
	store.AccountsMu.Unlock()

	// Unowned item in batch rejects the whole save with zero mutation.
	if _, err := ApplyGardenChanges("9611", []int64{428300010, 428300099}, ""); err == nil {
		t.Fatal("accepted batch with unowned item")
	}
	if acc.GardenMap != "" || len(acc.GardenDecor) != 0 {
		t.Fatalf("account mutated on refused save: map=%q decor=%v", acc.GardenMap, acc.GardenDecor)
	}

	// Valid multi-item save: landscape + house + music + weather + mood.
	stem, err := ApplyGardenChanges("9611", []int64{428499999, 428300010, 429900010, 428200011, 429300021}, "")
	if err != nil || stem != "1908231804" {
		t.Fatalf("ApplyGardenChanges = %q, %v", stem, err)
	}
	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	if got := GardenMap("9611"); got != "1908231804" {
		t.Fatalf("reloaded map = %s, want 1908231804", got)
	}
	npcs := map[string]GardenPlacedNPC{}
	for _, n := range GardenNPCsFor("9611", "1908231804") {
		npcs[n.Kind] = n
	}
	if npcs["house"].Item != "GUHO0000A" || npcs["music"].Item != "GUMG0000A" || npcs["weather"].Item != "GUEF0000B" || npcs["mood"].Item != "GUBP0000L" {
		t.Fatalf("reloaded equipped NPCs = %+v", npcs)
	}
	// OwnedGardenEditItems marks the newly equipped items using=true and starters using=false.
	using := map[string]bool{}
	for _, it := range OwnedGardenEditItems("9611") {
		if it.Using {
			using[it.Code] = true
		}
	}
	for _, want := range []string{"GULS0255R", "GUHO0000A", "GUMG0000A", "GUEF0000B", "GUBP0000L"} {
		if !using[want] {
			t.Errorf("%s not marked using=true", want)
		}
	}
	for _, old := range []string{"GULS00003", "GUHO00005", "GUMG00004", "GUEF00004", "GUBP00005"} {
		if using[old] {
			t.Errorf("replaced starter %s still marked using=true", old)
		}
	}
}

// TestGardenDecorIncompleteFallbackAndRefusal verifies that an account whose GardenDecor already
// holds an incomplete item (e.g. GUHO0006Y missing fr_l0/l1, GUEF0001P dp-only weather, GUBP0000Q
// dp-only mood) automatically falls back to the starter items in GardenNPCsFor, omits the broken
// items from OwnedGardenEditItems, and refuses equipping them in ApplyGardenChanges.
func TestGardenDecorIncompleteFallbackAndRefusal(t *testing.T) {
	gardenDecorFixture(t)
	acc := &store.Account{
		AccessToken: "brktok", SessionKey: "sk", Aid: "9612", Name: "Rescued",
		GardenItems: []string{"GUHO0006Y", "GUEF0001P", "GUBP0000Q", "GUHO0000A"},
		GardenDecor: map[string]string{
			"house":   "GUHO0006Y",
			"weather": "GUEF0001P",
			"mood":    "GUBP0000Q",
		},
	}
	testutil.InstallAccounts(t, map[string]*store.Account{"brktok": acc})

	byKind := map[string]GardenPlacedNPC{}
	for _, n := range GardenNPCsFor("9612", "1908231803") {
		byKind[n.Kind] = n
	}
	if byKind["house"].Item != "GUHO00005" {
		t.Errorf("house = %s, want starter fallback GUHO00005", byKind["house"].Item)
	}
	if byKind["weather"].Item != "GUEF00004" {
		t.Errorf("weather = %s, want starter fallback GUEF00004", byKind["weather"].Item)
	}
	if byKind["mood"].Item != "GUBP00005" {
		t.Errorf("mood = %s, want starter fallback GUBP00005", byKind["mood"].Item)
	}

	listed := map[string]bool{}
	using := map[string]bool{}
	for _, it := range OwnedGardenEditItems("9612") {
		listed[it.Code] = true
		if it.Using {
			using[it.Code] = true
		}
	}
	for _, broken := range []string{"GUHO0006Y", "GUEF0001P", "GUBP0000Q"} {
		if listed[broken] {
			t.Errorf("incomplete item %s should be omitted from OwnedGardenEditItems", broken)
		}
	}
	if !listed["GUHO0000A"] || !using["GUHO00005"] || !using["GUEF00004"] || !using["GUBP00005"] {
		t.Errorf("edit list state wrong: listed[GUHO0000A]=%v using=%v", listed["GUHO0000A"], using)
	}

	for _, badSeq := range []int64{428300250, 428200061, 429300026} {
		if _, err := ApplyGardenChanges("9612", []int64{badSeq}, ""); err == nil {
			t.Errorf("ApplyGardenChanges accepted incomplete seq %d", badSeq)
		}
	}
}

// gardenRow is one recycleItems row as the client sends it: one copy with its payout fields.
func gardenRow(code string) string {
	return fmt.Sprintf(`{"itemCode":%q,"count":1,"exepectedPrice":"30","price":"30"}`, code)
}

// gardenRecycleBody wraps rows in the client's inven/recycle/garden request.
func gardenRecycleBody(rows ...string) string {
	return `{"deviceType":"Android","language":"en","usePurchasePrice":true,"appliedRecycleMultiple":1.0,"recycleItems":[` + strings.Join(rows, ",") + `]}`
}

// gardenRecycleCall posts one request through the route table registerShopRoutes fills, as the HTTPS mux does.
func gardenRecycleCall(t *testing.T, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	registerShopRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/v4/inven/recycle/garden", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// gardenEditItems is the Edit Garden list of account 9901 by item code.
func gardenEditItems() map[string]GardenEditItem {
	out := map[string]GardenEditItem{}
	for _, it := range OwnedGardenEditItems("9901") {
		out[it.Code] = it
	}
	return out
}

// gardenShopOffers reports whether the Interior Shop URCMD tab offers code to account 9901.
func gardenShopOffers(t *testing.T, code string) bool {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v4/shop/interior/itemlist/URCMD", nil)
	req.Header.Set("Cookie", `AV_AUTH="ptok"`)
	rec := httptest.NewRecorder()
	handleShopList(kindInterior)(rec, req)
	var out struct {
		Result struct {
			Items []map[string]any `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Result.Items {
		if r["itemCode"] == code {
			return true
		}
	}
	return false
}

// TestGardenRecycleSellsBoughtDecor: a bought decor item sells back for 30 Gems with a ledger line, leaves
// the account and the Edit list, is offered in the shop again, and the sale survives a reload.
func TestGardenRecycleSellsBoughtDecor(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 0, nil)
	acc.Cash = 90
	if rec := postAs(handleShopBuy(kindInterior), buyBody("GUHO0000A", 30)); rec.Code != http.StatusOK || acc.Cash != 60 {
		t.Fatalf("buy = %d %s cash=%d", rec.Code, rec.Body.String(), acc.Cash)
	}
	if _, ok := gardenEditItems()["GUHO0000A"]; !ok {
		t.Fatal("bought GUHO0000A is not in the Edit list")
	}

	rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GUHO0000A")), "ptok")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":{"balance":30,"invalidItems":[]}}` || acc.Gems != 30 {
		t.Fatalf("recycle = %d %s gems=%d", rec.Code, rec.Body.String(), acc.Gems)
	}
	if lines := gachaLedger(t, dir); len(lines) != 2 || lines[1].Currency != "gems" || lines[1].Delta != 30 || lines[1].Reason != "recycle:garden:GUHO0000A" {
		t.Fatalf("ledger = %+v", lines)
	}
	if len(acc.GardenItems) != 0 {
		t.Fatalf("GardenItems = %v after the sale", acc.GardenItems)
	}
	if _, ok := gardenEditItems()["GUHO0000A"]; ok {
		t.Error("sold GUHO0000A is still in the Edit list")
	}
	if _, err := ApplyGardenChanges("9901", []int64{428300010}, ""); err == nil {
		t.Error("ApplyGardenChanges accepted the sold GUHO0000A")
	}
	if !gardenShopOffers(t, "GUHO0000A") {
		t.Error("sold GUHO0000A is not offered in URCMD again")
	}

	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	store.AccountsMu.Lock()
	live := store.AccountByAidLocked("9901")
	gems, items := live.Gems, slices.Clone(live.GardenItems)
	store.AccountsMu.Unlock()
	if gems != 30 || len(items) != 0 {
		t.Fatalf("reloaded gems=%d GardenItems=%v, want 30 and none", gems, items)
	}
	if rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GUHO0000A")), "ptok"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errRecycle) {
		t.Fatalf("second sale = %d %s, want %s", rec.Code, rec.Body.String(), errRecycle)
	}
	if rec := postAs(handleShopBuy(kindInterior), buyBody("GUHO0000A", 30)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"balance":30`) {
		t.Fatalf("buy again = %d %s, want balance 30", rec.Code, rec.Body.String())
	}
}

// TestGardenRecycleMixedBatch: landscapes and decor in one request. Bought items pay and leave; the default
// map's landscape and the starter house (not equipped) are free and stay owned; a missing count means 1.
func TestGardenRecycleMixedBatch(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 0, nil)
	acc.Landscapes = []string{"GULS0255R"}
	acc.GardenItems = []string{"GUHO0000A", "GUMG0000A"}
	acc.GardenDecor = map[string]string{"house": "GUHO0000A"}
	acc.GardenMap = "2002201201" // shows GULS0000Y, so the default map's GULS00003 is free and not in use

	items := gardenEditItems()
	if items["GULS0255R"].Price != 30 || items["GUHO0000A"].Price != 30 || items["GULS00003"].Price != 0 || items["GUHO00005"].Price != 0 {
		t.Fatalf("list prices = %+v", items)
	}
	rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GULS0255R"), gardenRow("GUMG0000A"), `{"itemCode":"GUHO00005"}`, `{"itemCode":"GULS00003","count":1}`), "ptok")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"result":{"balance":60,"invalidItems":[]}}` || acc.Gems != 60 {
		t.Fatalf("mixed recycle = %d %s gems=%d", rec.Code, rec.Body.String(), acc.Gems)
	}
	if lines := gachaLedger(t, dir); len(lines) != 1 || lines[0].Delta != 60 || lines[0].Reason != "recycle:garden:GULS0255R,GUMG0000A" {
		t.Fatalf("ledger = %+v", lines)
	}
	if len(acc.Landscapes) != 0 || !slices.Equal(acc.GardenItems, []string{"GUHO0000A"}) || acc.GardenDecor["house"] != "GUHO0000A" {
		t.Fatalf("after the sale: landscapes %v items %v decor %v", acc.Landscapes, acc.GardenItems, acc.GardenDecor)
	}
	after := gardenEditItems()
	if _, ok := after["GULS0255R"]; ok {
		t.Error("sold GULS0255R is still in the Edit list")
	}
	for _, free := range []string{"GULS00003", "GUHO00005"} {
		if _, ok := after[free]; !ok {
			t.Errorf("free %s left the Edit list", free)
		}
	}
}

// TestGardenRecycleFreeItemsAloneChangeNothing: a free item sent alone pays 0, writes no ledger line and stays owned.
func TestGardenRecycleFreeItemsAloneChangeNothing(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 7, nil)
	acc.GardenItems = []string{"GUHO0000A"}
	acc.GardenDecor = map[string]string{"house": "GUHO0000A"}
	const want = `{"result":{"balance":7,"invalidItems":[]}}`
	if rec := gardenRecycleCall(t, gardenRecycleBody(`{"itemCode":"GUHO00005"}`), "ptok"); rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("starter sale = %d %s", rec.Code, rec.Body.String())
	}
	acc.GardenMap = "2002201201" // the default map's GULS00003 is free and not in use now
	if rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GULS00003")), "ptok"); rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("default landscape sale = %d %s", rec.Code, rec.Body.String())
	}
	if items := gardenEditItems(); items["GUHO00005"].Code == "" || items["GULS00003"].Code == "" {
		t.Errorf("free items left the Edit list: %v", items)
	}
	if lines := gachaLedger(t, dir); len(lines) != 0 {
		t.Fatalf("free items wrote ledger lines: %+v", lines)
	}
	if acc.Gems != 7 || !slices.Equal(acc.GardenItems, []string{"GUHO0000A"}) {
		t.Fatalf("free sale changed the account: gems=%d items=%v", acc.Gems, acc.GardenItems)
	}
}

// TestGardenRecycleInUseRefused: an item in use (the Garden's landscape, an equipped decor item, an equipped
// starter) gets 50024, and the whole request changes nothing, even with a sellable row beside it.
func TestGardenRecycleInUseRefused(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 0, nil)
	acc.Landscapes = []string{"GULS0255R"}
	acc.GardenMap = "1908231804"
	acc.GardenItems = []string{"GUHO0000A", "GUMG0000A"}
	acc.GardenDecor = map[string]string{"house": "GUHO0000A"}
	for _, inUse := range []string{"GULS0255R", "GUHO0000A", "GUMG00004"} {
		rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GUMG0000A"), gardenRow(inUse)), "ptok")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errInUse) {
			t.Fatalf("recycle with in-use %s = %d %s, want %s", inUse, rec.Code, rec.Body.String(), errInUse)
		}
	}
	if acc.Gems != 0 || !slices.Equal(acc.Landscapes, []string{"GULS0255R"}) || !slices.Equal(acc.GardenItems, []string{"GUHO0000A", "GUMG0000A"}) {
		t.Fatalf("refused sale changed the account: gems=%d landscapes=%v items=%v", acc.Gems, acc.Landscapes, acc.GardenItems)
	}
	if lines := gachaLedger(t, dir); len(lines) != 0 {
		t.Fatalf("refused sale wrote ledger lines: %+v", lines)
	}
}

// TestGardenRecycleBadRowsRefused: a row that is not owned, not a Garden code, duplicated or counted other
// than 1, an empty list and more than 100 rows each refuse the whole request with 50001 and change nothing.
func TestGardenRecycleBadRowsRefused(t *testing.T) {
	gardenDecorFixture(t)
	acc, dir := phaseEAccount(t, 0, nil)
	acc.Landscapes = []string{"GULS0255R"}
	acc.GardenItems = []string{"GUHO0000A"}
	many := make([]string, maxShopBatch+1)
	for i := range many {
		many[i] = gardenRow("GUHO0000A")
	}
	cases := map[string]string{
		"not owned decor":     gardenRecycleBody(gardenRow("GUHO0000A"), gardenRow("GUHO0000B")),
		"not owned landscape": gardenRecycleBody(gardenRow("GUHO0000A"), gardenRow("GULS0005U")),
		"not a Garden code":   gardenRecycleBody(gardenRow("GUHO0000A"), gardenRow("CUON004SR")),
		"duplicate":           gardenRecycleBody(gardenRow("GUHO0000A"), gardenRow("GUHO0000A")),
		"count 2":             gardenRecycleBody(gardenRow("GUHO0000A"), `{"itemCode":"GULS0255R","count":2}`),
		"empty list":          gardenRecycleBody(),
		"101 rows":            gardenRecycleBody(many...),
	}
	for name, body := range cases {
		if rec := gardenRecycleCall(t, body, "ptok"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errRecycle) {
			t.Errorf("%s = %d %s, want %s", name, rec.Code, rec.Body.String(), errRecycle)
		}
	}
	if acc.Gems != 0 || !slices.Equal(acc.Landscapes, []string{"GULS0255R"}) || !slices.Equal(acc.GardenItems, []string{"GUHO0000A"}) {
		t.Fatalf("refused requests changed the account: gems=%d landscapes=%v items=%v", acc.Gems, acc.Landscapes, acc.GardenItems)
	}
	if lines := gachaLedger(t, dir); len(lines) != 0 {
		t.Fatalf("refused requests wrote ledger lines: %+v", lines)
	}
}

// TestGardenRecycleSaveFailureRollsBack: a failed save leaves the balance and the item as they were.
func TestGardenRecycleSaveFailureRollsBack(t *testing.T) {
	gardenDecorFixture(t)
	acc, _ := phaseEAccount(t, 5, nil)
	acc.GardenItems = []string{"GUHO0000A"}
	testutil.FailSaves(t)
	rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GUHO0000A")), "ptok")
	if rec.Code != http.StatusInternalServerError || acc.Gems != 5 || !slices.Equal(acc.GardenItems, []string{"GUHO0000A"}) {
		t.Fatalf("failed save = %d %s gems=%d items=%v, want 500 and the state kept", rec.Code, rec.Body.String(), acc.Gems, acc.GardenItems)
	}
}

// TestGardenRecycleRoute: registerShopRoutes serves the route; a GET is 404 and an unknown session is 404.
func TestGardenRecycleRoute(t *testing.T) {
	gardenDecorFixture(t)
	phaseEAccount(t, 0, nil)
	mux := http.NewServeMux()
	registerShopRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v4/inven/recycle/garden", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET = %d, want 404", rec.Code)
	}
	if rec := gardenRecycleCall(t, gardenRecycleBody(gardenRow("GUHO0000A")), "nobody"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", rec.Code)
	}
}
