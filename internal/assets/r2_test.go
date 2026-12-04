package assets

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The SigV4 example from the AWS S3 documentation ("GET Object" with a Range header).
func TestSignV4AWSExample(t *testing.T) {
	headers := http.Header{}
	headers.Set("Range", "bytes=0-9")
	headers.Set("X-Amz-Content-Sha256", emptySHA256)
	headers.Set("X-Amz-Date", "20130524T000000Z")
	got := signV4("GET", "/test.txt", "", "examplebucket.s3.amazonaws.com", headers, emptySHA256,
		"20130524T000000Z", "us-east-1", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got != want {
		t.Fatalf("signature\n got %s\nwant %s", got, want)
	}
}

func TestUriEncode(t *testing.T) {
	if got := uriEncode("ani emo/a+b~c.png", false); got != "ani%20emo/a%2Bb~c.png" {
		t.Fatalf("key encoding = %q", got)
	}
	if got := uriEncode("a/b", true); got != "a%2Fb" {
		t.Fatalf("query encoding = %q", got)
	}
}

func TestClientRoundTrip(t *testing.T) {
	f := newFakeR2(t)
	c := NewClient(f.cfg())
	ctx := context.Background()
	if err := c.Put(ctx, "static/animation/ani emo/a.png", []byte("pixels"), "image/png"); err != nil {
		t.Fatalf("put: %v", err)
	}
	obj, err := c.Head(ctx, "static/animation/ani emo/a.png")
	sum := md5.Sum([]byte("pixels"))
	if err != nil || obj.Size != 6 || obj.ETag != `"`+hex.EncodeToString(sum[:])+`"` {
		t.Fatalf("head = %+v, %v", obj, err)
	}
	resp, err := c.Get(ctx, "static/animation/ani emo/a.png")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "pixels" {
		t.Fatalf("get body = %q", body)
	}
	if _, err := c.Head(ctx, "static/missing.png"); err != ErrNotFound {
		t.Fatalf("head missing: %v", err)
	}
	if _, err := c.Get(ctx, "static/missing.png"); err != ErrNotFound {
		t.Fatalf("get missing: %v", err)
	}
}

func TestListPageContinuation(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<?xml version="1.0"?><ListBucketResult><IsTruncated>true</IsTruncated>`+
			`<NextContinuationToken>tok2</NextContinuationToken>`+
			`<Contents><Key>static/a.png</Key><Size>3</Size><ETag>"abc"</ETag></Contents></ListBucketResult>`)
	}))
	defer srv.Close()
	c := NewClient(Config{Endpoint: srv.URL, Bucket: "cherry-assets", AccessKey: "AKTEST", SecretKey: "S"})
	objs, next, err := c.ListPage(context.Background(), "static/", "tok1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if next != "tok2" || len(objs) != 1 || objs[0].Key != "static/a.png" || objs[0].Size != 3 {
		t.Fatalf("page = %+v next=%q", objs, next)
	}
	if query != "continuation-token=tok1&list-type=2&max-keys=1000&prefix=static%2F" {
		t.Fatalf("query = %q", query)
	}
}

func TestGetAbandonsStalledBody(t *testing.T) {
	old := requestTimeout
	requestTimeout = 100 * time.Millisecond
	t.Cleanup(func() { requestTimeout = old })
	f := newFakeR2(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.mu.Lock()
	f.dribble["static/animation/big.png"] = release
	f.mu.Unlock()
	f.put("static/animation/big.png", []byte("0123456789"))
	resp, err := NewClient(f.cfg()).Get(context.Background(), "static/animation/big.png")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	start := time.Now()
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Fatal("stalled body read returned no error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("stalled body held the read for %v", d)
	}
}

// writeCloudflareJSON writes a cloudflare.json with valid r2_* fields plus extra and returns its path.
func writeCloudflareJSON(t *testing.T, extra map[string]string) string {
	t.Helper()
	m := map[string]string{
		"r2_endpoint":          "https://acct.r2.cloudflarestorage.com",
		"r2_bucket":            "cherry-assets",
		"r2_access_key_id":     "AKTEST",
		"r2_secret_access_key": "SECRETTEST",
	}
	maps.Copy(m, extra)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "cloudflare.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadConfigRegion(t *testing.T) {
	for _, extra := range []map[string]string{nil, {"r2_region": ""}} {
		cfg, err := LoadConfig(writeCloudflareJSON(t, extra))
		if err != nil || cfg.Region != "" {
			t.Fatalf("extra %v: region %q, err %v; want empty region", extra, cfg.Region, err)
		}
	}
	cfg, err := LoadConfig(writeCloudflareJSON(t, map[string]string{"r2_region": "us-west-004"}))
	if err != nil || cfg.Region != "us-west-004" {
		t.Fatalf("r2_region: region %q, err %v", cfg.Region, err)
	}
	for _, bad := range []string{"US West", "US-WEST-004", "us_west", "   "} {
		_, err := LoadConfig(writeCloudflareJSON(t, map[string]string{"r2_region": bad}))
		if err == nil || !strings.Contains(err.Error(), "r2_region") {
			t.Fatalf("r2_region %q: err %v; want an error naming r2_region", bad, err)
		}
		if s := strings.TrimSpace(bad); s != "" && strings.Contains(err.Error(), s) {
			t.Fatalf("r2_region %q: error echoes the value: %v", bad, err)
		}
	}
}

// local_dir makes the bucket a folder: reads and listings come from disk, keys cannot leave the folder, writes are
// refused, and the store serves the folder's files in place instead of copying them into the cache.
func TestLocalDirBucket(t *testing.T) {
	dir := t.TempDir()
	for key, body := range map[string]string{"static/item/custom/123/dp.png": "png", "static/item/custom/456/a.png": "aa", "cherry/manifest/packs.json": "{}"} {
		p := filepath.Join(dir, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := LoadConfig(writeCloudflareJSON(t, map[string]string{"local_dir": dir}))
	if err != nil || cfg.Dir != filepath.Clean(dir) {
		t.Fatalf("local_dir: cfg %+v, err %v", cfg, err)
	}
	for _, bad := range []string{"relative/dir", filepath.Join(dir, "absent")} {
		if _, err := LoadConfig(writeCloudflareJSON(t, map[string]string{"local_dir": bad})); err == nil {
			t.Fatalf("local_dir %q accepted", bad)
		}
	}
	c, ctx := NewClient(cfg), context.Background()
	resp, err := c.Get(ctx, "static/item/custom/123/dp.png")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "png" || resp.ContentLength != 3 {
		t.Fatalf("get: %q, length %d", body, resp.ContentLength)
	}
	for _, key := range []string{"static/item/custom/999/dp.png", "static/item", "static/../../outside", "/etc/passwd"} {
		if _, err := c.Get(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Fatalf("get %q: %v; want ErrNotFound", key, err)
		}
	}
	if o, err := c.Head(ctx, "static/item/custom/456/a.png"); err != nil || o.Size != 2 {
		t.Fatalf("head: %+v, %v", o, err)
	}
	objs, next, err := c.ListPage(ctx, "static/item/custom/1", "")
	if err != nil || next != "" || len(objs) != 1 || objs[0].Key != "static/item/custom/123/dp.png" || objs[0].Size != 3 {
		t.Fatalf("list: %+v, next %q, err %v", objs, next, err)
	}
	if objs, _, err := c.ListPage(ctx, "static/none/", ""); err != nil || len(objs) != 0 {
		t.Fatalf("list of an absent folder: %+v, %v", objs, err)
	}
	if err := c.Put(ctx, "static/x", []byte("x"), "text/plain"); err == nil {
		t.Fatal("put into a local bucket succeeded")
	}
	cache := t.TempDir()
	s := New(cfg, cache)
	local, err := s.Local("static/item/custom/456/a.png")
	if err != nil || local != filepath.Join(dir, "static", "item", "custom", "456", "a.png") {
		t.Fatalf("store local copy %q, %v; want the bucket file itself", local, err)
	}
	if got, ok := s.ItemDir("custom", 456); !ok || got != filepath.Join(dir, "static", "item", "custom", "456") {
		t.Fatalf("item dir %q, %v; want the bucket folder", got, ok)
	}
	if _, err := os.Stat(filepath.Join(cache, "item")); err == nil {
		t.Fatal("the cache got item copies; a local bucket is served in place")
	}
}

// The signing region must reach the Authorization header: "auto" unless Config.Region is set.
func TestRegionReachesSignature(t *testing.T) {
	for _, tc := range []struct{ region, scope string }{
		{"us-west-004", "/us-west-004/s3/aws4_request"},
		{"", "/auto/s3/aws4_request"},
	} {
		got := make(chan string, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got <- r.Header.Get("Authorization")
		}))
		c := NewClient(Config{Endpoint: srv.URL, Bucket: "cherry-assets", AccessKey: "AKTEST", SecretKey: "S", Region: tc.region})
		_, err := c.Head(context.Background(), "static/a.png")
		srv.Close()
		if err != nil {
			t.Fatalf("head (region %q): %v", tc.region, err)
		}
		if auth := <-got; !strings.Contains(auth, tc.scope) {
			t.Fatalf("region %q: Authorization %q lacks scope %q", tc.region, auth, tc.scope)
		}
	}
}
