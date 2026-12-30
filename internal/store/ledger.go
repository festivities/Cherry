package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"cherry/internal/config"
)

// ponytail: lab accounts keep their showcase grants (room furniture, pets); every
// other account starts fresh. Hard-coded aids; move to a store flag if more are needed.
var LabAids = map[string]bool{"1001": true, "1002": true}

// IsLab reports whether aid is a lab account: the showcase grants (CuratedGrantCodes, the room and pet showcases) apply to
// it. Lab accounts exist only in lab-guest; in identity mode no account is one.
func IsLab(aid string) bool { return !config.IdentityMode() && LabAids[aid] }

// MaxBalance keeps every balance inside the client's int32 asInt.
const MaxBalance = 1 << 30

// LedgerDeltas is a set of signed balance changes applied together. Smiles is the earned
// Atelier currency (Garden gathering pays it, economy/gathering.go).
type LedgerDeltas struct{ Gems, Cash, FaceTickets, Smiles int64 }

// BalanceError is returned when a delta would take a balance below 0 or above maxBalance.
type BalanceError struct {
	Currency string
	Balance  int64
	Delta    int64
}

func (e *BalanceError) Error() string {
	return fmt.Sprintf("ledger: %s balance %d cannot change by %d", e.Currency, e.Balance, e.Delta)
}

// LedgerLine is one row of the ledger table: a balance change of one account, with the balance after it.
type LedgerLine struct {
	Time     string `json:"time"`
	Aid      string `json:"aid"`
	Currency string `json:"currency"`
	Delta    int64  `json:"delta"`
	Balance  int64  `json:"balance"`
	Reason   string `json:"reason"`
}

