package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRecycleBinKeepsTheDiary: a deleted entry goes to the bin with its likes and comments, a deleted comment alone, and an edit
// puts the entry as it was there; each row has the author's avatar id and who did it. The entry lookup finds them, and the search
// filters them.
func TestRecycleBinKeepsTheDiary(t *testing.T) {
	socialDB(t)
	mediaDataDir(t)
	_, idAnn := staffAccount(t, "dev-k1", "9801", "Ann", 0)
	_, idBob := staffAccount(t, "dev-k2", "9802", "Bob", 0)
	pic := storeMediaFile(t, MediaDiary, "9801", "9801", "1760000501", "9801_1760000501")
	image := []DiaryImage{{ImageURL: DiaryDownloadPath + "?userid=9801&ctime=1760000501&oid=9801_1760000501"}}

	SocialMu.Lock()
	save := func(c SocialChange) {
		t.Helper()
		if err := SaveSocialLocked(c); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []DiaryPost{
		{DiaryNo: "1", AvatarID: "9801", Nickname: "Ann", RegDate: "1700000001000", Title: "Sea", Content: "Waves", Images: image},
		{DiaryNo: "2", AvatarID: "9802", Nickname: "Bob", RegDate: "1700000002000", Content: "plain"},
	} {
		DiaryPosts = append([]DiaryPost{p}, DiaryPosts...)
		save(SocialChange{Posts: []string{p.DiaryNo}, Scalars: true})
	}
	for _, c := range []DiaryComment{
		{CommentNo: "1", DiaryNo: "1", OwnerAvatarID: "9801", CommentAvatarID: "9802", Content: "rude", Date: "1700000003000"},
		{CommentNo: "2", DiaryNo: "1", OwnerAvatarID: "9801", CommentAvatarID: "9802", Content: "nice", Date: "1700000004000"},
		{CommentNo: "3", DiaryNo: "2", OwnerAvatarID: "9802", CommentAvatarID: "9801", Content: "hello", Date: "1700000005000"},
	} {
		DiaryComments = append(DiaryComments, c)
		save(SocialChange{Comments: []string{c.CommentNo}})
	}
	DiaryLikes = append(DiaryLikes, DiaryLike{LikeNo: "1", DiaryNo: "1", OwnerAvatarID: "9801", LikeAvatarID: "9802", LikeType: 2})
	save(SocialChange{Likes: []string{"1"}})
	err := EraseDiaryCommentLocked(0, "9801") // Ann deletes Bob's comment on her entry
	SocialMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// An edit that changes nothing keeps nothing; one that drops the photo keeps the version with it.
	for range 2 {
		if _, found, err := ModifyDiaryPost("9801", "1", func(p *DiaryPost) { p.Content, p.Images = "Calm", []DiaryImage{} }); err != nil || !found {
			t.Fatalf("edit: found %t, err %v", found, err)
		}
	}
	e, found, err := DiaryModEntry("1", 0, 10)
	if c := e.Comments; err != nil || !found || e.Entry.DeletedAt != "" || e.Entry.CommentCount != 2 || len(c) != 2 ||
		c[0].No != "2" || c[0].DeletedAt != "" || c[1].No != "1" || c[1].DeletedBy != "avatar:9801" {
		t.Fatalf("live entry 1 = %+v (found %t, err %v)", e, found, err)
	}
	if v := e.Versions; len(v) != 1 || e.Entry.EditCount != 1 || e.Entry.Content != "Calm" || e.Entry.HasPhotos || v[0].Kind != "version" ||
		v[0].Content != "Waves" || v[0].DeletedBy != "avatar:9801" || !slices.Equal(v[0].PhotoIDs, []int64{inBin(t, pic)}) {
		t.Fatalf("after one edit: %+v", e)
	}
	live, _, _, err := DiaryModSearch(DiaryModFilter{Posts: true, TextOnly: true, Text: "calm"}, 0, 10)
	if err != nil || len(live) != 1 || live[0].EditCount != 1 {
		t.Fatalf("entry 1 in the live list = %+v (err %v)", live, err)
	}
	if err := EraseDiaryPost("9801", "1"); err != nil {
		t.Fatal(err)
	}
	if err := RemovePlayerComment(idAnn, "3", "spam", "discord:77"); err != nil {
		t.Fatal(err)
	}
	if err := RemovePlayerPost(idBob, "2", "spam", "discord:77"); err != nil {
		t.Fatal(err)
	}
	if err := ReloadStores(); err != nil {
		t.Fatal(err)
	}
	if len(DiaryPosts)+len(DiaryComments)+len(DiaryLikes) != 0 {
		t.Fatalf("the game still has %d posts, %d comments, %d likes", len(DiaryPosts), len(DiaryComments), len(DiaryLikes))
	}

	e, found, err = DiaryModEntry("1", 1, 10)
	if p := e.Entry; err != nil || !found || p.DeletedAt == "" || p.DeletedBy != "avatar:9801" || p.AuthorAid != "9801" || p.Content != "Calm" ||
		p.CommentCount != 2 || len(e.Comments) != 1 || e.Comments[0].No != "1" || len(e.Versions) != 1 {
		t.Fatalf("deleted entry 1 = %+v (found %t, err %v)", e, found, err)
	}
	var likes int
	if err := attachedDB().View(func(q Querier) error {
		return q.QueryRow(`SELECT json_array_length(data, '$.likes') FROM deleted_diary WHERE aid = '9801' AND kind = 'post'`).Scan(&likes)
	}); err != nil || likes != 1 {
		t.Fatalf("entry 1 keeps %d likes (err %v), want 1", likes, err)
	}

	all := DiaryModFilter{Posts: true, Comments: true, Versions: true, WithPhotos: true, TextOnly: true}
	for _, tc := range []struct {
		name string
		edit func(*DiaryModFilter)
		want []string // newest delete first
	}{
		{"all", func(*DiaryModFilter) {}, []string{"post 2", "comment 3", "post 1", "comment 2", "version 1", "comment 1"}},
		{"posts", func(f *DiaryModFilter) { f.Comments, f.Versions = false, false }, []string{"post 2", "post 1"}},
		{"versions", func(f *DiaryModFilter) { f.Comments, f.Posts = false, false }, []string{"version 1"}},
		{"with photos", func(f *DiaryModFilter) { f.Comments, f.TextOnly = false, false }, []string{"version 1"}},
		{"text only", func(f *DiaryModFilter) { f.Comments, f.WithPhotos = false, false }, []string{"post 2", "post 1"}},
		{"nothing", func(f *DiaryModFilter) { f.Comments, f.Posts, f.Versions = false, false, false }, nil},
		{"posts by avatar id", func(f *DiaryModFilter) { f.Comments, f.Versions, f.Player = false, false, "9801" }, []string{"post 1"}},
		{"by name", func(f *DiaryModFilter) { f.Player = "bO" }, []string{"post 2", "comment 2", "comment 1"}},
		{"by text", func(f *DiaryModFilter) { f.Text = "wAves" }, []string{"version 1"}},
		{"by comment text", func(f *DiaryModFilter) { f.Text = "RUDE" }, []string{"comment 1"}},
	} {
		f := all
		tc.edit(&f)
		rows, total, err := BinSearch(f, 0, 10)
		var got []string
		for _, r := range rows {
			got = append(got, r.Kind+" "+r.No)
		}
		if err != nil || total != len(tc.want) || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v of %d (err %v), want %v", tc.name, got, total, err, tc.want)
		}
	}
	rows, total, err := BinSearch(all, 1, 2)
	if err != nil || total != 6 || len(rows) != 2 || rows[0].No != "3" || rows[0].DeletedBy != "staff:discord:77" || rows[1].CommentCount != 2 || rows[1].EditCount != 1 {
		t.Errorf("second page = %+v of %d (err %v)", rows, total, err)
	}
	if _, _, err := BinSearch(all, -1, 2); !errors.Is(err, ErrBadInput) {
		t.Errorf("negative offset: %v", err)
	}
}

