package proxy

import (
	"bytes"
	"encoding/json"
	"testing"

	"hd2-strain-lab/assets"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
)

func TestRewriteStatusEffectsAndCampaign(t *testing.T) {
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        78,
				Enabled:       true,
				Effects:       []int{1202, 1142},
				Owner:         2,
				Campaign:      true,
				ForceOpen:     true,
				CampaignType:  0,
				CampaignRace:  2,
				CampaignCount: 25,
			},
		},
	}

	ctx := &RewriteContext{
		AllowedEffects: map[int]bool{1202: true, 1203: true, 1142: true},
		EffectTypes:    map[int]int{1202: 40, 1203: 71, 1142: 32},
		CampaignIDs:    make(map[int]int),
		DefenseStates:  make(map[int]DefenseState),
	}

	out, summary, err := RewriteStatus(assets.StatusSampleJSON, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	if summary.ChangedCount == 0 || summary.EffectsAdded < 2 {
		t.Fatalf("expected effects added and changes, got %+v", summary)
	}

	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output JSON invalid: %v", err)
	}
	entries := doc["planetActiveEffects"].([]any)
	found1202, found1203, found1142 := false, false, false
	for _, row := range entries {
		m := row.(map[string]any)
		if int(m["index"].(float64)) == 78 {
			switch int(m["galacticEffectId"].(float64)) {
			case 1202:
				found1202 = true
			case 1203:
				found1203 = true
			case 1142:
				found1142 = true
			}
		}
	}
	if !found1202 || !found1203 || !found1142 {
		t.Fatalf("missing injected or auto-paired effects: 1202=%v 1203=%v 1142=%v", found1202, found1203, found1142)
	}
}

func TestRewriteStatusDefenseCampaign(t *testing.T) {
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        0,
				Enabled:       true,
				Effects:       []int{1142},
				Owner:         1,
				Campaign:      true,
				CampaignType:  4,
				CampaignRace:  2,
				CampaignCount: 20,
				DefenseSource: 78,
				DefenseLevel:  25,
				DefenseHours:  48,
				DefenseCount:  38,
			},
		},
	}

	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}

	out, summary, err := RewriteStatus(assets.StatusSampleJSON, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus defense failed: %v", err)
	}
	if summary.ChangedCount == 0 {
		t.Fatalf("expected defense changes")
	}

	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output JSON invalid: %v", err)
	}
	events := doc["planetEvents"].([]any)
	hasDefenseEvent := false
	for _, row := range events {
		m := row.(map[string]any)
		if int(m["planetIndex"].(float64)) == 0 && int(m["eventType"].(float64)) == 1 {
			hasDefenseEvent = true
			break
		}
	}
	if !hasDefenseEvent {
		t.Fatalf("expected defense event for planet 0")
	}
}

func TestRewriteStatusDisableNativeEffects(t *testing.T) {
	// Planet 126 (Turing) natively has 1197, 1366, 1395 in Status.sample.json
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:                126,
				Enabled:               true,
				Effects:               []int{1142},
				DisabledNativeEffects: []int{1395, 1366},
			},
		},
	}

	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}

	out, summary, err := RewriteStatus(assets.StatusSampleJSON, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	if summary.EffectsRemoved != 2 || summary.EffectsAdded != 1 {
		t.Fatalf("expected 2 removed and 1 added, got %+v", summary)
	}

	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if hasPlanetEffect(doc, 126, 1395) || hasPlanetEffect(doc, 126, 1366) {
		t.Fatalf("expected native effects 1395 and 1366 to be removed from planet 126")
	}
	if !hasPlanetEffect(doc, 126, 1197) || !hasPlanetEffect(doc, 126, 1142) {
		t.Fatalf("expected native effect 1197 preserved and custom 1142 added on planet 126")
	}
}

