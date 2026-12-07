// Package admin is the staff UI (PLAN Roadmap 8, P4; slice 8.7 part 1): its own HTTPS listener on its own hostname, Discord
// sign-in for the owner and the staff allowlist (dev-fake for tests), server-side sessions with CSRF and Origin checks on
// every change, and server-rendered pages (templates/, static/) for the dashboard, the players, the operator documents and
// the audit log. No game route is mounted here and no staff route on the game listeners (cmd/cherry's tests walk both muxes).
//
// ponytail: sessions, sign-in state and blocks live in memory, so one process holds them and a restart signs every staff
// member out. The caps bound them; a second process needs shared storage (a sessions table, schema v4).
package admin

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"cherry/internal/auth"
	"cherry/internal/config"
	"cherry/internal/lpn"
	"cherry/internal/store"
)

// Timeouts and limits (PLAN P4). A session ends only after idleTimeout without a request: an active session is never signed
// out and a signed-in staff member never has to sign in again to make a change (owner, 2026-12-05; before: 30 minutes idle,
// 8 hours in all, and a Discord sign-in in the last 5 minutes for every change).
const (
	idleTimeout  = 60 * time.Minute
	maxSessions  = 256
	maxBodySmall = 4 << 10
	// docBodyCap bounds a draft's form: a document is at most store.MaxDocumentBytes, and a form-encoded byte can take
	// three bytes (%XX), so the cap is three times that plus the note and the token.
	docBodyCap = 3*store.MaxDocumentBytes + 64<<10
)

// Server is the staff listener: its routes, its TLS configuration and the state of its sign-ins and sessions. New builds
// it without listening (tests use it that way); Start listens too.
type Server struct {
	cfg    config.Config
	logger *log.Logger
	now    func() time.Time
	port   string          // listen.staff's port: the Host check and the origin
	origin string          // the expected Origin when staff.hostname is set
	owner  string          // the owner's identity: "discord:<id>" or "dev-<name>"
	allow  *auth.Allowlist // the other staff (staff.allowlist-file); nil without a file
	app    auth.DiscordApp // the Discord client (auth.mode discord)
	certs  *certStore
	limits limits

	mu       sync.Mutex
	logins   map[[32]byte]*loginState // by the SHA-256 of the sign-in state
	sessions map[[32]byte]*session    // by the SHA-256 of the session id
	blocked  map[string]time.Time     // client address -> blocked until

	rate rateRing          // the request counter's recent readings (the dashboard's requests per minute)
	bw   *bandwidthTracker // host outbound interface tracker and the monthly projection against staff.monthly-outbound-tb
	stop chan struct{}     // closed by Shutdown: ends sampleLoop

	// The Insights (insights.go, online.go) and Broadcast (broadcast.go): live-session hooks, so tests can supply their own.
	online          func() []lpn.Connection                                 // lpn.Online
	closeAid        func(aid string)                                        // lpn.CloseAid: ends an account's live connections (the kick)
	sessionCount    func() int                                              // lpn.SessionCount
	broadcastBanner func(message string) (int, int)                         // lpn.BroadcastBanner
	broadcastMaint  func(message string, duration time.Duration) (int, int) // lpn.BroadcastMaintPopup
	restart         func(broadcast bool)                                    // OnRestart; nil = this process cannot restart itself
	memo            memo                                                    // the Insights aggregates, kept for insightsTTL

	srv *http.Server
}

// limits are the per-address limiters of the sign-in routes and the counter of refused sign-ins that blocks an address.
type limits struct {
	loginMinute, loginHour, callbackMinute, refusals *auth.Limiter
}

// staffCipherSuites: ECDHE with AEAD only, for TLS 1.2 (TLS 1.3 has its own fixed suites). No static RSA: those belong to
// the game listener, which the native client needs (CONTRACT §6).
var staffCipherSuites = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
}

