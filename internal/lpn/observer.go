package lpn

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"time"

	"cherry/internal/config"
	"cherry/internal/economy"
	"cherry/internal/metrics"
	"cherry/internal/store"
)

// GatewayAddr is the gateway's listen address. main sets it from config (listen.gateway) before ListenObserver:
// observeConn tells the gateway from the other observer by it. Tests use the default.
var GatewayAddr = ":10000"

const (
	observerTTL        = 30 * time.Second
	gatewayTTL         = 5 * time.Minute
	observerMax        = 512
	observerIdle       = time.Second
	maxGatewayFrameLen = 1 << 20
	// maxGatewayPreLoginFrameLen bounds a frame on a connection where no agent has logged in. The largest legitimate frame
	// there is a login or a numbered TLUP request (a few hundred bytes). ponytail: 64 KiB is over 100x that; measure the
	// stock client's pre-login frames before shrinking it.
	maxGatewayPreLoginFrameLen = 64 << 10
)

func ListenObserver(addr string, logger *log.Logger) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	logger.Printf("cherry: observer listening addr=%s", addr)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				logger.Printf("OBS %s accept: %v", addr, err)
				continue
			}
			remote := conn.RemoteAddr().String()
			if !admitRemote(remote) {
				metrics.ConnRefused.Add(1)
				logger.Printf("OBS %s refused remote=%s: too many connections from this address", addr, remote)
				conn.Close()
				continue
			}
			go func() {
				defer releaseRemote(remote)
				observeConn(conn, addr, logger)
			}()
		}
	}()
	return ln, nil
}

func observeConn(conn net.Conn, addr string, logger *log.Logger) {
	remote := conn.RemoteAddr().String()
	logger.Printf("OBS %s connect remote=%s", addr, remote)
	defer conn.Close()
	if addr == GatewayAddr {
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			logger.Printf("OBS %s deadline remote=%s err=%v", addr, remote, err)
			return
		}
		if _, err := conn.Write(sessionBanner); err != nil {
			logger.Printf("OBS %s banner remote=%s err=%v", addr, remote, err)
			return
		}
		metrics.GatewayConns.Add(1)
		defer metrics.GatewayConns.Add(-1)
		observeGatewayFrames(&lockedConn{Conn: conn, listener: "gateway", remote: remote, since: time.Now()}, addr, remote, logger)
		return
	}

	hard := time.Now().Add(observerTTL)
	buf := make([]byte, 0, observerMax)
	chunk := make([]byte, observerMax)
	for len(buf) < observerMax {
		deadline := hard
		if len(buf) > 0 {
			if d := time.Now().Add(observerIdle); d.Before(deadline) {
				deadline = d
			}
		}
		_ = conn.SetReadDeadline(deadline)
		n, err := conn.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if err != nil {
			if errors.Is(err, io.EOF) {
				logger.Printf("OBS %s data remote=%s bytes=%d hex=%s ascii=%q", addr, remote, len(buf), hex.EncodeToString(buf), printable(buf))
			} else {
				logger.Printf("OBS %s data remote=%s bytes=%d hex=%s ascii=%q err=%v", addr, remote, len(buf), hex.EncodeToString(buf), printable(buf), err)
			}
			logger.Printf("OBS %s close remote=%s", addr, remote)
			return
		}
	}
	logger.Printf("OBS %s data remote=%s bytes=%d hex=%s ascii=%q", addr, remote, len(buf), hex.EncodeToString(buf), printable(buf))
	logger.Printf("OBS %s close remote=%s", addr, remote)
}

