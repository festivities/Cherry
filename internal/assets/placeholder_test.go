package assets

import (
	"net/http"
	"testing"
)

// An interior item the index does not list gets the cardboard box's files; a listed item keeps its own 404, other kinds and
// files the box lacks fall through, and a bucket without the box answers as before.
func TestPlaceholderInterior(t *testing.T) {
	f := newFakeR2(t)
	s, _ := webStore(t, f)
	readyItem(s, "interior", 120000001, "1409_iteminfo.artsitem")
	missing := map[string]bool{
		"/img/read/arts_item_interior_121706297/1409_iteminfo.artsitem": false, // no box in the bucket yet
		"/arts_item_interior_121706297/bl_l0_a00.png":                   false,
	}
	for target := range missing {
		if _, handled := get(t, s, target); handled {
			t.Errorf("%s answered without a box in the bucket", target)
		}
	}
	f.put(PlaceholderPrefix+"1409_iteminfo.artsitem", []byte("BOXINFO"))
	f.put(PlaceholderPrefix+"bl_l0_a00.png", []byte("BOXBL"))
	f.put(PlaceholderPrefix+"fl_l0_a00.png", []byte("BOXFL"))
	s, _ = webStore(t, f) // the misses above are remembered for missTTL; a new store starts clean
	readyItem(s, "interior", 120000001, "1409_iteminfo.artsitem")
	for target, want := range map[string]string{
		"/img/read/arts_item_interior_121706297/1409_iteminfo.artsitem": "BOXINFO",
		"/arts_item_interior_121706297/bl_l0_a00.png":                   "BOXBL",
		"/arts_item_interior_121706298/fl_l0_a00.png":                   "BOXFL",
	} {
		rec, handled := get(t, s, target)
		if !handled || rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("%s: handled=%v code=%d body=%q, want 200 %q", target, handled, rec.Code, rec.Body.String(), want)
		}
	}
	for _, target := range []string{
		"/arts_item_interior_120000001/bl_l0_a00.png",       // listed item: its own file is missing, no box
		"/arts_item_dress_225999999/1409_iteminfo.artsitem", // not interior
		"/arts_item_interior_121706297/121706297.aniproj",   // a file the box does not have
		"/arts_item_interior_121706297/dp.png",              // thumbnails stay Cherry's own
	} {
		if _, handled := get(t, s, target); handled {
			t.Errorf("%s answered with the box", target)
		}
	}
}
