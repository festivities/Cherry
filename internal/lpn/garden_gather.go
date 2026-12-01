package lpn

import (
	"log"
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"cherry/internal/economy"
)

// Garden gathering (Economy Phase DE): three touch spots in every Garden, the gather flow (begin 12
// -> hc 17, do 11 -> hc 16, end 13 -> hc 18 and the reward push hc 41) and the Bag (25, 26, 27, 28,
// 47 -> hc 29, 30, 31, 32, 56). Field numbers and the spot rules: %TEMP%\opencode\cherry\phaseDE-20261022\
// gather-craft-spec.md sections 1-4. Caps, rewards and the Bag are in economy/gathering.go.

// gardenSpot is one Garden NPC entry: the touch-key serial, its sprite kind and action (for gathering
// spots), the host object it places or links to (map_object_id at interior_id) on tile (x, y), and
// itemSeq (MAP::GardenNpc f8 = numeric item id for Edit Garden).
type gardenSpot struct {
	serial   uint64
	npcIndex uint64 // NpcAppearance.npc_index, the spot/NPC kind
	kind     economy.GatherKind
	action   uint64 // ActionInfo.action_type: 40 fish, 41 essence, 42 ore (0 for non-gather NPCs)
	host     string // InteriorAppearance.map_object_id, the host item code
	hostIdx  uint64 // InteriorAppearance.interior_id, the host's dword@0 (the link key's high half)
	itemSeq  uint64 // MAP::GardenNpc f8: item_seq matching MyGardenItem.seq for Edit Garden
	x, y     int    // host tile, game px through gardenPx
}

// gardenSpotsFor is the gathering spots of ownerAid's Garden on map stem: essence (serial 101) and
// ore (serial 102) from data/gardens.json (with ownerAid's equipped items and any per-map tile
// override), plus the fish spot (serial 103) when gardens.json gives the map one. The client never
// places the fish spot (NaGardenInNpcFishAppearSpot::ParsingServerData 0x1eddab0): it links to a map
// object that already exists, so a map without that object has no fish spot.
func gardenSpotsFor(ownerAid, stem string) []gardenSpot {
	var spots []gardenSpot
	for _, n := range economy.GardenNPCsFor(ownerAid, stem) {
		switch n.Kind {
		case "essence":
			spots = append(spots, gardenSpot{serial: n.Serial, npcIndex: n.NPCIndex, kind: economy.GatherEssence, action: 41, host: n.Item, itemSeq: uint64(n.ItemID), x: n.X, y: n.Y})
		case "ore":
			spots = append(spots, gardenSpot{serial: n.Serial, npcIndex: n.NPCIndex, kind: economy.GatherOre, action: 42, host: n.Item, itemSeq: uint64(n.ItemID), x: n.X, y: n.Y})
		}
	}
	return append(spots, gardenFishSpots(stem)...)
}

// gardenNPCListFor is every Garden NPC of ownerAid on map stem: all 15 layout NPCs from gardens.json
// (with ownerAid's equipped items and any per-map tile overrides), plus the map's fish spot if any.
func gardenNPCListFor(ownerAid, stem string) []gardenSpot {
	npcs := economy.GardenNPCsFor(ownerAid, stem)
	out := make([]gardenSpot, 0, len(npcs)+1)
	for _, n := range npcs {
		s := gardenSpot{serial: n.Serial, npcIndex: n.NPCIndex, host: n.Item, itemSeq: uint64(n.ItemID), x: n.X, y: n.Y}
		switch n.Kind {
		case "essence":
			s.kind, s.action = economy.GatherEssence, 41
		case "ore":
			s.kind, s.action = economy.GatherOre, 42
		}
		out = append(out, s)
	}
	return append(out, gardenFishSpots(stem)...)
}

// gardenFishSerialMore is the serial of a map's second fish spot; the rest follow it. 103 stays the first spot's.
const gardenFishSerialMore = 120

// gardenFishSpots is the fish spots of map stem (gardens.json fish, then moreFish), serials 103, 120, 121...
func gardenFishSpots(stem string) []gardenSpot {
	var out []gardenSpot
	for i, f := range economy.GardenFishSpots(stem) {
		serial := uint64(103)
		if i > 0 {
			serial = gardenFishSerialMore + uint64(i-1)
		}
		out = append(out, gardenSpot{serial: serial, npcIndex: 0x3020005, kind: economy.GatherFish, action: 40, host: f.Host, hostIdx: f.Idx, x: f.X, y: f.Y})
	}
	return out
}

