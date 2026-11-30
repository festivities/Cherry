package store

import (
	"database/sql"
	"encoding/json"
	"maps"
)

// The pet item pairing the player inventories were last moved to (economy SyncMiniPetItems). A pet's summoning item is
// the `item` of its pets.json entry (a RUPI room item); when the pairing changes, the players' room items follow it, and
// the pairing they now follow is kept here: the meta key petItemsKey holds a JSON object pet -> RUPI code, written in the
// same transaction as the accounts that moved. Without an attached database it is kept in memory.

const petItemsKey = "pets.items.applied"

// petItemsMem is the pairing without a database (guarded by AccountsMu, like the accounts it describes).
var petItemsMem struct {
	pairs map[string]string
	set   bool
}

// AppliedPetItemsLocked is the pet -> RUPI pairing the player inventories were last moved to, and whether one was recorded
// (false before the first sync). The caller holds AccountsMu.
func AppliedPetItemsLocked() (map[string]string, bool, error) {
	d := database.Load()
	if d == nil {
		return maps.Clone(petItemsMem.pairs), petItemsMem.set, nil
	}
	var raw string
	if err := d.View(func(q Querier) error {
		var err error
		raw, err = metaValue(q, petItemsKey)
		return err
	}); err != nil {
		return nil, false, err
	}
	if raw == "" {
		return nil, false, nil
	}
	var pairs map[string]string
	if err := json.Unmarshal([]byte(raw), &pairs); err != nil {
		return nil, false, err
	}
	return pairs, true, nil
}

// SavePetItemsLocked records applied as the pairing the player inventories now follow and saves accs (the accounts the
// sync moved or granted to) in ONE transaction with it: all or nothing. detail, when not nil and a database is attached,
// is written as the audit row "pet-items-sync" (actor "system", target "pets.json"). The caller holds AccountsMu and
// restores the accounts it changed when this fails.
func SavePetItemsLocked(applied map[string]string, detail map[string]any, accs ...*Account) error {
	raw, err := json.Marshal(applied)
	if err != nil {
		return err
	}
	var audit *staffAudit
	if detail != nil && database.Load() != nil {
		audit = &staffAudit{actor: "system", action: "pet-items-sync", target: "pets.json", detail: detail}
	}
	extra := func(tx *sql.Tx) error { return setMetaTx(tx, petItemsKey, string(raw)) }
	if err := commitLocked(nil, accs, 0, callerSite(), audit, extra); err != nil {
		return err
	}
	petItemsMem.pairs, petItemsMem.set = maps.Clone(applied), true
	return nil
}
