package lpn

import (
	"cherry/internal/economy"
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/opdata"
)

func TestSquareSpawnPx(t *testing.T) {
	for _, tc := range []struct {
		name       string
		size, x, y uint64
		px, py     uint64
	}{
		{"LINE City", 160, 93, 80, 6920, 2920},
		{"LINE Café", 160, 87, 85, 6480, 2940},
		{"Runway Square", 180, 85, 81, 7360, 3860},
		{"Pet Theme Park", 160, 89, 97, 6080, 2660}, // racing-spec T2: AVATAR_START (89,97) = (6080,2660)
		// The AVATAR_START of each new map (its .mworld, 2026-11-17).
		{"LINE Park", 180, 91, 72, 7960, 3920},
		{"Treasure Island", 160, 73, 98, 5400, 2960},
		{"LINE City Shibuya", 160, 110, 80, 7600, 2580},
		{"Disney Square", 220, 153, 153, 8800, 2660},
		{"Disney Disco", 140, 71, 95, 4640, 2260},
		{"Hatsune Miku Square", 140, 81, 77, 5760, 2420},
		{"SANRIO CHARACTERS Square", 160, 117, 111, 6640, 1820},
	} {
		sq := Square{Name: tc.name, MapSize: tc.size, Spawn: Tile{X: tc.x, Y: tc.y}}
		if x, y := sq.spawnPx(); x != tc.px || y != tc.py {
			t.Fatalf("%s spawn = (%d,%d), want (%d,%d)", tc.name, x, y, tc.px, tc.py)
		}
	}
}

// Every entry of the embedded default is a distinct room: unique themes and list names, a map folder the store serves as a
// world pack, a spawn inside its map, and no boss, race or pet-park theme (28-31) listed.
func TestSquaresListedEntries(t *testing.T) {
	themes, names := map[uint64]bool{}, map[string]bool{}
	for _, sq := range squaresFile.Get().Squares {
		if themes[sq.Theme] || names[sq.ListName] {
			t.Fatalf("theme %d or list name %q repeated", sq.Theme, sq.ListName)
		}
		themes[sq.Theme], names[sq.ListName] = true, true
		if !assets.ValidPack("world", sq.Map+".mworldpack") {
			t.Fatalf("theme %d: map %q is not a world pack name", sq.Theme, sq.Map)
		}
		if sq.Spawn.X >= sq.MapSize || sq.Spawn.Y >= sq.MapSize {
			t.Fatalf("theme %d: spawn %d,%d outside the %d-tile map", sq.Theme, sq.Spawn.X, sq.Spawn.Y, sq.MapSize)
		}
		if sq.Theme >= 28 && sq.Theme <= 31 {
			t.Fatalf("theme %d is listed: boss, race and pet-park worlds are entered from the Square", sq.Theme)
		}
	}
}

// The embedded default lists the fourteen Squares in order, each on its own map. Treasure Island (theme 6) and LINE City
// (theme 1) keep their list positions (5 and 0).
func TestSquaresDefaultList(t *testing.T) {
	list := squaresFile.Get().listed()
	if len(list) != 14 {
		t.Fatalf("listed = %d, want 14", len(list))
	}
	for i, theme := range []uint64{squareCityThemeID, 3, 4, 5, 16, squareThemeID, 8, 10, 27, 17, 15, 18, 19, 20} {
		if list[i].Theme != theme || list[i].Map != squareTestMaps[theme] {
			t.Fatalf("entry %d = theme %d map %s", i, list[i].Theme, list[i].Map)
		}
	}
	// IconPath (field 7) carries the list picture; Runway Square has none and keeps the client default.
	if info := squareThemeInfo(list[0], 0, ""); !strings.Contains(string(info), "animation/world_icon/square_thum_city.png") {
		t.Fatalf("LINE City theme_info lacks its icon: %q", info)
	}
	if list[2].Icon != "" {
		t.Fatalf("Runway Square icon = %q, want none", list[2].Icon)
	}
}

