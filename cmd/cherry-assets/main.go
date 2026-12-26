// Command cherry-assets uploads Cherry's game-asset dataset to the R2 bucket that streaming serves
// (internal/assets). It only reads the dataset; the dataset is never written.
//
// The bucket's key layout is an invariant: static/ holds only the original files, read from the archive roots
// below, and every object Cherry makes lives under cherry/ (its indexes in cherry/manifest/, generated packs in
// cherry/garden/). The planner refuses anything else (checkOrigins), so an original can never be replaced by a
// generated file.
//
//	cherry-assets plan                 counts and bytes per category and item kind (no network)
//	cherry-assets upload               upload what is missing (HEAD, then PUT), then the indexes
//	cherry-assets upload -missing-only list the bucket first and upload only keys missing or differing in size (skips unchanged indexes)
//	cherry-assets upload -packs-only   upload only the map packs and cherry/manifest/packs.json (no bulk indexes)
//	cherry-assets upload -only NAME    upload only one origin source (origSources: an APK folder or DailyBonus)
//	cherry-assets upload -cat CAT      upload only one bulk category and cherry/manifest/<cat>.json
//	cherry-assets prune [-yes]         delete cherry/item/ objects the plan no longer has and excluded bulk keys
//	cherry-assets verify               list the bucket and compare it with the plan; fails while legacy manifest/ keys remain
//	cherry-assets migrate-manifests    one-time: copy manifest/ to cherry/manifest/, then delete the legacy keys (no dataset)
//	cherry-assets convert              local only: convert the 2014 iOS item.zip items no backup has into the generated tree
//	cherry-assets export -base F -tar T local only: one tar of what a local_dir host lacks (changes vs base + indexes)
//
// Other hosts bring their own dataset: .agents/DATASET.md says how to point the roots below at it.
//
// Credentials come from %LOCALAPPDATA%\Cherry\cloudflare.json and are never printed or logged. Logs go to
// %TEMP% (keys and sizes only).
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"cherry/internal/assets"
	"cherry/internal/config"
)

// defaultDataset is the santi backup, the first root: the bulk categories come from it alone.
const defaultDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\santi-backup-20260921\jp.naver.lineplay.android\files`

// itemZipPath is the 2014 iOS item archive. Only the converter reads it (convert); the server never does.
const itemZipPath = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\lineplay-original-assets\ios-mini-4.3-2014\item.zip`

// extraDataset is the lpbackup device backup. Only the items and map packs it has and santi lacks are added; its
// bulk categories are never read.
const extraDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\lpbackup\jp.naver.lineplay.android\files`

// miawDataset is the "miaw" donation (2026-11-06): pet folders from a donor's device. Like lpbackup only what
// the earlier roots lack is added (per file; santi and lpbackup win). Audit 2026-11-07: its 14 new pet folders
// carry no Cherry markers (no -cherry/, cherry_day*, Cherry id block) and its dp.png are the official composed
// illustrations (effects, the 326400305 dp.png is byte-identical to santi's), not Cherry's skeleton renders. Its
// treasure_world_assets/UIResource copy is byte-identical to santi and is not a root.
const miawDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\miaw-backup\pet_files\files`

// roboDataset is the "robo" donation (2026-11-13): an iOS client's app sandbox (cache dates 2022-09 to 2023-05).
// Its Library/Caches folder has the Android files/ layout, and the shared files are byte-identical to santi
// (artsitem, png, avb, avc; aniproj differ only by CRLF line ends). Audit 2026-11-16: no Cherry markers (no
// -cherry/, cherry_day*, Cherry id block; Cherry never served an iOS client), three partial downloads (empty or
// "*__" files, skipped by partialFile). Like lpbackup only what the earlier roots lack is added. It is the only source of
// the circle room's map pack (circle/2012221744.mworldpack, the original cat-hot-spa room; 2026-11-17).
const roboDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\robo-backup-20261113\Library\Caches`

// robo2015Dataset is the second "robo" donation (2026-11-27): an older iOS v3.2.1 app sandbox (cache dates
// 2016-12 to 2018-05). Its Library/Caches folder has the Android files/ layout with 1409_iteminfo.artsitem items;
// 1,765 of 1,768 shared item files are byte-identical to earlier roots (the other 3 are .aniproj differing only
// by CRLF). Audit 2026-11-27: no Cherry markers (no -cherry/, cherry_day*, Cherry id block), two partial
// downloads in item/dress/225401988 (0-byte "*__", skipped by partialFile). Like lpbackup and roboDataset, only
// what earlier roots lack is added (303 new item IDs, 130 existing IDs gaining files, 30 Avatar Pic photozone
// frames 001..030, 8 Lucky Spin files, plus DiarySkin/00014 in origin.go).
const robo2015Dataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\robo-2015backup-20261127\Library\Caches`

