// Package config is Cherry's startup configuration: the listeners, the state and cache directories, the public-server
// switch, the auth mode and the operator hostnames. Each setting comes from its flag, else its environment variable,
// else the JSON file (-config or CHERRY_CONFIG), else its default. Standard library only: every package may use it.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"
)

// Auth modes (auth.mode). lab-guest is today's device-bound guest login; discord signs players in through Discord;
// dev-fake replaces Discord with a test provider (CONTRACT §3, §9).
const (
	AuthLabGuest = "lab-guest"
	AuthDiscord  = "discord"
	AuthDevFake  = "dev-fake"
)

// Sign-up modes (auth.signup): who may get an account for the first time (CONTRACT §3, PLAN P6).
const (
	SignupOpen      = "open"
	SignupAllowlist = "allowlist"
	SignupClosed    = "closed"
)

// Config is the effective configuration. A listen address is a net.Listen address; DNS "" means the sink is off.
type Config struct {
	// The staff UI (listen.staff and staff.*; internal/admin). Empty Staff means the staff UI is off.
	Staff, StaffHostname, StaffCert, StaffKey, StaffOwner, StaffAllowlistFile, StaffRedirect string

	HTTPS, HTTP, Session, Gateway, DNS, Admin string
	DataDir, CacheDir                         string
	Public                                    bool
	Hostnames                                 []string
	TLSCert, TLSKey                           string // the game listener's operator pair (tls.cert-file, tls.key-file); "" = self-signed only
	AuthMode                                  string
	Signup, AllowlistFile                     string // resolved by parse: Signup is never "" there (DefaultSignup)
	DiscordClientID, DiscordSecretFile        string // the secret itself is read from the file, never a setting
	DiscordRedirect                           string
	SessionSecretFile                         string // auth.session-secret-file: derives the session keys (store.LoadSessionSecret)
	ServerName                                string
	UploadsOff                                bool   // uploads.enabled = false; the zero value is on (tests, an unactivated config)
	UploadQuotaBytes                          int64  // uploads.quota-bytes: per account, all picture kinds together; 0 takes the default
	UploadMaxTotalBytes                       int64  // uploads.max-total-bytes: total stored bytes across all photo kinds; 0 takes the default
	UploadMaxReceiveBytes                     int64  // uploads.max-receive-bytes: hard max bytes accepted for one upload before compression; 0 takes the default
	UploadMaxJPEGBytes                        int64  // uploads.max-jpeg-bytes: target max bytes of a stored JPEG picture; 0 takes the default
	UploadMaxPNGBytes                         int64  // uploads.max-png-bytes: target max bytes of a stored transparent PNG picture; 0 takes the default
	MaxPlayers                                int    // limits.max-players: concurrent logged-in players; 0 takes the default unless MaxPlayersUnlimited
	MaxPlayersUnlimited                       bool   // true when limits.max-players was explicitly set to 0 (unlimited)
	File                                      string // the JSON file read, "" when none
	// Limits (internal/httpx): connections per address and in all across the game listeners, and token buckets for game
	// requests per address and per account (rate a second, burst). A rate of 0 is off. GuestPerMinute caps guest/generate.
	ConnsPerAddress, ConnsTotal                  int
	APIRate, APIBurst, AccountRate, AccountBurst int
	GuestPerMinute                               int
	// Static GETs (asset files, pictures) per address, and frames a second per gateway or session connection (PLAN 8.6b
	// part 5). A frame over the limit is dropped; a connection that sends ten times the rate for long enough is closed.
	StaticRate, StaticBurst, FrameRate, FrameBurst int
	// Retention: days an alias token may stay unused. ChatDays is how long the chat log keeps a player's message (0 keeps every
	// one). DeletedDays is unused since 2026-11-21 (deleted avatars are kept); it is parsed so the key stays accepted.
	DeletedDays, IdleTokenDays, ChatDays int
	// LedgerDays is how long raw ledger lines are kept once their day is rolled up (0 keeps every line; store.LedgerMinDays is
	// the least the sweep uses). GeoCountryURL is the country.is batch endpoint the staff country lookup posts networks to
	// ("" = off).
	LedgerDays    int
	GeoCountryURL string
	// WebURL is the players' website (links.web-url) that the game's "Share Diary" and "Share Your Room" links open; "" = no links.
	WebURL string
	// The log file (cmd/cherry logfile.go): LogDir "" logs to stdout only (the journal under systemd); otherwise hourly files
	// there, gzipped once their hour ends and deleted after LogKeepDays (0 = no age limit) or beyond LogMaxBytes in all
	// (0 = no size limit).
	LogDir      string
	LogKeepDays int
	LogMaxBytes int64
	// StaffOutboundTB is the host's monthly outbound allowance in decimal TB for the staff dashboard's bandwidth card.
	StaffOutboundTB int
	// TrustCloudflare trusts CF-Connecting-IP when the TCP peer is inside Cloudflare's published IP ranges.
	TrustCloudflare bool
	// WebBridge is where the web client's server (Strawberry) calls from: X-Strawberry is trusted from these networks only.
	WebBridge []netip.Prefix
	// AssetsGzipOff disables in-transit gzip compression of eligible static text assets (.plist/.aniproj/.xml/.json/.ast/.ini).
	// The zero value is false (enabled).
	AssetsGzipOff bool
}

