package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"cherry/internal/economy"
	"cherry/internal/httpx"
	"cherry/internal/lpn"
	"cherry/internal/store"
)

// The official brand list (GET /v4/brand/list; spec 2.1 and 14.5) and the GM list (GET /v4/avatar/gmAvatarList; spec 14.2).
// Both replies are arrays: the client indexes the result as an array and an object there crashes it.

// brandRow is one row of the brand list: the keys the Official tab reads (sDataBrand, spec 2.1).
type brandRow struct {
	AvatarName          string `json:"avatarName"`
	AvatarID            string `json:"avatarId"`
	ServiceUserHash     string `json:"serviceUserHash"`
	ProfileImageURL     string `json:"profileImageUrl"`
	ObsProfileImagePath string `json:"obsProfileImagePath"`
	Bg                  string `json:"bg"`
	HasDiary            bool   `json:"hasDiary"`
	BirthDayTime        string `json:"birthDayTime"`
	UseBrthYn           bool   `json:"useBrthYn"`
	BrandID             string `json:"brandId"`
	HomepageURL         string `json:"homepageUrl"`
	DisplayWeight       int    `json:"displayWeight"`
	CreateDate          string `json:"createDate"`
	ModifyDate          string `json:"modifyDate"`
	Display             bool   `json:"display"`
}

// handleBrandList serves the listed official accounts that are live now, in the document's order. createDate and modifyDate
// are Unix milliseconds as a string (ClassifyBrandInfos reads atoll(createDate)/1000 against now minus 7 days); they are set
// to now, so every row is in the recent list, which is sorted by displayWeight (the order in data/official.json).
func handleBrandList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	list := economy.OfficialAccounts()
	aids := make([]string, 0, len(list))
	for _, e := range list {
		aids = append(aids, e.Aid)
	}
	live := store.SuggestLive(aids)
	has := store.DiaryAuthors(aids)
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	rows := []brandRow{}
	for _, e := range list {
		acc, ok := store.AccountByAvatarID(e.Aid)
		if !ok || !live[e.Aid] {
			continue
		}
		img, _, bg := acc.ProfileImage.Fields()
		rows = append(rows, brandRow{
			AvatarName: acc.Name, AvatarID: e.Aid, ProfileImageURL: img, ObsProfileImagePath: img, Bg: bg,
			HasDiary: has[e.Aid], BrandID: e.Aid, HomepageURL: e.Homepage, DisplayWeight: e.Order,
			CreateDate: stamp, ModifyDate: stamp, Display: true,
		})
	}
	body, err := json.Marshal(map[string]any{"result": rows})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(body))
}

// handleGMAvatarList serves the GM list: {"result": ["<aid>", ...]}, decimal avatar id strings, [] when there are none.
func handleGMAvatarList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		httpx.ServeNotFound(w)
		return
	}
	body, err := json.Marshal(map[string]any{"result": lpn.GMAids()})
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, httpx.SaveFailedBody)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, string(body))
}
