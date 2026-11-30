package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"cherry/internal/testutil"
)

// TestServeMirroredFacing: a facing sprite the item folder lacks is its mirror partner flipped left to right; a present file,
// a non-facing file and an item with neither facing are left to the caller (404).
func TestServeMirroredFacing(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "interior", "121800897")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, color.NRGBA{255, 0, 0, 255}) // red top-left
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fl_l0_a00.png", "1409_iteminfo.artsitem"} {
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testutil.SetArchive(t, map[string][]string{"static/item/": {root}})
	old := DpCacheDir
	DpCacheDir = t.TempDir()
	t.Cleanup(func() { DpCacheDir = old })

	for _, tc := range []struct {
		kind, file string
		want       bool
	}{
		{"interior", "fr_l0_a00.png", true},
		{"interior", "fl_l0_a00.png", false}, // the original exists: the stream answers it
		{"interior", "bl_l0_a00.png", false}, // its partner br is missing too
		{"interior", "dp.png", false},        // not a facing sprite
		{"dress", "fr_l0_a00.png", false},    // garments have no facings
		{"interior", "fr_l1_a00.png", false}, // partner fl_l1 missing
	} {
		rec := httptest.NewRecorder()
		if got := ServeMirroredFacing(rec, tc.kind, "121800897", tc.file); got != tc.want {
			t.Fatalf("%s %s served=%v, want %v", tc.kind, tc.file, got, tc.want)
		}
		if !tc.want {
			continue
		}
		img, err := png.Decode(rec.Body)
		if err != nil || img.Bounds().Dx() != 3 || img.Bounds().Dy() != 2 {
			t.Fatalf("mirrored sprite: %v %v", err, img)
		}
		if r, _, _, a := img.At(2, 0).RGBA(); r>>8 != 255 || a>>8 != 255 {
			t.Fatalf("top-right pixel = %v, want the source's red top-left", img.At(2, 0))
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Fatalf("top-left pixel = %v, want transparent", img.At(0, 0))
		}
	}
	if m, _ := filepath.Glob(filepath.Join(DpCacheDir, mirrorCacheVersion+"*")); len(m) != 1 {
		t.Fatalf("cached mirrors = %v, want one", m)
	}
}
