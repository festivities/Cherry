package economy

import (
	"fmt"
	"time"

	"cherry/internal/itemcode"
	"cherry/internal/store"
)

// Staff mail (PLAN Roadmap 8, staff panel phase 5). The loopback tool (/admin/mail) and the staff panel send the same mail: one
// attachment (gems, cash, face tickets or one sellable item: the postbox has no other kind) and the text. A send to one player
// goes to that account's mailbox; a send to every account is one save, and the staff panel's send is kept under its send id
// (store.MailSend), so the same send id cannot send twice.

// MailOrder is one staff mail. Amount is for the currency types, Item for item; Message is at most 500 bytes; Days is the
// expiry (0 = rewards.json's default, at most 3650).
type MailOrder struct {
	Type    string
	Amount  int64
	Item    string
	Message string
	Days    int
}

// Check validates o the way the loopback tool always has: a known attachment, an amount within rewards.json's maximum or an item
// code the catalog sells, a message of at most 500 bytes and an expiry of 0 to 3650 days. A refusal is a store.ErrBadInput.
func (o MailOrder) Check() error {
	switch {
	case !validMailType(o.Type):
		return fmt.Errorf("%w: the attachment is gems, cash, faceTickets or item", store.ErrBadInput)
	case o.Type == store.MailTypeItem && !validMailPayload(o.Type, o.Amount, o.Item):
		return fmt.Errorf("%w: the item code is not a sellable item in the catalog", store.ErrBadInput)
	case o.Type != store.MailTypeItem && !validMailPayload(o.Type, o.Amount, o.Item):
		return fmt.Errorf("%w: the amount is a whole number from 1 to %d", store.ErrBadInput, ActiveRewards().Mail.MaxAmount)
	case len(o.Message) > 500:
		return fmt.Errorf("%w: the message is at most 500 bytes", store.ErrBadInput)
	case o.Days < 0 || o.Days > 3650:
		return fmt.Errorf("%w: the expiry is 0 (the default) to 3650 days", store.ErrBadInput)
	}
	return nil
}

// MailExpiry is the expiry in days a mail of days gets: days, or rewards.json's default for 0.
func MailExpiry(days int) int {
	if days == 0 {
		return ActiveRewards().Mail.DefaultDays
	}
	return days
}

// days is the expiry in days a send of o gets.
func (o MailOrder) days() int { return MailExpiry(o.Days) }

// amount and item are what the attachment carries: an item order has no amount, a currency order no item.
func (o MailOrder) amount() int64 {
	if o.Type == store.MailTypeItem {
		return 0
	}
	return o.Amount
}

func (o MailOrder) item() string {
	if o.Type == store.MailTypeItem {
		return o.Item
	}
	return ""
}

// rowAs is the mailbox row of o sent as senderAid/senderName (empty senderAid uses MailSender()).
func (o MailOrder) rowAs(senderAid, senderName string) store.MailRow {
	if senderAid == "" {
		senderName = MailSender()
	}
	return store.MailRow{
		Type: o.Type, Amount: o.amount(), Item: o.item(), Message: o.Message,
		Sender: senderName, SenderAid: senderAid,
	}
}

// row is the mailbox row of o with the default staff sender.
func (o MailOrder) row() store.MailRow { return o.rowAs("", "") }

// mailSenderLocked resolves player (a row id, >0) as a "Send as" avatar. Caller holds store.AccountsMu.
func mailSenderLocked(player int64) (aid, name string, err error) {
	if player <= 0 {
		return "", MailSender(), nil
	}
	acc := store.PlayerAccountLocked(player)
	if acc == nil {
		return "", "", store.ErrNoPlayer
	}
	if acc.Aid == "" || acc.Aid == "0" || acc.Name == "" {
		return "", "", fmt.Errorf("%w: player #%d has no avatar to send as", store.ErrBadInput, player)
	}
	return acc.Aid, acc.Name, nil
}

// MailSenderAccount validates player (a row id) as a "Send as" avatar and returns its avatar id and name.
func MailSenderAccount(player int64) (aid, name string, err error) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	return mailSenderLocked(player)
}

// DeliverMailLocked appends row to the mailbox of each account in targets, expiring in days from now. A full mailbox gets nothing.
// It returns how many got it. The caller holds store.AccountsMu, keeps a copy of the accounts (snapshotAccounts) and restores
// them when its save fails.
func DeliverMailLocked(targets []*store.Account, row store.MailRow, days int, now time.Time) int {
	sent := 0
	for _, a := range targets {
		if addMailLocked(a, row, days, now) {
			sent++
		}
	}
	return sent
}

// snapshotAccounts copies each account, for a restore after a failed save.
func snapshotAccounts(targets []*store.Account) []store.Account {
	prevs := make([]store.Account, len(targets))
	for i, a := range targets {
		prevs[i] = *a
	}
	return prevs
}

// restoreAccounts puts back the copies snapshotAccounts made.
func restoreAccounts(targets []*store.Account, prevs []store.Account) {
	for i, a := range targets {
		*a = prevs[i]
	}
}

// SpeciesScope returns "human" for a human-only clothing item (CU...), "animal" for an animal-only clothing
// item (CA...), or "" when the order fits every avatar (currencies, furniture, pets, Garden items).
func (o MailOrder) SpeciesScope() string {
	if o.Type != store.MailTypeItem {
		return ""
	}
	human := itemcode.Fits(false, o.Item)
	animal := itemcode.Fits(true, o.Item)
	switch {
	case human && !animal:
		return "human"
	case animal && !human:
		return "animal"
	default:
		return ""
	}
}

