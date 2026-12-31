package economy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
)

// TestPricesExcludeValidation verifies prices.json's optional exclude list accepts sellable codes, accepts legacy
// prices.json without the key, and refuses non-sellable or malformed codes.
func TestPricesExcludeValidation(t *testing.T) {
	// Legacy document without "exclude" stays valid.
	without := strings.Replace(string(data.PricesJSON), `"exclude": [],`, "", 1)
	if _, err := opdata.Decode([]byte(without), checkPrices); err != nil {
		t.Fatalf("prices.json without exclude refused: %v", err)
	}
	// Valid human + animal head accessory codes (Event Count Down Festival Hat pair).
	withHats := mutateDefault(t, data.PricesJSON, `"exclude": []`, `"exclude": ["CUAH004J8", "CAAH004UZ"]`)
	p, err := opdata.Decode([]byte(withHats), checkPrices)
	if err != nil {
		t.Fatalf("valid exclude refused: %v", err)
	}
	if !p.excludeSet["CUAH004J8"] || !p.excludeSet["CAAH004UZ"] {
		t.Fatalf("excludeSet missing hats: %v", p.excludeSet)
	}
	// Bad codes are rejected.
	for name, badCode := range map[string]string{
		"face code":     "CUHE00001",
		"unknown cat":   "CUZZ00001",
		"short code":    "CUAH004",
		"invalid chars": "CUAH!!!!!",
	} {
		bad := mutateDefault(t, data.PricesJSON, `"exclude": []`, `"exclude": ["`+badCode+`"]`)
		if _, err := opdata.Decode([]byte(bad), checkPrices); err == nil {
			t.Fatalf("%s (%s) accepted in prices.json exclude", name, badCode)
		}
	}
}

// TestPricesExcludeHidesFromShopsKeepsMailAndRecycle verifies excluding codes in prices.json removes them from Fashion
// Shop, Interior Shop, Gift Shop, Wishlist, Daily Deals, Worn Items and shop buy (61001), while keeping Staff Mail,
// ItemPrice and Closet recycle working normally.
func TestPricesExcludeHidesFromShopsKeepsMailAndRecycle(t *testing.T) {
	dir := operatorDir(t)
	// CUAH004J8 = 225405876, CAAH004UZ = 235406299, CUAH00001 = 225400001, RUWA000HR = 121400639, RUCH00001 = 122000001
	shopFixture(t, map[string][]string{
		"dress/225405876":    {"dp.png", "hat.aniproj"}, // CUAH004J8 (excluded)
		"dress/235406299":    {"dp.png", "hat.aniproj"}, // CAAH004UZ (excluded)
		"dress/225400001":    {"dp.png"},                // CUAH00001 (normal)
		"interior/121400639": {"dp.png"},                // RUWA000HR (excluded)
		"interior/122000001": {"dp.png"},                // RUGO00001 (normal)
	})
	raw := mutateDefault(t, data.PricesJSON, `"exclude": []`, `"exclude": ["CUAH004J8", "CAAH004UZ", "RUWA000HR"]`)
	if err := os.WriteFile(filepath.Join(dir, "prices.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pricesFile.Load(); err != nil {
		t.Fatalf("pricesFile.Load: %v", err)
	}
	now := time.Date(2026, time.December, 31, 12, 0, 0, 0, time.UTC)

	// 1. Fashion Shop hides CUAH004J8 (human) and CAAH004UZ (animal), keeps CUAH00001.
	hasCode := func(body, code string) bool { return strings.Contains(body, `"`+code+`"`) }
	humanAcc := fashionTab("MACC", false, now)
	if hasCode(humanAcc, "CUAH004J8") || !hasCode(humanAcc, "CUAH00001") {
		t.Fatalf("human MACC tab = %s", humanAcc)
	}
	animalAcc := fashionTab("AACC", true, now)
	if hasCode(animalAcc, "CAAH004UZ") {
		t.Fatalf("animal AACC tab still lists excluded hat: %s", animalAcc)
	}

	// 2. Interior Shop hides RUWA000HR.
	rec := httptest.NewRecorder()
	handleShopList(kindInterior)(rec, httptest.NewRequest(http.MethodGet, "/v4/shop/interior/itemlist/UWLPP", nil))
	if hasCode(rec.Body.String(), "RUWA000HR") {
		t.Fatalf("interior UWLPP still lists excluded wall: %s", rec.Body.String())
	}

	// 3. Daily Deals never pick excluded items.
	deals := drawDeals(now)
	for _, code := range []string{"CUAH004J8", "CAAH004UZ", "RUWA000HR"} {
		if _, ok := deals[code]; ok {
			t.Fatalf("excluded code %s appeared in daily deals", code)
		}
	}

	// 4. Gift Shop & Wishlist treat excluded items as not selling.
	if WishlistOK("CUAH004J8") || WishlistOK("CAAH004UZ") || WishlistOK("RUWA000HR") {
		t.Fatal("excluded items should not be wishlistable")
	}
	if !WishlistOK("CUAH00001") {
		t.Fatal("non-excluded CUAH00001 should remain wishlistable")
	}

	// 5. Direct buy refuses excluded items with 61001.
	acc, _ := phaseEAccount(t, 10000, nil)
	buyReq := httptest.NewRequest(http.MethodPost, "/v4/purchase/dress/buy", strings.NewReader(`{"items":[{"itemCode":"CUAH004J8","price":300}]}`))
	buyReq.Header.Set("Cookie", `AV_AUTH="ptok"`)
	buyRec := httptest.NewRecorder()
	handleShopBuy(kindFashion)(buyRec, buyReq)
	if buyRec.Code != http.StatusBadRequest || !strings.Contains(buyRec.Body.String(), `"61001"`) {
		t.Fatalf("excluded buy = %d %s, want 400 61001", buyRec.Code, buyRec.Body.String())
	}

	// 6. WornItemRows marks excluded hat selling=false.
	wornReq := httptest.NewRequest(http.MethodGet, "/v4/avatar/wearitem/"+acc.Aid+"/en", nil)
	wornReq.Header.Set("Cookie", `AV_AUTH="ptok"`)
	rows := WornItemRows(wornReq, "FEMALE", []string{"CUAH004J8", "CUAH00001"})
	if len(rows) != 2 || rows[0]["selling"] != false || rows[1]["selling"] != true {
		b, _ := json.Marshal(rows)
		t.Fatalf("WornItemRows = %s, want [false, true]", b)
	}

	// 7. ItemPrice, itemAvailable, grant (Staff Mail path) and recycle still work on excluded items.
	if price, _, grade, ok := ItemPrice("CUAH004J8"); !ok || price != 300 || grade != "R" {
		t.Fatalf("ItemPrice(CUAH004J8) = (%d, %s, %v), want (300, R, true)", price, grade, ok)
	}
	if !itemAvailable("CUAH004J8") || !itemAvailable("CAAH004UZ") {
		t.Fatal("excluded items must remain available for staff mail and calendars")
	}
	store.AccountsMu.Lock()
	sb, err := itemGrantLocked(acc, "CUAH004J8")
	owned := slices.Contains(store.AccountOwnedCodes(acc), "CUAH004J8")
	store.AccountsMu.Unlock()
	if err != nil || sb != 0 || !owned {
		t.Fatalf("itemGrantLocked(CUAH004J8) = sb:%d err:%v owned:%v", sb, err, owned)
	}
	if refund, grade := ClosetPrice(acc.PaidPrices, "CUAH004J8"); refund != 300 || grade != "R" {
		t.Fatalf("ClosetPrice(CUAH004J8) = (%d, %s), want (300, R)", refund, grade)
	}
}