func observeGatewayFrames(conn *lockedConn, addr, remote string, logger *log.Logger) {
	defer unbindGatewayLogins(conn)
	sq := &squareSession{rooms: defaultSquares, conn: conn, logger: logger}
	defer sq.close()
	var tlupSession [8]byte // the latest agent-5 TLUP D session on this connection
	rp := &roomPartySession{conn: conn, logger: logger, tlup: &tlupSession}
	defer rp.close()
	circle := &circleSession{rooms: defaultCircleRooms, chats: defaultCircleChats, conn: conn, logger: logger} // agent 8 (circle.go)
	defer circle.close()
	treasure := &treasureSession{conn: conn, logger: logger} // agent 9 (treasure.go)
	defer treasure.close()
	hard := time.Now().Add(gatewayTTL)
	gardenControlSent := false
	gardenRoomEntered := false
	gardenRelayStarted := false
	var gardenLoginAid, gardenOwnerAid uint64
	var gardenRoomTunnel [8]byte
	gather := &gardenGather{}       // this connection's touch state (garden_gather.go)
	landscape := &gardenLandscape{} // this connection's editor preview (garden_landscape.go)
	defer func() { gardenLeave(gardenLoginAid, logger) }()
	fl := store.EffectiveLimits(config.Current()) // the panel's frame limits as of this connection; open ones keep theirs
	meter := newFrameMeter("GATEWAY", remote, logger, fl.FrameRate, fl.FrameBurst)
	defer meter.flush()
	var prefix [4]byte
	for {
		if err := conn.SetDeadline(hard); err != nil {
			logger.Printf("OBS %s deadline remote=%s err=%v", addr, remote, err)
			return
		}
		if _, err := io.ReadFull(conn, prefix[:]); err != nil {
			if !errors.Is(err, io.EOF) {
				logger.Printf("OBS %s read remote=%s err=%v", addr, remote, err)
			}
			return
		}
		length := binary.BigEndian.Uint32(prefix[:])
		if length == 4 {
			hello := make([]byte, len(sessionHello))
			copy(hello, prefix[:])
			if _, err := io.ReadFull(conn, hello[4:]); err != nil || !bytes.Equal(hello, sessionHello) {
				logger.Printf("OBS %s hello remote=%s invalid err=%v", addr, remote, err)
				return
			}
			logger.Printf("OBS %s hello remote=%s hex=%s", addr, remote, hex.EncodeToString(hello))
			continue
		}
		limit := uint32(maxGatewayFrameLen)
		if gatewayLoginAid(rp, sq, gardenLoginAid) == 0 && !circle.loggedIn && !treasure.loggedIn {
			limit = maxGatewayPreLoginFrameLen // no agent has logged in on this connection yet
		}
		if length < 2 || length > limit {
			logger.Printf("OBS %s frame remote=%s invalid len=%d limit=%d", addr, remote, length, limit)
			return
		}
		frame := make([]byte, length)
		if _, err := io.ReadFull(conn, frame); err != nil {
			logger.Printf("OBS %s frame remote=%s len=%d err=%v", addr, remote, length, err)
			return
		}
		if dispatch, closeConn := meter.admit(time.Now()); !dispatch {
			if closeConn {
				return
			}
			continue
		}
		if frame[0] == 'D' && length >= 18 {
			agent := int(frame[10])
			packetId := binary.BigEndian.Uint32(frame[11:15])
			msgid := binary.BigEndian.Uint16(frame[16:18])
			logger.Printf("OBS %s direct remote=%s type=0x%02x agent=%d packetId=%d msgid=%d bytes=%d",
				addr, remote, frame[1], agent, packetId, msgid, length)
			if frame[1] == 0 && agent == 5 {
				copy(tlupSession[:], frame[2:10])
			}
			if frame[1] != 0 || agent != 5 || msgid > 1 {
				continue
			}
			var body []byte
			var sender uint64
			var pets []uint64
			var hearted, petHearts, roomEvents []tlupEvent
			var questDetails []int64
			if msgid == 0 {
				if viewer := gatewayLoginAid(rp, sq, gardenLoginAid); viewer != 0 {
					body = tlupQuestListBody(viewer)
				}
			}
			if msgid == 1 {
				packetNo, ok := clientEventPacketNo(frame[18:])
				if !ok {
					logger.Printf("OBS %s direct remote=%s client-event invalid request", addr, remote)
					continue
				}
				sender, hearted = recordTLUPEvents(logger, frame[18:], gatewayLoginAid(rp, sq, gardenLoginAid))
				pets = tlupPetStrokes(frame[18:], sender)
				petHearts = tlupPetHearts(frame[18:], sender)
				roomEvents = tlupRoomEvents(frame[18:], sender)
				if sender != 0 {
					questDetails = tlupQuestDetailRequests(frame[18:])
				}
				body = binary.AppendUvarint([]byte{0x08}, packetNo)
			}
			reply := make([]byte, 22+len(body))
			binary.BigEndian.PutUint32(reply, uint32(18+len(body)))
			reply[4], reply[5] = 'D', 0x00
			copy(reply[6:14], frame[2:10])
			reply[14] = frame[10]
			copy(reply[15:19], frame[11:15])
			binary.BigEndian.PutUint16(reply[20:22], msgid)
			copy(reply[22:], body)
			if n, err := conn.Write(reply); err != nil || n != len(reply) {
				logger.Printf("OBS %s direct-reply remote=%s agent=%d err=%v", addr, remote, agent, err)
				return
			}
			logger.Printf("OBS %s direct-reply remote=%s agent=%d packetId=%d msgid=%d", addr, remote, agent, packetId, msgid)
			// The client ignores a show that arrives while its room is still loading, so a pending show
			// goes out right after the quest-list request (msgid 0) that follows the room load. The
			// request has no aid, so the connection's login aid names the viewer.
			if msgid == 0 {
				viewer := gatewayLoginAid(rp, sq, gardenLoginAid)
				if owner, ok := takeRoomVisitShow(viewer); ok {
					if err := heartButtonShow(conn, tlupSession, viewer, owner, economy.NowFunc(), logger); err != nil {
						logger.Printf("OBS %s heart-button remote=%s err=%v", addr, remote, err)
						return
					}
				}
			}
			// A petting answers with QuestActionCommand 112 (tlup_push.go); the owner's own pets only.
			for _, pet := range pets {
				reply, ok := economy.MiniPetStroke(strconv.FormatUint(sender, 10), int64(pet))
				if !ok {
					logger.Printf("cherry: minipet stroke refused aid=%d", sender)
					continue
				}
				if err := petStrokePush(conn, tlupSession, reply, logger); err != nil {
					logger.Printf("OBS %s minipet-stroke remote=%s err=%v", addr, remote, err)
					return
				}
			}
			// Every pet heart is answered, counted or not: the bubble over a pet in a room spins until then.
			for _, ev := range petHearts {
				r := economy.PetHeartSend(strconv.FormatUint(sender, 10), int64(ev.pet), economy.NowFunc())
				if r.QuestDone {
					heartQuestNotice(sender)
				}
				if _, err := conn.Write(tlupDFrame(tlupSession, tlupQuestEventMsg, tlupPetHeartBody(ev, r))); err != nil {
					logger.Printf("OBS %s pet-heart remote=%s err=%v", addr, remote, err)
					return
				}
				if r.Sent {
					PushPetHeartNoti(r.Owner, strconv.FormatUint(sender, 10), r.Name)
				} else {
					logger.Printf("cherry: pet heart refused aid=%d", sender)
				}
			}
			// Room chores (chores.go). The Garden tunnel stays open in a room, and its idx 28 refreshes the balance in any scene
			// (LP_hc_quest_call_npc_res 0x1f3d220); without a tunnel the next Garden does it.
			for _, ev := range roomEvents {
				err := handleRoomEvent(conn, tlupSession, sender, ev, economy.NowFunc(), func() error {
					if !gardenRelayStarted {
						queueMoneySync(sender)
						return nil
					}
					return gardenQuestNotify(conn, slices.Concat([]byte{0, (10 - 1) << 3}, gardenRoomTunnel[:]), nil, true, logger)
				}, logger)
				if err != nil {
					logger.Printf("OBS %s room-event remote=%s err=%v", addr, remote, err)
					return
				}
			}
			// Popup 43 (NaFashionBuffPopupLayer) detail request (service=119 event=1) answers with QuestActionCommand 157.
			for _, qid := range questDetails {
				if err := tlupQuestDetailPush(conn, tlupSession, sender, qid, economy.NowFunc(), logger); err != nil {
					logger.Printf("OBS %s quest-detail remote=%s err=%v", addr, remote, err)
					return
				}
			}
			// A counted heart tells the sender's screen it went out (quest action 105: the footprint list,
			// profile and ranking rows play their heart animation), notifies the recipient on :10123 and, if it is
			// for the room the sender is visiting, hides the button.
			if len(hearted) > 0 {
				senderAid := strconv.FormatUint(sender, 10)
				senderName := accountDisplayName(senderAid)
				for _, ev := range hearted {
					target := ev.target
					if _, err := conn.Write(tlupDFrame(tlupSession, tlupQuestEventMsg, tlupHeartSentBody(ev))); err != nil {
						logger.Printf("OBS %s heart-sent remote=%s err=%v", addr, remote, err)
						return
					}
					PushHeartNoti(strconv.FormatUint(target, 10), senderAid, senderName)
					if takeRoomVisitHide(sender, target) {
						if err := heartButtonPush(conn, tlupSession, questButtonHideID, sender, target, logger); err != nil {
							logger.Printf("OBS %s heart-button remote=%s err=%v", addr, remote, err)
							return
						}
					}
				}
			}
			continue
		}
		if frame[0] == 'M' && length == 2 {
			// The client drops a link after ~5 s without inbound frames; echo pings
			// (sub 85 'U' is disconnect, never echoed).
			if frame[1] != 'U' {
				if _, err := conn.Write([]byte{0, 0, 0, 2, 'M', frame[1]}); err != nil {
					logger.Printf("OBS %s ping-echo remote=%s err=%v", addr, remote, err)
					return
				}
			}
			continue
		}
		if frame[0] != 'G' || length < 10 {
			logger.Printf("OBS %s frame remote=%s tag=%q len=%d", addr, remote, frame[0], length)
			continue
		}
		agent, subtype := int(frame[1]>>3)+1, frame[1]&7
		if subtype == 1 && length == 10 {
			if agent == squareAgent {
				if err := sq.handleOpen(frame); err != nil {
					return
				}
				continue
			}
			if agent == 10 {
				if gardenControlSent {
					logger.Printf("OBS %s open-retry remote=%s agent=10", addr, remote)
					continue
				}
				control := make([]byte, 22)
				binary.BigEndian.PutUint32(control, 18)
				control[4], control[5] = 'G', frame[1]
				copy(control[6:14], frame[2:10])
				if n, err := conn.Write(control); err != nil || n != len(control) {
					logger.Printf("OBS %s open-control remote=%s agent=10 err=%v", addr, remote, err)
					return
				}
				gardenControlSent = true
				logger.Printf("OBS %s open-control remote=%s agent=10", addr, remote)
				continue
			}
			if agent == circleAgent {
				if err := circle.handleOpen(frame); err != nil {
					return
				}
				continue
			}
			if agent == roomPartyAgent {
				if err := rp.handleOpen(frame); err != nil {
					return
				}
				continue
			}
			if agent == treasureAgent { // the echo only: a subtype 2 here would send the client to the Garden
				if err := treasure.handleOpen(frame); err != nil {
					return
				}
				continue
			}
			ack := make([]byte, 14)
			binary.BigEndian.PutUint32(ack, 10)
			ack[4], ack[5] = 'G', frame[1]&0xf8|2
			copy(ack[6:], frame[2:10])
			if n, err := conn.Write(ack); err != nil || n != len(ack) {
				logger.Printf("OBS %s open-ack remote=%s agent=%d err=%v", addr, remote, agent, err)
				return
			}
			logger.Printf("OBS %s open-ack remote=%s agent=%d", addr, remote, agent)
			continue
		}
		if subtype == 0 && length >= 12 {
			msgid := binary.BigEndian.Uint16(frame[10:12])
			logger.Printf("OBS %s data remote=%s agent=%d msgid=%d bytes=%d", addr, remote, agent, msgid, length)
			if agent == squareAgent {
				if err := sq.handleData(frame); err != nil {
					return
				}
				if sq.loggedIn {
					hard = time.Time{} // Keep Square connected until the client disconnects.
				}
				continue
			}
			if agent == roomPartyAgent {
				if err := rp.handleData(frame); err != nil {
					return
				}
				if rp.loggedIn {
					hard = time.Time{} // Keep Room Party connected until the client disconnects.
				}
				continue
			}
			if agent == circleAgent {
				if err := circle.handleData(frame); err != nil {
					return
				}
				if circle.loggedIn {
					hard = time.Time{} // Keep the circle room connected until the client disconnects.
				}
				continue
			}
			if agent == treasureAgent {
				if err := treasure.handleData(frame); err != nil {
					return
				}
				if treasure.loggedIn {
					hard = time.Time{} // Keep the board connected until the client disconnects.
				}
				continue
			}
			if agent == 10 && msgid == 0 {
				aid, ok := verifiedLogin(frame[12:])
				if !ok {
					logger.Printf("OBS %s garden-login remote=%s refused: no verified login", addr, remote)
					continue
				}
				gardenLoginAid = aid
				bindGatewayLogin(conn, aid)
				reply := make([]byte, 20)
				binary.BigEndian.PutUint32(reply, 16)
				reply[4], reply[5] = 'G', frame[1]
				copy(reply[6:14], frame[2:10])
				copy(reply[16:], []byte{0x08, 0x81, 0x84, 0x0c}) // hc_login_res.result = 197121
				if n, err := conn.Write(reply); err != nil || n != len(reply) {
					logger.Printf("OBS %s garden-login remote=%s err=%v", addr, remote, err)
					return
				}
				logger.Printf("OBS %s garden-login remote=%s result=197121", addr, remote)
			}
			if agent == 10 && msgid == 1 {
				ownerAid, ok := protobufUintField(frame[12:], 1)
				if !ok || ownerAid == 0 || ownerAid > (1<<63)-1 {
					logger.Printf("OBS %s garden-room-enter remote=%s invalid owner aid", addr, remote)
					continue
				}
				if viewer, owner := strconv.FormatUint(gardenLoginAid, 10), strconv.FormatUint(ownerAid, 10); !store.MayVisit(viewer, owner) {
					// Only friends may visit. The client goes back to its own Garden without a text (gardenEnterRefused), so a
					// banner says why. Its profile card stops the visit before this (friendOnlyVisit).
					body := pbVar(nil, 1, gardenEnterRefused)
					reply := make([]byte, 16+len(body))
					binary.BigEndian.PutUint32(reply, uint32(12+len(body)))
					reply[4], reply[5] = 'G', frame[1]
					copy(reply[6:14], frame[2:10])
					binary.BigEndian.PutUint16(reply[14:16], 1)
					copy(reply[16:], body)
					if _, err := conn.Write(reply); err != nil {
						return
					}
					logger.Printf("OBS %s garden-room-enter refused aid=%d owner=%d: friends only", addr, gardenLoginAid, ownerAid)
					PushNotice(viewer, "This Garden is for friends only.")
					continue
				}
				mapStem := economy.GardenMap(strconv.FormatUint(ownerAid, 10)) // the owner's map: visitors see it
				body := []byte{0x08, 0x81, 0x86, 0x0c, 0x22, byte(len(mapStem))}
				body = append(body, mapStem...)
				body = binary.AppendUvarint(append(body, 0x28), ownerAid)
				body = pbLen(body, 2, gardenSpotList(strconv.FormatUint(ownerAid, 10), mapStem)) // npc_info: the Garden NPCs and gathering spots (garden_gather.go)
				reply := make([]byte, 16+len(body))
				binary.BigEndian.PutUint32(reply, uint32(12+len(body)))
				reply[4], reply[5] = 'G', frame[1]
				copy(reply[6:14], frame[2:10])
				binary.BigEndian.PutUint16(reply[14:16], 1)
				copy(reply[16:], body)
				if n, err := conn.Write(reply); err != nil || n != len(reply) {
					logger.Printf("OBS %s garden-room-enter remote=%s err=%v", addr, remote, err)
					return
				}
				logger.Printf("OBS %s garden-room-enter remote=%s result=197377 map=%s", addr, remote, mapStem)
				creditGardenVisit(gardenLoginAid, ownerAid)
				gardenLeaveIfOtherOwner(gardenLoginAid, ownerAid, logger)
				ClearRoomVisit(gardenLoginAid)
				gardenOwnerAid = ownerAid
				gardenRoomEntered = true
				gardenRelayStarted = false
				copy(gardenRoomTunnel[:], frame[2:10])
			}
			if agent == 10 && msgid == 3 && gardenRoomEntered && length == 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				body := gardenRelayStart(gardenOwnerAid, gardenLoginAid, conn, frame[1], frame[2:10], logger)
				body = append(body, gardenGatherRelay(gardenLoginAid, gardenOwnerAid, economy.NowFunc())...)
				body = append(body, gardenFootprintRelay(gardenLoginAid, gardenOwnerAid, economy.NowFunc())...) // field 5: the footprint pad (garden_footprint.go)
				body = append(body, gardenButlerRelay(gardenOwnerAid, economy.NowFunc())...)                    // fields 8 and 9: the chief (garden_butler.go)
				reply := make([]byte, 16+len(body))
				binary.BigEndian.PutUint32(reply, uint32(12+len(body)))
				reply[4], reply[5] = 'G', frame[1]
				copy(reply[6:14], frame[2:10])
				binary.BigEndian.PutUint16(reply[14:16], 3)
				copy(reply[16:], body)
				if n, err := conn.Write(reply); err != nil || n != len(reply) {
					logger.Printf("OBS %s garden-relay-start remote=%s err=%v", addr, remote, err)
					return
				}
				logger.Printf("OBS %s garden-relay-start remote=%s result=0", addr, remote)
				gardenRelayStarted = true
				hard = time.Time{} // Keep the entered Garden connected until the client disconnects.
				// The completion notice waits for relay-start: the client lists quests itself after entering.
				if err := gardenQuestNotify(conn, frame, takeQuestNotices(gardenLoginAid), takeMoneySync(gardenLoginAid), logger); err != nil {
					logger.Printf("OBS %s garden-quest push remote=%s err=%v", addr, remote, err)
					return
				}
			}
			if agent == 10 && gardenGatherMsg(msgid) && !(gardenRelayStarted && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:])) {
				logger.Printf("GARDEN gather skip msgid=%d relay=%v tunnel=%v", msgid, gardenRelayStarted, bytes.Equal(frame[2:10], gardenRoomTunnel[:]))
			}
			if agent == 10 && gardenGatherMsg(msgid) && gardenRelayStarted && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				if err := gardenGatherHandle(conn, frame, msgid, gardenLoginAid, gardenOwnerAid, gather, logger); err != nil {
					logger.Printf("OBS %s garden-gather remote=%s err=%v", addr, remote, err)
					return
				}
			}
			// The QUEST panel works from a Square too, after only the room enter: a Square resume (131074) reconnects the
			// Garden agent with login + room enter and goes back to the Square with no relay start, and a quest list left
			// unanswered there spun forever (production 2026-11-30). The replies are the player's own quest rows.
			if agent == 10 && gardenQuestMsg(msgid) && gardenRoomEntered && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				if err := gardenQuestHandle(conn, frame, msgid, gardenLoginAid, logger); err != nil {
					logger.Printf("OBS %s garden-quest remote=%s err=%v", addr, remote, err)
					return
				}
			}
			if agent == 10 && gardenLandscapeMsg(msgid) && gardenRelayStarted && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				if err := gardenLandscapeHandle(conn, frame, msgid, gardenLoginAid, gardenOwnerAid, landscape, logger); err != nil {
					logger.Printf("OBS %s garden-landscape remote=%s err=%v", addr, remote, err)
					return
				}
			}
			if agent == 10 && gardenButlerMsg(msgid) && gardenRelayStarted && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				if err := gardenButlerHandle(conn, frame, msgid, gardenLoginAid, logger); err != nil {
					logger.Printf("OBS %s garden-butler remote=%s err=%v", addr, remote, err)
					return
				}
			}
			if agent == 10 && msgid == gardenFootprintReq && gardenRelayStarted && length >= 12 && bytes.Equal(frame[2:10], gardenRoomTunnel[:]) {
				if err := gardenFootprintHandle(conn, frame, gardenLoginAid, gardenOwnerAid, logger); err != nil {
					logger.Printf("OBS %s garden-footprint remote=%s err=%v", addr, remote, err)
					return
				}
			}
			if agent == 10 && msgid == gardenEnterValidateReq { // any tunnel, relay or not: the visit is checked before it starts
				if err := gardenValidateHandle(conn, frame, logger); err != nil {
					logger.Printf("OBS %s garden-validate remote=%s err=%v", addr, remote, err)
					return
				}
			}
			continue
		}
		logger.Printf("OBS %s frame remote=%s agent=%d subtype=%d bytes=%d", addr, remote, agent, subtype, length)
	}
}

