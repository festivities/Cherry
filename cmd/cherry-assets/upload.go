package main

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cherry/internal/assets"
)

// runUpload stores every object that is missing or different in R2 (PUT unless have lists it identical), then writes the
// indexes. The indexes are written only when every object is in place, so Cherry never
// lists a file R2 does not have. packsOnly skips the bulk indexes (objs must then be the map
// packs only, since the bulk indexes list every bulk object given).
// origOnly uploads one origin source only (-only): no index, no pack list.
// cat, when non-empty, uploads only that bulk category (-cat) and writes only cherry/manifest/<cat>.json.
// have is the bucket listing from listBucket; nil makes the run list the bucket itself.
func runUpload(ctx context.Context, objs []*object, concurrency int, packsOnly, origOnly bool, cat string, have map[string]assets.Object) error {
	cfg, err := loadR2()
	if err != nil {
		return err
	}
	logPath := filepath.Join(os.TempDir(), "cherry-assets-"+time.Now().Format("20060102-150405")+".log")
	lf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer lf.Close()
	logger := log.New(lf, "", log.LstdFlags)
	fmt.Printf("log: %s\n", logPath)
	logger.Printf("start: %d objects, bucket %s, concurrency %d", len(objs), cfg.Bucket, concurrency)

	// Probe the signature first: a HEAD for a key that never exists must answer 404, not 403.
	client := assets.NewClient(cfg)
	if _, err := client.Head(ctx, "probe/cherry-assets-check"); !errors.Is(err, assets.ErrNotFound) {
		return fmt.Errorf("R2 probe: %v", err)
	}
	return uploadWithClient(ctx, client, logger, objs, concurrency, packsOnly, origOnly, cat, have)
}

// listBucket returns every object under static/ and cherry/, keyed by object key, with its size and ETag.
// One listing per run replaces a HEAD per object. It returns a non-nil map even when the bucket is empty.
func listBucket(ctx context.Context, client *assets.Client) (map[string]assets.Object, error) {
	have := map[string]assets.Object{}
	for _, prefix := range []string{"static/", assets.CherryPrefix} {
		token := ""
		for {
			page, next, err := client.ListPage(ctx, prefix, token)
			if err != nil {
				return nil, fmt.Errorf("list %s: %w", prefix, err)
			}
			for _, o := range page {
				have[o.Key] = o
			}
			if next == "" {
				break
			}
			token = next
		}
	}
	return have, nil
}

// runUploadMissing lists the bucket once (static/ and cherry/) and uploads only planned objects that are
// absent or differ in size in R2. It refuses to run if any missing object belongs to a bulk category, map
// pack, or generated item (which require rewriting cherry/manifest/* via full upload / -cat / -packs-only).
func runUploadMissing(ctx context.Context, objs []*object, concurrency int) error {
	cfg, err := loadR2()
	if err != nil {
		return err
	}
	client := assets.NewClient(cfg)
	have, err := listBucket(ctx, client)
	if err != nil {
		return err
	}
	var missing []*object
	for _, o := range objs {
		if h, ok := have[o.key]; ok && h.Size == o.size {
			continue
		}
		if o.cat != "" || o.pack != "" || o.generated {
			return fmt.Errorf("-missing-only: %s belongs to a manifest-tracked group; use full upload, -cat, or -packs-only", o.key)
		}
		missing = append(missing, o)
	}
	fmt.Printf("missing-only: %d missing/changed of %d planned objects\n", len(missing), len(objs))
	if len(missing) == 0 {
		return nil
	}
	return runUpload(ctx, missing, concurrency, false, true, "", have)
}

