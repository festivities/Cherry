package store

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"cherry/internal/httpx"
)

// DiaryModFilter narrows the staff Diary entries moderation view (Moderation -> Diary entries).
type DiaryModFilter struct {
	Posts      bool   // include diary posts
	Comments   bool   // include diary comments
	Guestbook  bool   // include guestbook entries and their replies (the Recycle Bin has none)
	WithPhotos bool   // when Posts is true: include posts with len(Images) > 0
	TextOnly   bool   // when Posts is true: include posts with len(Images) == 0
	Player     string // avatar id (digits only: exact match) or part of the name (case-insensitive substring); a post matches by its author, a comment, entry or reply by its writer or its owner or host
	Text       string // case-insensitive substring of title or content
	Versions   bool   // include the earlier versions of edited posts (BinSearch only)
}

// DiaryModRow is one diary entry, comment, guestbook entry or guestbook reply returned by the moderation search.
type DiaryModRow struct {
	Kind           string // "post", "comment", "guestbook" (an entry in a guestbook), "reply" (a reply in one), or "version" (an earlier version of a post, recyclebin.go)
	No             string // DiaryNo for post, CommentNo for comment, GuestHistNo for guestbook, ReplyHistNo for reply
	PostNo         string // DiaryNo of parent post for comment, GuestHistNo of the parent entry for reply (empty otherwise)
	Time           int64  // Unix milliseconds UTC (parsed from RegDate / Date / RegYmdt; 0 if unparseable)
	RawDate        string // original date fallback when Time == 0
	AuthorAid      string
	AuthorName     string
	AuthorPlayerID int64  // accounts row id (0 if no account row now)
	OwnerAid       string // for comments, guestbook entries and replies: the diary owner's or the guestbook host's avatar id
	OwnerName      string // and their current account name ("" if unknown)
	OwnerPlayerID  int64  // and their accounts row id (0 if none)
	Title          string // for posts
	Content        string
	OpenState      string        // for posts ("public", "friend", "private", etc.); for guestbook entries "secret" when secret
	HasPhotos      bool          // for posts: len(Images) > 0
	PhotoIDs       []int64       // resolved media_files.id values for inline /photos/{id}/file thumbnails
	SharedNo       string        // for posts: DiaryNo of the original when the post shares another entry
	CommentCount   int           // for posts: its comments; for guestbook entries: its replies
	Comments       []DiaryModRow // for posts: its newest diaryModPreview comments, newest first; for guestbook entries: all its replies, newest first
	EditCount      int           // for posts: its earlier versions in the Recycle Bin
	DeletedAt      string        // for an item of the Recycle Bin: when it was deleted or replaced, RFC 3339 UTC ("" = live)
	DeletedBy      string        // and who did it: DeletedByAvatar + avatar id, or DeletedByStaff + staff identity
}

// DiaryCursor holds one number per kind of feed item: the highest DiaryNo, CommentNo, GuestHistNo and ReplyHistNo.
type DiaryCursor struct {
	Post, Comment, Entry, Reply int64
}

// diaryModKinds are the kinds a feed cursor (DiaryModBefore) can name.
var diaryModKinds = []string{"post", "comment", "guestbook", "reply"}

// IsDiaryModKind reports whether kind is a row kind a feed cursor can name.
func IsDiaryModKind(kind string) bool {
	return slices.Contains(diaryModKinds, kind)
}

// PlayerQueryIsAid reports whether a Player filter value is an avatar id (digits only). Such a value matches avatar ids only
// (the diary, Recycle Bin, chat and photo filters alike); any other value matches names as a case-insensitive substring.
func PlayerQueryIsAid(q string) bool {
	return httpx.IsAllDigits(q)
}

const diaryModPreview = 3 // comments an entry carries in the list; DiaryModEntry has them all

type diaryAccInfo struct {
	id   int64
	name string
}

type diaryModItem struct {
	row        DiaryModRow
	noNum      int64
	noValid    bool
	photoFiles []string
}

