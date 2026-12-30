package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Deleted avatars (2026-11-21, user: avatar ids are never reused, so a deleted avatar and all its data stay viewable in the
// staff panel, with no expiry; updated 2026-12-05: avatars younger than MinArchivedAvatarAge (3 days) at deletion are not
// archived and pre-existing archive rows younger than that are pruned, so throwaway heart-farming alts do not bloat
// deleted_avatars). Delete Avatar keeps one row of deleted_avatars (schema v8) before it removes an eligible avatar: the
// whole record as JSON. Archived avatars' pictures are not removed (their rows and files keep the deleted aid as owner);
// unarchived avatars' pictures are cleaned up by PruneStaleMedia.

const (
	// MinArchivedAvatarAge is the minimum age of an avatar (between AvatarCreated and deletion) required to archive it in
	// deleted_avatars. Younger deleted avatars are dropped without archiving and existing rows younger than this are pruned.
	MinArchivedAvatarAge = 72 * time.Hour

	deletedImportKey  = "deleted_avatars.imported" // meta key: the jsonl records are imported (value: how many)
	deletedJSONLName  = "deleted-accounts.jsonl"   // the file the records were kept in before schema v8
	deletedListMax    = 200                        // rows a search or a list may ask for
	deletedImportNote = ".imported"
	deletedPruneBatch = 500 // rows deleted per transaction in PruneYoungDeletedAvatars
)

// ShouldArchiveDeletedAvatar reports whether an avatar created at avatarCreatedMs (Unix ms) should be archived in
// deleted_avatars when deleted at deletedAt. Avatars whose creation time is unknown (avatarCreatedMs <= 0) are archived so
// legacy records and tests without a creation timestamp are preserved.
func ShouldArchiveDeletedAvatar(avatarCreatedMs int64, deletedAt time.Time) bool {
	if avatarCreatedMs <= 0 {
		return true
	}
	return deletedAt.Sub(time.UnixMilli(avatarCreatedMs)) >= MinArchivedAvatarAge
}

// AvatarRecord is what Delete Avatar keeps of an avatar: its account as the store saves it (no access tokens, session keys or
// code hashes), its social rows, its chat, Treasure World board, circle and picture rows. It is the data column of a
// deleted_avatars row. Lines imported from the jsonl file before schema v8 have the same account and social fields.
type AvatarRecord struct {
	Time          string                `json:"time"`
	Account       StoredAccount         `json:"account"`
	Posts         []DiaryPost           `json:"posts"`
	Guestbook     []SavedGuestbookEntry `json:"guestbook"`
	Friendships   []Friendship          `json:"friendships"`
	Comments      []DiaryComment        `json:"comments"`
	Likes         []DiaryLike           `json:"likes"`
	Replies       []GuestbookReply      `json:"replies"`
	GuestbookRead uint64                `json:"guestbookRead"`
	ChatLog       []AvatarChatLine      `json:"chatLog"`           // the lines written while the avatar was being deleted; all of them in older records
	ChatKey       string                `json:"chatKey,omitempty"` // the lines before those, in deleted_chat; DeletedAvatarByID puts them into ChatLog
	ChatRooms     []ChatRoom            `json:"chatRooms"`         // 1:1 rooms the avatar was in, with their stored messages (Msgs)
	Treasure      *TreasureRecord       `json:"treasure,omitempty"`
	Circle        *CircleMembership     `json:"circle,omitempty"`
	Media         []MediaFile           `json:"media"` // the picture rows the avatar owned
}

// AvatarChatLine is one chat_log row of a deleted avatar: a line it sent, a line it received as target, or a line of one
// of its 1:1 rooms.
type AvatarChatLine struct {
	Time       int64  `json:"time"`
	Kind       string `json:"kind"`
	Channel    string `json:"channel"`
	Sender     string `json:"sender"`
	SenderName string `json:"senderName"`
	Target     string `json:"target,omitempty"`
	TargetName string `json:"targetName,omitempty"`
	Text       string `json:"text"`
}

// AvatarAccountOf is the account part of a record: the saved form of acc without its session keys, salts, legacy key hash
// and code hashes. StoredFrom never holds the access tokens.
func AvatarAccountOf(acc *Account) StoredAccount {
	s := StoredFrom(acc)
	s.SessionKey, s.SessionSalt, s.SessionEpoch, s.LegacyKeyHash, s.CodeHashes = "", "", 0, "", nil
	return s
}

// AccountOfRecord is the account of a record as an in-memory account, for reads only (the staff page's Garden and economy
// figures). It takes no lock and is never put in the account table.
func AccountOfRecord(s StoredAccount) *Account { return accountFromStored(s) }

// avatarChatLinesQuery is every chat_log line of one avatar after an id: sent, whispered to it, or in one of its 1:1 rooms.
// Every OR branch has an index (chat_log_sender, chat_log_whisper_target, chat_log_kind_channel), so it reads the avatar's own
// lines only; a bare "target = ?" has none and would scan all of chat_log. Only whisper and private lines carry a target, and
// private lines are already matched by their room (rooms are never deleted), so whisper is the one kind the target branch needs.
// Its kind is text and not a parameter: only then does SQLite promise to use the partial index. Until 2026-12-30 every whisper of the server was
// read here (620,000), 2 s from memory and 21 s from disk. An avatar can still have 60,000 lines of its own, so the long read
// is never done under AccountsMu (KeepAvatarChat).
const avatarChatLinesQuery = `SELECT id, time, kind, channel, sender, sender_name, target, target_name, text FROM chat_log
	WHERE id > ? AND (sender = ? OR (kind = '` + ChatWhisper + `' AND target = ?) OR (kind = ? AND channel IN (SELECT CAST(room_id AS TEXT) FROM chat_rooms WHERE aid_a = ? OR aid_b = ?)))
	ORDER BY id`

// AvatarChat is what KeepAvatarChat kept: the chat_log lines of Aid up to the row LastID, in deleted_chat under Key.
type AvatarChat struct {
	Aid    string
	Key    string // "" = there were none
	LastID int64
}

// deletedChatPart is how many chat lines one row of deleted_chat holds: about 300 KB, written in a few milliseconds.
const deletedChatPart = 2000

// avatarChatReading lets one KeepAvatarChat read at a time. The read pool has four connections (db.go), and requests that
// hold AccountsMu need one of them: four long reads at once would make every player wait.
var avatarChatReading sync.Mutex

// KeepAvatarChat copies aid's chat lines so far into deleted_chat, for the record of its deletion. A talkative avatar has
// tens of thousands (9 MB), so the caller holds no lock, and each part is a transaction of its own that other saves can go
// between. GatherAvatarHistoryLocked then takes the key and only the lines written since. The caller drops the copy when the
// avatar stays (DropAvatarChat).
// ponytail: a crash between the two leaves a copy that no record names; it only takes space.
func KeepAvatarChat(aid string) (AvatarChat, error) {
	chat := AvatarChat{Aid: aid}
	d := attachedDB()
	if d == nil {
		return chat, nil
	}
	lines, err := func() (lines []AvatarChatLine, err error) {
		avatarChatReading.Lock()
		defer avatarChatReading.Unlock()
		err = d.View(func(q Querier) error {
			lines, chat.LastID, err = readAvatarChat(q, aid, 0)
			return err
		})
		return lines, err
	}()
	if err != nil || len(lines) == 0 {
		return chat, err
	}
	chat.Key = aid + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	for part := range slices.Chunk(lines, deletedChatPart) {
		data, err := json.Marshal(part)
		if err == nil {
			err = d.Update(func(tx *sql.Tx) error {
				_, err := tx.Exec(`INSERT INTO deleted_chat (key, data) VALUES (?, ?)`, chat.Key, string(data))
				return err
			})
		}
		if err != nil {
			DropAvatarChat(chat)
			return chat, err
		}
	}
	return chat, nil
}

// DropAvatarChat removes what KeepAvatarChat kept for a deletion that did not happen. A failure is logged: the copy only
// takes space.
func DropAvatarChat(chat AvatarChat) {
	d := attachedDB()
	if d == nil || chat.Key == "" {
		return
	}
	if err := d.Update(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM deleted_chat WHERE key = ?`, chat.Key)
		return err
	}); err != nil {
		log.Printf("cherry: delete account: the kept chat of avatar %s was not removed: %v", chat.Aid, err)
	}
}

// readAvatarChat reads aid's lines after the row after, and the newest row of the log it looked at.
func readAvatarChat(q Querier, aid string, after int64) (out []AvatarChatLine, last int64, err error) {
	if err := q.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM chat_log`).Scan(&last); err != nil {
		return nil, 0, err
	}
	last = max(last, after)
	lines, err := q.Query(avatarChatLinesQuery, after, aid, aid, ChatPrivate, aid, aid)
	if err != nil {
		return nil, 0, err
	}
	defer lines.Close()
	for lines.Next() {
		var id int64
		var l AvatarChatLine
		if err := lines.Scan(&id, &l.Time, &l.Kind, &l.Channel, &l.Sender, &l.SenderName, &l.Target, &l.TargetName, &l.Text); err != nil {
			return nil, 0, err
		}
		out = append(out, l)
		last = max(last, id)
	}
	return out, last, lines.Err()
}

// GatherAvatarHistoryLocked fills the parts of rec that the store keeps for aid: its chat lines (the lines it sent and the
// lines of its 1:1 rooms), its 1:1 rooms with their stored messages, its Treasure World board, its circle and its picture
// rows. Caller holds AccountsMu and not SocialMu (the lock order is AccountsMu, CirclesMu, SocialMu). Without a database the
// database parts stay empty. chat is what KeepAvatarChat kept before the lock.
func GatherAvatarHistoryLocked(rec *AvatarRecord, aid string, chat AvatarChat) error {
	if chat.Aid != aid {
		chat = AvatarChat{Aid: aid}
	}
	if tr, ok := TreasureRecordOf(aid); ok {
		c := tr.Clone()
		rec.Treasure = &c
	}
	if c, ok := PlayerCircle(aid); ok {
		rec.Circle = &c
	}
	media, err := AccountMediaLocked(aid)
	if err != nil {
		return err
	}
	rec.Media = media
	d := attachedDB()
	if d == nil {
		return nil
	}
	var rooms []ChatRoom
	err = d.View(func(q Querier) error {
		var err error
		if rec.ChatLog, _, err = readAvatarChat(q, aid, chat.LastID); err != nil {
			return err
		}
		rec.ChatKey = chat.Key
		rr, err := q.Query(`SELECT data FROM chat_rooms WHERE aid_a = ? OR aid_b = ? ORDER BY id`, aid, aid)
		if err != nil {
			return err
		}
		defer rr.Close()
		for rr.Next() {
			var data string
			if err := rr.Scan(&data); err != nil {
				return err
			}
			var room ChatRoom
			if err := json.Unmarshal([]byte(data), &room); err != nil {
				return fmt.Errorf("chat room row: %w", err)
			}
			rooms = append(rooms, room)
		}
		return rr.Err()
	})
	if err != nil {
		return err
	}
	for i := range rooms {
		err := d.View(func(q Querier) error {
			msgs, err := q.Query(`SELECT sn, sec, sender, text FROM chat_messages WHERE room_id = ? ORDER BY id`, rooms[i].ID)
			if err != nil {
				return err
			}
			defer msgs.Close()
			for msgs.Next() {
				var m ChatMsg
				if err := msgs.Scan(&m.Sn, &m.Sec, &m.Sender, &m.Text); err != nil {
					return err
				}
				rooms[i].Msgs = append(rooms[i].Msgs, m)
			}
			return msgs.Err()
		})
		if err != nil {
			return err
		}
	}
	rec.ChatRooms = rooms
	return nil
}

// InsertAvatarRecordLocked keeps rec as the record of acc's avatar: one row of deleted_avatars, whose id it returns. Its
// account_id is acc's accounts row (cleared by the database when that row is deleted). Caller holds AccountsMu. Without an
// attached database nothing is kept and the id is 0.
func InsertAvatarRecordLocked(acc *Account, rec AvatarRecord) (int64, error) {
	d := attachedDB()
	if d == nil {
		return 0, nil
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return 0, err
	}
	var accountID sql.NullInt64
	if rs := accountRows[acc]; rs != nil && rs.id != 0 {
		accountID = sql.NullInt64{Int64: rs.id, Valid: true}
	}
	var id int64
	err = d.Update(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO deleted_avatars (aid, account_id, identity, name, deleted_at, data) VALUES (?, ?, ?, ?, ?, ?)`,
			acc.Aid, accountID, acc.Identity, acc.Name, rec.Time, string(data))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// PruneYoungDeletedAvatars removes unrestored deleted_avatars rows whose account age at deletion (deleted_at minus
// account.avatarCreated) is strictly less than minAge. Rows with unknown creation time or already restored are kept.
// Deletions run in small transactions so large cleanups do not starve live saves.
func PruneYoungDeletedAvatars(minAge time.Duration) (int64, error) {
	d := attachedDB()
	if d == nil || minAge <= 0 {
		return 0, nil
	}
	var ids []int64
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT id, deleted_at, CAST(json_extract(data, '$.account.avatarCreated') AS INTEGER)
			FROM deleted_avatars WHERE restored_at = ''`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var deletedAt string
			var created sql.NullInt64
			if err := rows.Scan(&id, &deletedAt, &created); err != nil {
				return err
			}
			if !created.Valid || created.Int64 <= 0 {
				continue
			}
			delTime, err := time.Parse(time.RFC3339Nano, deletedAt)
			if err != nil {
				continue
			}
			if delTime.Sub(time.UnixMilli(created.Int64)) < minAge {
				ids = append(ids, id)
			}
		}
		return rows.Err()
	})
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	var removed int64
	for i := 0; i < len(ids); i += deletedPruneBatch {
		chunk := ids[i:min(i+deletedPruneBatch, len(ids))]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for j, id := range chunk {
			args[j] = id
		}
		if err := d.Update(func(tx *sql.Tx) error {
			res, err := tx.Exec(`DELETE FROM deleted_avatars WHERE restored_at = '' AND id IN (`+placeholders+`)`, args...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			removed += n
			return nil
		}); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// UndoAvatarRecord removes the row InsertAvatarRecordLocked made, when the delete that made it failed after the insert. The
// id 0 (no row was made) does nothing.
func UndoAvatarRecord(id int64) error {
	d := attachedDB()
	if id == 0 || d == nil {
		return nil
	}
	return d.Update(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM deleted_avatars WHERE id = ?`, id)
		return err
	})
}

// DeletedAvatar is a row of the deleted avatars: its id (the staff page's key), avatar id, identity, name and the time it was
// deleted (RFC 3339, UTC). Name and identity are "" for a record without them.
type DeletedAvatar struct {
	ID                             int64
	Aid, Identity, Name, DeletedAt string
	RestoredAt                     string // RFC 3339 UTC time of the restore; "" = not restored (avatarrestore.go)
	RestoredAccount                int64  // the accounts row the restore went to; 0 = not restored
}

// DeletedAvatarDetail is one deleted avatar with its whole record.
type DeletedAvatarDetail struct {
	DeletedAvatar
	Record AvatarRecord
}

// DeletedAvatarList returns up to limit deleted avatars, newest first, with ids below before (0 = from the newest). more
// reports that older ones exist. limit is 1 to deletedListMax.
func DeletedAvatarList(before int64, limit int) (rows []DeletedAvatar, more bool, err error) {
	if limit < 1 || limit > deletedListMax {
		return nil, false, fmt.Errorf("%w: the list is 1 to %d rows", ErrBadInput, deletedListMax)
	}
	rows, err = deletedQuery(`SELECT id, aid, identity, name, deleted_at, restored_at, COALESCE(restored_account, 0) FROM deleted_avatars
		WHERE (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`, before, before, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}

// DeletedAvatarByID returns the deleted avatar with row id, with its record. found is false for an unknown id.
func DeletedAvatarByID(id int64) (det DeletedAvatarDetail, found bool, err error) {
	d := attachedDB()
	if d == nil {
		return det, false, ErrNoDatabase
	}
	var data string
	err = d.View(func(q Querier) error {
		if err := q.QueryRow(`SELECT id, aid, identity, name, deleted_at, restored_at, COALESCE(restored_account, 0), data FROM deleted_avatars WHERE id = ?`, id).
			Scan(&det.ID, &det.Aid, &det.Identity, &det.Name, &det.DeletedAt, &det.RestoredAt, &det.RestoredAccount, &data); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(data), &det.Record); err != nil {
			return fmt.Errorf("deleted avatar %d: %w", id, err)
		}
		return addKeptChat(q, &det.Record)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return det, false, nil
	}
	if err != nil {
		return det, false, err
	}
	return det, true, nil
}

// addKeptChat puts the lines KeepAvatarChat kept for rec in front of its own.
func addKeptChat(q Querier, rec *AvatarRecord) error {
	if rec.ChatKey == "" {
		return nil
	}
	rows, err := q.Query(`SELECT data FROM deleted_chat WHERE key = ? ORDER BY id`, rec.ChatKey)
	if err != nil {
		return err
	}
	defer rows.Close()
	var kept []AvatarChatLine
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return err
		}
		var part []AvatarChatLine
		if err := json.Unmarshal([]byte(data), &part); err != nil {
			return fmt.Errorf("kept chat %s: %w", rec.ChatKey, err)
		}
		kept = append(kept, part...)
	}
	rec.ChatLog = append(kept, rec.ChatLog...)
	return rows.Err()
}

// DeletedAvatarsOfIdentity returns up to limit deleted avatars that belonged to identity, newest first. An empty identity (a
// lab account) has none.
func DeletedAvatarsOfIdentity(identity string, limit int) ([]DeletedAvatar, error) {
	if identity == "" || limit < 1 {
		return nil, nil
	}
	return deletedQuery(`SELECT id, aid, identity, name, deleted_at, restored_at, COALESCE(restored_account, 0) FROM deleted_avatars
		WHERE identity = ? ORDER BY id DESC LIMIT ?`, identity, limit)
}

// SearchDeletedAvatars returns up to limit deleted avatars whose avatar id is q exactly, whose Avatar Code matches q,
// or whose name contains q (any case), newest first. more reports that there are more. An empty q finds nothing.
func SearchDeletedAvatars(q string, limit int) (rows []DeletedAvatar, more bool, err error) {
	q = strings.TrimSpace(q)
	if q == "" || limit < 1 {
		return nil, false, nil
	}
	aidMatch := q
	if codeAid, ok := IDForAvatarCode(q); ok {
		aidMatch = codeAid
	}
	// ponytail: the name is a scan of the table; index a lowercased name column when the table grows past a few thousand rows.
	rows, err = deletedQuery(`SELECT id, aid, identity, name, deleted_at, restored_at, COALESCE(restored_account, 0) FROM deleted_avatars
		WHERE aid = ? OR aid = ? OR instr(lower(name), lower(?)) > 0 ORDER BY id DESC LIMIT ?`, q, aidMatch, q, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}

// LedgerOfAid returns the newest limit ledger lines of avatar id aid, newest first (the live ledger table, which keeps its lines
// by avatar id after the avatar is deleted). "0" has none.
func LedgerOfAid(aid string, limit int) ([]LedgerLine, error) {
	lines := []LedgerLine{}
	d := attachedDB()
	if d == nil || aid == "0" || limit < 1 {
		return lines, nil
	}
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT time, aid, currency, delta, balance, reason FROM ledger WHERE aid = ? ORDER BY id DESC LIMIT ?`, aid, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l LedgerLine
			if err := rows.Scan(&l.Time, &l.Aid, &l.Currency, &l.Delta, &l.Balance, &l.Reason); err != nil {
				return err
			}
			lines = append(lines, l)
		}
		return rows.Err()
	})
	return lines, err
}

// RemoveDeletedAvatarMedia moves one stored picture (media row id mediaID) whose uploader is a deleted avatar to the Recycle Bin,
// with its audit row, as RemovePlayerMedia does for a live player. ErrNoItem when the row is not a deleted avatar's or already in
// the bin.
func RemoveDeletedAvatarMedia(mediaID int64, reason, actor string) error {
	reason, err := cleanReason(reason)
	if err != nil {
		return err
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	SocialMu.Lock()
	defer SocialMu.Unlock()
	d := attachedDB()
	if d == nil {
		return ErrNoDatabase
	}
	var row MediaFile
	var deleted bool
	err = d.View(func(q Querier) error {
		var found bool
		var err error
		row, found, err = mediaRow(q, "id", mediaID)
		if err != nil || !found {
			return err
		}
		var n int
		err = q.QueryRow(`SELECT COUNT(*) FROM deleted_avatars WHERE aid = ?`, row.Owner).Scan(&n)
		deleted = n > 0
		return err
	})
	if err != nil {
		return err
	}
	if !deleted || row.Binned != "" || !mediaFileOK(row.File) {
		return ErrNoItem
	}
	return removeMediaLocked(d, row, reason, actor, DeletedByStaff+actor, "avatar:"+row.Owner)
}

// PictureHidden reports whether file is a picture only staff may see: one in the Recycle Bin, one whose uploader is a deleted
// avatar that is not restored, or one whose row cannot be read. The game serves none of them. A file with no row is not one. An
// unrestored record with no live account holding its aid is the test: a restored avatar's pictures are served again.
// ponytail: one indexed read per picture download; an in-memory set of deleted aids is the upgrade if downloads show in profiles.
func PictureHidden(file string) bool {
	d := attachedDB()
	if d == nil {
		return false
	}
	var n int
	err := d.View(func(q Querier) error {
		return q.QueryRow(`SELECT COUNT(*) FROM media_files m WHERE m.file = ? AND (m.binned <> ''
			OR EXISTS (SELECT 1 FROM deleted_avatars d WHERE d.aid = m.owner AND d.restored_at = '')
			AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.aid = m.owner))`, file).Scan(&n)
	})
	return err != nil || n > 0
}

// deletedQuery runs a query of the deleted_avatars list columns (id, aid, identity, name, deleted_at).
func deletedQuery(query string, args ...any) ([]DeletedAvatar, error) {
	d := attachedDB()
	if d == nil {
		return nil, ErrNoDatabase
	}
	out := []DeletedAvatar{}
	err := d.View(func(q Querier) error {
		rows, err := q.Query(query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r DeletedAvatar
			if err := rows.Scan(&r.ID, &r.Aid, &r.Identity, &r.Name, &r.DeletedAt, &r.RestoredAt, &r.RestoredAccount); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// importDeletedJSONL imports the records of dir's deleted-accounts.jsonl (the file kept before schema v8) into deleted_avatars,
// once: the rows and a meta key go in one transaction, so a later start skips the file. Each line becomes one row, in file
// order, with its avatar id, name, identity and time read from it; its data is the line without the "tokens" of the old backup
// (scrubbed lines are imported as they are). A line that does not parse or has no avatar id is skipped and counted. After the
// commit the file is renamed to deleted-accounts.jsonl.imported; it is never deleted. Only OpenStore calls it.
func importDeletedJSONL(d *DB, dir string) (int, error) {
	var done string
	if err := d.View(func(q Querier) (err error) {
		done, err = metaValue(q, deletedImportKey)
		return err
	}); err != nil {
		return 0, err
	}
	if done != "" {
		return 0, nil
	}
	path := filepath.Join(dir, deletedJSONLName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	type imported struct{ aid, name, identity, at, data string }
	var rows []imported
	skipped := 0
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Time    string `json:"time"`
			Account struct {
				Aid      string `json:"aid"`
				Name     string `json:"name"`
				Identity string `json:"identity"`
			} `json:"account"`
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(line, &head) != nil || head.Account.Aid == "" || json.Unmarshal(line, &fields) != nil {
			skipped++
			continue
		}
		delete(fields, "tokens")
		data, err := json.Marshal(fields)
		if err != nil {
			return 0, err
		}
		rows = append(rows, imported{head.Account.Aid, head.Account.Name, head.Account.Identity, head.Time, string(data)})
	}
	if err := d.Update(func(tx *sql.Tx) error {
		for _, r := range rows {
			if _, err := tx.Exec(`INSERT INTO deleted_avatars (aid, account_id, identity, name, deleted_at, data) VALUES (?, NULL, ?, ?, ?, ?)`,
				r.aid, r.identity, r.name, r.at, r.data); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, deletedImportKey, strconv.Itoa(len(rows)))
		return err
	}); err != nil {
		return 0, err
	}
	if skipped > 0 {
		log.Printf("cherry: %s: %d lines do not parse and were not imported", deletedJSONLName, skipped)
	}
	log.Printf("cherry: imported %d deleted avatars from %s", len(rows), deletedJSONLName)
	dst := path + deletedImportNote
	if _, err := os.Stat(dst); err == nil {
		log.Printf("cherry: %s kept: %s already exists", deletedJSONLName, filepath.Base(dst))
		return len(rows), nil
	}
	if err := os.Rename(path, dst); err != nil {
		log.Printf("cherry: rename %s: %v", deletedJSONLName, err)
	}
	return len(rows), nil
}
