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

// TestServeMirroredFacing: a missing furniture facing sprite falls back to its horizontal mirror,
// opposite front/back facing, a00 frame, or (for missing _l1_ when _l0_ exists) a 1x1 transparent PNG.
// Present files, non-facing files, non-furniture kinds, and items without any base art are left to 404.
func TestServeMirroredFacing(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "interior", "121800897")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	backOnly := filepath.Join(root, "interior", "120406136")
	if err := os.MkdirAll(backOnly, 0o755); err != nil {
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
	for _, name := range []string{"bl_l0_a00.png", "1409_iteminfo.artsitem"} {
		if err := os.WriteFile(filepath.Join(backOnly, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testutil.SetArchive(t, map[string][]string{"static/item/": {root}})
	old := DpCacheDir
	DpCacheDir = t.TempDir()
	t.Cleanup(func() { DpCacheDir = old })

	// 1. Horizontal mirror (fl -> fr): flipped so red moves from (0,0) to (2,0).
	rec := httptest.NewRecorder()
	if !ServeMirroredFacing(rec, "interior", "121800897", "fr_l0_a00.png") {
		t.Fatal("fr_l0_a00.png should be mirrored from fl_l0_a00.png")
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

	// 2. Opposite front/back fallback: fl-only item serves bl unflipped and br flipped;
	// bl-only item serves fl unflipped and fr flipped (Interior Shop preview).
	for _, tc := range []struct {
		id, file string
		redX     int
	}{
		{"121800897", "bl_l0_a00.png", 0},
		{"121800897", "br_l0_a00.png", 2},
		{"120406136", "fl_l0_a00.png", 0},
		{"120406136", "fr_l0_a00.png", 2},
		{"121800897", "fl_l0_a01.png", 0},
	} {
		rec := httptest.NewRecorder()
		if !ServeMirroredFacing(rec, "interior", tc.id, tc.file) {
			t.Fatalf("%s %s should be served via fallback", tc.id, tc.file)
		}
		got, err := png.Decode(rec.Body)
		if err != nil || got.Bounds().Dx() != 3 || got.Bounds().Dy() != 2 {
			t.Fatalf("%s %s decode: %v %v", tc.id, tc.file, err, got)
		}
		if r, _, _, a := got.At(tc.redX, 0).RGBA(); r>>8 != 255 || a>>8 != 255 {
			t.Fatalf("%s %s pixel(%d,0)=%v, want red", tc.id, tc.file, tc.redX, got.At(tc.redX, 0))
		}
	}

	// 3. Missing _l1_ foreground overlay on an item with _l0_ serves 1x1 transparent PNG.
	rec = httptest.NewRecorder()
	if !ServeMirroredFacing(rec, "interior", "121800897", "fl_l1_a00.png") {
		t.Fatal("fl_l1_a00.png should serve 1x1 transparent when l0 exists")
	}
	l1, err := png.Decode(rec.Body)
	if err != nil || l1.Bounds().Dx() != 1 || l1.Bounds().Dy() != 1 {
		t.Fatalf("l1 fallback = %v %v, want 1x1", err, l1)
	}
	if _, _, _, a := l1.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("l1 fallback pixel alpha = %d, want 0", a)
	}

	// 4. Present files, non-facing files, non-furniture kinds, and unknown items return false.
	for _, tc := range []struct {
		kind, id, file string
	}{
		{"interior", "121800897", "fl_l0_a00.png"},
		{"interior", "121800897", "dp.png"},
		{"dress", "121800897", "fr_l0_a00.png"},
		{"interior", "999999999", "fl_l0_a00.png"},
		{"interior", "999999999", "fl_l1_a00.png"},
	} {
		rec := httptest.NewRecorder()
		if ServeMirroredFacing(rec, tc.kind, tc.id, tc.file) {
			t.Fatalf("%s %s %s should return false", tc.kind, tc.id, tc.file)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(DpCacheDir, mirrorCacheVersion+"*")); len(m) != 7 {
		t.Fatalf("cached mirrors = %d (%v), want 7", len(m), m)
	}
}
