package web

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"iter"
	"log"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"cherry/internal/config"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// MENU > Settings > Delete Avatar (libgame NaSettingMainLayer::ShowDeleteAvataPopup ->
// NaSettingProfileDeleteAvataPopupLayer). Two requests, both with the AV_AUTH cookie:
//
//	GET  /v4/avatar/<avatarId>/removeCode     -> {"result":{"key":"<str>","code":<int>}}
//	     (ResAvatarDeleteCodeWithAvatarID @0x1a5be0c: result.key asString, result.code asInt;
//	     the popup shows the code, the player types it back, then confirms with string 15575)
//	POST /v4/r/avatar/<avatarId>/<key>/<code> -> {"result":true}  (body "null")
//	     (ResAvatarDeleteWithAvatarID @0x1b6a5d8: result asBool; true runs NaDataInvoker::DeleteAvatar,
//	     which wipes the client's local state and returns to the login scene.)
//
// Any non-2xx reply lands in ErrAvatarDeleteWithAvatarID @0x1a86a50, which always shows string
// 10130 "Network Error. Please try again later." (the 1011/1014 branches of ShowErrorDelete are
// unreachable: the error message always carries 0), so a wrong key/code uses 400 for that popup.
// Waiting periods ("8030: cannot delete any more avatars today") are not modelled.

const deleteCodeTTL = 10 * time.Minute

type pendingDelete struct {
	key     string
	code    int
	expires time.Time
}

var (
	deleteCodesMu sync.Mutex
	deleteCodes   = map[string]pendingDelete{} // by access token alias
)

func registerDeleteAccountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v4/avatar/{id}/removeCode", handleDeleteCode)
	mux.HandleFunc("/v4/r/avatar/{id}/{key}/{code}", handleAvatarDelete)
}

func handleDeleteCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !httpx.IsAllDigits(r.PathValue("id")) {
		httpx.ServeNotFound(w)
		return
	}
	token := httpx.CookieValue(r, "AV_AUTH")
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(token)
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	p := pendingDelete{key: randomHex(8), code: 1000 + int(n.Int64()), expires: time.Now().Add(deleteCodeTTL)}
	deleteCodesMu.Lock()
	deleteCodes[token] = p
	deleteCodesMu.Unlock()
	body, _ := json.Marshal(map[string]any{"result": map[string]any{"key": p.key, "code": p.code}})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

func handleAvatarDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !httpx.IsAllDigits(r.PathValue("id")) {
		httpx.ServeNotFound(w)
		return
	}
	token := httpx.CookieValue(r, "AV_AUTH")
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(token)
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	deleteCodesMu.Lock()
	p, ok := deleteCodes[token]
	delete(deleteCodes, token) // single use
	deleteCodesMu.Unlock()
	if !ok || time.Now().After(p.expires) || p.key != r.PathValue("key") || strconv.Itoa(p.code) != r.PathValue("code") {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if err := deleteAccount(acc); err != nil {
		log.Printf("cherry: delete account failed: %v", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// keepAvatarChat is store.KeepAvatarChat; a test changes the account while it runs.
var keepAvatarChat = store.KeepAvatarChat

// deleteAccount removes acc's avatar, its token aliases and its social rows. First the avatar's record (its account, social
// rows, chat, Treasure World board, circle and picture rows) is kept in deleted_avatars, one row: if that insert fails the
// delete fails with nothing changed. The record stays for the staff panel, no expiry (2026-11-21). The avatar's pictures stay
// too: nothing uses the old aid again. Friends keep a "removed" friendship so their native
// caches (upsert-only) get a status -1 row on the next sync. The aid is never reused:
// nextAvatarID only grows. A deleted lab aid stays in labAids, which is harmless for that reason.
// In identity mode the account is not removed: it is reset to its identity and ban (store.ResetIdentityLocked), so the same
// Discord identity signs in again to a fresh avatar, which is a new player (welcome gift, butler hire, boss book).
// Lock order: accountsMu, then circlesMu, then socialMu.
func deleteAccount(acc *store.Account) (err error) {
	// The chat history is kept before the lock: every request waits for AccountsMu, and a talkative avatar has megabytes.
	store.AccountsMu.Lock()
	aid, archive := acc.Aid, store.ShouldArchiveDeletedAvatar(acc.AvatarCreated, time.Now().UTC())
	store.AccountsMu.Unlock()
	var chat store.AvatarChat
	if archive && aid != "0" {
		if chat, err = keepAvatarChat(aid); err != nil {
			return err
		}
		defer func() { // after the locks below are given back
			if err != nil {
				store.DropAvatarChat(chat)
			}
		}()
	}

	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()

	if len(store.AccountTokenHashesLocked(acc)) == 0 {
		return fmt.Errorf("account already gone")
	}
	if config.IdentityMode() && acc.Aid == "0" {
		return fmt.Errorf("no avatar to delete") // an identity without an avatar: nothing to remove
	}
	if acc.Aid != aid {
		// Another delete finished during the read and the same identity has made a new avatar: that one was not asked for.
		return fmt.Errorf("avatar %s is already gone", aid)
	}
	now := time.Now().UTC()
	// The parts of the record that take the circle and Treasure World locks go before the social lock (the lock order).
	var rec store.AvatarRecord
	if archive {
		rec = store.AvatarRecord{Time: now.Format(time.RFC3339), Account: store.AvatarAccountOf(acc)}
		if err := store.GatherAvatarHistoryLocked(&rec, aid, chat); err != nil {
			return err
		}
	}
	store.SocialMu.Lock()
	defer store.SocialMu.Unlock()

	// Everything the avatar has or wrote is found by index (store/rowindex.go): the lists hold every player's rows, and every
	// request waits for the two locks.
	postAt := slices.Collect(store.PostRows(aid))
	entryAt := places(store.EntryRows(aid), store.GuestRows(aid))
	// The comments and likes the avatar wrote, and those on its posts.
	comments, likes := []iter.Seq[int]{store.CommenterRows(aid)}, []iter.Seq[int]{store.LikerRows(aid)}
	for _, i := range postAt {
		comments = append(comments, store.CommentRows(store.DiaryPosts[i].DiaryNo))
		likes = append(likes, store.LikeRows(store.DiaryPosts[i].DiaryNo))
	}
	commentAt, likeAt := places(comments...), places(likes...)
	// The replies it wrote in other guestbooks. Only an entry's host and guest can reply, so there should be none outside
	// entryAt; replies on removed entries are inside those entries in the record.
	var replies []store.GuestbookReply
	replyAt := map[int][]store.GuestbookReply{} // entry -> its replies as they were
	for i := range store.GuestbookEntries {
		e := &store.GuestbookEntries[i]
		mine := func(r store.GuestbookReply) bool { return r.ReplyAvtNo == aid }
		if len(e.Reply) == 0 || e.HostAvtNo == aid || e.GuestAvtNo == aid || !slices.ContainsFunc(e.Reply, mine) {
			continue
		}
		replyAt[i] = e.Reply
		for _, r := range e.Reply {
			if mine(r) {
				replies = append(replies, r)
			}
		}
	}
	var rels []store.Friendship // as they were
	var relAt []int             // their places in store.Friendships
	for i := range store.FriendRows(aid) {
		rels, relAt = append(rels, store.Friendships[i]), append(relAt, i)
	}
	var recID int64
	if archive {
		rec.Posts, rec.Guestbook = rowsAt(store.DiaryPosts, postAt), rowsAt(store.GuestbookEntries, entryAt)
		rec.Comments, rec.Likes = rowsAt(store.DiaryComments, commentAt), rowsAt(store.DiaryLikes, likeAt)
		rec.Friendships, rec.Replies = rels, replies
		rec.GuestbookRead = store.GuestbookRead[aid]
		recID, err = store.InsertAvatarRecordLocked(acc, rec)
		if err != nil {
			return err
		}
	}
	// fail gives back the record of a delete that did not happen (the reset or the social save failed).
	fail := func(err error) error {
		if uerr := store.UndoAvatarRecord(recID); uerr != nil {
			log.Printf("cherry: delete account: the record of avatar %s was not removed: %v", aid, uerr)
		}
		return err
	}

	lines := []store.LedgerLine{{Time: now.Format(time.RFC3339), Aid: aid, Reason: "account deleted"}}
	var undo func() error
	if config.IdentityMode() {
		undo, err = store.ResetIdentityLocked(acc, lines)
	} else {
		undo, err = store.DeleteAccountLocked(acc, lines)
	}
	if err != nil {
		return fail(err)
	}
	for i, was := range replyAt { // before the entries move
		store.GuestbookEntries[i].Reply = slices.DeleteFunc(slices.Clone(was), func(r store.GuestbookReply) bool { return r.ReplyAvtNo == aid })
	}
	posts, undoPosts := store.TakePostsLocked(postAt...)
	book, undoBook := store.TakeEntriesLocked(entryAt...)
	goneComments, undoComments := store.TakeCommentsLocked(commentAt...)
	goneLikes, undoLikes := store.TakeLikesLocked(likeAt...)
	prevRead, hadRead := store.GuestbookRead[aid]
	delete(store.GuestbookRead, aid)
	for _, i := range relAt {
		store.Friendships[i].State = "removed"
	}
	// The social rows go with the account: the posts, comments, likes and entries it owns or wrote, the replies it wrote,
	// the friendships it was in (marked removed) and its read marker.
	change := store.SocialChange{Reads: []string{aid}}
	for _, p := range posts {
		change.Posts = append(change.Posts, p.DiaryNo)
	}
	for _, c := range goneComments {
		change.Comments = append(change.Comments, c.CommentNo)
	}
	for _, l := range goneLikes {
		change.Likes = append(change.Likes, l.LikeNo)
	}
	for _, e := range book {
		change.Entries = append(change.Entries, e.GuestHistNo)
	}
	for _, r := range replies {
		change.Replies = append(change.Replies, r.ReplyHistNo)
	}
	for _, f := range rels {
		change.Friends = append(change.Friends, [2]string{f.A, f.B})
	}
	// The pictures stay (2026-11-21): their rows and files are not touched, so the staff panel shows them and removes them as
	// before. Their owner is the deleted aid, which no account has again.
	if err := store.SaveSocialLocked(change); err != nil {
		undoPosts()
		undoBook()
		undoComments()
		undoLikes()
		for i, was := range replyAt {
			store.GuestbookEntries[i].Reply = was
		}
		if hadRead {
			store.GuestbookRead[aid] = prevRead
		}
		for n, i := range relAt {
			store.Friendships[i].State = rels[n].State
		}
		if rerr := undo(); rerr != nil {
			log.Printf("cherry: delete account rollback save failed: %v", rerr)
		}
		return fail(err)
	}
	return nil
}

// places are the places that any of the lookups gives, ascending and once each.
func places(lookups ...iter.Seq[int]) []int {
	var all []int
	for _, l := range lookups {
		all = slices.AppendSeq(all, l)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// rowsAt copies the rows at places.
func rowsAt[T any](list []T, places []int) []T {
	var rows []T
	for _, i := range places {
		rows = append(rows, list[i])
	}
	return rows
}