// quackyDataset is the "Quacky" donation (2026-11-28): an iOS v4.8.2 app sandbox (cache dates 2017-01 to 2019-01,
// app reopened 2024-07). Audit 2026-11-28: no Cherry markers (no -cherry/, cherry_day*, cherry_gb_, Cherry id block;
// newest file 2024-07-14); 177 of 181 item files that differ from earlier roots differ only by CRLF. Like the other
// later roots only what earlier roots lack is added: 3,883 item ids (3,484 with art), files for 1,112 existing ids
// (434 gain art), Avatar Pic frames, Circle symbols and backgrounds, and the world packs in quackyPacks.
const quackyDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\quacky-backup-20261128\Library\Caches`

// qbeDataset is the "qbe" donation (2026-12-02): an iOS v8.1.0.1 app sandbox, language tw, game cache dates 2019-04 to
// 2021-03 (app reopened 2024-06). Audit 2026-12-02 and an MD5 diff on 2026-12-06 (%TEMP%\opencode\cherry\qbe-diff-20261206\
// report.md): no Cherry markers (no -cherry/, cherry_day*, cherry_gb_, cherry_badge_, Cherry id block; newest game file
// 2024-06-16), no zero-filled file and no .png without a PNG signature among what it adds; 1,048 of 1,122 item files that
// differ from earlier roots differ only by CRLF, and the other 74 are older revisions the earlier roots rightly keep.
// Its private files (other players' pictures under cache/avatar_*, cache/diary, cache/realsize, cache/profiles,
// cache/chatting; the donor's artsdata.db, cache/actionsticker, cache/preset, prefs) are never read: the uploader reads
// only items, packs, craft art, cacheTrees, item thumbnails and its origSources. Like the other later roots it adds only
// what earlier roots lack: 22,806 item ids (21,815 with art), files for 7,367 existing ids, 21 complete pets, all 126 new
// map packs (the server lists only referenced packs to clients), and it heals the zero-filled robo copy of interior
// 123400191 (zeroFilled).
const qbeDataset = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts\qbe-backup-20261202\Library\Caches`

// rootPacks limits the map packs a root contributes to the listed "<dir>/<name>" files. A root missing here contributes
// all its packs. Since 2026-12-05 the server lists only the packs data/gardens.json, data/squares.json and
// data/circle.json reference (cmd/cherry SetListedPacks), so an unreferenced pack in the bucket costs players nothing;
// the Quacky limit predates that.
var rootPacks = map[string][]string{
	quackyDataset: quackyPacks,
}

// quackyPacks are the Quacky world packs data/squares.json uses (2026-11-28): LINE Stadium (worldcup), Dance Hall
// Square and Secret Square (Beauty and the Beast), and the seasonal versions of Disney Square (spring, Frozen),
// LINE Park, LINE Café and LINE City Shibuya (winter, CanCam Valentine). Its other 17 packs are older revisions no
// Square uses, or maps whose items have no art in any archive (Hello Kitty park 1708282100, Disney 1612141703).
var quackyPacks = []string{
	"world/1511241826.mworldpack", "world/1704051900.mworldpack", "world/1704052000.mworldpack",
	"world/1704061001.mworldpack", "world/1701061003.mworldpack", "world/1612213000.mworldpack",
	"world/1612191001.mworldpack", "world/1612234001.mworldpack", "world/1806194000.mworldpack",
}

// The roots are fixed on purpose: santi and lpbackup were taken before any device talked to Cherry, and the
// 2026-10-26 isolation audit found none of Cherry's generated bytes in them; miaw, both robo donations, Quacky and qbe
// passed their own audits (above). A newer device backup holds files Cherry made at the client's own paths (item
// dp.png composites, the DailyBonus skin, files/animation/-cherry/), so adding one as a root needs a new audit; there
// is deliberately no flag for it.
var archiveRoots = []string{defaultDataset, extraDataset, miawDataset, roboDataset, robo2015Dataset, quackyDataset, qbeDataset}