func TestRewriteStatusDisableGlobalEventEffects(t *testing.T) {
	// Simulate live Status where globalEvents applies [1400, 1401] to [124, 126]
	raw := []byte(`{
		"warId": 801,
		"time": 86383570,
		"planetStatus": [{"index": 124, "owner": 2, "health": 1000000}, {"index": 126, "owner": 1, "health": 2000000}],
		"planetActiveEffects": [{"index": 124, "galacticEffectId": 1395}, {"index": 124, "galacticEffectId": 1430}, {"index": 124, "galacticEffectId": 1431}],
		"campaigns": [],
		"globalEvents": [
			{"eventId": 1501111, "effectIds": [1400, 1401], "planetIndices": [124, 126]}
		]
	}`)
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:                124,
				Enabled:               true,
				DisabledNativeEffects: []int{1395, 1400, 1401, 1430, 1431},
			},
		},
	}
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	out, summary, err := RewriteStatus(raw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	if summary.EffectsRemoved != 4 {
		t.Fatalf("expected 4 removed (3 planetActiveEffects + 1 globalEvent planet removal), got %+v", summary)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	geList := doc["globalEvents"].([]any)
	ge0 := geList[0].(map[string]any)
	pIndices := ge0["planetIndices"].([]any)
	if len(pIndices) != 1 || int(pIndices[0].(float64)) != 126 {
		t.Fatalf("expected planet 124 removed from globalEvents[0].planetIndices leaving [126], got %v", pIndices)
	}
	if hasPlanetEffect(doc, 124, 1395) || hasPlanetEffect(doc, 124, 1400) || hasPlanetEffect(doc, 124, 1430) {
		t.Fatalf("expected all disabled effects gone on planet 124")
	}
}

func TestRewriteStatusDisableGalaxyWideGlobalEventPerPlanet(t *testing.T) {
	raw := []byte(`{
		"warId": 801,
		"time": 87746480,
		"planetStatus": [
			{"index": 78, "owner": 2, "health": 500000},
			{"index": 126, "owner": 1, "health": 1000000}
		],
		"planetActiveEffects": [],
		"campaigns": [],
		"globalEvents": [
			{"eventId": 1501121, "effectIds": [1194], "planetIndices": [], "expireTime": 87885416}
		]
	}`)
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:                78,
				Enabled:               true,
				DisabledNativeEffects: []int{1194},
			},
		},
	}
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	out, summary, err := RewriteStatus(raw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	if summary.EffectsRemoved != 1 || summary.ChangedCount == 0 {
		t.Fatalf("expected 1 effect removed, got %+v", summary)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	ge0 := doc["globalEvents"].([]any)[0].(map[string]any)
	effIDs := ge0["effectIds"].([]any)
	if len(effIDs) != 0 {
		t.Fatalf("expected 1194 stripped from globalEvents[0].effectIds, got %v", effIDs)
	}
	if hasPlanetEffect(doc, 78, 1194) {
		t.Fatalf("expected planet 78 NOT to have 1194")
	}
	if !hasPlanetEffect(doc, 126, 1194) {
		t.Fatalf("expected planet 126 to preserve 1194 via planetActiveEffects")
	}
}

func TestRewriteStatusDisableGalaxyWideGlobalEventGlobally(t *testing.T) {
	raw := []byte(`{
		"warId": 801,
		"time": 87746480,
		"planetStatus": [
			{"index": 78, "owner": 2, "health": 500000},
			{"index": 126, "owner": 1, "health": 1000000}
		],
		"planetActiveEffects": [{"index": 126, "galacticEffectId": 1395}],
		"campaigns": [],
		"globalEvents": [
			{"eventId": 1501121, "effectIds": [1194], "planetIndices": [], "expireTime": 87885416}
		]
	}`)
	plan := config.Plan{
		Schema:                2,
		Targets:               []config.PlanetTarget{},
		DisabledGlobalEffects: []int{1194},
	}
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	out, summary, err := RewriteStatus(raw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	if summary.EffectsRemoved != 1 || summary.ChangedCount != 1 {
		t.Fatalf("expected 1 global removal and 1 change, got %+v", summary)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	ge0 := doc["globalEvents"].([]any)[0].(map[string]any)
	if effIDs := ge0["effectIds"].([]any); len(effIDs) != 0 {
		t.Fatalf("expected globalEvents[0].effectIds empty, got %v", effIDs)
	}
	if hasPlanetEffect(doc, 78, 1194) || hasPlanetEffect(doc, 126, 1194) {
		t.Fatalf("expected no planetActiveEffects expanded for globally disabled 1194")
	}
	if !hasPlanetEffect(doc, 126, 1395) {
		t.Fatalf("expected unrelated effect 1395 preserved on planet 126")
	}
}

func TestRewriteStatusDisableLastPlanetInRegionalGlobalEvent(t *testing.T) {
	raw := []byte(`{
		"warId": 801,
		"time": 86383570,
		"planetStatus": [{"index": 124, "owner": 2, "health": 1000000}, {"index": 126, "owner": 1, "health": 2000000}],
		"planetActiveEffects": [],
		"campaigns": [],
		"globalEvents": [
			{"eventId": 1501111, "effectIds": [1400, 1401], "planetIndices": [124]}
		]
	}`)
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:                124,
				Enabled:               true,
				DisabledNativeEffects: []int{1400},
			},
		},
	}
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	out, _, err := RewriteStatus(raw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus failed: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	ge0 := doc["globalEvents"].([]any)[0].(map[string]any)
	if pIdx := ge0["planetIndices"].([]any); len(pIdx) != 0 {
		t.Fatalf("expected empty planetIndices, got %v", pIdx)
	}
	if effIDs := ge0["effectIds"].([]any); len(effIDs) != 0 {
		t.Fatalf("expected empty effectIds so regional event does not become galaxy-wide, got %v", effIDs)
	}
	if hasPlanetEffect(doc, 124, 1400) {
		t.Fatalf("expected 1400 removed from planet 124")
	}
	if !hasPlanetEffect(doc, 124, 1401) {
		t.Fatalf("expected non-disabled 1401 preserved on planet 124")
	}
	if hasPlanetEffect(doc, 126, 1400) || hasPlanetEffect(doc, 126, 1401) {
		t.Fatalf("expected planet 126 unaffected")
	}
}

func TestRewriteStatusDisableSpaceStationEffects(t *testing.T) {
	raw := []byte(`{
		"warId": 801,
		"time": 86387510,
		"planetStatus": [{"index": 168, "owner": 2, "health": 1000000}],
		"planetActiveEffects": [{"index": 168, "galacticEffectId": 1395}],
		"campaigns": [],
		"spaceStations": [
			{"id32": 749875195, "planetIndex": 168, "activeEffectIds": [1238, 1261, 1262], "flags": 1}
		]
	}`)
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}

	// Case 1: disable one DSS activeEffectId (1261) while keeping the DSS itself (#1217)
	planPartial := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 168, Enabled: true, DisabledNativeEffects: []int{1261}},
		},
	}
	out1, sum1, err := RewriteStatus(raw, planPartial, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus partial failed: %v", err)
	}
	if sum1.EffectsRemoved != 1 {
		t.Fatalf("expected 1 removed, got %+v", sum1)
	}
	var doc1 map[string]any
	if err := json.Unmarshal(out1, &doc1); err != nil {
		t.Fatal(err)
	}
	ss1 := doc1["spaceStations"].([]any)
	if len(ss1) != 1 {
		t.Fatalf("expected spaceStation kept when 1217 not disabled, got %v", ss1)
	}
	effs1 := ss1[0].(map[string]any)["activeEffectIds"].([]any)
	if len(effs1) != 2 || int(effs1[0].(float64)) != 1238 || int(effs1[1].(float64)) != 1262 {
		t.Fatalf("expected [1238 1262] remaining, got %v", effs1)
	}

	// Case 2: disable #1217 (民主空间站) removes the station from spaceStations
	planFull := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 168, Enabled: true, DisabledNativeEffects: []int{1217}},
		},
	}
	out2, sum2, err := RewriteStatus(raw, planFull, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus full failed: %v", err)
	}
	if sum2.EffectsRemoved != 1 {
		t.Fatalf("expected 1 station removal, got %+v", sum2)
	}
	var doc2 map[string]any
	if err := json.Unmarshal(out2, &doc2); err != nil {
		t.Fatal(err)
	}
	ss2 := doc2["spaceStations"].([]any)
	if len(ss2) != 0 {
		t.Fatalf("expected spaceStations empty when #1217 disabled, got %v", ss2)
	}
}

