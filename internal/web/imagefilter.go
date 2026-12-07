package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cherry/internal/config"
	"cherry/internal/lpn"
	"cherry/internal/store"
)

// The image filter's work (settings and results: store/imagefilter.go). The client uploads a photo the moment the player picks it
// (NaDiaryPostEdit::AttachPhoto 0x1e165e4) and ignores the reply, so the upload is always accepted and the check starts behind it.
// The post, the edit or the profile photo save that names the picture waits for the result (picturesAllowed). A refusal there has
// a fitting box: error code 200008 is string 3113, "Failed to register photo. Please register again."
// (NaDispatcherDiary::DiaryDefaultErrPopup 0x1ab98f4; a failed upload could only say "An unexpected error has occurred"). The
// in-game banner says why. Pictures without a result, because OpenAI did not answer or the rate was used up, are checked later in
// the background; one that is flagged then is taken out of the game.
//
// Only the picture is sent, no name, avatar id or address, and as a fresh JPEG (filterJPEG): without the metadata of the photo (its
// GPS place, for one), and never in a form that the game can show and OpenAI cannot read.

const (
	pictureRefusedBody = `{"errorCode":"200008","errorMessage":"cherry: picture refused"}`

	filterWorkers   = 4
	filterPerPlayer = 3                // checks one player's uploads may have waiting; a post is always checked
	filterQueue     = 256              // pictures waiting in all, for each of the two queues
	filterTimeout   = 20 * time.Second // one request to OpenAI
	filterIdle      = 10 * time.Second // pause between background rounds
)

// moderationURL is OpenAI's endpoint; tests replace it.
var moderationURL = "https://api.openai.com/v1/moderations"

// imageFilter is the checker of the process.
type imageFilter struct {
	client *http.Client
	posts  chan string // files a post waits for, served first
	upload chan string // files just uploaded

	mu      sync.Mutex
	waiting map[string]*pendingCheck // by file
	sent    []time.Time              // requests of the last minute
	paused  time.Time                // no request before this time: OpenAI refused or failed
	status  FilterStatus
}

// pendingCheck is a picture in a queue: done is closed when its check ended, with or without a result.
type pendingCheck struct {
	owner string
	done  chan struct{}
}

// FilterStatus is what the Settings page shows of the checker. The counts are since the start of the process.
type FilterStatus struct {
	Checked, Flagged, Reused int
	LastAt, ErrorAt          time.Time
	LastTook                 time.Duration
	Error                    string // the last failure; "" once a request worked again
}

func newImageFilter() *imageFilter {
	return &imageFilter{
		client: &http.Client{Timeout: filterTimeout}, posts: make(chan string, filterQueue), upload: make(chan string, filterQueue),
		waiting: map[string]*pendingCheck{},
	}
}

var pictureFilter = newImageFilter()

// RunImageFilter checks pictures until ctx ends.
func RunImageFilter(ctx context.Context) { pictureFilter.run(ctx) }

// ImageFilterStatus is the state of the checker.
func ImageFilterStatus() FilterStatus {
	pictureFilter.mu.Lock()
	defer pictureFilter.mu.Unlock()
	return pictureFilter.status
}

func (f *imageFilter) run(ctx context.Context) {
	var wg sync.WaitGroup
	for range filterWorkers {
		wg.Go(func() {
			for {
				var file string
				select {
				case file = <-f.posts:
				default:
					select {
					case <-ctx.Done():
						return
					case file = <-f.posts:
					case file = <-f.upload:
					}
				}
				f.check(ctx, file, true)
				f.finish(file)
			}
		})
	}
	tick := time.NewTicker(filterIdle)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-tick.C:
			f.background(ctx)
		}
	}
}

// background checks pictures that have no result yet, the newest first, while half of the rate is free.
func (f *imageFilter) background(ctx context.Context) {
	set, err := store.ImageFilterSettings()
	if err != nil || set.Mode == store.FilterOff || filterKey() == "" {
		return
	}
	rows, err := store.UncheckedMedia(set, 50)
	if err != nil {
		log.Printf("cherry: image filter: %v", err)
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil || !f.check(ctx, row.File, false) {
			return
		}
	}
}