// chatActionPrefix is the version prefix of the chat action icons in the santi cache,
// cache/action/00005_chatting_deco_action_<name>.png. The client reads them under checkresource2 ch 00005, and
// Cherry serves them without the prefix.
const chatActionPrefix = "00005_"

// excludedBulk holds bulk keys skipped during planning and refused by checkObject.
// static/animation/world_icon/ds_easter_w_exchange_i0.png is a 32x42 PNG in santi-backup-20260921 padded/corrupted
// to 101,140,895 bytes (nearly 1/3 of a fresh install), which stalled slow-link players at 118 MB; excluded by user
// decision (2026-11-22).
var excludedBulk = map[string]bool{
	"static/animation/world_icon/ds_easter_w_exchange_i0.png": true,
}

// bulkSource maps a bulk category to its dataset folder. only, when set, limits the category to those
// files (paths relative to dir); subui is the one plist of UIResource, tx the string table. prefix is put in front
// of rel in the category; anyRoot takes the files from every root (later roots fill gaps), not only the first.
type bulkSource struct {
	cat, dir string
	only     []string
	prefix   string
	anyRoot  bool
}

var bulkSources = []bulkSource{
	{cat: "animation", dir: "animation"},
	{cat: "sound", dir: "sound"},
	{cat: "ui", dir: "UIResource"},
	{cat: "subui", dir: "UIResource", only: []string{"MarbleChallengePopup.plist"}},
	{cat: "tx", dir: "stringtable", only: []string{"arts_strings.ast"}},
	// Square list pictures (squares.json icon, theme_info IconPath). The 10.1 client never fetches its squareui
	// category, so they ride the animation list like its stock world_icon/ files (square-thumbs-spec, 2026-11-16);
	// the originals are in the robo iOS cache's world/icon/. One picture per squares.json icon (Runway Square has none);
	// square_thum_city234.png is byte-identical to square_thum_city.png (Shibuya's picture).
	{cat: "animation", dir: "world/icon", prefix: "world_icon/", anyRoot: true,
		only: []string{"square_thum_city.png", "square_thum_cafe.png", "square_thum_riding_pet.png",
			"square_thum_park.png", "square_thum_island.png", "square_thum_city234.png", "square_thum_disney_03.png",
			"squarethumb_dd.png", "squarethumb_HM.png", "square_thum_sanrio.png",
			// LINE Stadium's trophy and the Beauty and the Beast picture (Dance Hall and Secret Square), 2026-11-28; both
			// are in the robo and Quacky caches.
			"square_thum_stadium.png", "theme_icon_19_beauty_01.png",
			// qbe donation Squares (2026-12-06): Frozen 2, UNDER THE SEA, Marvel, Lucky 7, 8th Anniversary, Pepper.
			"squarethumb_frozen2.png", "squarethumb_underthesea.png", "square_thum_marvel.png",
			"square_thum_7th.png", "8th_square_icon.png", "square_thumb_pepper.png"}},
}

// object is one R2 object to upload. Bulk objects also feed their category's index.
type object struct {
	key  string // static/<cat>/<rel>, static/item/<kind>/<id>/<rel>, static/<dir>/<name> (map pack), static/chatting/action_hd/<name>, static/garden01|craft01|photozone/frame/<rel> (craft art, frames), or cherry/... when generated
	path string // local file
	size int64
	cat  string // bulk category; "" for item and pack files
	pack string // map pack directory (garden or world); "" otherwise
	rel  string // path within the category or pack directory (bulk and packs only)
	md5  string // uppercase hex, set when the file is read by upload
	// generated marks a Cherry-made object: its key is under cherry/, its path is not an archive file, and recipe
	// names the generator and its sources.
	generated bool
	recipe    string
	// source is the origin folder of an original (origin.go): key static/<source>/<rel>, path under the source's folder.
	source string
}

