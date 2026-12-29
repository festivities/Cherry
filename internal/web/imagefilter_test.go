package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cherry/internal/config"
	"cherry/internal/store"
)

// fakeOpenAI answers the moderation endpoint: the pictures in bad are flagged. status and delay change the answer.
type fakeOpenAI struct {
	mu     sync.Mutex
	asked  int
	status int
	delay  time.Duration
	bad    map[string]bool // base64 of pictures that are flagged
	leaks  []string        // anything in a request besides the picture and the key
}

func (f *fakeOpenAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Model string
		Input []struct {
			Type  string
			Image struct{ URL string } `json:"image_url"`
		}
	}
	_ = json.Unmarshal(raw, &req)
	f.mu.Lock()
	f.asked++
	status, delay := f.status, f.delay
	if r.Header.Get("Authorization") != "Bearer "+testKey || req.Model != "omni-moderation-latest" || len(req.Input) != 1 || req.Input[0].Type != "image_url" {
		f.leaks = append(f.leaks, "malformed request")
	}
	if strings.Contains(string(raw), "1001") && !strings.Contains(req.Input[0].Image.URL, "1001") || r.UserAgent() != "cherry-server" {
		f.leaks = append(f.leaks, "the request names the player")
	}
	_, data, _ := strings.Cut(req.Input[0].Image.URL, "data:image/jpeg;base64,")
	bad := f.bad[data]
	f.mu.Unlock()
	time.Sleep(delay)
	if status != 0 {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(status)
		io.WriteString(w, `{"error":{"code":"invalid_image_format"}}`)
		return
	}
	score := 0.02
	if bad {
		score = 0.6
	}
	fmt.Fprintf(w, `{"results":[{"flagged":%t,"categories":{"sexual":%t,"violence":false},"category_scores":{"sexual":%g,"violence":0.01,"sexual/minors":0}}]}`, bad, bad, score)
}

func (f *fakeOpenAI) set(status int, delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.delay = status, delay
}

