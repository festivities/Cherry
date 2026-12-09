package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"cherry/internal/store"
)

func diaryCardCount(body string) int {
	return strings.Count(body, `class="diary-card `)
}

func TestDiaryRequiresSessionAndNavAndEscapesXSS(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()

	expect(t, c.get("/diary"), http.StatusUnauthorized)
	expect(t, c.get("/diary?filter=1&posts=1"), http.StatusUnauthorized)

	c.signInDev("owner")
	pidAlice := seedPlayer(t, "dev-da1", "9701", "<b>Alice</b>", 0)
	pidBob := seedPlayer(t, "dev-db1", "9702", "Bob<script>x</script>", 0)
	pic := seedPicture(t, store.MediaDiary, "9701", "1760000101", pngBytes(t))
	picURL := store.DiaryDownloadPath + "?userid=9701&ctime=1760000101&oid=9701_1760000101"
	missingURL := store.DiaryDownloadPath + "?userid=9701&ctime=1760000999&oid=9701_1760000999"

	store.SocialMu.Lock()
	store.DiaryPosts = []store.DiaryPost{
		{
			DiaryNo: "11", AvatarID: "9701", Nickname: "<b>Alice</b>", RegDate: "1700000002000",
			Title: `<script>alert("t")</script>`, Content: `<img src=x onerror=alert(1)> body`, OpenState: "public",
			Images: []store.DiaryImage{{ImageURL: picURL}},
		},
		{
			DiaryNo: "10", AvatarID: "9702", Nickname: "Bob<script>x</script>", RegDate: "1700000001000",
			Title: "Unresolved media", Content: "no stored row", OpenState: "friend",
			Images: []store.DiaryImage{{ImageURL: missingURL}},
		},
	}
	store.DiaryComments = []store.DiaryComment{
		{
			CommentNo: "5", DiaryNo: "11", OwnerAvatarID: "9701", CommentAvatarID: "9702",
			Nickname: "Bob", Content: `<script>alert("c")</script> nice`, Date: "1700000003000",
		},
	}
	store.SocialMu.Unlock()

	r := c.get("/diary")
	expect(t, r, http.StatusOK)
	checkPage(t, "/diary", r)

	for _, want := range []string{
		`href="/diary" aria-current="page"`,
		`&lt;b&gt;Alice&lt;/b&gt;`,
		`Bob&lt;script&gt;x&lt;/script&gt;`,
		`&lt;script&gt;alert(&#34;t&#34;)&lt;/script&gt;`,
		`&lt;img src=x onerror=alert(1)&gt; body`,
		`&lt;script&gt;alert(&#34;c&#34;)&lt;/script&gt; nice`,
		fmt.Sprintf(`<a href="/photos/%d/file"><img src="/photos/%d/file" alt="Diary photo #%d" loading="lazy" class="diary-thumb"></a>`, pic.ID, pic.ID, pic.ID),
		`Photo attached (no stored media row).`,
		fmt.Sprintf(`href="/players/%d"`, pidAlice),
		fmt.Sprintf(`href="/players/%d"`, pidBob),
		`<script src="/static/diary.js?v=`,
		`data-live="1"`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("/diary missing %q", want)
		}
	}
	for _, bad := range []string{`<script>alert`, `<img src=x onerror`} {
		if strings.Contains(r.body, bad) {
			t.Errorf("/diary leaked unescaped markup %q", bad)
		}
	}
}

