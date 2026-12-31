package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"cherry/internal/assets"
	"cherry/internal/opdata"
)

// Operator documents (PLAN Roadmap 8, P3; slice 8.5). An operator data file is a document: its versions live in the
// documents table. A draft is stored and checked for JSON and the name only. Publishing checks the full validator
// (refused when it fails, always) and the documents linked to it (checkLinks), and makes one version the one a restart loads
// from the database; rollback re-publishes the version it replaced, with the same checks. Precedence at start (opdata):
// published database version, config file, embedded default.
// Publishing changes the running process only for a hot document (opdata.NewHot): it is swapped in once the transaction
// commits (opdata.Swap) and the result says it is live. Every other document applies at the next restart.

// MaxDocumentBytes caps one stored body. docKeep caps the drafts kept per name: a draft older than the newest docKeep versions
// goes. A version that is or was published is never removed, so every one can be published again. maxDocNote caps the note.
const (
	MaxDocumentBytes = 2 << 20
	docKeep          = 50
	maxDocNote       = 500
	applyMessage     = "applies at the next restart"
	liveMessage      = "is live now"
)

// swapMu keeps a publish or rollback and its hot swap together, so two of them on one document cannot leave the older
// body live.
var swapMu sync.Mutex

// Errors of the document functions. The staff API maps each to a status code with errors.Is.
var (
	ErrNoDatabase       = errors.New("no database attached")
	ErrNotDocument      = errors.New("not a document")
	ErrNoVersion        = errors.New("no such version")
	ErrInvalidDocument  = errors.New("document is invalid")
	ErrDocumentState    = errors.New("document state does not allow this")
	ErrDocumentTooLarge = errors.New("document is too large")
	ErrBadInput         = errors.New("bad input")
)

// DocVersion is one stored version of a document, without its body. State is "draft", "published" or "retired";
// Replaces is the version this one replaced when it was published (0 = none).
type DocVersion struct {
	Name      string `json:"name"`
	Version   int    `json:"version"`
	State     string `json:"state"`
	SHA256    string `json:"sha256"`
	Author    string `json:"author"`
	Note      string `json:"note"`
	Created   string `json:"created"`
	Published string `json:"published"`
	Replaces  int    `json:"replaces"`
}

// DocResult is the reply of Publish and Rollback. Publish: Version is the version published and Replaces the one it
// replaced. Rollback: Version is the version now published (0 = none) and Replaces the version rolled back from.
// ArtSkipped says the art checks did not run (no asset store in this process). Live says the change already runs (a hot
// document); otherwise it applies at the next restart.
type DocResult struct {
	Name       string `json:"name"`
	Version    int    `json:"version"`
	Replaces   int    `json:"replaces"`
	ArtSkipped bool   `json:"artSkipped"`
	Live       bool   `json:"live"`
	Message    string `json:"message"`
}

// DocLive is one document's state: what it runs on (opdata.Live), its published version in the database, and whether a
// restart would change what runs (Pending).
type DocLive struct {
	opdata.Status
	Published   int    `json:"published"`
	Pending     bool   `json:"pending"`
	Latest      int    `json:"latest"`
	Versions    int    `json:"versions"`
	Draft       int    `json:"draft"`                 // the newest draft when it is newer than the published version (0 = none)
	ArtChecks   bool   `json:"artChecks"`             // opdata.HasArtChecks: startup checks against the item archive
	Hot         bool   `json:"hot"`                   // opdata.IsHot: a publish or rollback is live at once
	PublishedAt string `json:"publishedAt,omitempty"` // when the published version was published (RFC 3339, UTC)
	PublishedBy string `json:"publishedBy,omitempty"` // the actor of the newest publish or rollback of the document
	Origin      string `json:"origin,omitempty"`      // the top-level "origin" and "note" of the body that runs
	Note        string `json:"note,omitempty"`
}

const docCols = "name, version, state, sha256, author, note, created, published, replaces"

