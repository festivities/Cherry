package economy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// giftFixture: CUTO00001 (tops), CUHA00001 (hair) and RUCH00001 (chair) with art. Sender 9601 (Gems) and receiver 9602,
// linked by a friendship in state relation ("" = none; gifts need none). Aid "0" is an account that never made an
// avatar. Ledger lines go to the returned dir.
func giftFixture(t *testing.T, gems int64, relation string) (dir string) {
	t.Helper()
	shopFixture(t, map[string][]string{
		"dress/225000001":    {"dp.png"},
		"custom/224400001":   {"dp.png"},
		"interior/120400001": {"dp.png"},
	})
	testutil.InstallAccounts(t, map[string]*store.Account{
		"gs-send": {AccessToken: "gs-send", SessionKey: "sk", Aid: "9601", Name: "Sender", Gender: "FEMALE", Gems: gems},
		"gs-recv": {AccessToken: "gs-recv", SessionKey: "sk", Aid: "9602", Name: "Receiver", Gender: "MALE"},
		"gs-none": {AccessToken: "gs-none", SessionKey: "sk", Aid: "0", Name: "NoAvatar"},
	})
	testutil.SetLab(t, "9601", false)
	testutil.SetLab(t, "9602", false)
	dir = gachaLedgerDir(t)
	store.SocialMu.Lock()
	old := store.Friendships
	store.Friendships = nil
	if relation != "" {
		store.Friendships = []store.Friendship{{A: "9601", B: "9602", State: relation}}
	}
	store.SocialMu.Unlock()
	t.Cleanup(func() { store.SocialMu.Lock(); store.Friendships = old; store.SocialMu.Unlock() })
	return dir
}

func giftPost(token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v4/gift/send", strings.NewReader(body))
	req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	rec := httptest.NewRecorder()
	HandleGiftSend(rec, req)
	return rec
}

func giftBody(aid, code string, price int64, coinUnit, msg string) string {
	return fmt.Sprintf(`{"language":"ja","deviceType":"Android","receiveUser":{"aid":%q},"coinUnit":%q,"giftMessage":%q,`+
		`"itemType":"DRESS","items":[{"itemCode":%q,"price":%d}],"brandShopId":"","brandShopNo":"","cpId":""}`, aid, coinUnit, msg, code, price)
}

// giftReply decodes the result object of a gift reply.
func giftReply(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Result == nil {
		t.Fatalf("gift reply status %d body %q: %v", rec.Code, rec.Body.String(), err)
	}
	return out.Result
}

// giftState reads an account's Gems and mailbox under the account lock.
func giftState(aid string) (int64, []store.MailRow) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	return acc.Gems, slices.Clone(acc.Mail)
}

