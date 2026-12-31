package economy

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
)

// linkedDocs opens a database and restarts on the defaults; the cleanup puts every document of this file's tests back.
func linkedDocs(t *testing.T) {
	t.Helper()
	docStore(t)
	t.Cleanup(resetLinkedDocs)
	restart(t)
}

func resetLinkedDocs() {
	exchangeFile.Reset()
	calendarsFile.Reset()
	rewardsFile.Reset()
	atelierFile.Reset()
	gatheringFile.Reset()
	butlersFile.Reset()
	fishbossFile.Reset()
	fishingFile.Reset()
	spinFile.Reset()
	pricesFile.Reset()
	gachaFile.Reset()
	newsFile.Reset()
	popupsFile.Reset()
}

func publishDoc(t *testing.T, name, body string) (store.DocResult, error) {
	t.Helper()
	v, err := store.SaveDraft(name, []byte(body), "tester", "")
	if err != nil {
		t.Fatal(err)
	}
	_, verr := store.Validate(name, v.Version)
	res, err := store.Publish(name, v.Version, "tester")
	if (verr == nil) != (err == nil) {
		t.Fatalf("%s: Validate says %v, Publish says %v", name, verr, err)
	}
	return res, err
}

// brokenLinks are changes that pass the checks of their own document and stopped the next start until 2027-01-01.
func brokenLinks(t *testing.T) []struct{ doc, body, want string } {
	noMaterial := fmt.Sprintf(`"item": %d`, ActiveButlers().SpecialOrder.Materials[0].Item)
	return []struct{ doc, body, want string }{
		{"calendars.json", mutateDefault(t, data.CalendarsJSON, `"name": "halloween"`, `"name": "spooky"`), `exchange.json and calendars.json do not fit together: events[1] (halloween)`},
		{"calendars.json", mutateDefault(t, data.CalendarsJSON, `"name": "winter"`, `"name": "cold"`), `rewards.json and calendars.json do not fit together: event quest`},
		{"gathering.json", mutateDefault(t, data.GatheringJSON, `"item": 110000`, `"item": 110999`), `atelier.json and gathering.json do not fit together: design 101201`},
		{"gathering.json", mutateDefault(t, data.GatheringJSON, noMaterial, `"item": 119999`), `gathering.json do not fit together`},
		{"fishing.json", strings.Replace(string(data.FishingJSON), fmt.Sprintf(`"id": %d`, ActiveFishing().Fish[0].ID), fmt.Sprintf(`"id": %d`, ActiveFishBoss().Boss.ID), 1), `fishboss.json and fishing.json do not fit together: boss id`},
		{"prices.json", mutateDefault(t, data.PricesJSON, `"HA": 200`, `"HA": 99999`), `spin.json and prices.json do not fit together: `},
	}
}

// TestPublishRefusesWhatTheNextStartCannotLoad: the check, the publish and the rollback refuse a version another document
// does not load beside, and the message names both.
func TestPublishRefusesWhatTheNextStartCannotLoad(t *testing.T) {
	linkedDocs(t)
	for _, c := range brokenLinks(t) {
		if err := opdata.Validate(c.doc, []byte(c.body)); err != nil {
			t.Fatalf("%s: the change must pass its own checks for this test: %v", c.doc, err)
		}
		if _, err := publishDoc(t, c.doc, c.body); !errors.Is(err, store.ErrInvalidDocument) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one naming %q", c.doc, err, c.want)
		}
		if _, err := store.PublishDocument(c.doc, []byte(c.body), "tester", "", 0); !errors.Is(err, store.ErrInvalidDocument) {
			t.Errorf("%s: PublishDocument = %v", c.doc, err)
		}
		if d := liveDoc(t, c.doc); d.Published != 0 {
			t.Fatalf("%s: v%d is published after a refusal", c.doc, d.Published)
		}
	}

	// In the right order it goes through: first the documents that name the season, then the calendar without it. Then their
	// rollback is refused, because their defaults name the season again.
	var quests []string
	for _, line := range strings.SplitAfter(string(data.RewardsJSON), "\n") {
		if !strings.Contains(line, `"season": "halloween"`) {
			quests = append(quests, line)
		}
	}
	for _, c := range []struct{ doc, body string }{
		{"exchange.json", mutateDefault(t, data.ExchangeJSON, `"season": "halloween"`, `"season": "winter"`)},
		{"rewards.json", strings.Join(quests, "")},
		{"calendars.json", mutateDefault(t, data.CalendarsJSON, `"name": "halloween"`, `"name": "spooky"`)},
	} {
		if _, err := publishDoc(t, c.doc, c.body); err != nil {
			t.Fatalf("%s in the right order: %v", c.doc, err)
		}
	}
	if _, err := store.Rollback("exchange.json", "tester"); !errors.Is(err, store.ErrInvalidDocument) || liveDoc(t, "exchange.json").Published != 1 {
		t.Fatalf("rollback of exchange.json = %v, want it refused and v1 still published", err)
	}
	restart(t)
	for _, name := range []string{"exchange.json", "rewards.json", "calendars.json"} {
		if d := liveDoc(t, name); d.Version == 0 || d.Version != d.Published || d.Rejected != nil {
			t.Errorf("%s after the restart = %+v, want the published v%d in use", name, d.Status, d.Published)
		}
	}
	if _, err := store.Rollback("calendars.json", "tester"); err != nil {
		t.Fatalf("rollback of calendars.json, which has the season again: %v", err)
	}
}

