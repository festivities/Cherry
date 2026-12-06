package economy

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTreasureMoneyRoutesRefuse: the treasure pass is not offered and the special pack list is empty.
func TestTreasureMoneyRoutesRefuse(t *testing.T) {
	mux := http.NewServeMux()
	RegisterTreasureRoutes(mux)
	for path, want := range map[string]string{
		"/v4/bill/prod/treasure/icon?deviceType=Android&marketLocale=": `{"result":{"available":false}}`,
		"/v4/bill/package2/bluemarble/info":                            `{"result":{}}`,
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Fatalf("%s: %d %s, want 200 %s", path, rec.Code, rec.Body, want)
		}
	}
}

// TestTreasureArtRoute: every season art file is served as the original PNG; other names are 404.
func TestTreasureArtRoute(t *testing.T) {
	if _, err := fs.Stat(treasureArtFS, "."); err != nil {
		t.Skip("archive UI art not present")
	}
	mux := http.NewServeMux()
	RegisterTreasureRoutes(mux)
	for _, file := range TreasureSeasonArt {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+TreasureArtPath(file), nil))
		want, _ := fs.ReadFile(treasureArtFS, file)
		if rec.Code != 200 || len(want) < 1000 || rec.Body.String() != string(want) {
			t.Fatalf("%s = %d (%d bytes), want the original %d bytes", file, rec.Code, rec.Body.Len(), len(want))
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cherry/treasure/marble_main_board.png", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unlisted file = %d, want 404", rec.Code)
	}
	// Every configured per-season look's files are served byte for byte and rotate by season ID.
	d := ActiveTreasureData()
	if len(d.Art.Looks) < 3 {
		t.Fatalf("expected at least 3 season looks, got %d", len(d.Art.Looks))
	}
	for i, lk := range d.Art.Looks {
		sid := d.Season.ID + int64(i)
		if got, want := TreasureBoardPictureFor(d, sid), "cherry/treasure/"+lk.Board; got != want {
			t.Errorf("season %d board = %q, want %q", sid, got, want)
		}
		if got, want := TreasureBackgroundPictureFor(d, sid), "cherry/treasure/"+lk.Background; got != want {
			t.Errorf("season %d bg = %q, want %q", sid, got, want)
		}
		if got, want := TreasureSeasonPictureFor(d, sid, 4), "cherry/treasure/"+lk.MainBannerNormal; got != want {
			t.Errorf("season %d banner = %q, want %q", sid, got, want)
		}
		for _, f := range lk.allFiles() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cherry/treasure/"+f.file, nil))
			want, err := fs.ReadFile(treasureArtFS, treasureSeasonDir+f.file)
			if err != nil || rec.Code != http.StatusOK || rec.Body.String() != string(want) {
				t.Errorf("look %d %s (%s): code=%d err=%v len=%d/%d", i, f.name, f.file, rec.Code, err, rec.Body.Len(), len(want))
			}
		}
	}
	// Wraps around cleanly after len(Looks).
	if got, want := TreasureBoardPictureFor(d, d.Season.ID+int64(len(d.Art.Looks))), TreasureBoardPictureFor(d, d.Season.ID); got != want {
		t.Errorf("wrap board = %q, want %q", got, want)
	}
	// Unverified board (skin_1577958258.png has a different painted ring) is refused.
	bad := *d
	bad.Art.Looks = append([]TreasureSeasonLook(nil), d.Art.Looks...)
	bad.Art.Looks[0].Board = "skin_1577958258.png"
	if err := checkTreasureArt(bad.Art, bad.Board.Ring); err == nil {
		t.Fatal("unverified board skin_1577958258.png was accepted")
	}
}