// setting is one row of the table. The flag is the key with dashes for dots, the environment name is CHERRY_ plus the
// key in upper case with underscores. An empty default for a directory means the user cache directory plus Cherry.
type setting struct{ key, def, help string }

var settings = []setting{
	{"listen.https", ":443", "HTTPS listener: game, web pages, certificates"},
	{"listen.http", ":80", "plain HTTP listener"},
	{"listen.session", ":10123", "session listener (LO frames)"},
	{"listen.gateway", ":10000", "gateway frame listener"},
	{"listen.dns", ":53", "DNS sink and relay, UDP; empty turns it off; server.public turns it off unless set"},
	{"listen.admin", "127.0.0.1:8099", "loopback staff tool"},
	{"data.dir", "", "state: stores, media, config, secrets, converted items"},
	{"cache.dir", "", "re-downloadable caches: static, dp-cache"},
	{"server.public", "false", "public server: needs auth.mode discord, no DNS sink"},
	{"server.hostnames", "", "operator hostnames, added to the certificate names (comma-separated)"},
	{"server.trust-cloudflare", "false", "trust CF-Connecting-IP when the TCP peer is in Cloudflare's published IP ranges (for a Cloudflare CDN in front of static paths)"},
	{"server.web-bridge", "127.77.0.0/24", "addresses or networks the web client's server (Strawberry) calls from: a player's address is taken from its X-Strawberry header (comma-separated; the default is Strawberry on this host; empty trusts nobody)"},
	{"assets.gzip", "true", "gzip-compress eligible static text assets (.plist/.aniproj/.xml/.json/.json2/.ast/.ini) in transit when the client sends Accept-Encoding: gzip (files on disk stay unmodified)"},
	{"tls.cert-file", "", "PEM certificate chain (RSA) for the server.hostnames names on the game HTTPS listener; reloaded when the file changes; empty = self-signed only"},
	{"tls.key-file", "", "PEM private key for tls.cert-file"},
	{"auth.mode", AuthLabGuest, "lab-guest, discord or dev-fake"},
	{"auth.signup", "", "open, allowlist or closed: who may make a new account (empty = allowlist in discord mode, open otherwise; lab-guest ignores it)"},
	{"auth.allowlist-file", "", "text file of Discord ids allowed to make a new account (auth.signup allowlist): one per line, discord:<id> or <id>, # comments"},
	{"auth.discord.client-id", "", "Discord application client id (auth.mode discord)"},
	{"auth.discord.secret-file", "", "file holding the Discord client secret; mode 0600 off Windows; the secret is never a value"},
	{"auth.discord.redirect", "", "the exact OAuth callback URL registered with Discord (https)"},
	{"auth.session-secret-file", "", "file of at least 32 random bytes that derives the session keys (mode 0600 off Windows); required when server.public=true; empty keeps the keys stored in clear"},
	{"server.name", "Cherry", "operator display name in discovery (1 to 64 characters)"},
	{"listen.staff", "", "staff UI listener (HTTPS, own hostname, Discord sign-in); empty turns the staff UI off"},
	{"staff.hostname", "", "staff UI hostname: required with listen.staff when server.public is true; the Host header must match it"},
	{"staff.tls-cert-file", "", "PEM certificate chain for the staff hostname (required when public; reloaded when the file changes); empty = self-signed for local use"},
	{"staff.tls-key-file", "", "PEM private key for staff.tls-cert-file"},
	{"staff.owner", "", "the owner's Discord user id (required with listen.staff in discord mode; dev-<name> in dev-fake)"},
	{"staff.allowlist-file", "", "text file of other staff: Discord ids, one per line, same format as auth.allowlist-file (dev-<name> in dev-fake); re-read on change, fail closed"},
	{"staff.monthly-outbound-tb", "10", "the host's monthly outbound allowance in decimal TB that the staff dashboard's bandwidth card projects against (a label only: nothing is capped; at least 1)"},
	{"staff.discord.redirect", "", "the exact staff OAuth callback registered with Discord: https://<staff.hostname>[:port]/auth/callback (the client id and secret are auth.discord.*)"},
	{"uploads.enabled", "true", "picture uploads (diary photos, My Room thumbnails, profile pictures); false refuses new uploads with 503, reads still serve"},
	{"uploads.quota-bytes", "52428800", "bytes of pictures each account may hold, diary, room and profile together (default 50 MiB; 1 MiB to 10 GiB)"},
	{"uploads.max-total-bytes", "104857600", "bytes of pictures the server keeps across diary, room and profile (default 100 MiB; 1 MiB to 100 GiB)"},
	{"uploads.max-receive-bytes", "20971520", "max bytes accepted for one picture upload before compression (default 20 MiB; 1 MiB to 100 MiB)"},
	{"uploads.max-jpeg-bytes", "153600", "target max bytes of a stored JPEG picture after compression (default 150 KiB; 16 KiB to 100 MiB)"},
	{"uploads.max-png-bytes", "153600", "target max bytes of a stored transparent PNG picture after compression (default 150 KiB; 16 KiB to 100 MiB)"},
	{"limits.max-players", "200", "concurrent logged-in players (default 200; 0 to 10000; 0 = unlimited)"},
	{"limits.conns-per-address", "1024", "open connections from one address across the game listeners (identity modes: 256)"},
	{"limits.conns-total", "4096", "open connections in all across the game listeners (identity modes: 4096)"},
	{"limits.api-rate", "0", "game requests a second an address earns, token bucket; static asset GETs are exempt (identity modes: 30; 0 = off)"},
	{"limits.api-burst", "0", "game requests an address may send at once (identity modes: 400)"},
	{"limits.account-rate", "0", "game requests a second an account earns, token bucket per AV_AUTH account (identity modes: 10; 0 = off)"},
	{"limits.account-burst", "0", "game requests an account may send at once (identity modes: 200)"},
	{"limits.guest-per-minute", "0", "guest/generate calls an address may make a minute (identity modes: 20; 0 = off)"},
	{"limits.static-rate", "0", "static GETs (asset files, pictures) an address earns a second, token bucket (identity modes: 200; 0 = off)"},
	{"limits.static-burst", "0", "static GETs an address may send at once (identity modes: 5000)"},
	{"limits.frame-rate", "0", "frames a second a gateway or session connection earns, token bucket; over it frames are dropped (identity modes: 100; 0 = off)"},
	{"limits.frame-burst", "0", "frames a connection may send at once (identity modes: 400); ten times both values close a flooding connection"},
	{"retention.deleted-days", "30", "unused since 2026-11-21: deleted avatars are kept with no expiry (deleted_avatars); the key is still accepted"},
	{"retention.idle-token-days", "30", "days an alias token may go unused before it is pruned; the device then signs in again"},
	{"retention.chat-days", "30", "days the chat log keeps a player's message, then the sweep deletes it; 0 keeps every message"},
	{"retention.ledger-days", "30", "days raw ledger lines are kept once their day is rolled up into the daily totals (30 at least); 0 keeps every line"},
	{"geo.country-url", "https://api.country.is/", "country.is batch endpoint for the staff pages' country of every avatar (the /24 or /48 network of its last connection is sent, never the address); empty = off, the pages then show no new country"},
	{"links.web-url", "", "https address of the web client that shared links open: <address>/?diary=<avatar id> and <address>/?room=<avatar id>; empty = the game's share buttons answer with an error"},
	{"log.dir", "", "absolute directory for the log: hourly files cherry-YYYYMMDD-HH.log, gzipped when the hour ends (start-up and shutdown lines also go to stdout); empty = stdout only"},
	{"log.keep-days", "14", "days the log files in log.dir are kept; 0 = no age limit"},
	{"log.max-bytes", "26843545600", "bytes the log files in log.dir may take in all, oldest deleted first (default 25 GiB); 0 = no size limit"},
}