// buildObjects lists every object the server streams, sorted by key. roots are dataset folders in priority order.
// The bulk categories come from roots[0] alone, so the indexes describe that dataset. Items and map packs of a
// later root are added only where no earlier root has the same key; a duplicate within one root is an error.
// Shop thumbnails from an iOS cache (thumbObjects) come last: one fills an item's missing dp.png only when no root has
// that dp.png in its item folder and some root has other files of that item (no dp-only folders are made).
// The result is checked by checkOrigins before anything is uploaded.
func buildObjects(roots []string) ([]*object, error) {
	var objs, thumbs []*object
	have := map[string]bool{}
	for i, root := range roots {
		got, err := listRoot(root, i == 0)
		if err != nil {
			return nil, err
		}
		sort.Slice(got, func(a, b int) bool { return got[a].key < got[b].key })
		for j, o := range got {
			if j > 0 && o.key == got[j-1].key {
				return nil, fmt.Errorf("duplicate key %s", o.key)
			}
			if !have[o.key] {
				have[o.key] = true
				objs = append(objs, o)
			}
		}
		th, err := thumbObjects(root)
		if err != nil {
			return nil, err
		}
		thumbs = append(thumbs, th...)
	}
	items := map[string]bool{}
	for _, o := range objs {
		if p := strings.SplitN(o.key, "/", 5); len(p) == 5 && p[0] == "static" && p[1] == "item" {
			items[p[2]+"/"+p[3]] = true
		}
	}
	for _, o := range thumbs {
		if !have[o.key] && items[itemRef(o.key)] {
			have[o.key] = true
			objs = append(objs, o)
		}
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].key < objs[j].key })
	if err := checkOrigins(objs, roots); err != nil {
		return nil, err
	}
	return objs, nil
}

// checkOrigins enforces the key layout. An original (not generated) must have a static/ key and come from one of
// roots. A generated object must have a recipe, must not read an archive file, and must sit under cherry/ where
// its kind allows: a generated pack is cherry/garden/<name> (assets.GeneratedPackKey) and any other generated
// object stays out of cherry/manifest/, which holds the indexes.
func checkOrigins(objs []*object, roots []string) error {
	for _, o := range objs {
		if err := checkObject(o, roots); err != nil {
			return fmt.Errorf("%s (%s): %w", o.key, o.path, err)
		}
	}
	// A converted item is never a device-backup original: an original under static/item/ with the same kind and id
	// is refused (the converter skips every id a backup has, so this only trips on a stale tree).
	converted := map[string]bool{}
	for _, o := range objs {
		if o.generated {
			if ref := itemRef(o.key); ref != "" {
				converted[ref] = true
			}
		}
	}
	for _, o := range objs {
		if !o.generated && strings.HasPrefix(o.key, "static/item/") && converted[itemRef(o.key)] {
			return fmt.Errorf("%s (%s): a converted item is not an original", o.key, o.path)
		}
	}
	return nil
}

func checkObject(o *object, roots []string) error {
	if excludedBulk[o.key] {
		return errors.New("excluded corrupted bulk object")
	}
	if o.source != "" {
		return checkOrig(o)
	}
	if !o.generated {
		switch {
		case !strings.HasPrefix(o.key, "static/"):
			return errors.New("original outside static/")
		case !underAny(o.path, roots):
			return errors.New("original is not under an archive root")
		case cherryItemKey(o.key):
			return errors.New("Cherry-made item in a device backup is not an original")
		case strings.Contains(o.key, "/-cherry/") || cherryMadeName(o.key):
			return errors.New("Cherry-made file (the -cherry/ probe, a cherry_day calendar tile or a cherry_badge_ picture) is not an original")
		case strings.HasPrefix(o.key, "static/animation/") && strings.HasSuffix(o.key, ".aniproj") && cherryMarkedAniproj(o.path):
			return errors.New("animation file carries Cherry symbols (a device copy of Cherry's custom-picture superset, economy/gardenicons.go), not an original")
		}
		return nil
	}
	switch {
	case o.recipe == "":
		return errors.New("generated object has no recipe")
	case underAny(o.path, roots):
		return errors.New("generated object reads an archive file")
	case strings.HasPrefix(o.key, assets.CherryPrefix+"item/"):
		if len(strings.Split(o.key, "/")) != 5 || itemRef(o.key) == "" {
			return errors.New("generated item must be cherry/item/<kind>/<id>/<file>")
		}
	case o.pack != "":
		if o.pack != "garden" || o.key != assets.GeneratedPackKey(o.rel) {
			return fmt.Errorf("generated pack must be %s", assets.GeneratedPackKey(o.rel))
		}
	case !strings.HasPrefix(o.key, assets.CherryPrefix) || strings.HasPrefix(o.key, assets.ManifestPrefix):
		return fmt.Errorf("generated object must be under %s, outside %s", assets.CherryPrefix, assets.ManifestPrefix)
	}
	return nil
}