type diaryModMatcher struct {
	filter      DiaryModFilter
	aidQuery    bool // the Player filter is digits: it matches avatar ids only
	lowerPlayer string
	lowerText   string
	byAid       map[string]diaryAccInfo
}

func newDiaryModMatcher(f DiaryModFilter) diaryModMatcher {
	byAid := make(map[string]diaryAccInfo, len(accountList))
	for _, acc := range accountList {
		if acc.Aid != "" && acc.Aid != "0" {
			byAid[acc.Aid] = diaryAccInfo{id: accountRows[acc].id, name: acc.Name}
		}
	}
	return diaryModMatcher{
		filter:      f,
		aidQuery:    PlayerQueryIsAid(f.Player),
		lowerPlayer: strings.ToLower(f.Player),
		lowerText:   strings.ToLower(f.Text),
		byAid:       byAid,
	}
}

func parseDiaryTime(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func parseDiaryNo(no string) (int64, bool) {
	n, err := strconv.ParseInt(no, 10, 64)
	return n, err == nil
}

func (m diaryModMatcher) resolveAuthor(aid, fallback string) (int64, string) {
	if info, ok := m.byAid[aid]; ok {
		name := info.name
		if name == "" {
			name = fallback
		}
		return info.id, name
	}
	return 0, fallback
}

func (m diaryModMatcher) resolveOwner(aid string) (int64, string) {
	if info, ok := m.byAid[aid]; ok {
		return info.id, info.name
	}
	return 0, ""
}

// playerHit reports whether the Player filter names a party with avatar id aid and account name name (see DiaryModFilter.Player).
func (m diaryModMatcher) playerHit(aid, name string) bool {
	if aid == m.filter.Player {
		return true
	}
	return !m.aidQuery && strings.Contains(strings.ToLower(name), m.lowerPlayer)
}

func (m diaryModMatcher) matchPost(p DiaryPost) (diaryModItem, bool) {
	if !m.filter.Posts {
		return diaryModItem{}, false
	}
	hasPhotos := len(p.Images) > 0
	if !((hasPhotos && m.filter.WithPhotos) || (!hasPhotos && m.filter.TextOnly)) {
		return diaryModItem{}, false
	}
	authorID, authorName := m.resolveAuthor(p.AvatarID, p.Nickname)
	if m.filter.Player != "" && !m.playerHit(p.AvatarID, authorName) {
		return diaryModItem{}, false
	}
	if m.filter.Text != "" {
		if !strings.Contains(strings.ToLower(p.Title), m.lowerText) && !strings.Contains(strings.ToLower(p.Content), m.lowerText) {
			return diaryModItem{}, false
		}
	}
	t := parseDiaryTime(p.RegDate)
	rawDate := ""
	if t == 0 {
		rawDate = p.RegDate
	}
	noNum, noValid := parseDiaryNo(p.DiaryNo)
	return diaryModItem{
		row: DiaryModRow{
			Kind:           "post",
			No:             p.DiaryNo,
			Time:           t,
			RawDate:        rawDate,
			AuthorAid:      p.AvatarID,
			AuthorName:     authorName,
			AuthorPlayerID: authorID,
			Title:          p.Title,
			Content:        p.Content,
			OpenState:      p.OpenState,
			HasPhotos:      hasPhotos,
			SharedNo:       p.ScrapDiaryNo,
		},
		noNum:      noNum,
		noValid:    noValid,
		photoFiles: diaryImageFiles(p.Images),
	}, true
}

// diaryImageFiles is the stored files (media_files.file) that a post's pictures name.
func diaryImageFiles(images []DiaryImage) []string {
	var files []string
	for _, img := range images {
		if file, ok := MediaRefFile(img.ImageURL); ok {
			files = append(files, file)
		}
	}
	return files
}

func (m diaryModMatcher) matchComment(c DiaryComment) (diaryModItem, bool) {
	if !m.filter.Comments {
		return diaryModItem{}, false
	}
	authorID, authorName := m.resolveAuthor(c.CommentAvatarID, c.Nickname)
	ownerID, ownerName := m.resolveOwner(c.OwnerAvatarID)
	if m.filter.Player != "" && !m.playerHit(c.CommentAvatarID, authorName) && !m.playerHit(c.OwnerAvatarID, ownerName) {
		return diaryModItem{}, false
	}
	if m.filter.Text != "" && !strings.Contains(strings.ToLower(c.Content), m.lowerText) {
		return diaryModItem{}, false
	}
	t := parseDiaryTime(c.Date)
	rawDate := ""
	if t == 0 {
		rawDate = c.Date
	}
	noNum, noValid := parseDiaryNo(c.CommentNo)
	return diaryModItem{
		row: DiaryModRow{
			Kind:           "comment",
			No:             c.CommentNo,
			PostNo:         c.DiaryNo,
			Time:           t,
			RawDate:        rawDate,
			AuthorAid:      c.CommentAvatarID,
			AuthorName:     authorName,
			AuthorPlayerID: authorID,
			OwnerAid:       c.OwnerAvatarID,
			OwnerName:      ownerName,
			OwnerPlayerID:  ownerID,
			Content:        c.Content,
		},
		noNum:   noNum,
		noValid: noValid,
	}, true
}

// replyRow is reply r of guestbook entry e as a row: its writer is the author, the entry's host the owner.
func (m diaryModMatcher) replyRow(e SavedGuestbookEntry, r GuestbookReply) DiaryModRow {
	authorID, authorName := m.resolveAuthor(r.ReplyAvtNo, r.ReplyNickname)
	ownerID, ownerName := m.resolveOwner(e.HostAvtNo)
	t := parseDiaryTime(r.RegYmdt)
	rawDate := ""
	if t == 0 {
		rawDate = r.RegYmdt
	}
	return DiaryModRow{
		Kind:           "reply",
		No:             r.ReplyHistNo,
		PostNo:         e.GuestHistNo,
		Time:           t,
		RawDate:        rawDate,
		AuthorAid:      r.ReplyAvtNo,
		AuthorName:     authorName,
		AuthorPlayerID: authorID,
		OwnerAid:       e.HostAvtNo,
		OwnerName:      ownerName,
		OwnerPlayerID:  ownerID,
		Content:        r.Content,
	}
}

// matchGuestbook is guestbook entry e as a row when the filter keeps it. All its replies come with it, newest first, whether
// they match or not. Player matches the writer or the host, Text the content.
func (m diaryModMatcher) matchGuestbook(e SavedGuestbookEntry) (diaryModItem, bool) {
	if !m.filter.Guestbook {
		return diaryModItem{}, false
	}
	authorID, authorName := m.resolveAuthor(e.GuestAvtNo, e.GuestNickname)
	ownerID, ownerName := m.resolveOwner(e.HostAvtNo)
	if m.filter.Player != "" && !m.playerHit(e.GuestAvtNo, authorName) && !m.playerHit(e.HostAvtNo, ownerName) {
		return diaryModItem{}, false
	}
	if m.filter.Text != "" && !strings.Contains(strings.ToLower(e.Content), m.lowerText) {
		return diaryModItem{}, false
	}
	t := parseDiaryTime(e.RegYmdt)
	rawDate := ""
	if t == 0 {
		rawDate = e.RegYmdt
	}
	noNum, noValid := parseDiaryNo(e.GuestHistNo)
	row := DiaryModRow{
		Kind:           "guestbook",
		No:             e.GuestHistNo,
		Time:           t,
		RawDate:        rawDate,
		AuthorAid:      e.GuestAvtNo,
		AuthorName:     authorName,
		AuthorPlayerID: authorID,
		OwnerAid:       e.HostAvtNo,
		OwnerName:      ownerName,
		OwnerPlayerID:  ownerID,
		Content:        e.Content,
		CommentCount:   len(e.Reply),
	}
	if e.Secret {
		row.OpenState = "secret"
	}
	// The replies are kept oldest first.
	for i := len(e.Reply) - 1; i >= 0; i-- {
		row.Comments = append(row.Comments, m.replyRow(e, e.Reply[i]))
	}
	return diaryModItem{row: row, noNum: noNum, noValid: noValid}, true
}

// matchGuestbookReply is reply r of entry e as its own row when the filter keeps it. Player matches the writer or the host,
// Text the content.
func (m diaryModMatcher) matchGuestbookReply(e SavedGuestbookEntry, r GuestbookReply) (diaryModItem, bool) {
	if !m.filter.Guestbook {
		return diaryModItem{}, false
	}
	row := m.replyRow(e, r)
	if m.filter.Player != "" && !m.playerHit(row.AuthorAid, row.AuthorName) && !m.playerHit(row.OwnerAid, row.OwnerName) {
		return diaryModItem{}, false
	}
	if m.filter.Text != "" && !strings.Contains(strings.ToLower(r.Content), m.lowerText) {
		return diaryModItem{}, false
	}
	noNum, noValid := parseDiaryNo(r.ReplyHistNo)
	return diaryModItem{row: row, noNum: noNum, noValid: noValid}, true
}

// guestbookItems returns the guestbook entries and the replies that the filter keeps, and the highest number of each kind in
// the book, matching or not. Caller holds SocialMu.
func (m diaryModMatcher) guestbookItems() (entries, replies []diaryModItem, top DiaryCursor) {
	for _, e := range GuestbookEntries {
		if n, ok := parseDiaryNo(e.GuestHistNo); ok {
			top.Entry = max(top.Entry, n)
		}
		if it, ok := m.matchGuestbook(e); ok {
			entries = append(entries, it)
		}
		for _, r := range e.Reply {
			if n, ok := parseDiaryNo(r.ReplyHistNo); ok {
				top.Reply = max(top.Reply, n)
			}
			if it, ok := m.matchGuestbookReply(e, r); ok {
				replies = append(replies, it)
			}
		}
	}
	return entries, replies, top
}

// afterCap keeps the items whose number is above after, the first limit of them in ascending number order. When more follow, the
// cursor moves to the last kept number; otherwise to the highest number in the book (maxNo) or after, whichever is larger.
func afterCap(items []diaryModItem, after, maxNo int64, limit int) (kept []diaryModItem, latest int64, more bool) {
	kept = slices.DeleteFunc(items, func(it diaryModItem) bool { return it.noNum <= after })
	slices.SortFunc(kept, func(a, b diaryModItem) int {
		return cmp.Compare(a.noNum, b.noNum)
	})
	if len(kept) > limit {
		kept = kept[:limit]
		return kept, kept[limit-1].noNum, true
	}
	return kept, max(after, maxNo), false
}

// compareDiaryModNewestFirst sorts newest-first: Time DESC, No parsed as int64 DESC (falling back to No DESC), Kind DESC.
// (kind, No) is unique, so the order is total.
func compareDiaryModNewestFirst(a, b diaryModItem) int {
	if a.row.Time != b.row.Time {
		return cmp.Compare(b.row.Time, a.row.Time)
	}
	switch {
	case a.noValid && b.noValid:
		if a.noNum != b.noNum {
			return cmp.Compare(b.noNum, a.noNum)
		}
		if a.row.No != b.row.No {
			return cmp.Compare(b.row.No, a.row.No)
		}
	case a.noValid != b.noValid:
		if a.noValid {
			return -1
		}
		return 1
	default:
		if a.row.No != b.row.No {
			return cmp.Compare(b.row.No, a.row.No)
		}
	}
	return cmp.Compare(b.row.Kind, a.row.Kind)
}

func resolveDiaryPagePhotos(items []diaryModItem) ([]DiaryModRow, error) {
	rows := make([]DiaryModRow, len(items))
	if len(items) == 0 {
		return rows, nil
	}
	seen := make(map[string]struct{})
	var uniqueFiles []string
	for _, it := range items {
		for _, f := range it.photoFiles {
			if _, ok := seen[f]; !ok {
				seen[f] = struct{}{}
				uniqueFiles = append(uniqueFiles, f)
			}
		}
	}
	var fileToID map[string]int64
	if len(uniqueFiles) > 0 {
		if d := attachedDB(); d != nil {
			fileToID = make(map[string]int64, len(uniqueFiles))
			args := make([]any, len(uniqueFiles))
			for i, f := range uniqueFiles {
				args[i] = f
			}
			placeholders := strings.Repeat("?,", len(uniqueFiles)-1) + "?"
			query := `SELECT file, id FROM media_files WHERE file IN (` + placeholders + `)`
			if err := d.View(func(q Querier) error {
				qrows, err := q.Query(query, args...)
				if err != nil {
					return err
				}
				defer qrows.Close()
				for qrows.Next() {
					var f string
					var id int64
					if err := qrows.Scan(&f, &id); err != nil {
						return err
					}
					fileToID[f] = id
				}
				return qrows.Err()
			}); err != nil {
				return nil, err
			}
		}
	}
	for i, it := range items {
		rows[i] = it.row
		if len(it.photoFiles) > 0 && len(fileToID) > 0 {
			for _, f := range it.photoFiles {
				if id, ok := fileToID[f]; ok && id > 0 {
					rows[i].PhotoIDs = append(rows[i].PhotoIDs, id)
				}
			}
		}
	}
	return rows, nil
}

// addComments sets the comment count, the newest comments and the edit count of the posts in rows, whatever m's filter keeps.
// Guestbook rows keep the replies they carry.
func (m diaryModMatcher) addComments(rows []DiaryModRow) error {
	byPost := map[string][]diaryModItem{}
	var posts []string
	for _, r := range rows {
		if r.Kind == "post" {
			byPost[r.No] = nil
			posts = append(posts, r.No)
		}
	}
	if len(posts) == 0 {
		return nil
	}
	edits, err := binCounts(binVersion, posts)
	if err != nil {
		return err
	}
	m.filter = DiaryModFilter{Comments: true}
	SocialMu.Lock()
	for _, c := range DiaryComments {
		if list, ok := byPost[c.DiaryNo]; ok {
			it, _ := m.matchComment(c)
			byPost[c.DiaryNo] = append(list, it)
		}
	}
	SocialMu.Unlock()
	for i := range rows {
		if rows[i].Kind != "post" {
			continue
		}
		items := byPost[rows[i].No]
		slices.SortFunc(items, compareDiaryModNewestFirst)
		rows[i].CommentCount, rows[i].EditCount = len(items), edits[rows[i].No]
		for _, it := range items[:min(len(items), diaryModPreview)] {
			rows[i].Comments = append(rows[i].Comments, it.row)
		}
	}
	return nil
}

// DiaryEntry is one diary entry with its history: the entry as it is, or as it was when it was deleted; its earlier versions,
// the latest first; and a page of its comments, deleted ones included, newest first. Entry.CommentCount counts all of them.
type DiaryEntry struct {
	Entry              DiaryModRow
	Versions, Comments []DiaryModRow
}

// DiaryModEntry returns the diary entry with number no, live or deleted, and its comments [offset : offset+limit]. found is false
// when there is no such entry.
func DiaryModEntry(no string, offset, limit int) (e DiaryEntry, found bool, err error) {
	if limit < 1 || limit > 200 || offset < 0 {
		return e, false, fmt.Errorf("%w: invalid diary entry offset or limit", ErrBadInput)
	}
	AccountsMu.Lock()
	SocialMu.Lock()
	m := newDiaryModMatcher(DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true})
	var post, items []diaryModItem
	if i := slices.IndexFunc(DiaryPosts, func(p DiaryPost) bool { return p.DiaryNo == no }); i >= 0 {
		it, _ := m.matchPost(DiaryPosts[i])
		post = append(post, it)
		for _, c := range DiaryComments {
			if c.DiaryNo == no {
				it, _ := m.matchComment(c)
				items = append(items, it)
			}
		}
	}
	SocialMu.Unlock()
	AccountsMu.Unlock()
	binned, err := m.binItems(`WHERE d.diary_no = ? ORDER BY d.id DESC`, no)
	if err != nil {
		return e, false, err
	}
	var versions []diaryModItem
	for _, it := range binned {
		switch {
		case it.row.Kind == binComment:
			items = append(items, it)
		case it.row.Kind == binVersion:
			versions = append(versions, it)
		case post == nil:
			post = append(post, it)
		}
	}
	if post == nil {
		return e, false, nil
	}
	rows, err := resolveDiaryPagePhotos(append(post, versions...))
	if err != nil {
		return e, false, err
	}
	e.Entry, e.Versions = rows[0], rows[1:]
	e.Entry.CommentCount, e.Entry.EditCount = len(items), len(versions)
	slices.SortFunc(items, compareDiaryModNewestFirst)
	for _, it := range items[min(offset, len(items)):min(offset+limit, len(items))] {
		e.Comments = append(e.Comments, it.row)
	}
	return e, true, nil
}

