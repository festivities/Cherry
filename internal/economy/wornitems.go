package economy

import (
	"net/http"
	"slices"
	"strconv"

	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/store"
)

// The item list of the profile's "Worn items" button (GET avatar/wearitem/<aid>/<lang>, web.handleWornItems) and of a Style
// Magazine style (styling.go). Both answer {"result": [row, …]}, each row read by sDataFollowFashionInfo::SetParserJSON
// 0x1aed8a0. Tapping a row shows it on the viewer's own avatar; with selling, display and no soldout the client offers
// "Buy now" (purchase/dress/buy, handleShopBuy), otherwise it asks checkgacha.

// WornItemRows are the rows for the garments and faces in codes, worn by an avatar of the given gender, as the requester
// sees them: existInven = already theirs, selling = purchase/dress/buy would sell it to them now. The base clothes are no items
// and are left out. dyeType is always 0: the copy on sale is undyed, and any other value replaces the "Buy now" text with
// string 4702, "VIP Storage" (NaFollowFashionBaseLayer::UpdateItemInfoUI 0x24d6dd0).
func WornItemRows(r *http.Request, gender string, codes []string) []map[string]any {
	store.AccountsMu.Lock()
	viewer := store.SessionAccountLocked(r)
	owned := store.AccountOwnedCodes(viewer) // copy-on-write, safe to read after unlock
	animal := viewer != nil && viewer.Gender == "ANIMAL"
	store.AccountsMu.Unlock()
	now := NowFunc()
	deals, catalog := dealsOn(now), loadCatalog()
	rows := make([]map[string]any, 0, len(codes))
	for _, code := range codes {
		id, ok := itemcode.ID(code)
		if !ok || store.AvatarOutfitSkips(gender, code) {
			continue
		}
		it := shopItem{Code: code, ID: id}
		listed := catalog.byCode[code]
		if listed != nil {
			it = *listed
		}
		_, kind := classify(code)
		_, _, grade, _ := ItemPrice(code)
		row := priceKeys(it, deals, now)
		for k, v := range map[string]any{
			"itemType": "DRESS", "itemId": id, "name": ItemName(code), "grade": grade, "conflictCode": "", "representImageUrl": "",
			"cpId": "", "vipMessageType": 0, "dyeType": 0, "existInven": slices.Contains(owned, code),
			"selling": listed != nil && kind == kindFashion && onSale(code, now) && !(animal && itemcode.HumanOnly(code)),
		} {
			row[k] = v
		}
		rows = append(rows, row)
	}
	return rows
}

// HandleWornItemGacha is POST avatar/wearitem/checkgacha?itemNo=<id>&language=<lang>, asked for a row that is not selling: the
// gacha that holds the item. "None" must be an error status: on a 200 without gachaId the client shows "not for sale" and then
// "Go to Gacha" over it (ResFollowFashionFindItem 0x1a86970 sends both messages).
func HandleWornItemGacha(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("itemNo"), 10, 64)
	code, ok := itemcode.Code(id)
	if ok {
		p := gachaPoolFor(r)
		is := func(e gachaEntry) bool { return e.code == code }
		ok = slices.ContainsFunc(p.normal, is) || slices.ContainsFunc(p.rare, is)
	}
	if !ok {
		httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"`+errUnknown+`","errorMessage":"cherry: in no gacha"}`)
		return
	}
	writeStyleResult(w, map[string]int64{"gachaId": ActiveGacha().ID})
}