// cherryItemKey reports whether key is a static/item/<kind>/<id>/… file whose id is in Cherry's own block
// (assets.IsCherryItem): a generated item a device downloaded from Cherry, never ground truth.
func cherryItemKey(key string) bool {
	parts := strings.SplitN(strings.TrimPrefix(key, "static/item/"), "/", 3)
	if len(parts) < 3 || !strings.HasPrefix(key, "static/item/") {
		return false
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	return err == nil && assets.IsCherryItem(id)
}

// underAny reports whether p is inside one of roots.
func underAny(p string, roots []string) bool {
	for _, r := range roots {
		rel, err := filepath.Rel(r, p)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// listRoot lists the objects of one dataset root. first marks the upload source: only it has bulk categories and
// chat icons, and it must have every folder. A later root without a folder (lpbackup has no world/) contributes
// nothing for it. The first root must have every folder except the circle map pack folder (see the pack loop).
func listRoot(dataset string, first bool) ([]*object, error) {
	var objs []*object
	for _, src := range bulkSources {
		if !first && !src.anyRoot {
			continue
		}
		root := filepath.Join(dataset, src.dir)
		if _, err := os.Stat(root); src.anyRoot && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			rel := filepath.ToSlash(mustRel(root, p))
			if src.only != nil && !slices.Contains(src.only, rel) {
				return nil
			}
			rel = src.prefix + rel
			key := "static/" + src.cat + "/" + rel
			if excludedBulk[key] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			objs = append(objs, &object{key: key, path: p, size: info.Size(), cat: src.cat, rel: rel})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", src.dir, err)
		}
	}
	// Map packs: the top-level <digits>.mworldpack files of garden, world and circle. The extracted folders beside them
	// are not served.
	for _, dir := range assets.PackDirs {
		root := filepath.Join(dataset, dir)
		ents, err := os.ReadDir(root)
		if err != nil {
			// santi (the first root) has no circle/: the circle room's map is only in the robo donation.
			if errors.Is(err, fs.ErrNotExist) && (!first || dir == "circle") {
				continue
			}
			return nil, err
		}
		allow, limited := rootPacks[dataset]
		for _, ent := range ents {
			if ent.IsDir() || !ent.Type().IsRegular() || !strings.HasSuffix(ent.Name(), ".mworldpack") {
				continue
			}
			if limited && !slices.Contains(allow, dir+"/"+ent.Name()) {
				continue
			}
			if !assets.ValidPack(dir, ent.Name()) {
				return nil, fmt.Errorf("%s: not a map pack name", filepath.Join(dir, ent.Name()))
			}
			info, err := ent.Info()
			if err != nil {
				return nil, err
			}
			objs = append(objs, &object{key: "static/" + dir + "/" + ent.Name(), path: filepath.Join(root, ent.Name()), size: info.Size(), pack: dir, rel: ent.Name()})
		}
	}
	// Chat action icons come from the first root only and are not manifest entries (the client never lists them).
	if first {
		chatDir := filepath.Join(dataset, "cache", "action")
		ents, err := os.ReadDir(chatDir)
		if err != nil {
			return nil, fmt.Errorf("cache/action: %w", err)
		}
		for _, ent := range ents {
			name, ok := strings.CutPrefix(ent.Name(), chatActionPrefix)
			if !ok || !assets.ChatActionFile(name) || !ent.Type().IsRegular() {
				continue
			}
			info, err := ent.Info()
			if err != nil {
				return nil, err
			}
			objs = append(objs, &object{key: "static/chatting/action_hd/" + name, path: filepath.Join(chatDir, ent.Name()), size: info.Size()})
		}
	}
	craft, err := craftObjects(dataset)
	if err != nil {
		return nil, err
	}
	objs = append(objs, craft...)
	var idDirs []string
	for _, kind := range assets.ItemKinds {
		kindDir := filepath.Join(dataset, "item", kind)
		ents, err := os.ReadDir(kindDir)
		if err != nil {
			if !first && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, ent := range ents {
			// Only numeric folders are item ids; the client never requests any other name.
			if !ent.IsDir() || !isDigits(ent.Name()) {
				continue
			}
			idDirs = append(idDirs, "item/"+kind+"/"+ent.Name())
		}
	}
	items, err := itemFiles(dataset, idDirs)
	return append(objs, items...), err
}

// itemFiles lists the whole files of item folders ("item/<kind>/<id>" under dataset), in no order. partialFile opens each
// file, so the folders are read in parallel: one at a time took over ten minutes for the roots' 550,000 files.
func itemFiles(dataset string, idDirs []string) ([]*object, error) {
	lists, errs := make([][]*object, len(idDirs)), make([]error, len(idDirs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				idDir := filepath.Join(dataset, filepath.FromSlash(idDirs[i]))
				errs[i] = filepath.WalkDir(idDir, func(p string, d fs.DirEntry, err error) error {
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
					if partialFile(p, d.Name(), info.Size()) {
						return nil
					}
					key := "static/" + idDirs[i] + "/" + filepath.ToSlash(mustRel(idDir, p))
					lists[i] = append(lists[i], &object{key: key, path: p, size: info.Size()})
					return nil
				})
			}
		}()
	}
	for i := range idDirs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return slices.Concat(lists...), errors.Join(errs...)
}

// partialFile reports a file a device left half-downloaded: empty, a "<name>__" temporary, or zero-filled (zeroFilled).
// It is never served (the robo backup has three empty ones; the client would draw nothing from them anyway), so a later
// root's copy fills the key.
func partialFile(p, name string, size int64) bool {
	return size == 0 || strings.HasSuffix(name, "__") || zeroFilled(p)
}

// zeroFilled reports a file whose every byte is 0: the right size but no content, as iOS leaves a download that never
// completed (the robo backup's interior 123400191: artsitem, BGM.ogg and 20 pictures, all zeros; qbe has them intact).
// No original game file is all zeros (2026-12-06 scan of the whole bucket). An unreadable file counts as zero-filled.
func zeroFilled(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return true
	}
	defer f.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := f.Read(buf)
		for _, b := range buf[:n] {
			if b != 0 {
				return false
			}
		}
		if err != nil {
			return true // all zeros up to the end, or unreadable
		}
	}
}

