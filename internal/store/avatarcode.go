package store

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// AvatarCode format in LINE PLAY is AA-DDDD-DDDD (two uppercase ASCII letters,
// hyphen, four digits, hyphen, four digits — e.g. DW-0345-1404).
// NaAddFriendSearchLayer::CheckCodeNameFormat (0x1c5c228) and
// NaAddFriendSearchLayer::RequestSearchFriend (0x1cd8fb0) strip hyphens,
// truncate to 10 characters, and insert hyphens at offsets 2 and 7.
//
// Cherry derives each avatar's code deterministically from its numeric aid
// using a bijective affine permutation modulo 26*26*10^8 (67,600,000,000),
// guaranteeing zero collisions across all valid aids without a schema change.
const (
	avatarCodeMod  uint64 = 26 * 26 * 100_000_000 // 67,600,000,000 = 2^8 * 5^8 * 13^2
	avatarCodeMult uint64 = 23_148_917_237        // coprime to 2, 5, 13 (gcd == 1)
	avatarCodeInv  uint64 = 67_308_014_173        // modular inverse of avatarCodeMult mod avatarCodeMod
	avatarCodeAdd  uint64 = 14_729_381_503        // offset so small aids spread uniformly
)

// AvatarCodeForID returns the deterministic AA-DDDD-DDDD Avatar Code for a
// positive decimal avatar id, or "" if aid is not a valid positive integer.
func AvatarCodeForID(aid string) string {
	id, err := strconv.ParseUint(aid, 10, 64)
	if err != nil || id == 0 {
		return ""
	}
	hi, lo := bits.Mul64(id%avatarCodeMod, avatarCodeMult)
	_, rem := bits.Div64(hi, lo, avatarCodeMod)
	v := (rem + avatarCodeAdd) % avatarCodeMod
	letters := v / 100_000_000
	digits := v % 100_000_000
	return fmt.Sprintf("%c%c-%04d-%04d", 'A'+byte(letters/26), 'A'+byte(letters%26), digits/10_000, digits%10_000)
}

// NormalizeAvatarCode strips hyphens and whitespace and uppercases ASCII
// letters so typed codes ("dw-0345-1404", "DW03451404", "10-01") compare cleanly.
func NormalizeAvatarCode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// IsAvatarCode reports whether s has the exact AA-DDDD-DDDD format.
func IsAvatarCode(s string) bool {
	if len(s) != 12 || s[2] != '-' || s[7] != '-' {
		return false
	}
	if s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' {
		return false
	}
	for _, i := range []int{3, 4, 5, 6, 8, 9, 10, 11} {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// IDForAvatarCode inverts AvatarCodeForID for an Avatar Code (accepting hyphens, spaces, or lowercase such as
// "SP-4096-1550", "sp-4096-1550", or "SP40961550") and returns the decimal avatar id. Returns ("", false) when s is
// not a 10-character AA+8-digit Avatar Code or maps to id 0.
func IDForAvatarCode(s string) (string, bool) {
	norm := NormalizeAvatarCode(s)
	if len(norm) != 10 {
		return "", false
	}
	if norm[0] < 'A' || norm[0] > 'Z' || norm[1] < 'A' || norm[1] > 'Z' {
		return "", false
	}
	for i := 2; i < 10; i++ {
		if norm[i] < '0' || norm[i] > '9' {
			return "", false
		}
	}
	digits, err := strconv.ParseUint(norm[2:], 10, 64)
	if err != nil {
		return "", false
	}
	letters := uint64(norm[0]-'A')*26 + uint64(norm[1]-'A')
	v := letters*100_000_000 + digits
	diff := (v + avatarCodeMod - avatarCodeAdd) % avatarCodeMod
	hi, lo := bits.Mul64(diff, avatarCodeInv)
	_, id := bits.Div64(hi, lo, avatarCodeMod)
	if id == 0 {
		return "", false
	}
	return strconv.FormatUint(id, 10), true
}