// identityDefaults are the limit settings' defaults in identity modes (discord, dev-fake); lab-guest keeps the table's
// values, which are off. A value the operator sets is kept in every mode.
var identityDefaults = map[string]string{
	"limits.conns-per-address": "256", "limits.conns-total": "4096",
	"limits.api-rate": "30", "limits.api-burst": "400",
	"limits.account-rate": "10", "limits.account-burst": "200",
	"limits.guest-per-minute": "20",
	"limits.static-rate":      "200", "limits.static-burst": "5000",
	"limits.frame-rate": "100", "limits.frame-burst": "400",
}

// Load resolves the configuration and checks it. args are the command-line flags, lookup reads the environment
// (os.LookupEnv in production; a set-but-empty variable counts as a value). flag.ErrHelp means -h was asked and the
// table was printed.
func Load(args []string, lookup func(string) (string, bool)) (Config, error) {
	c, err := parse(args, lookup)
	if err != nil {
		return Config{}, err
	}
	return c, c.check()
}

// parse resolves every setting without checking the combination.
func parse(args []string, lookup func(string) (string, bool)) (Config, error) {
	fs := flag.NewFlagSet("cherry", flag.ContinueOnError)
	fs.Usage = func() { usage(fs.Output()) }
	var file string
	fs.StringVar(&file, "config", "", "JSON file with the same keys as the table (env CHERRY_CONFIG)")
	flagVals := map[string]string{}
	for _, s := range settings {
		fs.Func(flagName(s.key), s.help, func(v string) error {
			flagVals[s.key] = v
			return nil
		})
	}
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("config: unexpected argument %q", fs.Arg(0))
	}
	if file == "" {
		file, _ = lookup("CHERRY_CONFIG")
	}

	values := map[string]string{}
	set := map[string]bool{}
	for _, s := range settings {
		values[s.key] = s.def
	}
	if file != "" {
		fileVals, err := readFile(file)
		if err != nil {
			return Config{}, err
		}
		for k, v := range fileVals {
			values[k], set[k] = v, true
		}
	}
	for _, s := range settings {
		if v, ok := lookup(envName(s.key)); ok {
			values[s.key], set[s.key] = v, true
		}
	}
	for k, v := range flagVals {
		values[k], set[k] = v, true
	}
	if IsIdentity(values["auth.mode"]) {
		for k, def := range identityDefaults {
			if !set[k] {
				values[k] = def
			}
		}
	}

	uploadsOn, err := strconv.ParseBool(values["uploads.enabled"])
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.enabled: %q is not true or false", values["uploads.enabled"])
	}
	trustCF, err := strconv.ParseBool(values["server.trust-cloudflare"])
	if err != nil {
		return Config{}, fmt.Errorf("config: server.trust-cloudflare: %q is not true or false", values["server.trust-cloudflare"])
	}
	assetsGzip, err := strconv.ParseBool(values["assets.gzip"])
	if err != nil {
		return Config{}, fmt.Errorf("config: assets.gzip: %q is not true or false", values["assets.gzip"])
	}
	quotaBytes, err := strconv.ParseInt(values["uploads.quota-bytes"], 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.quota-bytes: %q is not a whole number", values["uploads.quota-bytes"])
	}
	maxTotalBytes, err := strconv.ParseInt(values["uploads.max-total-bytes"], 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.max-total-bytes: %q is not a whole number", values["uploads.max-total-bytes"])
	}
	maxReceiveBytes, err := strconv.ParseInt(values["uploads.max-receive-bytes"], 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.max-receive-bytes: %q is not a whole number", values["uploads.max-receive-bytes"])
	}
	maxJPEGBytes, err := strconv.ParseInt(values["uploads.max-jpeg-bytes"], 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.max-jpeg-bytes: %q is not a whole number", values["uploads.max-jpeg-bytes"])
	}
	maxPNGBytes, err := strconv.ParseInt(values["uploads.max-png-bytes"], 10, 64)
	if err != nil {
		return Config{}, fmt.Errorf("config: uploads.max-png-bytes: %q is not a whole number", values["uploads.max-png-bytes"])
	}
	logMaxBytes, err := strconv.ParseInt(values["log.max-bytes"], 10, 64)
	if err != nil || logMaxBytes < 0 {
		return Config{}, fmt.Errorf("config: log.max-bytes: %q is not a whole number of zero or more", values["log.max-bytes"])
	}
	c := Config{
		UploadsOff: !uploadsOn, UploadQuotaBytes: quotaBytes,
		UploadMaxTotalBytes: maxTotalBytes, UploadMaxReceiveBytes: maxReceiveBytes,
		UploadMaxJPEGBytes: maxJPEGBytes, UploadMaxPNGBytes: maxPNGBytes,
		HTTPS: values["listen.https"], HTTP: values["listen.http"], Session: values["listen.session"],
		Gateway: values["listen.gateway"], DNS: values["listen.dns"], Admin: values["listen.admin"],
		AuthMode: values["auth.mode"], File: file,
		Signup: values["auth.signup"], AllowlistFile: values["auth.allowlist-file"],
		DiscordClientID: values["auth.discord.client-id"], DiscordSecretFile: values["auth.discord.secret-file"],
		DiscordRedirect: values["auth.discord.redirect"], ServerName: strings.TrimSpace(values["server.name"]),
		SessionSecretFile: values["auth.session-secret-file"],
		Staff:             values["listen.staff"], StaffHostname: strings.ToLower(strings.TrimSpace(values["staff.hostname"])),
		StaffCert: values["staff.tls-cert-file"], StaffKey: values["staff.tls-key-file"],
		StaffOwner: strings.TrimSpace(values["staff.owner"]), StaffAllowlistFile: values["staff.allowlist-file"],
		StaffRedirect: strings.TrimSpace(values["staff.discord.redirect"]),
		TLSCert:       values["tls.cert-file"], TLSKey: values["tls.key-file"],
		GeoCountryURL: strings.TrimSpace(values["geo.country-url"]),
		WebURL:        strings.TrimRight(strings.TrimSpace(values["links.web-url"]), "/"),
		LogDir:        strings.TrimSpace(values["log.dir"]), LogMaxBytes: logMaxBytes,
		TrustCloudflare: trustCF, AssetsGzipOff: !assetsGzip,
	}
	if c.Signup == "" {
		c.Signup = DefaultSignup(c.AuthMode)
	}
	if c.Public, err = strconv.ParseBool(values["server.public"]); err != nil {
		return Config{}, fmt.Errorf("config: server.public: %q is not true or false", values["server.public"])
	}
	if c.Public && !set["listen.dns"] {
		c.DNS = ""
	}
	if c.DataDir, err = dirValue(values["data.dir"], "data.dir"); err != nil {
		return Config{}, err
	}
	if c.CacheDir, err = dirValue(values["cache.dir"], "cache.dir"); err != nil {
		return Config{}, err
	}
	for _, h := range strings.Split(values["server.hostnames"], ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.Hostnames = append(c.Hostnames, h)
		}
	}
	if c.WebBridge, err = prefixes(values["server.web-bridge"]); err != nil {
		return Config{}, fmt.Errorf("config: server.web-bridge: %w", err)
	}
	for _, n := range []struct {
		key string
		dst *int
	}{
		{"limits.conns-per-address", &c.ConnsPerAddress}, {"limits.conns-total", &c.ConnsTotal},
		{"limits.api-rate", &c.APIRate}, {"limits.api-burst", &c.APIBurst},
		{"limits.account-rate", &c.AccountRate}, {"limits.account-burst", &c.AccountBurst},
		{"limits.guest-per-minute", &c.GuestPerMinute},
		{"limits.static-rate", &c.StaticRate}, {"limits.static-burst", &c.StaticBurst},
		{"limits.frame-rate", &c.FrameRate}, {"limits.frame-burst", &c.FrameBurst},
		{"limits.max-players", &c.MaxPlayers},
		{"retention.deleted-days", &c.DeletedDays}, {"retention.idle-token-days", &c.IdleTokenDays},
		{"retention.chat-days", &c.ChatDays}, {"retention.ledger-days", &c.LedgerDays},
		{"log.keep-days", &c.LogKeepDays}, {"staff.monthly-outbound-tb", &c.StaffOutboundTB},
	} {
		v, err := strconv.Atoi(values[n.key])
		if err != nil || v < 0 {
			return Config{}, fmt.Errorf("config: %s: %q is not a whole number of zero or more", n.key, values[n.key])
		}
		*n.dst = v
	}
	if c.StaffOutboundTB < 1 {
		return Config{}, fmt.Errorf("config: staff.monthly-outbound-tb: %q must be at least 1", values["staff.monthly-outbound-tb"])
	}
	c.MaxPlayersUnlimited = c.MaxPlayers == 0
	return c, nil
}