// start queues the check of file and returns a channel that closes when it ended. A picture that is already queued is not queued
// again. With post the check is one a player's post waits for.
func (f *imageFilter) start(file, owner string, post bool) <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.waiting[file]; p != nil {
		return p.done
	}
	p := &pendingCheck{owner: owner, done: make(chan struct{})}
	queue := f.posts
	if !post {
		queue = f.upload
		n := 0
		for _, w := range f.waiting {
			if w.owner == owner {
				n++
			}
		}
		if n >= filterPerPlayer {
			close(p.done)
			return p.done
		}
	}
	select {
	case queue <- file:
		f.waiting[file] = p
	default: // full: the background round has it
		close(p.done)
	}
	return p.done
}

func (f *imageFilter) finish(file string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.waiting[file]; p != nil {
		close(p.done)
		delete(f.waiting, file)
	}
}

// take spends one request of the rate. The background may use half of it, so that a post finds room.
func (f *imageFilter) take(perMinute int, urgent bool, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if now.Before(f.paused) {
		return false
	}
	for len(f.sent) > 0 && now.Sub(f.sent[0]) >= time.Minute {
		f.sent = f.sent[1:]
	}
	limit := perMinute
	if !urgent {
		limit = max(1, perMinute/2)
	}
	if len(f.sent) >= limit {
		return false
	}
	f.sent = append(f.sent, now)
	return true
}

// check gets the result of picture file, from an earlier check of the same bytes or from OpenAI, and acts on it. It returns false
// when no request may be sent now or the request failed: the picture stays unchecked and the background tries again.
func (f *imageFilter) check(ctx context.Context, file string, urgent bool) bool {
	set, err := store.ImageFilterSettings()
	if err != nil {
		log.Printf("cherry: image filter: %v", err)
		return false
	}
	row, found, err := store.MediaRowByFile(file)
	if err != nil {
		log.Printf("cherry: image filter: %v", err)
		return false
	}
	if !found || !set.Needs(row) {
		return true
	}
	path, err := store.MediaPath(row)
	if err != nil {
		return true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("cherry: image filter: picture %d cannot be read", row.ID)
		if errors.Is(err, os.ErrNotExist) {
			// A result ends it: the background would come back to this row every round. No content: these bytes were never judged.
			gone := store.ImageScan{At: time.Now().UTC().Format(time.RFC3339), Error: "the file is missing"}
			if err := store.RecordImageScan(file, "", gone, false); err != nil {
				log.Printf("cherry: image filter: picture %d: %v", row.ID, err)
			}
		}
		return true
	}
	sum := sha256.Sum256(data)
	content := hex.EncodeToString(sum[:])
	scan, known, err := store.KnownScan(content)
	if err != nil {
		log.Printf("cherry: image filter: %v", err)
	}
	if !known {
		plain, err := filterJPEG(data)
		if err != nil {
			scan = store.ImageScan{At: time.Now().UTC().Format(time.RFC3339), Error: "not a picture"}
		} else if !f.take(set.PerMinute, urgent, time.Now()) {
			return false
		} else if scan, err = f.ask(ctx, filterKey(), plain); err != nil {
			log.Printf("cherry: image filter: %v", err)
			return false
		}
	}
	scan.Flagged = set.Judge(scan)
	block := set.Mode == store.FilterBlock && len(scan.Flagged) > 0
	if err := store.RecordImageScan(file, content, scan, block); err != nil {
		log.Printf("cherry: image filter: picture %d: %v", row.ID, err)
		return false
	}
	f.mu.Lock()
	f.status.Checked++
	if known {
		f.status.Reused++
	}
	if len(scan.Flagged) > 0 {
		f.status.Flagged++
	}
	f.mu.Unlock()
	if len(scan.Flagged) > 0 {
		log.Printf("cherry: image filter flagged picture %d of aid=%s: %s (mode %s)", row.ID, row.Owner, scan.Summary(), set.Mode)
	}
	if block && set.Notice != "" {
		lpn.PushNotice(row.Owner, set.Notice)
	}
	return true
}

