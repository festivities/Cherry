package lpn

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"testing"
	"time"

	"cherry/internal/assets"
	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// Strict shapes of the circle messages this file reads (lpCheck: unknown fields and wrong wire types fail). req marks
// the fields a success reply always carries; a refusal carries only the result, so the reply-level tables leave the
// rest optional. Field numbers are appendix A and C of circle-spec.md.
var (
	cirItem       = lpMsg{1: {wire: 0, req: true}}
	cirAvatar     = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, req: true}, 3: {wire: 0}, 9: {wire: 2}, 14: {wire: 2, rep: true, msg: cirItem}}
	cirMove       = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0, req: true}, 3: {wire: 0, req: true}, 4: {wire: 0, req: true}, 5: {wire: 0, req: true}, 6: {wire: 0, req: true}}
	cirPlayer     = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, req: true, msg: cirAvatar}, 3: {wire: 2, req: true, msg: cirMove}, 7: {wire: 0, req: true}}
	cirMemberInfo = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2}, 3: {wire: 2}, 5: {wire: 0, req: true}, 7: {wire: 2}, 8: {wire: 0}}
	cirChatInfo   = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2}, 3: {wire: 0, req: true}, 4: {wire: 0}, 5: {wire: 2, req: true}, 6: {wire: 0}}
	cirResult     = lpMsg{1: {wire: 0, req: true}}
	cirLogin      = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0}}
	cirSkinInven  = lpMsg{1: {wire: 2, req: true}, 2: {wire: 0}, 3: {wire: 2}, 4: {wire: 2}, 5: {wire: 2}, 6: {wire: 0}, 7: {wire: 2}, 8: {wire: 2}, 9: {wire: 2}}
	cirSkinShop   = lpMsg{1: {wire: 2, req: true}, 2: {wire: 2}, 3: {wire: 2}, 4: {wire: 2}, 5: {wire: 0}, 6: {wire: 2}, 7: {wire: 2}, 8: {wire: 2}, 9: {wire: 0}, 10: {wire: 2}, 11: {wire: 0}, 12: {wire: 0}, 13: {wire: 0}, 14: {wire: 2}, 15: {wire: 2}, 16: {wire: 0}, 17: {wire: 2}, 18: {wire: 2}}
	cirEnter      = lpMsg{1: {wire: 0, req: true}, 3: {wire: 0}, 4: {wire: 2}, 5: {wire: 0}, 6: {wire: 2, rep: true, msg: cirMemberInfo}, 7: {wire: 2, msg: cirSkinInven}}
	cirRespawn    = lpMsg{2: {wire: 0, req: true}, 3: {wire: 2, req: true}, 4: {wire: 2, msg: cirSkinInven}}
	cirSkinInvRes = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirSkinInven}}
	cirSkinShpRes = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirSkinShop}}
	cirSkinBuyRes = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0}, 3: {wire: 2}, 4: {wire: 0}}
	cirButton     = lpMsg{3: {wire: 2, req: true}, 6: {wire: 2, req: true}, 7: {wire: 2, req: true}}
	cirRelay      = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirPlayer}, 6: {wire: 2, rep: true, msg: cirButton}, 7: {wire: 2, msg: cirPoint}}
	cirAdd        = lpMsg{1: {wire: 2, req: true, msg: cirPlayer}}
	cirDel        = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0}}
	cirMoveAll    = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, req: true, msg: cirMove}}
	cirActionAll  = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, req: true}}
	cirChat       = lpMsg{1: {wire: 2, req: true, msg: cirChatInfo}}
	cirOldChat    = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirChatInfo}}
	cirMemberList = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirMemberInfo}, 3: {wire: 0}, 4: {wire: 0}, 5: {wire: 0}}
	cirChanged    = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirMemberInfo}}
	cirFire       = lpMsg{1: {wire: 0, req: true}, 3: {wire: 0, rep: true}}
	cirMemDelete  = lpMsg{1: {wire: 0, rep: true}}
	cirMemChange  = lpMsg{1: {wire: 2, rep: true, msg: cirMemberInfo}, 2: {wire: 0, req: true}, 3: {wire: 0, req: true}, 4: {wire: 0, req: true}}
	cirBuff       = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0, req: true}, 3: {wire: 0, req: true}}
	cirMemAdd     = lpMsg{1: {wire: 2, req: true, msg: cirMemberInfo}}
	cirPoint      = lpMsg{1: {wire: 0}, 2: {wire: 0}, 3: {wire: 0}, 4: {wire: 0}, 5: {wire: 0}, 6: {wire: 0}, 7: {wire: 0}, 8: {wire: 0}, 9: {wire: 0}}
	cirRefresh    = lpMsg{1: {wire: 2, req: true, msg: cirPoint}}
	cirRewardRow  = lpMsg{1: {wire: 0}, 2: {wire: 2}, 3: {wire: 2}, 4: {wire: 0}, 5: {wire: 2}, 6: {wire: 2}, 7: {wire: 2}, 8: {wire: 0}, 9: {wire: 0}}
	cirReward     = lpMsg{1: {wire: 0}, 2: {wire: 2, rep: true, msg: cirRewardRow}, 3: {wire: 2}, 4: {wire: 2}, 5: {wire: 2}}
	cirPointRwd   = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, msg: cirReward}, 3: {wire: 2, msg: cirPoint}}
	cirUpgRow     = lpMsg{1: {wire: 2}, 2: {wire: 2}, 3: {wire: 2}, 4: {wire: 0}, 5: {wire: 0}, 6: {wire: 0}, 7: {wire: 2}, 8: {wire: 0}, 9: {wire: 0}, 10: {wire: 2}, 11: {wire: 2}, 12: {wire: 0}, 13: {wire: 2}, 14: {wire: 0}}
	cirUpgShop    = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, msg: cirUpgRow}}
	cirUpgBuy     = lpMsg{1: {wire: 0, req: true}, 2: {wire: 0}, 3: {wire: 2}}
	cirQuestSub   = lpMsg{1: {wire: 0}, 2: {wire: 0}, 3: {wire: 0}, 4: {wire: 2}, 5: {wire: 0}, 6: {wire: 2}, 7: {wire: 2}, 8: {wire: 0}}
	cirQuestRwd   = lpMsg{1: {wire: 2}, 2: {wire: 0}, 3: {wire: 2}, 4: {wire: 2}, 5: {wire: 2}, 6: {wire: 0}, 7: {wire: 2}, 8: {wire: 0}, 9: {wire: 0}, 10: {wire: 2}}
	cirQuest      = lpMsg{1: {wire: 0}, 2: {wire: 0}, 3: {wire: 2, rep: true, msg: cirQuestSub}, 4: {wire: 2, rep: true, msg: cirQuestRwd}, 5: {wire: 0}}
	cirQuestList  = lpMsg{1: {wire: 0, req: true}, 2: {wire: 2, rep: true, msg: cirQuest}}
)

// cirShapes maps each inbound msgid this file reads to its strict shape. The exit reply is empty and is checked by its test.
var cirShapes = map[uint16]lpMsg{
	circleRcLogin: cirLogin, circleRcRoomEnter: cirEnter, circleRcRoomRespawn: cirRespawn, circleRcRelayStart: cirRelay, circleRcAddUser: cirAdd,
	circleRcDelUser: cirDel, circleRcPlayerMove: cirMoveAll, circleRcPlayerAction: cirActionAll, circleRcChat: cirChat,
	circleRcOldChat: cirOldChat, circleRcNoticeClose: cirResult, circleRcMemberList: cirMemberList,
	circleRcAuthority: cirChanged, circleRcMasterChange: cirChanged, circleRcFire: cirFire,
	circleRcMemberDelete: cirMemDelete, circleRcMemberChange: cirMemChange, circleRcSkinInven: cirSkinInvRes,
	circleRcSkinChange: cirResult, circleRcSkinShop: cirSkinShpRes, circleRcSkinBuy: cirSkinBuyRes, circleRcUpgradeShop: cirUpgShop,
	circleRcUpgradeBuy: cirUpgBuy, circleRcAchievements: cirResult, circleRcBuffCopy: cirBuff, circleRcPointReward: cirPointRwd,
	circleRcQuestList: cirQuestList, circleRcQuestReward: cirResult, circleRcPetRide: cirResult,
	circleRcMemberAdd: cirMemAdd, circleRcPointRefresh: cirRefresh,
}

