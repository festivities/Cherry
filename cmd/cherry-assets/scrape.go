package main

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"cherry/internal/assets"
	"cherry/internal/itemcode"
)

// froggieDataset is the "Froggie" donation (2026-12-27): not a device backup but a scrape of LINE's own item CDN
// (files dated 2023-01 to 2024-02), laid out as <set>/<category>/<item id>/<file> under the names the client asks for.
// It holds clothes, hair and faces only. Audit 2026-12-27 (%TEMP%\opencode\cherry\froggie-diff-20261227\report.md): no
// Cherry markers, all files older than Cherry. It is not one of archiveRoots, because a scrape has gaps a device cache
// does not have: the scraper lost 1_0.png of nearly every shirt, never fetched dye masks, and saved a proxy's "NO P2P
// TRAFFIC" page as 420 files. scrapeObjects takes only what is whole.
const froggieDataset = archiveDir + `\froggie-backup-20240817\items no scrapers`

const artsitemName = "1409_iteminfo.artsitem"

// planOriginals lists every original the bucket holds under the archive roots' rules, the donated scrape included.
func planOriginals() ([]*object, error) {
	objs, err := buildObjects(archiveRoots)
	if err != nil {
		return nil, err
	}
	extra, skipped, err := scrapeObjects(froggieDataset, objs)
	if err != nil {
		return nil, err
	}
	fmt.Printf("scrape: %d files added; ids left out: %v\n", len(extra), skipped)
	objs = append(objs, extra...)
	sortObjects(objs)
	return objs, checkOrigins(objs, originalRoots())
}

// originalRoots are the folders an original may come from: the archive roots and the donated scrape.
func originalRoots() []string {
	return append(append([]string{}, archiveRoots...), froggieDataset)
}

// scrapeObjects lists what the scrape at root adds to served, the originals of the archive roots. A served key is never
// replaced. An item without art today is taken only when it is whole (missingFile); an item with art gains the files it
// lacks, but no animation whose pictures are missing. An item whose artsitem really differs from the served one is
// another revision and is left out, so two revisions never mix. skipped counts the ids left out, by reason.
func scrapeObjects(root string, served []*object) (objs []*object, skipped map[string]int, err error) {
	have := map[string]map[string]string{} // "kind/id" -> file name -> path
	for _, o := range served {
		if ref := itemRef(o.key); ref != "" && strings.HasPrefix(o.key, "static/item/") {
			if have[ref] == nil {
				have[ref] = map[string]string{}
			}
			have[ref][path.Base(o.key)] = o.path
		}
	}
	dirs, err := filepath.Glob(filepath.Join(root, "*", "*", "*"))
	if err != nil {
		return nil, nil, err
	}
	skipped = map[string]int{}
	jobs := make(chan string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for dir := range jobs {
				ref, ok := scrapeRef(filepath.Base(dir))
				if !ok {
					continue // a banner number, not a wearable's id
				}
				got, why, e := scrapeItem(dir, ref, have[ref])
				mu.Lock()
				objs = append(objs, got...)
				if why != "" {
					skipped[why]++
				}
				if e != nil && err == nil {
					err = e
				}
				mu.Unlock()
			}
		}()
	}
	for _, d := range dirs {
		jobs <- d
	}
	close(jobs)
	wg.Wait()
	sortObjects(objs)
	for i := 1; i < len(objs); i++ {
		if objs[i].key == objs[i-1].key {
			return nil, nil, fmt.Errorf("duplicate key %s", objs[i].key)
		}
	}
	return objs, skipped, err
}

// scrapeRef is the "kind/id" of a scraped folder name: the category in the id says the kind (38-44 custom, 50-58 dress).
func scrapeRef(name string) (string, bool) {
	id, err := strconv.ParseInt(name, 10, 64)
	if err != nil || id/1e8 != 2 {
		return "", false
	}
	if _, ok := itemcode.Code(id); !ok {
		return "", false
	}
	kind := "custom"
	if id/1e5%100 >= 50 {
		kind = "dress"
	}
	return kind + "/" + name, true
}

