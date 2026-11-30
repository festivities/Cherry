package store

// RecordRoomKick writes the audit row of one Room Party kick made by a GM or official account on another host's party
// (lpn roomparty.go). The actor is the requester's provider identity, or "game:<aid>" when the account has none; the
// target is the kicked player's audit target (player:<row id>, or aid:<aid> when no account holds it). The caller
// writes this before it kicks, so a kick that cannot be recorded does not happen (an error without a database).
func RecordRoomKick(requester, host, kicked, role string) error {
	actor, target := "game:"+requester, "aid:"+kicked
	AccountsMu.Lock()
	if acc := AccountByAidLocked(requester); acc != nil && acc.Identity != "" {
		actor = acc.Identity
	}
	if acc := AccountByAidLocked(kicked); acc != nil {
		if rs := accountRows[acc]; rs != nil && rs.id > 0 {
			target = playerTarget(rs.id)
		}
	}
	AccountsMu.Unlock()
	return Audit(actor, "room-kick", target, map[string]any{"host": host, "kicked": kicked, "requester": requester, "role": role})
}
