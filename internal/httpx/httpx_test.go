package httpx

import (
	"bytes"
	"compress/gzip"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"cherry/internal/metrics"
)

// TestItemNameLookupLogging: a successful item-name lookup is counted but not logged; a refused one (429) is logged. A
// successful game request is not logged either, unless it is slow; a failed one is.
func TestItemNameLookupLogging(t *testing.T) {
	var buf bytes.Buffer
	status := http.StatusOK
	h := WithLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }), log.New(&buf, "", 0))
	before := metrics.ItemLookups.Load()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v4/items/dress/some", nil))
	if buf.Len() != 0 {
		t.Fatalf("a 200 item-name lookup was logged: %s", buf.String())
	}
	if got := metrics.ItemLookups.Load() - before; got != 1 {
		t.Fatalf("item-name lookups counted = %d, want 1", got)
	}
	status = http.StatusTooManyRequests
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v4/items/room/some", nil))
	if !strings.Contains(buf.String(), "status=429") {
		t.Fatalf("a 429 item-name lookup was not logged: %q", buf.String())
	}
	buf.Reset()
	status = http.StatusOK
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v4/other", nil))
	if buf.Len() != 0 {
		t.Fatalf("a 200 game request was logged: %s", buf.String())
	}
	status = http.StatusInternalServerError
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v4/other", nil))
	if !strings.Contains(buf.String(), `url="/v4/other" status=500`) {
		t.Fatalf("a 500 game request was not logged: %q", buf.String())
	}
	buf.Reset()
	status = http.StatusOK
	defer func(d time.Duration) { slowRequest = d }(slowRequest)
	slowRequest = 0
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v4/slow", nil))
	if !strings.Contains(buf.String(), `url="/v4/slow" status=200`) {
		t.Fatalf("a slow 200 was not logged: %q", buf.String())
	}
}

// TestStaticReadLogging: a successful static GET is counted (metrics.StaticReads) but not logged; a failed one is logged.
func TestStaticReadLogging(t *testing.T) {
	var buf bytes.Buffer
	status := http.StatusOK
	h := WithLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }), log.New(&buf, "", 0))
	before := metrics.StaticReads.Load()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/arts_item_custom_1/dp.png", nil))
	if buf.Len() != 0 {
		t.Fatalf("a 200 static read was logged: %s", buf.String())
	}
	if got := metrics.StaticReads.Load() - before; got != 1 {
		t.Fatalf("static reads counted = %d, want 1", got)
	}
	status = http.StatusNotFound
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/arts_item_custom_1/dp.png", nil))
	if !strings.Contains(buf.String(), "status=404") {
		t.Fatalf("a 404 static read was not logged: %q", buf.String())
	}
}

// TestAuthQueryIsRedacted: the request log keeps a successful /auth/ request's path but never its query or a referer, and
// keeps other queries (here on a failed request: a successful game request is not logged).
func TestAuthQueryIsRedacted(t *testing.T) {
	var buf bytes.Buffer
	h := WithLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/auth/") {
			w.WriteHeader(http.StatusNotFound)
		}
	}), log.New(&buf, "", 0))
	req := httptest.NewRequest(http.MethodGet, "/auth/v1/discord/callback?code=SECRETCODE&state=SERVERSTATE", nil)
	req.Header.Set("Referer", "https://discord.example/oauth2/authorize?state=SERVERSTATE")
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v4/checkSession?x=kept", nil))
	line := buf.String()
	for _, secret := range []string{"SECRETCODE", "SERVERSTATE"} {
		if strings.Contains(line, secret) {
			t.Fatalf("log leaks %s: %s", secret, line)
		}
	}
	for _, want := range []string{`url="/auth/v1/discord/callback?[redacted]"`, `url="/v4/checkSession?x=kept"`, `Referer="[redacted]"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("log lacks %s: %s", want, line)
		}
	}
	t.Logf("sample line: %s", strings.SplitN(line, "\n", 2)[0])
}

// TestWriteJSONGzip: through WithLogging a large JSON reply is gzip-compressed (with its own Content-Length) when the
// request accepts gzip, and inflates to the same body; a small reply, a request without gzip and a q=0 refusal stay plain.
func TestWriteJSONGzip(t *testing.T) {
	big := `{"result":{"items":[` + strings.Repeat(`{"itemCode":"CUAH0000A","price":100},`, 1000) + `{}]}}`
	for _, c := range []struct {
		name, accept, body string
		gzipped            bool
	}{
		{"big, gzip accepted", "gzip", big, true},
		{"big, gzip among others", "deflate, gzip;q=0.5", big, true},
		{"big, no header", "", big, false},
		{"big, gzip refused", "gzip;q=0", big, false},
		{"small, gzip accepted", "gzip", `{"result":true}`, false},
	} {
		h := WithLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			WriteJSON(w, http.StatusOK, c.body)
		}), log.New(io.Discard, "", 0))
		req := httptest.NewRequest(http.MethodGet, "/v4/shop/fashion/itemlist/FACC", nil)
		if c.accept != "" {
			req.Header.Set("Accept-Encoding", c.accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		got := rec.Body.Bytes()
		if enc := rec.Header().Get("Content-Encoding"); (enc == "gzip") != c.gzipped {
			t.Fatalf("%s: Content-Encoding %q, want gzip=%v", c.name, enc, c.gzipped)
		}
		if c.gzipped {
			if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(len(got)) {
				t.Fatalf("%s: Content-Length %q for %d bytes", c.name, cl, len(got))
			}
			zr, err := gzip.NewReader(bytes.NewReader(got))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if got, err = io.ReadAll(zr); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		if string(got) != c.body {
			t.Fatalf("%s: body differs (%d bytes, want %d)", c.name, len(got), len(c.body))
		}
	}
}
