package web

import (
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strings"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// Profile picture ("Take profile picture"): the client uploads two images to
// /lineplay/pr/upload.nhn (ReqObsProfileUploadURL @0x1bbb1c8), then sends
// POST /v4/avatar/profile/image {imageUrl, wbImageUrl, bgUrl}
// (ReqAvatarProfileUpload @0x1bc685c; the reply is only checked for HTTP success,
// ResAvatarProfileUpload @0x1a83b78). The paths come back through the profile row
// keys obsProfileImagePath / obsWholeBodyProfileImagePath / bg (sDataProfileWithAvatarID::ParseJson
// @0x1b6f000) and buddyRow.obsProfileImagePath.

var (
	profilePathRE = regexp.MustCompile(`^/lineplay/pr/[\x21-\x7e]{1,300}$`)
	profileBgRE   = regexp.MustCompile(`^profilebg/[0-9]{1,4}\.jpg$`)
)

// profileBodySize is the side of the client's whole-body render (the head is 150).
const profileBodySize = 260

// sameSecondBody is the ctime, oid or path a whole-body picture is stored under when it was uploaded in the same second as
// the head, so with the head's own <userid>_<ctime>: one more digit, a time centuries ahead that no client sends.
func sameSecondBody(name string) string { return name + "0" }

// profileUploadStored reports whether path names a profile picture that aid uploaded and the server stored: the row of
// its file (the name MediaFileName makes of its oid) is a profile row owned by aid.
func profileUploadStored(aid, path string) (bool, error) {
	file, ok := store.MediaRefFile(path)
	if !ok {
		return false, nil
	}
	row, found, err := store.MediaRowByFile(file)
	if err != nil {
		return false, err
	}
	return found && row.Kind == store.MediaProfile && row.Owner == aid, nil
}

func handleProfileImageSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		httpx.ServeNotFound(w)
		return
	}
	raw, rawErr := httpx.ReadNativeBody(r)
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH"))
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	var req struct {
		ImageURL   string `json:"imageUrl"`
		WbImageURL string `json:"wbImageUrl"`
		BgURL      string `json:"bgUrl"`
	}
	err := rawErr
	if err == nil {
		_, err = httpx.UnmarshalNativeJSON(raw, &req)
	}
	// The stock client always sends all three paths and its own marks; the oid is <userid>_<ctime>, so only the
	// requester's own uploads may become their picture, and only one the server stored (the head is always stored).
	own := "/lineplay/pr/" + acc.Aid + "_"
	reason := ""
	switch {
	case err != nil:
		reason = "body"
	case !clientRequestOK(r):
		reason = "request"
	case !profilePathRE.MatchString(req.ImageURL) || strings.Contains(req.ImageURL, ".."):
		reason = "imageUrl"
	case !profilePathRE.MatchString(req.WbImageURL) || strings.Contains(req.WbImageURL, ".."):
		reason = "wbImageUrl"
	case !profileBgRE.MatchString(req.BgURL):
		reason = "bgUrl"
	case !strings.HasPrefix(req.ImageURL, own) || !strings.HasPrefix(req.WbImageURL, own):
		reason = "not-own"
	}
	if reason == "" {
		stored, err := profileUploadStored(acc.Aid, req.ImageURL)
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		if !stored {
			reason = "not-uploaded"
		}
	}
	if reason != "" {
		log.Printf("cherry: profile picture save refused aid=%s reason=%s", acc.Aid, reason)
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	if req.WbImageURL == req.ImageURL { // both uploaded in one second: the guestbook would show the head as the whole body
		body := sameSecondBody(req.ImageURL)
		stored, err := profileUploadStored(acc.Aid, body)
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
			return
		}
		if stored {
			req.WbImageURL = body
		}
	}
	next := store.ProfileImage{Image: req.ImageURL, WholeBody: req.WbImageURL, Bg: req.BgURL}
	if err := store.SaveProfileImageLocked(acc, next); err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	body, _ := json.Marshal(map[string]any{"result": true})
	httpx.WriteJSON(w, http.StatusOK, string(body))
}