// Garden login requires a nonempty sessionKey (field 1) and positive aid
// (field 2). Other protobuf fields can be skipped without exposing their data.
func gardenLoginValid(data []byte) bool {
	hasKey, hasAid := false, false
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 || key>>3 == 0 {
			return false
		}
		data = data[n:]
		switch key & 7 {
		case 0:
			value, n := binary.Uvarint(data)
			if n <= 0 {
				return false
			}
			if key>>3 == 2 {
				hasAid = value > 0 && value <= (1<<63)-1
			}
			data = data[n:]
		case 1:
			if len(data) < 8 {
				return false
			}
			data = data[8:]
		case 2:
			size, n := binary.Uvarint(data)
			if n <= 0 || size > uint64(len(data[n:])) {
				return false
			}
			if key>>3 == 1 {
				hasKey = size > 0
			}
			data = data[n+int(size):]
		case 5:
			if len(data) < 4 {
				return false
			}
			data = data[4:]
		default:
			return false
		}
	}
	return hasKey && hasAid
}

// OnConnected sends a session-only request with implicit packet number zero;
// numbered events carry field 2, distinct from the direct frame's packet ID.
func clientEventPacketNo(data []byte) (uint64, bool) {
	if packetNo, ok := protobufUintField(data, 2); ok {
		return packetNo, true
	}
	if len(data) < 2 || data[0] != 0x0a {
		return 0, false
	}
	size, n := binary.Uvarint(data[1:])
	if n <= 0 || size == 0 || size != uint64(len(data[1+n:])) {
		return 0, false
	}
	return 0, gardenLoginValid(data[1+n:]) // ClientSession also has sessionKey(1) and aid(2).
}

