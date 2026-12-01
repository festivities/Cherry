package economy

import (
	"bytes"
	"encoding/json"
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
// limit), the https homepage its profile button opens ("" = no button) and four per-account booleans. All four default
// to true when the key is omitted, AutoAccept included (owner decision 2026-12-01); an explicit null keeps the default.
// The staff editor shows every key with its value (officialFile.FullDrafts), so each boolean can be toggled there.
//
// Only OfficialProfile controls whether the client shows the Homepage button: NaProfilePopupData::InitProfileOwnerType
// (0x21e0128) selects the brand profile layout (mode 2, which adds buttons 85 Diary and 113 Homepage) only when
// GET /v4/profile/<aid> returns result.bot == true. OfficialOwnProfile, ShowBirthday and AutoAccept do not affect
// Homepage visibility.
type OfficialAccount struct {
	Aid                string `json:"aid"`
	Order              int    `json:"order"`
	Homepage           string `json:"homepage"`
	OfficialProfile    bool   `json:"official_profile"`     // sends bot=true on /v4/profile/<aid> for viewers (required for Homepage button)
	OfficialOwnProfile bool   `json:"official_own_profile"` // also sends bot=true when viewing own profile (shield badge, hides own stats strip)
	ShowBirthday       bool   `json:"show_birthday"`        // sends useBrthYn=true on /v4/profile/<aid> so Avatar Birthday stays visible when bot=true
	AutoAccept         bool   `json:"auto_accept"`          // auto-accepts POST /v4/friend/apply/ toward this official account
}

// UnmarshalJSON decodes one account with the four booleans true unless their key is present. An unknown key inside an
// account is an error, as in opdata.Decode: this method's own decoder is what keeps the outer DisallowUnknownFields
// from being skipped.
func (a *OfficialAccount) UnmarshalJSON(b []byte) error {
	type plain OfficialAccount
	p := plain{OfficialProfile: true, OfficialOwnProfile: true, ShowBirthday: true, AutoAccept: true}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return err
	}
	*a = OfficialAccount(p)
	return nil
}

// maxOfficialAccounts bounds the list.
const maxOfficialAccounts = 50

// officialFile's staff draft starts from the decoded document encoded again, so the editor shows every key (booleans
// included) with its value.
var officialFile = opdata.NewHot("official.json", data.OfficialJSON, checkOfficialConfig, nil).FullDrafts()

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
