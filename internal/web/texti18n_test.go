package web

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"cherry/data"
	"cherry/internal/httpx"
)

const textFixture = `{"origin":"cherry","note":"test","text":{
 "Visit your Garden": {"zh-Hant": "拜訪你的庭園", "ja": ""},
 "Tea & <Cake>": {"ko": "차 & <케이크>"}
}}`

// Only a whole JSON string value equal to an entry changes; a longer string, a key, other languages and an empty
// translation stay, and both escaping styles of the English are found.
func TestTextI18nReplacesWholeValues(t *testing.T) {
	reps, err := loadTextI18n([]byte(textFixture))
	if err != nil {
		t.Fatal(err)
	}
	in := `{"Visit your Garden":"Visit your Garden","b":"Visit your Garden today","c":["Visit your Garden"],"n":1}`
	want := `{"Visit your Garden":"拜訪你的庭園","b":"Visit your Garden today","c":["拜訪你的庭園"],"n":1}`
	if got := reps["zh-Hant"].Replace(in); got != want {
		t.Errorf("zh-Hant:\n got %s\nwant %s", got, want)
	}
	if reps["ja"] != nil && reps["ja"].Replace(in) != in {
		t.Errorf("an empty ja translation changed the reply")
	}
	for in, want := range map[string]string{
		`{"t":"Tea \u0026 \u003cCake\u003e"}`: `{"t":"차 \u0026 \u003c케이크\u003e"}`, // json.Marshal's spelling keeps its escaping
		`{"t":"Tea & <Cake>"}`:                `{"t":"차 & <케이크>"}`,
	} {
		if got := reps["ko"].Replace(in); got != want {
			t.Errorf("ko %s = %s, want %s", in, got, want)
		}
	}
	for _, bad := range []string{`{"origin":"cherry","note":"x","text":{"A":{"fr":"B"}}}`, `{"origin":"cherry","note":"x","text":{" ":{"ja":"B"}}}`, `{"origin":"mixed","note":"x","text":{}}`} {
		if _, err := loadTextI18n([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// A game API reply through WithLogging and WriteJSON is translated for the request's Accept-Language; English and any
// other path stay as they are.
func TestTextI18nOverTheWire(t *testing.T) {
	reps, err := loadTextI18n([]byte(textFixture))
	if err != nil {
		t.Fatal(err)
	}
	old := httpx.Translate
	t.Cleanup(func() { httpx.Translate = old })
	httpx.Translate = func(lang, body string) string {
		if r := reps[lang]; r != nil {
			return r.Replace(body)
		}
		return body
	}
	h := httpx.WithLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, `{"name":"Visit your Garden"}`)
	}), log.New(io.Discard, "", 0))
	for _, c := range []struct{ path, lang, want string }{
		{"/v4/quest/status", "zh-Hant, en-US", `{"name":"拜訪你的庭園"}`},
		{"/v4/quest/status", "en-US", `{"name":"Visit your Garden"}`},
		{"/v4/quest/status", "", `{"name":"Visit your Garden"}`},
		{"/docs/rewards.json", "zh-Hant", `{"name":"Visit your Garden"}`}, // not the game API: the staff pages edit these files
	} {
		path, lang, want := c.path, c.lang, c.want
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Body.String() != want {
			t.Errorf("%s Accept-Language %q: %s, want %s", path, lang, rec.Body.String(), want)
		}
	}
}

// The shipped file loads.
func TestTextI18nFile(t *testing.T) {
	if _, err := loadTextI18n(data.TextI18nJSON); err != nil {
		t.Fatal(err)
	}
}