// gatherActionTimeout is GatheringInfo.action_timeout, the touch budget in seconds [?].
const gatherActionTimeout = 30

// gatherRefused is the result of a refused begin or end. Any non-zero result shows the client's
// SbMsg 10989 popup (spec 3.9); its text per code is not decoded.
const gatherRefused = 1

func gardenSpotBySerial(ownerAid, stem string, serial uint64) (gardenSpot, bool) {
	for _, s := range gardenSpotsFor(ownerAid, stem) {
		if s.serial == serial {
			return s, true
		}
	}
	return gardenSpot{}, false
}

// gardenSpotNpc is the GardenNpc (MAP::NPCEnum field 3) of one NPC. Editable NPCs carry f8 (item_seq,
// matching MyGardenItem.seq; NaGardenInNpcBase::ParsingServerData 0x1edb1d0 -> this+80). The fish
// spot carries field 101 (its appear point and host dword@0).
func gardenSpotNpc(s gardenSpot) []byte {
	px, py := gardenPx(s.x, s.y)
	// MAP::NpcAppearance (InteriorAppearance f1): f1 = npc_index, f5 = direction (uint32).
	// NaGardenInNpcBase::ParsingServerData (0x1edb1d0) loads f5 (NpcAppearance+116) into this+44,
	// which PlacedInterior (0x1eddd74) and ChangeItemCode (0x1edbf98) pass to AddMapObjectByServer.
	// 3 is the default front-left facing (fl_l0_a00, un-swapped SizeX x SizeY); omitting f5 leaves 0
	// (fr_l0_a00, turned 90°).
	appearance := pbVar(pbVar(nil, 1, s.npcIndex), 5, 3)
	interior := pbLen(nil, 1, appearance)                // InteriorAppearance.apperance
	interior = pbVar(interior, 2, s.hostIdx)             // interior_id, the host index
	interior = pbVar(pbVar(interior, 3, 1), 4, 1)        // size_x, size_y [I]
	interior = pbLen(interior, 5, []byte(s.host))        // map_object_id, the host item code
	npc := pbVar(nil, 1, s.serial)                       // serial: the touch key
	npc = pbLen(npc, 2, interior)                        // appearance
	npc = pbLen(npc, 3, pbVar(pbVar(nil, 1, px), 2, py)) // position_info (MovePoint)
	npc = pbVar(npc, 6, 1)                               // is_visible
	if s.itemSeq != 0 {
		npc = pbVar(npc, 8, s.itemSeq) // item_seq: required by Edit Garden ChangeSelectItem/ChangeInteriorBySequence
	}
	if s.kind == economy.GatherFish {
		npc = pbLen(npc, 101, pbVar(pbVar(pbVar(nil, 2, s.hostIdx), 3, px), 4, py)) // f2: map host's dword@0
	}
	return npc
}

// gardenSpotList is MAP::NPCEnumList with every NPC of ownerAid's Garden on map stem. Room enter
// (f2), relay start (f3), editor preview (hc 7 f3) and editor save (hc 6 f2) send the same list.
func gardenSpotList(ownerAid, stem string) []byte {
	var list []byte
	for _, s := range gardenNPCListFor(ownerAid, stem) {
		list = pbLen(list, 1, pbLen(nil, 3, gardenSpotNpc(s)))
	}
	return list
}

// gardenGatherInfo is GAMEBASE::GatheringInfo for kind (spec 2). The regen countdown is the time to
// the next game day, since the caps reset then; f10 is that reset in epoch milliseconds.
func gardenGatherInfo(kind economy.GatherKind, lim economy.GatherLimit, now time.Time) []byte {
	reset := economy.QuestResetMillis(now)
	regen := uint64(reset/1000 - now.Unix())
	b := pbVar(nil, 1, uint64(kind))
	b = pbVar(b, 2, uint64(lim.Rest))
	b = pbVar(b, 3, uint64(lim.Max))
	// f4 is the cooldown the touch game waits out: CreateGameLayer 0x1f5042c starts only while it is
	// <= 0 and rest > 0, so it stays 0 while gathers are left (spec 14).
	var cooldown uint64
	if lim.Rest == 0 {
		cooldown = regen
	}
	b = pbVar(b, 4, cooldown)
	b = pbVar(b, 5, regen)
	b = pbVar(b, 6, gatherActionTimeout)
	b = pbVar(b, 7, squareBool(lim.Rest > 0)) // can_gather
	b = pbVar(b, 8, uint64(economy.ActiveGathering().FriendCap))
	b = pbVar(b, 9, uint64(economy.ActiveGathering().FriendGardens))
	return pbVar(b, 10, uint64(reset))
}

