package lpn

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

func footprintAccounts(t *testing.T) {
	t.Helper()
	testutil.InstallAccounts(t, map[string]*store.Account{
		"fo": {AccessToken: "fo", SessionKey: "sk", Aid: "9741", Name: "Owner", GardenStats: store.GardenStats{
			Visits: []store.GardenFootprint{{Aid: "9799", Time: 100, Msg: 12035, New: true}}, // an avatar since deleted
		}},
		"f1": {AccessToken: "f1", SessionKey: "sk", Aid: "9742", Name: "Ann", ProfileImage: store.ProfileImage{Image: "lineplay/pr/ann.jpg"}},
		"f2": {AccessToken: "f2", SessionKey: "sk", Aid: "9743", Name: "Bob"},
	})
}

// TestGardenFootprintReply: a visitor's first tap leaves a footprint (result 0, bubble off), a second the same day gets
// 200707 with the next game day as the reset time, a request for another Garden is refused, and the owner's tap returns
// the visitor list newest first with the unseen dots, skipping deleted avatars, once.
func TestGardenFootprintReply(t *testing.T) {
	footprintAccounts(t)
	now := time.Date(2026, time.November, 29, 3, 0, 0, 0, time.UTC)
	reset := uint64(economy.FootprintResetUnix(now))

	icon := pbFieldsOf(t, footprintIconInfo(9741, 9742, now))
	if icon.vars[1] != 1 || icon.vars[2] != 0 || icon.vars[4] != reset || len(icon.msgs[3]) != 0 {
		t.Fatalf("visitor bubble before = %v %v", icon.vars, icon.msgs)
	}

	if v := pbFieldsOf(t, footprintIconInfo(1145205883351836906, 9742, now)).vars[1]; v != 0 {
		t.Fatalf("bubble in a Garden with no avatar = %d, want hidden", v)
	}
	if body, left := gardenFootprintReply(9742, 9741, pbVar(nil, 1, 9999), now, quietLogger()); left || pbFieldsOf(t, body).vars[1] != footprintRefusedResult {
		t.Fatalf("other Garden = %v %v", pbFieldsOf(t, body).vars, left)
	}
	body, left := gardenFootprintReply(9742, 9741, pbVar(nil, 1, 9741), now, quietLogger())
	res := pbFieldsOf(t, body)
	if !left || res.vars[1] != 0 || len(res.msgs[2]) != 1 || len(res.msgs[3]) != 0 {
		t.Fatalf("first footprint = %v %v %v", res.vars, res.msgs, left)
	}
	if info := pbFieldsOf(t, res.msgs[2][0]); info.vars[1] != 0 || info.vars[4] != reset {
		t.Fatalf("bubble after the footprint = %v", info.vars)
	}
	body, left = gardenFootprintReply(9742, 9741, pbVar(nil, 1, 9741), now.Add(time.Hour), quietLogger())
	if res = pbFieldsOf(t, body); left || res.vars[1] != footprintAlreadyResult || pbFieldsOf(t, res.msgs[2][0]).vars[4] != reset {
		t.Fatalf("second footprint = %v", res.vars)
	}
	if _, left = gardenFootprintReply(9743, 9741, pbVar(nil, 1, 9741), now.Add(2*time.Hour), quietLogger()); !left {
		t.Fatal("Bob's footprint was not left")
	}

	// The owner's bubble: three unseen (one from a deleted avatar), the newest visitor's picture.
	icon = pbFieldsOf(t, footprintIconInfo(9741, 9741, now))
	if icon.vars[1] != 1 || icon.vars[2] != 3 || len(icon.msgs[3]) != 1 || pbFieldsOf(t, icon.msgs[3][0]).vars[1] != 9743 {
		t.Fatalf("owner bubble = %v", icon.vars)
	}

	listAt := now.Add(3 * time.Hour)
	body, left = gardenFootprintReply(9741, 9741, pbVar(nil, 1, 9741), listAt, quietLogger())
	res = pbFieldsOf(t, body)
	if left || res.vars[1] != 0 || len(res.msgs[3]) != 2 {
		t.Fatalf("owner list = %v rows %d", res.vars, len(res.msgs[3]))
	}
	bob, ann := pbFieldsOf(t, res.msgs[3][0]), pbFieldsOf(t, res.msgs[3][1])
	if bob.vars[1] != 1 || bob.vars[3] != 3600 || bob.vars[4] < 12035 || bob.vars[4] > 12037 {
		t.Fatalf("Bob's row = %v", bob.vars)
	}
	annProfile := pbFieldsOf(t, ann.msgs[2][0])
	if annProfile.vars[1] != 9742 || string(annProfile.msgs[2][0]) != "Ann" || string(annProfile.msgs[4][0]) != "lineplay/pr/ann.jpg" ||
		string(annProfile.msgs[6][0]) != "lineplay/pr/ann.jpg" || ann.vars[3] != 10800 {
		t.Fatalf("Ann's row = %v %v", ann.vars, annProfile)
	}
	body, _ = gardenFootprintReply(9741, 9741, pbVar(nil, 1, 9741), now, quietLogger())
	if rows := pbFieldsOf(t, body).msgs[3]; len(rows) != 2 || pbFieldsOf(t, rows[0]).vars[1] != 0 || pbFieldsOf(t, rows[1]).vars[1] != 0 {
		t.Fatal("rows still marked unseen after opening the list")
	}
	if icon = pbFieldsOf(t, footprintIconInfo(9741, 9741, now)); icon.vars[1] != 0 || icon.vars[2] != 0 {
		t.Fatalf("owner bubble after opening = %v", icon.vars)
	}
	if snap, _ := store.AccountByAvatarID("9741"); snap.GardenStats.Footprints != 2 {
		t.Fatalf("footprintCount = %d, want 2", snap.GardenStats.Footprints)
	}
}

