package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cherry/internal/lpn"
	"cherry/internal/store"
)

// The Moderation pages (PLAN Roadmap 8, staff UI): the chat log (/chat, the player messages kept in chat_log) and the photo
// log (/photos, the stored pictures). A picture is served to staff only by GET /photos/{id}/file, which looks the file up by
// the row's id and sniffs its type; the removal is the player's picture removal (store.RemovePlayerMedia) with its audit row.

const (
	chatPage       = 50       // messages on a chat page
	photoPage      = 24       // pictures on a photo page (a grid)
	chatTextMax    = 100      // characters of the chat's text filter
	photoMaxBytes  = 20 << 20 // the largest picture shown: the upload cap of a diary picture (web/media.go maxDiaryImageSize)
	photoSniffSize = 512      // bytes read to tell the picture type (http.DetectContentType reads this many)
)

// photoTypes are the picture types the photo route serves; any other sniffed type is refused.
var photoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// photoKinds are the kinds of picture the store keeps (store.MediaDiary, MediaRoom, MediaProfile).
var photoKinds = []string{store.MediaDiary, store.MediaRoom, store.MediaProfile}

// chatRow is one message of the chat page and /chat.json: its id, time, channel, sender, optional recipient and text,
// with the links the page shows.
type chatRow struct {
	ID          int64  `json:"id"`
	Time        string `json:"time"`
	Kind        string `json:"kind"`
	Channel     string `json:"channel"`
	Place       string `json:"place"` // the channel in words for a Square room ("LINE Park room 4"); "" for other kinds
	Name        string `json:"name"`
	Aid         string `json:"aid"`
	TargetName  string `json:"target_name"`
	TargetAid   string `json:"target_aid"`
	Text        string `json:"text"`
	PlayerHref  string `json:"player_href"`  // "" when the sender has no account row now
	TargetHref  string `json:"target_href"`  // "" when there is no recipient or no account row now
	ContextHref string `json:"context_href"` // the channel around the message's time
}

// pictureRow is one picture of the photo page.
type pictureRow struct {
	ID                      int64
	Kind, Owner, Name, Date string
	KiB                     int64
	PlayerHref              string
	Binned, BinnedBy        string // the Recycle Bin's: when it left the game and who did it
	Scan                    string // the image filter's result
	Flagged, CanAllow       bool   // the filter flagged it; the filter blocked it and staff may allow it
}

// unixMsDate shows a Unix time in milliseconds in UTC, to the second.
func unixMsDate(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05")
}

// allDigits reports whether s is one or more ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// dateOK reports whether each non-empty value is a UTC day (YYYY-MM-DD).
func dateOK(days ...string) bool {
	for _, day := range days {
		if _, err := time.Parse(time.DateOnly, day); day != "" && err != nil {
			return false
		}
	}
	return true
}

// chatFilterOf reads the chat log's filter from a query. The problem it returns is shown to the staff member (400).
func chatFilterOf(q url.Values) (store.ChatFilter, string) {
	f := store.ChatFilter{
		Kind:    strings.TrimSpace(q.Get("kind")),
		Channel: strings.TrimSpace(q.Get("channel")),
		Player:  strings.TrimSpace(q.Get("player")),
		Text:    strings.TrimSpace(q.Get("text")),
		From:    strings.TrimSpace(q.Get("from")),
		To:      strings.TrimSpace(q.Get("to")),
	}
	if f.Kind != "" && !slices.Contains(store.ChatKinds, f.Kind) {
		return f, "The channel kind is one the chat log lists."
	}
	if f.Channel != "" && !store.ValidChatChannel(f.Channel) {
		return f, "The channel id is a number of at most 20 digits, or a Square room such as 16/4 (16/s42 for a private room)."
	}
	if utf8.RuneCountInString(f.Player) > playerQueryMax || utf8.RuneCountInString(f.Text) > chatTextMax {
		return f, "The player and text filters are at most 100 characters."
	}
	if !dateOK(f.From, f.To) {
		return f, "The dates are days in the form YYYY-MM-DD."
	}
	if raw := q.Get("around"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return f, "The context time is a Unix time in milliseconds."
		}
		f.Around = n
	}
	return f, ""
}

