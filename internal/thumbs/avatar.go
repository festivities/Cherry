package thumbs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cherry/internal/assets"
	"cherry/internal/itemcode"
)

// The whole-body picture of an avatar in its current outfit, drawn as the client draws the 260x260 "L_PROFILE_260" shot
// it uploads as wbImageUrl (NaSettingProfileBgEditPopupLayer::CButtonHandler 0x1972d20, layout
// UIResource/profile_avatar_background.plist): white, the ground shadow, the avatar in its idle pose with the origin at
// (130, 20) from the lower left, and the round cover on top. One difference: where the client cuts off what a large item
// draws outside the round frame, this shrinks the whole picture until it fits (avFit). Cherry-made: cached under dp-cache, never under static/.
//
// Unlike the item previews (dpskel.go), which place parts in avatar space, this builds the client's own node tree
// (AvObject::CreateObject 0x29b4478): the parent-relative base pose <h|a>_f_base.avb with the idle pose's rotations, one
// sprite per body node, and every item part a child of the node its anchor names. AvSprite::AddChild (0x29b2e7c) puts a
// child behind its parent when the parent's own z is not below the child's.

const (
	// AvatarPictureSize is the side of the client's whole-body picture.
	AvatarPictureSize = 260
	avOriginX         = 130.0
	avOriginY         = 20.0
	avShadowY         = 7.5
	avFrameR          = 129.0 // the round opening of the cover, about the picture's middle
	avMargin          = 510   // room drawn around the picture on every side, to see what sticks out
)

// AvatarLook is what an avatar wears.
type AvatarLook struct {
	Animal bool
	Skin   int // index into the human skin colours; an animal's body colour comes from its FA item
	Items  []AvatarLookItem
}

// AvatarLookItem is one worn item: its numeric id and, for a dyed garment, its tone colours.
type AvatarLookItem struct {
	ID   int64
	Dyes []AvatarDye
}

// AvatarDye is one tone of a dyed garment. Alpha is 0..1.
type AvatarDye struct {
	RGB   color.NRGBA
	Alpha float64
}

// avatarVersion is part of every look's key: raise it when the drawing changes, or devices and the cache keep the old one.
const avatarVersion = "av2"

// Key names the look: the same outfit always has the same key, and any change gives another one. The client keeps a
// downloaded picture for good under its path, so the path must carry it.
func (l AvatarLook) Key() string {
	b, _ := json.Marshal(l)
	sum := sha256.Sum256(append([]byte(avatarVersion), b...))
	return hex.EncodeToString(sum[:8])
}

// avatarKeep bounds the cached pictures of one avatar (about 45 KB each).
const avatarKeep = 20

// avatarSlots bounds the pictures drawn at once in the process.
var avatarSlots = make(chan struct{}, 2)

// AvatarPNG is look's picture for avatar aid (digits), drawn once and cached as dp-cache/avatar/<aid>/<key>.png. An
// avatar keeps its newest avatarKeep pictures; an older one is drawn again when a Guestbook entry needs it.
func AvatarPNG(aid string, look AvatarLook) ([]byte, bool) {
	dir := filepath.Join(DpCacheDir, "avatar", aid)
	path := filepath.Join(dir, look.Key()+".png")
	if DpCacheDir != "" {
		if b, err := os.ReadFile(path); err == nil {
			return b, true
		}
	}
	mu := dpFlight("avatar/" + aid)
	mu.Lock()
	defer mu.Unlock()
	if DpCacheDir != "" {
		if b, err := os.ReadFile(path); err == nil {
			return b, true
		}
	}
	avatarSlots <- struct{}{}
	defer func() { <-avatarSlots }()
	img, ok := RenderAvatar(look)
	if !ok {
		return nil, false
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, false
	}
	if DpCacheDir != "" && os.MkdirAll(dir, 0o755) == nil {
		dpAtomicWrite(path, buf.Bytes())
		avatarPrune(dir)
	}
	return buf.Bytes(), true
}

