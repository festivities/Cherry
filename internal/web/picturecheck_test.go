package web

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// obsBoundary is the multipart boundary every genuine picture upload names (OBSOBS_<digits>).
const obsBoundary = "OBSOBS_1760000000123"

// testChunk is one PNG chunk: length, type, data and the CRC of type and data.
func testChunk(typ string, data []byte) []byte {
	out := make([]byte, 8, 12+len(data))
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], typ)
	out = append(out, data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

// testPicture is a hand-built 8-bit RGBA PNG. family 'A' is the Android (libpng) layout: zlib default level, IDAT chunks of
// 8192 bytes, row filters 0 and 2 alternating. family 'B' is the Apple (ImageIO) layout: sRGB, eXIf, pHYs (when phys), iDOT,
// zlib fastest, three IDAT chunks of uneven size, filter 0 on every row. The other fields make the refusal fixtures.
type testPicture struct {
	w, h   int
	family byte             // 'A' (default) or 'B'
	phys   bool             // family B: include pHYs
	single bool             // one IDAT chunk holding the whole stream
	level  int              // zlib level; 0 means the family's own
	filter func(y int) byte // row filter byte; nil means the family's own
	pix    func(x, y int) [4]byte
}

func (p testPicture) encode(t *testing.T) []byte {
	t.Helper()
	family := p.family
	if family == 0 {
		family = 'A'
	}
	level := p.level
	if level == 0 {
		level = zlib.DefaultCompression
		if family == 'B' {
			level = zlib.BestSpeed
		}
	}
	filter := p.filter
	if filter == nil {
		filter = func(y int) byte {
			if family == 'A' && y%2 == 1 {
				return 2
			}
			return 0
		}
	}
	var raw []byte
	prev := make([]byte, 4*p.w)
	for y := 0; y < p.h; y++ {
		cur := make([]byte, 4*p.w)
		for x := 0; x < p.w; x++ {
			px := p.pix(x, y)
			copy(cur[4*x:], px[:])
		}
		f := filter(y)
		raw = append(raw, f)
		for i, v := range cur {
			if f == 2 {
				v -= prev[i]
			}
			raw = append(raw, v)
		}
		prev = cur
	}
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, level)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(p.w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(p.h))
	ihdr[8], ihdr[9] = 8, 6
	out := append([]byte(nil), pngSignature...)
	out = append(out, testChunk("IHDR", ihdr)...)
	if family == 'B' {
		out = append(out, testChunk("sRGB", []byte{0})...)
		out = append(out, testChunk("eXIf", []byte("MM\x00*\x00\x00\x00\x08"))...)
		if p.phys {
			out = append(out, testChunk("pHYs", []byte{0, 0, 0x0b, 0x13, 0, 0, 0x0b, 0x13, 1})...)
		}
		out = append(out, testChunk("iDOT", []byte{0, 0, 0, 12, 0, 0, 0, 1, 0, 0, 0, 0})...)
	}
	data := z.Bytes()
	var pieces [][]byte
	switch {
	case p.single:
		pieces = [][]byte{data}
	case family == 'A':
		for rest := data; len(rest) > 0; {
			n := min(len(rest), 8192)
			pieces = append(pieces, rest[:n])
			rest = rest[n:]
		}
	default:
		third := len(data) / 3
		pieces = [][]byte{data[:third], data[third : 2*third], data[2*third:]}
	}
	for _, piece := range pieces {
		out = append(out, testChunk("IDAT", piece)...)
	}
	return append(out, testChunk("IEND", nil)...)
}

// shadePix is a varied opaque picture (the head and the room thumbnail).
func shadePix(shade uint8) func(x, y int) [4]byte {
	return func(x, y int) [4]byte { return [4]byte{shade, uint8(x), uint8(y), 255} }
}

// bodyPix is a whole body of size w: border pixels are border for the first bad of them in x+y order, white otherwise.
func bodyPix(w, bad int, border [4]byte) func(x, y int) [4]byte {
	white := [4]byte{255, 255, 255, 255}
	return func(x, y int) [4]byte {
		if x == 0 || y == 0 || x == w-1 || y == w-1 {
			if x+y < bad {
				return border
			}
			return white
		}
		return [4]byte{180, uint8(x), uint8(y), 255}
	}
}