// cirClient is one gateway connection of a circle player: the session under test and the peer that reads its frames.
type cirClient struct {
	t    *testing.T
	sess *circleSession
	peer net.Conn
	sid  [8]byte
	aid  uint64
}

func newCirClient(t *testing.T, rooms *circleRooms, chats *circleChats, aid uint64, sid byte) *cirClient {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, 1)
	go func() { c, err := ln.Accept(); ch <- res{c, err} }()
	peer, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatal(r.err)
	}
	t.Cleanup(func() { peer.Close(); r.c.Close() })
	c := &cirClient{t: t, peer: peer, aid: aid}
	c.sid[7] = sid
	c.sess = &circleSession{rooms: rooms, chats: chats, conn: &lockedConn{Conn: r.c}, logger: log.New(io.Discard, "", 0)}
	return c
}

// req is the frame body the client sends (without the length prefix): type 0x38 (data), session id, msgid, protobuf.
func (c *cirClient) req(msgid uint16, body []byte) []byte {
	f := append([]byte{'G', 0x38}, c.sid[:]...)
	f = binary.BigEndian.AppendUint16(f, msgid)
	return append(f, body...)
}

func (c *cirClient) send(msgid uint16, body []byte) {
	c.t.Helper()
	if err := c.sess.handleData(c.req(msgid, body)); err != nil {
		c.t.Fatalf("handleData(%d): %v", msgid, err)
	}
}

// read returns one server frame as (msgid, body), after checking its envelope and, when the msgid has a table, its shape.
func (c *cirClient) read() (uint16, []byte) {
	c.t.Helper()
	_ = c.peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	var pre [4]byte
	if _, err := io.ReadFull(c.peer, pre[:]); err != nil {
		c.t.Fatalf("read prefix: %v", err)
	}
	f := make([]byte, binary.BigEndian.Uint32(pre[:]))
	if _, err := io.ReadFull(c.peer, f); err != nil {
		c.t.Fatalf("read frame: %v", err)
	}
	if f[0] != 'G' || f[1] != 0x38 || !bytes.Equal(f[2:10], c.sid[:]) {
		c.t.Fatalf("envelope = %x, want G 38 sid", f[:10])
	}
	id, body := binary.BigEndian.Uint16(f[10:12]), f[12:]
	if shape, ok := cirShapes[id]; ok {
		if err := lpCheck(body, shape, fmt.Sprintf("msgid%d", id)); err != nil {
			c.t.Fatalf("shape of msgid %d: %v (body %x)", id, err, body)
		}
	}
	return id, body
}

// expect reads one frame and fails unless it is msgid with exactly body.
func (c *cirClient) expect(msgid uint16, body []byte) {
	c.t.Helper()
	id, got := c.read()
	if id != msgid || !bytes.Equal(got, body) {
		c.t.Fatalf("frame = %d/%x, want %d/%x", id, got, msgid, body)
	}
}

// expectID reads one frame, fails unless it has msgid, and returns its body.
func (c *cirClient) expectID(msgid uint16) []byte {
	c.t.Helper()
	id, body := c.read()
	if id != msgid {
		c.t.Fatalf("msgid = %d, want %d (body %x)", id, msgid, body)
	}
	return body
}

// none fails when a frame is waiting on the peer.
func (c *cirClient) none() {
	c.t.Helper()
	_ = c.peer.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	var b [1]byte
	if n, err := c.peer.Read(b[:]); n != 0 || err == nil {
		c.t.Fatalf("unexpected frame data n=%d err=%v", n, err)
	}
}

func cirLoginBody(aid uint64) []byte { return pbVar(pbLen(nil, 1, []byte("sk")), 2, aid) }

// login logs the client in and checks the success result (131073).
func (c *cirClient) login() {
	c.t.Helper()
	c.send(circleCsLogin, cirLoginBody(c.aid))
	c.expect(circleRcLogin, pbVar(nil, 1, circleLoginResult))
}

// enter sends cs_room_enter_req with both fields, as the client does, and returns the reply body.
func (c *cirClient) enter() []byte {
	c.t.Helper()
	c.send(circleCsRoomEnter, pbVar(pbVar(nil, 1, 0), 2, 0))
	return c.expectID(circleRcRoomEnter)
}

// relay sends cs_room_relaystart_req for the circle room's map and returns the reply body (roster, buttons, PointInfo).
// The point refresh (msgid 48) that follows must carry the same PointInfo, and is read here.
func (c *cirClient) relay() []byte {
	c.t.Helper()
	c.send(circleCsRelayStart, pbLen(nil, 1, []byte("1804191437")))
	body := c.expectID(circleRcRelayStart)
	refresh := c.expectID(circleRcPointRefresh)
	if !bytes.Equal(cirBytes(refresh, 1), cirBytes(body, 7)) {
		c.t.Fatalf("point refresh %x after the relay's PointInfo %x", refresh, cirBytes(body, 7))
	}
	return body
}

// joined logs in, enters and relays (the enter must succeed); it returns the roster.
func (c *cirClient) joined() []byte {
	c.t.Helper()
	c.login()
	if got := cirVar(c.enter(), 1); got != circleEnterResult {
		c.t.Fatalf("aid %d enter result = %d, want %d", c.aid, got, circleEnterResult)
	}
	return c.relay()
}

// cirVar is the last varint of field in data (0 when absent).
func cirVar(data []byte, field uint64) uint64 {
	var v uint64
	pbScan(data, func(f, x uint64, d []byte) {
		if f == field && d == nil {
			v = x
		}
	})
	return v
}

// cirBytes is the last length-delimited value of field in data (nil when absent).
func cirBytes(data []byte, field uint64) []byte {
	var out []byte
	pbScan(data, func(f, _ uint64, d []byte) {
		if f == field && d != nil {
			out = d
		}
	})
	return out
}

// cirList is every length-delimited value of field in data, in order.
func cirList(data []byte, field uint64) [][]byte {
	var out [][]byte
	pbScan(data, func(f, _ uint64, d []byte) {
		if f == field && d != nil {
			out = append(out, d)
		}
	})
	return out
}

// cirVars is every varint of field in data, in order.
func cirVars(data []byte, field uint64) []uint64 {
	var out []uint64
	pbScan(data, func(f, v uint64, d []byte) {
		if f == field && d == nil {
			out = append(out, v)
		}
	})
	return out
}

// cirMember is one CircleMemberInfo as the test reads it: aid, PlayerType and whether Connect is present.
type cirMember struct {
	aid, role uint64
	online    bool
}

func cirMembers(list [][]byte) []cirMember {
	var out []cirMember
	for _, m := range list {
		online := false
		pbScan(m, func(f, _ uint64, _ []byte) {
			if f == 8 {
				online = true
			}
		})
		out = append(out, cirMember{aid: cirVar(m, 1), role: cirVar(m, 5), online: online})
	}
	return out
}

// cirPlayerView is a PlayerInfo as the test reads it: aid, PlayerType, position, name and the avatar's item ids.
type cirPlayerView struct {
	aid, role, x, y uint64
	name            string
	items           []uint64
}

func cirPlayerInfo(p []byte) cirPlayerView {
	mv, av := cirBytes(p, 3), cirBytes(p, 2)
	var items []uint64
	for _, it := range cirList(av, 14) {
		items = append(items, cirVar(it, 1))
	}
	return cirPlayerView{aid: cirVar(p, 1), role: cirVar(p, 7), x: cirVar(mv, 1), y: cirVar(mv, 2), name: string(cirBytes(av, 2)), items: items}
}

