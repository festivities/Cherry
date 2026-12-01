package store

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cherry/internal/assets"
	"cherry/internal/httpx"
)

// Avatar badges: small PNGs staff publish and a player wears beside the avatar name (Diary profile edit, client 10.1).
// The catalog is Cherry-made: meta key badges (the list) and badge.png.<id> (each PNG, base64). A player owns a badge
// through Account.Badges (grant order) and wears one through Account.BadgeWorn; the client gets the worn picture as a
// path under the static base (BadgePath), and the picture route serves it (web/badge.go).

// CherryBadgeFirst and CherryBadgeLast bound the badge ids Cherry makes (AGENTS "Cherry-made content").
const (
	CherryBadgeFirst int64 = 1980000000
	CherryBadgeLast  int64 = 1980000999
)

const (
	badgesKey         = "badges"
	badgePNGKeyPrefix = "badge.png."
	// BadgeNameMax is the longest badge name in characters.
	BadgeNameMax = 40
	// BadgePNGMax is the largest picture in bytes; BadgePNGSide the largest width and height in pixels.
	BadgePNGMax  = 64 << 10
	BadgePNGSide = 128
)

// ErrNoBadge is an unknown badge id, a grant seq the account does not own, or a badge that left the catalog (or whose
// original picture no longer matches its hash).
var ErrNoBadge = errors.New("no such badge")

// ErrNoOriginal is an original badge picture the asset store cannot give (no store attached, or the file is missing).
var ErrNoOriginal = errors.New("original picture not available")

// OriginalBadgeFiles are the game's own UIImage_hd pictures a staff member may publish as a badge (Source "ui:<file>").
// Their bytes are never copied into the database or the repository: they are read through the asset store each time.
var OriginalBadgeFiles = []string{"profile_popup_ico_badge.png"}

// Badge is one catalog entry: its id, staff name, Hash (hex SHA-256 of its PNG), when it was added (RFC 3339, UTC) and by
// whom. Source is "" for an uploaded picture (meta badge.png.<id>) or "ui:<file>" for one of OriginalBadgeFiles.
type Badge struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Created string `json:"created"`
	By      string `json:"by"`
	Source  string `json:"source,omitempty"`
}

// OwnedBadge is a badge an account was granted. Seq numbers the grant (1, 2, ...; never reused): the inventorySeq the
// client sends back to wear it. Got is when (RFC 3339, UTC); Seen is whether the Diary profile edit has listed it.
type OwnedBadge struct {
	Seq  int    `json:"seq"`
	ID   int64  `json:"id"`
	Got  string `json:"got"`
	Seen bool   `json:"seen,omitempty"`
}

// badgeCat is the catalog in ID order, the copy of the meta list every reader uses. It is guarded by AccountsMu, like the
// accounts that refer to it, reloaded whenever a database is attached and replaced with every change.
var badgeCat []Badge

// BadgePath is the picture path the client joins to its static base (no leading slash). Its basename is the client's cache
// key, so the hash in it changes with the picture.
func BadgePath(b Badge) string { return "cherry/badge/" + badgeFileName(b) }

// badgeFileName is cherry_badge_<id>_<first 8 hex of Hash>.png, the name the picture route accepts.
func badgeFileName(b Badge) string {
	h := b.Hash
	if len(h) > 8 {
		h = h[:8]
	}
	return "cherry_badge_" + strconv.FormatInt(b.ID, 10) + "_" + h + ".png"
}

func badgePNGKey(id int64) string { return badgePNGKeyPrefix + strconv.FormatInt(id, 10) }

func badgesOf(q Querier) ([]Badge, error) {
	v, err := metaValue(q, badgesKey)
	if err != nil || v == "" {
		return nil, err
	}
	var list []Badge
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		return nil, err
	}
	return list, nil
}

