package economy

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"cherry/internal/store"
	"cherry/internal/testutil"
)

// petHeartOwner gives aid one adopted pet and returns its petId.
func petHeartOwner(aid string, id int64) int64 {
	store.AccountsMu.Lock()
	defer store.AccountsMu.Unlock()
	acc := store.AccountByAidLocked(aid)
	acc.Pets = append(acc.Pets, store.PetItem{ID: id, Cd: "PUPE0000G", Name: "Pet", Rep: true})
	return id
}

// TestPetHeartSend: a pet heart follows the avatar heart rules with the pet as the target; the owner's own count stays.
func TestPetHeartSend(t *testing.T) {
	heartAccounts(t, "9860", "9861", "9862")
	pet, second, own := petHeartOwner("9861", 986101), petHeartOwner("9861", 986102), petHeartOwner("9860", 986001)
	now := jstAt(22, 12, 0)

	base := HeartBase()
	for _, c := range []struct {
		name           string
		sender         string
		pet            int64
		at             time.Time
		sent           bool
		received, used int64
	}{
		{"first heart", "9860", pet, now, true, 1, 1},
		{"same pet, cooldown", "9860", pet, now.Add(time.Hour), false, 1, 1},
		{"the owner's other pet", "9860", second, now, true, 1, 2},
		{"own pet", "9860", own, now, true, 1, 3},
		{"another sender", "9862", pet, now, true, 2, 1},
		{"no such pet", "9860", 42, now, false, 0, 3},
		{"same pet, cooldown over", "9860", pet, now.Add(HeartCooldown() + time.Minute), true, 3, 1},
	} {
		got := PetHeartSend(c.sender, c.pet, c.at)
		want := PetHeart{Sent: c.sent, Received: c.received, Used: c.used, Base: base}
		if c.sent { // named only when it counted: the owner gets a banner
			want.Owner, want.Name = "9861", "Pet"
			if c.pet == own {
				want.Owner = "9860"
			}
		}
		if got != want {
			t.Fatalf("%s: %+v, want %+v", c.name, got, want)
		}
	}
	if got := PetHeartSend("1", pet, now); got.Sent {
		t.Fatal("a heart of an unknown sender counted")
	}
	if got := HeartsReceived("9861"); got != 0 {
		t.Fatalf("the owner received %d avatar hearts from pet hearts", got)
	}
	if !HeartReceivableAt("9860", "9861", now) {
		t.Fatal("a pet heart put the owner's avatar on cooldown")
	}

	// The pet's popup shows the count.
	detail := miniPetResult(t, miniPetReq(t, "htok-9860", http.MethodGet, "book/race/detail?petId="+strconv.FormatInt(pet, 10), ""))
	if detail["receiveHeart"] != float64(3) {
		t.Fatalf("detail receiveHeart = %v, want 3", detail["receiveHeart"])
	}
}

// TestPetHeartQuestAndRollback: pet hearts complete the daily quest, and a failed save changes nothing.
func TestPetHeartQuestAndRollback(t *testing.T) {
	heartAccounts(t, "9863", "9864")
	now := jstAt(22, 12, 0)
	quest := HeartQuestCount()
	for i := range quest {
		r := PetHeartSend("9863", petHeartOwner("9864", 986401+i), now)
		if !r.Sent || r.QuestDone != (i == quest-1) {
			t.Fatalf("heart %d: %+v", i+1, r)
		}
	}
	if acc := heartAccount(t, "9863"); acc.Cash != HeartRewardCash() || acc.Gems != HeartRewardGems() {
		t.Fatalf("quest paid %d Cash, %d Gems", acc.Cash, acc.Gems)
	}
	own := petHeartOwner("9863", 986301)
	other := petHeartOwner("9864", 986499)
	testutil.FailSaves(t)
	for _, id := range []int64{own, other} {
		if r := PetHeartSend("9863", id, now); r.Sent || r.Received != 0 || r.Used != quest {
			t.Fatalf("after a failed save: %+v", r)
		}
	}
}
