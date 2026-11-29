package lpn

import (
	"log"
	"strconv"
	"time"

	"cherry/internal/economy"
	"cherry/internal/store"
)

// Garden furniture NPCs and the footprint pad (static, libgame.so 10.1; REFERENCE "Garden NPCs and footprints").
//
// The original server placed every Garden's house, mailbox, Warp Stone and footprint pad as NPCs (the map packs hold
// none of them): GardenNpc entries in the room-enter and relay-start NPC lists, each with its npc_index and a host
// item that the client places at the NPC's tile (NaGardenNpcManager::CreateInteriorNpc 0x1f78a64, base PlacedInterior;
// the same path as the essence and ore spots). The client does the rest on a tap:
//
//	house      0x3020001  NaGardenInNpcHouse::DoInteriorInteraction 0x1f46838: My Room in your own Garden, else the
//	                      owner's room (scene 304)
//	mailbox    0x3020002  NaGardenInNpcMailBox 0x1f47024: the gift Postbox (popup 65) in your own Garden, else toast
//	                      12017 "Check your Mailbox from My Garden!"; the letter icon (button 501) follows postbox/exist
//	Warp Stone 0x3020003  NaGardenInNpcSummonStone 0x1edc080: the Square entrance (playhome/games/lp_sq); 12002
//	                      "Warp Stone", 9421 "Tap the yellow Warpstone to visit the Square!"
//	footprints 0x302000A  NaGardenInNpcFootSteps: tapping its bubble (button 701 for a visitor, 702 for the owner) walks the
//	                      hero there (MoveStopInteriorInteraction 0x1fce700), which sends ch_footprint_req (36)
//	                      {owner_aid#1}. Reply hc_footprint_res (42) {result#1, info#2 FootprintIconInfo, list#3
//	                      repeated FootprintInfo, quest_progress_popup#4, quest_reward#5} (MergePartialFromCodedStream
//	                      0x27d4ddc), read by NaGardenInNpcFootSteps::MsgProc 0x1fbc824 (SbMsg 10991):
//	                        result 0 in your own Garden: the visitor list popup 195 (NaFootStampVisitListPopup) with
//	                          list#3; its rows offer Visit (idx42, garden_validate.go), Heart and the profile;
//	                        result 0 elsewhere: SetIconInfo(info#2), then the hero jumps and icon_effect/
//	                          62_foot_stamp_get_quest plays over the owner (PlayFootStampSuccessAction 0x1f488a0);
//	                        result 200707: toast 12042 "You can leave Footprints after %s." with info#2 reset time;
//	                        any other result: nothing but the indicator closing.
//	                      hc_room_relaystart_res f5 (NaGardenEnterConnector 12892, always applied, absent = zeros) and
//	                      hc_footprint_icon_update_push (43) {footprint_info#1} set the pad's bubble.
//
// FootprintIconInfo (0x276e36c): view_icon_status#1 varint (non-zero shows the bubble), new_footprint_count#2 varint
// (the owner's badge; the owner's bubble shows only while it is above 0), last_user_profile#3 PlayerProfileInfo
// (profile#4 is the owner's bubble picture), footprint_reset_time#4 varint, Unix SECONDS (TimeToHourMin multiplies by
// 1000). FootprintInfo (0x276eb10): is_reddot#1 varint, user_profile#2 PlayerProfileInfo, footprints_time#3 varint
// Unix seconds (the row shows the time since), message_id#4 varint (the row shows string message_id - 1).
const (
	gardenFootprintReq      = 36
	gardenFootprintRes      = 42
	gardenFootprintIconPush = 43

	footprintAlreadyResult = 200707 // the only refusal with its own client message (the reset-time toast)
	footprintRefusedResult = 1      // any other non-zero result just closes the client's indicator [I]
)

// gardenDecor are the Garden's fixed NPCs besides the gathering spots, the same on every map. The host items are the
// starter set (the only house, mailbox, Warp Stone and footprint items in the oldest backup, lpbackup; originals). The
// tiles are Cherry's pick: ground that is free on all maps of gardens.json (no object, walkability grid 0, one tile of
// margin, off the spawns and the spots), right of the spawn, the pad beside the mailbox. hostIdx stays 0: PlacedInterior
// replaces the link key (garden_gather.go).
var gardenDecor = []gardenSpot{
	{serial: 104, npcIndex: 0x3020001, host: "GUHO00005", x: 44, y: 41}, // house, 8x8
	{serial: 105, npcIndex: 0x3020002, host: "GUMB00001", x: 40, y: 37}, // mailbox, 2x2
	{serial: 106, npcIndex: 0x302000A, host: "GUFS00002", x: 37, y: 37}, // footprint pad, 2x2
	{serial: 107, npcIndex: 0x3020003, host: "GUSS00002", x: 43, y: 37}, // Warp Stone, 2x2
}

