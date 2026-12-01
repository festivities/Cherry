package economy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Every category word FallbackItemName can produce has all four translations.
func TestItemLabelsFile(t *testing.T) {
	words := []string{"Room Item", "Pet", "Item"}
	for _, names := range []map[string]string{ActivePrices().ClothingNames, ActivePrices().RoomNames} {
		for _, w := range names {
			words = append(words, w)
		}
	}
	for _, s := range gardenNPCSpecs {
		words = append(words, s.Label)
	}
	for _, w := range words {
		for _, lang := range []string{"zh-Hant", "ja", "ko", "th"} {
			if itemLabels()[w][lang] == "" {
				t.Errorf("item_labels.json: %q has no %s", w, lang)
			}
		}
	}
}

// items/some sends a placeholder name in the requester's language under en and in Japanese under ja; English stays
// English.
func TestItemsSomeLanguage(t *testing.T) {
	shopFixture(t, nil)
	code := "RUBE000KH" // a bed with no original name: FallbackItemName is "Bed 000KH"
	if got := FallbackItemName(code); got != "Bed 000KH" {
		t.Fatalf("FallbackItemName = %q", got)
	}
	for lang, want := range map[string][2]string{
		"zh-Hant": {"床 000KH", "ベッド 000KH"},
		"ko-KR":   {"침대 000KH", "ベッド 000KH"},
		"en-US":   {"Bed 000KH", "ベッド 000KH"},
		"":        {"Bed 000KH", "ベッド 000KH"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v4/items/room/some", bytes.NewBufferString(`["`+code+`"]`))
		req.Header.Set("Accept-Language", lang)
		rec := httptest.NewRecorder()
		HandleItemsSome(rec, req)
		var resp struct {
			Result []struct {
				Names map[string]string `json:"names"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Result) != 1 {
			t.Fatalf("%q: %d %s", lang, rec.Code, rec.Body.String())
		}
		if n := resp.Result[0].Names; n["en"] != want[0] || n["ja"] != want[1] {
			t.Errorf("Accept-Language %q: names = %v, want en %q ja %q", lang, n, want[0], want[1])
		}
	}
}