// New checks cfg and builds the server: the owner and the allowlist, the Discord client (discord mode), the certificates
// and the routes. It does not listen. logger gets the staff UI's log lines; nil means log.Default.
func New(cfg config.Config, logger *log.Logger) (*Server, error) {
	if logger == nil {
		logger = log.Default()
	}
	_, port, err := net.SplitHostPort(cfg.Staff)
	if err != nil {
		return nil, fmt.Errorf("admin: listen.staff %q: %w", cfg.Staff, err)
	}
	s := &Server{
		cfg: cfg, logger: logger, now: time.Now, port: port,
		logins:          map[[32]byte]*loginState{},
		sessions:        map[[32]byte]*session{},
		blocked:         map[string]time.Time{},
		bw:              newBandwidthTracker(readHostTxBytes, store.LoadBandwidthState, store.SaveBandwidthState),
		stop:            make(chan struct{}),
		online:          lpn.Online,
		closeAid:        lpn.CloseAid,
		sessionCount:    lpn.SessionCount,
		broadcastBanner: lpn.BroadcastBanner,
		broadcastMaint:  lpn.BroadcastMaintPopup,
		restart:         OnRestart,
		memo:            memo{items: map[string]memoItem{}},
		limits: limits{
			loginMinute:    auth.NewLimiter(10, time.Minute),
			loginHour:      auth.NewLimiter(60, time.Hour),
			callbackMinute: auth.NewLimiter(30, time.Minute),
			refusals:       auth.NewLimiter(5, 15*time.Minute),
		},
	}
	if cfg.StaffOutboundTB > 0 { // a Config made without Load (tests) keeps the default
		s.bw.budgetTB = int64(cfg.StaffOutboundTB)
	}
	if cfg.StaffHostname != "" {
		s.origin = originFor(cfg.StaffHostname, port)
	}
	if cfg.StaffOwner != "" {
		s.owner = identityOf(cfg.StaffOwner)
	}
	if cfg.StaffAllowlistFile != "" {
		al, err := auth.LoadAllowlist(cfg.StaffAllowlistFile, cfg.AuthMode == config.AuthDevFake, logger)
		if err != nil {
			return nil, fmt.Errorf("admin: staff allowlist: %w", err)
		}
		s.allow = al
	}
	if cfg.AuthMode == config.AuthDiscord {
		secret, err := auth.ReadSecret(cfg.DiscordSecretFile)
		if err != nil {
			return nil, fmt.Errorf("admin: %w", err)
		}
		s.app = auth.DiscordApp{ClientID: cfg.DiscordClientID, Secret: secret, Redirect: cfg.StaffRedirect}
	}
	certs, err := newCertStore(cfg.StaffCert, cfg.StaffKey, cfg.StaffHostname, s.now, logger)
	if err != nil {
		return nil, err
	}
	s.certs = certs
	s.srv = &http.Server{
		Handler:           s.wrap(s.routes()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          logger,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){}, // HTTP/1.1 only
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS12,
			CipherSuites:   staffCipherSuites,
			GetCertificate: certs.get,
			NextProtos:     []string{"http/1.1"},
		},
	}
	return s, nil
}

// Start builds the server and listens on listen.staff. With listen.staff empty it does nothing and returns nil: the staff
// UI is off, which is the lab's state.
func Start(cfg config.Config, logger *log.Logger) (*Server, error) {
	if cfg.Staff == "" {
		return nil, nil
	}
	if logger == nil {
		logger = log.Default()
	}
	s, err := New(cfg, logger)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.Staff)
	if err != nil {
		return nil, fmt.Errorf("admin: listen %s: %w", cfg.Staff, err)
	}
	host := cfg.StaffHostname
	if host == "" {
		host = "any"
	}
	logger.Printf("cherry: staff UI listening addr=%s host=%s owner=%s public=%t", ln.Addr(), host, auth.MaskIdentity(s.owner), cfg.Public)
	go s.sampleLoop()
	go func() {
		if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("cherry: staff UI stopped: %v", err)
		}
	}()
	return s, nil
}

// Serve serves TLS on ln until Shutdown.
func (s *Server) Serve(ln net.Listener) error { return s.srv.ServeTLS(ln, "", "") }

// Shutdown stops the sampler and the listener, flushes bandwidth state, and waits for the open requests, up to ctx.
func (s *Server) Shutdown(ctx context.Context) error {
	close(s.stop)
	if s.bw != nil {
		s.bw.flush(s.now())
	}
	return s.srv.Shutdown(ctx)
}

