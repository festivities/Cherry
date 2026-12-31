package lpn

import (
	"bytes"
	"encoding/binary"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/economy"
	"cherry/internal/opdata"
	"cherry/internal/testutil"
)

// tlupParamText is one ParamData: Name #1, Strvalue #4.
func tlupParamText(name, value string) []byte {
	return pbLen(pbLen(nil, 1, []byte(name)), 4, []byte(value))
}

func enterEvent(owner uint64) []byte { return tlupEventData(101, 1, tlupParamData("owner_aid", owner)) }

func finishedEvent(owner uint64, item string) []byte {
	return tlupEventData(101, 3, tlupParamData("owner_aid", owner), tlupParamText("item", item))
}

// choreFile publishes chores.json with cleaning at goal 2 and only the craving SIT.
func choreFile(t *testing.T) {
	t.Helper()
	body := strings.Replace(string(data.ChoresJSON), `"goal": 20`, `"goal": 2`, 1)
	body = strings.Replace(body, `["EAT", "SIT", "LIE", "WASH"]`, `["SIT"]`, 1)
	if _, err := opdata.Swap("chores.json", 1, []byte(body)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := opdata.Swap("chores.json", 0, nil); err != nil {
			t.Error(err)
		}
	})
}

// commandOf decodes a tc_questevent_push frame: the command id and its params as text.
func commandOf(t *testing.T, frame []byte) (id uint64, params map[string]any) {
	t.Helper()
	params = map[string]any{}
	field := func(b []byte, want uint64) (out []byte) {
		pbScan(b, func(f, _ uint64, d []byte) {
			if f == want && d != nil {
				out = d
			}
		})
		return out
	}
	command := field(field(frame[22:], 1), 1)
	pbScan(command, func(f, v uint64, d []byte) {
		switch f {
		case 2:
			id = v
		case 3:
			name, value, str, ok := tlupParam(d)
			if !ok {
				t.Fatalf("param %x", d)
			}
			params[name] = value
			if str != "" {
				params[name] = str
			}
		}
	})
	return id, params
}

// splitFrames cuts a byte stream into its length-prefixed frames.
func splitFrames(b []byte) (out [][]byte) {
	for len(b) >= 4 {
		n := 4 + int(binary.BigEndian.Uint32(b))
		out, b = append(out, b[:n]), b[n:]
	}
	return out
}

