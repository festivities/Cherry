package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"cherry/internal/testutil"
)

func previewSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestServeItemPreview: missing tile/mood/weather ex.png and original landscape fl_l0_a00.png are
// synthesized at their expected dimensions and cached in DpCacheDir; originals and unknown items return false.
func TestServeItemPreview(t *testing.T) {
	root := t.TempDir()
	mk := func(kind, id, name string, data []byte) {
		dir := filepath.Join(root, kind, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Floor tile without ex.png (4x1 sheet of 84x42) and one with original ex.png.
	mk("tile", "121501207", "tile_1.png", previewSolidPNG(t, 336, 42, color.NRGBA{220, 180, 240, 255}))
	mk("tile", "121500282", "tile_1.png", previewSolidPNG(t, 336, 42, color.NRGBA{220, 180, 240, 255}))
	mk("tile", "121500282", "ex.png", previewSolidPNG(t, 401, 206, color.NRGBA{10, 20, 30, 255}))

	// Garden Mood (cat 93) with pattern_1.png, Weather (cat 82) with artsitem, Landscape (cat 84) with dp.png.
	mk("garden", "429300018", "pattern_1.png", previewSolidPNG(t, 320, 240, color.NRGBA{250, 210, 220, 255}))
	mk("garden", "428200010", "1409_iteminfo.artsitem", []byte("0;0;"))
	mk("garden", "428400034", "dp.png", previewSolidPNG(t, 130, 100, color.NRGBA{120, 200, 140, 255}))
	mk("garden", "428300001", "dp.png", previewSolidPNG(t, 130, 100, color.NRGBA{120, 200, 140, 255}))

	testutil.SetArchive(t, map[string][]string{"static/item/": {root}})
	old := DpCacheDir
	DpCacheDir = t.TempDir()
	t.Cleanup(func() { DpCacheDir = old })

	for _, tc := range []struct {
		kind, id, file string
		wantW, wantH   int
	}{
		{"tile", "121501207", "ex.png", 401, 206},
		{"garden", "429300018", "ex.png", 240, 360},
		{"garden", "428200010", "ex.png", 420, 330},
		{"garden", "428400034", "fl_l0_a00.png", 260, 200},
	} {
		rec := httptest.NewRecorder()
		if !ServeItemPreview(rec, tc.kind, tc.id, tc.file) {
			t.Fatalf("%s/%s/%s not served", tc.kind, tc.id, tc.file)
		}
		img, err := png.Decode(rec.Body)
		if err != nil {
			t.Fatalf("%s/%s/%s decode: %v", tc.kind, tc.id, tc.file, err)
		}
		if img.Bounds().Dx() != tc.wantW || img.Bounds().Dy() != tc.wantH {
			t.Fatalf("%s/%s/%s size = %dx%d, want %dx%d", tc.kind, tc.id, tc.file, img.Bounds().Dx(), img.Bounds().Dy(), tc.wantW, tc.wantH)
		}
		if tc.kind == "tile" {
			// Corner (0,0) must be transparent; center (200,100) and bottom rim (200,203) must be opaque.
			if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
				t.Fatalf("tile ex corner alpha = %d, want 0", a)
			}
			if _, _, _, a := img.At(200, 100).RGBA(); a == 0 {
				t.Fatal("tile ex center is transparent")
			}
			if _, _, _, a := img.At(200, 203).RGBA(); a == 0 {
				t.Fatal("tile ex rim is transparent")
			}
		}
	}

	// Originals, missing items, and unrelated files/categories return false.
	for _, tc := range []struct {
		kind, id, file string
	}{
		{"tile", "121500282", "ex.png"},          // original exists
		{"tile", "121599999", "ex.png"},          // no tile_1.png
		{"garden", "429399999", "ex.png"},        // no pattern_1.png
		{"garden", "428299999", "ex.png"},        // no artsitem
		{"garden", "428300001", "fl_l0_a00.png"}, // house (cat 83), not landscape (84)
		{"garden", "428400034", "ex.png"},        // landscape does not synthesize ex.png
		{"interior", "120400001", "ex.png"},      // unsupported kind
	} {
		rec := httptest.NewRecorder()
		if ServeItemPreview(rec, tc.kind, tc.id, tc.file) {
			t.Fatalf("%s/%s/%s should return false", tc.kind, tc.id, tc.file)
		}
	}

	if m, _ := filepath.Glob(filepath.Join(DpCacheDir, previewCacheVersion+"*")); len(m) != 4 {
		t.Fatalf("cached previews = %d (%v), want 4", len(m), m)
	}
}