// uploadWithClient uploads objs with the given workers. have is the bucket listing; nil lists the bucket first.
func uploadWithClient(ctx context.Context, client *assets.Client, logger *log.Logger, objs []*object, concurrency int, packsOnly, origOnly bool, cat string, have map[string]assets.Object) error {
	if have == nil {
		var err error
		if have, err = listBucket(ctx, client); err != nil {
			return err
		}
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	r := &uploader{client: client, log: logger, total: int64(len(objs)), stop: stop, have: have}
	stopProgress := r.progress()
	jobs := make(chan *object)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range jobs {
				if ctx.Err() == nil {
					r.one(ctx, o)
				}
			}
		}()
	}
	for _, o := range objs {
		jobs <- o
	}
	close(jobs)
	wg.Wait()
	stopProgress()

	summary := fmt.Sprintf("objects: %d done, %d uploaded, %d already present, %d failed, %.1f MB uploaded",
		r.done.Load(), r.uploaded.Load(), r.skipped.Load(), r.failed.Load(), float64(r.bytesUp.Load())/1e6)
	fmt.Println(summary)
	logger.Println(summary)
	if n := r.failed.Load(); n > 0 {
		return fmt.Errorf("%d objects failed (run stopped after %d); manifests not written, rerun to resume", n, maxFailures)
	}
	if origOnly {
		return nil
	}
	if cat != "" {
		manifests, err := writeManifests(ctx, r.client, objs, cat)
		if err != nil {
			return err
		}
		logger.Printf("manifests written: %d categories", len(manifests))
		fmt.Printf("manifests: %d categories written to R2\n", len(manifests))
		return nil
	}

	if !packsOnly {
		manifests, err := writeManifests(ctx, r.client, objs, "")
		if err != nil {
			return err
		}
		logger.Printf("manifests written: %d categories", len(manifests))
		fmt.Printf("manifests: %d categories written to R2\n", len(manifests))
	}
	if err := writePacks(ctx, r.client, objs); err != nil {
		return err
	}
	return writeItems(ctx, r.client, objs)
}

// writeItems uploads cherry/manifest/items.json: one entry per converted item file, with the md5 this run uploaded.
// Without converted items it writes nothing.
func writeItems(ctx context.Context, client *assets.Client, objs []*object) error {
	body, n, err := itemsBody(objs)
	if err != nil || n == 0 {
		return err
	}
	if err := retry(ctx, func() error { return client.Put(ctx, assets.ItemManifestKey, body, "application/json") }); err != nil {
		return fmt.Errorf("manifest items: %w", err)
	}
	fmt.Printf("manifest items: %d entries written\n", n)
	return nil
}

// itemsBody builds cherry/manifest/items.json from the converted item objects (md5 set); n = 0 means there are none.
func itemsBody(objs []*object) ([]byte, int, error) {
	m := &assets.ItemManifest{}
	for _, o := range objs {
		if !o.generated || itemRef(o.key) == "" {
			continue
		}
		parts := strings.Split(o.key, "/")
		id, err := strconv.ParseInt(parts[3], 10, 64)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", o.key, err)
		}
		m.Entries = append(m.Entries, assets.ItemEntry{Kind: parts[2], ID: id, Name: parts[4], Size: o.size, MD5: o.md5, Origin: assets.OriginCherry})
	}
	if len(m.Entries) == 0 {
		return nil, 0, nil
	}
	body, err := assets.EncodeItemManifest(m)
	return body, len(m.Entries), err
}

// uploader counts what each object did; the counters are read after the workers finish.
type uploader struct {
	client   *assets.Client
	log      *log.Logger
	stop     context.CancelFunc       // stops the run after maxFailures
	have     map[string]assets.Object // bucket listing, read-only once the workers start
	total    int64
	done     atomic.Int64
	uploaded atomic.Int64
	skipped  atomic.Int64
	failed   atomic.Int64
	bytesUp  atomic.Int64
}

// progress logs a line every 30 seconds until the returned stop function runs.
func (u *uploader) progress() func() {
	start := time.Now()
	tick := time.NewTicker(30 * time.Second)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-tick.C:
				line := fmt.Sprintf("progress: %d/%d (%d uploaded, %d present, %d failed), %.1f MB up, %.0fs",
					u.done.Load(), u.total, u.uploaded.Load(), u.skipped.Load(), u.failed.Load(),
					float64(u.bytesUp.Load())/1e6, time.Since(start).Seconds())
				fmt.Println(line)
				u.log.Println(line)
			case <-done:
				tick.Stop()
				return
			}
		}
	}()
	return func() { close(done) }
}

// one handles a single object: it reads the file once (for its MD5), skips it when the bucket listing has the same
// size and ETag, and otherwise PUTs it. Failures are retried with backoff.
func (u *uploader) one(ctx context.Context, o *object) {
	defer u.done.Add(1)
	b, err := os.ReadFile(o.path)
	if err == nil && int64(len(b)) != o.size {
		err = fmt.Errorf("file changed while planning (%d bytes, planned %d)", len(b), o.size)
	}
	if err != nil {
		u.fail(o, err)
		return
	}
	sum := md5.Sum(b)
	o.md5 = strings.ToUpper(hex.EncodeToString(sum[:]))

	if h, ok := u.have[o.key]; ok && h.Size == o.size && strings.EqualFold(strings.Trim(h.ETag, `"`), o.md5) {
		u.skipped.Add(1)
		u.log.Printf("present %s %d", o.key, o.size)
		return
	}
	err = retry(ctx, func() error { return u.client.Put(ctx, o.key, b, "application/octet-stream") })
	if err != nil {
		u.fail(o, err)
		return
	}
	u.uploaded.Add(1)
	u.bytesUp.Add(o.size)
	u.log.Printf("uploaded %s %d", o.key, o.size)
}

