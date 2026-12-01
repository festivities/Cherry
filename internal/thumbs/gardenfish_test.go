package thumbs

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"

	"cherry/data"
)

// TestGardenFishSpotsOnTheirMaps: every fish spot in gardens.json (fish, then moreFish) names an object that is on
// its map at its tile: the object's item code and per-map number (idx) and its tile rounded as the generator rounds.
func TestGardenFishSpotsOnTheirMaps(t *testing.T) {
	useArchive(t)
	type spot struct {
		Host string `json:"host"`
		Idx  uint32 `json:"idx"`
		X    int    `json:"x"`
		Y    int    `json:"y"`
	}
	var doc struct {
		Gardens []struct {
			Map      string `json:"map"`
			Fish     *spot  `json:"fish"`
			MoreFish []spot `json:"moreFish"`
		} `json:"gardens"`
	}
	if err := json.Unmarshal(data.GardensJSON, &doc); err != nil {
		t.Fatal(err)
	}
	for _, g := range doc.Gardens {
		if g.Fish == nil {
			continue
		}
		b, ok := mapPackBytes(g.Map)
		if !ok {
			t.Errorf("map %s: no map pack in the archive", g.Map)
			continue
		}
		pk, err := readMapPack(b, g.Map)
		if err != nil {
			t.Errorf("map %s: %v", g.Map, err)
			continue
		}
		objs, err := pk.objects()
		if err != nil {
			t.Errorf("map %s: %v", g.Map, err)
			continue
		}
		for _, s := range append([]spot{*g.Fish}, g.MoreFish...) {
			found := false
			var where []string
			for _, o := range objs {
				if o.code != s.Host {
					continue
				}
				if o.idx == s.Idx && math.Round(o.tx) == float64(s.X) && math.Round(o.ty) == float64(s.Y) {
					found = true
				}
				if w := fmt.Sprintf("(%g,%g) idx %d", math.Round(o.tx), math.Round(o.ty), o.idx); !slices.Contains(where, w) {
					where = append(where, w)
				}
			}
			if !found {
				t.Errorf("map %s: fish spot %s idx %d at (%d,%d) is not on the map; objects with that host are at %v",
					g.Map, s.Host, s.Idx, s.X, s.Y, where)
			}
		}
	}
}