// check refuses the combinations that must not start, each with one line that names the setting.
func (c Config) check() error {
	switch c.AuthMode {
	case AuthLabGuest, AuthDiscord, AuthDevFake:
	default:
		return fmt.Errorf("config: auth.mode %q is unknown (lab-guest, discord or dev-fake)", c.AuthMode)
	}
	// The loopback staff tool trusts its clients by address only (economy.adminLoopback), so its socket must be loopback
	// too; an empty host would listen on every interface.
	if host, _, err := net.SplitHostPort(c.Admin); err != nil || !loopbackHost(host) {
		return fmt.Errorf("config: listen.admin %q must name a loopback address (127.0.0.1, ::1 or localhost)", c.Admin)
	}
	for _, l := range []struct {
		name        string
		rate, burst int
	}{{"api", c.APIRate, c.APIBurst}, {"account", c.AccountRate, c.AccountBurst}, {"static", c.StaticRate, c.StaticBurst}, {"frame", c.FrameRate, c.FrameBurst}} {
		if l.rate > 0 && l.burst < 1 {
			return fmt.Errorf("config: limits.%s-rate needs limits.%s-burst of at least 1", l.name, l.name)
		}
	}
	if c.Public {
		if c.AuthMode == AuthLabGuest || c.AuthMode == AuthDevFake {
			return fmt.Errorf("config: server.public=true refuses auth.mode %s (lab only)", c.AuthMode)
		}
		if c.DNS != "" {
			return errors.New("config: server.public=true turns the DNS sink off; set listen.dns to an empty value")
		}
	}
	if c.LogDir != "" && !filepath.IsAbs(c.LogDir) {
		return fmt.Errorf("config: log.dir %q must be an absolute directory", c.LogDir)
	}
	if c.WebURL != "" {
		if err := checkRedirect(c.WebURL); err != nil {
			return fmt.Errorf("config: links.web-url: %v", err)
		}
		if strings.Contains(c.WebURL, "?") {
			return errors.New("config: links.web-url must not carry a query")
		}
	}
	if n := utf8.RuneCountInString(c.ServerName); n == 0 || n > 64 || strings.IndexFunc(c.ServerName, unicode.IsControl) >= 0 {
		return errors.New("config: server.name must be 1 to 64 printable characters")
	}
	if c.AuthMode == AuthDiscord {
		var missing []string
		if c.DiscordClientID == "" {
			missing = append(missing, "auth.discord.client-id")
		}
		if c.DiscordSecretFile == "" {
			missing = append(missing, "auth.discord.secret-file")
		}
		if c.DiscordRedirect == "" {
			missing = append(missing, "auth.discord.redirect")
		}
		if len(missing) > 0 {
			return fmt.Errorf("config: auth.mode discord needs %s", strings.Join(missing, ", "))
		}
		if err := checkRedirect(c.DiscordRedirect); err != nil {
			return fmt.Errorf("config: auth.discord.redirect: %v", err)
		}
		if err := checkSecretFile(c.DiscordSecretFile); err != nil {
			return fmt.Errorf("config: auth.discord.secret-file: %v", err)
		}
	}
	if c.Public && c.SessionSecretFile == "" {
		return errors.New("config: server.public=true needs auth.session-secret-file (at least 32 random bytes; the session keys are derived from it)")
	}
	if c.SessionSecretFile != "" {
		if err := checkSecretFile(c.SessionSecretFile); err != nil {
			return fmt.Errorf("config: auth.session-secret-file: %v", err)
		}
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return errors.New("config: tls.cert-file and tls.key-file must be set together")
	}
	if c.Public && c.TLSCert == "" {
		return errors.New("config: server.public=true needs tls.cert-file and tls.key-file (a publicly trusted RSA certificate for server.hostnames)")
	}
	if c.TLSCert != "" && len(c.Hostnames) == 0 {
		return errors.New("config: tls.cert-file needs server.hostnames")
	}
	if err := c.checkStaff(); err != nil {
		return err
	}
	if c.UploadQuotaBytes < 1<<20 || c.UploadQuotaBytes > 10<<30 {
		return errors.New("config: uploads.quota-bytes must be 1 MiB to 10 GiB")
	}
	if c.UploadMaxTotalBytes < 1<<20 || c.UploadMaxTotalBytes > 100<<30 {
		return errors.New("config: uploads.max-total-bytes must be 1 MiB to 100 GiB")
	}
	if c.UploadMaxReceiveBytes < 1<<20 || c.UploadMaxReceiveBytes > 100<<20 {
		return errors.New("config: uploads.max-receive-bytes must be 1 MiB to 100 MiB")
	}
	if c.UploadMaxJPEGBytes < 16<<10 || c.UploadMaxJPEGBytes > 100<<20 {
		return errors.New("config: uploads.max-jpeg-bytes must be 16 KiB to 100 MiB")
	}
	if c.UploadMaxPNGBytes < 16<<10 || c.UploadMaxPNGBytes > 100<<20 {
		return errors.New("config: uploads.max-png-bytes must be 16 KiB to 100 MiB")
	}
	if c.MaxPlayers < 0 || c.MaxPlayers > 10000 {
		return errors.New("config: limits.max-players must be 0 to 10000")
	}
	switch c.Signup {
	case SignupOpen, SignupClosed:
	case SignupAllowlist:
		if c.AuthMode != AuthLabGuest && c.AllowlistFile == "" {
			return errors.New("config: auth.signup allowlist needs auth.allowlist-file")
		}
	default:
		return fmt.Errorf("config: auth.signup %q is unknown (open, allowlist or closed)", c.Signup)
	}
	return nil
}

