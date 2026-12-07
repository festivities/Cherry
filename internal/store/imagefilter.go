package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The image filter (schema v16; owner, 2026-12-08): every picture a player may choose freely (kind diary: diary and profile
// photos) is judged by OpenAI's omni-moderation; web/imagefilter.go asks, this file keeps the settings and the results. The
// pictures the client renders itself (avatar and room pictures) are checked by shape at upload and never sent. A result is the
// scan column of the picture's row, so it is reused for the same bytes (content) and staff see the scores.

// Filter modes.
const (
	FilterOff   = "off"
	FilterWatch = "watch" // judge and mark, block nothing
	FilterBlock = "block" // a flagged picture goes to the Recycle Bin and cannot be posted
)

// FilterCategories are the categories omni-moderation scores for pictures (it has no others: sexual/minors, hate, harassment and
// illicit are text only), in the order the Settings page shows them.
var FilterCategories = []string{"sexual", "violence", "violence/graphic", "self-harm", "self-harm/intent", "self-harm/instructions"}

// DeletedByFilter is the binned_by and deleted_by value of the image filter.
const DeletedByFilter = "filter"

const (
	imageFilterKey = "image-filter" // meta key: the ImageFilter as JSON
	// FilterNoticeMax is the longest notice: one line of the in-game banner (lpn.BannerMaxRunes).
	FilterNoticeMax = 34
)

// ImageFilter is the owner's settings.
type ImageFilter struct {
	Mode string `json:"mode"`
	// Rules has the categories that flag a picture: the score in percent from which they do (1 to 100), or 0 for OpenAI's own
	// verdict. A category that is not in it is ignored.
	Rules           map[string]int `json:"rules"`
	RefuseUnchecked bool           `json:"refuseUnchecked"` // OpenAI gave no answer in time: refuse the post, instead of checking later
	WaitSeconds     int            `json:"waitSeconds"`     // how long a post waits for the answer
	PerMinute       int            `json:"perMinute"`       // pictures sent to OpenAI a minute
	Older           bool           `json:"older"`           // also check the pictures from before Since, in the background
	Notice          string         `json:"notice"`          // the banner a player gets when a picture is blocked ("" = none)
	Since           string         `json:"since"`           // when the filter was last switched on (RFC 3339, UTC)
}

// DefaultImageFilter is off, with every category on OpenAI's verdict. 25 pictures a minute fit 20,000 tokens a minute at the
// highest estimate of a picture's tokens (765; OpenAI does not document it).
func DefaultImageFilter() ImageFilter {
	f := ImageFilter{Mode: FilterOff, Rules: map[string]int{}, WaitSeconds: 5, PerMinute: 25, Notice: "Photo blocked: breaks the rules."}
	for _, c := range FilterCategories {
		f.Rules[c] = 0
	}
	return f
}

// check validates the settings.
func (f ImageFilter) check() error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrBadInput}, args...)...)
	}
	if !slices.Contains([]string{FilterOff, FilterWatch, FilterBlock}, f.Mode) {
		return bad("unknown filter mode")
	}
	for c, n := range f.Rules {
		if !slices.Contains(FilterCategories, c) || n < 0 || n > 100 {
			return bad("the score of %q is 1 to 100 percent, or empty for OpenAI's verdict", c)
		}
	}
	switch {
	case f.Mode != FilterOff && len(f.Rules) == 0:
		return bad("pick at least one category")
	case f.WaitSeconds < 1 || f.WaitSeconds > 15:
		return bad("a post waits 1 to 15 seconds")
	case f.PerMinute < 1 || f.PerMinute > 5000:
		return bad("the filter sends 1 to 5000 pictures a minute")
	case utf8.RuneCountInString(f.Notice) > FilterNoticeMax || !utf8.ValidString(f.Notice) || strings.ContainsFunc(f.Notice, func(r rune) bool { return r < ' ' }):
		return bad("the notice is one line of at most %d characters", FilterNoticeMax)
	}
	return nil
}

// Judge returns the categories of s that flag the picture under f's rules, in FilterCategories order. One that staff allowed
// has none.
func (f ImageFilter) Judge(s ImageScan) []string {
	var out []string
	for _, c := range FilterCategories {
		from, on := f.Rules[c]
		if on && s.Allowed == "" && (from == 0 && slices.Contains(s.Verdicts, c) || from > 0 && s.Scores[c]*100 >= float64(from)) {
			out = append(out, c)
		}
	}
	return out
}

