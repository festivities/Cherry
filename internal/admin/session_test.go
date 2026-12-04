package admin

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"cherry/internal/opdata"
)

const sessionCookie = "__Host-cherry-staff"

func TestIdleTimeout(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	fx.clk.advance(idleTimeout - time.Minute)
	expect(t, c.get("/"), http.StatusOK)
	fx.clk.advance(idleTimeout)
	expect(t, c.get("/"), http.StatusUnauthorized)
	expect(t, c.get("/"), http.StatusUnauthorized) // gone, not revived
}

// TestRotationOnLogin: a new login gets a new session id; the old one stops working.
func TestRotationOnLogin(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	old := c.cookies[sessionCookie]
	c.signInDev("owner")
	if c.cookies[sessionCookie] == "" || c.cookies[sessionCookie] == old {
		t.Fatal("a new login did not rotate the session id")
	}
	stolen := fx.client()
	stolen.cookies[sessionCookie] = old
	expect(t, stolen.get("/"), http.StatusUnauthorized)
}

// TestLogoutEndsSession: sign-out needs the CSRF token, then ends the session on the server and clears the cookie.
func TestLogoutEndsSession(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	old := c.cookies[sessionCookie]
	expect(t, c.post("/auth/logout", url.Values{}), http.StatusForbidden)
	expect(t, c.get("/"), http.StatusOK)
	out := c.post("/auth/logout", url.Values{"csrf": {c.csrf()}})
	expect(t, out, http.StatusSeeOther)
	if _, ok := c.cookies[sessionCookie]; ok {
		t.Fatal("the logout reply kept the session cookie")
	}
	ck := cookieOf(out, sessionCookie)
	if ck == nil || ck.MaxAge >= 0 {
		t.Fatalf("the logout reply does not expire the cookie: %+v", ck)
	}
	stolen := fx.client()
	stolen.cookies[sessionCookie] = old
	expect(t, stolen.get("/"), http.StatusUnauthorized)
}

// TestActiveSessionNeverEndsIdleOneDoes (owner, 2026-12-05): no fresh sign-in is needed for an action and an active session
// is never signed out; only idleTimeout (60 minutes) without a request ends it.
func TestActiveSessionNeverEndsIdleOneDoes(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	c.signInDev("owner")
	def, _ := opdata.Embedded("cherrytips.json")
	expect(t, c.post("/docs/cherrytips.json/draft", url.Values{"csrf": {c.csrf()}, "body": {string(def)}}), http.StatusSeeOther)
	for i := 0; i < 6; i++ { // three hours of activity, a request every 30 minutes
		fx.clk.advance(30 * time.Minute)
		expect(t, c.get("/"), http.StatusOK)
	}
	expect(t, c.post("/docs/cherrytips.json/1/publish", url.Values{"csrf": {c.csrf()}}), http.StatusOK)
	if idleTimeout != 60*time.Minute {
		t.Fatalf("idleTimeout = %v, want 60 minutes", idleTimeout)
	}
	fx.clk.advance(idleTimeout - time.Minute)
	expect(t, c.get("/"), http.StatusOK)
	fx.clk.advance(idleTimeout)
	expect(t, c.get("/"), http.StatusUnauthorized)
}

// TestPrivilegedNeedsSession: without a session a state change is the sign-in page, never an action.
func TestPrivilegedNeedsSession(t *testing.T) {
	fx := newFixture(t, devConfig())
	c := fx.client()
	expect(t, c.post("/docs/cherrytips.json/1/publish", url.Values{"csrf": {"x"}}), http.StatusUnauthorized)
	expect(t, c.post("/docs/cherrytips.json/rollback", url.Values{"csrf": {"x"}}), http.StatusUnauthorized)
}