// fitsAccount reports whether acc can receive o: currencies and non-clothing items fit every account; clothing
// items (CU... human, CA... animal) fit only avatars of that species (itemcode.Fits). An account that has no avatar
// yet (no gender) has no species and gets no clothing.
func (o MailOrder) fitsAccount(acc *store.Account) bool {
	if o.SpeciesScope() == "" {
		return true
	}
	return acc.Gender != "" && itemcode.Fits(acc.Gender == "ANIMAL", o.Item)
}

// mailTargetsLocked returns the accounts that a staff mail to player (a row id, or 0 for every matching account)
// reaches. Caller holds store.AccountsMu.
func mailTargetsLocked(player int64, order MailOrder) ([]*store.Account, error) {
	if player > 0 {
		acc := store.PlayerAccountLocked(player)
		if acc == nil {
			return nil, store.ErrNoPlayer
		}
		if !order.fitsAccount(acc) {
			is := "a human avatar"
			switch acc.Gender {
			case "ANIMAL":
				is = "an animal avatar"
			case "":
				is = "an account without an avatar"
			}
			return nil, fmt.Errorf("%w: player #%d is %s and cannot wear %s", store.ErrBadInput, player, is, order.Item)
		}
		return []*store.Account{acc}, nil
	}
	all := store.AllAccountsLocked()
	targets := make([]*store.Account, 0, len(all))
	for _, a := range all {
		if order.fitsAccount(a) {
			targets = append(targets, a)
		}
	}
	if len(targets) == 0 {
		if scope := order.SpeciesScope(); scope != "" {
			return nil, fmt.Errorf("%w: there are no %s accounts to mail", store.ErrBadInput, scope)
		}
		return nil, fmt.Errorf("%w: there are no accounts to mail", store.ErrBadInput)
	}
	return targets, nil
}

// MailRecipients is how many accounts a send of order to player (a row id) or, with player 0, to every matching
// account reaches. Clothing items (CU.../CA...) automatically target only avatars of that species.
func MailRecipients(player int64, order MailOrder) (int, error) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	targets, err := mailTargetsLocked(player, order)
	if err != nil {
		return 0, err
	}
	return len(targets), nil
}

// StaffMail is one staff send: its order, its target (the player's row id, or 0 for every account), optional
// SenderPlayer (a row id to send as that player's avatar; 0 = default staff sender), the send id the form carried,
// the reason and the actor, and Expect, the recipients the reviewer was shown.
type StaffMail struct {
	SendID        string
	Player        int64
	SenderPlayer  int64
	Order         MailOrder
	Expect        int
	Actor, Reason string
}

// SendStaffMail sends m once. A send id already kept returns that send with sent false and changes nothing. Otherwise the mail
// goes to the target's mailboxes (a full mailbox gets none), and the mailboxes, the send row and its audit row are one save: a
// save that fails leaves every account as it was. A target that no longer has m.Expect accounts is refused, so the send is the
// one the reviewer saw. The reason is trimmed and checked (store.CleanStaffReason); the audit action is "mail".
func SendStaffMail(m StaffMail, now time.Time) (rec store.MailSend, sent bool, err error) {
	if err := m.Order.Check(); err != nil {
		return store.MailSend{}, false, err
	}
	reason, err := store.CleanStaffReason(m.Reason)
	if err != nil {
		return store.MailSend{}, false, err
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	if kept, found, err := store.MailSendLocked(m.SendID); err != nil || found {
		return kept, false, err
	}
	senderAid, senderName, err := mailSenderLocked(m.SenderPlayer)
	if err != nil {
		return store.MailSend{}, false, err
	}
	targets, err := mailTargetsLocked(m.Player, m.Order)
	if err != nil {
		return store.MailSend{}, false, err
	}
	target := store.AllPlayersTarget
	if m.Player > 0 {
		target = store.PlayerTarget(m.Player)
	}
	if len(targets) != m.Expect {
		return store.MailSend{}, false, fmt.Errorf("%w: %d accounts now, %d when the mail was reviewed: review it again",
			store.ErrBadInput, len(targets), m.Expect)
	}
	prevs := snapshotAccounts(targets)
	sentTo := DeliverMailLocked(targets, m.Order.rowAs(senderAid, senderName), m.Order.days(), now)
	if sentTo == 0 {
		return store.MailSend{}, false, fmt.Errorf("%w: every mailbox is full", store.ErrBadInput)
	}
	rec = store.MailSend{
		SendID: m.SendID, Created: now.UTC().Format(time.RFC3339), Actor: m.Actor, Target: target,
		Recipients: int64(sentTo), Skipped: int64(len(targets) - sentTo), Kind: m.Order.Type, Amount: m.Order.amount(),
		Item: m.Order.item(), Message: m.Order.Message, ExpiresDays: int64(m.Order.days()), Reason: reason,
		SenderAid: senderAid, SenderName: senderName,
	}
	if err := store.SaveMailSendLocked(rec, targets...); err != nil {
		restoreAccounts(targets, prevs)
		return store.MailSend{}, false, err
	}
	aids := make([]string, len(targets))
	for i, a := range targets {
		aids[i] = a.Aid
	}
	go func() { // after the unlock; a mail to everyone writes to every player online
		for _, aid := range aids {
			store.PushNewsAlert(aid, store.NewsAlert{Type: "POSTBOX_RECEIVE", Actor: senderAid, ActorName: senderName})
		}
	}()
	return rec, true, nil
}
