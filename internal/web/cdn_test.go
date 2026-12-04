package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cherry/internal/config"
)

func TestGameMuxStripsImgReadAllowedOnly(t *testing.T) {
	mux := NewGameMux(nil)

	// Allowed iOS static/manifest path under /img/read/ works over HTTPS too and sets Cache-Control: no-store.
	req := httptest.NewRequest(http.MethodGet, "/img/read/notice/ios/checkresource2.json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ios"`) {
		t.Fatalf("/img/read/notice/ios/checkresource2.json = %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}

	// API paths must NOT be reachable via /img/read/ stripping.
	reqAPI := httptest.NewRequest(http.MethodGet, "/img/read/v4/setInitConf", nil)
	recAPI := httptest.NewRecorder()
	mux.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusNotFound {
		t.Fatalf("/img/read/v4/setInitConf = %d, want 404", recAPI.Code)
	}
}

func TestServerFullNoticeUsesCFConnectingIPAndNoStore(t *testing.T) {
	prev := config.Current()
	t.Cleanup(func() { config.Activate(prev) })
	config.Activate(config.Config{TrustCloudflare: true})

	rememberFullNotice("203.0.113.42", time.Now())
	req := httptest.NewRequest(http.MethodGet, "/notice/notice.json2", nil)
	req.RemoteAddr = "104.16.1.2:44321"
	req.Header.Set("CF-Connecting-IP", "203.0.113.42")
	rec := httptest.NewRecorder()
	handleMaintenanceNotice(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("notice.json2 behind Cloudflare = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("notice.json2 Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
}
