package web

import (
	"net/http"
	"strings"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// handleBadgeImage serves GET /cherry/badge/<file>, the avatar badge pictures (store/badges.go): on the HTTPS static host
// and on the plain port under /img/read/ (edge.go plainPathAllowed). A file answers only while its badge is in the
// catalog and its hash is the current one, so a removed or replaced badge is a 404. The client keeps a picture forever under
// its basename, so the answer is cached for a year.
func handleBadgeImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	b, ok := store.BadgeForFile(strings.TrimPrefix(r.URL.Path, "/cherry/badge/"))
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	pic, err := store.BadgePNG(b.ID)
	if err != nil {
		httpx.ServeNotFound(w)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(pic)
}
