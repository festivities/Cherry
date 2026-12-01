package store

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// TestSquareRoomCapOverride: unset, the default applies; a stored 2..100 replaces it; a bad value is ErrBadInput and changes
// nothing; a stored value outside the range reads as no value; clearing brings the default back. Each change is audited.
func TestSquareRoomCapOverride(t *testing.T) {
	if got := SquareRoomCap(SquareRoomCapDefault); got != SquareRoomCapDefault {
		t.Fatalf("without a database SquareRoomCap = %d, want the default", got)
	}
	docStore(t)
	if n, set, err := SquareRoomCapSetting(); err != nil || set || n != 0 {
		t.Fatalf("unset: %d %t %v", n, set, err)
	}
	if got := SquareRoomCap(SquareRoomCapDefault); got != 20 {
		t.Fatalf("unset SquareRoomCap = %d, want the default 20", got)
	}

	if err := SetSquareRoomCap(5, "dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := SquareRoomCap(SquareRoomCapDefault); got != 5 {
		t.Fatalf("set SquareRoomCap = %d, want 5", got)
	}
	if n, set, err := SquareRoomCapSetting(); err != nil || !set || n != 5 {
		t.Fatalf("set: %d %t %v", n, set, err)
	}
	for _, bad := range []int{SquareRoomCapMin - 1, SquareRoomCapMax + 1} {
		if err := SetSquareRoomCap(bad, "dev-owner"); !errors.Is(err, ErrBadInput) {
			t.Fatalf("SetSquareRoomCap(%d) = %v, want ErrBadInput", bad, err)
		}
	}
	if got := SquareRoomCap(SquareRoomCapDefault); got != 5 {
		t.Fatalf("a refused value changed the room size to %d", got)
	}

	d := attachedDB()
	if err := d.Update(func(tx *sql.Tx) error { return setMetaTx(tx, squareRoomCapKey, "500") }); err != nil {
		t.Fatal(err)
	}
	if got := SquareRoomCap(SquareRoomCapDefault); got != SquareRoomCapDefault {
		t.Fatalf("a stored 500 reads as %d, want the default", got)
	}

	if err := ClearSquareRoomCap("dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := SquareRoomCap(SquareRoomCapDefault); got != 20 {
		t.Fatalf("cleared SquareRoomCap = %d, want the default 20", got)
	}
	if _, set, _ := SquareRoomCapSetting(); set {
		t.Fatal("cleared room size still reads as set")
	}
	row, ok := settingAudit(t, "setting", squareRoomCapKey)
	if !ok || row.Actor != "dev-owner" || !strings.Contains(row.Detail, `"new":"default"`) {
		t.Fatalf("no clear row by the owner: %+v", row)
	}
	if !strings.Contains(row.Detail, `"old":"500"`) {
		t.Fatalf("clear row does not name the stored value 500: %s", row.Detail)
	}
}

// TestRoomPartyCapOverride: unset, the caller's room-size fallback applies; a stored 1..100 replaces it;
// out-of-range values return ErrBadInput without mutating; clearing restores the fallback; each change is audited.
func TestRoomPartyCapOverride(t *testing.T) {
	if got := RoomPartyCap(10); got != 10 {
		t.Fatalf("without a database RoomPartyCap = %d, want fallback 10", got)
	}
	docStore(t)
	if n, set, err := RoomPartyCapSetting(); err != nil || set || n != 0 {
		t.Fatalf("unset: %d %t %v", n, set, err)
	}
	if got := RoomPartyCap(5); got != 5 {
		t.Fatalf("unset RoomPartyCap(5) = %d, want 5", got)
	}

	if err := SetRoomPartyCap(12, "dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := RoomPartyCap(5); got != 12 {
		t.Fatalf("set RoomPartyCap(5) = %d, want 12", got)
	}
	if n, set, err := RoomPartyCapSetting(); err != nil || !set || n != 12 {
		t.Fatalf("set: %d %t %v", n, set, err)
	}
	for _, bad := range []int{RoomPartyCapMin - 1, RoomPartyCapMax + 1} {
		if err := SetRoomPartyCap(bad, "dev-owner"); !errors.Is(err, ErrBadInput) {
			t.Fatalf("SetRoomPartyCap(%d) = %v, want ErrBadInput", bad, err)
		}
	}
	if got := RoomPartyCap(5); got != 12 {
		t.Fatalf("a refused value changed RoomPartyCap to %d", got)
	}

	d := attachedDB()
	if err := d.Update(func(tx *sql.Tx) error { return setMetaTx(tx, roomPartyCapKey, "500") }); err != nil {
		t.Fatal(err)
	}
	if got := RoomPartyCap(7); got != 7 {
		t.Fatalf("a stored 500 reads as %d, want fallback 7", got)
	}

	if err := ClearRoomPartyCap("dev-owner"); err != nil {
		t.Fatal(err)
	}
	if got := RoomPartyCap(10); got != 10 {
		t.Fatalf("cleared RoomPartyCap(10) = %d, want 10", got)
	}
	if _, set, _ := RoomPartyCapSetting(); set {
		t.Fatal("cleared Room Party cap still reads as set")
	}
	row, ok := settingAudit(t, "setting", roomPartyCapKey)
	if !ok || row.Actor != "dev-owner" || !strings.Contains(row.Detail, `"new":"default"`) {
		t.Fatalf("no clear row by the owner: %+v", row)
	}
	if !strings.Contains(row.Detail, `"old":"500"`) {
		t.Fatalf("clear row does not name the stored value 500: %s", row.Detail)
	}
}
