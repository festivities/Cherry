package lpn

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"reflect"
	"strconv"
	"testing"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

func expectNoSessionPush(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	var buf [1]byte
	if n, err := conn.Read(buf[:]); n > 0 || err == nil {
		t.Fatalf("unexpected session push bytes (%d)", n)
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		if err != io.EOF {
			t.Fatalf("unexpected session read err: %v", err)
		}
	}
}

func assertPushNotiJSON(t *testing.T, payload []byte, wantCatg, wantMsgID, wantSender, wantContent, wantPType string, wantBadge int, wantBadgeInfo map[string]float64) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("push payload is not JSON: %v (%s)", err, payload)
	}
	if got["catg"] != wantCatg {
		t.Fatalf("catg = %#v, want %q", got["catg"], wantCatg)
	}
	if got["msgid"] != wantMsgID {
		t.Fatalf("msgid = %#v, want %q", got["msgid"], wantMsgID)
	}
	if got["sender"] != wantSender {
		t.Fatalf("sender = %#v, want %q", got["sender"], wantSender)
	}
	if got["content"] != wantContent {
		t.Fatalf("content = %#v, want %q", got["content"], wantContent)
	}
	if b, ok := got["badge"].(float64); !ok || int(b) != wantBadge {
		t.Fatalf("badge = %#v, want number %d", got["badge"], wantBadge)
	}
	if sid, ok := got["sid"].(string); !ok || sid != "" {
		t.Fatalf("sid = %#v, want empty string", got["sid"])
	}
	if cc, ok := got["customContent"].(bool); !ok || cc {
		t.Fatalf("customContent = %#v, want false", got["customContent"])
	}
	params, ok := got["params"].(map[string]any)
	if !ok {
		t.Fatalf("params = %#v, want object", got["params"])
	}
	if params["pType"] != wantPType {
		t.Fatalf("params.pType = %#v, want %q", params["pType"], wantPType)
	}
	rawInfo, ok := params["badgeInfo"].(map[string]any)
	if !ok {
		t.Fatalf("params.badgeInfo = %#v, want object", params["badgeInfo"])
	}
	wantFull := map[string]any{
		"NEWS": float64(0), "CHAT": float64(0), "NFRD": float64(0), "IFRD": float64(0),
		"GIFT": float64(0), "CSET": float64(0), "FACE": float64(0), "ROOM": float64(0),
	}
	for k, v := range wantBadgeInfo {
		wantFull[k] = v
	}
	if !reflect.DeepEqual(rawInfo, wantFull) {
		t.Fatalf("params.badgeInfo = %#v, want %#v", rawInfo, wantFull)
	}
}

func TestPushHeartNoti(t *testing.T) {
	inviteAccounts(t, map[string]*store.Account{
		"pn-9971": {AccessToken: "pn-9971", SessionKey: "sk-9971", Aid: "9971", Name: "Alice"},
		"pn-9972": {AccessToken: "pn-9972", SessionKey: "sk-9972", Aid: "9972", Name: "Bob"},
	})
	now := time.UnixMilli(1732450000123)
	old := economy.NowFunc
	economy.NowFunc = func() time.Time { return now }
	t.Cleanup(func() { economy.NowFunc = old })

	conn := inviteeSession(t, "sk-9972")

	if !PushHeartNoti("9972", "9971", "Alice") {
		t.Fatal("PushHeartNoti returned false for live session")
	}
	op, txn, payload := readLOPush(t, conn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("op=%#02x txn=%d, want 0x1b txn 0", op, txn)
	}
	assertPushNotiJSON(t, payload, "heart", "1732450000123", "9971", "Alice sent you a Heart!", "HTR", 1, nil)

	if !PushHeartNoti("9972", "9971", "") {
		t.Fatal("PushHeartNoti empty name returned false")
	}
	op, txn, payload = readLOPush(t, conn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("op=%#02x txn=%d, want 0x1b txn 0", op, txn)
	}
	assertPushNotiJSON(t, payload, "heart", "1732450000123", "9971", "Someone sent you a Heart!", "HTR", 1, nil)

	for _, tc := range []struct {
		target, sender string
	}{
		{"", "9971"},
		{"9972", "9972"},
		{"9971", "9971"},
		{"9979", "9971"}, // offline
		{"invalid", "9971"},
		{"0", "9971"},
	} {
		if PushHeartNoti(tc.target, tc.sender, "Alice") {
			t.Fatalf("PushHeartNoti(%q, %q) = true, want false", tc.target, tc.sender)
		}
	}
	expectNoSessionPush(t, conn)
}

