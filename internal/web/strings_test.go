package web

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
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
	b, n, err := mergeStringTable(en, tw)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("changed %d rows, want 2", n)
	}
	p := filepath.Join(t.TempDir(), "m.ast")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readStringTable(p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1: "個人檔案", 2: "Closet", 3: "Shop %d", 4: "%s, welcome home.", 5: "優惠%d%%"}
	if len(got) != len(want) {
		t.Fatalf("rows %v", got)
	}
	for id, s := range want {
		if got[id] != s {
			t.Errorf("stridx %d = %q, want %q", id, got[id], s)
		}
	}
	if _, _, err := mergeStringTable(en, stringTable(t, map[int64]string{50: "x"})); err == nil {
		t.Fatal("a table with no shared ids must fail")
	}
}
