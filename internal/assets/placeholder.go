package assets

import "strconv"

// Stand-ins for room items the bucket lacks entirely. A room or Square whose art is missing asked for every
// file, got 404s and drew nothing (My Room was a green screen without the starter floor and wallpaper) or loaded slowly.
// An item the original index does not list gets:
//   - a floor tile: the files of the original floor tile standInFloor;
//   - a wallpaper (room category WA): the files of the original wallpaper standInWall;
//   - any other interior item: Cherry's cardboard box from cherry/placeholder/interior/.
// The stand-ins are served from their own keys; nothing is copied. Without them in the bucket nothing changes.

// PlaceholderPrefix holds the Cherry-made cardboard box: a 1x1 item info and its two views.
const PlaceholderPrefix = CherryPrefix + "placeholder/interior/"

const (
	standInFloor = 121500403 // RUTI000B7, light wood floor
	standInWall  = 121400642 // RUWA000HU, beige wallpaper with a wood skirting board
	wallCategory = 14        // room category WA (itemcode roomLetters)
)

// placeholderFiles are the files the box's item info names.
var placeholderFiles = map[string]bool{"1409_iteminfo.artsitem": true, "bl_l0_a00.png": true, "fl_l0_a00.png": true}

// placeholderKey is the stand-in's key for an original item file at key when the original index does not list the item
// at all (a partly present item keeps its own files and 404s). The index must be loaded.
func (s *Store) placeholderKey(key string) (string, bool) {
	kind, id, name, ok := parseOriginalItemKey(key)
	if !ok {
		return "", false
	}
	ix := s.readyItems.Load()
	if ix == nil || ix.Has(kind, id) {
		return "", false
	}
	switch {
	case kind == "tile":
		return standIn(ix, kind, standInFloor, name)
	case kind == "interior" && id/100000%100 == wallCategory:
		return standIn(ix, kind, standInWall, name)
	case kind == "interior" && placeholderFiles[name]:
		return PlaceholderPrefix + name, true
	}
	return "", false
}

// standIn is the key of file name of the original item kind/id, when the index lists that file.
func standIn(ix *ItemIndex, kind string, id int64, name string) (string, bool) {
	if !ix.HasFile(kind, id, name) {
		return "", false
	}
	return "static/item/" + kind + "/" + strconv.FormatInt(id, 10) + "/" + name, true
}
