package store

import (
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// Guest accounts: an identity "guest-<token>" plays without Discord (auth/guest.go), and the daily cleanup
// (web.PurgeGuests, at a start the operator's timer asks for) deletes everything the account left. The account and its
// social rows go through the account store (web/deleteaccount.go), its circle membership through RemoveFromCirclesLocked,
// and every other row that names the avatar through PurgeAvatarRows.

// GuestIdentityPrefix starts the identity of every guest account.
const GuestIdentityPrefix = "guest-"

// IsGuestIdentity reports whether identity is a guest account's.
func IsGuestIdentity(identity string) bool { return strings.HasPrefix(identity, GuestIdentityPrefix) }

// GuestAccountsLocked lists the guest accounts. Caller holds AccountsMu.
func GuestAccountsLocked() []*Account {
	var out []*Account
	for _, acc := range accountList {
		if IsGuestIdentity(acc.Identity) {
			out = append(out, acc)
		}
	}
	return out
}

// AccountRowIDLocked is the database row id of acc (0 without one). Caller holds AccountsMu.
func AccountRowIDLocked(acc *Account) int64 {
	if rs := accountRows[acc]; rs != nil {
		return rs.id
	}
	return 0
}

// RemoveFromCirclesLocked takes aid out of every circle: its membership, applications, invitations (sent and received),
// season points and leave cooldown. A circle it leads passes to its earliest vice, else its earliest member; a circle with
// no one left is removed. The change is saved at once. Caller holds CirclesMu.
func RemoveFromCirclesLocked(aid string) error {
	prev := CircleState
	next := prev.Clone()
	changed := false
	keep := next.Circles[:0]
	for _, c := range next.Circles {
		wasLeader := false
		before := len(c.Members) + len(c.Applies) + len(c.Invites)
		c.Members = slices.DeleteFunc(c.Members, func(m CircleMember) bool {
			if m.Aid == aid && m.Role == "leader" {
				wasLeader = true
			}
			return m.Aid == aid
		})
		c.Applies = slices.DeleteFunc(c.Applies, func(a CircleApply) bool { return a.Aid == aid })
		c.Invites = slices.DeleteFunc(c.Invites, func(v CircleInvite) bool { return v.Aid == aid || v.By == aid })
		for i := range c.Seasons {
			if _, ok := c.Seasons[i].Members[aid]; ok {
				delete(c.Seasons[i].Members, aid)
				changed = true
			}
		}
		if len(c.Members)+len(c.Applies)+len(c.Invites) != before {
			changed = true
		}
		if len(c.Members) == 0 {
			if before > 0 || wasLeader {
				changed = true
			}
			continue // no one left: the circle goes
		}
		if wasLeader {
			heir := slices.IndexFunc(c.Members, func(m CircleMember) bool { return m.Role == "vice" })
			if heir < 0 {
				heir = 0
				for i, m := range c.Members {
					if m.Joined < c.Members[heir].Joined {
						heir = i
					}
				}
			}
			c.Members[heir].Role = "leader"
		}
		keep = append(keep, c)
	}
	next.Circles = keep
	if _, ok := next.Leaves[aid]; ok {
		delete(next.Leaves, aid)
		changed = true
	}
	if !changed {
		return nil
	}
	if err := SaveCirclesLocked(prev, next); err != nil {
		return err
	}
	CircleState = next
	return nil
}

// PurgeAvatarRows deletes, in ONE transaction, the rows that name avatar aid outside the account, social and circle stores:
// its 1:1 chat rooms (their messages cascade), its chat log lines, ledger lines and per-day sums, Treasure World record,
// looked-up country, deleted-avatar records, the reports it filed or that name it, and its picture rows; with accountRow
// (the account's row id, 0: none) also the staff mail and audit rows aimed at that account. The picture files go from disk
// after the commit, and Treasure World and the country leave memory too. aid "0" (no avatar) has none of these.
func PurgeAvatarRows(aid string, accountRow int64) error {
	if aid == "" || aid == "0" {
		return nil
	}
	files, err := AccountMediaLocked(aid)
	if err != nil {
		return err
	}
	d := attachedDB()
	if d != nil {
		TreasureMu.Lock()
		err = d.Update(func(tx *sql.Tx) error {
			stmts := [][]any{
				{`DELETE FROM chat_rooms WHERE aid_a = ? OR aid_b = ?`, aid, aid},
				{`DELETE FROM chat_log WHERE sender = ? OR target = ?`, aid, aid},
				{`DELETE FROM ledger WHERE aid = ?`, aid},
				{`DELETE FROM ledger_day_aids WHERE aid = ?`, aid},
				{`DELETE FROM treasure_records WHERE aid = ?`, aid},
				{`DELETE FROM geo_countries WHERE aid = ?`, aid},
				{`DELETE FROM deleted_avatars WHERE aid = ?`, aid},
				{`DELETE FROM reports WHERE reporter_aid = ? OR target_aid = ?`, aid, aid},
				{`DELETE FROM media_files WHERE owner = ?`, aid},
				{`DELETE FROM circle_leaves WHERE aid = ?`, aid},
				{`DELETE FROM guestbook_read WHERE host_aid = ?`, aid},
			}
			if accountRow > 0 {
				target := "player:" + strconv.FormatInt(accountRow, 10)
				stmts = append(stmts, []any{`DELETE FROM staff_mail WHERE target = ?`, target}, []any{`DELETE FROM audit WHERE target = ?`, target})
			}
			for _, s := range stmts {
				if _, err := tx.Exec(s[0].(string), s[1:]...); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			delete(TreasureAccounts, aid)
		}
		TreasureMu.Unlock()
		if err != nil {
			return err
		}
	} else {
		TreasureMu.Lock()
		delete(TreasureAccounts, aid)
		TreasureMu.Unlock()
	}
	geoMu.Lock()
	delete(geoCountries, aid)
	delete(geoNetworks, aid)
	geoMu.Unlock()
	RemoveMediaFiles(files)
	return nil
}
