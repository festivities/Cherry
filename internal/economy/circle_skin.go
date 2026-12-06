package economy

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"cherry/internal/store"
)

// Circle Room Skin Shop and Skin Inventory (LPN msgids 24-27 out, 36-39 in; sc_room_enter_res f7 & sc_room_respawn_push
// msgid 2; IDA 2026-12-06). Every circle starts with the default room skin (Cozy Library, 1804191437, circle_default.mworld).
// Any member may buy a skin for the circle with Gems (the 10.1 client's NaCircleSkinShopLayer::CheckPurchase only checks
// Gems or Cash, never Circle points); buying awards gain_point Circle points to the circle's current season. Only the
// leader may apply/switch the active room skin, which broadcasts sc_room_respawn_push to everyone currently in the room.

const (
	// CircleSkinErrAlreadyOwned is sc_circle_skin_buy_res Result for arts 5297 ("This skin is already owned by the Circle.").
	CircleSkinErrAlreadyOwned = 524290
	// CircleSkinErrUpdated is sc_circle_skin_buy_res Result for arts 2024 ("The shop has been updated. Please visit the shop again.").
	CircleSkinErrUpdated = 524295
)

const circleSkinArtDir = "cache/circleskin/circle_item_image_0/"

// CircleErrorCode returns the numeric code carried by a *CircleError, or 0 for any other error.
func CircleErrorCode(err error) int {
	var ce *CircleError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return 0
}

// CircleSkinShopRow is one SapiSkinShopInfo entry sent in sc_circle_skin_shop_list_res (msgid 38).
type CircleSkinShopRow struct {
	Code      string
	Name      string
	SizeType  int64
	Image     string
	Preview   string
	PriceGems int64
	Owned     bool
}

// CircleSkinInvenRow is one SapiCircleInven entry sent in sc_circle_skin_inven_list_res (36), sc_room_enter_res (1 f7),
// and sc_room_respawn_push (2 f4).
type CircleSkinInvenRow struct {
	Code        string
	Name        string
	SizeType    int64
	Image       string
	Preview     string
	InUse       bool
	PurchasedAt int64 // Unix ms
}

// CircleSkinBuyResult is returned by BuyCircleSkin on success.
type CircleSkinBuyResult struct {
	CircleID  int64
	Balance   int64
	GainPoint int64
}