// tlupEvent is one EventRequestData of a numbered ct_clientevent_req. Field numbers come from the
// client serializer (TLUP::EventRequestData::SerializeWithCachedSizes 0x2543c44, written by
// NaQuestManager::ReqSendHeart 0x22b32ac): #1 ServiceId (102 for the heart), #2 Eventid (12 avatar
// heart, 13 pet heart), #3 Param (repeated ParamData).
type tlupEvent struct {
	serviceID, eventID uint64
	names              []string // ParamData names in order; values are never logged
	target             uint64   // youraid Intvalue, 0 when absent
	pet                uint64   // target_pet Intvalue (a petting, ServiceId 101 Eventid 4, or a pet heart), 0 when absent
	errorPopup         uint64   // error_popup Intvalue, echoed by a pet heart's refusal
	questID            int64    // quest_id Intvalue (ServiceId 119 Eventid 1), 0 when absent
	source             string   // client_source Strvalue, echoed by the heart-sent push (tlup_push.go)
	cell               uint64   // cell_idx Intvalue as sent (-1 is 2^64-1), echoed by the heart-sent push
	item               string   // item Strvalue: the item code of a finished chore's furniture (chores.go)
}

// tlupPetStrokes returns the pets a verified numbered TLUP request pets (ServiceId 101, Eventid 4, target_pet). sender
// is recordTLUPEvents' verified aid; 0 (refused or invalid) gives none.
func tlupPetStrokes(data []byte, sender uint64) []uint64 {
	if sender == 0 {
		return nil
	}
	_, events, ok := tlupClientEvents(data)
	if !ok {
		return nil
	}
	var pets []uint64
	for _, ev := range events {
		if ev.serviceID == 101 && ev.eventID == 4 && ev.pet != 0 {
			pets = append(pets, ev.pet)
		}
	}
	return pets
}

