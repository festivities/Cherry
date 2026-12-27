package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"cherry/internal/store"
	"cherry/internal/web"
)

// The Server limits table (owner only): the connection caps and the request and frame buckets, changed while Cherry runs. The
// Player limits table (what one player may write in a day and hold) has the same rows and routes.
// A save or a reset writes the audit row (store.SetLimit, store.ClearLimit), then web.ApplyLimits makes the value in effect
// live. Startup applies the same values (cmd/cherry), so a stored value survives a restart.

// limitRow is one row of the table: the configured value, the panel's value (when one is stored) and the value in effect.
type limitRow struct {
	Key, Label, Help  string
	Min, Max          int
	Configured, Panel int
	Effective         int
	FromPanel         bool
}

// limitTable is one section of the page. Player: the player limits, whose reset value is a default, not a configuration.
type limitTable struct {
	Player bool
	Rows   []limitRow
}

// limitTexts are the plain-language names of the limits, by config key.
var limitTexts = map[string]struct{ Label, Help string }{
	"limits.conns-per-address": {"Connections per address", "Open connections one address may hold on the game ports. Carrier networks put many players behind one address."},
	"limits.conns-total":       {"Connections in total", "Open connections across every game port. Keep it below the process's file limit (65,536 after the host's LimitNOFILE raise)."},
	"limits.api-rate":          {"Game requests a second, per address", "Each address earns this many game requests a second. 0 turns the limit off."},
	"limits.api-burst":         {"Game request burst, per address", "Requests an address may send at once. At least 1 while the rate is above 0."},
	"limits.account-rate":      {"Game requests a second, per account", "Each signed-in account earns this many game requests a second. 0 turns the limit off."},
	"limits.account-burst":     {"Game request burst, per account", "Requests an account may send at once. At least 1 while the rate is above 0."},
	"limits.guest-per-minute":  {"Guest sign-ups a minute, per address", "New guest accounts an address may create a minute. 0 turns the limit off."},
	"limits.static-rate":       {"Picture and asset requests a second, per address", "Static files (pictures, item art) an address earns a second. 0 turns the limit off."},
	"limits.static-burst":      {"Picture and asset burst, per address", "Static files an address may request at once. At least 1 while the rate is above 0."},
	"limits.frame-rate":        {"Frames a second, per connection", "Frames a game connection may send a second; frames over it are dropped. The chat's session socket gets four times this. 0 turns the limit off."},
	"limits.frame-burst":       {"Frame burst, per connection", "Frames a connection may send at once. At least 1 while the rate is above 0."},

	"players.guestbook-entries-per-day": {"Guestbook entries a day", "Entries a player may write a day, in all guestbooks together. Replies do not count. Over it the player sees \"An unexpected error has occurred\"."},
	"players.diary-posts-per-day":       {"Diary posts a day", "Diary entries a player may post a day, shared posts included."},
	"players.diary-comments-per-day":    {"Diary comments a day", "Comments a player may write a day."},
	"players.diary-likes-per-day":       {"Diary likes a day", "New likes a player may give a day. Changing a like does not count again."},
	"players.friend-requests":           {"Unanswered friend requests", "Requests a player may have sent that nobody has answered yet. An answer frees one."},
	"players.friends":                   {"Friends", "Friends a player may have. Accepting a request needs room on both sides; an official account that accepts by itself has no limit."},
	"players.pins":                      {"My Pins", "Avatars a player may pin."},
}

// limitTables builds the two tables from the configured values, the stored panel values and the values in effect.
func (s *Server) limitTables() ([]limitTable, error) {
	overrides, err := store.LimitOverrides()
	if err != nil {
		return nil, err
	}
	configured := store.ConfiguredLimits(s.cfg)
	effective := store.EffectiveLimits(s.cfg)
	server, player := limitTable{}, limitTable{Player: true}
	for _, k := range store.LimitKeys {
		panel, set := overrides[k.Key]
		t := &server
		if isPlayerLimit(k.Key) {
			t = &player
		}
		t.Rows = append(t.Rows, limitRow{
			Key: k.Key, Label: limitTexts[k.Key].Label, Help: limitTexts[k.Key].Help, Min: k.Min, Max: k.Max,
			Configured: configured.Value(k.Key), Panel: panel, Effective: effective.Value(k.Key), FromPanel: set,
		})
	}
	return []limitTable{player, server}, nil
}

// isPlayerLimit reports whether key names a player limit (else a server limit).
func isPlayerLimit(key string) bool { return strings.HasPrefix(key, store.PlayerLimitPrefix) }

// limitNotice is the page's notice for a change of key: what is "saved" or "reset".
func limitNotice(key, what string) string {
	if isPlayerLimit(key) {
		return "/settings?notice=player-limit-" + what
	}
	return "/settings?notice=limit-" + what
}

// handleLimit: POST /settings/limit (privileged, owner). Form: key (a store.LimitKeys name), value (a whole number in its range).
func (s *Server) handleLimit(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.settingsOwner(w, sess) {
		return
	}
	key := r.PostFormValue("key")
	k, ok := limitKeyOf(key)
	if !ok {
		s.fail(w, http.StatusBadRequest, "That is not one of the limits on this page.")
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("value")))
	if err != nil || n < k.Min || n > k.Max {
		s.fail(w, http.StatusBadRequest, fmt.Sprintf("%s must be a whole number from %d to %d.", limitTexts[key].Label, k.Min, k.Max))
		return
	}
	if err := store.SetLimit(s.cfg, key, n, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	web.ApplyLimits(store.EffectiveLimits(s.cfg))
	redirect(w, http.StatusSeeOther, limitNotice(key, "saved"))
}

// handleLimitReset: POST /settings/limit/reset (privileged, owner). Form: key. The configured value applies again.
func (s *Server) handleLimitReset(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.settingsOwner(w, sess) {
		return
	}
	key := r.PostFormValue("key")
	if err := store.ClearLimit(s.cfg, key, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	web.ApplyLimits(store.EffectiveLimits(s.cfg))
	redirect(w, http.StatusSeeOther, limitNotice(key, "reset"))
}

// limitKeyOf returns the table entry for key.
func limitKeyOf(key string) (store.LimitKey, bool) {
	for _, k := range store.LimitKeys {
		if k.Key == key {
			return k, true
		}
	}
	return store.LimitKey{}, false
}