// noisyPix is hash-like noise, which zlib cannot shrink below a few kilobytes.
func noisyPix(seed uint32) func(x, y int) [4]byte {
	return func(x, y int) [4]byte {
		s := seed + uint32(y*1000+x)*2654435761
		return [4]byte{byte(s >> 24), byte(s >> 16), byte(s >> 8), 255}
	}
}

func clientHead(t *testing.T, shade uint8) []byte {
	return testPicture{w: 150, h: 150, pix: shadePix(shade)}.encode(t)
}

func clientBody(t *testing.T, shade uint8) []byte {
	return testPicture{w: 260, h: 260, pix: bodyPix(260, 0, [4]byte{255, 255, 255, 255})}.encode(t)
}

func clientRoom(t *testing.T, shade uint8) []byte {
	return testPicture{w: 200, h: 200, pix: shadePix(shade)}.encode(t)
}

// TestClientPictureAccepts: every layout the stock client writes passes for its kind.
func TestClientPictureAccepts(t *testing.T) {
	body := bodyPix(260, 0, [4]byte{255, 255, 255, 255})
	for _, tc := range []struct {
		name string
		pic  testPicture
		kind mediaKind
	}{
		{"A head 150", testPicture{w: 150, h: 150, pix: shadePix(3)}, mediaProfile},
		{"A noisy head in 8192-byte IDATs", testPicture{w: 150, h: 150, pix: noisyPix(9)}, mediaProfile},
		{"A body 260 white border", testPicture{w: 260, h: 260, pix: body}, mediaProfile},
		{"B body 260 with pHYs", testPicture{w: 260, h: 260, family: 'B', phys: true, pix: body}, mediaProfile},
		{"B body 260 without pHYs", testPicture{w: 260, h: 260, family: 'B', pix: body}, mediaProfile},
		{"B head 150", testPicture{w: 150, h: 150, family: 'B', pix: shadePix(3)}, mediaProfile},
		{"A room 200", testPicture{w: 200, h: 200, pix: shadePix(5)}, mediaRoom},
		{"B room 200", testPicture{w: 200, h: 200, family: 'B', phys: true, pix: shadePix(5)}, mediaRoom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if reason := checkClientPicture(tc.pic.encode(t), tc.kind); reason != "" {
				t.Fatalf("refused: %s", reason)
			}
		})
	}
}