func TestPushFriendNoti(t *testing.T) {
	inviteAccounts(t, map[string]*store.Account{
		"pn-9973": {AccessToken: "pn-9973", SessionKey: "sk-9973", Aid: "9973", Name: "Alice"},
		"pn-9974": {AccessToken: "pn-9974", SessionKey: "sk-9974", Aid: "9974", Name: "Bob"},
	})
	now := time.UnixMilli(1732450000456)
	old := economy.NowFunc
	economy.NowFunc = func() time.Time { return now }
	t.Cleanup(func() { economy.NowFunc = old })

	conn := inviteeSession(t, "sk-9974")

	if !PushFriendNoti("9974", "9973", "Alice", "FRR", 2, 0) {
		t.Fatal("PushFriendNoti FRR returned false")
	}
	op, txn, payload := readLOPush(t, conn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("op=%#02x txn=%d, want 0x1b txn 0", op, txn)
	}
	assertPushNotiJSON(t, payload, "friend", "1732450000456", "9973", "Alice sent you a friend request.", "FRR", 2, map[string]float64{"IFRD": 2})

	if !PushFriendNoti("9974", "9973", "Alice", "FRA", 0, 1) {
		t.Fatal("PushFriendNoti FRA returned false")
	}
	op, txn, payload = readLOPush(t, conn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("op=%#02x txn=%d, want 0x1b txn 0", op, txn)
	}
	assertPushNotiJSON(t, payload, "friend", "1732450000456", "9973", "Alice accepted your friend request.", "FRA", 1, map[string]float64{"NFRD": 1})

	if !PushFriendNoti("9974", "9973", "", "FRR", 0, 0) {
		t.Fatal("PushFriendNoti empty name returned false")
	}
	_, _, payload = readLOPush(t, conn)
	assertPushNotiJSON(t, payload, "friend", "1732450000456", "9973", "Someone sent you a friend request.", "FRR", 1, nil)

	for _, tc := range []struct {
		target, sender, pType string
	}{
		{"", "9973", "FRR"},
		{"9974", "9974", "FRR"},
		{"9979", "9973", "FRR"}, // offline
		{"9974", "9973", "BAD"}, // unknown pType
	} {
		if PushFriendNoti(tc.target, tc.sender, "Alice", tc.pType, 1, 0) {
			t.Fatalf("PushFriendNoti(%q, %q, %q) = true, want false", tc.target, tc.sender, tc.pType)
		}
	}
	expectNoSessionPush(t, conn)
}

