package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// noWholeBodyPicture is the client's own silhouette for the Guestbook (original art, served by economy.HandleQuestArt), for an
// avatar Cherry cannot show. guestWholeProfile and the profile's wholeProfile must never be empty without an obsWholeBody…
// path beside them: GetPictureFilePath (0x1d5d260) turns "" into the bare "<files>/cache/" folder, the guestbook cells
// (0x1d6d320, 0x1d6c9c4, 0x1d6e084) load it as an image, and the app aborts on phones with an ext4 data partition, as for
// economy.newsDefaultIcon (player report 2026-12-27).
const noWholeBodyPicture = "cherry/quest/diary_guestbook_blind_avatar.png"

// guestbookRowOf builds a guestbook response row with the guest's live profile picture and their whole body
// drawn in the outfit of the entry (avatarpicture.go). Never call under SocialMu because AccountByAvatarID acquires AccountsMu.
func guestbookRowOf(entry store.SavedGuestbookEntry) store.GuestbookRow {
	row := entry.Row()
	row.GuestWholeProfile, row.ObsWholeBodyProfilePath = noWholeBodyPicture, ""
	if acc, ok := store.AccountByAvatarID(entry.GuestAvtNo); ok {
		if img, _, bg := acc.ProfileImage.Fields(); img != "" {
			row.GuestProfile, row.GuestBg, row.ObsProfileImagePath = img, bg, img
		}
		row.GuestWholeProfile = avatarPicturePath(wearing(acc, entry.Look))
	}
	return row
}

