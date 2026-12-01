package thumbs

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"cherry/internal/assets"
)

// Rotation and missing-facing sprites the backups lack. A furniture item draws each facing from its own sprite
// (fr/br/bl/fl_l<layer>_a<frame>.png, the facings its .artsitem direction mask declares; see GardenRequiredFiles),
// and the client asks for fl_l0_a00.png (and fl_l1_a00.png for two-layer items) when previewing in the Interior Shop
// or the rotated facing when rotating in Room Deco. The donated device caches hold only the facings their owners
// looked at: hundreds of interior items lack one horizontal partner (e.g. 121800897 has fl_* only), 59 items have
// only bl/br sprites and no fl/fr at all (404ing with a warning icon in Interior Shop), and a few items have a
// missing foreground layer l1 (e.g. 120700793's partial fl_l1_a00.png__). Fallback order:
//  1. Horizontal mirror partner (fl<->fr, bl<->br) of the same layer/frame, flipped left-to-right.
//  2. Opposite front/back facing (fl->bl unflipped / br flipped, etc.) of the same layer/frame.
//  3. Same fallback sequence at frame a00 when a non-zero animation frame (e.g. a01) is missing.
//  4. For a missing foreground layer (_l1_) when any facing has _l0_a00.png, a 1x1 transparent PNG so the client
//     renders _l0_ instead of aborting the whole preview with a warning icon.
// Everything served here is Cherry-made, cached in dp-cache as mirrorCacheVersion*, and never stored under R2
// static/. An original file always wins: this runs only after the stream found none.

// mirrorCacheVersion prefixes the cached mirrored/fallback sprites.
const mirrorCacheVersion = "mr2_"

var facingFile = regexp.MustCompile(`^(fr|fl|br|bl)_l([01])_a([0-9]{2})\.png$`)

var mirrorPartner = map[string]string{"fr": "fl", "fl": "fr", "br": "bl", "bl": "br"}

type facingCandidate struct {
	dir  string
	flip bool
}

var facingFallbacks = map[string][]facingCandidate{
	"fl": {{"fr", true}, {"bl", false}, {"br", true}},
	"fr": {{"fl", true}, {"br", false}, {"bl", true}},
	"bl": {{"br", true}, {"fl", false}, {"fr", true}},
	"br": {{"bl", true}, {"fr", false}, {"fl", true}},
}

var allFacings = []string{"fl", "fr", "bl", "br"}

// MirrorPartnerFile is the facing sprite whose horizontal mirror stands in for file ("" when file is not a facing sprite).
func MirrorPartnerFile(file string) string {
	m := facingFile.FindStringSubmatch(file)
	if m == nil {
		return ""
	}
	return mirrorPartner[m[1]] + "_l" + m[2] + "_a" + m[3] + ".png"
}

// ServeMirroredFacing answers a missing facing sprite of a furniture or Garden item from its mirror partner,
// opposite front/back facing, a00 frame, or (for missing _l1_ when _l0_ exists) a 1x1 transparent PNG.
// Returns false when file is not a facing sprite, the item has the file itself, or no fallback source exists.
func ServeMirroredFacing(w http.ResponseWriter, kind, id, file string) bool {
	if kind != "interior" && kind != "garden" {
		return false
	}
	m := facingFile.FindStringSubmatch(file)
	n, err := strconv.ParseInt(id, 10, 64)
	if m == nil || err != nil || assets.Archive.Items().HasFile(kind, n, file) {
		return false
	}
	dir, layer, frame := m[1], m[2], m[3]
	cachePath := filepath.Join(DpCacheDir, mirrorCacheVersion+kind+"_"+id+"_"+file)
	if DpCacheDir != "" {
		if b, err := os.ReadFile(cachePath); err == nil {
			dpWritePNG(w, b)
			return true
		}
	}
	b, ok := buildFacingFallback(kind, n, dir, layer, frame)
	if !ok {
		return false
	}
	if DpCacheDir != "" {
		if err := os.MkdirAll(DpCacheDir, 0o755); err == nil {
			dpAtomicWrite(cachePath, b)
		}
	}
	dpWritePNG(w, b)
	return true
}

func buildFacingFallback(kind string, n int64, dir, layer, frame string) ([]byte, bool) {
	ix := assets.Archive.Items()
	tryCandidate := func(cDir, cLayer, cFrame string, flip bool) ([]byte, bool) {
		name := cDir + "_l" + cLayer + "_a" + cFrame + ".png"
		if !ix.HasFile(kind, n, name) {
			return nil, false
		}
		src, err := assets.Archive.ReadItem(kind, n, name)
		if err != nil {
			return nil, false
		}
		if !flip {
			return src, true
		}
		return mirrorPNG(src)
	}
	for _, cand := range facingFallbacks[dir] {
		if b, ok := tryCandidate(cand.dir, layer, frame, cand.flip); ok {
			return b, true
		}
	}
	if frame != "00" {
		if b, ok := tryCandidate(dir, layer, "00", false); ok {
			return b, true
		}
		for _, cand := range facingFallbacks[dir] {
			if b, ok := tryCandidate(cand.dir, layer, "00", cand.flip); ok {
				return b, true
			}
		}
	}
	if layer == "1" {
		for _, d := range allFacings {
			if ix.HasFile(kind, n, d+"_l0_a00.png") {
				return transparent1x1PNG(), true
			}
		}
	}
	return nil, false
}

// transparent1x1PNG returns a 1x1 transparent PNG used when a furniture item's optional foreground
// overlay (_l1_) is absent from the backups while its base layer (_l0_) is present.
func transparent1x1PNG() []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	return buf.Bytes()
}

// mirrorPNG flips a PNG left to right, keeping its size and its pixels' alpha.
func mirrorPNG(src []byte) ([]byte, bool) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(b.Dx()-1-x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}
