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

// Deleted diary entries and comments (schema v15; owner, 2026-12-07: a deleted entry is kept, tied to its author's avatar id).
// Whoever deletes one (the author, the owner of the entry a comment is on, or staff), it leaves the game and stays in
// deleted_diary with no expiry; an entry takes its comments and likes along. Its pictures keep their rows and files, which the
// staff panel shows and the game no longer serves. Delete Avatar has its own records (deletedavatars.go).

// deletedDiaryData is the data column: the post with its likes, or the comment, as it was when it was deleted.
type deletedDiaryData struct {
	Post    *DiaryPost    `json:"post,omitempty"`
	Likes   []DiaryLike   `json:"likes,omitempty"`
	Comment *DiaryComment `json:"comment,omitempty"`
}

// deletedDiaryFiles is the stored files the kept entries name. They are never cleaned up (referencedFilesLocked). The value is
// true for a file nothing live names: the game does not serve it. Guarded by SocialMu.
// ponytail: about 100 bytes of memory a deleted photo; a column of media_files is the upgrade at millions of them.
var deletedDiaryFiles = map[string]bool{}

// DeletedByAvatar is the deleted_by value of a player's own delete; a staff removal has DeletedByStaff and the staff identity.
const (
	DeletedByAvatar = "avatar:"
	DeletedByStaff  = "staff:"
)

// deletedBy is who a delete is recorded under: the staff member of the audit row, else the avatar aid.
func deletedBy(aid string, audit *staffAudit) string {
	if audit != nil {
		return DeletedByStaff + audit.actor
	}
	return DeletedByAvatar + aid
}

// keepDeletedDiaryTx writes what a delete removes to deleted_diary, in the transaction that removes it. post is nil when only
// comments go.
func keepDeletedDiaryTx(tx *sql.Tx, by string, post *DiaryPost, likes []DiaryLike, comments []DiaryComment) error {
	at := time.Now().UTC().Format(time.RFC3339)
	keep := func(kind, no, diaryNo, aid string, data deletedDiaryData) error {
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT OR REPLACE INTO deleted_diary (kind, no, diary_no, aid, deleted_at, deleted_by, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			kind, no, diaryNo, aid, at, by, string(raw))
		return err
	}
	for i := range comments {
		c := &comments[i]
		if err := keep("comment", c.CommentNo, c.DiaryNo, c.CommentAvatarID, deletedDiaryData{Comment: c}); err != nil {
			return err
		}
	}
	if post == nil {
		return nil
	}
	return keep("post", post.DiaryNo, post.DiaryNo, post.AvatarID, deletedDiaryData{Post: post, Likes: likes})
}

// keepDiaryFilesLocked protects the pictures of posts just deleted and hides from the game those that nothing live names. Call
// it after DiaryPosts holds the new list. Caller holds AccountsMu and SocialMu.
func keepDiaryFilesLocked(posts ...DiaryPost) {
	var live map[string]bool
	for _, p := range posts {
		for _, f := range diaryImageFiles(p.Images) {
			if live == nil {
				live = liveFilesLocked()
			}
			deletedDiaryFiles[f] = !live[f]
		}
	}
}

// loadDeletedDiaryFilesLocked rebuilds deletedDiaryFiles from d (nil = empty). Caller holds AccountsMu and SocialMu, with the
// accounts and the social store loaded.
func loadDeletedDiaryFilesLocked(d *DB) error {
	deletedDiaryFiles = map[string]bool{}
	if d == nil {
		return nil
	}
	var posts []DiaryPost
	if err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT data FROM deleted_diary WHERE kind = 'post'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var raw string
			var data deletedDiaryData
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				return fmt.Errorf("deleted_diary row: %w", err)
			}
			if data.Post != nil && len(data.Post.Images) > 0 {
				posts = append(posts, DiaryPost{Images: data.Post.Images})
			}
		}
		return rows.Err()
	}); err != nil {
		return err
	}
	keepDiaryFilesLocked(posts...)
	return nil
}

// PictureOfDeletedEntry reports whether file is kept only for a deleted diary entry. The game does not serve it.
func PictureOfDeletedEntry(file string) bool {
	SocialMu.Lock()
	defer SocialMu.Unlock()
	return deletedDiaryFiles[file]
}

// EraseDiaryCommentLocked is the in-game delete of DiaryComments[i] by the avatar aid: the comment leaves the list and is kept
// in deleted_diary, in one save. Caller holds SocialMu.
func EraseDiaryCommentLocked(i int, aid string) error { return eraseCommentLocked(i, aid, nil) }

// eraseCommentLocked is EraseDiaryCommentLocked, with the audit row of a staff removal when audit is set.
func eraseCommentLocked(i int, aid string, audit *staffAudit) error {
	prev := DiaryComments
	gone := prev[i]
	DiaryComments = append(append(make([]DiaryComment, 0, len(prev)-1), prev[:i]...), prev[i+1:]...)
	err := saveSocialExtraLocked(SocialChange{Comments: []string{gone.CommentNo}}, func(tx *sql.Tx) error {
		return keepDeletedDiaryTx(tx, deletedBy(aid, audit), nil, nil, []DiaryComment{gone})
	}, audit)
	if err != nil {
		DiaryComments = prev
	}
	return err
}

