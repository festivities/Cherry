package web

import (
	"bytes"
	"image/png"
	"net/http"
	"path/filepath"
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
	acc.Skin = "005"
	decorReq(t, "", http.MethodGet, path(), "")
	if files, _ := filepath.Glob(filepath.Join(thumbs.DpCacheDir, "avatar", "9651", "*")); len(files) != 1 {
		t.Fatalf("an avatar keeps one cached picture, found %d", len(files))
	}
}
