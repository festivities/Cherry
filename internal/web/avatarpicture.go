package web

import (
	"image/color"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/itemcode"
	"cherry/internal/store"
	"cherry/internal/thumbs"
)

// The Guestbook's whole-body pictures, drawn by Cherry (player request and owner's decision, 2026-12-27): an entry shows
// what its writer wore when they wrote it (store.GuestbookLook), an entry from before that was kept what they wear now.
// The Guestbook is the one screen that shows a whole-body picture file; the client only uploads one when the player takes a
// profile picture. Its cells download guestWholeProfile (entries) or the viewer's own wholeProfile
// (write cell) from the static base when the obsWholeBody… field beside it is empty, and keep it by path. Every other
// screen shows the head picture the player chose.

const avatarPictureRoute = "/cherry/avatar/"

// avatarLookOf is what acc wears, as the renderer takes it.
func avatarLookOf(acc store.AccountSnapshot) thumbs.AvatarLook {
	look := thumbs.AvatarLook{Animal: acc.Gender == "ANIMAL"}
	look.Skin, _ = strconv.Atoi(acc.Skin)
	if acc.Skin == "" {
		look.Skin = 1 // as AvatarInfoForAccount sends it
	}
	for _, code := range acc.ItemCodes {
		// The snapshot fills an empty top, bottom or shoe slot with the base clothes. A one-piece of another slot type covers
		// them too, so the renderer adds them itself from the item files.
		if slot := store.ItemSlot(code); (slot == "TO" || slot == "PA" || slot == "SH") && isBaseClothes(code) {
			continue
		}
		id, ok := itemcode.ID(code)
		if !ok {
			continue
		}
		item := thumbs.AvatarLookItem{ID: id}
		if dyes := acc.DyeColors[code]; len(dyes) > 0 {
			for _, d := range store.DyeLayers(dyes) {
				item.Dyes = append(item.Dyes, thumbs.AvatarDye{RGB: dyeRGB(d.ColorCode), Alpha: float64(100-max(0, min(100, d.Transparency))) / 100})
			}
		}
		look.Items = append(look.Items, item)
	}
	return look
}

func isBaseClothes(code string) bool {
	for _, list := range store.AvatarBaseItems {
		if slices.Contains(list, code) {
			return true
		}
	}
	return false
}

// dyeRGB reads "#RRGGBB"; anything else is white, as the client reads it (AvItem::Get3BColorForString 0x29b7218).
func dyeRGB(s string) color.NRGBA {
	if v, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 24); err == nil && len(s) == 7 {
		return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
}

// avatarPicturePath is the path of acc's whole-body picture under the static base. It changes with the outfit.
func avatarPicturePath(acc store.AccountSnapshot) string {
	return strings.TrimPrefix(avatarPictureRoute, "/") + acc.Aid + "-" + avatarLookOf(acc).Key() + ".png"
}

// guestbookLookOf is what avatar aid wears now, to be kept with a new Guestbook entry. It reads the account itself:
// AccountForRequest's snapshot has no dyes.
func guestbookLookOf(aid string) *store.GuestbookLook {
	acc, ok := store.AccountByAvatarID(aid)
	if !ok {
		return nil
	}
	look := &store.GuestbookLook{Gender: acc.Gender, Skin: acc.Skin, ItemCodes: acc.ItemCodes}
	for _, code := range acc.ItemCodes {
		if dyes := acc.DyeColors[code]; len(dyes) > 0 {
			if look.DyeColors == nil {
				look.DyeColors = map[string][]store.DyeColor{}
			}
			look.DyeColors[code] = slices.Clone(dyes)
		}
	}
	return look
}

// wearing is acc in look; a nil look leaves what it wears now.
func wearing(acc store.AccountSnapshot, look *store.GuestbookLook) store.AccountSnapshot {
	if look != nil {
		acc.Gender, acc.Skin, acc.ItemCodes, acc.DyeColors = look.Gender, look.Skin, look.ItemCodes, look.DyeColors
	}
	return acc
}

// guestbookLookByKey finds the look with key among the Guestbook entries acc wrote.
// ponytail: scans every entry, as the list route does; index the looks by avatar if the Guestbook grows tenfold.
func guestbookLookByKey(acc store.AccountSnapshot, key string) (thumbs.AvatarLook, bool) {
	var looks []*store.GuestbookLook
	store.SocialMu.Lock()
	for i := range store.GuestbookEntries {
		if e := &store.GuestbookEntries[i]; e.Look != nil && e.GuestAvtNo == acc.Aid {
			looks = append(looks, e.Look)
		}
	}
	store.SocialMu.Unlock()
	for _, l := range looks {
		if look := avatarLookOf(wearing(acc, l)); look.Key() == key {
			return look, true
		}
	}
	return thumbs.AvatarLook{}, false
}

// handleAvatarPicture is GET /cherry/avatar/<aid>-<key>.png: the outfit worn now or one kept with a Guestbook entry. Any
// other key (a list the client loaded before a change) gets the current picture. What Cherry cannot draw falls
// back to the player's own whole-body picture, then to the client's silhouette.
func handleAvatarPicture(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, avatarPictureRoute), ".png")
	aid, key, dash := strings.Cut(name, "-")
	if r.Method != http.MethodGet || !ok || !dash || !httpx.IsAllDigits(aid) {
		httpx.ServeNotFound(w)
		return
	}
	acc, ok := store.AccountByAvatarID(aid)
	if !ok {
		httpx.ServeNotFound(w)
		return
	}
	look := avatarLookOf(acc)
	if key != look.Key() {
		if kept, ok := guestbookLookByKey(acc, key); ok {
			look = kept
		}
	}
	if b, ok := thumbs.AvatarPNG(acc.Aid, look); ok {
		w.Header().Set("Content-Type", "image/png")
		if key == look.Key() {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable, no-transform")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		_, _ = w.Write(b)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	fallback := r.Clone(r.Context())
	if _, wb, _ := acc.ProfileImage.Fields(); wb != "" {
		fallback.URL.Path = wb
		handleProfileImageDownload(w, fallback)
		return
	}
	fallback.URL.Path = "/" + noWholeBodyPicture
	economy.HandleQuestArt(w, fallback)
}
