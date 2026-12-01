package economy

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"

	"cherry/data"
	"cherry/internal/opdata"
)

// Item names for the game language. Most items have no original name, so FallbackItemName makes
// "<category> <code tail>" in English. The client shows names.ja to Japanese players and names.en to everyone else, so
// items/some sends the Japanese name under ja and the requester's language (Accept-Language) under en. Only a placeholder
// name is translated, and only its category word (data/item_labels.json); names set by staff or taken from pets stay.

type itemLabelsFile struct {
	Origin string                       `json:"origin"`
	Note   string                       `json:"note"`
	Labels map[string]map[string]string `json:"labels"` // English word -> language -> word
}

var itemLabels = sync.OnceValue(func() map[string]map[string]string {
	dec := json.NewDecoder(bytes.NewReader(data.ItemLabelsJSON))
	dec.DisallowUnknownFields()
	var f itemLabelsFile
	if err := dec.Decode(&f); err != nil {
		panic("data/item_labels.json: " + err.Error()) // embedded and tested (TestItemLabelsFile)
	}
	if err := (opdata.Provenance{Origin: f.Origin, Note: f.Note}).CheckOrigin(opdata.OriginCherry); err != nil {
		panic("data/item_labels.json: " + err.Error())
	}
	return f.Labels
})

// itemNameIn is ItemName(code) in lang (httpx.ClientLang keys; "" is English).
func itemNameIn(code, lang string) string {
	name := ItemName(code)
	if lang == "" || len(code) != 9 || name != FallbackItemName(code) {
		return name
	}
	word, ok := strings.CutSuffix(name, " "+code[4:])
	if !ok {
		return name
	}
	if tr := itemLabels()[word][lang]; tr != "" {
		return tr + " " + code[4:]
	}
	return name
}
