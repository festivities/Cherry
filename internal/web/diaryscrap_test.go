package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"cherry/internal/store"
)

// TestDiaryScrapShareFlow drives the client's share sequence (check, post, list rows, detail, share list) and the refusals.
func TestDiaryScrapShareFlow(t *testing.T) {
	diarySocialAccounts(t)
	orig := diaryPost(t, "social-test-token", "1", "public")
	private := diaryPost(t, "social-test-token", "1", "private")

	check := func(owner, no string) string {
		t.Helper()
		body := fmt.Sprintf(`{"diaryAvatarId":"","diaryScrapNo":"","scrapDiaryAvatarId":%q,"scrapDiaryNo":%q}`, owner, no)
		return diaryCall(t, "friend-token", dsPost, "/v4/diary/scrap/check", body).Body.String()
	}
	if got := check("1", orig); got != `{"result":true}` {
		t.Fatalf("check public = %s", got)
	}
	if got := check("1", private); got != `{"result":false}` {
		t.Fatalf("check private = %s", got)
	}
	if got := check("1", "999999"); got != `{"result":false}` {
		t.Fatalf("check missing = %s", got)
	}

	share := func(token, aid, owner, no string) (int, map[string]any) {
		t.Helper()
		body := fmt.Sprintf(`{"avatarId":%q,"title":"","content":"look at this","feelingState":-1,"openState":"public",`+
			`"imageTypeKind":"scrp_post","images":[{"":""}],"diaryScrap":{"diaryNo":%q,"avatarId":%q,"diaryDate":"0","imageType":"",`+
			`"imageUrl":"","content":"FORGED","achieveType":"","achieveTypeLevel":"","achieveDataType":"","achieveData":"",`+
			`"achieveLinkValue":"","achieveDataDetail":""}}`, aid, no, owner)
		rec := diaryCall(t, token, dsPost, "/v4/diary/scrap/post", body)
		var out struct {
			Result map[string]any `json:"result"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.Result
	}
	code, res := share("friend-token", "3", "1", orig)
	if code != http.StatusOK || res["imageTypeKind"] != "scrp_post" || res["avatarId"] != "3" {
		t.Fatalf("share = %d %v", code, res)
	}
	shareNo, _ := res["diaryNo"].(string)
	ds, _ := res["diaryScrap"].(map[string]any)
	if shareNo == "" || ds == nil || ds["diaryNo"] != orig || ds["avatarId"] != "1" || ds["content"] != "post public" ||
		ds["avatarName"] != "Cherry" || ds["status"] != float64(0) {
		t.Fatalf("share detail diaryScrap = %v (live original, never the client's copy)", ds)
	}
	// Refusals: a private original, one's own post, a forged avatarId.
	for _, tc := range []struct{ token, aid, owner, no string }{
		{"friend-token", "3", "1", private}, {"social-test-token", "1", "1", orig}, {"friend-token", "1", "1", orig},
	} {
		if code, _ := share(tc.token, tc.aid, tc.owner, tc.no); code != http.StatusBadRequest {
			t.Fatalf("share %+v = %d, want 400", tc, code)
		}
	}
	// A share of the share resolves to the original.
	if code, res := share("third-token", "4", "3", shareNo); code != http.StatusOK || res["diaryScrap"].(map[string]any)["diaryNo"] != orig {
		t.Fatalf("share of a share = %d %v", code, res)
	}

	// The sharer's list row carries the original; the original counts its shares.
	rec := diaryCall(t, "", dsGet, "/v4/diary2/ext/unfold/3/?lastSeq=-1&size=10", "")
	var page struct {
		Result struct {
			Items []diaryPostOut `json:"items"`
		} `json:"result"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Result.Items) != 1 || page.Result.Items[0].DiaryScrap == nil ||
		page.Result.Items[0].DiaryScrap.DiaryNo != orig || page.Result.Items[0].ScrapCount != 0 { // a re-share counts for the original
		t.Fatalf("sharer unfold = %s", rec.Body.String())
	}
	var detail struct {
		Result struct {
			ScrapCount int `json:"scrapCount"`
		} `json:"result"`
	}
	if rec := diaryCall(t, "", dsGet, "/v4/diary2/ext/look/1/"+orig, ""); json.Unmarshal(rec.Body.Bytes(), &detail) != nil || detail.Result.ScrapCount != 2 {
		t.Fatalf("original look scrapCount = %s", rec.Body.String())
	}

	// The share list names both sharers, newest first, with a string totalCount.
	rec = diaryCall(t, "", dsGet, "/v4/diary/scrap/list/1/"+orig+"?lastSeq=-1&size=10", "")
	var list struct {
		Result struct {
			TotalCount string         `json:"totalCount"`
			LastData   bool           `json:"lastData"`
			Items      []scrapListRow `json:"items"`
		} `json:"result"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &list) != nil || list.Result.TotalCount != "2" || !list.Result.LastData ||
		len(list.Result.Items) != 2 || list.Result.Items[0].AvatarID != "4" || list.Result.Items[1].AvatarName != "Friend" {
		t.Fatalf("share list = %s", rec.Body.String())
	}

	// The author is told; erasing the original turns the share's card into the denied card.
	store.AccountsMu.Lock()
	acc := store.AccountByAidLocked("1")
	alerted := acc.News != nil && len(acc.News.Alerts) > 0 && acc.News.Alerts[0].Type == "DIARY_SCRAP" && acc.News.Alerts[0].Ref == orig
	store.AccountsMu.Unlock()
	if !alerted {
		t.Fatal("original author got no DIARY_SCRAP alert")
	}
	if rec := diaryCall(t, "social-test-token", dsPost, "/v4/diary2/erase/"+orig, "null"); rec.Code != http.StatusOK {
		t.Fatalf("erase original = %d %s", rec.Code, rec.Body.String())
	}
	var look struct {
		Result struct {
			DiaryScrap diaryScrapView `json:"diaryScrap"`
		} `json:"result"`
	}
	if rec := diaryCall(t, "", dsGet, "/v4/diary2/ext/look/3/"+shareNo, ""); json.Unmarshal(rec.Body.Bytes(), &look) != nil ||
		look.Result.DiaryScrap.Status == 0 || look.Result.DiaryScrap.Content != "" {
		t.Fatalf("share of an erased original = %s", rec.Body.String())
	}
	if got := check("1", orig); got != `{"result":false}` {
		t.Fatalf("check erased = %s", got)
	}
}
