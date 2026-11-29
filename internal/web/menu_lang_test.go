package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientLang(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "en": "", "en-US,en;q=0.9": "", "zh-Hant": "zh-Hant", "zh-TW": "zh-Hant", "zh_TW": "zh-Hant",
		"zh-Hant-TW,zh;q=0.9": "zh-Hant", "zh-Hans": "", "ja": "ja", "ja-JP": "ja", "ko": "ko", "ko-KR": "ko", "th": "th",
	} {
		if got := clientLang(in); got != want {
			t.Errorf("clientLang(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHomeMenuLanguage: the MENU labels follow the request's Accept-Language; English is the fallback.
func TestHomeMenuLanguage(t *testing.T) {
	webOperatorDir(t)
	if err := LoadOperatorData(); err != nil {
		t.Fatal(err)
	}
	first := func(lang string) string {
		req := httptest.NewRequest(http.MethodGet, "/v4/home/list/ext/1/ios", nil)
		if lang != "" {
			req.Header.Set("Accept-Language", lang)
		}
		rec := httptest.NewRecorder()
		handleHomeListExt(rec, req)
		var body struct {
			Result homeListExtResult `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Result.HomeIconList[0].Name
	}
	if got := first("zh-Hant"); got != "衣櫥" {
		t.Errorf("zh-Hant first row = %q", got)
	}
	for _, lang := range []string{"", "en", "fr"} {
		if got := first(lang); got != "Closet" {
			t.Errorf("%q first row = %q, want Closet", lang, got)
		}
	}
}