func TestSquaresCheckRejectsBadData(t *testing.T) {
	city := `{"theme":1,"name":"LINE City","list_name":"LINE City","map":"2401039000","map_size":160,"spawn":{"x":93,"y":80},"index":0,"visible":true}`
	island := `{"theme":6,"name":"Treasure Island","list_name":"Treasure Island","map":"2108176000","map_size":160,"spawn":{"x":73,"y":98},"index":5,"visible":true}`
	cafe := `{"theme":3,"name":"LINE Café","list_name":"LINE Café","map":"2202250100","map_size":160,"spawn":{"x":87,"y":85},"index":1,"visible":true}`
	doc := func(entries ...string) string {
		return `{"origin":"mixed","note":"test","squares":[` + strings.Join(entries, ",") + `]}`
	}
	for name, bad := range map[string]string{
		"no Treasure Island":      doc(city, cafe),
		"no LINE City":            doc(island, cafe),
		"City listed twice":       doc(city, city, island),
		"City hidden":             doc(strings.Replace(city, `"visible":true`, `"visible":false`, 1), island, cafe),
		"City on other map":       doc(strings.Replace(city, "2401039000", "2108176000", 1), island, cafe),
		"Island on other map":     doc(city, strings.Replace(island, "2108176000", "2401039000", 1), cafe),
		"Island hidden":           doc(city, strings.Replace(island, `"visible":true`, `"visible":false`, 1), cafe),
		"empty name":              doc(strings.Replace(city, `"name":"LINE City"`, `"name":""`, 1), island, cafe),
		"empty list name":         doc(strings.Replace(city, `"list_name":"LINE City"`, `"list_name":""`, 1), island, cafe),
		"empty map":               doc(city, island, strings.Replace(cafe, "2202250100", "", 1)),
		"map is a path":           doc(city, island, strings.Replace(cafe, "2202250100", "../x", 1)),
		"spawn off the map":       doc(city, island, strings.Replace(cafe, `"x":87`, `"x":160`, 1)),
		"zero map size":           doc(city, island, strings.Replace(cafe, `"map_size":160`, `"map_size":0`, 1)),
		"unknown key":             doc(city, island, strings.Replace(cafe, `"visible":true`, `"visible":true,"extra":1`, 1)),
		"not an object list":      `{"name":"LINE City"}`,
		"icon outside world_icon": doc(city, island, strings.Replace(cafe, `"visible":true`, `"visible":true,"icon":"UIResource/x.png"`, 1)),
		"icon climbs out":         doc(city, island, strings.Replace(cafe, `"visible":true`, `"visible":true,"icon":"animation/world_icon/../x.png"`, 1)),
		"boss world listed":       doc(city, island, strings.Replace(cafe, `"theme":3,`, `"theme":28,`, 1)),
		"race world listed":       doc(city, island, strings.Replace(cafe, `"theme":3,`, `"theme":31,`, 1)),
		// The client builds no Square chat bar for these world types: the file must not name them.
		"theme 0 listed":  doc(city, island, strings.Replace(cafe, `"theme":3,`, `"theme":0,`, 1)),
		"theme 32 listed": doc(city, island, strings.Replace(cafe, `"theme":3,`, `"theme":32,`, 1)),
		"theme 2 listed":  doc(city, island, strings.Replace(cafe, `"theme":3,`, `"theme":2,`, 1)),
		// Seasons: Treasure Island and LINE City keep their maps (NPC tiles); windows are MM-DD, never overlap, and their
		// maps follow the same rules as the Square's own.
		"Island season":       doc(city, withSeason(island, season("w", "12-01", "01-31", "2202250100")), cafe),
		"City season":         doc(withSeason(city, season("w", "12-01", "01-31", "2202250100")), island, cafe),
		"season overlap":      doc(city, island, withSeason(cafe, season("a", "12-01", "01-31", "1612191001"), season("b", "01-31", "02-10", "1701241001"))),
		"season wrap overlap": doc(city, island, withSeason(cafe, season("a", "12-20", "01-05", "1612191001"), season("b", "12-01", "12-20", "1701241001"))),
		"season bad date":     doc(city, island, withSeason(cafe, season("a", "13-01", "01-31", "1612191001"))),
		"season no name":      doc(city, island, withSeason(cafe, season("", "12-01", "01-31", "1612191001"))),
		"season map path":     doc(city, island, withSeason(cafe, season("a", "12-01", "01-31", "../x"))),
		"season spawn off":    doc(city, island, withSeason(cafe, strings.Replace(season("a", "12-01", "01-31", "1612191001"), `"x":87`, `"x":200`, 1))),
	} {
		if _, err := opdata.Decode([]byte(bad), checkSquares); err == nil {
			t.Fatalf("%s accepted: %s", name, bad)
		}
	}
	if _, err := opdata.Decode([]byte(doc(city, island, cafe)), checkSquares); err != nil {
		t.Fatalf("valid document refused: %v", err)
	}
	if _, err := opdata.Decode(data.SquaresJSON, checkSquares); err != nil {
		t.Fatalf("shipped squares.json refused: %v", err)
	}
	if _, err := opdata.Decode([]byte(doc(city, island, withSeason(cafe, season("a", "12-26", "01-14", "1612191001"), season("b", "01-15", "02-29", "1701241001")))), checkSquares); err != nil {
		t.Fatalf("valid seasons refused: %v", err)
	}
}

// season is one squares.json season entry on a 160-tile map; withSeason adds entries to a Square entry.
func season(name, start, end, m string) string {
	return `{"name":"` + name + `","start":"` + start + `","end":"` + end + `","map":"` + m + `","map_size":160,"spawn":{"x":87,"y":85}}`
}

func withSeason(entry string, seasons ...string) string {
	return strings.TrimSuffix(entry, "}") + `,"seasons":[` + strings.Join(seasons, ",") + `]}`
}

