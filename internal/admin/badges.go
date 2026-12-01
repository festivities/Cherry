package admin

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"cherry/internal/auth"
	"cherry/internal/store"
)

// The Badges page (owner only; slice "avatar badges", 2026-12): the catalog of avatar badges (store/badges.go). A badge is a
// small picture the game shows beside a player's name when the player wears it. The owner adds an uploaded PNG or the game's
// own official shield, renames a badge and removes it (which takes it from every player who owns it). Grants, take-aways and
// wearing happen on the player page (playerbadges.go). Pictures are served to staff only, under /badges/{id}/picture.

const (
	// shieldFile is the game's own official shield picture (one of store.OriginalBadgeFiles).
	shieldFile = "profile_popup_ico_badge.png"
	// badgeBodyCap bounds the upload form: twice the picture limit, so a file a little over it reaches the store's own check and
	// is refused there with its message; a much larger one is refused as too large.
	badgeBodyCap = 2 * store.BadgePNGMax
)

// badgeRow is one catalog badge as the page lists it.
type badgeRow struct {
	ID                int64
	Name, Picture     string
	Source, Added, By string
	Holders           int
}

// badgesPage is what the Badges page shows: the catalog, whether the game's shield is already in it, and the limits the
// forms state.
type badgesPage struct {
	Rows         []badgeRow
	ShieldListed bool
	ShieldFile   string
	NameMax      int
	PNGKiB       int // the picture limit in KiB
	PNGSide      int // pixels per side
}

// badgePicture is the staff URL of a badge's picture.
func badgePicture(id int64) string { return fmt.Sprintf("/badges/%d/picture", id) }

// badgeSource says where a badge's picture comes from, for staff.
func badgeSource(b store.Badge) string {
	if file, ok := strings.CutPrefix(b.Source, "ui:"); ok {
		return "original game picture: " + file
	}
	return "uploaded"
}

// badgeHolders counts the accounts that own each badge. It takes AccountsMu for the count only.
func badgeHolders() map[int64]int {
	counts := map[int64]int{}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	for _, acc := range store.AllAccountsLocked() {
		for _, o := range acc.Badges {
			counts[o.ID]++
		}
	}
	return counts
}

// badgeID reads the {id} of a badge route; ok is false (and the reply written) for a malformed one.
func (s *Server) badgeID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		s.fail(w, http.StatusBadRequest, "The badge number is not valid.")
		return 0, false
	}
	return id, true
}

// handleBadges: GET /badges (owner only).
func (s *Server) handleBadges(w http.ResponseWriter, r *http.Request, sess session) {
	list, err := store.BadgeList()
	if err != nil {
		s.storeError(w, err)
		return
	}
	holders := badgeHolders()
	page := &badgesPage{ShieldFile: shieldFile, NameMax: store.BadgeNameMax, PNGKiB: store.BadgePNGMax >> 10, PNGSide: store.BadgePNGSide}
	for _, b := range list {
		if b.Source == "ui:"+shieldFile {
			page.ShieldListed = true
		}
		page.Rows = append(page.Rows, badgeRow{ID: b.ID, Name: b.Name, Picture: badgePicture(b.ID), Source: badgeSource(b),
			Holders: holders[b.ID], Added: rfcDate(b.Created), By: auth.MaskIdentity(b.By)})
	}
	v := s.base(r, sess, "Badges")
	v.Badges = *page
	s.render(w, http.StatusOK, "badges", v)
}

// handleBadgePicture: GET /badges/{id}/picture (moderator and up): the badge's PNG. The staff host only; never the game.
func (s *Server) handleBadgePicture(w http.ResponseWriter, r *http.Request, sess session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	pic, err := store.BadgePNG(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(pic)
}

// handleBadgeAdd: POST /badges/add (privileged, owner; multipart). The form: name and png (a PNG file). The store checks the
// name and the picture (400 with its message) and writes the badge, its audit row and nothing else on a refusal.
func (s *Server) handleBadgeAdd(w http.ResponseWriter, r *http.Request, sess session) {
	f, _, err := r.FormFile("png")
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Choose a PNG file to upload.")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(f, store.BadgePNGMax+1))
	f.Close()
	if err != nil {
		s.fail(w, http.StatusBadRequest, "The file could not be read.")
		return
	}
	if _, err := store.AddBadge(r.PostFormValue("name"), raw, sess.identity, s.now()); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, "/badges?notice=badge-added")
}

// handleBadgeOfficial: POST /badges/official (privileged, owner). The form: name. Adds the game's own shield picture; once
// it is in the catalog the button is refused (409), so it works once.
func (s *Server) handleBadgeOfficial(w http.ResponseWriter, r *http.Request, sess session) {
	list, err := store.BadgeList()
	if err != nil {
		s.storeError(w, err)
		return
	}
	for _, b := range list {
		if b.Source == "ui:"+shieldFile {
			s.fail(w, http.StatusConflict, "The game's official shield is already a badge in the catalog.")
			return
		}
	}
	if _, err := store.AddOriginalBadge(r.PostFormValue("name"), shieldFile, sess.identity, s.now()); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, "/badges?notice=badge-official-added")
}

// handleBadgeRename: POST /badges/{id}/rename (privileged, owner). The form: name.
func (s *Server) handleBadgeRename(w http.ResponseWriter, r *http.Request, sess session) {
	id, ok := s.badgeID(w, r)
	if !ok {
		return
	}
	if err := store.RenameBadge(id, r.PostFormValue("name"), sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, "/badges?notice=badge-renamed")
}

// handleBadgeRemove: POST /badges/{id}/remove (privileged, owner). The store revokes the badge from every owner, unwearing
// it where worn, and writes the audit row in the same save.
func (s *Server) handleBadgeRemove(w http.ResponseWriter, r *http.Request, sess session) {
	id, ok := s.badgeID(w, r)
	if !ok {
		return
	}
	if err := store.RemoveBadge(id, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, "/badges?notice=badge-removed")
}