// checkRedirect: the callback is an absolute https URL with no user info or fragment; Discord matches it exactly.
func checkRedirect(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("not a URL")
	case u.Scheme != "https" || u.Host == "":
		return errors.New("must be an absolute https URL")
	case u.User != nil || u.Fragment != "" || u.RawFragment != "":
		return errors.New("must not carry user info or a fragment")
	}
	return nil
}

// checkSecretFile: a regular file; off Windows no group or other access (the file is never read here).
func checkSecretFile(path string) error {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return errors.New("cannot read the file")
	case !info.Mode().IsRegular():
		return errors.New("not a regular file")
	case runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0:
		return errors.New("readable by group or others; chmod 600 it")
	}
	return nil
}

// checkStaff refuses the staff UI settings that cannot start, each with one line that names the setting (PLAN P4). With
// listen.staff empty the staff settings must be empty too: a setting that would be silently ignored looks like a staff UI
// that is there when it is not.
func (c Config) checkStaff() error {
	if c.Staff == "" {
		for _, s := range []struct{ key, value string }{
			{"staff.hostname", c.StaffHostname}, {"staff.tls-cert-file", c.StaffCert}, {"staff.tls-key-file", c.StaffKey},
			{"staff.owner", c.StaffOwner}, {"staff.allowlist-file", c.StaffAllowlistFile}, {"staff.discord.redirect", c.StaffRedirect},
		} {
			if s.value != "" {
				return fmt.Errorf("config: %s needs listen.staff", s.key)
			}
		}
		return nil
	}
	host, port, err := net.SplitHostPort(c.Staff)
	if err != nil {
		return fmt.Errorf("config: listen.staff %q is not host:port", c.Staff)
	}
	if c.AuthMode == AuthLabGuest {
		return errors.New("config: listen.staff refuses auth.mode lab-guest: the staff UI signs staff in with Discord (dev-fake for tests)")
	}
	// The test provider signs anyone in as any dev name, so its staff UI listens on loopback only.
	if c.AuthMode == AuthDevFake && !loopbackHost(host) {
		return errors.New("config: listen.staff with auth.mode dev-fake must bind a loopback address (the test provider signs anyone in)")
	}
	if c.StaffHostname != "" && !validHostname(c.StaffHostname) {
		return fmt.Errorf("config: staff.hostname %q is not a host name", c.StaffHostname)
	}
	if (c.StaffCert == "") != (c.StaffKey == "") {
		return errors.New("config: staff.tls-cert-file and staff.tls-key-file must be set together")
	}
	if c.Public {
		if c.StaffHostname == "" {
			return errors.New("config: server.public=true with listen.staff needs staff.hostname")
		}
		if c.StaffCert == "" {
			return errors.New("config: server.public=true with listen.staff needs staff.tls-cert-file and staff.tls-key-file (a publicly trusted certificate)")
		}
	}
	if c.AuthMode == AuthDiscord {
		if c.StaffOwner == "" {
			return errors.New("config: auth.mode discord with listen.staff needs staff.owner (the owner's Discord user id)")
		}
		if c.StaffRedirect == "" {
			return errors.New("config: auth.mode discord with listen.staff needs staff.discord.redirect")
		}
	}
	if c.StaffOwner != "" && !validStaffOwner(c.StaffOwner, c.AuthMode) {
		return errors.New("config: staff.owner must be a Discord user id (or dev-<name> in dev-fake)")
	}
	if c.StaffRedirect != "" {
		if err := checkStaffRedirect(c.StaffRedirect, c.StaffHostname, port); err != nil {
			return fmt.Errorf("config: staff.discord.redirect: %v", err)
		}
	}
	return nil
}

