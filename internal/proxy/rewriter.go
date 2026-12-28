package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"

	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
)

// Verified type40 tag / type71 presence pairs (War 801).
var effectPairs = [][2]int{
	{1202, 1203},
	{1243, 1245},
	{1244, 1386},
	{1248, 1249},
	{1303, 1310},
	{1306, 1309},
	{1307, 1308},
	{1360, 1361},
	{1377, 1378},
	{1380, 1379},
	{1401, 1400},
	{1402, 1403},
	{1413, 1414},
	{1430, 1431},
	{1434, 1433},
	{1435, 1436},
}

var nativeEnemyEffects = map[int]int{
	1361: 3,
}

func decodeJSONObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, fmt.Errorf("JSON 对象为空")
	}
	return doc, nil
}

func decodeJSONAny(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case json.Number:
		if i, err := strconv.Atoi(x.String()); err == nil {
			return i, true
		}
		if f, err := strconv.ParseFloat(x.String(), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f {
			return int(f), true
		}
		return 0, false
	case float64:
		if math.Trunc(x) == x {
			return int(x), true
		}
		return 0, false
	case int:
		return x, true
	case int64:
		return int(x), true
	default:
		return 0, false
	}
}

func asUint32(v any) (uint32, bool) {
	switch x := v.(type) {
	case json.Number:
		if u, err := strconv.ParseUint(x.String(), 10, 32); err == nil {
			return uint32(u), true
		}
		if f, err := strconv.ParseFloat(x.String(), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && f >= 0 && f <= math.MaxUint32 {
			return uint32(f), true
		}
		return 0, false
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && math.Trunc(x) == x && x >= 0 && x <= math.MaxUint32 {
			return uint32(x), true
		}
		return 0, false
	case int:
		if x >= 0 && int64(x) <= math.MaxUint32 {
			return uint32(x), true
		}
		return 0, false
	case int64:
		if x >= 0 && x <= math.MaxUint32 {
			return uint32(x), true
		}
		return 0, false
	case uint32:
		return x, true
	case uint64:
		if x <= math.MaxUint32 {
			return uint32(x), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(x.String(), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

func asSlice(v any) ([]any, bool) {
	s, ok := v.([]any)
	return s, ok
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func deepCopyJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = deepCopyJSON(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = deepCopyJSON(val)
		}
		return out
	default:
		return v
	}
}

type DefenseState struct {
	Signature string
	ID        int
	Start     float64
	Expire    float64
}

type RewriteContext struct {
	AllowedEffects            map[int]bool
	EffectTypes               map[int]int
	AllowAllEffects           bool
	DisableExtendedStratagems bool
	RegionReference           map[string]any
	CampaignIDs               map[int]int
	DefenseStates             map[int]DefenseState
}

type RewriteSummary struct {
	ChangedCount   int
	EffectsAdded   int
	EffectsRemoved int
	PlanetsPatched int
	Notes          []string
}

// RewriteStatus mutates a decoded WarStatus response safely according to the active Plan.
func RewriteStatus(raw []byte, plan config.Plan, ctx *RewriteContext) ([]byte, RewriteSummary, error) {
	var summary RewriteSummary
	targets, err := config.NormalizeTargets(plan)
	if err != nil {
		return raw, summary, err
	}
	globalAddedList, err := config.NormalizeGlobalEffects(plan)
	if err != nil {
		return raw, summary, err
	}
	disabledGlobalList, err := config.NormalizeDisabledGlobalEffects(plan)
	if err != nil {
		return raw, summary, err
	}
	if len(targets) == 0 && len(disabledGlobalList) == 0 && len(globalAddedList) == 0 {
		if ctx != nil {
			clear(ctx.CampaignIDs)
			clear(ctx.DefenseStates)
		}
		return raw, summary, nil
	}
	disabledGlobal := make(map[int]bool, len(disabledGlobalList))
	for _, eid := range disabledGlobalList {
		disabledGlobal[eid] = true
	}

	doc, err := decodeJSONObject(raw)
	if err != nil {
		return raw, summary, fmt.Errorf("战况 JSON 解析失败: %w", err)
	}
	rawEntries, ok1 := asSlice(doc["planetActiveEffects"])
	rawPlanets, ok2 := asSlice(doc["planetStatus"])
	if !ok1 || !ok2 {
		return raw, summary, fmt.Errorf("战况结构不兼容，已保持原样")
	}

	knownPlanets := make(map[int]bool, len(rawPlanets))
	for _, row := range rawPlanets {
		m, ok := asMap(row)
		if !ok {
			return raw, summary, fmt.Errorf("星球条目结构不兼容")
		}
		idx, okIdx := asInt(m["index"])
		if !okIdx {
			return raw, summary, fmt.Errorf("星球索引缺失")
		}
		knownPlanets[idx] = true
	}
	knownPlanetIDs := make([]int, 0, len(knownPlanets))
	for pid := range knownPlanets {
		knownPlanetIDs = append(knownPlanetIDs, pid)
	}
	slices.Sort(knownPlanetIDs)

	type pairKey struct{ p, e int }
	existingPairs := make(map[pairKey]bool, len(rawEntries))
	for _, row := range rawEntries {
		m, ok := asMap(row)
		if !ok {
			continue
		}
		pIdx, okP := asInt(m["index"])
		eID, okE := asInt(m["galacticEffectId"])
		if okP && okE {
			existingPairs[pairKey{pIdx, eID}] = true
		}
	}

	isEffectAllowed := func(eid int) bool {
		if ctx == nil || ctx.AllowAllEffects || len(ctx.AllowedEffects) == 0 {
			return true
		}
		if ctx.AllowedEffects[eid] {
			return true
		}
		if !ctx.DisableExtendedStratagems && catalog.IsSyntheticStratagemEffect(eid) {
			return true
		}
		return false
	}

	filteredGlobalAdded := make([]int, 0, len(globalAddedList))
	if len(globalAddedList) > 0 {
		skippedGlobal := 0
		for _, eid := range globalAddedList {
			if isEffectAllowed(eid) {
				filteredGlobalAdded = append(filteredGlobalAdded, eid)
			} else {
				skippedGlobal++
			}
		}
		if skippedGlobal > 0 {
			summary.Notes = append(summary.Notes, fmt.Sprintf("全星系配发跳过 %d 个当前目录不支持的效果", skippedGlobal))
		}
	}

	// Filter targets to known planets & allowed effects
	activeTargets := make([]config.PlanetTarget, 0, len(targets))
	for _, t := range targets {
		if !knownPlanets[t.Planet] {
			summary.Notes = append(summary.Notes, fmt.Sprintf("战况缺少星球 #%d", t.Planet))
			continue
		}
		if ctx != nil && !ctx.AllowAllEffects && len(ctx.AllowedEffects) > 0 {
			filtered := make([]int, 0, len(t.Effects))
			skipped := 0
			for _, eid := range t.Effects {
				if isEffectAllowed(eid) {
					filtered = append(filtered, eid)
				} else {
					skipped++
				}
			}
			if skipped > 0 {
				summary.Notes = append(summary.Notes, fmt.Sprintf("星球 #%d 跳过 %d 个当前目录不支持的效果", t.Planet, skipped))
			}
			t.Effects = filtered
		}
		// Auto-pair type40/type71 effects
		for _, pair := range effectPairs {
			tag, pres := pair[0], pair[1]
			hasTag := containsInt(t.Effects, tag)
			hasPres := containsInt(t.Effects, pres)
			if !hasTag && !hasPres {
				continue
			}
			allowedPair := ctx == nil || ctx.AllowAllEffects || (len(ctx.AllowedEffects) == 0) ||
				(ctx.AllowedEffects[tag] && ctx.AllowedEffects[pres] &&
					(len(ctx.EffectTypes) == 0 || (ctx.EffectTypes[tag] == 40 && ctx.EffectTypes[pres] == 71)))
			if allowedPair {
				if !hasTag {
					t.Effects = append(t.Effects, tag)
				}
				if !hasPres {
					t.Effects = append(t.Effects, pres)
				}
			}
		}
		activeTargets = append(activeTargets, t)
	}
	if len(activeTargets) == 0 && len(disabledGlobal) == 0 && len(filteredGlobalAdded) == 0 {
		if ctx != nil {
			clear(ctx.CampaignIDs)
			clear(ctx.DefenseStates)
		}
		return raw, summary, nil
	}

	// Work on deep copy
	res := deepCopyJSON(doc).(map[string]any)
	entries, _ := asSlice(res["planetActiveEffects"])
	planets, _ := asSlice(res["planetStatus"])
	campaigns, _ := asSlice(res["campaigns"])
	if campaigns == nil {
		campaigns = []any{}
	}

	// Remove disabled native & global effects first
	disabledPairs := make(map[pairKey]bool)
	for _, t := range activeTargets {
		for _, eid := range t.DisabledNativeEffects {
			disabledPairs[pairKey{t.Planet, eid}] = true
		}
	}
	if len(disabledPairs) > 0 || len(disabledGlobal) > 0 {
		keptEntries := make([]any, 0, len(entries))
		clear(existingPairs)
		for _, row := range entries {
			if m, ok := asMap(row); ok {
				pIdx, okP := asInt(m["index"])
				eID, okE := asInt(m["galacticEffectId"])
				if okP && okE {
					k := pairKey{pIdx, eID}
					if disabledPairs[k] || disabledGlobal[eID] {
						summary.EffectsRemoved++
						summary.ChangedCount++
						continue
					}
					existingPairs[k] = true
				}
			}
			keptEntries = append(keptEntries, row)
		}
		entries = keptEntries
		res["planetActiveEffects"] = entries

		// Also remove disabled native & global effects applied via globalEvents
		if geList, okGE := asSlice(res["globalEvents"]); okGE {
			nowTime, okNow := asFloat(res["time"])
			for _, geRaw := range geList {
				ge, okM := asMap(geRaw)
				if !okM {
					continue
				}
				if exp, okExp := asFloat(ge["expireTime"]); okExp && exp > 0 && okNow && nowTime > 0 && exp <= nowTime {
					continue
				}
				rawEffs, okE := asSlice(ge["effectIds"])
				if !okE || len(rawEffs) == 0 {
					continue
				}
				rawPlanetsGE, _ := asSlice(ge["planetIndices"])

				remainingRawEffs := make([]any, 0, len(rawEffs))
				geEffs := make([]int, 0, len(rawEffs))
				removedGlobalGE := false
				for _, r := range rawEffs {
					if id, ok := asInt(r); ok {
						if disabledGlobal[id] {
							removedGlobalGE = true
							summary.EffectsRemoved++
							summary.ChangedCount++
							continue
						}
						geEffs = append(geEffs, id)
					}
					remainingRawEffs = append(remainingRawEffs, r)
				}
				if removedGlobalGE {
					ge["effectIds"] = remainingRawEffs
				}
				if len(geEffs) == 0 || len(disabledPairs) == 0 {
					continue
				}

				if len(rawPlanetsGE) > 0 {
					keptPlanets := make([]any, 0, len(rawPlanetsGE))
					changedGE := false
					for _, rp := range rawPlanetsGE {
						pid, okID := asInt(rp)
						if !okID {
							keptPlanets = append(keptPlanets, rp)
							continue
						}
						anyDisabled := false
						for _, eid := range geEffs {
							if disabledPairs[pairKey{pid, eid}] {
								anyDisabled = true
								break
							}
						}
						if anyDisabled {
							changedGE = true
							summary.EffectsRemoved++
							summary.ChangedCount++
							// Preserve any non-disabled effect from the same globalEvent via planetActiveEffects
							for _, eid := range geEffs {
								k := pairKey{pid, eid}
								if !disabledPairs[k] && !existingPairs[k] {
									existingPairs[k] = true
									entries = append(entries, map[string]any{
										"index":            pid,
										"galacticEffectId": eid,
									})
								}
							}
							continue
						}
						keptPlanets = append(keptPlanets, rp)
					}
					if changedGE {
						ge["planetIndices"] = keptPlanets
						if len(keptPlanets) == 0 {
							ge["effectIds"] = []any{}
						}
						res["planetActiveEffects"] = entries
					}
				} else {
					// Galaxy-wide globalEvent (empty planetIndices): strip any per-planet disabled effect
					// directly from ge["effectIds"] and preserve it on all other known planets via planetActiveEffects.
					keptWideRawEffs := make([]any, 0, len(remainingRawEffs))
					changedWide := false
					for _, r := range remainingRawEffs {
						eid, okID := asInt(r)
						if !okID {
							keptWideRawEffs = append(keptWideRawEffs, r)
							continue
						}
						disabledCount := 0
						for _, t := range activeTargets {
							if disabledPairs[pairKey{t.Planet, eid}] {
								disabledCount++
							}
						}
						if disabledCount == 0 {
							keptWideRawEffs = append(keptWideRawEffs, r)
							continue
						}
						changedWide = true
						summary.EffectsRemoved += disabledCount
						summary.ChangedCount += disabledCount
						for _, pid := range knownPlanetIDs {
							k := pairKey{pid, eid}
							if !disabledPairs[k] && !existingPairs[k] {
								existingPairs[k] = true
								entries = append(entries, map[string]any{
									"index":            pid,
									"galacticEffectId": eid,
								})
							}
						}
					}
					if changedWide {
						ge["effectIds"] = keptWideRawEffs
						res["planetActiveEffects"] = entries
					}
				}
			}
		}

		// Also remove disabled DSS station (#1217) or its activeEffectIds from spaceStations
		if ssList, okSS := asSlice(res["spaceStations"]); okSS {
			keptSS := make([]any, 0, len(ssList))
			changedSS := false
			for _, ssRaw := range ssList {
				ss, okM := asMap(ssRaw)
				if !okM {
					keptSS = append(keptSS, ssRaw)
					continue
				}
				pid, okP := asInt(ss["planetIndex"])
				if !okP {
					keptSS = append(keptSS, ssRaw)
					continue
				}
				if disabledPairs[pairKey{pid, 1217}] || disabledGlobal[1217] {
					changedSS = true
					summary.EffectsRemoved++
					summary.ChangedCount++
					continue
				}
				if rawEffs, okE := asSlice(ss["activeEffectIds"]); okE && len(rawEffs) > 0 {
					keptEffs := make([]any, 0, len(rawEffs))
					for _, r := range rawEffs {
						if eid, okID := asInt(r); okID && (disabledPairs[pairKey{pid, eid}] || disabledGlobal[eid]) {
							changedSS = true
							summary.EffectsRemoved++
							summary.ChangedCount++
							continue
						}
						keptEffs = append(keptEffs, r)
					}
					ss["activeEffectIds"] = keptEffs
				}
				keptSS = append(keptSS, ss)
			}
			if changedSS {
				res["spaceStations"] = keptSS
			}
		}
	}

	// Add galaxy-wide custom effects (respecting per-planet disabled overrides)
	var addedEntries []any
	if len(filteredGlobalAdded) > 0 {
		for _, pid := range knownPlanetIDs {
			for _, eid := range filteredGlobalAdded {
				k := pairKey{pid, eid}
				if disabledPairs[k] || disabledGlobal[eid] || existingPairs[k] {
					continue
				}
				existingPairs[k] = true
				addedEntries = append(addedEntries, map[string]any{
					"index":            pid,
					"galacticEffectId": eid,
				})
				summary.EffectsAdded++
				summary.ChangedCount++
			}
		}
	}

	// Add per-planet effects
	for _, t := range activeTargets {
		for _, eid := range t.Effects {
			k := pairKey{t.Planet, eid}
			if !existingPairs[k] {
				existingPairs[k] = true
				addedEntries = append(addedEntries, map[string]any{
					"index":            t.Planet,
					"galacticEffectId": eid,
				})
				summary.EffectsAdded++
				summary.ChangedCount++
			}
		}
	}
	if len(addedEntries) > 0 {
		entries = append(entries, addedEntries...)
		res["planetActiveEffects"] = entries
	}

	// Build lookup maps
	planetByID := make(map[int]map[string]any, len(planets))
	originalOwner := make(map[int]int, len(planets))
	for _, row := range planets {
		m := row.(map[string]any)
		idx, _ := asInt(m["index"])
		planetByID[idx] = m
		if ow, ok := asInt(m["owner"]); ok {
			originalOwner[idx] = ow
		}
	}

	// Region definitions from WarInfo (match warId; tolerate layoutVersion drift as fallback)
	var regionDefs []any
	worldMaxHealth := make(map[int]float64)
	nativeRegionPlanets := make(map[int]bool)
	if ctx.RegionReference != nil {
		w1, okW1 := asInt(res["warId"])
		w2, okW2 := asInt(ctx.RegionReference["warId"])
		if !okW1 || !okW2 || w1 == w2 {
			if defs, ok := asSlice(ctx.RegionReference["planetRegions"]); ok {
				regionDefs = defs
				for _, d := range defs {
					if dm, ok := asMap(d); ok {
						if pid, ok := asInt(dm["planetIndex"]); ok {
							if mh, okM := asInt(dm["maxHealth"]); !okM || mh > 1 {
								nativeRegionPlanets[pid] = true
							}
						}
					}
				}
			}
			if infos, ok := asSlice(ctx.RegionReference["planetInfos"]); ok {
				for _, info := range infos {
					if im, ok := asMap(info); ok {
						if pid, ok := asInt(im["index"]); ok {
							if mh, ok := asFloat(im["maxHealth"]); ok {
								worldMaxHealth[pid] = mh
							}
						}
					}
				}
			}
		}
	}

	// Infer enemy helper (checks original server effects first, matching CPV)
	inferEnemy := func(t config.PlanetTarget) int {
		if t.CampaignRace >= 2 && t.CampaignRace <= 4 {
			return t.CampaignRace
		}
		if t.Owner >= 2 && t.Owner <= 4 {
			return t.Owner
		}
		for _, c := range campaigns {
			if cm, ok := asMap(c); ok {
				if pi, _ := asInt(cm["planetIndex"]); pi == t.Planet {
					if r, _ := asInt(cm["race"]); r >= 2 && r <= 4 {
						return r
					}
				}
			}
		}
		if ow := originalOwner[t.Planet]; ow >= 2 && ow <= 4 {
			return ow
		}
		for _, row := range rawEntries {
			if em, ok := asMap(row); ok {
				if pi, _ := asInt(em["index"]); pi == t.Planet {
					if gid, _ := asInt(em["galacticEffectId"]); nativeEnemyEffects[gid] != 0 {
						return nativeEnemyEffects[gid]
					}
				}
			}
		}
		for _, row := range entries {
			if em, ok := asMap(row); ok {
				if pi, _ := asInt(em["index"]); pi == t.Planet {
					if gid, _ := asInt(em["galacticEffectId"]); nativeEnemyEffects[gid] != 0 {
						return nativeEnemyEffects[gid]
					}
				}
			}
		}
		return 2
	}

	hasCampaignOnPlanet := func(pid int) bool {
		for _, c := range campaigns {
			if cm, ok := asMap(c); ok {
				if pi, _ := asInt(cm["planetIndex"]); pi == pid {
					return true
				}
			}
		}
		return false
	}

	// Owner & ForceOpen health patches + regions (aligned with CPV war_status_addon.py)
	for i := range activeTargets {
		t := &activeTargets[i]
		pMap := planetByID[t.Planet]
		if t.Campaign {
			race := inferEnemy(*t)
			if t.ForceOpen && t.CampaignType != 4 {
				t.CampaignRace = race
				t.Owner = race
			} else if !hasCampaignOnPlanet(t.Planet) && t.CampaignRace == 0 {
				t.CampaignRace = race
			}
			// Planets with native WarInfo regions (e.g. Cyberstan #260) require
			// initialized Status.planetRegions entries to spawn playable missions.
			if (t.CampaignType == 0 || t.CampaignType == 3) && nativeRegionPlanets[t.Planet] {
				if t.CampaignRace == 0 {
					t.CampaignRace = race
				}
				t.InitializeRegions = true
			}
		}

		if t.ForceOpen && t.CampaignType != 4 {
			if mh, ok := worldMaxHealth[t.Planet]; ok && mh > 1 {
				if h, okH := asFloat(pMap["health"]); !okH || h <= 0 {
					pMap["health"] = int64(mh / 2)
					summary.ChangedCount++
				}
			} else if h, okH := asFloat(pMap["health"]); !okH || h <= 0 {
				pMap["health"] = 500000
				summary.ChangedCount++
			}
		}
		if t.Owner != 0 {
			curOwner, _ := asInt(pMap["owner"])
			if curOwner != t.Owner {
				pMap["owner"] = t.Owner
				summary.ChangedCount++
			}
		}

		if t.InitializeRegions || t.OpenRegions {
			regList, _ := asSlice(res["planetRegions"])
			if regList == nil && regionDefs != nil {
				regList = []any{}
			}
			if regList != nil {
				patched, newRegs := patchPlanetRegions(regList, regionDefs, *t, inferEnemy(*t))
				if patched > 0 {
					res["planetRegions"] = newRegs
					summary.ChangedCount += patched
				}
			}
		}

		if t.Campaign && t.CampaignType == 3 {
			race := inferEnemy(*t)
			regList, _ := asSlice(res["planetRegions"])
			if !hasUsablePlanetRegion(regList, t.Planet, race) {
				t.CampaignType = 0
				summary.Notes = append(summary.Notes, fmt.Sprintf("星球 #%d 无可用城市分区，已自动回退为常规解放", t.Planet))
			}
		}
	}

	// Campaigns & Defense events
	usedCampaignIDs := make(map[int]bool, len(campaigns))
	maxCampaignID := 50000
	for _, c := range campaigns {
		if cm, ok := asMap(c); ok {
			if cid, ok := asInt(cm["id"]); ok {
				usedCampaignIDs[cid] = true
				if cid > maxCampaignID {
					maxCampaignID = cid
				}
			}
		}
	}

	nextCampaignIDs := make(map[int]int)
	nextDefenseStates := make(map[int]DefenseState)
	if ctx != nil && ctx.DefenseStates == nil {
		ctx.DefenseStates = make(map[int]DefenseState)
	}

	for _, t := range activeTargets {
		requestedRace := t.CampaignRace
		if requestedRace == 0 && t.Owner >= 2 && t.Owner <= 4 {
			requestedRace = t.Owner
		}
		if requestedRace != 0 {
			for _, c := range campaigns {
				if cm, ok := asMap(c); ok {
					if pi, _ := asInt(cm["planetIndex"]); pi == t.Planet {
						if r, _ := asInt(cm["race"]); r != requestedRace {
							cm["race"] = requestedRace
							summary.ChangedCount++
						}
					}
				}
			}
		}
		if !t.Campaign {
			continue
		}
		var current map[string]any
		for _, c := range campaigns {
			if cm, ok := asMap(c); ok {
				if pi, _ := asInt(cm["planetIndex"]); pi == t.Planet {
					current = cm
					break
				}
			}
		}
		race := requestedRace
		if race == 0 {
			race = inferEnemy(t)
		}
		if current == nil {
			var cid int
			if ctx != nil && ctx.CampaignIDs != nil {
				cid = ctx.CampaignIDs[t.Planet]
			}
			if cid == 0 || usedCampaignIDs[cid] {
				maxCampaignID++
				cid = maxCampaignID
			}
			usedCampaignIDs[cid] = true
			nextCampaignIDs[t.Planet] = cid
			current = map[string]any{
				"id":          cid,
				"planetIndex": t.Planet,
				"type":        t.CampaignType,
				"count":       t.CampaignCount,
				"race":        race,
			}
			campaigns = append(campaigns, current)
			summary.ChangedCount++
		} else {
			if ct, _ := asInt(current["type"]); ct != t.CampaignType {
				current["type"] = t.CampaignType
				summary.ChangedCount++
			}
			if cnt, ok := asInt(current["count"]); !ok || cnt <= 0 || ((t.ForceOpen || t.InitializeRegions) && cnt < t.CampaignCount) {
				current["count"] = t.CampaignCount
				summary.ChangedCount++
			}
			if race != 0 {
				if cr, _ := asInt(current["race"]); cr != race {
					current["race"] = race
					summary.ChangedCount++
				}
			}
		}

		if t.CampaignType == 4 {
			var states map[int]DefenseState
			if ctx != nil {
				states = ctx.DefenseStates
			} else {
				states = make(map[int]DefenseState)
			}
			if err := applyDefense(res, t, current, states, planetByID); err != nil {
				summary.Notes = append(summary.Notes, fmt.Sprintf("星球 #%d 防守配置跳过: %v", t.Planet, err))
			} else {
				summary.ChangedCount++
				if st, ok := states[t.Planet]; ok {
					nextDefenseStates[t.Planet] = st
				}
			}
		}
	}
	if ctx != nil {
		if ctx.CampaignIDs == nil {
			ctx.CampaignIDs = nextCampaignIDs
		} else {
			clear(ctx.CampaignIDs)
			maps.Copy(ctx.CampaignIDs, nextCampaignIDs)
		}
		if ctx.DefenseStates == nil {
			ctx.DefenseStates = nextDefenseStates
		} else {
			clear(ctx.DefenseStates)
			maps.Copy(ctx.DefenseStates, nextDefenseStates)
		}
	}
	res["campaigns"] = campaigns

	if summary.ChangedCount == 0 {
		return raw, summary, nil
	}
	summary.PlanetsPatched = len(activeTargets)

	outBytes, err := json.Marshal(res)
	if err != nil {
		return raw, summary, err
	}
	return outBytes, summary, nil
}

func patchPlanetRegions(regions []any, defs []any, t config.PlanetTarget, race int) (int, []any) {
	posByIdx := make(map[int]int)
	for i, row := range regions {
		m, ok := asMap(row)
		if !ok {
			continue
		}
		if pi, ok := asInt(m["planetIndex"]); ok && pi == t.Planet {
			if ri, ok := asInt(m["regionIndex"]); ok {
				posByIdx[ri] = i
			}
		}
	}
	changed := 0
	if t.InitializeRegions && defs != nil {
		for _, row := range defs {
			dm, ok := asMap(row)
			if !ok {
				continue
			}
			pi, okP := asInt(dm["planetIndex"])
			ri, okR := asInt(dm["regionIndex"])
			mh, okM := asInt(dm["maxHealth"])
			if !okP || !okR || !okM || pi != t.Planet || mh <= 1 {
				continue
			}
			if pos, exists := posByIdx[ri]; exists {
				rm := regions[pos].(map[string]any)
				mod := false
				if curOw, okOw := asInt(rm["owner"]); !okOw || curOw != race {
					rm["owner"] = race
					mod = true
				}
				if avail, okAv := rm["isAvailable"].(bool); !okAv || !avail {
					rm["isAvailable"] = true
					mod = true
				}
				if f, okF := asFloat(rm["availabilityFactor"]); !okF || f <= 0 {
					rm["availabilityFactor"] = 1
					mod = true
				}
				if h, okH := asFloat(rm["health"]); !okH || h <= 0 || h > float64(mh) {
					rm["health"] = mh / 2
					mod = true
				}
				if mod {
					changed++
				}
			} else {
				posByIdx[ri] = len(regions)
				regions = append(regions, map[string]any{
					"planetIndex":        t.Planet,
					"regionIndex":        ri,
					"owner":              race,
					"health":             mh / 2,
					"players":            0,
					"regerPerSecond":     0,
					"isAvailable":        true,
					"availabilityFactor": 1,
				})
				changed++
			}
		}
	}
	if t.OpenRegions {
		for _, pos := range posByIdx {
			rm := regions[pos].(map[string]any)
			if h, okH := asFloat(rm["health"]); okH && h <= 0 {
				continue
			}
			avail, _ := rm["isAvailable"].(bool)
			factor, okF := asFloat(rm["availabilityFactor"])
			if !avail || !okF || factor <= 0 {
				rm["isAvailable"] = true
				if !okF || factor <= 0 {
					rm["availabilityFactor"] = 1
				}
				changed++
			}
		}
	}
	return changed, regions
}

func hasUsablePlanetRegion(regions []any, planetID, race int) bool {
	for _, row := range regions {
		rm, ok := asMap(row)
		if !ok {
			continue
		}
		pi, okP := asInt(rm["planetIndex"])
		_, okR := asInt(rm["regionIndex"])
		ow, okOw := asInt(rm["owner"])
		avail, okAv := rm["isAvailable"].(bool)
		health, okH := asFloat(rm["health"])
		factor, okF := asFloat(rm["availabilityFactor"])
		if okP && okR && okOw && okAv && okH && okF &&
			pi == planetID && ow == race && avail && health > 0 && factor > 0 {
			return true
		}
	}
	return false
}

func applyDefense(res map[string]any, t config.PlanetTarget, campaign map[string]any, states map[int]DefenseState, planetByID map[int]map[string]any) error {
	nowTime, okNow := asFloat(res["time"])
	if !okNow || nowTime < 0 {
		return fmt.Errorf("缺少有效战况时间")
	}
	src, okSrc := planetByID[t.DefenseSource]
	if !okSrc {
		return fmt.Errorf("进攻来源星球 #%d 不存在", t.DefenseSource)
	}
	if ow, _ := asInt(src["owner"]); ow != t.CampaignRace {
		return fmt.Errorf("进攻来源星球归属与敌人阵营不一致")
	}

	events, _ := asSlice(res["planetEvents"])
	if events == nil {
		events = []any{}
	}
	joints, _ := asSlice(res["jointOperations"])
	if joints == nil {
		joints = []any{}
	}
	attacks, _ := asSlice(res["planetAttacks"])
	if attacks == nil {
		attacks = []any{}
	}

	cid, _ := asInt(campaign["id"])
	used := make(map[int]bool)
	maxID := 9100 + t.Planet
	var existingEvent map[string]any
	for _, row := range events {
		if em, ok := asMap(row); ok {
			if eid, okID := asInt(em["id"]); okID {
				used[eid] = true
				if eid > maxID {
					maxID = eid
				}
			}
			if pi, _ := asInt(em["planetIndex"]); pi == t.Planet && func() int { v, _ := asInt(em["eventType"]); return v }() == 1 {
				if ecid, _ := asInt(em["campaignId"]); ecid == cid {
					existingEvent = em
				}
			}
		}
	}
	for _, row := range joints {
		if jm, ok := asMap(row); ok {
			if jid, okID := asInt(jm["id"]); okID {
				used[jid] = true
				if jid > maxID {
					maxID = jid
				}
			}
		}
	}

	sig := fmt.Sprintf("%d:%d:%d:%d", cid, t.DefenseSource, t.CampaignRace, t.DefenseHours)
	var eid int
	var start, expire float64
	if existingEvent != nil {
		eid, _ = asInt(existingEvent["id"])
		start, _ = asFloat(existingEvent["startTime"])
		expire, _ = asFloat(existingEvent["expireTime"])
	} else if st, ok := states[t.Planet]; ok && st.Signature == sig && !used[st.ID] {
		eid, start, expire = st.ID, st.Start, st.Expire
	} else {
		eid = maxID + 1
		start = nowTime
		expire = nowTime + float64(t.DefenseHours*3600)
	}

	hasAttack := false
	for _, row := range attacks {
		if am, ok := asMap(row); ok {
			s, _ := asInt(am["source"])
			dst, _ := asInt(am["target"])
			if s == t.DefenseSource && dst == t.Planet {
				hasAttack = true
				break
			}
		}
	}
	if !hasAttack {
		attacks = append(attacks, map[string]any{
			"source": t.DefenseSource,
			"target": t.Planet,
		})
	}

	maxHP := int64(t.DefenseLevel) * 50000
	evFields := map[string]any{
		"id":                eid,
		"planetIndex":       t.Planet,
		"eventType":         1,
		"race":              t.CampaignRace,
		"health":            maxHP * 99 / 100,
		"maxHealth":         maxHP,
		"startTime":         start,
		"expireTime":        expire,
		"campaignId":        cid,
		"jointOperationIds": []any{eid},
		"potentialBuildUp":  0,
	}
	if existingEvent == nil {
		events = append(events, evFields)
	} else {
		for k, v := range evFields {
			existingEvent[k] = v
		}
	}

	hasJoint := false
	for _, row := range joints {
		if jm, ok := asMap(row); ok {
			if jid, _ := asInt(jm["id"]); jid == eid {
				hasJoint = true
				break
			}
		}
	}
	if !hasJoint {
		joints = append(joints, map[string]any{
			"id":          eid,
			"planetIndex": t.Planet,
			"hqNodeIndex": 2,
		})
	}

	campaign["count"] = t.DefenseCount
	states[t.Planet] = DefenseState{Signature: sig, ID: eid, Start: start, Expire: expire}
	res["planetEvents"] = events
	res["jointOperations"] = joints
	res["planetAttacks"] = attacks
	return nil
}

func containsInt(list []int, target int) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// RewriteEffects mutates safe numerical values inside a /GalacticWarEffects payload according to plan.EffectValueOverrides.
func RewriteEffects(raw []byte, plan config.Plan) ([]byte, int, error) {
	overrides, err := config.NormalizeEffectValueOverrides(plan)
	if err != nil || len(overrides) == 0 {
		return raw, 0, err
	}

	doc, err := decodeJSONAny(raw)
	if err != nil {
		return raw, 0, fmt.Errorf("效果目录 JSON 解析失败: %w", err)
	}
	copied := deepCopyJSON(doc)
	var rows []any
	isWrapped := false
	if m, ok := asMap(copied); ok {
		rows, _ = asSlice(m["galacticEffects"])
		isWrapped = true
	} else {
		rows, _ = asSlice(copied)
	}
	if len(rows) == 0 {
		return raw, 0, nil
	}

	changed := 0
	for _, r := range rows {
		rm, ok := asMap(r)
		if !ok {
			continue
		}
		eid, okID := asInt(rm["id"])
		if !okID {
			continue
		}
		newVal, wantOverride := overrides[eid]
		if !wantOverride {
			continue
		}
		effectType, okET := asInt(rm["effectType"])
		if !okET {
			continue
		}
		slot, _, minV, maxV, _, allowed := catalog.EffectValueRule(effectType, 0)
		if !allowed {
			continue
		}
		vals, okVals := asSlice(rm["values"])
		if !okVals || len(vals) <= slot {
			continue
		}
		if vts, okVTs := asSlice(rm["valueTypes"]); okVTs && len(vts) > slot {
			if vt, okVT := asInt(vts[slot]); okVT {
				_, _, minV, maxV, _, allowed = catalog.EffectValueRule(effectType, vt)
				if !allowed {
					continue
				}
			}
		}
		if newVal < int(minV) {
			newVal = int(minV)
		}
		if newVal > int(maxV) {
			newVal = int(maxV)
		}
		vals[slot] = newVal
		rm["values"] = vals
		changed++
	}
	if changed == 0 {
		return raw, 0, nil
	}
	var outBytes []byte
	if isWrapped {
		outBytes, err = json.Marshal(copied)
	} else {
		outBytes, err = json.Marshal(rows)
	}
	if err != nil {
		return raw, 0, err
	}
	return outBytes, changed, nil
}

const (
	// StratagemProgressionCategory is progressionCategory 10 (stratagem item rows in /api/Progression/items).
	StratagemProgressionCategory = 10
	// DefaultStratagemTemplateItemID is ORBITAL ILLUMINATION FLARE (0x651210DB), an official
	// parentless, tagless cat-10 stratagem entry in live /api/Progression/items.
	DefaultStratagemTemplateItemID uint32 = 1695682779

	// BuzzardRearmItemID is BOMBER. REARM (0x84429AAF, "重新武装“秃鹫”"), the companion rearm
	// command referenced by all 8 Buzzard strikes (row id 155 in generated_stratagem_settings).
	BuzzardRearmItemID uint32 = 2218957487

	// Canonical WEAPONS EXPERIMENTATION hashes used by live type 32 GalacticWarEffects entries.
	weaponsExpNameHash      uint32 = 1181673243
	weaponsExpLongDescHash  uint32 = 1569800370
	weaponsExpShortDescHash uint32 = 2151089975
)

// RewriteProgressionItems appends cat-10 stratagem catalog entries into GET /api/Progression/items
// for any extended stratagem whose mixId is not already present, without touching player inventory.
func RewriteProgressionItems(raw []byte, stratagems []catalog.SyntheticStratagem) ([]byte, int, error) {
	if len(stratagems) == 0 {
		return raw, 0, nil
	}
	doc, err := decodeJSONAny(raw)
	if err != nil {
		return raw, 0, fmt.Errorf("物品目录 JSON 解析失败: %w", err)
	}
	copied := deepCopyJSON(doc)
	var rows []any
	var wrapper map[string]any
	isWrapped := false
	if m, ok := asMap(copied); ok {
		var okRows bool
		rows, okRows = asSlice(m["items"])
		if !okRows {
			return raw, 0, nil
		}
		wrapper = m
		isWrapped = true
	} else {
		var okRows bool
		rows, okRows = asSlice(copied)
		if !okRows {
			return raw, 0, fmt.Errorf("物品目录结构不兼容")
		}
	}

	existingMixIDs := make(map[uint32]bool, len(rows))
	var template map[string]any
	bestRank := -1
	for _, r := range rows {
		rm, ok := asMap(r)
		if !ok {
			continue
		}
		if mixID, okM := asUint32(rm["mixId"]); okM && mixID > 0 {
			existingMixIDs[mixID] = true
		}
		cat, okCat := asInt(rm["progressionCategory"])
		if !okCat || cat != StratagemProgressionCategory {
			continue
		}
		itemID, okItem := asUint32(rm["itemId"])
		mixID, okMix := asUint32(rm["mixId"])
		if !okItem || itemID == 0 || !okMix || mixID == 0 {
			continue
		}
		rank := 0
		if itemID == DefaultStratagemTemplateItemID {
			rank += 100
		}
		if parentID, okP := asUint32(rm["parentId"]); !okP || parentID == 0 {
			rank += 40
		}
		if tags, okT := asSlice(rm["tags"]); okT && len(tags) == 0 {
			rank += 20
		}
		if cons, okC := rm["isConsumable"].(bool); okC && !cons {
			rank += 10
		}
		if lvl, okL := asInt(rm["requiredLevel"]); okL && lvl == 0 {
			if bp, okBP := asSlice(rm["buyPrice"]); okBP && len(bp) == 0 {
				rank += 5
			}
		}
		if rank > bestRank {
			bestRank = rank
			template = rm
		}
	}

	needed := make([]catalog.SyntheticStratagem, 0, len(stratagems)+1)
	seenNewMix := make(map[uint32]bool)
	hasBuzzard := false
	for _, s := range stratagems {
		if s.Category == "buzzard" {
			hasBuzzard = true
		}
		if s.ItemID == 0 || s.MixID == 0 {
			continue
		}
		if existingMixIDs[s.MixID] || seenNewMix[s.MixID] {
			continue
		}
		seenNewMix[s.MixID] = true
		needed = append(needed, s)
	}
	if hasBuzzard && !existingMixIDs[BuzzardRearmItemID] && !seenNewMix[BuzzardRearmItemID] {
		seenNewMix[BuzzardRearmItemID] = true
		needed = append(needed, catalog.SyntheticStratagem{
			ItemID: BuzzardRearmItemID,
			MixID:  BuzzardRearmItemID,
		})
	}
	if len(needed) == 0 {
		return raw, 0, nil
	}

	if template == nil {
		template = map[string]any{
			"itemId":              uint32(0),
			"mixId":               uint32(0),
			"isConsumable":        false,
			"requiredLevel":       0,
			"progressionCategory": StratagemProgressionCategory,
			"tags":                []any{},
			"requiredItems":       []any{},
			"buyPrice":            []any{},
			"sellPrice":           []any{},
		}
	}

	for _, s := range needed {
		row := deepCopyJSON(template).(map[string]any)
		// Strip license parentId and ship-module tags so synthetic cat-10 rows neither
		// unlock personal loadout permits nor inherit Eagle +1-use/rearm upgrades.
		delete(row, "parentId")
		row["itemId"] = s.ItemID
		row["mixId"] = s.MixID
		row["isConsumable"] = false
		row["requiredLevel"] = 0
		row["progressionCategory"] = StratagemProgressionCategory
		row["tags"] = []any{}
		row["requiredItems"] = []any{}
		row["buyPrice"] = []any{}
		row["sellPrice"] = []any{}
		rows = append(rows, row)
	}

	var outBytes []byte
	if isWrapped {
		wrapper["items"] = rows
		outBytes, err = json.Marshal(wrapper)
	} else {
		outBytes, err = json.Marshal(rows)
	}
	if err != nil {
		return raw, 0, err
	}
	return outBytes, len(needed), nil
}

// InjectSyntheticStratagemEffects appends synthetic effectType=32 entries (#9001..#9100)
// into GET /api/WarSeason/GalacticWarEffects so every callable stratagem can be dispatched
// via Status planetActiveEffects (with 15s in-game hot-reload).
func InjectSyntheticStratagemEffects(raw []byte, stratagems []catalog.SyntheticStratagem) ([]byte, int, error) {
	if len(stratagems) == 0 {
		return raw, 0, nil
	}
	doc, err := decodeJSONAny(raw)
	if err != nil {
		return raw, 0, fmt.Errorf("效果目录 JSON 解析失败: %w", err)
	}
	copied := deepCopyJSON(doc)
	var rows []any
	var wrapper map[string]any
	isWrapped := false
	if m, ok := asMap(copied); ok {
		var okRows bool
		rows, okRows = asSlice(m["galacticEffects"])
		if !okRows {
			return raw, 0, nil
		}
		wrapper = m
		isWrapped = true
	} else {
		var okRows bool
		rows, okRows = asSlice(copied)
		if !okRows {
			return raw, 0, fmt.Errorf("效果目录结构不兼容")
		}
	}

	existingIDs := make(map[int]bool, len(rows))
	for _, r := range rows {
		if rm, ok := asMap(r); ok {
			if id, okID := asInt(rm["id"]); okID && id > 0 {
				existingIDs[id] = true
			}
		}
	}

	added := 0
	for _, s := range stratagems {
		if s.EffectID <= 0 || s.MixID == 0 || existingIDs[s.EffectID] {
			continue
		}
		existingIDs[s.EffectID] = true
		rows = append(rows, map[string]any{
			"id":                           s.EffectID,
			"gameplayEffectId32":           0,
			"effectType":                   32,
			"flags":                        0,
			"nameHash":                     weaponsExpNameHash,
			"descriptionFluffHash":         0,
			"descriptionGamePlayLongHash":  weaponsExpLongDescHash,
			"descriptionGamePlayShortHash": weaponsExpShortDescHash,
			"valueTypes":                   []int{4, 1},
			"values":                       []uint32{s.MixID, s.Uses},
		})
		added++
	}
	if added == 0 {
		return raw, 0, nil
	}

	var outBytes []byte
	if isWrapped {
		wrapper["galacticEffects"] = rows
		outBytes, err = json.Marshal(wrapper)
	} else {
		outBytes, err = json.Marshal(rows)
	}
	if err != nil {
		return raw, 0, err
	}
	return outBytes, added, nil
}

// GalacticWarStatusPollID32 is MurmurHash64A("GalacticWarStatus", 0) >> 32 in
// /api/Configuration/GameClient pollingConfiguration.
const GalacticWarStatusPollID32 = 1370749971

// RewriteGameClientPolling adjusts only the GalacticWarStatus interval inside
// GET /api/Configuration/GameClient while leaving all other polling and feature entries untouched.
func RewriteGameClientPolling(raw []byte, statusPollSeconds int) ([]byte, bool, int, error) {
	if statusPollSeconds <= 0 || statusPollSeconds >= config.OfficialStatusPollSeconds {
		return raw, false, 0, nil
	}
	doc, err := decodeJSONObject(raw)
	if err != nil {
		return raw, false, 0, err
	}
	polling, ok := asSlice(doc["pollingConfiguration"])
	if !ok {
		return raw, false, 0, nil
	}
	var prev int
	changed := false
	for _, item := range polling {
		entry, ok := asMap(item)
		if !ok {
			continue
		}
		id, okID := asInt(entry["id32"])
		if !okID || id != GalacticWarStatusPollID32 {
			continue
		}
		prev, _ = asInt(entry["interval"])
		if prev == statusPollSeconds {
			return raw, false, prev, nil
		}
		entry["interval"] = statusPollSeconds
		changed = true
	}
	if !changed {
		return raw, false, 0, nil
	}
	patched, err := json.Marshal(doc)
	if err != nil {
		return raw, false, prev, err
	}
	return patched, true, prev, nil
}

// WarInfoRewriteReport summarizes terrain/biome changes applied to a WarInfo response.
type WarInfoRewriteReport struct {
	WarID            int
	LayoutVersion    int
	Applied          map[int]uint32 // planetIndex -> new settingsHash
	Original         map[int]uint32 // planetIndex -> original settingsHash
	BiomeSynced      int
	SkippedStale     []int
	SkippedInvalid   []int
	CrossLayoutCount int
	RegionRiskCount  int
}

// RewriteWarInfo safely rewrites planetInfos[].settingsHash (and optionally planetBiomeId32)
// inside GET /api/WarSeason/{warId}/WarInfo while leaving planetRegions, positions, waypoints,
// and planetNameId32 untouched.
func RewriteWarInfo(raw []byte, plan config.Plan, cat *catalog.TerrainCatalog) ([]byte, WarInfoRewriteReport, error) {
	var report WarInfoRewriteReport
	if !plan.Terrain.Enabled || len(plan.Terrain.Overrides) == 0 {
		return raw, report, nil
	}
	norm, err := config.NormalizeTerrain(plan)
	if err != nil {
		return raw, report, err
	}
	if len(norm.Overrides) == 0 {
		return raw, report, nil
	}

	doc, err := decodeJSONObject(raw)
	if err != nil {
		return raw, report, err
	}
	infos, ok := asSlice(doc["planetInfos"])
	if !ok {
		return raw, report, fmt.Errorf("WarInfo 缺少 planetInfos 数组")
	}
	report.WarID, _ = asInt(doc["warId"])
	report.LayoutVersion, _ = asInt(doc["layoutVersion"])

	overrideByPlanet := make(map[int]config.TerrainOverride, len(norm.Overrides))
	for _, ov := range norm.Overrides {
		overrideByPlanet[ov.Planet] = ov
	}

	hasRegions := make(map[int]bool)
	if regions, okReg := asSlice(doc["planetRegions"]); okReg {
		for _, r := range regions {
			if rm, okRM := asMap(r); okRM {
				if pid, okPID := asInt(rm["planetIndex"]); okPID {
					hasRegions[pid] = true
				}
			}
		}
	}

	for _, item := range infos {
		row, okRow := asMap(item)
		if !okRow {
			continue
		}
		pid, okPID := asInt(row["index"])
		if !okPID {
			continue
		}
		ov, want := overrideByPlanet[pid]
		if !want {
			continue
		}
		origHash, okHash := asUint32(row["settingsHash"])
		if !okHash {
			report.SkippedInvalid = append(report.SkippedInvalid, pid)
			continue
		}

		var targetEntry catalog.TerrainEntry
		hasCatEntry := false
		if cat != nil {
			targetEntry, hasCatEntry = cat.ByHash(ov.SourceSettingsHash)
			if !hasCatEntry || (targetEntry.IsTemplate && !norm.AllowExperimental) {
				report.SkippedInvalid = append(report.SkippedInvalid, pid)
				continue
			}
		}

		if ov.ExpectedSettingsHash != 0 && origHash != ov.ExpectedSettingsHash {
			report.SkippedStale = append(report.SkippedStale, pid)
			continue
		}
		if origHash == ov.SourceSettingsHash {
			continue
		}

		row["settingsHash"] = ov.SourceSettingsHash
		if report.Applied == nil {
			report.Applied = make(map[int]uint32)
			report.Original = make(map[int]uint32)
		}
		report.Applied[pid] = ov.SourceSettingsHash
		report.Original[pid] = origHash

		if !norm.KeepOriginalBiomeID && hasCatEntry && targetEntry.BiomeHash != 0 {
			if prevBiome, _ := asUint32(row["planetBiomeId32"]); prevBiome != targetEntry.BiomeHash {
				row["planetBiomeId32"] = targetEntry.BiomeHash
				report.BiomeSynced++
			}
		}
		if cat != nil && hasCatEntry {
			if origEntry, okOrig := cat.ByHash(origHash); okOrig && origEntry.PlanetLayoutID != targetEntry.PlanetLayoutID {
				report.CrossLayoutCount++
			}
		}
		if hasRegions[pid] {
			report.RegionRiskCount++
		}
	}

	if len(report.Applied) == 0 {
		return raw, report, nil
	}
	patched, err := json.Marshal(doc)
	if err != nil {
		return raw, report, err
	}
	return patched, report, nil
}