// avatarPrune deletes all but the newest avatarKeep files of dir.
func avatarPrune(dir string) {
	files, _ := os.ReadDir(dir)
	if len(files) <= avatarKeep {
		return
	}
	drawn := func(f os.DirEntry) time.Time {
		if info, err := f.Info(); err == nil {
			return info.ModTime()
		}
		return time.Time{}
	}
	sort.SliceStable(files, func(i, j int) bool { return drawn(files[i]).After(drawn(files[j])) })
	for _, f := range files[avatarKeep:] {
		_ = os.Remove(filepath.Join(dir, f.Name()))
	}
}

// avSkinColors is g_akHBC (0x3c11950), the human body colours by skin index.
var avSkinColors = [...][3]uint8{{255, 232, 203}, {255, 255, 255}, {255, 243, 227}, {249, 211, 174}, {232, 179, 132},
	{206, 154, 110}, {191, 143, 102}, {163, 128, 104}, {109, 85, 84}, {136, 253, 255}, {193, 243, 216}, {181, 219, 255},
	{255, 252, 170}, {255, 214, 252}, {227, 207, 254}, {255, 142, 142}, {127, 143, 160}}

// avNodeZ is byte_30062F8: the body nodes' own z by tag 1..14, human and animal front views.
var avNodeZ = map[string][14]int{
	"h": {145, 163, 2, 183, 1, 109, 115, 229, 238, 125, 131, 149, 155, 180},
	"a": {160, 178, 2, 194, 1, 123, 129, 231, 239, 140, 146, 164, 170, 193},
}

// avNode is one sprite of the tree: at (x, y) in its parent's space (origin at the parent sprite's lower left, y up),
// turned rot degrees clockwise about its anchor.
type avNode struct {
	img    image.Image // nil for a node that draws nothing
	w, h   float64
	x, y   float64
	ax, ay float64
	rot    float64
	flip   bool
	z      int // the node's own z (AvSprite+544)
	kids   []avKid
}

type avKid struct {
	z int
	n *avNode
}

// addAt adds a child at exactly z (CCNode::addChild).
func (n *avNode) addAt(c *avNode, z int) { n.kids = append(n.kids, avKid{z, c}) }

// add is AvSprite::AddChild.
func (n *avNode) add(c *avNode, z int) {
	if n.z >= z {
		z -= 255
	}
	n.addAt(c, z)
}

// avMat maps (x, y) to (a x + b y + tx, c x + d y + ty), y up.
type avMat struct{ a, b, tx, c, d, ty float64 }

func (m avMat) mul(n avMat) avMat {
	return avMat{m.a*n.a + m.b*n.c, m.a*n.b + m.b*n.d, m.a*n.tx + m.b*n.ty + m.tx,
		m.c*n.a + m.d*n.c, m.c*n.b + m.d*n.d, m.c*n.tx + m.d*n.ty + m.ty}
}

func (n *avNode) mat() avMat {
	s, c := math.Sincos(n.rot * math.Pi / 180)
	f := 1.0
	if n.flip {
		f = -1
	}
	return avMat{1, 0, n.x, 0, 1, n.y}.mul(avMat{c, s, 0, -s, c, 0}).mul(avMat{f, 0, 0, 0, 1, 0}).mul(avMat{1, 0, -n.ax * n.w, 0, 1, -n.ay * n.h})
}

// draw paints the tree in cocos order: the children below zero, the node, the other children.
func (n *avNode) draw(dst *image.RGBA, m avMat) {
	m = m.mul(n.mat())
	sort.SliceStable(n.kids, func(i, j int) bool { return n.kids[i].z < n.kids[j].z })
	i := 0
	for ; i < len(n.kids) && n.kids[i].z < 0; i++ {
		n.kids[i].n.draw(dst, m)
	}
	if n.img != nil {
		avBlit(dst, n.img, m)
	}
	for ; i < len(n.kids); i++ {
		n.kids[i].n.draw(dst, m)
	}
}

