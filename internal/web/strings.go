package web

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"cherry/internal/assets"

	_ "modernc.org/sqlite"
)

// The zh-TW string table. After login the client reads only files/stringtable/arts_strings.ast (one language,
// localString(local, stridx)), and every archive holds only the English one, so a player who picks 繁體中文 saw English.
// The APK bundles a Traditional Chinese bootstrap table for 1,124 of the 6,575 rows (assets/string/tw/
// arts_strings_enclose.ast). Cherry's zh-TW table is the English table with those rows replaced by the APK's text: the
// other rows stay English (user decision 2026-11-29: official text only, no machine translation). It is Cherry-made, so
// it is built in memory at startup and rides in the tw tx list only (assets.SetTxLanguages); R2 keeps only the originals.

// twBootstrapKey is the APK's tw bootstrap table, an origin original (cmd/cherry-assets origSources).
const twBootstrapKey = "static/android-10.1.0.0-2024/string/tw/arts_strings_enclose.ast"

// StartLanguageTables builds the zh-TW table and hands it to the asset store (cmd/cherry). Without streaming there are no
// lists to carry it. A failure (the bucket briefly away) is retried every 30 s; until then tw clients get English.
func StartLanguageTables() {
	if !assets.Archive.Streaming() {
		return
	}
	err := refreshLanguageTables()
	if err == nil {
		return
	}
	log.Printf("cherry: zh-TW string table off: %v", err)
	if errors.Is(err, assets.ErrNotFound) {
		return // the bucket has no bootstrap table yet: nothing to retry until the next start
	}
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
	tw, err := assets.Archive.ReadFile(twBootstrapKey)
	if err != nil {
		return err
	}
	merged, n, err := mergeStringTable(en, tw)
	if err != nil {
		return err
	}
	if err := assets.Archive.SetTxLanguages(map[string]map[string][]byte{"tw": {"arts_strings.ast": merged}}); err != nil {
		return err
	}
	log.Printf("cherry: zh-TW string table on: %d rows from the APK", n)
	return nil
}

// mergeStringTable returns base with the local text of every stridx that over also has, and how many rows changed. Both
// are localString databases; rows only over has are left out (the client asks only for base's ids).
func mergeStringTable(base, over []byte) ([]byte, int, error) {
	dir, err := os.MkdirTemp("", "cherry-strings-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)
	basePath, overPath := filepath.Join(dir, "base.ast"), filepath.Join(dir, "over.ast")
	if err := os.WriteFile(basePath, base, 0o600); err != nil {
		return nil, 0, err
	}
	if err := os.WriteFile(overPath, over, 0o600); err != nil {
		return nil, 0, err
	}
	rows, err := readStringTable(overPath)
	if err != nil {
		return nil, 0, fmt.Errorf("bootstrap table: %w", err)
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
		return nil, 0, fmt.Errorf("the bootstrap table shares no stridx with the string table")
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

// formatCount is how many values s asks a printf for.
func formatCount(s string) int {
	n := 0
	for _, m := range formatSpec.FindAllString(s, -1) {
		if m != "%%" {
			n++
		}
	}
	return n
}

// applyStrings writes rows over the table. A row whose text asks for more printf values than the row it replaces is
// skipped: the client passes the base row's values, and a missing one is read from the stack (the APK's tw 10314
// has two %s where English has one).
func applyStrings(db *sql.DB, rows map[int64]string) (int, error) {
	db.SetMaxOpenConns(1) // the journal stays in one connection; the file is complete once Close returns
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n := 0
	for id, s := range rows {
		var cur sql.NullString
		switch err := tx.QueryRow(`SELECT local FROM localString WHERE stridx = ?`, id).Scan(&cur); {
		case errors.Is(err, sql.ErrNoRows):
			continue
		case err != nil:
			return 0, err
		}
		if formatCount(s) > formatCount(cur.String) {
			log.Printf("cherry: zh-TW string %d left in English: it asks for more values than the original", id)
			continue
		}
		res, err := tx.Exec(`UPDATE localString SET local = ? WHERE stridx = ?`, s, id)
		if err != nil {
			return 0, err
		}
		k, _ := res.RowsAffected()
		n += int(k)
	}
	return n, tx.Commit()
}