// tlupPetHearts returns the pet hearts (ServiceId 102, Eventid 13, target_pet: NaQuestManager::ReqSendHeartPet
// 0x22b7a28) of a verified numbered TLUP request. sender as in tlupPetStrokes.
func tlupPetHearts(data []byte, sender uint64) []tlupEvent {
	if sender == 0 {
		return nil
	}
	_, events, ok := tlupClientEvents(data)
	if !ok {
		return nil
	}
	return slices.DeleteFunc(events, func(ev tlupEvent) bool {
		return ev.serviceID != 102 || ev.eventID != 13 || ev.pet == 0 || ev.isHeart()
	})
}

// tlupQuestDetailRequests extracts quest_id (ParamData.#2 int_val) from any verified event
// with service == 119 && event == 1 (Popup 43 NaFashionBuffPopupLayer).
func tlupQuestDetailRequests(body []byte) []int64 {
	_, events, ok := tlupClientEvents(body)
	if !ok {
		return nil
	}
	var ids []int64
	for _, ev := range events {
		if ev.serviceID == 119 && ev.eventID == 1 && ev.questID > 0 {
			ids = append(ids, ev.questID)
		}
	}
	return ids
}

// isHeart reports whether ev sends a heart to a target. The avatar buttons (Garden, profile,
// ranking) send Eventid 12 and the pet buttons 13, both under ServiceId 102.
func (ev tlupEvent) isHeart() bool {
	return ev.serviceID == 102 && (ev.eventID == 12 || ev.eventID == 13) && ev.target != 0 && ev.target <= (1<<63)-1
}

