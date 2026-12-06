package assets

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func txVersion(t *testing.T, s *Store) int {
	t.Helper()
	body := s.state.Load().check
	i := strings.Index(body, `"tx":"`) + len(`"tx":"`)
	v, err := strconv.Atoi(body[i : i+strings.IndexByte(body[i:], '"')])
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func txStore(t *testing.T, enBytes []byte) *Store {
	t.Helper()
	dir := t.TempDir()
	txPath := filepath.Join(dir, "static", "tx", "arts_strings.ast")
	if err := os.MkdirAll(filepath.Dir(txPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txPath, enBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	mans := make([]*Manifest, len(Categories))
	for i, cat := range Categories {
		if cat == "tx" {
			entries := []Entry{{Path: "arts_strings.ast", Size: int64(len(enBytes)), MD5: md5Upper(enBytes)}}
			mans[i] = &Manifest{Cat: cat, Version: Version(entries), Entries: entries}
		} else {
			mans[i] = &Manifest{Cat: cat}
		}
	}
	s := New(Config{Dir: dir}, t.TempDir())
	s.loadMu.Lock()
	s.state.Store(s.buildState(mans, &PackManifest{}))
	s.loadMu.Unlock()
	return s
}

func TestTxLangOverlay(t *testing.T) {
	// Even with egress on for .ast, Cherry-made merged tw bytes must be served directly, never redirected.
	if err := loadEgressJSON(t, `{"enabled": true, "base": "`+testBase+`", "status": 302, "extensions": [".ast"]}`); err != nil {
		t.Fatal(err)
	}
	enBytes := bytes.Repeat([]byte("en-original-"), 80)
	twBytes := bytes.Repeat([]byte("tw-merged-table-"), 80)
	s := txStore(t, enBytes)
	v0 := txVersion(t, s)

	if err := s.SetTxLang("xx", twBytes); err == nil {
		t.Fatal("unsupported language accepted")
	}
	if err := s.SetTxLang("tw", twBytes); err != nil {
		t.Fatal(err)
	}
	v1 := txVersion(t, s)
	if v1 == v0 {
		t.Fatalf("tx version did not change after SetTxLang: v0=%d v1=%d", v0, v1)
	}

	// update_en.ini still advertises the unmodified English MD5; update_tw.ini advertises the merged MD5.
	enIni := overlayGet(s, "/arts_tx_ini_"+strconv.Itoa(v1)+"/update_en.ini")
	if enIni.Code != http.StatusOK || !strings.Contains(enIni.Body.String(), md5Upper(enBytes)) || strings.Contains(enIni.Body.String(), md5Upper(twBytes)) {
		t.Fatalf("update_en.ini = %d %q", enIni.Code, enIni.Body.String())
	}
	twIni := overlayGet(s, "/arts_tx_ini_"+strconv.Itoa(v1)+"/update_tw.ini")
	if twIni.Code != http.StatusOK || !strings.Contains(twIni.Body.String(), md5Upper(twBytes)) || !strings.Contains(twIni.Body.String(), "size="+strconv.Itoa(len(twBytes))) {
		t.Fatalf("update_tw.ini = %d %q", twIni.Code, twIni.Body.String())
	}

	// /arts_tx_tw_<v>/arts_strings.ast serves merged bytes directly (immutable Cache-Control, never 302).
	twRec := overlayGet(s, "/arts_tx_tw_"+strconv.Itoa(v1)+"/arts_strings.ast")
	if twRec.Code != http.StatusOK || !bytes.Equal(twRec.Body.Bytes(), twBytes) {
		t.Fatalf("tw ast = %d len=%d, want 200 len=%d", twRec.Code, twRec.Body.Len(), len(twBytes))
	}
	if cc := twRec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("tw ast Cache-Control = %q, want immutable", cc)
	}

	// Gzip works with exact Content-Length when Accept-Encoding: gzip is sent.
	gzReq := httptest.NewRequest(http.MethodGet, "/arts_tx_tw_"+strconv.Itoa(v1)+"/arts_strings.ast", nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzRec := httptest.NewRecorder()
	if !s.ServeRoute(gzRec, gzReq) || gzRec.Code != http.StatusOK || gzRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("tw ast gzip = %d ce=%q", gzRec.Code, gzRec.Header().Get("Content-Encoding"))
	}
	if cl := gzRec.Header().Get("Content-Length"); cl != strconv.Itoa(gzRec.Body.Len()) {
		t.Fatalf("tw ast gzip Content-Length = %q, want %d", cl, gzRec.Body.Len())
	}
	zr, err := gzip.NewReader(bytes.NewReader(gzRec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !bytes.Equal(got, twBytes) {
		t.Fatalf("tw ast gzipped payload mismatch: err=%v len=%d", err, len(got))
	}

	// Non-tw languages still route to static/tx/arts_strings.ast (302 because egress is on in this test).
	enRec := overlayGet(s, "/arts_tx_en_"+strconv.Itoa(v1)+"/arts_strings.ast")
	if enRec.Code != http.StatusFound {
		t.Fatalf("en ast with egress on = %d, want 302 redirect to original", enRec.Code)
	}

	// Clearing restores v0 and routes tw back to the original.
	if err := s.SetTxLang("tw", nil); err != nil {
		t.Fatal(err)
	}
	if got := txVersion(t, s); got != v0 {
		t.Fatalf("after clear tx version = %d, want %d", got, v0)
	}
	if rec := overlayGet(s, "/arts_tx_tw_"+strconv.Itoa(v0)+"/arts_strings.ast"); rec.Code != http.StatusFound {
		t.Fatalf("after clear tw ast = %d, want 302", rec.Code)
	}
}