// gardenGatherRelay is what relay start adds for the viewer: npc_info (f3) and one GatheringInfo
// (f4) per gathering type, all with the viewer's limit in this Garden.
func gardenGatherRelay(viewer, owner uint64, now time.Time) []byte {
	ownerAid := strconv.FormatUint(owner, 10)
	lim := economy.GatherStatus(strconv.FormatUint(viewer, 10), ownerAid, now)
	b := pbLen(nil, 3, gardenSpotList(ownerAid, economy.GardenMap(ownerAid)))
	for _, kind := range []economy.GatherKind{economy.GatherFish, economy.GatherEssence, economy.GatherOre} {
		b = pbLen(b, 4, gardenGatherInfo(kind, lim, now))
	}
	return b
}

// gardenGather is one connection's touch state: the begin accepted last, until its end. touches
// counts the do requests since that begin.
type gardenGather struct {
	armed   bool
	spot    gardenSpot
	owner   uint64
	pick    economy.GatherPick
	action  []byte // the begin's ActionInfo, echoed by the replies
	touches int
	paid    bool // a fish paid at its winning HIT; its end pays nothing more
}

// gardenMsg is one frame for the Garden tunnel.
type gardenMsg struct {
	id   uint16
	body []byte
}

// gatherEcho adds the begin's ActionInfo (f2) to a reply when the begin had one. The begin's bytes
// are what the client sent, so no field is rebuilt.
func gatherEcho(body, action []byte) []byte {
	if action == nil {
		return body
	}
	return pbLen(body, 2, action)
}

// gatherBegin answers ch 12. The key must be type 3 with a known spot serial whose action type is
// the spot's. The reward is rolled here and paid by a successful end. A refused begin (cap used up,
// unknown spot) arms nothing.
func gatherBegin(viewer, owner uint64, data []byte, g *gardenGather, now time.Time, logger *log.Logger) []gardenMsg {
	key, _, _ := pbBytesField(data, 1)
	typ, _ := protobufUintField(key, 1)
	serial, _ := protobufUintField(key, 2)
	info, _, _ := pbBytesField(data, 2)
	action, _, _ := pbBytesField(info, 3)
	actionType, _ := protobufUintField(action, 1)
	g.armed, g.touches, g.paid = false, 0, false
	viewerAid, ownerAid := strconv.FormatUint(viewer, 10), strconv.FormatUint(owner, 10)
	spot, known := gardenSpotBySerial(ownerAid, economy.GardenMap(ownerAid), serial)
	if typ != 3 || !known || spot.action != actionType {
		logger.Printf("GARDEN gather begin aid=%d owner=%d serial=%d result=%d", viewer, owner, serial, gatherRefused)
		return []gardenMsg{{17, gatherEcho(pbVar(nil, 1, gatherRefused), action)}}
	}
	lim := economy.GatherStatus(viewerAid, ownerAid, now)
	pick, ok := economy.PickGather(spot.kind, rand.IntN)
	if lim.Rest == 0 || !ok {
		logger.Printf("GARDEN gather begin aid=%d owner=%d kind=%d rest=%d result=%d", viewer, owner, spot.kind, lim.Rest, gatherRefused)
		body := gatherEcho(pbVar(nil, 1, gatherRefused), action)
		return []gardenMsg{{17, pbLen(body, 4, gardenGatherInfo(spot.kind, lim, now))}}
	}
	g.armed, g.spot, g.owner, g.pick, g.action = true, spot, owner, pick, action
	item := pbVar(nil, 1, uint64(pick.Drop.Item)) // GatheringItem.item_id
	item = pbVar(item, 2, gatherBeginGrade(spot.kind))
	item = pbVar(item, 3, uint64(pick.Length)) // length, cm (fish)
	body := gatherEcho(pbVar(nil, 1, 0), action)
	body = pbLen(body, 3, item)
	body = pbLen(body, 4, gardenGatherInfo(spot.kind, lim, now))
	logger.Printf("GARDEN gather begin aid=%d owner=%d kind=%d item=%d result=0", viewer, owner, spot.kind, pick.Drop.Item)
	return []gardenMsg{{17, body}}
}

