package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func none(string) (string, bool) { return "", false }

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDefaultsAreTodaysConstants(t *testing.T) {
	c, err := Load(nil, none)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		HTTPS: ":443", HTTP: ":80", Session: ":10123", Gateway: ":10000", DNS: ":53", Admin: "127.0.0.1:8099",
		AuthMode: AuthLabGuest, ServerName: "Cherry",
	}
	if c.HTTPS != want.HTTPS || c.HTTP != want.HTTP || c.Session != want.Session || c.Gateway != want.Gateway ||
		c.DNS != want.DNS || c.Admin != want.Admin || c.AuthMode != want.AuthMode || c.ServerName != want.ServerName || c.Public || len(c.Hostnames) != 0 {
		t.Fatalf("defaults = %+v, want listeners %+v", c, want)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skipf("no user cache directory here: %v", err)
	}
	lab := filepath.Join(base, "Cherry")
	if c.DataDir != lab || c.CacheDir != lab {
		t.Fatalf("dirs = %q / %q, want both %q (the lab layout)", c.DataDir, c.CacheDir, lab)
	}
}

func TestPrecedenceFlagEnvFileDefault(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cherry.json")
	if err := os.WriteFile(file, []byte(`{"listen.https": ":8443", "listen.http": ":8080", "listen.session": ":8123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := map[string]string{"CHERRY_LISTEN_HTTPS": ":9443", "CHERRY_LISTEN_SESSION": ":9123"}
	c, err := Load([]string{"-config", file, "-listen-https=:7443"}, env(e))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HTTPS != ":7443" {
		t.Errorf("https = %s, want the flag :7443", c.HTTPS)
	}
	if c.Session != ":9123" {
		t.Errorf("session = %s, want the environment :9123 over the file", c.Session)
	}
	if c.HTTP != ":8080" {
		t.Errorf("http = %s, want the file :8080", c.HTTP)
	}
	if c.Gateway != ":10000" {
		t.Errorf("gateway = %s, want the default :10000", c.Gateway)
	}
	if c.File != file {
		t.Errorf("file = %q, want %q", c.File, file)
	}
}

func TestConfigFileFromEnvironment(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cherry.json")
	if err := os.WriteFile(file, []byte(`{"listen.gateway": ":20000"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(nil, env(map[string]string{"CHERRY_CONFIG": file}))
	if err != nil || c.Gateway != ":20000" {
		t.Fatalf("gateway = %q, err %v; want :20000 from CHERRY_CONFIG", c.Gateway, err)
	}
}

func TestEmptyDNSTurnsItOff(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		e    map[string]string
	}{
		"flag":        {[]string{"-listen-dns="}, nil},
		"environment": {nil, map[string]string{"CHERRY_LISTEN_DNS": ""}},
	} {
		c, err := Load(tc.args, env(tc.e))
		if err != nil || c.DNS != "" {
			t.Errorf("%s: DNS = %q, err %v; want off", name, c.DNS, err)
		}
	}
}

func TestDirsFromFlagsAreAbsolute(t *testing.T) {
	dir := t.TempDir()
	c, err := Load([]string{"-data-dir", dir, "-cache-dir", filepath.Join(dir, "c")}, none)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.DataDir != dir || c.CacheDir != filepath.Join(dir, "c") {
		t.Fatalf("dirs = %q / %q", c.DataDir, c.CacheDir)
	}
}

func TestWebURLLosesItsLastSlash(t *testing.T) {
	c, err := Load([]string{"-links-web-url=https://play.example.org/"}, env(nil))
	if err != nil || c.WebURL != "https://play.example.org" {
		t.Fatalf("WebURL = %q, %v", c.WebURL, err)
	}
}

// The web bridge defaults to Strawberry on this host, takes addresses and networks, and "" trusts nobody.
func TestWebBridge(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string // "error" = refused
	}{
		{nil, "[127.77.0.0/24]"},
		{[]string{"-server-web-bridge="}, "[]"},
		{[]string{"-server-web-bridge= 192.0.2.7 , ,2001:db8::7, 198.51.100.9/24"}, "[192.0.2.7/32 2001:db8::7/128 198.51.100.0/24]"},
		{[]string{"-server-web-bridge=play.example.org"}, "error"},
		{[]string{"-server-web-bridge=0.0.0.0/0"}, "error"},
		{[]string{"-server-web-bridge=::/0"}, "error"},
	} {
		c, err := Load(tc.args, none)
		if got := fmt.Sprint(c.WebBridge); (err != nil) != (tc.want == "error") || err == nil && got != tc.want {
			t.Errorf("%v: %s, %v, want %s", tc.args, got, err, tc.want)
		}
	}
}

func TestHostnamesAreListed(t *testing.T) {
	c, err := Load([]string{"-server-hostnames", " Cherry.Example , ,other.example"}, none)
	if err != nil || len(c.Hostnames) != 2 || c.Hostnames[0] != "cherry.example" || c.Hostnames[1] != "other.example" {
		t.Fatalf("hostnames = %v, err %v", c.Hostnames, err)
	}
}

// The staff bandwidth card's allowance defaults to the Oracle host's 10 TB, takes the operator's value, and refuses 0.
func TestStaffOutboundAllowance(t *testing.T) {
	if c, err := Load(nil, none); err != nil || c.StaffOutboundTB != 10 {
		t.Fatalf("default = %d, err %v", c.StaffOutboundTB, err)
	}
	if c, err := Load([]string{"-staff-monthly-outbound-tb", "40"}, none); err != nil || c.StaffOutboundTB != 40 {
		t.Fatalf("40 = %d, err %v", c.StaffOutboundTB, err)
	}
	if _, err := Load([]string{"-staff-monthly-outbound-tb", "0"}, none); err == nil || !strings.Contains(err.Error(), "staff.monthly-outbound-tb") {
		t.Fatalf("0 accepted: %v", err)
	}
}

func TestValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		e    map[string]string
		want string
	}{
		{"public with the lab default", []string{"-server-public=true"}, nil, "server.public=true refuses auth.mode lab-guest"},
		{"public with dev-fake", []string{"-server-public=true", "-auth-mode=dev-fake"}, nil, "server.public=true refuses auth.mode dev-fake"},
		{"public with an explicit DNS address", []string{"-server-public=true", "-auth-mode=discord", "-listen-dns=:53"}, nil, "turns the DNS sink off"},
		{"public from the environment", nil, map[string]string{"CHERRY_SERVER_PUBLIC": "true"}, "server.public=true refuses auth.mode lab-guest"},
		{"discord alone", []string{"-auth-mode=discord"}, nil, "auth.mode discord needs auth.discord.client-id, auth.discord.secret-file, auth.discord.redirect"},
		{"public discord", []string{"-server-public=true", "-auth-mode=discord"}, nil, "auth.mode discord needs"},
		{"public dev-fake", []string{"-server-public=true", "-auth-mode", "dev-fake"}, nil, "server.public=true refuses auth.mode dev-fake"},
		{"unknown mode", []string{"-auth-mode=oauth"}, nil, `auth.mode "oauth" is unknown`},
		{"empty server name", []string{"-server-name="}, nil, "server.name must be 1 to 64"},
		{"long server name", []string{"-server-name=" + strings.Repeat("n", 65)}, nil, "server.name must be 1 to 64"},
		{"control character in server name", []string{"-server-name=a\tb"}, nil, "server.name must be 1 to 64"},
		{"bad boolean", []string{"-server-public=maybe"}, nil, "server.public: \"maybe\" is not true or false"},
		{"plain http web client", []string{"-links-web-url=http://play.example.org"}, nil, "links.web-url: must be an absolute https URL"},
		{"web client address with a query", []string{"-links-web-url=https://play.example.org/?a=1"}, nil, "links.web-url must not carry a query"},
		{"unexpected argument", []string{"stray"}, nil, "unexpected argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(tc.args, env(tc.e))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// discordArgs returns a complete discord setting set; the secret file is private to the test.
func discordArgs(t *testing.T, mode os.FileMode) []string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "discord.secret")
	if err := os.WriteFile(file, []byte("not-a-real-secret\n"), mode); err != nil {
		t.Fatal(err)
	}
	allow := filepath.Join(t.TempDir(), "allow.txt") // auth.signup defaults to allowlist in discord mode: the file is required
	if err := os.WriteFile(allow, []byte("discord:123456789012345678\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"-auth-mode=discord", "-auth-discord-client-id=123", "-auth-discord-secret-file=" + file,
		"-auth-discord-redirect=https://cherry.example/auth/v1/discord/callback", "-auth-allowlist-file=" + allow}
}

func TestDiscordStartsWithItsSettings(t *testing.T) {
	args := discordArgs(t, 0o600)
	c, err := Load(args, none)
	if err != nil || c.AuthMode != AuthDiscord || c.DiscordClientID != "123" || c.DiscordRedirect == "" || c.DiscordSecretFile == "" {
		t.Fatalf("Load = %+v, %v; want discord with its settings", c, err)
	}
	if c.Signup != SignupAllowlist || c.AllowlistFile == "" {
		t.Fatalf("discord signup = %q file %q; want allowlist with its file", c.Signup, c.AllowlistFile)
	}
	if c.ServerName != "Cherry" {
		t.Fatalf("server name = %q, want the default Cherry", c.ServerName)
	}
}

// TestSignupDefaultsAndChecks: auth.signup is allowlist in discord mode and open otherwise (an empty value is the default),
// an allowlist needs its file outside lab-guest, an unknown value is refused, and lab-guest accepts and ignores it.
func TestSignupDefaultsAndChecks(t *testing.T) {
	args := discordArgs(t, 0o600)
	if _, err := Load(args[:len(args)-1], none); err == nil || !strings.Contains(err.Error(), "auth.allowlist-file") {
		t.Fatalf("discord allowlist without its file: %v", err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-auth-mode=dev-fake"}, SignupOpen},
		{nil, SignupOpen},
		{[]string{"-auth-mode=dev-fake", "-auth-signup=closed"}, SignupClosed},
		{[]string{"-auth-signup=allowlist"}, SignupAllowlist}, // lab-guest: accepted, the file is not needed
	} {
		c, err := Load(tc.args, none)
		if err != nil || c.Signup != tc.want {
			t.Errorf("%v: signup %q, %v; want %s", tc.args, c.Signup, err, tc.want)
		}
	}
	if _, err := Load([]string{"-auth-mode=dev-fake", "-auth-signup=maybe"}, none); err == nil || !strings.Contains(err.Error(), "auth.signup") {
		t.Fatalf("unknown signup value: %v", err)
	}
}

// TestGameTLSSettings: the game listener's PEM pair is both-or-neither, needs server.hostnames, and is required when public.
func TestGameTLSSettings(t *testing.T) {
	pub := append(discordArgs(t, 0o600), "-server-public=true", "-server-hostnames=op.example", "-auth-session-secret-file="+sessionSecretFileWith(t, 0o600))
	pair := []string{"-tls-cert-file=/g.pem", "-tls-key-file=/g.key"}
	with := func(extra ...string) []string { return append(append([]string{}, pub...), extra...) }
	cases := []struct {
		name string
		args []string
		want string // "" = loads
	}{
		{"public with the pair", with(pair...), ""},
		{"public without the pair", pub, "server.public=true needs tls.cert-file and tls.key-file"},
		{"certificate without key", with("-tls-cert-file=/g.pem"), "tls.cert-file and tls.key-file must be set together"},
		{"key without certificate", with("-tls-key-file=/g.key"), "tls.cert-file and tls.key-file must be set together"},
		{"pair without hostnames", pair, "tls.cert-file needs server.hostnames"},
		{"pair and hostnames, lab", []string{"-server-hostnames=op.example", "-tls-cert-file=/g.pem", "-tls-key-file=/g.key"}, ""},
		{"hostnames alone, lab", []string{"-server-hostnames=op.example"}, ""},
	}
	for _, tc := range cases {
		_, err := Load(tc.args, none)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want it to contain %q", tc.name, err, tc.want)
		}
	}
	if c, err := Load(with(pair...), none); err != nil || c.TLSCert != "/g.pem" || c.TLSKey != "/g.key" {
		t.Errorf("the pair is not kept: %+v, %v", c, err)
	}
}

func TestDevFakeStarts(t *testing.T) {
	c, err := Load([]string{"-auth-mode=dev-fake"}, none)
	if err != nil || c.AuthMode != AuthDevFake {
		t.Fatalf("Load = %+v, %v; want dev-fake to start", c, err)
	}
}

func TestDiscordRefusesBadSettings(t *testing.T) {
	ok := discordArgs(t, 0o600)
	badRedirect := append([]string{}, ok...)
	badRedirect[3] = "-auth-discord-redirect=http://cherry.example/auth/v1/discord/callback"
	openSecret := discordArgs(t, 0o644)
	missingFile := append([]string{}, ok...)
	missingFile[2] = "-auth-discord-secret-file=" + filepath.Join(t.TempDir(), "absent")
	cases := map[string]struct {
		args []string
		want string
	}{
		"http redirect":   {badRedirect, "auth.discord.redirect: must be an absolute https URL"},
		"missing file":    {missingFile, "auth.discord.secret-file: cannot read the file"},
		"no client id":    {append(append([]string{}, ok[:1]...), ok[2:]...), "auth.mode discord needs auth.discord.client-id"},
		"secret in a dir": {[]string{"-auth-mode=discord", "-auth-discord-client-id=1", "-auth-discord-secret-file=" + t.TempDir(), "-auth-discord-redirect=https://a.example/cb"}, "not a regular file"},
	}
	for name, tc := range cases {
		_, err := Load(tc.args, none)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
	if runtime.GOOS == "windows" {
		return // Windows has no mode bits to check; the file is still read by the server.
	}
	if _, err := Load(openSecret, none); err == nil || !strings.Contains(err.Error(), "readable by group or others") {
		t.Fatalf("0644 secret: err = %v, want a refusal", err)
	}
}

func TestCurrentFollowsActivate(t *testing.T) {
	if Current().AuthMode != "" {
		t.Fatalf("Current before Activate = %+v, want the zero value", Current())
	}
	c, err := Load([]string{"-auth-mode=dev-fake"}, none)
	if err != nil {
		t.Fatal(err)
	}
	Activate(c)
	t.Cleanup(func() { Activate(Config{}) })
	if Current().AuthMode != AuthDevFake {
		t.Fatalf("Current = %+v, want dev-fake", Current())
	}
}

func TestPublicForcesDNSOff(t *testing.T) {
	c, err := parse([]string{"-server-public=true", "-auth-mode=discord"}, none)
	if err != nil || !c.Public || c.DNS != "" {
		t.Fatalf("parse: public %v, DNS %q, err %v; want public with DNS off", c.Public, c.DNS, err)
	}
}

func TestFileRejectsUnknownKeys(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cherry.json")
	if err := os.WriteFile(file, []byte(`{"listen.htps": ":443"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load([]string{"-config", file}, none)
	if err == nil || !strings.Contains(err.Error(), `unknown key "listen.htps"`) {
		t.Fatalf("err = %v, want an unknown-key error", err)
	}
}

func TestUsageListsEveryFlag(t *testing.T) {
	if _, err := parse([]string{"-h"}, none); err != flag.ErrHelp {
		t.Fatalf("-h err = %v, want flag.ErrHelp", err)
	}
	var table strings.Builder
	usage(&table)
	for _, s := range settings {
		if !strings.Contains(table.String(), "-"+flagName(s.key)) || !strings.Contains(table.String(), envName(s.key)) {
			t.Errorf("table lacks %s", s.key)
		}
	}
}

// Two different data and cache directories put every package's paths under them. The per-package check lives in
// cmd/cherry (paths_test.go); here the resolver itself is checked.
func TestResolverFollowsActivate(t *testing.T) {
	data, cache := t.TempDir(), t.TempDir()
	c, err := Load([]string{"-data-dir", data, "-cache-dir", cache}, none)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	Activate(c)
	t.Cleanup(func() { Activate(Config{}) })
	if got, err := DataDir(); err != nil || got != data {
		t.Errorf("DataDir = %q, %v; want %q", got, err, data)
	}
	if got, err := CacheDir(); err != nil || got != cache {
		t.Errorf("CacheDir = %q, %v; want %q", got, err, cache)
	}
}

// TestIdentityModeFollowsActivate: discord and dev-fake are identity modes; lab-guest and the zero value are not.
func TestIdentityModeFollowsActivate(t *testing.T) {
	if IdentityMode() {
		t.Fatal("before Activate the mode is lab-guest")
	}
	for mode, want := range map[string]bool{AuthLabGuest: false, AuthDiscord: true, AuthDevFake: true, "": false} {
		if IsIdentity(mode) != want {
			t.Errorf("IsIdentity(%q) = %v, want %v", mode, !want, want)
		}
	}
	Activate(Config{AuthMode: AuthDevFake})
	t.Cleanup(func() { Activate(Config{}) })
	if !IdentityMode() {
		t.Fatal("dev-fake is not an identity mode")
	}
}

func TestServerLimitsConfig(t *testing.T) {
	c, err := Load(nil, none)
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if c.UploadMaxTotalBytes != DefaultUploadMaxTotalBytes || DefaultUploadMaxTotalBytes != 100<<20 {
		t.Fatalf("UploadMaxTotalBytes = %d, want %d", c.UploadMaxTotalBytes, 100<<20)
	}
	if c.UploadMaxReceiveBytes != DefaultUploadMaxReceiveBytes || DefaultUploadMaxReceiveBytes != 20<<20 {
		t.Fatalf("UploadMaxReceiveBytes = %d, want %d", c.UploadMaxReceiveBytes, 20<<20)
	}
	if c.UploadMaxJPEGBytes != DefaultUploadMaxJPEGBytes || DefaultUploadMaxJPEGBytes != 150<<10 {
		t.Fatalf("UploadMaxJPEGBytes = %d, want %d", c.UploadMaxJPEGBytes, 150<<10)
	}
	if c.UploadMaxPNGBytes != DefaultUploadMaxPNGBytes || DefaultUploadMaxPNGBytes != 150<<10 {
		t.Fatalf("UploadMaxPNGBytes = %d, want %d", c.UploadMaxPNGBytes, 150<<10)
	}
	if c.MaxPlayers != DefaultMaxPlayers || DefaultMaxPlayers != 200 || c.MaxPlayersUnlimited {
		t.Fatalf("MaxPlayers = %d unlimited=%t, want 200 false", c.MaxPlayers, c.MaxPlayersUnlimited)
	}

	Activate(Config{})
	t.Cleanup(func() { Activate(Config{}) })
	if UploadMaxTotalBytes() != DefaultUploadMaxTotalBytes ||
		UploadMaxReceiveBytes() != DefaultUploadMaxReceiveBytes ||
		UploadMaxJPEGBytes() != DefaultUploadMaxJPEGBytes ||
		UploadMaxPNGBytes() != DefaultUploadMaxPNGBytes ||
		MaxPlayers() != DefaultMaxPlayers {
		t.Fatalf("zero config accessors = (%d, %d, %d, %d, %d)",
			UploadMaxTotalBytes(), UploadMaxReceiveBytes(), UploadMaxJPEGBytes(), UploadMaxPNGBytes(), MaxPlayers())
	}

	c, err = Load([]string{
		"-uploads-max-total-bytes=1048576",
		"-uploads-max-receive-bytes=1048576",
		"-uploads-max-jpeg-bytes=16384",
		"-uploads-max-png-bytes=16384",
		"-limits-max-players=0",
	}, none)
	if err != nil {
		t.Fatalf("Load min/unlimited: %v", err)
	}
	if c.UploadMaxTotalBytes != 1<<20 || c.UploadMaxReceiveBytes != 1<<20 || c.UploadMaxJPEGBytes != 16<<10 || c.UploadMaxPNGBytes != 16<<10 || c.MaxPlayers != 0 || !c.MaxPlayersUnlimited {
		t.Fatalf("min/unlimited = %+v", c)
	}
	Activate(c)
	if UploadMaxTotalBytes() != 1<<20 || UploadMaxReceiveBytes() != 1<<20 || UploadMaxJPEGBytes() != 16<<10 || UploadMaxPNGBytes() != 16<<10 || MaxPlayers() != 0 {
		t.Fatalf("activated min/unlimited = (%d, %d, %d, %d, %d)",
			UploadMaxTotalBytes(), UploadMaxReceiveBytes(), UploadMaxJPEGBytes(), UploadMaxPNGBytes(), MaxPlayers())
	}

	c, err = Load([]string{
		"-uploads-max-total-bytes=107374182400",
		"-uploads-max-receive-bytes=104857600",
		"-uploads-max-jpeg-bytes=104857600",
		"-uploads-max-png-bytes=104857600",
		"-limits-max-players=10000",
	}, none)
	if err != nil {
		t.Fatalf("Load max: %v", err)
	}
	Activate(c)
	if UploadMaxTotalBytes() != 100<<30 || UploadMaxReceiveBytes() != 100<<20 || UploadMaxJPEGBytes() != 100<<20 || UploadMaxPNGBytes() != 100<<20 || MaxPlayers() != 10000 {
		t.Fatalf("activated max = (%d, %d, %d, %d, %d)",
			UploadMaxTotalBytes(), UploadMaxReceiveBytes(), UploadMaxJPEGBytes(), UploadMaxPNGBytes(), MaxPlayers())
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-uploads-max-total-bytes=nope"}, "uploads.max-total-bytes"},
		{[]string{"-uploads-max-total-bytes=1048575"}, "uploads.max-total-bytes must be"},
		{[]string{"-uploads-max-total-bytes=107374182401"}, "uploads.max-total-bytes must be"},
		{[]string{"-uploads-max-receive-bytes=nope"}, "uploads.max-receive-bytes"},
		{[]string{"-uploads-max-receive-bytes=1048575"}, "uploads.max-receive-bytes must be"},
		{[]string{"-uploads-max-receive-bytes=104857601"}, "uploads.max-receive-bytes must be"},
		{[]string{"-uploads-max-jpeg-bytes=nope"}, "uploads.max-jpeg-bytes"},
		{[]string{"-uploads-max-jpeg-bytes=16383"}, "uploads.max-jpeg-bytes must be"},
		{[]string{"-uploads-max-jpeg-bytes=104857601"}, "uploads.max-jpeg-bytes must be"},
		{[]string{"-uploads-max-png-bytes=nope"}, "uploads.max-png-bytes"},
		{[]string{"-uploads-max-png-bytes=16383"}, "uploads.max-png-bytes must be"},
		{[]string{"-uploads-max-png-bytes=104857601"}, "uploads.max-png-bytes must be"},
		{[]string{"-limits-max-players=nope"}, "limits.max-players"},
		{[]string{"-limits-max-players=-1"}, "limits.max-players"},
		{[]string{"-limits-max-players=10001"}, "limits.max-players must be"},
	} {
		if _, err := Load(tc.args, none); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
	}
}
