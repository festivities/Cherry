package assets

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cherry/internal/config"
)

func writeBucketFile(t *testing.T, root, key string, body []byte) Entry {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(body)
	return Entry{Size: int64(len(body)), MD5: strings.ToUpper(hex.EncodeToString(sum[:]))}
}

func writeBucketJSON(t *testing.T, root, key string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	writeBucketFile(t, root, key, b)
}

func TestStaticGzipEligibleExtensionsOnly(t *testing.T) {
	prev := config.Current()
	t.Cleanup(func() { config.Activate(prev) })
	config.Activate(config.Config{AssetsGzipOff: false})

	bucket := t.TempDir()
	plist := []byte(strings.Repeat("<key>alpha</key><string>value</string>\n", 80))
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("ABCD", 400))

	pe := writeBucketFile(t, bucket, "static/ui/sample.plist", plist)
	pe.Path = "sample.plist"
	ge := writeBucketFile(t, bucket, "static/ui/sample.png", png)
	ge.Path = "sample.png"

	for _, cat := range Categories {
		var entries []Entry
		if cat == "ui" {
			entries = []Entry{pe, ge}
		}
		writeBucketJSON(t, bucket, ManifestKey(cat+".json"), Manifest{Cat: cat, Version: Version(entries), Entries: entries})
	}
	writeBucketJSON(t, bucket, ManifestKey("packs.json"), PackManifest{})

	s := New(Config{Dir: bucket}, t.TempDir())

	// Eligible .plist with Accept-Encoding: gzip -> compressed with exact Content-Length, inflates byte-identically.
	req := httptest.NewRequest(http.MethodGet, "/arts_ui_en_00001/sample.plist", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	if !s.ServeRoute(rec, req) {
		t.Fatal("ServeRoute did not serve sample.plist")
	}
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("plist status=%d enc=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") || !strings.Contains(got, "no-transform") {
		t.Fatalf("Cache-Control = %q", got)
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length=%q body=%d", rec.Header().Get("Content-Length"), rec.Body.Len())
	}
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	gotRaw, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !bytes.Equal(gotRaw, plist) {
		t.Fatalf("inflated plist mismatch (%v)", err)
	}

	// Binary .png with Accept-Encoding: gzip -> NEVER gzipped.
	reqPNG := httptest.NewRequest(http.MethodGet, "/arts_ui_en_00001/sample.png", nil)
	reqPNG.Header.Set("Accept-Encoding", "gzip")
	recPNG := httptest.NewRecorder()
	if !s.ServeRoute(recPNG, reqPNG) || recPNG.Code != http.StatusOK {
		t.Fatalf("png status=%d", recPNG.Code)
	}
	if enc := recPNG.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("png was gzipped: %q", enc)
	}
	if !bytes.Equal(recPNG.Body.Bytes(), png) {
		t.Fatal("png bytes altered")
	}

	// Kill switch assets.gzip=false -> serves .plist uncompressed.
	config.Activate(config.Config{AssetsGzipOff: true})
	recOff := httptest.NewRecorder()
	if !s.ServeRoute(recOff, req) || recOff.Code != http.StatusOK {
		t.Fatalf("plist gzip off status=%d", recOff.Code)
	}
	if enc := recOff.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("plist gzipped when assets.gzip=false: %q", enc)
	}
	if !bytes.Equal(recOff.Body.Bytes(), plist) {
		t.Fatal("uncompressed plist mismatch")
	}
}

