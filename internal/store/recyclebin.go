package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The Recycle Bin (schema v15; owner, 2026-12-07): what a player or staff deletes or overwrites leaves the game and stays for
// staff, with no expiry.
//   - deleted_diary holds deleted diary entries (with their likes), deleted comments and the earlier versions of edited entries:
//     one row each, under the author's avatar id, with when and by whom. Deleting an entry takes its comments along.
//   - media_files.binned marks a picture that left the game this way. Its row and file stay and staff see it; the game answers
//     404 for it, it cannot be posted again, and nothing cleans it up. PurgeBinnedMedia is the one real delete.
//
// A kept picture still counts towards its owner's upload quota, which bounds what a client can pile up here (owner, 2026-12-08:
// without it, uploading and deleting in a loop could fill the server-wide cap). Delete Avatar has its own records
// (deletedavatars.go).
// ponytail: no cap on the versions of one entry; the request limits bound them, as they bound the chat log.

// DeletedByAvatar starts the deleted_by and binned_by value of a player's own action; a staff action has DeletedByStaff and the
// staff identity.
const (
	DeletedByAvatar = "avatar:"
	DeletedByStaff  = "staff:"
)

// Kinds of a deleted_diary row.
const (
	binPost    = "post"
	binComment = "comment"
	binVersion = "version" // the entry as it was before an edit
)

// binData is the data column: the post (with its likes when it was deleted), or the comment, as it was.
type binData struct {
	Post    *DiaryPost    `json:"post,omitempty"`
	Likes   []DiaryLike   `json:"likes,omitempty"`
	Comment *DiaryComment `json:"comment,omitempty"`
}

// deletedBy is who an action is recorded under: the staff member of the audit row, else the avatar aid.
func deletedBy(aid string, audit *staffAudit) string {
	if audit != nil {
		return DeletedByStaff + audit.actor
	}
	return DeletedByAvatar + aid
}

// binTx writes one deleted_diary row in the transaction that deletes or changes the item.
func binTx(tx *sql.Tx, kind, no, diaryNo, aid, by string, data binData) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO deleted_diary (kind, no, diary_no, aid, deleted_at, deleted_by, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		kind, no, diaryNo, aid, time.Now().UTC().Format(time.RFC3339), by, string(raw))
	return err
}

// binCommentsTx keeps deleted comments.
func binCommentsTx(tx *sql.Tx, by string, comments ...DiaryComment) error {
	for _, c := range comments {
		if err := binTx(tx, binComment, c.CommentNo, c.DiaryNo, c.CommentAvatarID, by, binData{Comment: &c}); err != nil {
			return err
		}
	}
	return nil
}

// binPostTx keeps a post: kind binPost when it is deleted, binVersion when it is about to change.
func binPostTx(tx *sql.Tx, kind, by string, post DiaryPost, likes []DiaryLike) error {
	return binTx(tx, kind, post.DiaryNo, post.DiaryNo, post.AvatarID, by, binData{Post: &post, Likes: likes})
}

// binMediaTx moves pictures to the bin. One that is already there keeps its time and name.
func binMediaTx(tx *sql.Tx, by string, files ...MediaFile) error {
	for _, f := range files {
		if _, err := tx.Exec(`UPDATE media_files SET binned = ?, binned_by = ? WHERE id = ? AND binned = ''`,
			time.Now().UTC().Format(time.RFC3339), by, f.ID); err != nil {
			return err
		}
	}
	return nil
}