func (f *fakeOpenAI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

const testKey = "sk-test-0123456789abcdef"

// filterSetup runs the filter against a fake OpenAI with two accounts and an empty diary. It returns the fake, the diary picture
// folder and a function that changes the settings (which start at Block).
func filterSetup(t *testing.T) (*fakeOpenAI, string, func(func(*store.ImageFilter))) {
	t.Helper()
	twoAccounts(t)
	store.ResetSocial()
	t.Cleanup(store.ResetSocial)
	dataDir := t.TempDir()
	uploadConfig(t, config.Config{AuthMode: config.AuthDevFake, DataDir: dataDir, CacheDir: dataDir})
	fake := &fakeOpenAI{bad: map[string]bool{}}
	srv := httptest.NewServer(fake)
	oldURL, oldFilter := moderationURL, pictureFilter
	moderationURL, pictureFilter = srv.URL, newImageFilter()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { RunImageFilter(ctx); close(done) }()
	t.Cleanup(func() {
		stop()
		<-done
		srv.Close()
		moderationURL, pictureFilter = oldURL, oldFilter
		if len(fake.leaks) > 0 {
			t.Errorf("requests to OpenAI: %v", fake.leaks)
		}
	})
	if err := SetImageFilterKey(testKey); err != nil {
		t.Fatal(err)
	}
	change := func(edit func(*store.ImageFilter)) {
		t.Helper()
		set, err := store.ImageFilterSettings()
		if err != nil {
			t.Fatal(err)
		}
		edit(&set)
		if err := store.SetImageFilter(set, "dev-owner"); err != nil {
			t.Fatal(err)
		}
	}
	change(func(f *store.ImageFilter) { f.Mode, f.WaitSeconds = store.FilterBlock, 1 })
	return fake, filepath.Join(dataDir, "diary-media"), change
}

// picture is one upload of tok1 (aid 1001): its stored file and the URL a post names it by.
func (f *fakeOpenAI) picture(t *testing.T, dir, ctime string, shade uint8, bad bool) (file, url string) {
	t.Helper()
	data := diaryTestImage(t, "png", 4, 4, shade*25)
	if bad {
		sent, err := filterJPEG(data)
		if err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		f.bad[base64.StdEncoding.EncodeToString(sent)] = true
		f.mu.Unlock()
	}
	if rec := uploadAs(t, dir, "tok1", "1001", ctime, data); rec.Code != http.StatusOK {
		t.Fatalf("upload = %d %s: the filter never refuses the upload itself", rec.Code, rec.Body.String())
	}
	return store.MediaFileName("1001", ctime, "1001_"+ctime), "/lineplay/d/download.nhn?oid=1001_" + ctime + "&ctime=" + ctime + "&userid=1001"
}

// writePhoto posts a diary entry with the picture and returns the reply and the entry's number.
func writePhoto(t *testing.T, url string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := socialTestRequestAs(t, "tok1", http.MethodPost, "/v4/diary2/ext/write",
		fmt.Sprintf(`{"avatarId":"1001","title":"t","content":"c","openState":"public","imageTypeKind":"photo","images":[{"imageUrl":%q}]}`, url))
	var out struct{ Result store.DiaryPost }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out.Result.DiaryNo
}

func rowOf(t *testing.T, file string) store.MediaFile {
	t.Helper()
	row, found, err := store.MediaRowByFile(file)
	if err != nil || !found {
		t.Fatalf("picture row: found %t, err %v", found, err)
	}
	return row
}

// eventually waits until ok holds.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

// TestImageFilterBlocks: a clean photo is posted; a flagged one is refused at the post with the client's photo error, at an edit and
// as a profile photo too, and is in the Recycle Bin with its score. The same bytes are not sent twice. Staff can allow them.
func TestImageFilterBlocks(t *testing.T) {
	fake, dir, _ := filterSetup(t)
	clean, cleanURL := fake.picture(t, dir, "1760000801", 1, false)
	bad, badURL := fake.picture(t, dir, "1760000802", 2, true)

	rec, no := writePhoto(t, cleanURL)
	if rec.Code != http.StatusOK {
		t.Fatalf("clean photo = %d %s", rec.Code, rec.Body.String())
	}
	if s, checked := rowOf(t, clean).ScanOf(); !checked || len(s.Flagged) != 0 || s.Scores["sexual"] != 0.02 {
		t.Fatalf("result of the clean photo = %+v (checked %t)", s, checked)
	}
	refused := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusBadRequest || rec.Body.String() != pictureRefusedBody {
			t.Fatalf("%s = %d %s, want the photo error", what, rec.Code, rec.Body.String())
		}
	}
	rec, _ = writePhoto(t, badURL)
	refused("flagged photo in a post", rec)
	refused("flagged photo in an edit", socialTestRequestAs(t, "tok1", http.MethodPost, "/v4/diary2/ext/modify",
		fmt.Sprintf(`{"avatarId":"1001","diaryNo":%q,"title":"t","content":"c","images":[{"imageUrl":%q}]}`, no, badURL)))
	if picturesAllowed("1001", nil, cleanURL, badURL) || !picturesAllowed("1001", nil, cleanURL) || !picturesAllowed("1002", nil, badURL) {
		t.Fatal("picturesAllowed: want the owner's flagged picture refused, and no judgement on another avatar's")
	}
	row := rowOf(t, bad)
	if s, _ := row.ScanOf(); row.BinnedBy != store.DeletedByFilter || len(s.Flagged) != 1 || s.Summary() != "sexual 60 %" || !store.PictureHidden(bad) {
		t.Fatalf("flagged photo = %+v", row)
	}

	asked := fake.count()
	_, againURL := fake.picture(t, dir, "1760000803", 2, true)
	rec, _ = writePhoto(t, againURL)
	refused("the same photo again", rec)
	if fake.count() != asked || asked != 2 {
		t.Fatalf("OpenAI was asked %d times, then %d: want 2 and no more", asked, fake.count())
	}
	if err := store.AllowImage(row.ID, "a statue", "dev-mod"); err != nil {
		t.Fatal(err)
	}
	if err := store.AllowImage(row.ID, "", "dev-mod"); err != store.ErrNoItem {
		t.Fatalf("second allow: %v, want ErrNoItem", err)
	}
	_, allowedURL := fake.picture(t, dir, "1760000804", 2, true)
	if rec, _ := writePhoto(t, allowedURL); rec.Code != http.StatusOK {
		t.Fatalf("photo that staff allowed = %d %s", rec.Code, rec.Body.String())
	}
}

