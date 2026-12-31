package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/lpn"
	"cherry/internal/opdata"
)

// TestMapListFollowsSquares: a squares.json published with a map no Square used before puts that map into the patcher's list
// at once, and a rollback takes it out. A map the bucket does not have is refused.
func TestMapListFollowsSquares(t *testing.T) {
	const newMap = "9912312359"
	bucket := t.TempDir()
	write := func(key string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(bucket, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, cat := range assets.Categories {
		var entries []assets.Entry
		if cat == "animation" { // the packs ride in this list, which must not be empty
			entries = []assets.Entry{{Path: "a.png", Size: 1, MD5: strings.Repeat("B", 32)}}
		}
		write(assets.ManifestKey(cat+".json"), assets.Manifest{Cat: cat, Version: assets.Version(entries), Entries: entries})
	}
	var packs assets.PackManifest
	seen := map[string]bool{}
	for _, p := range append(lpn.ReferencedSquarePacks(), "world/"+newMap+".mworldpack") {
		if !seen[p] {
			seen[p] = true
			packs.Entries = append(packs.Entries, assets.PackEntry{Dir: "world", Name: strings.TrimPrefix(p, "world/"), Size: 1, MD5: strings.Repeat("A", 32)})
		}
	}
	write(assets.ManifestKey("packs.json"), packs)

	before := assets.Archive
	assets.Archive = assets.New(assets.Config{Dir: bucket}, t.TempDir())
	t.Cleanup(func() {
		assets.Archive = before
		if _, err := opdata.Swap("squares.json", 0, nil); err != nil {
			t.Error(err)
		}
	})
	listed := func(m string) bool {
		rec := httptest.NewRecorder()
		if !assets.Archive.ServeRoute(rec, httptest.NewRequest(http.MethodGet, "/arts_animation_ini_00001/update_en.ini", nil)) || rec.Code != http.StatusOK {
			t.Fatalf("animation list: %d", rec.Code)
		}
		return strings.Contains(rec.Body.String(), m)
	}

	listMapPacks()
	if !listed("2202250100") || listed(newMap) {
		t.Fatalf("at the start: LINE Café's map listed = %v, the new map listed = %v", listed("2202250100"), listed(newMap))
	}
	moved := strings.Replace(string(data.SquaresJSON), "2202250100", newMap, 1)
	if hot, err := opdata.Swap("squares.json", 1, []byte(moved)); !hot || err != nil {
		t.Fatalf("Swap = %v, %v", hot, err)
	}
	if !listed(newMap) || listed("2202250100") {
		t.Fatal("the map list does not follow the publish")
	}
	if _, err := opdata.Swap("squares.json", 2, []byte(strings.Replace(moved, newMap, "9900000000", 1))); err == nil || !strings.Contains(err.Error(), "9900000000") {
		t.Fatalf("a map the bucket does not have: %v", err)
	}
	if _, err := opdata.Swap("squares.json", 0, nil); err != nil {
		t.Fatal(err)
	}
	if listed(newMap) || !listed("2202250100") {
		t.Fatal("the map list does not follow the rollback")
	}
}
