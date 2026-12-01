package web

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"cherry/internal/assets"
)

func stringTable(t *testing.T, rows map[int64]string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.ast")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE localString (local TEXT(1024), stridx INTEGER UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	for id, s := range rows {
		if _, err := db.Exec(`INSERT INTO localString VALUES (?, ?)`, s, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMergeStringTable(t *testing.T) {
	en := stringTable(t, map[int64]string{1: "Profile", 2: "Closet", 3: "Shop %d", 4: "%s, welcome home.", 5: "%d%% off %s"})
	tw := stringTable(t, map[int64]string{1: "個人檔案", 3: "", 4: "親愛的%s，為了%s", 5: "優惠%d%%", 99: "只在開機表"})
	b, n, err := mergeStringTable(en, tw, map[int64]string{1: "不該出現", 2: "衣櫥", 4: "歡迎回家，%s", 50: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("changed %d rows, want 4", n)
	}
	p := filepath.Join(t.TempDir(), "m.ast")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readStringTable(p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1: "個人檔案", 2: "衣櫥", 3: "Shop %d", 4: "歡迎回家，%s", 5: "優惠%d%%"}
	if len(got) != len(want) {
		t.Fatalf("rows %v", got)
	}
	for id, s := range want {
		if got[id] != s {
			t.Errorf("stridx %d = %q, want %q", id, got[id], s)
		}
	}
	if _, _, err := mergeStringTable(en, stringTable(t, map[int64]string{50: "x"}), nil); err == nil {
		t.Fatal("a table with no shared ids must fail")
	}
}

func TestSafeFormat(t *testing.T) {
	for _, c := range []struct {
		orig, tr string
		ok       bool
	}{
		{"Shop %d", "商店%d", true},
		{"%s, welcome", "親愛的%s", true},
		{"%s, welcome", "親愛的%s，%s", false},
		{"%d of %s", "%s的%d", false},
		{"%d%% off %s", "優惠%d%%", true},
		{"10% off %s Gems", "優惠10%", true},
		{"50% off", "5折", true},
		{"Hello", "你好%s", false},
	} {
		if got := safeFormat(c.orig, c.tr); got != c.ok {
			t.Errorf("safeFormat(%q, %q) = %v, want %v", c.orig, c.tr, got, c.ok)
		}
	}
}

// TestTableLangCodes: the asset store refuses a code the patcher does not use, and one refused code turns off every table.
func TestTableLangCodes(t *testing.T) {
	tables := map[string]map[string][]byte{}
	for _, l := range tableLangs {
		for _, code := range l.codes {
			tables[code] = map[string][]byte{"arts_strings.ast": []byte("x")}
		}
	}
	if err := assets.NewLocal(nil).SetTxLanguages(tables); err != nil {
		t.Fatal(err)
	}
}

func TestStringsFiles(t *testing.T) {
	for _, l := range tableLangs {
		if _, err := parseStringsFile(l.raw); err != nil {
			t.Fatalf("data/strings_%s.json: %v", l.dir, err)
		}
	}
	if _, err := parseStringsFile([]byte(`{"origin":"mixed","note":"x","strings":{}}`)); err == nil {
		t.Fatal("origin mixed accepted")
	}
	if _, err := parseStringsFile([]byte(`{"origin":"cherry","note":"x","strings":{"abc":"x"}}`)); err == nil {
		t.Fatal("a bad stridx accepted")
	}
}