// readGardenFrame reads one GARDEN frame the way the client does and returns its msgid and body.
func readGardenFrame(t *testing.T, c net.Conn) (uint16, []byte) {
	t.Helper()
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(c, hdr); err != nil {
		t.Error(err)
		return 0, nil
	}
	frame := make([]byte, binary.BigEndian.Uint32(hdr))
	if _, err := io.ReadFull(c, frame); err != nil {
		t.Error(err)
		return 0, nil
	}
	return binary.BigEndian.Uint16(frame[10:12]), frame[12:]
}

// TestGardenFootprintHandlePushesOwner: a new footprint answers the visitor (42) and updates the bubble of an owner who
// is in their own Garden (43, one unseen footprint with the visitor's profile).
func TestGardenFootprintHandlePushesOwner(t *testing.T) {
	footprintAccounts(t)
	vc, vp := net.Pipe()
	oc, op := net.Pipe()
	defer vc.Close()
	defer vp.Close()
	defer oc.Close()
	defer op.Close()
	gardensMu.Lock()
	gardenByAid[9741] = &gardenViewer{aid: 9741, owner: 9741, conn: &lockedConn{Conn: oc}, b1: 0x48}
	gardensMu.Unlock()
	t.Cleanup(func() {
		gardensMu.Lock()
		delete(gardenByAid, 9741)
		gardensMu.Unlock()
	})
	type frame struct {
		id   uint16
		body []byte
	}
	visitor, owner := make(chan []frame, 1), make(chan frame, 1)
	go func() {
		var got []frame
		for range 3 {
			id, b := readGardenFrame(t, vp)
			got = append(got, frame{id, b})
		}
		visitor <- got
	}()
	go func() { id, b := readGardenFrame(t, op); owner <- frame{id, b} }()

	req := append([]byte{'G', 0x48, 1, 2, 3, 4, 5, 6, 7, 8, 0, gardenFootprintReq}, pbVar(nil, 1, 9741)...)
	if err := gardenFootprintHandle(&lockedConn{Conn: vc}, req, 9742, 9741, quietLogger()); err != nil {
		t.Fatal(err)
	}
	vFrames := <-visitor
	if vFrames[0].id != gardenFootprintRes || pbFieldsOf(t, vFrames[0].body).vars[1] != 0 {
		t.Fatalf("visitor reply %d %v", vFrames[0].id, pbFieldsOf(t, vFrames[0].body).vars)
	}
	if vFrames[1].id != 50 || pbFieldsOf(t, vFrames[1].body).vars[1] != 9006 {
		t.Fatalf("visitor quest push = id %d fields %v, want 50 / quest 9006", vFrames[1].id, pbFieldsOf(t, vFrames[1].body).vars)
	}
	if vFrames[2].id != 28 {
		t.Fatalf("visitor money-sync push = id %d, want 28", vFrames[2].id)
	}
	o := <-owner
	if o.id != gardenFootprintIconPush {
		t.Fatalf("owner push msgid = %d", o.id)
	}
	info := pbFieldsOf(t, pbFieldsOf(t, o.body).msgs[1][0])
	if info.vars[1] != 1 || info.vars[2] != 2 || pbFieldsOf(t, info.msgs[3][0]).vars[1] != 9742 {
		t.Fatalf("owner bubble push = %v", info.vars)
	}
}

// TestGardenDecorNpcs: all 15 starter Garden NPCs go out on every map with their original host items,
// client npc_index, and non-zero item_seq (f8) matching each item's numeric id.
func TestGardenDecorNpcs(t *testing.T) {
	want := map[uint64]string{
		0x3020001: "GUHO00005", 0x3020002: "GUMB00001", 0x3020003: "GUSS00002", 0x3020004: "GUGH00001",
		0x3020006: "GUBH00002", 0x3020007: "GUCI00002", 0x3020008: "GUFC00002", 0x3020009: "GUEV00002",
		0x302000A: "GUFS00002", 0x302000B: "GUET00001", 0x302000C: "GUOR00004", 0x302000D: "GUBL00001",
		0x3020010: "GUMG00004", 0x3020011: "GUEF00004", 0x3020012: "GUBP00005",
	}
	list := pbFieldsOf(t, gardenSpotList("0", noFishMap))
	got := map[uint64]string{}
	for _, enum := range list.msgs[1] {
		npc := pbFieldsOf(t, pbFieldsOf(t, enum).msgs[3][0])
		app := pbFieldsOf(t, npc.msgs[2][0])
		npcApp := pbFieldsOf(t, app.msgs[1][0])
		idx := npcApp.vars[1]
		got[idx] = string(app.msgs[5][0])
		if npcApp.vars[5] != 3 {
			t.Fatalf("npc_index %#x direction (NpcAppearance f5) = %d, want 3", idx, npcApp.vars[5])
		}
		if npc.vars[8] == 0 {
			t.Fatalf("npc_index %#x missing item_seq (f8)", idx)
		}
	}
	for idx, host := range want {
		if got[idx] != host {
			t.Fatalf("npc_index %#x host = %q, want %q", idx, got[idx], host)
		}
	}
}
