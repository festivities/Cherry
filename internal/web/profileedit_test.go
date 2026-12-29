package web

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cherry/internal/config"
	"cherry/internal/store"
	"cherry/internal/testutil"
)

// profileEditFixture: dp-owner (1201, "Yuki") has a saved profile with mixed secret flags and dp-visitor
// (1202) has none. The account store is in memory unless a test attaches a database.
func profileEditFixture(t *testing.T) {
	t.Helper()
	owner := &store.Account{AccessToken: "dp-owner", SessionKey: "sk", Aid: "1201", Name: "Yuki",
		DiaryProfile: &store.DiaryProfile{Location: "Osaka", LocationSecret: true, Sex: "female",
			BirthDay: "0325", BirthDaySecret: true, BloodType: "A", Job: "student", JobSecret: true}}
	visitor := &store.Account{AccessToken: "dp-visitor", SessionKey: "sk", Aid: "1202", Name: "Ken"}
	installSocialTestAccounts(t, map[string]*store.Account{"dp-owner": owner, "dp-visitor": visitor})
}

func diaryProfileResult(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Result
}

func checkFields(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
}

func TestDiaryProfileGetShapeAndTypes(t *testing.T) {
	profileEditFixture(t)
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/diary/profile/1201", ""))
	want := map[string]any{ // JSON types as SetDiaryProfileData reads them: strings, bools, status an int
		"avatarId": "1201", "nickname": "Yuki", "status": float64(1), "created": true,
		"location": "Osaka", "locationSecret": true,
		"sex": "female", "sexSecret": false,
		"birthDay": "0325", "birthDaySecret": true,
		"bloodType": "A", "bloodTypeSecret": false,
		"job": "student", "jobSecret": true,
	}
	if len(got) != len(want) {
		t.Fatalf("keys = %d, want %d: %v", len(got), len(want), got)
	}
	checkFields(t, got, want)

	empty := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/diary/profile/1202", ""))
	if len(empty) != len(want) {
		t.Fatalf("unsaved profile keys = %d, want %d", len(empty), len(want))
	}
	checkFields(t, empty, map[string]any{"nickname": "Ken", "location": "", "locationSecret": false, "created": true})

	if rec := serve(t, http.MethodGet, "/v4/diary/profile/"+store.FriendAID); rec.Code != http.StatusOK {
		t.Errorf("friend profile = %d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(t, http.MethodGet, "/v4/diary/profile/9999"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown aid = %d, want 404", rec.Code)
	}
}

func TestDiaryProfileSecretFieldsHiddenFromOthers(t *testing.T) {
	profileEditFixture(t)
	want := map[string]any{ // secret values blanked, flags kept so the client masks them
		"location": "", "locationSecret": true, "sex": "female", "sexSecret": false,
		"birthDay": "", "birthDaySecret": true, "bloodType": "A", "bloodTypeSecret": false,
		"job": "", "jobSecret": true,
	}
	visitor := diaryProfileResult(t, socialTestRequestAs(t, "dp-visitor", http.MethodGet, "/v4/diary/profile/1201", ""))
	checkFields(t, visitor, want)
	anonymous := diaryProfileResult(t, serve(t, http.MethodGet, "/v4/diary/profile/1201"))
	checkFields(t, anonymous, want)
}