func TestRewriteStatusCyberstanRegionsAndLayoutVersionDrift(t *testing.T) {
	// Simulate live War 801 Status with bumped layoutVersion (727 vs WarInfo's 724)
	// and empty planetRegions for Cyberstan (#260).
	liveStatus := []byte(`{
		"warId": 801,
		"time": 86400000,
		"layoutVersion": 727,
		"planetStatus": [
			{"index": 260, "owner": 3, "health": 15000000, "regenPerSecond": 277.77, "players": 5},
			{"index": 227, "owner": 1, "health": 0, "regenPerSecond": 0, "players": 0}
		],
		"planetActiveEffects": [
			{"index": 260, "galacticEffectId": 1360},
			{"index": 260, "galacticEffectId": 1361},
			{"index": 260, "galacticEffectId": 1246}
		],
		"planetRegions": [],
		"campaigns": []
	}`)

	warInfoDoc, err := decodeJSONObject(assets.WarInfoJSON)
	if err != nil {
		t.Fatalf("decode WarInfoJSON failed: %v", err)
	}

	ctx := &RewriteContext{
		AllowAllEffects: true,
		RegionReference: warInfoDoc,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}

	// Even if user only sets ForceOpen + CampaignType=3 (or InitializeRegions=true with auto-inferred race),
	// Cyberstan (#260) must get all 8 native regions initialized and owner=3, race=3.
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        260,
				Enabled:       true,
				Effects:       []int{1203, 1357, 1355, 1359, 1249},
				Campaign:      true,
				ForceOpen:     true,
				CampaignType:  3,
				CampaignRace:  0, // Auto-infer -> 3 (Automatons)
				CampaignCount: 20,
				OpenRegions:   true,
			},
			{
				// Planet 227 has no native regions in WarInfo -> CampaignType 3 should fall back to 0
				Planet:       227,
				Enabled:      true,
				ForceOpen:    true,
				CampaignType: 3,
				CampaignRace: 3,
			},
		},
	}

	out, summary, err := RewriteStatus(liveStatus, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus Cyberstan failed: %v", err)
	}
	if summary.ChangedCount == 0 {
		t.Fatalf("expected non-zero changes")
	}

	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal output failed: %v", err)
	}

	// Verify 8 Cyberstan regions are populated and available
	regs, _ := doc["planetRegions"].([]any)
	cyberRegs := 0
	for _, r := range regs {
		rm := r.(map[string]any)
		if int(rm["planetIndex"].(float64)) == 260 {
			cyberRegs++
			if int(rm["owner"].(float64)) != 3 {
				t.Fatalf("expected Cyberstan region owner=3, got %v", rm["owner"])
			}
			if rm["isAvailable"] != true {
				t.Fatalf("expected Cyberstan region isAvailable=true, got %v", rm["isAvailable"])
			}
			if rm["health"].(float64) <= 0 {
				t.Fatalf("expected Cyberstan region health > 0, got %v", rm["health"])
			}
		}
	}
	if cyberRegs != 8 {
		t.Fatalf("expected 8 initialized regions for Cyberstan (#260), got %d", cyberRegs)
	}

	// Verify campaigns for 260 (type=3, race=3) and 227 (fallback type=0, race=3)
	camps, _ := doc["campaigns"].([]any)
	if len(camps) != 2 {
		t.Fatalf("expected 2 campaigns, got %d", len(camps))
	}
	for _, c := range camps {
		cm := c.(map[string]any)
		pid := int(cm["planetIndex"].(float64))
		ctype := int(cm["type"].(float64))
		crace := int(cm["race"].(float64))
		switch pid {
		case 260:
			if ctype != 3 || crace != 3 {
				t.Fatalf("expected Cyberstan campaign type=3 race=3, got type=%d race=%d", ctype, crace)
			}
		case 227:
			if ctype != 0 || crace != 3 {
				t.Fatalf("expected planet 227 fallback campaign type=0 race=3, got type=%d race=%d", ctype, crace)
			}
		}
	}
}

func TestRewriteEffectsCustomValuesAndSafety(t *testing.T) {
	sampleArray := []byte(`[
		{"id": 1191, "effectType": 72, "valueTypes": [13, 2], "values": [769209189, 0]},
		{"id": 1135, "effectType": 36, "valueTypes": [4, 2], "values": [295440526, -90]},
		{"id": 1182, "effectType": 21, "valueTypes": [3, 1], "values": [0, -90]},
		{"id": 1258, "effectType": 69, "valueTypes": [1, 0], "values": [-1, 0]},
		{"id": 1245, "effectType": 71, "valueTypes": [16, 0], "values": [3923464812, 0]},
		{"id": 1159, "effectType": 59, "valueTypes": [10, 0], "values": [3068507239, 0]}
	]`)

	plan := config.Plan{
		Schema: 2,
		EffectValueOverrides: map[int]int{
			1191: 500,   // type=72 slot 1 -> 500
			1135: -999,  // type=36 percent slot 1 -> clamped to -99
			1182: -60,   // type=21 slot 1 -> -60
			1258: 10,    // type=69 slot 0 -> 10
			1245: 12345, // type=71 forbidden -> untouched
			1159: 999,   // type=59 forbidden -> untouched
		},
	}

	out, changed, err := RewriteEffects(sampleArray, plan)
	if err != nil {
		t.Fatalf("RewriteEffects array failed: %v", err)
	}
	if changed != 4 {
		t.Fatalf("expected 4 safe overrides applied, got %d", changed)
	}

	var rows []map[string]any
	if err := json.Unmarshal(out, &rows); err != nil {
		t.Fatal(err)
	}
	byID := make(map[int]map[string]any, len(rows))
	for _, r := range rows {
		byID[int(r["id"].(float64))] = r
	}
	if got := int(byID[1191]["values"].([]any)[1].(float64)); got != 500 {
		t.Fatalf("expected #1191 values[1]=500, got %d", got)
	}
	if got := int(byID[1191]["values"].([]any)[0].(float64)); got != 769209189 {
		t.Fatalf("expected #1191 entity hash preserved, got %d", got)
	}
	if got := int(byID[1135]["values"].([]any)[1].(float64)); got != -99 {
		t.Fatalf("expected #1135 percent clamped to -99, got %d", got)
	}
	if got := int(byID[1182]["values"].([]any)[1].(float64)); got != -60 {
		t.Fatalf("expected #1182 values[1]=-60, got %d", got)
	}
	if got := int(byID[1258]["values"].([]any)[0].(float64)); got != 10 {
		t.Fatalf("expected #1258 values[0]=10, got %d", got)
	}
	if got := int(byID[1245]["values"].([]any)[0].(float64)); got != 3923464812 {
		t.Fatalf("expected forbidden #1245 untouched, got %d", got)
	}
	if got := int(byID[1159]["values"].([]any)[0].(float64)); got != 3068507239 {
		t.Fatalf("expected forbidden #1159 untouched, got %d", got)
	}

	// Also verify wrapped {"galacticEffects": [...]} format
	wrapped := []byte(`{"galacticEffects":[{"id":1191,"effectType":72,"valueTypes":[13,2],"values":[769209189,0]}]}`)
	outW, chW, err := RewriteEffects(wrapped, config.Plan{Schema: 2, EffectValueOverrides: map[int]int{1191: 250}})
	if err != nil || chW != 1 {
		t.Fatalf("RewriteEffects wrapped failed: ch=%d err=%v", chW, err)
	}
	var docW map[string]any
	if err := json.Unmarshal(outW, &docW); err != nil {
		t.Fatal(err)
	}
	ge0 := docW["galacticEffects"].([]any)[0].(map[string]any)
	if got := int(ge0["values"].([]any)[1].(float64)); got != 250 {
		t.Fatalf("expected wrapped #1191 values[1]=250, got %d", got)
	}
}