// scrapeItem is scrapeObjects for one item folder. have holds the item's served files (nil for a new item).
func scrapeItem(dir, ref string, have map[string]string) (objs []*object, why string, err error) {
	id := path.Base(ref)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	if len(ents) == 0 {
		return nil, "empty folder", nil // the scraper made the folder and then got no file (about 9,000 ids)
	}
	files := map[string]string{} // served and new together
	for name, p := range have {
		files[name] = p
	}
	for _, ent := range ents {
		if !ent.Type().IsRegular() {
			continue
		}
		p, name := filepath.Join(dir, ent.Name()), deviceName(id, ent.Name())
		old, isServed := have[name]
		if isServed && name != artsitemName {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, "", err
		}
		if !intactFile(name, b) {
			continue
		}
		if isServed {
			was, err := os.ReadFile(old)
			if err != nil {
				return nil, "", err
			}
			if !bytes.Equal(unixLines(was), unixLines(b)) {
				return nil, "another revision", nil
			}
			continue
		}
		files[name] = p
		objs = append(objs, &object{key: "static/item/" + ref + "/" + name, path: p, size: int64(len(b))})
	}
	missing, err := missingFile(id, files)
	if err != nil || missing == "" {
		return objs, "", err
	}
	if !wearable(have) {
		return nil, "incomplete", nil
	}
	kept := objs[:0]
	for _, o := range objs {
		if !strings.HasSuffix(o.key, ".aniproj") {
			kept = append(kept, o)
		}
	}
	return kept, "", nil
}

// deviceName is the name an item file has on a device and in the bucket: the client asks for <name>.aniproj and saves
// it as <id>_<name>.aniproj, and lpitem.aniproj as <id>.aniproj (assets fileKey).
func deviceName(id, name string) string {
	switch {
	case name == "lpitem.aniproj":
		return id + ".aniproj"
	case strings.HasSuffix(name, ".aniproj") && name != id+".aniproj" && !strings.HasPrefix(name, id+"_"):
		return id + "_" + name
	}
	return name
}

// intactFile reports whether a scraped file holds what its name says: not empty or zero-filled, not a web page the
// scraper saved in its place, and a whole PNG when it is called one.
func intactFile(name string, b []byte) bool {
	if len(bytes.Trim(b, "\x00")) == 0 {
		return false
	}
	head := bytes.ToLower(b[:min(len(b), 512)])
	if bytes.Contains(head, []byte("<!doctype html")) || bytes.Contains(head, []byte("<html")) {
		return false
	}
	if strings.HasSuffix(name, ".png") {
		return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) && bytes.Equal(b[len(b)-8:len(b)-4], []byte("IEND"))
	}
	return true
}

// wearable is the server's art check for clothes and faces (thumbs.HasArt): the artsitem and a part or an animation.
func wearable(files map[string]string) bool {
	if files[artsitemName] == "" {
		return false
	}
	for name := range files {
		if strings.HasSuffix(name, ".aniproj") || strings.HasSuffix(name, ".png") && !strings.HasPrefix(name, "dp") {
			return true
		}
	}
	return false
}

var aniPicture = regexp.MustCompile(`(?i)(?:path|file|src)\s*=\s*"([^"]+\.png)"`)

// missingFile names the first file an item needs and lacks, or "": each file its artsitem names, each picture its
// animations name, and a tone mask when it is dyeable (nothing lists the masks). A missing animation crashed the client
// (HISTORY 2026-11-02), and a missing part leaves a hole in the avatar.
func missingFile(id string, files map[string]string) (string, error) {
	if !wearable(files) {
		return "its art", nil
	}
	raw, err := os.ReadFile(files[artsitemName])
	if err != nil {
		return "", err
	}
	f := strings.Split(string(raw), ";")
	parts := 0
	for _, name := range f {
		name = strings.TrimSpace(name)
		switch strings.ToLower(path.Ext(name)) {
		case ".png", ".aniproj", ".avb", ".avc":
			parts++
			if files[deviceName(id, name)] == "" {
				return name, nil
			}
		}
	}
	if parts == 0 {
		return "its parts", nil
	}
	masked := false
	for name, p := range files {
		masked = masked || strings.HasSuffix(name, "_mask.png")
		if !strings.HasSuffix(name, ".aniproj") {
			continue
		}
		ani, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		for _, m := range aniPicture.FindAllSubmatch(ani, -1) {
			if pic := path.Base(strings.ReplaceAll(string(m[1]), `\`, "/")); files[pic] == "" {
				return pic, nil
			}
		}
	}
	if dyeable(id, f) && !masked {
		return "a dye mask", nil
	}
	return "", nil
}

// dyeable reads the dye flag of an artsitem's fields (thumbs avLoadItem): dress version 3 field 5, custom version 2 field 4.
func dyeable(id string, f []string) bool {
	if len(f) < 6 {
		return false
	}
	if id[2:4] >= "50" {
		return f[4] == "3" && f[5] != "0"
	}
	return f[2] == "2" && f[4] != "0"
}

func unixLines(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }

// originalRefs is the "kind/id" set of the originals in objs.
func originalRefs(objs []*object) map[string]bool {
	refs := map[string]bool{}
	for _, o := range objs {
		if !strings.HasPrefix(o.key, assets.CherryPrefix) {
			refs[itemRef(o.key)] = true
		}
	}
	return refs
}
