package web

import (
	"strconv"
	"testing"

	"cherry/internal/economy"
)

// TestGachaScreenDetails: the gacha screens carry the link values of spec gacha-pages section 6 (gachaDetail the gacha id,
// the two category rows the category id) as Garden button details; every other screen sends an empty one. The MENU shows
// none of the three.
func TestGachaScreenDetails(t *testing.T) {
	want := map[string]string{
		"goSomewhere(gachaDetail)":    strconv.FormatInt(economy.ActiveGacha().ID, 10),
		"goSomewhere(gachaCatg)":      strconv.FormatInt(economy.ActiveGacha().Category.ID, 10),
		"goSomewhere(gachaCatgNotap)": strconv.FormatInt(economy.ActiveGacha().Category.ID, 10),
	}
	seen := 0
	for _, m := range MenuLinks() {
		if m.Detail != want[m.Link] {
			t.Errorf("%s detail = %q, want %q", m.Link, m.Detail, want[m.Link])
		}
		if want[m.Link] != "" {
			seen++
		}
	}
	if seen != len(want) {
		t.Errorf("%d of the %d gacha screens are offered", seen, len(want))
	}
}
