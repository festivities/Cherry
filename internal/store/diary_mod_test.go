package store

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
)

func diaryRowKeys(rows []DiaryModRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Kind + ":" + r.No
	}
	return out
}

func TestDiaryModSearchFiltersOrderingAndPhotos(t *testing.T) {
	socialDB(t)
	mediaDataDir(t)

	_, idAlice := staffAccount(t, "dev-da", "9601", "Alice", 0)
	_, idBob := staffAccount(t, "dev-db", "9602", "Bobby", 0)

	m1 := storeMediaFile(t, MediaDiary, "9601", "9601", "1760000101", "9601_1760000101")
	m2 := storeMediaFile(t, MediaDiary, "9601", "9601", "1760000102", "9601_1760000102")
	url1 := DiaryDownloadPath + "?userid=9601&ctime=1760000101&oid=9601_1760000101"
	url2 := DiaryDownloadPath + "?userid=9601&ctime=1760000102&oid=9601_1760000102"
	urlMissing := DiaryDownloadPath + "?userid=9601&ctime=1760000999&oid=9601_1760000999"

	SocialMu.Lock()
	DiaryPosts = []DiaryPost{
		{
			DiaryNo: "10", AvatarID: "9601", Nickname: "Alice", RegDate: "1700000003000",
			Title: "Beach Day", Content: "Sunny waves", OpenState: "public",
			Images: []DiaryImage{{ImageURL: url2}, {ImageURL: urlMissing}, {ImageURL: url1}},
		},
		{
			DiaryNo: "2", AvatarID: "9602", Nickname: "Bobby", RegDate: "1700000001000",
			Title: "Plain Note", Content: "Only text here", OpenState: "friend",
		},
		{
			DiaryNo: "1", AvatarID: "9699", Nickname: "Ghost", RegDate: "bad-date",
			Title: "Legacy", Content: "No account", OpenState: "private",
		},
	}
	DiaryComments = []DiaryComment{
		{
			CommentNo: "5", DiaryNo: "2", OwnerAvatarID: "9602", CommentAvatarID: "9601",
			Nickname: "", Content: "Nice note!", Date: "1700000002000",
		},
		{
			CommentNo: "10", DiaryNo: "10", OwnerAvatarID: "9601", CommentAvatarID: "9699",
			Nickname: "Ghost", Content: "Same time tie", Date: "1700000003000",
		},
	}
	SocialMu.Unlock()

	allFilter := DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true}

	// Default all: newest-first across posts and comments; tie at time=1700000003000 no=10 puts post before comment.
	rows, total, hasMore, err := DiaryModSearch(allFilter, 0, 50)
	if err != nil {
		t.Fatalf("DiaryModSearch all: %v", err)
	}
	if total != 5 || hasMore {
		t.Fatalf("total=%d hasMore=%t, want 5, false", total, hasMore)
	}
	wantOrder := []string{"post:10", "comment:10", "comment:5", "post:2", "post:1"}
	if got := diaryRowKeys(rows); !slices.Equal(got, wantOrder) {
		t.Fatalf("order = %v, want %v", got, wantOrder)
	}

	// PhotoIDs resolved in original image order, omitting unresolved urlMissing; account IDs and names resolved.
	if !rows[0].HasPhotos || !equalIDs(rows[0].PhotoIDs, []int64{m2.ID, m1.ID}) {
		t.Fatalf("post:10 photo IDs = %v (hasPhotos=%t), want [%d %d]", rows[0].PhotoIDs, rows[0].HasPhotos, m2.ID, m1.ID)
	}
	if rows[0].AuthorPlayerID != idAlice || rows[0].AuthorName != "Alice" || rows[0].OpenState != "public" {
		t.Fatalf("post:10 author = %+v", rows[0])
	}
	if rows[2].AuthorPlayerID != idAlice || rows[2].AuthorName != "Alice" || rows[2].OwnerPlayerID != idBob || rows[2].OwnerName != "Bobby" {
		t.Fatalf("comment:5 resolved = %+v", rows[2])
	}
	if rows[4].Time != 0 || rows[4].RawDate != "bad-date" || rows[4].AuthorPlayerID != 0 || rows[4].AuthorName != "Ghost" {
		t.Fatalf("post:1 fallback = %+v", rows[4])
	}

	// Entries only (both photo and text).
	rows, total, _, err = DiaryModSearch(DiaryModFilter{Posts: true, WithPhotos: true, TextOnly: true}, 0, 50)
	if err != nil || total != 3 || !slices.Equal(diaryRowKeys(rows), []string{"post:10", "post:2", "post:1"}) {
		t.Fatalf("entries only = %v total=%d err=%v", diaryRowKeys(rows), total, err)
	}

	// Comments only (independent of WithPhotos/TextOnly).
	rows, total, _, err = DiaryModSearch(DiaryModFilter{Comments: true}, 0, 50)
	if err != nil || total != 2 || !slices.Equal(diaryRowKeys(rows), []string{"comment:10", "comment:5"}) {
		t.Fatalf("comments only = %v total=%d err=%v", diaryRowKeys(rows), total, err)
	}

	// Entries with photos only.
	rows, total, _, err = DiaryModSearch(DiaryModFilter{Posts: true, WithPhotos: true}, 0, 50)
	if err != nil || total != 1 || !slices.Equal(diaryRowKeys(rows), []string{"post:10"}) {
		t.Fatalf("with photos = %v total=%d err=%v", diaryRowKeys(rows), total, err)
	}

	// Text-only entries.
	rows, total, _, err = DiaryModSearch(DiaryModFilter{Posts: true, TextOnly: true}, 0, 50)
	if err != nil || total != 2 || !slices.Equal(diaryRowKeys(rows), []string{"post:2", "post:1"}) {
		t.Fatalf("text only = %v total=%d err=%v", diaryRowKeys(rows), total, err)
	}

	// Player filter: author aid exact ("9699") matches post:1 and comment:10.
	rows, _, _, err = DiaryModSearch(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Player: "9699"}, 0, 50)
	if err != nil || !slices.Equal(diaryRowKeys(rows), []string{"comment:10", "post:1"}) {
		t.Fatalf("player 9699 = %v err=%v", diaryRowKeys(rows), err)
	}

	// Player filter: comment owner aid exact ("9602") matches post:2 (author) and comment:5 (owner).
	rows, _, _, err = DiaryModSearch(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Player: "9602"}, 0, 50)
	if err != nil || !slices.Equal(diaryRowKeys(rows), []string{"comment:5", "post:2"}) {
		t.Fatalf("player 9602 = %v err=%v", diaryRowKeys(rows), err)
	}

	// Player filter: case-insensitive name substring ("bob") matches post:2 (author Bobby) and comment:5 (owner Bobby).
	rows, _, _, err = DiaryModSearch(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Player: "BOB"}, 0, 50)
	if err != nil || !slices.Equal(diaryRowKeys(rows), []string{"comment:5", "post:2"}) {
		t.Fatalf("player BOB = %v err=%v", diaryRowKeys(rows), err)
	}

	// Text filter: title ("BEACH") and content ("note").
	rows, _, _, err = DiaryModSearch(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Text: "BEACH"}, 0, 50)
	if err != nil || !slices.Equal(diaryRowKeys(rows), []string{"post:10"}) {
		t.Fatalf("text BEACH = %v err=%v", diaryRowKeys(rows), err)
	}
	rows, _, _, err = DiaryModSearch(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Text: "NOTE"}, 0, 50)
	if err != nil || !slices.Equal(diaryRowKeys(rows), []string{"comment:5", "post:2"}) {
		t.Fatalf("text NOTE = %v err=%v", diaryRowKeys(rows), err)
	}

	// Pagination: offset, limit, total, hasMore, and beyond end.
	p1, total, more1, err := DiaryModSearch(allFilter, 0, 2)
	if err != nil || total != 5 || !more1 || !slices.Equal(diaryRowKeys(p1), []string{"post:10", "comment:10"}) {
		t.Fatalf("page 1 = %v total=%d more=%t err=%v", diaryRowKeys(p1), total, more1, err)
	}
	p2, total, more2, err := DiaryModSearch(allFilter, 2, 2)
	if err != nil || total != 5 || !more2 || !slices.Equal(diaryRowKeys(p2), []string{"comment:5", "post:2"}) {
		t.Fatalf("page 2 = %v total=%d more=%t err=%v", diaryRowKeys(p2), total, more2, err)
	}
	p3, total, more3, err := DiaryModSearch(allFilter, 4, 2)
	if err != nil || total != 5 || more3 || !slices.Equal(diaryRowKeys(p3), []string{"post:1"}) {
		t.Fatalf("page 3 = %v total=%d more=%t err=%v", diaryRowKeys(p3), total, more3, err)
	}
	pEmpty, total, moreEmpty, err := DiaryModSearch(allFilter, 5, 2)
	if err != nil || total != 5 || moreEmpty || len(pEmpty) != 0 {
		t.Fatalf("page empty = %v total=%d more=%t err=%v", pEmpty, total, moreEmpty, err)
	}

	// Validation errors.
	for _, tc := range []struct {
		offset, limit int
	}{
		{-1, 10},
		{0, 0},
		{0, 201},
	} {
		if _, _, _, err := DiaryModSearch(allFilter, tc.offset, tc.limit); !errors.Is(err, ErrBadInput) {
			t.Errorf("offset=%d limit=%d: err=%v, want ErrBadInput", tc.offset, tc.limit, err)
		}
	}
}

