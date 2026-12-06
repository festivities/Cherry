// Package room serves My Room decor (furniture, floor layouts, presets) and pets.
package room

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cherry/internal/config"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// My Room furniture persistence: owned copies, per-level layouts, and the
// inventory / dividefloor / save routes (libgame.so 10.1.0.0).

const (
	maxRoomPlaced = 500
	maxRoomCoord  = 100 // ponytail: tileSize is 12 in handleRoom; generous cap until per-level sizes are known
	DefaultLevel  = "LEVEL_1"
)

// ponytail: lab showcase grant for every account: one copy of each renderable
// wall/tile and of 33 furniture codes so the editor has something to place.
var RoomShowcaseCodes = strings.Fields(
	"RUWA000HR RUWA000IC RUWA000UD RUWA000W6 RUWA000Y8 RUWA000YY RUWA000ZA RUWA000ZM RUWA000ZY RUWA0010A RUWA00136 " +
		"RUTI0007H RUTI0008E RUTI000EW RUTI000FH RUTI000HF RUTI000SA RUTI000SJ RUTI000T6 RUTI000TF RUTI000UV RUTI000VV " +
		"RUTA0004S RUTA00068 RUTA00069 RUCH0011X RUCH0011Y RUCH0011Z RUCH00120 RUBE000KH RUBE000O0 RUBE000O8 RUKI00022 RUKI00023 " +
		"RUCL000EE RUCL000EF RUTB000GB RUTB000GG RUTB000NO RUPL0004M RUPL00055 RUPL0005J RUTD003K2 RUTD003QS RUTD003RC " +
		"RUTD00401 RUTD00405 RUTD0040C RUWD0000S RUWD00080 RUWD00089 RUWI00033 RUWI000IE RUDO0002Z RUDO000B6 " + roomDiaryCode)

// RoomCategoryCode maps the cd category letters to the client's categoryCode.
// Confidence: WA->UWLPP and TI->UFLOR medium (names; the qword_3BDDB20 table is
// NOT positional against catIdx, only coincidentally at 14/15), WD/DO/TD/CH/TA/
// BE/KI/BA/PL/FD/GC/AB/VO fairly high by name, the rest are guesses falling to
// UPROP. The parser only uses it for UI tab grouping.
func RoomCategoryCode(cd string) string {
	if len(cd) < 4 {
		return "UPROP"
	}
	switch cd[2:4] {
	case "WA":
		return "UWLPP"
	case "TI":
		return "UFLOR"
	case "TA", "TB":
		return "UTABL"
	case "CH":
		return "UCHAIR"
	case "CL", "DR":
		return "UDRES"
	case "BE":
		return "UBAD"
	case "KI":
		return "UKICH"
	case "BA":
		return "UBATH"
	case "EL":
		return "UMEDIA"
	case "GO":
		return "UPROD"
	case "PL":
		return "UPLANT"
	case "FD":
		return "UFOOD"
	case "AB":
		return "UALBM"
	case "GC":
		return "UGACH"
	case "WD":
		return "UWNDW"
	case "DO":
		return "UDOOR"
	case "WI", "BW":
		return "UWLDC"
	case "TD":
		return "UFLDC"
	case "VO":
		return "UVOICE"
	case "PT", "MP":
		return "UENVI"
	}
	return "UPROP"
}

// Floor 1 cannot be saved without a door (type 18) and a diary (type 24) and the
// client seeds neither (NaMyRoomEditLayer::CheckValidSaveRoom @0x20e5490); floors
// 2+ must have none. RUAB00002 is the only diary in the full-client dataset.
const (
	roomDiaryCode = "RUAB00002"
	roomDoorCode  = "RUDO0002Z"
)

// ponytail: guessed default spots (diary near the back corner, door on the left
// wall); the user can move them in the editor.
var roomDefaultPlaced = []store.RoomPlaced{
	{Cd: roomDoorCode, X: 5, Y: 0, Z: 3, Dir: "FL"}, // z = height on the wall; z 3 stands on the floor (user-saved placement 2026-10-07)
	{Cd: roomDiaryCode, X: 2, Y: 2, Dir: "FR"},
}

