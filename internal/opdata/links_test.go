package opdata

import (
	"fmt"
	"strings"
	"testing"
)

// sampleLimit links two samples: a's n may be b's n at most.
func sampleLimit(a, b *sample) error {
	if a.N > b.N {
		return fmt.Errorf("n %d is above %d", a.N, b.N)
	}
	return nil
}

func linkForTest(t *testing.T, a, b *File[sample]) {
	t.Helper()
	before := links
	t.Cleanup(func() { links = before })
	Link(a, b, sampleLimit)
}

// A link compares the changed document with the other one as the next start loads it: published, else the default. A hot
// document must also fit what the other one runs on now.
func TestLinksCompareWhatTheNextStartLoads(t *testing.T) {
	isolate(t)
	a := New("sample-link-a.json", []byte(`{"n":3,"name":"a"}`), checkSample, nil)
	b := NewHot("sample-link-b.json", []byte(`{"n":5,"name":"b"}`), checkSample, nil)
	t.Cleanup(a.Reset)
	t.Cleanup(b.Reset)
	linkForTest(t, a, b)
	if got := Linked("sample-link-b.json"); len(got) != 1 || got[0] != "sample-link-a.json" {
		t.Fatalf("Linked = %v", got)
	}
	n := func(n int) []byte { return fmt.Appendf(nil, `{"n":%d,"name":"x"}`, n) }
	for _, c := range []struct {
		what, changed string
		published     map[string][]byte
		ok            bool
	}{
		{"both defaults", "sample-link-a.json", nil, true},
		{"a above b's default", "sample-link-a.json", map[string][]byte{"sample-link-a.json": n(6)}, false},
		{"a above b's default, below b's published", "sample-link-a.json", map[string][]byte{"sample-link-a.json": n(6), "sample-link-b.json": n(9)}, true},
		{"b below a's default", "sample-link-b.json", map[string][]byte{"sample-link-b.json": n(2)}, false},
		{"b below a's running value, a's published is lower", "sample-link-b.json", map[string][]byte{"sample-link-b.json": n(2), "sample-link-a.json": n(1)}, false},
		{"b below a's published version", "sample-link-b.json", map[string][]byte{"sample-link-b.json": n(4), "sample-link-a.json": n(5)}, false},
		{"an unreadable published version counts as the default", "sample-link-a.json", map[string][]byte{"sample-link-a.json": n(5), "sample-link-b.json": []byte(`{"gone":1}`)}, true},
	} {
		if err := CheckLinks(c.changed, c.published); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %v", c.what, err, c.ok)
		}
	}
	if err := CheckLinks("sample-unlinked.json", nil); err != nil {
		t.Fatalf("a document without links: %v", err)
	}
}

// A published version beside which another document's default does not load is rejected at the start, alone, and the start
// goes on. Versions that are not the reason stay.
func TestStartDropsThePublishedVersionThatBreaksAnother(t *testing.T) {
	isolate(t)
	innocent := New("sample-drop-a.json", []byte(`{"n":1,"name":"default"}`), checkSample, nil)
	culprit := New("sample-drop-b.json", []byte(`{"n":5,"name":"default"}`), checkSample, nil)
	needs := New("sample-drop-c.json", []byte(`{"n":3,"name":"default"}`), checkSample, func(s *sample) error { return sampleLimit(s, culprit.Get()) })
	for _, f := range []*File[sample]{innocent, culprit, needs} {
		t.Cleanup(f.Reset)
	}
	Offer("sample-drop-a.json", 7, []byte(`{"n":2,"name":"published"}`))
	Offer("sample-drop-b.json", 8, []byte(`{"n":2,"name":"published"}`))
	for _, f := range []*File[sample]{innocent, culprit, needs} {
		if err := f.Load(); err != nil {
			t.Fatalf("the start must go on: %v", err)
		}
	}
	if innocent.Get().N != 2 || culprit.Get().N != 5 || needs.Get().N != 3 {
		t.Fatalf("values = %d, %d, %d; want 2 (published), 5 and 3 (defaults)", innocent.Get().N, culprit.Get().N, needs.Get().N)
	}
	if s := status(t, "sample-drop-a.json"); s.Version != 7 || s.Rejected != nil {
		t.Fatalf("the version that is not the reason = %+v", s)
	}
	if s := status(t, "sample-drop-b.json"); s.Version != 0 || s.Rejected == nil || s.Rejected.Version != 8 || !strings.Contains(s.Rejected.Error, "sample-drop-c.json does not load beside it") {
		t.Fatalf("the version that is the reason = %+v", s)
	}
}