// DiaryModMaxIDs returns the highest numeric DiaryNo, CommentNo, GuestHistNo and ReplyHistNo currently in memory.
func DiaryModMaxIDs() DiaryCursor {
	SocialMu.Lock()
	defer SocialMu.Unlock()
	var top DiaryCursor
	for _, p := range DiaryPosts {
		if n, ok := parseDiaryNo(p.DiaryNo); ok {
			top.Post = max(top.Post, n)
		}
	}
	for _, c := range DiaryComments {
		if n, ok := parseDiaryNo(c.CommentNo); ok {
			top.Comment = max(top.Comment, n)
		}
	}
	for _, e := range GuestbookEntries {
		if n, ok := parseDiaryNo(e.GuestHistNo); ok {
			top.Entry = max(top.Entry, n)
		}
		for _, r := range e.Reply {
			if n, ok := parseDiaryNo(r.ReplyHistNo); ok {
				top.Reply = max(top.Reply, n)
			}
		}
	}
	return top
}

// DiaryModSearch searches in-memory DiaryPosts, DiaryComments and the guestbook matching f, ordered newest-first,
// returning the requested [offset : offset+limit] slice, total matches, and whether more follow.
// PhotoIDs are resolved for the returned page only in a single SQLite query after releasing locks.
func DiaryModSearch(f DiaryModFilter, offset, limit int) (rows []DiaryModRow, total int, hasMore bool, err error) {
	if limit < 1 || limit > 200 || offset < 0 {
		return nil, 0, false, fmt.Errorf("%w: invalid diary search offset or limit", ErrBadInput)
	}
	AccountsMu.Lock()
	SocialMu.Lock()
	m := newDiaryModMatcher(f)
	var items []diaryModItem
	if f.Posts {
		for _, p := range DiaryPosts {
			if it, ok := m.matchPost(p); ok {
				items = append(items, it)
			}
		}
	}
	if f.Comments {
		for _, c := range DiaryComments {
			if it, ok := m.matchComment(c); ok {
				items = append(items, it)
			}
		}
	}
	entries, replies, _ := m.guestbookItems()
	items = append(items, entries...)
	items = append(items, replies...)
	SocialMu.Unlock()
	AccountsMu.Unlock()

	slices.SortFunc(items, compareDiaryModNewestFirst)
	total = len(items)
	if offset >= total {
		return []DiaryModRow{}, total, false, nil
	}
	end := min(offset+limit, total)
	page := items[offset:end]
	hasMore = end < total
	rows, err = resolveDiaryPagePhotos(page)
	if err != nil {
		return nil, 0, false, err
	}
	return rows, total, hasMore, m.addComments(rows)
}

