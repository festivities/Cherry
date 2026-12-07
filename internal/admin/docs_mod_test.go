package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"cherry/internal/opdata"
	"cherry/internal/store"
)

// TestModeratorPublishes: a moderator drafts, publishes and rolls back an operator document without the owner, to any version that
// was published; the audit trail names them. They discard only their own drafts, and the Restart button stays the owner's.
func TestModeratorPublishes(t *testing.T) {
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
	form := func(more url.Values) url.Values {
		v := url.Values{"csrf": {mod.csrf()}}
		for k, x := range more {
			v[k] = x
		}
		return v
	}
	for _, pad := range []string{"", "\n", "\n\n"} { // v1 to v3, each published in turn
		expect(t, mod.post(doc+"/draft", form(url.Values{"body": {string(def) + pad}, "note": {"mod draft"}})), http.StatusSeeOther)
	}
	if page := mod.get(doc + "/1"); !strings.Contains(page.body, `action="`+doc+`/1/publish"`) {
		t.Fatal("the moderator's draft page has no Publish")
	}
	for _, v := range []string{"1", "2", "3"} {
		expect(t, mod.post(doc+"/"+v+"/publish", form(nil)), http.StatusOK)
	}
	if !hasAudit(auditRows(t), "dev-mod", "publish", "") {
		t.Error("the publish is not in the audit trail with the moderator's identity")
	}

	// The history offers every version that was published; v1 is two steps back.
	history := mod.get(doc)
	checkPage(t, "moderator history", history)
	for _, v := range []string{"1", "2"} {
		if !strings.Contains(history.body, `action="`+doc+`/`+v+`/publish"`) {
			t.Errorf("the history does not offer the roll back to v%s", v)
		}
	}
	if strings.Contains(history.body, `action="`+doc+`/3/publish"`) {
		t.Error("the history offers the version in use")
	}
	published := func(want int) {
		t.Helper()
		for v := 1; v <= 3; v++ {
			dv, _, err := store.Get("cherrytips.json", v)
			if err != nil || (dv.State == "published") != (v == want) {
				t.Fatalf("v%d is %q (err %v), want v%d published", v, dv.State, err, want)
			}
		}
	}
	expect(t, mod.post(doc+"/1/publish", form(nil)), http.StatusOK)
	published(1)
	expect(t, mod.post(doc+"/rollback", form(nil)), http.StatusOK) // back to the one v1 replaced
	published(3)

	expect(t, owner.post(doc+"/draft", url.Values{"csrf": {owner.csrf()}, "body": {string(def)}, "note": {"owner's"}}), http.StatusSeeOther) // v4
	if strings.Contains(mod.get(doc+"/4").body, `action="`+doc+`/4/discard"`) {
		t.Error("the moderator's page for the owner's draft offers Discard")
	}
	expect(t, mod.post(doc+"/4/discard", form(nil)), http.StatusForbidden)
	expect(t, mod.post(doc+"/draft", form(url.Values{"body": {"{}"}, "note": {"broken"}})), http.StatusSeeOther) // v5
	expect(t, mod.post(doc+"/5/publish", form(nil)), http.StatusUnprocessableEntity)
	expect(t, mod.post(doc+"/5/discard", form(nil)), http.StatusSeeOther)

	if !strings.Contains(owner.get("/settings").body, "Restart server") {
		t.Fatal("the owner's settings page has no Restart server button")
	}
	expect(t, mod.get("/settings"), http.StatusForbidden)
	expect(t, mod.post("/settings/restart", form(nil)), http.StatusForbidden)
	for _, p := range []string{"/", "/docs", doc, doc + "/3"} {
		if strings.Contains(mod.get(p).body, "Restart server") {
			t.Errorf("moderator page %s shows the Restart server button", p)
		}
	}
}
