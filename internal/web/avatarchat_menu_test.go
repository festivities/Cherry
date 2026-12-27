package web

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// TestAvatarChatMenuRowAndBadge: the 1:1 chat has a MENU cell labelled Chat with a picture, and CHAT in badge/infos is 0
// without a session (the count itself is the talk list's, tested in lpn).
func TestAvatarChatMenuRowAndBadge(t *testing.T) {
	rows := homeIconRows()
	i := slices.IndexFunc(rows, func(r homeIconRow) bool { return r.LinkType == "goSomewhere(avatarChat)" })
	if i < 0 || rows[i].Name != "Chat" || rows[i].Image != "cherry/menu/messages.png" {
		t.Fatalf("no chat row in %+v", rows)
	}
	if rec := serve(t, http.MethodGet, "/v4/badge/infos/"); !strings.Contains(rec.Body.String(), `"CHAT":0`) {
		t.Fatalf("badge body %s has no CHAT 0", rec.Body.String())
	}
}