// thumbPattern names an iOS shop-thumbnail cache folder: the client keeps the dp.png it fetched from
// /img/read/arts_item_<kind>_<id>/dp.png in cache/arts_item_<kind>_<id>/ (and only there when it never opened the item).
var thumbPattern = regexp.MustCompile(`^arts_item_([a-z]+)_(\d+)$`)

// thumbObjects lists the shop thumbnails of one dataset root's cache as static/item/<kind>/<id>/dp.png objects (kinds in
// assets.ItemKinds; set thumbnails and other kinds are skipped). buildObjects uses them only to fill a missing dp.png.
func thumbObjects(dataset string) ([]*object, error) {
	cache := filepath.Join(dataset, "cache")
	ents, err := os.ReadDir(cache)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var objs []*object
	for _, ent := range ents {
		m := thumbPattern.FindStringSubmatch(ent.Name())
		if m == nil || !ent.IsDir() || !slices.Contains(assets.ItemKinds, m[1]) {
			continue
		}
		p := filepath.Join(cache, ent.Name(), "dp.png")
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || partialFile(p, "dp.png", info.Size()) {
			continue
		}
		objs = append(objs, &object{key: "static/item/" + m[1] + "/" + m[2] + "/dp.png", path: p, size: info.Size()})
	}
	return objs, nil
}

// craftObjects lists the static-base folders of assets.CraftDirs in one dataset root (assets.CraftRel): the craft
// folder item/craftitem/ first, then the download cache cache/, both at the same relative path. A path both folders
// hold is listed once, from the craft folder, which is what cherry-assets serves in place when streaming is off
// (ServeGardenCraftArt). A missing folder contributes nothing.
func craftObjects(dataset string) ([]*object, error) {
	var objs []*object
	seen := map[string]bool{}
	for _, base := range []string{filepath.Join(dataset, "item", "craftitem"), filepath.Join(dataset, "cache")} {
		for _, dir := range assets.CraftDirs {
			root := filepath.Join(base, dir)
			if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() || !d.Type().IsRegular() {
					return nil
				}
				rel := filepath.ToSlash(mustRel(base, p))
				if _, ok := assets.CraftRel("/" + rel); !ok || seen[rel] {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				if partialFile(p, d.Name(), info.Size()) {
					return nil
				}
				seen[rel] = true
				objs = append(objs, &object{key: "static/" + rel, path: p, size: info.Size()})
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", dir, err)
			}
		}
	}
	return objs, nil
}

// craftGroup names the plan group of a Garden craft object key ("craft:garden01"), or "" for any other key.
func craftGroup(key string) string {
	rel, ok := strings.CutPrefix(key, "static/")
	if !ok {
		return ""
	}
	if _, ok := assets.CraftRel("/" + rel); !ok {
		return ""
	}
	dir, _, _ := strings.Cut(rel, "/")
	return "craft:" + dir
}

