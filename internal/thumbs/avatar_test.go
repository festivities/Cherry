package thumbs

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"

	"cherry/internal/itemcode"
	"cherry/internal/testutil"
)

func avSolid(w, h int, c color.RGBA) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

// TestAvatarTreeOrderAndPlacement: a child whose z is not above its parent's is drawn behind it, coordinates run up from the
// parent sprite's lower left, and a flipped or mirrored node keeps its place.
func TestAvatarTreeOrderAndPlacement(t *testing.T) {
	red, green, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}
	parent := &avNode{img: avSolid(4, 4, red), w: 4, h: 4, z: 100}
	parent.add(&avNode{img: avSolid(4, 4, green), w: 4, h: 4, x: 2, y: 0}, 100) // behind: shows right of the parent only
	parent.add(&avNode{img: avSolid(2, 2, blue), w: 2, h: 2, x: 0, y: 2}, 101)  // in front, at the parent's upper left
	dst := image.NewRGBA(image.Rect(0, 0, 10, 10))
	parent.draw(dst, avMat{1, 0, 1, 0, 1, 1})
	for _, c := range []struct {
		x, y int // y from the top
		want color.RGBA
	}{{1, 8, red}, {4, 8, red}, {6, 8, green}, {1, 5, blue}, {3, 5, red}, {8, 8, color.RGBA{}}} {
		if got := dst.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("(%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// TestAvatarDyeShader: red mask pixels take the first tone, green the second, blue keeps the art.
func TestAvatarDyeShader(t *testing.T) {
	src := avSolid(3, 1, color.RGBA{200, 100, 50, 255})
	mask := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	mask.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	mask.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 255})
	mask.SetNRGBA(2, 0, color.NRGBA{0, 0, 255, 255})
	out := avDye(src, mask, []AvatarDye{{color.NRGBA{255, 0, 0, 255}, 1}, {color.NRGBA{0, 255, 0, 255}, 1}}).(*image.RGBA)
	for x, want := range []color.RGBA{{200, 0, 0, 255}, {0, 100, 0, 255}, {200, 100, 50, 255}} {
		if got := out.RGBAAt(x, 0); got != want {
			t.Errorf("pixel %d = %v, want %v", x, got, want)
		}
	}
}

// TestAnimAnchorIsThePivot: a layer sits at its move, whatever its anchor, and turns about the anchor.
func TestAnimAnchorIsThePivot(t *testing.T) {
	c := &anCtx{imgs: map[string]*image.NRGBA{"a.png": image.NewNRGBA(image.Rect(0, 0, 2, 2))}, syms: map[string]*anSymbol{}}
	at := func(rot float64) (x, y float64) {
		c.draws = nil
		s := &anSymbol{Name: "IA_1", Total: 1, Layers: []anLayer{{Procs: []anProc{
			{Key: 0, Props: []anProp{{Sym: "a.png", Keep: -1}}},
			{Key: 2, Props: []anProp{{PX: 10}}},
			{Key: 3, Props: []anProp{{PX: 3, PY: 4}}},
			{Key: 5, Props: []anProp{{Rot: rot}}},
		}}}}
		c.collect(s, 0, [6]float64{1, 0, 0, 0, 1, 0}, [4]float64{1, 1, 1, 1}, 0)
		if len(c.draws) != 1 {
			t.Fatalf("draws = %d", len(c.draws))
		}
		return c.draws[0].m[2], c.draws[0].m[5]
	}
	if x, y := at(0); math.Abs(x-3) > 1e-9 || math.Abs(y+4) > 1e-9 {
		t.Fatalf("unturned layer at (%v, %v), want (3, -4)", x, y)
	}
	if x, y := at(180); math.Abs(x-23) > 1e-9 || math.Abs(y+4) > 1e-9 { // half a turn about (13, -4)
		t.Fatalf("turned layer at (%v, %v), want (23, -4)", x, y)
	}
}

