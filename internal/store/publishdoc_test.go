package store

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestPublishDocument: a publish stores the body as the next version, published, and retires the one it replaces; a base
// that is not the published version is refused and writes nothing; an invalid body is refused; older versions are pruned.
func TestPublishDocument(t *testing.T) {
	docStore(t)
	if err := LoadOperatorData(); err != nil {
		t.Fatal(err)
	}
	bodyA := profilesWith(t, `"friend_name": "Friend"`, `"friend_name": "Pal A"`)
	bodyB := profilesWith(t, `"friend_name": "Friend"`, `"friend_name": "Pal B"`)

	res, err := PublishDocument("profiles.json", bodyA, "owner", "first", 0)
	if err != nil || res.Version != 1 || res.Replaces != 0 {
		t.Fatalf("first publish = %+v, %v", res, err)
	}
	if _, err := PublishDocument("profiles.json", bodyB, "owner", "stale", 0); !errors.Is(err, ErrDocumentState) || !strings.Contains(err.Error(), "changed since this page was loaded") {
		t.Fatalf("stale base 0 with v1 published: %v, want ErrDocumentState", err)
	}
	if h, _ := History("profiles.json"); len(h) != 1 {
		t.Fatalf("a refused publish wrote a version: %d versions", len(h))
	}

	res, err = PublishDocument("profiles.json", bodyB, "owner", "second", 1)
	if err != nil || res.Version != 2 || res.Replaces != 1 {
		t.Fatalf("second publish = %+v, %v; want v2 replacing v1", res, err)
	}
	history, err := History("profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Version != 2 || history[0].State != "published" || history[0].Replaces != 1 || history[0].Note != "second" || history[0].Author != "owner" {
		t.Fatalf("history = %+v, want v2 published, replacing v1, noted", history)
	}
	if history[1].State != "retired" {
		t.Fatalf("v1 state = %s, want retired", history[1].State)
	}
	if _, body, err := Get("profiles.json", 2); err != nil || !bytes.Equal(body, bodyB) {
		t.Fatalf("stored body of v2 differs: %v", err)
	}
	var detail string
	if err := database.Load().View(func(q Querier) error {
		return q.QueryRow(`SELECT detail FROM audit WHERE action = 'publish' AND target = 'profiles.json' ORDER BY id DESC LIMIT 1`).Scan(&detail)
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, `"note":"second"`) || !strings.Contains(detail, `"version":2`) || !strings.Contains(detail, `"replaces":1`) {
		t.Fatalf("audit detail = %s", detail)
	}

	if _, err := PublishDocument("profiles.json", []byte(`{"no-such-key":1}`), "owner", "bad", 2); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("invalid body: %v, want ErrInvalidDocument", err)
	}
	if _, err := PublishDocument("profiles.json", bodyB, "owner", strings.Repeat("n", maxDocNote+1), 2); !errors.Is(err, ErrBadInput) {
		t.Fatalf("long note: %v, want ErrBadInput", err)
	}
	if h, _ := History("profiles.json"); len(h) != 2 {
		t.Fatalf("refused publishes wrote versions: %d", len(h))
	}

	for v := 3; v <= docKeep+10; v++ {
		body := profilesWith(t, `"friend_name": "Friend"`, fmt.Sprintf(`"friend_name": "Pal %d"`, v))
		if _, err := PublishDocument("profiles.json", body, "owner", "", v-1); err != nil {
			t.Fatalf("publish v%d: %v", v, err)
		}
	}
	history, err = History("profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	newest := docKeep + 10
	if len(history) != newest || history[0].Version != newest || history[0].State != "published" {
		t.Fatalf("%d versions kept, newest %+v; want all %d that were published, with v%d in use", len(history), history[0], newest, newest)
	}
}
