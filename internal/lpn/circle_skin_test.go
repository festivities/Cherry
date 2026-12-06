package lpn

import (
	"slices"
	"testing"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestCircleSkinShopBuyApplyAndRespawnOverTheWire exercises the full Circle Skin Shop protocol over agent 8:
// shop list (26->38), member purchase with Gems (27->39 + sc 48 point refresh push), duplicate/stale/foreign refusals,
// inventory list (24->36), leader-only apply (25->37 + sc 2 respawn push to every player in the room), seamless
// re-relay onto the new map's spawn without duplicating avatars, and fresh entry into the switched room.
func TestCircleSkinShopBuyApplyAndRespawnOverTheWire(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"t-1101": {AccessToken: "t-1101", SessionKey: "sk", Aid: "1101", Name: "Leader", Gender: "FEMALE", Gems: 10000},
		"t-1102": {AccessToken: "t-1102", SessionKey: "sk", Aid: "1102", Name: "Vice", Gender: "MALE", Gems: 10000},
		"t-1103": {AccessToken: "t-1103", SessionKey: "sk", Aid: "1103", Name: "Member", Gender: "FEMALE", Gems: 12000},
		"t-1104": {AccessToken: "t-1104", SessionKey: "sk", Aid: "1104", Name: "Latecomer", Gender: "FEMALE", Gems: 5000},
	})
	store.ResetCircles()
	testutil.UseDatabase(t)
	t.Cleanup(store.ResetCircles)

	oldNow := economy.NowFunc
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	economy.NowFunc = func() time.Time { return now }
	t.Cleanup(func() { economy.NowFunc = oldNow })

	cid := economy.CherryCircleFirst + 1
	store.CirclesMu.Lock()
	store.CircleState = store.CircleBook{NextID: cid, Circles: []store.Circle{{
		ID: cid, Code: "000001", Name: "Skins", JoinType: "OPEN", Created: now.UnixMilli(), Modified: now.UnixMilli(),
		Members: []store.CircleMember{
			{Aid: "1101", Role: "leader", Joined: now.UnixMilli()},
			{Aid: "1102", Role: "vice", Joined: now.UnixMilli()},
			{Aid: "1103", Role: "member", Joined: now.UnixMilli()},
			{Aid: "1104", Role: "member", Joined: now.UnixMilli()},
		},
	}}}
	store.CirclesMu.Unlock()

	rooms, chats := cirRegistry()
	leader := newCirClient(t, rooms, chats, 1101, 61)
	member := newCirClient(t, rooms, chats, 1103, 62)

	leader.joined()
	member.joined()
	leader.expectID(circleRcAddUser) // member joined

	// 1. Shop list (26 -> 38): 11 purchasable skins, none owned yet, DiscntPrice == ItemPrice, CpId == CircleCpID.
	member.send(circleCsSkinShop, nil)
	shopBody := member.expectID(circleRcSkinShop)
	if cirVar(shopBody, 1) != 0 {
		t.Fatalf("shop list result = %d, want 0", cirVar(shopBody, 1))
	}
	shopItems := cirList(shopBody, 2)
	if len(shopItems) != 11 {
		t.Fatalf("shop items = %d, want 11", len(shopItems))
	}
	var sawSchool bool
	for _, item := range shopItems {
		if string(cirBytes(item, 8)) != economy.CircleCpID {
			t.Fatalf("item %s cpId = %q, want %q", cirBytes(item, 1), cirBytes(item, 8), economy.CircleCpID)
		}
		if string(cirBytes(item, 10)) != "GEM" {
			t.Fatalf("item %s coinUnit = %q, want GEM", cirBytes(item, 1), cirBytes(item, 10))
		}
		if cirVar(item, 11) != cirVar(item, 12) || cirVar(item, 11) == 0 {
			t.Fatalf("item %s price=%d discnt=%d", cirBytes(item, 1), cirVar(item, 11), cirVar(item, 12))
		}
		if cirVar(item, 16) != 0 {
			t.Fatalf("item %s already owned before buy", cirBytes(item, 1))
		}
		if string(cirBytes(item, 1)) == "circle_skin_school" {
			sawSchool = true
			if cirVar(item, 5) != 1 || cirVar(item, 11) != 5000 {
				t.Fatalf("school item size=%d price=%d", cirVar(item, 5), cirVar(item, 11))
			}
		}
	}
	if !sawSchool {
		t.Fatal("circle_skin_school missing from shop list")
	}

	// 2. Regular member buys circle_skin_school (27 -> 39 + sc 48 point refresh to both players in the room).
	buyReq := func(code, unit string, price uint64, cp string) []byte {
		b := pbLen(nil, 1, []byte(code))
		b = pbLen(b, 2, []byte(unit))
		b = pbVar(b, 3, price)
		return pbLen(b, 4, []byte(cp))
	}
	member.send(circleCsSkinBuy, buyReq("circle_skin_school", "GEM", 5000, economy.CircleCpID))
	buyRes := member.expectID(circleRcSkinBuy)
	if cirVar(buyRes, 1) != 0 || cirVar(buyRes, 2) != 7000 || string(cirBytes(buyRes, 3)) != "GEM" || cirVar(buyRes, 4) != 50 {
		t.Fatalf("buy res = result=%d bal=%d unit=%q gain=%d", cirVar(buyRes, 1), cirVar(buyRes, 2), cirBytes(buyRes, 3), cirVar(buyRes, 4))
	}
	for _, c := range []*cirClient{leader, member} {
		pt := cirBytes(c.expectID(circleRcPointRefresh), 1)
		if cirVar(pt, 5) != 50 {
			t.Fatalf("aid %d point refresh CurrentCirclePoint = %d, want 50", c.aid, cirVar(pt, 5))
		}
	}

	// 3. Duplicate buy -> 524290, stale price -> 524295, foreign cpId -> circleRefused.
	leader.send(circleCsSkinBuy, buyReq("circle_skin_school", "GEM", 5000, economy.CircleCpID))
	leader.expect(circleRcSkinBuy, pbVar(nil, 1, economy.CircleSkinErrAlreadyOwned))
	leader.send(circleCsSkinBuy, buyReq("circle_skin_mazeland", "GEM", 9999, economy.CircleCpID))
	leader.expect(circleRcSkinBuy, pbVar(nil, 1, economy.CircleSkinErrUpdated))
	leader.send(circleCsSkinBuy, buyReq("circle_skin_mazeland", "GEM", 10000, "cp-real"))
	leader.expect(circleRcSkinBuy, pbVar(nil, 1, circleRefused))

	// 4. Inventory list (24 -> 36) returns default (in use) + school (owned, not in use).
	member.send(circleCsSkinInven, nil)
	invBody := member.expectID(circleRcSkinInven)
	invRows := cirList(invBody, 2)
	if cirVar(invBody, 1) != 0 || len(invRows) != 2 {
		t.Fatalf("inven result=%d len=%d, want 0 and 2", cirVar(invBody, 1), len(invRows))
	}
	if string(cirBytes(invRows[0], 1)) != "circle_skin_default" || cirVar(invRows[0], 2) != 1 {
		t.Fatalf("inven[0] = code=%s status=%d", cirBytes(invRows[0], 1), cirVar(invRows[0], 2))
	}
	if string(cirBytes(invRows[1], 1)) != "circle_skin_school" || cirVar(invRows[1], 2) != 0 {
		t.Fatalf("inven[1] = code=%s status=%d", cirBytes(invRows[1], 1), cirVar(invRows[1], 2))
	}

	// 5. Regular member cannot apply (25 -> 37 refused, no respawn push).
	member.send(circleCsSkinChange, pbLen(nil, 1, []byte("circle_skin_school")))
	member.expect(circleRcSkinChange, pbVar(nil, 1, circleRefused))
	leader.none()
	member.none()

	// 6. Leader applies circle_skin_school (25 -> 37 ok + sc 2 respawn push to both leader and member).
	leader.send(circleCsSkinChange, pbLen(nil, 1, []byte("circle_skin_school")))
	leader.expect(circleRcSkinChange, pbVar(nil, 1, 0))
	for _, c := range []*cirClient{leader, member} {
		push := c.expectID(circleRcRoomRespawn)
		if string(cirBytes(push, 3)) != "1804191452" {
			t.Fatalf("aid %d respawn map = %q, want 1804191452", c.aid, cirBytes(push, 3))
		}
		skin := cirBytes(push, 4)
		if string(cirBytes(skin, 1)) != "circle_skin_school" || cirVar(skin, 2) != 1 {
			t.Fatalf("aid %d respawn skin = code=%s status=%d", c.aid, cirBytes(skin, 1), cirVar(skin, 2))
		}
	}

	// 7. Both clients re-send cs_room_relaystart_req on the same connection after reloading the new map.
	// Neither avatar is duplicated and both land on Classroom's AVATAR_START (26, 14) in 40x40.
	wantX, wantY := tilePx(40, Tile{X: 26, Y: 14})
	for _, c := range []*cirClient{leader, member} {
		c.send(circleCsRelayStart, pbLen(nil, 1, []byte("1804191452")))
		rel := c.expectID(circleRcRelayStart)
		c.expectID(circleRcPointRefresh)
		roster := cirList(rel, 2)
		if len(roster) != 2 {
			t.Fatalf("aid %d re-relay roster = %d players, want 2 (no duplicates)", c.aid, len(roster))
		}
		var aids []uint64
		for _, raw := range roster {
			p := cirPlayerInfo(raw)
			aids = append(aids, p.aid)
			if p.x != wantX || p.y != wantY {
				t.Fatalf("aid %d saw player %d at (%d,%d), want (%d,%d)", c.aid, p.aid, p.x, p.y, wantX, wantY)
			}
		}
		if aids[0] != c.aid || !slices.Contains(aids, 1101) || !slices.Contains(aids, 1103) {
			t.Fatalf("aid %d re-relay roster aids = %v", c.aid, aids)
		}
	}
	leader.none()
	member.none()

	// 8. A newcomer entering the circle gets the active skin's map and SkinInfo directly in sc_room_enter_res.
	late := newCirClient(t, rooms, chats, 1104, 63)
	late.login()
	enterBody := late.enter()
	if cirVar(enterBody, 1) != circleEnterResult || string(cirBytes(enterBody, 4)) != "1804191452" {
		t.Fatalf("latecomer enter = result=%d map=%q, want 1804191452", cirVar(enterBody, 1), cirBytes(enterBody, 4))
	}
	if skin := cirBytes(enterBody, 7); string(cirBytes(skin, 1)) != "circle_skin_school" || cirVar(skin, 2) != 1 {
		t.Fatalf("latecomer enter skin = code=%s status=%d", cirBytes(skin, 1), cirVar(skin, 2))
	}
}
