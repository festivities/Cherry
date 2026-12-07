package admin

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"cherry/internal/store"
	"cherry/internal/web"
)

// TestImageFilterSettings: the owner's form stores every setting, refuses values out of range and needs a key before the filter goes
// on. The key is never on a page or in the audit trail. A moderator cannot reach any of it.
func TestImageFilterSettings(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	form := func(change url.Values) url.Values {
		v := url.Values{"csrf": {c.csrf()}, "mode": {"block"}, "on": {"sexual", "violence/graphic"}, "percent-sexual": {""}, "percent-violence/graphic": {"80"},
			"unchecked": {"refuse"}, "wait": {"4"}, "rate": {"30"}, "older": {"1"}, "notice": {"Photo blocked"}}
		maps.Copy(v, change)
		return v
	}
	page := c.get("/settings")
	checkPage(t, "/settings", page)
	for _, want := range []string{`<h2>Image filter</h2>`, `<span class="pill error">missing</span>`, `<option value="off" selected>`, `placeholder="OpenAI decides"`, `value="Photo blocked: breaks the rules."`} {
		if !strings.Contains(page.body, want) {
			t.Errorf("settings page lacks %q", want)
		}
	}
	if r := c.post("/settings/image-filter", form(nil)); r.StatusCode != http.StatusBadRequest || !strings.Contains(r.body, "Save an OpenAI key first") {
		t.Fatalf("filter on without a key: status %d", r.StatusCode)
	}

	const key = "sk-test-0123456789abcdef"
	expect(t, c.post("/settings/image-filter/key", url.Values{"csrf": {c.csrf()}, "key": {"short"}}), http.StatusBadRequest)
	if err := web.SetImageFilterKey(key); err != nil { // the handler would test it against OpenAI
		t.Fatal(err)
	}
	for name, bad := range map[string]url.Values{
		"mode": {"mode": {"loud"}}, "no category": {"on": nil}, "unknown category": {"on": {"hate"}}, "percent 0": {"percent-sexual": {"0"}},
		"percent 101": {"percent-sexual": {"101"}}, "percent text": {"percent-sexual": {"x"}}, "wait": {"wait": {"16"}}, "rate": {"rate": {"0"}},
		"notice": {"notice": {strings.Repeat("n", store.FilterNoticeMax+1)}},
	} {
		if r := c.post("/settings/image-filter", form(bad)); r.StatusCode != http.StatusBadRequest {
			t.Errorf("bad %s: status %d, want 400", name, r.StatusCode)
		}
	}
	saved := c.post("/settings/image-filter", form(nil))
	expect(t, saved, http.StatusSeeOther)
	got, err := store.ImageFilterSettings()
	if err != nil || got.Mode != store.FilterBlock || !maps.Equal(got.Rules, map[string]int{"sexual": 0, "violence/graphic": 80}) || !got.RefuseUnchecked ||
		got.WaitSeconds != 4 || got.PerMinute != 30 || !got.Older || got.Notice != "Photo blocked" || got.Since == "" {
		t.Fatalf("stored settings = %+v (err %v)", got, err)
	}
	page = c.get("/settings")
	for _, want := range []string{`<option value="block" selected>`, `name="percent-violence/graphic" value="80"`, `<dd>stored</dd>`, "Test the connection"} {
		if !strings.Contains(page.body, want) {
			t.Errorf("settings page after the save lacks %q", want)
		}
	}
	if !hasAudit(auditRows(t), "dev-owner", "image-filter", "Photo blocked") {
		t.Error("the change is not in the audit trail")
	}
	for _, r := range auditRows(t) {
		if strings.Contains(r.Detail, key) {
			t.Error("the audit trail has the key")
		}
	}
	if strings.Contains(page.body, key) || strings.Contains(fx.logs.String(), key) {
		t.Error("the key is on the page or in the log")
	}

	expect(t, c.post("/settings/staff/add", url.Values{"csrf": {c.csrf()}, "identity": {"dev-mod"}, "role": {"moderator"}, "note": {"Mod"}}), http.StatusSeeOther)
	mod := fx.client()
	mod.signInDev("mod")
	for _, p := range []string{"", "/key", "/test"} {
		expect(t, mod.post("/settings/image-filter"+p, url.Values{"csrf": {mod.csrf()}, "key": {key}}), http.StatusForbidden)
	}
}

// TestPhotosShowTheFilter: the photo cards show the filter's result, the pages filter by it, and a moderator can allow a picture that
// the filter blocked.
func TestPhotosShowTheFilter(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	seedPlayer(t, "dev-f1", "9951", "Snap", 0)
	clean := seedPicture(t, store.MediaDiary, "9951", "1760000901", pngBytes(t))
	flagged := seedPicture(t, store.MediaDiary, "9951", "1760000902", pngBytes(t))
	waiting := seedPicture(t, store.MediaDiary, "9951", "1760000903", pngBytes(t))
	seedPicture(t, store.MediaProfile, "9951", "1760000904", pngBytes(t))
	if err := store.RecordImageScan(clean.File, "c1", store.ImageScan{Scores: map[string]float64{"sexual": 0.031, "violence": 0.002}}, false); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordImageScan(flagged.File, "c2", store.ImageScan{Scores: map[string]float64{"sexual": 0.97}, Flagged: []string{"sexual"}}, true); err != nil {
		t.Fatal(err)
	}
	cards := func(path string, want ...string) string {
		t.Helper()
		r := c.get(path)
		expect(t, r, http.StatusOK)
		checkPage(t, path, r)
		if n := strings.Count(r.body, `class="photo-card"`); n != len(want) {
			t.Errorf("%s shows %d pictures, want %d", path, n, len(want))
		}
		for _, s := range want {
			if !strings.Contains(r.body, s) {
				t.Errorf("%s lacks %q", path, s)
			}
		}
		return r.body
	}
	cards("/photos", "Filter: clean (highest: sexual 3 %)", "Filter: not checked", `class="pill">profile`)
	cards("/photos?filter=unchecked", fmt.Sprintf("#%d ", waiting.ID))
	cards("/photos?filter=flagged")
	expect(t, c.get("/photos?filter=x"), http.StatusBadRequest)
	allow := fmt.Sprintf("/bin/photos/%d/allow", flagged.ID)
	body := cards("/bin/photos?filter=flagged", "Filter: flagged: sexual 97 %")
	if !strings.Contains(body, "UTC by the image filter") || !strings.Contains(body, `action="`+allow+`"`) {
		t.Error("the blocked picture does not name the filter or offer Allow")
	}
	if !hasAudit(auditRows(t), store.DeletedByFilter, "remove-media", "image filter: sexual 97 %") {
		t.Error("the filter's removal is not in the audit trail")
	}
	expect(t, c.post(allow, url.Values{"csrf": {c.csrf()}}), http.StatusSeeOther)
	expect(t, c.post(allow, url.Values{"csrf": {c.csrf()}}), http.StatusNotFound)
	if s, found, err := store.KnownScan("c2"); err != nil || !found || s.Allowed != "dev-owner" || len(store.DefaultImageFilter().Judge(s)) != 0 {
		t.Errorf("after Allow the same picture = %+v (found %t, err %v)", s, found, err)
	}
	if body := cards("/bin/photos", "Filter: allowed by staff (sexual 97 %)"); strings.Contains(body, allow) {
		t.Error("an allowed picture still offers Allow")
	}
}