func TestDiaryFiltersPaginationAndBadParams(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")

	seedPlayer(t, "dev-df1", "9711", "PhotoGal", 0)
	seedPlayer(t, "dev-df2", "9712", "TextGuy", 0)
	pic := seedPicture(t, store.MediaDiary, "9711", "1760000201", pngBytes(t))
	picURL := store.DiaryDownloadPath + "?userid=9711&ctime=1760000201&oid=9711_1760000201"

	store.SocialMu.Lock()
	for i := 1; i <= 52; i++ {
		imgs := []store.DiaryImage(nil)
		aid, nick, title := "9712", "TextGuy", fmt.Sprintf("Text title %d", i)
		if i%2 == 0 {
			aid, nick, title = "9711", "PhotoGal", fmt.Sprintf("Photo title %d", i)
			imgs = []store.DiaryImage{{ImageURL: picURL}}
		}
		store.DiaryPosts = append([]store.DiaryPost{{
			DiaryNo: strconv.Itoa(i), AvatarID: aid, Nickname: nick,
			RegDate: fmt.Sprintf("%d", int64(1700000000000+i*1000)),
			Title:   title, Content: fmt.Sprintf("body %d", i), Images: imgs,
		}}, store.DiaryPosts...)
	}
	for i := 1; i <= 3; i++ {
		store.DiaryComments = append(store.DiaryComments, store.DiaryComment{
			CommentNo: strconv.Itoa(i), DiaryNo: "52", OwnerAvatarID: "9711", CommentAvatarID: "9712",
			Content: fmt.Sprintf("comment %d", i), Date: fmt.Sprintf("%d", int64(1700000100000+i*1000)),
		})
	}
	store.SocialMu.Unlock()
	_ = pic

	// Default: 52 posts + 3 comments = 55 items -> page 1 has 50, page 2 has 5.
	p1 := c.get("/diary")
	expect(t, p1, http.StatusOK)
	if n := diaryCardCount(p1.body); n != diaryPageSize {
		t.Fatalf("page 1 cards = %d, want %d", n, diaryPageSize)
	}
	if !strings.Contains(p1.body, "Showing 1–50 of 55 matching items.") {
		t.Fatal("page 1 missing result range summary")
	}
	p2 := c.get("/diary?page=2")
	expect(t, p2, http.StatusOK)
	if n := diaryCardCount(p2.body); n != 5 {
		t.Fatalf("page 2 cards = %d, want 5", n)
	}
	if !strings.Contains(p2.body, "Showing 51–55 of 55 matching items.") || !strings.Contains(p2.body, `data-live="0"`) {
		t.Fatal("page 2 missing summary or data-live=0")
	}

	// Checkbox combinations.
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"/diary?filter=1", 0}, // all unchecked
		{"/diary?filter=1&posts=1&photos=1", 26},
		{"/diary?filter=1&posts=1&textonly=1", 26},
		{"/diary?filter=1&comments=1", 3},
		{"/diary?filter=1&posts=1&photos=1&textonly=1&player=9711", 26},
		{"/diary?filter=1&posts=1&comments=1&photos=1&textonly=1&player=9711", 29}, // 26 posts + 3 comments on 9711's post
		{"/diary?filter=1&posts=1&photos=1&text=Photo+title+52", 1},
		{"/diary?filter=1&comments=1&text=comment+2", 1},
	} {
		r := c.get(tc.query)
		expect(t, r, http.StatusOK)
		if got := diaryCardCount(r.body); got != tc.want {
			t.Errorf("%s: got %d cards, want %d", tc.query, got, tc.want)
		}
	}

	// Filtered pagination preserves filter=1 and active checkboxes.
	f1 := c.get("/diary?filter=1&posts=1&photos=1")
	expect(t, f1, http.StatusOK)
	if !strings.Contains(f1.body, `data-query="filter=1&amp;photos=1&amp;posts=1"`) {
		t.Errorf("filtered page did not preserve query attribute: %s", f1.body)
	}

	// Bad query params -> 400.
	for _, bad := range []string{
		"/diary?page=0",
		"/diary?page=-1",
		"/diary?page=abc",
		"/diary?page=1&page=2",
		"/diary?player=" + strings.Repeat("a", 101),
		"/diary?text=" + strings.Repeat("b", 101),
	} {
		expect(t, c.get(bad), http.StatusBadRequest)
	}
}