// TestClientPictureRefuses: each fixture is refused with the reason its prefix names. The Go encoder rows show what the
// standard library writes: it fails the shape rule (opaque RGBA becomes RGB) and, with alpha, the family rule.
func TestClientPictureRefuses(t *testing.T) {
	body := bodyPix(260, 0, [4]byte{255, 255, 255, 255})
	valid := testPicture{w: 150, h: 150, pix: shadePix(3)}.encode(t)
	flip := func(b []byte, at int, v byte) []byte {
		c := bytes.Clone(b)
		c[at] = v
		return c
	}
	grey := [4]byte{128, 128, 128, 255}
	opaque := image.NewNRGBA(image.Rect(0, 0, 150, 150))
	withAlpha := image.NewNRGBA(image.Rect(0, 0, 150, 150))
	for y := 0; y < 150; y++ {
		for x := 0; x < 150; x++ {
			c := color.NRGBA{uint8(x), uint8(y), 9, 255}
			opaque.SetNRGBA(x, y, c)
			withAlpha.SetNRGBA(x, y, c)
		}
	}
	withAlpha.SetNRGBA(75, 75, color.NRGBA{1, 2, 3, 254})
	var goOpaque, goAlpha, jpg bytes.Buffer
	if err := png.Encode(&goOpaque, opaque); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&goAlpha, withAlpha); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpg, opaque, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		raw        []byte
		kind       mediaKind
	}{
		{"jpeg", "not-png", jpg.Bytes(), mediaProfile},
		{"go png encoder, opaque", "shape 150x150 c2", goOpaque.Bytes(), mediaProfile},
		{"wrong size", "shape 151x150", testPicture{w: 151, h: 150, pix: shadePix(3)}.encode(t), mediaProfile},
		{"head as room thumbnail", "shape 150x150", valid, mediaRoom},
		{"colour type 2", "shape 150x150 c2", flip(valid, 25, 2), mediaProfile},
		{"interlaced", "shape 150x150 c6 d8 i1", flip(valid, 28, 1), mediaProfile},
		{"single oversized IDAT (the cat)", "encoder idat-size", testPicture{w: 150, h: 150, single: true, pix: noisyPix(7)}.encode(t), mediaProfile},
		{"extra tEXt chunk", "encoder chunk-order", spliceChunk(valid, 33, testChunk("tEXt", []byte("Comment\x00x"))), mediaProfile},
		{"trailing bytes after IEND", "trailing-data", append(bytes.Clone(valid), 0), mediaProfile},
		{"transparent corner", "corners", testPicture{w: 150, h: 150, pix: func(x, y int) [4]byte {
			p := shadePix(3)(x, y)
			if x == 0 && y == 0 {
				p[3] = 0
			}
			return p
		}}.encode(t), mediaProfile},
		{"body with grey border", "border 0.00", testPicture{w: 260, h: 260, pix: bodyPix(260, 260*4, grey)}.encode(t), mediaProfile},
		{"body with 20% non-white border", "border 0.80", testPicture{w: 260, h: 260, pix: bodyPix(260, 104, grey)}.encode(t), mediaProfile},
		{"family B with a non-zero filter", "encoder filter", testPicture{w: 150, h: 150, family: 'B', filter: func(y int) byte {
			if y == 1 {
				return 2
			}
			return 0
		}, pix: shadePix(3)}.encode(t), mediaProfile},
		{"family A with filter 5", "encoder filter", testPicture{w: 150, h: 150, filter: func(y int) byte {
			if y == 3 {
				return 5
			}
			return 0
		}, pix: shadePix(3)}.encode(t), mediaProfile},
		{"family A with BestSpeed zlib header", "encoder zlib", testPicture{w: 150, h: 150, level: 1, pix: shadePix(3)}.encode(t), mediaProfile},
		{"family B with default zlib header", "encoder zlib", testPicture{w: 150, h: 150, family: 'B', level: zlib.DefaultCompression, pix: shadePix(3)}.encode(t), mediaProfile},
		{"IDAT length 0xffffffff", "chunk-length", flip4(valid, 33, 0xff), mediaProfile},
		{"no IEND", "truncated", valid[:len(valid)-12], mediaProfile},
		{"not a PNG", "not-png", []byte("GIF89a....................."), mediaProfile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkClientPicture(tc.raw, tc.kind)
			if !strings.HasPrefix(got, tc.want) {
				t.Fatalf("reason = %q, want prefix %q", got, tc.want)
			}
		})
	}
	// The Go encoder with an alpha pixel writes libpng's layout (zlib 78 9C, 8192-byte IDATs, no other chunks, filters
	// 0-4), so the layout rules accept it: they judge the encoder family, not who wrote the file. Opaque Go output is
	// RGB (colour type 2) and is refused above.
	if reason := checkClientPicture(goAlpha.Bytes(), mediaProfile); reason != "" {
		t.Fatalf("Go encoder with alpha refused: %s", reason)
	}
	// The 90 % border rule is a threshold: 5 % of the border non-white passes, 20 % is refused.
	if reason := checkClientPicture(testPicture{w: 260, h: 260, pix: bodyPix(260, 26, grey)}.encode(t), mediaProfile); reason != "" {
		t.Fatalf("body with 5%% non-white border refused: %s", reason)
	}
	if reason := checkClientPicture(testPicture{w: 260, h: 260, pix: body}.encode(t), mediaRoom); !strings.HasPrefix(reason, "shape 260x260") {
		t.Fatalf("body sent as a room thumbnail = %q", reason)
	}
}

// spliceChunk returns b with chunk inserted at offset at.
func spliceChunk(b []byte, at int, chunk []byte) []byte {
	out := append([]byte(nil), b[:at]...)
	out = append(out, chunk...)
	return append(out, b[at:]...)
}

