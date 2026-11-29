package thumbs

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var interiorDirPrefixes = [4]string{"fr", "br", "bl", "fl"} // libgame.so 0x30078B0

// GardenRequiredFiles parses a Garden item's 1409_iteminfo.artsitem and returns every file that
// NaSquareObjLoader::RequestObjectImage (0x1872ea4) -> NaItemResFactory::_RequestInteriorRes
// (0x25ea468) / _RequestPattern (0x25fd554) queues for download when entering a Garden.
//
// Any missing file here returns HTTP 404 (ErrItemFactoryRes -> msg 11478) and leaves
// NaSquareObjLoader waiting forever on the "MY GARDEN" loading screen. Returns ok=false if the
// artsitem cannot be parsed cleanly.
func GardenRequiredFiles(id int64, artsitem []byte) (files []string, ok bool) {
	raw := strings.TrimSpace(string(artsitem))
	if raw == "" {
		return nil, false
	}
	toks := strings.Split(raw, ";")
	if len(toks) > 0 && toks[len(toks)-1] == "" {
		toks = toks[:len(toks)-1]
	}
	if len(toks) < 3 {
		return nil, false
	}
	gi := func(idx int) (int, bool) {
		if idx < 0 || idx >= len(toks) {
			return 0, false
		}
		if toks[idx] == "" {
			return 0, true
		}
		v, err := strconv.Atoi(strings.TrimSpace(toks[idx]))
		if err != nil {
			return 0, false
		}
		return v, true
	}

	isAni, ok1 := gi(1)
	ver, ok2 := gi(2)
	if !ok1 || !ok2 {
		return nil, false
	}

	req := map[string]bool{}
	cat := (id % 1e7) / 1e5
	if cat == 93 {
		// SbItemTableLoader_InPattern (0x2ae0a08) + _RequestPattern (0x25fd554).
		idx := 6 // skip 0..2 header + 3..5 RGB1
		hasP1, ok := gi(idx)
		if !ok {
			return nil, false
		}
		idx++
		nP1, ok := gi(idx)
		if !ok || nP1 < 0 {
			return nil, false
		}
		idx += 1 + 2*nP1
		idx += 4 // use2, R2, G2, B2
		hasP2, ok := gi(idx)
		if !ok {
			return nil, false
		}
		idx++
		nP2, ok := gi(idx)
		if !ok || nP2 < 0 {
			return nil, false
		}
		idx += 1 + 2*nP2
		idx += 3 // +72, +134, +140
		nAni, ok := gi(idx)
		if !ok || nAni < 0 || idx+1+nAni > len(toks) {
			return nil, false
		}
		idx++
		aniFiles := toks[idx : idx+nAni]
		if hasP1 != 0 {
			req["pattern_1.png"] = true
		}
		if hasP2 != 0 {
			req["pattern_2.png"] = true
		}
		if isAni != 0 {
			req[fmt.Sprintf("%d.aniproj", id)] = true
			for _, f := range aniFiles {
				if f != "" {
					req[f] = true
				}
			}
		}
	} else {
		// SbItemTableLoader_Interior_v0..v4 (0x2ae1864) + _RequestInteriorRes (0x25ea468).
		if len(toks) <= 41 {
			return nil, false
		}
		layerFlag, ok := gi(10)
		if !ok || layerFlag < 0 {
			return nil, false
		}
		layers := layerFlag + 1
		if layers > 2 {
			layers = 2
		}
		actionFlag, ok := gi(16)
		if !ok {
			return nil, false
		}
		dirMask, ok := gi(18)
		if !ok {
			return nil, false
		}
		// NaSquareObjLoader::RequestObjectImage loops over ALL 4 directions whose 2-bit mask is set,
		// regardless of which direction the Garden NPC faces.
		for d := range 4 {
			if ((1<<(2*d))|(1<<(2*d+1)))&dirMask != 0 {
				for l := range layers {
					if (dirMask>>(2*d+l))&1 != 0 {
						req[fmt.Sprintf("%s_l%d_a00.png", interiorDirPrefixes[d], l)] = true
					}
				}
				if actionFlag == 1 && (dirMask>>(2*d))&1 != 0 {
					req[fmt.Sprintf("%s_l0_a01.png", interiorDirPrefixes[d])] = true
				}
			}
		}
		idx := 41
		nAni, ok := gi(idx)
		if !ok || nAni < 0 || idx+1+nAni > len(toks) {
			return nil, false
		}
		idx++
		aniFiles := toks[idx : idx+nAni]
		idx += nAni
		nSym1, ok := gi(idx)
		if !ok || nSym1 < 0 || idx+1+7*nSym1 > len(toks) {
			return nil, false
		}
		idx += 1 + 7*nSym1
		nSym2, ok := gi(idx)
		if !ok || nSym2 < 0 || idx+1+7*nSym2 > len(toks) {
			return nil, false
		}
		idx += 1 + 7*nSym2
		if isAni != 0 {
			req[fmt.Sprintf("%d.aniproj", id)] = true
			for _, f := range aniFiles {
				if f != "" {
					req[f] = true
				}
			}
		}
		if ver >= 1 {
			hasV1, ok := gi(idx)
			if !ok {
				return nil, false
			}
			idx++
			if hasV1 != 0 {
				idx += 8
			}
		}
		if ver >= 2 {
			hasBGM, ok := gi(idx)
			if !ok {
				return nil, false
			}
			idx++
			if hasBGM != 0 {
				req["BGM.ogg"] = true
			}
		}
		if ver >= 3 {
			hasExt, ok := gi(idx)
			if !ok {
				return nil, false
			}
			idx++
			nExt, ok := gi(idx)
			if !ok || nExt < 0 || idx+1+nExt > len(toks) {
				return nil, false
			}
			idx++
			extFiles := toks[idx : idx+nExt]
			idx += nExt
			if isAni != 0 && hasExt != 0 {
				for _, ef := range extFiles {
					if ef == "" || strings.Contains(ef, ".avbe") {
						continue
					}
					if strings.Contains(ef, ".aniproj") {
						req[fmt.Sprintf("%d_%s", id, ef)] = true
					} else {
						req[ef] = true
					}
				}
			}
		}
		if ver >= 4 {
			hasInterSound, ok := gi(idx)
			if !ok {
				return nil, false
			}
			idx++
			if hasInterSound != 0 {
				req["INTER_SOUND.ogg"] = true
			}
		}
		if idx > len(toks) {
			return nil, false
		}
	}

	out := make([]string, 0, len(req))
	for f := range req {
		out = append(out, f)
	}
	slices.Sort(out)
	return out, true
}