// TestStartSurvivesWhatPublishRefuses: were such a version published all the same (an older build did not refuse it), Cherry
// starts without it.
func TestStartSurvivesWhatPublishRefuses(t *testing.T) {
	linkedDocs(t)
	for i, c := range brokenLinks(t) {
		opdata.ResetOffers()
		resetLinkedDocs()
		opdata.Offer(c.doc, i+1, []byte(c.body))
		if err := LoadOperatorData(); err != nil {
			t.Errorf("%s: the start stops: %v", c.doc, err)
			continue
		}
		if d := liveDoc(t, c.doc); d.Source != "embedded default" || d.Rejected == nil || d.Rejected.Version != i+1 {
			t.Errorf("%s = %+v, want the default with v%d rejected", c.doc, d.Status, i+1)
		}
	}
}

// TestPricesPriceEveryClothingCategory: the categories of the Fashion Shop tabs cannot be left out.
func TestPricesPriceEveryClothingCategory(t *testing.T) {
	for _, tab := range []string{"MHAIR", "MDRESS", "MTOPS", "MBTTM", "MSHOE", "MACC"} {
		_, slots := fashionSlots(tab)
		for _, k := range slots {
			body := strings.Replace(string(data.PricesJSON), `"`+k+`": `, `"ZZ": `, 1)
			if err := opdata.Validate("prices.json", []byte(body)); err == nil || !strings.Contains(err.Error(), "clothing_prices: "+k+" has no price") {
				t.Errorf("without %s: %v", k, err)
			}
		}
	}
}

// TestShopAndNewsDocumentsAreLive: prices.json, gacha.json, news.json and popups.json change the game at the publish, and at
// the rollback.
func TestShopAndNewsDocumentsAreLive(t *testing.T) {
	linkedDocs(t)
	const code = "CUON004TV"
	now := NowFunc()
	banner := fmt.Sprintf(`"banners": [{"id": %d, "category": "Event", "title": "Live now", "link": "goSomewhere(closet)"}]`, CherryNewsBannerFirst)
	popup := fmt.Sprintf(`"popups": [{"no": %d, "title": "Live now", "sub": "x", "link": "goSomewhere(closet)", "background": "#112233", "text": "#ffffff", "button_skin": 1}]`, CherryPopupOperatorFirst)
	for _, c := range []struct {
		doc, body string
		changed   func() bool
	}{
		{"prices.json", mutateDefault(t, data.PricesJSON, `"clothing_prices": {`, `"exclude": ["`+code+`"], "clothing_prices": {`, `"ON": 250`, `"ON": 251`), func() bool {
			price, _ := classify(code)
			return price == 251 && !onSale(code, now)
		}},
		{"gacha.json", mutateDefault(t, data.GachaJSON, `"name": "Cherry Gacha"`, `"name": "Live Gacha"`), func() bool { return ActiveGacha().Name == "Live Gacha" }},
		{"news.json", mutateDefault(t, data.NewsJSON, `"banners": []`, banner), func() bool {
			for _, b := range ActiveNewsBanners(now) {
				if b.Title == "Live now" {
					return true
				}
			}
			return false
		}},
		{"popups.json", mutateDefault(t, data.PopupsJSON, `"popups": []`, popup), func() bool { return len(operatorPopupsInForce(now)) == 1 }},
	} {
		if c.changed() {
			t.Fatalf("%s: changed before the publish", c.doc)
		}
		if res, err := publishDoc(t, c.doc, c.body); err != nil || !res.Live || !c.changed() {
			t.Errorf("%s: publish = %+v, %v; changed = %v, want it live", c.doc, res, err, c.changed())
		}
		if res, err := store.Rollback(c.doc, "tester"); err != nil || !res.Live || c.changed() {
			t.Errorf("%s: rollback = %+v, %v; changed = %v, want the default live", c.doc, res, err, c.changed())
		}
	}
}
