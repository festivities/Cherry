package economy

import (
	"sync"
	"time"
)

// The shops derive the same things from the whole catalog (over 100,000 rows since 2026-12-27) for every player: the
// day's deals, the clothing tabs and the gacha pools. They are built once and kept until something they depend on
// changes. Building them per request took about 45% of the server's CPU on 2026-12-30.

// shopKey is everything those values depend on: the game day (deals, limited windows), the scanned catalog and the
// operator files in use, each a new pointer when it is replaced, and the season the staff tool forces.
type shopKey struct {
	day       int64
	catalog   *shopCatalog
	prices    *Prices
	calendars *Calendars
	gacha     *Gacha
	season    string
}

// shopMemo holds the values of one shopKey. deals and pools are shared by every request: read them, never change them.
type shopMemo struct {
	deals func() dealSet
	pools func() gachaPools

	mu   sync.Mutex
	tabs map[string]func() string // clothing tab replies (fashionTab)
}

var (
	shopMemoMu  sync.Mutex
	shopMemoKey shopKey
	shopMemoNow *shopMemo
)

// memoAt returns the values for now, a fresh set when the key changed. Each value is built by the first request that
// needs it, outside shopMemoMu; requests for the same value wait for that one build. No build takes store.AccountsMu.
func memoAt(now time.Time) *shopMemo {
	key := shopKey{day: AttendDayKey(now), catalog: loadCatalog(), prices: ActivePrices(), calendars: ActiveCalendars(), gacha: ActiveGacha()}
	if p := seasonOverride.Load(); p != nil {
		key.season = *p
	}
	shopMemoMu.Lock()
	defer shopMemoMu.Unlock()
	if shopMemoNow == nil || shopMemoKey != key {
		shopMemoKey = key
		shopMemoNow = &shopMemo{
			deals: sync.OnceValue(func() dealSet { return drawDeals(now) }),
			pools: sync.OnceValue(buildGachaPools),
			tabs:  map[string]func() string{},
		}
	}
	return shopMemoNow
}

// tab returns the reply kept under key, built by build the first time. Keys must come from a fixed set.
func (m *shopMemo) tab(key string, build func() string) string {
	m.mu.Lock()
	f := m.tabs[key]
	if f == nil {
		f = sync.OnceValue(build)
		m.tabs[key] = f
	}
	m.mu.Unlock()
	return f()
}