// The shipped seasons: each Square's map on sample game days, including a window that wraps the year end.
func TestSquareSeasonsByDate(t *testing.T) {
	s := squaresFile.Get()
	for _, tc := range []struct {
		theme uint64
		md    int
		want  string
	}{
		{10, 701, "2208251100"}, {10, 401, "1704061001"}, {10, 1031, "2209231100"}, {10, 1108, "2208251100"},
		{10, 1225, "2211241000"}, {10, 1226, "2212231000"}, {10, 114, "2212231000"}, {10, 115, "1701061003"},
		{10, 228, "1701061003"}, {10, 301, "2208251100"},
		{16, 1201, "1612213000"}, {16, 228, "1612213000"}, {16, 301, "2202253000"},
		{3, 1130, "2202250100"}, {3, 1201, "1612191001"},
		{8, 131, "1612234001"}, {8, 201, "1806194000"}, {8, 214, "1806194000"}, {8, 215, "2202254000"},
		{squareThemeID, 1225, "2108176000"}, {squareCityThemeID, 1225, "2401039000"}, {18, 1225, "1511241826"},
	} {
		if got := s.entry(tc.theme).at(tc.md); got.Map != tc.want {
			t.Fatalf("theme %d on %04d: map %s, want %s", tc.theme, tc.md, got.Map, tc.want)
		}
	}
	// A season brings its own size and spawn.
	if got := s.entry(16).at(1215); got.MapSize != 180 || got.Spawn != (Tile{X: 93, Y: 70}) {
		t.Fatalf("LINE Park winter = size %d spawn %v", got.MapSize, got.Spawn)
	}
}

// A room keeps the map it opened with: after a season change newcomers go to a room on today's map, while a code room,
// a re-entering player and a friend's room keep theirs.
func TestSquareRoomKeepsItsMap(t *testing.T) {
	rs := &squareRooms{}
	summer := Square{Theme: 3, Map: "2202250100", MapSize: 160, Spawn: Tile{X: 87, Y: 85}}
	winter := summer
	winter.Map = "1612191001"
	r1, _, _, _ := rs.join(3, &squarePlayer{aid: 1}, 0, 20, 0, 0, summer)
	if r1.number != 1 || r1.square.Map != summer.Map {
		t.Fatalf("first room = %d on %s", r1.number, r1.square.Map)
	}
	// The season changes: a newcomer gets room 2 on the winter map, not room 1.
	n, sq := rs.pick(3, 2, 0, 20, winter)
	if n != 2 || sq.Map != winter.Map {
		t.Fatalf("newcomer after the change = room %d on %s, want 2 on %s", n, sq.Map, winter.Map)
	}
	r2, _, _, _ := rs.join(3, &squarePlayer{aid: 2}, n, 20, 0, 0, sq)
	if r2.number != 2 || r2.square.Map != winter.Map {
		t.Fatalf("winter room = %d on %s", r2.number, r2.square.Map)
	}
	// Player 1 re-enters: it keeps room 1 and its summer map.
	if n, sq := rs.pick(3, 1, 0, 20, winter); n != 1 || sq.Map != summer.Map {
		t.Fatalf("re-enter = room %d on %s, want 1 on %s", n, sq.Map, summer.Map)
	}
	// A friend's room and a code room are found with their own maps.
	if sq, ok := rs.roomSquare(3, 1, false); !ok || sq.Map != summer.Map {
		t.Fatalf("room 1 square = %v %v", sq.Map, ok)
	}
	rs.joinSecret(3, &squarePlayer{aid: 3}, 42, 0, 0, summer)
	if sq, ok := rs.roomSquare(3, 42, true); !ok || sq.Map != summer.Map {
		t.Fatalf("code room square = %v %v", sq.Map, ok)
	}
	if _, ok := rs.roomSquare(3, 7, false); ok {
		t.Fatal("a room no one joined has a square")
	}
	// "" (the boss lobby's pick) matches every room.
	if n, _ := rs.pick(3, 4, 1, 20, Square{}); n != 1 {
		t.Fatalf("unfiltered pick of room 1 = %d", n)
	}
}

// The Square list and quest rows carry the account's game language (i18n); English stays.
func TestSquareAndQuestTextLanguage(t *testing.T) {
	sq := Square{Theme: 4, Index: 3, Name: "Runway Square", ListName: "Runway Square"}
	if info := string(squareThemeInfo(sq, 0, "zh-Hant")); !strings.Contains(info, "伸展台廣場") || strings.Contains(info, "Runway Square") {
		t.Errorf("zh-Hant theme info lacks the translated name: %q", info)
	}
	if info := string(squareThemeInfo(sq, 0, "")); !strings.Contains(info, "Runway Square") {
		t.Errorf("English theme info: %q", info)
	}
	row := economy.EpisodeRow{QuestRow: economy.QuestRow{ID: 9001, Name: "Visit your Garden", Desc: "Enter your own Garden today."}}
	if info := string(gardenQuestInfo("zh-Hant", row)); !strings.Contains(info, "拜訪你的庭園") || !strings.Contains(info, "今天進入自己的庭園。") {
		t.Errorf("zh-Hant quest info: %q", info)
	}
	if info := string(gardenQuestInfo("", row)); !strings.Contains(info, "Visit your Garden") {
		t.Errorf("English quest info: %q", info)
	}
}
