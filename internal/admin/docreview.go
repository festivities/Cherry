package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"cherry/internal/store"
)

// Document review (2026-12-01): a moderator's draft goes live only when the owner publishes it. The moderator sends the draft
// (POST …/submit); the owner publishes it (the approval, in pages.go) or rejects the request (POST …/reject). The owner's
// sidebar counts the requests waiting.

// pendingReviews is the drafts waiting for the owner's review. Without a database nothing waits.
func pendingReviews() ([]store.DocReview, error) {
	list, err := store.DocReviews()
	if errors.Is(err, store.ErrNoDatabase) {
		return nil, nil
	}
	return list, err
}

// reviewsByName groups the waiting reviews by document name, in their order.
func reviewsByName(reviews []store.DocReview) map[string][]store.DocReview {
	out := map[string][]store.DocReview{}
	for _, r := range reviews {
		out[r.Name] = append(out[r.Name], r)
	}
	return out
}

// waitingVersions is the set of versions of document name that wait for review.
func waitingVersions(reviews []store.DocReview, name string) map[int]bool {
	out := map[int]bool{}
	for _, r := range reviews {
		if r.Name == name {
			out[r.Version] = true
		}
	}
	return out
}

// docsBadge labels the Documents entry of the owner's sidebar with the drafts waiting for review. A count that cannot be read
// leaves the label bare.
func docsBadge(groups []navGroup) {
	reviews, err := pendingReviews()
	if err != nil || len(reviews) == 0 {
		return
	}
	for i := range groups {
		for j := range groups[i].Links {
			if groups[i].Links[j].Href == "/docs" {
				groups[i].Links[j].Label = fmt.Sprintf("Documents (%d)", len(reviews))
			}
		}
	}
}

// versionReview fills what a version page shows of the review: the request waiting on the version, and whether the session may
// discard it (the owner may discard any draft, anyone else only their own).
func (s *Server) versionReview(v *view, sess session, dv store.DocVersion) error {
	reviews, err := pendingReviews()
	if err != nil {
		return err
	}
	for i := range reviews {
		if reviews[i].Name == dv.Name && reviews[i].Version == dv.Version {
			v.Review = &reviews[i]
		}
	}
	v.CanDiscard = s.isOwner(sess) || dv.Author == sess.identity
	return nil
}

// handleDocSubmit: POST /docs/{name}/{version}/submit sends a draft to the owner for review. The game does not change.
func (s *Server) handleDocSubmit(w http.ResponseWriter, r *http.Request, sess session) {
	name, ver, ok := s.docArgs(w, r)
	if !ok {
		return
	}
	if err := store.RequestDocReview(name, ver, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, fmt.Sprintf("/docs/%s/%d?notice=review-requested", url.PathEscape(name), ver))
}

// handleDocReject: POST /docs/{name}/{version}/reject (owner) drops the review request. The draft stays.
func (s *Server) handleDocReject(w http.ResponseWriter, r *http.Request, sess session) {
	name, ver, ok := s.docArgs(w, r)
	if !ok {
		return
	}
	if err := store.RejectDocReview(name, ver, sess.identity); err != nil {
		s.storeError(w, err)
		return
	}
	redirect(w, http.StatusSeeOther, fmt.Sprintf("/docs/%s/%d?notice=review-rejected", url.PathEscape(name), ver))
}
