package economy

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"cherry/internal/httpx"
	"cherry/internal/store"
)

// Economy Phase B: per-account mailbox (postbox/*) for staff giveaways.
//
// Native evidence (libgame.so arm64): GET postbox/exist -> ResPostIsExist @0x1b289b4
// (result bool, badge flag); GET postbox/list -> ResPostBoxWithPageAll @0x1a6aa04 ->
// NaPostBoxPopup::MsgProc msg 11131 -> sDataPostList::ParserJSON @0x1c2800c
// (result.{nextCursor,previousCursor,totalCount} asString, items[] of rows) and
// sDataPostList::Post::ParserJSON @0x1c0d378; POST postbox/receive/<postSeq> and
// postbox/reject/<postSeq> -> ResPostReceive/Reject @0x1a6eca8/@0x1a6ee88 (result asBool).
// The cell picks its icon and text by postType ("gem", "cash", "voucher" are built in:
// NaPostBoxUpDownCell::SetItemImage @0x19d698c, SetItemText @0x1a20748). gem/cash text is
// atoi(productData) + "GEMS"/"CASH"; voucher text is "Face Shop tickets x " +
// productDataDetail. A successful receive shows "You received N Gems" (ShowCheckPostPopup
// @0x1a293f8) and re-syncs the balance through coin/balance. expireDate and sent are
// epoch milliseconds as strings. Receive errors are HTTP errors whose errorCode maps in
// NaPostBoxPopup::MsgProc: 62102 "already expired", 62107 "You can only receive this item once".

const (
	errMailExpired     = `{"errorCode":"62102","errorMessage":"cherry: mail expired"}`
	errMailNotThere    = `{"errorCode":"62107","errorMessage":"cherry: mail already received"}`
	errMailItemMissing = `{"errorCode":"62110","errorMessage":"cherry: mail item unavailable"}`
)

func validMailType(t string) bool {
	return t == store.MailTypeGems || t == store.MailTypeCash || t == store.MailTypeTickets || t == store.MailTypeItem
}

// mailPostJSON is the native Post row. An item row names the item (productData = code, title =
// its display name, itemType ROOM/DRESS picks the receive message) and points its picture at the
// item's dp.png on the host the client called. blocked is the receiver's current Blocked list: a player
// gift from a sender on it goes out as fromBlocked, without its message; staff mail (m.Gift == false)
// always keeps its message even when sent as an avatar.
func mailPostJSON(m store.MailRow, blocked []string, sender *store.MailSenderAvatar, host string) map[string]any {
	row := m.PostRow(m.Gift && m.SenderAid != "" && slices.Contains(blocked, m.SenderAid), sender)
	if m.Type != store.MailTypeItem {
		return row
	}
	_, _, grade, _ := ItemPrice(m.Item)
	if grade != "N" {
		row["itemGradeType"] = grade
	}
	row["title"], row["itemType"] = ItemName(m.Item), itemTypeOf(m.Item)
	row["productImageUrl"] = itemImageURL(m.Item, host)
	return row
}

// receiveLocked credits one mail row: currency through the ledger, an item through grantItemLocked.
func receiveLocked(acc *store.Account, row store.MailRow) ([]store.LedgerLine, error) {
	reason := "mail receive " + strconv.FormatInt(row.Seq, 10)
	if row.Type == store.MailTypeItem {
		return grantItemLocked(acc, row.Item, reason, row.Gift)
	}
	return store.SpendLocked(acc, row.Deltas(), reason)
}

// validMailPayload checks the amount (currency) or the item code (item rows, which take no amount).
func validMailPayload(typ string, amount int64, item string) bool {
	if typ == store.MailTypeItem {
		return itemAvailable(item)
	}
	return amount >= 1 && amount <= ActiveRewards().Mail.MaxAmount
}

// liveMail returns the unexpired rows.
func liveMail(acc *store.Account, now time.Time) []store.MailRow {
	var out []store.MailRow
	for _, m := range acc.Mail {
		if m.Expires > now.UnixMilli() {
			out = append(out, m)
		}
	}
	return out
}

// UnreadMail is the POSTBOX badge count: mail has no read flag, so the unexpired rows still in the mailbox
// (unclaimed) count. Call under store.AccountsMu.
func UnreadMail(acc *store.Account, now time.Time) int { return len(liveMail(acc, now)) }

func mailNewsPostType(typ string) string {
	switch typ {
	case store.MailTypeItem:
		return "item"
	case store.MailTypeCash:
		return "cash"
	case store.MailTypeTickets:
		return "gift"
	default:
		return "gem"
	}
}