// scanDoc reads a row of docCols, plus the body when body is not nil.
func scanDoc(sc interface{ Scan(...any) error }, body *string) (DocVersion, error) {
	var v DocVersion
	dest := []any{&v.Name, &v.Version, &v.State, &v.SHA256, &v.Author, &v.Note, &v.Created, &v.Published, &v.Replaces}
	if body != nil {
		dest = append(dest, body)
	}
	return v, sc.Scan(dest...)
}

// docRow reads one version and its body.
func docRow(q Querier, name string, version int) (DocVersion, string, error) {
	var body string
	v, err := scanDoc(q.QueryRow("SELECT "+docCols+", body FROM documents WHERE name = ? AND version = ?", name, version), &body)
	if errors.Is(err, sql.ErrNoRows) {
		return DocVersion{}, "", fmt.Errorf("%w: %s v%d", ErrNoVersion, name, version)
	}
	return v, body, err
}

// publishedRow reads the published version of name and its body; ok is false when none is published.
func publishedRow(q Querier, name string) (v DocVersion, body string, ok bool, err error) {
	v, err = scanDoc(q.QueryRow("SELECT "+docCols+", body FROM documents WHERE name = ? AND state = 'published'", name), &body)
	if errors.Is(err, sql.ErrNoRows) {
		return DocVersion{}, "", false, nil
	}
	return v, body, err == nil, err
}

// auditTx appends one audit row. The detail is small JSON (versions and hashes), never a body or a secret.
func auditTx(tx *sql.Tx, actor, action, target string, detail map[string]any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO audit (time, actor, action, target, detail) VALUES (?, ?, ?, ?, ?)", dbNow(), actor, action, target, string(b))
	return err
}

func docDB() (*DB, error) {
	d := database.Load()
	if d == nil {
		return nil, ErrNoDatabase
	}
	return d, nil
}

func checkDocName(name string) error {
	if !opdata.Known(name) {
		return fmt.Errorf("%w: %s (configuration switch files are not stored)", ErrNotDocument, name)
	}
	return nil
}

// validateBody runs the document's validator on body: the checks a startup load runs. artSkipped reports that the
// document has art checks and this process has no asset store to run them against (they skip themselves).
func validateBody(name string, body []byte) (artSkipped bool, err error) {
	if err := opdata.Validate(name, body); err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	return opdata.HasArtChecks(name) && assets.Archive == nil, nil
}

// checkLinks refuses body as the published version of document name (nil = none published any more) when a linked document
// does not fit it. Every document counts as the next start loads it: its published version, else its config file or default.
func checkLinks(q Querier, name string, body []byte) error {
	next := map[string][]byte{name: body}
	for _, other := range opdata.Linked(name) {
		_, b, ok, err := publishedRow(q, other)
		if err != nil {
			return err
		}
		if ok {
			next[other] = []byte(b)
		}
	}
	if err := opdata.CheckLinks(name, next); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidDocument, err)
	}
	return nil
}

// SaveDraft stores body as the next draft version of document name. The body must be JSON; the full validator runs when
// the version is published, so a draft may hold work in progress. Drafts older than the newest docKeep versions go; a version
// that is or was published stays. The audit row records the version and the hash, never the body.
func SaveDraft(name string, body []byte, actor, note string) (DocVersion, error) {
	d, err := docDB()
	if err != nil {
		return DocVersion{}, err
	}
	if err := checkDocName(name); err != nil {
		return DocVersion{}, err
	}
	if err := checkDocInput(body, note); err != nil {
		return DocVersion{}, err
	}
	hash := docHash(body)
	var v DocVersion
	err = d.Update(func(tx *sql.Tx) error {
		next, err := nextDocVersionTx(tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO documents (name, version, state, body, sha256, author, note, created) VALUES (?, ?, 'draft', ?, ?, ?, ?, ?)",
			name, next, string(body), hash, actor, note, dbNow()); err != nil {
			return err
		}
		if err := pruneDocsTx(tx, name); err != nil {
			return err
		}
		if err := auditTx(tx, actor, "draft", name, map[string]any{"version": next, "sha256": hash}); err != nil {
			return err
		}
		row, _, err := docRow(tx, name, next)
		v = row
		return err
	})
	return v, err
}