// cirScene is the test book: circle A (the first Cherry id) led by 1101, with vice 1102 and members 1103 and 1104;
// circle B (the next id) led by 1105. 1106 is in no circle. Each account has a name, and 1101 owns one item code.
func cirScene(t *testing.T) {
	t.Helper()
	testutil.InstallAccounts(t, map[string]*store.Account{
		"t-1101": {AccessToken: "t-1101", SessionKey: "sk", Aid: "1101", Name: "Leader", Gender: "FEMALE", ItemCodes: []string{"CUON004TV"}},
		"t-1102": {AccessToken: "t-1102", SessionKey: "sk", Aid: "1102", Name: "Vice", Gender: "MALE"},
		"t-1103": {AccessToken: "t-1103", SessionKey: "sk", Aid: "1103", Name: "Member", Gender: "FEMALE"},
		"t-1104": {AccessToken: "t-1104", SessionKey: "sk", Aid: "1104", Name: "Kicked", Gender: "FEMALE"},
		"t-1105": {AccessToken: "t-1105", SessionKey: "sk", Aid: "1105", Name: "Other", Gender: "FEMALE"},
		"t-1106": {AccessToken: "t-1106", SessionKey: "sk", Aid: "1106", Name: "Stranger", Gender: "FEMALE"},
	})
	store.ResetCircles()
	a := economy.CherryCircleFirst + 1
	b := economy.CherryCircleFirst + 2
	store.CirclesMu.Lock()
	store.CircleState = store.CircleBook{NextID: b, Circles: []store.Circle{
		{ID: a, Code: "000001", Name: "Lab", JoinType: "OPEN", Created: 1, Modified: 1, Members: []store.CircleMember{
			{Aid: "1101", Role: "leader", Joined: 1}, {Aid: "1102", Role: "vice", Joined: 2},
			{Aid: "1103", Role: "member", Joined: 3}, {Aid: "1104", Role: "member", Joined: 4},
		}},
		{ID: b, Code: "000002", Name: "Other", JoinType: "OPEN", Created: 1, Modified: 1, Members: []store.CircleMember{
			{Aid: "1105", Role: "leader", Joined: 1},
		}},
	}}
	store.CirclesMu.Unlock()
	t.Cleanup(store.ResetCircles)
}

// cirRegistry is a fresh room and chat registry for one test.
func cirRegistry() (*circleRooms, *circleChats) { return &circleRooms{}, &circleChats{} }

func TestCircleOpenControlEchoesTheTunnel(t *testing.T) {
	rooms, chats := cirRegistry()
	c := newCirClient(t, rooms, chats, 1101, 9)
	open := append([]byte{'G', 0x39}, c.sid[:]...) // the client's open control: type 0x39 (agent 8, subtype 1)
	if err := c.sess.handleOpen(open); err != nil {
		t.Fatal(err)
	}
	want := make([]byte, 22)
	binary.BigEndian.PutUint32(want, 18)
	want[4], want[5] = 'G', 0x39
	copy(want[6:14], c.sid[:])
	got := make([]byte, 22)
	_ = c.peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(c.peer, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("control = %x (err %v), want %x", got, err, want)
	}
}

// TestCircleLoginAndEnterRules: login needs a key, a positive aid and an account. The room is for members only, and a
// member's enter reply names the circle map, the caller's role and the members; the roster is the caller's avatar at the
// spawn tile with its items.
func TestCircleLoginAndEnterRules(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	bad := newCirClient(t, rooms, chats, 9999, 1)
	bad.send(circleCsLogin, cirLoginBody(9999))
	bad.expect(circleRcLogin, pbVar(nil, 1, 0)) // no account: the client's error path, not a spinner
	noKey := newCirClient(t, rooms, chats, 1101, 2)
	noKey.send(circleCsLogin, pbVar(nil, 2, 1101))
	noKey.expect(circleRcLogin, pbVar(nil, 1, 0))

	stranger := newCirClient(t, rooms, chats, 1106, 3)
	stranger.login()
	if got := cirVar(stranger.enter(), 1); got == circleEnterResult {
		t.Fatalf("a player in no circle entered a room (result %d)", got)
	}
	if stranger.sess.player != nil || stranger.sess.entered {
		t.Fatal("refused enter left the session entered")
	}

	leader := newCirClient(t, rooms, chats, 1101, 4)
	leader.login()
	body := leader.enter()
	if cirVar(body, 1) != circleEnterResult || string(cirBytes(body, 4)) != "1804191437" || cirVar(body, 5) != 2 {
		t.Fatalf("enter = %x, want result 196609, map 1804191437, PlayerType 2", body)
	}
	if skin := cirBytes(body, 7); string(cirBytes(skin, 1)) != "circle_skin_default" || cirVar(skin, 2) != 1 {
		t.Fatalf("enter skin = %x, want circle_skin_default in use", skin)
	}
	members := cirMembers(cirList(body, 6))
	if len(members) != 4 || members[0].aid != 1101 || members[0].role != 2 || members[1].role != 1 || members[2].role != 0 {
		t.Fatalf("enter members = %+v", members)
	}
	list := cirList(leader.relay(), 2)
	if len(list) != 1 {
		t.Fatalf("roster of one = %d entries", len(list))
	}
	p := cirPlayerInfo(list[0])
	spawnX, spawnY := tilePx(40, Tile{X: 31, Y: 23}) // data/circle.json room: Cozy Library (1804191437) AVATAR_START
	if p.aid != 1101 || p.role != 2 || p.x != spawnX || p.y != spawnY || p.name != "Leader" {
		t.Fatalf("self in roster = %+v, want the spawn %d,%d", p, spawnX, spawnY)
	}
	if !slices.Contains(p.items, 225106259) { // CUON004TV, owned; the appearance defaults come with it (AppearanceItemCodes)
		t.Fatalf("avatar items = %v, want 225106259 (CUON004TV) among them", p.items)
	}
	leader.none()
}

// TestCircleRelayBeforeEnterIgnored: a relay start with no accepted enter gets no roster.
func TestCircleRelayBeforeEnterIgnored(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	c := newCirClient(t, rooms, chats, 1101, 5)
	c.login()
	c.send(circleCsRelayStart, pbLen(nil, 1, []byte("1804191437")))
	c.none()
}

