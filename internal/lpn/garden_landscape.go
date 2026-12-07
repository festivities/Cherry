package lpn

import (
	"log"
	"strconv"

	"cherry/internal/economy"
)

// Garden skin editor (Edit Garden): lists the owner's owned landscapes and Garden decor items
// (agent 10 idx 4 -> 5), previews a landscape (idx 6 -> 7) and saves all changed items atomically
// (idx 5 -> 6).
//
// Wire layout (static-verified in libgame.so 10.1):
//   - NaGardenSkinEditCell::ChangeSelectItem(long long seq, unsigned int itemId, bool) (0x1fac6c4) is
//     a static method; CButtonHandler (0x1fad110) passes MyGardenItem.seq in X0.
//   - CheckChangedObject (0x1f7f2b4) -> SendSaveDataToServer (0x1fccb9c) -> ReqChangeMyGardenItem
//     (0x1fcc8e0) sends f1 repeated ChangeSeqInfo {f1 beforeSeq, f2 afterSeq} containing the exact
//     MyGardenItem.seq (= numeric item id) of every changed landscape and decor item.
//   - MAP::GardenNpc f8 carries item_seq (= equipped item numeric id) so ChangeInteriorBySequence
//     (0x1fac444) can swap each placed NPC live in the editor.
//   - Ownership, starter items and persistence live in economy/landscape.go and economy/gardendecor.go.

// gardenLandscape is one connection's editor state: the map its last successful preview named (kept as
// a fallback when a legacy save omits seqList). A change applies and clears it, and a failed preview
// clears it too.
type gardenLandscape struct {
	stem string
}

// gardenLandscapeMsg reports whether msgid is an editor request: 4 list, 5 change, 6 preview.
func gardenLandscapeMsg(msgid uint16) bool {
	switch msgid {
	case 4, 5, 6:
		return true
	}
	return false
}

// gardenLandscapeReply answers one editor request. viewer is the account on the connection, owner the
// account whose Garden it is in; only the owner changes a Garden.
func gardenLandscapeReply(msgid uint16, viewer, owner uint64, data []byte, st *gardenLandscape, logger *log.Logger) gardenMsg {
	switch msgid {
	case 4:
		return gardenLandscapeList(viewer, logger)
	case 5:
		return gardenLandscapeChange(viewer, owner, data, st, logger)
	default: // 6, the preview
		return gardenLandscapePreview(viewer, data, st, logger)
	}
}

// gardenLandscapeList is hc_my_garden_item_list_res: one MyGardenItem per owned landscape and Garden
// decor item, seq = numeric item id, itemCode = 9-char GU* code, using = true for the currently
// equipped landscape and each NPC kind's equipped item.
func gardenLandscapeList(viewer uint64, logger *log.Logger) gardenMsg {
	aid := strconv.FormatUint(viewer, 10)
	owned := economy.OwnedGardenEditItems(aid)
	body := pbVar(nil, 1, 0) // result
	for _, it := range owned {
		item := pbVar(nil, 1, uint64(it.ID)) // seq
		item = pbLen(item, 2, []byte(it.Category))
		item = pbLen(item, 3, []byte(it.Code)) // itemCode
		if it.Using {
			item = pbVar(item, 4, 1) // using: seeds the editor's before-snapshot and enables SAVE on change
		}
		if it.Price > 0 {
			item = pbVar(item, 9, uint64(it.Price)) // price: what a sale pays back (bought items only)
		}
		body = pbLen(body, 2, item)
	}
	logger.Printf("GARDEN edit list aid=%s items=%d result=0", aid, len(owned))
	return gardenMsg{5, body}
}

// gardenLandscapePreview is hc_preview_map_info_res for the landscape named by itemCode (field 1). A
// landscape the viewer does not own is refused, and the client shows its message 10077.
func gardenLandscapePreview(viewer uint64, data []byte, st *gardenLandscape, logger *log.Logger) gardenMsg {
	aid := strconv.FormatUint(viewer, 10)
	code, _, _ := pbBytesField(data, 1)
	st.stem = ""
	stem, ok := economy.OwnedLandscapeMap(aid, string(code))
	if !ok {
		logger.Printf("GARDEN landscape preview aid=%s item=%q result=%d", aid, code, gatherRefused)
		return gardenMsg{7, pbVar(nil, 1, gatherRefused)}
	}
	st.stem = stem
	logger.Printf("GARDEN landscape preview aid=%s item=%q map=%s result=0", aid, code, stem)
	body := pbVar(nil, 1, 0)
	body = pbLen(body, 2, []byte(stem))
	return gardenMsg{7, pbLen(body, 3, gardenSpotList(aid, stem))}
}

// gardenLandscapeChange is hc_change_garden_item_and_map_res: parses f1 repeated ChangeSeqInfo
// ({f1 beforeSeq, f2 afterSeq}) and applies all changed landscapes and Garden decor items atomically
// (falling back to the connection's last preview stem when seqList is empty).
func gardenLandscapeChange(viewer, owner uint64, data []byte, st *gardenLandscape, logger *log.Logger) gardenMsg {
	aid := strconv.FormatUint(viewer, 10)
	stem := st.stem
	st.stem = ""
	if viewer != owner {
		logger.Printf("GARDEN edit change aid=%s owner=%d result=%d", aid, owner, gatherRefused)
		return gardenMsg{6, pbVar(nil, 1, gatherRefused)}
	}
	var afterSeqs []int64
	pbScan(data, func(f, _ uint64, d []byte) {
		if f != 1 || d == nil {
			return
		}
		if after, ok := protobufUintField(d, 2); ok && after > 0 && after <= (1<<63)-1 {
			afterSeqs = append(afterSeqs, int64(after))
		}
	})
	newStem, err := economy.ApplyGardenChanges(aid, afterSeqs, stem)
	if err != nil {
		logger.Printf("GARDEN edit change aid=%s changes=%d map=%q err=%v result=%d", aid, len(afterSeqs), stem, err, gatherRefused)
		return gardenMsg{6, pbVar(nil, 1, gatherRefused)}
	}
	logger.Printf("GARDEN edit change aid=%s changes=%d map=%s result=0", aid, len(afterSeqs), newStem)
	body := pbVar(nil, 1, 0)
	body = pbLen(body, 2, gardenSpotList(aid, newStem))
	body = pbLen(body, 3, []byte(newStem))
	return gardenMsg{6, pbVar(body, 4, 0)}
}

// gardenLandscapeHandle answers one editor request on the relayed Garden tunnel.
func gardenLandscapeHandle(conn *lockedConn, frame []byte, msgid uint16, viewer, owner uint64, st *gardenLandscape, logger *log.Logger) error {
	m := gardenLandscapeReply(msgid, viewer, owner, frame[12:], st, logger)
	_, err := conn.Write(squareFrame(frame[1], frame[2:10], m.id, m.body))
	return err
}