// avBlit draws img (lower left at the origin of m) onto dst with bilinear sampling.
func avBlit(dst *image.RGBA, src image.Image, m avMat) {
	img := dpToRGBA(src)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	det := m.a*m.d - m.b*m.c
	if w == 0 || h == 0 || math.Abs(det) < 1e-9 {
		return
	}
	H := float64(dst.Rect.Dy())
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range [4][2]float64{{0, 0}, {float64(w), 0}, {0, float64(h)}, {float64(w), float64(h)}} {
		x, y := m.a*q[0]+m.b*q[1]+m.tx, H-(m.c*q[0]+m.d*q[1]+m.ty)
		minX, maxX, minY, maxY = math.Min(minX, x), math.Max(maxX, x), math.Min(minY, y), math.Max(maxY, y)
	}
	box := image.Rect(int(math.Floor(minX))-1, int(math.Floor(minY))-1, int(math.Ceil(maxX))+1, int(math.Ceil(maxY))+1).Intersect(dst.Rect)
	at := func(x, y int) (r, g, b, a float64) {
		if x < 0 || y < 0 || x >= w || y >= h {
			return
		}
		p := img.Pix[y*img.Stride+x*4:]
		return float64(p[0]), float64(p[1]), float64(p[2]), float64(p[3])
	}
	for Y := box.Min.Y; Y < box.Max.Y; Y++ {
		for X := box.Min.X; X < box.Max.X; X++ {
			px, py := float64(X)+0.5-m.tx, H-float64(Y)-0.5-m.ty
			u, v := (m.d*px-m.b*py)/det-0.5, float64(h)-(m.a*py-m.c*px)/det-0.5
			if u <= -1 || v <= -1 || u >= float64(w) || v >= float64(h) {
				continue
			}
			x0, y0 := int(math.Floor(u)), int(math.Floor(v))
			fx, fy := u-float64(x0), v-float64(y0)
			var c [4]float64
			for _, k := range [4]struct {
				x, y int
				f    float64
			}{{x0, y0, (1 - fx) * (1 - fy)}, {x0 + 1, y0, fx * (1 - fy)}, {x0, y0 + 1, (1 - fx) * fy}, {x0 + 1, y0 + 1, fx * fy}} {
				if k.f == 0 {
					continue
				}
				r, g, b, a := at(k.x, k.y)
				c[0], c[1], c[2], c[3] = c[0]+r*k.f, c[1]+g*k.f, c[2]+b*k.f, c[3]+a*k.f
			}
			if c[3] == 0 {
				continue
			}
			o := dst.PixOffset(X, Y)
			for i := range c {
				dst.Pix[o+i] = uint8(math.Min(255, c[i]+float64(dst.Pix[o+i])*(1-c[3]/255)+0.5))
			}
		}
	}
}

// avItem is one worn item as the tree needs it.
type avItem struct {
	dir   string
	cat   int64
	slot  int // the dress slot type (SbDressItem+64)
	hair  int // the hair parts a hat leaves visible, one bit per hair slot; 0 = no change
	dyed  bool
	fixed bool // hair parts name their own slot
	parts []avPart
	anis  []dpAniPart
	dyes  []AvatarDye
}

type avPart struct {
	dpPart
	flip, slot int
	anis       []dpAniPart
}

const (
	avCatHead, avCatAnimalHead           = 38, 39
	avCatBrow, avCatEye, avCatNose       = 40, 41, 42
	avCatMouth, avCatHair, avCatHeadLast = 43, 44, 44
)

func avKind(cat int64) string {
	if cat <= avCatHeadLast {
		return "custom"
	}
	return "dress"
}

// avNoArt reports whether no store holds the item: the client cannot show it either, so the picture leaves it out too.
func avNoArt(id int64) bool {
	kind := avKind(id / 1e5 % 100)
	return !assets.Archive.Items().Has(kind, id) && !assets.GeneratedItems().Has(kind, id)
}

