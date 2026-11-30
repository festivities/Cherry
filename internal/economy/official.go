package economy

import (
	"fmt"

	"cherry/data"
	"cherry/internal/opdata"
	"cherry/internal/store"
)

// OfficialConfig is data/official.json: the owner's official accounts (AGENTS "Operator-editable fabricated content").
// Hot: the brand list and the GM rule read it on every use, so a publish is live at once. The list is not checked against
// the account table at load: an account that is missing or banned is skipped when it is served, so a deleted account never
// stops a start.
type OfficialConfig struct {
	opdata.Provenance
	Accounts []OfficialAccount `json:"accounts"`
}

// OfficialAccount is one official account: its avatar id, its place in the Official tab (1 to 10, the client's bucket
// limit), the https homepage its profile button opens ("" = no button) and per-account behaviour toggles.
//
// Only OfficialProfile controls whether the client shows the Homepage button: NaProfilePopupData::InitProfileOwnerType
// (0x21e0128) selects the brand profile layout (mode 2, which adds buttons 85 Diary and 113 Homepage) only when
// GET /v4/profile/<aid> returns result.bot == true. OfficialOwnProfile, ShowBirthday and AutoAccept do not affect
// Homepage visibility.
type OfficialAccount struct {
	Aid                string `json:"aid"`
	Order              int    `json:"order"`
	Homepage           string `json:"homepage"`
	OfficialProfile    *bool  `json:"official_profile,omitempty"`     // default true: sends bot=true on /v4/profile/<aid> for viewers (required for Homepage button)
	OfficialOwnProfile *bool  `json:"official_own_profile,omitempty"` // default true: also sends bot=true when viewing own profile (shield badge, hides own stats strip)
	ShowBirthday       *bool  `json:"show_birthday,omitempty"`        // default true: sends useBrthYn=true on /v4/profile/<aid> so Avatar Birthday stays visible when bot=true
	AutoAccept         bool   `json:"auto_accept,omitempty"`          // default false: auto-accepts POST /v4/friend/apply/ toward this official account
}

// OfficialProfileEnabled reports whether GET /v4/profile/<aid> uses the official (bot=true) profile mode.
// Omitted defaults to true so the profile Homepage button is shown out of the box.
func (a OfficialAccount) OfficialProfileEnabled() bool {
	return a.OfficialProfile == nil || *a.OfficialProfile
}

// OfficialOwnProfileEnabled reports whether viewing this account's own profile also sends bot=true
// (when OfficialProfileEnabled is true). Omitted defaults to true.
func (a OfficialAccount) OfficialOwnProfileEnabled() bool {
	return a.OfficialOwnProfile == nil || *a.OfficialOwnProfile
}

// ShowBirthdayEnabled reports whether GET /v4/profile/<aid> sends useBrthYn=true when bot=true so Avatar Birthday stays visible.
// Omitted defaults to true.
func (a OfficialAccount) ShowBirthdayEnabled() bool {
	return a.ShowBirthday == nil || *a.ShowBirthday
}

// maxOfficialAccounts bounds the list.
const maxOfficialAccounts = 50

var officialFile = opdata.NewHot("official.json", data.OfficialJSON, checkOfficialConfig, nil)

// OfficialAccounts is the listed official accounts in document order (never nil).
func OfficialAccounts() []OfficialAccount {
	if list := officialFile.Get().Accounts; list != nil {
		return list
	}
	return []OfficialAccount{}
}

// OfficialAidSet is the avatar ids of the listed official accounts, as a set (never nil).
func OfficialAidSet() map[string]bool {
	list := OfficialAccounts()
	set := make(map[string]bool, len(list))
	for _, a := range list {
		set[a.Aid] = true
	}
	return set
}

// OfficialAccountByAid returns the listed official account for aid, if any.
func OfficialAccountByAid(aid string) (OfficialAccount, bool) {
	for _, a := range OfficialAccounts() {
		if a.Aid == aid {
			return a, true
		}
	}
	return OfficialAccount{}, false
}

func checkOfficialConfig(c *OfficialConfig) error {
	if err := c.CheckOrigin(opdata.OriginCherry); err != nil {
		return err
	}
	if len(c.Accounts) > maxOfficialAccounts {
		return fmt.Errorf("accounts must hold at most %d entries", maxOfficialAccounts)
	}
	seen := make(map[string]bool, len(c.Accounts))
	for i, a := range c.Accounts {
		switch {
		case !store.ValidAvatarID(a.Aid) || a.Aid == "0":
			return fmt.Errorf("accounts[%d].aid %q must be a decimal avatar id", i+1, a.Aid)
		case seen[a.Aid]:
			return fmt.Errorf("accounts[%d].aid %s is listed twice", i+1, a.Aid)
		case a.Order < 1 || a.Order > 10:
			return fmt.Errorf("accounts[%d].order must be 1 to 10, got %d", i+1, a.Order)
		}
		if a.Homepage != "" {
			if err := CheckBrowserURL(a.Homepage); err != nil {
				return fmt.Errorf("accounts[%d].homepage %w", i+1, err)
			}
		}
		seen[a.Aid] = true
	}
	return nil
}
