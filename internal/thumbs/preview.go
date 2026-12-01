package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"cherry/internal/assets"
)

// Cherry-made shop preview sprites for items whose preview file is absent from the donated device backups:
//   - Floor tiles (tile/<id>/ex.png): 328 of 337 tiles lack ex.png; synthesized as a 401x206 isometric floor
//     diamond tiled from tile_1.png with a 5px rim (matching the 9 original ex.png files).
//   - Garden Moods (garden/4293*/ex.png): all but 1 lack ex.png; synthesized as a 240x360 tiled pattern_1.png
//     preview with a translucent isometric room silhouette (matching original 429300042/ex.png).
//   - Garden Weathers (garden/4282*/ex.png): all but 3 lack ex.png; synthesized as a 420x330 translucent
//     isometric room silhouette (matching the identical original 428200045/49/53 ex.png).
//   - Original Garden Landscapes (garden/4284*/fl_l0_a00.png): 1409_iteminfo.artsitem declares dirMask 64 (fl),
//     so the Interior Shop preview pane asks for fl_l0_a00.png (landscapes are never placed as Garden NPCs);
//     served as a 2x upscaled copy of the landscape's dp.png.
//
// Everything here is Cherry-made, cached in DpCacheDir under previewCacheVersion*, and never stored under
// R2 static/. An original file always wins: handleRoot calls this only after assets.Archive.ServeRoute misses.

const previewCacheVersion = "pv1_"

// ServeItemPreview answers a missing shop preview sprite for a tile or Garden item. Returns false when
// the item already has an original file, does not exist in the store, or is not one of the preview shapes.
func ServeItemPreview(w http.ResponseWriter, kind, id, file string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return false
	}
	ix := assets.Archive.Items()
	if ix.HasFile(kind, n, file) {
		return false
	}
	var gen func() ([]byte, bool)
	switch {
	case kind == "tile" && file == "ex.png":
		if !ix.HasFile("tile", n, "tile_1.png") {
			return false
		}
		gen = func() ([]byte, bool) {
			src, err := assets.Archive.ReadItem("tile", n, "tile_1.png")
			if err != nil {
				return nil, false
			}
			return composeTileExPNG(src)
		}
	case kind == "garden" && file == "ex.png":
		switch (n % 1e7) / 1e5 {
		case 93: // Mood (GUBP*)
			if !ix.HasFile("garden", n, "pattern_1.png") {
				return false
			}
			gen = func() ([]byte, bool) {
				src, err := assets.Archive.ReadItem("garden", n, "pattern_1.png")
				if err != nil {
					return nil, false
				}
				return composeMoodExPNG(src)
			}
		case 82: // Weather (GUEF*)
			if !ix.HasFile("garden", n, "1409_iteminfo.artsitem") {
				return false
			}
			gen = func() ([]byte, bool) { return composeWeatherExPNG(), true }
		default:
			return false
		}
	case kind == "garden" && file == "fl_l0_a00.png" && (n%1e7)/1e5 == 84:
		if !ix.HasFile("garden", n, "dp.png") {
			return false
		}
		gen = func() ([]byte, bool) {
			src, err := assets.Archive.ReadItem("garden", n, "dp.png")
			if err != nil {
				return nil, false
			}
			b, err := Scale2xPNG(src)
			return b, err == nil
		}
	default:
		return false
	}

	cachePath := ""
	if DpCacheDir != "" {
		cachePath = filepath.Join(DpCacheDir, previewCacheVersion+kind+"_"+id+"_"+file)
		if b, err := os.ReadFile(cachePath); err == nil {
			dpWritePNG(w, b)
			return true
		}
	}
	mu := dpFlight("preview/" + kind + "/" + id + "/" + file)
	mu.Lock()
	defer mu.Unlock()
	if cachePath != "" {
		if b, err := os.ReadFile(cachePath); err == nil {
			dpWritePNG(w, b)
			return true
		}
	}
	b, ok := gen()
	if !ok {
		return false
	}
	if cachePath != "" {
		if err := os.MkdirAll(DpCacheDir, 0o755); err == nil {
			dpAtomicWrite(cachePath, b)
		}
	}
	dpWritePNG(w, b)
	return true
}

