package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"cherry/internal/assets"
)

// archiveDir holds every dataset root; an export never writes into it (AGENTS "Baseline": the archive is read-only).
const archiveDir = `D:\Dev\projects\Cherry\.opencode\line-play-artifacts`

// exportMeta is the tar folder of the export's own files. No bucket key starts with it (keys start with static/ or
// cherry/), so unpacking the tar into a staging folder keeps them apart from the objects.
const exportMeta = "_export/"

// runExport writes one tar for a host that serves the bucket from a local folder (cloudflare.json local_dir,
// DATASET.md §4), where upload cannot go. base lists what that folder holds now ("key\tmd5" per line; the previous
// export's .plan.tsv, or a listing checked against the host). The tar holds every planned object whose key is new or
// whose MD5 differs from base, every index (cherry/manifest/*.json, built by the same code upload uses), and in
// _export/: plan.md5 (md5sum lines for everything the folder must hold afterwards, indexes included), changed.md5 (the
// same for the files in this tar) and delete.txt (base keys the plan no longer has). The full plan is saved beside the
// tar as <tar>.plan.tsv, the base of the next export.
func runExport(objs []*object, basePath, tarPath string) error {
	if basePath == "" || tarPath == "" {
		return errors.New("export needs -base <listing> and -tar <file>")
	}
	abs, err := filepath.Abs(tarPath)
	if err != nil {
		return err
	}
	if underAny(abs, []string{archiveDir}) {
		return fmt.Errorf("export: %s is inside the read-only archive", tarPath)
	}
	base, err := readBase(basePath)
	if err != nil {
		return err
	}
	if err := hashObjects(objs); err != nil {
		return err
	}
	indexes, err := indexBodies(objs)
	if err != nil {
		return err
	}

	planned := map[string]bool{}
	var plan, changed bytes.Buffer
	var send []*object
	var sendBytes int64
	for _, o := range objs {
		planned[o.key] = true
		sum := strings.ToLower(o.md5)
		fmt.Fprintf(&plan, "%s  %s\n", sum, o.key)
		if base[o.key] != sum {
			send = append(send, o)
			sendBytes += o.size
			fmt.Fprintf(&changed, "%s  %s\n", sum, o.key)
		}
	}
	for _, ix := range indexes {
		sum := md5.Sum(ix.body)
		line := fmt.Sprintf("%x  %s\n", sum, ix.key)
		plan.WriteString(line)
		changed.WriteString(line)
	}
	var stale []string
	for k := range base {
		if !planned[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	del := strings.Join(stale, "\n")
	if del != "" {
		del += "\n"
	}

	part := abs + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	tw := tar.NewWriter(bw)
	now := time.Now()
	add := func(name string, body []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(body)
		return err
	}
	err = func() error {
		for _, o := range send {
			b, err := os.ReadFile(o.path)
			if err != nil {
				return err
			}
			if sum := md5.Sum(b); !strings.EqualFold(hex.EncodeToString(sum[:]), o.md5) {
				return fmt.Errorf("%s changed while exporting", o.path)
			}
			if err := add(o.key, b); err != nil {
				return err
			}
		}
		for _, ix := range indexes {
			if err := add(ix.key, ix.body); err != nil {
				return err
			}
		}
		for name, body := range map[string][]byte{"plan.md5": plan.Bytes(), "changed.md5": changed.Bytes(), "delete.txt": []byte(del)} {
			if err := add(exportMeta+name, body); err != nil {
				return err
			}
		}
		return nil
	}()
	if err == nil {
		err = tw.Close() // the end-of-archive blocks, into bw
	}
	if err == nil {
		err = bw.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return fmt.Errorf("export: %w", err)
	}
	if err := os.Rename(part, abs); err != nil {
		return err
	}
	if err := writePlanTSV(abs+".plan.tsv", objs); err != nil {
		return err
	}
	fmt.Printf("export: %d planned objects, %d new or changed (%.1f MB), %d indexes, %d to delete\n",
		len(objs), len(send), float64(sendBytes)/1e6, len(indexes), len(stale))
	fmt.Printf("export: %s and %s.plan.tsv written\n", abs, abs)
	return nil
}

// keyBody is one generated index: its bucket key and bytes.
type keyBody struct {
	key  string
	body []byte
}

// indexBodies builds every index upload writes for the whole plan: one per bulk category, the pack index and, when
// there are converted items, the converted-item index.
func indexBodies(objs []*object) ([]keyBody, error) {
	byCat := map[string][]assets.Entry{}
	for _, o := range objs {
		if o.cat != "" {
			byCat[o.cat] = append(byCat[o.cat], assets.Entry{Path: o.rel, Size: o.size, MD5: o.md5})
		}
	}
	var out []keyBody
	for _, cat := range assets.Categories {
		_, body, err := manifestBody(cat, byCat[cat])
		if err != nil {
			return nil, err
		}
		out = append(out, keyBody{assets.ManifestKey(cat + ".json"), body})
	}
	packs, _, err := packsBody(objs)
	if err != nil {
		return nil, err
	}
	out = append(out, keyBody{assets.ManifestKey("packs.json"), packs})
	items, n, err := itemsBody(objs)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		out = append(out, keyBody{assets.ItemManifestKey, items})
	}
	return out, nil
}

// hashObjects sets every object's md5 (uppercase hex, as upload does), reading each file once in parallel.
func hashObjects(objs []*object) error {
	jobs := make(chan *object)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range jobs {
				if err := hashOne(o); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, o := range objs {
		jobs <- o
	}
	close(jobs)
	wg.Wait()
	return first
}

func hashOne(o *object) error {
	f, err := os.Open(o.path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != o.size {
		return fmt.Errorf("%s: %d bytes, planned %d", o.path, n, o.size)
	}
	o.md5 = strings.ToUpper(hex.EncodeToString(h.Sum(nil)))
	return nil
}

// readBase reads a "key\tmd5" listing (further columns ignored). Index keys are skipped: every export rewrites them.
func readBase(p string) (map[string]string, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	base := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			continue
		}
		sum, _, _ := strings.Cut(rest, "\t")
		if strings.HasPrefix(key, assets.ManifestPrefix) {
			continue
		}
		if len(sum) != 32 {
			return nil, fmt.Errorf("%s: %q has no md5", p, key)
		}
		base[key] = strings.ToLower(sum)
	}
	return base, sc.Err()
}

// writePlanTSV saves "key\tmd5" for every planned object: the base of the next export.
func writePlanTSV(p string, objs []*object) error {
	var b bytes.Buffer
	for _, o := range objs {
		fmt.Fprintf(&b, "%s\t%s\n", o.key, strings.ToLower(o.md5))
	}
	return os.WriteFile(p, b.Bytes(), 0o644)
}
