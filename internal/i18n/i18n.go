// Package i18n is Cherry's own game text in the player's game language: the dictionary of
// data/text_i18n.json (operator data English by exact string) and each account's game language, which the HTTP layer
// records from Accept-Language (checkSession, createSession) so the gateway can use it too.
package i18n

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"cherry/data"
	"cherry/internal/opdata"
)

// Langs are the game languages other than English (httpx.ClientLang keys).
var Langs = []string{"zh-Hant", "ja", "ko", "th"}

type file struct {
	Origin string                       `json:"origin"`
	Note   string                       `json:"note"`
	Text   map[string]map[string]string `json:"text"` // English -> language -> text
}

// Parse checks a text_i18n.json document and returns English -> language -> text without empty translations.
func Parse(raw []byte) (map[string]map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f file
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if err := (opdata.Provenance{Origin: f.Origin, Note: f.Note}).CheckOrigin(opdata.OriginCherry); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]string, len(f.Text))
	for en, tr := range f.Text {
		if strings.TrimSpace(en) == "" {
			return nil, fmt.Errorf("an empty English entry")
		}
		for lang, t := range tr {
			if !slices.Contains(Langs, lang) {
				return nil, fmt.Errorf("%q: language %q", en, lang)
			}
			if t == "" {
				continue
			}
			if out[en] == nil {
				out[en] = map[string]string{}
			}
			out[en][lang] = t
		}
	}
	return out, nil
}

// dict is the shipped file, parsed once; the startup check (web.LoadOperatorData) fails on a bad file first.
var dict = sync.OnceValue(func() map[string]map[string]string {
	d, err := Parse(data.TextI18nJSON)
	if err != nil {
		return nil
	}
	return d
})

// Dict is the shipped dictionary (nil if it does not parse).
func Dict() map[string]map[string]string { return dict() }

// Text is s in lang, or s when the dictionary has no translation ("" lang is English).
func Text(lang, s string) string {
	if lang == "" {
		return s
	}
	if t := dict()[s][lang]; t != "" {
		return t
	}
	return s
}

var accountLang sync.Map // aid -> lang

// SetAccountLang records the game language an account's client last sent ("" English).
func SetAccountLang(aid, lang string) {
	if aid == "" || aid == "0" {
		return
	}
	if lang == "" {
		accountLang.Delete(aid)
		return
	}
	accountLang.Store(aid, lang)
}

// AccountLang is the account's recorded game language ("" English or unknown).
func AccountLang(aid string) string {
	if v, ok := accountLang.Load(aid); ok {
		return v.(string)
	}
	return ""
}

var questDone = map[string]string{
	"":        "%s complete: +%d Gems",
	"zh-Hant": "%s 完成：+%d 寶石",
	"ja":      "%s 達成：+%dジェム",
	"ko":      "%s 완료: +%d 젬",
	"th":      "%s สำเร็จ: +%d เจม",
}

// QuestCompleteNotice is the quest completion notice in lang.
func QuestCompleteNotice(lang, name string, gems int64) string {
	f, ok := questDone[lang]
	if !ok {
		f = questDone[""]
	}
	return fmt.Sprintf(f, Text(lang, name), gems)
}
