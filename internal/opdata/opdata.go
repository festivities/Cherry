// Package opdata loads Cherry's operator-editable data files (the values Cherry invents, see AGENTS.md
// "Operator-editable fabricated content"). Each file is a document with three sources, in precedence order: a
// published version in the database (offered at start by store.OfferPublishedDocuments), an operator file with the
// same name in the config folder of the data directory (%LOCALAPPDATA%\Cherry\config by default), and the embedded
// default from data/. Files decode strictly (unknown keys are an error) and are validated at startup. A bad config
// file stops Cherry before its listeners open, naming the file and the entry. A published database version that
// fails its checks falls back to the next source for that one document, and is listed as rejected (Live). So does one
// beside which another document cannot load. links.go holds the documents that must agree when one is published.
// documents.go holds the registry the database and the staff API use.
package opdata

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"

	"cherry/internal/config"
)

// Dir is the operator config directory: config under the state directory ("" when that is unknown).
func Dir() string {
	if dir, err := config.DataDir(); err == nil {
		return filepath.Join(dir, "config")
	}
	return ""
}

// Decode strictly decodes one JSON document (unknown keys and trailing data are errors) and runs
// check, which validates the value and may derive runtime fields from it.
func Decode[T any](raw []byte, check func(*T) error) (*T, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var v T
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON document")
	}
	if check != nil {
		if err := check(&v); err != nil {
			return nil, err
		}
	}
	return &v, nil
}

// File is one operator data file of type T.
type File[T any] struct {
	name     string
	embedded []byte
	check    func(*T) error // structural checks (pure); also derives runtime fields
	verify   func(*T) error // startup checks against the item archive (nil = none)
	def      *T
	active   atomic.Pointer[T]
}

// New declares an operator document named name: the file name in the config dir, in data/ and in the database. The
// embedded default is decoded and checked here, so a broken default panics at start (a build error, not a request-time
// failure). verify runs at Load, LoadFrom and Validate. A name declared twice panics.
func New[T any](name string, embedded []byte, check, verify func(*T) error) *File[T] {
	return newDocument(name, embedded, check, verify, false)
}

// NewHot is New for a document whose readers call Get on every use and that has no derived cache outside its own value:
// a publish or rollback makes it live at once (Swap) instead of at the next restart (PLAN P3, hot swap per document).
func NewHot[T any](name string, embedded []byte, check, verify func(*T) error) *File[T] {
	return newDocument(name, embedded, check, verify, true)
}

func newDocument[T any](name string, embedded []byte, check, verify func(*T) error, hot bool) *File[T] {
	f := newFile(name, embedded, check, verify)
	register(&document{name: name, embedded: embedded, hasArt: verify != nil, hot: hot, validate: f.validate, apply: f.apply, fallback: f.loadFallback})
	return f
}

// FullDrafts makes the staff UI start a draft of this document from its decoded value encoded again, so every key the
// type writes is in the form, an omitted optional key with its default. Keys then follow the type's order. A body that
// does not decode is shown as stored. It returns f, for use at the declaration.
func (f *File[T]) FullDrafts() *File[T] {
	mu.Lock()
	defer mu.Unlock()
	documents[f.name].draft = func(raw []byte) []byte {
		v, err := Decode[T](raw, nil)
		if err != nil {
			return raw
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false) // an https URL keeps its & as typed
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			return raw
		}
		return b.Bytes()
	}
	return f
}

// NewSwitch declares a configuration switch (streaming.json, itemconv.json): the same file and config-dir override as
// New, but not a document, so the database never stores it.
func NewSwitch[T any](name string, embedded []byte) *File[T] {
	return newFile[T](name, embedded, nil, nil)
}

func newFile[T any](name string, embedded []byte, check, verify func(*T) error) *File[T] {
	def, err := Decode(embedded, check)
	if err != nil {
		panic("embedded data/" + name + ": " + err.Error())
	}
	return &File[T]{name: name, embedded: embedded, check: check, verify: verify, def: def}
}

// Get returns the file in use: the loaded operator file, or the embedded default.
func (f *File[T]) Get() *T {
	if v := f.active.Load(); v != nil {
		return v
	}
	return f.def
}

// parse decodes raw and runs every check, the art checks included. It changes nothing.
func (f *File[T]) parse(raw []byte) (*T, error) {
	v, err := Decode(raw, f.check)
	if err == nil && f.verify != nil {
		err = f.verify(v)
	}
	return v, err
}

// validate is parse for the registry: every check of raw, nothing made live.
func (f *File[T]) validate(raw []byte) error {
	_, err := f.parse(raw)
	return err
}

// apply makes raw the file in use, taken from u. where names the source in errors and in the log. A refused raw leaves
// the active value unchanged.
func (f *File[T]) apply(raw []byte, where string, u use) error {
	v, err := f.parse(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	f.active.Store(v)
	setUse(f.name, u)
	log.Printf("cherry: %s loaded from %s", f.name, where)
	return nil
}

// Load is the startup load. A published database version offered for the document (Offer) is used when it passes its
// checks. Otherwise, or when it fails them (it is then listed as rejected and only this document falls back), the
// operator file in Dir() is used when it exists, else the embedded default. A refused config file is an error, unless a
// published version of another document is what it does not fit (dropPublished).
func (f *File[T]) Load() error {
	if o, ok := offered(f.name); ok {
		u := use{source: fmt.Sprintf("database v%d", o.version), version: o.version}
		err := f.apply(o.raw, u.source, u)
		if err == nil {
			return nil
		}
		reject(f.name, o.version, err)
		log.Printf("cherry: document %s rejected at startup, next source used: %v", f.name, err)
	}
	err := f.loadFallback()
	if err != nil && dropPublished(f.name, err, f.loadFallback) {
		return nil
	}
	return err
}

// loadFallback loads the source below the database: the operator file in Dir() when it exists, else the embedded default.
func (f *File[T]) loadFallback() error { return f.LoadFrom(f.configPath()) }

// configPath is the operator file of the document ("" without a config dir). It need not exist.
func (f *File[T]) configPath() string {
	if dir := Dir(); dir != "" {
		return filepath.Join(dir, f.name)
	}
	return ""
}

// LoadFrom makes the file at path the one in use when it exists (the embedded default when path is "" or missing). A
// refused file is an error naming it, and the active value stays.
func (f *File[T]) LoadFrom(path string) error {
	raw, where, u, err := f.read(path)
	if err != nil {
		return err
	}
	return f.apply(raw, where, u)
}

// read returns the file at path, or the embedded default when path is "" or missing, with its name for errors and its use.
func (f *File[T]) read(path string) (raw []byte, where string, u use, err error) {
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			return b, path, use{source: "config file"}, nil
		case !errors.Is(err, fs.ErrNotExist):
			return nil, "", use{}, fmt.Errorf("read %s: %w", path, err)
		}
	}
	return f.embedded, "embedded data/" + f.name, use{source: "embedded default"}, nil
}

// Reset drops the loaded file and its source, so Get returns the embedded default again (tests).
func (f *File[T]) Reset() {
	f.active.Store(nil)
	forgetUse(f.name)
}
