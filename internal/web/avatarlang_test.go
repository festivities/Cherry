package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"cherry/internal/i18n"
	"cherry/internal/store"
)

// A language switch records the requester's new language; another aid or an unknown session changes nothing.
func TestAvatarLangRecordsTheSwitch(t *testing.T) {
	installSocialTestAccounts(t, map[string]*store.Account{"ltok": {AccessToken: "ltok", Aid: "9701", Name: "Lang"}})
	t.Cleanup(func() { i18n.SetAccountLang("9701", "") })
	get := func(token, aid, lang string) int {
		req := httptest.NewRequest(http.MethodGet, "/v4/avatar/"+aid+"/lang/", nil)
		req.Header.Set("Cookie", `AV_AUTH="`+token+`"`)
		req.Header.Set("Accept-Language", lang)
		return serveRequest(t, req).Code
	}
	if c := get("ltok", "9701", "ja-JP"); c != http.StatusOK || i18n.AccountLang("9701") != "ja" {
		t.Fatalf("switch to ja = %d, lang %q", c, i18n.AccountLang("9701"))
	}
	if c := get("ltok", "9702", "ko-KR"); c != http.StatusNotFound || i18n.AccountLang("9701") != "ja" {
		t.Errorf("another aid = %d, lang %q", c, i18n.AccountLang("9701"))
	}
	if c := get("nobody", "9701", "th"); c != http.StatusNotFound || i18n.AccountLang("9701") != "ja" {
		t.Errorf("unknown session = %d, lang %q", c, i18n.AccountLang("9701"))
	}
	if c := get("ltok", "9701", "en-US"); c != http.StatusOK || i18n.AccountLang("9701") != "" {
		t.Errorf("switch to English = %d, lang %q", c, i18n.AccountLang("9701"))
	}
}