// addMailLocked appends a row to a fresh slice (rollback copies of *acc share the old one)
// and drops expired rows. It returns false when the mailbox is full.
func addMailLocked(acc *store.Account, row store.MailRow, days int, now time.Time) bool {
	rows := liveMail(acc, now)
	if len(rows) >= MailMaxRows() {
		return false
	}
	acc.NextMailSeq++
	row.Seq, row.Created = acc.NextMailSeq, now.UnixMilli()
	row.Expires = now.Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	acc.Mail = append(rows, row)
	store.AppendNewsAlertLocked(acc, store.NewsAlert{
		Type:      "POSTBOX_RECEIVE",
		At:        row.Created,
		Actor:     row.SenderAid,
		ActorName: row.Sender,
		Ref:       strconv.FormatInt(row.Seq, 10),
		Message:   row.Message,
		PostType:  mailNewsPostType(row.Type),
		Item:      row.Item,
		Expires:   row.Expires,
	})
	return true
}

func registerMailRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v4/postbox/exist", handleMailExist)
	mux.HandleFunc("/v4/postbox/list", handleMailList)
	mux.HandleFunc("/v4/postbox/receive/", handleMailReceive)
	mux.HandleFunc("/v4/postbox/reject/", handleMailReject)
}

func handleMailExist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	acc := store.SessionAccountLocked(r)
	n := 0
	if acc != nil {
		n = len(liveMail(acc, NowFunc()))
	}
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	httpx.WriteObj(w, map[string]any{"result": n > 0})
}

func handleMailList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	acc := store.SessionAccountLocked(r)
	var rows []store.MailRow
	var blocked []string
	var senders map[string]*store.MailSenderAvatar
	if acc != nil {
		rows = liveMail(acc, NowFunc())
		blocked = slices.Clone(acc.Blocked) // read under the lock, used after it
		for _, m := range rows {
			if m.SenderAid == "" || senders[m.SenderAid] != nil {
				continue
			}
			if sa := store.AccountByAidLocked(m.SenderAid); sa != nil && sa.Aid != "" && sa.Aid != "0" {
				if senders == nil {
					senders = make(map[string]*store.MailSenderAvatar)
				}
				img, _, _ := sa.ProfileImage.Fields()
				senders[m.SenderAid] = &store.MailSenderAvatar{Aid: sa.Aid, Name: sa.Name, Picture: img}
			}
		}
	}
	store.AccountsMu.Unlock()
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- { // newest first
		items = append(items, mailPostJSON(rows[i], blocked, senders[rows[i].SenderAid], r.Host))
	}
	httpx.WriteObj(w, map[string]any{"result": map[string]any{
		"nextCursor": "0", "previousCursor": "0", "totalCount": strconv.Itoa(len(items)), "items": items,
	}})
}

// findMail returns the index of postSeq in acc.mail, or -1.
func findMail(acc *store.Account, seqText string) int {
	seq, err := strconv.ParseInt(seqText, 10, 64)
	if err != nil {
		return -1
	}
	return slices.IndexFunc(acc.Mail, func(m store.MailRow) bool { return m.Seq == seq })
}