// filterJPEG is the picture as a plain JPEG on white.
func filterJPEG(data []byte) ([]byte, error) {
	mediaCompressSem <- struct{}{} // a small file can hold 24 megapixels
	defer func() { <-mediaCompressSem }()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, flat, &jpeg.Options{Quality: 90})
	return buf.Bytes(), err
}

// ask sends one JPEG to OpenAI. A picture it cannot read gives a result with Error set. Any other failure is an error and
// pauses the requests: as long as a 429 asks for, a minute after a refused key, else 15 seconds.
func (f *imageFilter) ask(ctx context.Context, key string, data []byte) (store.ImageScan, error) {
	start := time.Now()
	scan, pause, err := f.request(ctx, key, data)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil {
		f.paused = time.Now().Add(pause)
		f.status.Error, f.status.ErrorAt = err.Error(), time.Now()
		return scan, err
	}
	f.status.Error, f.status.LastAt, f.status.LastTook = "", time.Now(), time.Since(start)
	return scan, nil
}

func (f *imageFilter) request(ctx context.Context, key string, data []byte) (scan store.ImageScan, pause time.Duration, err error) {
	pause = 15 * time.Second
	if key == "" {
		return scan, pause, errors.New("no OpenAI key is stored")
	}
	type imageURL struct {
		URL string `json:"url"`
	}
	type input struct {
		Type  string   `json:"type"`
		Image imageURL `json:"image_url"`
	}
	body, err := json.Marshal(map[string]any{"model": "omni-moderation-latest", "input": []input{{"image_url",
		imageURL{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)}}}})
	if err != nil {
		return scan, pause, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, moderationURL, bytes.NewReader(body))
	if err != nil {
		return scan, pause, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", "cherry-server")
	resp, err := f.client.Do(req)
	if err != nil {
		return scan, pause, errors.New("OpenAI did not answer")
	}
	defer resp.Body.Close()
	var reply struct {
		Results []struct {
			Categories map[string]bool    `json:"categories"`
			Scores     map[string]float64 `json:"category_scores"`
		} `json:"results"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply)
	scan = store.ImageScan{At: time.Now().UTC().Format(time.RFC3339)}
	switch {
	case resp.StatusCode == http.StatusBadRequest && strings.Contains(reply.Error.Code, "image"):
		scan.Error = reply.Error.Code // invalid_image_format and the like: asking again gives the same
		return scan, 0, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 && n <= 600 {
			pause = time.Duration(n) * time.Second
		}
		return scan, pause, errors.New("OpenAI's rate limit is reached (HTTP 429)")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return scan, time.Minute, fmt.Errorf("OpenAI refused the key (HTTP %d)", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return scan, pause, fmt.Errorf("OpenAI answered HTTP %d", resp.StatusCode)
	case decodeErr != nil || len(reply.Results) != 1 || len(reply.Results[0].Scores) == 0:
		return scan, pause, errors.New("OpenAI's answer could not be read")
	}
	scan.Scores = map[string]float64{}
	for _, c := range store.FilterCategories {
		scan.Scores[c] = reply.Results[0].Scores[c]
		if reply.Results[0].Categories[c] {
			scan.Verdicts = append(scan.Verdicts, c)
		}
	}
	return scan, 0, nil
}

// pictureUploaded starts the check of a photo that was just stored.
func pictureUploaded(file, owner string) {
	if set, err := store.ImageFilterSettings(); err == nil && set.Mode != store.FilterOff {
		pictureFilter.start(file, owner, false)
	}
}

// picturesAllowed reports whether the filter lets the avatar aid show the pictures that urls name. It waits for a check that is
// not done, at most the time the settings give, so the caller holds no lock. Without an answer by then the settings decide. A URL
// that is not a picture of aid is not judged here (store.MediaOwnedBy refuses it), and neither is one of shown, the pictures that
// the entry or the profile has already: the filter does not act in retrospect (owner, 2026-12-08).
func picturesAllowed(aid string, shown []string, urls ...string) bool {
	set, err := store.ImageFilterSettings()
	if err != nil || set.Mode != store.FilterBlock {
		return true
	}
	has := map[string]bool{}
	for _, u := range shown {
		if file, ok := store.MediaRefFile(u); ok {
			has[file] = true
		}
	}
	timeout := time.NewTimer(time.Duration(set.WaitSeconds) * time.Second)
	defer timeout.Stop()
	for _, u := range urls {
		file, ok := store.MediaRefFile(u)
		if !ok || has[file] {
			continue
		}
		row, found, err := store.MediaRowByFile(file)
		if err != nil || !found || row.Owner != aid {
			continue
		}
		if set.Needs(row) {
			select {
			case <-pictureFilter.start(file, aid, true):
			case <-timeout.C:
				timeout.Reset(0) // the pictures after this one do not wait again
			}
			if row, found, err = store.MediaRowByFile(file); err != nil || !found {
				continue
			}
		}
		scan, checked := row.ScanOf()
		unchecked := row.Binned == "" && (set.Needs(row) || checked && scan.Error != "")
		if row.BinnedBy == store.DeletedByFilter || unchecked && set.RefuseUnchecked {
			log.Printf("cherry: picture %d of aid=%s refused by the image filter (checked %t)", row.ID, aid, row.Scan != "")
			return false
		}
	}
	return true
}

// diaryImagesAllowed is picturesAllowed for the images of a diary entry: entry no of aid that is being edited, "" for a new one.
func diaryImagesAllowed(aid, no string, images []store.DiaryImage) bool {
	urlsOf := func(images []store.DiaryImage) []string {
		urls := make([]string, len(images))
		for i, img := range images {
			urls[i] = img.ImageURL
		}
		return urls
	}
	var shown []string
	store.SocialMu.Lock()
	if i := slices.IndexFunc(store.DiaryPosts, func(p store.DiaryPost) bool { return p.AvatarID == aid && p.DiaryNo == no }); i >= 0 {
		shown = urlsOf(store.DiaryPosts[i].Images)
	}
	store.SocialMu.Unlock()
	return picturesAllowed(aid, shown, urlsOf(images)...)
}

// filterKeyPath is the file of the OpenAI key, <data.dir>/secrets/openai.key. It is never in the database, a log or a page.
func filterKeyPath() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", errors.New("empty data directory")
	}
	return filepath.Join(dir, "secrets", "openai.key"), nil
}

// filterKey is the stored OpenAI key, "" when there is none.
func filterKey() string {
	path, err := filterKeyPath()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 1000 {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// ImageFilterKeySet reports whether an OpenAI key is stored.
func ImageFilterKeySet() bool { return filterKey() != "" }

// SetImageFilterKey stores the OpenAI key for the next request.
func SetImageFilterKey(key string) error {
	key = strings.TrimSpace(key)
	if len(key) < 20 || len(key) > 500 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fmt.Errorf("%w: that does not look like an OpenAI key", store.ErrBadInput)
	}
	path, err := filterKeyPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	pictureFilter.mu.Lock()
	pictureFilter.paused = time.Time{}
	pictureFilter.mu.Unlock()
	return nil
}

// filterTestPicture is a small plain JPEG for TestImageFilter.
var filterTestPicture = func() []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 64, 64)), nil)
	return buf.Bytes()
}()

// TestImageFilter sends a plain test picture to OpenAI with the stored key and returns how long the answer took. It ignores the
// pause after a failure.
func TestImageFilter(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	scan, err := pictureFilter.ask(ctx, filterKey(), filterTestPicture)
	if err == nil && scan.Error != "" {
		err = fmt.Errorf("OpenAI could not read the test picture (%s)", scan.Error)
	}
	if err == nil {
		pictureFilter.mu.Lock()
		pictureFilter.paused = time.Time{}
		pictureFilter.mu.Unlock()
	}
	return time.Since(start), err
}
