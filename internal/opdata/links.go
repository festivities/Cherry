package opdata

import (
	"fmt"
	"log"
)

// Links between documents. A document's checks may read other documents, as they run at that moment. Publishing is where
// that goes wrong: a calendars.json without a season that exchange.json names passes its own checks, and at the next start
// exchange.json is refused, its embedded default too, which stops Cherry. So the two documents of a link are compared when
// either changes (store: Publish, PublishDocument, Rollback), as the next start loads them.

type link struct {
	a, b  string
	check func(changed string, published map[string][]byte) error
}

var links []link // set at package init, read only afterwards

// Link declares that documents a and b must agree. agree gets both decoded but unchecked: fields a check derives are empty.
func Link[A, B any](a *File[A], b *File[B], agree func(*A, *B) error) {
	links = append(links, link{a: a.name, b: b.name, check: func(changed string, published map[string][]byte) error {
		va, err := a.next(published)
		if err != nil {
			return err
		}
		vb, err := b.next(published)
		if err != nil {
			return err
		}
		if err := agree(va, vb); err != nil {
			return err
		}
		// A hot document is live at once, beside what the other one runs on until the restart.
		switch {
		case !IsHot(changed):
			return nil
		case changed == a.name:
			return agree(va, b.Get())
		default:
			return agree(a.Get(), vb)
		}
	}})
}

// next is the value a restart loads: the published body, or without one (or with one this build cannot read, which a start
// rejects) the config file or the embedded default.
func (f *File[T]) next(published map[string][]byte) (*T, error) {
	if raw := published[f.name]; raw != nil {
		if v, err := Decode[T](raw, nil); err == nil {
			return v, nil
		}
	}
	raw, where, _, err := f.read(f.configPath())
	if err != nil {
		return nil, err
	}
	v, err := Decode[T](raw, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	return v, nil
}

// Linked lists the documents linked to name.
func Linked(name string) []string {
	var out []string
	for _, l := range links {
		switch name {
		case l.a:
			out = append(out, l.b)
		case l.b:
			out = append(out, l.a)
		}
	}
	return out
}

// CheckLinks compares document name, about to change, with every document linked to it. published holds the bodies that will
// be published then, by document name; a document without one is its config file or embedded default.
func CheckLinks(name string, published map[string][]byte) error {
	for _, l := range links {
		if l.a != name && l.b != name {
			continue
		}
		if err := l.check(name, published); err != nil {
			return fmt.Errorf("%s and %s do not fit together: %w", l.a, l.b, err)
		}
	}
	return nil
}

// dropPublished is the last resort of a startup load, for what no link caught (a new build brings another embedded default):
// document name loads neither from its config file nor from its embedded default (cause), and the reason may be a published
// version another document loaded. Each of those is taken out in turn. The first one without which load succeeds is
// rejected, so its document runs on its next source and Cherry starts. With false nothing helped and all is as before.
func dropPublished(name string, cause error, load func() error) bool {
	for _, other := range Names() {
		mu.Lock()
		d, o, inUse := documents[other], offers[other], uses[other].version
		mu.Unlock()
		if other == name || o.version == 0 || inUse != o.version || d.fallback() != nil {
			continue
		}
		if load() == nil {
			reject(other, o.version, fmt.Errorf("%s does not load beside it: %w", name, cause))
			log.Printf("cherry: document %s v%d rejected at startup, next source used: %s does not load beside it: %v", other, o.version, name, cause)
			return true
		}
		where := fmt.Sprintf("database v%d", o.version)
		if err := d.apply(o.raw, where, use{source: where, version: o.version}); err != nil {
			log.Printf("cherry: %s not put back: %v", other, err) // it was in use a moment ago
		}
	}
	return false
}