// TestImageFilterWithoutAnAnswer: when OpenAI is too slow or failing, the settings decide: the post goes through and the photo is
// taken out of the game once it is flagged, or the post is refused.
// TestImageFilterProfilePhoto: a picture of the Diary's Profile tab (/lineplay/p/) is judged as a diary photo is.
func TestImageFilterProfilePhoto(t *testing.T) {
	fake, dir, _ := filterSetup(t)
	save := func(ctime string, shade uint8, bad bool) *httptest.ResponseRecorder {
		_, url := fake.picture(t, dir, ctime, shade, bad)
		url = strings.Replace(url, "/lineplay/d/", "lineplay/p/", 1)
		return socialTestRequestAs(t, "tok1", http.MethodPost, "/v4/profile/image", fmt.Sprintf(`[{"imageId":"","imageUrl":%q,"mainImage":true}]`, url))
	}
	if rec := save("1760000001", 1, false); rec.Code != http.StatusOK {
		t.Fatalf("clean picture = %d %s", rec.Code, rec.Body.String())
	}
	if rec := save("1760000002", 2, true); rec.Code != http.StatusBadRequest || rec.Body.String() != pictureRefusedBody {
		t.Fatalf("flagged picture = %d %s, want the filter's refusal", rec.Code, rec.Body.String())
	}
}

func TestImageFilterWithoutAnAnswer(t *testing.T) {
	fake, dir, change := filterSetup(t)
	fake.set(0, 1500*time.Millisecond)
	late, lateURL := fake.picture(t, dir, "1760000811", 3, true)
	if rec, _ := writePhoto(t, lateURL); rec.Code != http.StatusOK {
		t.Fatalf("post while OpenAI is slow = %d %s, want it let through", rec.Code, rec.Body.String())
	}
	eventually(t, "the late verdict did not take the photo out of the entry", func() bool {
		store.SocialMu.Lock()
		defer store.SocialMu.Unlock()
		return len(store.DiaryPosts) == 1 && len(store.DiaryPosts[0].Images) == 0
	})
	if rowOf(t, late).BinnedBy != store.DeletedByFilter {
		t.Fatal("the late photo is not in the Recycle Bin")
	}

	fake.set(http.StatusTooManyRequests, 0)
	change(func(f *store.ImageFilter) { f.RefuseUnchecked = true })
	limited, limitedURL := fake.picture(t, dir, "1760000812", 4, false)
	if rec, _ := writePhoto(t, limitedURL); rec.Code != http.StatusBadRequest || rec.Body.String() != pictureRefusedBody {
		t.Fatalf("post without an answer, set to refuse = %d %s", rec.Code, rec.Body.String())
	}
	if row := rowOf(t, limited); row.Scan != "" || row.Binned != "" {
		t.Fatalf("a photo without an answer = %+v, want it unchecked and kept", row)
	}
	if s := ImageFilterStatus(); !strings.Contains(s.Error, "429") {
		t.Fatalf("status = %+v", s)
	}
	asked := fake.count()
	if rec, _ := writePhoto(t, limitedURL); rec.Code != http.StatusBadRequest || fake.count() != asked {
		t.Fatalf("during the pause a post = %d and asked %d more times", rec.Code, fake.count()-asked)
	}

	// The background round checks it after the pause.
	fake.set(0, 0)
	pictureFilter.mu.Lock()
	if wait := time.Until(pictureFilter.paused); wait < 5*time.Second || wait > 7*time.Second {
		t.Errorf("pause after Retry-After 7 = %s", wait)
	}
	pictureFilter.paused = time.Time{}
	pictureFilter.mu.Unlock()
	pictureFilter.background(context.Background())
	if rowOf(t, limited).Scan == "" {
		t.Fatal("the background round left the photo unchecked")
	}

	// A picture OpenAI cannot read is not asked about again.
	fake.set(http.StatusBadRequest, 0)
	odd, oddURL := fake.picture(t, dir, "1760000813", 5, false)
	eventually(t, "an unreadable picture has no result", func() bool { s, ok := rowOf(t, odd).ScanOf(); return ok && s.Error != "" })
	if picturesAllowed("1001", nil, oddURL) {
		t.Fatal("a picture that cannot be checked passes while unchecked ones are refused")
	}
}

// TestFilterJPEGDropsMetadata: what goes to OpenAI has the pixels and none of the file's other data.
func TestFilterJPEGDropsMetadata(t *testing.T) {
	data := diaryTestImage(t, "jpeg", 8, 8, 100)
	exif := append([]byte{0xFF, 0xE1, 0x00, 0x14}, []byte("Exif\x00\x00GPS-SECRET!!")...)
	tagged := append(append(append([]byte{}, data[:2]...), exif...), data[2:]...)
	got, err := filterJPEG(tagged)
	if err != nil || len(got) == 0 || strings.Contains(string(got), "GPS") {
		t.Fatalf("sent picture: %d bytes, err %v, metadata %t", len(got), err, strings.Contains(string(got), "GPS"))
	}
}

