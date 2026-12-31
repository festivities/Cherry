package lpn

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/economy"
	"cherry/internal/opdata"
)

// Squares is data/squares.json: the Squares in the Square list (rc_themelist_res) and the map and spawn
// each one loads (rc_room_enter_res, relaystart). Theme is the world type the client keys on (ThemeId).
type Squares struct {
	opdata.Provenance
	Squares []Square `json:"squares"`
}

// Square is one entry of data/squares.json. Names are Cherry's choice from the client's string table
// (LINE City 9050, LINE Café 9018); Map is a folder under files/world, MapSize its tiles per side and
// Spawn its AVATAR_START tile. Only visible entries are listed or enterable.
type Square struct {
	Theme    uint64 `json:"theme"`
	Name     string `json:"name"`
	ListName string `json:"list_name"`
	Map      string `json:"map"`
	MapSize  uint64 `json:"map_size"`
	Spawn    Tile   `json:"spawn"`
	Index    uint64 `json:"index"`
	Visible  bool   `json:"visible"`
	// Icon is the list picture, a path under the device files/ tree (theme_info IconPath): the client draws it only
	// when that file is on the device, so it names an animation-list file (animation/world_icon/...); "" keeps the
	// client's default picture.
	Icon string `json:"icon,omitempty"`
	// Seasons are other revisions of the Square's map for game-day windows (MM-DD, JST, inclusive; a window may wrap
	// the year end). A room keeps the map it opened with (squareRoom.square), so a window that starts or ends while
	// players are in a room only reaches new rooms.
	Seasons []SquareSeason `json:"seasons,omitempty"`
}

// SquareSeason is one seasonal map of a Square: Map, MapSize and Spawn replace the Square's own in its window.
type SquareSeason struct {
	Name    string `json:"name"`
	Start   string `json:"start"`
	End     string `json:"end"`
	Map     string `json:"map"`
	MapSize uint64 `json:"map_size"`
	Spawn   Tile   `json:"spawn"`
}

