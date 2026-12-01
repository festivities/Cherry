package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"cherry/data"
	"cherry/internal/httpx"
	"cherry/internal/i18n"
)

// Cherry's own player-facing English in the game language. The operator data files (quests, gacha, Model
// House, pets, Daily Bonus and others) hold English text; data/text_i18n.json (package i18n) translates it by the exact
// English string.
// Every JSON reply passes through httpx.Translate, which swaps each whole JSON string value that equals an English entry
// for its translation in the request's language. Replies are compact JSON (WriteJSON/WriteObj), so a value is the quoted
// string followed by , } or ]; a partial match, an object key, a number or text that is not in the file stays as it was.

// loadTextI18n parses a text_i18n.json document and returns one replacer per language.
func loadTextI18n(raw []byte) (map[string]*strings.Replacer, error) {
	dict, err := i18n.Parse(raw)
	if err != nil {
		return nil, err
	}
	pairs := map[string][]string{}
	for en, tr := range dict {
		for lang, t := range tr {
			for _, from := range jsonStringForms(en) {
				to := jsonString(t, from == jsonString(en, true)) // the same escaping style as the English it replaces
				// A value is followed by , } or ] in a compact reply; a key by ":", so keys never match.
				for _, end := range []string{",", "}", "]"} {
					pairs[lang] = append(pairs[lang], from+end, to+end)
				}
			}
		}
	}
	out := map[string]*strings.Replacer{}
	for lang, p := range pairs {
		out[lang] = strings.NewReplacer(p...)
	}
	return out, nil
}

// jsonString is s as a quoted JSON string, with Go's HTML escaping (json.Marshal) or without.
func jsonString(s string, htmlEscape bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(htmlEscape)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// jsonStringForms are the spellings of s a reply may carry: json.Marshal's, and the unescaped one when it differs.
func jsonStringForms(s string) []string {
	a, b := jsonString(s, true), jsonString(s, false)
	if a == b {
		return []string{a}
	}
	return []string{a, b}
}

// installTextI18n sets httpx.Translate from data/text_i18n.json (LoadOperatorData).
func installTextI18n() error {
	reps, err := loadTextI18n(data.TextI18nJSON)
	if err != nil {
		return fmt.Errorf("data/text_i18n.json: %w", err)
	}
	httpx.Translate = func(lang, body string) string {
		if r := reps[lang]; r != nil {
			return r.Replace(body)
		}
		return body
	}
	return nil
}