// gatherDo answers ch 11, one per touch. The server counts touches only; the client decides
// success and sends end. A fish pays on its winning HIT instead of at the end: the client opens its
// reward popup only from hc 41 and sends ch 13 only after that popup's OK; without hc 41 it shows
// string 3039 "Network Error" (EndFishingProcess 0x1f89878, garden-fish-fix.md).
func gatherDo(viewer uint64, data []byte, g *gardenGather, now time.Time, logger *log.Logger) []gardenMsg {
	key, _, _ := pbBytesField(data, 1)
	typ, _ := protobufUintField(key, 1)
	serial, _ := protobufUintField(key, 2)
	result := uint64(0)
	if !g.armed || typ != 3 || serial != g.spot.serial {
		result = gatherRefused
	} else {
		g.touches++
	}
	logger.Printf("GARDEN gather do aid=%d serial=%d armed=%v touches=%d result=%d", viewer, serial, g.armed, g.touches, result)
	body := gatherEcho(pbVar(nil, 1, result), g.action)
	body = pbVar(body, 5, serial) // serial
	body = pbVar(body, 6, 1)      // is_visible
	msgs := []gardenMsg{{16, body}}
	if result == 0 && g.spot.kind == economy.GatherFish && !g.paid && g.touches == gatherTouchesToWin[economy.GatherFish] {
		if _, push, ok := gatherPay(viewer, g, now, logger); ok {
			g.paid = true
			msgs = append(msgs, push...)
		}
	}
	return msgs
}

// gatherTouchesToWin is how many do requests a successful grade-1 game sends (spec 15-17): essence
// one per stage (2 stages), ore 3 taps per stage, fish one per HIT (grade 0: one hit). Fewer means a
// miss or a timeout. ponytail: fixed per kind; derive from the grade if begin ever varies it.
var gatherTouchesToWin = map[economy.GatherKind]int{economy.GatherEssence: 2, economy.GatherOre: 6, economy.GatherFish: 1}

// gatherBeginGrade is GatheringItem.grade in the begin reply, which sets the game length. Fish get
// grade 0 = one HIT (GetMaxHitCount 0x1f50ca0; grade 1 would need two): later taps in the 3 s window
// after a HIT end the cast as a miss, so two HITs are hard to land (device 2026-10-22).
func gatherBeginGrade(kind economy.GatherKind) uint64 {
	if kind == economy.GatherFish {
		return 0
	}
	return 1
}

// gatherEnd answers ch 13, which has no key: the armed begin names the spot. The stock client sends
// end on success, miss and timeout with the same body, so the server pays only an end with the full
// winning touch count behind it (gatherTouchesToWin).
// A paid end sends the reward push (hc 41) after the reply, then coin refresh (hc 28): the Gems
// show without a scene change. A fish was paid at its HIT (gatherDo), and its end always gets
// result 0: a non-zero result shows the client's "unexpected error" popup (10077, hc18 0x1f869a0).
func gatherEnd(viewer uint64, g *gardenGather, now time.Time, logger *log.Logger) []gardenMsg {
	armed, touches, paid := g.armed, g.touches, g.paid
	spot, owner, action := g.spot, g.owner, g.action
	g.armed, g.touches, g.paid = false, 0, false
	if armed && spot.kind == economy.GatherFish {
		lim := economy.GatherStatus(strconv.FormatUint(viewer, 10), strconv.FormatUint(owner, 10), now)
		logger.Printf("GARDEN gather end aid=%d kind=%d paid=%v result=0", viewer, spot.kind, paid)
		return []gardenMsg{{18, pbLen(gatherEcho(pbVar(nil, 1, 0), action), 10, gardenGatherInfo(spot.kind, lim, now))}}
	}
	if !armed || touches < gatherTouchesToWin[spot.kind] {
		logger.Printf("GARDEN gather end aid=%d result=%d", viewer, gatherRefused)
		return []gardenMsg{{18, pbVar(nil, 1, gatherRefused)}}
	}
	lim, push, ok := gatherPay(viewer, g, now, logger)
	if !ok {
		body := pbVar(nil, 1, gatherRefused)
		return []gardenMsg{{18, pbLen(body, 10, gardenGatherInfo(spot.kind, lim, now))}}
	}
	body := gatherEcho(pbVar(nil, 1, 0), action)
	body = pbLen(body, 10, gardenGatherInfo(spot.kind, lim, now))
	return append([]gardenMsg{{18, body}}, push...)
}

