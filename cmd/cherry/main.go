package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cherry/internal/admin"
	"cherry/internal/assets"
	"cherry/internal/auth"
	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/lpn"
	"cherry/internal/metrics"
	"cherry/internal/netsvc"
	"cherry/internal/opdata"
	"cherry/internal/room"
	"cherry/internal/store"
	"cherry/internal/thumbs"
	"cherry/internal/web"
)

// activate hands the configuration to the packages once, before anything reads a path. Most packages resolve their
// folders through config on each use; the thumbnail cache and the converted-item root are package variables set at
// init, and the gateway address decides how its observer frames, so they are assigned here.
func activate(c config.Config) {
	config.Activate(c)
	thumbs.DpCacheDir = filepath.Join(c.CacheDir, "dp-cache")
	assets.GeneratedItemRoot = filepath.Join(c.DataDir, "generated", "item")
	lpn.GatewayAddr = c.Gateway
}

// refusedLogger logs the connections a listener's cap turned away (httpx.ConnLimits).
func refusedLogger(logger *log.Logger, listener string) func(string) {
	return func(remote string) {
		metrics.ConnRefused.Add(1)
		logger.Printf("cherry: %s refused remote=%s: connection cap (limits.conns-per-address / limits.conns-total)", listener, remote)
	}
}

// loadOperatorData loads every operator document (opdata) in the order the packages need. A config file that fails its
// checks is an error; a published database version that fails them falls back inside opdata.
func loadOperatorData() error {
	for _, load := range []func() error{store.LoadOperatorData, room.LoadOperatorData, economy.LoadOperatorData, lpn.LoadOperatorData, web.LoadOperatorData} {
		if err := load(); err != nil {
			return err
		}
	}
	return nil
}

// listMapPacks keeps every map pack in the bucket servable, but lists only packs referenced by gardens/squares/circle in the
// client's first-run animation update list (saves 137 unreferenced packs / ~12.8 MB per fresh install).
func listMapPacks() {
	referenced := map[string]bool{}
	for _, packs := range [][]string{economy.ReferencedGardenPacks(), economy.ReferencedCirclePacks(), lpn.ReferencedSquarePacks()} {
		for _, p := range packs {
			referenced[p] = true
		}
	}
	assets.Archive.SetListedPacks(referenced)
}

