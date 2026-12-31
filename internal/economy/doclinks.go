package economy

import (
	"fmt"
	"slices"

	"cherry/internal/opdata"
)

// The documents that must agree (opdata.Link). Each rule is also part of the startup check of the document that names
// the other's entries. Codes of clothing need no rule: prices.json always prices every category (checkPrices).
func init() {
	opdata.Link(exchangeFile, calendarsFile, exchangeFitsCalendars)
	opdata.Link(rewardsFile, calendarsFile, rewardsFitCalendars)
	opdata.Link(atelierFile, gatheringFile, atelierFitsGathering)
	opdata.Link(butlersFile, gatheringFile, func(b *Butlers, g *Gathering) error { return specialOrderFitsGathering(b.SpecialOrder, g) })
	opdata.Link(fishbossFile, fishingFile, fishBossFitsFishing)
	opdata.Link(spinFile, pricesFile, spinFitsPrices)
}

func (c *Calendars) hasSeason(name string) bool {
	return slices.ContainsFunc(c.Seasons, func(s seasonJSON) bool { return s.Name == name })
}

// exchangeFitsCalendars: every event's season is in the calendar file.
func exchangeFitsCalendars(e *Exchange, c *Calendars) error {
	for i, ev := range e.Events {
		if !c.hasSeason(ev.Season) {
			return fmt.Errorf("events[%d] (%s): season %q is not a season in calendars.json", i+1, ev.Season, ev.Season)
		}
	}
	return nil
}

// rewardsFitCalendars: every event quest's season is in the calendar file.
func rewardsFitCalendars(r *Rewards, c *Calendars) error {
	for _, e := range r.EventQuests {
		if !c.hasSeason(e.Season) {
			return fmt.Errorf("event quest %d: season %q is not a season in calendars.json", e.ID, e.Season)
		}
	}
	return nil
}

// atelierFitsGathering: a design's inputs are gathering drops or goods, and no good has the id of a drop.
func atelierFitsGathering(a *Atelier, g *Gathering) error {
	goods := map[int64]bool{}
	for _, good := range a.Goods {
		if _, gathered := g.drop(good.ID); gathered {
			return fmt.Errorf("good %d: id is a gathering drop", good.ID)
		}
		goods[good.ID] = true
	}
	for _, d := range a.Designs {
		for _, in := range d.Inputs {
			if _, gathered := g.drop(in.Item); !gathered && !goods[in.Item] {
				return fmt.Errorf("design %d: input %d is neither a gathering drop nor a good in goods", d.ID, in.Item)
			}
		}
	}
	return nil
}

// specialOrderFitsGathering: the materials of the butlers' special order are gathering drops.
func specialOrderFitsGathering(s SpecialOrder, g *Gathering) error {
	for _, m := range s.Materials {
		if _, ok := g.drop(m.Item); !ok {
			return fmt.Errorf("special_order: material %d is not a gathering drop", m.Item)
		}
	}
	return nil
}

// fishBossFitsFishing: the boss id is not a fish id (the fish picture handler serves the boss picture by id).
func fishBossFitsFishing(b *FishBoss, f *Fishing) error {
	if slices.ContainsFunc(f.Fish, func(fd FishDef) bool { return fd.ID == b.Boss.ID }) {
		return fmt.Errorf("boss id %d is also a fish id", b.Boss.ID)
	}
	return nil
}

// spinFitsPrices: the expected Gem payout of each Gem-priced tier stays below its price (spinPayout, sell-backs included),
// or players could spin for profit.
func spinFitsPrices(s *Spin, p *Prices) error {
	for _, g := range []struct {
		name string
		game *SpinGame
	}{{"lucky", &s.Lucky}, {"jackpot", &s.Jackpot}} {
		for i, t := range g.game.Tiers {
			if t.Currency != "GEM" {
				continue
			}
			if sum, total := spinPayout(p, t); sum >= t.Price*total {
				return fmt.Errorf("%s tier %d: expected Gem payout %.2f is not below the %d-Gem price", g.name, i+1, float64(sum)/float64(total), t.Price)
			}
		}
	}
	return nil
}