func TestDiaryProfileSaveGetRoundTrip(t *testing.T) {
	profileEditFixture(t)
	// The native body ends in a NUL terminator, which UnmarshalNativeJSON strips.
	body := `{"location":"Kyoto","locationSecret":false,"sex":"male","sexSecret":true,"birthDay":"1104","birthDaySecret":false,` +
		`"bloodType":"O","bloodTypeSecret":true,"job":"designer","jobSecret":false}` + "\x00"
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/intro/", body); rec.Code != http.StatusOK || rec.Body.String() != `{"result":true}` {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/diary/profile/1201", ""))
	checkFields(t, got, map[string]any{"location": "Kyoto", "locationSecret": false, "sex": "male", "sexSecret": true,
		"birthDay": "1104", "birthDaySecret": false, "bloodType": "O", "bloodTypeSecret": true, "job": "designer", "jobSecret": false})
	// The visitor sees the same record with the secret values blanked (sex, blood type).
	visitor := diaryProfileResult(t, socialTestRequestAs(t, "dp-visitor", http.MethodGet, "/v4/diary/profile/1201", ""))
	checkFields(t, visitor, map[string]any{"sex": "", "sexSecret": true, "bloodType": "", "bloodTypeSecret": true, "job": "designer", "jobSecret": false})
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/profile/1201", ""); rec.Code != http.StatusOK {
		t.Errorf("social profile route = %d, want 200 (the POST routes must not change GET)", rec.Code)
	}
}

func TestDiaryProfileSaveSurvivesReload(t *testing.T) {
	profileEditFixture(t)
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID, store.LatestAcc = 1300, store.AccountByTokenLocked("dp-owner")
	store.AccountsMu.Unlock()
	body := `{"location":"Nara","locationSecret":true,"sex":"","sexSecret":false,"birthDay":"","birthDaySecret":false,` +
		`"bloodType":"","bloodTypeSecret":false,"job":"nurse","jobSecret":false}`
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/intro/", body); rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked("dp-owner")
	store.AccountsMu.Unlock()
	if acc == nil || acc.DiaryProfile == nil {
		t.Fatalf("reloaded owner has no diary profile: %+v", acc)
	}
	if dp := *acc.DiaryProfile; dp.Location != "Nara" || !dp.LocationSecret || dp.Job != "nurse" || dp.Sex != "" {
		t.Fatalf("reloaded profile = %+v", dp)
	}
}

