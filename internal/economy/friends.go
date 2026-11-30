package economy

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"cherry/data"
	"cherry/internal/opdata"
)

// FriendsConfig is data/friends.json: the Suggested tab of Add Friends (the newbie recommend list of the buddy sync reply,
// AGENTS "Operator-editable fabricated content"). Hot: every request reads it, so a publish is live at once. The numbers are
// pointers so a missing key is an error and not a silent zero (0 is a real value for mutual_max and new_account_days).
type FriendsConfig struct {
	opdata.Provenance
	Suggested SuggestedSettings `json:"suggested"`

	rules SuggestRules // derived by checkFriendsConfig
}

// SuggestedSettings is the "suggested" object of data/friends.json.
type SuggestedSettings struct {
	MaxRows          *int    `json:"max_rows"`
	MutualMax        *int    `json:"mutual_max"`
	ActiveHours      *int    `json:"active_hours"`
	NewAccountDays   *int    `json:"new_account_days"`
	SameCountryFirst *bool   `json:"same_country_first"`
	RotateMinutes    *int    `json:"rotate_minutes"`
	MutualText       *string `json:"mutual_text"`
}

// SuggestRules is the Suggested tab's settings in use, without the pointers.
type SuggestRules struct {
	MaxRows          int
	MutualMax        int // friends-of-friends rows at most (0 = none)
	ActiveHours      int // the fill-up pool: players connected within this many hours
	NewAccountDays   int // accounts created within this many days are filled first (0 = no such rule)
	SameCountryFirst bool
	RotateMinutes    int    // the order changes every this many minutes
	MutualText       string // the intro of a friends-of-friends row: one %d for the mutual count
}

var friendsFile = opdata.NewHot("friends.json", data.FriendsJSON, checkFriendsConfig, nil)

// SuggestRulesInUse is the Suggested settings the server runs on now (hot: a publish is live at once).
func SuggestRulesInUse() SuggestRules { return friendsFile.Get().rules }

func checkFriendsConfig(c *FriendsConfig) error {
	if err := c.CheckOrigin(opdata.OriginCherry); err != nil {
		return err
	}
	s := c.Suggested
	need := func(name string, v *int, min, max int) (int, error) {
		if v == nil {
			return 0, fmt.Errorf("suggested.%s is required", name)
		}
		if *v < min || *v > max {
			return 0, fmt.Errorf("suggested.%s must be %d to %d, got %d", name, min, max, *v)
		}
		return *v, nil
	}
	var r SuggestRules
	var err error
	if r.MaxRows, err = need("max_rows", s.MaxRows, 1, 100); err != nil {
		return err
	}
	if r.MutualMax, err = need("mutual_max", s.MutualMax, 0, 100); err != nil {
		return err
	}
	if r.ActiveHours, err = need("active_hours", s.ActiveHours, 1, 168); err != nil {
		return err
	}
	if r.NewAccountDays, err = need("new_account_days", s.NewAccountDays, 0, 90); err != nil {
		return err
	}
	if r.RotateMinutes, err = need("rotate_minutes", s.RotateMinutes, 1, 1440); err != nil {
		return err
	}
	if s.SameCountryFirst == nil {
		return errors.New("suggested.same_country_first is required")
	}
	r.SameCountryFirst = *s.SameCountryFirst
	if s.MutualText == nil {
		return errors.New("suggested.mutual_text is required")
	}
	text := *s.MutualText
	switch {
	case strings.TrimSpace(text) == "":
		return errors.New("suggested.mutual_text must not be blank")
	case utf8.RuneCountInString(text) > 60:
		return errors.New("suggested.mutual_text must be at most 60 characters")
	case strings.Count(text, "%d") != 1 || strings.Count(text, "%") != 1:
		return errors.New("suggested.mutual_text must contain exactly one %d and no other %")
	}
	r.MutualText = text
	c.rules = r
	return nil
}