// footprintIconInfo is the pad's FootprintIconInfo for viewer in owner's Garden at now. A visitor sees the bubble until
// leaving today's footprint; the owner sees it while there are unseen footprints, with the newest unseen visitor's picture.
func footprintIconInfo(owner, viewer uint64, now time.Time) []byte {
	stamped, unseen, last := economy.FootprintPad(strconv.FormatUint(owner, 10), strconv.FormatUint(viewer, 10), now)
	view, count := !stamped, 0
	if viewer == owner {
		view, count = unseen > 0, unseen
	} else if !gardenOwnerExists(owner) {
		view = false // a Garden with no avatar behind it (seen live: aid 1145205883351836906) takes no footprints
	}
	b := pbVar(nil, 1, squareBool(view))
	b = pbVar(b, 2, uint64(count))
	if viewer == owner && last != "" {
		if aid, err := strconv.ParseUint(last, 10, 64); err == nil {
			b = pbLen(b, 3, playerProfileInfo(aid))
		}
	}
	return pbVar(b, 4, uint64(economy.FootprintResetUnix(now)))
}

// gardenFootprintRelay is relay start's footprint_info (f5) for viewer.
func gardenFootprintRelay(viewer, owner uint64, now time.Time) []byte {
	return pbLen(nil, 5, footprintIconInfo(owner, viewer, now))
}

// footprintInfo is one visitor-list row (GAMEBASE::FootprintInfo); ok is false for a visitor whose avatar is gone.
func footprintInfo(f store.GardenFootprint) ([]byte, bool) {
	aid, err := strconv.ParseUint(f.Aid, 10, 64)
	if err != nil {
		return nil, false
	}
	if _, ok := store.AccountByAvatarID(f.Aid); !ok {
		return nil, false
	}
	b := pbVar(nil, 1, squareBool(f.New))
	b = pbLen(b, 2, playerProfileInfo(aid))
	b = pbVar(b, 3, uint64(max(f.Time, 0)))
	return pbVar(b, 4, uint64(f.Msg)), true
}

// gardenFootprintReply answers ch_footprint_req from viewer, who is in owner's Garden. It reports whether a new
// footprint was left (the caller then tells the owner and credits the quest).
func gardenFootprintReply(viewer, owner uint64, data []byte, now time.Time, logger *log.Logger) ([]byte, bool) {
	target, _ := protobufUintField(data, 1)
	if viewer == 0 || owner == 0 || target != owner {
		logger.Printf("GARDEN footprint aid=%d owner=%d target=%d result=%d", viewer, owner, target, footprintRefusedResult)
		return pbVar(nil, 1, footprintRefusedResult), false
	}
	if viewer == owner {
		body := pbLen(pbVar(nil, 1, 0), 2, footprintIconInfo(owner, owner, now)) // the bubble before the list marks them seen
		rows := 0
		for _, f := range economy.OpenFootprints(strconv.FormatUint(owner, 10)) {
			if row, ok := footprintInfo(f); ok {
				body = pbLen(body, 3, row)
				rows++
			}
		}
		logger.Printf("GARDEN footprint list aid=%d rows=%d", owner, rows)
		return body, false
	}
	var result uint64
	switch economy.LeaveFootprint(strconv.FormatUint(viewer, 10), strconv.FormatUint(owner, 10), now) {
	case economy.FootprintLeft:
	case economy.FootprintAlready:
		result = footprintAlreadyResult
	default:
		result = footprintRefusedResult
	}
	logger.Printf("GARDEN footprint aid=%d owner=%d result=%d", viewer, owner, result)
	return pbLen(pbVar(nil, 1, result), 2, footprintIconInfo(owner, viewer, now)), result == 0
}

// gardenFootprintHandle answers one ch_footprint_req on the Garden tunnel. A new footprint updates the owner's bubble
// when the owner is in their own Garden (push 43), sends the owner the "%s has left Footprints!" banner, and credits the
// viewer's "footprint" quest, whose notice goes out at once.
func gardenFootprintHandle(conn *lockedConn, frame []byte, viewer, owner uint64, logger *log.Logger) error {
	now := economy.NowFunc()
	body, left := gardenFootprintReply(viewer, owner, frame[12:], now, logger)
	if _, err := conn.Write(squareFrame(frame[1], frame[2:10], gardenFootprintRes, body)); err != nil || !left {
		return err
	}
	gardensMu.Lock()
	ov := gardenByAid[owner]
	if ov != nil && ov.owner != owner {
		ov = nil
	}
	gardensMu.Unlock()
	if ov != nil {
		gardenSend(ov, logger, gardenFootprintIconPush, pbLen(nil, 1, footprintIconInfo(owner, owner, now)))
	}
	viewerAid := strconv.FormatUint(viewer, 10)
	PushFootprintNoti(strconv.FormatUint(owner, 10), viewerAid, accountDisplayName(viewerAid))
	MarkQuest(viewer, "footprint")
	return gardenQuestNotify(conn, frame, takeQuestNotices(viewer), takeMoneySync(viewer), logger)
}
