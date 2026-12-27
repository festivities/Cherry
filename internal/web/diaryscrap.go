package web

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// Diary share ("scrap"): a player shares another player's public post into their own Diary with a comment
// (libgame.so 10.1.0.0, static 2026-11-30):
//   - POST /v4/diary/scrap/check (NaDispatcherDiary::ReqCheckScrap 0x1bd8108) {diaryAvatarId, diaryScrapNo,
//     scrapDiaryAvatarId, scrapDiaryNo} -> {"result":<bool>} (ResCheckScrap 0x1a8ffd4: asBool; false marks the original
//     denied, true opens the share editor or the original). Sent before every share (NaDiaryMainView::OnPopupButton case
//     11) and on a tap on a shared post's inner card.
//   - POST /v4/diary/scrap/post, or /v4/diary/scrap/achieve for an "achieve_ex" original (ReqDiaryPostScrap 0x1bd84d8):
//     {avatarId, title "", content, feelingState -1, openState "public", imageTypeKind "scrp_post"|"scrp_ac_ex",
//     images [{"":""}], diaryScrap {diaryNo, avatarId, diaryDate, imageType, imageUrl, content, achieve*}} -> the post
//     detail (ResDiaryPostScrap 0x1b1418c -> NaDiaryData::SetDiaryPostDetail), result.diaryNo a string.
//   - Every post row (unfold, album, look) may carry "diaryScrap" {scrapNo, diaryNo, avatarId, avatarName,
//     profileImageUrl, profileBackgroundImageUrl, obsProfileImagePath, diaryDate (ms string), imageType, imageUrl,
//     imageLocationType, content, achieve*, status int}; status != 0 draws the "original cannot be shown" card
//     (NaDiaryScrapPostCell::InitScrapUI / ShowDeniedScrap). "scrapCount" is the share count.
//   - GET /v4/diary/scrap/list/<owner>/<diaryNo>?lastSeq=&size= (ReqDiaryPostScrapHistory 0x1bb8dec,
//     NaDiaryData::SetDiaryShareListData 0x1e25348) -> {"result":{"totalCount":"<n>" (asString), "lastData":bool,
//     "items":[{scrapHistoryNo, diaryNo, avatarId, avatarName, profileImageUrl, profileBackgroundImageUrl,
//     obsProfileImagePath}]}}.
// The client's diaryScrap copy of the original is not trusted: the original is read live, so a deleted, hidden or blind
// original shows as denied and a modified client cannot put words in another player's post.

type diaryScrapView struct {
	ScrapNo                   string `json:"scrapNo"`
	DiaryNo                   string `json:"diaryNo"`
	AvatarID                  string `json:"avatarId"`
	AvatarName                string `json:"avatarName"`
	ProfileImageURL           string `json:"profileImageUrl"`
	ProfileBackgroundImageURL string `json:"profileBackgroundImageUrl"`
	ObsProfileImagePath       string `json:"obsProfileImagePath"`
	DiaryDate                 string `json:"diaryDate"`
	ImageType                 string `json:"imageType"`
	ImageURL                  string `json:"imageUrl"`
	ImageLocationType         string `json:"imageLocationType"`
	Content                   string `json:"content"`
	AchieveType               string `json:"achieveType"`
	AchieveTypeLevel          string `json:"achieveTypeLevel"`
	AchieveDataType           string `json:"achieveDataType"`
	AchieveData               string `json:"achieveData"`
	AchieveLinkValue          string `json:"achieveLinkValue"`
	AchieveDataDetail         string `json:"achieveDataDetail"`
	Status                    int    `json:"status"`
}

// diaryPostOut is a post row as the list routes serve it: the stored post plus its share count and, on a shared post,
// the original.
type diaryPostOut struct {
	store.DiaryPost
	ScrapCount int             `json:"scrapCount"`
	DiaryScrap *diaryScrapView `json:"diaryScrap,omitempty"`
}

// scrapOrig is the original of a shared post as read under SocialMu; ok is false when it is gone or not shareable.
type scrapOrig struct {
	post store.DiaryPost
	ok   bool
}

// shareableLocked is the original post (owner, diaryNo) when it can be shared or shown inside a share: present, public and
// not blind. A share of a share resolves to its original. Caller holds SocialMu.
func shareableLocked(owner, diaryNo string) (store.DiaryPost, bool) {
	post, found := findPostLocked(owner, diaryNo)
	if found && post.ScrapDiaryNo != "" {
		post, found = findPostLocked(post.ScrapAvatarID, post.ScrapDiaryNo)
	}
	if !found || post.Blind || post.OpenState != "public" || post.ScrapDiaryNo != "" {
		return store.DiaryPost{}, false
	}
	return post, true
}