// checkDocInput is what a stored body and its note must pass before any transaction: the size cap, JSON and the note cap.
func checkDocInput(body []byte, note string) error {
	if len(body) > MaxDocumentBytes {
		return fmt.Errorf("%w: the cap is %d bytes", ErrDocumentTooLarge, MaxDocumentBytes)
	}
	if !json.Valid(body) {
		return fmt.Errorf("%w: the body is not JSON", ErrBadInput)
	}
	if len(note) > maxDocNote {
		return fmt.Errorf("%w: the note is longer than %d bytes", ErrBadInput, maxDocNote)
	}
	return nil
}

// docHash is the SHA-256 of a stored body, in hex.
func docHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// nextDocVersionTx is the number the next stored version of name takes.
func nextDocVersionTx(tx *sql.Tx, name string) (int, error) {
	var next int
	err := tx.QueryRow("SELECT COALESCE(MAX(version), 0) + 1 FROM documents WHERE name = ?", name).Scan(&next)
	return next, err
}

// retireDocTx moves version of name out of the published state (a publish or a rollback replaces it).
func retireDocTx(tx *sql.Tx, name string, version int) error {
	_, err := tx.Exec("UPDATE documents SET state = 'retired' WHERE name = ? AND version = ?", name, version)
	return err
}

// pruneDocsTx removes the drafts of name that are older than its newest docKeep versions.
func pruneDocsTx(tx *sql.Tx, name string) error {
	_, err := tx.Exec(`DELETE FROM documents WHERE name = ? AND state = 'draft'
		AND version NOT IN (SELECT version FROM documents WHERE name = ? ORDER BY version DESC LIMIT ?)`, name, name, docKeep)
	return err
}

// DiscardDraft deletes version of document name when it is a draft: the row and its body are gone for good. A published or
// retired version is refused (ErrDocumentState) and its row kept; a missing one is ErrNoVersion. The row and the audit row
// are written in one transaction, so a refused call writes nothing.
func DiscardDraft(name string, version int, actor string) error {
	d, err := docDB()
	if err != nil {
		return err
	}
	if err := checkDocName(name); err != nil {
		return err
	}
	return d.Update(func(tx *sql.Tx) error {
		v, _, err := docRow(tx, name, version)
		if err != nil {
			return err
		}
		if v.State != "draft" {
			return fmt.Errorf("%w: %s v%d is %s, only a draft can be discarded", ErrDocumentState, name, version, v.State)
		}
		if _, err := tx.Exec("DELETE FROM documents WHERE name = ? AND version = ? AND state = 'draft'", name, version); err != nil {
			return err
		}
		return auditTx(tx, actor, "doc-discard", name, map[string]any{"version": version})
	})
}

// Validate runs the document's validator on a stored version and changes nothing.
func Validate(name string, version int) (artSkipped bool, err error) {
	d, err := docDB()
	if err != nil {
		return false, err
	}
	if err := checkDocName(name); err != nil {
		return false, err
	}
	var body string
	if err := d.View(func(q Querier) error {
		var err error
		_, body, err = docRow(q, name, version)
		return err
	}); err != nil {
		return false, err
	}
	if artSkipped, err = validateBody(name, []byte(body)); err != nil {
		return false, err
	}
	return artSkipped, d.View(func(q Querier) error { return checkLinks(q, name, []byte(body)) })
}