// DiaryModBefore returns up to limit items matching f that fall strictly after (beforeTime, beforeNo, beforeKind)
// in the newest-first sort order, along with whether more items follow.
func DiaryModBefore(f DiaryModFilter, beforeTime, beforeNo int64, beforeKind string, limit int) (rows []DiaryModRow, hasMore bool, err error) {
	if limit < 1 || limit > 200 || beforeTime < 0 || beforeNo < 0 || !IsDiaryModKind(beforeKind) {
		return nil, false, fmt.Errorf("%w: invalid diary cursor or limit", ErrBadInput)
	}
	cursor := diaryModItem{
		row:     DiaryModRow{Time: beforeTime, No: strconv.FormatInt(beforeNo, 10), Kind: beforeKind},
		noNum:   beforeNo,
		noValid: true,
	}
	AccountsMu.Lock()
	SocialMu.Lock()
	m := newDiaryModMatcher(f)
	var items []diaryModItem
	if f.Posts {
		for _, p := range DiaryPosts {
			if it, ok := m.matchPost(p); ok && compareDiaryModNewestFirst(it, cursor) > 0 {
				items = append(items, it)
			}
		}
	}
	if f.Comments {
		for _, c := range DiaryComments {
			if it, ok := m.matchComment(c); ok && compareDiaryModNewestFirst(it, cursor) > 0 {
				items = append(items, it)
			}
		}
	}
	entries, replies, _ := m.guestbookItems()
	for _, it := range slices.Concat(entries, replies) {
		if compareDiaryModNewestFirst(it, cursor) > 0 {
			items = append(items, it)
		}
	}
	SocialMu.Unlock()
	AccountsMu.Unlock()

	slices.SortFunc(items, compareDiaryModNewestFirst)
	hasMore = len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	rows, err = resolveDiaryPagePhotos(items)
	if err != nil {
		return nil, false, err
	}
	return rows, hasMore, m.addComments(rows)
}