// inBin fails the test unless the picture is in the Recycle Bin: row and file stay, the game does not serve it and its owner
// cannot use it. It returns the row id.
func inBin(t *testing.T, f MediaFile) int64 {
	t.Helper()
	row, found, err := MediaRowByFile(f.File)
	if err != nil || !found || row.Binned == "" || row.BinnedBy == "" || !onDisk(t, f) || !PictureHidden(f.File) {
		t.Fatalf("picture %s is not in the bin: row %+v (found %t, err %v), on disk %t, hidden %t", f.File, row, found, err, onDisk(t, f), PictureHidden(f.File))
	}
	return row.ID
}

// TestBinnedPictures: a picture of the bin survives the clean-up, cannot be posted again, has left the live lists and is listed in
// the bin, the last one first. Only PurgeBinnedMedia deletes it, and it takes nothing that is not in the bin.
// TestBinSearchPlayerDigitsAreAvatarIDs: a digits-only Player finds the deleted posts of that avatar id only, not those of an
// author whose name contains the digits.
func TestBinSearchPlayerDigitsAreAvatarIDs(t *testing.T) {
	socialDB(t)
	staffAccount(t, "dev-bd1", "9810", "Mia10", 0)
	staffAccount(t, "dev-bd2", "10", "Pat", 0)
	SocialMu.Lock()
	for _, p := range []DiaryPost{
		{DiaryNo: "1", AvatarID: "9810", Nickname: "Mia10", RegDate: "1700000001000", Content: "by mia"},
		{DiaryNo: "2", AvatarID: "10", Nickname: "Pat", RegDate: "1700000002000", Content: "by pat"},
	} {
		DiaryPosts = append([]DiaryPost{p}, DiaryPosts...)
		if err := SaveSocialLocked(SocialChange{Posts: []string{p.DiaryNo}, Scalars: true}); err != nil {
			SocialMu.Unlock()
			t.Fatal(err)
		}
	}
	SocialMu.Unlock()
	if err := EraseDiaryPost("9810", "1"); err != nil {
		t.Fatal(err)
	}
	if err := EraseDiaryPost("10", "2"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		player string
		want   []string
	}{
		{"10", []string{"post:2"}},
		{"mia", []string{"post:1"}},
	} {
		rows, _, err := BinSearch(DiaryModFilter{Posts: true, TextOnly: true, Player: tc.player}, 0, 10)
		if err != nil || !slices.Equal(diaryRowKeys(rows), tc.want) {
			t.Errorf("bin player %q = %v (err %v), want %v", tc.player, diaryRowKeys(rows), err, tc.want)
		}
	}
}

