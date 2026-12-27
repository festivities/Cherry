package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
	"cherry/internal/thumbs"
)

// TestAvatarPictureRoute: the picture's path changes with the outfit, an old path still answers with the current look, and
// an avatar that cannot be drawn falls back to a picture instead of an error.
func TestAvatarPictureRoute(t *testing.T) {
	acc := &store.Account{AccessToken: "ap-tok", Aid: "9651", Name: "Look", Gender: "FEMALE", Skin: "003", ItemCodes: []string{"CUTO0006Q", "CUPA0004W"}}
	installSocialTestAccounts(t, map[string]*store.Account{"ap-tok": acc})
	oldCache := thumbs.DpCacheDir
	thumbs.DpCacheDir = t.TempDir()
	t.Cleanup(func() { thumbs.DpCacheDir = oldCache })
	path := func() string {
		snap, ok := store.AccountByAvatarID("9651")
		if !ok {
			t.Fatal("no account")
		}
		return "/" + avatarPicturePath(snap)
	}
	first := path()
	if !strings.HasPrefix(first, "/cherry/avatar/9651-") || first != path() {
		t.Fatalf("path = %q", first)
	}
	acc.ItemCodes = []string{"CUTO0006Q"}
	second := path()
	acc.Skin = "004"
	third := path()
	acc.DyeColors = map[string][]store.DyeColor{"CUTO0006Q": {{ColorCode: "#102030"}}}
	if fourth := path(); second == first || third == second || fourth == third {
		t.Fatalf("the path must change with items, skin and dye: %q %q %q %q", first, second, third, fourth)
	}
	for _, bad := range []string{"/cherry/avatar/", "/cherry/avatar/9651.png", "/cherry/avatar/x-1.png", "/cherry/avatar/404404-1.png", first + "x"} {
		if g := decorReq(t, "", http.MethodGet, bad, ""); g.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d", bad, g.Code)
		}
	}
	if !plainPathAllowed("/img/read" + first) {
		t.Fatal("iOS fetches the picture on the plain port")
	}

	testutil.RequireArchive(t)
	cur := decorReq(t, "", http.MethodGet, path(), "")
	img, err := png.Decode(bytes.NewReader(cur.Body.Bytes()))
	if cur.Code != http.StatusOK || err != nil || img.Bounds().Dx() != thumbs.AvatarPictureSize || !strings.Contains(cur.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("picture = %d %v %q", cur.Code, err, cur.Header().Get("Cache-Control"))
	}
	stale := decorReq(t, "", http.MethodGet, first, "")
	if stale.Code != http.StatusOK || !bytes.Equal(stale.Body.Bytes(), cur.Body.Bytes()) || stale.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("old path = %d %q", stale.Code, stale.Header().Get("Cache-Control"))
	}
	for i := range 25 { // 25 looks, 20 kept
		acc.DyeColors = map[string][]store.DyeColor{"CUTO0006Q": {{ColorCode: fmt.Sprintf("#1020%02d", i)}}}
		decorReq(t, "", http.MethodGet, path(), "")
	}
	if files, _ := filepath.Glob(filepath.Join(thumbs.DpCacheDir, "avatar", "9651", "*")); len(files) != 20 {
		t.Fatalf("an avatar keeps 20 cached pictures, found %d", len(files))
	}
}

// TestGuestbookEntryKeepsItsOutfit: an entry shows what its writer wore when they wrote it, also after a change of clothes
// and a reload; an entry without a kept look follows the outfit; the profile's own picture is always the current one.
func TestGuestbookEntryKeepsItsOutfit(t *testing.T) {
	writer := &store.Account{AccessToken: "gl-w", Aid: "9661", Name: "Writer", Gender: "FEMALE", Skin: "003",
		ItemCodes: []string{"CUTO0006Q", "CUPA0004W"}, DyeColors: map[string][]store.DyeColor{"CUTO0006Q": {{ColorCode: "#102030"}}}}
	installSocialTestAccounts(t, map[string]*store.Account{"gl-w": writer, "gl-h": {AccessToken: "gl-h", Aid: "9662", Name: "Host"}})
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	testutil.UseDatabase(t)
	oldCache := thumbs.DpCacheDir
	thumbs.DpCacheDir = t.TempDir()
	t.Cleanup(func() { thumbs.DpCacheDir = oldCache })

	now := func() string {
		snap, _ := store.AccountByAvatarID("9661")
		return avatarPicturePath(snap)
	}
	write := func() {
		t.Helper()
		if rec := diaryCall(t, "gl-w", dsPost, "/v4/guestbook/write", `{"hostAvtNo":"9662","guestAvtNo":"9661","content":"hi","secret":false}`); rec.Code != http.StatusOK {
			t.Fatalf("write = %d %s", rec.Code, rec.Body.String())
		}
	}
	list := func() []string {
		t.Helper()
		var out struct {
			Result struct {
				Items []store.GuestbookRow `json:"items"`
			} `json:"result"`
		}
		rec := diaryCall(t, "", dsGet, "/v4/guestbook3/list/9662/?lastSeq=-1&size=10", "")
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
		}
		var got []string
		for _, r := range out.Result.Items {
			got = append(got, r.GuestWholeProfile)
		}
		return got
	}

	wear := func(skin string, codes ...string) {
		t.Helper()
		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		writer.Skin, writer.ItemCodes, writer.DyeColors = skin, codes, nil
		if err := store.SaveLocked(nil, writer); err != nil {
			t.Fatal(err)
		}
	}

	first := now()
	write()
	wear("004", "CUTO0006Q")
	second := now()
	write()
	wear("005", "CUTO0006Q")
	third := now()
	if got := list(); first == second || second == third || !slices.Equal(got, []string{second, first}) {
		t.Fatalf("entries = %q, want %q", got, []string{second, first})
	}
	if err := store.ReloadSocial(); err != nil {
		t.Fatal(err)
	}
	if got := list(); !slices.Equal(got, []string{second, first}) {
		t.Fatalf("entries after a reload = %q", got)
	}
	if rec := diaryCall(t, "gl-w", dsGet, "/v4/profile/9661", ""); !strings.Contains(rec.Body.String(), third) {
		t.Fatalf("the profile must show the current outfit: %s", rec.Body.String())
	}
	store.SocialMu.Lock()
	store.GuestbookEntries[0].Look = nil // an entry from before looks were kept
	store.SocialMu.Unlock()
	if got := list(); !slices.Equal(got, []string{third, first}) {
		t.Fatalf("an old entry must follow the outfit: %q", got)
	}

	testutil.RequireArchive(t)
	kept, cur := decorReq(t, "", http.MethodGet, "/"+first, ""), decorReq(t, "", http.MethodGet, "/"+third, "")
	for _, g := range []*httptest.ResponseRecorder{kept, cur} {
		if g.Code != http.StatusOK || !strings.Contains(g.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("picture = %d %q", g.Code, g.Header().Get("Cache-Control"))
		}
	}
	if bytes.Equal(kept.Body.Bytes(), cur.Body.Bytes()) {
		t.Fatal("the entry's picture must show the outfit it was written in")
	}
}