// DiaryModAfter returns newly created matching posts (numeric DiaryNo above after.Post), comments (CommentNo above after.Comment),
// guestbook entries (GuestHistNo above after.Entry) and replies (ReplyHistNo above after.Reply), each kind capped at limit,
// combined and sorted ascending (Time ASC, NoNum ASC, Kind ASC) for real-time prepending. latest holds the cursor to poll with next.
func DiaryModAfter(f DiaryModFilter, after DiaryCursor, limit int) (rows []DiaryModRow, latest DiaryCursor, hasMore bool, err error) {
	if limit < 1 || limit > 200 || after.Post < 0 || after.Comment < 0 || after.Entry < 0 || after.Reply < 0 {
		return nil, DiaryCursor{}, false, fmt.Errorf("%w: invalid diary after cursor or limit", ErrBadInput)
	}
	AccountsMu.Lock()
	SocialMu.Lock()
	m := newDiaryModMatcher(f)
	var top DiaryCursor
	var postItems, commentItems []diaryModItem
	for _, p := range DiaryPosts {
		if n, ok := parseDiaryNo(p.DiaryNo); ok {
			top.Post = max(top.Post, n)
			if n > after.Post {
				if it, matched := m.matchPost(p); matched {
					postItems = append(postItems, it)
				}
			}
		}
	}
	for _, c := range DiaryComments {
		if n, ok := parseDiaryNo(c.CommentNo); ok {
			top.Comment = max(top.Comment, n)
			if n > after.Comment {
				if it, matched := m.matchComment(c); matched {
					commentItems = append(commentItems, it)
				}
			}
		}
	}
	entryItems, replyItems, book := m.guestbookItems()
	top.Entry, top.Reply = book.Entry, book.Reply
	SocialMu.Unlock()
	AccountsMu.Unlock()

	var postMore, commentMore, entryMore, replyMore bool
	postItems, latest.Post, postMore = afterCap(postItems, after.Post, top.Post, limit)
	commentItems, latest.Comment, commentMore = afterCap(commentItems, after.Comment, top.Comment, limit)
	entryItems, latest.Entry, entryMore = afterCap(entryItems, after.Entry, top.Entry, limit)
	replyItems, latest.Reply, replyMore = afterCap(replyItems, after.Reply, top.Reply, limit)
	hasMore = postMore || commentMore || entryMore || replyMore

	combined := slices.Concat(postItems, commentItems, entryItems, replyItems)
	slices.SortFunc(combined, func(a, b diaryModItem) int {
		return compareDiaryModNewestFirst(b, a)
	})

	rows, err = resolveDiaryPagePhotos(combined)
	if err != nil {
		return nil, DiaryCursor{}, false, err
	}
	return rows, latest, hasMore, m.addComments(rows)
}