// EnsureRoomLocked grants missing showcase codes and gives LEVEL_1 a default
// floor/wall (first seed) and door/diary (whenever none is placed). Caller holds accountsMu.
func EnsureRoomLocked(acc *store.Account) error {
	owned := map[string]int64{}
	for _, it := range acc.RoomItems {
		if _, ok := owned[it.Cd]; !ok {
			owned[it.Cd] = it.Seq
		}
	}
	fresh := len(acc.RoomItems) == 0
	items := slices.Clone(acc.RoomItems)
	seq := max(acc.NextRoomSeq, store.FirstRoomSeq)
	codes := ActiveStarter().StarterCodes // new accounts: the default floor, wall, door and diary (starter.json)
	if store.IsLab(acc.Aid) {
		codes = RoomShowcaseCodes
	}
	// Identity mode: a starter kit item is a gift (store.GiftPaid), so it recycles for nothing. Every new avatar gets the kit
	// again, so no delete-and-recreate loop sells it for Gems. Lab-guest marks nothing.
	var kitPaid int64
	if config.IdentityMode() {
		kitPaid = store.GiftPaid
	}
	for _, cd := range codes {
		// Seed only an empty room: re-granting missing codes would refill sold items (sell-back loop).
		if _, ok := owned[cd]; !ok && fresh {
			items = append(items, store.RoomItem{Seq: seq, Cd: cd, Paid: kitPaid})
			owned[cd] = seq
			seq++
		}
	}
	lay, ok := acc.Rooms[DefaultLevel]
	if !ok {
		lay = store.RoomLayout{Placed: []store.RoomPlaced{}}
	}
	if fresh {
		lay.Floor = store.RoomItem{Seq: owned[RoomFloorCode], Cd: RoomFloorCode}
		lay.Wall = store.RoomItem{Seq: owned[RoomWallCode], Cd: RoomWallCode}
	}
	used := map[int64]bool{}
	for _, l := range acc.Rooms {
		for _, p := range l.Placed {
			used[p.Seq] = true
		}
	}
	placed := slices.Clone(lay.Placed)
	for _, d := range roomDefaultPlaced {
		cat := d.Cd[2:4]
		seq, have := owned[d.Cd]
		if !have || slices.ContainsFunc(placed, func(p store.RoomPlaced) bool { return p.Cd[2:4] == cat }) || used[seq] {
			continue
		}
		d.Seq = seq
		placed = append(placed, d)
	}
	if len(items) == len(acc.RoomItems) && len(placed) == len(lay.Placed) && ok {
		return nil
	}
	lay.Placed = placed
	prevItems, prevNext, prevRooms := acc.RoomItems, acc.NextRoomSeq, acc.Rooms
	acc.RoomItems, acc.NextRoomSeq = items, seq
	acc.Rooms = maps.Clone(prevRooms)
	if acc.Rooms == nil {
		acc.Rooms = map[string]store.RoomLayout{}
	}
	acc.Rooms[DefaultLevel] = lay
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.RoomItems, acc.NextRoomSeq, acc.Rooms = prevItems, prevNext, prevRooms
		return err
	}
	return nil
}

// roomAccount resolves the requester and seeds it; on failure it has already
// written the response and returns nil. Caller must unlock accountsMu iff non-nil.
func roomAccount(w http.ResponseWriter, r *http.Request) *store.Account {
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return nil
	}
	if err := EnsureRoomLocked(acc); err != nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return nil
	}
	return acc
}

// InvenInteriorHandler serves GET inven/interior/items/all. priceOf gives the
// sell-back price and grade code per item (economy owns the table and sits above room).
func InvenInteriorHandler(priceOf func(store.RoomItem) (int64, string)) http.HandlerFunc {
	return InvenInteriorHandlerWithCategory(priceOf, RoomCategoryCode)
}

// InvenInteriorHandlerWithCategory serves GET inven/interior/items/all using catgOf to
// map each item code to its client categoryCode.
func InvenInteriorHandlerWithCategory(priceOf func(store.RoomItem) (int64, string), catgOf func(string) string) http.HandlerFunc {
	if catgOf == nil {
		catgOf = RoomCategoryCode
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			httpx.ServeNotFound(w)
			return
		}
		acc := roomAccount(w, r)
		if acc == nil {
			return
		}
		items := slices.Clone(acc.RoomItems)
		store.AccountsMu.Unlock()
		invenInteriorRows(w, items, priceOf, catgOf)
	}
}