// Publish makes version the published one: the version a restart loads from the database. A version that fails the
// validator is refused. In one transaction the previous published version is retired, this one is published (it
// remembers the version it replaced, which Rollback returns to) and the audit row is written. Nothing running changes.
func Publish(name string, version int, actor string) (DocResult, error) {
	d, err := docDB()
	if err != nil {
		return DocResult{}, err
	}
	if err := checkDocName(name); err != nil {
		return DocResult{}, err
	}
	var body string
	if err := d.View(func(q Querier) error {
		var err error
		_, body, err = docRow(q, name, version)
		return err
	}); err != nil {
		return DocResult{}, err
	}
	artSkipped, err := validateBody(name, []byte(body))
	if err != nil {
		return DocResult{}, err
	}
	swapMu.Lock()
	defer swapMu.Unlock()
	var res DocResult
	err = d.Update(func(tx *sql.Tx) error {
		cur, _, ok, err := publishedRow(tx, name)
		if err != nil {
			return err
		}
		if ok && cur.Version == version {
			return fmt.Errorf("%w: %s v%d is already published", ErrDocumentState, name, version)
		}
		if err := checkLinks(tx, name, []byte(body)); err != nil {
			return err
		}
		replaces := 0
		if ok {
			replaces = cur.Version
			if err := retireDocTx(tx, name, replaces); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE documents SET state = 'published', published = ?, replaces = ? WHERE name = ? AND version = ?",
			dbNow(), replaces, name, version); err != nil {
			return err
		}
		res = DocResult{Name: name, Version: version, Replaces: replaces, ArtSkipped: artSkipped, Message: applyMessage}
		return auditTx(tx, actor, "publish", name, map[string]any{"version": version, "replaces": replaces, "artSkipped": artSkipped})
	})
	if err != nil {
		return res, err
	}
	return swapLive(res, []byte(body))
}

// PublishDocument stores body as a new version of document name and publishes it in one step: the body must pass the full
// validator (refused otherwise, nothing written). base is the published version the caller started from (0 = none): when
// another version is published by now the call is refused with ErrDocumentState, so a page loaded before a change never
// overwrites it. In one transaction the previous published version is retired, the new one is published and remembers the
// version it replaced (Rollback returns to it), older versions are pruned as SaveDraft does and the audit row ("publish",
// with the note) is written. A hot document is live at once (swapLive), otherwise the result says it applies at the restart.
func PublishDocument(name string, body []byte, actor, note string, base int) (DocResult, error) {
	d, err := docDB()
	if err != nil {
		return DocResult{}, err
	}
	if err := checkDocName(name); err != nil {
		return DocResult{}, err
	}
	if err := checkDocInput(body, note); err != nil {
		return DocResult{}, err
	}
	artSkipped, err := validateBody(name, body)
	if err != nil {
		return DocResult{}, err
	}
	hash := docHash(body)
	swapMu.Lock()
	defer swapMu.Unlock()
	var res DocResult
	err = d.Update(func(tx *sql.Tx) error {
		cur, _, ok, err := publishedRow(tx, name)
		if err != nil {
			return err
		}
		current := 0
		if ok {
			current = cur.Version
		}
		if current != base {
			return fmt.Errorf("%w: %s changed since this page was loaded; reload and try again", ErrDocumentState, name)
		}
		if err := checkLinks(tx, name, body); err != nil {
			return err
		}
		next, err := nextDocVersionTx(tx, name)
		if err != nil {
			return err
		}
		if ok {
			if err := retireDocTx(tx, name, current); err != nil {
				return err
			}
		}
		now := dbNow()
		if _, err := tx.Exec("INSERT INTO documents (name, version, state, body, sha256, author, note, created, published, replaces) VALUES (?, ?, 'published', ?, ?, ?, ?, ?, ?, ?)",
			name, next, string(body), hash, actor, note, now, now, current); err != nil {
			return err
		}
		if err := pruneDocsTx(tx, name); err != nil {
			return err
		}
		res = DocResult{Name: name, Version: next, Replaces: current, ArtSkipped: artSkipped, Message: applyMessage}
		detail := map[string]any{"version": next, "replaces": current, "artSkipped": artSkipped, "sha256": hash}
		if note != "" {
			detail["note"] = note
		}
		return auditTx(tx, actor, "publish", name, detail)
	})
	if err != nil {
		return res, err
	}
	return swapLive(res, body)
}

