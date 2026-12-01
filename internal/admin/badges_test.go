package admin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cherry/internal/assets"
	"cherry/internal/store"
)

// adminBadgePNG is a small valid PNG; its one pixel carries shade, so two of one size hash differently.
func adminBadgePNG(t *testing.T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: shade, G: 90, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// postBadgeUpload posts the badge form as multipart, the way the browser sends it, to path.
func postBadgeUpload(t *testing.T, c *client, path, csrf, name string, file []byte) reply {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"csrf": csrf, "name": name} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("png", "badge.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(fw, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := c.req(http.MethodPost, path, nil)
	r.Body = io.NopCloser(&body)
	r.ContentLength = int64(body.Len())
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return c.send(r)
}

// badgeCount is the number of catalog badges; the test fails on a read error.
func badgeCount(t *testing.T) int {
	t.Helper()
	list, err := store.BadgeList()
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// badgeAuditRows counts the audit rows of action.
func badgeAuditRows(t *testing.T, action string) int {
	t.Helper()
	n := 0
	for _, r := range auditRows(t) {
		if r.Action == action {
			n++
		}
	}
	return n
}

// ownedBadges reads the badges and the worn grant seq of the player with row id.
func ownedBadges(t *testing.T, id int64) ([]store.OwnedBadge, int) {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.PlayerAccountLocked(id)
	if acc == nil {
		t.Fatalf("no player %d", id)
	}
	return append([]store.OwnedBadge(nil), acc.Badges...), acc.BadgeWorn
}

// staffAs makes a signed-in staff client of role (helper or moderator) through the owner's Settings page.
func staffAs(t *testing.T, fx *fixture, owner *client, identity, role string) *client {
	t.Helper()
	expect(t, owner.post("/settings/staff/add", url.Values{"csrf": {owner.csrf()}, "identity": {identity}, "role": {role}, "note": {"test"}}), http.StatusSeeOther)
	c := fx.client()
	c.signInDev(strings.TrimPrefix(identity, "dev-"))
	return c
}

// TestBadgesPageOwnerOnly: the page and every badge POST are the owner's: a moderator and a helper get 403, nothing changes;
// the owner sees the page with its limits and the upload, rename and remove forms.
func TestBadgesPageOwnerOnly(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	owner := fx.client()
	owner.signInDev("owner")
	mod := staffAs(t, fx, owner, "dev-mod", "moderator")
	helper := staffAs(t, fx, owner, "dev-vol", "helper")

	pic := adminBadgePNG(t, 24, 28, 1)
	for name, c := range map[string]*client{"moderator": mod, "helper": helper} {
		expect(t, c.get("/badges"), http.StatusForbidden)
		expect(t, postBadgeUpload(t, c, "/badges/add", c.csrf(), "Mine", pic), http.StatusForbidden)
		expect(t, c.post("/badges/official", url.Values{"csrf": {c.csrf()}, "name": {"Official"}}), http.StatusForbidden)
		expect(t, c.post("/badges/1980000000/rename", url.Values{"csrf": {c.csrf()}, "name": {"x"}}), http.StatusForbidden)
		expect(t, c.post("/badges/1980000000/remove", url.Values{"csrf": {c.csrf()}}), http.StatusForbidden)
		if n := badgeCount(t); n != 0 {
			t.Fatalf("%s changed the catalog (%d badges)", name, n)
		}
	}

	expect(t, owner.post("/badges/add", nil), http.StatusForbidden) // no CSRF token: refused by the owner's own check too
	page := owner.get("/badges")
	expect(t, page, http.StatusOK)
	if bad := inlineMarkup(page.body); len(bad) > 0 {
		t.Fatalf("inline markup: %v", bad)
	}
	for _, want := range []string{"No badges yet.", "at most 128×128 pixels and 64 KiB", "Add the game's official shield", `action="/badges/add"`} {
		if !strings.Contains(page.body, want) {
			t.Errorf("owner page lacks %q", want)
		}
	}
	if !strings.Contains(owner.get("/").body, `href="/badges"`) {
		t.Error("the owner's sidebar has no Badges entry")
	}
	if strings.Contains(mod.get("/").body, `href="/badges"`) {
		t.Error("a moderator's sidebar lists Badges")
	}
	expect(t, helper.get("/badges/1980000000/picture"), http.StatusForbidden)
	expect(t, mod.get("/badges/1980000000/picture"), http.StatusNotFound) // moderators may see pictures; this one is missing
}

// TestOwnerAddsRenamesAndRemovesBadge: an uploaded PNG becomes a badge with its audit row, its picture is served to staff as
// image/png, a rename and a remove are audited, and a remove takes the badge from a player who owns it.
func TestOwnerAddsRenamesAndRemovesBadge(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	c := fx.client()
	c.signInDev("owner")
	pic := adminBadgePNG(t, 24, 28, 7)

	added := postBadgeUpload(t, c, "/badges/add", c.csrf(), "Fan", pic)
	expect(t, added, http.StatusSeeOther)
	if loc := added.Header.Get("Location"); loc != "/badges?notice=badge-added" {
		t.Fatalf("add redirects to %q", loc)
	}
	list, err := store.BadgeList()
	if err != nil || len(list) != 1 || list[0].ID != store.CherryBadgeFirst || list[0].Name != "Fan" || list[0].Source != "" {
		t.Fatalf("catalog = %+v, err %v", list, err)
	}
	id := list[0].ID
	if !hasAudit(auditRows(t), "dev-owner", "badge-add", `"name":"Fan"`) {
		t.Fatal("no badge-add audit row")
	}

	pictureURL := "/badges/" + strconv.FormatInt(id, 10) + "/picture"
	served := c.get(pictureURL)
	expect(t, served, http.StatusOK)
	if ct := served.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("picture content type %q", ct)
	}
	if nosniff := served.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("picture nosniff = %q", nosniff)
	}
	if served.body != string(pic) {
		t.Fatal("the picture route does not serve the uploaded bytes")
	}
	page := c.get("/badges")
	for _, want := range []string{"Fan", `src="` + pictureURL + `"`, "uploaded"} {
		if !strings.Contains(page.body, want) {
			t.Errorf("badges page lacks %q", want)
		}
	}

	renamed := c.post("/badges/"+strconv.FormatInt(id, 10)+"/rename", url.Values{"csrf": {c.csrf()}, "name": {"Fan club"}})
	expect(t, renamed, http.StatusSeeOther)
	if loc := renamed.Header.Get("Location"); loc != "/badges?notice=badge-renamed" {
		t.Fatalf("rename redirects to %q", loc)
	}
	if list, _ := store.BadgeList(); len(list) != 1 || list[0].Name != "Fan club" {
		t.Fatalf("rename: %+v", list)
	}
	if !hasAudit(auditRows(t), "dev-owner", "badge-rename", `"to":"Fan club"`) {
		t.Fatal("no badge-rename audit row")
	}

	// A player who owns it loses it (and its worn mark) with the remove.
	player := seedPlayer(t, "dev-badge1", "5301", "Bea", 0)
	expect(t, c.post(playerURL(player)+"/badges/grant", url.Values{"csrf": {c.csrf()}, "badge": {strconv.FormatInt(id, 10)}}), http.StatusSeeOther)
	expect(t, c.post(playerURL(player)+"/badges/wear", url.Values{"csrf": {c.csrf()}, "seq": {"1"}}), http.StatusSeeOther)
	removed := c.post("/badges/"+strconv.FormatInt(id, 10)+"/remove", url.Values{"csrf": {c.csrf()}})
	expect(t, removed, http.StatusSeeOther)
	if loc := removed.Header.Get("Location"); loc != "/badges?notice=badge-removed" {
		t.Fatalf("remove redirects to %q", loc)
	}
	if n := badgeCount(t); n != 0 {
		t.Fatalf("catalog after remove has %d badges", n)
	}
	if owned, worn := ownedBadges(t, player); len(owned) != 0 || worn != 0 {
		t.Fatalf("player after remove: owned %+v worn %d", owned, worn)
	}
	expect(t, c.get(pictureURL), http.StatusNotFound)
	if !hasAudit(auditRows(t), "dev-owner", "badge-remove", `"owners":1`) {
		t.Fatal("no badge-remove audit row naming the one owner")
	}
}

