package admin

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cherry/internal/store"
)

// The badges part of a player page (store/badges.go): the badges the player owns, with the worn one marked; the grant of a
// catalog badge the player does not own; and the take-away, wear and take-off of an owned one. Each change is one save of the
// account with one audit row (badge-grant, badge-revoke, badge-wear) carrying the badge id or grant seq and the reason. A
// player with no avatar (aid "0") has no badge section.

// playerBadgeRow is one badge the player owns.
type playerBadgeRow struct {
	ID            int64
	Seq           int
	Name, Picture string
	Got           string
	Worn          bool
}

// badgeOption is one catalog badge the grant form offers.
type badgeOption struct {
	ID   int64
	Name string
}

// playerBadges is the badge section of a player page.
type playerBadges struct {
	Owned   []playerBadgeRow
	Grant   []badgeOption // catalog badges the player does not own
	Catalog bool          // the catalog has any badge (false: the section says the owner adds them)
}

// playerBadgesOf reads the badges of the player with row id for the page: what the player owns, and the catalog entries
// the player lacks. The account is copied under AccountsMu; the catalog is read by store.BadgeList (its own lock).
func playerBadgesOf(id int64) (*playerBadges, error) {
	list, err := store.BadgeList()
	if err != nil {
		return nil, err
	}
	store.AccountsMu.Lock()
	acc := store.PlayerAccountLocked(id)
	var owned []store.OwnedBadge
	worn := 0
	if acc != nil {
		owned, worn = slices.Clone(acc.Badges), acc.BadgeWorn
	}
	store.AccountsMu.Unlock()
	if acc == nil {
		return nil, store.ErrNoPlayer
	}
	page := &playerBadges{Catalog: len(list) > 0}
	catalog := make(map[int64]store.Badge, len(list))
	for _, b := range list {
		catalog[b.ID] = b
	}
	have := make(map[int64]bool, len(owned))
	for _, o := range owned {
		b, ok := catalog[o.ID]
		if !ok {
			continue // a badge that left the catalog is revoked with it; nothing to show
		}
		have[o.ID] = true
		page.Owned = append(page.Owned, playerBadgeRow{ID: o.ID, Seq: o.Seq, Name: b.Name, Picture: badgePicture(o.ID), Got: rfcDate(o.Got), Worn: o.Seq == worn})
	}
	for _, b := range list {
		if !have[b.ID] {
			page.Grant = append(page.Grant, badgeOption{ID: b.ID, Name: b.Name})
		}
	}
	return page, nil
}

// changePlayerBadges runs change on the account with row id under AccountsMu and saves it with one audit row (action, the
// player's target, the detail change returns). change reports whether the account changed; when it did not, or a refusal or
// a failed save comes back, the account is put back as it was and nothing is written.
func changePlayerBadges(id int64, actor, action string, change func(acc *store.Account) (map[string]any, bool, error)) (bool, error) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.PlayerAccountLocked(id)
	if acc == nil {
		return false, store.ErrNoPlayer
	}
	prev := *acc
	detail, changed, err := change(acc)
	if err != nil || !changed {
		*acc = prev
		return false, err
	}
	if err := store.SaveAuditedLocked(actor, action, store.PlayerTarget(id), detail, nil, acc); err != nil {
		*acc = prev
		return false, err
	}
	return true, nil
}

// badgeFormID reads a badge number from a form field; ok is false (and the reply written) for a value that is not one.
func (s *Server) badgeFormID(w http.ResponseWriter, r *http.Request, field string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue(field)), 10, 64)
	if err != nil || id < 1 {
		s.fail(w, http.StatusBadRequest, "Choose a badge from the list.")
		return 0, false
	}
	return id, true
}

// handleBadgeGrant: POST /players/{id}/badges/grant (privileged, moderator and up). The form: badge (a catalog id) and reason.
// A badge the player owns already is no error: the page says so and nothing changes.
func (s *Server) handleBadgeGrant(w http.ResponseWriter, r *http.Request, sess session) {
	id, ok := s.playerID(w, r)
	if !ok {
		return
	}
	badge, ok := s.badgeFormID(w, r, "badge")
	if !ok {
		return
	}
	reason, err := store.CleanStaffReason(r.PostFormValue("reason"))
	if err != nil {
		s.storeError(w, err)
		return
	}
	added, err := changePlayerBadges(id, sess.identity, "badge-grant", func(acc *store.Account) (map[string]any, bool, error) {
		added, err := store.GrantBadgeLocked(acc, badge, s.now())
		return map[string]any{"id": badge, "reason": reason}, added, err
	})
	if err != nil {
		s.storeError(w, err)
		return
	}
	notice := "badge-granted"
	if !added {
		notice = "badge-already-owned"
	}
	redirect(w, http.StatusSeeOther, playerNotice(id, notice))
}

// handleBadgeRevoke: POST /players/{id}/badges/revoke (privileged, moderator and up). The form: badge and reason. A worn
// badge comes off with it. A badge the player does not own is refused (404).
func (s *Server) handleBadgeRevoke(w http.ResponseWriter, r *http.Request, sess session) {
	id, ok := s.playerID(w, r)
	if !ok {
		return
	}
	badge, ok := s.badgeFormID(w, r, "badge")
	if !ok {
		return
	}
	reason, err := store.CleanStaffReason(r.PostFormValue("reason"))
	if err != nil {
		s.storeError(w, err)
		return
	}
	_, err = changePlayerBadges(id, sess.identity, "badge-revoke", func(acc *store.Account) (map[string]any, bool, error) {
		if !store.RevokeBadgeLocked(acc, badge) {
			return nil, false, fmt.Errorf("%w: the player does not own it", store.ErrNoBadge)
		}
		return map[string]any{"id": badge, "reason": reason}, true, nil
	})
	if err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, playerNotice(id, "badge-revoked"))
}

// handleBadgeWear: POST /players/{id}/badges/wear (privileged, moderator and up). The form: seq (the grant number of an owned
// badge; 0 takes the worn badge off) and reason. A seq the player does not own is refused (404).
func (s *Server) handleBadgeWear(w http.ResponseWriter, r *http.Request, sess session) {
	id, ok := s.playerID(w, r)
	if !ok {
		return
	}
	seq, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("seq")))
	if err != nil || seq < 0 {
		s.fail(w, http.StatusBadRequest, "Choose a badge from the list.")
		return
	}
	reason, err := store.CleanStaffReason(r.PostFormValue("reason"))
	if err != nil {
		s.storeError(w, err)
		return
	}
	_, err = changePlayerBadges(id, sess.identity, "badge-wear", func(acc *store.Account) (map[string]any, bool, error) {
		badge := int64(0)
		for _, o := range acc.Badges {
			if seq != 0 && o.Seq == seq {
				badge = o.ID
			}
		}
		before := acc.BadgeWorn
		if err := store.WearBadgeLocked(acc, seq); err != nil {
			return nil, false, err
		}
		return map[string]any{"seq": seq, "id": badge, "reason": reason}, acc.BadgeWorn != before, nil
	})
	if err != nil {
		s.storeError(w, err)
		return
	}
	notice := "badge-worn"
	if seq == 0 {
		notice = "badge-unworn"
	}
	redirect(w, http.StatusSeeOther, playerNotice(id, notice))
}
