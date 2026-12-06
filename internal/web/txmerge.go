package web

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	_ "modernc.org/sqlite"

	"cherry/internal/assets"
	"cherry/internal/config"
)

// Traditional Chinese (tw) string table merge: Cherry builds a merged SQLite arts_strings.ast in memory at startup from
// the unmodified 10.1 English original (static/tx/arts_strings.ast) and qbe's unmodified 8.1.0.1 Traditional Chinese
// original (static/tx-tw/arts_strings.ast). For every 10.1 stridx, Cherry uses the tw text unless the tw row is missing,
// empty (tw's lone-space row 1419 is kept as is), or its printf conversion specifiers or <val_txt=...>/<img=...> tags
// differ from English. The merged table is Cherry-made and served only on /arts_tx_tw_<v>/arts_strings.ast via
// assets.Store.SetTxLang("tw", ...); both originals on disk/bucket stay untouched.

const artsStringsTWKey = "static/tx-tw/arts_strings.ast"

var (
	astPrintfSpec = regexp.MustCompile(`%(?:\d+\$)?[-+ #0]*\d*(?:\.\d+)?(?:hh|h|ll|l|q|L|z|j|t)?[diouxXeEfgGcsSp@%]`)
	astValueTag   = regexp.MustCompile(`<val_txt=[^>]*>|<img=[^>]*>`)
)

func astPrintfList(s string) []string {
	raw := astPrintfSpec.FindAllString(s, -1)
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		if m != "%%" {
			out = append(out, m)
		}
	}
	return out
}

func astTagList(s string) []string {
	out := astValueTag.FindAllString(s, -1)
	slices.Sort(out)
	return out
}

// astReadOnlyDSN returns a modernc.org/sqlite file: URI that opens path strictly read-only and immutable so reading from
// a read-only bucket directory never attempts to create a journal or shm sidecar file.
func astReadOnlyDSN(path string) string {
	slash := filepath.ToSlash(path)
	if !strings.HasPrefix(slash, "/") {
		// Windows drive path (e.g. D:/...): file:///D:/...
		slash = "/" + slash
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: "mode=ro&immutable=1",
	}
	return u.String()
}

func readAstRows(path string) (map[int64]string, error) {
	db, err := sql.Open("sqlite", astReadOnlyDSN(path))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT stridx, local FROM localString`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]string, 6600)
	for rows.Next() {
		var idx int64
		var local sql.NullString
		if err := rows.Scan(&idx, &local); err != nil {
			return nil, err
		}
		out[idx] = local.String
	}
	return out, rows.Err()
}

// MergeStats reports how many rows came from the translation vs fell back to the English base table.
type MergeStats struct {
	Total      int
	Translated int
	Fallback   int
	Missing    int
	Empty      int
	PrintfDiff int
	TagDiff    int
}

// MergeArtsStrings merges twPath over enPath into a fresh SQLite database with the stock localString schema, returning
// the serialized .ast bytes. tempDir holds the temporary SQLite file during construction (removed before return; defaults
// to os.TempDir()). Both input files are opened read-only and never modified.
func MergeArtsStrings(enPath, twPath, tempDir string) ([]byte, MergeStats, error) {
	var stats MergeStats
	enRows, err := readAstRows(enPath)
	if err != nil {
		return nil, stats, fmt.Errorf("read en string table: %w", err)
	}
	twRows, err := readAstRows(twPath)
	if err != nil {
		return nil, stats, fmt.Errorf("read tw string table: %w", err)
	}
	ids := make([]int64, 0, len(enRows))
	for id := range enRows {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	stats.Total = len(ids)

	if tempDir != "" {
		if err := os.MkdirAll(tempDir, 0o755); err != nil {
			tempDir = ""
		}
	}
	tmp, err := os.CreateTemp(tempDir, ".cherry-tx-tw-*.ast")
	if err != nil {
		return nil, stats, fmt.Errorf("create temp ast: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	db, err := sql.Open("sqlite", tmpPath+"?_pragma=journal_mode(DELETE)&_pragma=page_size(4096)&_pragma=synchronous(OFF)")
	if err != nil {
		return nil, stats, fmt.Errorf("open temp ast: %w", err)
	}
	db.SetMaxOpenConns(1)
	writeErr := func() error {
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE localString ( local TEXT(1024), stridx INTEGER UNIQUE )`); err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO localString (local, stridx) VALUES (?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, id := range ids {
			enText := enRows[id]
			chosen := enText
			twText, ok := twRows[id]
			switch {
			case !ok:
				stats.Missing++
				stats.Fallback++
			case len(twText) == 0:
				stats.Empty++
				stats.Fallback++
			case !slices.Equal(astPrintfList(twText), astPrintfList(enText)):
				stats.PrintfDiff++
				stats.Fallback++
			case !slices.Equal(astTagList(twText), astTagList(enText)):
				stats.TagDiff++
				stats.Fallback++
			default:
				chosen = twText
				stats.Translated++
			}
			if _, err := stmt.Exec(chosen, id); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	}()
	if writeErr != nil {
		return nil, stats, fmt.Errorf("build merged ast: %w", writeErr)
	}
	b, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, stats, fmt.Errorf("read merged ast: %w", err)
	}
	return b, stats, nil
}

// warmTwArtsStrings builds the merged Traditional Chinese string table at startup when streaming is on and both the
// English and Traditional Chinese originals exist in the store. Missing originals skip quietly.
func warmTwArtsStrings() {
	if assets.Archive == nil || !assets.Archive.Streaming() {
		return
	}
	enLocal, err := assets.Archive.Local(artsStringsKey)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("cherry: tw arts_strings.ast skipped (en): %v", err)
		}
		return
	}
	twLocal, err := assets.Archive.Local(artsStringsTWKey)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("cherry: tw arts_strings.ast skipped (tw): %v", err)
		}
		return
	}
	tempDir, _ := config.CacheDir()
	b, stats, err := MergeArtsStrings(enLocal, twLocal, tempDir)
	if err != nil {
		log.Printf("cherry: tw arts_strings.ast merge failed: %v", err)
		return
	}
	if err := assets.Archive.SetTxLang("tw", b); err != nil {
		log.Printf("cherry: tw arts_strings.ast install failed: %v", err)
		return
	}
	sum := md5.Sum(b)
	log.Printf("cherry: tw arts_strings.ast merged (%d rows: %d tw, %d en fallback; %d bytes, md5 %s)",
		stats.Total, stats.Translated, stats.Fallback, len(b), strings.ToUpper(hex.EncodeToString(sum[:])))
}
