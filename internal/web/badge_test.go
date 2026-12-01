package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cherry/internal/assets"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// badgeWebPNG is a small PNG whose one pixel carries shade (two of one size differ, so their hashes do).
func badgeWebPNG(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 28))
	img.Set(0, 0, color.NRGBA{R: shade, G: 40, B: 160, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// badgeFixture: the database, two catalog badges (Fan, Star) and the owner dp-badge (aid 1301). The owner was granted Star
// as seq 1 (worn) and Fan as seq 2, and holds a grant of an id that is not in the catalog, which must never be listed.
func badgeFixture(t *testing.T) (fan, star store.Badge) {
	t.Helper()
	testutil.UseDatabase(t)
	var err error
	fan, err = store.AddBadge("Fan", badgeWebPNG(t, 1), "owner", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	star, err = store.AddBadge("Star", badgeWebPNG(t, 2), "owner", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	owner := &store.Account{AccessToken: "dp-badge", SessionKey: "sk", Aid: "1301", Name: "Hana",
		Badges: []store.OwnedBadge{
			{Seq: 1, ID: star.ID, Got: "2026-12-01T09:00:00Z"},
			{Seq: 2, ID: fan.ID, Got: "2026-12-01T09:01:00Z"},
			{Seq: 3, ID: store.CherryBadgeLast, Got: "2026-12-01T09:02:00Z"},
		},
		BadgeWorn: 1, BadgeNextSeq: 3}
	testutil.InstallAccounts(t, map[string]*store.Account{"dp-badge": owner})
	return fan, star
}

// invenItems decodes the mileage list reply and returns its raw result object too.
func invenItems(t *testing.T, rec *httptest.ResponseRecorder) (items []map[string]any, raw map[string]any) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("mileage status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	list, _ := body.Result["items"].([]any)
	for _, it := range list {
		items = append(items, it.(map[string]any))
	}
	return items, body.Result
}

func TestMileageInvenListsBadgesInGrantOrder(t *testing.T) {
	fan, star := badgeFixture(t)
	items, raw := invenItems(t, socialTestRequestAs(t, "dp-badge", http.MethodGet, "/v4/mileage/inven/items?timestamp=0&page=-1&size=-1", ""))
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 (the badge outside the catalog is not listed)", len(items))
	}
	if raw["totalCount"] != "2" || raw["nextCursor"] != "" || raw["previousCursor"] != "" {
		t.Fatalf("totals = %v", raw)
	}
	want := []map[string]any{
		{"inventorySeq": "1", "itemCode": "cherry_badge_" + strconv.FormatInt(star.ID, 10), "itemName": "Star",
			"itemImagePath": store.BadgePath(star), "itemDpImagePath": store.BadgePath(star), "itemType": "BADGE",
			"categoryCode": "BADGE", "price": "0", "nowSetYn": true, "newArrival": true},
		{"inventorySeq": "2", "itemCode": "cherry_badge_" + strconv.FormatInt(fan.ID, 10), "itemName": "Fan",
			"itemImagePath": store.BadgePath(fan), "itemDpImagePath": store.BadgePath(fan), "itemType": "BADGE",
			"categoryCode": "BADGE", "price": "0", "nowSetYn": false, "newArrival": true},
	}
	for i, w := range want {
		for k, v := range w {
			if items[i][k] != v {
				t.Errorf("item %d %s = %#v, want %#v", i, k, items[i][k], v)
			}
		}
		if len(items[i]) != len(w) {
			t.Errorf("item %d has %d keys, want %d: %v", i, len(items[i]), len(w), items[i])
		}
	}

	// Listing marks the badges seen: the next list shows no new arrival, and the worn one stays worn.
	again, _ := invenItems(t, socialTestRequestAs(t, "dp-badge", http.MethodGet, "/v4/mileage/inven/items", ""))
	for _, it := range again {
		if it["newArrival"] != false {
			t.Fatalf("second list still marks %v as new", it["itemName"])
		}
	}
	if again[0]["nowSetYn"] != true {
		t.Fatalf("second list lost the worn mark")
	}
}

func TestMileageInvenUnknownSessionIsTheEmptyList(t *testing.T) {
	badgeFixture(t)
	rec := serve(t, http.MethodGet, "/v4/mileage/inven/items?timestamp=0&page=-1&size=-1")
	const want = `{"result":{"items":[],"totalCount":"0","nextCursor":"","previousCursor":""}}`
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("unknown session = %d %s, want the empty list", rec.Code, rec.Body.String())
	}
}

func TestAvatarProfileSaveWearsAndUnwearsBadges(t *testing.T) {
	fan, star := badgeFixture(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	save := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		return socialTestRequestAs(t, "dp-badge", http.MethodPost, "/v4/avatar/1301/profile", body)
	}
	worn := func() string {
		t.Helper()
		acc, ok := store.AccountByAvatarID("1301")
		if !ok {
			t.Fatal("owner missing")
		}
		return acc.BadgeIcon
	}
	if rec := save(`{"name":"Hana","intro":"first","bg":"x","badgeIconNo":"2"}`); rec.Code != http.StatusOK || rec.Body.String() != `{"result":true}` {
		t.Fatalf("wear fan = %d %s", rec.Code, rec.Body.String())
	}
	if got := worn(); got != store.BadgePath(fan) {
		t.Fatalf("worn after seq 2 = %q, want the Fan picture", got)
	}
	if rec := save(`{"name":"Hana","intro":"second","badgeIconNo":"-1"}`); rec.Code != http.StatusOK {
		t.Fatalf("unwear = %d", rec.Code)
	}
	if worn() != "" {
		t.Fatalf("worn after -1 = %q, want none", worn())
	}
	save(`{"name":"Hana","intro":"third","badgeIconNo":1}`) // a number is taken too
	if got := worn(); got != store.BadgePath(star) {
		t.Fatalf("worn after numeric 1 = %q, want the Star picture", got)
	}
	logged.Reset()
	if rec := save(`{"name":"Hana","intro":"kept","badgeIconNo":"9"}`); rec.Code != http.StatusOK {
		t.Fatalf("unknown seq must not fail the save: %d %s", rec.Code, rec.Body.String())
	}
	if got := worn(); got != store.BadgePath(star) {
		t.Fatalf("an unknown seq changed the worn badge to %q", got)
	}
	if !strings.Contains(logged.String(), "cherry: badge wear refused aid=1301 value=9") {
		t.Fatalf("no refusal line for seq 9: %q", logged.String())
	}
	logged.Reset()
	save(`{"name":"Hana","intro":"kept","badgeIconNo":"0"}`)
	save(`{"name":"Hana","intro":"kept","badgeIconNo":"abc"}`)
	if got := worn(); got != store.BadgePath(star) {
		t.Fatalf("a refused value changed the worn badge to %q", got)
	}
	if !strings.Contains(logged.String(), "value=0") || !strings.Contains(logged.String(), "value=bad") {
		t.Fatalf("refusals not logged: %q", logged.String())
	}
	// Absent: the worn badge stays, and the intro is still saved.
	if rec := save(`{"name":"Hana","intro":"no badge key"}`); rec.Code != http.StatusOK || worn() != store.BadgePath(star) {
		t.Fatalf("absent badgeIconNo: status %d worn %q", rec.Code, worn())
	}
	profile := diaryProfileResult(t, serve(t, http.MethodGet, "/v4/profile/1301"))
	if profile["intro"] != "no badge key" {
		t.Fatalf("intro = %v, want the save's intro", profile["intro"])
	}
}

// TestProfileAndAvatarRepliesCarryTheWornBadge: the profile and avatar replies name the same picture the Diary list sends
// as itemImagePath, which the Profile Edit screen compares to preselect the badge.
func TestProfileAndAvatarRepliesCarryTheWornBadge(t *testing.T) {
	badgeFixture(t)
	items, _ := invenItems(t, socialTestRequestAs(t, "dp-badge", http.MethodGet, "/v4/mileage/inven/items", ""))
	wantPicture := items[0]["itemImagePath"]

	profile := diaryProfileResult(t, serve(t, http.MethodGet, "/v4/profile/1301"))
	if profile["badgeIcon"] != wantPicture {
		t.Fatalf("profile badgeIcon = %v, want %v", profile["badgeIcon"], wantPicture)
	}
	avatar := serve(t, http.MethodGet, "/v4/avatar/1301")
	var avatarBody struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(avatar.Body.Bytes(), &avatarBody); err != nil || avatar.Code != http.StatusOK {
		t.Fatalf("avatar = %d %s", avatar.Code, avatar.Body.String())
	}
	if avatarBody.Result["badgeIcon"] != wantPicture {
		t.Fatalf("avatar badgeIcon = %v, want %v", avatarBody.Result["badgeIcon"], wantPicture)
	}

	// Take the badge off: both replies stop naming it (the profile sends an empty string, the avatar leaves the key out).
	if rec := socialTestRequestAs(t, "dp-badge", http.MethodPost, "/v4/avatar/1301/profile", `{"name":"Hana","intro":"","badgeIconNo":"-1"}`); rec.Code != http.StatusOK {
		t.Fatalf("unwear = %d", rec.Code)
	}
	profile = diaryProfileResult(t, serve(t, http.MethodGet, "/v4/profile/1301"))
	if profile["badgeIcon"] != "" {
		t.Fatalf("profile badgeIcon after unwear = %v", profile["badgeIcon"])
	}
	avatar = serve(t, http.MethodGet, "/v4/avatar/1301")
	if strings.Contains(avatar.Body.String(), "badgeIcon") {
		t.Fatalf("avatar still names a badge after unwear: %s", avatar.Body.String())
	}
}

// TestBadgePictureRoute: an uploaded badge answers 200 with its PNG, a wrong hash or id answers 404, and the plain port
// answers the picture with and without the /img/read/ prefix. A removed badge answers 404.
func TestBadgePictureRoute(t *testing.T) {
	fan, _ := badgeFixture(t)
	file := strings.TrimPrefix(store.BadgePath(fan), "cherry/badge/")
	want := badgeWebPNG(t, 1)

	rec := serve(t, http.MethodGet, "/cherry/badge/"+file)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), want) {
		t.Fatalf("HTTPS picture = %d %q len %d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "max-age=31536000") {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if rec := serve(t, http.MethodGet, "/cherry/badge/cherry_badge_"+strconv.FormatInt(fan.ID, 10)+"_00000000.png"); rec.Code != http.StatusNotFound {
		t.Fatalf("wrong hash = %d, want 404", rec.Code)
	}
	if rec := serve(t, http.MethodGet, "/cherry/badge/cherry_badge_1980000999_"+fan.Hash[:8]+".png"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d, want 404", rec.Code)
	}
	for _, path := range []string{"/img/read/cherry/badge/" + file, "/cherry/badge/" + file} {
		plain := httptest.NewRecorder()
		NewPlainMux().ServeHTTP(plain, httptest.NewRequest(http.MethodGet, path, nil))
		if plain.Code != http.StatusOK || !bytes.Equal(plain.Body.Bytes(), want) {
			t.Fatalf("plain port %s = %d", path, plain.Code)
		}
	}
	plainWrong := httptest.NewRecorder()
	NewPlainMux().ServeHTTP(plainWrong, httptest.NewRequest(http.MethodGet, "/img/read/cherry/badge/cherry_badge_1980000000_00000000.png", nil))
	if plainWrong.Code != http.StatusNotFound {
		t.Fatalf("plain wrong hash = %d, want 404", plainWrong.Code)
	}

	if err := store.RemoveBadge(fan.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, http.MethodGet, "/cherry/badge/"+file); rec.Code != http.StatusNotFound {
		t.Fatalf("removed badge = %d, want 404", rec.Code)
	}
}

// TestOriginalBadgePictureIsReadThroughTheAssetStore: the game's own picture serves while its bytes hash to the badge;
// a changed file answers 404 and nothing is written.
func TestOriginalBadgePictureIsReadThroughTheAssetStore(t *testing.T) {
	testutil.UseDatabase(t)
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "UIImage_hd"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "UIImage_hd", "profile_popup_ico_badge.png")
	original := badgeWebPNG(t, 5)
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.SetArchive(t, map[string][]string{"static/ui/": {folder}})
	if assets.Archive == nil {
		t.Fatal("no asset store for the test")
	}
	badge, err := store.AddOriginalBadge("Official", "profile_popup_ico_badge.png", "owner", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("add original: %v", err)
	}
	name := strings.TrimPrefix(store.BadgePath(badge), "cherry/badge/")
	if rec := serve(t, http.MethodGet, "/cherry/badge/"+name); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), original) {
		t.Fatalf("original picture = %d", rec.Code)
	}
	if err := os.WriteFile(file, badgeWebPNG(t, 6), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, http.MethodGet, "/cherry/badge/"+name); rec.Code != http.StatusNotFound {
		t.Fatalf("changed original = %d, want 404", rec.Code)
	}
}