// TestRenderAvatar draws a plain human and a plain animal: body colours by skin and by animal skin item, the base clothes in
// the empty slots, white corners.
func TestRenderAvatar(t *testing.T) {
	testutil.RequireArchive(t)
	draw := func(l AvatarLook) *image.RGBA {
		t.Helper()
		img, ok := RenderAvatar(l)
		if !ok {
			t.Fatalf("not drawn: %+v", l)
		}
		return img
	}
	pale, dark := draw(AvatarLook{Skin: 1}), draw(AvatarLook{Skin: 7})
	if got := pale.RGBAAt(130, 100); got != (color.RGBA{255, 227, 210, 255}) { // the head sprite, untinted
		t.Errorf("pale head = %v", got)
	}
	if got := dark.RGBAAt(130, 100); got != (color.RGBA{163, 114, 86, 255}) {
		t.Errorf("dark head = %v", got)
	}
	if got := pale.RGBAAt(1, 1); got != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("corner = %v", got)
	}
	if got := pale.RGBAAt(130, 190); got == (color.RGBA{255, 227, 210, 255}) || got == (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("no base clothes at the hips: %v", got)
	}
	if !bytes.Equal(pale.Pix, draw(AvatarLook{Skin: 1}).Pix) {
		t.Error("the same look must give the same picture")
	}
	fa, _ := itemcode.ID("CAFA0000S")
	brown, white := draw(AvatarLook{Animal: true}), draw(AvatarLook{Animal: true, Items: []AvatarLookItem{{ID: fa}}})
	if a, b := brown.RGBAAt(130, 130), white.RGBAAt(130, 130); a == b || b.R < 240 {
		t.Errorf("animal heads = %v and %v", a, b)
	}
}

// TestAvatarFitsTheRoundFrame: art inside the round frame keeps its place and size; art that sticks out is centred and
// shrunk as a whole until nothing visible is outside the frame.
func TestAvatarFitsTheRoundFrame(t *testing.T) {
	const side, mid = AvatarPictureSize + 2*avMargin, AvatarPictureSize/2 + avMargin
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	fill := func(m *image.RGBA, r image.Rectangle, c color.RGBA) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				m.SetRGBA(x, y, c)
			}
		}
	}
	avatar := image.Rect(mid-40, mid-60, mid+40, mid+100)

	small := image.NewRGBA(image.Rect(0, 0, side, side))
	fill(small, avatar, red)
	small.SetRGBA(3, 3, color.RGBA{4, 4, 4, 4}) // too faint to count
	if got, want := dpAlphaBBox(avFit(small)), avatar.Sub(image.Pt(avMargin, avMargin)); got != want {
		t.Errorf("art inside the frame drawn at %v, want %v", got, want)
	}

	large := image.NewRGBA(image.Rect(0, 0, side, side))
	fill(large, image.Rect(mid-300, mid-400, mid+300, mid+110), blue)
	fill(large, avatar, red)
	got := avFit(large)
	if got.Rect != image.Rect(0, 0, AvatarPictureSize, AvatarPictureSize) {
		t.Fatalf("picture size = %v", got.Rect)
	}
	var reds, far float64
	for y := range AvatarPictureSize {
		for x := range AvatarPictureSize {
			c := got.RGBAAt(x, y)
			if c.A > 0 {
				far = math.Max(far, math.Hypot(float64(x)+0.5-130, float64(y)+0.5-130))
			}
			if c == red {
				reds++
			}
		}
	}
	if far > avFrameR+1 || far < avFrameR-3 {
		t.Errorf("the farthest pixel is %.1f from the middle, want the frame's %v", far, avFrameR)
	}
	// 600x510 has the half diagonal 393.7, so everything shrinks to 129/393.7 of its size, the avatar too.
	if scale := math.Sqrt(reds / (80 * 160)); scale < 0.29 || scale > 0.34 {
		t.Errorf("the avatar is drawn at %.2f of its size, want about 0.33", scale)
	}
}