// chatFilterValues returns the URL query values for f (without before or after).
func chatFilterValues(f store.ChatFilter) url.Values {
	q := url.Values{}
	for k, v := range map[string]string{"kind": f.Kind, "channel": f.Channel, "player": f.Player, "text": f.Text, "from": f.From, "to": f.To} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if f.Around > 0 {
		q.Set("around", strconv.FormatInt(f.Around, 10))
	}
	return q
}

// chatFilterQuery is the URL-encoded query string for f (without before or after).
func chatFilterQuery(f store.ChatFilter) string {
	return chatFilterValues(f).Encode()
}

// chatHref is the chat page with the filter and, when before is set, the page marker.
func chatHref(f store.ChatFilter, before int64) string {
	q := chatFilterValues(f)
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if len(q) == 0 {
		return "/chat"
	}
	return "/chat?" + q.Encode()
}

// chatPlace names a Square or whisper channel the way the Online page names the room: "LINE Park room 4", "LINE Park
// private room [0042]"; a bare theme id (rows written before 2026-11-29) is the Square with "room not recorded". Other kinds
// and unreadable channels are "".
func chatPlace(kind, channel string) string {
	if kind != store.ChatSquare && kind != store.ChatWhisper {
		return ""
	}
	theme, room, secret, ok := store.ParseSquareChatChannel(channel)
	if !ok {
		return ""
	}
	if room == 0 && !strings.Contains(channel, "/") {
		name := lpn.SquareName(theme)
		if name == "" {
			name = "Square theme " + strconv.FormatUint(theme, 10)
		}
		return name + ", room not recorded"
	}
	r := strconv.FormatUint(room, 10)
	if secret {
		r = fmt.Sprintf("[%04d]", room) // as lpn.Online labels a code room
	}
	return placeText(lpn.Place{Kind: "square", ID: strconv.FormatUint(theme, 10), Room: r, Secret: secret})
}

// chatRows turns the messages into the page's rows.
func chatRows(msgs []store.ChatLogRow) []chatRow {
	rows := []chatRow{}
	for _, m := range msgs {
		row := chatRow{
			ID: m.ID, Time: unixMsDate(m.Time), Kind: m.Kind, Channel: m.Channel, Place: chatPlace(m.Kind, m.Channel),
			Name: m.SenderName, Aid: m.Sender, TargetName: m.TargetName, TargetAid: m.Target, Text: m.Text,
			ContextHref: chatHref(store.ChatFilter{Kind: m.Kind, Channel: m.Channel, Around: m.Time}, 0),
		}
		if m.PlayerID > 0 {
			row.PlayerHref = playerPath(m.PlayerID)
		}
		if m.TargetPlayerID > 0 {
			row.TargetHref = playerPath(m.TargetPlayerID)
		}
		rows = append(rows, row)
	}
	return rows
}

// chatSearchTime is how long one request of the Chat page reads the log. A rare word needs several: the page goes on from there.
var chatSearchTime = 5 * time.Second

// chatPageOf is one page of the chat log below before. next is the marker of the page after it, 0 at the end; since is set when
// the time ran out: how far back the log was searched.
func chatPageOf(f store.ChatFilter, before int64) (msgs []store.ChatLogRow, next int64, since string, err error) {
	scan, err := store.ChatLogScan(f, before, chatPage+1, chatSearchTime)
	if err != nil {
		return nil, 0, "", err
	}
	if len(scan.Rows) > chatPage {
		msgs = scan.Rows[:chatPage]
		return msgs, msgs[chatPage-1].ID, "", nil
	}
	if scan.Before > 0 {
		since = unixMsDate(scan.Since)
	}
	return scan.Rows, scan.Before, since, nil
}