// checkStaffRedirect: the staff callback is https://<hostname>[:port]/auth/callback with no user info, query or fragment;
// Discord matches it exactly, so the port must be the one listen.staff serves.
func checkStaffRedirect(raw, hostname, listenPort string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("not a URL")
	case u.Scheme != "https" || u.Host == "":
		return errors.New("must be an absolute https URL")
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "":
		return errors.New("must not carry user info, a query or a fragment")
	case u.Path != "/auth/callback":
		return errors.New("must end in /auth/callback")
	case hostname != "" && strings.ToLower(u.Hostname()) != hostname:
		return errors.New("must name staff.hostname")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if port != listenPort {
		return errors.New("must use the port of listen.staff")
	}
	return nil
}

// loopbackHost: localhost or a loopback address (an empty host listens on every interface, so it is not one).
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validHostname: LDH labels of 1 to 63 characters, no leading or trailing hyphen, 253 characters at most (IPv4 literals
// pass too: they are digits and dots).
func validHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// validStaffOwner: a Discord user id (1 to 20 digits); dev-fake also takes dev-<name>, its test identity.
func validStaffOwner(owner, mode string) bool {
	if name, ok := strings.CutPrefix(owner, "dev-"); ok && mode == AuthDevFake {
		return ValidDevName(name)
	}
	if len(owner) < 1 || len(owner) > 20 {
		return false
	}
	for i := 0; i < len(owner); i++ {
		if owner[i] < '0' || owner[i] > '9' {
			return false
		}
	}
	return true
}

// ValidDevName reports whether n is a dev-fake provider name: 1 to 24 letters, digits, '-' or '_' (the identity is dev-<n>).
func ValidDevName(n string) bool {
	if len(n) < 1 || len(n) > 24 {
		return false
	}
	for i := 0; i < len(n); i++ {
		c := n[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// readFile reads a JSON object of the table's keys. Unknown keys are errors, so a typo cannot pass silently. A value is
// a string, a boolean or a list of strings (joined with commas, the flag's form).
func readFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	out := map[string]string{}
	for k, v := range doc {
		if k == "uploads.quota-files" { // retired 2026-11-22 (one combined byte quota): accepted and ignored
			continue
		}
		if !isKnown(k) {
			return nil, fmt.Errorf("config: %s: unknown key %q", path, k)
		}
		s, err := scalar(v)
		if err != nil {
			return nil, fmt.Errorf("config: %s: %s: %w", path, k, err)
		}
		out[k] = s
	}
	return out, nil
}

func scalar(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return strconv.FormatBool(b), nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", errors.New("want a string, a boolean or a list of strings")
	}
	return strings.Join(list, ","), nil
}

func isKnown(key string) bool {
	for _, s := range settings {
		if s.key == key {
			return true
		}
	}
	return false
}

// dirValue makes a directory absolute; an empty value is the default.
func dirValue(v, key string) (string, error) {
	if v == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("config: %s: no user cache directory (%v); set %s", key, err, envName(key))
		}
		return filepath.Join(base, "Cherry"), nil
	}
	return filepath.Abs(v)
}

