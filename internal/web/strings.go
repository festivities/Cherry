package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"cherry/data"
	"cherry/internal/assets"
	"cherry/internal/opdata"

	_ "modernc.org/sqlite"
)

// The language string tables. After login the client reads only files/stringtable/arts_strings.ast (one language,
// localString(local, stridx)), and every archive holds only the English one, so a player who picked another game
// language saw English. The APK bundles bootstrap tables for 1,124 of the 6,575 rows in each of its languages
// (assets/string/<dir>/arts_strings_enclose.ast). Cherry's table for a language is the English table with those rows
// replaced by the APK's text and every other row by Cherry's own translation (data/strings_<dir>.json; user decisions
// 2026-11-30: translate all of it, zh-TW first, then ja, ko and th). The tables are Cherry-made, so they are built in
// memory at startup and ride in their languages' tx lists only (assets.SetTxLanguages); R2 keeps only the originals,
// and Git only Cherry's text.

// tableLang is one game language with a table: the patcher codes its clients ask lists for (update_<code>.ini;
// NaLanguage writes AppLanguage tw, jp, kr, th), the APK's string folder, and Cherry's translation file.
type tableLang struct {
	codes []string
	dir   string
	raw   []byte
}

var tableLangs = []tableLang{
	{codes: []string{"tw"}, dir: "tw", raw: data.StringsTWJSON},
	{codes: []string{"jp", "ja"}, dir: "ja", raw: data.StringsJAJSON},
	{codes: []string{"kr", "ko"}, dir: "ko", raw: data.StringsKOJSON},
	{codes: []string{"th"}, dir: "th", raw: data.StringsTHJSON},
}

// bootstrapKey is the APK's bootstrap table of a string folder, an origin original (cmd/cherry-assets origSources).
func bootstrapKey(dir string) string {
	return "static/android-10.1.0.0-2024/string/" + dir + "/arts_strings_enclose.ast"
}

// StartLanguageTables builds the language tables and hands them to the asset store (cmd/cherry). Without streaming there
// are no lists to carry them. A failure (the bucket briefly away) is retried every 30 s; until then clients get English.
func StartLanguageTables() {
	if !assets.Archive.Streaming() {
		return
	}
	err := refreshLanguageTables()
	if err == nil {
		return
	}
	log.Printf("cherry: language string tables off: %v", err)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for range t.C {
			if refreshLanguageTables() == nil {
				return
			}
		}
	}()
}

func refreshLanguageTables() error {
	en, err := assets.Archive.OriginalTx("arts_strings.ast")
	if err != nil {
		return err
	}
	tables := map[string]map[string][]byte{}
	for _, l := range tableLangs {
		merged, n, err := buildLanguageTable(en, l)
		if err != nil {
			return fmt.Errorf("%s: %w", l.dir, err)
		}
		if merged == nil {
			log.Printf("cherry: %s string table: nothing to translate with; its clients get English", l.dir)
			continue
		}
		for _, code := range l.codes {
			tables[code] = map[string][]byte{"arts_strings.ast": merged}
		}
		log.Printf("cherry: %s string table: %d rows translated", l.dir, n)
	}
	return assets.Archive.SetTxLanguages(tables)
}

