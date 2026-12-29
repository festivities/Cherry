package web

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// Diary profile edit page (NaDiaryProfileEditView, spec rows-b item 4). Verified keys and types:
// GET diary/profile/<aid> is read by SetDiaryProfileData (0x1d5dc64); the POST body is built by
// ReqDiaryProfileSave (0x1bd6ba4); the save reply ResDiaryProfileSave (0x1a7867c) never reads its body
// and posts 11318 on success. Mileage (ResMileageInvenURL) and the photo list (SetDiaryProfileImgData)
// are answered empty.

// diaryOwnerStatus is the status value sent for every profile. SetDiaryProfileData keeps only 1..5 and
// the enum's meaning is not decoded; 1 is a guess that passes the gate.
const diaryOwnerStatus = 1

// diaryProfileMaxRunes caps each diary profile text field. The client's own input limit is not decoded.
const diaryProfileMaxRunes = 32

// profileStatusMaxRunes caps the Status Message (the edit view's counter reads 6/50).
const profileStatusMaxRunes = 50

// diaryProfileText accepts valid UTF-8 of at most diaryProfileMaxRunes characters with no control characters.
func diaryProfileText(s string) bool { return profileTextOK(s, diaryProfileMaxRunes) }

// profileTextOK accepts valid UTF-8 of at most maxRunes characters with no control characters.
func profileTextOK(s string, maxRunes int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxRunes {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// profileIntro is the Status Message that GET /v4/profile/<aid> returns as result.intro.
func profileIntro(acc store.AccountSnapshot) string {
	if acc.DiaryProfile == nil {
		return ""
	}
	return acc.DiaryProfile.StatusMessage
}

// validNickname is the creation rule, shared with the staff rename (store.ValidNickname).
func validNickname(s string) bool { return store.ValidNickname(s) }

// renameSocialCopies rewrites the nickname copied into aid's diary posts and guestbook rows at write time, so an
// edited nickname shows there too. Callers hold AccountsMu (lock order AccountsMu → SocialMu). A failed social save
// only logs: the account rename already stands and the copies are cosmetic; memory goes back to what the database holds.
func renameSocialCopies(aid, name string) {
	store.SocialMu.Lock()
	defer store.SocialMu.Unlock()
	var change store.SocialChange
	prevPosts, prevEntries := slices.Clone(store.DiaryPosts), slices.Clone(store.GuestbookEntries)
	for i := range store.DiaryPosts {
		if store.DiaryPosts[i].AvatarID == aid && store.DiaryPosts[i].Nickname != name {
			store.DiaryPosts[i].Nickname = name
			change.Posts = append(change.Posts, store.DiaryPosts[i].DiaryNo)
		}
	}
	for i := range store.GuestbookEntries {
		if store.GuestbookEntries[i].GuestAvtNo == aid && store.GuestbookEntries[i].GuestNickname != name {
			store.GuestbookEntries[i].GuestNickname = name
			change.Entries = append(change.Entries, store.GuestbookEntries[i].GuestHistNo)
		}
	}
	if len(change.Posts)+len(change.Entries) == 0 {
		return
	}
	if err := store.SaveSocialLocked(change); err != nil {
		store.DiaryPosts, store.GuestbookEntries = prevPosts, prevEntries
		log.Printf("cherry: nickname copies not saved aid=%s: %v", aid, err)
	}
}

// handleAvatarProfileSave serves POST /v4/avatar/<aid>/profile (ReqAvatarProfileUpdateWithAvatarID,
// libgame 0x1bc6a90). The body is a flat JSON object of strings: name (the nickname), intro (the Status
// Message; the client strips newlines), bg and badgeIconNo. name and intro are stored; bg and badgeIconNo
// are ignored. The reply ResAvatarProfileUpdateWithAvatarID (0x1b2d61c) reads result as a bool.
func handleAvatarProfileSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var req struct {
		Name        string          `json:"name"`
		Intro       string          `json:"intro"`
		BadgeIconNo json.RawMessage `json:"badgeIconNo"`
	}
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	if err != nil || req.Name != "" && !validNickname(req.Name) || !profileTextOK(req.Intro, profileStatusMaxRunes) {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	if acc.Aid != r.PathValue("aid") {
		httpx.ServeNotFound(w)
		return
	}
	previousName, previous := acc.Name, acc.DiaryProfile
	next := store.DiaryProfile{}
	if previous != nil {
		next = *previous
	}
	next.StatusMessage = economy.MaskBannedWords(req.Intro)
	name := previousName
	if req.Name != "" { // the stock client always sends one (an empty nickname is refused before sending)
		name = economy.MaskBannedWords(req.Name)
	}
	previousWorn := acc.BadgeWorn
	if len(req.BadgeIconNo) > 0 && string(req.BadgeIconNo) != "null" { // absent: the worn badge stays
		wearBadge(acc, req.BadgeIconNo)
	}
	acc.Name, acc.DiaryProfile = name, &next
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.Name, acc.DiaryProfile, acc.BadgeWorn = previousName, previous, previousWorn
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	if name != previousName {
		renameSocialCopies(acc.Aid, name)
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// wearBadge applies badgeIconNo of the profile save to acc (caller holds AccountsMu, saves acc). The stock client sends the
// inventorySeq of the chosen badge as a decimal string, or "-1" for none; a number is taken too. "-1" takes the badge off, an
// owned seq wears it, and anything else is refused and logged: the worn badge stays.
func wearBadge(acc *store.Account, raw json.RawMessage) {
	text := strings.Trim(string(raw), `"`)
	if text == "-1" {
		_ = store.WearBadgeLocked(acc, 0)
		return
	}
	if seq, err := strconv.Atoi(text); err == nil && seq > 0 && store.WearBadgeLocked(acc, seq) == nil {
		return
	}
	value := text
	if _, err := strconv.Atoi(text); err != nil {
		value = "bad"
	}
	log.Printf("cherry: badge wear refused aid=%s value=%s", acc.Aid, value)
}

// handleDiaryProfile serves GET /v4/diary/profile/<aid>. Every viewer except the owner gets a secret field
// blanked; its flag stays set so the client keeps masking it.
func handleDiaryProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	aid := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/diary/profile/"), "/")
	if !store.ValidAvatarID(aid) {
		httpx.ServeNotFound(w)
		return
	}
	var name string
	var dp store.DiaryProfile
	if aid == store.FriendAID {
		name = store.FriendName()
	} else {
		snap, ok := store.AccountByAvatarID(aid)
		if !ok {
			httpx.ServeNotFound(w)
			return
		}
		name = snap.Name
		if snap.DiaryProfile != nil {
			dp = *snap.DiaryProfile
		}
	}
	viewer, viewerOK := store.AccountForRequest(r)
	own := viewerOK && viewer.Aid == aid
	shown := func(value string, secret bool) string {
		if secret && !own {
			return ""
		}
		return value
	}
	profileJSON(w, map[string]any{
		"avatarId": aid, "nickname": name, "status": diaryOwnerStatus, "created": true,
		"location": shown(dp.Location, dp.LocationSecret), "locationSecret": dp.LocationSecret,
		"sex": shown(dp.Sex, dp.SexSecret), "sexSecret": dp.SexSecret,
		"birthDay": shown(dp.BirthDay, dp.BirthDaySecret), "birthDaySecret": dp.BirthDaySecret,
		"bloodType": shown(dp.BloodType, dp.BloodTypeSecret), "bloodTypeSecret": dp.BloodTypeSecret,
		"job": shown(dp.Job, dp.JobSecret), "jobSecret": dp.JobSecret,
	})
}

// handleDiaryProfileImage serves GET /v4/diary/profile/image/<aid>: the pictures of the Diary's Profile tab, as saved by
// handleProfilePhotoSave. The account's avatar picture (Account.ProfileImage) is not one of them.
func handleDiaryProfileImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	aid := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4/diary/profile/image/"), "/")
	if !store.KnownSocialAvatar(aid) {
		httpx.ServeNotFound(w)
		return
	}
	rows := []map[string]any{}
	if snap, ok := store.AccountByAvatarID(aid); ok && snap.DiaryProfile != nil {
		// SetDiaryProfileImgData (0x1e27408): imageId/imageUrl strings, blind/mainImage/heartReceivable bools,
		// heartCount int. Cherry keeps no photo hearts: the 10.1 client never shows the button for them (REFERENCE "Diary profile
		// pictures").
		for _, p := range snap.DiaryProfile.Photos {
			rows = append(rows, map[string]any{"imageId": p.ImageID, "imageUrl": p.ImageURL, "mainImage": p.Main,
				"blind": false, "heartCount": 0, "heartReceivable": false})
		}
	}
	profileJSON(w, map[string]any{"imageList": rows})
}

// maxProfilePhotos caps the stored photo list; ponytail: the client's own cap is not decoded, raise it if a
// device save is refused.
const maxProfilePhotos = 10

// cleanProfilePhotos is the photo list as Cherry keeps it, false when a URL is not a Diary or Profile tab picture. The client
// sends a new picture with an empty imageId and shows only the first of several rows with the same id (SetDiaryProfileImgData
// 0x1e27408), and it reads the id as a number (ReqSendHeartForDiaryProfile 0x22b8f6c): the id is the picture's upload second,
// which names it within the account. A row without a picture and a repeated one are dropped; the URL is kept
// without a leading slash, as the client writes it.
func cleanProfilePhotos(sent []store.ProfilePhoto) ([]store.ProfilePhoto, bool) {
	kept := make([]store.ProfilePhoto, 0, len(sent))
	for _, p := range sent {
		if p.ImageURL == "" {
			continue
		}
		u, err := url.Parse(p.ImageURL)
		if err != nil || !store.ValidDiaryImage(store.DiaryImage{ImageURL: p.ImageURL}) {
			return nil, false
		}
		p.ImageID, p.ImageURL = u.Query().Get("ctime"), strings.TrimPrefix(p.ImageURL, "/")
		if !slices.ContainsFunc(kept, func(k store.ProfilePhoto) bool { return k.ImageID == p.ImageID }) {
			kept = append(kept, p)
		}
	}
	return kept, true
}

// handleProfilePhotoSave serves POST /v4/profile/image (ReqDiaryProfilePhotoSave 0x1bd730c): the body is a JSON
// array of {imageId, imageUrl, mainImage} that replaces the owner's photo list. ResDiaryProfilePhotoSave
// (0x1a83474) never reads the reply body; a failure shows an error popup (ErrDiaryProfilePhotoSave 0x1abb4cc).
func handleProfilePhotoSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var photos []store.ProfilePhoto
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &photos)
	}
	ok := err == nil && len(photos) <= maxProfilePhotos
	if ok {
		photos, ok = cleanProfilePhotos(photos)
	}
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if actor, ok := store.AccountForRequest(r); ok { // before the lock: the image filter may take seconds
		urls := make([]string, len(photos))
		for i, p := range photos {
			urls[i] = p.ImageURL
		}
		var shown []string
		if actor.DiaryProfile != nil {
			for _, p := range actor.DiaryProfile.Photos {
				shown = append(shown, p.ImageURL)
			}
		}
		if !picturesAllowed(actor.Aid, shown, urls...) {
			httpx.WriteJSON(w, http.StatusBadRequest, pictureRefusedBody)
			return
		}
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	for _, p := range photos {
		if !store.MediaOwnedBy(p.ImageURL, acc.Aid) { // a photo must be one the account uploaded
			log.Printf("cherry: profile photo save refused aid=%s: not a stored picture of this avatar", acc.Aid)
			httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
			return
		}
	}
	previous := acc.DiaryProfile
	next := store.DiaryProfile{}
	var superseded []string
	if previous != nil {
		next = *previous
		for _, p := range previous.Photos {
			if p.ImageURL != "" {
				superseded = append(superseded, p.ImageURL)
			}
		}
	}
	next.Photos = photos
	if err := store.SaveProfilePhotosLocked(acc, &next, superseded...); err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// mileageItemJSON is one row of GET mileage/inven/items (MileageItem::ParseJson 0x1fe5f20): every field is a string except
// nowSetYn and newArrival (asBool). A badge row has type and category BADGE; inventorySeq is the seq the profile save sends
// back to wear it.
type mileageItemJSON struct {
	InventorySeq    string `json:"inventorySeq"`
	ItemCode        string `json:"itemCode"`
	ItemName        string `json:"itemName"`
	ItemImagePath   string `json:"itemImagePath"`
	ItemDpImagePath string `json:"itemDpImagePath"`
	ItemType        string `json:"itemType"`
	CategoryCode    string `json:"categoryCode"`
	Price           string `json:"price"`
	NowSetYn        bool   `json:"nowSetYn"`
	NewArrival      bool   `json:"newArrival"`
}

// mileageInvenResult is the result of GET mileage/inven/items; ResMileageInvenURL reads totalCount and the cursors as strings.
type mileageInvenResult struct {
	Items          []mileageItemJSON `json:"items"`
	TotalCount     string            `json:"totalCount"`
	NextCursor     string            `json:"nextCursor"`
	PreviousCursor string            `json:"previousCursor"`
}

// handleMileageInven serves GET /v4/mileage/inven/items: the signed-in account's badges (the Diary profile edit's badge list).
// Any failure here (even a 404) makes the profile edit page show its "Unable to connect" retry screen (ErrMileageInvenURL
// posts 11625), so every answer has this shape: an unknown session gets the empty list.
func handleMileageInven(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	res := mileageInvenResult{Items: []mileageItemJSON{}, TotalCount: "0"}
	if acc := store.SessionAccountLocked(r); acc != nil {
		res = mileageInvenOfLocked(acc)
	}
	store.AccountsMu.Unlock()
	body, err := json.Marshal(struct {
		Result mileageInvenResult `json:"result"`
	}{res})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

// mileageInvenOfLocked lists acc's badges in grant order (a badge that left the catalog is not listed), then marks the listed
// ones seen with one save when any was new: the list answers the state before the mark. Caller holds AccountsMu.
func mileageInvenOfLocked(acc *store.Account) mileageInvenResult {
	res := mileageInvenResult{Items: []mileageItemJSON{}}
	for _, o := range acc.Badges {
		b, ok := store.BadgeByIDLocked(o.ID)
		if !ok {
			continue
		}
		picture := store.BadgePath(b)
		res.Items = append(res.Items, mileageItemJSON{
			InventorySeq: strconv.Itoa(o.Seq), ItemCode: "cherry_badge_" + strconv.FormatInt(b.ID, 10), ItemName: b.Name,
			ItemImagePath: picture, ItemDpImagePath: picture, ItemType: "BADGE", CategoryCode: "BADGE", Price: "0",
			NowSetYn: o.Seq == acc.BadgeWorn, NewArrival: !o.Seen,
		})
	}
	res.TotalCount = strconv.Itoa(len(res.Items))
	prev := acc.Badges
	if store.SeeBadgesLocked(acc) {
		if err := store.SaveLocked(nil, acc); err != nil {
			acc.Badges = prev
			log.Printf("cherry: badges seen not saved aid=%s: %v", acc.Aid, err)
		}
	}
	return res
}

// handleProfileIntroSave serves POST /v4/profile/intro/. The body replaces the account's whole profile
// record. A wrong JSON type or an invalid text field is a 400, which the client shows as an error popup;
// it never reaches the retry screen (ErrDiaryProfileSave posts 11319).
func handleProfileIntroSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	raw, err := httpx.ReadNativeBody(r)
	var req struct {
		Location        string `json:"location"`
		LocationSecret  bool   `json:"locationSecret"`
		Sex             string `json:"sex"`
		SexSecret       bool   `json:"sexSecret"`
		BirthDay        string `json:"birthDay"`
		BirthDaySecret  bool   `json:"birthDaySecret"`
		BloodType       string `json:"bloodType"`
		BloodTypeSecret bool   `json:"bloodTypeSecret"`
		Job             string `json:"job"`
		JobSecret       bool   `json:"jobSecret"`
	}
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	if err != nil || !diaryProfileText(req.Location) || !diaryProfileText(req.Sex) || !diaryProfileText(req.BirthDay) ||
		!diaryProfileText(req.BloodType) || !diaryProfileText(req.Job) {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	previous := acc.DiaryProfile
	next := &store.DiaryProfile{
		Location: economy.MaskBannedWords(req.Location), LocationSecret: req.LocationSecret,
		Sex: req.Sex, SexSecret: req.SexSecret,
		BirthDay: req.BirthDay, BirthDaySecret: req.BirthDaySecret,
		BloodType: req.BloodType, BloodTypeSecret: req.BloodTypeSecret,
		Job: economy.MaskBannedWords(req.Job), JobSecret: req.JobSecret,
	}
	if previous != nil {
		// The Status Message, diary intro fields, and photos have their own routes; keep them.
		next.StatusMessage, next.Photos = previous.StatusMessage, previous.Photos
		next.DiaryName, next.Introduce, next.SkinID = previous.DiaryName, previous.Introduce, previous.SkinID
	}
	acc.DiaryProfile = next
	if err := store.SaveLocked(nil, acc); err != nil {
		acc.DiaryProfile = previous
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}