func TestBinnedPictures(t *testing.T) {
	attachTestDB(t)
	ResetSocial()
	t.Cleanup(ResetSocial)
	mediaDataDir(t)
	_, id := staffAccount(t, "dev-bp", "9811", "Cleo", 0)
	var pics []MediaFile
	for _, ctime := range []string{"1760000601", "1760000602", "1760000603"} {
		pics = append(pics, storeMediaFile(t, MediaDiary, "9811", "9811", ctime, "9811_"+ctime))
	}
	for _, i := range []int{1, 0} {
		if err := RemovePlayerMedia(id, pics[i].ID, "rule 4", "discord:9"); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemovePlayerMedia(id, pics[0].ID, "again", "discord:9"); !errors.Is(err, ErrNoItem) {
		t.Fatalf("second removal: %v, want ErrNoItem", err)
	}
	if MediaOwnedBy(DiaryDownloadPath+"?userid=9811&ctime=1760000601&oid=9811_1760000601", "9811") {
		t.Fatal("the owner can post a removed picture again")
	}
	if _, err := attachedDB().write.Exec(`UPDATE media_files SET binned = '2026-01-0' || (CASE id WHEN ? THEN 2 ELSE 1 END) || 'T00:00:00Z' WHERE binned <> ''`, pics[0].ID); err != nil {
		t.Fatal(err)
	}
	list := func(f PictureFilter, before int64, want ...int64) {
		t.Helper()
		rows, err := MediaSearch(f, before, 10)
		var got []int64
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%+v before %d: %v (err %v), want %v", f, before, got, err, want)
		}
	}
	list(PictureFilter{Player: "9811"}, 0, pics[2].ID)
	list(PictureFilter{Player: "9811", Binned: true}, 0, pics[0].ID, pics[1].ID)
	list(PictureFilter{Binned: true}, pics[0].ID, pics[1].ID)
	if own, err := PlayerMedia(id, 10); err != nil || len(own) != 1 {
		t.Fatalf("pictures on the player page = %+v (err %v), want the one not in the bin", own, err)
	}

	if err := PurgeBinnedMedia(pics[2].ID, "", "dev-owner"); !errors.Is(err, ErrNoItem) {
		t.Fatalf("purge of a picture outside the bin: %v, want ErrNoItem", err)
	}
	if _, _, _, err := PruneStaleMedia(time.Now().Add(48*time.Hour), time.Hour); err != nil {
		t.Fatal(err)
	}
	inBin(t, pics[1])
	if err := PurgeBinnedMedia(pics[0].ID, "illegal", "dev-owner"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := MediaRowByFile(pics[0].File); found || onDisk(t, pics[0]) {
		t.Fatal("a purged picture keeps its row or its file")
	}
	rows, err := AuditRows(0, 1)
	if err != nil || len(rows) != 1 || rows[0].Action != "purge-media" || rows[0].Target != "avatar:9811" || !strings.Contains(rows[0].Detail, "illegal") {
		t.Fatalf("audit of the purge = %+v (err %v)", rows, err)
	}
	inBin(t, pics[1])
}

// TestMigrationV14ToV15KeepsPictures: the pictures of a v14 database carry over outside the bin, and the bin starts empty.
func TestMigrationV14ToV15KeepsPictures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cherry.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(raw, 14); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO media_files (kind, owner, file, size, created) VALUES ('diary', '1001', 'a.img', 5, '2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.View(func(q Querier) error {
		f, found, err := mediaRow(q, "file", "a.img")
		if err != nil || !found || f.Owner != "1001" || f.Size != 5 || f.Binned != "" || f.BinnedBy != "" {
			t.Errorf("picture after the migration = %+v (found %t)", f, found)
		}
		var n int
		if err == nil {
			err = q.QueryRow(`SELECT COUNT(*) FROM deleted_diary`).Scan(&n)
		}
		if n != 0 {
			t.Errorf("the bin starts with %d rows", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
