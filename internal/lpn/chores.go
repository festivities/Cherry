package lpn

import (
	"fmt"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"cherry/internal/economy"
)

// Room chores over TLUP (economy/chores.go), the carrier of the heart button (tlup_push.go). The client says which room it
// entered (ServiceId 101 Eventid 1, owner_aid; NaQuestManager::ReqRoomEnter 0x22b2ec4, which first takes every icon away),
// the server names the chores to show (command 101), the client puts each on a piece of furniture and reports the piece
// once the avatar has done it (101/3, owner_aid and item = its item code; NaQuestManager::MsgProc 0x22bac0c, message
// 10147). Its icon spins until the server answers with command 103 or 102.
const (
	tlupServiceRoom   = 101
	tlupEventEnter    = 1
	tlupEventFinished = 3

	tlupQuestCommandChoreDone = 103 // icon away, happy action, Gem effect, the quest's progress; needs all four params
	tlupQuestCommandChoreGoal = 109 // the "QUEST COMPLETE" popup with the Gems, and a balance refresh

	tlupCleanQuestID = 2 // TLUP::QuestId of eQUEST_CODE 102
	tlupWaterQuestID = 3 // 103
)

// choreOffers holds the chores each player sees in the room it is in: only those pay.
// ponytail: an entry stays until the player's next room, one small slice per player since the start.
var choreOffers = struct {
	sync.Mutex
	m map[uint64][]string
}{m: map[uint64][]string{}}

func setChoreOffers(aid uint64, names []string) {
	choreOffers.Lock()
	defer choreOffers.Unlock()
	choreOffers.m[aid] = names
}

// takeChoreOffer reports whether name was shown to aid, and takes it off.
func takeChoreOffer(aid uint64, name string) bool {
	choreOffers.Lock()
	defer choreOffers.Unlock()
	i := slices.Index(choreOffers.m[aid], name)
	if i < 0 {
		return false
	}
	choreOffers.m[aid] = slices.Delete(slices.Clone(choreOffers.m[aid]), i, i+1)
	return true
}

// tlupRoomEvents returns the room enters and finished chores of a verified numbered TLUP request, in order. sender as in
// tlupPetStrokes.
func tlupRoomEvents(data []byte, sender uint64) []tlupEvent {
	if sender == 0 {
		return nil
	}
	_, events, ok := tlupClientEvents(data)
	if !ok {
		return nil
	}
	return slices.DeleteFunc(events, func(ev tlupEvent) bool {
		return ev.serviceID != tlupServiceRoom || ev.eventID != tlupEventEnter && ev.eventID != tlupEventFinished
	})
}

// tlupChoreDoneBody is command 103 for one finished chore.
func tlupChoreDoneBody(name string, r economy.ChoreReward) []byte {
	command := pbVar(nil, 2, tlupQuestCommandChoreDone)
	for _, p := range [][]byte{tlupParamStr("quest_name", name), tlupParamInt("gem_reward", r.Gems),
		tlupParamInt("quest_total_count", r.Goal), tlupParamInt("quest_count", r.Count)} {
		command = pbLen(command, 3, p)
	}
	return pbLen(nil, 1, pbLen(nil, 1, command))
}

// tlupChoreGoalBody is command 109, the popup of a finished daily chore. Never for a craving: the client has no such popup,
// and opens one without the animation that closes it (type -1, NaQuestCompletePopupLayer::ShowEffectAnimation 0x2210098).
func tlupChoreGoalBody(name string, gems int64) []byte {
	command := pbLen(pbVar(nil, 2, tlupQuestCommandChoreGoal), 3, tlupParamStr("quest_name", name))
	command = pbLen(command, 3, tlupParamInt("gem_reward", gems))
	return pbLen(nil, 1, pbLen(nil, 1, command))
}

// choreGemsDrawn are the amounts the client has a picture of for the effect over the avatar (NaQuestManager's constructor
// 0x2264fa8). For another amount it plays the effect without a number, and
// a banner of ours says it (owner, 2027-01-01).
var choreGemsDrawn = []int64{5, 10, 60, 110, 300}

// groupedNumber is n with a comma between the thousands.
func groupedNumber(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// handleRoomEvent answers one room event of aid on its TLUP session: an enter shows the room's chores, a finished chore is
// paid. syncMoney makes the client fetch its balance.
func handleRoomEvent(conn *lockedConn, session [8]byte, aid uint64, ev tlupEvent, now time.Time, syncMoney func() error, logger *log.Logger) error {
	sid := strconv.FormatUint(aid, 10)
	send := func(body []byte) error {
		_, err := conn.Write(tlupDFrame(session, tlupQuestEventMsg, body))
		return err
	}
	if ev.eventID == tlupEventEnter {
		names := economy.OfferChores(sid, now)
		setChoreOffers(aid, names)
		for _, name := range names {
			if err := send(tlupQuestActionBody(questButtonShowID, name)); err != nil {
				return err
			}
		}
		logger.Printf("cherry: chores shown aid=%d %v", aid, names)
		return nil
	}
	name := economy.ChoreOf(ev.item)
	if name == "" {
		logger.Printf("cherry: chore refused aid=%d item=%.20q", aid, ev.item) // the client's text: never more than a code's worth
		return nil
	}
	var r economy.ChoreReward
	ok := takeChoreOffer(aid, name)
	if ok {
		r, ok = economy.FinishChore(sid, name, now)
	}
	if !ok { // the icon must not spin on
		logger.Printf("cherry: chore refused aid=%d chore=%s", aid, name)
		return send(tlupQuestActionBody(questButtonHideID, name))
	}
	logger.Printf("cherry: chore done aid=%d chore=%s gems=%d count=%d/%d goal_gems=%d", aid, name, r.Gems, r.Count, r.Goal, r.GoalGems)
	if err := send(tlupChoreDoneBody(name, r)); err != nil {
		return err
	}
	paid := r.Gems + r.GoalGems
	switch {
	case paid == 0:
		return nil
	case r.Complete:
		return send(tlupChoreGoalBody(name, paid)) // names the Gems and refreshes the balance itself
	case !slices.Contains(choreGemsDrawn, paid):
		PushNotice(sid, fmt.Sprintf("+%s Gems", groupedNumber(paid)))
	}
	return syncMoney()
}

// tlupQuestRow is one QuestInfo of the TLUP quest list: a quest with a goal, a day's count and the Gems of its end.
func tlupQuestRow(id uint64, count, goal, gems int64) []byte {
	master := pbVar(pbVar(nil, 1, id), 13, uint64(goal))
	master = pbLen(master, 21, fmt.Appendf(nil, `{"display_ver":0,"completed_gem":%d,"reset_hour":0}`, gems))
	user := pbVar(pbVar(nil, 1, id), 8, uint64(max(0, min(count, goal))))
	return pbLen(pbLen(pbVar(nil, 1, id), 2, master), 3, user)
}
