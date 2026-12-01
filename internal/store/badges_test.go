package store

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cherry/internal/assets"
)

// badgeTestPNG is a w x h PNG whose one pixel carries shade, so two pictures of one size differ.
func badgeTestPNG(t *testing.T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: shade, G: 90, B: 200, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var badgeNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// badgeAuditRows is how many audit rows of action the database holds.
func badgeAuditRows(t *testing.T, d *DB, action string) int {
	t.Helper()
	var n int
	if err := d.View(func(q Querier) error {
		return q.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = ?`, action).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// badgeRowCount is how many meta rows carry key (a PNG row of a badge, or none).
func badgeRowCount(t *testing.T, d *DB, key string) int {
	t.Helper()
	var n int
	if err := d.View(func(q Querier) error {
		return q.QueryRow(`SELECT COUNT(*) FROM meta WHERE key = ?`, key).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBadgeCatalogAddRenameAndValidation(t *testing.T) {
	d := attachTestDB(t)
	first, err := AddBadge("  Fan  ", badgeTestPNG(t, 24, 28, 1), "owner", badgeNow)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if first.ID != CherryBadgeFirst || first.Name != "Fan" || first.By != "owner" || first.Source != "" || first.Created != "2026-12-01T09:00:00Z" {
		t.Fatalf("first badge = %+v", first)
	}
	if len(first.Hash) != 64 {
		t.Fatalf("hash %q is not a SHA-256 hex", first.Hash)
	}
	if got := BadgePath(first); got != "cherry/badge/cherry_badge_1980000000_"+first.Hash[:8]+".png" {
		t.Fatalf("path = %q", got)
	}
	second, err := AddBadge("Star", badgeTestPNG(t, 24, 28, 2), "owner", badgeNow)
	if err != nil || second.ID != CherryBadgeFirst+1 {
		t.Fatalf("second = %+v, %v; want the next id", second, err)
	}

	bad := map[string]struct {
		name string
		pic  []byte
	}{
		"empty name":      {"   ", badgeTestPNG(t, 8, 8, 1)},
		"41-rune name":    {strings.Repeat("x", BadgeNameMax+1), badgeTestPNG(t, 8, 8, 1)},
		"not a PNG":       {"Bad", []byte("GIF89a not a picture")},
		"too wide":        {"Bad", badgeTestPNG(t, BadgePNGSide+1, 8, 1)},
		"too tall":        {"Bad", badgeTestPNG(t, 8, BadgePNGSide+1, 1)},
		"over 64 KiB":     {"Bad", make([]byte, BadgePNGMax+1)},
		"empty picture":   {"Bad", nil},
		"unsafe name run": {"Bad́́́́́́́́́", badgeTestPNG(t, 8, 8, 1)},
	}
	for what, c := range bad {
		if _, err := AddBadge(c.name, c.pic, "owner", badgeNow); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: err = %v, want ErrBadInput", what, err)
		}
	}

	if err := RenameBadge(first.ID, "Star Fan", "owner"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := RenameBadge(9999, "Nope", "owner"); !errors.Is(err, ErrNoBadge) {
		t.Fatalf("rename unknown = %v, want ErrNoBadge", err)
	}
	list, err := BadgeList()
	if err != nil || len(list) != 2 || list[0].Name != "Star Fan" || list[1].ID != second.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got, err := BadgePNG(first.ID)
	if err != nil || !bytes.Equal(got, badgeTestPNG(t, 24, 28, 1)) {
		t.Fatalf("stored picture does not come back: %v", err)
	}
	if n := badgeAuditRows(t, d, "badge-add"); n != 2 {
		t.Fatalf("badge-add rows = %d, want 2", n)
	}
	if n := badgeAuditRows(t, d, "badge-rename"); n != 1 {
		t.Fatalf("badge-rename rows = %d, want 1", n)
	}

	// The catalog in memory is the database's list: a reload reads back the same entries.
	AccountsMu.Lock()
	before := append([]Badge(nil), badgeCat...)
	if err := loadBadgesLocked(d); err != nil {
		AccountsMu.Unlock()
		t.Fatal(err)
	}
	same := len(before) == len(badgeCat) && before[0] == badgeCat[0] && before[1] == badgeCat[1]
	AccountsMu.Unlock()
	if !same {
		t.Fatalf("reloaded catalog differs from memory")
	}
}

func TestBadgeRemoveRevokesAndUnwears(t *testing.T) {
	d := attachTestDB(t)
	gone, err := AddBadge("Gone", badgeTestPNG(t, 8, 8, 1), "owner", badgeNow)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := AddBadge("Kept", badgeTestPNG(t, 8, 8, 2), "owner", badgeNow)
	if err != nil {
		t.Fatal(err)
	}
	holder := &Account{AccessToken: "rm-holder", Aid: "501", Name: "H",
		Badges:       []OwnedBadge{{Seq: 1, ID: gone.ID, Got: "t"}, {Seq: 2, ID: kept.ID, Got: "t"}},
		BadgeWorn:    1,
		BadgeNextSeq: 2,
	}
	other := &Account{AccessToken: "rm-other", Aid: "502", Name: "O",
		Badges: []OwnedBadge{{Seq: 1, ID: gone.ID, Got: "t"}}}
	bystander := &Account{AccessToken: "rm-bystander", Aid: "503", Name: "B", Badges: []OwnedBadge{{Seq: 1, ID: kept.ID, Got: "t"}}, BadgeWorn: 1}
	restore, err := SwapAccountsForTest(map[string]*Account{"rm-holder": holder, "rm-other": other, "rm-bystander": bystander})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)

	if err := RemoveBadge(gone.ID, "owner"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := RemoveBadge(gone.ID, "owner"); !errors.Is(err, ErrNoBadge) {
		t.Fatalf("second remove = %v, want ErrNoBadge", err)
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	if len(holder.Badges) != 1 || holder.Badges[0].ID != kept.ID || holder.Badges[0].Seq != 2 {
		t.Fatalf("holder badges = %+v, want only the kept badge under its own seq", holder.Badges)
	}
	if holder.BadgeWorn != 0 {
		t.Fatalf("holder still wears seq %d after the revoke", holder.BadgeWorn)
	}
	if len(other.Badges) != 0 || other.BadgeWorn != 0 {
		t.Fatalf("other = %+v worn %d, want nothing", other.Badges, other.BadgeWorn)
	}
	if bystander.BadgeWorn != 1 || len(bystander.Badges) != 1 {
		t.Fatalf("bystander changed: %+v worn %d", bystander.Badges, bystander.BadgeWorn)
	}
	if badgeRowCount(t, d, badgePNGKey(gone.ID)) != 0 {
		t.Fatalf("the removed badge's picture row is still stored")
	}
	if len(badgeCat) != 1 || badgeCat[0].ID != kept.ID {
		t.Fatalf("catalog = %+v", badgeCat)
	}
	if n := badgeAuditRows(t, d, "badge-remove"); n != 1 {
		t.Fatalf("badge-remove rows = %d, want 1", n)
	}
}

func TestBadgeGrantWearAndIcon(t *testing.T) {
	attachTestDB(t)
	if _, err := AddBadge("One", badgeTestPNG(t, 8, 8, 1), "owner", badgeNow); err != nil {
		t.Fatal(err)
	}
	two, err := AddBadge("Two", badgeTestPNG(t, 8, 8, 2), "owner", badgeNow)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := SwapAccountsForTest(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	acc := &Account{Aid: "601", Name: "G"}

	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	if granted, err := GrantBadgeLocked(acc, CherryBadgeFirst, badgeNow); !granted || err != nil {
		t.Fatalf("grant one = %v, %v", granted, err)
	}
	if granted, err := GrantBadgeLocked(acc, CherryBadgeFirst, badgeNow); granted || err != nil {
		t.Fatalf("repeat grant = %v, %v; want a no-op", granted, err)
	}
	if _, err := GrantBadgeLocked(acc, 1980000999, badgeNow); !errors.Is(err, ErrNoBadge) {
		t.Fatalf("grant of an id not in the catalog = %v, want ErrNoBadge", err)
	}
	if _, err := GrantBadgeLocked(acc, two.ID, badgeNow); err != nil {
		t.Fatal(err)
	}
	if acc.BadgeNextSeq != 2 || len(acc.Badges) != 2 || acc.Badges[1].Seq != 2 {
		t.Fatalf("after two grants: next %d badges %+v", acc.BadgeNextSeq, acc.Badges)
	}

	if err := WearBadgeLocked(acc, 3); !errors.Is(err, ErrNoBadge) || acc.BadgeWorn != 0 {
		t.Fatalf("wear an unowned seq = %v worn %d", err, acc.BadgeWorn)
	}
	if got := BadgeIconLocked(acc); got != "" {
		t.Fatalf("icon with nothing worn = %q", got)
	}
	if err := WearBadgeLocked(acc, 2); err != nil {
		t.Fatalf("wear: %v", err)
	}
	if got := BadgeIconLocked(acc); got != BadgePath(Badge{ID: two.ID, Hash: two.Hash}) {
		t.Fatalf("icon = %q", got)
	}
	if err := WearBadgeLocked(acc, 0); err != nil || BadgeIconLocked(acc) != "" {
		t.Fatalf("unwear = %v, icon %q", err, BadgeIconLocked(acc))
	}

	// A worn badge that left the catalog shows no picture, and the seq stays owned.
	if err := WearBadgeLocked(acc, 2); err != nil {
		t.Fatal(err)
	}
	saved := badgeCat
	badgeCat = badgeCat[:1]
	if icon := BadgeIconLocked(acc); icon != "" {
		t.Fatalf("icon of a badge that left the catalog = %q", icon)
	}
	badgeCat = saved

	if !RevokeBadgeLocked(acc, two.ID) || acc.BadgeWorn != 0 || len(acc.Badges) != 1 {
		t.Fatalf("revoke: worn %d badges %+v", acc.BadgeWorn, acc.Badges)
	}
	if RevokeBadgeLocked(acc, two.ID) {
		t.Fatalf("a second revoke reported a badge it did not own")
	}
}

func TestBadgeSeeOnceAndIconOf(t *testing.T) {
	attachTestDB(t)
	if _, err := AddBadge("Seen", badgeTestPNG(t, 8, 8, 1), "owner", badgeNow); err != nil {
		t.Fatal(err)
	}
	holder := &Account{AccessToken: "see-tok", Aid: "701", Name: "S",
		Badges: []OwnedBadge{{Seq: 1, ID: CherryBadgeFirst, Got: "t"}}, BadgeWorn: 1, BadgeNextSeq: 1}
	restore, err := SwapAccountsForTest(map[string]*Account{"see-tok": holder})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)

	AccountsMu.Lock()
	if !SeeBadgesLocked(holder) || !holder.Badges[0].Seen {
		AccountsMu.Unlock()
		t.Fatalf("first see did not flip the mark")
	}
	if SeeBadgesLocked(holder) {
		AccountsMu.Unlock()
		t.Fatalf("second see changed something")
	}
	AccountsMu.Unlock()

	if icon := BadgeIconOf("701"); !strings.HasPrefix(icon, "cherry/badge/cherry_badge_1980000000_") {
		t.Fatalf("BadgeIconOf = %q", icon)
	}
	if icon := BadgeIconOf("9999"); icon != "" {
		t.Fatalf("BadgeIconOf unknown aid = %q", icon)
	}
}

// TestOriginalBadgeReadsTheAssetStore: an original badge stores no picture, serves the game file while its hash matches,
// and is refused for a file off the list or with no asset store.
func TestOriginalBadgeReadsTheAssetStore(t *testing.T) {
	d := attachTestDB(t)
	oldArchive := assets.Archive
	t.Cleanup(func() { assets.Archive = oldArchive })

	assets.Archive = nil
	if _, err := AddOriginalBadge("Shield", "profile_popup_ico_badge.png", "owner", badgeNow); !errors.Is(err, ErrNoOriginal) {
		t.Fatalf("no asset store: err = %v, want ErrNoOriginal", err)
	}

	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "UIImage_hd"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "UIImage_hd", "profile_popup_ico_badge.png")
	original := badgeTestPNG(t, 24, 28, 9)
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	assets.Archive = assets.NewLocal(map[string][]string{"static/ui/": {folder}})

	if _, err := AddOriginalBadge("Shield", "other.png", "owner", badgeNow); !errors.Is(err, ErrBadInput) {
		t.Fatalf("file off the list: err = %v, want ErrBadInput", err)
	}
	b, err := AddOriginalBadge("Shield", "profile_popup_ico_badge.png", "owner", badgeNow)
	if err != nil {
		t.Fatalf("add original: %v", err)
	}
	if b.Source != "ui:profile_popup_ico_badge.png" {
		t.Fatalf("source = %q", b.Source)
	}
	if n := badgeRowCount(t, d, badgePNGKey(b.ID)); n != 0 {
		t.Fatalf("an original badge wrote %d picture rows", n)
	}
	if got, err := BadgePNG(b.ID); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("serve original: %v", err)
	}

	if err := os.WriteFile(file, badgeTestPNG(t, 24, 28, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BadgePNG(b.ID); !errors.Is(err, ErrNoBadge) {
		t.Fatalf("changed original: err = %v, want ErrNoBadge", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := BadgePNG(b.ID); !errors.Is(err, ErrNoOriginal) {
		t.Fatalf("missing original: err = %v, want ErrNoOriginal", err)
	}
	if err := RemoveBadge(b.ID, "owner"); err != nil {
		t.Fatalf("remove original: %v", err)
	}
	if n := badgeRowCount(t, d, badgePNGKey(b.ID)); n != 0 {
		t.Fatalf("picture rows after removal = %d", n)
	}
}
