package web

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// TestRecycleBatchLimit: a closet or interior recycle carries up to store.MaxRecycleItems (500) items; one more is refused
// with the recycle error 50001 and sells nothing. The purchase and gift batches stay at 100 items.
func TestRecycleBatchLimit(t *testing.T) {
	acc := shopSetup(t, 0, 0)
	closetRows := func(from, n int) string {
		rows := make([]string, n)
		for i := range rows {
			code := "CUTO" + strconv.Itoa(10000+from+i)
			acc.InventoryCodes = append(acc.InventoryCodes, code)
			rows[i] = `{"invenSeq":"0","itemCode":"` + code + `","count":1,"exepectedPrice":"0","price":"0"}`
		}
		return strings.Join(rows, ",")
	}
	roomRows := func(from, n int) string {
		rows := make([]string, n)
		for i := range rows {
			seq := int64(1000000 + from + i)
			acc.RoomItems = append(acc.RoomItems, store.RoomItem{Seq: seq, Cd: "RUCH00001"})
			rows[i] = `{"invenSeq":` + strconv.FormatInt(seq, 10) + `,"exepectedPrice":"0","price":0}`
		}
		return strings.Join(rows, ",")
	}
	recycle := func(path, items string) (int, map[string]any) {
		return shopCall(t, http.MethodPost, path, `{"recycleItems":[`+items+`]}`+"\x00")
	}
	const closet, interior = "/v4/inven/recycle/closet/v2", "/v4/inven/recycle/interior"

	if code, out := recycle(closet, closetRows(0, 101)); code != 200 {
		t.Fatalf("closet 101 = %d %v, want 200", code, out)
	}
	if code, out := recycle(closet, closetRows(101, 500)); code != 200 {
		t.Fatalf("closet 500 = %d %v, want 200", code, out)
	}
	if len(acc.InventoryCodes) != 1 {
		t.Fatalf("closet left %d codes, want only the starter", len(acc.InventoryCodes))
	}
	code, out := recycle(closet, closetRows(601, 501))
	wantErr(t, code, out, 400, "50001")
	if len(acc.InventoryCodes) != 502 {
		t.Fatalf("refused closet batch changed the inventory: %d codes, want 502", len(acc.InventoryCodes))
	}

	if code, out := recycle(interior, roomRows(0, 101)); code != 200 {
		t.Fatalf("interior 101 = %d %v, want 200", code, out)
	}
	if code, out := recycle(interior, roomRows(101, 500)); code != 200 {
		t.Fatalf("interior 500 = %d %v, want 200", code, out)
	}
	code, out = recycle(interior, roomRows(601, 501))
	wantErr(t, code, out, 400, "50001")
	left := 0
	for _, it := range acc.RoomItems {
		if it.Seq >= 1000000 {
			left++
		}
	}
	if left != 501 {
		t.Fatalf("refused interior batch left %d of its items, want 501", left)
	}

	items := func(n int) string {
		return strings.TrimSuffix(strings.Repeat(`{"itemCode":"CUTO00001","price":105},`, n), ",")
	}
	code, out = shopCall(t, http.MethodPost, "/v4/purchase/dress/buy", `{"deviceType":"Android","itemType":"DRESS","coinUnit":"GEM","items":[`+items(101)+`]}`+"\x00")
	wantErr(t, code, out, 400, "61001")
	rec := decorReq(t, "stok", http.MethodPost, "/v4/gift/send", `{"receiveUser":{"aid":"9502"},"coinUnit":"GEM","items":[`+items(101)+`]}`+"\x00")
	if rec.Code != http.StatusBadRequest || rec.Body.String() != httpx.BadRequestBody {
		t.Fatalf("gift of 101 = %d %s, want the 400 body", rec.Code, rec.Body.String())
	}
}