func invenInteriorRows(w http.ResponseWriter, items []store.RoomItem, priceOf func(store.RoomItem) (int64, string), catgOf func(string) string) {
	type row struct {
		Seq            string `json:"seq"`
		Cd             string `json:"cd"`
		Price          int    `json:"price"`
		NewArrival     bool   `json:"newArrival,omitempty"`
		SpecialEffects string `json:"specialEffects,omitempty"`
		Grade          string `json:"grade"`
		CategoryCode   string `json:"categoryCode"`
	}
	rows := make([]row, 0, len(items))
	for _, it := range items {
		price, grade := priceOf(it)
		rows = append(rows, row{Seq: strconv.FormatInt(it.Seq, 10), Cd: it.Cd, Price: int(price), Grade: grade, CategoryCode: catgOf(it.Cd)})
	}
	body, _ := json.Marshal(map[string]any{"result": rows})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

func roomLevelNum(level string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(level, "LEVEL_"))
	return n
}

func HandleInvenDivideFloor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	var lays []store.RoomLayout
	maxFloor := acc.RoomMaxFloor()
	for n := 1; n <= maxFloor; n++ {
		lay, _ := roomLevelLayout(acc, "LEVEL_"+strconv.Itoa(n))
		lays = append(lays, lay)
	}
	store.AccountsMu.Unlock()
	out := make([][]string, 0, len(lays))
	for _, lay := range lays {
		used := []string{}
		for _, s := range []int64{lay.Floor.Seq, lay.Wall.Seq} {
			if s != 0 {
				used = append(used, strconv.FormatInt(s, 10))
			}
		}
		for _, p := range lay.Placed {
			used = append(used, strconv.FormatInt(p.Seq, 10))
		}
		out = append(out, used)
	}
	body, _ := json.Marshal(map[string]any{"result": out})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

type roomSaveRow struct {
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Z         int    `json:"z"`
	Direction string `json:"direction"`
	Seq       int64  `json:"seq"`
	Cd        string `json:"cd"`
	Superpose *struct {
		Seq []int64 `json:"seq"`
	} `json:"superpose"`
}

type roomSaveReq struct {
	DeleteItems   []int64       `json:"deleteItems"`
	ModifiedItems []roomSaveRow `json:"modifiedItems"`
	AdditionItems []roomSaveRow `json:"additionItems"`
	GroundLevel   string        `json:"groundLevel"`
}

const RoomSaveFalse = `{"result":false}`

func roomDirValid(d string) bool { return d == "FR" || d == "BR" || d == "BL" || d == "FL" }

func inRoomBounds(v int) bool { return v >= 0 && v <= maxRoomCoord }