// TestCircleRoomRelayAndLeave: three members enter and relay (each roster starts with its own avatar, and the others get
// adduser), then move, action and chat are relayed, old chat is served, and an exit and a disconnect send deluser to the
// rest. Another circle's member, in its own room, hears none of it.
func TestCircleRoomRelayAndLeave(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	a := newCirClient(t, rooms, chats, 1101, 10)
	b := newCirClient(t, rooms, chats, 1102, 11)
	c := newCirClient(t, rooms, chats, 1103, 12)
	other := newCirClient(t, rooms, chats, 1105, 13)
	other.joined()

	a.joined()
	rosterB := b.joined()
	if list := cirList(rosterB, 2); len(list) != 2 || cirPlayerInfo(list[0]).aid != 1102 || cirPlayerInfo(list[1]).aid != 1101 {
		t.Fatalf("B's roster is not self first: %d entries", len(list))
	}
	a.expectID(circleRcAddUser) // B
	rosterC := c.joined()
	if list := cirList(rosterC, 2); len(list) != 3 || cirPlayerInfo(list[0]).aid != 1103 {
		t.Fatalf("C's roster = %d entries", len(list))
	}
	a.expectID(circleRcAddUser) // C
	b.expectID(circleRcAddUser) // C
	other.none()

	// move: the others see it, the mover does not
	move := pbVar(pbVar(pbVar(pbVar(pbVar(pbVar(nil, 1, 6480), 2, 2940), 3, 6500), 4, 2900), 5, 2), 6, 1)
	a.send(circleCsPlayerMove, pbLen(nil, 1, move))
	bodyB := b.expectID(circleRcPlayerMove)
	c.expectID(circleRcPlayerMove)
	a.none()
	if cirVar(bodyB, 1) != 1101 || !bytes.Equal(cirBytes(bodyB, 2), move) {
		t.Fatalf("move relay = %x", bodyB)
	}

	// action
	action := pbVar(pbVar(nil, 1, 3), 2, 1)
	a.send(circleCsPlayerAction, pbLen(nil, 1, action))
	bodyB = b.expectID(circleRcPlayerAction)
	c.expectID(circleRcPlayerAction)
	if cirVar(bodyB, 1) != 1101 || !bytes.Equal(cirBytes(bodyB, 2), action) {
		t.Fatalf("action relay = %x", bodyB)
	}
	// PLAN 8.6b part 5: a move or an action over maxRelayPayload goes to nobody.
	big := bytes.Repeat([]byte{0x08, 0x01}, maxRelayPayload/2+1)
	a.send(circleCsPlayerMove, pbLen(nil, 1, big))
	a.send(circleCsPlayerAction, pbLen(nil, 1, big))
	b.none()
	c.none()

	// old chat with no history: final (393220), never "more", or the client dereferences its empty serial list
	c.send(circleCsOldChat, pbVar(nil, 1, 0))
	c.expect(circleRcOldChat, pbVar(nil, 1, circleChatNone))

	// chat: everyone in the room, the sender included; a text that is not UTF-8 is dropped
	a.send(circleCsChat, pbLen(pbVar(nil, 2, 0), 1, []byte("hello")))
	for _, cl := range []*cirClient{a, b, c} {
		info := cirBytes(cl.expectID(circleRcChat), 1)
		if cirVar(info, 1) != 1101 || string(cirBytes(info, 2)) != "Leader" || string(cirBytes(info, 5)) != "hello" || cirVar(info, 3) != 1 {
			t.Fatalf("chat info = %x", info)
		}
	}
	a.send(circleCsChat, pbLen(nil, 1, []byte{0xff, 0xfe}))
	a.none()
	b.send(circleCsChat, pbLen(pbVar(nil, 2, 3), 1, []byte("second")))
	for _, cl := range []*cirClient{a, b, c} {
		info := cirBytes(cl.expectID(circleRcChat), 1)
		if cirVar(info, 3) != 2 || cirVar(info, 4) != 3 {
			t.Fatalf("second chat info = %x", info)
		}
	}
	other.none()

	// old chat: the newest page, oldest first, final because nothing older is left; then the page older than serial 2
	c.send(circleCsOldChat, pbVar(nil, 1, 0))
	old := c.expectID(circleRcOldChat)
	msgs := cirList(old, 2)
	if cirVar(old, 1) != circleChatLast || len(msgs) != 2 || cirVar(msgs[0], 3) != 1 || cirVar(msgs[1], 3) != 2 {
		t.Fatalf("old chat = %x", old)
	}
	c.send(circleCsOldChat, pbVar(nil, 1, 2))
	older := c.expectID(circleRcOldChat)
	if l := cirList(older, 2); cirVar(older, 1) != circleChatLast || len(l) != 1 || cirVar(l[0], 3) != 1 {
		t.Fatalf("old chat before serial 2 = %x", older)
	}
	c.send(circleCsOldChat, pbVar(nil, 1, 1))
	c.expect(circleRcOldChat, pbVar(nil, 1, circleChatNone))

	// exit: an empty reply, and the rest get deluser
	c.send(circleCsRoomExit, nil)
	c.expect(circleRcRoomExit, nil)
	// then the tunnel close (subtype 5, same session id), which takes the client back to its Garden
	var pre [4]byte
	_ = c.peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(c.peer, pre[:]); err != nil || binary.BigEndian.Uint32(pre[:]) != 18 {
		t.Fatalf("close control prefix %x err %v", pre, err)
	}
	ctl := make([]byte, 18)
	if _, err := io.ReadFull(c.peer, ctl); err != nil || ctl[0] != 'G' || ctl[1] != 0x3D || !bytes.Equal(ctl[2:10], c.sid[:]) {
		t.Fatalf("close control = %x (err %v), want G 3D sid", ctl, err)
	}
	a.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1103), 2, 0))
	b.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1103), 2, 0))

	// disconnect: the connection's presence ends and the rest get deluser
	b.sess.close()
	a.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1102), 2, 0))
	a.none()
	other.none()
}

// TestCircleMembersAndRoles covers the member list, the rights of a member, a vice and the leader, the pushes to the
// room, a kick and what the kicked avatar gets, a transfer, and a leave over HTTP that drops the leaver from the room.
func TestCircleMembersAndRoles(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	a := newCirClient(t, rooms, chats, 1101, 20)
	b := newCirClient(t, rooms, chats, 1102, 21)
	c := newCirClient(t, rooms, chats, 1103, 22)
	d := newCirClient(t, rooms, chats, 1104, 23)
	a.joined()
	b.joined()
	c.joined()
	d.joined()
	for range 3 {
		a.expectID(circleRcAddUser)
	}
	for range 2 {
		b.expectID(circleRcAddUser)
	}
	c.expectID(circleRcAddUser)

	// member list: four members with roles 2/1/0/0, all four in the room
	c.send(circleCsMemberList, nil)
	list := c.expectID(circleRcMemberList)
	got := cirMembers(cirList(list, 2))
	want := []cirMember{{aid: 1101, role: 2, online: true}, {aid: 1102, role: 1, online: true}, {aid: 1103, role: 0, online: true}, {aid: 1104, role: 0, online: true}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("member list = %+v, want %+v", got, want)
	}
	if cirVar(list, 1) != 0 || cirVar(list, 3) != 1101 || cirVar(list, 4) != 4 || cirVar(list, 5) != 30 {
		t.Fatalf("result/master/count/max = %d/%d/%d/%d, want 0/1101/4/30", cirVar(list, 1), cirVar(list, 3), cirVar(list, 4), cirVar(list, 5))
	}

	// a plain member cannot promote; the leader can, and the room hears it (the leader is the actor, so it is skipped)
	c.send(circleCsAuthority, pbVar(nil, 2, 1))
	c.expect(circleRcAuthority, pbVar(nil, 1, circleRefused))
	// PLAN 8.6b part 5: more aids than the circle's member cap (30) is refused, and nothing changes.
	var over []byte
	for i := range 31 {
		over = pbVar(over, 1, uint64(1200+i))
	}
	a.send(circleCsAuthority, pbVar(over, 2, 1))
	a.expect(circleRcAuthority, pbVar(nil, 1, circleRefused))
	a.send(circleCsFire, over)
	a.expect(circleRcFire, pbVar(nil, 1, circleRefused))
	a.send(circleCsAuthority, pbVar(pbVar(nil, 1, 1103), 2, 1))
	res := a.expectID(circleRcAuthority)
	if cirVar(res, 1) != 0 || len(cirList(res, 2)) != 1 || cirMembers(cirList(res, 2))[0] != (cirMember{aid: 1103, role: 1, online: true}) {
		t.Fatalf("promotion reply = %x", res)
	}
	for _, cl := range []*cirClient{b, c, d} {
		push := cl.expectID(circleRcMemberChange)
		if mm := cirMembers(cirList(push, 1)); len(mm) != 1 || mm[0].aid != 1103 || mm[0].role != 1 || cirVar(push, 2) != 1101 || cirVar(push, 3) != 4 {
			t.Fatalf("change push = %x", push)
		}
	}
	a.none()

	// the new vice cannot fire a vice; a vice fires a plain member: the reply, then the room gets the delete list, the
	// deluser and the counts; the removed avatar gets the delete list only
	b.send(circleCsFire, pbVar(nil, 1, 1103))
	b.expect(circleRcFire, pbVar(nil, 1, circleRefused))
	b.send(circleCsFire, pbVar(nil, 1, 1104))
	fire := b.expectID(circleRcFire)
	if cirVar(fire, 1) != 0 || fmt.Sprint(cirVars(fire, 3)) != "[1104]" {
		t.Fatalf("fire reply = %x", fire)
	}
	for _, cl := range []*cirClient{a, b, c} {
		if gone := cirVars(cl.expectID(circleRcMemberDelete), 1); fmt.Sprint(gone) != "[1104]" {
			t.Fatalf("delete list = %v, want [1104]", gone)
		}
		cl.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1104), 2, 0))
		if cnt := cirVar(cl.expectID(circleRcMemberChange), 3); cnt != 3 {
			t.Fatalf("member count push = %d, want 3", cnt)
		}
	}
	if gone := cirVars(d.expectID(circleRcMemberDelete), 1); fmt.Sprint(gone) != "[1104]" {
		t.Fatalf("removed avatar's delete list = %v", gone)
	}
	d.none()

	// the removed avatar's next room request is dropped and nothing is relayed
	d.send(circleCsPlayerMove, pbLen(nil, 1, pbVar(pbVar(pbVar(nil, 1, 1), 3, 2), 4, 2)))
	d.none()
	if d.sess.player != nil || d.sess.entered {
		t.Fatal("removed avatar still in the room")
	}
	a.none()
	b.none()
	c.none()

	// transfer: the vice becomes the leader and the old leader a plain member; the room hears it, the actor included
	a.send(circleCsMasterChange, pbVar(nil, 1, 1102))
	master := a.expectID(circleRcMasterChange)
	mm := cirMembers(cirList(master, 2))
	if cirVar(master, 1) != 0 || len(mm) != 2 || mm[0] != (cirMember{aid: 1102, role: 2, online: true}) || mm[1] != (cirMember{aid: 1101, role: 0, online: true}) {
		t.Fatalf("master reply = %x (%+v)", master, mm)
	}
	if pushed := a.expectID(circleRcMemberChange); cirVar(pushed, 2) != 1102 { // the actor's own push: its MasterAid moved
		t.Fatalf("actor's master push names %d, want 1102", cirVar(pushed, 2))
	}
	for _, cl := range []*cirClient{b, c} {
		if pushed := cl.expectID(circleRcMemberChange); cirVar(pushed, 2) != 1102 {
			t.Fatalf("master push names %d, want 1102", cirVar(pushed, 2))
		}
	}
	a.send(circleCsAuthority, pbVar(pbVar(nil, 1, 1103), 2, 0)) // the old leader has no rights now
	a.expect(circleRcAuthority, pbVar(nil, 1, circleRefused))

	// the old leader, now a plain member, leaves over HTTP: its next room request drops it, and the rest get deluser
	if err := economy.LeaveCircle("t-1101", economy.CherryCircleFirst+1, time.Now()); err != nil {
		t.Fatalf("leave: %v", err)
	}
	a.send(circleCsChat, pbLen(nil, 1, []byte("bye")))
	b.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1101), 2, 0))
	c.expect(circleRcDelUser, pbVar(pbVar(nil, 1, 1101), 2, 0))
	a.none()
	b.none()
	c.none()
	if a.sess.player != nil || a.sess.entered {
		t.Fatal("left avatar still in the room")
	}
}