// recordTLUPEvents logs one credential-free line per event of a numbered TLUP request (sender aid,
// ids and ParamData names) and counts its hearts. It returns the sender and the counted heart events. The packetNo
// reply is the caller's job and goes out either way. bound is the aid the connection
// logged in as (0 before any login): an event whose verified sender is another aid is refused.
func recordTLUPEvents(logger *log.Logger, data []byte, bound uint64) (uint64, []tlupEvent) {
	sender, events, ok := tlupClientEvents(data)
	if !ok {
		logger.Printf("cherry: tlup event invalid or unverified request")
		return 0, nil
	}
	if bound != 0 && sender != bound {
		logger.Printf("cherry: tlup event refused aid=%d: the connection is logged in as aid=%d", sender, bound)
		return 0, nil
	}
	var hearted []tlupEvent
	for _, ev := range events {
		logger.Printf("cherry: tlup event aid=%d service=%d event=%d params=%q", sender, ev.serviceID, ev.eventID, ev.names)
		if !ev.isHeart() {
			continue
		}
		sent, questDone := economy.HeartSend(strconv.FormatUint(sender, 10), strconv.FormatUint(ev.target, 10), economy.NowFunc())
		if questDone {
			heartQuestNotice(sender)
		}
		if sent {
			hearted = append(hearted, ev)
		}
	}
	return sender, hearted
}