func TestRewriteStatusPrunesStaleCampaignAndDefenseState(t *testing.T) {
	defensePlan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        0,
				Enabled:       true,
				Effects:       []int{1142},
				Owner:         1,
				Campaign:      true,
				CampaignType:  4,
				CampaignRace:  2,
				CampaignCount: 20,
				DefenseSource: 78,
				DefenseLevel:  25,
				DefenseHours:  48,
				DefenseCount:  38,
			},
		},
	}

	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}

	if _, summary, err := RewriteStatus(assets.StatusSampleJSON, defensePlan, ctx); err != nil || summary.ChangedCount == 0 {
		t.Fatalf("initial defense RewriteStatus failed: summary=%+v err=%v", summary, err)
	}
	if _, ok := ctx.CampaignIDs[0]; !ok {
		t.Fatalf("expected CampaignIDs[0] populated")
	}
	if _, ok := ctx.DefenseStates[0]; !ok {
		t.Fatalf("expected DefenseStates[0] populated")
	}

	// Switch to non-defense liberation on planet 0 -> DefenseStates[0] must be pruned.
	libPlan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        0,
				Enabled:       true,
				Effects:       []int{1142},
				Owner:         2,
				Campaign:      true,
				CampaignType:  0,
				CampaignRace:  2,
				CampaignCount: 20,
			},
		},
	}
	if _, _, err := RewriteStatus(assets.StatusSampleJSON, libPlan, ctx); err != nil {
		t.Fatalf("liberation RewriteStatus failed: %v", err)
	}
	if _, ok := ctx.DefenseStates[0]; ok {
		t.Fatalf("expected DefenseStates[0] pruned after leaving defense mode, got %+v", ctx.DefenseStates)
	}
	if _, ok := ctx.CampaignIDs[0]; !ok {
		t.Fatalf("expected CampaignIDs[0] retained while campaign still active")
	}

	// Empty plan -> both CampaignIDs and DefenseStates must be cleared.
	if _, _, err := RewriteStatus(assets.StatusSampleJSON, config.Plan{Schema: 2}, ctx); err != nil {
		t.Fatalf("empty plan RewriteStatus failed: %v", err)
	}
	if len(ctx.CampaignIDs) != 0 || len(ctx.DefenseStates) != 0 {
		t.Fatalf("expected CampaignIDs and DefenseStates cleared, got campaigns=%+v defense=%+v", ctx.CampaignIDs, ctx.DefenseStates)
	}
}

func TestRewriteGameClientPolling(t *testing.T) {
	raw := []byte(`{"pollingConfiguration":[{"id32":2298181301,"interval":900},{"id32":1370749971,"interval":300},{"id32":2401412089,"interval":300}],"featureConfiguration":[{"id32":3836664312,"enabled":true,"probability":100}]}`)

	outOfficial, changedOff, _, err := RewriteGameClientPolling(raw, 300)
	if err != nil {
		t.Fatalf("official interval RewriteGameClientPolling failed: %v", err)
	}
	if changedOff || !bytes.Equal(outOfficial, raw) {
		t.Fatalf("expected official 300s interval to leave GameClient untouched")
	}

	patched, changed, prev, err := RewriteGameClientPolling(raw, 15)
	if err != nil {
		t.Fatalf("15s RewriteGameClientPolling failed: %v", err)
	}
	if !changed || prev != 300 {
		t.Fatalf("expected changed=true prev=300, got changed=%v prev=%d", changed, prev)
	}

	doc, err := decodeJSONObject(patched)
	if err != nil {
		t.Fatalf("decodeJSONObject patched failed: %v", err)
	}
	polling, _ := asSlice(doc["pollingConfiguration"])
	if len(polling) != 3 {
		t.Fatalf("expected 3 polling entries preserved, got %d", len(polling))
	}
	gotByID := make(map[int]int)
	for _, row := range polling {
		m, _ := asMap(row)
		id, _ := asInt(m["id32"])
		iv, _ := asInt(m["interval"])
		gotByID[id] = iv
	}
	if gotByID[GalacticWarStatusPollID32] != 15 {
		t.Fatalf("expected id32=%d interval=15, got %d", GalacticWarStatusPollID32, gotByID[GalacticWarStatusPollID32])
	}
	if gotByID[2401412089] != 300 || gotByID[2298181301] != 900 {
		t.Fatalf("expected sibling intervals untouched, got %+v", gotByID)
	}
	feats, _ := asSlice(doc["featureConfiguration"])
	if len(feats) != 1 {
		t.Fatalf("expected featureConfiguration preserved, got %+v", feats)
	}
}

