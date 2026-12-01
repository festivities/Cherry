package lpn

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestWornBadgeRidesTheAvatarMessages: the worn badge's picture path goes in every avatar message that names a badge
// (SQUARE _AvatarInfo f12, LPNP _AvatarInfoResult f12, CIRCLE AvatarInfo f10, GAMEBASE PlayerProfileInfo f3). With no badge
// worn each field is absent, not empty.
func TestWornBadgeRidesTheAvatarMessages(t *testing.T) {
	testutil.UseDatabase(t)
	var pngBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.NRGBA{R: 9, G: 9, B: 9, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	badge, err := store.AddBadge("Fan", pngBuf.Bytes(), "owner", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	path := store.BadgePath(badge)
	wearing := &store.Account{AccessToken: "bw-wear", SessionKey: "sk", Aid: "1401", Name: "Wear", Gender: "FEMALE",
		Badges: []store.OwnedBadge{{Seq: 1, ID: badge.ID, Got: "t"}}, BadgeWorn: 1, BadgeNextSeq: 1}
	bare := &store.Account{AccessToken: "bw-bare", SessionKey: "sk", Aid: "1402", Name: "Bare", Gender: "FEMALE"}
	testutil.InstallAccounts(t, map[string]*store.Account{"bw-wear": wearing, "bw-bare": bare})

	for _, c := range []struct {
		what  string
		field uint64
		build func(aid uint64) []byte
	}{
		{"SQUARE _AvatarInfo", 12, func(aid uint64) []byte { return squareAvatarInfo(aid) }},
		{"LPNP _AvatarInfoResult", 12, func(aid uint64) []byte { return partyAvatarInfo(aid) }},
		{"CIRCLE AvatarInfo", 10, func(aid uint64) []byte { return circleAvatarInfo(aid) }},
		{"GAMEBASE PlayerProfileInfo", 3, func(aid uint64) []byte { return playerProfileInfo(aid) }},
	} {
		got, found, ok := pbBytesField(c.build(1401), c.field)
		if !ok || !found || string(got) != path {
			t.Errorf("%s worn: field %d = %q found %v ok %v, want %q", c.what, c.field, got, found, ok, path)
		}
		if _, found, ok := pbBytesField(c.build(1402), c.field); !ok || found {
			t.Errorf("%s bare: field %d found %v ok %v, want absent", c.what, c.field, found, ok)
		}
	}
}