// onlyPacks keeps the map pack objects.
func onlyPacks(objs []*object) []*object {
	var out []*object
	for _, o := range objs {
		if o.pack != "" {
			out = append(out, o)
		}
	}
	return out
}

// onlyCat keeps the bulk objects of one category.
func onlyCat(objs []*object, cat string) []*object {
	var out []*object
	for _, o := range objs {
		if o.cat == cat {
			out = append(out, o)
		}
	}
	return out
}

func mustRel(base, p string) string {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		panic(err) // both paths come from the same walk
	}
	return rel
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// totals summarises the objects per group ("bulk:<cat>", "pack:<dir>", "chat:action", "craft:<dir>", "item:<kind>", "generated").
type totals struct {
	count map[string]int
	bytes map[string]int64
}

func summarize(objs []*object) totals {
	t := totals{count: map[string]int{}, bytes: map[string]int64{}}
	for _, o := range objs {
		var group string
		switch {
		case o.generated:
			group = "generated"
		case o.cat != "":
			group = "bulk:" + o.cat
		case o.source != "":
			group = "orig:" + o.source
		case o.pack != "":
			group = "pack:" + o.pack
		case craftGroup(o.key) != "":
			group = craftGroup(o.key)
		case strings.HasPrefix(o.key, "static/chatting/"):
			group = "chat:action"
		default:
			group = "item:" + strings.Split(o.key, "/")[2]
		}
		t.count[group]++
		t.bytes[group] += o.size
	}
	return t
}