// avLoadItem reads an item's front view. ok is false when its files cannot be read.
func avLoadItem(it AvatarLookItem) (*avItem, bool) {
	cat := it.ID / 1e5 % 100
	kind := avKind(cat)
	dir, ok := assets.Archive.ItemDir(kind, it.ID)
	if !ok {
		if dir, ok = assets.Archive.ConvertedItemDir(kind, it.ID); !ok {
			return nil, false
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "1409_iteminfo.artsitem"))
	if err != nil {
		return nil, false
	}
	out := &avItem{dir: dir, cat: cat, dyes: it.Dyes}
	p := &dpParser{fields: strings.Split(string(raw), ";")}
	p.num() // id
	p.num() // hasAnim
	wide := 0
	if kind == "dress" {
		out.slot, out.hair = p.num(), p.num()
		switch p.num() {
		case 0, 1:
		case 2:
			wide = 1
		case 3:
			wide = 2
			out.dyed = p.num() != 0
			p.num() // default colour 1
			p.num() // default colour 2
		default:
			return nil, false
		}
	} else {
		switch p.num() {
		case 0:
		case 1:
			wide, out.fixed = 2, true
		case 2:
			wide = 3
			out.fixed = p.num() != 0
			out.dyed = p.num() != 0
			p.num()
			p.num()
		default:
			return nil, false
		}
	}
	n := p.num()
	if n < 0 || n > dpMaxParts {
		return nil, false
	}
	for i := 0; i < n; i++ {
		var pt avPart
		pt.anchor, pt.z = p.num(), p.num()
		p.num()
		p.num()
		pt.x, pt.y = p.flt(), p.flt()
		pt.name = p.name()
		for w := 0; w < wide; w++ {
			switch v := p.num(); w {
			case 0:
				pt.flip = v
			case 1:
				pt.slot = v
			}
		}
		cnt := p.num()
		if cnt < 0 || cnt > dpMaxAniParts {
			return nil, false
		}
		for a := 0; a < cnt; a++ {
			ap := dpAniPart{Symbol: "IA_" + strconv.Itoa(p.num())}
			p.num()
			ap.AniZ, ap.Angle = p.num(), p.num()
			p.num() // scale
			p.num() // alpha
			ap.DX, ap.DY = p.num(), p.num()
			pt.anis = append(pt.anis, ap)
		}
		out.parts = append(out.parts, pt)
	}
	return out, true
}