// applyRoomSave validates req against the owner's items and returns the new
// layout for req.GroundLevel without mutating acc, or a non-empty refusal reason
// if anything is invalid.
func applyRoomSave(acc *store.Account, req roomSaveReq) (store.RoomLayout, string) {
	old, ok := roomLevelLayout(acc, req.GroundLevel)
	if !ok {
		return store.RoomLayout{}, "bad_level"
	}
	owned := make(map[int64]string, len(acc.RoomItems))
	for _, it := range acc.RoomItems {
		owned[it.Seq] = it.Cd
	}
	// Seqs used by other levels cannot be reused here (seq 0 is the shared default wall/floor art).
	elsewhere := map[int64]bool{}
	for lv, lay := range acc.Rooms {
		if lv == req.GroundLevel {
			continue
		}
		if lay.Floor.Seq != 0 {
			elsewhere[lay.Floor.Seq] = true
		}
		if lay.Wall.Seq != 0 {
			elsewhere[lay.Wall.Seq] = true
		}
		for _, p := range lay.Placed {
			elsewhere[p.Seq] = true
		}
	}
	lay := store.RoomLayout{Floor: old.Floor, Wall: old.Wall, Placed: slices.Clone(old.Placed)}
	if lay.Placed == nil {
		lay.Placed = []store.RoomPlaced{}
	}
	idx := func(seq int64) int {
		return slices.IndexFunc(lay.Placed, func(p store.RoomPlaced) bool { return p.Seq == seq })
	}
	rowOK := func(row roomSaveRow) (store.RoomPlaced, string) {
		cd, have := owned[row.Seq]
		if !have {
			return store.RoomPlaced{}, fmt.Sprintf("unowned:seq=%d,cd=%s", row.Seq, row.Cd)
		}
		if cd != row.Cd || len(cd) < 4 {
			return store.RoomPlaced{}, fmt.Sprintf("cd_mismatch:seq=%d,got=%s,want=%s", row.Seq, row.Cd, cd)
		}
		if !roomDirValid(row.Direction) {
			return store.RoomPlaced{}, fmt.Sprintf("bad_dir:seq=%d,dir=%q", row.Seq, row.Direction)
		}
		if !inRoomBounds(row.X) || !inRoomBounds(row.Y) || !inRoomBounds(row.Z) {
			return store.RoomPlaced{}, fmt.Sprintf("oob:seq=%d,x=%d,y=%d,z=%d", row.Seq, row.X, row.Y, row.Z)
		}
		p := store.RoomPlaced{Seq: row.Seq, Cd: cd, X: row.X, Y: row.Y, Z: row.Z, Dir: row.Direction}
		if row.Superpose != nil {
			for _, s := range row.Superpose.Seq {
				if _, have := owned[s]; !have {
					return store.RoomPlaced{}, fmt.Sprintf("superpose_unowned:seq=%d,sub=%d", row.Seq, s)
				}
			}
			p.Superpose = slices.Clone(row.Superpose.Seq)
		}
		return p, ""
	}

	for _, seq := range req.DeleteItems {
		if seq == 0 || seq == old.Floor.Seq || seq == old.Wall.Seq {
			continue // default or superseded floor/wall, not a furniture delete
		}
		i := idx(seq)
		if i < 0 {
			return store.RoomLayout{}, fmt.Sprintf("delete_missing:seq=%d", seq)
		}
		lay.Placed = slices.Delete(lay.Placed, i, i+1)
	}
	for _, row := range req.ModifiedItems {
		p, reason := rowOK(row)
		if reason != "" {
			return store.RoomLayout{}, "mod_" + reason
		}
		i := idx(row.Seq)
		if i < 0 {
			return store.RoomLayout{}, fmt.Sprintf("mod_missing:seq=%d", row.Seq)
		}
		lay.Placed[i] = p
	}
	for _, row := range req.AdditionItems {
		// Default floor/wall arrives as {seq: 0, cd: "RUTI..."/"RUWA..."} when resetting to
		// or keeping the client's default art (especially on floors 2+).
		if row.Seq == 0 && len(row.Cd) >= 4 && (row.Cd[2:4] == "WA" || row.Cd[2:4] == "TI") {
			if row.Cd[2:4] == "WA" {
				lay.Wall = store.RoomItem{}
			} else {
				lay.Floor = store.RoomItem{}
			}
			continue
		}
		if elsewhere[row.Seq] {
			return store.RoomLayout{}, fmt.Sprintf("add_elsewhere:seq=%d", row.Seq)
		}
		// Wall/floor changes arrive as bare {seq, cd} rows (no direction or position).
		if cd := owned[row.Seq]; cd == row.Cd && len(cd) >= 4 && (cd[2:4] == "WA" || cd[2:4] == "TI") {
			if cd[2:4] == "WA" {
				lay.Wall = store.RoomItem{Seq: row.Seq, Cd: cd}
			} else {
				lay.Floor = store.RoomItem{Seq: row.Seq, Cd: cd}
			}
			continue
		}
		p, reason := rowOK(row)
		if reason != "" {
			return store.RoomLayout{}, "add_" + reason
		}
		if idx(row.Seq) >= 0 {
			return store.RoomLayout{}, fmt.Sprintf("add_dup:seq=%d", row.Seq)
		}
		if len(lay.Placed) >= maxRoomPlaced {
			return store.RoomLayout{}, "add_max"
		}
		lay.Placed = append(lay.Placed, p)
	}
	return lay, ""
}

// readRoomBody reads a (possibly gzip) JSON request body into v.
func readRoomBody(r *http.Request, v any) ([]byte, error) {
	body := io.Reader(r.Body)
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		body = zr
	}
	raw, err := io.ReadAll(io.LimitReader(body, httpx.MaxJSONBody+1))
	if err == nil && len(raw) <= httpx.MaxJSONBody {
		_, err = httpx.UnmarshalNativeJSON(raw, v)
	}
	return raw, err
}

