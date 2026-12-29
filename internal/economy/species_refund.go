package economy

import (
	"fmt"
	"log"
	"slices"

	"cherry/internal/assets"
	"cherry/internal/itemcode"
	"cherry/internal/store"
)

// MigrateSpeciesItems removes every other-species clothing item (itemcode.Fits) that accounts still hold from before
// species separation (2026-12-29) and credits each account's Gems balance directly with the standard recycle value
// (soldPrice: 100% of table price including animated 2.5x, deal price for daily deals, 0 for GiftPaid gifts and unpriced
// items), recorded in the ledger as "species:refund:<removed>". It also clears other-species codes from equipped outfits
// (ItemCodes), PaidPrices, DyeColors, StyleSlots and Wishes so no stale references remain.
//
// cmd/cherry calls it once at startup after WarmArchive (so loadCatalog().animated is populated). Without an asset store
// it skips so animated items are never underpaid. Once every account is clean, later startups do no writes (idempotent).
// A failed save restores every modified account and returns the error.
func MigrateSpeciesItems() error {
	if assets.Archive == nil || assets.Archive.Items() == nil {
		return nil
	}
	loadCatalog() // ensure animated flags are ready before taking store.AccountsMu
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()

	type undo struct {
		acc  *store.Account
		prev store.Account
	}
	var (
		undos        []undo
		lines        []store.LedgerLine
		seen         = map[*store.Account]bool{}
		refundedAccs int
		totalItems   int
		totalGifts   int
		totalGems    int64
	)
	restore := func() {
		for _, u := range undos {
			*u.acc = u.prev
		}
	}

	for _, acc := range store.AllAccountsLocked() {
		if seen[acc] {
			continue
		}
		seen[acc] = true
		if acc.Aid == "" || acc.Aid == "0" {
			continue
		}
		animal := acc.Gender == "ANIMAL"
		prev := *acc
		changed := false

		inv := store.AccountInventoryCodes(acc)
		var (
			removedCount int
			giftCount    int
			refund       int64
		)
		if hasWrongSpecies(inv, animal) {
			kept := make([]string, 0, len(inv))
			removed := map[string]bool{}
			for _, code := range inv {
				if itemcode.Fits(animal, code) {
					kept = append(kept, code)
					continue
				}
				if removed[code] {
					continue
				}
				removed[code] = true
				removedCount++
				paid := acc.PaidPrices[code]
				if paid < 0 {
					giftCount++
				}
				refund += soldPrice(code, paid)
			}
			acc.InventoryCodes = kept
			changed = true
		}

		if paid, ok := cleanIntMapSpecies(acc.PaidPrices, animal); ok {
			acc.PaidPrices = paid
			changed = true
		}
		if eq, ok := cleanSliceSpecies(acc.ItemCodes, animal); ok {
			acc.ItemCodes = eq
			changed = true
		}
		if dyes, ok := cleanDyeMapSpecies(acc.DyeColors, animal); ok {
			acc.DyeColors = dyes
			changed = true
		}
		if slots, ok := cleanStyleSlotsSpecies(acc.StyleSlots, animal); ok {
			acc.StyleSlots = slots
			changed = true
		}
		if wishes, ok := cleanSliceSpecies(acc.Wishes, animal); ok {
			acc.Wishes = wishes
			changed = true
		}

		if !changed {
			continue
		}
		undos = append(undos, undo{acc: acc, prev: prev})

		if refund > 0 {
			credit := min(refund, max(0, min(store.MaxBalance, store.MaxBalance-acc.Gems)))
			if credit > 0 {
				ls, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: credit}, fmt.Sprintf("species:refund:%d", removedCount))
				if err != nil {
					restore()
					return fmt.Errorf("species refund: aid %s: %w", acc.Aid, err)
				}
				lines = append(lines, ls...)
				refundedAccs++
				totalGems += credit
			}
		}
		totalItems += removedCount
		totalGifts += giftCount
	}

	if len(undos) == 0 {
		return nil
	}
	named := make([]*store.Account, 0, len(undos))
	for _, u := range undos {
		named = append(named, u.acc)
	}
	if err := store.SaveLocked(lines, named...); err != nil {
		restore()
		return err
	}
	log.Printf("cherry: species refund: %d accounts updated (%d refunded %d Gems, %d items removed, %d gifts at 0 Gems)",
		len(named), refundedAccs, totalGems, totalItems, totalGifts)
	return nil
}

func hasWrongSpecies(codes []string, animal bool) bool {
	return slices.ContainsFunc(codes, func(c string) bool { return !itemcode.Fits(animal, c) })
}

func cleanSliceSpecies(codes []string, animal bool) ([]string, bool) {
	if !hasWrongSpecies(codes, animal) {
		return codes, false
	}
	kept := make([]string, 0, len(codes))
	for _, c := range codes {
		if itemcode.Fits(animal, c) {
			kept = append(kept, c)
		}
	}
	return kept, true
}

func cleanIntMapSpecies(m map[string]int64, animal bool) (map[string]int64, bool) {
	dirty := false
	for k := range m {
		if !itemcode.Fits(animal, k) {
			dirty = true
			break
		}
	}
	if !dirty {
		return m, false
	}
	out := make(map[string]int64, len(m))
	for k, v := range m {
		if itemcode.Fits(animal, k) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}

func cleanDyeMapSpecies(m map[string][]store.DyeColor, animal bool) (map[string][]store.DyeColor, bool) {
	dirty := false
	for k := range m {
		if !itemcode.Fits(animal, k) {
			dirty = true
			break
		}
	}
	if !dirty {
		return m, false
	}
	out := make(map[string][]store.DyeColor, len(m))
	for k, v := range m {
		if itemcode.Fits(animal, k) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil, true
	}
	return out, true
}

func cleanStyleSlotsSpecies(slots []store.StyleSlot, animal bool) ([]store.StyleSlot, bool) {
	dirty := false
	for _, s := range slots {
		if slices.ContainsFunc(s.Items, func(it store.StyleItem) bool { return !itemcode.Fits(animal, it.ItemCode) }) {
			dirty = true
			break
		}
	}
	if !dirty {
		return slots, false
	}
	out := slices.Clone(slots)
	for i, s := range out {
		if !slices.ContainsFunc(s.Items, func(it store.StyleItem) bool { return !itemcode.Fits(animal, it.ItemCode) }) {
			continue
		}
		kept := make([]store.StyleItem, 0, len(s.Items))
		for _, it := range s.Items {
			if itemcode.Fits(animal, it.ItemCode) {
				kept = append(kept, it)
			}
		}
		out[i].Items = kept
	}
	return out, true
}
