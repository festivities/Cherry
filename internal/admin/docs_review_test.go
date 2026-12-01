package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"cherry/internal/opdata"
	"cherry/internal/store"
)

// TestModeratorDocumentReview: a moderator drafts an operator document and sends it to the owner. The moderator cannot publish,
// roll back or reject; the owner sees the request (the flash, the sidebar count, the Reject and Publish buttons), and the
// owner's publish is the approval. A refused draft is not sent; a rejected draft stays; a moderator discards only their own
// drafts; the Restart button is the owner's only.
func TestModeratorDocumentReview(t *testing.T) {
	fx := newFixture(t, devConfig())
	owner := fx.client()
	owner.signInDev("owner")
	expect(t, owner.post("/settings/staff/add", url.Values{
		"csrf": {owner.csrf()}, "identity": {"dev-mod"}, "role": {"moderator"}, "note": {"Mod"},
	}), http.StatusSeeOther)
	mod := fx.client()
	mod.signInDev("mod")

	const doc = "/docs/cherrytips.json"
	def, _ := opdata.Embedded("cherrytips.json")

	// The moderator drafts the document. A draft changes nothing in the game, and the moderator's page offers to send it.
	expect(t, mod.post(doc+"/draft", url.Values{"csrf": {mod.csrf()}, "body": {string(def)}, "note": {"mod draft"}}), http.StatusSeeOther)
	modDraft := mod.get(doc + "/1")
	expect(t, modDraft, http.StatusOK)
	if !strings.Contains(modDraft.body, `action="`+doc+`/1/submit"`) || strings.Contains(modDraft.body, `action="`+doc+`/1/publish"`) {
		t.Fatal("moderator draft page: want Submit for review and no Publish")
	}
	checkPage(t, "moderator version page", modDraft)
	if !strings.Contains(mod.get(doc).body, "Nothing runs until the owner publishes it after review.") {
		t.Error("moderator draft form: no review wording under the body")
	}

	// The moderator cannot publish, roll back or reject.
	expect(t, mod.post(doc+"/1/publish", url.Values{"csrf": {mod.csrf()}}), http.StatusForbidden)
	expect(t, mod.post(doc+"/rollback", url.Values{"csrf": {mod.csrf()}}), http.StatusForbidden)
	expect(t, mod.post(doc+"/1/reject", url.Values{"csrf": {mod.csrf()}}), http.StatusForbidden)

	// The moderator sends the draft; sending it again is a conflict.
	expect(t, mod.post(doc+"/1/submit", url.Values{"csrf": {mod.csrf()}}), http.StatusSeeOther)
	if !hasAudit(auditRows(t), "dev-mod", "doc-review", "") {
		t.Error("the review request is not in the audit trail with the moderator's identity")
	}
	expect(t, mod.post(doc+"/1/submit", url.Values{"csrf": {mod.csrf()}}), http.StatusConflict)

	// The owner sees the request: the flash, the sidebar count, the review pill, and the Reject and Publish buttons.
	list := owner.get("/docs")
	expect(t, list, http.StatusOK)
	for _, want := range []string{"1 draft waits for your review.", "v1 by dev-mod", "Documents (1)</a>"} {
		if !strings.Contains(list.body, want) {
			t.Errorf("owner documents page: no %q", want)
		}
	}
	checkPage(t, "owner documents page", list)
	ownerVersion := owner.get(doc + "/1")
	expect(t, ownerVersion, http.StatusOK)
	for _, want := range []string{`action="` + doc + `/1/reject"`, `action="` + doc + `/1/publish"`, "Submitted for review by dev-mod on"} {
		if !strings.Contains(ownerVersion.body, want) {
			t.Errorf("owner version page: no %q", want)
		}
	}
	checkPage(t, "owner version page", ownerVersion)
	if !strings.Contains(mod.get(doc).body, "draft, waiting for review") {
		t.Error("moderator history: the waiting draft is not marked")
	}
	if pending := mod.get(doc + "/1"); strings.Contains(pending.body, `action="`+doc+`/1/publish"`) || strings.Contains(pending.body, `action="`+doc+`/rollback"`) || strings.Contains(pending.body, `action="`+doc+`/1/reject"`) {
		t.Error("moderator version page offers the owner's controls")
	}

	// The owner's publish is the approval: the request leaves the list.
	expect(t, owner.post(doc+"/1/publish", url.Values{"csrf": {owner.csrf()}}), http.StatusOK)
	if got := pendingNow(t); len(got) != 0 {
		t.Fatalf("after the owner publishes v1: %+v, want none waiting", got)
	}
	if strings.Contains(owner.get("/docs").body, "Documents (") {
		t.Error("the sidebar still counts a review after the publish")
	}

	// A draft the validator refuses is saved but cannot be sent.
	expect(t, mod.post(doc+"/draft", url.Values{"csrf": {mod.csrf()}, "body": {"{}"}, "note": {"broken"}}), http.StatusSeeOther) // v2
	expect(t, mod.post(doc+"/2/submit", url.Values{"csrf": {mod.csrf()}}), http.StatusUnprocessableEntity)
	if got := pendingNow(t); len(got) != 0 {
		t.Fatalf("a refused draft is waiting: %+v", got)
	}

	// The owner rejects a request: the draft stays, and its author can send it again.
	expect(t, mod.post(doc+"/draft", url.Values{"csrf": {mod.csrf()}, "body": {string(def)}, "note": {"again"}}), http.StatusSeeOther) // v3
	expect(t, mod.post(doc+"/3/submit", url.Values{"csrf": {mod.csrf()}}), http.StatusSeeOther)
	rejected := owner.post(doc+"/3/reject", url.Values{"csrf": {owner.csrf()}})
	expect(t, rejected, http.StatusSeeOther)
	if loc := rejected.Header.Get("Location"); loc != doc+"/3?notice=review-rejected" {
		t.Fatalf("reject redirects to %q", loc)
	}
	if got := pendingNow(t); len(got) != 0 {
		t.Fatalf("after the reject: %+v, want none waiting", got)
	}
	if !hasAudit(auditRows(t), "dev-owner", "doc-review-reject", "") {
		t.Error("the rejection is not in the audit trail with the owner's identity")
	}
	if page := owner.get(doc + "/3?notice=review-rejected").body; !strings.Contains(page, notices["review-rejected"]) {
		t.Error("the version page does not show the reject notice")
	}
	if dv, _, err := store.Get("cherrytips.json", 3); err != nil || dv.State != "draft" {
		t.Fatalf("the rejected draft = %+v, %v; want it kept as a draft", dv, err)
	}

	// Discard: the moderator may not discard the owner's draft, and may discard their own.
	expect(t, owner.post(doc+"/draft", url.Values{"csrf": {owner.csrf()}, "body": {string(def)}, "note": {"owner's"}}), http.StatusSeeOther) // v4
	if strings.Contains(mod.get(doc+"/4").body, `action="`+doc+`/4/discard"`) {
		t.Error("moderator page for the owner's draft offers Discard")
	}
	if !strings.Contains(mod.get(doc+"/2").body, `action="`+doc+`/2/discard"`) {
		t.Error("moderator page for their own draft lacks Discard")
	}
	refused := mod.post(doc+"/4/discard", url.Values{"csrf": {mod.csrf()}})
	expect(t, refused, http.StatusForbidden)
	if !strings.Contains(refused.body, "Only the owner can discard another person&#39;s draft.") && !strings.Contains(refused.body, "Only the owner can discard another person's draft.") {
		t.Error("the refused discard does not say so")
	}
	expect(t, mod.post(doc+"/2/discard", url.Values{"csrf": {mod.csrf()}}), http.StatusSeeOther)
	if !hasAudit(auditRows(t), "dev-mod", "doc-discard", "") {
		t.Error("the moderator's discard is not in the audit trail")
	}

	// The Restart button is the owner's: the owner's settings page has it, and the moderator gets no settings page, no restart
	// and no restart button on any page they see.
	if !strings.Contains(owner.get("/settings").body, "Restart server") {
		t.Fatal("the owner's settings page has no Restart server button")
	}
	expect(t, mod.get("/settings"), http.StatusForbidden)
	expect(t, mod.post("/settings/restart", url.Values{"csrf": {mod.csrf()}}), http.StatusForbidden)
	for _, p := range []string{"/", "/docs", doc, doc + "/3"} {
		if strings.Contains(mod.get(p).body, "Restart server") {
			t.Errorf("moderator page %s shows the Restart server button", p)
		}
	}
}

// pendingNow is the store's pending review list, failing the test on error.
func pendingNow(t *testing.T) []store.DocReview {
	t.Helper()
	list, err := store.DocReviews()
	if err != nil {
		t.Fatal(err)
	}
	return list
}
