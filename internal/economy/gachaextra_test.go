package economy

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// extraGachaConfig is the shipped gacha.json with one extra gacha (1002) over three items, one RARE and one without art.
func extraGachaConfig(t *testing.T, extra string) {
	t.Helper()
	var main map[string]any
	if err := json.Unmarshal([]byte(gachaShippedJSON(t)), &main); err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal([]byte(extra), &x); err != nil {
		t.Fatal(err)
	}
	main["extra"] = x
	b, _ := json.Marshal(main)
	path := filepath.Join(t.TempDir(), "gacha.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := gachaFile.LoadFrom(path); err != nil {
		t.Fatalf("load: %v", err)
	}
	t.Cleanup(gachaFile.Reset)
}

func gachaShippedJSON(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(ActiveGacha())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const blackKitty = `[{"id":1002,"name":"Black Kitty","coin_price":300,"bundle_price":2700,"bundle_size":10,"rare_percent":30,
 "items":["CUTO00001","RUGO00002","CUTO00002"],"rare":["RUGO00002"]}]`

// An extra gacha is listed after the main one, its detail and odds name only its own items that have art, and a pull draws
// from its pool at its price; an unknown id is refused.
func TestExtraGacha(t *testing.T) {
	gachaFixture(t)
	extraGachaConfig(t, blackKitty)
	acc := gachaAccount(t, 1000, nil)
	dir := gachaLedgerDir(t)

	rec := gachaCall(t, http.MethodGet, "/v4/shop/gachaList2/top/all", "", "gtok")
	var list struct {
		Result gachaListReply `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Result.Items) != 2 || list.Result.TotalCount != "2" {
		t.Fatalf("top/all = %s", rec.Body.String())
	}
	if row := list.Result.Items[1]; row.GachaID != 1002 || row.GachaName != "Black Kitty" || row.Price != 300 || row.BundlePrice != 2700 || row.ItemCode != "RUGO00002" {
		t.Errorf("extra row = %+v", row)
	}

	rec = gachaCall(t, http.MethodGet, "/v4/shop/gacha/detail/target/1002", "", "gtok")
	var det struct {
		Result gachaDetailReply `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &det); err != nil || len(det.Result.Items) != 1 {
		t.Fatalf("detail = %s", rec.Body.String())
	}
	var codes []string
	for _, it := range det.Result.Items[0].Collection.CollectionItems {
		codes = append(codes, it.ItemCode+"/"+it.Grade)
	}
	if strings.Join(codes, ",") != "RUGO00002/R,CUTO00001/" {
		t.Errorf("collection = %v, want the RARE item then the normal one, without the item that has no art", codes)
	}
	if rec := gachaCall(t, http.MethodGet, "/web/probability/item/gacha/1002", "", "gtok"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Black Kitty") {
		t.Errorf("odds = %d", rec.Code)
	}

	gachaScript(t, 50, 0) // a normal pull, the first normal item
	rec = gachaCall(t, http.MethodPost, "/v4/purchase/gacha/coin", gachaBody("1002", "300"), "gtok")
	if rec.Code != 200 {
		t.Fatalf("pull = %d %s", rec.Code, rec.Body.String())
	}
	var pull struct {
		Result gachaSingleReply `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pull)
	if pull.Result.ItemCode != "CUTO00001" || pull.Result.GachaID != 1002 || gachaGems(acc) != 700 {
		t.Errorf("pull = %+v gems %d", pull.Result, gachaGems(acc))
	}
	if lines := gachaLedger(t, dir); len(lines) != 1 || lines[0].Reason != "gacha:1002:CUTO00001" || lines[0].Delta != -300 {
		t.Errorf("ledger = %+v", lines)
	}
	// The main gacha's price is not the extra one's, and an unknown id is refused before any charge.
	for _, body := range []string{gachaBody("1002", "100"), gachaBody("1003", "300")} {
		if rec := gachaCall(t, http.MethodPost, "/v4/purchase/gacha/coin", body, "gtok"); !strings.Contains(rec.Body.String(), "errorCode") {
			t.Errorf("%s = %s, want a refusal", body, rec.Body.String())
		}
	}
	if gachaGems(acc) != 700 {
		t.Errorf("a refused pull charged: gems %d", gachaGems(acc))
	}
}

// checkGacha refuses an extra gacha with a bad id, a rare item outside its list, a face or pet code, or no items.
func TestExtraGachaChecks(t *testing.T) {
	gachaFixture(t)
	for _, bad := range []string{
		`[{"id":1001,"name":"Dup","coin_price":1,"bundle_price":1,"bundle_size":1,"rare_percent":1,"items":["CUTO00001"],"rare":[]}]`,
		`[{"id":5000,"name":"Out","coin_price":1,"bundle_price":1,"bundle_size":1,"rare_percent":1,"items":["CUTO00001"],"rare":[]}]`,
		`[{"id":1002,"name":"R","coin_price":1,"bundle_price":1,"bundle_size":1,"rare_percent":1,"items":["CUTO00001"],"rare":["RUGO00002"]}]`,
		`[{"id":1002,"name":"F","coin_price":1,"bundle_price":1,"bundle_size":1,"rare_percent":1,"items":["CUHE00001"],"rare":[]}]`,
		`[{"id":1002,"name":"E","coin_price":1,"bundle_price":1,"bundle_size":1,"rare_percent":1,"items":[],"rare":[]}]`,
	} {
		var x any
		_ = json.Unmarshal([]byte(bad), &x)
		g := *ActiveGacha()
		raw, _ := json.Marshal(x)
		_ = json.Unmarshal(raw, &g.Extra)
		if err := checkGacha(&g); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