func TestTLUPHeartGatewayPush(t *testing.T) {
	base := int(economy.HeartBase())
	accts := map[string]*store.Account{
		"th-9761": {AccessToken: "th-9761", SessionKey: "sk-9761", Aid: "9761", Name: "Sender"},
		"th-9762": {AccessToken: "th-9762", SessionKey: "sk-9762", Aid: "9762", Name: "Receiver"},
	}
	for i := range base {
		aid := strconv.Itoa(9763 + i)
		accts["th-"+aid] = &store.Account{AccessToken: "th-" + aid, SessionKey: "sk-" + aid, Aid: aid, Name: "Other" + aid}
	}
	testutil.InstallAccounts(t, accts)
	testutil.SetLab(t, "9761", false)
	testutil.SetLab(t, "9762", false)
	for i := range base {
		testutil.SetLab(t, strconv.Itoa(9763+i), false)
	}
	clock := time.Date(2026, time.November, 24, 12, 0, 0, 0, time.FixedZone("JST", 9*3600))
	old := economy.NowFunc
	economy.NowFunc = func() time.Time { return clock }
	t.Cleanup(func() { economy.NowFunc = old })

	recvConn := inviteeSession(t, "sk-9762")
	senderConn := inviteeSession(t, "sk-9761")
	gwClient, stop := heartGateway(t)
	defer stop()

	sendTLUPHeart := func(pktNo byte, target uint64, counted bool) {
		t.Helper()
		frame := tlupDFrame(heartTestSession, 1, tlupClientEventKey("sk-9761", 9761, uint64(pktNo), heartEvent(target)))
		if _, err := gwClient.Write(frame); err != nil {
			t.Fatalf("write heart frame: %v", err)
		}
		if got := readFullDeadline(t, gwClient, 24); !bytes.Equal(got, tlupDFrame(heartTestSession, 1, []byte{0x08, pktNo})) {
			t.Fatalf("heart ack = %x", got)
		}
		if counted {
			expectHeartSent(t, gwClient, target)
		}
	}

	// Self-heart is rejected by HeartSend and must not push.
	sendTLUPHeart(1, 9761, false)
	expectNoSessionPush(t, senderConn)
	expectNoSessionPush(t, recvConn)

	// Valid heart pushes to receiver.
	sendTLUPHeart(2, 9762, true)
	op, txn, payload := readLOPush(t, recvConn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("first heart push op=%#02x txn=%d", op, txn)
	}
	assertPushNotiJSON(t, payload, "heart", strconv.FormatInt(clock.UnixMilli(), 10), "9761", "Sender sent you a Heart!", "HTR", 1, nil)

	// Immediate repeat to 9762 during cooldown is refused and must not push.
	sendTLUPHeart(3, 9762, false)
	expectNoSessionPush(t, recvConn)

	// After cooldown expires, another heart to 9762 pushes.
	clock = clock.Add(economy.HeartCooldown())
	sendTLUPHeart(4, 9762, true)
	op, txn, payload = readLOPush(t, recvConn)
	if op != loOpPush || txn != 0 {
		t.Fatalf("post-cooldown heart push op=%#02x txn=%d", op, txn)
	}
	assertPushNotiJSON(t, payload, "heart", strconv.FormatInt(clock.UnixMilli(), 10), "9761", "Sender sent you a Heart!", "HTR", 1, nil)

	// Exhaust remaining daily allowance to distinct targets on the current day; over-cap heart to a fresh target is refused.
	for i := 0; i < base-1; i++ {
		if sent, _ := economy.HeartSend("9761", strconv.Itoa(9763+i), clock); !sent {
			t.Fatalf("fill heart %d refused", i+2)
		}
	}
	sendTLUPHeart(99, uint64(9763+base-1), false)
	expectNoSessionPush(t, recvConn)
}