// flip4 returns b with the four bytes at offset at set to v (a chunk length).
func flip4(b []byte, at int, v byte) []byte {
	c := bytes.Clone(b)
	copy(c[at:at+4], []byte{v, v, v, v})
	return c
}

// TestClientPictureSurvivesHostileBytes: every prefix of a valid picture is refused, and random damage never panics.
func TestClientPictureSurvivesHostileBytes(t *testing.T) {
	valid := testPicture{w: 260, h: 260, pix: bodyPix(260, 0, [4]byte{255, 255, 255, 255})}.encode(t)
	for i := 0; i < len(valid); i++ {
		if checkClientPicture(valid[:i], mediaProfile) == "" {
			t.Fatalf("a %d-byte prefix passed", i)
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for n := 0; n < 1500; n++ {
		b := bytes.Clone(valid)
		for k := 0; k < 1+rng.IntN(4); k++ {
			b[rng.IntN(len(b))] = byte(rng.UintN(256))
		}
		_ = checkClientPicture(b, mediaProfile)
	}
}

// TestClientRequestMarks: the User-Agent and X-Requested-With of every genuine request, and the OBSOBS_ boundary of an upload.
func TestClientRequestMarks(t *testing.T) {
	req := func(ua, xrw, contentType string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/lineplay/pr/upload.nhn", nil)
		if ua != "" {
			r.Header.Set("User-Agent", ua)
		}
		if xrw != "" {
			r.Header.Set("X-Requested-With", xrw)
		}
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		return r
	}
	const obs = "multipart/form-data; boundary=OBSOBS_1760000000123"
	const hexBoundary = "multipart/form-data; boundary=5f3a9c2e7d"
	for _, tc := range []struct {
		name   string
		r      *http.Request
		marks  bool
		upload bool
	}{
		{"android", req("androidapp.lineplay/10.1.0.0", "LineplayMobileClient", obs), true, true},
		{"iphone", req("iphoneapp.lineplay/10.1.0.0", "LineplayMobileClient", obs), true, true},
		{"python client", req("Python-urllib/3.10", "LineplayMobileClient", obs), false, false},
		{"no X-Requested-With", req("androidapp.lineplay/10.1.0.0", "", obs), false, false},
		{"other X-Requested-With", req("androidapp.lineplay/10.1.0.0", "curl", obs), false, false},
		{"hex boundary", req("androidapp.lineplay/10.1.0.0", "LineplayMobileClient", hexBoundary), true, false},
		{"no Content-Type", req("androidapp.lineplay/10.1.0.0", "LineplayMobileClient", ""), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clientRequestOK(tc.r); got != tc.marks {
				t.Fatalf("clientRequestOK = %t, want %t", got, tc.marks)
			}
			if got := clientUploadOK(tc.r); got != tc.upload {
				t.Fatalf("clientUploadOK = %t, want %t", got, tc.upload)
			}
		})
	}
}

// pictureRequest is a picture upload as the stock client sends it: the params part and the picture as filedata, under
// boundary, with the client's marks. The caller sets the AV_AUTH credential.
func pictureRequest(t *testing.T, path, boundary string, params, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.SetBoundary(boundary); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("params", string(params)); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile("filedata", "picture.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	setClientMarks(req)
	return req
}

// setClientMarks sets the User-Agent and X-Requested-With the stock client sends.
func setClientMarks(r *http.Request) {
	r.Header.Set("User-Agent", "androidapp.lineplay/10.1.0.0")
	r.Header.Set("X-Requested-With", "LineplayMobileClient")
}

// clientSave is the profile save as the client sends it: its marks and the AV_AUTH cookie.
func clientSave(t *testing.T, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v4/avatar/profile/image", strings.NewReader(body))
	req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	setClientMarks(req)
	rec := httptest.NewRecorder()
	NewMux().ServeHTTP(rec, req)
	return rec
}

// serveAs sends req through the mux with the AV_AUTH cookie of token.
func serveAs(req *http.Request, token string) *httptest.ResponseRecorder {
	req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	rec := httptest.NewRecorder()
	NewMux().ServeHTTP(rec, req)
	return rec
}

// TestPictureUploadNeedsTheClientMarks: a profile or room upload without the client's marks, or under a boundary that is not
// OBSOBS_, is refused 400 with one log line each and stores nothing; the same upload with the marks is stored.
func TestPictureUploadNeedsTheClientMarks(t *testing.T) {
	testutil.UseDatabase(t)
	t.Setenv("LocalAppData", t.TempDir()) // UserCacheDir on Windows
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	installSocialTestAccounts(t, map[string]*store.Account{"mtok": {Aid: "9641", Name: "Marks"}})
	const ctime = "1760000000"
	const oid = "9641_" + ctime
	params := diaryParamsJSON(t, "9641", ctime, oid)
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	const profile = "/lineplay/pr/upload.nhn"
	noMarks := pictureRequest(t, profile, obsBoundary, params, clientHead(t, 21))
	noMarks.Header.Del("User-Agent")
	noMarks.Header.Del("X-Requested-With")
	python := pictureRequest(t, profile, obsBoundary, params, clientHead(t, 21))
	python.Header.Set("User-Agent", "Python-urllib/3.10")
	python.Header.Del("X-Requested-With")
	hexBoundary := pictureRequest(t, profile, "5f3a9c2e7d", params, clientHead(t, 21))
	roomNoMarks := pictureRequest(t, "/lineplay/r/upload.nhn", obsBoundary, params, clientRoom(t, 21))
	roomNoMarks.Header.Del("User-Agent")
	roomNoMarks.Header.Del("X-Requested-With")
	refused := []*http.Request{noMarks, python, hexBoundary, roomNoMarks}
	for _, req := range refused {
		if rec := serveAs(req, "mtok"); rec.Code != http.StatusBadRequest || rec.Body.String() != diaryMediaBadRequestBody {
			t.Fatalf("refused upload = %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := strings.Count(logs.String(), "cherry: picture upload refused kind="); n != len(refused) {
		t.Fatalf("%d refusals logged, want %d: %s", n, len(refused), logs.String())
	}
	if !strings.Contains(logs.String(), "cherry: picture upload refused kind=profile aid=9641 reason=request\n") {
		t.Fatalf("log lines = %s", logs.String())
	}
	if _, found, _ := store.MediaRowByFile(store.MediaFileName("9641", ctime, oid)); found {
		t.Fatal("a refused upload stored its picture")
	}
	if rec := serveAs(pictureRequest(t, profile, obsBoundary, params, clientHead(t, 21)), "mtok"); rec.Code != http.StatusOK {
		t.Fatalf("genuine upload = %d %s", rec.Code, rec.Body.String())
	}
	if row, found, _ := store.MediaRowByFile(store.MediaFileName("9641", ctime, oid)); !found || row.Kind != store.MediaProfile || row.Owner != "9641" {
		t.Fatalf("genuine head row = %+v found=%t", row, found)
	}
}

// TestProfileSaveNeedsEveryPath: a profile save needs the client's marks, all three paths, and a head this account uploaded
// and the server stored. A whole-body path that was never stored is accepted: a same-second body upload is dropped by design.
func TestProfileSaveNeedsEveryPath(t *testing.T) {
	testutil.UseDatabase(t)
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	acc := &store.Account{Aid: "9642", Name: "Save"}
	installSocialTestAccounts(t, map[string]*store.Account{"stok": acc})
	const ctime = "1760000100"
	const path = "/lineplay/pr/9642_" + ctime
	const body = "/lineplay/pr/9642_1760000101" // never uploaded
	params := diaryParamsJSON(t, "9642", ctime, "9642_"+ctime)
	if rec := serveAs(pictureRequest(t, "/lineplay/pr/upload.nhn", obsBoundary, params, clientHead(t, 22)), "stok"); rec.Code != http.StatusOK {
		t.Fatalf("head upload = %d %s", rec.Code, rec.Body.String())
	}
	full := `{"imageUrl":"` + path + `","wbImageUrl":"` + body + `","bgUrl":"profilebg/12.jpg"}`
	noMarks := httptest.NewRequest(http.MethodPost, "/v4/avatar/profile/image", strings.NewReader(full))
	noMarks.Header.Set("Cookie", `AV_AUTH="stok"`)
	noRec := httptest.NewRecorder()
	NewMux().ServeHTTP(noRec, noMarks)
	if noRec.Code != http.StatusBadRequest {
		t.Fatalf("save without the client marks = %d, want 400", noRec.Code)
	}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"no wbImageUrl", `{"imageUrl":"` + path + `","bgUrl":"profilebg/12.jpg"}`, 400},
		{"no bgUrl", `{"imageUrl":"` + path + `","wbImageUrl":"` + body + `"}`, 400},
		{"head never uploaded", `{"imageUrl":"/lineplay/pr/9642_1760000999","wbImageUrl":"` + body + `","bgUrl":"profilebg/12.jpg"}`, 400},
		{"another account's body", `{"imageUrl":"` + path + `","wbImageUrl":"/lineplay/pr/9643_1760000101","bgUrl":"profilebg/12.jpg"}`, 400},
		{"body not stored is accepted", full, 200},
	} {
		if rec := clientSave(t, "stok", tc.body); rec.Code != tc.want {
			t.Fatalf("%s = %d %s, want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if acc.ProfileImage.Image != path || acc.ProfileImage.WholeBody != body {
		t.Fatalf("profile not stored: %+v", acc.ProfileImage)
	}
}

// TestPictureFlowGenuine is the client's whole flow: the head, the whole body in its own second, the save with all three
// paths, and a My Room thumbnail with the AV_AUTH header. Each picture comes back byte for byte.
func TestPictureFlowGenuine(t *testing.T) {
	testutil.UseDatabase(t)
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	acc := &store.Account{Aid: "9644", Name: "Flow"}
	installSocialTestAccounts(t, map[string]*store.Account{"gtok": acc})
	const headCT, bodyCT, roomCT = "1760000200", "1760000201", "1760000202"
	headPic, bodyPic := clientHead(t, 30), clientBody(t, 30)
	for ctime, pic := range map[string][]byte{headCT: headPic, bodyCT: bodyPic} {
		oid := "9644_" + ctime
		if rec := serveAs(pictureRequest(t, "/lineplay/pr/upload.nhn", obsBoundary, diaryParamsJSON(t, "9644", ctime, oid), pic), "gtok"); rec.Code != http.StatusOK {
			t.Fatalf("upload %s = %d %s", oid, rec.Code, rec.Body.String())
		}
	}
	pathHead, pathBody := "/lineplay/pr/9644_"+headCT, "/lineplay/pr/9644_"+bodyCT
	save := clientSave(t, "gtok", `{"imageUrl":"`+pathHead+`","wbImageUrl":"`+pathBody+`","bgUrl":"profilebg/12.jpg"}`)
	if save.Code != http.StatusOK || save.Body.String() != `{"result":true}` {
		t.Fatalf("save = %d %s", save.Code, save.Body.String())
	}
	if acc.ProfileImage.Image != pathHead || acc.ProfileImage.WholeBody != pathBody {
		t.Fatalf("profile not stored: %+v", acc.ProfileImage)
	}
	for path, want := range map[string][]byte{pathHead: headPic, pathBody: bodyPic} {
		if g := decorReq(t, "", http.MethodGet, path, ""); g.Code != http.StatusOK || !bytes.Equal(g.Body.Bytes(), want) {
			t.Fatalf("GET %s = %d", path, g.Code)
		}
	}
	room := pictureRequest(t, "/lineplay/r/upload.nhn", obsBoundary, diaryParamsJSON(t, "9644", roomCT, "9644_"+roomCT), clientRoom(t, 30))
	room.Header.Set("AV_AUTH", "gtok")
	rec := httptest.NewRecorder()
	NewMux().ServeHTTP(rec, room)
	if rec.Code != http.StatusOK || rec.Body.String() != "x-obs-oid: 9644_"+roomCT+"\r\n" {
		t.Fatalf("room thumbnail = %d %s", rec.Code, rec.Body.String())
	}
}