// maxFailures stops the run: a bucket that keeps failing is not retried for every remaining object.
const maxFailures = 100

func (u *uploader) fail(o *object, err error) {
	if u.failed.Add(1) == maxFailures {
		u.stop()
	}
	u.log.Printf("FAILED %s: %v", o.key, err)
}

// retry runs fn up to four times with exponential backoff. ErrNotFound is an answer, not a failure.
func retry(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		if err = fn(); err == nil || errors.Is(err, assets.ErrNotFound) {
			return err
		}
	}
	return err
}

// writeManifests builds cherry/manifest/<cat>.json for each bulk category (or only onlyCat when non-empty)
// from the uploaded objects' MD5s and PUTs it. It returns the entries per written category (sorted by path).
func writeManifests(ctx context.Context, client *assets.Client, objs []*object, onlyCat string) (map[string][]assets.Entry, error) {
	cats := assets.Categories
	if onlyCat != "" {
		cats = []string{onlyCat}
	}
	byCat := map[string][]assets.Entry{}
	for _, o := range objs {
		if o.cat == "" || (onlyCat != "" && o.cat != onlyCat) {
			continue
		}
		byCat[o.cat] = append(byCat[o.cat], assets.Entry{Path: o.rel, Size: o.size, MD5: o.md5})
	}
	for _, cat := range cats {
		m, body, err := manifestBody(cat, byCat[cat])
		if err != nil {
			return nil, err
		}
		if err := retry(ctx, func() error { return client.Put(ctx, assets.ManifestKey(cat+".json"), body, "application/json") }); err != nil {
			return nil, fmt.Errorf("manifest %s: %w", cat, err)
		}
		fmt.Printf("manifest %-9s %5d entries, version %d\n", cat, len(m.Entries), m.Version)
	}
	return byCat, nil
}

// manifestBody builds cherry/manifest/<cat>.json from a category's entries (sorted here by path).
func manifestBody(cat string, entries []assets.Entry) (assets.Manifest, []byte, error) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	m := assets.Manifest{Cat: cat, Version: assets.Version(entries), Entries: entries}
	body, err := json.Marshal(m)
	return m, body, err
}

// writePacks writes cherry/manifest/packs.json from the uploaded map packs, sorted by directory and name, each with
// its origin (generated packs are cherry, the rest original).
func writePacks(ctx context.Context, client *assets.Client, objs []*object) error {
	body, n, err := packsBody(objs)
	if err != nil {
		return err
	}
	if err := retry(ctx, func() error { return client.Put(ctx, assets.ManifestKey("packs.json"), body, "application/json") }); err != nil {
		return fmt.Errorf("manifest packs: %w", err)
	}
	fmt.Printf("manifest packs: %d entries written\n", n)
	return nil
}

// packsBody builds cherry/manifest/packs.json from the map pack objects (md5 set) and returns its entry count.
func packsBody(objs []*object) ([]byte, int, error) {
	var entries []assets.PackEntry
	for _, o := range objs {
		if o.pack == "" {
			continue
		}
		origin := assets.OriginOriginal
		if o.generated {
			origin = assets.OriginCherry
		}
		entries = append(entries, assets.PackEntry{Dir: o.pack, Name: o.rel, Size: o.size, MD5: o.md5, Origin: origin})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Dir+"/"+entries[i].Name < entries[j].Dir+"/"+entries[j].Name
	})
	body, err := json.Marshal(assets.PackManifest{Entries: entries})
	return body, len(entries), err
}