// composeTileExPNG builds a 401x206 isometric floor-tile shop preview from tile_1.png.
// Every tile_1.png in the archive is a grid of 84x42 isometric diamonds (336x42/84/126/168 or 168x42).
func composeTileExPNG(srcBytes []byte) ([]byte, bool) {
	src, err := png.Decode(bytes.NewReader(srcBytes))
	if err != nil {
		return nil, false
	}
	sb := src.Bounds()
	tw, th := sb.Dx(), sb.Dy()
	if tw < 2 || th < 2 {
		return nil, false
	}
	cellW, cellH := 84, 42
	if tw < cellW || th < cellH {
		cellW, cellH = tw, th
	}
	cols := max(1, tw/cellW)
	rows := max(1, th/cellH)

	const outW, outH = 401, 206
	const topH = 201
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))

	halfW, halfH := cellW/2, cellH/2
	if halfW < 1 || halfH < 1 {
		return nil, false
	}
	// Tile the 84x42 isometric diamonds across the 401x201 top diamond.
	for u := -2; u <= 8; u++ {
		for v := -2; v <= 8; v++ {
			ox := 200 - halfW + (u-v)*halfW
			oy := (u + v) * halfH
			if ox+cellW <= 0 || ox >= outW || oy+cellH <= 0 || oy >= topH {
				continue
			}
			col := ((u % cols) + cols) % cols
			row := ((v % rows) + rows) % rows
			sp := image.Pt(sb.Min.X+col*cellW, sb.Min.Y+row*cellH)
			draw.Draw(dst, image.Rect(ox, oy, ox+cellW, oy+cellH), src, sp, draw.Over)
		}
	}
	// Clip to the isometric diamond |x-200| + 2*|y-100| <= 200.
	for y := 0; y < topH; y++ {
		dy := absInt(y - 100)
		for x := 0; x < outW; x++ {
			if absInt(x-200)+2*dy > 200 {
				dst.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	// Draw the 5px grey floor slab rim along the lower two edges of the diamond.
	rim := color.NRGBA{165, 170, 175, 255}
	for x := 0; x < outW; x++ {
		botY := 200 - absInt(x-200)/2
		for dy := 1; dy <= 5; dy++ {
			if y := botY + dy; y < outH {
				dst.SetNRGBA(x, y, rim)
			}
		}
	}
	return encodePNG(dst)
}

// composeMoodExPNG builds a 240x360 Garden Mood preview by tiling pattern_1.png (downsampled 2x when
// large, matching original 429300042/ex.png) and blending a translucent isometric room silhouette.
func composeMoodExPNG(srcBytes []byte) ([]byte, bool) {
	src, err := png.Decode(bytes.NewReader(srcBytes))
	if err != nil {
		return nil, false
	}
	sb := src.Bounds()
	pw, ph := sb.Dx(), sb.Dy()
	if pw < 1 || ph < 1 {
		return nil, false
	}
	tile := src
	if pw >= 160 && ph >= 120 {
		tile = downsampleHalf(src)
	}
	tb := tile.Bounds()
	tw, th := tb.Dx(), tb.Dy()

	const outW, outH = 240, 360
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		sy := tb.Min.Y + y%th
		for x := 0; x < outW; x++ {
			dst.Set(x, y, tile.At(tb.Min.X+x%tw, sy))
		}
	}
	// Blend a subtle isometric room cube silhouette centered at (120, 180).
	wallTint := color.NRGBA{150, 142, 146, 52}
	floorTint := color.NRGBA{132, 124, 128, 72}
	const cx, halfW, topApex, wallH = 120, 98, 98, 66
	for x := cx - halfW; x <= cx+halfW; x++ {
		dx := absInt(x - cx)
		topY := topApex + dx/2
		midY := topY + wallH
		botY := topApex + wallH + halfW - dx/2
		for y := topY; y < midY && y < outH; y++ {
			if y >= 0 {
				blendOver(dst, x, y, wallTint)
			}
		}
		for y := midY; y <= botY && y < outH; y++ {
			if y >= 0 {
				blendOver(dst, x, y, floorTint)
			}
		}
	}
	return encodePNG(dst)
}

// composeWeatherExPNG renders the 420x330 translucent isometric room silhouette backdrop for Garden Weather
// items (4282*) in the Interior Shop preview pane, over which the client draws the weather animation.
func composeWeatherExPNG() []byte {
	const outW, outH = 420, 330
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	wall := color.NRGBA{92, 81, 70, 38}
	floor := color.NRGBA{92, 81, 70, 18}
	const cx, halfW, topApex, wallH = 210, 192, 10, 128
	for x := cx - halfW; x <= cx+halfW; x++ {
		dx := absInt(x - cx)
		topY := topApex + dx/2
		midY := topY + wallH
		botY := outH - 1 - dx/2
		for y := topY; y <= midY && y < outH; y++ {
			dst.SetNRGBA(x, y, wall)
		}
		for y := midY + 1; y <= botY && y < outH; y++ {
			dst.SetNRGBA(x, y, floor)
		}
	}
	b, _ := encodePNG(dst)
	return b
}

// LandscapePreview is the 2x-scaled fl_l0_a00.png Interior Shop preview of a generated Garden landscape,
// cached in DpCacheDir so repeated shop views do not re-scale LandscapeDP.
func LandscapePreview(stem string, sky Sky) ([]byte, error) {
	cachePath := ""
	if DpCacheDir != "" {
		cachePath = filepath.Join(DpCacheDir, previewCacheVersion+"landscape_"+stem+"-"+sky.key()+"_fl.png")
		if b, err := os.ReadFile(cachePath); err == nil {
			return b, nil
		}
	}
	mu := dpFlight("landscape-preview/" + stem + "/" + sky.key())
	mu.Lock()
	defer mu.Unlock()
	if cachePath != "" {
		if b, err := os.ReadFile(cachePath); err == nil {
			return b, nil
		}
	}
	dp, err := LandscapeDP(stem, sky)
	if err != nil {
		return nil, err
	}
	b, err := Scale2xPNG(dp)
	if err != nil {
		return nil, err
	}
	if cachePath != "" {
		if err := os.MkdirAll(DpCacheDir, 0o755); err == nil {
			dpAtomicWrite(cachePath, b)
		}
	}
	return b, nil
}

// Scale2xPNG scales a PNG up 2x with bilinear interpolation so 130x100 landscape dp.png thumbnails fill the
// Interior Shop's big preview pane cleanly when served as fl_l0_a00.png.
func Scale2xPNG(srcBytes []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(srcBytes))
	if err != nil {
		return nil, err
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw < 1 || sh < 1 {
		return srcBytes, nil
	}
	// Convert to premultiplied RGBA so bilinear interpolation across transparent edges does not fringe.
	pre := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(pre, pre.Bounds(), src, sb.Min, draw.Src)

	dw, dh := sw*2, sh*2
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)/2 - 0.5
		y0 := clampInt(int(fy), 0, sh-1)
		y1 := clampInt(y0+1, 0, sh-1)
		wy := fy - float64(y0)
		if wy < 0 {
			wy = 0
		}
		for x := 0; x < dw; x++ {
			fx := (float64(x)+0.5)/2 - 0.5
			x0 := clampInt(int(fx), 0, sw-1)
			x1 := clampInt(x0+1, 0, sw-1)
			wx := fx - float64(x0)
			if wx < 0 {
				wx = 0
			}
			i00 := pre.PixOffset(x0, y0)
			i10 := pre.PixOffset(x1, y0)
			i01 := pre.PixOffset(x0, y1)
			i11 := pre.PixOffset(x1, y1)
			di := dst.PixOffset(x, y)
			w00 := (1 - wx) * (1 - wy)
			w10 := wx * (1 - wy)
			w01 := (1 - wx) * wy
			w11 := wx * wy
			for c := 0; c < 4; c++ {
				v := float64(pre.Pix[i00+c])*w00 + float64(pre.Pix[i10+c])*w10 +
					float64(pre.Pix[i01+c])*w01 + float64(pre.Pix[i11+c])*w11
				dst.Pix[di+c] = uint8(clampInt(int(v+0.5), 0, 255))
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func downsampleHalf(src image.Image) *image.RGBA {
	sb := src.Bounds()
	w, h := max(1, sb.Dx()/2), max(1, sb.Dy()/2)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sr, sg, sb2, sa uint32
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					r, g, b, a := src.At(sb.Min.X+x*2+dx, sb.Min.Y+y*2+dy).RGBA()
					sr, sg, sb2, sa = sr+r, sg+g, sb2+b, sa+a
				}
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(sr>>10), uint8(sg>>10), uint8(sb2>>10), uint8(sa>>10)
		}
	}
	return dst
}

func blendOver(dst *image.NRGBA, x, y int, c color.NRGBA) {
	bg := dst.NRGBAAt(x, y)
	sa := uint32(c.A)
	inv := 255 - sa
	dst.SetNRGBA(x, y, color.NRGBA{
		R: uint8((uint32(c.R)*sa + uint32(bg.R)*inv + 127) / 255),
		G: uint8((uint32(c.G)*sa + uint32(bg.G)*inv + 127) / 255),
		B: uint8((uint32(c.B)*sa + uint32(bg.B)*inv + 127) / 255),
		A: uint8(min(255, uint32(bg.A)+sa*(255-uint32(bg.A))/255)),
	})
}

func encodePNG(img image.Image) ([]byte, bool) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