// scrapPrepLocked reads, for each post, its original (shared posts only) and how often it was shared. Caller holds
// SocialMu. ponytail: one pass over every post per page; index shares per original if the post list grows large.
func scrapPrepLocked(items []store.DiaryPost) (origs []scrapOrig, counts []int) {
	origs = make([]scrapOrig, len(items))
	counts = make([]int, len(items))
	index := make(map[string]int, len(items))
	for i, p := range items {
		index[p.AvatarID+"/"+p.DiaryNo] = i
		if p.ScrapDiaryNo != "" {
			origs[i].post, origs[i].ok = shareableLocked(p.ScrapAvatarID, p.ScrapDiaryNo)
		}
	}
	for _, p := range store.DiaryPosts {
		if p.ScrapDiaryNo == "" {
			continue
		}
		if i, hit := index[p.ScrapAvatarID+"/"+p.ScrapDiaryNo]; hit {
			counts[i]++
		}
	}
	return origs, counts
}

// mayShare reports whether aid may share orig, and whether aid's share still shows it: the owner allows sharing and neither
// has blocked the other. It reads accounts: never call it under SocialMu.
func mayShare(aid string, orig store.DiaryPost) bool {
	return store.PrivacyOn(orig.AvatarID, store.PrivacyShare) && !store.BlockedBetween(aid, orig.AvatarID)
}

// scrapView is the diaryScrap object of shared post p. It reads accounts: never call it under SocialMu.
func scrapView(p store.DiaryPost, o scrapOrig) *diaryScrapView {
	if p.ScrapDiaryNo == "" {
		return nil
	}
	v := &diaryScrapView{ScrapNo: p.DiaryNo, DiaryNo: p.ScrapDiaryNo, AvatarID: p.ScrapAvatarID, ImageLocationType: "none", Status: 1}
	if snap, ok := store.AccountByAvatarID(p.ScrapAvatarID); ok {
		v.AvatarName = snap.Name
		img, _, bg := snap.ProfileImage.Fields()
		v.ProfileImageURL, v.ProfileBackgroundImageURL, v.ObsProfileImagePath = img, bg, img
	}
	if !o.ok || !mayShare(p.AvatarID, o.post) {
		return v
	}
	orig := o.post
	store.NormalizeDiaryPost(&orig)
	v.Status = 0
	v.DiaryNo, v.AvatarID = orig.DiaryNo, orig.AvatarID
	if v.AvatarName == "" {
		v.AvatarName = orig.Nickname
	}
	v.DiaryDate, v.Content, v.ImageType = orig.RegDate, orig.Content, orig.ImageTypeKind
	if v.Content == "" {
		v.Content = orig.Title
	}
	if len(orig.Images) > 0 && orig.ImageLocationType != "" {
		v.ImageURL, v.ImageLocationType = orig.Images[0].ImageURL, orig.ImageLocationType
	}
	v.AchieveType, v.AchieveTypeLevel, v.AchieveDataType = orig.AchieveType, orig.AchieveTypeLevel, orig.AchieveDataType
	v.AchieveData, v.AchieveLinkValue, v.AchieveDataDetail = orig.AchieveData, orig.AchieveLinkValue, orig.AchieveDataDetail
	return v
}

// diaryPostsOut builds the served rows from scrapPrepLocked's results. Never call under SocialMu.
func diaryPostsOut(items []store.DiaryPost, origs []scrapOrig, counts []int) []diaryPostOut {
	out := make([]diaryPostOut, len(items))
	for i, p := range items {
		out[i] = diaryPostOut{DiaryPost: p, ScrapCount: counts[i], DiaryScrap: scrapView(p, origs[i])}
	}
	return out
}

type scrapCheckRequest struct {
	DiaryAvatarID      string `json:"diaryAvatarId"`
	DiaryScrapNo       string `json:"diaryScrapNo"`
	ScrapDiaryAvatarID string `json:"scrapDiaryAvatarId"`
	ScrapDiaryNo       string `json:"scrapDiaryNo"`
}

// handleScrapCheck is POST /v4/diary/scrap/check: true when the original can still be shared or opened by the requester.
func handleScrapCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	var req scrapCheckRequest
	raw, err := httpx.ReadNativeBody(r)
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	if err != nil || !store.ValidAvatarID(req.ScrapDiaryAvatarID) || !httpx.IsAllDigits(req.ScrapDiaryNo) {
		httpx.WriteJSON(w, http.StatusOK, `{"result":false}`)
		return
	}
	store.SocialMu.Lock()
	orig, found := shareableLocked(req.ScrapDiaryAvatarID, req.ScrapDiaryNo)
	store.SocialMu.Unlock()
	if found && mayShare(actor.Aid, orig) {
		httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":false}`)
}

