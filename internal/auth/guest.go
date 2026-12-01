package auth

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"cherry/internal/metrics"
	"cherry/internal/store"
)

// Guest sign-in: GET /auth/v1/guest/start takes the start's query (challenge, return, state) and, instead
// of sending the browser to Discord, comes straight back to the callback with a one-time code the server minted. The
// callback turns it into a new identity guest-<random>, so every guest start is a new account; the exchange and the game's
// sign-in follow as for Discord. Guest accounts and everything they leave are deleted by the daily cleanup
// (web.PurgeGuests). The start limits and the open-attempt caps apply as for Discord.

type guestCodes struct {
	mu    sync.Mutex
	codes map[string]time.Time // code -> minted
}

func (g *guestCodes) mint(now time.Time) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.codes == nil {
		g.codes = map[string]time.Time{}
	}
	for k, t := range g.codes {
		if now.Sub(t) > attemptTTL {
			delete(g.codes, k)
		}
	}
	code := "guest:" + randomToken(32)
	g.codes[code] = now
	return code
}

// take consumes a minted code and returns the new guest identity.
func (g *guestCodes) take(code string, now time.Time) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.codes[code]
	delete(g.codes, code)
	if !ok || now.Sub(t) > attemptTTL {
		return "", false
	}
	return store.GuestIdentityPrefix + randomToken(16), true
}

// handleGuestStart: GET /auth/v1/guest/start?challenge=&return=&state= (the Discord start's query).
func (s *Service) handleGuestStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		page(w, http.StatusMethodNotAllowed, textMethod)
		return
	}
	ip := clientIP(r)
	now := s.Now()
	if !s.startMinute.Allow(ip, now) || !s.startHour.Allow(ip, now) {
		s.logger.Printf("cherry: auth guest start rate limited")
		metrics.RateLimited.Add(1)
		page(w, http.StatusTooManyRequests, textRateLimited)
		return
	}
	q := r.URL.Query()
	if !exactly(q, []string{"challenge", "return", "state"}, nil) {
		s.logger.Printf("cherry: auth guest start refused")
		page(w, http.StatusBadRequest, textBadLink)
		return
	}
	challenge, ret, state := q.Get("challenge"), q.Get("return"), q.Get("state")
	if !validChallenge(challenge) || !validState(state) || !validReturn(ret) {
		s.logger.Printf("cherry: auth guest start refused")
		page(w, http.StatusBadRequest, textBadLink)
		return
	}
	s.mu.Lock()
	s.purgeLocked(now)
	if len(s.attempts) >= maxAttempts || s.openFor(ip) >= maxAttemptsPerIP {
		s.mu.Unlock()
		s.logger.Printf("cherry: auth guest start refused: open sign-in cap")
		page(w, http.StatusTooManyRequests, textRateLimited)
		return
	}
	serverState := randomToken(32)
	s.attempts[serverState] = &attempt{challenge: challenge, ret: ret, state: state, ip: ip, created: now}
	s.mu.Unlock()
	redirect(w, "/auth/v1/discord/callback?code="+s.guest.mint(now)+"&state="+serverState)
}

// guestIdentity is the identity of a guest callback code, or ok false when the code is not a live guest code.
func (s *Service) guestIdentity(code string) (string, bool) {
	if !strings.HasPrefix(code, "guest:") {
		return "", false
	}
	return s.guest.take(code, s.Now())
}
