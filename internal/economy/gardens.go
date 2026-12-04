package economy

import (
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/opdata"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

// Garden maps (data/gardens.json). A Garden shows the map of its owner: the room-enter reply names it
// (lpn observer.go), so visitors see the owner's map. Every stem is a Garden pack the client downloads.

// Gardens is data/gardens.json: the Garden map list. The stems come from the client's Garden packs;
// the labels are Cherry-made.
//
//	default      the map stem a Garden shows when its owner has no override
//	gardens[]    {map, label, name, landscape, generated, fish}: the maps an owner may choose. map is the stem:
//	             digits only, unique in the file. label is a plain reading of it for the staff tool (2401290846
//	             is 2024-01-29 08:46).
//	             landscape is optional: the item code that switches a Garden to this map (landscape.go), unique
//	             in the file. A landscape needs a name, its shop and editor name.
//	             generated marks a landscape with no archive folder: Cherry serves its item files.
//	             fish is the map's fishing spot, optional: a map without it has no fish spot.
//	             sky is the backdrop of the map's generated landscape thumbnail: two colours ("#rrggbb") and whether
//	             the walls carry stars. Required for generated; optional otherwise. Cherry-made: the archive holds no
//	             sky, so these are hand-set colours (landscape-gen-20261026, v6 palettes).
//
// The default must be one of gardens[]. An owner's override is set with /admin/garden; an override that
// is no longer listed falls back to the default.
type Gardens struct {
	opdata.Provenance
	Default string        `json:"default"`
	NPCs    []GardenNPC   `json:"npcs,omitempty"`
	Gardens []GardenEntry `json:"gardens"`
}

// GardenNPC is one default Garden NPC in gardens.json: kind name, starter item code, and default map tile.
type GardenNPC struct {
	NPC  string `json:"npc"`
	Item string `json:"item"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
}

// GardenNPCOverride moves one Garden NPC kind to (x, y) on a specific map whose scenery hits the default tile.
type GardenNPCOverride struct {
	NPC string `json:"npc"`
	X   int    `json:"x"`
	Y   int    `json:"y"`
}

// GardenEntry is one map in the list.
type GardenEntry struct {
	Map       string              `json:"map"`
	Label     string              `json:"label"`
	Name      string              `json:"name,omitempty"`
	Landscape string              `json:"landscape,omitempty"`
	Generated bool                `json:"generated,omitempty"`
	Fish      *GardenFish         `json:"fish,omitempty"`
	MoreFish  []GardenFish        `json:"moreFish,omitempty"`
	Sky       *GardenSky          `json:"sky,omitempty"`
	NPCs      []GardenNPCOverride `json:"npcs,omitempty"`
}

// GardenNPCSpec is the client-fixed metadata of one editable Garden NPC kind (libgame.so 10.1:
// NaGardenNpcManager::CreateInteriorNpc 0x1f78a64, category table qword_3D01050).
type GardenNPCSpec struct {
	Kind     string // operator-facing name in gardens.json
	Category string // 2-letter Garden item category (GU<Category>...)
	Label    string // fallback display label for shop/catalog
	NPCIndex uint64 // NpcAppearance.npc_index
	Serial   uint64 // fixed GardenNpc.serial (101 essence, 102 ore, 104-116 decor)
	W, H     int    // starter item footprint in tiles (+x, +y from anchor); 0 for backdrop-only
	Ground   bool   // checked for ground footprint overlap against other ground NPCs
}

var gardenNPCSpecs = []GardenNPCSpec{
	{Kind: "essence", Category: "ET", Label: "Garden Tree", NPCIndex: 0x302000B, Serial: 101, W: 4, H: 4, Ground: true},
	{Kind: "ore", Category: "OR", Label: "Garden Crystal", NPCIndex: 0x302000C, Serial: 102, W: 4, H: 4, Ground: true},
	{Kind: "house", Category: "HO", Label: "Garden House", NPCIndex: 0x3020001, Serial: 104, W: 8, H: 8, Ground: true},
	{Kind: "mailbox", Category: "MB", Label: "Garden Mailbox", NPCIndex: 0x3020002, Serial: 105, W: 2, H: 2, Ground: true},
	{Kind: "footprint", Category: "FS", Label: "Footprint Pad", NPCIndex: 0x302000A, Serial: 106, W: 2, H: 2, Ground: true},
	{Kind: "warpstone", Category: "SS", Label: "Warp Stone", NPCIndex: 0x3020003, Serial: 107, W: 2, H: 2, Ground: true},
	{Kind: "warphole", Category: "GH", Label: "Warp Hole", NPCIndex: 0x3020004, Serial: 108, W: 3, H: 3, Ground: true},
	{Kind: "bench", Category: "BH", Label: "Garden Bench", NPCIndex: 0x3020006, Serial: 109, W: 5, H: 2, Ground: true},
	{Kind: "circle", Category: "CI", Label: "Circle Sign", NPCIndex: 0x3020007, Serial: 110, W: 2, H: 1, Ground: true},
	{Kind: "workshop", Category: "FC", Label: "Garden Workshop", NPCIndex: 0x3020008, Serial: 111, W: 4, H: 5, Ground: true},
	{Kind: "event", Category: "EV", Label: "Event Balloons", NPCIndex: 0x3020009, Serial: 112, W: 2, H: 2, Ground: false},
	{Kind: "bell", Category: "BL", Label: "Garden Bell", NPCIndex: 0x302000D, Serial: 113, W: 2, H: 2, Ground: true},
	{Kind: "music", Category: "MG", Label: "Garden Music", NPCIndex: 0x3020010, Serial: 114, W: 3, H: 3, Ground: true},
	{Kind: "weather", Category: "EF", Label: "Garden Weather", NPCIndex: 0x3020011, Serial: 115, W: 1, H: 1, Ground: true},
	{Kind: "mood", Category: "BP", Label: "Garden Mood", NPCIndex: 0x3020012, Serial: 116, W: 0, H: 0, Ground: false},
}

// GardenNPCSpecByKind returns the client spec for one Garden NPC kind name.
func GardenNPCSpecByKind(kind string) (GardenNPCSpec, bool) {
	for _, s := range gardenNPCSpecs {
		if s.Kind == kind {
			return s, true
		}
	}
	return GardenNPCSpec{}, false
}

// GardenNPCSpecByCategory returns the client spec for a 2-letter Garden category (e.g. "HO", "MG", "EF").
func GardenNPCSpecByCategory(cat string) (GardenNPCSpec, bool) {
	for _, s := range gardenNPCSpecs {
		if s.Category == cat {
			return s, true
		}
	}
	return GardenNPCSpec{}, false
}

// GardenSky is a map's backdrop (thumbs.Sky): the wall colour at the top and at the bottom edge, and whether the
// walls carry the map's star sprites (only the night, dusk and moonblue skies do in the v6 pictures).
type GardenSky struct {
	Top    string `json:"top"`
	Bottom string `json:"bottom"`
	Stars  bool   `json:"stars,omitempty"`
}

// thumbSky parses the two colours of s; the error names the value that is not "#rrggbb".
func (s GardenSky) thumbSky() (thumbs.Sky, error) {
	top, err := parseSkyColour(s.Top)
	if err != nil {
		return thumbs.Sky{}, err
	}
	bottom, err := parseSkyColour(s.Bottom)
	if err != nil {
		return thumbs.Sky{}, err
	}
	return thumbs.Sky{Top: top, Bottom: bottom, Stars: s.Stars}, nil
}

// parseSkyColour reads "#rrggbb" (six hex digits, either case) as an opaque colour.
func parseSkyColour(s string) (color.NRGBA, error) {
	if len(s) != 7 || s[0] != '#' {
		return color.NRGBA{}, fmt.Errorf("colour %q must be #rrggbb", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("colour %q must be #rrggbb", s)
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, nil
}

// GardenFish is a map's fish spot: the map object the fish spot links to (host, its item code), by
// that object's dword@0 (idx, the high half of its serial) and its tile (x, y). The object must already
// be on the map: the client links the spot to it and does not place a copy (lpn garden_gather.go).
type GardenFish struct {
	Host string `json:"host"`
	Idx  uint64 `json:"idx"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
}

// MaxMoreFish caps a map's extra fish spots; lpn gives them the GardenNpc serials after the layout NPCs'.
const MaxMoreFish = 40

func (f GardenFish) valid() bool {
	return f.Host != "" && f.Idx > 0 && f.X >= 0 && f.X <= 59 && f.Y >= 0 && f.Y <= 59
}

// FishSpots is the map's fish spots: fish, then moreFish. Each links to its own water object, so a tap on
// any of them casts.
func (e GardenEntry) FishSpots() []GardenFish {
	if e.Fish == nil {
		return nil
	}
	return append([]GardenFish{*e.Fish}, e.MoreFish...)
}

var gardensFile = opdata.New("gardens.json", data.GardensJSON, checkGardens, nil)

// ReferencedGardenPacks returns the "<dir>/<stem>.mworldpack" names referenced by the active gardens.json.
func ReferencedGardenPacks() []string {
	g := gardensFile.Get()
	out := make([]string, 0, len(g.Gardens)+1)
	if g.Default != "" {
		out = append(out, "garden/"+g.Default+".mworldpack")
	}
	for _, e := range g.Gardens {
		if e.Map != "" {
			out = append(out, "garden/"+e.Map+".mworldpack")
		}
	}
	return out
}

// checkGardens: every map is digits only and listed once, a landscape is a landscape item code listed
// once and named, generated needs a landscape, a fish spot names a host, a dword@0 above 0 and a tile on
// the map, and the default is one of them.
func checkGardens(g *Gardens) error {
	if err := g.CheckOrigin("mixed"); err != nil {
		return err
	}
	seen := map[string]bool{}
	landscapes := map[string]bool{}
	for i, e := range g.Gardens {
		if _, err := strconv.ParseUint(e.Map, 10, 64); err != nil {
			return fmt.Errorf("gardens[%d]: map %q must be digits", i+1, e.Map)
		}
		if seen[e.Map] {
			return fmt.Errorf("gardens[%d]: map %s is listed twice", i+1, e.Map)
		}
		seen[e.Map] = true
		if e.Landscape != "" {
			if _, ok := landscapeItemID(e.Landscape); !ok {
				return fmt.Errorf("gardens[%d]: landscape %q must be a GULS item code (GULS and five base-36 digits)", i+1, e.Landscape)
			}
			if landscapes[e.Landscape] {
				return fmt.Errorf("gardens[%d]: landscape %s is listed twice", i+1, e.Landscape)
			}
			landscapes[e.Landscape] = true
			if e.Name == "" {
				return fmt.Errorf("gardens[%d]: landscape %s needs a name", i+1, e.Landscape)
			}
		}
		if e.Generated && e.Landscape == "" {
			return fmt.Errorf("gardens[%d]: generated needs a landscape", i+1)
		}
		if e.Generated && e.Sky == nil {
			return fmt.Errorf("gardens[%d]: map %s: generated needs a sky", i+1, e.Map)
		}
		if e.Sky != nil {
			if _, err := e.Sky.thumbSky(); err != nil {
				return fmt.Errorf("gardens[%d]: map %s: sky %v", i+1, e.Map, err)
			}
		}
		// A Cherry-made landscape takes an id from Cherry's own block and an original never does, so the two
		// can never be confused (assets.IsCherryItem; the asset uploader keeps that block out of static/).
		if id, _ := landscapeItemID(e.Landscape); e.Landscape != "" && e.Generated != assets.IsCherryItem(id) {
			return fmt.Errorf("gardens[%d]: landscape %s: generated items use ids %d..%d, originals never do", i+1, e.Landscape, assets.CherryItemFirst, assets.CherryItemLast)
		}
		if f := e.Fish; f != nil && !f.valid() {
			return fmt.Errorf("gardens[%d]: fish needs a host, an idx above 0 and a tile in 0..59", i+1)
		}
		if len(e.MoreFish) > 0 && e.Fish == nil {
			return fmt.Errorf("gardens[%d]: moreFish needs fish", i+1)
		}
		if len(e.MoreFish) > MaxMoreFish {
			return fmt.Errorf("gardens[%d]: at most %d moreFish", i+1, MaxMoreFish)
		}
		links := map[GardenFish]bool{}
		for j, f := range e.FishSpots() {
			if !f.valid() {
				return fmt.Errorf("gardens[%d]: moreFish[%d] needs a host, an idx above 0 and a tile in 0..59", i+1, j)
			}
			if links[GardenFish{Host: f.Host, Idx: f.Idx}] {
				return fmt.Errorf("gardens[%d]: fish spot %s idx %d is listed twice", i+1, f.Host, f.Idx)
			}
			links[GardenFish{Host: f.Host, Idx: f.Idx}] = true
		}
	}
	if !seen[g.Default] {
		return fmt.Errorf("default %q is not in gardens", g.Default)
	}
	if err := checkGardenNPCs(g); err != nil {
		return err
	}
	return nil
}

// checkGardenNPCs validates the default NPC layout and every map's per-map tile overrides. An older
// override file without npcs (and no per-map overrides) is accepted and falls back to the embedded layout.
func checkGardenNPCs(g *Gardens) error {
	if len(g.NPCs) == 0 {
		for i, e := range g.Gardens {
			if len(e.NPCs) > 0 {
				return fmt.Errorf("gardens[%d]: map %s has npc overrides without top-level npcs", i+1, e.Map)
			}
		}
		return nil
	}
	basePos := make(map[string][2]int, len(gardenNPCSpecs))
	for i, n := range g.NPCs {
		spec, ok := GardenNPCSpecByKind(n.NPC)
		if !ok {
			return fmt.Errorf("npcs[%d]: unknown npc kind %q", i+1, n.NPC)
		}
		if _, dup := basePos[n.NPC]; dup {
			return fmt.Errorf("npcs[%d]: npc %q is listed twice", i+1, n.NPC)
		}
		id, ok := itemcode.ID(n.Item)
		if !ok || len(n.Item) != 9 || n.Item[:2] != "GU" || n.Item[2:4] != spec.Category || assets.IsCherryItem(id) {
			return fmt.Errorf("npcs[%d]: npc %q item %q must be an original GU%s item code", i+1, n.NPC, n.Item, spec.Category)
		}
		basePos[n.NPC] = [2]int{n.X, n.Y}
	}
	for _, spec := range gardenNPCSpecs {
		if _, ok := basePos[spec.Kind]; !ok {
			return fmt.Errorf("npcs: missing required npc kind %q", spec.Kind)
		}
	}
	if err := checkGardenNPCLayout("default", basePos); err != nil {
		return err
	}
	for i, e := range g.Gardens {
		if len(e.NPCs) == 0 {
			continue
		}
		merged := make(map[string][2]int, len(basePos))
		for k, v := range basePos {
			merged[k] = v
		}
		ovSeen := map[string]bool{}
		for j, ov := range e.NPCs {
			if _, ok := GardenNPCSpecByKind(ov.NPC); !ok {
				return fmt.Errorf("gardens[%d]: map %s npcs[%d]: unknown npc kind %q", i+1, e.Map, j+1, ov.NPC)
			}
			if ovSeen[ov.NPC] {
				return fmt.Errorf("gardens[%d]: map %s npcs[%d]: npc %q is overridden twice", i+1, e.Map, j+1, ov.NPC)
			}
			ovSeen[ov.NPC] = true
			merged[ov.NPC] = [2]int{ov.X, ov.Y}
		}
		if err := checkGardenNPCLayout("map "+e.Map, merged); err != nil {
			return err
		}
	}
	return nil
}

// checkGardenNPCLayout verifies every NPC stays inside the 60x60 Garden grid, no two ground NPCs
// overlap, and the owner (30,39) and visitor (34,36) spawn tiles stay clear.
func checkGardenNPCLayout(scope string, pos map[string][2]int) error {
	spawns := [][2]int{{30, 39}, {34, 36}}
	taken := map[[2]int]string{}
	for _, spec := range gardenNPCSpecs {
		xy := pos[spec.Kind]
		x, y := xy[0], xy[1]
		if x < 0 || x > 59 || y < 0 || y > 59 {
			return fmt.Errorf("%s: npc %q tile (%d,%d) is outside 0..59", scope, spec.Kind, x, y)
		}
		if spec.W > 0 && x+spec.W > 60 || spec.H > 0 && y+spec.H > 60 {
			return fmt.Errorf("%s: npc %q footprint %dx%d at (%d,%d) extends outside 0..59", scope, spec.Kind, spec.W, spec.H, x, y)
		}
		for dx := 0; dx < spec.W; dx++ {
			for dy := 0; dy < spec.H; dy++ {
				tile := [2]int{x + dx, y + dy}
				for _, sp := range spawns {
					if tile == sp {
						return fmt.Errorf("%s: npc %q at (%d,%d) covers spawn tile (%d,%d)", scope, spec.Kind, x, y, sp[0], sp[1])
					}
				}
				if spec.Ground {
					if other, hit := taken[tile]; hit {
						return fmt.Errorf("%s: npc %q overlaps %q at (%d,%d)", scope, spec.Kind, other, tile[0], tile[1])
					}
					taken[tile] = spec.Kind
				}
			}
		}
	}
	return nil
}

var (
	embeddedGardenNPCsOnce sync.Once
	embeddedGardenNPCsList []GardenNPC
)

func activeGardenNPCs(g *Gardens) []GardenNPC {
	if len(g.NPCs) > 0 {
		return g.NPCs
	}
	embeddedGardenNPCsOnce.Do(func() {
		var def Gardens
		if err := json.Unmarshal(data.GardensJSON, &def); err == nil {
			embeddedGardenNPCsList = def.NPCs
		}
	})
	return embeddedGardenNPCsList
}

// gardenSky is the backdrop of map stem for its generated landscape thumbnail; an error when the map has none.
func gardenSky(stem string) (thumbs.Sky, error) {
	g := gardensFile.Get()
	i := slices.IndexFunc(g.Gardens, func(e GardenEntry) bool { return e.Map == stem })
	if i < 0 || g.Gardens[i].Sky == nil {
		return thumbs.Sky{}, fmt.Errorf("garden map %s has no sky", stem)
	}
	return g.Gardens[i].Sky.thumbSky()
}

// GardenFishSpots is the fish spots of map stem (GardenEntry.FishSpots); none when the map has none or is not listed.
func GardenFishSpots(stem string) []GardenFish {
	g := gardensFile.Get()
	i := slices.IndexFunc(g.Gardens, func(e GardenEntry) bool { return e.Map == stem })
	if i < 0 {
		return nil
	}
	return g.Gardens[i].FishSpots()
}

// DefaultGardenMap is the map stem a Garden shows without an override.
func DefaultGardenMap() string { return gardensFile.Get().Default }

// GardenMap is the map stem the Garden of ownerAid shows: the owner's override while it is still listed,
// else the default.
func GardenMap(ownerAid string) string {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	return gardenMapLocked(store.AccountByAidLocked(ownerAid))
}

// gardenMapLocked is the map acc's Garden shows; acc may be nil. The caller holds AccountsMu.
func gardenMapLocked(acc *store.Account) string {
	g := gardensFile.Get()
	if acc != nil && gardenListed(g, acc.GardenMap) {
		return acc.GardenMap
	}
	return g.Default
}

// gardenListed reports whether stem is one of the maps in g (an empty stem never is).
func gardenListed(g *Gardens, stem string) bool {
	return slices.ContainsFunc(g.Gardens, func(e GardenEntry) bool { return e.Map == stem })
}

// POST /admin/garden sets the Garden map an owner shows. map "" clears the override, so the default
// applies again. A map that is not in gardens.json, and an unknown aid, are refused (400):
//
//	curl -X POST http://127.0.0.1:8099/admin/garden -d "{\"aid\":\"1001\",\"map\":\"1908231803\"}"
//	curl -X POST http://127.0.0.1:8099/admin/garden -d "{\"aid\":\"1001\",\"map\":\"\"}"
//
// The reply is the map the Garden shows now: {"aid":..., "map":...}.
func handleAdminGarden(w http.ResponseWriter, r *http.Request) {
	if !adminLoopback(r) {
		httpx.ServeNotFound(w)
		return
	}
	var req struct {
		Aid string `json:"aid"`
		Map string `json:"map"`
	}
	if !readAdminJSON(r, &req) || (req.Map != "" && !gardenListed(gardensFile.Get(), req.Map)) {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(req.Aid)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	prev := acc.GardenMap
	acc.GardenMap = req.Map
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.GardenMap = prev
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteObj(w, map[string]any{"aid": acc.Aid, "map": gardenMapLocked(acc)})
}