// Needs reports whether the picture m has to be checked under f: it has no result yet, or Block mode flags the one it has (from
// Watch mode, or from milder rules). Such a picture stays where it is shown (owner, 2026-12-08: not in retrospect); only showing
// it somewhere new is refused (web picturesAllowed).
func (f ImageFilter) Needs(m MediaFile) bool {
	if f.Mode == FilterOff || m.Kind != MediaDiary || m.Binned != "" || !f.Older && m.Created < f.Since {
		return false
	}
	s, checked := m.ScanOf()
	return !checked || f.Mode == FilterBlock && len(f.Judge(s)) > 0
}

// imageFilterOf reads the settings; the defaults when none are stored.
func imageFilterOf(q Querier) (ImageFilter, error) {
	v, err := metaValue(q, imageFilterKey)
	if err != nil || v == "" {
		return DefaultImageFilter(), err
	}
	var f ImageFilter
	if err := json.Unmarshal([]byte(v), &f); err != nil {
		return DefaultImageFilter(), fmt.Errorf("image filter settings: %w", err)
	}
	return f, f.check()
}

// ImageFilterSettings is the settings in effect. Without a database the filter is off.
func ImageFilterSettings() (f ImageFilter, err error) {
	d := attachedDB()
	if d == nil {
		return DefaultImageFilter(), nil
	}
	err = d.View(func(q Querier) error {
		f, err = imageFilterOf(q)
		return err
	})
	return f, err
}

// SetImageFilter stores f with its audit row. Since is kept while the filter stays on and is now when it is switched on.
func SetImageFilter(f ImageFilter, actor string) error {
	f.Notice = strings.TrimSpace(f.Notice)
	if err := f.check(); err != nil {
		return err
	}
	d, err := docDB()
	if err != nil {
		return err
	}
	return d.Update(func(tx *sql.Tx) error {
		old, err := imageFilterOf(tx)
		if err != nil {
			old = DefaultImageFilter() // an unreadable row is replaced
		}
		f.Since = old.Since
		if old.Mode == FilterOff && f.Mode != FilterOff || f.Since == "" {
			f.Since = time.Now().UTC().Format(time.RFC3339)
		}
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if err := setMetaTx(tx, imageFilterKey, string(raw)); err != nil {
			return err
		}
		return auditTx(tx, actor, "image-filter", "settings", map[string]any{"before": old, "after": f})
	})
}

// ImageScan is the result of one check: the scan column of a picture's row.
type ImageScan struct {
	At       string             `json:"at"`                 // RFC 3339, UTC
	Scores   map[string]float64 `json:"scores,omitempty"`   // FilterCategories, 0 to 1
	Verdicts []string           `json:"verdicts,omitempty"` // the categories OpenAI itself flagged
	Flagged  []string           `json:"flagged,omitempty"`  // the categories that flagged it under the rules of that time
	Error    string             `json:"error,omitempty"`    // OpenAI could not read the picture
	Allowed  string             `json:"allowed,omitempty"`  // the staff identity that allowed it
}

// ScanOf decodes the row's result. checked is false for a picture that was not checked.
func (m MediaFile) ScanOf() (s ImageScan, checked bool) {
	checked = m.Scan != "" && json.Unmarshal([]byte(m.Scan), &s) == nil
	return s, checked
}

// KnownScan is an earlier result for the same bytes (content), one that staff allowed first. found is false when there is none.
func KnownScan(content string) (s ImageScan, found bool, err error) {
	d := attachedDB()
	if d == nil || content == "" {
		return s, false, nil
	}
	var raw string
	err = d.View(func(q Querier) error {
		return q.QueryRow(`SELECT scan FROM media_files WHERE content = ? AND scan <> ''
			ORDER BY instr(scan, '"allowed":') > 0 DESC, id DESC LIMIT 1`, content).Scan(&raw)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &s)
	}
	return s, err == nil, err
}

