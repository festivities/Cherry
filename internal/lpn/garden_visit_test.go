package lpn

import (
	"encoding/binary"
	"io"
	"log"
	"net"
	"testing"

	"cherry/internal/economy"
	"cherry/internal/store"
)

// TestGardenVisitFriendsOnly: a stranger's visit to a Garden with "Allow everyone to visit" off is refused with the result
// that sends the client home; friends, everyone at an open Garden and the owner come in.
func TestGardenVisitFriendsOnly(t *testing.T) {
	inviteAccounts(t, map[string]*store.Account{
		"gv-1": {AccessToken: "gv-1", SessionKey: "sk-gv-1", Aid: "9951", Name: "Owner", Privacy: map[string]bool{store.PrivacyVisit: false}},
		"gv-2": {AccessToken: "gv-2", SessionKey: "sk-gv-2", Aid: "9952", Name: "Friend"},
		"gv-3": {AccessToken: "gv-3", SessionKey: "sk-gv-3", Aid: "9953", Name: "Stranger"},
	})
	store.SocialMu.Lock()
	old := store.Friendships
	store.Friendships = []store.Friendship{{A: "9952", B: "9951", State: "accepted"}}
	store.SocialMu.Unlock()
	t.Cleanup(func() { store.SocialMu.Lock(); store.Friendships = old; store.SocialMu.Unlock() })

	gardenSpotList("9951", economy.DefaultGardenMap()) // builds the item catalog, which takes longer than a read below waits
	for _, c := range []struct {
		viewer, owner uint64
		want          uint64
	}{{9951, 9951, 197377}, {9952, 9951, 197377}, {9953, 9951, gardenEnterRefused}, {9953, 9952, 197377}} {
		server, client := net.Pipe()
		done := make(chan struct{})
		go func() { observeConn(server, GatewayAddr, log.New(io.Discard, "", 0)); close(done) }()
		readFullDeadline(t, client, len(sessionBanner))
		read := func() []byte {
			head := readFullDeadline(t, client, 4)
			return append(head, readFullDeadline(t, client, int(binary.BigEndian.Uint32(head)))...)
		}
		for _, f := range [][]byte{gwFrame(10, 0, loginFor(c.viewer)), gwFrame(10, 1, pbVar(nil, 1, c.owner))} {
			if _, err := client.Write(f); err != nil {
				t.Fatal(err)
			}
			if f[15] == 0 {
				read() // the login reply
			}
		}
		reply := read()
		if vars, _ := pbFields(t, reply[16:]); vars[1] != c.want || binary.BigEndian.Uint16(reply[14:16]) != 1 {
			t.Errorf("%d visits %d: result %d, want %d", c.viewer, c.owner, vars[1], c.want)
		}
		_ = client.Close()
		<-done
	}
}
