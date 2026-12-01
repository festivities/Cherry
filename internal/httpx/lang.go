package httpx

import "strings"

// ClientLang is the game language key of a request's Accept-Language: zh-Hant, ja, ko or th, and "" for English or
// anything else (the menu.json and item label keys). The client sets the header from its game language
// (NaLanguage::setAcceptLanguage); production saw en, th, ko, zh-Hant and ja.
func ClientLang(acceptLanguage string) string {
	first, _, _ := strings.Cut(acceptLanguage, ",")
	first, _, _ = strings.Cut(first, ";")
	first = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(first), "_", "-"))
	switch {
	case strings.HasPrefix(first, "zh-hant"), first == "zh-tw", first == "zh-hk", first == "zh-mo", first == "tw":
		return "zh-Hant"
	case first == "ja" || strings.HasPrefix(first, "ja-") || first == "jp":
		return "ja"
	case first == "ko" || strings.HasPrefix(first, "ko-") || first == "kr":
		return "ko"
	case first == "th" || strings.HasPrefix(first, "th-"):
		return "th"
	}
	return ""
}