func TestRewriteStatusCyberSquadronPairAndGlobalDisable(t *testing.T) {
	// 1. Selecting #1436 (type 71 presence) auto-pairs #1435 (type 40 map tag), and vice versa.
	for _, tc := range []struct {
		name  string
		input []int
	}{
		{name: "select_presence_1436", input: []int{1436}},
		{name: "select_tag_1435", input: []int{1435}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := config.Plan{
				Schema: 2,
				Targets: []config.PlanetTarget{
					{
						Planet:  112,
						Enabled: true,
						Effects: tc.input,
					},
				},
			}
			ctx := &RewriteContext{
				AllowedEffects: map[int]bool{1435: true, 1436: true},
				EffectTypes:    map[int]int{1435: 40, 1436: 71},
				CampaignIDs:    make(map[int]int),
				DefenseStates:  make(map[int]DefenseState),
			}
			out, summary, err := RewriteStatus(assets.StatusSampleJSON, plan, ctx)
			if err != nil {
				t.Fatalf("RewriteStatus failed: %v", err)
			}
			if summary.EffectsAdded < 2 {
				t.Fatalf("expected both #1435 and #1436 added, got %+v", summary)
			}
			var doc map[string]any
			if err := json.Unmarshal(out, &doc); err != nil {
				t.Fatalf("decode output failed: %v", err)
			}
			if !hasPlanetEffect(doc, 112, 1435) || !hasPlanetEffect(doc, 112, 1436) {
				t.Fatalf("expected paired #1435 and #1436 on planet 112")
			}
		})
	}

	// 2. Disabling #1435/#1436 from live-like globalEvents on Vernen Wells (#112)
	// removes them from #112 while preserving #1362 on #112 and keeping #110/#198 intact.
	raw := []byte(`{
		"warId": 801,
		"time": 88900000,
		"planetStatus": [
			{"index": 110, "owner": 1, "health": 1500000, "players": 1000, "position": {"x": -0.2, "y": 0.3}},
			{"index": 112, "owner": 1, "health": 1500000, "players": 3000, "position": {"x": -0.27, "y": 0.38}},
			{"index": 198, "owner": 1, "health": 1500000, "players": 1200, "position": {"x": -0.3, "y": 0.4}}
		],
		"planetActiveEffects": [
			{"index": 112, "galacticEffectId": 1360},
			{"index": 112, "galacticEffectId": 1361}
		],
		"globalEvents": [
			{"eventId": 1501130, "effectIds": [1362, 1435, 1436], "planetIndices": [110, 198, 112], "expireTime": 88956076}
		]
	}`)
	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:                112,
				Enabled:               true,
				DisabledNativeEffects: []int{1435, 1436},
			},
		},
	}
	ctx := &RewriteContext{
		AllowAllEffects: true,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	out, summary, err := RewriteStatus(raw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus disable globalEvents failed: %v", err)
	}
	if summary.EffectsRemoved == 0 {
		t.Fatalf("expected disabled globalEvents effects removed, got %+v", summary)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("decode output failed: %v", err)
	}
	if hasPlanetEffect(doc, 112, 1435) || hasPlanetEffect(doc, 112, 1436) {
		t.Fatalf("expected #1435 and #1436 removed from planet 112")
	}
	if !hasPlanetEffect(doc, 112, 1362) {
		t.Fatalf("expected #1362 preserved on planet 112 via planetActiveEffects")
	}
	geList, _ := asSlice(doc["globalEvents"])
	ge0, _ := asMap(geList[0])
	pIndices, _ := asSlice(ge0["planetIndices"])
	if len(pIndices) != 2 {
		t.Fatalf("expected globalEvent planetIndices [110, 198], got %v", pIndices)
	}
}