// gatherPay credits the armed gather and returns the viewer's new limit and the reward push (hc 41)
// plus coin refresh (hc 28); ok is false when the cap ran out since the begin.
func gatherPay(viewer uint64, g *gardenGather, now time.Time, logger *log.Logger) (economy.GatherLimit, []gardenMsg, bool) {
	spot, pick, owner := g.spot, g.pick, g.owner
	lim, gems, ok := economy.GatherCredit(strconv.FormatUint(viewer, 10), strconv.FormatUint(owner, 10), spot.kind, pick.Drop.Item, now)
	if !ok {
		logger.Printf("GARDEN gather pay aid=%d kind=%d result=%d", viewer, spot.kind, gatherRefused)
		return lim, nil, false
	}
	// gather3 (event quest) completes on the third successful gather of the game day; later gathers
	// retry it, and MarkQuest does nothing once it is credited.
	if economy.GatherCount(strconv.FormatUint(viewer, 10), now) >= 3 {
		MarkQuest(viewer, "gather3")
	}
	reward := pbVar(nil, 1, uint64(pick.Drop.Item)) // GatheringRewardItem.item_id
	reward = pbVar(reward, 2, 1)                    // grade
	reward = pbVar(reward, 3, uint64(pick.Length))  // length (fish)
	reward = pbLen(reward, 4, []byte(economy.GatherImageURL(pick.Drop.Item)))
	reward = pbLen(reward, 7, []byte(pick.Drop.Name))
	reward = pbVar(reward, 10, 1) // count
	push := pbVar(nil, 1, uint64(spot.kind))
	push = pbLen(push, 2, reward)
	logger.Printf("GARDEN gather pay aid=%d owner=%d kind=%d item=%d gems=%d result=0", viewer, owner, spot.kind, pick.Drop.Item, gems)
	return lim, []gardenMsg{{41, push}, {28, pbVar(nil, 2, 0)}}, true
}

// gardenBagHolds reports whether a bag type lists the materials: 0 (the first request) and 1 (the
// Atelier bag) list the same stacks; any other type is empty.
func gardenBagHolds(bagtype uint64) bool { return bagtype == 0 || bagtype == 1 }

// gardenBagInfo is BagInfo {bagtype, slot_size}.
func gardenBagInfo(bagtype uint64) []byte {
	return pbVar(pbVar(nil, 1, bagtype), 2, uint64(economy.ActiveGathering().BagSlots))
}

// gardenAssetItem is the AssetItem of one material: a name, grade 1, a non-empty code and picture
// and a detail line. Every item id a reply lists needs one (spec 4.1).
func gardenAssetItem(d economy.GatherDrop) []byte {
	a := pbVar(nil, 1, uint64(d.Item))                            // itemid
	a = pbVar(a, 2, uint64(d.Item/100000))                        // itemtype = filter tab: 1 fish (balloon), 2 essence (tree), 3 ore (crystal)
	a = pbLen(a, 3, []byte(d.Name))                               // itemname
	a = pbVar(a, 4, bagGrade(d.Item))                             // grade
	a = pbLen(a, 5, []byte("item"+strconv.FormatInt(d.Item, 10))) // item_code
	a = pbLen(a, 6, []byte(economy.GatherCraftImage(d.Item)))     // img_url: local craft path (economy.GatherCraftImage)
	detail := "Gathered in a Garden."
	if _, ok := economy.ActiveAtelier().Good(d.Item); ok {
		detail = "Made in the Atelier."
	}
	a = pbLen(a, 7, []byte(detail))  // detail_msg
	noDate := uint64(math.MaxUint64) // int64 -1: no validity dates (0 would show 1970)
	return pbVar(pbVar(a, 9, noDate), 10, noDate)
}

// bagGrade is a Bag row's grade: 0-based on the wire (the client draws grade+1 stars), the material's special-order star
// grade minus one, so the Bag and a special order show the same stars. An item special_order does not list (an Atelier
// good) keeps 1 (two stars), the value every row had before.
func bagGrade(item int64) uint64 {
	if stars := economy.MaterialStars(item); stars > 0 {
		return uint64(stars - 1)
	}
	return 1
}