// PurgeBinnedMedia deletes a picture of the bin for good: its row and its file, with an audit row (the row id, kind and reason,
// never the picture). ErrNoItem when the picture is not in the bin.
func PurgeBinnedMedia(mediaID int64, reason, actor string) error {
	reason, err := cleanReason(reason)
	if err != nil {
		return err
	}
	d := attachedDB()
	if d == nil {
		return ErrNoDatabase
	}
	var row MediaFile
	if err := d.Update(func(tx *sql.Tx) error {
		var found bool
		var err error
		if row, found, err = mediaRow(tx, "id", mediaID); err != nil {
			return err
		}
		if !found || row.Binned == "" || !mediaFileOK(row.File) {
			return ErrNoItem
		}
		if err := deleteMediaRowsTx(tx, []MediaFile{row}); err != nil {
			return err
		}
		return auditTx(tx, actor, "purge-media", "avatar:"+row.Owner, map[string]any{"aid": row.Owner, "media": row.ID, "kind": row.Kind, "reason": reason})
	}); err != nil {
		return err
	}
	RemoveMediaFiles([]MediaFile{row})
	return nil
}

// EraseDiaryCommentLocked is the in-game delete of DiaryComments[i] by the avatar aid: the comment leaves the list and goes to
// the bin, in one save. Caller holds SocialMu.
func EraseDiaryCommentLocked(i int, aid string) error { return eraseCommentLocked(i, aid, nil) }

// eraseCommentLocked is EraseDiaryCommentLocked, with the audit row of a staff removal when audit is set.
func eraseCommentLocked(i int, aid string, audit *staffAudit) error {
	prev := DiaryComments
	gone := prev[i]
	DiaryComments = append(append(make([]DiaryComment, 0, len(prev)-1), prev[:i]...), prev[i+1:]...)
	err := saveSocialExtraLocked(SocialChange{Comments: []string{gone.CommentNo}}, func(tx *sql.Tx) error {
		return binCommentsTx(tx, deletedBy(aid, audit), gone)
	}, audit)
	if err != nil {
		DiaryComments = prev
	}
	return err
}

// binFrom joins accounts as MediaSearch does: a.aid <> '0' matches the partial index accounts_aid.
const binFrom = `deleted_diary d LEFT JOIN accounts a ON a.aid = d.aid AND a.aid <> '0' `

// binItems reads the deleted_diary rows (alias d, the author's account a) that clause picks, as rows of the moderation view.
// Without a database there are none.
func (m diaryModMatcher) binItems(clause string, args ...any) ([]diaryModItem, error) {
	d := attachedDB()
	if d == nil {
		return nil, nil
	}
	m.filter = DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true}
	var items []diaryModItem
	err := d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT d.kind, d.deleted_at, d.deleted_by, d.data FROM `+binFrom+clause, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, at, by, raw string
			var data binData
			if err := rows.Scan(&kind, &at, &by, &raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				return fmt.Errorf("deleted_diary row: %w", err)
			}
			var it diaryModItem
			switch {
			case data.Post != nil:
				it, _ = m.matchPost(*data.Post)
			case data.Comment != nil:
				it, _ = m.matchComment(*data.Comment)
			default:
				return errors.New("deleted_diary row: neither a post nor a comment")
			}
			it.row.Kind, it.row.DeletedAt, it.row.DeletedBy = kind, at, by
			items = append(items, it)
		}
		return rows.Err()
	})
	return items, err
}

// binCounts is the number of deleted_diary rows of kind for each of the entries nos.
func binCounts(kind string, nos []string) (map[string]int, error) {
	out := map[string]int{}
	d := attachedDB()
	if d == nil || len(nos) == 0 {
		return out, nil
	}
	args := []any{kind}
	for _, no := range nos {
		args = append(args, no)
	}
	err := d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT diary_no, COUNT(*) FROM deleted_diary
			WHERE kind = ? AND diary_no IN (?`+strings.Repeat(",?", len(nos)-1)+`) GROUP BY diary_no`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var no string
			var n int
			if err := rows.Scan(&no, &n); err != nil {
				return err
			}
			out[no] = n
		}
		return rows.Err()
	})
	return out, err
}