// runVerify lists static/, cherry/ and the legacy manifest/ keys and compares them with the plan. Any legacy
// key fails the check: migrate-manifests has not run.
func runVerify(ctx context.Context, objs []*object) error {
	cfg, err := loadR2()
	if err != nil {
		return err
	}
	client := assets.NewClient(cfg)
	want := summarize(objs)
	got := map[string]int{}
	gotBytes := map[string]int64{}
	var indexes, legacy int
	for _, prefix := range []string{"static/", assets.CherryPrefix, "manifest/"} {
		token := ""
		for {
			page, next, err := client.ListPage(ctx, prefix, token)
			if err != nil {
				return err
			}
			for _, o := range page {
				switch group := verifyGroup(o.Key); group {
				case "manifest":
					indexes++
				case "legacy":
					legacy++
				default:
					got[group]++
					gotBytes[group] += o.Size
				}
			}
			if next == "" {
				break
			}
			token = next
		}
	}
	groups := map[string]bool{}
	for g := range want.count {
		groups[g] = true
	}
	for g := range got {
		groups[g] = true
	}
	bad := 0
	for _, g := range slices.Sorted(maps.Keys(groups)) {
		if got[g] != want.count[g] || gotBytes[g] != want.bytes[g] {
			bad++
		}
		fmt.Printf("%-16s plan %8d / %14d   bucket %8d / %14d\n", g, want.count[g], want.bytes[g], got[g], gotBytes[g])
	}
	wantIndexes := len(assets.ManifestFiles()) // one index per category and the pack index
	if hasItemIndex(objs) {
		wantIndexes++ // cherry/manifest/items.json lists the converted items
	}
	if indexes != wantIndexes {
		bad++
	}
	fmt.Printf("%-16s bucket %d objects, want %d\n", "indexes", indexes, wantIndexes)
	if legacy > 0 {
		bad++
		fmt.Printf("%-16s bucket %d objects: run migrate-manifests\n", "legacy manifest/", legacy)
	}
	if bad > 0 {
		return fmt.Errorf("%d groups differ from the plan", bad)
	}
	fmt.Println("verify: bucket matches the plan")
	return nil
}

// verifyGroup names a bucket key for verify: the plan's groups, "generated" for other cherry/ objects,
// "manifest" for the cherry/manifest/ indexes and "legacy" for the manifest/ keys migrate-manifests moves.
func verifyGroup(key string) string {
	switch {
	case strings.HasPrefix(key, "manifest/"):
		return "legacy"
	case strings.HasPrefix(key, assets.ManifestPrefix):
		return "manifest"
	case strings.HasPrefix(key, assets.CherryPrefix):
		return "generated"
	}
	if src := origSourceOf(key); src != "" {
		return "orig:" + src
	}
	parts := strings.Split(key, "/")
	switch {
	case craftGroup(key) != "":
		return craftGroup(key)
	case len(parts) > 2 && parts[1] == "item":
		return "item:" + parts[2]
	case len(parts) > 2 && parts[1] == "chatting":
		return "chat:action"
	case len(parts) > 1 && slices.Contains(assets.PackDirs, parts[1]):
		return "pack:" + parts[1]
	}
	return "bulk:" + parts[1]
}

// runPrune deletes the converted-item objects (cherry/item/) that the plan no longer
// has (items a newer device backup now holds as originals, which convert skips) and any excludedBulk keys
// present in R2. It never lists or deletes any other static/ key or the indexes. Without yes it only lists
// what it would delete.
func runPrune(ctx context.Context, objs []*object, yes bool) error {
	cfg, err := loadR2()
	if err != nil {
		return err
	}
	return pruneClient(ctx, assets.NewClient(cfg), objs, yes)
}

func pruneClient(ctx context.Context, client *assets.Client, objs []*object, yes bool) error {
	want := map[string]bool{}
	for _, o := range objs {
		want[o.key] = true
	}
	var stale []string
	prefix := assets.CherryPrefix + "item/"
	for token := ""; ; {
		page, next, err := client.ListPage(ctx, prefix, token)
		if err != nil {
			return err
		}
		for _, o := range page {
			if !want[o.Key] {
				stale = append(stale, o.Key)
			}
		}
		if next == "" {
			break
		}
		token = next
	}
	for _, k := range slices.Sorted(maps.Keys(excludedBulk)) {
		err := retry(ctx, func() error {
			_, herr := client.Head(ctx, k)
			return herr
		})
		if errors.Is(err, assets.ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("head %s: %w", k, err)
		}
		stale = append(stale, k)
	}
	for _, k := range stale {
		fmt.Printf("prune: stale %s\n", k)
	}
	fmt.Printf("prune: %d stale objects\n", len(stale))
	if !yes || len(stale) == 0 {
		return nil
	}
	for _, k := range stale {
		if err := retry(ctx, func() error { return client.Delete(ctx, k) }); err != nil {
			return fmt.Errorf("delete %s: %w", k, err)
		}
	}
	fmt.Printf("prune: %d objects deleted\n", len(stale))
	return nil
}