func buildLanguageTable(en []byte, l tableLang) ([]byte, int, error) {
	cherry, err := parseStringsFile(l.raw)
	if err != nil {
		return nil, 0, fmt.Errorf("data/strings_%s.json: %w", l.dir, err)
	}
	official, err := assets.Archive.ReadFile(bootstrapKey(l.dir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, 0, err
	}
	if err != nil {
		official = nil
		log.Printf("cherry: %s string table: no %s in the bucket; Cherry's translations only", l.dir, bootstrapKey(l.dir))
	}
	if official == nil && len(cherry) == 0 {
		return nil, 0, nil
	}
	return mergeStringTable(en, official, cherry)
}

// mergeStringTable returns base with the text of extra and then of over (nil: none) written over its rows, and how many
// rows changed: over wins where both have a row. base and over are localString databases; ids base lacks are left out
// (the client asks only for base's ids).
func mergeStringTable(base, over []byte, extra map[int64]string) ([]byte, int, error) {
	dir, err := os.MkdirTemp("", "cherry-strings-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	basePath, overPath := filepath.Join(dir, "base.ast"), filepath.Join(dir, "over.ast")
	if err := os.WriteFile(basePath, base, 0o600); err != nil {
		return nil, 0, err
	}
	rows := map[int64][]string{}
	for id, t := range extra {
		rows[id] = []string{t}
	}
	if over != nil {
		if err := os.WriteFile(overPath, over, 0o600); err != nil {
			return nil, 0, err
		}
		official, err := readStringTable(overPath)
		if err != nil {
			return nil, 0, fmt.Errorf("bootstrap table: %w", err)
		}
		for id, t := range official {
			rows[id] = append([]string{t}, rows[id]...)
		}
	}
	db, err := sql.Open("sqlite", basePath)
	if err != nil {
		return nil, 0, err
	}
	n, err := applyStrings(db, rows)
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, 0, fmt.Errorf("string table: %w", err)
	}
	if n == 0 {
		return nil, 0, fmt.Errorf("no translated row shares a stridx with the string table")
	}
	b, err := os.ReadFile(basePath)
	return b, n, err
}

func readStringTable(p string) (map[int64]string, error) {
	db, err := sql.Open("sqlite", p+"?_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rs, err := db.Query(`SELECT stridx, local FROM localString`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[int64]string{}
	for rs.Next() {
		var id int64
		var s sql.NullString
		if err := rs.Scan(&id, &s); err != nil {
			return nil, err
		}
		if s.Valid && s.String != "" {
			out[id] = s.String
		}
	}
	return out, rs.Err()
}

// formatSpec matches a printf conversion; "%%" is matched too so that it is not read as two halves.
var formatSpec = regexp.MustCompile(`%%|%(?:\d+\$)?[-+ #0]*\d*(?:\.\d+)?(?:ll|l|h)?[diouxXeEfgGcspn@]`)

// formatCodes lists the printf conversions of s in order, without "%%".
func formatCodes(s string) []string {
	var out []string
	for _, m := range formatSpec.FindAllString(s, -1) {
		if m != "%%" {
			out = append(out, m)
		}
	}
	return out
}

// safeFormat reports whether a translation may replace orig: its conversions must be the first ones of orig, in order.
// The client passes orig's values, so a translation that asks for more, or for another type, reads past them (the
// APK's tw 10314 has two %s where English has one). A "% x" in orig is a literal "10% off" more often than a code, so
// it may be dropped.
func safeFormat(orig, tr string) bool {
	var want []string
	for _, c := range formatCodes(orig) {
		if !strings.HasPrefix(c, "% ") {
			want = append(want, c)
		}
	}
	got := formatCodes(tr)
	if slices.Equal(got, formatCodes(orig)) {
		return true
	}
	return len(got) <= len(want) && slices.Equal(got, want[:len(got)])
}

// applyStrings writes over each row the first of its candidates whose printf conversions fit the original (safeFormat);
// a row with none stays as it is.
func applyStrings(db *sql.DB, rows map[int64][]string) (int, error) {
	db.SetMaxOpenConns(1) // the journal stays in one connection; the file is complete once Close returns
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n := 0
	for id, cands := range rows {
		var cur sql.NullString
		switch err := tx.QueryRow(`SELECT local FROM localString WHERE stridx = ?`, id).Scan(&cur); {
		case errors.Is(err, sql.ErrNoRows):
			continue
		case err != nil:
			return 0, err
		}
		i := slices.IndexFunc(cands, func(t string) bool { return safeFormat(cur.String, t) })
		if i < 0 {
			log.Printf("cherry: zh-TW string %d left in English: its printf codes do not fit the original", id)
			continue
		}
		s := cands[i]
		res, err := tx.Exec(`UPDATE localString SET local = ? WHERE stridx = ?`, s, id)
		if err != nil {
			return 0, err
		}
		k, _ := res.RowsAffected()
		n += int(k)
	}
	return n, tx.Commit()
}

// stringsFile is a data/strings_<dir>.json: Cherry's text by stridx for one language (origin cherry).
type stringsFile struct {
	Origin  string            `json:"origin"`
	Note    string            `json:"note"`
	Strings map[string]string `json:"strings"`
}

func parseStringsFile(raw []byte) (map[int64]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f stringsFile
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if err := (opdata.Provenance{Origin: f.Origin, Note: f.Note}).CheckOrigin(opdata.OriginCherry); err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(f.Strings))
	for k, v := range f.Strings {
		id, err := strconv.ParseInt(k, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("strings[%q]: not a stridx", k)
		}
		if v != "" {
			out[id] = v
		}
	}
	return out, nil
}
