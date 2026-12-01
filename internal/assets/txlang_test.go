package assets

import (
	"strings"
	"testing"
)

// txStore is a streaming store with one English string table in the tx list.
func txStore(t *testing.T) *Store {
	t.Helper()
	en := []byte("english table")
	mans := make([]*Manifest, len(Categories))
	for i, cat := range Categories {
		mans[i] = &Manifest{Cat: cat}
		if cat == "tx" {
			mans[i].Entries = []Entry{{Path: "arts_strings.ast", Size: int64(len(en)), MD5: md5Upper(en)}}
			mans[i].Version = Version(mans[i].Entries)
		}
	}
	s := &Store{streaming: true}
	s.loadMu.Lock()
	s.state.Store(s.buildState(mans, &PackManifest{}))
	s.loadMu.Unlock()
	return s
}

// TestTxLanguages: a tw table changes only the tw tx list and the tx version, is served on the tw file route, and clearing it
// lists the English table for tw again.
func TestTxLanguages(t *testing.T) {
	s := txStore(t)
	en := overlayGet(s, "/arts_tx_ini_543/update_en.ini").Body.String()
	check0 := s.state.Load().check
	tw := []byte("taiwan table")
	if err := s.SetTxLanguages(map[string]map[string][]byte{"tw": {"arts_strings.ast": tw}}); err != nil {
		t.Fatal(err)
	}
	twIni := overlayGet(s, "/arts_tx_ini_543/update_tw.ini").Body.String()
	if !strings.Contains(twIni, "/arts_strings.ast:version="+md5Upper(tw)) {
		t.Fatalf("tw list:\n%s", twIni)
	}
	if got := overlayGet(s, "/arts_tx_ini_543/update_en.ini").Body.String(); got != en {
		t.Fatalf("en list changed:\n%s", got)
	}
	if s.state.Load().check == check0 {
		t.Fatal("the tx version must change with the table")
	}
	if rec := overlayGet(s, "/arts_tx_tw_543/arts_strings.ast"); rec.Code != 200 || rec.Body.String() != string(tw) {
		t.Fatalf("tw file = %d %q", rec.Code, rec.Body.String())
	}
	if rec := overlayGet(s, "/arts_tx_en_543/arts_strings.ast"); rec.Body.String() == string(tw) {
		t.Fatal("the en route served the tw table")
	}
	if err := s.SetTxLanguages(map[string]map[string][]byte{"en": {"arts_strings.ast": tw}}); err == nil {
		t.Fatal("an en table must be refused")
	}
	if err := s.SetTxLanguages(nil); err != nil {
		t.Fatal(err)
	}
	if got := overlayGet(s, "/arts_tx_ini_543/update_tw.ini").Body.String(); got != en || s.state.Load().check != check0 {
		t.Fatalf("cleared: tw list\n%s", got)
	}
}
