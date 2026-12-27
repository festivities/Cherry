package economy

import (
	"log"
	"slices"
	"strconv"
	"time"

	"cherry/internal/store"
)

// Hearts (Economy Phase D leftover). An avatar sends hearts over TLUP event 102 (the Garden
// heart button, profile, diary and ranking buttons). A sender may send hearts.base hearts on one
// game day (06:00 JST, like the quests); past that each extra heart it holds (Extra, staff grants)
// is spent for one more. The hearts.quest-th heart of the day completes the hearts quest (row 9005)
// and credits hearts.reward_gems and hearts.reward_cash once (rewards.json). Sending to the same
// target is gated by a per-target cooldown (hearts.cooldown_minutes, default 1440 = 24 hours).
// Wire notes: %TEMP%\opencode\cherry\phaseDE-20261022\hearts.md.

// HeartBase is the hearts a sender may send per game day without extra hearts.
func HeartBase() int64 { return ActiveRewards().Hearts.Base }

// HeartQuestCount is the hearts sent in one game day that complete the hearts quest (checkRewards keeps
// it from 1 to HeartBase).
func HeartQuestCount() int64 { return ActiveRewards().Hearts.Quest }

// HeartRewardGems is the Gems credited once a day with the HeartQuestCount-th heart.
func HeartRewardGems() int64 { return ActiveRewards().Hearts.RewardGems }

// HeartRewardCash is the Cash credited once a day with the HeartQuestCount-th heart.
func HeartRewardCash() int64 { return ActiveRewards().Hearts.RewardCash }

// HeartCooldownMinutes is the per-target heart cooldown in minutes (default 1440 = 24 hours; 0 = off).
func HeartCooldownMinutes() int {
	if m := ActiveRewards().Hearts.CooldownMinutes; m != nil {
		return *m
	}
	return defaultHeartCooldownMinutes
}

// HeartCooldown is the per-target cooldown between hearts from the same sender to the same target.
func HeartCooldown() time.Duration {
	return time.Duration(HeartCooldownMinutes()) * time.Minute
}

// heartRecord returns acc's heart record for day. A record from another day keeps Received, Extra,
// and active per-target SentAt timestamps.
func heartRecord(acc *store.Account, day int64) store.Hearts {
	if acc.Hearts == nil {
		return store.Hearts{Day: day}
	}
	if acc.Hearts.Day != day {
		return store.Hearts{Day: day, Received: acc.Hearts.Received, Extra: acc.Hearts.Extra, SentAt: acc.Hearts.SentAt}
	}
	return *acc.Hearts
}

// heartOnCooldownLocked reports whether acc sent a heart to target within the configured per-target
// cooldown window as of now. Caller holds AccountsMu.
func heartOnCooldownLocked(acc *store.Account, target string, now time.Time) bool {
	cdSec := int64(HeartCooldown() / time.Second)
	if cdSec <= 0 || acc == nil || acc.Hearts == nil {
		return false
	}
	ts, ok := acc.Hearts.SentAt[target]
	return ok && ts > 0 && ts+cdSec > now.Unix()
}

// heartExtra is acc's extra hearts to send (a lifetime count, 0 for none).
func heartExtra(acc *store.Account) int64 {
	if acc.Hearts == nil {
		return 0
	}
	return acc.Hearts.Extra
}

// heartTargetLocked finds a heart target: an existing account (nil account for the synthetic
// Friend, which has no record) and whether the aid is valid at all. Caller holds accountsMu.
func heartTargetLocked(aid string) (*store.Account, bool) {
	if acc := store.AccountByAidLocked(aid); acc != nil {
		return acc, true
	}
	return nil, aid == store.FriendAID
}