// node is part pt's sprite with its animations, or nil when its picture is missing.
func (it *avItem) node(pt avPart) *avNode {
	if strings.ContainsAny(pt.name, `/\`) || pt.flip == 4 { // 4: shown only in the other direction
		return nil
	}
	img, err := avPNG(filepath.Join(it.dir, pt.name))
	if err != nil {
		return nil
	}
	if it.dyed && len(it.dyes) > 0 {
		if mask, err := avPNG(filepath.Join(it.dir, strings.TrimSuffix(pt.name, ".png")+dpMaskSuffix)); err == nil {
			img = avDye(img, mask, it.dyes)
		}
	}
	b := img.Bounds()
	n := &avNode{img: img, w: float64(b.Dx()), h: float64(b.Dy()), x: pt.x, y: pt.y, ax: 0.5, ay: 0.5, flip: pt.flip == 2} // mirrored in the shot's direction (AvItem::UpdateSprite 0x29b6b28)
	for _, ap := range pt.anis {
		frame, origin, ok := dpAnimFrame(it.dir, ap.Symbol)
		if !ok {
			continue
		}
		fw, fh := float64(frame.Rect.Dx()), float64(frame.Rect.Dy())
		n.addAt(&avNode{img: frame, w: fw, h: fh, x: float64(ap.DX), y: float64(ap.DY), rot: float64(ap.Angle),
			ax: float64(origin.X) / fw, ay: (fh - float64(origin.Y)) / fh}, ap.AniZ)
	}
	return n
}

func avPNG(path string) (image.Image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(b))
}

// avDye is the client's two-tone dye shader (cc2ToneShader_Dye_frag, 0x30ea460): the mask's red takes the first colour,
// its green the second, and its blue keeps the art's own colour.
func avDye(src, mask image.Image, dyes []AvatarDye) image.Image {
	in, mb := dpToRGBA(src), mask.Bounds()
	out := image.NewRGBA(in.Rect)
	var tone [2][4]float64
	for i := range tone {
		tone[i] = [4]float64{1, 1, 1, 1}
		if i < len(dyes) {
			d := dyes[i]
			tone[i] = [4]float64{float64(d.RGB.R) / 255 * d.Alpha, float64(d.RGB.G) / 255 * d.Alpha, float64(d.RGB.B) / 255 * d.Alpha, d.Alpha}
		}
	}
	for y := 0; y < in.Rect.Dy(); y++ {
		for x := 0; x < in.Rect.Dx(); x++ {
			mc := color.NRGBAModel.Convert(mask.At(min(mb.Min.X+x, mb.Max.X-1), min(mb.Min.Y+y, mb.Max.Y-1))).(color.NRGBA)
			r, g, b := float64(mc.R)/255, float64(mc.G)/255, float64(mc.B)/255
			o := in.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				f := r*(1+b)*tone[0][c] + g*(1+b)*tone[1][c] + b*(1-r-g)
				out.Pix[o+c] = uint8(math.Max(0, math.Min(255, float64(in.Pix[o+c])*f+0.5)))
			}
		}
	}
	return out
}

// avTint multiplies img by c (CCSprite::setColor).
func avTint(img image.Image, c [3]uint8) image.Image {
	in := dpToRGBA(img)
	out := image.NewRGBA(in.Rect)
	for i := 0; i+3 < len(in.Pix); i += 4 {
		for k := 0; k < 3; k++ {
			out.Pix[i+k] = uint8((int(in.Pix[i+k])*int(c[k]) + 127) / 255)
		}
		out.Pix[i+3] = in.Pix[i+3]
	}
	return out
}

// avBody is one body type's tree data: the base pose and the idle rotations.
type avBody struct {
	base, idle map[string]dpSkelNode
	sprites    [len(dpNodeNames)]image.Image
}

var avBodies = struct {
	sync.Mutex
	m map[string]*avBody
}{m: map[string]*avBody{}}

func avLoadBody(set string) *avBody {
	avBodies.Lock()
	defer avBodies.Unlock()
	if b := avBodies.m[set]; b != nil {
		return b
	}
	b := &avBody{}
	for name, to := range map[string]*map[string]dpSkelNode{"base": &b.base, "idle": &b.idle} {
		raw, err := assets.Archive.ReadFile(avatarDataKey + "ani/" + set + "_f_" + name + ".avb")
		if err != nil {
			return nil
		}
		*to = parseAvb(raw)
	}
	for tag, name := range dpNodeNames {
		raw, err := assets.Archive.ReadFile(avatarDataKey + "body/" + set + "/" + name + ".png")
		if err != nil {
			continue // the none_ nodes and an animal's ear have no picture
		}
		if img, err := png.Decode(bytes.NewReader(raw)); err == nil {
			b.sprites[tag] = img
		}
	}
	if b.sprites[dpTagHead] == nil || len(b.base) == 0 {
		return nil
	}
	avBodies.m[set] = b
	return b
}

// avBaseItems are the clothes that fill an empty top, bottom or shoe slot (g_vecBaseItem, store.AvatarBaseItems).
var avBaseItems = map[string][3]string{"h": {"CUTO0011X", "CUPA000LO", "CUSH0009Q"}, "a": {"CATO000L8", "CAPA000BP", "CASH00001"}}

// avSlotsTaken is the top, bottom and shoe slot a dress slot type fills (AvAvatar::_SetDressItemRes 0x29b05cc).
func avSlotsTaken(slot int) [3]bool {
	switch slot {
	case 0, 53, 58:
		return [3]bool{true, false, false}
	case 1, 59:
		return [3]bool{false, true, false}
	case 2:
		return [3]bool{false, false, true}
	case 50, 55, 56:
		return [3]bool{true, true, false}
	case 60, 61, 62:
		return [3]bool{true, true, true}
	}
	return [3]bool{}
}

// RenderAvatar draws look as the client's whole-body picture. ok is false without the body art or when the files of a worn
// item that exists cannot be read: a picture that leaves something out is worse than the player's own.
func RenderAvatar(look AvatarLook) (*image.RGBA, bool) {
	set := "h"
	if look.Animal {
		set = "a"
	}
	body := avLoadBody(set)
	if body == nil {
		return nil, false
	}
	var items []*avItem
	var taken [3]bool // the top, bottom and shoe slots the worn clothes fill
	hair := 0
	tint := avSkinColors[0]
	if look.Skin >= 0 && look.Skin < len(avSkinColors) {
		tint = avSkinColors[look.Skin]
	}
	if look.Animal {
		tint = avAnimalColor(0)
	}
	add := func(li AvatarLookItem) bool {
		it, ok := avLoadItem(li)
		if !ok {
			return false
		}
		items = append(items, it)
		if avKind(it.cat) == "dress" {
			for i, t := range avSlotsTaken(it.slot) {
				taken[i] = taken[i] || t
			}
			if it.hair != 0 && !look.Animal {
				hair = it.hair
			}
		}
		if it.cat == avCatAnimalHead {
			tint = avAnimalColor(li.ID)
		}
		return true
	}
	for _, li := range look.Items {
		if !avNoArt(li.ID) && !add(li) {
			return nil, false
		}
	}
	for i, code := range avBaseItems[set] {
		if id, ok := itemcode.ID(code); ok && !taken[i] && !add(AvatarLookItem{ID: id}) {
			return nil, false
		}
	}

	// The body: every node in the order of its tag, under its base-pose parent.
	var nodes [len(dpNodeNames)]*avNode
	byName := map[string]*avNode{}
	for tag, name := range dpNodeNames {
		nd, ok := body.base[name]
		if !ok {
			continue
		}
		n := &avNode{x: nd.px, y: nd.py, ax: nd.ax, ay: nd.ay, w: 1, h: 1, z: 255}
		if tag > 0 {
			n.z = avNodeZ[set][tag-1]
		}
		if idle, ok := body.idle[name]; ok && idle.hasKey {
			n.rot = idle.key0
		}
		if img := body.sprites[tag]; img != nil {
			n.img = avTint(img, tint)
			n.w, n.h = float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
		}
		nodes[tag], byName[name] = n, n
	}
	root := nodes[0]
	if root == nil || nodes[dpTagHead] == nil {
		return nil, false
	}
	for tag, name := range dpNodeNames {
		if n := nodes[tag]; n != nil && tag > 0 {
			if parent := byName[body.base[name].parent]; parent != nil {
				parent.add(n, n.z)
			}
		}
	}
	// Anchor 17 hangs off a copy of the hidden head node, in front of the whole body (CreateObject's CloneNode pair).
	special := &avNode{}
	if nc, nh := nodes[dpTagNoneChe], nodes[dpTagNoneHd]; nc != nil && nh != nil {
		chest := &avNode{x: nc.x, y: nc.y}
		special.x, special.y = nh.x, nh.y
		chest.addAt(special, 255)
		root.addAt(chest, 255)
	}

	for _, it := range items {
		switch it.cat {
		case avCatHead: // the face shape replaces the head's picture
			if len(it.parts) > 0 {
				if n := it.node(it.parts[0]); n != nil {
					nodes[dpTagHead].img = avTint(n.img, tint)
				}
			}
		case avCatBrow, avCatEye, avCatMouth: // the parts are expressions; the first is the neutral one
			if len(it.parts) > 0 {
				if n := it.node(it.parts[0]); n != nil {
					nodes[dpTagHead].add(n, it.parts[0].z)
				}
			}
		case avCatNose, avCatAnimalHead: // an animal skin is a face pattern on the head; its body colour is the tint
			for _, pt := range it.parts {
				if n := it.node(pt); n != nil {
					nodes[dpTagHead].add(n, pt.z)
				}
			}
		case avCatHair: // slot 0 is the front hair, slots 1 and 2 hang behind the body
			for i, pt := range it.parts {
				slot := i
				if it.fixed {
					slot = pt.slot
				}
				slot = max(0, min(2, slot))
				if hair != 0 && hair>>slot&1 == 0 {
					continue
				}
				parent := nodes[dpTagHead]
				if slot > 0 && nodes[dpTagNoneHd] != nil {
					parent = nodes[dpTagNoneHd]
				}
				if n := it.node(pt); n != nil {
					parent.add(n, pt.z)
				}
			}
		default:
			for _, pt := range it.parts {
				n := it.node(pt)
				switch {
				case n == nil:
				case pt.anchor == dpTagSpecial:
					special.addAt(n, pt.z)
				case pt.anchor >= 0 && pt.anchor < len(nodes) && nodes[pt.anchor] != nil:
					nodes[pt.anchor].add(n, pt.z)
				}
			}
		}
	}

	art := image.NewRGBA(image.Rect(0, 0, AvatarPictureSize+2*avMargin, AvatarPictureSize+2*avMargin))
	at := avMat{1, 0, avOriginX + avMargin, 0, 1, avOriginY + avMargin}
	if raw, err := assets.Archive.ReadFile(avatarDataKey + "body/shadow.png"); err == nil {
		if img, err := png.Decode(bytes.NewReader(raw)); err == nil {
			b := img.Bounds()
			(&avNode{img: img, w: float64(b.Dx()), h: float64(b.Dy()), y: avShadowY, ax: 0.5, ay: 0.5}).draw(art, at)
		}
	}
	root.draw(art, at.mul(avMat{-1, 0, 0, 0, 1, 0})) // the shot faces the other way than the pose files (SetDir4(0))
	dst := image.NewRGBA(image.Rect(0, 0, AvatarPictureSize, AvatarPictureSize))
	draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Rect, avFit(art), image.Point{}, draw.Over)
	if raw, err := assets.Archive.ReadFile("static/ui/UIImage_hd/profile_avatar_cover_260.png"); err == nil {
		if img, err := png.Decode(bytes.NewReader(raw)); err == nil {
			b := img.Bounds() // larger than the picture, with the opening in its middle
			draw.Draw(dst, dst.Rect, img, b.Min.Add(b.Size().Sub(dst.Rect.Size()).Div(2)), draw.Over)
		}
	}
	return dst, true
}

// avFit is the picture cut out of art, which has avMargin around it. When everything visible lies inside the round frame it
// is the middle of art as drawn; otherwise the smallest circle around it all is centred and, if larger than the frame,
// shrunk to it, avatar and items alike.
func avFit(art *image.RGBA) *image.RGBA {
	const faint = 8 // alpha up to this does not show on white
	var edge [][2]float64
	w, h := art.Rect.Dx(), art.Rect.Dy()
	for y := range h {
		row := art.Pix[y*art.Stride : y*art.Stride+4*w]
		l, r := 0, w-1
		for l < w && row[4*l+3] <= faint {
			l++
		}
		if l == w {
			continue
		}
		for row[4*r+3] <= faint {
			r--
		}
		edge = append(edge, [2]float64{float64(l) + 0.5, float64(y) + 0.5}, [2]float64{float64(r) + 0.5, float64(y) + 0.5})
	}
	farthest := func(x, y float64) (p [2]float64, d float64) {
		for _, q := range edge {
			if e := math.Hypot(q[0]-x, q[1]-y); e >= d {
				p, d = q, e
			}
		}
		return p, d
	}
	x, y, side := float64(w)/2, float64(h)/2, AvatarPictureSize
	if _, d := farthest(x, y); d > avFrameR {
		for i := range 1000 { // towards the farthest point in ever smaller steps (Badoiu and Clarkson)
			p, _ := farthest(x, y)
			x, y = x+(p[0]-x)/float64(i+2), y+(p[1]-y)/float64(i+2)
		}
		_, d = farthest(x, y)
		side = max(side, int(math.Ceil(AvatarPictureSize*d/avFrameR)))
	}
	cut := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(cut, cut.Rect, art, image.Pt(int(math.Round(x-float64(side)/2)), int(math.Round(y-float64(side)/2))), draw.Src)
	if side == AvatarPictureSize {
		return cut
	}
	return dpScale(cut, AvatarPictureSize, AvatarPictureSize)
}