// gardenBagReply answers the Bag requests: 25 iteminfo, 26 baginfo, 27 bagitem, 28 bagslot extend
// (free) and 47 item delete. The Smile balance rides on 26 and 28.
func gardenBagReply(msgid uint16, viewer uint64, data []byte, logger *log.Logger) []gardenMsg {
	aid := strconv.FormatUint(viewer, 10)
	switch msgid {
	case 25: // iteminfo {itemid...} -> one AssetItem per known material
		var body []byte
		seen := map[uint64]bool{}
		pbScan(data, func(f, v uint64, d []byte) {
			if f != 1 || d != nil || seen[v] {
				return
			}
			seen[v] = true
			if drop, ok := economy.GatherMaterialByID(int64(v)); ok {
				body = pbLen(body, 1, gardenAssetItem(drop))
			}
		})
		return []gardenMsg{{29, body}}
	case 26: // baginfo {bagtype} -> BagInfo, smile_point
		bagtype, _ := protobufUintField(data, 1)
		_, smiles := economy.GardenBag(aid)
		// The Bag lists Materials only if a BagInfo with bagtype 1 exists (2 = Lucky Powder), whatever
		// was requested (NaCraftBag::SetCategory 0x21a8364, spec 18).
		_ = bagtype
		body := pbLen(pbLen(nil, 1, gardenBagInfo(1)), 1, gardenBagInfo(2))
		return []gardenMsg{{30, pbVar(body, 2, uint64(smiles))}}
	case 27: // bagitem {bagtype} -> one InvenItem per stack (serial = item id), one AssetItem per item
		bagtype, _ := protobufUintField(data, 1)
		body := pbVar(nil, 1, 1) // the Materials bag; the client ignores this field
		if gardenBagHolds(bagtype) {
			stacks, _ := economy.GardenBag(aid)
			for _, s := range stacks {
				inven := pbVar(nil, 1, uint64(s.Item))
				inven = pbVar(inven, 2, uint64(s.Item))
				inven = pbVar(inven, 3, uint64(s.Updated))
				inven = pbVar(inven, 4, uint64(s.Count))
				body = pbLen(body, 2, inven)
				if d, ok := economy.GatherMaterialByID(s.Item); ok {
					body = pbLen(body, 3, gardenAssetItem(d))
				}
			}
		}
		logger.Printf("GARDEN bag items aid=%s bagtype=%d bytes=%d", aid, bagtype, len(body))
		return []gardenMsg{{31, body}}
	case 28: // bagslot_extend {bagtype, coin_type} -> ok, the same BagInfo, no charge
		bagtype, _ := protobufUintField(data, 1)
		coin, _ := protobufUintField(data, 2)
		_, smiles := economy.GardenBag(aid)
		body := pbVar(nil, 1, bagtype)
		body = pbVar(body, 2, 0)
		body = pbLen(body, 3, gardenBagInfo(bagtype))
		body = pbVar(body, 4, coin)
		body = pbVar(body, 5, 0)
		return []gardenMsg{{32, pbVar(body, 6, uint64(smiles))}}
	case 47: // item_delete {bagtype, serial, itemid, count} -> result, serial
		serial, _ := protobufUintField(data, 2)
		result := uint64(0)
		if !economy.GardenBagDelete(aid, int64(serial)) {
			result = gatherRefused
		}
		return []gardenMsg{{56, pbVar(pbVar(nil, 1, result), 2, serial)}}
	}
	return nil
}

// gardenGatherMsg reports whether msgid is a touch, Bag or Atelier request answered here.
func gardenGatherMsg(msgid uint16) bool {
	switch msgid {
	case 11, 12, 13, 25, 26, 27, 28, 47:
		return true
	}
	return gardenCraftMsg(msgid)
}

// gardenGatherReply answers one request and returns the frames to send, in order.
func gardenGatherReply(msgid uint16, viewer, owner uint64, data []byte, g *gardenGather, now time.Time, logger *log.Logger) []gardenMsg {
	switch msgid {
	case 11:
		return gatherDo(viewer, data, g, now, logger)
	case 12:
		return gatherBegin(viewer, owner, data, g, now, logger)
	case 13:
		return gatherEnd(viewer, g, now, logger)
	}
	if gardenCraftMsg(msgid) {
		return gardenCraftReply(msgid, viewer, data, now, logger)
	}
	return gardenBagReply(msgid, viewer, data, logger)
}

// gardenGatherHandle answers one touch or Bag request on the relayed Garden tunnel.
func gardenGatherHandle(conn *lockedConn, frame []byte, msgid uint16, viewer, owner uint64, g *gardenGather, logger *log.Logger) error {
	for _, m := range gardenGatherReply(msgid, viewer, owner, frame[12:], g, economy.NowFunc(), logger) {
		if _, err := conn.Write(squareFrame(frame[1], frame[2:10], m.id, m.body)); err != nil {
			return err
		}
	}
	return nil
}