// TestBadRefusalsStoreNothing: a PNG that is not one, a picture over the size or side limits, a bad name and an oversize
// form are refused, and nothing is stored or audited.
func TestBadRefusalsStoreNothing(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	c := fx.client()
	c.signInDev("owner")
	big := append(adminBadgePNG(t, 24, 28, 2), make([]byte, store.BadgePNGMax+6<<10)...) // a PNG with 70 KiB of trailing bytes
	wide := adminBadgePNG(t, store.BadgePNGSide+1, 4, 3)
	long := strings.Repeat("n", store.BadgeNameMax+1)
	cases := []struct {
		name, label string
		file        []byte
		want        int
	}{
		{"Good", "not a PNG", []byte("GIF89a"), http.StatusBadRequest},
		{"Good", "too large", big, http.StatusBadRequest},
		{"Good", "too wide", wide, http.StatusBadRequest},
		{"Good", "empty", nil, http.StatusBadRequest},
		{"", "empty name", adminBadgePNG(t, 24, 28, 4), http.StatusBadRequest},
		{long, "long name", adminBadgePNG(t, 24, 28, 4), http.StatusBadRequest},
		{"Huge", "oversize form", append(adminBadgePNG(t, 24, 28, 5), make([]byte, 2*store.BadgePNGMax)...), http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		r := postBadgeUpload(t, c, "/badges/add", c.csrf(), tc.name, tc.file)
		if r.StatusCode != tc.want {
			t.Errorf("%s: status %d, want %d; body %.200s", tc.label, r.StatusCode, tc.want, r.body)
		}
	}
	if n := badgeCount(t); n != 0 {
		t.Fatalf("refused uploads stored %d badges", n)
	}
	if n := badgeAuditRows(t, "badge-add"); n != 0 {
		t.Fatalf("refused uploads wrote %d badge-add rows", n)
	}
	if r := c.post("/badges/add", url.Values{"csrf": {c.csrf()}, "name": {"No file"}}); r.StatusCode != http.StatusBadRequest {
		t.Errorf("no file: status %d", r.StatusCode)
	}
	if r := c.post("/badges/abc/rename", url.Values{"csrf": {c.csrf()}, "name": {"x"}}); r.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: status %d", r.StatusCode)
	}
	if r := c.post("/badges/1980000999/remove", url.Values{"csrf": {c.csrf()}}); r.StatusCode != http.StatusNotFound {
		t.Errorf("remove unknown: status %d", r.StatusCode)
	}
}

