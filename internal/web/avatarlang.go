package web

import (
	"net/http"

	"cherry/internal/httpx"
	"cherry/internal/i18n"
	"cherry/internal/store"
)

// handleAvatarLang serves GET /v4/avatar/<aid>/lang/, which the client sends when the player confirms a new game language in
// Settings, after it has set Accept-Language to that language (NaSettingLanguageLayer::OnPopupButton, NaLanguage::
// setAcceptLanguage; the reply's callback is empty, REFERENCE "In-game language switching"). The account's
// recorded language (i18n, the gateway's text) follows at once instead of at the next start. Only the requester's own aid.
func handleAvatarLang(w http.ResponseWriter, r *http.Request) {
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked(httpx.CookieValue(r, "AV_AUTH")) // the token only: no lab fallback to another account
	aid := ""
	if acc != nil {
		aid = acc.Aid
	}
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	if r.PathValue("aid") != aid {
		httpx.ServeNotFound(w)
		return
	}
	i18n.SetAccountLang(aid, clientLang(r.Header.Get("Accept-Language")))
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}
