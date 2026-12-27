package lpn

import (
	"encoding/binary"
	"maps"
	"testing"

	"cherry/internal/economy"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// TestGatewayPetHeart sends the stock pet heart (NaQuestManager::ReqSendHeartPet 0x22b7a28) twice: the first is
// answered with quest action 117, the second (cooldown) with 118. Without an answer the bubble spins forever.
func TestGatewayPetHeart(t *testing.T) {
	testutil.InstallAccounts(t, map[string]*store.Account{
		"ptok-9723": {AccessToken: "ptok-9723", SessionKey: "sk", Aid: "9723", Name: "S"},
		"ptok-9724": {AccessToken: "ptok-9724", SessionKey: "sk", Aid: "9724", Name: "T",
			Pets: []store.PetItem{{ID: 972401, Cd: "PUPE0000G", Name: "Pet", Hearts: 4}}},
	})
	testutil.SetLab(t, "9723", false)
	testutil.SetLab(t, "9724", false)
	client, stop := heartGateway(t)
	defer stop()

	send := func(source string) (uint64, map[string]any) {
		t.Helper()
		heart := tlupEventData(102, 13, tlupParamData("target_pet", 972401), tlupParamStr("client_source", source), tlupParamData("error_popup", 1))
		if _, err := client.Write(tlupDFrame(heartTestSession, 1, tlupClientEvent(9723, 7, heart))); err != nil {
			t.Fatal(err)
		}
		readSessionFrame(t, client) // the packetNo reply
		push := readSessionFrame(t, client)
		if msgid := binary.BigEndian.Uint16(push[20:22]); msgid != tlupQuestEventMsg {
			t.Fatalf("answer msgid = %d", msgid)
		}
		return decodeStrokeAnswer(t, push[22:])
	}
	id, params := send("ROOM")
	want := map[string]any{"target_pet": int64(972401), "client_source": "ROOM", "quest_name": "HEART",
		"quest_total_count": economy.HeartBase(), "quest_count": int64(1), "pet_heart_recv_count": int64(5)}
	if id != 117 || !maps.Equal(params, want) {
		t.Fatalf("counted heart: %d %v, want 117 %v", id, params, want)
	}
	id, params = send("PETPROFILE")
	want = map[string]any{"target_pet": int64(972401), "client_source": "PETPROFILE", "errorcode": int64(1), "error_popup": int64(1)}
	if id != 118 || !maps.Equal(params, want) {
		t.Fatalf("refused heart: %d %v, want 118 %v", id, params, want)
	}
	expectNoPush(t, client)
}