// TestImageFilterModes: off sends nothing; watch marks a flagged photo and blocks nothing; a custom score replaces OpenAI's
// verdict; photos from before the filter was switched on are checked only when the owner asks for it.
func TestImageFilterModes(t *testing.T) {
	fake, dir, change := filterSetup(t)
	change(func(f *store.ImageFilter) { f.Mode = store.FilterOff })
	old, oldURL := fake.picture(t, dir, "1760000821", 6, true)
	if rec, _ := writePhoto(t, oldURL); rec.Code != http.StatusOK || fake.count() != 0 {
		t.Fatalf("filter off: post = %d, OpenAI asked %d times", rec.Code, fake.count())
	}

	time.Sleep(1100 * time.Millisecond) // created and since have whole seconds
	change(func(f *store.ImageFilter) { f.Mode = store.FilterWatch })
	seen, seenURL := fake.picture(t, dir, "1760000822", 7, true)
	if rec, _ := writePhoto(t, seenURL); rec.Code != http.StatusOK {
		t.Fatalf("watch only: post = %d %s", rec.Code, rec.Body.String())
	}
	eventually(t, "watch only: the photo is not marked", func() bool { s, _ := rowOf(t, seen).ScanOf(); return len(s.Flagged) == 1 })
	if rowOf(t, seen).Binned != "" {
		t.Fatal("watch only put a photo in the Recycle Bin")
	}

	change(func(f *store.ImageFilter) { f.Mode, f.Rules = store.FilterBlock, map[string]int{"sexual": 61} })
	_, mildURL := fake.picture(t, dir, "1760000823", 8, true)
	if rec, _ := writePhoto(t, mildURL); rec.Code != http.StatusOK {
		t.Fatalf("score 60 under a limit of 61 = %d %s", rec.Code, rec.Body.String())
	}
	change(func(f *store.ImageFilter) { f.Rules = map[string]int{"sexual": 60} })
	_, hotURL := fake.picture(t, dir, "1760000824", 9, true)
	if rec, _ := writePhoto(t, hotURL); rec.Code != http.StatusBadRequest {
		t.Fatalf("score 60 under a limit of 60 = %d", rec.Code)
	}

	pictureFilter.background(context.Background())
	if rowOf(t, old).Scan != "" {
		t.Fatal("a photo from before the filter was checked")
	}
	change(func(f *store.ImageFilter) { f.Older = true })
	pictureFilter.background(context.Background())
	if rowOf(t, old).BinnedBy != store.DeletedByFilter {
		t.Fatal("with older photos included the flagged one stays")
	}
}

// TestImageFilterWatchThenBlock: photos that were flagged in Watch mode stay in the game when the owner switches to Block, and the
// entry and the profile that show them can still be changed. Posting one anew, or uploading the same bytes again, is refused from
// the kept result.
func TestImageFilterWatchThenBlock(t *testing.T) {
	fake, dir, change := filterSetup(t)
	change(func(f *store.ImageFilter) { f.Mode = store.FilterWatch })
	seen, url := fake.picture(t, dir, "1760000831", 7, true)
	eventually(t, "watch only: the photo is not marked", func() bool { s, _ := rowOf(t, seen).ScanOf(); return len(s.Flagged) == 1 })
	rec, no := writePhoto(t, url)
	if rec.Code != http.StatusOK {
		t.Fatalf("watch only: post = %d %s", rec.Code, rec.Body.String())
	}
	saveProfile := func() *httptest.ResponseRecorder {
		return socialTestRequestAs(t, "tok1", http.MethodPost, "/v4/profile/image", fmt.Sprintf(`[{"imageId":"1","imageUrl":%q,"mainImage":true}]`, url))
	}
	if rec := saveProfile(); rec.Code != http.StatusOK {
		t.Fatalf("watch only: profile photo = %d %s", rec.Code, rec.Body.String())
	}

	change(func(f *store.ImageFilter) { f.Mode = store.FilterBlock })
	pictureFilter.background(context.Background())
	if rec := socialTestRequestAs(t, "tok1", http.MethodPost, "/v4/diary2/ext/modify",
		fmt.Sprintf(`{"avatarId":"1001","diaryNo":%q,"title":"t","content":"typo fixed","images":[{"imageUrl":%q}]}`, no, url)); rec.Code != http.StatusOK {
		t.Fatalf("edit of the entry that shows the photo = %d %s", rec.Code, rec.Body.String())
	}
	if rec := saveProfile(); rec.Code != http.StatusOK {
		t.Fatalf("save of the profile that shows the photo = %d %s", rec.Code, rec.Body.String())
	}
	_, againURL := fake.picture(t, dir, "1760000832", 7, true)
	if rec, _ := writePhoto(t, againURL); rec.Code != http.StatusBadRequest || rec.Body.String() != pictureRefusedBody {
		t.Fatalf("the same bytes uploaded and posted again = %d %s", rec.Code, rec.Body.String())
	}
	if rowOf(t, seen).Binned != "" {
		t.Fatal("Block took a photo out of the game in retrospect")
	}
	if rec, _ := writePhoto(t, url); rec.Code != http.StatusBadRequest || rec.Body.String() != pictureRefusedBody {
		t.Fatalf("photo flagged in Watch mode, in a new entry in Block mode = %d %s", rec.Code, rec.Body.String())
	}
	if fake.count() != 1 {
		t.Fatalf("OpenAI was asked %d times, want 1", fake.count())
	}
}