// UncheckedMedia returns the newest limit pictures without a result that need one under f.
func UncheckedMedia(f ImageFilter, limit int) ([]MediaFile, error) {
	d := attachedDB()
	if d == nil || f.Mode == FilterOff {
		return nil, nil
	}
	var out []MediaFile
	err := d.View(func(q Querier) error {
		rows, err := q.Query(`SELECT `+mediaCols+` FROM media_files WHERE `+uncheckedSQL+` ORDER BY id DESC LIMIT ?`, f.Older, f.Since, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMedia(rows)
			if err != nil {
				return err
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

// uncheckedSQL is ImageFilter.Needs for a filter that is on and a picture without a result (arguments: Older, Since). The first
// three terms are the partial index media_files_unchecked.
const uncheckedSQL = `kind = 'diary' AND scan = '' AND binned = '' AND (? OR created >= ?)`

// CountUnchecked is the number of pictures without a result that need one under f.
func CountUnchecked(f ImageFilter) (n int, err error) {
	d := attachedDB()
	if d == nil || f.Mode == FilterOff {
		return 0, nil
	}
	err = d.View(func(q Querier) error {
		return q.QueryRow(`SELECT COUNT(*) FROM media_files WHERE `+uncheckedSQL, f.Older, f.Since).Scan(&n)
	})
	return n, err
}

// RecordImageScan keeps the result s of picture file, whose bytes have the hash content. With block the picture goes to the
// Recycle Bin first, with every post and profile that shows it by now cleared and an audit row, as a staff removal does. A
// picture that is gone, or in the bin already, is left as it is.
func RecordImageScan(file, content string, s ImageScan, block bool) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	d := attachedDB()
	if d == nil {
		return ErrNoDatabase
	}
	if block {
		// The bin comes first: a failure in between leaves a blocked picture without scores, never a flagged one in the game.
		if err := binFlagged(d, file, s); err != nil {
			return err
		}
	}
	return d.Update(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE media_files SET scan = ?, content = ? WHERE file = ?`, string(raw), content, file)
		return err
	})
}

// binFlagged is the removal of RecordImageScan.
func binFlagged(d *DB, file string, s ImageScan) error {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	SocialMu.Lock()
	defer SocialMu.Unlock()
	var row MediaFile
	var found bool
	if err := d.View(func(q Querier) (err error) {
		row, found, err = mediaRow(q, "file", file)
		return err
	}); err != nil || !found || row.Binned != "" {
		return err
	}
	target := "avatar:" + row.Owner
	if acc := AccountByAidLocked(row.Owner); acc != nil {
		target = playerTarget(accountRows[acc].id)
	}
	return removeMediaLocked(d, row, "image filter: "+s.Summary(), DeletedByFilter, DeletedByFilter, target)
}

// Summary is the flagged categories with their scores ("sexual 97 %, violence 41 %"), else the highest score.
func (s ImageScan) Summary() string {
	show := slices.Clone(s.Flagged)
	if len(show) == 0 && len(s.Scores) > 0 {
		show = []string{slices.MaxFunc(slices.Sorted(maps.Keys(s.Scores)), func(a, b string) int {
			if s.Scores[a] < s.Scores[b] {
				return -1
			}
			return 1
		})}
	}
	for i, c := range show {
		show[i] = fmt.Sprintf("%s %.0f %%", c, s.Scores[c]*100)
	}
	return strings.Join(show, ", ")
}

// AllowImage marks a picture that the filter put in the Recycle Bin as allowed, with its audit row: the same picture passes the
// filter from now on, so the player can post it again. It stays in the bin. ErrNoItem for any other picture.
func AllowImage(mediaID int64, reason, actor string) error {
	reason, err := cleanReason(reason)
	if err != nil {
		return err
	}
	d := attachedDB()
	if d == nil {
		return ErrNoDatabase
	}
	return d.Update(func(tx *sql.Tx) error {
		row, found, err := mediaRow(tx, "id", mediaID)
		if err != nil {
			return err
		}
		s, checked := row.ScanOf()
		if !found || row.BinnedBy != DeletedByFilter || !checked || s.Allowed != "" {
			return ErrNoItem
		}
		s.Allowed = actor
		raw, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE media_files SET scan = ? WHERE id = ?`, string(raw), row.ID); err != nil {
			return err
		}
		return auditTx(tx, actor, "allow-media", "avatar:"+row.Owner, map[string]any{"aid": row.Owner, "media": row.ID, "flagged": s.Flagged, "reason": reason})
	})
}
