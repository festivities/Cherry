package economy

import (
	"testing"
	"time"
)

// TestFashionRowsTrimmed: a plain fashion row carries exactly the six keys the client reads without a default, a deal or an
// animated row keeps its non-default keys, and no fashion row carries a default value. Interior and Minipet rows keep every key.
// No fashion item is priced in Cash (ItemPrice), so the CASH case is checked on trimFashionRow directly.
func TestFashionRowsTrimmed(t *testing.T) {
	shopFixture(t, map[string][]string{
		"dress/225000001":    {"dp.png"},
		"dress/225000002":    {"dp.png", "a.aniproj"}, // animated: sellingIconType RARE, specialEffects ANIMATION
		"dress/225000003":    {"dp.png"},
		"dress/225000004":    {"dp.png"},
		"dress/225000005":    {"dp.png"},
		"dress/225000006":    {"dp.png"},
		"interior/120400001": {"dp.png"}, // RUCH00001
		"interior/122900007": {"dp.png"}, // RUPI00007, the dog of the Minipet tab
		"pet/326400016":      {"skeleton.xml", "dp.png"},
	})
	now := dealAt(2026, time.October, 22, 12, 0)
	phaseEClock(t, now)
	deals := dealsOn(now)

	rows := listRows(t, handleShopList(kindFashion), "/v4/shop/fashion/itemlist/MTOPS")
	var plain, deal, animated int
	for _, r := range rows {
		for k, def := range fashionDefaults {
			if v, ok := r[k]; ok && v == def {
				t.Errorf("row %v carries default %s=%v", r["itemCode"], k, v)
			}
		}
		_, isDeal := deals[r["itemCode"].(string)]
		if isDeal {
			deal++
			if r["discount"] != true || r["sellingIconType"] != "SALE" || r["sellingEnd"] == nil || r["discountEnd"] != r["sellingEnd"] {
				t.Errorf("deal row %v", r)
			}
		}
		if r["specialEffects"] == "ANIMATION" {
			animated++
		} else if !isDeal {
			plain++
			if len(r) != 6 || r["itemID"] == nil || r["price"] == nil || r["discountedPrice"] == nil || r["selling"] != true || r["display"] != true {
				t.Errorf("plain row has %d keys, want exactly itemCode itemID price discountedPrice selling display: %v", len(r), r)
			}
		}
	}
	if plain == 0 || deal == 0 || animated != 1 {
		t.Fatalf("rows: plain %d deal %d animated %d, want some plain, some deal and one animated row", plain, deal, animated)
	}

	cash := trimFashionRow(map[string]any{"itemCode": "CUTO00001", "itemID": "1", "price": 1.0, "discountedPrice": 1.0,
		"paymentType": "CASH", "name": "", "selling": true, "display": true})
	if len(cash) != 7 || cash["paymentType"] != "CASH" || cash["name"] != nil {
		t.Errorf("cash row = %v, want paymentType CASH and no name", cash)
	}

	for _, c := range []struct {
		kind   byte
		target string
	}{{kindInterior, "/v4/shop/interior/itemlist/UCHAIR"}, {kindPet, "/v4/shop/interior/petitemlist/UDOGINT"}} {
		rows := listRows(t, handleShopList(c.kind), c.target)
		if len(rows) == 0 {
			t.Fatalf("%s lists no rows", c.target)
		}
		for _, r := range rows {
			if _, ok := r["soldout"]; !ok || r["paymentType"] == nil {
				t.Errorf("%s row %v lost soldout or paymentType", c.target, r)
			}
		}
	}
}

// isAbsentOr reports whether a row value is absent (a trimmed fashion row) or the given default (an interior row).
func isAbsentOr(v, def any) bool { return v == nil || v == def }
