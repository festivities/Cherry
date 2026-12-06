package web

import (
	"bytes"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"cherry/internal/assets"
	"cherry/internal/testutil"
)

func writeTestAst(t *testing.T, dir, name string, rows map[int64]string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", p+"?_pragma=journal_mode(DELETE)&_pragma=page_size(4096)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE localString ( local TEXT(1024), stridx INTEGER UNIQUE )`); err != nil {
		t.Fatal(err)
	}
	for id, txt := range rows {
		if _, err := db.Exec(`INSERT INTO localString (local, stridx) VALUES (?, ?)`, txt, id); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestMergeArtsStringsSynthetic(t *testing.T) {
	dir := t.TempDir()
	enPath := writeTestAst(t, dir, "en.ast", map[int64]string{
		1:    "Hello %s!",
		2:    "Missing in tw",
		3:    "Empty in tw",
		4:    "Play %s for %d gems?",
		5:    "Reordered %s and %d",
		6:    "Tag <val_txt=1> ok",
		7:    "100%% bonus %s",
		1419: "each time.",
	})
	twPath := writeTestAst(t, dir, "tw.ast", map[int64]string{
		1:    "哈囉 %s！",
		3:    "",
		4:    "用 %s 玩 %s 嗎？",          // printf type differs (%d vs %s) -> fallback
		5:    "順序不同 %d 和 %s",          // printf order differs -> fallback
		6:    "標籤 <val_txt=2> 不同",     // value tag differs -> fallback
		7:    "100%% 獎勵 %s",           // %% ignored, %s matches -> take tw
		1419: " ",                     // lone space kept as is
		9999: "Extra row not in 10.1", // ignored (10.1 en keys only)
	})

	b1, stats, err := MergeArtsStrings(enPath, twPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 8 || stats.Translated != 3 || stats.Fallback != 5 ||
		stats.Missing != 1 || stats.Empty != 1 || stats.PrintfDiff != 2 || stats.TagDiff != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Deterministic bytes across runs.
	b2, _, err := MergeArtsStrings(enPath, twPath, dir)
	if err != nil || !bytes.Equal(b1, b2) {
		t.Fatalf("merge not deterministic: err=%v len1=%d len2=%d", err, len(b1), len(b2))
	}

	// Read back merged SQLite database and verify rows + pragmas.
	outPath := filepath.Join(dir, "merged.ast")
	if err := os.WriteFile(outPath, b1, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readAstRows(outPath)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{
		1:    "哈囉 %s！",
		2:    "Missing in tw",
		3:    "Empty in tw",
		4:    "Play %s for %d gems?",
		5:    "Reordered %s and %d",
		6:    "Tag <val_txt=1> ok",
		7:    "100%% 獎勵 %s",
		1419: " ",
	}
	if len(got) != len(want) {
		t.Fatalf("merged rows = %d, want %d", len(got), len(want))
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("row %d = %q, want %q", id, got[id], w)
		}
	}
	if _, extra := got[9999]; extra {
		t.Fatal("extra tw-only row 9999 leaked into merged table")
	}
}

func TestMergeArtsStringsArchive(t *testing.T) {
	testutil.RequireArchive(t)
	enPath, err := assets.Archive.Local(artsStringsKey)
	if err != nil {
		t.Fatal(err)
	}
	twPath, err := assets.Archive.Local(artsStringsTWKey)
	if err != nil {
		t.Fatal(err)
	}
	b, stats, err := MergeArtsStrings(enPath, twPath, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// 10.1 English has 6,575 rows; qbe tw has 584 missing + 13 printf diffs = 597 English fallbacks, 5,978 tw rows (incl. row 1419 lone space).
	if stats.Total != 6575 || stats.Missing != 584 || stats.PrintfDiff != 13 || stats.Translated != 5978 || stats.Fallback != 597 {
		t.Fatalf("archive merge stats = %+v, want total=6575 translated=5978 fallback=597 (missing=584 printf=13)", stats)
	}
	outPath := filepath.Join(t.TempDir(), "merged.ast")
	if err := os.WriteFile(outPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readAstRows(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if got[1419] != " " {
		t.Fatalf("row 1419 = %q, want lone space", got[1419])
	}
	if got[2042] != "Play %s Gacha \nfor %d gems?" {
		t.Fatalf("row 2042 = %q, want English fallback (printf mismatch)", got[2042])
	}
}

func TestMergeArtsStringsReadOnlyAndHTTPRoutes(t *testing.T) {
	dir := t.TempDir()
	enPath := writeTestAst(t, dir, "en.ast", map[int64]string{1: "Hello %s", 2: "World"})
	twPath := writeTestAst(t, dir, "tw.ast", map[int64]string{1: "你好 %s"})
	if err := os.Chmod(enPath, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(twPath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(enPath, 0o644)
		_ = os.Chmod(twPath, 0o644)
	})
	merged, stats, err := MergeArtsStrings(enPath, twPath, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 2 || stats.Translated != 1 || stats.Missing != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Verify both HTTPS (/arts_tx_tw_...) and iOS plain/HTTPS (/img/read/arts_tx_tw_...) serve the merged table.
	enBytes, err := os.ReadFile(enPath)
	if err != nil {
		t.Fatal(err)
	}
	bucket := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bucket, "static", "tx"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucket, "static", "tx", "arts_strings.ast"), enBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bucket, "cherry", "manifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	enSum := md5.Sum(enBytes)
	enMD5 := strings.ToUpper(hex.EncodeToString(enSum[:]))
	mergedSum := md5.Sum(merged)
	mergedMD5 := strings.ToUpper(hex.EncodeToString(mergedSum[:]))
	for _, cat := range assets.Categories {
		m := assets.Manifest{Cat: cat}
		if cat == "tx" {
			m.Entries = []assets.Entry{{Path: "arts_strings.ast", Size: int64(len(enBytes)), MD5: enMD5}}
		}
		m.Version = assets.Version(m.Entries)
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bucket, "cherry", "manifest", cat+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bucket, "cherry", "manifest", "packs.json"), []byte(`{"entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := assets.Archive
	s := assets.New(assets.Config{Dir: bucket}, t.TempDir())
	if err := s.SetTxLang("tw", merged); err != nil {
		t.Fatal(err)
	}
	assets.Archive = s
	t.Cleanup(func() { assets.Archive = prev })

	gameMux := NewGameMux(nil)
	plainMux := NewPlainMux()

	// Verify checkresource2.json and update_tw.ini vs update_en.ini end-to-end.
	crRec := httptest.NewRecorder()
	gameMux.ServeHTTP(crRec, httptest.NewRequest(http.MethodGet, "/notice/adr/checkresource2.json", nil))
	if crRec.Code != http.StatusOK {
		t.Fatalf("checkresource2 = %d %s", crRec.Code, crRec.Body.String())
	}
	var cr struct {
		Resource map[string]map[string]string `json:"resource"`
	}
	if err := json.Unmarshal(crRec.Body.Bytes(), &cr); err != nil || cr.Resource["1"]["tx"] == "" {
		t.Fatalf("checkresource2 body = %s (err=%v)", crRec.Body.String(), err)
	}
	txVer := cr.Resource["1"]["tx"]
	ver5 := strings.Repeat("0", max(0, 5-len(txVer))) + txVer
	for _, tc := range []struct {
		path    string
		wantMD5 string
	}{
		{"/arts_tx_ini_" + ver5 + "/update_tw.ini", mergedMD5},
		{"/arts_tx_ini_" + ver5 + "/update_en.ini", enMD5},
		{"/img/read/arts_tx_ini_" + ver5 + "/update_tw.ini", mergedMD5},
	} {
		rec := httptest.NewRecorder()
		gameMux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.wantMD5) {
			t.Fatalf("%s = %d %q, want md5 %s", tc.path, rec.Code, rec.Body.String(), tc.wantMD5)
		}
	}

	// Verify both HTTPS (/arts_tx_tw_...) and iOS plain/HTTPS (/img/read/arts_tx_tw_...) serve the merged table.
	for _, tc := range []struct {
		name string
		h    http.Handler
		path string
	}{
		{"https", gameMux, "/arts_tx_tw_" + ver5 + "/arts_strings.ast"},
		{"https-ios", gameMux, "/img/read/arts_tx_tw_" + ver5 + "/arts_strings.ast"},
		{"plain-ios", plainMux, "/img/read/arts_tx_tw_" + ver5 + "/arts_strings.ast"},
	} {
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), merged) {
			t.Fatalf("%s %s = %d len=%d, want 200 len=%d", tc.name, tc.path, rec.Code, rec.Body.Len(), len(merged))
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("%s %s Cache-Control = %q, want immutable", tc.name, tc.path, rec.Header().Get("Cache-Control"))
		}
		if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(merged)) {
			t.Fatalf("%s %s Content-Length = %q, want %d", tc.name, tc.path, cl, len(merged))
		}
	}
}