func HandleRoomSaveNew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	var req roomSaveReq
	raw, err := readRoomBody(r, &req)
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	defer store.AccountsMu.Unlock()
	if err != nil || len(raw) > httpx.MaxJSONBody {
		log.Printf("cherry: room save refused aid=%s reason=bad_body err=%v bytes=%d", acc.Aid, err, len(raw))
		httpx.WriteJSON(w, http.StatusOK, RoomSaveFalse)
		return
	}
	lay, reason := applyRoomSave(acc, req)
	if reason != "" {
		log.Printf("cherry: room save refused aid=%s level=%s reason=%s", acc.Aid, req.GroundLevel, reason)
		httpx.WriteJSON(w, http.StatusOK, RoomSaveFalse)
		return
	}
	prev := acc.Rooms
	acc.Rooms = maps.Clone(prev)
	acc.Rooms[req.GroundLevel] = lay
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.Rooms = prev
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// RoomDecorInfo returns the saved-layout roomInfo members for level, or nil to
// use the default empty room. aid=="" selects the requester (by cookie).
func RoomDecorInfo(r *http.Request, aid, level string) map[string]any {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	var acc *store.Account
	if aid == "" {
		acc = store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	} else {
		for _, a := range store.AllAccountsLocked() {
			if a.Aid == aid {
				acc = a
				break
			}
		}
	}
	if acc == nil || EnsureRoomLocked(acc) != nil {
		return nil
	}
	lay, ok := roomLevelLayout(acc, level)
	if !ok {
		return nil
	}
	info := roomLayoutInfo(lay)
	info["tileSize"] = acc.FloorTileSize(level)
	return info
}

// roomLayoutInfo renders a layout as the roomInfo members the client parses
// (also the body of a loaded preset slot).
func roomLayoutInfo(lay store.RoomLayout) map[string]any {
	tile := func(it store.RoomItem, def, typ string) map[string]any {
		if it.Seq == 0 {
			return map[string]any{"seq": "0", "cd": def, "type": typ}
		}
		return map[string]any{"seq": strconv.FormatInt(it.Seq, 10), "cd": it.Cd, "type": typ}
	}
	floorItem, wallItem, item := []any{}, []any{}, []any{}
	for _, p := range lay.Placed {
		row := map[string]any{"seq": strconv.FormatInt(p.Seq, 10), "cd": p.Cd, "direction": p.Dir, "x": p.X, "y": p.Y}
		switch p.Cd[2:4] {
		case "WD", "DO", "WI", "BW":
			row["z"] = p.Z
			wallItem = append(wallItem, row)
		case "TD":
			floorItem = append(floorItem, row)
		default:
			sup := make([]string, 0, len(p.Superpose))
			for _, s := range p.Superpose {
				sup = append(sup, strconv.FormatInt(s, 10))
			}
			row["superpose"] = map[string]any{"seq": sup}
			item = append(item, row)
		}
	}
	return map[string]any{
		"floor": tile(lay.Floor, RoomFloorCode, "floorTile"), "wall": tile(lay.Wall, RoomWallCode, "wallTile"),
		"floorItem": floorItem, "wallItem": wallItem, "item": item,
	}
}

// roomLevelLayout returns the saved layout for level, or an empty one (floor/wall
// seq 0 = client default art) for an unsaved owned floor 1..acc.RoomMaxFloor().
func roomLevelLayout(acc *store.Account, level string) (store.RoomLayout, bool) {
	if lay, ok := acc.Rooms[level]; ok {
		return lay, true
	}
	n := roomLevelNum(level)
	if !RoomLevelValid(level) || n < 1 || n > acc.RoomMaxFloor() {
		return store.RoomLayout{}, false
	}
	return store.RoomLayout{Placed: []store.RoomPlaced{}}, true
}

// ponytail: nine free slots instead of purchasable ones. The panel builds one
// cell per availableSlotCount (3 per scrolling row) and never shows a buy cell
// (ResMyRoomPresetSlotList always leaves its canBuy flag 0), so slot/price and
// slot/buy are unreachable from the stock UI and not served.
const roomPresetSlots = 9

type roomPresetReq struct {
	roomSaveReq
	TileSize           int    `json:"tileSize"`
	RepresentImagePath string `json:"representImagePath"`
}

func presetSlotNum(path, prefix string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(path, prefix))
	return n, err == nil && n >= 1 && n <= roomPresetSlots
}