// TestCircleChatCapAndPaging: the log keeps the last circleChatCap messages per circle; a page is at most
// circleChatPage messages, oldest first.
func TestCircleChatCapAndPaging(t *testing.T) {
	chats := &circleChats{}
	const id = 1940000001
	for range 205 {
		chats.add(id, circleChatMsg{sendAid: 1101, sendName: "Leader", text: []byte("x")})
	}
	page := chats.before(id, 0, circleChatPage)
	if len(page) != circleChatPage || page[0].serial != 156 || page[len(page)-1].serial != 205 {
		t.Fatalf("newest page serials %d..%d, want 156..205", page[0].serial, page[len(page)-1].serial)
	}
	if n := len(chats.before(id, 6, circleChatPage)); n != 0 {
		t.Fatalf("serial 6 is the oldest kept; the page before it has %d", n)
	}
	if got := chats.before(id, 7, circleChatPage); len(got) != 1 || got[0].serial != 6 {
		t.Fatalf("page before serial 7 = %+v", got)
	}
	if n := len(chats.logs[id]); n != circleChatCap {
		t.Fatalf("kept %d messages, want %d", n, circleChatCap)
	}
}

// TestCircleStubsAreSafe: the features not built yet answer with the empty or refused shape of their reply. Every
// purchase is refused, a real-money id included. Requests with no reply are dropped, and nothing is answered before login.
func TestCircleStubsAreSafe(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	a := newCirClient(t, rooms, chats, 1101, 40)
	a.login()
	a.send(circleCsSkinChange, pbLen(nil, 1, []byte("CSX")))
	a.expect(circleRcSkinChange, pbVar(nil, 1, circleRefused))
	a.send(circleCsSkinBuy, pbLen(pbLen(pbLen(nil, 1, []byte("CSX")), 2, []byte("GEM")), 4, []byte("cp-real")))
	a.expect(circleRcSkinBuy, pbVar(nil, 1, circleRefused))
	a.send(circleCsUpgradeBuy, pbLen(nil, 4, []byte("cp-real")))
	a.expect(circleRcUpgradeBuy, pbVar(nil, 1, circleRefused))
	a.send(circleCsAchievements, pbVar(nil, 1, 7))
	a.expect(circleRcAchievements, pbVar(nil, 1, circleAchievementsDone))
	a.send(circleCsBuffCopy, pbVar(nil, 1, 1103))
	a.expect(circleRcBuffCopy, pbVar(pbVar(pbVar(nil, 1, circleRefused), 2, 1101), 3, 1103))
	a.send(circleCsPointReward, pbVar(nil, 1, 1))
	// a refusal: 655363, the client's "unexpected error" row
	a.expect(circleRcPointReward, pbVar(nil, 1, 655363))
	a.send(circleCsQuestReward, nil) // no mission is claimable yet
	a.expect(circleRcQuestReward, pbVar(nil, 1, circleRefused))
	a.send(circleCsPetRide, pbVar(nil, 1, 5))
	a.expect(circleRcPetRide, pbVar(nil, 1, circleRefused))
	a.send(circleCsNoticeClose, pbVar(nil, 1, 3))
	a.expect(circleRcNoticeClose, pbVar(nil, 1, 0))
	for _, msgid := range []uint16{circleCsButtonUpdate, circleCsPlayerActorStatus, circleCsPlayerInteraction,
		circleCsPlayerDoInter, circleCsPlayerBeginInter, circleCsPlayerEndInter, circleCsNoticeReq,
		circleCsPetAction, circleCsPetInteraction, circleCsPetMove, 99} {
		a.send(msgid, nil)
		a.none()
	}
	pre := newCirClient(t, rooms, chats, 1101, 41)
	pre.send(circleCsSkinInven, nil)
	pre.none()
}

// TestCircleRefusalsForNonMembers: a stranger's rights changes, fire, transfer and member list are refused with the
// refusal result, and its room requests are not answered.
func TestCircleRefusalsForNonMembers(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	s := newCirClient(t, rooms, chats, 1106, 50)
	s.login()
	s.send(circleCsAuthority, pbVar(pbVar(nil, 1, 1103), 2, 1))
	s.expect(circleRcAuthority, pbVar(nil, 1, circleRefused))
	s.send(circleCsFire, pbVar(nil, 1, 1103))
	s.expect(circleRcFire, pbVar(nil, 1, circleRefused))
	s.send(circleCsMasterChange, pbVar(nil, 1, 1103))
	s.expect(circleRcMasterChange, pbVar(nil, 1, circleRefused))
	s.send(circleCsMemberList, nil)
	s.expect(circleRcMemberList, pbVar(nil, 1, circleRefused))
	s.send(circleCsOldChat, pbVar(nil, 1, 0))
	s.expect(circleRcOldChat, pbVar(nil, 1, circleChatNone)) // final: a non-final refusal crashed the client
}

// TestCircleOldChatPagesEndFinal: a history longer than a page answers "more" (0) until the oldest page, which is final.
func TestCircleOldChatPagesEndFinal(t *testing.T) {
	cc := &circleChats{}
	for range circleChatPage + 10 {
		cc.add(7, circleChatMsg{sendAid: 1, text: []byte("x")})
	}
	if r, msgs := cc.page(7, 0); r != circleChatMore || len(msgs) != circleChatPage || msgs[0].serial != 11 {
		t.Fatalf("newest page = %d, %d messages", r, len(msgs))
	}
	if r, msgs := cc.page(7, 11); r != circleChatLast || len(msgs) != 10 || msgs[0].serial != 1 {
		t.Fatalf("second page = %d, %d messages", r, len(msgs))
	}
	if r, msgs := cc.page(7, 1); r != circleChatNone || msgs != nil {
		t.Fatalf("past the oldest = %d, %d messages", r, len(msgs))
	}
}