func handleGuestbookWrite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var req struct {
		HostAvtNo  string `json:"hostAvtNo"`
		GuestAvtNo string `json:"guestAvtNo"`
		Content    string `json:"content"`
		Secret     *bool  `json:"secret"`
	}
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if _, err := httpx.UnmarshalNativeJSON(raw, &req); err != nil || !store.ValidAvatarID(req.HostAvtNo) || !store.ValidAvatarID(req.GuestAvtNo) || req.GuestAvtNo != actor.Aid || req.Secret == nil || strings.TrimSpace(req.Content) == "" || len(req.Content) > 4000 || !utf8.ValidString(req.Content) {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	req.Content = economy.MaskBannedWords(req.Content)
	if !store.KnownSocialAvatar(req.HostAvtNo) || !store.KnownSocialAvatar(req.GuestAvtNo) {
		httpx.ServeNotFound(w)
		return
	}
	if store.BlockedBetween(actor.Aid, req.HostAvtNo) {
		httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"19500"}`)
		return
	}

	look := guestbookLookOf(actor.Aid) // takes AccountsMu, so before SocialMu
	store.SocialMu.Lock()
	if reached(entriesToday(actor.Aid, todayKey()), playerCaps().GuestbookEntriesPerDay) {
		store.SocialMu.Unlock()
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if store.NextGuestHistNo == ^uint64(0) {
		store.SocialMu.Unlock()
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	previousSeq := store.NextGuestHistNo
	store.NextGuestHistNo++
	locale := actor.Country
	if locale == "" {
		locale = "JP"
	}
	nickname := actor.Name
	if nickname == "" {
		nickname = "guest"
	}
	entry := store.SavedGuestbookEntry{
		HostAvtNo: req.HostAvtNo, GuestHistNo: strconv.FormatUint(store.NextGuestHistNo, 10),
		GuestAvtNo: actor.Aid, GuestAvtLocale: locale, GuestNickname: nickname,
		GuestProfile: "", GuestBg: "", GuestWholeProfile: "", ObsProfileImagePath: "",
		ObsWholeBodyProfileImagePath: "", Content: req.Content,
		RegYmdt: strconv.FormatInt(time.Now().UnixMilli(), 10), Secret: *req.Secret,
		Blind: false, IsPenalty: false, GuestIsExist: true, Reply: []store.GuestbookReply{}, Look: look,
	}
	store.GuestbookEntries = append([]store.SavedGuestbookEntry{entry}, store.GuestbookEntries...)
	err = store.SaveSocialLocked(store.SocialChange{Entries: []string{entry.GuestHistNo}, Scalars: true})
	if err != nil {
		store.GuestbookEntries = store.GuestbookEntries[1:]
		store.NextGuestHistNo = previousSeq
	}
	store.SocialMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	if actor.Aid != req.HostAvtNo {
		store.AddNewsAlert(req.HostAvtNo, store.NewsAlert{
			Type:      "GUESTBOOK_WRITE_SAVE",
			At:        economy.NowFunc().UnixMilli(),
			Actor:     actor.Aid,
			ActorName: nickname,
			Ref:       entry.GuestHistNo,
			Message:   req.Content,
		})
	}
	data, err := json.Marshal(map[string]any{"result": guestbookRowOf(entry)})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(data))
}

func handleGuestbookList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	host := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/guestbook3/list/"), "/")
	if !store.ValidAvatarID(host) || !store.KnownSocialAvatar(host) {
		httpx.ServeNotFound(w)
		return
	}
	lastSeq, size, ok := cursorPage(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	actor, actorOK := store.AccountForRequest(r)
	store.SocialMu.Lock()
	entries := make([]store.SavedGuestbookEntry, 0)
	for i := range store.EntryRows(host) {
		entry := store.GuestbookEntries[i]
		if entry.HostAvtNo != host || (lastSeq >= 0 && guestbookSeq(entry.GuestHistNo) >= uint64(lastSeq)) {
			continue
		}
		if entry.Secret && (!actorOK || (actor.Aid != host && actor.Aid != entry.GuestAvtNo)) {
			continue
		}
		entries = append(entries, entry)
	}
	store.SocialMu.Unlock()
	sort.SliceStable(entries, func(i, j int) bool {
		return guestbookSeq(entries[i].GuestHistNo) > guestbookSeq(entries[j].GuestHistNo)
	})
	lastData := len(entries) <= size
	if len(entries) > size {
		entries = entries[:size]
	}
	items := make([]store.GuestbookRow, 0, len(entries))
	for _, entry := range entries {
		items = append(items, guestbookRowOf(entry))
	}
	data, err := json.Marshal(map[string]any{"result": map[string]any{"lastData": lastData, "items": items}})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(data))
}

func handleGuestbookCount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	host := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/guestbook3/count/"), "/")
	if !store.ValidAvatarID(host) || !store.KnownSocialAvatar(host) {
		httpx.ServeNotFound(w)
		return
	}
	store.SocialMu.Lock()
	count := unreadLocked(host)
	store.SocialMu.Unlock()
	writeGuestbookCount(w, host, count)
}

// handleGuestbookCountClear is GET /v4/guestbookcount/clear/<host> (spec A1): the host has read its guestbook, so the
// marker moves to its highest entry and the count answers 0. Only the host's own session moves it; any other caller
// gets the unread count and no change.
func handleGuestbookCountClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	host := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/guestbookcount/clear/"), "/")
	if !store.ValidAvatarID(host) || !store.KnownSocialAvatar(host) {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok { // a GET that moves the marker needs a session, as the other guestbook writes do (PLAN 8.6b part 4)
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	store.SocialMu.Lock()
	if actor.Aid != host {
		count := unreadLocked(host)
		store.SocialMu.Unlock()
		writeGuestbookCount(w, host, count)
		return
	}
	if store.GuestbookRead == nil {
		store.GuestbookRead = map[string]uint64{}
	}
	prev, marked := store.GuestbookRead[host]
	store.GuestbookRead[host] = highestLocked(host)
	err := store.SaveSocialLocked(store.SocialChange{Reads: []string{host}})
	if err != nil {
		if marked {
			store.GuestbookRead[host] = prev
		} else {
			delete(store.GuestbookRead, host)
		}
	}
	store.SocialMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	writeGuestbookCount(w, host, 0)
}

// unreadLocked counts host's guestbook entries past its read marker, or all of them while it has no marker. Caller
// holds SocialMu.
func unreadLocked(host string) int {
	read, marked := store.GuestbookRead[host]
	count := 0
	for i := range store.EntryRows(host) {
		entry := &store.GuestbookEntries[i]
		if entry.HostAvtNo == host && (!marked || guestbookSeq(entry.GuestHistNo) > read) {
			count++
		}
	}
	return count
}

// highestLocked is the highest GuestHistNo among host's entries, 0 when it has none. Caller holds SocialMu.
func highestLocked(host string) uint64 {
	var high uint64
	for i := range store.EntryRows(host) {
		entry := &store.GuestbookEntries[i]
		if entry.HostAvtNo == host {
			high = max(high, guestbookSeq(entry.GuestHistNo))
		}
	}
	return high
}

func writeGuestbookCount(w http.ResponseWriter, host string, count int) {
	data, _ := json.Marshal(map[string]any{"result": map[string]any{"hostAvtNo": host, "count": count}})
	httpx.WriteJSON(w, http.StatusOK, string(data))
}

func handleGuestbookErase(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/guestbook/erase/"), "/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || !store.ValidAvatarID(parts[0]) || !store.ValidAvatarID(parts[1]) || !store.KnownSocialAvatar(parts[0]) {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var body any
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if _, err := httpx.UnmarshalNativeJSON(raw, &body); err != nil || body != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.SocialMu.Lock()
	index := -1
	for i, entry := range store.GuestbookEntries {
		if entry.HostAvtNo == parts[0] && entry.GuestHistNo == parts[1] {
			if actor.Aid != parts[0] && actor.Aid != entry.GuestAvtNo {
				store.SocialMu.Unlock()
				httpx.ServeNotFound(w)
				return
			}
			index = i
			break
		}
	}
	if index >= 0 {
		previous := append([]store.SavedGuestbookEntry(nil), store.GuestbookEntries...)
		store.GuestbookEntries = append(store.GuestbookEntries[:index], store.GuestbookEntries[index+1:]...)
		err = store.SaveSocialLocked(store.SocialChange{Entries: []string{parts[1]}})
		if err != nil {
			store.GuestbookEntries = previous
		}
	}
	store.SocialMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// handleGuestbookReplyWrite is POST /v4/guestbookreply/write (spec 2.2). The reply goes into entry parentHistNo of
// hostAvtNo's guestbook. Only the host and that entry's guest writer may reply; anyone else gets 404, the same answer
// as a secret entry they cannot see. The body's guestAvtNo is not read: the entry itself decides who the guest is.
func handleGuestbookReplyWrite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	var req struct {
		HostAvtNo    string `json:"hostAvtNo"`
		ReplyAvtNo   string `json:"replyAvtNo"`
		ParentHistNo string `json:"parentHistNo"`
		Content      string `json:"content"`
	}
	if _, err := httpx.UnmarshalNativeJSON(raw, &req); err != nil || !store.ValidAvatarID(req.HostAvtNo) || req.ReplyAvtNo != actor.Aid || !httpx.IsAllDigits(req.ParentHistNo) || strings.TrimSpace(req.Content) == "" || len(req.Content) > 4000 || !utf8.ValidString(req.Content) {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	req.Content = economy.MaskBannedWords(req.Content)
	if store.BlockedBetween(actor.Aid, req.HostAvtNo) {
		httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"19500"}`)
		return
	}
	locale := actor.Country
	if locale == "" {
		locale = "JP"
	}
	nickname := actor.Name
	if nickname == "" {
		nickname = "guest"
	}

	store.SocialMu.Lock()
	index := -1
	for i, entry := range store.GuestbookEntries {
		if entry.HostAvtNo == req.HostAvtNo && entry.GuestHistNo == req.ParentHistNo {
			index = i
			break
		}
	}
	if index < 0 || (actor.Aid != req.HostAvtNo && actor.Aid != store.GuestbookEntries[index].GuestAvtNo) {
		store.SocialMu.Unlock()
		httpx.ServeNotFound(w)
		return
	}
	if store.NextReplyHistNo == ^uint64(0) {
		store.SocialMu.Unlock()
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	store.NextReplyHistNo++
	reply := store.GuestbookReply{
		ReplyHistNo: strconv.FormatUint(store.NextReplyHistNo, 10), ParentHistNo: req.ParentHistNo,
		ReplyAvtNo: actor.Aid, ReplyAvtLocale: locale, ReplyNickname: nickname, Content: req.Content,
		RegYmdt: strconv.FormatInt(time.Now().UnixMilli(), 10),
	}
	targetAid := req.HostAvtNo
	if actor.Aid == req.HostAvtNo {
		targetAid = store.GuestbookEntries[index].GuestAvtNo
	}
	prev := store.GuestbookEntries[index].Reply
	store.GuestbookEntries[index].Reply = append(slices.Clone(prev), reply)
	err = store.SaveSocialLocked(store.SocialChange{Replies: []string{reply.ReplyHistNo}, Scalars: true})
	if err != nil {
		store.GuestbookEntries[index].Reply = prev
		store.NextReplyHistNo--
	}
	store.SocialMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	if targetAid != "" && targetAid != actor.Aid {
		tap := "" // a guest's answer: the banner opens the entry in the host's own guestbook
		if targetAid == req.HostAvtNo {
			tap = req.ParentHistNo
		}
		store.AddNewsAlert(targetAid, store.NewsAlert{
			Type:      "GUESTBOOK_COMMENT_SAVE",
			At:        economy.NowFunc().UnixMilli(),
			Actor:     actor.Aid,
			ActorName: nickname,
			Ref:       reply.ReplyHistNo,
			Tap:       tap,
			Message:   req.Content,
		})
	}
	data, err := json.Marshal(map[string]any{"result": reply})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(data))
}