// HeartSend counts one heart from sender to target at now. sent is whether it counted; questDone is
// whether it was the day's HeartQuestCount-th heart, which completes the hearts quest. It returns
// false, false and changes nothing for an unknown sender, an unknown target, a self-target, or a
// sender with no daily heart and no extra heart left today. Past HeartBase a heart spends one extra
// heart. A counted heart bumps the target's received total and sender list (real accounts only). The
// HeartQuestCount-th heart of the day credits the reward once. A failed save or ledger change rolls
// both accounts back.
func HeartSend(sender, target string, now time.Time) (sent, questDone bool) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(sender)
	tgt, valid := heartTargetLocked(target)
	if acc == nil || !valid || sender == target || store.BlockedBetweenLocked(sender, target) {
		return false, false
	}
	return sendHeartLocked(acc, tgt, target, now, func() {
		th := heartRecord(tgt, AttendDayKey(now))
		th.Received++
		th.From = append(slices.Clone(th.From), sender)
		if len(th.From) > ActiveRewards().Hearts.FromLimit {
			th.From = th.From[len(th.From)-ActiveRewards().Hearts.FromLimit:]
		}
		tgt.Hearts = &th
		store.AppendNewsAlertLocked(tgt, store.NewsAlert{
			Type:      "HEART_RECEIVE",
			At:        now.UnixMilli(),
			Actor:     sender,
			ActorName: acc.Name,
		})
	})
}

// PetHeart is the outcome of one heart to a pet: whether it counted, whether it completed the hearts quest, the pet's
// lifetime hearts, and the sender's day as quest/status shows it (Used of Base).
type PetHeart struct {
	Sent, QuestDone      bool
	Owner, Name          string // the pet's owner and the pet's name, when Sent
	Received, Used, Base int64
}

// PetHeartSend counts one heart from sender to the adopted pet petID at now, under HeartSend's rules: the same daily
// allowance, extra hearts, quest and blocks, and the per-target cooldown for each pet. The client offers the button on
// the sender's own pets too, so those count as well.
func PetHeartSend(sender string, petID int64, now time.Time) PetHeart {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	r := PetHeart{Base: HeartBase()}
	acc := store.AccountByAidLocked(sender)
	if acc == nil {
		return r
	}
	for _, owner := range store.AllAccountsLocked() {
		i := slices.IndexFunc(owner.Pets, func(p store.PetItem) bool { return p.ID == petID })
		if i < 0 {
			continue
		}
		if !store.BlockedBetweenLocked(sender, owner.Aid) {
			r.Sent, r.QuestDone = sendHeartLocked(acc, owner, "pet:"+strconv.FormatInt(petID, 10), now, func() {
				owner.Pets = slices.Clone(owner.Pets)
				owner.Pets[i].Hearts++
			})
		}
		if r.Sent {
			r.Owner, r.Name = owner.Aid, owner.Pets[i].Name
		}
		r.Received = owner.Pets[i].Hearts
		break
	}
	rec := heartRecord(acc, AttendDayKey(now))
	r.Used = max(r.Base-max(r.Base-rec.Sent, 0)-rec.Extra, 0)
	return r
}