func TestDiaryModBeforeAndAfter(t *testing.T) {
	socialDB(t)
	staffAccount(t, "dev-ba1", "9611", "One", 0)
	staffAccount(t, "dev-ba2", "9612", "Two", 0)

	SocialMu.Lock()
	DiaryPosts = []DiaryPost{
		{DiaryNo: "1", AvatarID: "9611", Nickname: "One", RegDate: "1700000001000", Content: "p1"},
		{DiaryNo: "2", AvatarID: "9612", Nickname: "Two", RegDate: "1700000002000", Content: "p2"},
		{DiaryNo: "3", AvatarID: "9611", Nickname: "One", RegDate: "1700000004000", Content: "p3"},
	}
	DiaryComments = []DiaryComment{
		{CommentNo: "1", DiaryNo: "1", OwnerAvatarID: "9611", CommentAvatarID: "9612", Content: "c1", Date: "1700000002000"},
		{CommentNo: "2", DiaryNo: "2", OwnerAvatarID: "9612", CommentAvatarID: "9611", Content: "c2", Date: "1700000003000"},
	}
	SocialMu.Unlock()

	if top := DiaryModMaxIDs(); top.Post != 3 || top.Comment != 2 || top.Entry != 0 || top.Reply != 0 {
		t.Fatalf("DiaryModMaxIDs = %+v, want post 3, comment 2", top)
	}

	allFilter := DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true}

	// Keyset pagination with DiaryModBefore.
	b1, more1, err := DiaryModBefore(allFilter, 1700000004000, 3, "post", 2)
	if err != nil || !more1 || !slices.Equal(diaryRowKeys(b1), []string{"comment:2", "post:2"}) {
		t.Fatalf("before post:3 = %v more=%t err=%v", diaryRowKeys(b1), more1, err)
	}
	b2, more2, err := DiaryModBefore(allFilter, 1700000002000, 2, "post", 2)
	if err != nil || more2 || !slices.Equal(diaryRowKeys(b2), []string{"comment:1", "post:1"}) {
		t.Fatalf("before post:2 = %v more=%t err=%v", diaryRowKeys(b2), more2, err)
	}

	// Add new items (some non-matching for player=9611 filter on posts, plus a comment on 9611's diary).
	SocialMu.Lock()
	DiaryPosts = append([]DiaryPost{
		{DiaryNo: "4", AvatarID: "9612", Nickname: "Two", RegDate: "1700000005000", Content: "skip post"},
		{DiaryNo: "5", AvatarID: "9611", Nickname: "One", RegDate: "1700000006000", Content: "keep post"},
	}, DiaryPosts...)
	DiaryComments = append(DiaryComments,
		DiaryComment{CommentNo: "3", DiaryNo: "4", OwnerAvatarID: "9612", CommentAvatarID: "9612", Content: "skip comment", Date: "1700000005500"},
		DiaryComment{CommentNo: "4", DiaryNo: "5", OwnerAvatarID: "9611", CommentAvatarID: "9612", Content: "keep comment", Date: "1700000007000"},
	)
	SocialMu.Unlock()

	only9611 := DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Player: "9611"}
	afterRows, cur, hasMore, err := DiaryModAfter(only9611, DiaryCursor{Post: 3, Comment: 2}, 100)
	if err != nil {
		t.Fatalf("DiaryModAfter: %v", err)
	}
	if cur.Post != 5 || cur.Comment != 4 || hasMore {
		t.Fatalf("cursors = %+v hasMore=%t, want post 5, comment 4, false", cur, hasMore)
	}
	// Ascending order: post:5 (t=6000) then comment:4 (t=7000).
	if !slices.Equal(diaryRowKeys(afterRows), []string{"post:5", "comment:4"}) {
		t.Fatalf("afterRows = %v, want [post:5 comment:4]", diaryRowKeys(afterRows))
	}

	// Sparse filter with 0 matches still advances cursors past non-matching items.
	noMatch := DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true, Text: "does-not-exist"}
	noneRows, cur2, hasMore2, err := DiaryModAfter(noMatch, DiaryCursor{}, 100)
	if err != nil || len(noneRows) != 0 || cur2.Post != 5 || cur2.Comment != 4 || hasMore2 {
		t.Fatalf("sparse after = len=%d cursors=%+v more=%t err=%v", len(noneRows), cur2, hasMore2, err)
	}

	// Capping test: add 5 more posts and fetch with limit=2.
	SocialMu.Lock()
	for i := 6; i <= 10; i++ {
		no := strconv.Itoa(i)
		DiaryPosts = append([]DiaryPost{{
			DiaryNo: no, AvatarID: "9611", Nickname: "One",
			RegDate: fmt.Sprintf("170000001%04d", i), Content: "burst " + no,
		}}, DiaryPosts...)
	}
	SocialMu.Unlock()

	burst1, c1, moreB1, err := DiaryModAfter(allFilter, DiaryCursor{Post: 5, Comment: 4}, 2)
	if err != nil || !moreB1 || c1.Post != 7 || c1.Comment != 4 || !slices.Equal(diaryRowKeys(burst1), []string{"post:6", "post:7"}) {
		t.Fatalf("burst1 = %v cursors=%+v more=%t err=%v", diaryRowKeys(burst1), c1, moreB1, err)
	}
	burst2, c2, moreB2, err := DiaryModAfter(allFilter, c1, 2)
	if err != nil || !moreB2 || c2.Post != 9 || c2.Comment != 4 || !slices.Equal(diaryRowKeys(burst2), []string{"post:8", "post:9"}) {
		t.Fatalf("burst2 = %v cursors=%+v more=%t err=%v", diaryRowKeys(burst2), c2, moreB2, err)
	}
	burst3, c3, moreB3, err := DiaryModAfter(allFilter, c2, 2)
	if err != nil || moreB3 || c3.Post != 10 || c3.Comment != 4 || !slices.Equal(diaryRowKeys(burst3), []string{"post:10"}) {
		t.Fatalf("burst3 = %v cursors=%+v more=%t err=%v", diaryRowKeys(burst3), c3, moreB3, err)
	}

	// Validation errors.
	if _, _, err := DiaryModBefore(allFilter, -1, 1, "post", 10); !errors.Is(err, ErrBadInput) {
		t.Errorf("negative beforeTime: err=%v, want ErrBadInput", err)
	}
	if _, _, err := DiaryModBefore(allFilter, 0, 1, "bogus", 10); !errors.Is(err, ErrBadInput) {
		t.Errorf("bad beforeKind: err=%v, want ErrBadInput", err)
	}
	if _, _, _, err := DiaryModAfter(allFilter, DiaryCursor{Post: -1}, 10); !errors.Is(err, ErrBadInput) {
		t.Errorf("negative afterPost: err=%v, want ErrBadInput", err)
	}
	if _, _, _, err := DiaryModAfter(allFilter, DiaryCursor{}, 201); !errors.Is(err, ErrBadInput) {
		t.Errorf("limit 201: err=%v, want ErrBadInput", err)
	}
}

