package assets

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cherry/internal/config"
	"cherry/internal/httpx"
	"cherry/internal/metrics"
)

// Per-language tx string table overlay (e.g. Traditional Chinese "tw", built in memory at startup by web.MergeArtsStrings).
// The merged table is Cherry-made and lives only in memory: never written to static/, never redirected through egress.go.
// Its size and MD5 feed into the shared checkresource2 "tx" version so a change causes existing clients to refetch
// update_<lang>.ini once: non-overlaid languages keep the exact original MD5 (0 bytes downloaded), while the overlaid
// language downloads the merged table under /arts_tx_<lang>_<v>/arts_strings.ast (immutable per version, CDN-safe).

const txStringsPath = "arts_strings.ast"

type txLangEntry struct {
	data  []byte
	entry Entry
}

// SetTxLang installs (or, when data is empty, clears) a Cherry-made per-language arts_strings.ast overlay for lang
// (one of langs, e.g. "tw"). When manifests are already loaded, checkresource2 and update_<lang>.ini rebuild at once.
func (s *Store) SetTxLang(lang string, data []byte) error {
	if s == nil {
		return nil
	}
	if !slices.Contains(langs, lang) {
		return fmt.Errorf("tx lang %q is not a supported patcher language", lang)
	}
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if len(data) == 0 {
		delete(s.txLang, lang)
	} else {
		if s.txLang == nil {
			s.txLang = map[string]*txLangEntry{}
		}
		cp := slices.Clone(data)
		sum := md5.Sum(cp)
		s.txLang[lang] = &txLangEntry{
			data: cp,
			entry: Entry{
				Path: txStringsPath,
				Size: int64(len(cp)),
				MD5:  strings.ToUpper(hex.EncodeToString(sum[:])),
			},
		}
	}
	snap := make(map[string][]byte, len(s.txLang))
	for k, v := range s.txLang {
		snap[k] = v.data
	}
	s.txLangFiles.Store(&snap)
	if cur := s.state.Load(); cur != nil {
		s.state.Store(s.buildState(cur.mans, cur.pm))
	}
	return nil
}

// txLangRoute matches /arts_tx_<lang>_<v>/arts_strings.ast for a supported patcher language and numeric version.
func txLangRoute(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "/arts_tx_")
	if !ok {
		return "", false
	}
	head, file, ok := strings.Cut(rest, "/")
	if !ok || file != txStringsPath {
		return "", false
	}
	lang, ver, ok := strings.Cut(head, "_")
	if !ok || !slices.Contains(langs, lang) || !isDigits(ver) {
		return "", false
	}
	return lang, true
}

// serveTxLang serves a configured per-language arts_strings.ast directly from memory (with immutable CDN headers and
// optional gzip compression, matching Store.serve). It reports whether it wrote the response.
func (s *Store) serveTxLang(w http.ResponseWriter, r *http.Request) bool {
	lang, ok := txLangRoute(r.URL.Path)
	if !ok {
		return false
	}
	snap := s.txLangFiles.Load()
	if snap == nil {
		return false
	}
	b, ok := (*snap)[lang]
	if !ok {
		return false
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable, no-transform")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	kind := staticKind("static/tx/" + txStringsPath)
	if config.AssetsGzip() && r.Method == http.MethodGet && r.Header.Get("Range") == "" &&
		len(b) >= staticGzipMinBytes && len(b) <= staticGzipMaxBytes && httpx.AcceptsGzip(r) {
		if gz, ok := gzipBytes(b); ok {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
			w.Header().Add("Vary", "Accept-Encoding")
			metrics.CountStaticBytes(kind, int64(len(gz)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(gz)
			return true
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	metrics.CountStaticBytes(kind, int64(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return true
}