// The directories the packages use. Activate sets them once at startup. Until then (tests, and tools that did not call
// it) they are the defaults, resolved on every call so that a test's LocalAppData or XDG_CACHE_HOME takes effect.
var active struct {
	data, cache string
	cfg         Config
}

// Activate makes c the configuration Current returns and its directories the ones DataDir and CacheDir return.
func Activate(c Config) {
	active.data, active.cache, active.cfg = c.DataDir, c.CacheDir, c
}

// Current is the configuration Activate was given. Before that (tests) it is the zero value: AuthMode "" is lab-guest.
func Current() Config { return active.cfg }

// DefaultSignup is the sign-up mode an empty auth.signup means: allowlist for discord (the operator opens it on purpose),
// open otherwise.
func DefaultSignup(mode string) string {
	if mode == AuthDiscord {
		return SignupAllowlist
	}
	return SignupOpen
}

// IsIdentity reports whether mode signs players in with provider identities (discord, dev-fake) rather than the lab's
// device guests (lab-guest). The one place that decides it.
func IsIdentity(mode string) bool { return mode == AuthDiscord || mode == AuthDevFake }

// IdentityMode is IsIdentity for the activated configuration; false before Activate (tests run lab-guest).
func IdentityMode() bool { return IsIdentity(active.cfg.AuthMode) }

// Default per-account picture quota (uploads.quota-bytes, all kinds together) and server-wide upload/player limits.
const (
	DefaultUploadQuotaBytes      int64 = 50 << 20
	DefaultUploadMaxTotalBytes   int64 = 100 << 20
	DefaultUploadMaxReceiveBytes int64 = 20 << 20
	DefaultUploadMaxJPEGBytes    int64 = 150 << 10
	DefaultUploadMaxPNGBytes     int64 = 150 << 10
	DefaultMaxPlayers                  = 200
)

// WebURL is the web client's address for shared links, without a slash at its end (links.web-url); "" when there is none.
func WebURL() string { return active.cfg.WebURL }

// UploadsOn is the uploads.enabled switch: false refuses new picture uploads (reads still serve).
func UploadsOn() bool { return !active.cfg.UploadsOff }

// UploadQuotaBytes is the bytes one account may hold of all picture kinds together, before the panel's value (an unactivated
// configuration takes the default).
func UploadQuotaBytes() int64 { return active.cfg.EffectiveUploadQuotaBytes() }

// EffectiveUploadQuotaBytes returns c.UploadQuotaBytes, or DefaultUploadQuotaBytes when zero.
func (c Config) EffectiveUploadQuotaBytes() int64 {
	if c.UploadQuotaBytes == 0 {
		return DefaultUploadQuotaBytes
	}
	return c.UploadQuotaBytes
}

// EffectiveUploadMaxTotalBytes returns c.UploadMaxTotalBytes, or DefaultUploadMaxTotalBytes when zero.
func (c Config) EffectiveUploadMaxTotalBytes() int64 {
	if c.UploadMaxTotalBytes == 0 {
		return DefaultUploadMaxTotalBytes
	}
	return c.UploadMaxTotalBytes
}

// EffectiveUploadMaxReceiveBytes returns c.UploadMaxReceiveBytes, or DefaultUploadMaxReceiveBytes when zero.
func (c Config) EffectiveUploadMaxReceiveBytes() int64 {
	if c.UploadMaxReceiveBytes == 0 {
		return DefaultUploadMaxReceiveBytes
	}
	return c.UploadMaxReceiveBytes
}