// TestCircleShapeCheckerRejectsDrift: the strict table refuses a reply with a missing required field, an extra field or
// a wrong wire type, so an edit that breaks the client's parser shows up here.
func TestCircleShapeCheckerRejectsDrift(t *testing.T) {
	missing := pbVar(pbVar(nil, 1, circleEnterResult), 3, 1)
	if err := lpCheck(missing, cirPlayer, "player"); err == nil {
		t.Fatal("a PlayerInfo without its aid, avatar and position was accepted")
	}
	if err := lpCheck(pbVar(pbVar(nil, 1, circleEnterResult), 3, 1), cirEnter, "enter"); err != nil {
		t.Fatalf("a refusal-shaped enter with only the result is refused: %v", err)
	}
	extra := pbVar(pbLen(pbVar(pbVar(nil, 1, circleEnterResult), 3, 1), 4, []byte("1804191437")), 9, 1)
	if err := lpCheck(extra, cirEnter, "enter"); err == nil {
		t.Fatal("unknown field 9 was accepted")
	}
	wrong := pbLen(pbVar(nil, 1, circleEnterResult), 3, []byte("1"))
	if err := lpCheck(wrong, cirEnter, "enter"); err == nil {
		t.Fatal("ClientMapRevision sent as a string was accepted")
	}
	badMember := pbVar(pbVar(nil, 1, 0), 6, 0)
	if err := lpCheck(badMember, cirEnter, "enter"); err == nil {
		t.Fatal("a member entry sent as a varint was accepted")
	}
}

// cirJST is Japan Standard Time for the test clock (the game day starts at 06:00 JST).
var cirJST = time.FixedZone("JST", 9*3600)

// cirAt fixes the economy clock for one test: 2026-11-02 12:00 JST is in the first season (it starts 2026-11-02 06:00 JST).
func cirAt(t *testing.T, ts time.Time) {
	t.Helper()
	prev := economy.NowFunc
	economy.NowFunc = func() time.Time { return ts }
	t.Cleanup(func() { economy.NowFunc = prev })
}

// cirSetGems sets aid's Gem balance for a test.
func cirSetGems(t *testing.T, aid string, gems int64) {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	store.AccountByAidLocked(aid).Gems = gems
}

// cirGems is aid's Gem balance.
func cirGems(t *testing.T, aid string) int64 {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	return store.AccountByAidLocked(aid).Gems
}

// cirUpgradeReq is cs_circle_upgrade_buy_req: ItemCode, CoinUnit, Price and (when set) Cpid.
func cirUpgradeReq(code, unit string, price uint64, cpid string) []byte {
	b := pbLen(nil, 1, []byte(code))
	b = pbLen(b, 2, []byte(unit))
	b = pbVar(b, 3, price)
	if cpid != "" {
		b = pbLen(b, 4, []byte(cpid))
	}
	return b
}

// TestCirclePointsOverTheWire: a circle's members earn points from their triggers; the sync answers with the point
// state (048), a point step is claimed once per member (049), and an outsider or a repeat claim is refused.
func TestCirclePointsOverTheWire(t *testing.T) {
	cirScene(t)
	cirAt(t, time.Date(2026, 11, 2, 12, 0, 0, 0, cirJST))
	rooms, chats := cirRegistry()
	leader := newCirClient(t, rooms, chats, 1101, 60)
	leader.login()
	member := newCirClient(t, rooms, chats, 1103, 61)
	member.login()
	outsider := newCirClient(t, rooms, chats, 1106, 62)
	outsider.login()
	// Per member: garden 10, square 10, quest 5, gather 10 x 2 and chat 10 x 1 = 55 (under the daily cap of 60).
	for _, aid := range []string{"1101", "1103"} {
		for _, kind := range []string{"garden", "square", "quest"} {
			economy.CirclePointEarn(aid, kind, economy.NowFunc())
		}
		for i := 0; i < 10; i++ {
			economy.CirclePointEarn(aid, "gather", economy.NowFunc())
			economy.CirclePointEarn(aid, "chat", economy.NowFunc())
		}
	}
	leader.send(circleCsPointSync, nil)
	info := cirBytes(leader.expectID(circleRcPointRefresh), 1)
	if cirVar(info, 5) != 110 || cirVar(info, 1) != 1 || cirVar(info, 2) != 0 || cirVar(info, 9) != 1 {
		t.Fatalf("point state after 110 points = seq %d total %d avail %d", cirVar(info, 1), cirVar(info, 5), cirVar(info, 9))
	}
	leader.send(circleCsPointReward, pbVar(nil, 1, 1))
	body := leader.expectID(circleRcPointReward)
	if cirVar(body, 1) != 0 {
		t.Fatalf("step 1 result = %d, want 0 (body %x)", cirVar(body, 1), body)
	}
	if after := cirBytes(body, 3); cirVar(after, 1) != 1 || cirVar(after, 2) != 1 || cirVar(after, 6) != 300 {
		t.Fatalf("point state after the claim = %x, want step 1 reached and claimed, target 300", after)
	}
	if got := cirVar(cirBytes(body, 2), 1); got != 2 {
		t.Fatalf("RewardType = %d, want 2 (the client draws no other)", got)
	}
	if items := cirList(cirBytes(body, 2), 2); len(items) != 1 || cirVar(items[0], 1) != 4 || cirVar(items[0], 4) != 50 {
		t.Fatalf("step 1 reward rows = %x, want one Gem row of 50", items)
	}
	if !takeMoneySync(1101) || takeMoneySync(1101) {
		t.Fatal("a paid claim must queue exactly one balance refresh")
	}
	if g := cirGems(t, "1101"); g != 50 {
		t.Fatalf("leader gems after step 1 = %d, want 50", g)
	}
	leader.send(circleCsPointReward, pbVar(nil, 1, 1))
	if got := cirVar(leader.expectID(circleRcPointReward), 1); got != 655363 {
		t.Fatalf("second claim by the leader result = %d, want 655363", got)
	}
	member.send(circleCsPointReward, pbVar(nil, 1, 1)) // each member claims a step once per season
	if got := cirVar(member.expectID(circleRcPointReward), 1); got != 0 {
		t.Fatalf("member claim result = %d, want 0", got)
	}
	if g := cirGems(t, "1103"); g != 50 {
		t.Fatalf("member gems = %d, want 50", g)
	}
	outsider.send(circleCsPointReward, pbVar(nil, 1, 1))
	if got := cirVar(outsider.expectID(circleRcPointReward), 1); got != 655363 {
		t.Fatalf("outsider claim result = %d, want 655363", got)
	}
	leader.send(circleCsPointReward, pbVar(nil, 1, 9)) // not a step of the season
	if got := cirVar(leader.expectID(circleRcPointReward), 1); got != 655363 {
		t.Fatalf("unknown step result = %d, want 655363", got)
	}
}

// cirPointsTo110 earns circle A's season total to 110: 1101 and 1103 earn 55 each, as TestCirclePointsOverTheWire does.
func cirPointsTo110() {
	for _, aid := range []string{"1101", "1103"} {
		for _, kind := range []string{"garden", "square", "quest"} {
			economy.CirclePointEarn(aid, kind, economy.NowFunc())
		}
		for i := 0; i < 10; i++ {
			economy.CirclePointEarn(aid, "gather", economy.NowFunc())
			economy.CirclePointEarn(aid, "chat", economy.NowFunc())
		}
	}
}

// cirJoinedAt sets aid's join time in the circle book (cirScene's members join at 1-4 ms).
func cirJoinedAt(t *testing.T, aid string, ms int64) {
	t.Helper()
	store.CirclesMu.Lock()
	defer store.CirclesMu.Unlock()
	for i := range store.CircleState.Circles {
		for j := range store.CircleState.Circles[i].Members {
			if m := &store.CircleState.Circles[i].Members[j]; m.Aid == aid {
				m.Joined = ms
			}
		}
	}
}