func TestSetListedPacksAndJunkTrim(t *testing.T) {
	bucket := t.TempDir()
	marble := []byte("<plist>same</plist>")
	me := writeBucketFile(t, bucket, "static/ui/MarbleChallengePopup.plist", marble)
	me.Path = "MarbleChallengePopup.plist"
	de := writeBucketFile(t, bucket, "static/ui/UIImage_hd/desktop.ini", []byte("[.ShellClassInfo]"))
	de.Path = "UIImage_hd/desktop.ini"
	ce := writeBucketFile(t, bucket, "static/ui/checker.ini", []byte("1"))
	ce.Path = "checker.ini"
	re := writeBucketFile(t, bucket, "static/ui/UIImage_hd/square_disney_21_easter_change_bg.png.r47909", []byte("svn"))
	re.Path = "UIImage_hd/square_disney_21_easter_change_bg.png.r47909"
	sube := writeBucketFile(t, bucket, "static/subui/MarbleChallengePopup.plist", marble)
	sube.Path = "MarbleChallengePopup.plist"
	ae := writeBucketFile(t, bucket, "static/animation/a.png", []byte("a"))
	ae.Path = "a.png"

	pKeep := writeBucketFile(t, bucket, "static/world/2202250100.mworldpack", []byte("world-keep"))
	pDrop := writeBucketFile(t, bucket, "static/garden/1910241711.mworldpack", []byte("garden-drop"))

	mans := map[string][]Entry{
		"animation": {ae},
		"ui":        {me, de, ce, re},
		"subui":     {sube},
		"sound":     nil,
		"tx":        nil,
	}
	for _, cat := range Categories {
		writeBucketJSON(t, bucket, ManifestKey(cat+".json"), Manifest{Cat: cat, Version: Version(mans[cat]), Entries: mans[cat]})
	}
	writeBucketJSON(t, bucket, ManifestKey("packs.json"), PackManifest{Entries: []PackEntry{
		{Dir: "world", Name: "2202250100.mworldpack", Size: pKeep.Size, MD5: pKeep.MD5},
		{Dir: "garden", Name: "1910241711.mworldpack", Size: pDrop.Size, MD5: pDrop.MD5},
	}})

	s := New(Config{Dir: bucket}, t.TempDir())
	s.SetListedPacks(map[string]bool{"world/2202250100.mworldpack": true})

	// checkresource2 sets subui=0 because its sole entry duplicated ui, and carries Cache-Control: no-store.
	recChk := httptest.NewRecorder()
	s.WriteCheckResource2(recChk)
	if recChk.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("checkresource2 Cache-Control = %q", recChk.Header().Get("Cache-Control"))
	}
	if !strings.Contains(recChk.Body.String(), `"subui":"0"`) {
		t.Fatalf("expected deduplicated subui to be 0, got %s", recChk.Body.String())
	}

	// ui list omits junk entries while keeping MarbleChallengePopup.plist.
	recUI := httptest.NewRecorder()
	if !s.ServeRoute(recUI, httptest.NewRequest(http.MethodGet, "/arts_ui_ini_00001/update_en.ini", nil)) {
		t.Fatal("ui ini not served")
	}
	if recUI.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("ini Cache-Control = %q", recUI.Header().Get("Cache-Control"))
	}
	uiBody := recUI.Body.String()
	if !strings.Contains(uiBody, "MarbleChallengePopup.plist") || strings.Contains(uiBody, "desktop.ini") ||
		strings.Contains(uiBody, "checker.ini") || strings.Contains(uiBody, ".r47909") {
		t.Fatalf("unexpected ui list: %s", uiBody)
	}

	// animation list includes only referenced pack, yet unreferenced pack remains servable directly from the bucket.
	recAnim := httptest.NewRecorder()
	if !s.ServeRoute(recAnim, httptest.NewRequest(http.MethodGet, "/arts_animation_ini_00001/update_en.ini", nil)) {
		t.Fatal("anim ini not served")
	}
	animBody := recAnim.Body.String()
	if !strings.Contains(animBody, "2202250100.mworldpack") || strings.Contains(animBody, "1910241711.mworldpack") {
		t.Fatalf("unexpected animation list: %s", animBody)
	}
	recPack := httptest.NewRecorder()
	if !s.ServeRoute(recPack, httptest.NewRequest(http.MethodGet, "/garden/1910241711.mworldpack", nil)) || recPack.Body.String() != "garden-drop" {
		t.Fatalf("unreferenced pack not servable: status=%d body=%q", recPack.Code, recPack.Body.String())
	}
}
