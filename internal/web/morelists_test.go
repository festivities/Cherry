package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// moreRows decodes a {"result":[...]} reply into raw key maps, so each value's JSON kind can be checked.
func moreRows(t *testing.T, body []byte) []map[string]json.RawMessage {
	t.Helper()
	var env struct {
		Result []map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("reply %s: %v", body, err)
	}
	return env.Result
}

// jsonKind names the JSON type of a raw value: string, number, bool, object, array or null.
func jsonKind(raw json.RawMessage) string {
	switch {
	case len(raw) == 0:
		return "missing"
	case raw[0] == '"':
		return "string"
	case raw[0] == '{':
		return "object"
	case raw[0] == '[':
		return "array"
	case raw[0] == 't' || raw[0] == 'f':
		return "bool"
	case raw[0] == 'n':
		return "null"
	default:
		return "number"
	}
}

// checkKinds fails unless row has exactly the keys in want, each with its JSON kind.
func checkKinds(t *testing.T, row map[string]json.RawMessage, want map[string]string) {
	t.Helper()
	if len(row) != len(want) {
		t.Fatalf("row has %d keys, want %d: %v", len(row), len(want), row)
	}
	for key, kind := range want {
		if got := jsonKind(row[key]); got != kind {
			t.Fatalf("%s is %s, want %s (row %s)", key, got, kind, row[key])
		}
	}
}

func serveWithBody(t *testing.T, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	NewMux().ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func TestMoreGameListShapeAndTapTargets(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/home/sublist/game/Android")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	rows := moreRows(t, rec.Body.Bytes())
	wantIDs := []string{"lp_sq", "lp_rmchat"}
	if len(rows) != len(wantIDs) {
		t.Fatalf("%d rows, want %d", len(rows), len(wantIDs))
	}
	for i, row := range rows {
		checkKinds(t, row, map[string]string{
			"id": "string", "name": "string", "image": "string", "flag": "string",
			"gameType": "string", "desc": "string", "dispPeriod": "string", "fileSize": "number",
		})
		var id string
		if err := json.Unmarshal(row["id"], &id); err != nil || id != wantIDs[i] {
			t.Fatalf("row %d id %s, want %s", i, row["id"], wantIDs[i])
		}
		if gt := string(row["gameType"]); gt != `"gamelink"` {
			t.Fatalf("row %s gameType %s, want gamelink", id, gt)
		}
		// A tap requests playhome/games/<id>?deviceType=Android with the same id string; Cherry must answer it.
		if tap := serve(t, http.MethodGet, "/v4/playhome/games/"+id+"?deviceType=Android"); tap.Code != http.StatusOK {
			t.Fatalf("tap target for %s: status %d", id, tap.Code)
		}
	}
	if rec := serve(t, http.MethodPost, "/v4/home/sublist/game/Android"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST status %d, want 404", rec.Code)
	}
}

func TestMoreShopListShapeAndLinks(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/home/sublist/shop/10.1.0.0/Android.nhn?parentIconId=")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	rows := moreRows(t, rec.Body.Bytes())
	if len(rows) != len(moreShopLinks) {
		t.Fatalf("%d rows, want %d", len(rows), len(moreShopLinks))
	}
	for i, row := range rows {
		checkKinds(t, row, map[string]string{
			"id": "number", "name": "string", "image": "string", "flag": "string",
			"linkType": "string", "link": "string", "nMarkTimestamp": "string",
			"nMark": "bool", "delimiter": "bool", "desc": "string",
		})
		var link string
		if err := json.Unmarshal(row["linkType"], &link); err != nil || link != moreShopLinks[i] {
			t.Fatalf("row %d linkType %s, want %s", i, row["linkType"], moreShopLinks[i])
		}
		if !slices.Contains(homeLinks, link) {
			t.Fatalf("row %d linkType %s is not a home menu row", i, link)
		}
		if string(row["link"]) != `""` || string(row["nMarkTimestamp"]) != `""` {
			t.Fatalf("row %d link %s nMarkTimestamp %s, want empty", i, row["link"], row["nMarkTimestamp"])
		}
	}
}

func TestMoreListsAnswerTheIOSSpellings(t *testing.T) {
	for android, ios := range map[string]string{
		"/v4/home/sublist/game/Android":                            "/v4/home/sublist/game/iPhone",
		"/v4/home/sublist/shop/10.1.0.0/Android.nhn?parentIconId=": "/v4/home/sublist/shop/10.1.0/iPhone.nhn?parentIconId=",
	} {
		a, i := serve(t, http.MethodGet, android), serve(t, http.MethodGet, ios)
		if i.Code != http.StatusOK || i.Body.String() != a.Body.String() {
			t.Fatalf("%s: status %d, body differs from %s", ios, i.Code, android)
		}
	}
}

// TestMoreEventListHasTreasureWorld: the EVENT screen's one row opens Treasure World, which the MENU no longer shows; both
// pictures are set (an empty one draws the client's error banner).
func TestMoreEventListHasTreasureWorld(t *testing.T) {
	for _, tail := range []string{"en/10.1.0.0/Android.nhn", "ja/10.1.0/iPhone.nhn"} {
		rec := serve(t, http.MethodGet, "/v4/noti/event/"+tail)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", tail, rec.Code)
		}
		rows := moreRows(t, rec.Body.Bytes())
		if len(rows) != 1 {
			t.Fatalf("%s: %d rows, want 1", tail, len(rows))
		}
		checkKinds(t, rows[0], map[string]string{
			"id": "number", "title": "string", "description": "string", "image": "string", "eventPeriodTxt": "string",
			"linkType": "string", "link": "string", "icnImage": "string", "dispStartYmdt": "string",
			"eventPeriodStartYmdt": "string", "eventPeriodEndYmdt": "string",
		})
		if string(rows[0]["linkType"]) != `"goSomewhere(treasureWorld)"` || string(rows[0]["title"]) != `"Treasure World"` ||
			string(rows[0]["image"]) == `""` || string(rows[0]["icnImage"]) == `""` {
			t.Fatalf("event row %s", rec.Body)
		}
	}
	if slices.Contains(menuFile.Get().Menu, "goSomewhere(treasureWorld)") {
		t.Fatal("Treasure World is on the MENU too")
	}
	if rec := serve(t, http.MethodGet, "/v4/noti/event/en/Android.nhn"); rec.Code != http.StatusNotFound {
		t.Fatalf("path without version: status %d, want 404", rec.Code)
	}
}