func TestRewriteProgressionItemsAndSyntheticEffects(t *testing.T) {
	syn := catalog.SyntheticStratagems()
	// Live-like /api/Progression/items with Eagle Airstrike (itemId 1238358532, mixId 700547364)
	itemsRaw := []byte(`[
		{"itemId":1238358532,"parentId":2474408748,"mixId":700547364,"isConsumable":true,"requiredLevel":0,"progressionCategory":10,"tags":[1342306118],"requiredItems":[],"buyPrice":[],"sellPrice":[]}
	]`)
	patchedItems, addedItems, err := RewriteProgressionItems(itemsRaw, syn)
	if err != nil {
		t.Fatalf("RewriteProgressionItems failed: %v", err)
	}
	// 98 total - 1 already present (700547364) + 1 BuzzardRearmItemID (2218957487) = 98 appended
	if addedItems != 98 {
		t.Fatalf("expected 98 items added (Eagle Airstrike 700547364 skipped, Buzzard Rearm 2218957487 added), got %d", addedItems)
	}
	if bytes.Contains(patchedItems, []byte("e+")) || bytes.Contains(patchedItems, []byte("E+")) {
		t.Fatalf("unexpected scientific notation in rewritten items JSON")
	}
	var itemRows []map[string]any
	dec := json.NewDecoder(bytes.NewReader(patchedItems))
	dec.UseNumber()
	if err := dec.Decode(&itemRows); err != nil {
		t.Fatalf("decode rewritten items failed: %v", err)
	}
	checkedSynthetic := map[uint32]bool{
		4092289539:         false, // Buzzard 200kg Bombing Run
		BuzzardRearmItemID: false, // BOMBER. REARM ("重新武装“秃鹫”")
		4177070437:         false, // Call In Super Destroyer
		3193487269:         false, // SOS Beacon
		1449420233:         false, // SEAF Squad
	}
	eagleCount := 0
	for _, r := range itemRows {
		mid, _ := asUint32(r["mixId"])
		iid, _ := asUint32(r["itemId"])
		if mid == 700547364 {
			eagleCount++
			if pid, okP := asUint32(r["parentId"]); !okP || pid != 2474408748 {
				t.Fatalf("expected Eagle Airstrike parentId=2474408748 preserved, got %v", r["parentId"])
			}
			if cons, okC := r["isConsumable"].(bool); !okC || !cons {
				t.Fatalf("expected Eagle Airstrike isConsumable=true preserved, got %v", r["isConsumable"])
			}
			tags, okT := asSlice(r["tags"])
			if !okT || len(tags) != 1 {
				t.Fatalf("expected Eagle Airstrike tags=[1342306118] preserved, got %v", r["tags"])
			}
			if tag0, okTag := asUint32(tags[0]); !okTag || tag0 != 1342306118 {
				t.Fatalf("expected Eagle Airstrike tag 1342306118 preserved, got %v", tags[0])
			}
			continue
		}
		if _, hasParent := r["parentId"]; hasParent {
			t.Fatalf("synthetic row mixId=%d itemId=%d leaked parentId=%v", mid, iid, r["parentId"])
		}
		if cons, okC := r["isConsumable"].(bool); !okC || cons {
			t.Fatalf("synthetic row mixId=%d expected isConsumable=false, got %v", mid, r["isConsumable"])
		}
		if tags, okT := asSlice(r["tags"]); !okT || len(tags) != 0 {
			t.Fatalf("synthetic row mixId=%d leaked tags=%v", mid, r["tags"])
		}
		if cat, _ := asInt(r["progressionCategory"]); cat != StratagemProgressionCategory {
			t.Fatalf("synthetic row mixId=%d expected progressionCategory=10, got %d", mid, cat)
		}
		if _, want := checkedSynthetic[mid]; want && iid == mid {
			checkedSynthetic[mid] = true
		}
	}
	if eagleCount != 1 {
		t.Fatalf("expected Eagle 700547364 untouched once, got eagleCount=%d", eagleCount)
	}
	for mid, seen := range checkedSynthetic {
		if !seen {
			t.Fatalf("expected synthetic stratagem mixId=%d cloned and sanitized", mid)
		}
	}

	// Synthetic GalacticWarEffects injection
	gweRaw := []byte(`[{"id":1127,"gameplayEffectId32":0,"effectType":32,"flags":0,"valueTypes":[4,1],"values":[1982351727,0]}]`)
	patchedGWE, addedGWE, err := InjectSyntheticStratagemEffects(gweRaw, syn)
	if err != nil {
		t.Fatalf("InjectSyntheticStratagemEffects failed: %v", err)
	}
	if addedGWE != len(syn) {
		t.Fatalf("expected %d synthetic GWE rows added, got %d", len(syn), addedGWE)
	}
	var gweRows []map[string]any
	decG := json.NewDecoder(bytes.NewReader(patchedGWE))
	decG.UseNumber()
	if err := decG.Decode(&gweRows); err != nil {
		t.Fatalf("decode rewritten GWE failed: %v", err)
	}
	gweByID := make(map[int]map[string]any, len(gweRows))
	for _, r := range gweRows {
		if id, ok := asInt(r["id"]); ok {
			gweByID[id] = r
		}
	}
	r9001 := gweByID[9001]
	if r9001 == nil {
		t.Fatalf("expected #9001 in rewritten GWE")
	}
	et, _ := asInt(r9001["effectType"])
	fl, _ := asInt(r9001["flags"])
	vals, _ := asSlice(r9001["values"])
	v0, _ := asUint32(vals[0])
	v1, _ := asUint32(vals[1])
	if et != 32 || fl != 0 || v0 != 1595311067 || v1 != 2 {
		t.Fatalf("unexpected #9001 GWE row: %+v", r9001)
	}
	wantGWEVals := map[int][2]uint32{
		9001: {1595311067, 2}, // Buzzard Pursuit Missile
		9004: {4092289539, 2}, // Buzzard 200kg Bombing Run
		9026: {700547364, 2},  // Eagle Airstrike
		9027: {1220665708, 4}, // Eagle Cluster Bomb
		9028: {2025422424, 4}, // Eagle Strafing Run
	}
	for _, s := range syn {
		if s.MixID == 1449420233 { // SEAF Squad (unlimited)
			wantGWEVals[s.EffectID] = [2]uint32{1449420233, 0}
		}
	}
	for eid, want := range wantGWEVals {
		row := gweByID[eid]
		if row == nil {
			t.Fatalf("missing synthetic GWE #%d", eid)
		}
		vs, ok := asSlice(row["values"])
		if !ok || len(vs) != 2 {
			t.Fatalf("synthetic GWE #%d unexpected values: %v", eid, row["values"])
		}
		got0, _ := asUint32(vs[0])
		got1, _ := asUint32(vs[1])
		if got0 != want[0] || got1 != want[1] {
			t.Fatalf("synthetic GWE #%d values=[%d,%d], want [%d,%d]", eid, got0, got1, want[0], want[1])
		}
	}

	// Status rewrite: allow synthetic #9001 (per-planet) & #9004 (global) even when AllowAllEffects=false
	statusRaw := []byte(`{
		"warId": 801,
		"planetStatus": [{"index": 1, "owner": 2}, {"index": 78, "owner": 2}],
		"planetActiveEffects": [],
		"campaigns": []
	}`)
	plan := config.Plan{
		Schema:        2,
		GlobalEffects: []int{9004},
		Targets: []config.PlanetTarget{
			{Planet: 78, Enabled: true, Effects: []int{9001}},
		},
	}
	ctx := &RewriteContext{
		AllowedEffects:  map[int]bool{1127: true}, // Only official ID in AllowedEffects
		AllowAllEffects: false,
		CampaignIDs:     make(map[int]int),
		DefenseStates:   make(map[int]DefenseState),
	}
	outSt, sumSt, err := RewriteStatus(statusRaw, plan, ctx)
	if err != nil {
		t.Fatalf("RewriteStatus with synthetic stratagems failed: %v", err)
	}
	if sumSt.EffectsAdded != 3 { // #9004 on planets 1 & 78 + #9001 on planet 78
		t.Fatalf("expected 3 effects added, got %+v", sumSt)
	}
	var stDoc map[string]any
	if err := json.Unmarshal(outSt, &stDoc); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(stDoc, 1, 9004) || !hasPlanetEffect(stDoc, 78, 9004) || !hasPlanetEffect(stDoc, 78, 9001) || hasPlanetEffect(stDoc, 1, 9001) {
		t.Fatalf("unexpected planetActiveEffects: %v", stDoc["planetActiveEffects"])
	}
}