// deletedDiaryItems reads the deleted_diary rows (alias d, joined to the author's account a) that clause picks, as rows of the
// moderation view. Without a database there are none.
func (m diaryModMatcher) deletedDiaryItems(clause string, args ...any) ([]diaryModItem, error) {
	d := attachedDB()
	if d == nil {
		return nil, nil
	}
	m.filter = DiaryModFilter{Posts: true, Comments: true, WithPhotos: true, TextOnly: true}
	var items []diaryModItem
	err := d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT d.deleted_at, d.deleted_by, d.data FROM `+deletedDiaryFrom+clause, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var at, by, raw string
			var data deletedDiaryData
			if err := rows.Scan(&at, &by, &raw); err != nil {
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
			it.row.DeletedAt, it.row.DeletedBy = at, by
			items = append(items, it)
		}
		return rows.Err()
	})
	return items, err
}

// deletedDiaryFrom joins accounts as MediaSearch does: a.aid <> '0' matches the partial index accounts_aid.
const deletedDiaryFrom = `deleted_diary d LEFT JOIN accounts a ON a.aid = d.aid AND a.aid <> '0' `

// DeletedDiarySearch returns the kept deleted entries and comments that f keeps, the latest delete first: the
// [offset : offset+limit] slice and the number of all matches. f means what it means for the live list, except that a comment's
// entry owner matches by avatar id only.
func DeletedDiarySearch(f DiaryModFilter, offset, limit int) (rows []DiaryModRow, total int, err error) {
	if limit < 1 || limit > 200 || offset < 0 {
		return nil, 0, fmt.Errorf("%w: invalid diary search offset or limit", ErrBadInput)
	}
	d := attachedDB()
	if d == nil {
		return nil, 0, ErrNoDatabase
	}
	const pictures = `COALESCE(json_array_length(d.data, '$.post.images'), 0)`
	var kinds []string
	if f.Posts && f.WithPhotos {
		kinds = append(kinds, `d.kind = 'post' AND `+pictures+` > 0`)
	}
	if f.Posts && f.TextOnly {
		kinds = append(kinds, `d.kind = 'post' AND `+pictures+` = 0`)
	}
	if f.Comments {
		kinds = append(kinds, `d.kind = 'comment'`)
	}
	if len(kinds) == 0 {
		return []DiaryModRow{}, 0, nil
	}
	where := `WHERE (` + strings.Join(kinds, ` OR `) + `)`
	var args []any
	if f.Player != "" {
		where += ` AND (d.aid = ? OR json_extract(d.data, '$.comment.ownerAvatarId') = ?
			OR instr(lower(COALESCE(NULLIF(a.name, ''), json_extract(d.data, '$.post.nickname'), json_extract(d.data, '$.comment.nickname'), '')), lower(?)) > 0)`
		args = append(args, f.Player, f.Player, f.Player)
	}
	if f.Text != "" {
		where += ` AND instr(lower(COALESCE(json_extract(d.data, '$.post.title'), '') || char(10)
			|| COALESCE(json_extract(d.data, '$.post.content'), json_extract(d.data, '$.comment.content'), '')), lower(?)) > 0`
		args = append(args, f.Text)
	}
	if err := d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+deletedDiaryFrom+where, args...).Scan(&total)
	}); err != nil {
		return nil, 0, err
	}
	AccountsMu.Lock()
	m := newDiaryModMatcher(f)
	AccountsMu.Unlock()
	items, err := m.deletedDiaryItems(where+` ORDER BY d.id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	if rows, err = resolveDiaryPagePhotos(items); err != nil {
		return nil, 0, err
	}
	err = d.ViewBounded(func(ctx context.Context, tx *sql.Tx) error {
		for i := range rows {
			if rows[i].Kind != "post" {
				continue
			}
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM deleted_diary WHERE diary_no = ? AND kind = 'comment'`, rows[i].No).Scan(&rows[i].CommentCount); err != nil {
				return err
			}
		}
		return nil
	})
	return rows, total, err
}

// deletedPost returns the kept post with number no; found is false when none is kept.
func deletedPost(no string) (post DiaryPost, found bool, err error) {
	d := attachedDB()
	if d == nil {
		return DiaryPost{}, false, nil
	}
	var raw string
	err = d.View(func(q Querier) error {
		return q.QueryRow(`SELECT data FROM deleted_diary WHERE kind = 'post' AND no = ?`, no).Scan(&raw)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return DiaryPost{}, false, nil
	}
	var data deletedDiaryData
	if err == nil {
		err = json.Unmarshal([]byte(raw), &data)
	}
	if err != nil || data.Post == nil {
		return DiaryPost{}, false, err
	}
	return *data.Post, true, nil
}