// Handler is the whole staff handler: the security headers, the Host check and the routes. Tests call it directly.
func (s *Server) Handler() http.Handler { return s.srv.Handler }

// routes is the staff mux. A method the path does not take gets 405 from the mux itself, so a GET on a POST route never
// reaches its handler.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/{file}", serveStatic)
	mux.HandleFunc("GET /favicon.ico", serveFavicon)
	mux.HandleFunc("GET /auth/login", s.handleLogin)
	mux.HandleFunc("GET /auth/callback", s.handleCallback)
	mux.HandleFunc("POST /auth/logout", s.actionFor(roleHelper, maxBodySmall, s.handleLogout))
	mux.HandleFunc("GET /{$}", s.pageFor(roleHelper, s.handleRoot))
	mux.HandleFunc("GET /stats.json", s.jsonPageFor(roleModerator, s.handleStats))
	mux.HandleFunc("GET /items", s.pageFor(roleHelper, s.handleItems))
	mux.HandleFunc("GET /items/export.json", s.pageFor(roleModerator, s.handleItemsExport))
	mux.HandleFunc("GET /items/{code}/preview", s.pageFor(roleHelper, s.handleItemPreview))
	mux.HandleFunc("POST /items/{code}/name", s.actionFor(roleHelper, maxBodySmall, s.handleItemNameSave))
	mux.HandleFunc("POST /items/{code}/reset", s.actionFor(roleHelper, maxBodySmall, s.handleItemNameReset))
	mux.HandleFunc("POST /items/{code}/pet-item", s.actionFor(roleModerator, maxBodySmall, s.handlePetItemSet))
	// Moderators draft, publish and roll back without the owner (owner, 2026-12-08); they discard only their own drafts.
	mux.HandleFunc("GET /docs", s.pageFor(roleModerator, s.handleDocsList))
	mux.HandleFunc("GET /docs/{name}", s.pageFor(roleModerator, s.handleDocHistory))
	mux.HandleFunc("POST /docs/{name}/draft", s.actionFor(roleModerator, docBodyCap, s.handleDraft))
	mux.HandleFunc("GET /docs/{name}/{version}", s.pageFor(roleModerator, s.handleDocVersion))
	mux.HandleFunc("POST /docs/{name}/{version}/validate", s.actionFor(roleModerator, maxBodySmall, s.handleValidate))
	mux.HandleFunc("POST /docs/{name}/{version}/publish", s.actionFor(roleModerator, maxBodySmall, s.handlePublish))
	mux.HandleFunc("POST /docs/{name}/{version}/discard", s.actionFor(roleModerator, maxBodySmall, s.handleDiscard))
	mux.HandleFunc("POST /docs/{name}/rollback", s.actionFor(roleModerator, maxBodySmall, s.handleRollback))
	mux.HandleFunc("GET /audit", s.page(s.handleAudit))
	mux.HandleFunc("GET /players", s.page(s.handlePlayers))
	mux.HandleFunc("GET /players/deleted", s.page(s.handleDeleted))
	mux.HandleFunc("GET /players/deleted/{id}", s.page(s.handleDeletedAvatar))
	mux.HandleFunc("GET /players/{id}", s.page(s.handlePlayer))
	mux.HandleFunc("POST /players/{id}/grant", s.action(maxBodySmall, s.handleGrant))
	mux.HandleFunc("POST /players/{id}/ban", s.action(maxBodySmall, s.handleBan))
	mux.HandleFunc("POST /players/{id}/unban", s.action(maxBodySmall, s.handleUnban))
	mux.HandleFunc("POST /players/{id}/rename", s.action(maxBodySmall, s.handleRename))
	mux.HandleFunc("POST /players/{id}/posts/{no}/remove", s.action(maxBodySmall, s.removal(store.RemovePlayerPost, "post-removed")))
	mux.HandleFunc("POST /players/{id}/guestbook/{no}/remove", s.action(maxBodySmall, s.removal(store.RemovePlayerGuestbookEntry, "entry-removed")))
	mux.HandleFunc("POST /players/{id}/comments/{no}/remove", s.action(maxBodySmall, s.removal(store.RemovePlayerComment, "comment-removed")))
	mux.HandleFunc("POST /players/{id}/media/{mid}/remove", s.action(maxBodySmall, s.handleMediaRemove))
	mux.HandleFunc("POST /players/{id}/kick", s.action(maxBodySmall, s.handleKick))
	mux.HandleFunc("POST /players/{id}/badges/grant", s.action(maxBodySmall, s.handleBadgeGrant))
	mux.HandleFunc("POST /players/{id}/badges/revoke", s.action(maxBodySmall, s.handleBadgeRevoke))
	mux.HandleFunc("POST /players/{id}/badges/wear", s.action(maxBodySmall, s.handleBadgeWear))
	mux.HandleFunc("GET /players/{id}/avatar/move", s.page(s.handleMoveReview))
	mux.HandleFunc("POST /players/{id}/avatar/move", s.action(maxBodySmall, s.handleMoveConfirm))
	mux.HandleFunc("GET /players/deleted/{id}/restore", s.page(s.handleRestoreReview))
	mux.HandleFunc("POST /players/deleted/{id}/restore", s.action(maxBodySmall, s.handleRestoreConfirm))
	mux.HandleFunc("GET /mail", s.page(s.handleMail))
	mux.HandleFunc("POST /mail/review", s.action(maxBodySmall, s.handleMailReview))
	mux.HandleFunc("POST /mail/send", s.action(maxBodySmall, s.handleMailSend))
	mux.HandleFunc("GET /mail/sent", s.page(s.handleMailSent))
	mux.HandleFunc("GET /balances", s.page(s.handleBalances))
	mux.HandleFunc("POST /balances/review", s.action(maxBodySmall, s.handleBalancesReview))
	mux.HandleFunc("POST /balances/apply", s.action(maxBodySmall, s.handleBalancesApply))
	mux.HandleFunc("GET /garden-buttons", s.pageFor(roleOwner, s.handleGardenButtons))
	mux.HandleFunc("GET /garden-buttons/icon/{name}", s.pageFor(roleOwner, s.handleGardenIcon))
	mux.HandleFunc("POST /garden-buttons/add", s.actionFor(roleOwner, maxBodySmall, s.handleGardenButtonAdd))
	mux.HandleFunc("POST /garden-buttons/remove", s.actionFor(roleOwner, maxBodySmall, s.handleGardenButtonRemove))
	mux.HandleFunc("GET /garden-buttons/custom/{id}", s.pageFor(roleOwner, s.handleGardenCustomIcon))
	mux.HandleFunc("POST /garden-buttons/pictures/add", s.actionFor(roleOwner, gardenIconBodyCap, s.handleGardenIconAdd))
	mux.HandleFunc("POST /garden-buttons/pictures/remove", s.actionFor(roleOwner, maxBodySmall, s.handleGardenIconRemove))
	// Avatar badges (badges.go): the catalog is the owner's; a picture is staff's (moderators and up), never the game's.
	mux.HandleFunc("GET /badges", s.pageFor(roleOwner, s.handleBadges))
	mux.HandleFunc("GET /badges/{id}/picture", s.page(s.handleBadgePicture))
	mux.HandleFunc("POST /badges/add", s.actionFor(roleOwner, badgeBodyCap, s.handleBadgeAdd))
	mux.HandleFunc("POST /badges/{id}/rename", s.actionFor(roleOwner, maxBodySmall, s.handleBadgeRename))
	mux.HandleFunc("POST /badges/{id}/remove", s.actionFor(roleOwner, maxBodySmall, s.handleBadgeRemove))
	mux.HandleFunc("GET /broadcast", s.page(s.handleBroadcast))
	mux.HandleFunc("POST /broadcast/send", s.action(maxBodySmall, s.handleBroadcastSend))
	mux.HandleFunc("GET /search", s.page(s.handleSearch))
	mux.HandleFunc("GET /online", s.page(s.handleOnline))
	mux.HandleFunc("GET /economy", s.page(s.handleEconomy))
	mux.HandleFunc("GET /activity", s.page(s.handleActivity))
	mux.HandleFunc("GET /geography", s.page(s.handleGeography))
	mux.HandleFunc("GET /reports", s.page(s.handleReports))
	mux.HandleFunc("GET /reports/{id}", s.page(s.handleReport))
	mux.HandleFunc("POST /reports/{id}/resolve", s.action(maxBodySmall, s.handleReportResolve))
	mux.HandleFunc("POST /reports/{id}/dismiss", s.action(maxBodySmall, s.handleReportDismiss))
	mux.HandleFunc("GET /chat", s.page(s.handleChatLog))
	mux.HandleFunc("GET /chat.json", s.jsonPage(s.handleChatJSON))
	mux.HandleFunc("GET /diary", s.page(s.handleDiary))
	mux.HandleFunc("GET /diary.json", s.jsonPage(s.handleDiaryJSON))
	mux.HandleFunc("GET /diary/{no}", s.page(s.handleDiaryEntry))
	mux.HandleFunc("POST /diary/remove-post", s.action(maxBodySmall, s.handleDiaryRemovePost))
	mux.HandleFunc("POST /diary/remove-comment", s.action(maxBodySmall, s.handleDiaryRemoveComment))
	mux.HandleFunc("GET /circles", s.page(s.handleCircles))
	mux.HandleFunc("GET /circles/{id}", s.page(s.handleCircle))
	mux.HandleFunc("POST /circles/{id}/edit", s.action(maxBodySmall, s.handleCircleEdit))
	mux.HandleFunc("POST /circles/{id}/kick-member", s.action(maxBodySmall, s.handleCircleKickMember))
	mux.HandleFunc("POST /circles/{id}/disband", s.action(maxBodySmall, s.handleCircleDisband))
	mux.HandleFunc("GET /bin", s.page(s.handleBin))
	mux.HandleFunc("GET /bin/photos", s.page(s.handlePhotos))
	mux.HandleFunc("GET /bin/photos/live", s.jsonPage(s.handlePhotos))
	mux.HandleFunc("POST /bin/photos/{id}/allow", s.action(maxBodySmall, s.handlePhotoAllow))
	mux.HandleFunc("POST /bin/photos/{id}/delete", s.actionFor(roleOwner, maxBodySmall, s.handlePhotoPurge))
	mux.HandleFunc("GET /photos", s.page(s.handlePhotos))
	// The live pages read /live and load the new pictures by themselves: neither counts as activity (jsonPage).
	mux.HandleFunc("GET /photos/live", s.jsonPage(s.handlePhotos))
	mux.HandleFunc("GET /photos/{id}/file", s.jsonPage(s.handlePhotoFile))
	mux.HandleFunc("POST /photos/{id}/remove", s.action(maxBodySmall, s.handlePhotoRemove))
	mux.HandleFunc("GET /settings", s.page(s.handleSettings))
	mux.HandleFunc("POST /settings/chat-days", s.action(maxBodySmall, s.handleChatDays))
	mux.HandleFunc("POST /settings/chat-days/reset", s.action(maxBodySmall, s.handleChatDaysReset))
	mux.HandleFunc("POST /settings/square-room-cap", s.action(maxBodySmall, s.handleSquareRoomCap))
	mux.HandleFunc("POST /settings/square-room-cap/reset", s.action(maxBodySmall, s.handleSquareRoomCapReset))
	mux.HandleFunc("POST /settings/upload-total-cap", s.action(maxBodySmall, s.handleUploadTotalCap))
	mux.HandleFunc("POST /settings/upload-total-cap/reset", s.action(maxBodySmall, s.handleUploadTotalCapReset))
	mux.HandleFunc("POST /settings/upload-quota-bytes", s.action(maxBodySmall, s.handleUploadQuotaBytes))
	mux.HandleFunc("POST /settings/upload-quota-bytes/reset", s.action(maxBodySmall, s.handleUploadQuotaBytesReset))
	mux.HandleFunc("POST /settings/upload-receive-cap", s.action(maxBodySmall, s.handleUploadReceiveCap))
	mux.HandleFunc("POST /settings/upload-receive-cap/reset", s.action(maxBodySmall, s.handleUploadReceiveCapReset))
	mux.HandleFunc("POST /settings/upload-jpeg-cap", s.action(maxBodySmall, s.handleUploadJPEGCap))
	mux.HandleFunc("POST /settings/upload-jpeg-cap/reset", s.action(maxBodySmall, s.handleUploadJPEGCapReset))
	mux.HandleFunc("POST /settings/upload-png-cap", s.action(maxBodySmall, s.handleUploadPNGCap))
	mux.HandleFunc("POST /settings/upload-png-cap/reset", s.action(maxBodySmall, s.handleUploadPNGCapReset))
	mux.HandleFunc("POST /settings/max-players", s.action(maxBodySmall, s.handleMaxPlayers))
	mux.HandleFunc("POST /settings/max-players/reset", s.action(maxBodySmall, s.handleMaxPlayersReset))
	mux.HandleFunc("POST /settings/image-filter", s.action(maxBodySmall, s.handleFilter))
	mux.HandleFunc("POST /settings/image-filter/key", s.action(maxBodySmall, s.handleFilterKey))
	mux.HandleFunc("POST /settings/image-filter/test", s.action(maxBodySmall, s.handleFilterTest))
	mux.HandleFunc("POST /settings/limit", s.action(maxBodySmall, s.handleLimit))
	mux.HandleFunc("POST /settings/limit/reset", s.action(maxBodySmall, s.handleLimitReset))
	mux.HandleFunc("POST /settings/staff/add", s.action(maxBodySmall, s.handleStaffAdd))
	mux.HandleFunc("POST /settings/staff/role", s.action(maxBodySmall, s.handleStaffRole))
	mux.HandleFunc("POST /settings/staff/remove", s.action(maxBodySmall, s.handleStaffRemove))
	mux.HandleFunc("POST /settings/maintenance-whitelist/add", s.action(maxBodySmall, s.handleMaintWhitelistAdd))
	mux.HandleFunc("POST /settings/maintenance-whitelist/remove", s.action(maxBodySmall, s.handleMaintWhitelistRemove))
	mux.HandleFunc("POST /settings/restart", s.action(maxBodySmall, s.handleRestart))
	// A state change reached by GET gets 405: a literal path beats the {version} wildcard of the GET page.
	mux.HandleFunc("GET /docs/{name}/draft", methodNotAllowed("POST"))
	mux.HandleFunc("GET /docs/{name}/rollback", methodNotAllowed("POST"))
	return mux
}