func TestDiaryProfileImageListShape(t *testing.T) {
	profileEditFixture(t)
	for _, aid := range []string{"1201", store.FriendAID} {
		rec := serve(t, http.MethodGet, "/v4/diary/profile/image/"+aid)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"result":{"imageList":[]}}` {
			t.Errorf("image list %s = %d %s", aid, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(t, http.MethodGet, "/v4/diary/profile/image/9999"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown aid image list = %d, want 404", rec.Code)
	}
}

func TestMileageInvenShape(t *testing.T) {
	rec := serve(t, http.MethodGet, "/v4/mileage/inven/items?timestamp=0&page=-1&size=-1")
	want := `{"result":{"items":[],"totalCount":"0","nextCursor":"","previousCursor":""}}`
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("mileage = %d %s, want %s", rec.Code, rec.Body.String(), want)
	}
}

func TestProfileIntroSaveRejectsBadBoundary(t *testing.T) {
	profileEditFixture(t)
	bad := map[string]string{
		"number as text": `{"location":5}`,
		"bool as text":   `{"sex":true}`,
		"text as flag":   `{"birthDaySecret":"true"}`,
		"too long":       `{"job":"` + strings.Repeat("a", 33) + `"}`,
		"control char":   `{"location":"a\u0001b"}`,
		"not json":       `{"location":`,
	}
	for name, body := range bad {
		if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/intro/", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	if rec := socialTestRequestAs(t, "", http.MethodPost, "/v4/profile/intro/", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("no session = %d, want 404", rec.Code)
	}
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/profile/intro/", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET save route = %d, want 404", rec.Code)
	}
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/diary/profile/1201", ""))
	checkFields(t, got, map[string]any{"location": "Osaka", "job": "student"})
}

func TestAvatarProfileStatusSaveGetRoundTrip(t *testing.T) {
	profileEditFixture(t)
	// The native body ends in a NUL; name, bg and badgeIconNo are read by the client but not stored.
	body := `{"name":"Yuki","intro":"hello, cherry","bg":"","badgeIconNo":"0"}` + "\x00"
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", body); rec.Code != http.StatusOK || rec.Body.String() != `{"result":true}` {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	// GET /v4/profile/<aid> returns the Status Message as result.intro (ParseJson reads it as a string).
	for _, token := range []string{"dp-owner", "dp-visitor", ""} {
		got := diaryProfileResult(t, socialTestRequestAs(t, token, http.MethodGet, "/v4/profile/1201", ""))
		checkFields(t, got, map[string]any{"intro": "hello, cherry", "name": "Yuki"})
	}
	// The status save keeps the diary profile fields.
	checkFields(t, diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/diary/profile/1201", "")),
		map[string]any{"location": "Osaka", "job": "student"})
	// Saving the diary profile keeps the Status Message.
	intro := `{"location":"Nara","locationSecret":false,"sex":"","sexSecret":false,"birthDay":"","birthDaySecret":false,` +
		`"bloodType":"","bloodTypeSecret":false,"job":"nurse","jobSecret":false}`
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/intro/", intro); rec.Code != http.StatusOK {
		t.Fatalf("diary save = %d %s", rec.Code, rec.Body.String())
	}
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-visitor", http.MethodGet, "/v4/profile/1201", ""))
	checkFields(t, got, map[string]any{"intro": "hello, cherry"})
	// An empty status clears it; the accounts store keeps the field under its JSON name.
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", `{"intro":""}`); rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body.String())
	}
	cleared := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/profile/1201", ""))
	checkFields(t, cleared, map[string]any{"intro": ""})
}

func TestProfilePhotoSaveRoundTrip(t *testing.T) {
	testutil.UseDatabase(t)
	profileEditFixture(t)
	// The photo is one account 1201 uploaded; a picture another account uploaded is refused.
	own := "/lineplay/d/download.nhn?oid=1201_1760000000&ctime=1760000000&userid=1201"
	recordPicture(t, store.MediaDiary, "1201", "1201", "1760000000", "1201_1760000000")
	foreign := `[{"imageId":"8","imageUrl":"/lineplay/d/download.nhn?oid=1202_1760000001&ctime=1760000001&userid=1202","mainImage":false}]` + "\x00"
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/image", foreign); rec.Code != http.StatusBadRequest {
		t.Fatalf("foreign photo save = %d, want 400", rec.Code)
	}
	body := `[{"imageId":"7","imageUrl":"` + own + `","mainImage":true}]` + "\x00"
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/image", body); rec.Code != http.StatusOK {
		t.Fatalf("photo save = %d %s", rec.Code, rec.Body.String())
	}
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-visitor", http.MethodGet, "/v4/diary/profile/image/1201", ""))
	list, _ := got["imageList"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["imageId"] != "1760000000" || list[0].(map[string]any)["mainImage"] != true {
		t.Fatalf("imageList = %v", got["imageList"])
	}
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/image", `{"imageId":"7"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("object body = %d, want 400", rec.Code)
	}
	if rec := socialTestRequestAs(t, "", http.MethodPost, "/v4/profile/image", `[]`); rec.Code != http.StatusNotFound {
		t.Errorf("no session = %d, want 404", rec.Code)
	}
}

// TestProfilePhotosAsTheAppSendsThem follows the Diary's Profile tab: the app uploads to /lineplay/p/, saves the URL without a
// leading slash and with an empty imageId, and asks for the pictures back with the two square tids.
func TestProfilePhotosAsTheAppSendsThem(t *testing.T) {
	testutil.UseDatabase(t)
	uploadConfig(t, config.Config{DataDir: t.TempDir()})
	profileEditFixture(t)
	url := func(ctime string) string {
		return "lineplay/p/download.nhn?oid=1201_" + ctime + "&ctime=" + ctime + "&userid=1201"
	}
	for i, ctime := range []string{"1760000001", "1760000002"} {
		req := diaryUploadRequest(t, diaryParamsJSON(t, "1201", ctime, "1201_"+ctime), diaryTestImage(t, "jpeg", 900, 700+i, 90), "image/jpeg")
		req.URL.Path = "/lineplay/p/upload.nhn"
		req.Header.Set("Cookie", "AV_AUTH=dp-owner")
		rec := httptest.NewRecorder()
		NewMux().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("upload %s = %d %s", ctime, rec.Code, rec.Body.String())
		}
	}
	save := func(rows string) {
		t.Helper()
		if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/image", rows+"\n\x00"); rec.Code != http.StatusOK {
			t.Fatalf("save %s = %d %s", rows, rec.Code, rec.Body.String())
		}
	}
	shown := func() (ids []string) {
		t.Helper()
		got := diaryProfileResult(t, socialTestRequestAs(t, "dp-visitor", http.MethodGet, "/v4/diary/profile/image/1201", ""))
		for _, row := range got["imageList"].([]any) {
			row := row.(map[string]any)
			ids = append(ids, row["imageId"].(string))
			if row["imageUrl"] != url(row["imageId"].(string)) {
				t.Fatalf("imageUrl = %v", row["imageUrl"])
			}
		}
		return ids
	}
	row := func(id, url string, main bool) string {
		return fmt.Sprintf(`{"imageId":%q,"imageUrl":%q,"mainImage":%t}`, id, url, main)
	}
	want := []string{"1760000001", "1760000002"}
	// Both new pictures have an empty id; a second save repeats one of them and holds an empty row.
	save("[" + row("", url(want[0]), true) + "," + row("", url(want[1]), false) + "]")
	if got := shown(); !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	save("[" + row(want[0], url(want[0]), true) + "," + row("", "", false) + "," + row("", url(want[1]), false) + "," + row("", url(want[1]), false) + "]")
	if got := shown(); !slices.Equal(got, want) {
		t.Fatalf("ids after a second save = %v, want %v", got, want)
	}
	for tid, size := range map[string][2]int{"": {900, 700}, "f640x640": {640, 640}, "f150x150": {150, 150}} {
		target := "/" + url(want[0])
		if tid != "" {
			target += "&tid=" + tid
		}
		rec := serve(t, http.MethodGet, target)
		cfg, err := jpeg.DecodeConfig(rec.Body)
		if rec.Code != http.StatusOK || err != nil || [2]int{cfg.Width, cfg.Height} != size {
			t.Errorf("tid %q = %d %dx%d %v, want %v", tid, rec.Code, cfg.Width, cfg.Height, err, size)
		}
	}
	for name, rows := range map[string]string{
		"another player's": row("", "lineplay/p/download.nhn?oid=1202_1760000001&ctime=1760000001&userid=1202", true),
		"never uploaded":   row("", url("1760000009"), true),
		"not a picture":    row("", "https://example.com/a.jpg", true),
	} {
		if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/profile/image", "["+rows+"]"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s picture = %d, want 400", name, rec.Code)
		}
	}
	save("null") // the app's save without pictures
	if got := shown(); len(got) != 0 {
		t.Fatalf("ids after an empty save = %v", got)
	}
}

