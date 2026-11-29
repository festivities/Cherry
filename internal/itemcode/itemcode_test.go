package itemcode

import "testing"

// TestIDRoundTrip: a code maps to the numeric id the client derives (attr*1e8 + type*1e7 + cat*1e5 + base36
// tail), and back. Non-canonical codes and tails of 1e5 or more do not parse.
func TestIDRoundTrip(t *testing.T) {
	for code, want := range map[string]int64{
		"RUGO007DR": 122009567, // room (R, U), GO (20): tail 007DR = 9567
		"RUTD003K2": 121704610, // room, TD (17): tail 003K2 = 4610
		"GULS0255R": 428499999, // landscape (G, U), LS (84): tail 0255R = 99999, the top of Cherry's block
		"CAFA0000S": 233900028, // animal face (cat 39): a 10.1 folder of the santi backup
		"CAEA0000E": 235700014, // animal ear (cat 57): a 10.1 folder of the santi backup
		"CATL00006": 235800006, // animal tail (cat 58): a 10.1 folder of the santi backup
		"GUEF00004": 428200004, // garden weather (cat 82)
		"GUHO00005": 428300005, // garden house (cat 83)
		"GUBH00002": 428500002, // garden bench (cat 85)
		"GUGH00001": 428600001, // garden warp hole (cat 86)
		"GUMB00001": 428700001, // garden mailbox (cat 87)
		"GUCI00002": 428800002, // garden circle sign (cat 88)
		"GUFC00002": 428900002, // garden workshop (cat 89)
		"GUSS00002": 429000002, // garden warp stone (cat 90)
		"GUEV00002": 429100002, // garden event balloons (cat 91)
		"GUFS00002": 429200002, // garden footprint pad (cat 92)
		"GUBP00005": 429300005, // garden mood (cat 93)
		"GUET00001": 429400001, // garden essence tree (cat 94)
		"GUOR00004": 429500004, // garden ore crystal (cat 95)
		"GUBL00001": 429600001, // garden bell (cat 96)
		"GUSO00001": 429800001, // garden shop (cat 98)
		"GUMG00004": 429900004, // garden music player (cat 99)
	} {
		id, ok := ID(code)
		if !ok || id != want {
			t.Errorf("ID(%q) = %d %v, want %d", code, id, ok, want)
		}
		if back, ok := Code(want); !ok || back != code {
			t.Errorf("Code(%d) = %q %v, want %q", want, back, ok, code)
		}
	}
	for _, code := range []string{"RUGO007dr", "RUXX00001", "RUGO0ZZZZZ", "RUGO007D", "XUGO007DR"} {
		if id, ok := ID(code); ok {
			t.Errorf("ID(%q) = %d, want rejected", code, id)
		}
	}
}