func circleSkinArtOK(art string) bool {
	name, ok := strings.CutPrefix(art, circleSkinArtDir)
	return ok && !strings.ContainsAny(name, `/\`) && strings.HasSuffix(name, ".png")
}

// checkCircleSkins validates data/circle.json's skins list and registers their picture basenames in names so
// /cherry/circle/<name> never collides across logos, backgrounds and room skins.
func checkCircleSkins(c *CircleData, names map[string]bool) error {
	if len(c.Skins) == 0 {
		return nil
	}
	codes := map[string]bool{}
	defaults := 0
	for i, s := range c.Skins {
		where := fmt.Sprintf("skins[%d] (%s)", i, s.Code)
		switch {
		case s.Code == "" || strings.ContainsAny(s.Code, " /\\"):
			return fmt.Errorf("%s: code must be a code with no spaces or slashes", where)
		case codes[s.Code]:
			return fmt.Errorf("%s: code is used twice", where)
		case strings.TrimSpace(s.Name) == "":
			return fmt.Errorf("%s: name must not be empty", where)
		case !circleMapID(s.Map):
			return fmt.Errorf("%s: map must be \"../world/<digits>\", \"../garden/<digits>\" or bare digits", where)
		case s.MapSize < 1 || s.MapSize > 1000:
			return fmt.Errorf("%s: map_size must be 1 to 1000", where)
		case s.Spawn.X >= s.MapSize || s.Spawn.Y >= s.MapSize:
			return fmt.Errorf("%s: spawn must be inside the map", where)
		case s.SizeType < 1 || s.SizeType > 3:
			return fmt.Errorf("%s: size_type must be 1 (S), 2 (M) or 3 (L)", where)
		case !circleSkinArtOK(s.Thumb) || !circleSkinArtOK(s.Preview):
			return fmt.Errorf("%s: thumb and preview must be .png files under %s", where, circleSkinArtDir)
		case s.PriceGems < 0 || s.PriceGems > store.MaxBalance:
			return fmt.Errorf("%s: price_gems must be 0 to %d", where, store.MaxBalance)
		case !s.Default && s.PriceGems < 1:
			return fmt.Errorf("%s: non-default skin price_gems must be at least 1", where)
		case s.GainPoint < 0 || s.GainPoint > 100000:
			return fmt.Errorf("%s: gain_point must be 0 to 100000", where)
		}
		codes[s.Code] = true
		for _, p := range []string{s.Thumb, s.Preview} {
			base := path.Base(p)
			if names[base] {
				return fmt.Errorf("%s: picture %s is listed twice", where, base)
			}
			names[base] = true
		}
		if s.Default {
			defaults++
			if s.Map != c.Room.Map {
				return fmt.Errorf("%s: default skin map %s must match room.map %s", where, s.Map, c.Room.Map)
			}
		}
	}
	if defaults != 1 {
		return errors.New("skins: must mark exactly one default skin")
	}
	return nil
}

func circleDefaultSkin(d *CircleData) (CircleSkin, bool) {
	for _, s := range d.Skins {
		if s.Default {
			return s, true
		}
	}
	return CircleSkin{}, false
}

func circleSkinByCode(d *CircleData, code string) (CircleSkin, bool) {
	for _, s := range d.Skins {
		if s.Code == code {
			return s, true
		}
	}
	return CircleSkin{}, false
}

func circleOwnedSkin(c *store.Circle, s CircleSkin) (purchasedAt int64, ok bool) {
	if s.Default {
		return c.Created, true
	}
	for _, owned := range c.OwnedSkins {
		if owned.Code == s.Code {
			return owned.PurchasedAt, true
		}
	}
	return 0, false
}

func circleActiveSkinOf(d *CircleData, c *store.Circle) (CircleSkin, int64, bool) {
	if c != nil && c.ActiveSkin != "" {
		if s, ok := circleSkinByCode(d, c.ActiveSkin); ok {
			if at, owned := circleOwnedSkin(c, s); owned {
				return s, at, true
			}
		}
	}
	if def, ok := circleDefaultSkin(d); ok {
		var at int64
		if c != nil {
			at = c.Created
		}
		return def, at, true
	}
	return CircleSkin{}, 0, false
}

func circleSkinInvenRow(s CircleSkin, inUse bool, purchasedAt int64) CircleSkinInvenRow {
	return CircleSkinInvenRow{
		Code:        s.Code,
		Name:        s.Name,
		SizeType:    s.SizeType,
		Image:       circleArtURL(s.Thumb),
		Preview:     circleArtURL(s.Preview),
		InUse:       inUse,
		PurchasedAt: purchasedAt,
	}
}

// CircleActiveRoom returns the active room map/spawn and SapiCircleInven skin metadata of circleID. Circles without an
// explicit ActiveSkin (including existing circles created before the Skin Shop) resolve to the default room skin.
func CircleActiveRoom(circleID int64) (CircleRoom, CircleSkinInvenRow, bool) {
	d := ActiveCircleData()
	room := d.Room
	var skinRow CircleSkinInvenRow
	var hasSkin bool
	_ = circleBookTx(false, func(b *store.CircleBook) error {
		var c *store.Circle
		for i := range b.Circles {
			if b.Circles[i].ID == circleID {
				c = &b.Circles[i]
				break
			}
		}
		if s, at, ok := circleActiveSkinOf(d, c); ok {
			room = CircleRoom{Map: s.Map, MapSize: s.MapSize, Spawn: s.Spawn}
			skinRow = circleSkinInvenRow(s, true, at)
			hasSkin = true
		}
		return nil
	})
	return room, skinRow, hasSkin
}

// CircleSkinShopList returns the purchasable Circle room skins for aid's circle, marking skins the circle already owns.
func CircleSkinShopList(aid string) ([]CircleSkinShopRow, error) {
	var rows []CircleSkinShopRow
	err := circleBookTx(false, func(b *store.CircleBook) error {
		ci := circleOf(b, aid)
		if ci < 0 {
			return circleRefuse(circleErrNotFound)
		}
		c := &b.Circles[ci]
		d := ActiveCircleData()
		for _, s := range d.Skins {
			if s.Default {
				continue
			}
			_, owned := circleOwnedSkin(c, s)
			rows = append(rows, CircleSkinShopRow{
				Code:      s.Code,
				Name:      s.Name,
				SizeType:  s.SizeType,
				Image:     circleArtURL(s.Thumb),
				Preview:   circleArtURL(s.Preview),
				PriceGems: s.PriceGems,
				Owned:     owned,
			})
		}
		return nil
	})
	return rows, err
}

// CircleSkinInvenList returns the room skins owned by aid's circle (always including the default skin), with InUse set
// on the active skin.
func CircleSkinInvenList(aid string) ([]CircleSkinInvenRow, error) {
	var rows []CircleSkinInvenRow
	err := circleBookTx(false, func(b *store.CircleBook) error {
		ci := circleOf(b, aid)
		if ci < 0 {
			return circleRefuse(circleErrNotFound)
		}
		c := &b.Circles[ci]
		d := ActiveCircleData()
		active, _, hasActive := circleActiveSkinOf(d, c)
		for _, s := range d.Skins {
			at, owned := circleOwnedSkin(c, s)
			if !owned {
				continue
			}
			rows = append(rows, circleSkinInvenRow(s, hasActive && s.Code == active.Code, at))
		}
		return nil
	})
	return rows, err
}

// BuyCircleSkin purchases skin code for aid's circle using aid's Gems. Any member of the circle may buy a skin for the
// circle; buying credits the skin's GainPoint Circle points to the current season. Refusals carry the client's specific
// result codes (CircleSkinErrAlreadyOwned, CircleSkinErrUpdated) where applicable.
func BuyCircleSkin(aid, code, coinUnit, cpID string, price int64, now time.Time) (CircleSkinBuyResult, error) {
	var out CircleSkinBuyResult
	err := circleTxAid(aid, true, func(acc *store.Account, b *store.CircleBook) ([]store.LedgerLine, error) {
		if !circleCpIDOK(cpID) || coinUnit != "GEM" {
			return nil, circleRefuse(circleErrBadRequest)
		}
		ci := circleOf(b, aid)
		if ci < 0 {
			return nil, circleRefuse(circleErrNotFound)
		}
		c := &b.Circles[ci]
		s, ok := circleSkinByCode(ActiveCircleData(), code)
		if !ok || s.Default {
			return nil, circleRefuse(CircleSkinErrUpdated)
		}
		if _, owned := circleOwnedSkin(c, s); owned {
			return nil, circleRefuse(CircleSkinErrAlreadyOwned)
		}
		if s.PriceGems != price {
			return nil, circleRefuse(CircleSkinErrUpdated)
		}
		lines, err := store.SpendLocked(acc, store.LedgerDeltas{Gems: -s.PriceGems},
			fmt.Sprintf("circle:skin:%d:%s", c.ID, s.Code))
		if err != nil {
			return nil, circleRefuse(circleErrNoGems)
		}
		ms := now.UnixMilli()
		c.OwnedSkins = append(c.OwnedSkins, store.CircleOwnedSkin{Code: s.Code, PurchasedAt: ms})
		if s.GainPoint > 0 {
			season := circleSeasonAt(now)
			sr := circleSeasonRec(c, season, true)
			sr.Total += s.GainPoint
			mr := circleMemberRec(sr, aid, true)
			mr.Points += s.GainPoint
		}
		c.Modified = ms
		out = CircleSkinBuyResult{CircleID: c.ID, Balance: acc.Gems, GainPoint: s.GainPoint}
		return lines, nil
	})
	return out, err
}

// ApplyCircleSkin switches aid's circle to owned room skin code. Only the circle leader may apply a skin. It returns
// the circle ID, the new room map/spawn, and the SapiCircleInven metadata for sc_room_respawn_push.
func ApplyCircleSkin(aid, code string, now time.Time) (circleID int64, room CircleRoom, skin CircleSkinInvenRow, err error) {
	err = circleBookTx(true, func(b *store.CircleBook) error {
		ci := circleOf(b, aid)
		if ci < 0 {
			return circleRefuse(circleErrNotFound)
		}
		c := &b.Circles[ci]
		if roleOf(c, aid) != roleLeader {
			return circleRefuse(circleErrRights)
		}
		s, ok := circleSkinByCode(ActiveCircleData(), code)
		if !ok {
			return circleRefuse(circleErrBadRequest)
		}
		at, owned := circleOwnedSkin(c, s)
		if !owned {
			return circleRefuse(circleErrBadRequest)
		}
		c.ActiveSkin = s.Code
		c.Modified = now.UnixMilli()
		circleID = c.ID
		room = CircleRoom{Map: s.Map, MapSize: s.MapSize, Spawn: s.Spawn}
		skin = circleSkinInvenRow(s, true, at)
		return nil
	})
	return circleID, room, skin, err
}
