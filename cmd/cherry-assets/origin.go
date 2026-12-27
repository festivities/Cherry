package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The originals the store serves that no device-backup root holds. Each listed folder is read from this machine and
// stored under static/<top>/ with the folder's own layout, as byte copies: the 10.1.0.0 APK's avatar_data tree and the
// 2016 APK's fish silhouette (lineplay-original-assets, never read by Cherry at runtime), and the lpbackup DailyBonus
// folder (the calendar skin, read from the device backup's files/). The diary skin files are listed from the santi and
// robo backups: DiarySkin is not a bulk category (it would become a patcher category). A Cherry-made file never goes
// up (cherryMadeName).
const originalAssetsRoot = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\lineplay-original-assets`

// origSource is one listed folder: the files under base\top\tree (tree "" is the whole top folder), or one file of top
// (file, a path under top). keyTop optionally renames the static/<keyTop>/ prefix in the bucket when the disk folder name
// differs (e.g. qbe's stringtable/arts_strings.ast -> static/tx-tw/arts_strings.ast). device marks a device backup's folder
// (cacheSources): it may lack the folder, and its half-downloaded files are skipped (partialFile). The APK originals keep
// every file (an empty .avc is one of them).
type origSource struct {
	top    string
	keyTop string
	base   string
	tree   string
	file   string
	device bool
}

func (s origSource) dest() string {
	if s.keyTop != "" {
		return s.keyTop
	}
	return s.top
}

// cacheTrees are the cache folders whose originals Cherry serves: the dye tubes (economy/dye.go), the circle symbol and
// background pictures (economy/circle.go), the fishing and lucky spin art, and the MENU, SHOP and event icons (web/http.go
// Menu.Originals). Every archive root that holds one lists it.
var cacheTrees = []string{"dye", "circle_symbol_image", "circleskin", "fishing", "luckyspin", "hmmn_icn_img", "mdsp_icn_img", "event_icon"}

// cacheSources lists cacheTrees from every archive root, in the root order: a root without the folder adds nothing, and
// origObjects keeps the first root's file for each key (the later roots fill gaps, as for the items).
func cacheSources() []origSource {
	var out []origSource
	for _, root := range archiveRoots {
		for _, tree := range cacheTrees {
			out = append(out, origSource{top: "cache", base: root, tree: tree, device: true})
		}
	}
	return out
}

// deviceRender names the circle symbol-on-background pictures (circle_logo_sb_<N>_bg_<M>.png). The client draws them itself
// (NaCircleSymbolMgr::CreateCircleImageRenderTexture_ composes the symbol over the background and saves the result into the
// same cache folder), so they are not originals and are never uploaded: Cherry serves the two pictures and the client
// makes the rest.
var deviceRender = regexp.MustCompile(`^circle_logo_sb_\d+_bg_\d+\.png$`)

// origSources are the only such originals uploaded. The key folder of each is its top name.
var origSources = append([]origSource{
	{top: "android-10.1.0.0-2024", base: originalAssetsRoot, tree: "avatar_data"},
	{top: "android-4.0.0.0-2016", base: originalAssetsRoot, file: "animation/fish/fish_ani_0001.png"},
	{top: "DailyBonus", base: extraDataset},
	{top: "DiarySkin", base: defaultDataset, file: "common/UIImage_hd/avatar_photo_bg.png"},
	{top: "DiarySkin", base: defaultDataset, file: "00001/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: defaultDataset, file: "00002/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: defaultDataset, file: "00003/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: defaultDataset, file: "00015/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: roboDataset, file: "00005/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: roboDataset, file: "00009/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: robo2015Dataset, file: "00014/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: roboDataset, file: "00016/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: quackyDataset, file: "00007/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: quackyDataset, file: "00010/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: quackyDataset, file: "00012/UIImage_hd/skin_info.json"},
	{top: "DiarySkin", base: quackyDataset, file: "00013/UIImage_hd/skin_info.json"},
	// Treasure World season pictures (SeasonInfo picture fields, economy.TreasureSeasonArt): the server's season art as
	// the robo iOS device cached it; served at /cherry/treasure/<name> from static/cache/season_master/.
	{top: "cache", base: roboDataset, tree: "season_master"},
	// Butler skin pictures (butlers.json skin_image, ButlerSkinInfo skinImgUrl): the server's skin and main pictures as the
	// robo iOS device cached them; served at /cherry/butler/<id>.png from static/cache/butler/.
	{top: "cache", base: roboDataset, tree: "butler/butler_skin_master"},
	{top: "cache", base: roboDataset, tree: "butler/butler_main"},
	// Butler voice lines (butlers.json voices, economy.ButlerVoiceZip): the original audio the robo iOS cache holds.
	{top: "cache", base: roboDataset, tree: "butler/butler_voice_master"},
	// Butler memory pictures (butlers.json memories, economy memoryPicture): the robo iOS cache's memory art, served at /cherry/butler/memory/<file>.png.
	{top: "cache", base: roboDataset, tree: "butler/butler_memory_master"},
	// The qbe iOS cache: voice lines for the other six butlers (1, 2, 4, 5, 6, 7; 44 each; Merry's 3 is robo's above, a
	// key listed earlier wins), four more Treasure World season looks (2019-04 .. 2020-01 stamps), and the original
	// Traditional Chinese string table stored under static/tx-tw/ so it stays separate from santi's 10.1 English static/tx/.
	{top: "cache", base: qbeDataset, tree: "butler/butler_voice_master"},
	{top: "cache", base: qbeDataset, tree: "season_master"},
	// The original Treasure World banner, shown on the EVENT screen (web/http.go treasureEventBanner).
	{top: "cache", base: roboDataset, file: "banner/20221005002530764.png"},
	{top: "stringtable", keyTop: "tx-tw", base: qbeDataset, file: "arts_strings.ast"},
}, cacheSources()...)

// origRoot is the folder a source's files are under.
func origRoot(src origSource) string {
	return filepath.Join(src.base, src.top, filepath.FromSlash(src.tree))
}

// joinRel is the path under top of a file found under origRoot.
func joinRel(tree, rel string) string {
	if tree == "" {
		return rel
	}
	return tree + "/" + rel
}

// cherryMadeName reports whether a path under a source is Cherry-made: a generated calendar tile (cherry_day*), an avatar
// badge picture (cherry_badge_*), the boss lobby's picture (cherry_boss_*) or anything under a -cherry/ folder (the probe the server answers, never a device file).
func cherryMadeName(rel string) bool {
	base := path.Base(rel)
	return strings.HasPrefix(base, "cherry_day") || strings.HasPrefix(base, "cherry_badge_") || strings.HasPrefix(base, "cherry_boss_") || strings.Contains("/"+rel, "/-cherry/")
}

// origObjects lists the origin originals of origSources, sorted by key. object.source is the top folder and object.rel the
// path under it, so the plan group is the source's own. A key listed by an earlier source wins; a half-downloaded file
// (partialFile) and a device render (deviceRender) are not listed.
func origObjects() ([]*object, error) {
	var objs []*object
	seen := map[string]bool{}
	for _, src := range origSources {
		dst := src.dest()
		if src.file != "" {
			p := filepath.Join(src.base, src.top, filepath.FromSlash(src.file))
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			objs = append(objs, &object{key: "static/" + dst + "/" + src.file, path: p, size: fi.Size(), source: dst, rel: src.file})
			continue
		}
		root := origRoot(src)
		if _, err := os.Stat(root); src.device && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if (src.device && partialFile(p, d.Name(), info.Size())) || deviceRender.MatchString(d.Name()) {
				return nil
			}
			rel := joinRel(src.tree, filepath.ToSlash(mustRel(root, p)))
			key := "static/" + dst + "/" + rel
			if seen[key] {
				return nil
			}
			seen[key] = true
			objs = append(objs, &object{key: key, path: p, size: info.Size(), source: dst, rel: rel})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dst, err)
		}
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].key < objs[j].key })
	return objs, nil
}

// origSourceOf names the origSources folder a bucket key belongs to ("" for any other key).
func origSourceOf(key string) string {
	for _, src := range origSources {
		dst := src.dest()
		if strings.HasPrefix(key, "static/"+dst+"/") {
			return dst
		}
	}
	return ""
}

// checkOrig refuses an origin original that is not one of origSources: it must be the listed file or sit under the listed
// folder, with the folder's own key, and it must not be Cherry-made.
func checkOrig(o *object) error {
	for _, src := range origSources {
		dst := src.dest()
		if o.source != dst || o.key != "static/"+dst+"/"+o.rel {
			continue
		}
		if cherryMadeName(o.rel) {
			return fmt.Errorf("%s is Cherry-made (cherry_day or -cherry/), not an original", o.key)
		}
		top := filepath.Join(src.base, src.top)
		switch {
		case src.file != "":
			if o.rel == src.file && o.path == filepath.Join(top, filepath.FromSlash(src.file)) {
				return nil
			}
		case src.tree == "" || strings.HasPrefix(o.rel, src.tree+"/"):
			if underAny(o.path, []string{origRoot(src)}) {
				return nil
			}
		}
	}
	return fmt.Errorf("original %s is not in one of the listed folders (origSources)", o.key)
}

// onlySource keeps the objects of one origin source.
func onlySource(objs []*object, source string) []*object {
	var out []*object
	for _, o := range objs {
		if o.source == source {
			out = append(out, o)
		}
	}
	return out
}

// origMounts maps each origin key folder to its local folders, for the tool's own reads (convert renders the avatar rigs).
func origMounts() map[string][]string {
	m := map[string][]string{}
	for _, src := range origSources {
		key, folder := "static/"+src.dest()+"/", filepath.Join(src.base, src.top)
		if !slices.Contains(m[key], folder) {
			m[key] = append(m[key], folder)
		}
	}
	return m
}

// originNames lists the origin source names the -only flag accepts.
func originNames() []string {
	names := make([]string, 0, len(origSources))
	for _, src := range origSources {
		names = append(names, src.dest())
	}
	return names
}