// handleChatLog: GET /chat. The filter and the page marker come from the query; a context link (kind, channel, around)
// shows one channel in the window around a message.
func (s *Server) handleChatLog(w http.ResponseWriter, r *http.Request, sess session) {
	q := r.URL.Query()
	var before int64
	if raw := q["before"]; len(raw) > 0 {
		n, err := strconv.ParseInt(raw[0], 10, 64)
		if len(raw) != 1 || err != nil || n < 1 {
			s.fail(w, http.StatusBadRequest, "The page marker is not valid.")
			return
		}
		before = n
	}
	f, problem := chatFilterOf(q)
	if problem != "" {
		s.fail(w, http.StatusBadRequest, problem)
		return
	}
	// Read maxID before the search so ChatNewestID never exceeds the search snapshot (preventing skipped rows on poll).
	maxID, err := store.ChatLogMaxID()
	if err != nil {
		s.storeError(w, err)
		return
	}
	msgs, next, since, err := chatPageOf(f, before)
	if err != nil {
		s.storeError(w, err)
		return
	}
	v := s.base(r, sess, "Chat log")
	v.Scripts = []string{"chat.js"}
	v.ChatRows, v.ChatFilter, v.ChatKinds = chatRows(msgs), f, store.ChatKinds
	v.Keep = store.ChatRetention(s.cfg.ChatDays)
	v.NewestHref = chatHref(f, 0)
	v.ChatHasMore, v.ChatSince = next > 0, since
	if next > 0 {
		v.OlderHref = chatHref(f, next)
	}
	v.ChatNewestID = maxID
	if len(msgs) > 0 {
		if msgs[0].ID > v.ChatNewestID {
			v.ChatNewestID = msgs[0].ID
		}
		v.ChatOldestID = msgs[len(msgs)-1].ID
	}
	if next > 0 {
		v.ChatOldestID = next
	}
	today := s.now().UTC().Format(time.DateOnly)
	v.ChatLive = before == 0 && f.Around == 0 && (f.To == "" || f.To >= today)
	liveFilter := f
	liveFilter.Around = 0
	if liveFilter.To != "" && liveFilter.To < today {
		liveFilter.To = ""
	}
	v.ChatLiveHref = chatHref(liveFilter, 0)
	v.ChatQuery = chatFilterQuery(f)
	if f.Around > 0 {
		where := f.Kind + " " + f.Channel
		if place := chatPlace(f.Kind, f.Channel); place != "" {
			where += " (" + place + ")"
		}
		v.ChatContext = fmt.Sprintf("Messages in %s within %d minutes of %s (UTC).", where, int(store.ChatContextWindow.Minutes()), unixMsDate(f.Around))
	}
	s.render(w, http.StatusOK, "chat", v)
}

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) chatJSONStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNoDatabase):
		respondJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The database is not available."})
	case errors.Is(err, store.ErrBadInput):
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		s.logger.Printf("cherry: staff chat json failed: %v", err)
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong."})
	}
}

// handleChatJSON: GET /chat.json. Keyset polling (?after=) and infinite scroll (?before=) for the chat log.
// The session guard is jsonPage (does not extend idle timeout).
func (s *Server) handleChatJSON(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	f, problem := chatFilterOf(q)
	if problem != "" {
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": problem})
		return
	}
	afterRaw, beforeRaw := q["after"], q["before"]
	switch {
	case len(afterRaw) == 1 && len(beforeRaw) == 0:
		after, err := strconv.ParseInt(afterRaw[0], 10, 64)
		if err != nil || after < 0 {
			respondJSON(w, http.StatusBadRequest, map[string]string{"error": "The after cursor is not valid."})
			return
		}
		msgs, latestID, hasMore, err := store.ChatLogAfter(f, after, 100)
		if err != nil {
			s.chatJSONStoreError(w, err)
			return
		}
		respondJSON(w, http.StatusOK, struct {
			Rows     []chatRow `json:"rows"`
			LatestID int64     `json:"latest_id"`
			HasMore  bool      `json:"has_more"`
		}{
			Rows:     chatRows(msgs),
			LatestID: latestID,
			HasMore:  hasMore,
		})
	case len(beforeRaw) == 1 && len(afterRaw) == 0:
		before, err := strconv.ParseInt(beforeRaw[0], 10, 64)
		if err != nil || before < 1 {
			respondJSON(w, http.StatusBadRequest, map[string]string{"error": "The before cursor is not valid."})
			return
		}
		msgs, next, since, err := chatPageOf(f, before)
		if err != nil {
			s.chatJSONStoreError(w, err)
			return
		}
		respondJSON(w, http.StatusOK, struct {
			Rows          []chatRow `json:"rows"`
			HasMore       bool      `json:"has_more"`
			NextBefore    int64     `json:"next_before"`
			SearchedSince string    `json:"searched_since,omitempty"`
		}{
			Rows:          chatRows(msgs),
			HasMore:       next > 0,
			NextBefore:    next,
			SearchedSince: since,
		})
	default:
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "Specify exactly one of after or before."})
	}
}