// squares.json is hot, so a publish may name another map; gardens.json and circle.json change at a restart only.
func init() { opdata.AfterSwap("squares.json", listMapPacks) }

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.Lmicroseconds)
	cfg, err := config.Load(os.Args[1:], os.LookupEnv)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		logger.Fatalf("cherry: %v", err)
	}
	activate(cfg)
	// log.dir: start-up and shutdown lines go to stdout (the journal) and the file, so a failed start or a stop is visible
	// in `journalctl -u cherry`; everything in between goes to the file only (logfile.go). setLog switches both loggers.
	setLog := func(io.Writer) {}
	var logFile, lifecycle io.Writer
	if cfg.LogDir != "" {
		if lf, err := newHourlyLog(cfg.LogDir, cfg.LogKeepDays, cfg.LogMaxBytes); err != nil {
			logger.Printf("cherry: log.dir %s: %v (logging to stdout)", cfg.LogDir, err)
		} else {
			logFile, lifecycle = lf, io.MultiWriter(os.Stdout, lf)
			setLog = func(w io.Writer) { logger.SetOutput(w); log.SetOutput(w) }
			setLog(lifecycle)
		}
	}
	dns := cfg.DNS
	if dns == "" {
		dns = "off"
	}
	logger.Printf("cherry: config https=%s http=%s session=%s gateway=%s dns=%s admin=%s data=%s cache=%s public=%t auth=%s",
		cfg.HTTPS, cfg.HTTP, cfg.Session, cfg.Gateway, dns, cfg.Admin, cfg.DataDir, cfg.CacheDir, cfg.Public, cfg.AuthMode)
	logger.Printf("cherry: limits conns=%d/address %d total; api=%d/s burst %d; account=%d/s burst %d; guest=%d/min; retention idle-tokens=%dd chat=%dd",
		cfg.ConnsPerAddress, cfg.ConnsTotal, cfg.APIRate, cfg.APIBurst, cfg.AccountRate, cfg.AccountBurst, cfg.GuestPerMinute, cfg.IdleTokenDays, cfg.ChatDays)
	// CHERRY_FAKE_NOW (RFC 3339) moves the game clock (economy.NowFunc) for season tests. Records written meanwhile
	// carry the moved dates, so it runs only on a copy of the data: the data directory must not be the real folder.
	if v := os.Getenv("CHERRY_FAKE_NOW"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			logger.Fatalf("cherry: CHERRY_FAKE_NOW: %v", err)
		}
		if dir, _ := config.DataDir(); strings.EqualFold(filepath.Clean(dir), filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local", "Cherry")) {
			logger.Fatalf("cherry: CHERRY_FAKE_NOW refused on the real data folder %s; set LOCALAPPDATA or -data-dir to a copy", dir)
		}
		off := time.Until(t)
		economy.NowFunc = func() time.Time { return time.Now().Add(off) }
		logger.Printf("cherry: FAKE CLOCK game time starts at %s (offset %s)", t.Format(time.RFC3339), off)
	}
	// The session-key secret loads before the accounts: their rows derive or migrate with it (store/sessionkey.go).
	if cfg.SessionSecretFile != "" {
		if err := store.LoadSessionSecret(cfg.SessionSecretFile); err != nil {
			logger.Fatalf("cherry: %v", err)
		}
		logger.Printf("cherry: session keys derived from auth.session-secret-file")
	} else {
		logger.Printf("cherry: session keys stored in clear (auth.session-secret-file is empty)")
	}
	if err := openAccounts(cfg.DataDir); err != nil {
		logger.Fatalf("cherry: load accounts: %v", err)
	}
	// The limits in effect: the panel's stored values over the configured ones (store.EffectiveLimits). The connection caps
	// and the request buckets take them here, before any listener starts; the staff panel calls the same function on a save.
	web.ApplyLimits(store.EffectiveLimits(cfg))
	// The chat log's writer runs from here to the shutdown; the game handlers only enqueue (store/chatlog.go).
	store.StartChatLog()
	// openAccounts loaded the social, circle and Treasure World rows; the chat registry is lpn's and loads here.
	if err := lpn.LoadAvatarChat(); err != nil {
		logger.Fatalf("cherry: load chat rooms: %v", err)
	}
	// The original-asset store comes first: the operator checks below ask it which items have art.
	if err := assets.LoadArchive(); err != nil {
		logger.Fatalf("cherry: asset store: %v", err)
	}
	// Published database documents are offered first; each document then loads from its published version, the config
	// file or the embedded default (opdata). A published version that fails its checks does not stop Cherry.
	if err := store.OfferPublishedDocuments(); err != nil {
		logger.Fatalf("cherry: published documents: %v", err)
	}
	if err := loadOperatorData(); err != nil {
		logger.Fatalf("cherry: operator data: %v", err)
	}
	listMapPacks()
	// The first-use reads of requests (the shop catalog, the string table) happen now, after every operator file is
	// loaded: no request waits for them, and the catalog is built from the files requests will use.
	if err := economy.WarmArchive(); err != nil {
		logger.Fatalf("cherry: asset store: %v", err)
	}
	web.WarmArchive()
	economy.StartGardenIcons() // the custom Garden pictures ride in the patcher's animation list (assets overlay)
	// A failed roster migration leaves the old contracts in place (it restores them) and must not keep Cherry down.
	if err := economy.MigrateButlerRoster(time.Now()); err != nil {
		logger.Printf("cherry: butler roster migration skipped: %v", err)
	}
	// Players' room items follow the pets.json pairing in use (economy/petitems.go); a failure is retried at the next start.
	if err := economy.SyncMiniPetItems(); err != nil {
		logger.Printf("cherry: pet items not synced: %v", err)
	}
	// Remove other-species clothing kept from before species separation and refund its sell-back Gems once (economy/species_refund.go).
	if err := economy.MigrateSpeciesItems(); err != nil {
		logger.Printf("cherry: species item refund skipped: %v", err)
	}

	certs, err := netsvc.GenerateCerts(cfg.Hostnames...)
	if err != nil {
		logger.Fatalf("cherry: generate certs: %v", err)
	}
	// The operator's pair (tls.cert-file) serves the server.hostnames names; every other name keeps the self-signed pair.
	var operator *netsvc.PEMStore
	if cfg.TLSCert != "" {
		if operator, err = netsvc.NewPEMStore(cfg.TLSCert, cfg.TLSKey, time.Now, logger, "game"); err != nil {
			logger.Fatalf("cherry: %v", err)
		}
		logger.Printf("cherry: game certificate: operator PEM %s for %s; other names get the self-signed pair", cfg.TLSCert, strings.Join(cfg.Hostnames, ", "))
	} else {
		logger.Printf("cherry: game certificate: self-signed only (tls.cert-file is empty)")
	}

	// The sign-in and discovery routes exist on the HTTPS game port only; the plain HTTP port serves the game mux.
	svc, err := auth.New(cfg, logger)
	if err != nil {
		logger.Fatalf("cherry: auth: %v", err)
	}
	// A staff ban and a logout end the account's live connections (store.OnRevoke).
	store.OnRevoke = lpn.CloseAid
	store.OnTakeover = lpn.KickAid // a sign-in on another device: the older one is told, then closed
	// The staff UI's Restart button (owner) ends main's wait like a signal; main then starts the binary again (reexec). The
	// value says whether the owner ticked "Broadcast to server?".
	restartReq := make(chan bool, 1)
	if canReexec {
		admin.OnRestart = func(broadcast bool) {
			select {
			case restartReq <- broadcast:
			default: // a restart is already on its way
			}
		}
	}
	// The staff UI listens on its own address and hostname (PLAN P4). listen.staff empty (the lab) starts nothing.
	staff, err := admin.Start(cfg, logger)
	if err != nil {
		logger.Fatalf("cherry: staff UI: %v", err)
	}
	srv := &http.Server{
		Addr:              cfg.HTTPS,
		Handler:           httpx.WithLogging(web.NewGameMux(svc), logger),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		TLSConfig: &tls.Config{
			Certificates: certs,
			GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				return netsvc.OperatorCert(hello.ServerName, cfg.Hostnames, operator), nil
			},
			MinVersion:         tls.VersionTLS12,
			NextProtos:         []string{"http/1.1"},
			GetConfigForClient: netsvc.DenyBlockedSNI,
			CipherSuites: []uint16{
				tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_RSA_WITH_AES_128_CBC_SHA,
				tls.TLS_RSA_WITH_AES_256_CBC_SHA,
				tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
			},
		},
	}

	httpsLn, err := net.Listen("tcp", cfg.HTTPS)
	if err != nil {
		logger.Fatalf("cherry: listen https: %v", err)
	}
	httpLn, err := net.Listen("tcp", cfg.HTTP)
	if err != nil {
		logger.Fatalf("cherry: listen http: %v", err)
	}
	// The HTTP listeners take the connection caps here; the LPN listeners take them in their accept loops (admitRemote).
	httpsLn = httpx.Conns.Listener(httpsLn, refusedLogger(logger, "https"))
	httpLn = httpx.Conns.Listener(httpLn, refusedLogger(logger, "http"))
	gatewayLn, err := lpn.ListenObserver(lpn.GatewayAddr, logger)
	if err != nil {
		logger.Fatalf("cherry: listen observer %s: %v", lpn.GatewayAddr, err)
	}
	sessionLn, err := net.Listen("tcp", cfg.Session)
	if err != nil {
		logger.Fatalf("cherry: listen session %s: %v", cfg.Session, err)
	}
	go lpn.ServeSession(sessionLn, logger)

	var dnsConn *net.UDPConn
	if cfg.DNS != "" {
		dnsConn, err = netsvc.ListenDNS(cfg.DNS, logger)
		if err != nil {
			logger.Printf("cherry: dns unavailable, continuing without sink: %v", err)
		}
	}

	economy.ServeAdmin(cfg.Admin, logger)
	logger.Printf("cherry: https listening addr=%s", cfg.HTTPS)
	if logFile != nil {
		logger.Printf("cherry: logging to %s from now on (start-up and shutdown lines also here)", cfg.LogDir)
		setLog(logFile)
	}

	errc := make(chan error, 2)
	go func() {
		errc <- srv.ServeTLS(httpsLn, "", "")
	}()
	httpSrv := &http.Server{
		Addr:              cfg.HTTP,
		Handler:           httpx.WithLogging(web.NewPlainMux(), logger), // client port 80: the paths the client asks for, nothing else
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		errc <- httpSrv.Serve(httpLn)
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	maintCtx, maintStop := context.WithCancel(ctx)
	defer maintStop()
	go maintain(maintCtx, logger, cfg)
	go web.RunImageFilter(maintCtx)

	restarting, announce := false, false
	select { // each case first puts the journal back beside the log file: the shutdown is visible there too
	case err := <-errc:
		setLog(lifecycle)
		logger.Fatalf("cherry: https serve: %v", err)
	case <-ctx.Done():
		// A deploy, a rollback or a restart from the host (systemctl restart/stop: every agent-initiated restart) always
		// tells the players (owner, 2026-11-28).
		setLog(lifecycle)
		announce = true
		logger.Printf("cherry: signal received, shutting down")
	case announce = <-restartReq:
		setLog(lifecycle)
		restarting = true
		logger.Printf("cherry: restart requested, shutting down")
	}
	if announce {
		announceRestart(logger)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Printf("cherry: https shutdown: %v", err)
	}
	if staff != nil {
		if err := staff.Shutdown(shutdownCtx); err != nil {
			logger.Printf("cherry: staff UI shutdown: %v", err)
		}
	}
	_ = gatewayLn.Close()
	_ = sessionLn.Close()
	_ = httpLn.Close()
	if dnsConn != nil {
		_ = dnsConn.Close()
	}
	maintStop()
	store.StopChatLog()                           // the queued chat messages are written before the database closes
	if err := store.FlushTokenUse(); err != nil { // the last-use times the batch has not written yet
		logger.Printf("cherry: token last-use write at shutdown: %v", err)
	}
	if err := store.FlushPlayerIPs(); err != nil { // the last-connected IPs the batch has not written yet
		logger.Printf("cherry: player IP write at shutdown: %v", err)
	}
	if err := store.CloseStore(); err != nil {
		logger.Printf("cherry: close database: %v", err)
	}
	logger.Printf("cherry: shutdown complete")
	if restarting {
		// Same PID, so systemd sees no stop. A failed exec exits non-zero, which Restart=on-failure turns into a restart too.
		err := reexec()
		logger.Fatalf("cherry: restart: %v", err)
	}
}

// restartNotice is the in-game banner a restart sends (Cherry-made text, owner 2026-11-28: players wait in the game, which
// reconnects by itself; at most lpn.BannerMaxRunes so no phone cuts it); restartNoticeLead is how long the players online
// keep their connections after it, so the banner shows before the drop.
const (
	restartNotice     = "Server restart! Stay in the game."
	restartNoticeLead = 5 * time.Second
)

// announceRestart sends every live session the restart banner (lpn.BroadcastBanner, the staff Broadcast page's banner)
// and waits restartNoticeLead while the game still runs. With no one online it does not wait. The send runs on its own:
// it writes the sessions one after another and a stalled peer holds a write for up to 5 s (squareWriteTTL), which must
// not stretch the shutdown towards systemd's stop timeout (30 s on the host); live peers get it within milliseconds.
func announceRestart(logger *log.Logger) {
	n := lpn.SessionCount()
	if n == 0 {
		return
	}
	go lpn.BroadcastBanner(restartNotice)
	logger.Printf("cherry: restart banner going to %d sessions; shutting down in %s", n, restartNoticeLead)
	time.Sleep(restartNoticeLead)
}