func TestRewriteArmoryCatalogAndInventory(t *testing.T) {
	cat := catalog.LoadArmory()

	// 1. Weapon template matching: exact preferred override (LAS-22 Shear 0x7DE53646 -> LAS-5 Scythe 0xE673DCC8),
	//    exact series (SG-8F -> SG-8), prefix (P-41 -> P-2), and throwable default.
	shearID := uint32(0x7DE53646)   // LAS-22 Shear
	scytheID := uint32(0xE673DCC8)  // LAS-5 Scythe
	sg8ID := uint32(2088854385)     // SG-8 Punisher
	sg8fID := uint32(1934208922)    // SG-8F
	p2ID := uint32(2811723672)      // P-2 Peacemaker
	p41ID := uint32(3388344762)     // P-41 Ombudsman
	g6ID := uint32(3295898003)      // G-6 Frag
	g48ID := uint32(189227448)      // G-48 Giga Grenade
	eagleCat10 := uint32(0x49CFDA04)
	buzzardWasp := uint32(0x5F1683DB)
	buzzardNuke := uint32(0x90C07F12)

	catalogRaw := []byte(`[
		{"itemId":3866352840,"mixId":3866352840,"progressionCategory":1,"tags":[101]},
		{"itemId":2088854385,"mixId":2088854385,"progressionCategory":1,"tags":[102]},
		{"itemId":2811723672,"mixId":2811723672,"progressionCategory":1,"tags":[103]},
		{"itemId":3295898003,"mixId":3295898003,"progressionCategory":1,"tags":[104]},
		{"itemId":9696495,"mixId":9696495,"progressionCategory":3,"tags":[]},
		{"itemId":196883860,"mixId":196883860,"progressionCategory":5,"tags":[]},
		{"itemId":1238358532,"parentId":2474408748,"mixId":700547364,"isConsumable":true,"requiredLevel":0,"progressionCategory":10,"tags":[1342306118],"requiredItems":[],"buyPrice":[],"sellPrice":[]},
		{"itemId":2474408748,"mixId":2474408748,"isConsumable":false,"requiredLevel":0,"progressionCategory":11,"tags":[],"requiredItems":[],"buyPrice":[],"sellPrice":[]},
		{"itemId":27332127,"parentId":2852344585,"mixId":27332127,"progressionCategory":2,"tags":[]}
	]`)
	_ = scytheID
	_ = sg8ID
	_ = p2ID
	_ = g6ID
	_ = eagleCat10

	liveItems, liveAtts, err := ExtractProgressionIDs(catalogRaw)
	if err != nil {
		t.Fatalf("ExtractProgressionIDs failed: %v", err)
	}
	if len(liveItems[3]) != 1 || liveItems[3][0] != 9696495 ||
		len(liveItems[5]) != 1 || liveItems[5][0] != 196883860 ||
		len(liveItems[11]) != 1 || liveItems[11][0] != 2474408748 {
		t.Fatalf("unexpected liveItems: %+v", liveItems)
	}
	if len(liveAtts[2852344585]) != 1 || liveAtts[2852344585][0] != 27332127 {
		t.Fatalf("unexpected liveAtts: %+v", liveAtts)
	}

	armoryManual := config.ArmoryPlan{
		Enabled: true,
		Items:   []uint32{shearID, sg8fID, p41ID, g48ID, buzzardWasp},
	}
	outCat, addedCat, missingCat, err := RewriteArmoryCatalog(catalogRaw, armoryManual, cat)
	if err != nil {
		t.Fatalf("RewriteArmoryCatalog failed: %v", err)
	}
	if missingCat != 0 || addedCat != 6 { // 4 weapons + buzzardWasp + BuzzardRearmItemID
		t.Fatalf("expected added=6 missing=0, got added=%d missing=%d", addedCat, missingCat)
	}
	if bytes.Contains(outCat, []byte("e+")) || bytes.Contains(outCat, []byte("E+")) {
		t.Fatalf("unexpected scientific notation in rewritten armory catalog JSON")
	}
	var catRows []map[string]any
	dec := json.NewDecoder(bytes.NewReader(outCat))
	dec.UseNumber()
	if err := dec.Decode(&catRows); err != nil {
		t.Fatalf("decode rewritten catalog failed: %v", err)
	}
	byID := make(map[uint32]map[string]any, len(catRows))
	for _, r := range catRows {
		if id, ok := asUint32(r["itemId"]); ok {
			byID[id] = r
		}
	}
	checkTag := func(id uint32, wantTag uint32) {
		t.Helper()
		row := byID[id]
		if row == nil {
			t.Fatalf("missing cloned weapon itemId=%d", id)
		}
		tags, _ := asSlice(row["tags"])
		if len(tags) != 1 {
			t.Fatalf("weapon %d expected 1 tag, got %v", id, tags)
		}
		gotTag, _ := asUint32(tags[0])
		if gotTag != wantTag {
			t.Fatalf("weapon %d cloned wrong template: got tag=%d, want %d", id, gotTag, wantTag)
		}
	}
	checkTag(shearID, 101) // preferred LAS-5 Scythe
	checkTag(sg8fID, 102)  // series SG-8
	checkTag(p41ID, 103)   // prefix P-2
	checkTag(g48ID, 104)   // throwable G-6

	// Buzzard preview row has isConsumable=true and cleared tags=[] (no Eagle +1 use leak)
	waspRow := byID[buzzardWasp]
	if waspRow == nil {
		t.Fatalf("missing buzzardWasp row")
	}
	if cons, _ := waspRow["isConsumable"].(bool); !cons {
		t.Fatalf("expected buzzardWasp isConsumable=true, got %v", waspRow["isConsumable"])
	}
	if tags, ok := asSlice(waspRow["tags"]); !ok || len(tags) != 0 {
		t.Fatalf("expected buzzardWasp tags cleared to [], got %v", waspRow["tags"])
	}
	rearmRow := byID[BuzzardRearmItemID]
	if rearmRow == nil {
		t.Fatalf("expected companion BuzzardRearmItemID registered")
	}
	if _, hasParent := rearmRow["parentId"]; hasParent {
		t.Fatalf("expected BuzzardRearmItemID parentless, got %v", rearmRow["parentId"])
	}

	// Idempotent on repeat run
	outCat2, addedCat2, missingCat2, err := RewriteArmoryCatalog(outCat, armoryManual, cat)
	if err != nil || addedCat2 != 0 || missingCat2 != 0 || !bytes.Equal(outCat2, outCat) {
		t.Fatalf("expected idempotent RewriteArmoryCatalog, got added=%d missing=%d err=%v", addedCat2, missingCat2, err)
	}

	// 2. Inventory rewrite: primary-only vs all 6 categories + attachments; preserves owned rows & extra keys
	invRaw := []byte(`{"items":[{"mixId":2852344585,"amount":9,"isDiscovered":true}],"loadouts":[{"slot":0}],"limitSettings":{"cap":12}}`)
	armoryPrimaryOnly := config.ArmoryPlan{Enabled: true, UnlockPrimary: true}
	invPrimary, addedP, err := RewriteArmoryInventory(invRaw, armoryPrimaryOnly, cat, liveItems, liveAtts)
	if err != nil {
		t.Fatalf("RewriteArmoryInventory primary-only failed: %v", err)
	}
	if wantP := cat.PrimaryCount - 1; addedP != wantP { // 1 already owned (2852344585 Liberator)
		t.Fatalf("expected %d primary weapons added, got %d", wantP, addedP)
	}
	if bytes.Contains(invPrimary, []byte("e+")) || bytes.Contains(invPrimary, []byte("E+")) {
		t.Fatalf("unexpected scientific notation in rewritten inventory JSON")
	}

	armoryFull := config.ArmoryPlan{
		Enabled:           true,
		UnlockPrimary:     true,
		UnlockSecondary:   true,
		UnlockThrowable:   true,
		UnlockStratagems:  true,
		UnlockArmor:       true,
		UnlockBoosters:    true,
		UnlockAttachments: true,
	}
	invFull, addedFull, err := RewriteArmoryInventory(invRaw, armoryFull, cat, liveItems, liveAtts)
	if err != nil {
		t.Fatalf("RewriteArmoryInventory full failed: %v", err)
	}
	if addedFull < 120 {
		t.Fatalf("expected >120 items added across all categories, got %d", addedFull)
	}
	invDoc, err := decodeJSONObject(invFull)
	if err != nil {
		t.Fatalf("decode invFull failed: %v", err)
	}
	if _, ok := invDoc["loadouts"]; !ok {
		t.Fatalf("expected loadouts preserved")
	}
	if _, ok := invDoc["limitSettings"]; !ok {
		t.Fatalf("expected limitSettings preserved")
	}
	invItems, _ := asSlice(invDoc["items"])
	invMap := make(map[uint32]map[string]any, len(invItems))
	for _, r := range invItems {
		rm := r.(map[string]any)
		mid, _ := asUint32(rm["mixId"])
		invMap[mid] = rm
	}
	// Existing owned item untouched
	if amt, _ := asInt(invMap[2852344585]["amount"]); amt != 9 {
		t.Fatalf("expected owned item amount=9 preserved, got %v", invMap[2852344585])
	}
	if disc, _ := invMap[2852344585]["isDiscovered"].(bool); !disc {
		t.Fatalf("expected owned item isDiscovered=true preserved")
	}
	// Check each category unlocked
	for _, wantID := range []uint32{
		shearID,    // primary
		p41ID,      // secondary
		g48ID,      // throwable
		2474408748, // cat-11 stratagem license
		buzzardWasp,
		buzzardNuke,
		9696495,   // cat-3 armor
		196883860, // cat-5 booster
		27332127,  // cat-2 attachment
	} {
		if _, ok := invMap[wantID]; !ok {
			t.Fatalf("expected unlocked mixId=%d in rewritten inventory", wantID)
		}
	}
}