// gatewayLoginAid is the account a gateway connection logged in as. Room Party (agent 4) and Square
// (agent 7) log in on the same socket as TLUP (agent 5) and the Garden login (agent 10) is the
// fallback. It returns 0 before any login.
func gatewayLoginAid(rp *roomPartySession, sq *squareSession, gardenAid uint64) uint64 {
	switch {
	case rp.loggedIn:
		return rp.aid
	case sq.loggedIn:
		return sq.aid
	}
	return gardenAid
}

// tlupClientEvents reads one numbered TLUP request: #1 ClientSession (sessionKey #1, aid #2 varint),
// #2 packetNo, #3 EventRequestData. ParamData is #1 Name, #2 Intvalue int64 (youraid is always an
// Intvalue, the atoll of the target aid in ReqSendHeart) and #4 Strvalue (not read). ok is false for
// a missing sender, a sender whose session key is not that account's, or any malformed message, so a bad request counts
// nothing.
func tlupClientEvents(data []byte) (sender uint64, events []tlupEvent, ok bool) {
	sess, found, ok := pbBytesField(data, 1)
	if !ok || !found {
		return 0, nil, false
	}
	sender, ok = verifiedLogin(sess)
	if !ok {
		return 0, nil, false
	}
	bad := false
	valid := pbScan(data, func(field, _ uint64, event []byte) {
		if field != 3 || event == nil {
			return
		}
		ev, evOK := tlupEventRequest(event)
		bad = bad || !evOK
		events = append(events, ev)
	})
	if !valid || bad {
		return 0, nil, false
	}
	return sender, events, true
}