func TestDiaryRemovePostAndComment(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")

	pidAuthor := seedPlayer(t, "dev-dr1", "9721", "Author", 0)
	pidCommenter := seedPlayer(t, "dev-dr2", "9722", "Commenter", 0)

	store.SocialMu.Lock()
	store.DiaryPosts = []store.DiaryPost{
		{DiaryNo: "21", AvatarID: "9721", Nickname: "Author", RegDate: "1700000001000", Title: "Post A", Content: "remove me", Images: []store.DiaryImage{}},
		{DiaryNo: "22", AvatarID: "9721", Nickname: "Author", RegDate: "1700000002000", Title: "Post B", Content: "keep me", Images: []store.DiaryImage{}},
	}
	store.DiaryComments = []store.DiaryComment{
		{CommentNo: "31", DiaryNo: "22", OwnerAvatarID: "9721", CommentAvatarID: "9722", Nickname: "Commenter", Content: "bad comment", Date: "1700000003000"},
	}
	if err := store.SaveSocialLocked(store.SocialChange{Posts: []string{"21", "22"}, Comments: []string{"31"}, Scalars: true}); err != nil {
		store.SocialMu.Unlock()
		t.Fatal(err)
	}
	store.SocialMu.Unlock()

	// CSRF and validation checks.
	expect(t, c.post("/diary/remove-post", url.Values{"player_id": {strconv.FormatInt(pidAuthor, 10)}, "no": {"21"}, "reason": {"spam"}}), http.StatusForbidden)
	expect(t, c.post("/diary/remove-post", url.Values{"csrf": {c.csrf()}, "player_id": {"0"}, "no": {"21"}, "reason": {"spam"}}), http.StatusBadRequest)
	expect(t, c.post("/diary/remove-post", url.Values{"csrf": {c.csrf()}, "player_id": {strconv.FormatInt(pidAuthor, 10)}, "no": {"abc"}, "reason": {"spam"}}), http.StatusBadRequest)
	expect(t, c.post("/diary/remove-post", url.Values{"csrf": {c.csrf()}, "player_id": {strconv.FormatInt(pidAuthor, 10)}, "no": {"21"}, "reason": {strings.Repeat("r", 201)}}), http.StatusBadRequest)

	// Remove post 21 -> redirects to /diary?notice=post-removed.
	rp := c.post("/diary/remove-post", url.Values{"csrf": {c.csrf()}, "player_id": {strconv.FormatInt(pidAuthor, 10)}, "no": {"21"}, "reason": {"spam post"}})
	expect(t, rp, http.StatusSeeOther)
	if loc := rp.Header.Get("Location"); loc != "/diary?notice=post-removed" {
		t.Fatalf("post remove redirect = %q, want /diary?notice=post-removed", loc)
	}
	if !strings.Contains(c.get(rp.Header.Get("Location")).body, notices["post-removed"]) {
		t.Fatal("missing post-removed flash notice")
	}

	// Remove comment 31 -> redirects to /diary?notice=comment-removed.
	rc := c.post("/diary/remove-comment", url.Values{"csrf": {c.csrf()}, "player_id": {strconv.FormatInt(pidCommenter, 10)}, "no": {"31"}, "reason": {"rude comment"}})
	expect(t, rc, http.StatusSeeOther)
	if loc := rc.Header.Get("Location"); loc != "/diary?notice=comment-removed" {
		t.Fatalf("comment remove redirect = %q, want /diary?notice=comment-removed", loc)
	}
	if !strings.Contains(c.get(rc.Header.Get("Location")).body, notices["comment-removed"]) {
		t.Fatal("missing comment-removed flash notice")
	}

	// Verify state and audit rows.
	store.SocialMu.Lock()
	remainingPosts := len(store.DiaryPosts)
	remainingComments := len(store.DiaryComments)
	store.SocialMu.Unlock()
	if remainingPosts != 1 || remainingComments != 0 {
		t.Fatalf("remaining posts=%d comments=%d, want 1 and 0", remainingPosts, remainingComments)
	}
	rows := auditRows(t)
	if !hasAudit(rows, "dev-owner", "remove-post", "spam post") {
		t.Fatal("missing remove-post audit row")
	}
	if !hasAudit(rows, "dev-owner", "remove-comment", "rude comment") {
		t.Fatal("missing remove-comment audit row")
	}
}

