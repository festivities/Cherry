package lpn

import (
	"testing"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// landscapeAccount installs an account that owns its Garden, with its saves in a temp file so that a
// change is persisted (reloaded by the test).
func landscapeAccount(t *testing.T, aid string, bought []string) {
	t.Helper()
	testutil.InstallAccounts(t, map[string]*store.Account{"ls-" + aid: {AccessToken: "ls-" + aid, SessionKey: "sk", Aid: aid, Name: "Landscape", Landscapes: bought}})
	testutil.SetLab(t, aid, false)
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID = 9999
	store.AccountsMu.Unlock()
}

// landscapeCode is a preview request body: itemCode#1.
func landscapeCode(code string) []byte {
	return pbLen(nil, 1, []byte(code))
}

// TestGardenLandscapeList: the list holds one MyGardenItem per owned landscape (default + bought)
// plus all 15 starter Garden decor items (and any bought decor). seq is the numeric item id and
// itemCode the GU* code.
func TestGardenLandscapeList(t *testing.T) {
	landscapeAccount(t, "9701", nil)
	logger := quietLogger()
	msg := gardenLandscapeReply(4, 9701, 9701, nil, &gardenLandscape{}, logger)
	list := pbFieldsOf(t, msg.body)
	if msg.id != 5 || list.vars[1] != 0 || len(list.msgs[2]) != 16 {
		t.Fatalf("list = id %d vars %v items %d, want 16 (1 default landscape + 15 starter decor)", msg.id, list.vars, len(list.msgs[2]))
	}
	item := pbFieldsOf(t, list.msgs[2][0])
	if item.vars[1] != 428400003 || string(item.msgs[3][0]) != "GULS00003" || item.vars[4] != 1 {
		t.Fatalf("default item = %v %q", item.vars, item.msgs[3])
	}

	landscapeAccount(t, "9702", []string{"GULS0255R"})
	list = pbFieldsOf(t, gardenLandscapeReply(4, 9702, 9702, nil, &gardenLandscape{}, logger).body)
	if len(list.msgs[2]) != 17 {
		t.Fatalf("items with a bought landscape = %d, want 17", len(list.msgs[2]))
	}
	bought := pbFieldsOf(t, list.msgs[2][1])
	if bought.vars[1] != 428499999 || string(bought.msgs[3][0]) != "GULS0255R" {
		t.Fatalf("bought item = %v %q", bought.vars, bought.msgs[3])
	}
}

// TestGardenLandscapeChangeFlow: an unowned preview is refused, a change without a preview is refused,
// a preview of an owned landscape names its map and spots, and the change makes that map the Garden's
// (saved, so the next room enter shows it). The preview is used once.
func TestGardenLandscapeChangeFlow(t *testing.T) {
	landscapeAccount(t, "9702", []string{"GULS0255R"})
	logger := quietLogger()
	st := &gardenLandscape{}

	refused := func(msg gardenMsg, id uint16) {
		t.Helper()
		body := pbFieldsOf(t, msg.body)
		if msg.id != id || body.vars[1] != gatherRefused || len(body.msgs[2]) != 0 || len(body.msgs[3]) != 0 {
			t.Fatalf("reply %d = %v, want result %d only", msg.id, body.vars, gatherRefused)
		}
	}
	refused(gardenLandscapeReply(6, 9702, 9702, landscapeCode("GULS0005U"), st, logger), 7)
	refused(gardenLandscapeReply(5, 9702, 9702, nil, st, logger), 6)

	preview := pbFieldsOf(t, gardenLandscapeReply(6, 9702, 9702, landscapeCode("GULS0255R"), st, logger).body)
	if preview.vars[1] != 0 || string(preview.msgs[2][0]) != "1908231804" || len(preview.msgs[3][0]) == 0 {
		t.Fatalf("preview = %v map %q spots %d", preview.vars, preview.msgs[2], len(preview.msgs[3]))
	}
	if economy.GardenMap("9702") != economy.DefaultGardenMap() {
		t.Fatalf("a preview changed the map to %s", economy.GardenMap("9702"))
	}

	change := pbFieldsOf(t, gardenLandscapeReply(5, 9702, 9702, nil, st, logger).body)
	if change.vars[1] != 0 || string(change.msgs[3][0]) != "1908231804" || change.vars[4] != 0 {
		t.Fatalf("change = %v map %q", change.vars, change.msgs[3])
	}
	if economy.GardenMap("9702") != "1908231804" {
		t.Fatalf("Garden map after the change = %s", economy.GardenMap("9702"))
	}
	store.AccountsMu.Lock()
	store.AccountsMu.Unlock()
	if err := store.ReloadAccounts(); err != nil || economy.GardenMap("9702") != "1908231804" {
		t.Fatalf("saved map after reload: %v, %s", err, economy.GardenMap("9702"))
	}
	refused(gardenLandscapeReply(5, 9702, 9702, nil, st, logger), 6) // the preview was used up
}

// TestGardenLandscapeOnlyTheOwnerChanges: a Garden's owner is the only one who can change it, and a
// failed preview leaves no map for a later change to apply.
func TestGardenLandscapeOnlyTheOwnerChanges(t *testing.T) {
	landscapeAccount(t, "9703", []string{"GULS0255R"})
	logger := quietLogger()
	st := &gardenLandscape{}
	gardenLandscapeReply(6, 9703, 9703, landscapeCode("GULS0255R"), st, logger)
	if msg := gardenLandscapeReply(5, 9703, 9704, nil, st, logger); pbFieldsOf(t, msg.body).vars[1] != gatherRefused {
		t.Fatal("a change in someone else's Garden was accepted")
	}
	if economy.GardenMap("9703") != economy.DefaultGardenMap() {
		t.Fatalf("map changed by a visitor: %s", economy.GardenMap("9703"))
	}
	gardenLandscapeReply(6, 9703, 9703, landscapeCode("GULS0255R"), st, logger)
	gardenLandscapeReply(6, 9703, 9703, landscapeCode("GULS0005U"), st, logger) // unowned: clears the preview
	if msg := gardenLandscapeReply(5, 9703, 9703, nil, st, logger); pbFieldsOf(t, msg.body).vars[1] != gatherRefused {
		t.Fatal("a change after a failed preview was accepted")
	}
}

// TestGardenLandscapeMessages: the editor's requests are 4, 5 and 6 and no other GARDEN request.
func TestGardenLandscapeMessages(t *testing.T) {
	for msgid := uint16(0); msgid < 50; msgid++ {
		want := msgid == 4 || msgid == 5 || msgid == 6
		if got := gardenLandscapeMsg(msgid); got != want {
			t.Errorf("gardenLandscapeMsg(%d) = %v", msgid, got)
		}
	}
}

// TestGardenEditDecorSeqListSave verifies the full Edit Garden flow: ch 5 seqList carries
// ChangeSeqInfo {beforeSeq, afterSeq} for decor + landscape changes, applies them atomically,
// returns the updated NPC list with f8 item_seq matching MyGardenItem.seq, and refuses unowned items.
func TestGardenEditDecorSeqListSave(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"ed-9711": {
			AccessToken: "ed-9711", SessionKey: "sk", Aid: "9711", Name: "Owner",
			Landscapes:  []string{"GULS0255R"},
			GardenItems: []string{"GUHO0000A", "GUMG0000A", "GUEF0000B", "GUBP0000L"},
		},
	})
	testutil.SetLab(t, "9711", false)
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID = 9999
	store.AccountsMu.Unlock()

	logger := quietLogger()
	seqPair := func(before, after uint64) []byte {
		return pbLen(nil, 1, pbVar(pbVar(nil, 1, before), 2, after))
	}
	// Unowned decor item in seqList is refused.
	badReq := append(seqPair(428300005, 428300010), seqPair(429900004, 429900099)...)
	if msg := gardenLandscapeReply(5, 9711, 9711, badReq, &gardenLandscape{}, logger); pbFieldsOf(t, msg.body).vars[1] != gatherRefused {
		t.Fatal("unowned decor item in seqList was accepted")
	}

	// Valid multi-item save: House, Gramophone, Weather, Mood, and Landscape together.
	var req []byte
	req = append(req, seqPair(428300005, 428300010)...) // GUHO0000A
	req = append(req, seqPair(429900004, 429900010)...) // GUMG0000A
	req = append(req, seqPair(428200004, 428200011)...) // GUEF0000B
	req = append(req, seqPair(429300005, 429300021)...) // GUBP0000L
	req = append(req, seqPair(428400003, 428499999)...) // GULS0255R -> 1908231804

	res := pbFieldsOf(t, gardenLandscapeReply(5, 9711, 9711, req, &gardenLandscape{}, logger).body)
	if res.vars[1] != 0 || string(res.msgs[3][0]) != "1908231804" {
		t.Fatalf("save reply = %v map %q", res.vars, res.msgs[3])
	}
	// Verify returned NPC list (and what a visitor gets on room enter) carries the equipped codes and f8 item_seq.
	gotHost := map[uint64]string{}
	gotSeq := map[uint64]uint64{}
	for _, enum := range pbFieldsOf(t, gardenSpotList("9711", "1908231804")).msgs[1] {
		npc := pbFieldsOf(t, pbFieldsOf(t, enum).msgs[3][0])
		app := pbFieldsOf(t, npc.msgs[2][0])
		idx := pbFieldsOf(t, app.msgs[1][0]).vars[1]
		gotHost[idx] = string(app.msgs[5][0])
		gotSeq[idx] = npc.vars[8]
	}
	want := map[uint64]struct {
		code string
		seq  uint64
	}{
		0x3020001: {"GUHO0000A", 428300010},
		0x3020010: {"GUMG0000A", 429900010},
		0x3020011: {"GUEF0000B", 428200011},
		0x3020012: {"GUBP0000L", 429300021},
	}
	for idx, w := range want {
		if gotHost[idx] != w.code || gotSeq[idx] != w.seq {
			t.Errorf("npc %#x = (%q, seq %d), want (%q, seq %d)", idx, gotHost[idx], gotSeq[idx], w.code, w.seq)
		}
	}
}