func printPlan(objs []*object) {
	t := summarize(objs)
	groups := make([]string, 0, len(t.count))
	for g := range t.count {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	var bulkN, packN, chatN, craftN, itemN, genN, origN int
	var bulkB, packB, chatB, craftB, itemB, genB, origB int64
	for _, g := range groups {
		fmt.Printf("%-16s %8d objects %14d bytes\n", g, t.count[g], t.bytes[g])
		switch {
		case strings.HasPrefix(g, "bulk:"):
			bulkN += t.count[g]
			bulkB += t.bytes[g]
		case strings.HasPrefix(g, "pack:"):
			packN += t.count[g]
			packB += t.bytes[g]
		case strings.HasPrefix(g, "chat:"):
			chatN += t.count[g]
			chatB += t.bytes[g]
		case strings.HasPrefix(g, "craft:"):
			craftN += t.count[g]
			craftB += t.bytes[g]
		case g == "generated":
			genN += t.count[g]
			genB += t.bytes[g]
		case strings.HasPrefix(g, "orig:"):
			origN += t.count[g]
			origB += t.bytes[g]
		default:
			itemN += t.count[g]
			itemB += t.bytes[g]
		}
	}
	fmt.Printf("%-16s %8d objects %14d bytes\n", "bulk total", bulkN, bulkB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "pack total", packN, packB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "chat total", chatN, chatB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "craft total", craftN, craftB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "item total", itemN, itemB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "generated", genN, genB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "origin total", origN, origB)
	fmt.Printf("%-16s %8d objects %14d bytes\n", "all", bulkN+packN+chatN+craftN+itemN+genN+origN, bulkB+packB+chatB+craftB+itemB+genB+origB)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cherry-assets plan|upload|export|verify|prune|migrate-manifests|convert [flags]")
		os.Exit(2)
	}
	// The same resolver as the server: CHERRY_DATA_DIR and CHERRY_CACHE_DIR, else the lab folder.
	cfg, err := config.Load(nil, os.LookupEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cherry-assets:", err)
		os.Exit(2)
	}
	config.Activate(cfg)
	assets.GeneratedItemRoot = filepath.Join(cfg.DataDir, "generated", "item")
	cmd, args := os.Args[1], os.Args[2:]
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	concurrency := flags.Int("concurrency", 64, "parallel R2 requests (upload)")
	missingOnly := flags.Bool("missing-only", false, "list R2 first and upload only missing/size-changed keys (upload)")
	packsOnly := flags.Bool("packs-only", false, "upload only the map packs and cherry/manifest/packs.json (upload)")
	only := flags.String("only", "", "upload only this origin source ("+strings.Join(originNames(), ", ")+") (upload)")
	catFlag := flags.String("cat", "", "upload only this bulk category ("+strings.Join(assets.Categories, ", ")+") and its manifest (upload)")
	zipFlag := flags.String("zip", itemZipPath, "the 2014 iOS item.zip to convert (convert)")
	yes := flags.Bool("yes", false, "delete the stale objects (prune; without it prune only counts them)")
	outFlag := flags.String("out", assets.GeneratedItemRoot, "the generated item tree: convert writes it, plan/upload read it")
	baseFlag := flags.String("base", "", "what the host's bucket folder holds now: key<TAB>md5 lines (export)")
	tarFlag := flags.String("tar", "", "the tar file to write (export)")
	_ = flags.Parse(args)
	if cmd == "upload" {
		if (*packsOnly && *only != "") || (*catFlag != "" && (*packsOnly || *only != "")) || (*missingOnly && (*packsOnly || *only != "" || *catFlag != "")) {
			fail("upload: -missing-only, -packs-only, -only, and -cat are mutually exclusive")
		}
		if *catFlag != "" && !slices.Contains(assets.Categories, *catFlag) {
			fail("upload: unknown category %q (one of %s)", *catFlag, strings.Join(assets.Categories, ", "))
		}
	}

	if cmd == "migrate-manifests" { // R2 only: it moves the existing indexes and never reads the dataset
		if err := runMigrate(context.Background()); err != nil {
			fail("migrate-manifests: %v", err)
		}
		return
	}
	if cmd == "convert" { // local only: the iOS-only items into the generated tree (no R2, no archive writes)
		if err := runConvert(*zipFlag, *outFlag); err != nil {
			fail("convert: %v", err)
		}
		return
	}
	objs, err := planOriginals()
	if err != nil {
		fail("dataset: %v", err)
	}
	origins, err := origObjects()
	if err != nil {
		fail("origin originals: %v", err)
	}
	objs = append(objs, origins...)
	if err := checkOrigins(objs, originalRoots()); err != nil {
		fail("dataset: %v", err)
	}
	objs, err = withGenerated(objs, originalRoots(), *outFlag)
	if err != nil {
		fail("generated items: %v", err)
	}
	switch cmd {
	case "plan":
		printPlan(objs)
	case "upload":
		if *catFlag != "" {
			objs = onlyCat(objs, *catFlag)
		}
		if *packsOnly {
			objs = onlyPacks(objs)
		}
		if *only != "" {
			objs = onlySource(objs, *only)
			if len(objs) == 0 {
				fail("upload: no origin source %q (one of %s)", *only, strings.Join(originNames(), ", "))
			}
		}
		if *missingOnly {
			if err := runUploadMissing(context.Background(), objs, *concurrency); err != nil {
				fail("upload: %v", err)
			}
			return
		}
		if err := runUpload(context.Background(), objs, *concurrency, *packsOnly, *only != "", *catFlag, nil); err != nil {
			fail("upload: %v", err)
		}
	case "verify":
		if err := runVerify(context.Background(), objs); err != nil {
			fail("verify: %v", err)
		}
	case "export":
		if err := runExport(objs, *baseFlag, *tarFlag); err != nil {
			fail("export: %v", err)
		}
	case "prune":
		if err := runPrune(context.Background(), objs, *yes); err != nil {
			fail("prune: %v", err)
		}
	default:
		fail("unknown command %q", cmd)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "cherry-assets: "+format+"\n", args...)
	os.Exit(1)
}

// runMigrate moves the legacy manifest/ indexes to cherry/manifest/ (assets.MigrateManifests).
func runMigrate(ctx context.Context) error {
	cfg, err := loadR2()
	if err != nil {
		return err
	}
	return assets.MigrateManifests(ctx, assets.NewClient(cfg), func(msg string) { fmt.Println(msg) })
}

// credsPath is cloudflare.json in the data directory (%LOCALAPPDATA%\Cherry\cloudflare.json by default).
func credsPath() (string, error) {
	base, err := config.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "cloudflare.json"), nil
}

func loadR2() (assets.Config, error) {
	p, err := credsPath()
	if err != nil {
		return assets.Config{}, err
	}
	return assets.LoadConfig(p)
}

// cherryMarkedAniproj reports whether the animation file at p holds Cherry's custom Garden pictures: a device that played on
// Cherry keeps Cherry's superset of mainhome_button.aniproj (cherry_gb_ symbols, pictures under -cherry/). An unreadable
// file counts as marked, so it is refused rather than taken as an original.
func cherryMarkedAniproj(p string) bool {
	b, err := os.ReadFile(p)
	return err != nil || bytes.Contains(b, []byte("cherry_gb_")) || bytes.Contains(b, []byte("/-cherry/"))
}