// TestRoomChoreFlow: entering a room shows the chores, the furniture's own chore is paid once per room, the goal brings the
// popup, and anything not on offer only loses its icon.
func TestRoomChoreFlow(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 9811, 9812))
	testutil.SetLab(t, "9811", false)
	choreFile(t)
	now := time.Date(2027, time.March, 3, 3, 0, 0, 0, time.UTC)
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	type command struct {
		id   uint64
		item any
	}
	syncs := 0
	do := func(event []byte) (out []command, frames [][]byte) {
		t.Helper()
		_, events, ok := tlupClientEvents(tlupClientEvent(9811, 3, event))
		if !ok || len(events) != 1 {
			t.Fatalf("event %x = %v, %v", event, events, ok)
		}
		rc := &recordConn{}
		if err := handleRoomEvent(&lockedConn{Conn: rc}, heartTestSession, 9811, events[0], now, func() error { syncs++; return nil }, logger); err != nil {
			t.Fatal(err)
		}
		frames = splitFrames(rc.out.Bytes())
		for _, f := range frames {
			id, params := commandOf(t, f)
			name := params["item"]
			if name == nil {
				name = params["quest_name"]
			}
			out = append(out, command{id, name})
		}
		return out, frames
	}
	shown := []command{{101, "CLEAN"}, {101, "WATER"}, {101, "SIT"}}
	if got, _ := do(enterEvent(9812)); !slices.Equal(got, shown) {
		t.Fatalf("enter = %v, want %v", got, shown)
	}
	got, frames := do(finishedEvent(9812, "RUTA0004S"))
	if !slices.Equal(got, []command{{103, "CLEAN"}}) || syncs != 1 {
		t.Fatalf("clean = %v, balance refreshes %d", got, syncs)
	}
	if _, p := commandOf(t, frames[0]); p["gem_reward"] != uint64(250) || p["quest_total_count"] != uint64(2) || p["quest_count"] != uint64(1) {
		t.Fatalf("command 103 = %v", p)
	}
	if got, _ := do(finishedEvent(9812, "RUTA0004S")); !slices.Equal(got, []command{{102, "CLEAN"}}) {
		t.Fatalf("a second clean in the same room = %v, want the icon gone and nothing paid", got)
	}
	if got, _ := do(finishedEvent(9812, "RUBE000KH")); !slices.Equal(got, []command{{102, "LIE"}}) {
		t.Fatalf("a bed for an avatar that wants to sit = %v", got)
	}
	for _, item := range []string{"RUWA000HR", "nonsense", ""} {
		if got, _ := do(finishedEvent(9812, item)); len(got) != 0 {
			t.Fatalf("item %q = %v", item, got)
		}
	}
	if got, _ := do(finishedEvent(9812, "RUCH0011X")); !slices.Equal(got, []command{{103, "SIT"}}) || syncs != 2 {
		t.Fatalf("sit = %v, balance refreshes %d", got, syncs)
	}
	// The next room: the craving is satisfied, cleaning reaches its goal.
	if got, _ := do(enterEvent(9811)); !slices.Equal(got, shown[:2]) {
		t.Fatalf("second room = %v", got)
	}
	syncs = 0
	got, frames = do(finishedEvent(9811, "RUGO007DR"))
	if !slices.Equal(got, []command{{103, "CLEAN"}, {109, "CLEAN"}}) || syncs != 0 {
		t.Fatalf("goal = %v, extra balance refreshes %d", got, syncs)
	}
	if _, p := commandOf(t, frames[1]); p["gem_reward"] != uint64(250) {
		t.Fatalf("command 109 = %v, want what this clean paid", p)
	}
	if got, _ := do(enterEvent(9812)); !slices.Equal(got, []command{{101, "WATER"}}) {
		t.Fatalf("room after the goal = %v", got)
	}
	// 2 cleans, 1 craving, 1 goal.
	if acc, _ := economy.QuestDetailByID("9811", 9391, now); acc.Status != 2 || acc.Current != 2 {
		t.Fatalf("quest row = %+v", acc)
	}
}

// TestRoomChoreOverTheGateway: the events of a logged-in client reach the chores, each request gets its packetNo reply
// first, and the client's quest list carries the progress.
func TestRoomChoreOverTheGateway(t *testing.T) {
	testutil.InstallAccounts(t, withLoginAccounts(nil, 9821, 9822))
	choreFile(t)
	d := func(msgid uint16, body []byte) []byte { return tlupDFrame(heartTestSession, msgid, body) }
	logs := gatewayLog(t, d(1, tlupClientEvent(9821, 1, enterEvent(9822))), d(1, tlupClientEvent(9821, 2, finishedEvent(9822, "RUPL0004M"))))
	for _, want := range []string{"cherry: chores shown aid=9821 [CLEAN WATER SIT]\n", "cherry: chore done aid=9821 chore=WATER gems=250 count=1/20 goal_gems=0\n"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log has no %q:\n%s", want, logs)
		}
	}
	rows := map[uint64][2]uint64{}
	pbScan(tlupQuestListBody(9821), func(f, _ uint64, q []byte) {
		if f != 2 {
			return
		}
		id, _ := protobufUintField(q, 1)
		master, _, _ := pbBytesField(q, 2)
		user, _, _ := pbBytesField(q, 3)
		goal, _ := protobufUintField(master, 13)
		count, _ := protobufUintField(user, 8)
		rows[id] = [2]uint64{count, goal}
	})
	if rows[2] != [2]uint64{0, 2} || rows[3] != [2]uint64{1, 20} {
		t.Fatalf("quest list = %v, want clean 0/2 and water 1/20", rows)
	}
	// Another account's events on this login are refused, so nobody works for somebody else.
	if logs := gatewayLog(t, d(1, tlupClientEventKey("nope", 9821, 1, enterEvent(9822)))); strings.Contains(logs, "chores shown") {
		t.Fatal("a wrong session key was served")
	}
}

func TestGroupedNumber(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 5000: "5,000", 1000000: "1,000,000"} {
		if got := groupedNumber(n); got != want {
			t.Errorf("groupedNumber(%d) = %q, want %q", n, got, want)
		}
	}
}