// TestGardenLandscapeListPrice: field 9 is the table price of a bought item and absent for a free one; seq,
// category, itemCode and using keep their numbers.
func TestGardenLandscapeListPrice(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{"lp-9721": {AccessToken: "lp-9721", SessionKey: "sk", Aid: "9721", Name: "Price", Landscapes: []string{"GULS0255R"}, GardenItems: []string{"GUHO0000A"}}})
	testutil.SetLab(t, "9721", false)
	testutil.UseDatabase(t)
	list := pbFieldsOf(t, gardenLandscapeReply(4, 9721, 9721, nil, &gardenLandscape{}, quietLogger()).body)
	if len(list.msgs[2]) != 18 {
		t.Fatalf("list = %d items, want 18 (2 landscapes + 16 decor)", len(list.msgs[2]))
	}
	want := map[string]struct {
		seq   uint64
		cat   string
		using bool
		price uint64
	}{
		"GULS00003": {428400003, "LS", true, 0},
		"GULS0255R": {428499999, "LS", false, 30},
		"GUHO00005": {428300005, "HO", true, 0},
		"GUHO0000A": {428300010, "HO", false, 30},
	}
	for _, raw := range list.msgs[2] {
		item := pbFieldsOf(t, raw)
		code := string(item.msgs[3][0])
		w, ok := want[code]
		if !ok {
			continue
		}
		delete(want, code)
		if item.vars[1] != w.seq || string(item.msgs[2][0]) != w.cat || (item.vars[4] == 1) != w.using {
			t.Errorf("%s = seq %d category %q vars %v, want seq %d category %q using %v", code, item.vars[1], item.msgs[2][0], item.vars, w.seq, w.cat, w.using)
		}
		if price, priced := item.vars[9]; priced != (w.price > 0) || price != w.price {
			t.Errorf("%s price field = %d (present %v), want %d", code, price, priced, w.price)
		}
	}
	if len(want) != 0 {
		t.Fatalf("items not listed: %v", want)
	}
}