// tlupEventRequest reads one EventRequestData (see tlupEvent).
func tlupEventRequest(data []byte) (tlupEvent, bool) {
	var ev tlupEvent
	bad := false
	valid := pbScan(data, func(f, v uint64, d []byte) {
		switch {
		case f == 1 && d == nil:
			ev.serviceID = v
		case f == 2 && d == nil:
			ev.eventID = v
		case f == 3 && d != nil:
			name, value, str, paramOK := tlupParam(d)
			bad = bad || !paramOK
			ev.names = append(ev.names, name)
			switch name {
			case "youraid":
				ev.target = value
			case "target_pet":
				ev.pet = value
			case "error_popup":
				ev.errorPopup = value
			case "quest_id":
				ev.questID = int64(value)
			case "client_source":
				ev.source = str
			case "cell_idx":
				ev.cell = value
			case "item":
				ev.item = str
			}
		}
	})
	return ev, valid && !bad
}

// tlupParam reads one ParamData (#1 Name string, #2 Intvalue varint, #4 Strvalue string). ok is false when malformed.
func tlupParam(data []byte) (name string, value uint64, str string, ok bool) {
	ok = pbScan(data, func(f, v uint64, d []byte) {
		switch {
		case f == 1 && d != nil:
			name = string(d)
		case f == 2 && d == nil:
			value = v
		case f == 4 && d != nil:
			str = string(d)
		}
	})
	return name, value, str, ok
}

func protobufUintField(data []byte, field uint64) (uint64, bool) {
	var value uint64
	found := false
	for len(data) > 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 || key>>3 == 0 {
			return 0, false
		}
		data = data[n:]
		switch key & 7 {
		case 0:
			fieldValue, n := binary.Uvarint(data)
			if n <= 0 {
				return 0, false
			}
			if key>>3 == field {
				value, found = fieldValue, true
			}
			data = data[n:]
		case 1:
			if len(data) < 8 {
				return 0, false
			}
			data = data[8:]
		case 2:
			size, n := binary.Uvarint(data)
			if n <= 0 || size > uint64(len(data[n:])) {
				return 0, false
			}
			data = data[n+int(size):]
		case 5:
			if len(data) < 4 {
				return 0, false
			}
			data = data[4:]
		default:
			return 0, false
		}
	}
	return value, found
}

func printable(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 0x20 && c < 0x7f {
			out[i] = c
		} else {
			out[i] = '.'
		}
	}
	return string(out)
}