// SpendLocked checks and applies d to acc's in-memory balances and returns the log
// lines. It does not save: the caller (holding accountsMu) saves them with its mutation
// through SaveLocked(lines, acc), restores `*acc = previous` on failure. Nothing changes
// when an error is returned.
func SpendLocked(acc *Account, d LedgerDeltas, reason string) ([]LedgerLine, error) {
	names := [4]string{"gems", "cash", "faceTickets", "smiles"}
	fields := [4]*int64{&acc.Gems, &acc.Cash, &acc.FaceTickets, &acc.Smiles}
	deltas := [4]int64{d.Gems, d.Cash, d.FaceTickets, d.Smiles}
	for i, v := range deltas {
		nb := *fields[i] + v
		if v > MaxBalance || v < -MaxBalance || nb < 0 || nb > MaxBalance {
			return nil, &BalanceError{names[i], *fields[i], v}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var lines []LedgerLine
	for i, v := range deltas {
		if v == 0 {
			continue
		}
		*fields[i] += v
		lines = append(lines, LedgerLine{now, acc.Aid, names[i], v, *fields[i], reason})
	}
	return lines, nil
}

// ApplyDeltasLocked is the standalone transaction: check, apply, save with its ledger lines, roll back when the save
// fails. Caller holds accountsMu.
func ApplyDeltasLocked(acc *Account, d LedgerDeltas, reason string) error {
	prev := *acc
	lines, err := SpendLocked(acc, d, reason)
	if err != nil {
		return err
	}
	if err := SaveLocked(lines, acc); err != nil {
		*acc = prev
		return err
	}
	return nil
}

// accountHints remembers which account a lookup found for a key. A hint counts only while that account is in the store and is
// still what is looked for, so whatever changes an account need not know of it. AccountsMu guards it.
// A key that no account has is searched in the whole list every time; for aids see goneAids.
type accountHints map[string]*Account

var foundByAid, foundByIdentity, foundByCode = accountHints{}, accountHints{}, accountHints{}

// find returns the first account that is(acc), trying the one it found for key before.
func (h accountHints) find(key string, is func(*Account) bool) *Account {
	if acc := h[key]; acc != nil && accountRows[acc] != nil && is(acc) {
		return acc
	}
	i := slices.IndexFunc(accountList, is)
	if i < 0 {
		delete(h, key)
		return nil
	}
	if len(h) > 2*len(accountList)+1000 {
		clear(h) // keys of avatars and sign-ins that are gone
	}
	h[key] = accountList[i]
	return accountList[i]
}

// goneAids are aids that no account has: deleted avatars, whose alerts, friendships and entries others keep. A number is never
// given twice, so one that was given (at or below NextAvatarID) stays gone until a staff restore or the undo of a failed
// delete brings its avatar back; those, and whatever replaces the accounts, call aidsBackLocked. Test builds search anyway
// and panic when an aid is not gone.
var goneAids = map[string]bool{}

// aidsBackLocked forgets which aids are gone. Caller holds AccountsMu.
func aidsBackLocked() { clear(goneAids) }

// AccountByAidLocked finds an account by aid. Caller holds AccountsMu.
func AccountByAidLocked(aid string) *Account {
	if aid == "0" || aid == "" { // many accounts have no avatar: the first of them
		if i := slices.IndexFunc(accountList, func(a *Account) bool { return a.Aid == aid }); i >= 0 {
			return accountList[i]
		}
		return nil
	}
	if goneAids[aid] {
		if testing.Testing() && slices.ContainsFunc(accountList, func(a *Account) bool { return a.Aid == aid }) {
			panic("store: avatar " + aid + " is back and was taken for gone")
		}
		return nil
	}
	acc := foundByAid.find(aid, func(a *Account) bool { return a.Aid == aid })
	if n, err := strconv.ParseUint(aid, 10, 64); acc == nil && err == nil && n <= NextAvatarID {
		if len(goneAids) > 100000 {
			clear(goneAids)
		}
		goneAids[aid] = true
	}
	return acc
}

// RandomAccountLocked is a random account that fits, every one with the same chance, or nil. Caller holds AccountsMu.
func RandomAccountLocked(fits func(*Account) bool) *Account {
	for range 200 {
		if len(accountList) == 0 {
			return nil
		}
		if acc := accountList[rand.IntN(len(accountList))]; fits(acc) {
			return acc
		}
	}
	var all []*Account // few or none fit
	for _, acc := range accountList {
		if fits(acc) {
			all = append(all, acc)
		}
	}
	if len(all) == 0 {
		return nil
	}
	return all[rand.IntN(len(all))]
}

// LedgerLines returns the ledger rows of the attached database in append order, none when the store is memory-only.
// It takes AccountsMu itself: callers must not hold it.
func LedgerLines() ([]LedgerLine, error) {
	AccountsMu.Lock()
	d := database.Load()
	AccountsMu.Unlock()
	if d == nil {
		return nil, nil
	}
	var lines []LedgerLine
	err := d.View(func(q Querier) error {
		var err error
		lines, err = ReadLedger(q)
		return err
	})
	return lines, err
}

// LedgerDebits returns the ledger lines in currency with a negative delta whose reason starts with prefix, in append order,
// none when the store is memory-only. The filter runs in SQL, so the rest of the ledger is never loaded. It takes AccountsMu
// itself: callers must not hold it.
func LedgerDebits(currency, prefix string) ([]LedgerLine, error) {
	AccountsMu.Lock()
	d := database.Load()
	AccountsMu.Unlock()
	if d == nil {
		return nil, nil
	}
	var lines []LedgerLine
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT time, aid, currency, delta, balance, reason FROM ledger
			WHERE currency = ? AND delta < 0 AND substr(reason, 1, ?) = ? ORDER BY id`, currency, len(prefix), prefix)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l LedgerLine
			if err := rows.Scan(&l.Time, &l.Aid, &l.Currency, &l.Delta, &l.Balance, &l.Reason); err != nil {
				return err
			}
			lines = append(lines, l)
		}
		return rows.Err()
	})
	return lines, err
}

// AttachedDB returns the database the store saves to, or nil when it is memory-only. Tests and the lab tools use it.
func AttachedDB() *DB {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	return database.Load()
}