// photoHref is the photo page (the Recycle Bin's for its pictures) with the filter and, when before is set, the page marker.
func photoHref(f store.PictureFilter, before int64) string {
	path := "/photos"
	if f.Binned {
		path = "/bin/photos"
	}
	q := url.Values{}
	if f.Kind != "" {
		q.Set("kind", f.Kind)
	}
	if f.Player != "" {
		q.Set("player", f.Player)
	}
	if f.Scan != "" {
		q.Set("filter", f.Scan)
	}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// handlePhotos: GET /photos, the newest pictures first, and GET /bin/photos, the Recycle Bin's. A page of photoPage. The first page
// is live: photos.js reads it again from the same path plus /live.
func (s *Server) handlePhotos(w http.ResponseWriter, r *http.Request, sess session) {
	q := r.URL.Query()
	var before int64
	if raw := q["before"]; len(raw) > 0 {
		n, err := strconv.ParseInt(raw[0], 10, 64)
		if len(raw) != 1 || err != nil || n < 1 {
			s.fail(w, http.StatusBadRequest, "The page marker is not valid.")
			return
		}
		before = n
	}
	f := store.PictureFilter{Kind: strings.TrimSpace(q.Get("kind")), Player: strings.TrimSpace(q.Get("player")), Scan: strings.TrimSpace(q.Get("filter")), Binned: strings.HasPrefix(r.URL.Path, "/bin/")}
	if f.Kind != "" && !slices.Contains(photoKinds, f.Kind) {
		s.fail(w, http.StatusBadRequest, "The picture kind is diary, room or profile.")
		return
	}
	if utf8.RuneCountInString(f.Player) > playerQueryMax {
		s.fail(w, http.StatusBadRequest, "The player filter is at most 100 characters.")
		return
	}
	pics, err := store.MediaSearch(f, before, photoPage)
	if err != nil {
		s.storeError(w, err)
		return
	}
	title := "Photos"
	if f.Binned {
		title = "Recycle Bin: photos"
	}
	v := s.base(r, sess, title)
	v.Pictures, v.PicFilter, v.PicKinds = pictureRows(pics), f, photoKinds
	v.NewestHref = photoHref(f, 0)
	if before == 0 {
		v.PicLiveURL, v.PicPage = strings.Replace(v.NewestHref, "/photos", "/photos/live", 1), photoPage
		v.Scripts = []string{"photos.js"}
	}
	if len(pics) == photoPage {
		v.OlderHref = photoHref(f, pics[len(pics)-1].ID)
	}
	s.render(w, http.StatusOK, "photos", v)
}

// pictureRows turns the pictures into the page's cards.
func pictureRows(pics []store.PictureRow) []pictureRow {
	rows := []pictureRow{}
	for _, p := range pics {
		row := pictureRow{ID: p.ID, Kind: p.Kind, Owner: p.Owner, Name: p.OwnerName, Date: rfcDate(p.Created), KiB: (p.Size + 1023) / 1024,
			Binned: rfcDate(p.Binned), BinnedBy: deletedByLabel(p.BinnedBy, p.Owner)}
		if p.PlayerID > 0 {
			row.PlayerHref = playerPath(p.PlayerID)
		}
		row.Scan, row.Flagged = scanLabel(p.MediaFile)
		row.CanAllow = row.Flagged && p.BinnedBy == store.DeletedByFilter
		rows = append(rows, row)
	}
	return rows
}

// handlePhotoFile: GET /photos/{id}/file, the picture of row id, for staff only (the page guard). The file is found by the
// row's name in its kind's folder; the bytes are sniffed and served only when they are a PNG, JPEG, GIF or WebP picture.
func (s *Server) handlePhotoFile(w http.ResponseWriter, r *http.Request, sess session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		s.fail(w, http.StatusBadRequest, "The picture number is not valid.")
		return
	}
	row, found, err := store.MediaRowByID(id)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if !found {
		s.fail(w, http.StatusNotFound, "No such picture.")
		return
	}
	path, err := store.MediaPath(row)
	if err != nil {
		s.logger.Printf("cherry: staff picture %d: %v", id, err)
		s.fail(w, http.StatusNotFound, "No such picture.")
		return
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		s.fail(w, http.StatusNotFound, "No such picture.")
		return
	}
	if err != nil {
		s.logger.Printf("cherry: staff picture %d: open: %v", id, err)
		s.fail(w, http.StatusInternalServerError, "Something went wrong. The server log has the detail.")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		s.fail(w, http.StatusNotFound, "No such picture.")
		return
	}
	if info.Size() > photoMaxBytes {
		s.fail(w, http.StatusRequestEntityTooLarge, "The picture is too large to show.")
		return
	}
	head := make([]byte, photoSniffSize)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		s.fail(w, http.StatusInternalServerError, "Something went wrong. The server log has the detail.")
		return
	}
	ctype := http.DetectContentType(head[:n])
	if !photoTypes[ctype] {
		s.fail(w, http.StatusUnsupportedMediaType, "This file is not a picture the staff pages show.")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.fail(w, http.StatusInternalServerError, "Something went wrong. The server log has the detail.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", "inline")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// handlePhotoRemove: POST /photos/{id}/remove (privileged). The form: reason. The picture's uploader is the player the
// removal names; the store clears the picture everywhere it is shown and writes the audit row.
func (s *Server) handlePhotoRemove(w http.ResponseWriter, r *http.Request, sess session) {
	mid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || mid < 1 {
		s.fail(w, http.StatusBadRequest, "The picture number is not valid.")
		return
	}
	row, found, err := store.MediaRowByID(mid)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if !found {
		s.fail(w, http.StatusNotFound, "No such picture.")
		return
	}
	pid, ok := store.PlayerRowOfAid(row.Owner)
	if !ok {
		// A picture of a deleted avatar (deleted.go): the same removal, audited against the avatar.
		err := store.RemoveDeletedAvatarMedia(mid, r.PostFormValue("reason"), sess.identity)
		if errors.Is(err, store.ErrNoItem) {
			s.fail(w, http.StatusNotFound, "The uploader has no account and no deleted avatar, so this picture cannot be removed here.")
			return
		}
		if err != nil {
			s.storeError(w, err)
			return
		}
		redirect(w, http.StatusSeeOther, backTo(r, "/photos", "picture-removed"))
		return
	}
	if err := store.RemovePlayerMedia(pid, mid, r.PostFormValue("reason"), sess.identity); err != nil {
		if errors.Is(err, store.ErrNoItem) {
			s.fail(w, http.StatusNotFound, "No such picture.")
			return
		}
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, backTo(r, "/photos", "picture-removed"))
}

// handlePhotoPurge: POST /bin/photos/{id}/delete (privileged, owner). The form: reason. Deletes a picture of the Recycle Bin for good.
func (s *Server) handlePhotoPurge(w http.ResponseWriter, r *http.Request, sess session) {
	mid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || mid < 1 {
		s.fail(w, http.StatusBadRequest, "The picture number is not valid.")
		return
	}
	if err := store.PurgeBinnedMedia(mid, r.PostFormValue("reason"), sess.identity); errors.Is(err, store.ErrNoItem) {
		s.fail(w, http.StatusNotFound, "No such picture in the Recycle Bin.")
		return
	} else if err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, backTo(r, "/bin/photos", "picture-purged"))
}