// cirButtonIs reports whether one ButtonInfo names this symbol and link, with the params "0,0,0".
func cirButtonIs(b []byte, symbol, link string) bool {
	return string(cirBytes(b, 3)) == symbol && string(cirBytes(b, 6)) == link && string(cirBytes(b, 7)) == "0,0,0"
}

// TestCircleRelayShowsPointsAndButtons: the relay reply carries the room's ButtonList (the mission button, then the gacha
// while the circle data enables it) and the live PointInfo; relay checks that sc 48 repeats that PointInfo. A member who
// joined after the season started gets availability 0 with the same circle total, and turning the gacha off leaves the
// mission button only.
func TestCircleRelayShowsPointsAndButtons(t *testing.T) {
	cirScene(t)
	cirAt(t, time.Date(2026, 11, 2, 12, 0, 0, 0, cirJST))
	cirPointsTo110()
	chats := &circleChats{}

	leader := newCirClient(t, &circleRooms{}, chats, 1101, 90)
	body := leader.joined()
	if got := cirVar(body, 1); got != circleRelayResult || len(cirList(body, 2)) != 1 {
		t.Fatalf("relay result %d with %d roster entries", got, len(cirList(body, 2)))
	}
	btns := cirList(body, 6)
	if len(btns) != 2 || !cirButtonIs(btns[0], "world_icon/72_circle_mission", "goSomewhere(circleFashionQuest)") ||
		!cirButtonIs(btns[1], "world_icon/66_circle_gacha", "goSomewhere(gachaMain)") {
		t.Fatalf("ButtonList = %x, want the mission then the gacha", btns)
	}
	// data/circle.json has four steps (100, 300, 600, 1000): 110 reached step 1, unclaimed, so it is still the stage shown.
	info := cirBytes(body, 7)
	want := map[uint64]uint64{1: 1, 2: 0, 3: 4, 4: 110, 5: 110, 6: 100, 7: 0, 8: 1, 9: 1}
	for f, v := range want {
		if got := cirVar(info, f); got != v {
			t.Fatalf("PointInfo field %d = %d, want %d (%x)", f, got, v, info)
		}
	}

	// 1104 joined after the season started (2026-11-02 06:00 JST): it earns nothing, so availability is 0.
	cirJoinedAt(t, "1104", time.Date(2026, 11, 2, 9, 0, 0, 0, cirJST).UnixMilli())
	late := newCirClient(t, &circleRooms{}, chats, 1104, 91)
	lateBody := late.joined()
	lateInfo := cirBytes(lateBody, 7)
	if cirVar(lateInfo, 9) != 0 || cirVar(lateInfo, 8) != 1 || cirVar(lateInfo, 5) != 110 || len(cirList(lateBody, 6)) != 2 {
		t.Fatalf("late member PointInfo %x with %d buttons", lateInfo, len(cirList(lateBody, 6)))
	}

	// The gacha entry goes when the circle data turns the gacha off. The default data is shared, so it is restored.
	gacha := &economy.ActiveCircleData().Gacha.Enabled
	prev := *gacha
	*gacha = false
	t.Cleanup(func() { *gacha = prev })
	off := newCirClient(t, &circleRooms{}, chats, 1102, 92)
	if offBtns := cirList(off.joined(), 6); len(offBtns) != 1 || !cirButtonIs(offBtns[0], "world_icon/72_circle_mission", "goSomewhere(circleFashionQuest)") {
		t.Fatalf("ButtonList with the gacha off = %x, want the mission only", offBtns)
	}
}

// cirSetSeasonTotal sets circle id's total in season 1 (the claims below need more points than a day of play gives).
func cirSetSeasonTotal(t *testing.T, id, total int64) {
	t.Helper()
	store.CirclesMu.Lock()
	defer store.CirclesMu.Unlock()
	for i := range store.CircleState.Circles {
		c := &store.CircleState.Circles[i]
		if c.ID != id {
			continue
		}
		for j := range c.Seasons {
			if c.Seasons[j].Season == 1 {
				c.Seasons[j].Total = total
				return
			}
		}
		c.Seasons = append(c.Seasons, store.CircleSeason{Season: 1, Total: total})
		return
	}
	t.Fatalf("circle %d is missing", id)
}

// TestCircleMissionPopupOverTheWire: the list shows the current mission: stage 1 done and claimable once the circle has its
// 110 points. The claim answers 0, pays 100 Gems once and queues the balance refresh; a second claim is refused (Result 1);
// the list then shows stage 2 (target 300, not done). Past every step, the last two claims pay 150 and 200 Gems, and the
// list answers 720897 with no Info while the room still carries the mission button.
func TestCircleMissionPopupOverTheWire(t *testing.T) {
	cirScene(t)
	cirAt(t, time.Date(2026, 11, 2, 12, 0, 0, 0, cirJST))
	cirPointsTo110()
	rooms, chats := cirRegistry()
	leader := newCirClient(t, rooms, chats, 1101, 80)
	leader.login()
	// list sends cs_quest_list_req and returns the reply's Result and its one QuestInfo (nil when there is none).
	list := func() (uint64, []byte) {
		leader.send(circleCsQuestList, nil)
		body := leader.expectID(circleRcQuestList)
		if infos := cirList(body, 2); len(infos) == 1 {
			return cirVar(body, 1), infos[0]
		}
		return cirVar(body, 1), nil
	}
	res, q := list()
	sub := cirBytes(q, 3)
	if res != 0 || q == nil || cirVar(q, 5) != 1 || cirVar(sub, 1) != 1 || cirVar(sub, 2) != 1 || cirVar(sub, 3) != 2 ||
		string(cirBytes(sub, 4)) != "100" || string(cirBytes(sub, 6)) != "1" || cirVar(sub, 8) != 1 {
		t.Fatalf("stage 1 at 110 points: result %d, info %x", res, q)
	}
	// The gauge target: ParamData with a non-empty Name (required, else the client drops the frame) and IntValue 100.
	if extra := cirBytes(sub, 7); len(cirBytes(extra, 1)) == 0 || cirVar(extra, 2) != 100 {
		t.Fatalf("stage 1 Extra = %x, want ParamData{Name, IntValue 100}", extra)
	}
	leader.send(circleCsQuestReward, nil)
	if body := leader.expectID(circleRcQuestReward); cirVar(body, 1) != 0 {
		t.Fatalf("claim result = %d, want 0 (body %x)", cirVar(body, 1), body)
	}
	if !takeMoneySync(1101) {
		t.Fatal("a paid mission claim must queue a balance refresh")
	}
	if g := cirGems(t, "1101"); g != 100 {
		t.Fatalf("leader gems after stage 1 = %d, want 100", g)
	}
	leader.send(circleCsQuestReward, nil) // stage 2 needs 300 points: refused
	if got := cirVar(leader.expectID(circleRcQuestReward), 1); got != circleRefused {
		t.Fatalf("second claim result = %d, want %d", got, circleRefused)
	}
	res, q = list()
	sub = cirBytes(q, 3)
	if res != 0 || q == nil || cirVar(q, 5) != 0 || cirVar(sub, 1) != 0 || cirVar(sub, 8) != 0 ||
		string(cirBytes(sub, 4)) != "300" || string(cirBytes(sub, 6)) != "2" {
		t.Fatalf("stage 2 list: result %d, info %x; want stage 2 at 300, not done", res, q)
	}
	cirSetSeasonTotal(t, economy.CherryCircleFirst+1, 1000)
	for i := 0; i < 2; i++ {
		leader.send(circleCsQuestReward, nil)
		if body := leader.expectID(circleRcQuestReward); cirVar(body, 1) != 0 {
			t.Fatalf("claim %d result = %d, want 0 (body %x)", i+2, cirVar(body, 1), body)
		}
	}
	if g := cirGems(t, "1101"); g != 450 {
		t.Fatalf("leader gems after all three stages = %d, want 450", g)
	}
	if res, q = list(); res != circleQuestNextResult || q != nil {
		t.Fatalf("list after all missions: result %d, info %x; want %d with no Info", res, q, circleQuestNextResult)
	}
	again := newCirClient(t, &circleRooms{}, chats, 1101, 81)
	if btns := cirList(again.joined(), 6); len(btns) != 2 || !cirButtonIs(btns[0], "world_icon/72_circle_mission", "goSomewhere(circleFashionQuest)") {
		t.Fatalf("ButtonList with no mission left = %x, want the mission button first", btns)
	}
}

