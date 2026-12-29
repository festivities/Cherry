package web

import (
	"net/http"

	"cherry/internal/config"
	"cherry/internal/httpx"
	"cherry/internal/store"
)

// shareLinkKeys is the query key of a shared link by the type the client asks for: PROFILE from Share Diary
// (NaDiaryMainView::OnCommonBtnPopup 0x1e596a0), ROOM from Share Your Room (NaMyRoomUI::CButtonHandler 0x2269908).
var shareLinkKeys = map[string]string{"PROFILE": "diary", "ROOM": "room"}

// handleGenerateLink is GET /v4/avatar/generatelink/<PROFILE|ROOM>/<own aid> (ReqAvatarGenerateLink 0x1b9fdbc). The client puts
// the string result into its text and copies that. The app itself opens no such link, so it leads to the operator's web client
// (links.web-url). Without one, for another avatar or for an unknown type the answer is 404: the client's error box.
func handleGenerateLink(w http.ResponseWriter, r *http.Request) {
	actor, ok := store.AccountForRequest(r)
	key := shareLinkKeys[r.PathValue("type")]
	if base := config.WebURL(); ok && base != "" && key != "" && r.PathValue("aid") == actor.Aid {
		httpx.WriteObj(w, map[string]any{"result": base + "/?" + key + "=" + actor.Aid})
		return
	}
	httpx.ServeNotFound(w)
}
