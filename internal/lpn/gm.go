package lpn

import (
	"log"
	"strconv"
	"strings"
	"sync"

	"cherry/internal/auth"
	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/store"
)

// The GM list (GET /v4/avatar/gmAvatarList; spec 13.2 and 14.2): the live accounts of the staff owner, of the staff members
// with role moderator (helpers are not on it) and of the staff allowlist (staff.allowlist-file). These are the identities the
// staff panel gives moderator rights (internal/admin roleOf), so the owner's identity is normalised the way admin does it.
// Room Party lets a GM-list account or an official account kick from another host's party (roomparty.go guestKick).
// Computed on each call: the staff list is small and each identity is one scan of the account table; the client asks every
// 600 s. ponytail: cache it for about 30 s if the polls show in the load test (IdentityAccountLocked scans linearly).

// gmAllow keeps the staff allowlist, reloaded by auth.Allowlist when its file changes.
var gmAllow struct {
	sync.Mutex
	path    string
	devOnly bool
	al      *auth.Allowlist
}

// GMAids returns the GM list as decimal avatar ids, never nil. Lab-guest mode has none: its accounts have no identities.
func GMAids() []string {
	if !config.IdentityMode() {
		return []string{}
	}
	cfg := config.Current()
	var identities []string
	if list, err := store.StaffMembers(); err == nil {
		for _, m := range list {
			if m.Role == store.StaffRoleModerator {
				identities = append(identities, m.Identity)
			}
		}
	}
	identities = append(identities, staffAllowlistIdentities(cfg)...)
	return gmAidsOf(ownerIdentity(cfg.StaffOwner), identities)
}

// gmRoles returns the GM list and the official accounts as avatar id sets (for the kick rule).
func gmRoles() (gm, official map[uint64]bool) {
	gm = map[uint64]bool{}
	for _, aid := range GMAids() {
		if n, err := strconv.ParseUint(aid, 10, 64); err == nil {
			gm[n] = true
		}
	}
	official = map[uint64]bool{}
	for aid := range economy.OfficialAidSet() {
		if n, err := strconv.ParseUint(aid, 10, 64); err == nil {
			official[n] = true
		}
	}
	return gm, official
}

// ownerIdentity is the identity of the configured staff owner, as the staff panel names it: a dev-fake name as it is, a
// Discord id as discord:<id>; "" without an owner.
func ownerIdentity(owner string) string {
	switch {
	case owner == "":
		return ""
	case strings.HasPrefix(owner, "dev-"):
		return owner
	}
	return "discord:" + owner
}

// gmAidsOf maps the owner (if any) and the identities to their live accounts' avatar ids, in order, without repeats. An
// account with aid "0" or a ban is not listed.
func gmAidsOf(owner string, identities []string) []string {
	out := []string{}
	seen := map[string]bool{}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	for _, id := range append([]string{owner}, identities...) {
		acc := store.IdentityAccountLocked(id)
		if acc == nil || acc.Aid == "0" || acc.Ban != nil || seen[acc.Aid] {
			continue
		}
		seen[acc.Aid] = true
		out = append(out, acc.Aid)
	}
	return out
}

// staffAllowlistIdentities lists the identities of staff.allowlist-file now. An unreadable file lists nobody (fail closed)
// and is retried on the next call.
func staffAllowlistIdentities(cfg config.Config) []string {
	if cfg.StaffAllowlistFile == "" {
		return nil
	}
	devOnly := cfg.AuthMode == config.AuthDevFake
	gmAllow.Lock()
	defer gmAllow.Unlock()
	if gmAllow.al == nil || gmAllow.path != cfg.StaffAllowlistFile || gmAllow.devOnly != devOnly {
		al, err := auth.LoadAllowlist(cfg.StaffAllowlistFile, devOnly, log.Default())
		if err != nil {
			log.Printf("cherry: GM list: staff allowlist: %v", err)
			return nil
		}
		gmAllow.al, gmAllow.path, gmAllow.devOnly = al, cfg.StaffAllowlistFile, devOnly
	}
	return gmAllow.al.Identities()
}