func TestRewriteWarInfoTerrainSafetyAndBiomeSync(t *testing.T) {
	cat := catalog.LoadTerrain()
	raw := []byte(`{
		"warId": 801,
		"layoutVersion": 730,
		"planetInfos": [
			{"index": 9, "settingsHash": 1025193891, "planetBiomeId32": 46552461, "planetNameId32": 1748948844},
			{"index": 43, "settingsHash": 1678797801, "planetBiomeId32": 46552461, "planetNameId32": 2324026679},
			{"index": 100, "settingsHash": 3515299681, "planetBiomeId32": 584272944, "planetNameId32": 1815342243}
		],
		"planetRegions": [
			{"planetIndex": 43, "regionIndex": 0, "settingsHash": 12345, "maxHealth": 500000, "regionSize": 2, "flags": 0}
		]
	}`)

	// 1. Disabled terrain plan returns exact raw bytes untouched
	offOut, offRep, err := RewriteWarInfo(raw, config.Plan{Schema: 2}, cat)
	if err != nil || !bytes.Equal(offOut, raw) || len(offRep.Applied) != 0 {
		t.Fatalf("expected no-op when disabled, err=%v rep=%+v", err, offRep)
	}

	// 2. Mixed plan: #9 same-layout PINE TAR (2994862260), #43 stale expected hash skipped, #100 template row blocked
	plan := config.Plan{
		Schema: 2,
		Terrain: config.TerrainPlan{
			Enabled: true,
			Overrides: []config.TerrainOverride{
				{Planet: 9, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1025193891},
				{Planet: 43, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 999999}, // stale
				{Planet: 100, SourceSettingsHash: 2100206204, ExpectedSettingsHash: 3515299681}, // abstract template
			},
		},
	}
	out, rep, err := RewriteWarInfo(raw, plan, cat)
	if err != nil {
		t.Fatalf("RewriteWarInfo failed: %v", err)
	}
	if len(rep.Applied) != 1 || rep.Applied[9] != 2994862260 || rep.BiomeSynced != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.SkippedStale) != 1 || rep.SkippedStale[0] != 43 {
		t.Fatalf("expected planet 43 skipped as stale, got %+v", rep.SkippedStale)
	}
	if len(rep.SkippedInvalid) != 1 || rep.SkippedInvalid[0] != 100 {
		t.Fatalf("expected template row for planet 100 blocked, got %+v", rep.SkippedInvalid)
	}
	doc, err := decodeJSONObject(out)
	if err != nil {
		t.Fatal(err)
	}
	infos, _ := asSlice(doc["planetInfos"])
	p9 := infos[0].(map[string]any)
	p43 := infos[1].(map[string]any)
	p100 := infos[2].(map[string]any)
	if h, _ := asUint32(p9["settingsHash"]); h != 2994862260 {
		t.Fatalf("expected planet 9 settingsHash=2994862260, got %v", p9["settingsHash"])
	}
	if b, _ := asUint32(p9["planetBiomeId32"]); b != 2100206204 {
		t.Fatalf("expected planet 9 biomeId32 synced to 2100206204, got %v", p9["planetBiomeId32"])
	}
	if h, _ := asUint32(p43["settingsHash"]); h != 1678797801 {
		t.Fatalf("expected stale planet 43 untouched, got %v", p43["settingsHash"])
	}
	if h, _ := asUint32(p100["settingsHash"]); h != 3515299681 {
		t.Fatalf("expected template-blocked planet 100 untouched, got %v", p100["settingsHash"])
	}
	// Verify planetRegions completely preserved
	regs, _ := asSlice(doc["planetRegions"])
	if len(regs) != 1 {
		t.Fatalf("expected 1 preserved region, got %d", len(regs))
	}
	reg0 := regs[0].(map[string]any)
	if h, _ := asUint32(reg0["settingsHash"]); h != 12345 {
		t.Fatalf("expected region settingsHash untouched, got %v", reg0["settingsHash"])
	}

	// 3. KeepOriginalBiomeID=true preserves planetBiomeId32; AllowExperimental=true allows template; cross-layout & region counters work
	planExp := config.Plan{
		Schema: 2,
		Terrain: config.TerrainPlan{
			Enabled:             true,
			KeepOriginalBiomeID: true,
			AllowExperimental:   true,
			Overrides: []config.TerrainOverride{
				{Planet: 43, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1678797801},
				{Planet: 100, SourceSettingsHash: 2100206204, ExpectedSettingsHash: 3515299681},
			},
		},
	}
	outExp, repExp, err := RewriteWarInfo(raw, planExp, cat)
	if err != nil {
		t.Fatalf("RewriteWarInfo experimental failed: %v", err)
	}
	if len(repExp.Applied) != 2 || repExp.BiomeSynced != 0 || repExp.CrossLayoutCount != 1 || repExp.RegionRiskCount != 1 {
		t.Fatalf("unexpected experimental report: %+v", repExp)
	}
	docExp, _ := decodeJSONObject(outExp)
	infosExp, _ := asSlice(docExp["planetInfos"])
	if b, _ := asUint32(infosExp[1].(map[string]any)["planetBiomeId32"]); b != 46552461 {
		t.Fatalf("expected KeepOriginalBiomeID to preserve biomeId32=46552461, got %v", b)
	}
}
