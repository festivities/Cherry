package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cherry/internal/store"
	"cherry/internal/web"
)

// The image filter's settings (owner only; store/imagefilter.go, web/imagefilter.go): one form for everything, a second one for the
// OpenAI key, which is written to its file and never shown, and a test of the connection.

// filterRule is one category of the form.
type filterRule struct {
	Category, Label string
	On              bool
	Percent         string // "" = OpenAI's verdict
}

// filterPage is the image filter's part of the Settings page.
type filterPage struct {
	store.ImageFilter
	RuleRows  []filterRule
	KeySet    bool
	NoticeMax int
	Waiting   int // pictures without a result
	Status    web.FilterStatus
	LastAt    string
	ErrorAt   string
	Took      string
}

// filterLabels explain the categories.
var filterLabels = map[string]string{
	"sexual":                 "Sexual content",
	"violence":               "Violence",
	"violence/graphic":       "Graphic violence (gore)",
	"self-harm":              "Self-harm",
	"self-harm/intent":       "Self-harm: intent",
	"self-harm/instructions": "Self-harm: instructions",
}

// filterPageOf reads the settings and the state of the filter.
func filterPageOf() (filterPage, error) {
	f, err := store.ImageFilterSettings()
	if err != nil {
		return filterPage{}, err
	}
	p := filterPage{ImageFilter: f, KeySet: web.ImageFilterKeySet(), NoticeMax: store.FilterNoticeMax, Status: web.ImageFilterStatus()}
	if p.Waiting, err = store.CountUnchecked(f); err != nil {
		return p, err
	}
	for _, c := range store.FilterCategories {
		n, on := f.Rules[c]
		r := filterRule{Category: c, Label: filterLabels[c], On: on}
		if n > 0 {
			r.Percent = strconv.Itoa(n)
		}
		p.RuleRows = append(p.RuleRows, r)
	}
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return unixMsDate(t.UnixMilli())
	}
	p.LastAt, p.ErrorAt, p.Took = stamp(p.Status.LastAt), stamp(p.Status.ErrorAt), seconds(p.Status.LastTook)
	return p, nil
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.1f s", d.Seconds()) }

// handleFilter: POST /settings/image-filter (privileged, owner). Form: mode, on (the categories that count), percent-<category>
// (empty = OpenAI's verdict), unchecked (later or refuse), wait, rate, older, notice.
func (s *Server) handleFilter(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.settingsOwner(w, sess) {
		return
	}
	number := func(name string) int {
		n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue(name)))
		if err != nil {
			return -1 // out of every range: the store says which one
		}
		return n
	}
	f := store.ImageFilter{
		Mode: r.PostFormValue("mode"), Rules: map[string]int{}, RefuseUnchecked: r.PostFormValue("unchecked") == "refuse",
		WaitSeconds: number("wait"), PerMinute: number("rate"), Older: r.PostFormValue("older") == "1", Notice: r.PostFormValue("notice"),
	}
	for _, c := range r.PostForm["on"] {
		f.Rules[c] = 0
		if strings.TrimSpace(r.PostFormValue("percent-"+c)) != "" {
			if f.Rules[c] = number("percent-" + c); f.Rules[c] == 0 {
				f.Rules[c] = -1 // 0 percent would flag every picture; it is not "OpenAI's verdict" either
			}
		}
	}
	if f.Mode != store.FilterOff && !web.ImageFilterKeySet() {
		s.fail(w, http.StatusBadRequest, "Save an OpenAI key first. Without one no picture can be checked.")
		return
	}
	if err := store.SetImageFilter(f, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, "/settings?notice=image-filter-saved#image-filter")
}

// handleFilterKey: POST /settings/image-filter/key (privileged, owner). Form: key. The key is tested at once; the audit row says
// only that it changed.
func (s *Server) handleFilterKey(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.settingsOwner(w, sess) {
		return
	}
	if err := web.SetImageFilterKey(r.PostFormValue("key")); err != nil {
		s.storeError(w, err)
		return
	}
	if err := store.AuditNote(sess.identity, "image-filter-key", "settings"); err != nil {
		s.storeError(w, err)
		return
	}
	s.filterTest(w, r, sess, "The key is saved. ")
}

// handleFilterTest: POST /settings/image-filter/test (privileged, owner) sends a plain test picture to OpenAI.
func (s *Server) handleFilterTest(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.settingsOwner(w, sess) {
		return
	}
	s.filterTest(w, r, sess, "")
}

// filterTest runs the test and shows its result.
func (s *Server) filterTest(w http.ResponseWriter, r *http.Request, sess session, prefix string) {
	took, err := web.TestImageFilter(r.Context())
	v := s.base(r, sess, "Image filter test")
	v.Crumbs = []link{{Href: "/settings#image-filter", Label: "Settings"}, {Label: "Image filter test"}}
	if err != nil {
		v.Notice = prefix + "The test failed: " + err.Error() + "."
	} else {
		v.Notice = prefix + "The test worked: OpenAI answered in " + seconds(took) + "."
	}
	s.render(w, http.StatusOK, "result", v)
}

// handlePhotoAllow: POST /bin/photos/{id}/allow (privileged). Form: reason. The image filter lets the same picture pass from now on.
func (s *Server) handlePhotoAllow(w http.ResponseWriter, r *http.Request, sess session) {
	mid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || mid < 1 {
		s.fail(w, http.StatusBadRequest, "The picture number is not valid.")
		return
	}
	if err := store.AllowImage(mid, r.PostFormValue("reason"), sess.identity); errors.Is(err, store.ErrNoItem) {
		s.fail(w, http.StatusNotFound, "The image filter did not block this picture, or it is allowed already.")
		return
	} else if err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, backTo(r, "/bin/photos", "picture-allowed"))
}

// scanLabel is the filter's result as the photo cards show it; "" for a picture the filter does not check.
func scanLabel(m store.MediaFile) (text string, flagged bool) {
	s, checked := m.ScanOf()
	switch {
	case !checked && m.Kind != store.MediaDiary:
		return "", false
	case !checked:
		return "not checked", false
	case s.Error != "":
		return "could not be checked", false
	case s.Allowed != "":
		return "allowed by staff (" + s.Summary() + ")", false
	case len(s.Flagged) > 0:
		return "flagged: " + s.Summary(), true
	}
	return "clean (highest: " + s.Summary() + ")", false
}