// shieldArchive mounts a test asset store that holds the game's shield picture, the way store/badges_test.go does, and
// returns its bytes. The previous store is restored at cleanup.
func shieldArchive(t *testing.T) []byte {
	t.Helper()
	old := assets.Archive
	t.Cleanup(func() { assets.Archive = old })
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "UIImage_hd"), 0o755); err != nil {
		t.Fatal(err)
	}
	shield := adminBadgePNG(t, 24, 28, 9)
	if err := os.WriteFile(filepath.Join(folder, "UIImage_hd", "profile_popup_ico_badge.png"), shield, 0o644); err != nil {
		t.Fatal(err)
	}
	assets.Archive = assets.NewLocal(map[string][]string{"static/ui/": {folder}})
	return shield
}

// TestOfficialShieldAddsOnce: the game's shield is added once with the given name, its picture is read through the asset
// store, the button is then hidden and refused (409); without an asset store the add is refused with 409 and a reason.
func TestOfficialShieldAddsOnce(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	c := fx.client()
	c.signInDev("owner")

	old := assets.Archive
	t.Cleanup(func() { assets.Archive = old })
	assets.Archive = nil
	noStore := c.post("/badges/official", url.Values{"csrf": {c.csrf()}, "name": {"Official"}})
	expect(t, noStore, http.StatusConflict)
	if !strings.Contains(noStore.body, "original picture not available") {
		t.Fatalf("no-store refusal does not say why: %s", noStore.body)
	}
	if n := badgeCount(t); n != 0 {
		t.Fatalf("refused shield stored %d badges", n)
	}

	shield := shieldArchive(t)
	before := c.get("/badges").body
	if !strings.Contains(before, `action="/badges/official"`) {
		t.Fatal("the shield form is missing while the shield is not a badge")
	}
	added := c.post("/badges/official", url.Values{"csrf": {c.csrf()}, "name": {"Official"}})
	expect(t, added, http.StatusSeeOther)
	if loc := added.Header.Get("Location"); loc != "/badges?notice=badge-official-added" {
		t.Fatalf("shield redirects to %q", loc)
	}
	list, _ := store.BadgeList()
	if len(list) != 1 || list[0].Source != "ui:profile_popup_ico_badge.png" || list[0].Name != "Official" {
		t.Fatalf("catalog after the shield = %+v", list)
	}
	served := c.get("/badges/" + strconv.FormatInt(list[0].ID, 10) + "/picture")
	expect(t, served, http.StatusOK)
	if served.body != string(shield) {
		t.Fatal("the shield's picture route does not serve the game's file")
	}
	if !hasAudit(auditRows(t), "dev-owner", "badge-add", `"source":"ui:profile_popup_ico_badge.png"`) {
		t.Fatal("no audit row for the shield")
	}

	again := c.post("/badges/official", url.Values{"csrf": {c.csrf()}, "name": {"Official"}})
	expect(t, again, http.StatusConflict)
	page := c.get("/badges").body
	if strings.Contains(page, `action="/badges/official"`) || !strings.Contains(page, "already a badge in the catalog") {
		t.Fatal("the shield button is still offered after the shield was added")
	}
	if bad := inlineMarkup(page); len(bad) > 0 {
		t.Fatalf("inline markup: %v", bad)
	}
}

