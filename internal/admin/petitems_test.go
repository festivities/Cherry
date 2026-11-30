package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cherry/internal/assets"
	"cherry/internal/economy"
	"cherry/internal/opdata"
	"cherry/internal/thumbs"
)

// petItemsArchive makes the device archive hold the items the Item names page lists for the summoning items: RUPI00007,
// RUPI00008 and RUPI0000C with art, and the pets PUPE0000G and PUPE0000I with art. The pairing is the embedded pets.json:
// G = RUPI00007, I = RUPI0000C. RUPI00041 is paired and has no art here.
func petItemsArchive(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	prevCache := thumbs.DpCacheDir
	thumbs.DpCacheDir = t.TempDir()
	t.Cleanup(func() { thumbs.DpCacheDir = prevCache })
	for _, id := range []string{"122900007", "122900008", "122900012"} {
		writeArchiveFiles(t, filepath.Join(root, "interior", id), "dp.png", "fl_l0_a00.png")
	}
	for _, id := range []string{"326400016", "326400018"} {
		writeArchiveFiles(t, filepath.Join(root, "pet", id), "skeleton.xml", "dp.png", "behavior.xml")
	}
	prev := assets.Archive
	assets.Archive = assets.NewLocal(map[string][]string{"static/item/": {root}})
	t.Cleanup(func() { assets.Archive = prev })
}

func writeArchiveFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPetItemRolesAndSave: Helpers see a pet's summoning item and cannot change it (403 on the POST); a Moderator's JSON save
// answers the version and every pet it moved, a plain POST goes back with a notice, and a bad item is a 400 in JSON. The
// pets page offers the form and the picker to Moderators only, and the version page of pets.json carries the notice.
func TestPetItemRolesAndSave(t *testing.T) {
	petItemsArchive(t)
	fx := newFixture(t, devConfig())
	t.Cleanup(func() { _, _ = opdata.Swap("pets.json", 0, nil) }) // back to the embedded pairing (runs before the env restore)
	owner := fx.client()
	owner.signInDev("owner")
	expect(t, owner.post("/settings/staff/add", url.Values{
		"csrf": {owner.csrf()}, "identity": {"dev-vol"}, "role": {"helper"}, "note": {"Volunteer"},
	}), http.StatusSeeOther)
	expect(t, owner.post("/settings/staff/add", url.Values{
		"csrf": {owner.csrf()}, "identity": {"dev-mod"}, "role": {"moderator"}, "note": {"Mod"},
	}), http.StatusSeeOther)
	helper := fx.client()
	helper.signInDev("vol")
	mod := fx.client()
	mod.signInDev("mod")

	// Helper: read-only block, refused POST.
	expect(t, helper.post("/items/PUPE0000G/pet-item", url.Values{"csrf": {helper.csrf()}, "item": {"RUPI0000C"}}), http.StatusForbidden)
	if item, _ := economy.MiniPetItem("PUPE0000G"); item != "RUPI00007" {
		t.Fatalf("a refused helper POST changed PUPE0000G to %s", item)
	}
	hpage := helper.get("/items?group=pets&q=PUPE0000G")
	expect(t, hpage, http.StatusOK)
	if !strings.Contains(hpage.body, "Summoning item") || !strings.Contains(hpage.body, "RUPI00007") {
		t.Fatal("helper pet card lacks the summoning item block")
	}
	if strings.Contains(hpage.body, `class="pet-item-form"`) || strings.Contains(hpage.body, `id="pet-item-picker"`) || strings.Contains(hpage.body, `id="pet-item-codes"`) {
		t.Fatal("helper sees the summoning item editor")
	}

	// Moderator, JSON: the swap with PUPE0000I answers both pets.
	r := mod.req(http.MethodPost, "/items/PUPE0000G/pet-item", url.Values{"csrf": {mod.csrf()}, "item": {"RUPI0000C"}})
	r.Header.Set("Accept", "application/json")
	resp := mod.send(r)
	expect(t, resp, http.StatusOK)
	var out economy.PetItemResult
	if err := json.Unmarshal([]byte(resp.body), &out); err != nil {
		t.Fatal(err)
	}
	want := []economy.PetItemChange{
		{Pet: "PUPE0000G", PetName: "Mixed Breed", OldItem: "RUPI00007", Item: "RUPI0000C", ItemName: "Mixed Breed"},
		{Pet: "PUPE0000I", PetName: "Mame Shiba", OldItem: "RUPI0000C", Item: "RUPI00007", ItemName: "Mame Shiba"},
	}
	if out.Version != 1 || out.Warning != "" || len(out.Changes) != 2 || out.Changes[0] != want[0] || out.Changes[1] != want[1] {
		t.Fatalf("JSON reply = %+v, want version 1 with both pets moved", out)
	}
	if item, _ := economy.MiniPetItem("PUPE0000I"); item != "RUPI00007" {
		t.Fatalf("PUPE0000I item = %s after the swap, want RUPI00007", item)
	}

	// Moderator, plain POST: back to the first pairing, with the notice.
	plain := mod.post("/items/PUPE0000G/pet-item", url.Values{
		"csrf": {mod.csrf()}, "item": {"RUPI00007"}, "return": {"/items?group=pets"},
	})
	expect(t, plain, http.StatusSeeOther)
	if loc := plain.Header.Get("Location"); !strings.Contains(loc, "/items?") || !strings.Contains(loc, "notice=pet-item-saved") {
		t.Fatalf("plain POST redirect = %q", loc)
	}
	if item, _ := economy.MiniPetItem("PUPE0000G"); item != "RUPI00007" {
		t.Fatalf("PUPE0000G item = %s after the plain POST, want RUPI00007", item)
	}

	// Bad items are refused as JSON 400: no art, and not a room item.
	for _, item := range []string{"RUPI00041", "CUHA0066I"} {
		bad := mod.req(http.MethodPost, "/items/PUPE0000G/pet-item", url.Values{"csrf": {mod.csrf()}, "item": {item}})
		bad.Header.Set("Accept", "application/json")
		badResp := mod.send(bad)
		expect(t, badResp, http.StatusBadRequest)
		if !strings.Contains(badResp.body, `"error"`) {
			t.Fatalf("bad item %s reply = %s", item, badResp.body)
		}
	}

	// Moderator page: the form, the datalist and the picker with every Minipet item; the RUPI card says what it summons.
	mpage := mod.get("/items?group=pets&q=PUPE0000G")
	expect(t, mpage, http.StatusOK)
	for _, need := range []string{`class="pet-item-form"`, `id="pet-item-codes"`, `id="pet-item-picker"`, `data-pick-code="RUPI0000C"`, `data-pet-item-choose`} {
		if !strings.Contains(mpage.body, need) {
			t.Fatalf("moderator pet page lacks %s", need)
		}
	}
	furniture := mod.get("/items?group=furniture&q=RUPI00007")
	expect(t, furniture, http.StatusOK)
	if !strings.Contains(furniture.body, "Summons: Mixed Breed (PUPE0000G)") {
		t.Fatal("RUPI00007 card does not say what it summons")
	}

	// Owner: the pets.json version page carries the notice about the Item names page.
	version := owner.get("/docs/pets.json/1")
	expect(t, version, http.StatusOK)
	if !strings.Contains(version.body, "Pet summoning items are also changed on the Item names page") {
		t.Fatal("pets.json version page lacks the Item names notice")
	}
}