func TestDiaryJSONEndpoint(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()

	// 401 JSON without session.
	unauth := c.get("/diary.json?after_post=0&after_comment=0")
	expect(t, unauth, http.StatusUnauthorized)
	if ct := unauth.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("401 content type = %q", ct)
	}

	c.signInDev("owner")
	seedPlayer(t, "dev-dj1", "9731", "Jone", 0)
	seedPlayer(t, "dev-dj2", "9732", "Jtwo", 0)

	store.SocialMu.Lock()
	for i := 1; i <= 55; i++ {
		store.DiaryPosts = append([]store.DiaryPost{{
			DiaryNo: strconv.Itoa(i), AvatarID: "9731", Nickname: "Jone",
			RegDate: fmt.Sprintf("%d", int64(1700000000000+i*1000)),
			Title:   fmt.Sprintf("Title %d", i), Content: fmt.Sprintf("Body %d", i),
		}}, store.DiaryPosts...)
	}
	store.DiaryComments = []store.DiaryComment{
		{CommentNo: "1", DiaryNo: "55", OwnerAvatarID: "9731", CommentAvatarID: "9732", Nickname: "Jtwo", Content: "c1", Date: "1700000056000"},
	}
	store.SocialMu.Unlock()

	// ?before_time=&before_no=&before_kind= returns descending rows with has_more.
	bRes := c.get("/diary.json?before_time=1700000056000&before_no=1&before_kind=comment")
	expect(t, bRes, http.StatusOK)
	if ct := bRes.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("200 content type = %q", ct)
	}
	var bData struct {
		Rows    []diaryRow `json:"rows"`
		HasMore bool       `json:"has_more"`
	}
	if err := json.Unmarshal([]byte(bRes.body), &bData); err != nil {
		t.Fatal(err)
	}
	if len(bData.Rows) != diaryPageSize || !bData.HasMore || bData.Rows[0].No != "55" || bData.Rows[diaryPageSize-1].No != "6" {
		t.Fatalf("before got len=%d hasMore=%t first=%+v last=%+v", len(bData.Rows), bData.HasMore, bData.Rows[0], bData.Rows[len(bData.Rows)-1])
	}

	// ?after_post=&after_comment= returns ascending rows and advances cursors past non-matching items.
	store.SocialMu.Lock()
	store.DiaryPosts = append([]store.DiaryPost{
		{DiaryNo: "56", AvatarID: "9732", Nickname: "Jtwo", RegDate: "1700000057000", Title: "Other", Content: "skip"},
		{DiaryNo: "57", AvatarID: "9731", Nickname: "Jone", RegDate: "1700000058000", Title: "Match", Content: "hit"},
	}, store.DiaryPosts...)
	store.DiaryComments = append(store.DiaryComments,
		store.DiaryComment{CommentNo: "2", DiaryNo: "57", OwnerAvatarID: "9731", CommentAvatarID: "9732", Nickname: "Jtwo", Content: "reply", Date: "1700000059000"},
	)
	store.SocialMu.Unlock()

	aRes := c.get("/diary.json?after_post=55&after_comment=1&filter=1&posts=1&photos=1&textonly=1&player=9731")
	expect(t, aRes, http.StatusOK)
	var aData struct {
		Rows          []diaryRow `json:"rows"`
		LatestPost    int64      `json:"latest_post"`
		LatestComment int64      `json:"latest_comment"`
		HasMore       bool       `json:"has_more"`
	}
	if err := json.Unmarshal([]byte(aRes.body), &aData); err != nil {
		t.Fatal(err)
	}
	if len(aData.Rows) != 1 || aData.Rows[0].No != "57" || aData.LatestPost != 57 || aData.LatestComment != 2 || aData.HasMore {
		t.Fatalf("after filtered got %+v", aData)
	}

	// Bad/mixed/missing params -> 400 JSON.
	for _, bad := range []string{
		"/diary.json",
		"/diary.json?after_post=0",
		"/diary.json?after_comment=0",
		"/diary.json?after_post=-1&after_comment=0",
		"/diary.json?after_post=0&after_comment=0&before_time=0&before_no=1&before_kind=post",
		"/diary.json?before_time=0&before_no=1",
		"/diary.json?before_time=0&before_no=1&before_kind=bogus",
		"/diary.json?before_time=-1&before_no=1&before_kind=post",
		"/diary.json?after_post=0&after_comment=0&player=" + strings.Repeat("x", 101),
	} {
		r := c.get(bad)
		expect(t, r, http.StatusBadRequest)
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s: content type = %q, want application/json", bad, ct)
		}
	}

	// Polling /diary.json does NOT extend the idle timeout.
	fx.clk.advance(idleTimeout - 5*time.Minute)
	expect(t, c.get("/diary.json?after_post=0&after_comment=0"), http.StatusOK)
	fx.clk.advance(6 * time.Minute)
	expect(t, c.get("/diary.json?after_post=0&after_comment=0"), http.StatusUnauthorized)
}