func giftList(t *testing.T, cat, special string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	HandleGiftShopList(rec, httptest.NewRequest(http.MethodGet, "/v4/shop/gift/list/"+cat+"/"+special, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("gift list %s/%s: status %d", cat, special, rec.Code)
	}
	return rec.Body.String()
}

// TestGiftListShape: DRESS and ROOM list their items as an array (Gems, sold now, art); FACE, GARDEN and unknown
// categories get the empty array; every SPECIAL lists the same rows.
func TestGiftListShape(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	giftFixture(t, 0, "accepted")
	const code = "CUTO00001"
	dress := giftList(t, "DRESS", "ALL")
	var out struct {
		Result struct {
			Items []map[string]any `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(dress), &out); err != nil {
		t.Fatalf("DRESS body %q: %v", dress, err)
	}
	if !strings.Contains(dress, `"items":[{`) {
		t.Fatalf("DRESS items is not a non-empty array: %s", dress)
	}
	var row map[string]any
	for _, it := range out.Result.Items {
		if it["itemCode"] == code {
			row = it
		}
	}
	if row == nil {
		t.Fatalf("DRESS lacks %s: %s", code, dress)
	}
	if want := giftPrice(code, dealsOn(NowFunc())); row["discountedPrice"] != float64(want) || row["paymentType"] != "GEM" || row["itemType"] != "DRESS" {
		t.Errorf("DRESS row %s = %v, want discountedPrice %d paymentType GEM itemType DRESS", code, row, want)
	}
	if strings.Contains(dress, "RUCH00001") {
		t.Errorf("DRESS lists a furniture item")
	}
	room := giftList(t, "ROOM", "ALL")
	if !strings.Contains(room, `"itemCode":"RUCH00001"`) || strings.Contains(room, code) {
		t.Errorf("ROOM = %s, want RUCH00001 only", room)
	}
	if got := giftList(t, "DRESS", "PREMIUM"); got != dress {
		t.Errorf("DRESS/PREMIUM differs from DRESS/ALL")
	}
	for _, cat := range []string{"FACE", "GARDEN", "BOGUS"} {
		if got := giftList(t, cat, "ALL"); got != emptyItems {
			t.Errorf("%s = %s, want %s", cat, got, emptyItems)
		}
	}
}

// giftPrices loads prices.json with the given gift_shop counts and no daily deals, until the test ends.
func giftPrices(t *testing.T, best, premium, daily int) {
	t.Helper()
	text := strings.Replace(string(data.PricesJSON), `"gift_shop": {"best": 20, "premium": 40, "daily": 120}`,
		fmt.Sprintf(`"gift_shop": {"best": %d, "premium": %d, "daily": %d}`, best, premium, daily), 1)
	text = strings.Replace(text, `"deals_per_kind": 3`, `"deals_per_kind": 0`, 1)
	if !strings.Contains(text, fmt.Sprintf(`"daily": %d}`, daily)) || !strings.Contains(text, `"deals_per_kind": 0`) {
		t.Fatal("prices.json no longer has the gift_shop or deals_per_kind line this test rewrites")
	}
	path := filepath.Join(t.TempDir(), "prices.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pricesFile.LoadFrom(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pricesFile.Reset)
}

// giftItems decodes a gift list into itemCode -> grade, in order.
func giftItems(t *testing.T, body string) (codes []string, grades map[string]string) {
	t.Helper()
	var out struct {
		Result struct {
			Items []map[string]any `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("gift list %q: %v", body, err)
	}
	grades = map[string]string{}
	for _, it := range out.Result.Items {
		code, _ := it["itemCode"].(string)
		if _, dup := grades[code]; dup {
			t.Fatalf("%s listed twice", code)
		}
		grades[code], _ = it["grade"].(string)
		codes = append(codes, code)
	}
	return codes, grades
}

// TestGiftShopSelection: the list is bounded by gift_shop: the most-wished items first as BEST, then animated items as
// PREMIUM (the client's PREMIUM and BEST tabs match grade exactly), then the daily pick; each item once.
func TestGiftShopSelection(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	files := map[string][]string{"interior/120400001": {"dp.png"}, "dress/225000007": {"dp.png", "x.aniproj"}}
	for i := 1; i <= 6; i++ {
		files[fmt.Sprintf("dress/22500000%d", i)] = []string{"dp.png"}
	}
	shopFixture(t, files)
	testutil.InstallAccounts(t, map[string]*store.Account{
		"w1": {AccessToken: "w1", Aid: "9701", Wishes: []string{"CUTO00003", "CUTO00005"}},
		"w2": {AccessToken: "w2", Aid: "9702", Wishes: []string{"CUTO00005"}},
	})
	giftPrices(t, 1, 1, 2)
	codes, grades := giftItems(t, giftList(t, "DRESS", "ALL"))
	if len(codes) != 4 || codes[0] != "CUTO00005" || grades["CUTO00005"] != giftGradeBest || codes[1] != "CUTO00007" || grades["CUTO00007"] != giftGradePremium {
		t.Fatalf("DRESS = %v %v, want the most-wished CUTO00005 (BEST), the animated CUTO00007 (PREMIUM), then 2 daily picks", codes, grades)
	}
	for _, code := range codes[2:] {
		if grades[code] != giftGradeNormal {
			t.Errorf("daily pick %s grade %q, want %q", code, grades[code], giftGradeNormal)
		}
	}
	if again, _ := giftItems(t, giftList(t, "DRESS", "BEST")); !slices.Equal(again, codes) {
		t.Errorf("DRESS/BEST = %v, want the same rows as ALL %v (the client filters by grade)", again, codes)
	}
	if room, _ := giftItems(t, giftList(t, "ROOM", "ALL")); !slices.Equal(room, []string{"RUCH00001"}) {
		t.Errorf("ROOM = %v, want RUCH00001", room)
	}
	giftPrices(t, 0, 0, 0)
	if codes, _ := giftItems(t, giftList(t, "DRESS", "ALL")); len(codes) != 0 {
		t.Errorf("all counts 0 = %v, want no rows", codes)
	}
}

// TestGiftItemDetail: the wish list's gift button asks shop/gift/item/detail/<code> and opens the send popup from its
// result object; anything that cannot be gifted stays 404.
func TestGiftItemDetail(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	giftFixture(t, 0, "accepted")
	get := func(method, code string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		HandleGiftItemDetail(rec, httptest.NewRequest(method, "/v4/shop/gift/item/detail/"+code, nil))
		return rec
	}
	const code = "CUTO00001"
	rec := get(http.MethodGet, code)
	res := giftReply(t, rec)
	want := giftPrice(code, dealsOn(NowFunc()))
	if rec.Code != http.StatusOK || res["itemCode"] != code || res["itemId"] != float64(225000001) || res["discountedPrice"] != float64(want) ||
		res["paymentType"] != "GEM" || res["selling"] != true || res["itemName"] == "" || res["representImagePath"] != "" {
		t.Fatalf("detail = %d %v", rec.Code, res)
	}
	for _, c := range []struct{ method, code string }{{http.MethodGet, "GULS00003"}, {http.MethodGet, "BOGUS"}, {http.MethodGet, ""}, {http.MethodPost, code}} {
		if rec := get(c.method, c.code); rec.Code != http.StatusNotFound {
			t.Errorf("%s %q = %d, want 404", c.method, c.code, rec.Code)
		}
	}
}

// TestGiftSendHappy: the price is charged in Gems on the sender's ledger and the item lands in the receiver's
// mailbox with the sender's name and the gift message; the reply carries the sender's new balance.
func TestGiftSendHappy(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	dir := giftFixture(t, 1000, "accepted")
	const code = "CUTO00001"
	want := giftPrice(code, dealsOn(NowFunc()))
	banners := testutil.CaptureBanners(t)
	rec := giftPost("gs-send", giftBody("9602", code, want, "GEM", "enjoy"))
	res := giftReply(t, rec)
	if !slices.Equal(*banners, []string{"9602 POSTBOX_RECEIVE "}) {
		t.Errorf("banners %q, want one for the receiver", *banners)
	}
	if rec.Code != http.StatusOK || res["balance"] != float64(1000-want) || res["balanceUnit"] != "GEM" {
		t.Fatalf("send = %d %v, want 200 balance %d GEM", rec.Code, res, 1000-want)
	}
	if gems, _ := giftState("9601"); gems != 1000-want {
		t.Errorf("sender gems = %d, want %d", gems, 1000-want)
	}
	_, mail := giftState("9602")
	if len(mail) != 1 || mail[0].Type != store.MailTypeItem || mail[0].Item != code || mail[0].Message != "enjoy" || mail[0].Sender != "Sender" || !mail[0].Gift {
		t.Fatalf("receiver mail = %+v, want one item %s from Sender saying enjoy", mail, code)
	}
	lines := gachaLedger(t, dir)
	if len(lines) != 1 || lines[0].Aid != "9601" || lines[0].Currency != "gems" || lines[0].Delta != -want {
		t.Errorf("ledger = %+v, want one gems line of %d for 9601", lines, -want)
	}
}

// TestGiftSendRefusals: each refusal answers 200 with result.errorCode and changes neither side.
func TestGiftSendRefusals(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	const code = "CUTO00001"
	const cash = "GULS00003" // a listed Garden landscape: Cash only
	cases := []struct {
		name, relation, aid, code, coin string
		gems, off                       int64 // off: the price sent, relative to the current price
		errCode                         string
	}{
		{"receiver with no avatar (Aid 0)", "", "0", code, "GEM", 1000, 0, errUnknown},
		{"synthetic friend has no account", "accepted", store.FriendAID, code, "GEM", 1000, 0, errUnknown},
		{"self", "accepted", "9601", code, "GEM", 1000, 0, errUnknown},
		{"wrong price", "accepted", "9602", code, "GEM", 1000, 1, errUpdated},
		{"Cash coin unit", "accepted", "9602", code, "CASH", 1000, 0, errUnknown},
		{"Cash landscape", "accepted", "9602", cash, "GEM", 1000, 0, errUnknown},
		{"not enough Gems", "accepted", "9602", code, "GEM", 0, 0, errNoMoney},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			giftFixture(t, tc.gems, tc.relation) // the catalog (and so the deal set) is read after the fixture
			want := giftPrice(code, dealsOn(NowFunc()))
			rec := giftPost("gs-send", giftBody(tc.aid, tc.code, want+tc.off, tc.coin, "hi"))
			res := giftReply(t, rec)
			if rec.Code != http.StatusOK || res["errorCode"] != tc.errCode {
				t.Fatalf("reply = %d %v, want 200 errorCode %s", rec.Code, res, tc.errCode)
			}
			if gems, _ := giftState("9601"); gems != tc.gems {
				t.Errorf("sender gems = %d, want %d unchanged", gems, tc.gems)
			}
			if _, mail := giftState("9602"); len(mail) != 0 {
				t.Errorf("receiver mail = %+v, want none", mail)
			}
			if _, mail := giftState("0"); len(mail) != 0 {
				t.Errorf("no-avatar account mail = %+v, want none", mail)
			}
		})
	}
}

// TestGiftSendStrangerDeliveredAndBlockHidesMessage: a non-friend's gift is delivered and paid. The receiver's postbox
// list shows the message, an empty one once the receiver blocks the sender (and the message again after unblocking);
// the stored row keeps the message throughout.
func TestGiftSendStrangerDeliveredAndBlockHidesMessage(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	giftFixture(t, 1000, "")
	const code = "CUTO00001"
	want := giftPrice(code, dealsOn(NowFunc()))
	rec := giftPost("gs-send", giftBody("9602", code, want, "GEM", "hello stranger"))
	if res := giftReply(t, rec); rec.Code != http.StatusOK || res["balance"] != float64(1000-want) {
		t.Fatalf("stranger gift = %d %v, want 200 balance %d", rec.Code, res, 1000-want)
	}
	if gems, _ := giftState("9601"); gems != 1000-want {
		t.Fatalf("sender gems = %d, want %d paid", gems, 1000-want)
	}
	postbox := func() (content string, fromBlocked bool) {
		list := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v4/postbox/list", nil)
		req.Header.Set("Cookie", `AV_AUTH="gs-recv"`)
		handleMailList(list, req)
		var out struct {
			Result struct {
				Items []struct {
					Content     string `json:"content"`
					FromBlocked bool   `json:"fromBlocked"`
				} `json:"items"`
			} `json:"result"`
		}
		if err := json.Unmarshal(list.Body.Bytes(), &out); err != nil || list.Code != http.StatusOK || len(out.Result.Items) != 1 {
			t.Fatalf("postbox list = %d %s", list.Code, list.Body.String())
		}
		return out.Result.Items[0].Content, out.Result.Items[0].FromBlocked
	}
	if got, from := postbox(); got != "hello stranger" || from {
		t.Fatalf("content = %q fromBlocked = %v, want the message", got, from)
	}
	setBlocked := func(blocked []string) {
		store.AccountsMu.Lock()
		defer store.AccountsMu.Unlock()
		store.AccountByAidLocked("9602").Blocked = blocked
	}
	setBlocked([]string{"9601"})
	if got, from := postbox(); got != "" || !from {
		t.Fatalf("blocked sender content = %q fromBlocked = %v, want empty and true", got, from)
	}
	if _, mail := giftState("9602"); len(mail) != 1 || mail[0].Message != "hello stranger" {
		t.Fatalf("stored mail = %+v, want the message kept", mail)
	}
	setBlocked(nil)
	if got, from := postbox(); got != "hello stranger" || from {
		t.Fatalf("unblocked content = %q fromBlocked = %v, want the message again", got, from)
	}
	setBlocked([]string{"9601"})
	banners := testutil.CaptureBanners(t)
	if giftPost("gs-send", giftBody("9602", code, want, "GEM", "hi")); len(*banners) != 0 {
		t.Fatalf("a blocked sender's gift showed %q", *banners)
	}
	if _, mail := giftState("9602"); len(mail) != 2 {
		t.Fatalf("%d mails, want the second gift delivered", len(mail))
	}
}

// TestGiftSendMailboxFullRollsBack: a full receiver mailbox refuses the gift and the sender keeps the Gems.
func TestGiftSendMailboxFullRollsBack(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	giftFixture(t, 1000, "accepted")
	store.AccountsMu.Lock()
	recv := store.AccountByAidLocked("9602")
	for i := range MailMaxRows() {
		recv.Mail = append(recv.Mail, store.MailRow{Seq: int64(i + 1), Type: store.MailTypeGems, Amount: 1, Expires: NowFunc().Add(time.Hour).UnixMilli()})
	}
	store.AccountsMu.Unlock()
	const code = "CUTO00001"
	rec := giftPost("gs-send", giftBody("9602", code, giftPrice(code, dealsOn(NowFunc())), "GEM", ""))
	if res := giftReply(t, rec); res["errorCode"] != errUnknown {
		t.Fatalf("reply = %v, want errorCode %s", res, errUnknown)
	}
	if gems, _ := giftState("9601"); gems != 1000 {
		t.Errorf("sender gems = %d after a refused gift, want 1000", gems)
	}
}

// claimMail receives one item mail as the receiver 9602 and returns the ledger lines.
func claimMail(t *testing.T, row store.MailRow) []store.LedgerLine {
	t.Helper()
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	lines, err := receiveLocked(store.AccountByAidLocked("9602"), row)
	if err != nil {
		t.Fatalf("claim %s: %v", row.Item, err)
	}
	return lines
}

// giftRecycle posts a closet (interior false) or room recycle as the token's account.
func giftRecycle(token string, interior bool, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
	rec := httptest.NewRecorder()
	handleRecycle(interior)(rec, req)
	return rec
}

// TestGiftClaimPaysNothing: a player's gift pays no sell-back when claimed, owned or not. An unowned gift is granted
// marked, so it recycles for nothing (the closet keeps it, the room keeps it). Staff mail (Gift false) still pays
// sell-back for a duplicate.
func TestGiftClaimPaysNothing(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	const cloth, furn = "CUTO00001", "RUCH00001"
	mail := func(code string, gift bool) store.MailRow {
		return store.MailRow{Seq: 1, Type: store.MailTypeItem, Item: code, Gift: gift, Expires: NowFunc().Add(time.Hour).UnixMilli()}
	}
	t.Run("unowned clothing gift: granted, sells for 0 Gems", func(t *testing.T) {
		giftFixture(t, 0, "accepted")
		if lines := claimMail(t, mail(cloth, true)); len(lines) != 0 {
			t.Fatalf("claim lines %+v, want none", lines)
		}
		store.AccountsMu.Lock()
		recv := store.AccountByAidLocked("9602")
		owned := slices.Contains(store.AccountOwnedCodes(recv), cloth)
		price, _ := ClosetPrice(recv.PaidPrices, cloth)
		store.AccountsMu.Unlock()
		if !owned || price != 0 {
			t.Fatalf("owned = %v closet price = %d, want owned at 0", owned, price)
		}
		rec := giftRecycle("gs-recv", false, `{"recycleItems":[{"invenSeq":"1","itemCode":"`+cloth+`","count":1,"exepectedPrice":"1","price":"1"}]}`)
		res := giftReply(t, rec)
		if invalid, _ := res["invalidItems"].([]any); rec.Code != http.StatusOK || len(invalid) != 0 || res["balance"] != float64(0) {
			t.Fatalf("recycle = %d %v, want the gift sold for nothing (no invalidItems: they loop the client) at balance 0", rec.Code, res)
		}
		store.AccountsMu.Lock()
		recv = store.AccountByAidLocked("9602")
		owned, marked := slices.Contains(store.AccountOwnedCodes(recv), cloth), recv.PaidPrices[cloth] != 0
		store.AccountsMu.Unlock()
		if owned || marked {
			t.Errorf("after the recycle owned = %v, gift marker left = %v, want the gift gone with its marker", owned, marked)
		}
	})
	t.Run("unowned furniture gift: granted with paid marker, recycles for nothing", func(t *testing.T) {
		giftFixture(t, 0, "accepted")
		if lines := claimMail(t, mail(furn, true)); len(lines) != 0 {
			t.Fatalf("claim lines %+v, want none", lines)
		}
		store.AccountsMu.Lock()
		var it store.RoomItem
		for _, ri := range store.AccountByAidLocked("9602").RoomItems {
			if ri.Cd == furn {
				it = ri
			}
		}
		store.AccountsMu.Unlock()
		if it.Cd == "" || it.Paid >= 0 {
			t.Fatalf("granted room item = %+v, want %s with a negative paid marker", it, furn)
		}
		if p, _ := RoomItemPrice(it); p != 0 {
			t.Errorf("room price of the gift = %d, want 0", p)
		}
	})
	t.Run("owned clothing gift: claim succeeds, pays nothing", func(t *testing.T) {
		giftFixture(t, 0, "accepted")
		store.AccountsMu.Lock()
		store.AccountByAidLocked("9602").InventoryCodes = []string{cloth}
		store.AccountsMu.Unlock()
		if lines := claimMail(t, mail(cloth, true)); len(lines) != 0 {
			t.Errorf("claim lines %+v, want none", lines)
		}
		if gems, _ := giftState("9602"); gems != 0 {
			t.Errorf("receiver gems = %d, want 0", gems)
		}
		if got := store.AccountOwnedCodes(store.AccountByAidLocked("9602")); len(got) != 1 {
			t.Errorf("owned = %v, want the one code it had", got)
		}
	})
	t.Run("staff mail duplicate still pays sell-back", func(t *testing.T) {
		giftFixture(t, 0, "accepted")
		store.AccountsMu.Lock()
		store.AccountByAidLocked("9602").InventoryCodes = []string{cloth}
		store.AccountsMu.Unlock()
		if lines := claimMail(t, mail(cloth, false)); len(lines) != 1 {
			t.Fatalf("claim lines %+v, want one sell-back line", lines)
		}
		if gems, _ := giftState("9602"); gems != sellBackGems(cloth) {
			t.Errorf("receiver gems = %d, want sell-back %d", gems, sellBackGems(cloth))
		}
	})
}

// TestGiftSendRefusesHumanOnlyToAnimal: an animal friend cannot wear human items, so a gift of one is refused before
// any Gem moves (the receiver gets nothing); hair to a human goes through.
func TestGiftSendRefusesHumanOnlyToAnimal(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	for _, c := range []struct {
		name, gender, code string
		ok                 bool
	}{
		{"hair to a human friend", "MALE", "CUHA00001", true},
		{"hair to an animal friend", "ANIMAL", "CUHA00001", false},
		{"top to an animal friend", "ANIMAL", "CUTO00001", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			giftFixture(t, 1000, "accepted")
			store.AccountsMu.Lock()
			store.AccountByAidLocked("9602").Gender = c.gender
			store.AccountsMu.Unlock()
			want := giftPrice(c.code, dealsOn(NowFunc()))
			res := giftReply(t, giftPost("gs-send", giftBody("9602", c.code, want, "GEM", "hi")))
			gems, mail := giftState("9601")
			_, recvMail := giftState("9602")
			if c.ok {
				if res["errorCode"] != nil || gems != 1000-want || len(recvMail) != 1 {
					t.Fatalf("send = %v, sender gems %d, receiver mail %d: want the gift through", res, gems, len(recvMail))
				}
				return
			}
			if res["errorCode"] != errUnknown || gems != 1000 || len(mail) != 0 || len(recvMail) != 0 {
				t.Fatalf("send = %v, sender gems %d, receiver mail %d: want errorCode %s, no charge, no mail", res, gems, len(recvMail), errUnknown)
			}
		})
	}
}