// swapLive makes a committed publish or rollback live when the document is hot (raw nil = nothing published now). The
// body passed validation before the commit, so a refusal here is unexpected: the result then keeps "applies at the next
// restart" and the error is returned with it.
func swapLive(res DocResult, raw []byte) (DocResult, error) {
	hot, err := opdata.Swap(res.Name, res.Version, raw)
	if hot && err == nil {
		res.Live, res.Message = true, liveMessage
	}
	if err != nil {
		err = fmt.Errorf("%s was saved but could not be made live, it applies at the next restart: %w", res.Name, err)
	}
	return res, err
}

// Rollback re-publishes the version the published one replaced, or un-publishes the document when it replaced none (the
// config file or the embedded default applies at the next start). The version to return to is validated first and
// refused if it fails now. One transaction retires the current version, publishes the target and writes the audit row.
func Rollback(name, actor string) (DocResult, error) {
	d, err := docDB()
	if err != nil {
		return DocResult{}, err
	}
	if err := checkDocName(name); err != nil {
		return DocResult{}, err
	}
	var cur DocVersion
	var target string
	if err := d.View(func(q Querier) error {
		c, _, ok, err := publishedRow(q, name)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: %s has no published version", ErrDocumentState, name)
		}
		cur = c
		if c.Replaces == 0 {
			return nil
		}
		_, target, err = docRow(q, name, c.Replaces)
		if errors.Is(err, ErrNoVersion) {
			return fmt.Errorf("%w: v%d, which v%d replaced, is no longer kept", ErrDocumentState, c.Replaces, c.Version)
		}
		return err
	}); err != nil {
		return DocResult{}, err
	}
	var artSkipped bool
	if cur.Replaces != 0 {
		if artSkipped, err = validateBody(name, []byte(target)); err != nil {
			return DocResult{}, err
		}
	}
	var raw []byte // nil: nothing published any more
	if cur.Replaces != 0 {
		raw = []byte(target)
	}
	swapMu.Lock()
	defer swapMu.Unlock()
	var res DocResult
	err = d.Update(func(tx *sql.Tx) error {
		now, _, ok, err := publishedRow(tx, name)
		if err != nil {
			return err
		}
		if !ok || now.Version != cur.Version {
			return fmt.Errorf("%w: %s changed while rolling back, try again", ErrDocumentState, name)
		}
		if err := checkLinks(tx, name, raw); err != nil {
			return err
		}
		if err := retireDocTx(tx, name, cur.Version); err != nil {
			return err
		}
		if cur.Replaces != 0 {
			if _, err := tx.Exec("UPDATE documents SET state = 'published', published = ? WHERE name = ? AND version = ?",
				dbNow(), name, cur.Replaces); err != nil {
				return err
			}
		}
		res = DocResult{Name: name, Version: cur.Replaces, Replaces: cur.Version, ArtSkipped: artSkipped, Message: applyMessage}
		return auditTx(tx, actor, "rollback", name, map[string]any{"from": cur.Version, "to": cur.Replaces, "artSkipped": artSkipped})
	})
	if err != nil {
		return res, err
	}
	return swapLive(res, raw)
}