// TestImageFilterMissingFile: a picture whose file is gone gets a result, so the background does not come back to it, and that
// result is not reused for an upload of the same bytes.
func TestImageFilterMissingFile(t *testing.T) {
	fake, dir, change := filterSetup(t)
	change(func(f *store.ImageFilter) { f.Mode = store.FilterOff })
	gone, _ := fake.picture(t, dir, "1760000841", 3, true)
	if err := os.Remove(filepath.Join(dir, gone)); err != nil {
		t.Fatal(err)
	}
	change(func(f *store.ImageFilter) { f.Mode, f.Older = store.FilterBlock, true })
	pictureFilter.background(context.Background())
	if s, checked := rowOf(t, gone).ScanOf(); !checked || s.Error == "" || fake.count() != 0 {
		t.Fatalf("missing file: result %+v (checked %t), OpenAI asked %d times", s, checked, fake.count())
	}
	_, url := fake.picture(t, dir, "1760000842", 3, true)
	if rec, _ := writePhoto(t, url); rec.Code != http.StatusBadRequest || fake.count() != 1 {
		t.Fatalf("the same bytes uploaded again = %d, OpenAI asked %d times; want a refusal after 1", rec.Code, fake.count())
	}
}

// TestImageFilterRate: the requests of a minute stay under the rate, the background uses half, and one player's uploads queue at
// most filterPerPlayer checks while a post is always queued.
func TestImageFilterRate(t *testing.T) {
	f := newImageFilter()
	now := time.Now()
	sent := func(urgent bool, at time.Time) (n int) {
		for f.take(10, urgent, at) {
			n++
		}
		return n
	}
	if bg, rest, later := sent(false, now), sent(true, now), sent(true, now.Add(time.Minute)); bg != 5 || rest != 5 || later != 10 {
		t.Fatalf("background %d, urgent %d, next minute %d; want 5, 5, 10", bg, rest, later)
	}
	for i := range 5 {
		f.start(fmt.Sprint("a", i), "1001", false)
	}
	f.start("b", "1002", false)
	f.start("a4", "1001", true)
	f.start("a4", "1001", true)
	if len(f.upload) != filterPerPlayer+1 || len(f.posts) != 1 {
		t.Fatalf("queued %d uploads and %d posts, want %d and 1", len(f.upload), len(f.posts), filterPerPlayer+1)
	}
}

// TestImageFilterKey: the key is kept in its own file, a malformed one is refused, and the test reports a refused key without
// showing it.
func TestImageFilterKey(t *testing.T) {
	fake, _, _ := filterSetup(t)
	if _, err := TestImageFilter(context.Background()); err != nil {
		t.Fatalf("test of a good key: %v", err)
	}
	for _, bad := range []string{"", "short", "sk-test 0123456789abcdef", strings.Repeat("k", 501)} {
		if err := SetImageFilterKey(bad); err == nil {
			t.Errorf("key %q was accepted", bad)
		}
	}
	path, err := filterKeyPath()
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(raw)) != testKey {
		t.Fatalf("stored key: err %v", err)
	}
	fake.set(http.StatusUnauthorized, 0)
	if _, err := TestImageFilter(context.Background()); err == nil || strings.Contains(err.Error(), testKey) || !strings.Contains(err.Error(), "refused the key") {
		t.Fatalf("test of a refused key: %v", err)
	}
}