// TestDiaryModPlayerDigitsAreAvatarIDs: a digits-only Player matches avatar ids only, so "10" finds aid 10 and not the author
// named "Mia10"; any other value still matches names as a substring.
func TestDiaryModPlayerDigitsAreAvatarIDs(t *testing.T) {
	socialDB(t)
	staffAccount(t, "dev-dg1", "9610", "Mia10", 0)
	staffAccount(t, "dev-dg2", "10", "Pat", 0)

	SocialMu.Lock()
	DiaryPosts = []DiaryPost{
		{DiaryNo: "2", AvatarID: "10", Nickname: "Pat", RegDate: "1700000002000", Content: "by pat"},
		{DiaryNo: "1", AvatarID: "9610", Nickname: "Mia10", RegDate: "1700000001000", Content: "by mia"},
	}
	SocialMu.Unlock()

	for _, tc := range []struct {
		player string
		want   []string
	}{
		{"10", []string{"post:2"}},
		{"9610", []string{"post:1"}},
		{"mia10", []string{"post:1"}},
		{"mia", []string{"post:1"}},
	} {
		rows, _, _, err := DiaryModSearch(DiaryModFilter{Posts: true, TextOnly: true, Player: tc.player}, 0, 50)
		if err != nil || !slices.Equal(diaryRowKeys(rows), tc.want) {
			t.Errorf("player %q = %v (err %v), want %v", tc.player, diaryRowKeys(rows), err, tc.want)
		}
	}
}

