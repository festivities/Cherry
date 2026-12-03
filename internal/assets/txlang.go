package assets

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Language tables: Cherry-made replacements of tx files for one patcher language (the zh-TW string table, web/strings.go).
// The client keeps one files/stringtable/arts_strings.ast whatever its language and fetches update_<lang>.ini for the
// language it plays in, so the list of a language with a table names the table's size and MD5 and that language's
// clients download it from /arts_tx_<lang>_<v>/<rel>. Cherry serves the bytes from memory, never from R2. The tx version
// covers the tables, so a change makes every client fetch its tx list again (the other languages see no difference).

type txLangSet struct {
	files   map[string]map[string][]byte // lang -> rel -> bytes
	entries map[string][]Entry           // lang -> the replaced entries
}

// SetTxLanguages replaces the language tables: lang -> tx path -> bytes (nil or empty clears them). A path must be one the
// tx list names. The lists and checkresource2 are rebuilt at once; before the first load the tables wait for it.
func (s *Store) SetTxLanguages(tables map[string]map[string][]byte) error {
	if s == nil {
		return nil
	}
	var set *txLangSet
	if len(tables) > 0 {
		set = &txLangSet{files: map[string]map[string][]byte{}, entries: map[string][]Entry{}}
		for lang, files := range tables {
			if lang == "en" || !slices.Contains(langs, lang) {
				return fmt.Errorf("tx language table: language %q", lang)
			}
			set.files[lang] = map[string][]byte{}
			for rel, b := range files {
				if !safeRel(rel) || len(b) == 0 {
					return fmt.Errorf("tx language table %s: bad file %q", lang, rel)
				}
				sum := md5.Sum(b)
				set.files[lang][rel] = b
				set.entries[lang] = append(set.entries[lang], Entry{Path: rel, Size: int64(len(b)), MD5: strings.ToUpper(hex.EncodeToString(sum[:]))})
			}
			slices.SortFunc(set.entries[lang], func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
		}
	}
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	s.txLang = set
	if cur := s.state.Load(); cur != nil {
		s.state.Store(s.buildState(cur.mans, cur.pm))
	}
	return nil
}

// txLists renders the tx list of each language with a table and the tx version over all of them. A table path the list
// does not name is left out.
func txLists(m *Manifest, set *txLangSet) (map[string]string, int) {
	if set == nil {
		return nil, m.Version
	}
	all := slices.Clone(m.Entries)
	lists := map[string]string{}
	for _, lang := range langs {
		repl := set.entries[lang]
		if len(repl) == 0 {
			continue
		}
		out := slices.Clone(m.Entries)
		for _, e := range repl {
			if i := slices.IndexFunc(out, func(a Entry) bool { return a.Path == e.Path }); i >= 0 {
				out[i] = e
				all = append(all, Entry{Path: lang + "/" + e.Path, Size: e.Size, MD5: e.MD5})
			}
		}
		lists[lang] = (&Manifest{Cat: "tx", Entries: out}).IniBody(nil)
	}
	return lists, Version(all)
}

// serveTxLang answers /arts_tx_<lang>_<v>/<rel> from the language tables. It reports whether it wrote the response.
func (s *Store) serveTxLang(w http.ResponseWriter, p string) bool {
	st := s.state.Load()
	if st == nil || st.txLang == nil {
		return false
	}
	rest, ok := strings.CutPrefix(p, "/arts_tx_")
	if !ok {
		return false
	}
	head, rel, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	lang, ver, ok := strings.Cut(head, "_")
	if !ok || !isDigits(ver) {
		return false
	}
	b, ok := st.txLang.files[lang][rel]
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return true
}

// iniLang is the language of an update list path (/…/update_<lang>.ini).
func iniLang(p string) string {
	lang, _ := strings.CutPrefix(path.Base(p), "update_")
	return strings.TrimSuffix(lang, ".ini")
}

// OriginalTx returns the original bytes of the tx file the list names at rel, checked against the manifest's MD5. It
// needs streaming (the lists).
func (s *Store) OriginalTx(rel string) ([]byte, error) {
	if !s.Streaming() {
		return nil, errors.New("streaming is off: this server does not serve the client's patcher lists")
	}
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	m := st.mans[slices.Index(Categories, "tx")]
	i := slices.IndexFunc(m.Entries, func(e Entry) bool { return e.Path == rel })
	if i < 0 {
		return nil, fmt.Errorf("the tx list has no %s", rel)
	}
	b, err := s.ReadFile("static/tx/" + rel)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(b)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), m.Entries[i].MD5) {
		return nil, fmt.Errorf("static/tx/%s does not match its manifest MD5", rel)
	}
	return b, nil
}