// TestBackTo: a removal returns to the filtered list it was sent from, and to the plain list without a usable Referer.
// TestDiaryGuestbookFeed: the feed lists a guestbook entry with its reply inline (no "All comments" link, a removal form for its
// writer) and the reply on its own with no removal; the live poll and the scroll take the new kinds; an older poll without the new
// cursors gets no guestbook rows; a removal sent from the feed returns to it; the player page links to the feed.
func TestDiaryGuestbookFeed(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	host := seedPlayer(t, "dev-gf1", "9761", "Hostess", 0)
	writer := seedPlayer(t, "dev-gf2", "9762", "Writer", 0)
	seedPlayer(t, "dev-gf3", "9763", "Replier", 0)
	nobody := seedPlayer(t, "dev-gf4", "0", "Nobody", 0)

	store.SocialMu.Lock()
	store.GuestbookEntries = []store.SavedGuestbookEntry{{
		GuestHistNo: "21", HostAvtNo: "9761", GuestAvtNo: "9762", GuestNickname: "Writer", Content: "guest note text", RegYmdt: "1700000021000",
		Reply: []store.GuestbookReply{{ReplyHistNo: "31", ParentHistNo: "21", ReplyAvtNo: "9763", ReplyNickname: "Replier", Content: "reply text here", RegYmdt: "1700000022000"}},
	}}
	store.SocialMu.Unlock()

	page := c.get("/diary")
	expect(t, page, http.StatusOK)
	checkPage(t, "/diary", page)
	for _, want := range []string{
		`class="chat-kind diary-pill-guestbook">Guestbook</span>`,
		`class="chat-kind diary-pill-reply">Guestbook reply</span>`,
		fmt.Sprintf(`#21 in <a href="/players/%d">Hostess</a>`, host),
		fmt.Sprintf(`#31 on guestbook entry #21 in <a href="/players/%d">Hostess</a>`, host),
		"guest note text", "reply text here", "no staff removal",
		fmt.Sprintf(`action="/players/%d/guestbook/21/remove"`, writer),
		`data-newest-entry="21" data-newest-reply="31"`,
		`name="guestbook" value="1" checked>`,
	} {
		if !strings.Contains(page.body, want) {
			t.Errorf("/diary missing %q", want)
		}
	}
	if n := diaryCardCount(page.body); n != 2 || strings.Contains(page.body, `href="/diary/21"`) {
		t.Errorf("/diary has %d cards, or links the guestbook entry as a diary entry", n)
	}
	if strings.Contains(c.get("/bin").body, `name="guestbook"`) {
		t.Error("the Recycle Bin offers the guestbook filter")
	}

	// The live poll takes the guestbook cursors; an older poll (without them) gets no guestbook rows.
	var fresh struct {
		Rows        []diaryRow `json:"rows"`
		LatestEntry int64      `json:"latest_entry"`
		LatestReply int64      `json:"latest_reply"`
	}
	poll := c.get("/diary.json?after_post=0&after_comment=0&after_entry=0&after_reply=0")
	expect(t, poll, http.StatusOK)
	if err := json.Unmarshal([]byte(poll.body), &fresh); err != nil || len(fresh.Rows) != 2 || fresh.LatestEntry != 21 || fresh.LatestReply != 31 {
		t.Fatalf("poll = %+v (err %v), want the entry and its reply, latest 21 and 31", fresh, err)
	}
	var older struct {
		Rows []diaryRow `json:"rows"`
	}
	oldPoll := c.get("/diary.json?after_post=0&after_comment=0")
	expect(t, oldPoll, http.StatusOK)
	if err := json.Unmarshal([]byte(oldPoll.body), &older); err != nil || len(older.Rows) != 0 {
		t.Fatalf("an older poll got %d rows (err %v), want none", len(older.Rows), err)
	}

	// The infinite scroll takes the new kinds as its cursor: both items come after a cursor in the future.
	var back struct {
		Rows []diaryRow `json:"rows"`
	}
	scroll := c.get("/diary.json?before_time=1700000030000&before_no=99&before_kind=guestbook")
	expect(t, scroll, http.StatusOK)
	if err := json.Unmarshal([]byte(scroll.body), &back); err != nil || len(back.Rows) != 2 || back.Rows[0].Kind != "reply" {
		t.Fatalf("scroll = %+v (err %v), want the reply then the entry", back.Rows, err)
	}

	// The player page links to the feed filtered to the avatar id, and not for aid 0.
	pp := c.get(playerURL(host)).body
	for _, want := range []string{
		"/diary?filter=1&amp;posts=1&amp;photos=1&amp;textonly=1&amp;player=9761",
		"/diary?filter=1&amp;guestbook=1&amp;player=9761",
		"/diary?filter=1&amp;comments=1&amp;player=9761",
	} {
		if !strings.Contains(pp, want) {
			t.Errorf("the player page has no link %q", want)
		}
	}
	if strings.Contains(c.get(playerURL(nobody)).body, "&amp;player=0") {
		t.Error("the player page of aid 0 links to the feed")
	}

	// A removal sent from the feed returns to the feed, with its filters.
	removal := c.req(http.MethodPost, playerURL(writer)+"/guestbook/21/remove", url.Values{"csrf": {c.csrf()}, "reason": {"tidy"}})
	removal.Header.Set("Referer", testOrigin+"/diary?filter=1&guestbook=1")
	done := c.send(removal)
	expect(t, done, http.StatusSeeOther)
	if loc := done.Header.Get("Location"); loc != "/diary?filter=1&guestbook=1&notice=entry-removed" {
		t.Fatalf("removal redirect = %q", loc)
	}
}