// EffectiveUploadMaxJPEGBytes returns c.UploadMaxJPEGBytes, or DefaultUploadMaxJPEGBytes when zero.
func (c Config) EffectiveUploadMaxJPEGBytes() int64 {
	if c.UploadMaxJPEGBytes == 0 {
		return DefaultUploadMaxJPEGBytes
	}
	return c.UploadMaxJPEGBytes
}

// EffectiveUploadMaxPNGBytes returns c.UploadMaxPNGBytes, or DefaultUploadMaxPNGBytes when zero.
func (c Config) EffectiveUploadMaxPNGBytes() int64 {
	if c.UploadMaxPNGBytes == 0 {
		return DefaultUploadMaxPNGBytes
	}
	return c.UploadMaxPNGBytes
}

// EffectiveMaxPlayers returns c.MaxPlayers, 0 when c.MaxPlayersUnlimited is true, or DefaultMaxPlayers for a zero Config.
func (c Config) EffectiveMaxPlayers() int {
	if c.MaxPlayersUnlimited {
		return 0
	}
	if c.MaxPlayers == 0 {
		return DefaultMaxPlayers
	}
	return c.MaxPlayers
}

// UploadMaxTotalBytes is the global photo storage cap in bytes across all kinds (uploads.max-total-bytes, default 100 MiB).
func UploadMaxTotalBytes() int64 { return active.cfg.EffectiveUploadMaxTotalBytes() }

// UploadMaxReceiveBytes is the hard max bytes accepted for one picture upload before compression (uploads.max-receive-bytes, default 20 MiB).
func UploadMaxReceiveBytes() int64 { return active.cfg.EffectiveUploadMaxReceiveBytes() }

// UploadMaxJPEGBytes is the target max bytes of a stored JPEG picture (uploads.max-jpeg-bytes, default 150 KiB).
func UploadMaxJPEGBytes() int64 { return active.cfg.EffectiveUploadMaxJPEGBytes() }

// UploadMaxPNGBytes is the target max bytes of a stored transparent PNG picture (uploads.max-png-bytes, default 150 KiB).
func UploadMaxPNGBytes() int64 { return active.cfg.EffectiveUploadMaxPNGBytes() }

// MaxPlayers is the concurrent player cap (limits.max-players, default 200; 0 means unlimited).
func MaxPlayers() int { return active.cfg.EffectiveMaxPlayers() }

// TrustCloudflare reports whether CF-Connecting-IP is trusted from Cloudflare's published IP ranges (server.trust-cloudflare).
func TrustCloudflare() bool { return active.cfg.TrustCloudflare }

// WebBridge is the networks the web client's server calls from (server.web-bridge); none = the header is never trusted.
func WebBridge() []netip.Prefix { return active.cfg.WebBridge }

// prefixes reads a comma-separated list of addresses and networks. A network of every address is refused: whoever is in the
// list can name any address as the player's.
func prefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if addr, addrErr := netip.ParseAddr(s); addrErr == nil {
			addr = addr.Unmap().WithZone("")
			p, err = netip.PrefixFrom(addr, addr.BitLen()), nil
		}
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is not an IP address or network", s)
		}
		if p.Bits() == 0 {
			return nil, fmt.Errorf("%q would trust every address", s)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// AssetsGzip reports whether eligible static text assets may be gzipped in transit when the client accepts gzip (assets.gzip).
func AssetsGzip() bool { return !active.cfg.AssetsGzipOff }

// DataDir is the state directory: stores, media, config, secrets and converted items. It must survive a cache wipe.
func DataDir() (string, error) {
	if active.data != "" {
		return active.data, nil
	}
	return defaultDir()
}

// CacheDir is the re-downloadable cache: the R2 read-through copy (static) and the generated thumbnails (dp-cache).
func CacheDir() (string, error) {
	if active.cache != "" {
		return active.cache, nil
	}
	return defaultDir()
}

// defaultDir is the lab's folder: the user cache directory plus Cherry (%LOCALAPPDATA%\Cherry on Windows).
func defaultDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Cherry"), nil
}

func flagName(key string) string { return strings.ReplaceAll(key, ".", "-") }

func envName(key string) string {
	return "CHERRY_" + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))
}

func shown(s setting) string {
	switch {
	case s.def != "":
		return s.def
	case s.key == "data.dir" || s.key == "cache.dir":
		return "user cache dir\\Cherry"
	case s.key == "auth.signup":
		return "mode default"
	}
	return "(none)"
}

// usage prints the table: every flag with its environment name, file key, default and meaning.
func usage(w io.Writer) {
	fmt.Fprint(w, "usage: cherry [flags]\n\n"+
		"Each setting comes from its flag, else its environment variable, else the JSON file, else its default.\n"+
		"An empty value is a value: -listen-dns= turns the DNS sink off. Booleans take =true or =false; lists are\n"+
		"comma-separated. The file is a JSON object with the file keys below as its keys.\n\n")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "FLAG\tENVIRONMENT\tFILE KEY\tDEFAULT\tMEANING")
	fmt.Fprintln(tw, "-config\tCHERRY_CONFIG\t(none)\t(none)\tJSON file with the same keys")
	for _, s := range settings {
		fmt.Fprintf(tw, "-%s\t%s\t%s\t%s\t%s\n", flagName(s.key), envName(s.key), s.key, shown(s), s.help)
	}
	tw.Flush()
}