// TestPlayerBadgesGrantRevokeWear: a moderator grants, wears, takes off and revokes a badge on a player's page; each change is
// one audit row, a grant of an owned badge says so and writes nothing, and a missing owned badge is refused.
func TestPlayerBadgesGrantRevokeWear(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	owner := fx.client()
	owner.signInDev("owner")
	expect(t, owner.post("/badges/add", nil), http.StatusForbidden) // no token: refused
	fan := postBadgeUpload(t, owner, "/badges/add", owner.csrf(), "Fan", adminBadgePNG(t, 24, 28, 1))
	expect(t, fan, http.StatusSeeOther)
	list, _ := store.BadgeList()
	fanID := strconv.FormatInt(list[0].ID, 10)
	expect(t, postBadgeUpload(t, owner, "/badges/add", owner.csrf(), "Star", adminBadgePNG(t, 24, 28, 2)), http.StatusSeeOther)
	list, _ = store.BadgeList()
	starID := strconv.FormatInt(list[1].ID, 10)

	mod := staffAs(t, fx, owner, "dev-mod2", "moderator")
	player := seedPlayer(t, "dev-badge2", "5302", "Cy", 0)
	base := playerURL(player)

	granted := mod.post(base+"/badges/grant", url.Values{"csrf": {mod.csrf()}, "badge": {fanID}, "reason": {"event prize"}})
	expect(t, granted, http.StatusSeeOther)
	if loc := granted.Header.Get("Location"); loc != playerNotice(player, "badge-granted") {
		t.Fatalf("grant redirects to %q", loc)
	}
	expect(t, mod.post(base+"/badges/grant", url.Values{"csrf": {mod.csrf()}, "badge": {starID}}), http.StatusSeeOther)
	again := mod.post(base+"/badges/grant", url.Values{"csrf": {mod.csrf()}, "badge": {fanID}})
	expect(t, again, http.StatusSeeOther)
	if loc := again.Header.Get("Location"); loc != playerNotice(player, "badge-already-owned") {
		t.Fatalf("second grant redirects to %q", loc)
	}
	if n := badgeAuditRows(t, "badge-grant"); n != 2 {
		t.Fatalf("badge-grant rows = %d, want 2 (the owned re-grant writes none)", n)
	}
	if !hasAudit(auditRows(t), "dev-mod2", "badge-grant", `"reason":"event prize"`) {
		t.Fatal("no badge-grant audit row with the moderator's reason")
	}
	owned, worn := ownedBadges(t, player)
	if len(owned) != 2 || worn != 0 {
		t.Fatalf("after two grants: owned %+v worn %d", owned, worn)
	}

	page := mod.get(base).body
	for _, want := range []string{`id="badges"`, "Fan", "Star", "/badges/" + fanID + "/picture", "owns every badge in the catalog"} {
		if !strings.Contains(page, want) {
			t.Errorf("player page lacks %q", want)
		}
	}
	if bad := inlineMarkup(page); len(bad) > 0 {
		t.Fatalf("inline markup: %v", bad)
	}

	fanSeq := owned[0].Seq
	expect(t, mod.post(base+"/badges/wear", url.Values{"csrf": {mod.csrf()}, "seq": {strconv.Itoa(fanSeq)}}), http.StatusSeeOther)
	if _, worn := ownedBadges(t, player); worn != fanSeq {
		t.Fatalf("worn = %d, want %d", worn, fanSeq)
	}
	if !hasAudit(auditRows(t), "dev-mod2", "badge-wear", `"id":`+fanID) {
		t.Fatal("no badge-wear audit row naming the badge")
	}
	expect(t, mod.post(base+"/badges/wear", url.Values{"csrf": {mod.csrf()}, "seq": {"0"}}), http.StatusSeeOther)
	if _, worn := ownedBadges(t, player); worn != 0 {
		t.Fatalf("worn after take off = %d", worn)
	}
	expect(t, mod.post(base+"/badges/wear", url.Values{"csrf": {mod.csrf()}, "seq": {"99"}}), http.StatusNotFound)
	expect(t, mod.post(base+"/badges/wear", url.Values{"csrf": {mod.csrf()}, "seq": {"x"}}), http.StatusBadRequest)

	expect(t, mod.post(base+"/badges/wear", url.Values{"csrf": {mod.csrf()}, "seq": {strconv.Itoa(owned[1].Seq)}}), http.StatusSeeOther)
	revoked := mod.post(base+"/badges/revoke", url.Values{"csrf": {mod.csrf()}, "badge": {starID}, "reason": {"left the event"}})
	expect(t, revoked, http.StatusSeeOther)
	if loc := revoked.Header.Get("Location"); loc != playerNotice(player, "badge-revoked") {
		t.Fatalf("revoke redirects to %q", loc)
	}
	if owned, worn := ownedBadges(t, player); len(owned) != 1 || owned[0].ID != list[0].ID || worn != 0 {
		t.Fatalf("after revoking the worn Star: owned %+v worn %d", owned, worn)
	}
	if !hasAudit(auditRows(t), "dev-mod2", "badge-revoke", `"reason":"left the event"`) {
		t.Fatal("no badge-revoke audit row")
	}
	expect(t, mod.post(base+"/badges/revoke", url.Values{"csrf": {mod.csrf()}, "badge": {starID}}), http.StatusNotFound)
	expect(t, mod.post(base+"/badges/grant", url.Values{"csrf": {mod.csrf()}, "badge": {"1980000999"}}), http.StatusNotFound)

	// A helper cannot grant, revoke or wear, and a stale or missing token is refused.
	helper := staffAs(t, fx, owner, "dev-vol2", "helper")
	expect(t, helper.post(base+"/badges/grant", url.Values{"csrf": {helper.csrf()}, "badge": {starID}}), http.StatusForbidden)
	expect(t, helper.post(base+"/badges/revoke", url.Values{"csrf": {helper.csrf()}, "badge": {fanID}}), http.StatusForbidden)
	expect(t, helper.post(base+"/badges/wear", url.Values{"csrf": {helper.csrf()}, "seq": {"0"}}), http.StatusForbidden)
	expect(t, mod.post(base+"/badges/grant", url.Values{"csrf": {"wrong"}, "badge": {starID}}), http.StatusForbidden)
	if owned, _ := ownedBadges(t, player); len(owned) != 1 {
		t.Fatalf("refused changes changed the badges: %+v", owned)
	}
	expect(t, helper.get(base), http.StatusForbidden)
	expect(t, helper.get("/badges/"+fanID+"/picture"), http.StatusForbidden)
	expect(t, mod.get("/badges/"+fanID+"/picture"), http.StatusOK)
}

