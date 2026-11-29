package thumbs

import (
	"slices"
	"testing"

	"cherry/internal/assets"
	"cherry/internal/testutil"
)

func TestGardenRequiredFiles(t *testing.T) {
	// Starter Clear Weather (428200004): dirMask=0, isAni=0 -> zero required files.
	clearWeather := "0;0;3;0;1;1;1;0;0;0;0;1;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;"
	if got, ok := GardenRequiredFiles(428200004, []byte(clearWeather)); !ok || len(got) != 0 {
		t.Fatalf("clear weather = %v, %v; want empty, true", got, ok)
	}
	// Starter Default Mood (429300005): solid RGB only, hasP1=0, hasP2=0 -> zero required files.
	defaultMood := "0;0;3;89;85;79;0;0;0;255;255;255;0;0;0;0;0;0;0;0;"
	if got, ok := GardenRequiredFiles(429300005, []byte(defaultMood)); !ok || len(got) != 0 {
		t.Fatalf("default mood = %v, %v; want empty, true", got, ok)
	}
	// Pattern Mood (429300026): hasP1=1 -> requires pattern_1.png.
	patMood := "0;0;3;42;86;59;1;1;240;640;0;255;255;255;0;0;0;0;0;0;0;0;"
	if got, ok := GardenRequiredFiles(429300026, []byte(patMood)); !ok || !slices.Equal(got, []string{"pattern_1.png"}) {
		t.Fatalf("pattern mood = %v, %v; want [pattern_1.png], true", got, ok)
	}
	// Animated 2-layer house with fl+fr (428300250 GUHO0006Y): requires BOTH fl and fr l0/l1 + aniproj + ani PNGs.
	house250 := "0;1;4;128;8;8;7;0;1;0;1;2;0;0;0;0;0;0;195;106;0;0;132;46;0;0;46;95;0;0;200;106;0;0;106;1;0;0;1;0;0;2;1.png;2.png;1;0;1;340.0;440.0;40;0;0;0;0;0;0;0;0;"
	want250 := []string{"1.png", "2.png", "428300250.aniproj", "fl_l0_a00.png", "fl_l1_a00.png", "fr_l0_a00.png", "fr_l1_a00.png"}
	if got, ok := GardenRequiredFiles(428300250, []byte(house250)); !ok || !slices.Equal(got, want250) {
		t.Fatalf("house250 = %v, %v; want %v, true", got, ok, want250)
	}
	// Music player (429900004) with BGM flag (v2=1) and dirMask=64 (fl_l0 only).
	music := "0;0;3;0;3;3;3;0;0;0;0;2;0;0;0;0;0;0;64;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;0;1;0;0;0;0;0;0;0;0;0;1;0;0;"
	wantMusic := []string{"BGM.ogg", "fl_l0_a00.png"}
	if got, ok := GardenRequiredFiles(429900004, []byte(music)); !ok || !slices.Equal(got, wantMusic) {
		t.Fatalf("music = %v, %v; want %v, true", got, ok, wantMusic)
	}
	// Truncated / bogus artsitem returns ok=false.
	if _, ok := GardenRequiredFiles(428300005, []byte("x")); ok {
		t.Fatal("accepted bogus artsitem")
	}
}

// TestGardenRequiredFilesArchive verifies that every starter Garden NPC in the device archive has
// zero missing required files, and that known incomplete archive items (like 428200061 and 428300250)
// are caught by GardenRequiredFiles.
func TestGardenRequiredFilesArchive(t *testing.T) {
	testutil.UseArchive(t)
	ix := assets.Archive.Items()
	starters := []int64{
		428200004, 428300005, 428500002, 428600001, 428700001, 428800002, 428900002,
		429000002, 429100002, 429200002, 429300005, 429400001, 429500004, 429600001, 429900004,
	}
	for _, id := range starters {
		raw, err := assets.Archive.ReadItem("garden", id, "1409_iteminfo.artsitem")
		if err != nil {
			t.Fatalf("starter %d read artsitem: %v", id, err)
		}
		req, ok := GardenRequiredFiles(id, raw)
		if !ok {
			t.Fatalf("starter %d unparseable artsitem", id)
		}
		for _, f := range req {
			if !ix.HasFile("garden", id, f) {
				t.Errorf("starter %d missing required file %s", id, f)
			}
		}
	}
	for _, broken := range []int64{428200061, 428300250, 429100078, 429300026} {
		raw, err := assets.Archive.ReadItem("garden", broken, "1409_iteminfo.artsitem")
		if err != nil {
			continue // only check if present in the mounted test roots
		}
		req, ok := GardenRequiredFiles(broken, raw)
		if !ok {
			t.Fatalf("broken %d unparseable", broken)
		}
		missing := false
		for _, f := range req {
			if !ix.HasFile("garden", broken, f) {
				missing = true
				break
			}
		}
		if !missing {
			t.Errorf("expected known incomplete item %d to have missing required files", broken)
		}
	}
}