// monthDay parses "MM-DD" as MMDD (any day 1-31 of a month; 02-29 is accepted).
func monthDay(s string) (int, bool) {
	t, err := time.Parse("01-02", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return int(t.Month())*100 + t.Day(), true
}

// contains reports whether game day md (MMDD) is in the window, which may wrap the year end.
func (ss SquareSeason) contains(md int) bool {
	start, _ := monthDay(ss.Start)
	end, _ := monthDay(ss.End)
	if start <= end {
		return md >= start && md <= end
	}
	return md >= start || md <= end
}

// at is the Square as it is on game day md: its season's map, size and spawn while one holds, else its own.
func (sq Square) at(md int) Square {
	for _, ss := range sq.Seasons {
		if ss.contains(md) {
			sq.Map, sq.MapSize, sq.Spawn = ss.Map, ss.MapSize, ss.Spawn
			break
		}
	}
	return sq
}

// current is the visible Square with that theme as it is today (entry, then at the game day of economy.NowFunc).
func (s *Squares) current(theme uint64) Square {
	return s.entry(theme).at(economy.GameMonthDay(economy.NowFunc()))
}

// Tile is a map tile (wx, wy).
type Tile struct {
	X uint64 `json:"x"`
	Y uint64 `json:"y"`
}

// squaresFile is hot: the list and every enter read it anew, and an open room keeps the Square it opened with. The patcher's
// map list follows it too (cmd/cherry listMapPacks); a phone gets a map that is new in the list at its next app start.
var squaresFile = opdata.NewHot("squares.json", data.SquaresJSON, checkSquares, verifySquares)

func init() { opdata.Link(countdownFile, squaresFile, countdownFitsSquares) }

// ReferencedSquarePacks returns the "world/<stem>.mworldpack" names referenced by the active squares.json (including all
// seasonal map revisions).
func ReferencedSquarePacks() []string {
	s := squaresFile.Get()
	var out []string
	for _, sq := range s.Squares {
		if sq.Map != "" {
			out = append(out, "world/"+sq.Map+".mworldpack")
		}
		for _, ss := range sq.Seasons {
			if ss.Map != "" {
				out = append(out, "world/"+ss.Map+".mworldpack")
			}
		}
	}
	return out
}

// verifySquares refuses a Square or season map the bucket's pack index does not list: the client would wait for a map
// it never receives. Without an index to ask (no store, streaming data unreadable) nothing is checked.
func verifySquares(s *Squares) error {
	for _, sq := range s.Squares {
		maps := []string{sq.Map}
		for _, ss := range sq.Seasons {
			maps = append(maps, ss.Map)
		}
		for _, m := range maps {
			if has, ok := assets.Archive.HasPack("world", m+".mworldpack"); ok && !has {
				return fmt.Errorf("theme %d: map %s is not in the bucket's pack index (world/%s.mworldpack)", sq.Theme, m, m)
			}
		}
	}
	return nil
}

// LoadOperatorData loads the game-connection operator data (squares.json, countdown.json) at startup.
func LoadOperatorData() error {
	for _, load := range []func() error{squaresFile.Load, countdownFile.Load} {
		if err := load(); err != nil {
			return err
		}
	}
	return nil
}

// checkSquares: unique themes, names and map folder set, spawn inside the map, and the two Squares that carry
// NPCs listed on their own maps: Treasure Island (theme 6: fishing, Soff, Treasure World) and LINE City (theme 1: the
// race and the Ride Point shop). Themes are world types 1-31 except 2: the client builds the Square chat bar only for
// those. Themes 28-31 (boss, race, pet park) are never listed: the client enters them from the Square and entry() sends
// them back.
func checkSquares(s *Squares) error {
	if err := s.CheckOrigin("mixed"); err != nil {
		return err
	}
	seen := map[uint64]bool{}
	island, city := false, false
	for _, sq := range s.Squares {
		switch {
		case seen[sq.Theme]:
			return fmt.Errorf("theme %d listed twice", sq.Theme)
		case sq.Name == "" || sq.ListName == "":
			return fmt.Errorf("theme %d: name and list_name must not be empty", sq.Theme)
		case sq.Map == "" || strings.ContainsAny(sq.Map, `/\.`):
			return fmt.Errorf("theme %d: map must be a map folder name", sq.Theme)
		case sq.MapSize == 0 || sq.Spawn.X >= sq.MapSize || sq.Spawn.Y >= sq.MapSize:
			return fmt.Errorf("theme %d: spawn %d,%d is outside the %d-tile map", sq.Theme, sq.Spawn.X, sq.Spawn.Y, sq.MapSize)
		case sq.Theme < 1 || sq.Theme > 31 || sq.Theme == 2:
			return fmt.Errorf("theme %d: theme ids must be 1-31 and not 2, the world types the client builds a Square chat bar for (any other type gets a chat bar whose keyboard button does nothing)", sq.Theme)
		case sq.Theme >= 28 && sq.Theme <= 31:
			return fmt.Errorf("theme %d is the boss or race/pet world: it is entered from the Square, not listed", sq.Theme)
		case sq.Icon != "" && (!strings.HasPrefix(sq.Icon, "animation/world_icon/") || strings.Contains(sq.Icon, "..")):
			return fmt.Errorf("theme %d: icon %q must be an animation/world_icon/ file", sq.Theme, sq.Icon)
		case len(sq.Seasons) > 0 && sq.Theme == squareThemeID:
			return fmt.Errorf("theme %d: no seasons: its fishing markers stand only on map %s", sq.Theme, sq.Map)
		}
		if err := checkSeasons(sq); err != nil {
			return err
		}
		if sq.Theme == squareCityThemeID {
			for _, ss := range sq.Seasons {
				if ss.MapSize != 160 {
					return fmt.Errorf("theme %d season %s: map_size must be 160 (its race pole and Ride Point shop stand on the global map tiles)", sq.Theme, ss.Name)
				}
			}
		}
		seen[sq.Theme] = true
		switch sq.Theme {
		case squareThemeID:
			if sq.Map != squareMapFileName || !sq.Visible {
				return fmt.Errorf("theme %d (Treasure Island) must be visible on map %s", sq.Theme, squareMapFileName)
			}
			island = true
		case squareCityThemeID:
			if sq.Map != squareCityMapFileName || !sq.Visible {
				return fmt.Errorf("theme %d (LINE City) must be visible on map %s", sq.Theme, squareCityMapFileName)
			}
			city = true
		}
	}
	if !island {
		return errors.New("theme 6 (Treasure Island) must be listed")
	}
	if !city {
		return fmt.Errorf("theme %d (LINE City) must be listed", squareCityThemeID)
	}
	return nil
}

// checkSeasons: each window has a name, valid MM-DD ends, a map folder name and a spawn inside its map; no day is in two
// windows of one Square.
func checkSeasons(sq Square) error {
	var day [1232]string // MMDD -> season name
	for _, ss := range sq.Seasons {
		_, ok1 := monthDay(ss.Start)
		_, ok2 := monthDay(ss.End)
		switch {
		case ss.Name == "":
			return fmt.Errorf("theme %d: a season needs a name", sq.Theme)
		case !ok1 || !ok2:
			return fmt.Errorf("theme %d season %s: start and end must be MM-DD", sq.Theme, ss.Name)
		case ss.Map == "" || strings.ContainsAny(ss.Map, `/\.`):
			return fmt.Errorf("theme %d season %s: map must be a map folder name", sq.Theme, ss.Name)
		case ss.MapSize == 0 || ss.Spawn.X >= ss.MapSize || ss.Spawn.Y >= ss.MapSize:
			return fmt.Errorf("theme %d season %s: spawn %d,%d is outside the %d-tile map", sq.Theme, ss.Name, ss.Spawn.X, ss.Spawn.Y, ss.MapSize)
		}
		for m := 1; m <= 12; m++ {
			for d := 1; d <= 31; d++ {
				md := m*100 + d
				if !ss.contains(md) {
					continue
				}
				if day[md] != "" {
					return fmt.Errorf("theme %d: seasons %s and %s overlap on %02d-%02d", sq.Theme, day[md], ss.Name, m, d)
				}
				day[md] = ss.Name
			}
		}
	}
	return nil
}

// SquareName is the name the operator file gives the Square with that theme, hidden ones included ("" for none). The staff
// Online page names a room with it.
func SquareName(theme uint64) string {
	for _, sq := range squaresFile.Get().Squares {
		if sq.Theme == theme {
			return sq.Name
		}
	}
	return ""
}

// listed returns the visible Squares in list order.
func (s *Squares) listed() []Square {
	out := []Square{}
	for _, sq := range s.Squares {
		if sq.Visible {
			out = append(out, sq)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// entry returns the visible Square with that theme. The boss world (28) returns to Treasure Island and the race
// (31) to LINE City; any other theme (unknown or hidden) falls back to theme 6, Treasure Island, which the fallback
// has always used.
func (s *Squares) entry(theme uint64) Square {
	switch theme {
	case squareBossThemeID:
		theme = squareThemeID
	case squareRacingTheme:
		theme = squareCityThemeID
	}
	var island Square
	for _, sq := range s.Squares {
		if sq.Visible && sq.Theme == theme {
			return sq
		}
		if sq.Theme == squareThemeID {
			island = sq
		}
	}
	return island
}

// spawnPx is the game-px position of the spawn tile: X=40*(wx-wy+N), Y=20*(2N-1-wx-wy) with N the map
// size. Checked: City (93,80)->(6920,2920), petrace (89,97)->(6080,2660) (racing-spec T2).
// Runway's N=180 (its map size) is [I].
func (sq Square) spawnPx() (uint64, uint64) { return tilePx(sq.MapSize, sq.Spawn) }

// tilePx is tile t of a map n tiles per side in game px (the same conversion for Squares and the circle room).
func tilePx(n uint64, t Tile) (uint64, uint64) {
	return 40 * (t.X + n - t.Y), 20 * (2*n - 1 - t.X - t.Y)
}
