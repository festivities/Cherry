package store

import (
	"errors"
	"testing"
)

// reviewsOf is the pending review list, failing the test on error.
func reviewsOf(t *testing.T) []DocReview {
	t.Helper()
	list, err := DocReviews()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// TestDocReviewLifecycle: a draft goes to review once and the list keeps the submit order. A version leaves the list when the
// owner publishes it, when it is discarded and when the owner rejects it (the draft stays). A refused draft is not sent, a
// published one cannot be, and every request and rejection has its audit row, refusals none.
func TestDocReviewLifecycle(t *testing.T) {
	docStore(t)
	if err := LoadOperatorData(); err != nil {
		t.Fatal(err)
	}
	good1 := profilesWith(t, `"friend_name": "Friend"`, `"friend_name": "Pal"`)
	good2 := profilesWith(t, `"friend_name": "Friend"`, `"friend_name": "Kin"`)
	bad := profilesWith(t, `"origin": "mixed"`, `"origin": "cherry"`)
	for _, body := range [][]byte{good1, good2, bad} { // v1, v2, and v3 which the validator refuses
		if _, err := SaveDraft("profiles.json", body, "dev-mod", ""); err != nil {
			t.Fatal(err)
		}
	}

	if err := RequestDocReview("profiles.json", 3, "dev-mod"); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("an invalid draft went to review: %v", err)
	}
	if err := RequestDocReview("profiles.json", 1, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if err := RequestDocReview("profiles.json", 1, "dev-mod"); !errors.Is(err, ErrDocumentState) {
		t.Fatalf("a second request for v1: %v", err)
	}
	if err := RequestDocReview("profiles.json", 2, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if got := reviewsOf(t); len(got) != 2 || got[0].Version != 1 || got[1].Version != 2 || got[0].By != "dev-mod" || got[0].Name != "profiles.json" || got[0].At == "" {
		t.Fatalf("pending after two requests = %+v", got)
	}

	if _, err := Publish("profiles.json", 1, "dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := reviewsOf(t); len(got) != 1 || got[0].Version != 2 {
		t.Fatalf("after the owner publishes v1: %+v, want only v2", got)
	}
	if err := RequestDocReview("profiles.json", 1, "dev-mod"); !errors.Is(err, ErrDocumentState) {
		t.Fatalf("a published version went to review: %v", err)
	}
	if err := DiscardDraft("profiles.json", 2, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if got := reviewsOf(t); len(got) != 0 {
		t.Fatalf("after v2 is discarded: %+v, want none", got)
	}

	// Reject: the draft stays and its author can send it again.
	v4, err := SaveDraft("profiles.json", good2, "dev-mod", "")
	if err != nil || v4.Version != 4 {
		t.Fatalf("draft v4 = %+v, %v", v4, err)
	}
	if err := RequestDocReview("profiles.json", 4, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if err := RejectDocReview("profiles.json", 4, "dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := reviewsOf(t); len(got) != 0 {
		t.Fatalf("after the reject: %+v, want none", got)
	}
	if err := RejectDocReview("profiles.json", 4, "dev-owner"); !errors.Is(err, ErrNoVersion) {
		t.Fatalf("a second reject: %v", err)
	}
	if dv, _, err := Get("profiles.json", 4); err != nil || dv.State != "draft" {
		t.Fatalf("the rejected draft = %+v, %v; want it kept as a draft", dv, err)
	}

	// A discarded newest draft gives its number to the next draft: the discard forgets the request, so the new v4 is not
	// listed and can be sent for review itself.
	if err := RequestDocReview("profiles.json", 4, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if err := DiscardDraft("profiles.json", 4, "dev-mod"); err != nil {
		t.Fatal(err)
	}
	again, err := SaveDraft("profiles.json", good1, "dev-mod", "")
	if err != nil || again.Version != 4 {
		t.Fatalf("the next draft = %+v, %v; want v4 again", again, err)
	}
	if got := reviewsOf(t); len(got) != 0 {
		t.Fatalf("the new v4 inherited a request: %+v", got)
	}
	if err := RequestDocReview("profiles.json", 4, "dev-mod"); err != nil {
		t.Fatalf("the new v4 could not be sent: %v", err)
	}
	if got := reviewsOf(t); len(got) != 1 || got[0].Version != 4 {
		t.Fatalf("after the new v4 is sent: %+v", got)
	}

	d, _ := docDB()
	var requests, rejects int
	if err := d.write.QueryRow("SELECT COUNT(*) FROM audit WHERE action = 'doc-review' AND target = 'profiles.json'").Scan(&requests); err != nil || requests != 5 {
		t.Fatalf("doc-review rows = %d (err %v), want the five accepted requests (v1, v2, v4 rejected, v4 discarded, v4 again)", requests, err)
	}
	if err := d.write.QueryRow("SELECT COUNT(*) FROM audit WHERE action = 'doc-review-reject' AND target = 'profiles.json' AND detail = ?", `{"version":4}`).Scan(&rejects); err != nil || rejects != 1 {
		t.Fatalf("doc-review-reject rows = %d (err %v), want 1", rejects, err)
	}
}

// TestDocReviewNeedsADatabase: without an attached database nothing is listed, sent, rejected or forgotten.
func TestDocReviewNeedsADatabase(t *testing.T) {
	docStore(t)
	CloseStore()
	if _, err := DocReviews(); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("the list with no database: %v", err)
	}
	if err := RequestDocReview("profiles.json", 1, "dev-mod"); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("a request with no database: %v", err)
	}
	if err := RejectDocReview("profiles.json", 1, "dev-owner"); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("a reject with no database: %v", err)
	}
}