// replyIndexLocked finds a guestbook reply by replyHistNo: the entry index and the reply index, -1 and -1 when none.
// Caller holds SocialMu.
func replyIndexLocked(replyHistNo string) (entry, reply int) {
	for i, e := range store.GuestbookEntries {
		for j, rep := range e.Reply {
			if rep.ReplyHistNo == replyHistNo {
				return i, j
			}
		}
	}
	return -1, -1
}

// handleGuestbookReplyErase is GET /v4/guestbookreply/erase/<host>/<replyHistNo>. The reply's author or the host may
// erase it; a reply that no longer exists answers true (idempotent). Anyone else gets 400.
func handleGuestbookReplyErase(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	parts, ok := diaryPathParts(r.URL.Path, "/v4/guestbookreply/erase/", 2)
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	host := parts[0]
	store.SocialMu.Lock()
	entry, reply := replyIndexLocked(parts[1])
	var err error
	if entry >= 0 && store.GuestbookEntries[entry].HostAvtNo == host {
		prev := store.GuestbookEntries[entry].Reply
		if actor.Aid != host && actor.Aid != prev[reply].ReplyAvtNo {
			store.SocialMu.Unlock()
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
		store.GuestbookEntries[entry].Reply = slices.Delete(slices.Clone(prev), reply, reply+1)
		err = store.SaveSocialLocked(store.SocialChange{Replies: []string{prev[reply].ReplyHistNo}})
		if err != nil {
			store.GuestbookEntries[entry].Reply = prev
		}
	}
	store.SocialMu.Unlock()
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// handleGuestbookReplyIsErased is GET /v4/guestbookreply/isErased/<a>/<replyHistNo>: true once the reply is gone.
func handleGuestbookReplyIsErased(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	parts, ok := diaryPathParts(r.URL.Path, "/v4/guestbookreply/isErased/", 2)
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	store.SocialMu.Lock()
	entry, _ := replyIndexLocked(parts[1])
	store.SocialMu.Unlock()
	httpx.WriteJSON(w, http.StatusOK, `{"result":`+strconv.FormatBool(entry < 0)+`}`)
}

// handleGuestbookIsErased is GET /v4/guestbook/isErased/<a>/<guestHistNo>: true once the entry is gone. Entry numbers
// are unique across hosts, so the host segment is only checked for shape.
func handleGuestbookIsErased(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	parts, ok := diaryPathParts(r.URL.Path, "/v4/guestbook/isErased/", 2)
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	store.SocialMu.Lock()
	exists := slices.ContainsFunc(store.GuestbookEntries, func(e store.SavedGuestbookEntry) bool { return e.GuestHistNo == parts[1] })
	store.SocialMu.Unlock()
	httpx.WriteJSON(w, http.StatusOK, `{"result":`+strconv.FormatBool(!exists)+`}`)
}

func guestbookSeq(value string) uint64 {
	seq, _ := strconv.ParseUint(value, 10, 64)
	return seq
}
