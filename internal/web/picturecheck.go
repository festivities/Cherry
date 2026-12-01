package web

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
)

// The stock client renders its own profile pictures (a 150x150 head, and a 260x260 whole body on white) and My Room
// thumbnails (200x200), and uploads them as 8-bit RGBA PNGs. A player cannot pick a photo in the game, so a profile or
// room upload, and a profile save, that does not look like the client's render is refused. The encoder families are
// the ones every stored client picture of 2026-12-01 follows: family A is the Android (libpng) encoder, family B the
// Apple (ImageIO) one.

// pngChunkMax caps the chunks of one picture (a genuine file has a few dozen at most).
const pngChunkMax = 4096

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

type pngChunk struct {
	typ  string
	data []byte
}

// clientRequestOK reports whether r carries the stock client's marks: a LINE PLAY User-Agent on either platform and
// X-Requested-With: LineplayMobileClient. Every genuine picture upload and profile save has both.
func clientRequestOK(r *http.Request) bool {
	ua := r.Header.Get("User-Agent")
	if !strings.HasPrefix(ua, "androidapp.lineplay/") && !strings.HasPrefix(ua, "iphoneapp.lineplay/") {
		return false
	}
	return r.Header.Get("X-Requested-With") == "LineplayMobileClient"
}

// clientUploadOK is clientRequestOK plus the OBS multipart boundary, which every genuine upload names OBSOBS_<digits>.
func clientUploadOK(r *http.Request) bool {
	if !clientRequestOK(r) {
		return false
	}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && strings.HasPrefix(params["boundary"], "OBSOBS_")
}

// checkClientPicture returns "" when raw looks like the picture the stock client renders for kind (mediaProfile or
// mediaRoom), else a short reason for the log. Every length is bounded before it is used, so hostile bytes cannot panic
// it or make it allocate more than the picture's own size.
func checkClientPicture(raw []byte, kind mediaKind) string {
	if kind != mediaProfile && kind != mediaRoom {
		return "kind"
	}
	chunks, reason := pngChunks(raw)
	if reason != "" {
		return reason
	}
	if chunks[0].typ != "IHDR" || len(chunks[0].data) != 13 {
		return "no-ihdr"
	}
	for _, c := range chunks[1:] {
		if c.typ == "IHDR" {
			return "chunk-order"
		}
	}
	ih := chunks[0].data
	w, h := int(binary.BigEndian.Uint32(ih[0:4])), int(binary.BigEndian.Uint32(ih[4:8]))
	body := kind == mediaProfile && w == 260 && h == 260
	sized := body || kind == mediaProfile && w == 150 && h == 150 || kind == mediaRoom && w == 200 && h == 200
	if !sized || ih[8] != 8 || ih[9] != 6 || ih[10] != 0 || ih[11] != 0 || ih[12] != 0 {
		return fmt.Sprintf("shape %dx%d c%d d%d i%d", w, h, ih[9], ih[8], ih[12])
	}

	// Chunks between IHDR and the IDAT run: none (family A) or Apple's fixed head (family B). Nothing may follow the run.
	var order []string
	i := 1
	for ; i < len(chunks)-1 && chunks[i].typ != "IDAT"; i++ {
		order = append(order, chunks[i].typ)
	}
	j := i
	for j < len(chunks) && chunks[j].typ == "IDAT" {
		j++
	}
	idats := chunks[i:j]
	if j != len(chunks)-1 {
		return "encoder chunk-order"
	}
	if len(idats) == 0 {
		return "no-idat"
	}
	family := "A"
	switch strings.Join(order, ",") {
	case "":
	case "sRGB,eXIf,pHYs,iDOT", "sRGB,eXIf,iDOT":
		family = "B"
	default:
		return "encoder chunk-order"
	}
	var zdata []byte
	for _, c := range idats {
		zdata = append(zdata, c.data...)
	}
	wantHeader := "\x78\x9c" // zlib default level (libpng)
	if family == "B" {
		wantHeader = "\x78\x01" // zlib fastest (ImageIO)
	}
	if len(zdata) < 2 || string(zdata[:2]) != wantHeader {
		return "encoder zlib"
	}
	if family == "A" {
		for k, c := range idats {
			last := k == len(idats)-1
			if !last && len(c.data) != 8192 || last && (len(c.data) < 1 || len(c.data) > 8192) {
				return "encoder idat-size"
			}
		}
	}

	// The scanlines must be exactly the picture's size, and every filter byte valid (family B: always 0).
	stride := 1 + w*4
	zr, err := zlib.NewReader(bytes.NewReader(zdata))
	if err != nil {
		return "inflate"
	}
	scan, err := io.ReadAll(io.LimitReader(zr, int64(stride)*int64(h)+1))
	if err != nil {
		return "inflate"
	}
	if len(scan) != stride*h {
		return "inflate size"
	}
	for y := 0; y < h; y++ {
		if f := scan[y*stride]; f > 4 || family == "B" && f != 0 {
			return "encoder filter"
		}
	}

	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return "decode"
	}
	for _, p := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if _, _, _, a := img.At(p[0], p[1]).RGBA(); a != 0xffff {
			return "corners"
		}
	}
	if body {
		var white, total int
		note := func(x, y int) {
			r, g, b, a := img.At(x, y).RGBA()
			total++
			if r == 0xffff && g == 0xffff && b == 0xffff && a == 0xffff {
				white++
			}
		}
		for x := 0; x < w; x++ {
			note(x, 0)
			note(x, h-1)
		}
		for y := 1; y < h-1; y++ {
			note(0, y)
			note(w-1, y)
		}
		if frac := float64(white) / float64(total); frac < 0.9 {
			return fmt.Sprintf("border %.2f", frac)
		}
	}
	return ""
}

// pngChunks splits raw into its chunks. It checks the signature, bounds every chunk length against the buffer, caps the
// count, and needs IEND as the last chunk with nothing after it. CRCs are not checked here: image/png checks them when
// the picture is decoded.
func pngChunks(raw []byte) ([]pngChunk, string) {
	if !bytes.HasPrefix(raw, pngSignature) {
		return nil, "not-png"
	}
	var chunks []pngChunk
	for off := len(pngSignature); ; {
		if len(chunks) == pngChunkMax {
			return nil, "too-many-chunks"
		}
		if len(raw)-off < 12 {
			return nil, "truncated"
		}
		n := binary.BigEndian.Uint32(raw[off:])
		if uint64(n) > uint64(len(raw)-off-12) {
			return nil, "chunk-length"
		}
		typ := string(raw[off+4 : off+8])
		chunks = append(chunks, pngChunk{typ: typ, data: raw[off+8 : off+8+int(n)]})
		off += 12 + int(n)
		if typ == "IEND" {
			if off != len(raw) {
				return nil, "trailing-data"
			}
			return chunks, ""
		}
	}
}

// refusePicture answers a refused picture upload 400 and logs one line: the kind, the account and the reason. It never
// logs the bytes or a header value.
func refusePicture(w http.ResponseWriter, kind mediaKind, aid, reason string) {
	log.Printf("cherry: picture upload refused kind=%s aid=%s reason=%s", kindName(kind), aid, reason)
	writeDiaryMediaJSON(w, http.StatusBadRequest, diaryMediaBadRequestBody)
}