func TestSquareCrop(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 9, 3))
	img.Set(4, 1, color.RGBA{R: 200, A: 255})
	got := squareCrop(img, 5) // smaller than asked: the middle square, not enlarged
	if b := got.Bounds(); b.Dx() != 3 || b.Dy() != 3 {
		t.Fatalf("bounds = %v", b)
	}
	if r, _, _, _ := got.At(got.Bounds().Min.X+1, got.Bounds().Min.Y+1).RGBA(); r>>8 != 200 {
		t.Fatalf("the middle pixel is not in the middle: %d", r>>8)
	}
}

func TestGenerateLink(t *testing.T) {
	profileEditFixture(t)
	prev := config.Current()
	t.Cleanup(func() { config.Activate(prev) })
	get := func(token, rest string) (int, string) {
		rec := socialTestRequestAs(t, token, http.MethodGet, "/v4/avatar/generatelink/"+rest, "")
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	config.Activate(config.Config{})
	if code, _ := get("dp-owner", "PROFILE/1201"); code != http.StatusNotFound {
		t.Fatalf("without links.web-url = %d, want 404", code)
	}
	config.Activate(config.Config{WebURL: "https://play.example.org"})
	for rest, want := range map[string]string{
		"PROFILE/1201": `{"result":"https://play.example.org/?diary=1201"}`,
		"ROOM/1201":    `{"result":"https://play.example.org/?room=1201"}`,
	} {
		if code, body := get("dp-owner", rest); code != http.StatusOK || body != want {
			t.Errorf("%s = %d %s, want %s", rest, code, body, want)
		}
	}
	for _, c := range [][2]string{{"dp-owner", "PROFILE/1202"}, {"dp-owner", "GARDEN/1201"}, {"dp-owner", "PROFILE/1201/x"}, {"", "PROFILE/1201"}} {
		if code, _ := get(c[0], c[1]); code != http.StatusNotFound {
			t.Errorf("token %q %s = %d, want 404", c[0], c[1], code)
		}
	}
}

func TestAvatarProfileNicknameRenamesCopies(t *testing.T) {
	profileEditFixture(t)
	store.SocialMu.Lock()
	store.DiaryPosts = append(store.DiaryPosts, store.DiaryPost{DiaryNo: "77", AvatarID: "1201", Nickname: "Old"})
	store.GuestbookEntries = append(store.GuestbookEntries, store.SavedGuestbookEntry{GuestAvtNo: "1201", GuestNickname: "Old"})
	store.SocialMu.Unlock()
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", `{"name":"Hana","intro":""}`); rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	store.SocialMu.Lock()
	defer store.SocialMu.Unlock()
	if p := store.DiaryPosts[len(store.DiaryPosts)-1]; p.Nickname != "Hana" {
		t.Errorf("diary post nickname = %q, want Hana", p.Nickname)
	}
	if g := store.GuestbookEntries[len(store.GuestbookEntries)-1]; g.GuestNickname != "Hana" {
		t.Errorf("guestbook nickname = %q, want Hana", g.GuestNickname)
	}
}

func TestAvatarProfileStatusSurvivesReload(t *testing.T) {
	profileEditFixture(t)
	testutil.UseDatabase(t)
	store.AccountsMu.Lock()
	store.NextAvatarID, store.LatestAcc = 1300, store.AccountByTokenLocked("dp-owner")
	store.AccountsMu.Unlock()
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", `{"intro":"kept"}`); rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	if err := store.ReloadAccounts(); err != nil {
		t.Fatal(err)
	}
	store.AccountsMu.Lock()
	acc := store.AccountByTokenLocked("dp-owner")
	store.AccountsMu.Unlock()
	if acc == nil || acc.DiaryProfile == nil || acc.DiaryProfile.StatusMessage != "kept" {
		t.Fatalf("reloaded owner = %+v, want status kept", acc)
	}
}