// TestNewsAlertBanners: every alert the server stores for another player's action shows its banner, with the entry a tap
// opens; a category the player switched off sends the push without text (no banner, badges still refresh).
func TestNewsAlertBanners(t *testing.T) {
	inviteAccounts(t, map[string]*store.Account{
		"na-9971": {AccessToken: "na-9971", SessionKey: "sk-na-9971", Aid: "9971", Name: "Alice"},
		"na-9972": {AccessToken: "na-9972", SessionKey: "sk-na-9972", Aid: "9972", Name: "Bob"},
	})
	conn := inviteeSession(t, "sk-na-9972")
	read := func() (catg, pType, ref, content string) {
		t.Helper()
		_, _, payload := readLOPush(t, conn)
		var got struct {
			Catg, Content string
			Params        struct{ PType, GiftBoxID string }
		}
		if err := json.Unmarshal(payload, &got); err != nil {
			t.Fatal(err)
		}
		return got.Catg, got.Params.PType, got.Params.GiftBoxID, got.Content
	}
	for _, tc := range []struct{ typ, tap, catg, pType, ref, content string }{
		{"DIARY_COMMENT_SAVE", "", "diary", "DCS", "77", "Alice left a comment in your Diary."},
		{"DIARY_STICKER_SAVE", "", "diary", "DSS", "77", "Alice left a sticker on your Diary."},
		{"DIARY_SCRAP", "88", "diary", "DSC", "88", "Alice shared your post."},
		{"GUESTBOOK_WRITE_SAVE", "", "guestbook", "GWS", "77", "Alice left a message in your Guestbook."},
		{"GUESTBOOK_COMMENT_SAVE", "", "guestbook", "GCS", "77", "Alice commented on your guestbook message."},
		{"GUESTBOOK_COMMENT_SAVE", "66", "guestbook", "GWS", "66", "Alice commented on a message in your Guestbook."},
		{"POSTBOX_RECEIVE", "", "postbox", "PBR", "", "Alice sent you a gift."},
		{"POSTBOX_OPEN", "", "postbox", "PBO", "", "Alice opened your gift."},
		{"CIRCLE_APPLY_JOIN", "", "circle", "CAJ", "", "Alice wants to join your Circle."},
		{"CIRCLE_INVITE_AVATAR", "", "circle", "CIA", "", "Alice invited you to a Circle."},
		{"CIRCLE_MEMBER_JOIN", "", "circle", "CMJ", "", "You're now a member of this Circle!"},
		{"CIRCLE_ACCEPT_INVITATION", "", "circle", "CAI", "", "Alice joined your Circle."},
		{"CIRCLE_CHANGE_MASTER", "", "circle", "CCM", "", "You are now the new Circle leader."},
	} {
		store.AddNewsAlert("9972", store.NewsAlert{Type: tc.typ, Actor: "9971", ActorName: "Alice", Ref: "77", Tap: tc.tap})
		if catg, pType, ref, content := read(); catg != tc.catg || pType != tc.pType || ref != tc.ref || content != tc.content {
			t.Errorf("%s: %s %s %q %q, want %s %s %q %q", tc.typ, catg, pType, ref, content, tc.catg, tc.pType, tc.ref, tc.content)
		}
	}

	store.AccountsMu.Lock()
	store.AccountByAidLocked("9972").Noti = &store.NotiConfig{On: map[string]bool{store.NotiNews: false}}
	store.AccountsMu.Unlock()
	store.AddNewsAlert("9972", store.NewsAlert{Type: "DIARY_COMMENT_SAVE", Actor: "9971", ActorName: "Alice", Ref: "77"})
	if _, _, _, content := read(); content != "" {
		t.Errorf("News is off, yet the banner says %q", content)
	}
	PushPetHeartNoti("9972", "9971", "Rex")
	if _, _, _, content := read(); content != "" {
		t.Errorf("News is off, yet the pet heart banner says %q", content)
	}
	PushNotice("9972", "Server news") // a staff notice has no switch
	if _, _, _, content := read(); content != "Server news" {
		t.Errorf("staff notice = %q", content)
	}
	store.AddNewsAlert("9972", store.NewsAlert{Type: "HEART_RECEIVE", Actor: "9971"}) // hearts send their own push
	expectNoSessionPush(t, conn)
}

// TestStaffNoticesReachMutedPlayers: a broadcast and a staff notice reach a player who switched notifications off, on the
// push type the client shows without asking the switch; the others keep "postbox".
func TestStaffNoticesReachMutedPlayers(t *testing.T) {
	inviteAccounts(t, map[string]*store.Account{
		"sn-9973": {AccessToken: "sn-9973", SessionKey: "sk-sn-9973", Aid: "9973", Name: "Off",
			Noti: &store.NotiConfig{On: map[string]bool{store.NotiOnline: false}}},
		"sn-9974": {AccessToken: "sn-9974", SessionKey: "sk-sn-9974", Aid: "9974", Name: "On"},
	})
	off, on := inviteeSession(t, "sk-sn-9973"), inviteeSession(t, "sk-sn-9974")
	check := func(conn net.Conn, catg, pType string) {
		t.Helper()
		_, _, payload := readLOPush(t, conn)
		var got struct {
			Catg, Content string
			Params        struct{ PType string }
		}
		if err := json.Unmarshal(payload, &got); err != nil || got.Catg != catg || got.Params.PType != pType || got.Content != "Hello" {
			t.Fatalf("push %s, want %s/%s", payload, catg, pType)
		}
	}
	done := make(chan int, 1)
	go func() { sent, _ := BroadcastBanner("Hello"); done <- sent }()
	// The two writes come in map order and a test pipe blocks its writer until it is read.
	other := make(chan struct{})
	go func() { defer close(other); check(on, "postbox", "PBO") }()
	check(off, "treasure_world", "IPC")
	<-other
	if sent := <-done; sent != 2 {
		t.Fatalf("sent = %d, want 2", sent)
	}
	go PushNotice("9973", "Hello")
	check(off, "treasure_world", "IPC")
}
