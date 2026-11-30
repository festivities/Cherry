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

// Rotation sprites the backups lack. A furniture item draws each facing from its own sprite (fr/br/bl/fl_l<layer>_a<frame>.png,
// the facings its .artsitem direction mask declares; see GardenRequiredFiles), and the client asks for the facing's file when
// the player rotates the item in Room Deco. The donated device caches hold only the facings their owners looked at: 433
// interior items 404ed on a rotated facing in production (2026-11-29/30, e.g. 121800897 has fl_* only, mask 65 = fr + fl), and
// the item then drew nothing ("an interior becomes invisible when rotated"). The front-right and back-right views are the
// left ones seen in a mirror, so a missing facing whose mirror partner exists is served as that partner flipped horizontally.
// It is Cherry-made (an approximation: asymmetric details come out reversed), cached in dp-cache as mirrorCacheVersion*, and
// never stored under R2 static/. An original file always wins: this runs only after the stream found none.

// mirrorCacheVersion prefixes the cached mirrored sprites.
const mirrorCacheVersion = "mr1_"

var facingFile = regexp.MustCompile(`^(fr|fl|br|bl)(_l[01]_a[0-9]{2}\.png)$`)

var mirrorPartner = map[string]string{"fr": "fl", "fl": "fr", "br": "bl", "bl": "br"}

// MirrorPartnerFile is the facing sprite whose horizontal mirror stands in for file ("" when file is not a facing sprite).
func MirrorPartnerFile(file string) string {
	m := facingFile.FindStringSubmatch(file)
	if m == nil {
		return ""
	}
	return mirrorPartner[m[1]] + m[2]
}

// ServeMirroredFacing answers a missing facing sprite of a furniture or Garden item with its mirror partner flipped; false
// when file is not a facing sprite, the item has the file itself, or the partner is missing too.
func ServeMirroredFacing(w http.ResponseWriter, kind, id, file string) bool {
	if kind != "interior" && kind != "garden" {
		return false
	}
	partner := MirrorPartnerFile(file)
	n, err := strconv.ParseInt(id, 10, 64)
	if partner == "" || err != nil || assets.Archive.Items().HasFile(kind, n, file) {
		return false
	}
	cachePath := filepath.Join(DpCacheDir, mirrorCacheVersion+kind+"_"+id+"_"+file)
	if b, err := os.ReadFile(cachePath); err == nil {
		dpWritePNG(w, b)
		return true
	}
	src, err := assets.Archive.ReadItem(kind, n, partner)
	if err != nil {
		return false
	}
	b, ok := mirrorPNG(src)
	if !ok {
		return false
	}
	if DpCacheDir != "" {
		if err := os.MkdirAll(DpCacheDir, 0o755); err == nil {
			_ = os.WriteFile(cachePath, b, 0o644)
		}
	}
	dpWritePNG(w, b)
	return true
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