func TestAvatarProfileStatusRejectsBadInput(t *testing.T) {
	profileEditFixture(t)
	bad := map[string]string{
		"number":       `{"intro":5}`,
		"too long":     `{"intro":"` + strings.Repeat("あ", 51) + `"}`,
		"control char": `{"intro":"a\u0001b"}`,
		"newline":      `{"intro":"a\nb"}`,
		"not json":     `{"intro":`,
	}
	for name, body := range bad {
		if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	// Fifty characters (multi-byte) is the limit and is accepted.
	fifty := `{"intro":"` + strings.Repeat("あ", 50) + `"}`
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1201/profile", fifty); rec.Code != http.StatusOK {
		t.Errorf("fifty characters = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodPost, "/v4/avatar/1202/profile", `{"intro":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("another avatar = %d, want 404", rec.Code)
	}
	if rec := socialTestRequestAs(t, "", http.MethodPost, "/v4/avatar/1201/profile", `{"intro":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("no session = %d, want 404", rec.Code)
	}
	if rec := socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/avatar/1201/profile", ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET = %d, want 404", rec.Code)
	}
	// The rejected saves leave the stored status untouched.
	got := diaryProfileResult(t, socialTestRequestAs(t, "dp-owner", http.MethodGet, "/v4/profile/1201", ""))
	checkFields(t, got, map[string]any{"intro": strings.Repeat("あ", 50)})
}
