package store

import (
	"errors"
	"slices"
	"testing"
)

// TestDeletedDiaryIsKept: a deleted entry goes to deleted_diary with its likes and comments, a deleted comment alone; each row
// has the author's avatar id and who deleted it. The entry lookup finds them, and the search filters them.
func TestDeletedDiaryIsKept(t *testing.T) {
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

	entry, comments, found, err := DiaryModEntry("1", 0, 10)
	if err != nil || !found || entry.DeletedAt != "" || entry.CommentCount != 2 || len(comments) != 2 ||
		comments[0].No != "2" || comments[0].DeletedAt != "" || comments[1].No != "1" || comments[1].DeletedBy != "avatar:9801" {
		t.Fatalf("live entry 1 = %+v, comments %+v (found %t, err %v)", entry, comments, found, err)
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

	entry, comments, found, err = DiaryModEntry("1", 1, 10)
	if err != nil || !found || entry.DeletedAt == "" || entry.DeletedBy != "avatar:9801" || entry.AuthorAid != "9801" || entry.Content != "Waves" ||
		!slices.Equal(entry.PhotoIDs, []int64{mediaID(t, pic)}) || entry.CommentCount != 2 || len(comments) != 1 || comments[0].No != "1" {
		t.Fatalf("deleted entry 1 = %+v, comments %+v (found %t, err %v)", entry, comments, found, err)
	}
	var likes int
	if err := attachedDB().View(func(q Querier) error {
		return q.QueryRow(`SELECT json_array_length(data, '$.likes') FROM deleted_diary WHERE aid = '9801' AND kind = 'post'`).Scan(&likes)
	}); err != nil || likes != 1 {
		t.Fatalf("entry 1 keeps %d likes (err %v), want 1", likes, err)
	}

	all := DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true}
	for _, tc := range []struct {
		name string
		edit func(*DiaryModFilter)
		want []string // newest delete first
	}{
		{"all", func(*DiaryModFilter) {}, []string{"post 2", "comment 3", "post 1", "comment 2", "comment 1"}},
		{"posts", func(f *DiaryModFilter) { f.Comments = false }, []string{"post 2", "post 1"}},
		{"posts with photos", func(f *DiaryModFilter) { f.Comments, f.TextOnly = false, false }, []string{"post 1"}},
		{"text posts", func(f *DiaryModFilter) { f.Comments, f.WithPhotos = false, false }, []string{"post 2"}},
		{"nothing", func(f *DiaryModFilter) { f.Comments, f.Posts = false, false }, nil},
		{"posts by avatar id", func(f *DiaryModFilter) { f.Comments, f.Player = false, "9801" }, []string{"post 1"}},
		{"by name", func(f *DiaryModFilter) { f.Player = "bO" }, []string{"post 2", "comment 2", "comment 1"}},
		{"by text", func(f *DiaryModFilter) { f.Text = "sEa" }, []string{"post 1"}},
		{"by comment text", func(f *DiaryModFilter) { f.Text = "RUDE" }, []string{"comment 1"}},
	} {
		f := all
		tc.edit(&f)
		rows, total, err := DeletedDiarySearch(f, 0, 10)
		var got []string
		for _, r := range rows {
			got = append(got, r.Kind+" "+r.No)
		}
		if err != nil || total != len(tc.want) || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v of %d (err %v), want %v", tc.name, got, total, err, tc.want)
		}
	}
	rows, total, err := DeletedDiarySearch(all, 1, 2)
	if err != nil || total != 5 || len(rows) != 2 || rows[0].No != "3" || rows[0].DeletedBy != "staff:discord:77" || rows[1].CommentCount != 2 {
		t.Errorf("second page = %+v of %d (err %v)", rows, total, err)
	}
	if _, _, err := DeletedDiarySearch(all, -1, 2); !errors.Is(err, ErrBadInput) {
		t.Errorf("negative offset: %v", err)
	}
}

// mediaID is the row id of a stored picture.
func mediaID(t *testing.T, f MediaFile) int64 {
	t.Helper()
	row, found, err := MediaRowByFile(f.File)
	if err != nil || !found {
		t.Fatalf("picture row: found %t, err %v", found, err)
	}
	return row.ID
}