// TestBadgeSectionNeedsAnAvatar: an account with no avatar (aid "0") has no badge section and no link to one.
func TestBadgeSectionNeedsAnAvatar(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	owner := fx.client()
	owner.signInDev("owner")
	noAvatar := seedPlayer(t, "dev-badge3", "0", "Nobody", 0)
	page := owner.get(playerURL(noAvatar)).body
	if strings.Contains(page, `id="badges"`) || strings.Contains(page, `href="#badges"`) {
		t.Fatal("a player with no avatar shows a badge section")
	}
}

// TestBadgePagesPassTheScanner: the Badges page and a player page with badges render with no inline markup.
func TestBadgePagesPassTheScanner(t *testing.T) {
	fx := newFixture(t, settingsConfig(t))
	owner := fx.client()
	owner.signInDev("owner")
	expect(t, postBadgeUpload(t, owner, "/badges/add", owner.csrf(), "Scan", adminBadgePNG(t, 24, 28, 6)), http.StatusSeeOther)
	list, _ := store.BadgeList()
	player := seedPlayer(t, "dev-badge4", "5304", "Dee", 0)
	expect(t, owner.post(playerURL(player)+"/badges/grant", url.Values{"csrf": {owner.csrf()}, "badge": {strconv.FormatInt(list[0].ID, 10)}}), http.StatusSeeOther)
	checkPage(t, "/badges", owner.get("/badges"))
	checkPage(t, "/badges?notice=badge-added", owner.get("/badges?notice=badge-added"))
	checkPage(t, "player with badges", owner.get(playerURL(player)))
}
