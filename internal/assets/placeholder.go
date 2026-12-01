package assets

// PlaceholderPrefix holds the Cherry-made stand-in for an interior item the bucket lacks entirely: a 1x1
// cardboard box, its own item info and its two views. A Square or room whose furniture art is missing otherwise asks for
// every file, gets 404s and loads slowly or falls back to the Garden. Without these objects in the bucket nothing changes.
const PlaceholderPrefix = CherryPrefix + "placeholder/interior/"

// placeholderFiles are the files the stand-in's item info names.
var placeholderFiles = map[string]bool{"1409_iteminfo.artsitem": true, "bl_l0_a00.png": true, "fl_l0_a00.png": true}

// placeholderKey is the stand-in's key for an original interior item file at key, when the original item index does not list
// the item at all (a partly present item keeps its own files and 404s). The index must be loaded.
func (s *Store) placeholderKey(key string) (string, bool) {
	kind, id, name, ok := parseOriginalItemKey(key)
	if !ok || kind != "interior" || !placeholderFiles[name] {
		return "", false
	}
	ix := s.readyItems.Load()
	if ix == nil || ix.Has(kind, id) {
		return "", false
	}
	return PlaceholderPrefix + name, true
}
