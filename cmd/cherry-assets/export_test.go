package main

import (
	"archive/tar"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cherry/internal/assets"
)

// exportObjects is a small plan over temp files: a bulk file, a pack, an item and a converted item.
func exportObjects(t *testing.T) []*object {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	return []*object{
		{key: "static/animation/a.png", path: write("a", "anim"), size: 4, cat: "animation", rel: "a.png"},
		{key: "static/sound/bgm.ogg", path: write("s", "sound"), size: 5, cat: "sound", rel: "bgm.ogg"},
		{key: "static/garden/1908231803.mworldpack", path: write("p", "pack"), size: 4, pack: "garden", rel: "1908231803.mworldpack"},
		{key: "static/item/custom/123/dp.png", path: write("i", "item"), size: 4},
		{key: "cherry/item/custom/1/dp.png", path: write("g", "gen"), size: 3, generated: true, recipe: "test"},
	}
}

func hexMD5(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func readTar(t *testing.T, p string) map[string][]byte {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name] = b
	}
}

// An export holds only the objects whose key is new or whose MD5 differs from the base, every index, and the
// _export/ files: the full plan as md5sum lines, the tar's own files, and the base keys the plan dropped (never an
// index key). The plan is saved beside the tar for the next export.
func TestExportWritesChangesIndexesAndDeletes(t *testing.T) {
	objs := exportObjects(t)
	dir := t.TempDir()
	base := filepath.Join(dir, "base.tsv")
	if err := os.WriteFile(base, []byte(strings.Join([]string{
		"static/animation/a.png\t" + hexMD5("anim"),          // unchanged: not sent
		"static/sound/bgm.ogg\t" + hexMD5("old sound"),       // changed: sent
		"cherry/item/custom/9/dp.png\t" + hexMD5("stale"),    // dropped by the plan: delete.txt
		"cherry/manifest/packs.json\t" + hexMD5("old index"), // an index: never deleted, always rewritten
	}, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "x.tar")
	if err := runExport(objs, base, out); err != nil {
		t.Fatal(err)
	}
	files := readTar(t, out)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	want := []string{
		"_export/changed.md5", "_export/delete.txt", "_export/plan.md5",
		"cherry/item/custom/1/dp.png",
		"cherry/manifest/animation.json", "cherry/manifest/items.json", "cherry/manifest/packs.json",
		"cherry/manifest/sound.json", "cherry/manifest/subui.json", "cherry/manifest/tx.json", "cherry/manifest/ui.json",
		"static/garden/1908231803.mworldpack", "static/item/custom/123/dp.png", "static/sound/bgm.ogg",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("tar entries:\n%v\nwant\n%v", names, want)
	}
	if string(files["static/sound/bgm.ogg"]) != "sound" {
		t.Fatalf("bgm.ogg = %q", files["static/sound/bgm.ogg"])
	}
	if got := string(files["_export/delete.txt"]); got != "cherry/item/custom/9/dp.png\n" {
		t.Fatalf("delete.txt = %q", got)
	}
	plan := string(files["_export/plan.md5"])
	if !strings.Contains(plan, hexMD5("anim")+"  static/animation/a.png\n") {
		t.Fatalf("plan.md5 lacks the unchanged object:\n%s", plan)
	}
	if n := strings.Count(plan, "\n"); n != len(objs)+7 {
		t.Fatalf("plan.md5 has %d lines, want %d objects + 7 indexes", n, len(objs))
	}
	for _, ln := range strings.Split(strings.TrimSpace(string(files["_export/changed.md5"])), "\n") {
		sum, name, _ := strings.Cut(ln, "  ")
		if hexMD5(string(files[name])) != sum {
			t.Errorf("changed.md5: %s does not match the tar's bytes", name)
		}
	}
	next, err := readBase(out + ".plan.tsv")
	if err != nil {
		t.Fatal(err)
	}
	if len(next) != len(objs) || next["static/sound/bgm.ogg"] != hexMD5("sound") {
		t.Fatalf("next base = %v", next)
	}
}

// The indexes in an export are byte for byte the ones upload writes for the same plan.
func TestExportIndexesMatchUpload(t *testing.T) {
	up := exportObjects(t)
	client, stored := fakeBucket(t)
	if err := uploadWithClient(context.Background(), client, log.New(io.Discard, "", 0), up, 2, false, false, "", nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	base := filepath.Join(dir, "empty.tsv")
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "x.tar")
	if err := runExport(exportObjects(t), base, out); err != nil {
		t.Fatal(err)
	}
	files := readTar(t, out)
	n := 0
	for name, body := range files {
		if !strings.HasPrefix(name, assets.ManifestPrefix) {
			continue
		}
		n++
		got, ok := stored(name)
		if !ok || string(got) != string(body) {
			t.Errorf("%s differs from the uploaded index:\nexport %s\nupload %s", name, body, got)
		}
	}
	if n != 7 {
		t.Fatalf("%d indexes in the export, want 7", n)
	}
}

// An export never writes into the read-only archive, and it needs both a base and a tar path.
func TestExportRefusesArchiveAndMissingFlags(t *testing.T) {
	if err := runExport(nil, "base.tsv", filepath.Join(archiveDir, "x.tar")); err == nil {
		t.Fatal("an export into the archive was allowed")
	}
	if err := runExport(nil, "", "x.tar"); err == nil {
		t.Fatal("an export without a base was allowed")
	}
}