// TestMenuCellsAreServedScreens: every cell is a link type Cherry serves, none twice on one screen, and the staff Garden
// buttons still offer the screens the MENU no longer shows.
func TestMenuCellsAreServedScreens(t *testing.T) {
	for _, links := range [][]string{menuFile.Get().Menu, moreShopLinks} {
		seen := map[string]bool{}
		for _, link := range links {
			if !slices.Contains(homeLinks, link) || seen[link] {
				t.Fatalf("%s is unknown or listed twice", link)
			}
			seen[link] = true
		}
	}
	if n := len(MenuLinks()); n != len(homeLinks) {
		t.Fatalf("the staff page offers %d screens, want %d", n, len(homeLinks))
	}
}

// TestFashionistaScreensSayNoContest: the MENU cell opens the client's own intro, contest list, Hall of Fame and points
// screens with nothing in them; the hint list stays 404 (its reply crashed the client).
func TestFashionistaScreensSayNoContest(t *testing.T) {
	for path, want := range map[string]string{
		"/v4/contest/fashionista/intro":         `{"result":{"grade":0,"point":"0"}}`,
		"/v4/contest/fashionista/info/en":       `{"result":[]}`,
		"/v4/contest/fashionista/honor/list/en": `{"result":[]}`,
		"/v4/contest/fashionista/point/detail":  `{"result":{"pointInfo":{"grade":0,"point":"0"},"rewardInfoList":[]}}`,
	} {
		if rec := serve(t, http.MethodGet, path); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status %d body %s", path, rec.Code, rec.Body)
		}
	}
	if rec := serve(t, http.MethodGet, "/v4/contest/fashionista/hint/flag/list"); rec.Code != http.StatusNotFound {
		t.Fatalf("hint list: status %d, want 404", rec.Code)
	}
}

// TestEventReddotAndSettingMain: the 600 s badge tick's two routes answer for Android and iPhone; other shapes stay 404.
func TestEventReddotAndSettingMain(t *testing.T) {
	for path, want := range map[string]string{
		"/v4/noti/event/reddot/count/en/10.1.0.0/Android/0.nhn":          eventReddotBody,
		"/v4/noti/event/reddot/count/ja/10.1.0/iPhone/1763700000000.nhn": eventReddotBody,
		"/v4/setting/Android/0":            settingMainBody,
		"/v4/setting/iPhone/1763700000000": settingMainBody,
	} {
		if rec := serve(t, http.MethodGet, path); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("%s: status %d body %s", path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{
		"/v4/noti/event/reddot/count/en/10.1.0.0/Windows/0.nhn",
		"/v4/noti/event/reddot/count/en/10.1.0.0/Android/x.nhn",
		"/v4/noti/event/reddot/count/en/10.1.0.0/Android/0",
		"/v4/setting/Windows/0",
		"/v4/setting/Android/abc",
	} {
		if rec := serve(t, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 404", path, rec.Code)
		}
	}
	if rec := serve(t, http.MethodPost, "/v4/setting/Android/0"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST setting main: status %d, want 404", rec.Code)
	}
}

func TestInviteInfoHasEmptyURLString(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/friends/invitation/info")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var env struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("reply %s: %v", rec.Body, err)
	}
	checkKinds(t, env.Result, map[string]string{"inviteUrl": "string"})
	if string(env.Result["inviteUrl"]) != `""` {
		t.Fatalf("inviteUrl %s, want empty", env.Result["inviteUrl"])
	}
}

func TestTimemagicCountHasNumbers(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/timemagic/count")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var env struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("reply %s: %v", rec.Body, err)
	}
	checkKinds(t, env.Result, map[string]string{"magicPowderCount": "number", "stampCount": "number"})
}

func TestSessionStatusEchoesAidsInOrder(t *testing.T) {
	rec := serveWithBody(t, http.MethodPost, "/v4/session/status", `["1002","1001"]`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	rows := moreRows(t, rec.Body.Bytes())
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}
	for i, want := range []string{"1002", "1001"} {
		checkKinds(t, rows[i], map[string]string{"avatarId": "string", "busy": "bool", "online": "bool"})
		if string(rows[i]["avatarId"]) != `"`+want+`"` {
			t.Fatalf("row %d avatarId %s, want %s", i, rows[i]["avatarId"], want)
		}
	}
	if rec := serveWithBody(t, http.MethodPost, "/v4/session/status", `[]`); rec.Body.String() != `{"result":[]}` {
		t.Fatalf("empty request body %s", rec.Body)
	}
	if rec := serveWithBody(t, http.MethodPost, "/v4/session/status", `{"avatarId":"1002"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("object body status %d, want 400", rec.Code)
	}
	if rec := serveWithBody(t, http.MethodPost, "/v4/session/status", `["10x2"]`); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric aid status %d, want 400", rec.Code)
	}
	if rec := serve(t, http.MethodGet, "/v4/session/status"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET status %d, want 404", rec.Code)
	}
}