// handleScrapPost is POST /v4/diary/scrap/post and /v4/diary/scrap/achieve: stores a public post in the requester's Diary
// that shares diaryScrap's original, and answers the post detail.
func handleScrapPost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	actor, ok := store.AccountForRequest(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	var req struct {
		AvatarID      string `json:"avatarId"`
		Content       string `json:"content"`
		ImageTypeKind string `json:"imageTypeKind"`
		DiaryScrap    struct {
			DiaryNo  string `json:"diaryNo"`
			AvatarID string `json:"avatarId"`
		} `json:"diaryScrap"`
	}
	raw, err := httpx.ReadNativeBody(r)
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	kind := "scrp_post"
	if strings.HasSuffix(r.URL.Path, "/achieve") {
		kind = "scrp_ac_ex"
	}
	if err != nil || req.AvatarID != actor.Aid || len(req.Content) > 16000 || !utf8.ValidString(req.Content) ||
		!store.ValidAvatarID(req.DiaryScrap.AvatarID) || !httpx.IsAllDigits(req.DiaryScrap.DiaryNo) {
		log.Printf("cherry: diary scrap reject aid=%s bytes=%d err=%v", actor.Aid, len(raw), err)
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.SocialMu.Lock()
	orig, found := shareableLocked(req.DiaryScrap.AvatarID, req.DiaryScrap.DiaryNo)
	store.SocialMu.Unlock()
	if !found || orig.AvatarID == actor.Aid || !mayShare(actor.Aid, orig) {
		log.Printf("cherry: diary scrap refused aid=%s orig=%s/%s found=%v", actor.Aid, req.DiaryScrap.AvatarID, req.DiaryScrap.DiaryNo, found)
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	nickname := actor.Name
	if nickname == "" {
		nickname = "guest"
	}
	post := store.DiaryPost{
		AvatarID: actor.Aid, Nickname: nickname, RegDate: strconv.FormatInt(time.Now().UnixMilli(), 10),
		OpenState: "public", Content: economy.MaskBannedWords(req.Content), ImageTypeKind: kind, ImageLocationType: "none",
		FeelingState: -1, Images: []store.DiaryImage{}, ScrapAvatarID: orig.AvatarID, ScrapDiaryNo: orig.DiaryNo,
	}
	store.SocialMu.Lock()
	full := reached(postsToday(actor.Aid, todayKey()), playerCaps().DiaryPostsPerDay)
	stored := !full && insertDiaryPostLocked(&post)
	var detail diaryPostDetail
	if stored {
		detail = diaryPostDetailLocked(post, actor.Aid)
	}
	store.SocialMu.Unlock()
	if full {
		log.Printf("cherry: diary post refused aid=%s: daily limit", actor.Aid)
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if !stored {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	log.Printf("cherry: diary scrap aid=%s diary=%s orig=%s/%s", actor.Aid, post.DiaryNo, orig.AvatarID, orig.DiaryNo)
	store.AddNewsAlert(orig.AvatarID, store.NewsAlert{
		Type: "DIARY_SCRAP", At: time.Now().UnixMilli(), Actor: actor.Aid, ActorName: nickname, Ref: orig.DiaryNo,
		Tap: post.DiaryNo,
	})
	notifyFriendsOfPost(post)
	markDiaryQuest(actor.Aid)
	data, err := json.Marshal(map[string]any{"result": diaryPostDetailMap(detail)})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(data))
}

type scrapListRow struct {
	ScrapHistoryNo            string `json:"scrapHistoryNo"`
	DiaryNo                   string `json:"diaryNo"`
	AvatarID                  string `json:"avatarId"`
	AvatarName                string `json:"avatarName"`
	ProfileImageURL           string `json:"profileImageUrl"`
	ProfileBackgroundImageURL string `json:"profileBackgroundImageUrl"`
	ObsProfileImagePath       string `json:"obsProfileImagePath"`
}

// handleScrapList is GET /v4/diary/scrap/list/<owner>/<diaryNo>: the public shares of a post, newest first.
func handleScrapList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/diary/scrap/list/"), "/"), "/")
	if len(parts) != 2 || !store.ValidAvatarID(parts[0]) || !httpx.IsAllDigits(parts[1]) {
		httpx.ServeNotFound(w)
		return
	}
	lastSeq, size, ok := cursorPage(r)
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.SocialMu.Lock()
	var shares []store.DiaryPost
	total := 0
	for _, p := range store.DiaryPosts { // newest first
		if p.ScrapAvatarID != parts[0] || p.ScrapDiaryNo != parts[1] || p.Blind || p.OpenState != "public" {
			continue
		}
		total++
		seq, err := strconv.ParseUint(p.DiaryNo, 10, 64)
		if err != nil || (lastSeq >= 0 && seq >= uint64(lastSeq)) {
			continue
		}
		shares = append(shares, p)
	}
	store.SocialMu.Unlock()
	lastData := len(shares) <= size
	if len(shares) > size {
		shares = shares[:size]
	}
	items := make([]scrapListRow, 0, len(shares))
	for _, p := range shares {
		row := scrapListRow{ScrapHistoryNo: p.DiaryNo, DiaryNo: p.DiaryNo, AvatarID: p.AvatarID, AvatarName: p.Nickname}
		if snap, ok := store.AccountByAvatarID(p.AvatarID); ok {
			row.AvatarName = snap.Name
			img, _, bg := snap.ProfileImage.Fields()
			row.ProfileImageURL, row.ProfileBackgroundImageURL, row.ObsProfileImagePath = img, bg, img
		}
		items = append(items, row)
	}
	data, err := json.Marshal(map[string]any{"result": map[string]any{
		"totalCount": strconv.Itoa(total), "lastData": lastData, "items": items,
	}})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(data))
}
