package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Document review (staff panel, 2026-12-01): a moderator's draft goes live only when the owner publishes it. A request is
// one entry of the meta table (no schema change), in submit order. The pending list is read through the version rows, so
// a version that is published, retired or discarded is no longer pending. Publishing a pending version is the approval:
// Publish is unchanged. RejectDocReview drops the entry and the draft stays. DiscardDraft drops the entry in its own
// transaction, so the number the next draft takes (the newest number is reused) cannot inherit the old request.

const (
	docReviewKey = "docs.reviews"
	docReviewMax = 200 // pending requests kept
)

// DocReview is one draft that waits for the owner's review: the document, the version, who asked and when (RFC 3339, UTC).
type DocReview struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
	By      string `json:"by"`
	At      string `json:"at"`
}

// docReviewsOf reads every stored entry, pending or not.
func docReviewsOf(q Querier) ([]DocReview, error) {
	v, err := metaValue(q, docReviewKey)
	if err != nil || v == "" {
		return nil, err
	}
	var list []DocReview
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		return nil, err
	}
	return list, nil
}

// writeDocReviewsTx stores the entries; an empty list is [].
func writeDocReviewsTx(tx *sql.Tx, list []DocReview) error {
	if list == nil {
		list = []DocReview{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return setMetaTx(tx, docReviewKey, string(b))
}

// versionStateOf reads the state of one stored version; ErrNoVersion when it is gone.
func versionStateOf(q Querier, name string, version int) (string, error) {
	var state string
	err := q.QueryRow("SELECT state FROM documents WHERE name = ? AND version = ?", name, version).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s v%d", ErrNoVersion, name, version)
	}
	return state, err
}

// pendingReviewsTx is the entries whose version is still a draft, in submit order.
func pendingReviewsTx(q Querier) ([]DocReview, error) {
	list, err := docReviewsOf(q)
	if err != nil {
		return nil, err
	}
	out := make([]DocReview, 0, len(list))
	for _, e := range list {
		state, err := versionStateOf(q, e.Name, e.Version)
		if errors.Is(err, ErrNoVersion) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if state == "draft" {
			out = append(out, e)
		}
	}
	return out, nil
}

// DocReviews lists the drafts that wait for the owner's review, in submit order. A version that is published, retired,
// discarded or pruned is not listed. It reads only; ErrNoDatabase without a database.
func DocReviews() ([]DocReview, error) {
	d, err := docDB()
	if err != nil {
		return nil, err
	}
	var out []DocReview
	err = d.View(func(q Querier) error {
		var err error
		out, err = pendingReviewsTx(q)
		return err
	})
	return out, err
}

// RequestDocReview asks the owner to review draft version of document name for actor. The version must be a draft and pass
// the validator (ErrInvalidDocument otherwise, nothing written). It is refused with ErrDocumentState when it already waits
// or when docReviewMax drafts already wait. The entry and its audit row are written in one transaction.
func RequestDocReview(name string, version int, actor string) error {
	d, err := docDB()
	if err != nil {
		return err
	}
	if err := checkDocName(name); err != nil {
		return err
	}
	var v DocVersion
	var body string
	if err := d.View(func(q Querier) error {
		var err error
		v, body, err = docRow(q, name, version)
		return err
	}); err != nil {
		return err
	}
	if v.State != "draft" {
		return fmt.Errorf("%w: %s v%d is %s, only a draft goes to review", ErrDocumentState, name, version, v.State)
	}
	if _, err := validateBody(name, []byte(body)); err != nil {
		return err
	}
	return d.Update(func(tx *sql.Tx) error {
		state, err := versionStateOf(tx, name, version)
		if err != nil {
			return err
		}
		if state != "draft" {
			return fmt.Errorf("%w: %s v%d is %s, only a draft goes to review", ErrDocumentState, name, version, state)
		}
		list, err := pendingReviewsTx(tx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(list, func(e DocReview) bool { return e.Name == name && e.Version == version }) {
			return fmt.Errorf("%w: %s v%d already waits for review", ErrDocumentState, name, version)
		}
		if len(list) >= docReviewMax {
			return fmt.Errorf("%w: at most %d drafts wait for review", ErrDocumentState, docReviewMax)
		}
		list = append(list, DocReview{Name: name, Version: version, By: actor, At: dbNow()})
		if err := writeDocReviewsTx(tx, list); err != nil {
			return err
		}
		return auditTx(tx, actor, "doc-review", name, map[string]any{"version": version})
	})
}

// RejectDocReview drops the request for draft version of document name; the draft stays, and its author may send it again.
// ErrNoVersion when the version does not wait for review. The entry and the audit row are one transaction.
func RejectDocReview(name string, version int, actor string) error {
	d, err := docDB()
	if err != nil {
		return err
	}
	if err := checkDocName(name); err != nil {
		return err
	}
	return d.Update(func(tx *sql.Tx) error {
		list, err := pendingReviewsTx(tx)
		if err != nil {
			return err
		}
		rest := make([]DocReview, 0, len(list))
		found := false
		for _, e := range list {
			if e.Name == name && e.Version == version {
				found = true
				continue
			}
			rest = append(rest, e)
		}
		if !found {
			return fmt.Errorf("%w: %s v%d does not wait for review", ErrNoVersion, name, version)
		}
		if err := writeDocReviewsTx(tx, rest); err != nil {
			return err
		}
		return auditTx(tx, actor, "doc-review-reject", name, map[string]any{"version": version})
	})
}

// forgetDocReviewTx drops the entry of version of document name, if there is one, with no audit row of its own.
// DiscardDraft calls it in its transaction: a later draft may take the same number, and it must not inherit the request.
func forgetDocReviewTx(tx *sql.Tx, name string, version int) error {
	list, err := docReviewsOf(tx)
	if err != nil {
		return err
	}
	n := len(list)
	rest := slices.DeleteFunc(list, func(e DocReview) bool { return e.Name == name && e.Version == version })
	if len(rest) == n {
		return nil
	}
	return writeDocReviewsTx(tx, rest)
}