// methodNotAllowed answers 405 with the method the route takes.
func methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// wrap sets the security headers of every response (PLAN P4, "Requests") and refuses a Host that is not the staff hostname
// with 421 and no body. The check runs after the headers are set, so the 421 carries them too.
func (s *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		// same-origin, not no-referrer: under no-referrer a browser sends "Origin: null" on its own form posts, and the
		// Origin check of every action then refuses them (seen in Chrome, 2026-11-15). Nothing is sent cross-origin.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if s.cfg.Public {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !s.hostOK(r) {
			w.WriteHeader(http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostOK: with staff.hostname set, the Host header is that name, with the listen port when it is not the default.
func (s *Server) hostOK(r *http.Request) bool {
	if s.cfg.StaffHostname == "" {
		return true
	}
	h := strings.ToLower(r.Host)
	return h == s.cfg.StaffHostname || h == s.cfg.StaffHostname+":"+s.port
}

// expectedOrigin is the staff origin an Origin header must equal: https://<staff.hostname>[:port] when the hostname is set,
// else the origin of the request itself (the Host header is then not checked, and a browser sends its own).
func (s *Server) expectedOrigin(r *http.Request) string {
	if s.origin != "" {
		return s.origin
	}
	return "https://" + r.Host
}

// originFor is the https origin of host on port.
func originFor(host, port string) string {
	if port == "443" {
		return "https://" + host
	}
	return "https://" + host + ":" + port
}

// identityOf is the audit identity of a configured owner: a Discord id, or a dev-fake name that is already dev-<name>.
func identityOf(owner string) string {
	if strings.HasPrefix(owner, "dev-") {
		return owner
	}
	return "discord:" + owner
}

// clientIP is the connection's address. Nothing sits in front of the staff listener, so forwarded headers are not read.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