// handleMailReceive credits through the ledger and removes the row in one saved step.
func handleMailReceive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	idx := findMail(acc, strings.TrimPrefix(r.URL.Path, "/v4/postbox/receive/"))
	if idx < 0 {
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusBadRequest, errMailNotThere)
		return
	}
	prev := *acc
	row := acc.Mail[idx]
	rest := slices.Delete(slices.Clone(acc.Mail), idx, idx+1)
	now := NowFunc()
	expired := row.Expires <= now.UnixMilli()
	var lines []store.LedgerLine
	var err error
	if !expired {
		lines, err = receiveLocked(acc, row)
	}
	if errors.Is(err, errItemUnknown) { // the row stays in the mailbox for staff to fix
		*acc = prev
		store.AccountsMu.Unlock()
		log.Printf("cherry: mail item missing code=%s seq=%d", row.Item, row.Seq)
		httpx.WriteJSON(w, http.StatusBadRequest, errMailItemMissing)
		return
	}
	if err == nil {
		acc.Mail = rest
		err = store.SaveLocked(lines, acc)
	}
	if err != nil {
		*acc = prev
		store.AccountsMu.Unlock()
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	receiverAid, receiverName := acc.Aid, acc.Name
	store.AccountsMu.Unlock()
	if expired {
		httpx.WriteJSON(w, http.StatusBadRequest, errMailExpired)
		return
	}
	if row.Gift && row.SenderAid != "" && row.SenderAid != receiverAid {
		store.AddNewsAlert(row.SenderAid, store.NewsAlert{
			Type:      "POSTBOX_OPEN",
			At:        now.UnixMilli(),
			Actor:     receiverAid,
			ActorName: receiverName,
			Ref:       strconv.FormatInt(row.Seq, 10),
		})
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// handleMailReject deletes without credit; an unknown seq is an already-done success.
func handleMailReject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httpx.ServeNotFound(w)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.SessionAccountLocked(r)
	if acc == nil {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	if idx := findMail(acc, strings.TrimPrefix(r.URL.Path, "/v4/postbox/reject/")); idx >= 0 {
		prev := *acc
		acc.Mail = slices.Delete(slices.Clone(acc.Mail), idx, idx+1)
		if err := store.SaveLocked(nil, acc); err != nil {
			*acc = prev
			httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, `{"result":true}`)
}

// ---- staff tool ----

func adminLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback() && r.Method == http.MethodPost
}

func readAdminJSON(r *http.Request, dst any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	return err == nil && json.Unmarshal(raw, dst) == nil
}

// POST /admin/mail mails one account (aid) or every account ("all"):
//
//	curl -X POST http://127.0.0.1:8099/admin/mail -d "{\"aid\":\"1002\",\"type\":\"gems\",\"amount\":500,\"message\":\"Thanks for testing\",\"expiresDays\":30}"
//	curl -X POST http://127.0.0.1:8099/admin/mail -d "{\"aid\":\"all\",\"type\":\"item\",\"item\":\"CUAE00B9R\",\"message\":\"Halloween gift\"}"
//
// type is gems | cash | faceTickets | item; an item takes "item" (a sellable code) instead of amount.
// expiresDays defaults to 30.
func handleAdminMail(w http.ResponseWriter, r *http.Request) {
	if !adminLoopback(r) {
		httpx.ServeNotFound(w)
		return
	}
	var req struct {
		Aid         string `json:"aid"`
		SenderAid   string `json:"senderAid"`
		Type        string `json:"type"`
		Amount      int64  `json:"amount"`
		Item        string `json:"item"`
		Message     string `json:"message"`
		ExpiresDays int    `json:"expiresDays"`
	}
	if !readAdminJSON(r, &req) || req.Aid == "" {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	order := MailOrder{Type: req.Type, Amount: req.Amount, Item: req.Item, Message: req.Message, Days: req.ExpiresDays}
	if order.Check() != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.BadRequestBody)
		return
	}
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	senderAid, senderName := "", MailSender()
	if req.SenderAid != "" {
		sa := store.AccountByAidLocked(req.SenderAid)
		if sa == nil || sa.Aid == "" || sa.Aid == "0" || sa.Name == "" {
			httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"400","errorMessage":"cherry: unknown sender avatar"}`)
			return
		}
		senderAid, senderName = sa.Aid, sa.Name
	}
	var targets []*store.Account
	if req.Aid == "all" {
		for _, a := range store.AllAccountsLocked() {
			if order.fitsAccount(a) {
				targets = append(targets, a)
			}
		}
	} else if a := store.AccountByAidLocked(req.Aid); a != nil {
		if !order.fitsAccount(a) {
			httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"400","errorMessage":"cherry: item does not fit avatar species"}`)
			return
		}
		targets = []*store.Account{a}
	}
	if len(targets) == 0 {
		httpx.WriteJSON(w, http.StatusNotFound, httpx.UnknownSessionBody)
		return
	}
	prevs := snapshotAccounts(targets)
	sent := DeliverMailLocked(targets, order.rowAs(senderAid, senderName), order.days(), NowFunc())
	if sent == 0 {
		httpx.WriteJSON(w, http.StatusBadRequest, `{"errorCode":"400","errorMessage":"cherry: mailbox full"}`)
		return
	}
	if err := store.SaveLocked(nil, targets...); err != nil {
		restoreAccounts(targets, prevs)
		httpx.WriteJSON(w, http.StatusInternalServerError, `{"errorCode":"500"}`)
		return
	}
	httpx.WriteObj(w, map[string]any{"mailed": sent, "accounts": len(targets)})
}

// MailSender is the sender name on staff mail (rewards.json mail.sender).
func MailSender() string { return ActiveRewards().Mail.Sender }

// MailMaxRows is the mailbox size (rewards.json mail.max_rows).
func MailMaxRows() int { return ActiveRewards().Mail.MaxRows }