// TestGiftListShowsTheViewersSpecies: the Gift Shop lists human clothes to a human, animal clothes to an animal and the
// same furniture to both.
func TestGiftListShowsTheViewersSpecies(t *testing.T) {
	phaseEClock(t, time.Date(2026, time.October, 28, 12, 0, 0, 0, time.UTC))
	giftFixture(t, 0, "")
	shopFixture(t, map[string][]string{"dress/225000001": {"dp.png"}, "dress/235000001": {"dp.png"}, "interior/120400001": {"dp.png"}})
	for _, c := range []struct{ gender, sees, not string }{{"MALE", "CUTO00001", "CATO00001"}, {"ANIMAL", "CATO00001", "CUTO00001"}} {
		store.AccountsMu.Lock()
		store.AccountByAidLocked("9601").Gender = c.gender
		store.AccountsMu.Unlock()
		list := func(cat string) string {
			req := httptest.NewRequest(http.MethodGet, "/v4/shop/gift/list/"+cat+"/ALL", nil)
			req.Header.Set("Cookie", `AV_AUTH="gs-send"`)
			rec := httptest.NewRecorder()
			HandleGiftShopList(rec, req)
			return rec.Body.String()
		}
		if got := list("DRESS"); !strings.Contains(got, c.sees) || strings.Contains(got, c.not) {
			t.Errorf("%s DRESS = %s, want %s and no %s", c.gender, got, c.sees, c.not)
		}
		if got := list("ROOM"); !strings.Contains(got, "RUCH00001") {
			t.Errorf("%s ROOM = %s", c.gender, got)
		}
	}
}