// BinSearch returns the deleted entries and comments and the earlier versions that f keeps, the latest first: the
// [offset : offset+limit] slice and the number of all matches. f means what it means for the live list, except that a comment's
// entry owner matches by avatar id only; a digits-only Player matches avatar ids only (PlayerQueryIsAid); its picture choices apply
// to entries and versions. Guestbook is ignored: the Recycle Bin has no guestbook items.
func BinSearch(f DiaryModFilter, offset, limit int) (rows []DiaryModRow, total int, err error) {
	if limit < 1 || limit > 200 || offset < 0 {
		return nil, 0, fmt.Errorf("%w: invalid diary search offset or limit", ErrBadInput)
	}
	d := attachedDB()
	if d == nil {
		return nil, 0, ErrNoDatabase
	}
	var kinds []string
	for _, k := range []struct {
		on   bool
		kind string
	}{{f.Posts, binPost}, {f.Versions, binVersion}} {
		const pictures = ` AND COALESCE(json_array_length(d.data, '$.post.images'), 0)`
		if k.on && f.WithPhotos {
			kinds = append(kinds, `d.kind = '`+k.kind+`'`+pictures+` > 0`)
		}
		if k.on && f.TextOnly {
			kinds = append(kinds, `d.kind = '`+k.kind+`'`+pictures+` = 0`)
		}
	}
	if f.Comments {
		kinds = append(kinds, `d.kind = '`+binComment+`'`)
	}
	if len(kinds) == 0 {
		return []DiaryModRow{}, 0, nil
	}
	where := `WHERE (` + strings.Join(kinds, ` OR `) + `)`
	var args []any
	if f.Player != "" {
		where += ` AND (d.aid = ? OR json_extract(d.data, '$.comment.ownerAvatarId') = ?`
		args = append(args, f.Player, f.Player)
		if !PlayerQueryIsAid(f.Player) {
			where += ` OR instr(lower(COALESCE(NULLIF(a.name, ''), json_extract(d.data, '$.post.nickname'), json_extract(d.data, '$.comment.nickname'), '')), lower(?)) > 0`
			args = append(args, f.Player)
		}
		where += `)`
	}
	if f.Text != "" {
		where += ` AND instr(lower(COALESCE(json_extract(d.data, '$.post.title'), '') || char(10)
			|| COALESCE(json_extract(d.data, '$.post.content'), json_extract(d.data, '$.comment.content'), '')), lower(?)) > 0`
		args = append(args, f.Text)
	}
	if err := d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+binFrom+where, args...).Scan(&total)
	}); err != nil {
		return nil, 0, err
	}
	AccountsMu.Lock()
	m := newDiaryModMatcher(f)
	AccountsMu.Unlock()
	items, err := m.binItems(where+` ORDER BY d.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	if rows, err = resolveDiaryPagePhotos(items); err != nil {
		return nil, 0, err
	}
	var posts []string
	for _, r := range rows {
		if r.Kind == binPost {
			posts = append(posts, r.No)
		}
	}
	comments, err := binCounts(binComment, posts)
	if err != nil {
		return nil, 0, err
	}
	edits, err := binCounts(binVersion, posts)
	if err != nil {
		return nil, 0, err
	}
	for i := range rows {
		if rows[i].Kind == binPost {
			rows[i].CommentCount, rows[i].EditCount = comments[rows[i].No], edits[rows[i].No]
		}
	}
	return rows, total, nil
}

// binnedPost returns the deleted post with number no; found is false when none is kept.
func binnedPost(no string) (post DiaryPost, found bool, err error) {
	d := attachedDB()
	if d == nil {
		return DiaryPost{}, false, nil
	}
	var raw string
	err = d.View(func(q Querier) error {
		return q.QueryRow(`SELECT data FROM deleted_diary WHERE diary_no = ? AND kind = ?`, no, binPost).Scan(&raw)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return DiaryPost{}, false, nil
	}
	var data binData
	if err == nil {
		err = json.Unmarshal([]byte(raw), &data)
	}
	if err != nil || data.Post == nil {
		return DiaryPost{}, false, err
	}
	return *data.Post, true, nil
}