// TestCircleMissionsAndUpgradesOverTheWire: the list shows stage 1 as not done and not claimable at no points, a player in
// no circle is refused, and a claim with the step unreached is refused; the leader buys the next member cap with Gems (a
// real-money id, a wrong price and a non-GEM unit are refused); the shop then offers the step after it, and a member may
// not buy.
func TestCircleMissionsAndUpgradesOverTheWire(t *testing.T) {
	cirScene(t)
	cirAt(t, time.Date(2026, 11, 2, 12, 0, 0, 0, cirJST))
	rooms, chats := cirRegistry()
	leader := newCirClient(t, rooms, chats, 1101, 70)
	leader.login()
	leader.send(circleCsQuestList, nil)
	qbody := leader.expectID(circleRcQuestList)
	if infos := cirList(qbody, 2); cirVar(qbody, 1) != 0 || len(infos) != 1 || cirVar(infos[0], 5) != 0 ||
		string(cirBytes(cirBytes(infos[0], 3), 4)) != "100" {
		t.Fatalf("quest list = %x, want Result 0 with stage 1 (target 100) not claimable", qbody)
	}
	outsider := newCirClient(t, rooms, chats, 1106, 71)
	outsider.login()
	outsider.send(circleCsQuestList, nil)
	if got := cirVar(outsider.expectID(circleRcQuestList), 1); got != circleRefused {
		t.Fatalf("quest list for a player in no circle = %d, want refused", got)
	}
	leader.send(circleCsQuestReward, nil)
	if got := cirVar(leader.expectID(circleRcQuestReward), 1); got != circleRefused {
		t.Fatalf("claim with the step unreached = %d, want refused", got)
	}
	leader.send(circleCsUpgradeShop, nil)
	row := cirBytes(leader.expectID(circleRcUpgradeShop), 2)
	if string(cirBytes(row, 1)) != "cherry_circle_cap_40" || cirVar(row, 4) != 30 || cirVar(row, 5) != 40 ||
		cirVar(row, 12) != 1000 || cirVar(row, 14) != 1 {
		t.Fatalf("upgrade row = %x", row)
	}
	cirSetGems(t, "1101", 5000)
	for _, req := range [][]byte{
		cirUpgradeReq("cherry_circle_cap_40", "GEM", 1000, "cp-real"), // a real-money id
		cirUpgradeReq("cherry_circle_cap_40", "GEM", 999, ""),         // not the step's price
		cirUpgradeReq("cherry_circle_cap_40", "CASH", 1000, ""),       // not Gems
	} {
		leader.send(circleCsUpgradeBuy, req)
		if got := cirVar(leader.expectID(circleRcUpgradeBuy), 1); got != circleRefused {
			t.Fatalf("refused upgrade result = %d", got)
		}
	}
	if g := cirGems(t, "1101"); g != 5000 {
		t.Fatalf("refused upgrades spent Gems: %d", g)
	}
	leader.send(circleCsUpgradeBuy, cirUpgradeReq("cherry_circle_cap_40", "GEM", 1000, ""))
	buy := leader.expectID(circleRcUpgradeBuy)
	if cirVar(buy, 1) != 0 || cirVar(buy, 2) != 4000 || string(cirBytes(buy, 3)) != "GEM" {
		t.Fatalf("upgrade reply = %x, want result 0, balance 4000, GEM", buy)
	}
	if g := cirGems(t, "1101"); g != 4000 {
		t.Fatalf("leader gems after the upgrade = %d, want 4000", g)
	}
	leader.send(circleCsUpgradeShop, nil)
	if row := cirBytes(leader.expectID(circleRcUpgradeShop), 2); string(cirBytes(row, 1)) != "cherry_circle_cap_50" ||
		cirVar(row, 4) != 40 || cirVar(row, 12) != 2000 {
		t.Fatalf("next upgrade row = %x", row)
	}
	member := newCirClient(t, rooms, chats, 1103, 71)
	member.login()
	member.send(circleCsUpgradeBuy, cirUpgradeReq("cherry_circle_cap_50", "GEM", 2000, ""))
	if got := cirVar(member.expectID(circleRcUpgradeBuy), 1); got != circleRefused {
		t.Fatalf("a member bought an upgrade: result %d", got)
	}
}

// TestCircleHTTPChangesReachTheRoom: join, leave and close made over HTTP reach the circle room as the LPN requests do:
// the joiner is added to the members of the room (033) with the new count (035); a leaver is taken out of the room
// (034, deluser for the rest); a closed circle empties its room.
func TestCircleHTTPChangesReachTheRoom(t *testing.T) {
	cirScene(t)
	rooms, chats := cirRegistry()
	prev := economy.CircleRoomHook
	economy.CircleRoomHook = func(ev economy.CircleRoomEvent) { pushCircleEvent(rooms, log.New(io.Discard, "", 0), ev) }
	t.Cleanup(func() { economy.CircleRoomHook = prev })
	a := economy.CherryCircleFirst + 1
	leader := newCirClient(t, rooms, chats, 1101, 80)
	leader.joined()
	member := newCirClient(t, rooms, chats, 1103, 81)
	member.joined()
	leader.expectID(circleRcAddUser)

	if err := economy.JoinCircle("t-1106", a, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := economy.ApproveApply("t-1101", a, "1106", time.Now()); err != nil { // an OPEN circle's join needs approval
		t.Fatal(err)
	}
	for _, c := range []*cirClient{leader, member} {
		c.expectID(circleRcMemberAdd)
		c.expectID(circleRcMemberChange)
	}
	if err := economy.LeaveCircle("t-1103", a, time.Now()); err != nil {
		t.Fatal(err)
	}
	member.expectID(circleRcMemberDelete) // the leaver sees its own removal
	leader.expectID(circleRcMemberDelete)
	leader.expectID(circleRcDelUser)
	leader.expectID(circleRcMemberChange)
	member.none()

	if err := economy.LeaveCircle("t-1104", a, time.Now()); err != nil { // a member who is not in the room
		t.Fatal(err)
	}
	leader.expectID(circleRcMemberDelete)
	leader.expectID(circleRcMemberChange)

	if err := economy.CloseCircle("t-1101", a); err != nil {
		t.Fatal(err)
	}
	leader.expectID(circleRcMemberDelete)
	leader.none()
}

// TestCircleMemberInfoDate: the member row's date is f7 CreateDate, the join time in epoch ms as a decimal string, and
// the member-added push leaves it out (its parser divides f7 by 1000).
func TestCircleMemberInfoDate(t *testing.T) {
	m := store.CircleMember{Aid: "1101", Role: "member", Joined: 1793480000000}
	if got := string(cirBytes(circleMemberInfo(m, nil, true), 7)); got != "1793480000000" {
		t.Fatalf("list row f7 = %q, want the join time in ms", got)
	}
	if got := cirBytes(circleMemberInfo(m, nil, false), 7); got != nil {
		t.Fatalf("add push carries f7 %q", got)
	}
}

// TestCircleSpawnOnAvatarStart: every newcomer starts on AVATAR_START, the one tile the map guarantees walkable.
func TestCircleSpawnOnAvatarStart(t *testing.T) {
	r := &circleRoom{}
	for aid := uint64(1); aid <= 3; aid++ {
		p := &circlePlayer{aid: aid}
		r.join(p, 1000, 1000)
		if p.x != 1000 || p.y != 1000 {
			t.Fatalf("player %d at (%d,%d), want the spawn (1000,1000)", aid, p.x, p.y)
		}
	}
}

// The circle room's map is a pack the server lists and serves under files/circle/ (a bare id: PackDirs "circle").
func TestCircleRoomMapIsAPack(t *testing.T) {
	if room := economy.ActiveCircleData().Room; !assets.ValidPack("circle", room.Map+".mworldpack") {
		t.Fatalf("room map %q is not a circle pack name", room.Map)
	}
}
