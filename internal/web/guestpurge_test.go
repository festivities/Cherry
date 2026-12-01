package web

import (
	"database/sql"
	"testing"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// PurgeGuests removes every guest account (with or without an avatar) and every row its avatar left, and touches nothing
// of the other player: the circle the guest led passes to its vice, the guest's own circle goes, the friend keeps a
// removed friendship (the client's tombstone).
func TestPurgeGuestsRemovesEverythingOfGuestsOnly(t *testing.T) {
	guest := &store.Account{AccessToken: "gtok", SessionKey: "sk", Aid: "9601", Name: "Guest", Identity: "guest-aaaa", Gems: 5}
	empty := &store.Account{AccessToken: "etok", SessionKey: "sk3", Aid: "0", Identity: "guest-bbbb"}
	player := &store.Account{AccessToken: "ptok", SessionKey: "sk2", Aid: "9602", Name: "Player", Identity: "discord:1"}
	installSocialTestAccounts(t, map[string]*store.Account{"gtok": guest, "etok": empty, "ptok": player})
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	store.SocialMu.Lock()
	store.Friendships = []store.Friendship{{A: "9601", B: "9602", State: "accepted"}}
	store.DiaryPosts = []store.DiaryPost{{DiaryNo: "1", AvatarID: "9601", Images: []store.DiaryImage{}}, {DiaryNo: "2", AvatarID: "9602", Images: []store.DiaryImage{}}}
	store.DiaryComments = []store.DiaryComment{{CommentNo: "c1", DiaryNo: "2", OwnerAvatarID: "9602", CommentAvatarID: "9601"}, {CommentNo: "c2", DiaryNo: "2", OwnerAvatarID: "9602", CommentAvatarID: "9602"}}
	store.GuestbookRead = map[string]uint64{"9601": 1, "9602": 2}
	store.SocialMu.Unlock()
	store.CirclesMu.Lock()
	store.CircleState = store.CircleBook{NextID: 3, Circles: []store.Circle{
		{ID: 1, Name: "Shared", Members: []store.CircleMember{{Aid: "9601", Role: "leader", Joined: 1}, {Aid: "9602", Role: "vice", Joined: 2}},
			Seasons: []store.CircleSeason{{Season: 1, Members: map[string]*store.CircleMemberSeason{"9601": {Points: 5}, "9602": {Points: 7}}}}},
		{ID: 2, Name: "Alone", Members: []store.CircleMember{{Aid: "9601", Role: "leader", Joined: 1}}},
	}, Leaves: map[string]int64{"9601": 10}}
	store.CirclesMu.Unlock()
	t.Cleanup(store.ResetCircles)
	t.Cleanup(store.ResetTreasure)
	db := testutil.UseDatabaseAt(t, t.TempDir())
	if _, err := store.UpdateTreasure("9601", func(r *store.TreasureRecord) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateTreasure("9602", func(r *store.TreasureRecord) {}); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Update(func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO chat_rooms (room_id, aid_a, aid_b, data) VALUES (1, '9601', '9602', '{}'), (2, '9602', '9700', '{}')`)
	exec(`INSERT INTO chat_messages (room_id, sn, sec, sender, text) VALUES (1, 1, 1, '9601', 'hi'), (2, 1, 1, '9602', 'yo')`)
	exec(`INSERT INTO chat_log (time, kind, channel, sender, sender_name, text) VALUES (1, 'square', '1', '9601', 'Guest', 'hi'), (1, 'square', '1', '9602', 'Player', 'yo')`)
	exec(`INSERT INTO ledger (time, aid, currency, delta, balance, reason) VALUES ('t', '9601', 'GEM', 1, 1, 'x'), ('t', '9602', 'GEM', 1, 1, 'x')`)
	exec(`INSERT INTO geo_countries (aid, country, updated) VALUES ('9601', 'TW', 't'), ('9602', 'JP', 't')`)
	exec(`INSERT INTO reports (created, source, reporter_aid, target_aid, reason) VALUES ('t', 'chat', '9602', '9601', '1'), ('t', 'chat', '9602', '9700', '1')`)
	exec(`INSERT INTO media_files (kind, owner, file, size, created) VALUES ('diary', '9601', 'g.jpg', 1, 't'), ('diary', '9602', 'p.jpg', 1, 't')`)

	n, err := PurgeGuests()
	if err != nil || n != 2 {
		t.Fatalf("PurgeGuests = %d, %v; want 2 accounts", n, err)
	}

	store.AccountsMu.Lock()
	gone := store.AccountByTokenLocked("gtok") == nil && store.AccountByTokenLocked("etok") == nil
	kept := store.AccountByTokenLocked("ptok") != nil
	guests := len(store.GuestAccountsLocked())
	store.AccountsMu.Unlock()
	if !gone || !kept || guests != 0 {
		t.Fatalf("accounts: guests gone %v, player kept %v, guests left %d", gone, kept, guests)
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var c int
		if err := db.View(func(qr store.Querier) error { return qr.QueryRow(q, args...).Scan(&c) }); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return c
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM accounts WHERE identity LIKE 'guest-%'`:                     0,
		`SELECT count(*) FROM accounts WHERE aid = '9602'`:                                1,
		`SELECT count(*) FROM tokens`:                                                     1,
		`SELECT count(*) FROM chat_rooms WHERE aid_a = '9601' OR aid_b = '9601'`:          0,
		`SELECT count(*) FROM chat_messages`:                                              1,
		`SELECT count(*) FROM chat_log WHERE sender = '9601'`:                             0,
		`SELECT count(*) FROM chat_log`:                                                   1,
		`SELECT count(*) FROM ledger WHERE aid = '9601'`:                                  0,
		`SELECT count(*) FROM ledger WHERE aid = '9602'`:                                  1,
		`SELECT count(*) FROM geo_countries`:                                              1,
		`SELECT count(*) FROM reports WHERE target_aid = '9601' OR reporter_aid = '9601'`: 0,
		`SELECT count(*) FROM reports`:                                                    1,
		`SELECT count(*) FROM media_files WHERE owner = '9601'`:                           0,
		`SELECT count(*) FROM media_files`:                                                1,
		`SELECT count(*) FROM treasure_records WHERE aid = '9601'`:                        0,
		`SELECT count(*) FROM treasure_records WHERE aid = '9602'`:                        1,
		`SELECT count(*) FROM deleted_avatars`:                                            0,
		`SELECT count(*) FROM diary_posts WHERE avatar_id = '9601'`:                       0,
		`SELECT count(*) FROM diary_posts WHERE avatar_id = '9602'`:                       1,
		`SELECT count(*) FROM diary_comments`:                                             1,
		`SELECT count(*) FROM guestbook_read WHERE host_aid = '9601'`:                     0,
		`SELECT count(*) FROM circle_leaves WHERE aid = '9601'`:                           0,
		`SELECT count(*) FROM circles`:                                                    1,
		`SELECT count(*) FROM friendships WHERE state = 'accepted'`:                       0,
	} {
		if got := count(q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
	if _, ok := store.TreasureRecordOf("9601"); ok {
		t.Error("the guest's Treasure World record is still in memory")
	}
	store.CirclesMu.Lock()
	cs := store.CircleState
	store.CirclesMu.Unlock()
	if len(cs.Circles) != 1 || cs.Circles[0].ID != 1 || len(cs.Circles[0].Members) != 1 || cs.Circles[0].Members[0].Aid != "9602" ||
		cs.Circles[0].Members[0].Role != "leader" || cs.Circles[0].Seasons[0].Members["9601"] != nil || cs.Leaves["9601"] != 0 {
		t.Errorf("circles after purge = %+v", cs)
	}
	// A second run finds nothing to do.
	if n, err := PurgeGuests(); err != nil || n != 0 {
		t.Errorf("second PurgeGuests = %d, %v", n, err)
	}
}