// History lists the stored versions of document name, newest first, without bodies.
func History(name string) ([]DocVersion, error) {
	d, err := docDB()
	if err != nil {
		return nil, err
	}
	if err := checkDocName(name); err != nil {
		return nil, err
	}
	out := []DocVersion{} // an empty history is [] in the JSON, not null
	err = d.View(func(q Querier) error {
		rows, err := q.Query("SELECT "+docCols+" FROM documents WHERE name = ? ORDER BY version DESC", name)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v, err := scanDoc(rows, nil)
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, err
}

// Get returns one stored version of document name and its body (the JSON as submitted).
func Get(name string, version int) (DocVersion, []byte, error) {
	d, err := docDB()
	if err != nil {
		return DocVersion{}, nil, err
	}
	if err := checkDocName(name); err != nil {
		return DocVersion{}, nil, err
	}
	var v DocVersion
	var body string
	err = d.View(func(q Querier) error {
		var err error
		v, body, err = docRow(q, name, version)
		return err
	})
	return v, []byte(body), err
}

// Live reports every document: what it runs on now, the database's published version and whether a restart would change
// what runs. Documents are listed in name order, then rejected names the build does not know. The body a document runs on
// (the published version, else the embedded default) gives Origin and Note.
func Live() ([]DocLive, error) {
	type tally struct{ published, latest, versions, draft int }
	type published struct{ at, by, body string }
	tallies := map[string]*tally{}
	pubs := map[string]published{}
	if d := database.Load(); d != nil {
		err := d.View(func(q Querier) error {
			rows, err := q.Query("SELECT name, version, state FROM documents")
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var name, state string
				var version int
				if err := rows.Scan(&name, &version, &state); err != nil {
					return err
				}
				t := tallies[name]
				if t == nil {
					t = &tally{}
					tallies[name] = t
				}
				t.versions++
				t.latest = max(t.latest, version)
				switch state {
				case "published":
					t.published = version
				case "draft":
					t.draft = max(t.draft, version)
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
			prows, err := q.Query("SELECT name, published, body FROM documents WHERE state = 'published'")
			if err != nil {
				return err
			}
			defer prows.Close()
			for prows.Next() {
				var name string
				var p published
				if err := prows.Scan(&name, &p.at, &p.body); err != nil {
					return err
				}
				pubs[name] = p
			}
			if err := prows.Err(); err != nil {
				return err
			}
			for name, p := range pubs {
				// The newest publish or rollback names who made the published version live. Audit targets are exact names.
				err := q.QueryRow("SELECT actor FROM audit WHERE target = ? AND action IN ('publish', 'rollback') ORDER BY id DESC LIMIT 1", name).Scan(&p.by)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				pubs[name] = p
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	var out []DocLive
	for _, st := range opdata.Live() {
		l := DocLive{Status: st, ArtChecks: opdata.HasArtChecks(st.Name), Hot: opdata.IsHot(st.Name)}
		body, _ := opdata.Embedded(st.Name)
		if p, ok := pubs[st.Name]; ok {
			body = []byte(p.body)
			l.PublishedAt, l.PublishedBy = p.at, p.by
		}
		var head struct {
			Origin string `json:"origin"`
			Note   string `json:"note"`
		}
		_ = json.Unmarshal(body, &head) // a body without the keys (or not an object) has neither
		l.Origin, l.Note = head.Origin, head.Note
		if t := tallies[st.Name]; t != nil {
			l.Published, l.Latest, l.Versions = t.published, t.latest, t.versions
			if t.draft > l.Published {
				l.Draft = t.draft
			}
		}
		// A rejected published version stays rejected until its document is published again: a restart cannot load it.
		rejectedNow := st.Rejected != nil && st.Rejected.Version == l.Published
		l.Pending = !rejectedNow && l.Published != st.Version
		out = append(out, l)
	}
	return out, nil
}

// OfferPublishedDocuments hands every published version of the attached database to opdata. The startup load then uses
// it, per document, before the config file and the embedded default (opdata.File.Load). Without a database nothing is
// offered and every document loads as before.
func OfferPublishedDocuments() error {
	d := database.Load()
	if d == nil {
		return nil
	}
	type published struct {
		name    string
		version int
		body    string
	}
	var rows []published
	err := d.View(func(q Querier) error {
		rs, err := q.Query("SELECT name, version, body FROM documents WHERE state = 'published' ORDER BY name")
		if err != nil {
			return err
		}
		defer rs.Close()
		for rs.Next() {
			var p published
			if err := rs.Scan(&p.name, &p.version, &p.body); err != nil {
				return err
			}
			rows = append(rows, p)
		}
		return rs.Err()
	})
	if err != nil {
		return err
	}
	for _, p := range rows {
		opdata.Offer(p.name, p.version, []byte(p.body))
	}
	return nil
}
