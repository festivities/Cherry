package web

import (
	"fmt"
	"log"

	"cherry/internal/store"
)

// PurgeGuests deletes every guest account and everything it left (guests play without Discord and leave no
// data behind; the operator's daily timer asks for it at a start, cmd/cherry). It runs before the chat registry loads and
// before any listener opens, so no client holds a guest's session and no cache other than the stores holds its rows. It
// returns how many accounts went; it stops at the first failure.
func PurgeGuests() (int, error) {
	store.AccountsMu.Lock()
	guests := store.GuestAccountsLocked()
	store.AccountsMu.Unlock()
	for i, acc := range guests {
		if err := purgeGuest(acc); err != nil {
			return i, fmt.Errorf("guest %s: %w", acc.Aid, err)
		}
	}
	return len(guests), nil
}

// purgeGuest removes one guest: its circle membership (CirclesMu alone, before the account lock, the lock order), its account
// and social rows without a staff record (removeAccount), then every other row that names the avatar (store.PurgeAvatarRows).
func purgeGuest(acc *store.Account) error {
	store.AccountsMu.Lock()
	aid, row := acc.Aid, store.AccountRowIDLocked(acc)
	store.AccountsMu.Unlock()
	if aid != "0" {
		store.CirclesMu.Lock()
		err := store.RemoveFromCirclesLocked(aid)
		store.CirclesMu.Unlock()
		if err != nil {
			return fmt.Errorf("circles: %w", err)
		}
	}
	if err := removeAccount(acc, true); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	if err := store.PurgeAvatarRows(aid, row); err != nil {
		return fmt.Errorf("rows: %w", err)
	}
	log.Printf("cherry: guest cleanup removed aid=%s", aid)
	return nil
}