// TestDiaryModGuestbookEntriesAndReplies: guestbook entries and replies are feed rows with the Guestbook flag; Player matches the
// writer or the host; a matching reply is its own row, and a matching entry keeps all its replies.
func TestDiaryModGuestbookEntriesAndReplies(t *testing.T) {
	socialDB(t)
	staffAccount(t, "dev-gb1", "9620", "Hostess", 0)
	staffAccount(t, "dev-gb2", "9621", "Writer", 0)
	staffAccount(t, "dev-gb3", "9622", "Replier", 0)
	staffAccount(t, "dev-gb4", "3014", "Rin", 0)

	SocialMu.Lock()
	GuestbookEntries = []SavedGuestbookEntry{
		{GuestHistNo: "8", HostAvtNo: "9622", GuestAvtNo: "9620", GuestNickname: "Hostess", Content: "second note", RegYmdt: "1700000013000", Secret: true},
		{
			GuestHistNo: "7", HostAvtNo: "9620", GuestAvtNo: "9621", GuestNickname: "Writer", Content: "hello host", RegYmdt: "1700000010000",
			Reply: []GuestbookReply{
				{ReplyHistNo: "3", ParentHistNo: "7", ReplyAvtNo: "3014", ReplyNickname: "Rin", Content: "reply from rin", RegYmdt: "1700000011000"},
				{ReplyHistNo: "4", ParentHistNo: "7", ReplyAvtNo: "9620", ReplyNickname: "Hostess", Content: "thanks", RegYmdt: "1700000012000"},
			},
		},
	}
	SocialMu.Unlock()

	book := DiaryModFilter{Guestbook: true}
	check := func(what string, f DiaryModFilter, want ...string) []DiaryModRow {
		t.Helper()
		rows, _, _, err := DiaryModSearch(f, 0, 50)
		if err != nil || !slices.Equal(diaryRowKeys(rows), want) {
			t.Fatalf("%s = %v (err %v), want %v", what, diaryRowKeys(rows), err, want)
		}
		return rows
	}

	rows := check("all guestbook", book, "guestbook:8", "reply:4", "reply:3", "guestbook:7")
	if rows[0].OpenState != "secret" || rows[0].CommentCount != 0 {
		t.Fatalf("entry 8 = %+v, want secret", rows[0])
	}
	if e := rows[3]; e.AuthorName != "Writer" || e.OwnerName != "Hostess" || e.CommentCount != 2 || !slices.Equal(diaryRowKeys(e.Comments), []string{"reply:4", "reply:3"}) {
		t.Fatalf("entry 7 = %+v, want its two replies newest first", e)
	}
	if r := rows[2]; r.PostNo != "7" || r.AuthorName != "Rin" || r.OwnerName != "Hostess" || r.Time != 1700000011000 {
		t.Fatalf("reply 3 = %+v", r)
	}

	// The Guestbook flag gates both kinds: the other kinds alone have no rows here.
	check("no guestbook flag", DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true})

	check("player 3014 finds its reply", DiaryModFilter{Guestbook: true, Player: "3014"}, "reply:3")
	check("player by writer name", DiaryModFilter{Guestbook: true, Player: "writer"}, "guestbook:7")
	check("player 9622 as host", DiaryModFilter{Guestbook: true, Player: "9622"}, "guestbook:8")
	check("player 9620 as writer and host", DiaryModFilter{Guestbook: true, Player: "9620"}, "guestbook:8", "reply:4", "reply:3", "guestbook:7")
	check("text matches a reply", DiaryModFilter{Guestbook: true, Text: "THANKS"}, "reply:4")

	// The entry matches, and keeps both replies although neither reply contains the text.
	if rows := check("text matches an entry", DiaryModFilter{Guestbook: true, Text: "hello"}, "guestbook:7"); !slices.Equal(diaryRowKeys(rows[0].Comments), []string{"reply:4", "reply:3"}) {
		t.Fatalf("entry 7 replies = %v, want both", diaryRowKeys(rows[0].Comments))
	}

	// Before: strictly after the cursor in the newest-first order.
	before, more, err := DiaryModBefore(book, 1700000013000, 8, "guestbook", 10)
	if err != nil || more || !slices.Equal(diaryRowKeys(before), []string{"reply:4", "reply:3", "guestbook:7"}) {
		t.Fatalf("before guestbook:8 = %v more=%t err=%v", diaryRowKeys(before), more, err)
	}
	before, more, err = DiaryModBefore(book, 1700000013000, 8, "guestbook", 2)
	if err != nil || !more || !slices.Equal(diaryRowKeys(before), []string{"reply:4", "reply:3"}) {
		t.Fatalf("before guestbook:8 limit 2 = %v more=%t err=%v", diaryRowKeys(before), more, err)
	}
	before, more, err = DiaryModBefore(book, 1700000011000, 3, "reply", 10)
	if err != nil || more || !slices.Equal(diaryRowKeys(before), []string{"guestbook:7"}) {
		t.Fatalf("before reply:3 = %v more=%t err=%v", diaryRowKeys(before), more, err)
	}

	// After: each kind has its own cursor; the cursors move to the highest numbers.
	after, cur, more, err := DiaryModAfter(book, DiaryCursor{Entry: 7, Reply: 3}, 100)
	if err != nil || more || !slices.Equal(diaryRowKeys(after), []string{"reply:4", "guestbook:8"}) {
		t.Fatalf("after entry 7 reply 3 = %v more=%t err=%v", diaryRowKeys(after), more, err)
	}
	if cur != (DiaryCursor{Entry: 8, Reply: 4}) {
		t.Fatalf("after cursors = %+v, want entry 8 reply 4", cur)
	}
	after, cur, more, err = DiaryModAfter(book, DiaryCursor{}, 1)
	if err != nil || !more || !slices.Equal(diaryRowKeys(after), []string{"guestbook:7", "reply:3"}) || cur.Entry != 7 || cur.Reply != 3 {
		t.Fatalf("capped after = %v cursors=%+v more=%t err=%v", diaryRowKeys(after), cur, more, err)
	}
	if top := DiaryModMaxIDs(); top != (DiaryCursor{Entry: 8, Reply: 4}) {
		t.Fatalf("DiaryModMaxIDs = %+v, want entry 8 reply 4", top)
	}
	if _, _, _, err := DiaryModAfter(book, DiaryCursor{Reply: -1}, 10); !errors.Is(err, ErrBadInput) {
		t.Errorf("negative reply cursor: err=%v, want ErrBadInput", err)
	}
	if _, _, err := DiaryModBefore(book, 0, 1, "bogus", 10); !errors.Is(err, ErrBadInput) {
		t.Errorf("bad kind: err=%v, want ErrBadInput", err)
	}
}