// HandleRoomPresetSave serves POST /v4/room/preset/save/<n>. The body is the
// editor's whole current state as additionItems (wall, floor, every placed row),
// so the snapshot is built by applying it to an empty level.
func HandleRoomPresetSave(w http.ResponseWriter, r *http.Request) {
	n, ok := presetSlotNum(r.URL.Path, "/v4/room/preset/save/")
	if r.Method != http.MethodPost || !ok {
		httpx.ServeNotFound(w)
		return
	}
	var req roomPresetReq
	raw, err := readRoomBody(r, &req)
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	defer store.AccountsMu.Unlock()
	if err != nil || len(raw) > httpx.MaxJSONBody || len(req.RepresentImagePath) > 1024 || req.TileSize < 0 || req.TileSize > maxRoomCoord {
		log.Printf("cherry: room preset save refused aid=%s slot=%d reason=bad_body err=%v bytes=%d tileSize=%d", acc.Aid, n, err, len(raw), req.TileSize)
		httpx.WriteJSON(w, http.StatusOK, RoomSaveFalse)
		return
	}
	// Shadow account: the level starts empty so every row is a plain addition.
	shadow := *acc
	shadow.Rooms = maps.Clone(acc.Rooms)
	if shadow.Rooms == nil {
		shadow.Rooms = map[string]store.RoomLayout{}
	}
	shadow.Rooms[req.GroundLevel] = store.RoomLayout{Placed: []store.RoomPlaced{}}
	req.DeleteItems, req.ModifiedItems = nil, nil
	// An unchanged default wall/floor (floors 2+) comes as seq 0: keep it as the default.
	req.AdditionItems = slices.DeleteFunc(req.AdditionItems, func(row roomSaveRow) bool { return row.Seq == 0 })
	// The thumbnail must be a picture this account uploaded (none is the stock default).
	if req.RepresentImagePath != "" && !store.MediaOwnedBy(req.RepresentImagePath, acc.Aid) {
		log.Printf("cherry: room preset save refused aid=%s level=%s slot=%d reason=unowned_image", acc.Aid, req.GroundLevel, n)
		httpx.WriteJSON(w, http.StatusOK, RoomSaveFalse)
		return
	}
	lay, reason := applyRoomSave(&shadow, req.roomSaveReq)
	if reason != "" {
		log.Printf("cherry: room preset save refused aid=%s level=%s slot=%d reason=%s", acc.Aid, req.GroundLevel, n, reason)
		httpx.WriteJSON(w, http.StatusOK, RoomSaveFalse)
		return
	}
	slot := strconv.Itoa(n)
	nextPresets := maps.Clone(acc.Presets)
	if nextPresets == nil {
		nextPresets = map[string]store.RoomPreset{}
	}
	oldImg := nextPresets[slot].Image
	nextPresets[slot] = store.RoomPreset{Layout: lay, Level: req.GroundLevel, Image: req.RepresentImagePath, TileSize: req.TileSize}
	var superseded []string
	if oldImg != "" && oldImg != req.RepresentImagePath {
		superseded = []string{oldImg}
	}
	if err := store.SaveRoomPresetsLocked(acc, nextPresets, superseded...); err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// HandleRoomPresetRemove serves POST /v4/room/preset/remove/<n> (the client
// clears a filled slot before overwriting it).
func HandleRoomPresetRemove(w http.ResponseWriter, r *http.Request) {
	n, ok := presetSlotNum(r.URL.Path, "/v4/room/preset/remove/")
	if r.Method != http.MethodPost || !ok {
		httpx.ServeNotFound(w)
		return
	}
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	defer store.AccountsMu.Unlock()
	slot := strconv.Itoa(n)
	if old, have := acc.Presets[slot]; have {
		nextPresets := maps.Clone(acc.Presets)
		delete(nextPresets, slot)
		var superseded []string
		if old.Image != "" {
			superseded = []string{old.Image}
		}
		if err := store.SaveRoomPresetsLocked(acc, nextPresets, superseded...); err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// HandleRoomPresetList serves GET /v4/room/preset/list (editor SAVE panel). The
// client re-requests until availableSlotCount > 0 (CheckPresetSlotData).
func HandleRoomPresetList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	type slot struct {
		PresetSeq          int    `json:"presetSeq"`
		RepresentImagePath string `json:"representImagePath"`
		TileSize           int    `json:"tileSize"`
		Openable           bool   `json:"openable"`
	}
	slots := []slot{}
	for n := 1; n <= roomPresetSlots; n++ {
		if p, ok := acc.Presets[strconv.Itoa(n)]; ok {
			slots = append(slots, slot{n, p.Image, p.TileSize, true})
		}
	}
	store.AccountsMu.Unlock()
	body, _ := json.Marshal(map[string]any{"result": map[string]any{"availableSlotCount": roomPresetSlots, "slots": slots}})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

// HandleRoomPresetFind serves GET /v4/room/preset/find/<n> (panel LOAD mode,
// tapping a filled slot). The client applies result as a roomInfo-shaped layout
// in the editor (LoadPresetMapFromJson); a tileSize larger than the current room
// is refused client-side. The user then saves through the normal editor SAVE.
func HandleRoomPresetFind(w http.ResponseWriter, r *http.Request) {
	n, ok := presetSlotNum(r.URL.Path, "/v4/room/preset/find/")
	if r.Method != http.MethodGet || !ok {
		httpx.ServeNotFound(w)
		return
	}
	acc := roomAccount(w, r)
	if acc == nil {
		return
	}
	p, have := acc.Presets[strconv.Itoa(n)]
	store.AccountsMu.Unlock()
	if !have {
		httpx.WriteJSON(w, http.StatusOK, `{"errorCode":"404"}`)
		return
	}
	info := roomLayoutInfo(p.Layout)
	info["tileSize"] = p.TileSize
	body, _ := json.Marshal(map[string]any{"result": info})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

const (
	RoomFloorCode = "RUTI000EW"
	RoomWallCode  = "RUWA000HR" // 121400639: has wall_l_1.png and wall_r_1.png
)

// RoomPartyFloors is the default floor count for accounts that have not unlocked 3F (1F and 2F free).
// MaxRoomFloors is the highest floor count supported by the client and Room Party (3F).
const (
	RoomPartyFloors = store.DefaultRoomFloors
	MaxRoomFloors   = store.MaxRoomFloors
)

// AccountMaxFloor returns the unlocked floor count (2 or 3) for aid, or for the requester when aid == "".
func AccountMaxFloor(r *http.Request, aid string) int {
	if aid != "" {
		if acc, ok := store.AccountByAvatarID(aid); ok {
			return acc.Remodel.RoomMaxFloor()
		}
		return RoomPartyFloors
	}
	if r != nil {
		if acc, ok := store.AccountForRequest(r); ok {
			return acc.Remodel.RoomMaxFloor()
		}
	}
	return RoomPartyFloors
}

// HostMaxFloor returns the unlocked floor count (2 or 3) for a numeric host avatar id.
func HostMaxFloor(aid uint64) int {
	if acc, ok := store.AccountByAvatarID(strconv.FormatUint(aid, 10)); ok {
		return acc.Remodel.RoomMaxFloor()
	}
	return RoomPartyFloors
}

// HostRoomTileSize returns the host's LEVEL_1 room tileSize (12..36), used to compute
// Room Party visitor capacity matching RoomPartyService::GetMaxVisitor.
func HostRoomTileSize(aid uint64) int {
	if acc, ok := store.AccountByAvatarID(strconv.FormatUint(aid, 10)); ok {
		return acc.Remodel.FloorTileSize("LEVEL_1")
	}
	return store.DefaultRoomTileSize
}

// HandleGroundLevelStatus serves GET room/groundlevel/status/<aid>, the Remodeling Shop's floor level
// (NaDispatcherRoom::ResRoomGroundLevelStatus 0x1a8771c). The client strips "LEVEL_" from ownMaxGroundLevel
// and atoi's the rest; that number selects the shop tier (11741 → NaRemodelingShopLayer::LoadCurrentLevelShop).
func HandleGroundLevelStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	aid := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/room/groundlevel/status/"), "/")
	maxFloor := AccountMaxFloor(r, aid)
	petJSON(w, map[string]any{"ownMaxGroundLevel": "LEVEL_" + strconv.Itoa(maxFloor)})
}

// RoomLevelValid accepts LEVEL_<n>.
func RoomLevelValid(s string) bool {
	n, ok := strings.CutPrefix(s, "LEVEL_")
	if !ok || n == "" {
		return false
	}
	for _, c := range n {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