func writeBadgesTx(tx *sql.Tx, list []Badge) error {
	if list == nil {
		list = []Badge{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return setMetaTx(tx, badgesKey, string(b))
}

// loadBadgesLocked reads the catalog of d into memory. Caller holds AccountsMu.
func loadBadgesLocked(d *DB) error {
	var list []Badge
	if err := d.View(func(q Querier) error {
		var err error
		list, err = badgesOf(q)
		return err
	}); err != nil {
		return err
	}
	badgeCat = list
	return nil
}

func sortedBadges(list []Badge) []Badge {
	slices.SortFunc(list, func(a, b Badge) int { return cmp.Compare(a.ID, b.ID) })
	return list
}

// BadgeList is the catalog in ID order. ErrNoDatabase without a database.
func BadgeList() ([]Badge, error) {
	if attachedDB() == nil {
		return nil, ErrNoDatabase
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	return append([]Badge{}, badgeCat...), nil
}

// BadgeByIDLocked returns the catalog entry with id. Caller holds AccountsMu.
func BadgeByIDLocked(id int64) (Badge, bool) {
	i := slices.IndexFunc(badgeCat, func(b Badge) bool { return b.ID == id })
	if i < 0 {
		return Badge{}, false
	}
	return badgeCat[i], true
}

// BadgeForFile returns the catalog entry whose picture file name is file. A name with another id or hash matches nothing,
// so a replaced picture never answers under its old name.
func BadgeForFile(file string) (Badge, bool) {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	for _, b := range badgeCat {
		if badgeFileName(b) == file {
			return b, true
		}
	}
	return Badge{}, false
}

// BadgePNG is the picture of badge id: the stored PNG of an uploaded badge, or for an original one the game's file read
// through the asset store on each call (nothing is written). ErrNoBadge when there is none, or when an original no longer
// matches the badge's hash.
func BadgePNG(id int64) ([]byte, error) {
	AccountsMu.Lock()
	b, ok := BadgeByIDLocked(id)
	AccountsMu.Unlock()
	if !ok {
		return nil, ErrNoBadge
	}
	if b.Source != "" {
		return originalBadgeBytes(b)
	}
	d, err := docDB()
	if err != nil {
		return nil, err
	}
	var v string
	err = d.View(func(q Querier) error {
		var err error
		v, err = metaValue(q, badgePNGKey(id))
		return err
	})
	if err != nil {
		return nil, err
	}
	if v == "" {
		return nil, ErrNoBadge
	}
	return base64.StdEncoding.DecodeString(v)
}

// originalBadgeBytes reads the game picture of an original badge through the asset store and returns it only while its
// bytes still hash to b.Hash. ErrNoBadge for an unknown file, ErrNoOriginal when the store cannot give it.
func originalBadgeBytes(b Badge) ([]byte, error) {
	file, ok := strings.CutPrefix(b.Source, "ui:")
	if !ok || !slices.Contains(OriginalBadgeFiles, file) {
		return nil, ErrNoBadge
	}
	pic, err := fs.ReadFile(assets.DeviceFiles("UIResource/"), "UIImage_hd/"+file)
	if err != nil {
		return nil, ErrNoOriginal
	}
	if sum := sha256.Sum256(pic); hex.EncodeToString(sum[:]) != b.Hash {
		return nil, ErrNoBadge
	}
	return pic, nil
}

// cleanBadgeName trims a badge name and checks it: 1 to BadgeNameMax characters of safe text.
func cleanBadgeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > BadgeNameMax || !httpx.SafeText(name) {
		return "", fmt.Errorf("%w: the name is 1 to %d characters", ErrBadInput, BadgeNameMax)
	}
	return name, nil
}

// checkBadgePNG accepts a PNG of at most BadgePNGMax bytes and BadgePNGSide pixels on each side that decodes in full.
func checkBadgePNG(pic []byte) error {
	if len(pic) == 0 || len(pic) > BadgePNGMax {
		return fmt.Errorf("%w: the picture is a PNG of at most %d KiB", ErrBadInput, BadgePNGMax>>10)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pic))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > BadgePNGSide || cfg.Height > BadgePNGSide {
		return fmt.Errorf("%w: the picture is a PNG of at most %dx%d pixels", ErrBadInput, BadgePNGSide, BadgePNGSide)
	}
	if _, err := png.Decode(bytes.NewReader(pic)); err != nil {
		return fmt.Errorf("%w: the picture is not a readable PNG", ErrBadInput)
	}
	return nil
}

// freeBadgeIDLocked is the lowest id of the block the catalog does not use. Caller holds AccountsMu.
func freeBadgeIDLocked() (int64, bool) {
	taken := make(map[int64]bool, len(badgeCat))
	for _, b := range badgeCat {
		taken[b.ID] = true
	}
	for id := CherryBadgeFirst; id <= CherryBadgeLast; id++ {
		if !taken[id] {
			return id, true
		}
	}
	return 0, false
}

// AddBadge publishes pic as a new badge named name: the lowest free id of the block, the picture, the catalog and the audit
// row (badge-add) in one transaction. now stamps Created. ErrBadInput for a bad name or picture.
func AddBadge(name string, pic []byte, actor string, now time.Time) (Badge, error) {
	name, err := cleanBadgeName(name)
	if err != nil {
		return Badge{}, err
	}
	if err := checkBadgePNG(pic); err != nil {
		return Badge{}, err
	}
	return addBadge(name, pic, "", actor, now)
}

// AddOriginalBadge publishes the game's own picture file (one of OriginalBadgeFiles, read through the asset store) as a
// badge. Its bytes are not stored: the badge's Source is "ui:<file>" and BadgePNG reads the file each time. ErrBadInput for
// a file not on the list or a bad name; ErrNoOriginal when no asset store is attached or the file cannot be read.
func AddOriginalBadge(name, file, actor string, now time.Time) (Badge, error) {
	name, err := cleanBadgeName(name)
	if err != nil {
		return Badge{}, err
	}
	if !slices.Contains(OriginalBadgeFiles, file) {
		return Badge{}, fmt.Errorf("%w: %s is not an original badge picture", ErrBadInput, file)
	}
	if assets.Archive == nil {
		return Badge{}, fmt.Errorf("%w: no original asset store is attached", ErrNoOriginal)
	}
	pic, err := fs.ReadFile(assets.DeviceFiles("UIResource/"), "UIImage_hd/"+file)
	if err != nil {
		return Badge{}, fmt.Errorf("%w: %s is not readable through the asset store", ErrNoOriginal, file)
	}
	if err := checkBadgePNG(pic); err != nil {
		return Badge{}, err
	}
	return addBadge(name, pic, "ui:"+file, actor, now)
}

// addBadge writes a new catalog entry: the lowest free id, the PNG row (only for an uploaded picture, source ""), the catalog
// and the audit row, in one transaction. Name and picture are checked by the callers.
func addBadge(name string, pic []byte, source, actor string, now time.Time) (Badge, error) {
	d, err := docDB()
	if err != nil {
		return Badge{}, err
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	id, ok := freeBadgeIDLocked()
	if !ok {
		return Badge{}, fmt.Errorf("%w: all %d badge ids are in use", ErrBadInput, CherryBadgeLast-CherryBadgeFirst+1)
	}
	sum := sha256.Sum256(pic)
	b := Badge{ID: id, Name: name, Hash: hex.EncodeToString(sum[:]), Created: now.UTC().Format(time.RFC3339), By: actor, Source: source}
	list := sortedBadges(append(slices.Clone(badgeCat), b))
	err = d.Update(func(tx *sql.Tx) error {
		if source == "" {
			if err := setMetaTx(tx, badgePNGKey(id), base64.StdEncoding.EncodeToString(pic)); err != nil {
				return err
			}
		}
		if err := writeBadgesTx(tx, list); err != nil {
			return err
		}
		return auditTx(tx, actor, "badge-add", "badge", map[string]any{"id": id, "name": name, "bytes": len(pic), "source": source})
	})
	if err != nil {
		return Badge{}, err
	}
	badgeCat = list
	return b, nil
}

// RenameBadge gives badge id a new name, with its audit row (badge-rename), in one transaction. The picture path does not
// change. ErrNoBadge for an unknown id.
func RenameBadge(id int64, name, actor string) error {
	name, err := cleanBadgeName(name)
	if err != nil {
		return err
	}
	d, err := docDB()
	if err != nil {
		return err
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	i := slices.IndexFunc(badgeCat, func(b Badge) bool { return b.ID == id })
	if i < 0 {
		return ErrNoBadge
	}
	from := badgeCat[i].Name
	list := slices.Clone(badgeCat)
	list[i].Name = name
	err = d.Update(func(tx *sql.Tx) error {
		if err := writeBadgesTx(tx, list); err != nil {
			return err
		}
		return auditTx(tx, actor, "badge-rename", "badge", map[string]any{"id": id, "from": from, "to": name})
	})
	if err != nil {
		return err
	}
	badgeCat = list
	return nil
}

// RemoveBadge deletes badge id from the catalog and its picture, revokes it from every account that owns it (unwearing it
// where worn), and writes the audit row (badge-remove): the accounts, the catalog and the audit row go in one transaction.
// ErrNoBadge for an unknown id.
func RemoveBadge(id int64, actor string) error {
	if attachedDB() == nil {
		return ErrNoDatabase
	}
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	i := slices.IndexFunc(badgeCat, func(b Badge) bool { return b.ID == id })
	if i < 0 {
		return ErrNoBadge
	}
	name := badgeCat[i].Name
	list := slices.Delete(slices.Clone(badgeCat), i, i+1)
	type previous struct {
		acc    *Account
		badges []OwnedBadge
		worn   int
	}
	var undo []previous
	var owners []*Account
	for _, acc := range accountList {
		if !slices.ContainsFunc(acc.Badges, func(o OwnedBadge) bool { return o.ID == id }) {
			continue
		}
		undo = append(undo, previous{acc, acc.Badges, acc.BadgeWorn})
		owners = append(owners, acc)
		RevokeBadgeLocked(acc, id)
	}
	restore := func() {
		for _, p := range undo {
			p.acc.Badges, p.acc.BadgeWorn = p.badges, p.worn
		}
	}
	extra := func(tx *sql.Tx) error {
		if err := writeBadgesTx(tx, list); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM meta WHERE key = ?`, badgePNGKey(id))
		return err
	}
	audit := &staffAudit{actor: actor, action: "badge-remove", target: "badge", detail: map[string]any{"id": id, "name": name, "owners": len(owners)}}
	if err := commitLocked(nil, owners, 0, callerSite(), audit, extra); err != nil {
		restore()
		return err
	}
	badgeCat = list
	return nil
}

// GrantBadgeLocked gives acc badge id under the next grant seq, at time now, and reports whether it was new. An id that is
// not in the catalog is ErrNoBadge; a badge the account owns already is a no-op. Caller holds AccountsMu and saves acc.
func GrantBadgeLocked(acc *Account, id int64, now time.Time) (bool, error) {
	if _, ok := BadgeByIDLocked(id); !ok {
		return false, ErrNoBadge
	}
	if slices.ContainsFunc(acc.Badges, func(o OwnedBadge) bool { return o.ID == id }) {
		return false, nil
	}
	acc.BadgeNextSeq++
	acc.Badges = append(slices.Clone(acc.Badges), OwnedBadge{Seq: acc.BadgeNextSeq, ID: id, Got: now.UTC().Format(time.RFC3339)})
	return true, nil
}

// RevokeBadgeLocked takes badge id from acc, unwearing it when worn, and reports whether acc owned it. Caller holds AccountsMu
// and saves acc.
func RevokeBadgeLocked(acc *Account, id int64) bool {
	i := slices.IndexFunc(acc.Badges, func(o OwnedBadge) bool { return o.ID == id })
	if i < 0 {
		return false
	}
	seq := acc.Badges[i].Seq
	acc.Badges = slices.Delete(slices.Clone(acc.Badges), i, i+1)
	if acc.BadgeWorn == seq {
		acc.BadgeWorn = 0
	}
	return true
}

// wornBadgeLocked is the catalog entry of the badge granted under seq, when acc owns it and it is still in the catalog.
func wornBadgeLocked(acc *Account, seq int) (Badge, bool) {
	i := slices.IndexFunc(acc.Badges, func(o OwnedBadge) bool { return o.Seq == seq })
	if i < 0 {
		return Badge{}, false
	}
	return BadgeByIDLocked(acc.Badges[i].ID)
}

// WearBadgeLocked sets the worn badge to grant seq (0 = none). A seq the account does not own, or whose badge left the
// catalog, is ErrNoBadge and changes nothing. Caller holds AccountsMu and saves acc.
func WearBadgeLocked(acc *Account, seq int) error {
	if seq != 0 {
		if _, ok := wornBadgeLocked(acc, seq); !ok {
			return ErrNoBadge
		}
	}
	acc.BadgeWorn = seq
	return nil
}

// BadgeIconLocked is the picture path of the worn badge, "" when none is worn or it left the catalog. Caller holds AccountsMu.
func BadgeIconLocked(acc *Account) string {
	if acc.BadgeWorn == 0 {
		return ""
	}
	b, ok := wornBadgeLocked(acc, acc.BadgeWorn)
	if !ok {
		return ""
	}
	return BadgePath(b)
}

// BadgeIconOf is BadgeIconLocked for the account with avatar id aid. It takes AccountsMu: callers must not hold it.
func BadgeIconOf(aid string) string {
	AccountsMu.Lock()
	defer AccountsMu.Unlock()
	acc := AccountByAidLocked(aid)
	if acc == nil {
		return ""
	}
	return BadgeIconLocked(acc)
}

// SeeBadgesLocked marks every owned badge that is still in the catalog as seen and reports whether one changed. Caller holds
// AccountsMu; when it returns true the caller saves acc.
func SeeBadgesLocked(acc *Account) bool {
	list := slices.Clone(acc.Badges)
	changed := false
	for i := range list {
		if list[i].Seen {
			continue
		}
		if _, ok := BadgeByIDLocked(list[i].ID); !ok {
			continue
		}
		list[i].Seen, changed = true, true
	}
	if changed {
		acc.Badges = list
	}
	return changed
}