func TestBackTo(t *testing.T) {
	for _, tc := range []struct{ referer, want string }{
		{"https://staff.test:1/photos?player=2580", "/photos?notice=picture-removed&player=2580"},
		{"https://staff.test:1/photos?before=90&kind=diary&notice=old&player=a+b", "/photos?before=90&kind=diary&notice=picture-removed&player=a+b"},
		{"https://staff.test:1/diary?player=2580", "/photos?notice=picture-removed"},
		{"https://elsewhere.test//evil.test/photos?x=1", "/photos?notice=picture-removed"},
		{"", "/photos?notice=picture-removed"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/photos/7/remove", nil)
		r.Header.Set("Referer", tc.referer)
		if got := backTo(r, "/photos", "picture-removed"); got != tc.want {
			t.Errorf("Referer %q: %q, want %q", tc.referer, got, tc.want)
		}
	}
}

// TestDiaryEntryPageAndComments: an entry in the list shows its newest three comments and links to its page, a comment links
// to its entry, the page has every comment in pages, and a comment removed there returns there. Edits show on the
// entry. Removed items and earlier versions are in the Recycle Bin and keep the entry's page, without a removal form.
func TestDiaryEntryPageAndComments(t *testing.T) {
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	fx := newFixture(t, devConfig())
	c := fx.client()
	expect(t, c.get("/diary/61"), http.StatusUnauthorized)
	c.signInDev("owner")
	author := seedPlayer(t, "dev-de1", "9741", "Author", 0)
	commenter := seedPlayer(t, "dev-de2", "9742", "Commenter", 0)

	store.SocialMu.Lock()
	store.DiaryPosts = []store.DiaryPost{
		{DiaryNo: "62", AvatarID: "9742", RegDate: "1700000002000", Content: "look at this", ScrapAvatarID: "9741", ScrapDiaryNo: "61"},
		{DiaryNo: "61", AvatarID: "9741", RegDate: "1700000001000", Content: "the original"},
	}
	err := store.SaveSocialLocked(store.SocialChange{Posts: []string{"61", "62"}, Scalars: true})
	for i := 1; i <= 102 && err == nil; i++ {
		no := strconv.Itoa(i)
		store.DiaryComments = append(store.DiaryComments, store.DiaryComment{CommentNo: no, DiaryNo: "61", OwnerAvatarID: "9741",
			CommentAvatarID: "9742", Content: "<i>remark " + no + ".", Date: strconv.Itoa(1700000100000 + i)})
		err = store.SaveSocialLocked(store.SocialChange{Comments: []string{no}})
	}
	store.SocialMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	has := func(path string, want, not []string) {
		t.Helper()
		r := c.get(path)
		expect(t, r, http.StatusOK)
		checkPage(t, path, r)
		for _, s := range want {
			if !strings.Contains(r.body, s) {
				t.Errorf("%s does not show %q", path, s)
			}
		}
		for _, s := range not {
			if strings.Contains(r.body, s) {
				t.Errorf("%s shows %q", path, s)
			}
		}
	}
	has("/diary?filter=1&posts=1&textonly=1",
		[]string{`<a href="/diary/61">All comments (102)</a>`, "&lt;i&gt;remark 102.", "remark 100.", `shares <a href="/diary/61">entry #61</a>`},
		[]string{"remark 99.", "All comments (0)"})
	has("/diary?filter=1&comments=1", []string{`#102 on <a href="/diary/61">entry #61</a>`}, nil)
	has("/diary/61", []string{"the original", "Comments 1–100 of 102", "remark 102.", "remark 3.", `href="/diary/61?page=2"`, `href="/diary" aria-current="page"`},
		[]string{"remark 2.", "All comments (", "data-diary-feed", "diary.js"})
	has("/diary/61?page=2", []string{"the original", "Comments 101–102 of 102", "remark 1.", "remark 2.", `href="/diary/61?page=1"`}, []string{"remark 3.", "?page=3"})
	has("/diary/62", []string{"look at this", "No comments on this entry."}, nil)
	has(fmt.Sprintf("/players/%d", author), []string{`<a href="/diary/61">61</a>`, `player=9741&amp;posts=1&amp;textonly=1">Diary entries by this player</a>`}, nil)
	expect(t, c.get("/diary/99"), http.StatusNotFound)
	expect(t, c.get("/diary/6x"), http.StatusBadRequest)
	expect(t, c.get("/diary/61?page=0"), http.StatusBadRequest)

	j := c.get("/diary.json?before_time=1700000001500&before_no=1&before_kind=post")
	expect(t, j, http.StatusOK)
	var out struct{ Rows []diaryRow }
	if err := json.Unmarshal([]byte(j.body), &out); err != nil || len(out.Rows) != 1 {
		t.Fatalf("older rows = %+v (err %v)", out.Rows, err)
	}
	if e := out.Rows[0]; e.CommentCount != 102 || len(e.Comments) != 3 || e.Comments[0].No != "102" {
		t.Errorf("entry 61 in the JSON = %+v", e)
	}

	for _, tc := range []struct {
		action, no, referer, want string
		pid                       int64
	}{
		{"remove-comment", "1", "/diary/61?page=2", "/diary/61?notice=comment-removed&page=2", commenter},
		{"remove-comment", "2", "/diary/61/x", "/diary?notice=comment-removed", commenter},
		{"remove-post", "61", "/diary/61", "/diary?notice=post-removed", author},
	} {
		form := url.Values{"csrf": {c.csrf()}, "player_id": {strconv.FormatInt(tc.pid, 10)}, "no": {tc.no}}
		req := c.req(http.MethodPost, "/diary/"+tc.action, form)
		req.Header.Set("Referer", tc.referer)
		r := c.send(req)
		expect(t, r, http.StatusSeeOther)
		if loc := r.Header.Get("Location"); loc != tc.want {
			t.Errorf("%s %s from %s goes to %q, want %q", tc.action, tc.no, tc.referer, loc, tc.want)
		}
	}

	byStaff := " UTC by staff dev-owner</span>"
	has("/diary/61", []string{"the original", byStaff, "Comments 1–100 of 102"}, []string{`action="/diary/remove-`})
	has("/bin?filter=1&posts=1&photos=1&textonly=1&player=9741",
		[]string{"<h1>Recycle Bin</h1>", `href="/bin" aria-current="page"`, `href="/bin/photos?player=9741"`, "the original", byStaff, `<a href="/diary/61">All comments (102)</a>`, "Showing 1–1 of 1"},
		[]string{"remark", "data-diary-feed", "diary.js", `action="/diary/remove-`})
	has("/bin?page=2", []string{"Showing 51–100 of 103", `href="/bin"`, `href="/bin?page=3"`}, nil)
	expect(t, c.get("/bin?page=0"), http.StatusBadRequest)
	has("/diary", []string{"look at this"}, []string{"the original"})
	has(fmt.Sprintf("/players/%d", author), []string{`<a href="/bin?player=9741">Recycle Bin of this player</a>`}, nil)

	for _, text := range []string{"second words", "third words"} {
		if _, found, err := store.ModifyDiaryPost("9742", "62", func(p *store.DiaryPost) { p.Content = text }); err != nil || !found {
			t.Fatalf("edit: found %t, err %v", found, err)
		}
	}
	has("/diary", []string{"third words", `<a href="/diary/62" class="pill warn">Edited 2×</a>`}, []string{"second words", "look at this"})
	has("/diary/62", []string{"third words", "Edited 2 times", "second words", "look at this", "Earlier version", "Replaced ", " UTC by the author", `action="/diary/remove-post"`}, nil)
	has("/bin?filter=1&versions=1&textonly=1", []string{"second words", "look at this", "Showing 1–2 of 2"}, []string{"third words", "the original"})
	for by, want := range map[string]string{"avatar:1": "the author", "avatar:2": "avatar 2", "staff:discord:123456": "staff discord:…3456"} {
		if got := deletedByLabel(by, "1"); got != want {
			t.Errorf("deleted by %s = %q, want %q", by, got, want)
		}
	}
}