// sendHeartLocked spends one of acc's hearts on the target key (the cooldown's name for it) and runs credit, which adds
// the heart to tgt (nil for the synthetic Friend: no credit; acc itself for a heart to one's own pet). Results and
// rollback as HeartSend. Caller holds AccountsMu.
func sendHeartLocked(acc, tgt *store.Account, key string, now time.Time, credit func()) (sent, questDone bool) {
	if heartOnCooldownLocked(acc, key, now) {
		return false, false
	}
	day := AttendDayKey(now)
	rec := heartRecord(acc, day)
	if rec.Sent >= HeartBase() {
		if rec.Extra == 0 {
			return false, false
		}
		rec.Extra--
	}
	prevAcc := *acc
	var prevTgt store.Account
	if tgt != nil {
		prevTgt = *tgt
		credit()
	}
	restore := func() {
		*acc = prevAcc
		if tgt != nil {
			*tgt = prevTgt
		}
	}
	rec.Sent++
	if cdSec := int64(HeartCooldown() / time.Second); cdSec > 0 {
		nowSec := now.Unix()
		sentAt := make(map[string]int64, len(rec.SentAt)+1)
		for k, ts := range rec.SentAt {
			if ts > 0 && ts+cdSec > nowSec {
				sentAt[k] = ts
			}
		}
		sentAt[key] = nowSec
		rec.SentAt = sentAt
	} else {
		rec.SentAt = nil
	}
	acc.Hearts = &rec
	questDone = rec.Sent == HeartQuestCount()
	var lines []store.LedgerLine
	if questDone && (HeartRewardGems() != 0 || HeartRewardCash() != 0) {
		var err error
		lines, err = store.SpendLocked(acc, store.LedgerDeltas{Gems: HeartRewardGems(), Cash: HeartRewardCash()}, "heart:"+questDate(day))
		if err != nil {
			restore()
			log.Printf("cherry: heart reward failed aid=%s err=%v", acc.Aid, err)
			return false, false
		}
	}
	named := []*store.Account{acc}
	if tgt != nil && tgt != acc {
		named = append(named, tgt)
	}
	if err := store.SaveLocked(lines, named...); err != nil {
		restore()
		log.Printf("cherry: heart save failed aid=%s to=%s err=%v", acc.Aid, key, err)
		return false, false
	}
	log.Printf("cherry: heart sent aid=%s to=%s sent=%d", acc.Aid, key, rec.Sent)
	return true, questDone
}

// HeartsLeft returns how many hearts aid may still send today: the daily allowance left (HeartBase
// minus sent, at least 0) plus its extra hearts. ok is false for an unknown account.
func HeartsLeft(aid string, now time.Time) (int64, bool) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return 0, false
	}
	rec := heartRecord(acc, AttendDayKey(now))
	return max(HeartBase()-rec.Sent, 0) + rec.Extra, true
}

// HeartsSentToday returns how many hearts aid has sent today, daily and extra. ok is false for an
// unknown account (0 sent).
func HeartsSentToday(aid string, now time.Time) (int64, bool) {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return 0, false
	}
	return heartRecord(acc, AttendDayKey(now)).Sent, true
}

// HeartsReceived returns aid's lifetime received-heart total (0 for an unknown account).
func HeartsReceived(aid string) int64 {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	if acc := store.AccountByAidLocked(aid); acc != nil && acc.Hearts != nil {
		return acc.Hearts.Received
	}
	return 0
}

// HeartSenders returns the sender aids that hearted aid today, oldest first (at most heartFromLimit).
func HeartSenders(aid string, now time.Time) []string {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	if acc == nil {
		return nil
	}
	return slices.Clone(heartRecord(acc, AttendDayKey(now)).From)
}

// HaveHeart is the heart/haveHeart answer: viewer may still send hearts today (a daily or an extra one).
func HaveHeart(viewer string, now time.Time) bool {
	left, ok := HeartsLeft(viewer, now)
	return ok && left > 0
}

// HeartReceivableAt reports whether viewer may send a heart to target at now: viewer is a known
// account, target is a known account or the synthetic Friend, they differ, neither blocks the
// other, and viewer has not hearted target within HeartCooldown().
func HeartReceivableAt(viewer, target string, now time.Time) bool {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(viewer)
	if acc == nil || viewer == target || store.BlockedBetweenLocked(viewer, target) || heartOnCooldownLocked(acc, target, now) {
		return false
	}
	_, valid := heartTargetLocked(target)
	return valid
}

// HeartReceivable reports whether viewer may send a heart to target at NowFunc().
func HeartReceivable(viewer, target string) bool {
	return HeartReceivableAt(viewer, target, NowFunc())
}

// HeartResetSeconds is the whole seconds from now to the next 06:00 JST game-day start, as the
// quest/status toExpire field counts them.
func HeartResetSeconds(now time.Time) int64 {
	return QuestResetMillis(now)/1000 - now.Unix()
}
