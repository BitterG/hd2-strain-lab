package catalog

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadEmbeddedAndSectors(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	if len(g.Planets) < 250 {
		t.Fatalf("expected >= 250 listed planets, got %d", len(g.Planets))
	}
	if len(g.Edges) < 200 {
		t.Fatalf("expected >= 200 supply edges, got %d", len(g.Edges))
	}
	if len(g.Effects) < 300 {
		t.Fatalf("expected >= 300 effects, got %d", len(g.Effects))
	}
	if len(g.Sectors) < 40 {
		t.Fatalf("expected >= 40 sectors, got %d", len(g.Sectors))
	}
	ringsCount := 0
	for _, s := range g.Sectors {
		ringsCount += len(s.Rings)
	}
	if ringsCount < 40 {
		t.Fatalf("expected sector polar grid rings, got %d", ringsCount)
	}
	se := g.PlanetsByID[0]
	if se == nil || se.NameZH != "超级地球" {
		t.Fatalf("expected planet 0 to be Super Earth (超级地球), got %+v", se)
	}
	for _, tc := range []struct {
		id       int
		nameZH   string
		nameEN   string
		sectorZH string
		sectorEN string
		wantX    float64
		wantY    float64
	}{
		{184, "哈卓毕亚斯", "HYDROBIUS", "欧米茄", "Omega", -0.04842106, -0.70721954},
		{228, "新戈23", "SENGE 23", "欧米茄", "Omega", -0.037947383, -0.8437918},
	} {
		p := g.PlanetsByID[tc.id]
		if p == nil || p.Unlisted {
			t.Fatalf("expected planet #%d (%s) to be listed on starmap, got %+v", tc.id, tc.nameZH, p)
		}
		if p.NameZH != tc.nameZH || p.NameEN != tc.nameEN || p.SectorZH != tc.sectorZH || p.SectorEN != tc.sectorEN {
			t.Fatalf("unexpected planet #%d metadata: %+v", tc.id, p)
		}
		if math.Abs(p.X-tc.wantX) > 1e-6 || math.Abs(p.Y-tc.wantY) > 1e-6 {
			t.Fatalf("unexpected planet #%d coords: (%v, %v), want (%v, %v)", tc.id, p.X, p.Y, tc.wantX, tc.wantY)
		}
		if !slices.Contains(g.Planets, p) {
			t.Fatalf("expected planet #%d (%s) to be included in g.Planets", tc.id, tc.nameZH)
		}
	}
	for _, hiddenID := range []int{264, 265} {
		if p := g.PlanetsByID[hiddenID]; p == nil || !p.Unlisted {
			t.Fatalf("expected sentinel planet #%d to remain unlisted, got %+v", hiddenID, p)
		}
	}
	if len(g.Planets) != 271 {
		t.Fatalf("expected 271 listed planets (273 minus 264/265), got %d", len(g.Planets))
	}
}

func TestApplyWarDataAndDefenseProgress(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	wi := []byte(`{"warId":801,"planetInfos":[{"index":168,"position":{"x":0.42,"y":0.34},"waypoints":[124],"maxHealth":1500000,"initialOwner":1}]}`)
	st := []byte(`{"warId":801,"time":86383570,"planetStatus":[{"index":168,"owner":1,"health":1500000,"players":25851,"position":{"x":0.42,"y":0.34}}],"planetAttacks":[{"source":124,"target":168}],"campaigns":[{"id":51768,"planetIndex":168,"type":4,"count":38,"race":2}],"planetEvents":[{"id":5741,"planetIndex":168,"eventType":1,"race":2,"health":950000,"maxHealth":1900000}],"planetActiveEffects":[]}`)
	if err := g.ApplyWarData(wi, st, "test"); err != nil {
		t.Fatalf("ApplyWarData failed: %v", err)
	}
	p := g.PlanetsByID[168]
	if p == nil || !p.IsDefense {
		t.Fatalf("expected planet 168 to be in defense")
	}
	if math.Abs(p.LiberationPct()-50.0) > 0.1 {
		t.Fatalf("expected defense progress 50%%, got %.2f%%", p.LiberationPct())
	}
}

func TestGlobalEventsMergedIntoPlanetActiveEffects(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	st := []byte(`{
		"warId": 801,
		"time": 86383570,
		"planetStatus": [{"index": 124, "owner": 2, "health": 1000000, "players": 100, "position": {"x": 0.32, "y": 0.41}}],
		"planetActiveEffects": [{"index": 124, "galacticEffectId": 1430}, {"index": 124, "galacticEffectId": 1431}],
		"globalEvents": [{"eventId": 1501111, "effectIds": [1400, 1401], "planetIndices": [124]}]
	}`)
	if err := g.ApplyStatusBytes(st, "test"); err != nil {
		t.Fatal(err)
	}
	p := g.PlanetsByID[124]
	if len(p.ActiveEffects) != 4 {
		t.Fatalf("expected 4 active effects [1400 1401 1430 1431], got %v", p.ActiveEffects)
	}
}

func TestGalaxyWideGlobalEventsMergedAndExpiredSkipped(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	st := []byte(`{
		"warId": 801,
		"time": 87746480,
		"planetStatus": [
			{"index": 0, "owner": 1, "health": 1000000, "players": 100, "position": {"x": 0, "y": 0}},
			{"index": 78, "owner": 2, "health": 500000, "players": 50, "position": {"x": 0.4, "y": 0.2}},
			{"index": 126, "owner": 1, "health": 1000000, "players": 20, "position": {"x": 0.3, "y": 0.3}}
		],
		"planetActiveEffects": [{"index": 126, "galacticEffectId": 1395}],
		"globalEvents": [
			{"eventId": 1501121, "effectIds": [1194], "planetIndices": [], "expireTime": 87885416},
			{"eventId": 1501120, "effectIds": [1393], "planetIndices": [], "expireTime": 86202504}
		]
	}`)
	if err := g.ApplyStatusBytes(st, "test"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(g.GlobalEffects, []int{1194}) {
		t.Fatalf("expected GlobalEffects [1194] (expired 1393 skipped), got %v", g.GlobalEffects)
	}
	if !g.IsGlobalEffect(1194) || g.IsGlobalEffect(1393) {
		t.Fatalf("IsGlobalEffect mismatch: 1194=%v 1393=%v", g.IsGlobalEffect(1194), g.IsGlobalEffect(1393))
	}
	for _, pid := range []int{0, 78, 126} {
		p := g.PlanetsByID[pid]
		if !slices.Contains(p.ActiveEffects, 1194) {
			t.Fatalf("expected planet #%d to include galaxy-wide effect 1194, got %v", pid, p.ActiveEffects)
		}
		if slices.Contains(p.ActiveEffects, 1393) {
			t.Fatalf("expected expired effect 1393 skipped on planet #%d, got %v", pid, p.ActiveEffects)
		}
	}
}

func TestSpaceStationsMergedIntoPlanetActiveEffects(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	st := []byte(`{
		"warId": 801,
		"time": 86387510,
		"planetStatus": [{"index": 168, "owner": 2, "health": 1000000, "players": 25000, "position": {"x": 0.42, "y": 0.34}}],
		"planetActiveEffects": [{"index": 168, "galacticEffectId": 1395}],
		"spaceStations": [{"id32": 749875195, "planetIndex": 168, "activeEffectIds": [1238, 1261, 1262, 1384, 1385], "flags": 1}]
	}`)
	if err := g.ApplyStatusBytes(st, "test"); err != nil {
		t.Fatal(err)
	}
	p := g.PlanetsByID[168]
	// Expect [1217 1238 1261 1262 1384 1385 1395]
	expected := []int{1217, 1238, 1261, 1262, 1384, 1385, 1395}
	if len(p.ActiveEffects) != len(expected) {
		t.Fatalf("expected active effects %v, got %v", expected, p.ActiveEffects)
	}
	for i, id := range expected {
		if p.ActiveEffects[i] != id {
			t.Fatalf("expected active effects %v, got %v", expected, p.ActiveEffects)
		}
	}
}

func TestWikiTranslationsPresent(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	checks := map[int]string{
		1177: "黑洞",
		1304: "阿尔法前哨站",
		1331: "唯一真旗",
		1349: "护卫犬",
		1351: "便携式地狱火炸弹",
		1390: "破门锤",
		1404: "利维坦封锁屏障",
		1406: "寂域侧边星图区域",
		1415: "守望者减少",
		1423: "漩涡重型坦克",
		1426: "飞鹰掠过",
		1427: "轨道彩纸秀",
		1428: "轨道炮攻击",
		1429: "猛扑虫激增",
		1430: "腐蚀变种",
		1431: "腐蚀变种",
		1432: "毒瘴变种",
		1433: "毒瘴变种",
		1435: "机器人网络中队",
		1436: "机器人网络中队",
		1437: "凝固汽油弹空袭",
		1438: "热狗",
	}
	for id, substr := range checks {
		eff, ok := g.EffectsByID[id]
		if !ok {
			t.Fatalf("missing effect #%d", id)
		}
		if !containsSubstring(eff.Name, substr) {
			t.Fatalf("effect #%d expected to contain %q, got %q", id, substr, eff.Name)
		}
	}
}

func containsSubstring(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestRefreshFromLiveAPI(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	wi, st, _, err := RefreshFromLiveAPI(ctx, 801)
	if err != nil {
		t.Fatalf("RefreshFromLiveAPI failed: %v", err)
	}
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.ApplyWarData(wi, st, "live"); err != nil {
		t.Fatalf("ApplyWarData live failed: %v", err)
	}
	if len(g.Planets) < 250 {
		t.Fatalf("expected >= 250 planets after live sync, got %d", len(g.Planets))
	}
	t.Logf("Live WarID=%d Time=%.0f Planets=%d BattleRoutes=%d", g.WarID, g.StatusTime, len(g.Planets), len(g.BattleRoutes))
}

func TestCatalogCategoriesAndCorrectedLabels(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	wantTotal := 321 + len(SyntheticStratagems())
	if len(g.Effects) != wantTotal {
		t.Fatalf("expected %d effects (321 official + %d synthetic), got %d", wantTotal, len(SyntheticStratagems()), len(g.Effects))
	}

	allowedGroups := map[string]bool{
		"敌情与变种":    true,
		"兵种激增":     true,
		"临时配发战备":   true,
		"冷却与重装":    true,
		"作战增减益":    true,
		"弹药与补给":    true,
		"星球环境与通路":  true,
		"空间站与战术行动": true,
		"设施与星球标记":  true,
		"配套星图词条":   true,
		"未解效果":     true,
	}
	expectedUnknown := map[int]bool{
		1: true, 13: true, 1126: true, 1131: true, 1132: true, 1136: true,
		1138: true, 1141: true, 1176: true, 1201: true, 1218: true, 1225: true,
		1270: true, 1271: true, 1327: true, 1336: true, 1341: true, 1368: true,
		1381: true, 1382: true,
	}

	actualUnknownCount := 0
	strainCount := 0
	surgeCount := 0
	for _, eff := range g.Effects {
		if !allowedGroups[eff.GroupLabel] {
			t.Fatalf("effect #%d has unexpected groupLabel %q", eff.ID, eff.GroupLabel)
		}
		switch eff.GroupLabel {
		case "未解效果":
			actualUnknownCount++
			if !expectedUnknown[eff.ID] {
				t.Fatalf("unexpected effect #%d (%q) in 未解效果", eff.ID, eff.Name)
			}
		case "敌情与变种":
			strainCount++
		case "兵种激增":
			surgeCount++
		}
		if eff.GroupLabel != "未解效果" && strings.HasPrefix(eff.Name, "未解效果 #") {
			t.Fatalf("effect #%d in %q still has unresolved name %q", eff.ID, eff.GroupLabel, eff.Name)
		}
	}
	if actualUnknownCount != len(expectedUnknown) {
		t.Fatalf("expected %d effects in 未解效果, got %d", len(expectedUnknown), actualUnknownCount)
	}
	if strainCount != 17 || surgeCount != 18 {
		t.Fatalf("expected 17 敌情与变种 and 18 兵种激增, got strain=%d surge=%d", strainCount, surgeCount)
	}

	checks := []struct {
		id    int
		group string
		name  string
	}{
		{1273, "冷却与重装", "+60秒 飞鹰重新武装时间"},
		{1370, "冷却与重装", "+15秒 飞鹰重新武装时间"},
		{1275, "冷却与重装", "轨道 冷却时间增加(+15秒)"},
		{1289, "冷却与重装", "轨道炮攻击冷却时间减少(-120秒)"},
		{1337, "冷却与重装", "轨道烟雾攻击冷却时间增加(+30秒)"},
		{1424, "冷却与重装", "TD-110 漩涡重型坦克冷却时间减少(-120秒)"},
		{1278, "弹药与补给", "弹药紧缺(-25% 弹匣)"},
		{1258, "作战增减益", "增援减少(-1)"},
		{1264, "弹药与补给", "治疗针减少(-1 治疗针)"},
		{1245, "敌情与变种", "掠食变种"},
		{1283, "兵种激增", "移动工厂激增 (+50% 生成)"},
		{1297, "兵种激增", "追猎虫激增 (+125% 生成)"},
		{1355, "兵种激增", "机器人重甲敌军激增 (图标)"},
		{1356, "兵种激增", "巨型者激增 (+1000% 生成)"},
		{1371, "兵种激增", "移动工厂激增 (+50% 生成 v2)"},
		{1188, "星球环境与通路", "浓密阴霾"},
		{1345, "临时配发战备", "装备实验：轨道120mm高爆/电磁弹火力网"},
		{1373, "星球环境与通路", "一级异界风暴"},
		{1311, "设施与星球标记", "巢穴星球"},
		{1217, "空间站与战术行动", "民主空间站"},
		{1336, "未解效果", "未解效果 #1336"},
		{1415, "兵种激增", "守望者减少 (-70% 生成)"},
		{1429, "兵种激增", "猛扑虫激增 (+3000% 生成)"},
		{1430, "敌情与变种", "腐蚀变种"},
		{1431, "敌情与变种", "腐蚀变种"},
		{1432, "敌情与变种", "毒瘴变种 (虫窝)"},
		{1433, "敌情与变种", "毒瘴变种"},
		{1435, "配套星图词条", "机器人网络中队（配套词条）"},
		{1436, "设施与星球标记", "机器人网络中队"},
		{1437, "临时配发战备", "临时配发：“飞鹰”凝固汽油弹空袭"},
		{1438, "临时配发战备", "临时配发：AX/FLAM-75 “护卫犬”热狗"},
		{1439, "临时配发战备", "临时配发：“秃鹫”迷你核打击"},
		{1440, "临时配发战备", "临时配发：“秃鹫”凝固汽油弹火力网"},
	}
	for _, tc := range checks {
		eff, ok := g.EffectsByID[tc.id]
		if !ok {
			t.Fatalf("missing effect #%d", tc.id)
		}
		if eff.GroupLabel != tc.group || eff.Name != tc.name {
			t.Fatalf("effect #%d mismatch: got (%q, %q), want (%q, %q)", tc.id, eff.GroupLabel, eff.Name, tc.group, tc.name)
		}
	}
	for _, id := range []int{1301, 1335, 1343, 1415, 1429} {
		eff, ok := g.EffectsByID[id]
		if !ok {
			t.Fatalf("missing effect #%d", id)
		}
		if strings.Contains(eff.EnglishName, "Unresolved") {
			t.Fatalf("effect #%d still has unresolved EnglishName %q", id, eff.EnglishName)
		}
	}
	surgeEnglishChecks := map[int]string{
		1285: "IMPALER RAMPAGE (+101% Spawn)",
		1354: "HEAVY ARMOR SURGE (+101% Spawn)",
		1356: "HULK SURGE (+1000% Spawn)",
		1358: "DEVASTATOR SURGE (+1000% Spawn)",
	}
	for id, wantEn := range surgeEnglishChecks {
		eff, ok := g.EffectsByID[id]
		if !ok || eff.EnglishName != wantEn {
			t.Fatalf("effect #%d EnglishName=%q (ok=%v), want %q", id, eff.EnglishName, ok, wantEn)
		}
	}
}

func TestSyntheticStratagemCatalogCompleteness(t *testing.T) {
	syn := SyntheticStratagems()
	if len(syn) != 98 {
		t.Fatalf("expected 98 synthetic stratagems, got %d", len(syn))
	}
	seenEID := make(map[int]bool, len(syn))
	seenItem := make(map[uint32]bool, len(syn))
	seenMix := make(map[uint32]bool, len(syn))
	byItem := make(map[uint32]SyntheticStratagem, len(syn))
	for _, s := range syn {
		if s.EffectID < 9001 || s.ItemID == 0 || s.MixID == 0 {
			t.Fatalf("invalid synthetic stratagem row: %+v", s)
		}
		if seenEID[s.EffectID] || seenItem[s.ItemID] || seenMix[s.MixID] {
			t.Fatalf("duplicate id in synthetic stratagems: %+v", s)
		}
		seenEID[s.EffectID] = true
		seenItem[s.ItemID] = true
		seenMix[s.MixID] = true
		byItem[s.ItemID] = s
		if !IsSyntheticStratagemEffect(s.EffectID) {
			t.Fatalf("IsSyntheticStratagemEffect(%d) = false", s.EffectID)
		}
	}

	// Verify official Buzzard entries replaced synthetic #9003/#9005
	for _, oldID := range []int{9003, 9005} {
		if IsSyntheticStratagemEffect(oldID) {
			t.Fatalf("expected removed synthetic Buzzard #%d to be absent", oldID)
		}
	}

	// Verify remaining 3 completed synthetic Buzzard strikes with codes
	buzzards := map[uint32]string{
		1595311067: "↑←↓→←↓",
		4057060964: "↑←↓↓←→",
		4092289539: "↑←→→↑↓",
	}
	for iid, wantCode := range buzzards {
		s, ok := byItem[iid]
		if !ok {
			t.Fatalf("missing Buzzard stratagem itemId %d", iid)
		}
		if s.Code != wantCode || s.MixID != iid || s.Category != "buzzard" {
			t.Fatalf("unexpected Buzzard row %+v (want code=%q mixId=%d)", s, wantCode, iid)
		}
	}

	// Verify key live cat-10 stratagems retain their official mixIds
	cat10Checks := map[uint32]uint32{
		1238358532: 700547364,  // Eagle Airstrike
		2002187052: 2437239365, // Bastion Mk XVI
		1119259337: 1382081790, // DI-2 Shield Piercer
		2028427002: 2587822579, // BOM-30 Stone Burner
	}
	for iid, wantMix := range cat10Checks {
		s, ok := byItem[iid]
		if !ok {
			t.Fatalf("missing cat-10 stratagem itemId %d", iid)
		}
		if s.MixID != wantMix {
			t.Fatalf("stratagem %d mixId=%d, want official %d", iid, s.MixID, wantMix)
		}
	}

	// Verify native dl_bin finite use counts (and 0 for unlimited entries)
	finiteCount := 0
	for _, s := range syn {
		if s.Uses > 0 {
			finiteCount++
		}
	}
	if finiteCount != 25 {
		t.Fatalf("expected 25 finite-use synthetic stratagems, got %d", finiteCount)
	}
	usesChecks := map[uint32]uint32{
		// Buzzards (synthetic only; #1439/#1440 moved to official war_catalog.json)
		1595311067: 2,
		4057060964: 3,
		4092289539: 2,
		363224733:  1,
		1790243961: 3,
		3281702796: 2,
		// Extended Eagles
		929878807:  3,
		3001049275: 2,
		1238358532: 2,
		3656370131: 4,
		2808191861: 4,
		// Exosuits & 1-use specials
		563851843:  3,
		3086305673: 3,
		4177070437: 1,
		3193487269: 1,
		// Unlimited (0)
		1449420233: 0,
		2002187052: 0,
	}
	for iid, wantUses := range usesChecks {
		s, ok := byItem[iid]
		if !ok {
			t.Fatalf("missing stratagem itemId %d for uses check", iid)
		}
		if s.Uses != wantUses {
			t.Fatalf("stratagem %d (%s) uses=%d, want %d", iid, s.InternalName, s.Uses, wantUses)
		}
	}

	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	eff9001, ok := g.EffectsByID[9001]
	if !ok || !eff9001.Synthetic || eff9001.EffectType != 32 || eff9001.GroupLabel != "临时配发战备" {
		t.Fatalf("unexpected embedded #9001 effect: ok=%v %+v", ok, eff9001)
	}
	for id, want := range map[int]struct {
		mixID uint32
		code  string
	}{
		1439: {2257364273, "↑←↓↓↑↑"},
		1440: {1402882285, "↑←←→↓↓"},
	} {
		eff, ok := g.EffectsByID[id]
		if !ok || eff.Synthetic || eff.EffectType != 32 || eff.GroupLabel != "临时配发战备" || eff.StratagemCategory != "buzzard" || eff.MixID != want.mixID || eff.CallInCode != want.code {
			t.Fatalf("unexpected official Buzzard #%d effect: ok=%v %+v", id, ok, eff)
		}
	}
	if _, still9003 := g.EffectsByID[9003]; still9003 {
		t.Fatalf("expected #9003 removed from embedded catalog")
	}
	if _, still9005 := g.EffectsByID[9005]; still9005 {
		t.Fatalf("expected #9005 removed from embedded catalog")
	}
}

func TestPlanetMetadataAndLiveRegionMerge(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	if len(g.BiomeOptions) == 0 || len(g.HazardOptions) == 0 {
		t.Fatalf("expected non-empty BiomeOptions and HazardOptions, got biomes=%d hazards=%d", len(g.BiomeOptions), len(g.HazardOptions))
	}

	se := g.PlanetsByID[0]
	if se == nil || se.BiomeZH != "超级地球都市" {
		t.Fatalf("expected Super Earth biome 超级地球都市, got %+v", se)
	}
	if len(se.Regions) != 7 {
		t.Fatalf("expected 7 regions on Super Earth (#0), got %d", len(se.Regions))
	}
	var seNames []string
	for _, reg := range se.Regions {
		seNames = append(seNames, reg.ShortName())
	}
	if !slices.Contains(seNames, "鹰都") || !slices.Contains(seNames, "仰齐浜") {
		t.Fatalf("expected Super Earth regions to contain 鹰都 and 仰齐浜, got %v", seNames)
	}

	klen := g.PlanetsByID[1]
	if klen == nil || klen.BiomeZH != "沙漠沙丘" {
		t.Fatalf("expected planet #1 biome 沙漠沙丘, got %+v", klen)
	}
	for _, want := range []string{"极寒", "酷热", "沙尘暴"} {
		if !slices.Contains(klen.HazardsZH, want) {
			t.Fatalf("expected planet #1 hazards to contain %q, got %v", want, klen.HazardsZH)
		}
	}

	cyb := g.PlanetsByID[260]
	if cyb == nil || len(cyb.Regions) != 8 {
		t.Fatalf("expected 8 regions on Cyberstan (#260), got %+v", cyb)
	}
	if cyb.Regions[0].ShortName() != "超越巨型工厂" {
		t.Fatalf("expected Cyberstan region 0 to be 超越巨型工厂, got %q", cyb.Regions[0].ShortName())
	}

	st := []byte(`{
		"warId": 801,
		"time": 88000000,
		"planetStatus": [{"index": 0, "owner": 1, "health": 1000000, "players": 500, "position": {"x": 0, "y": 0}}],
		"planetActiveEffects": [],
		"planetRegions": [
			{"planetIndex": 0, "regionIndex": 6, "owner": 4, "health": 300000, "regerPerSecond": 0.5, "availabilityFactor": 1.0, "isAvailable": true, "players": 4321}
		]
	}`)
	if err := g.ApplyStatusBytes(st, "region-test"); err != nil {
		t.Fatalf("ApplyStatusBytes failed: %v", err)
	}
	eq := g.PlanetsByID[0].Regions[6]
	if !eq.HasLiveStatus || !eq.IsAvailable || eq.Owner != 4 || eq.Players != 4321 || math.Abs(eq.LiberationPct()-50.0) > 0.1 {
		t.Fatalf("unexpected merged live region status for Equality-on-Sea: %+v", eq)
	}
}

func TestLoadArmoryCatalog(t *testing.T) {
	cat := LoadArmory()
	if cat.PrimaryCount != 60 {
		t.Fatalf("expected PrimaryCount=60, got %d", cat.PrimaryCount)
	}
	if cat.SecondaryCount != 29 {
		t.Fatalf("expected SecondaryCount=29, got %d", cat.SecondaryCount)
	}
	if cat.ThrowableCount != 28 {
		t.Fatalf("expected ThrowableCount=28, got %d", cat.ThrowableCount)
	}
	if len(cat.UnlockableWeapons) != 117 {
		t.Fatalf("expected 117 unlockable weapons, got %d", len(cat.UnlockableWeapons))
	}
	wantPreview := []uint32{0x324A1CE2, 0x5F1683DB, 0x90C07F12, 0xF1D1D664, 0xF3EB6203}
	if !slices.Equal(cat.PreviewStratagemIDs, wantPreview) {
		t.Fatalf("expected PreviewStratagemIDs=%v, got %v", wantPreview, cat.PreviewStratagemIDs)
	}
	if len(cat.ProgressionItemIDs[3]) <= 400 {
		t.Fatalf("expected >400 armor/helmet/cape items (cat 3), got %d", len(cat.ProgressionItemIDs[3]))
	}
	if len(cat.ProgressionItemIDs[5]) < 30 {
		t.Fatalf("expected >=30 boosters (cat 5), got %d", len(cat.ProgressionItemIDs[5]))
	}
	if len(cat.ProgressionItemIDs[11]) < 100 {
		t.Fatalf("expected >=100 stratagem licenses (cat 11), got %d", len(cat.ProgressionItemIDs[11]))
	}
	if len(cat.AttachmentUnlockIDs) <= 30 {
		t.Fatalf("expected >30 weapons with attachment licenses, got %d", len(cat.AttachmentUnlockIDs))
	}
	// Verify display name formatting avoids duplicate model code prefix
	lib, ok := cat.WeaponsByID[2852344585]
	if !ok || lib.DisplayName() != "AR-23 解放者" {
		t.Fatalf("unexpected Liberator entry: ok=%v name=%q", ok, lib.DisplayName())
	}
	// Verify 01.008.000 warbond weapons are present with expected display labels
	for _, tc := range []struct {
		id   uint32
		kind string
		want string
	}{
		{2750498425, "primary", "CE-96 激光枪"},
		{1700410233, "secondary", "CQC-63 晶刃匕"},
		{1892237916, "throwable", "BE-3 蜂巢"},
	} {
		w, exists := cat.WeaponsByID[tc.id]
		if !exists || w.Kind != tc.kind || w.DisplayName() != tc.want {
			t.Fatalf("unexpected weapon %d: exists=%v kind=%q name=%q (want kind=%q name=%q)",
				tc.id, exists, w.Kind, w.DisplayName(), tc.kind, tc.want)
		}
	}
}

func TestApplyEffectsBytesResolvesFutureLiveStratagemsByMixID(t *testing.T) {
	g, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	baseCount := len(g.Effects)

	payload := []byte(`[
		{"id": 1498, "effectType": 32, "valueTypes": [4, 1], "values": [1427614189, 3]},
		{"id": 1499, "effectType": 32, "valueTypes": [4, 1], "values": [700547364, 2]},
		{"id": 1500, "effectType": 99, "valueTypes": [1, 0], "values": [1, 0]}
	]`)
	if err := g.ApplyEffectsBytes(payload); err != nil {
		t.Fatalf("ApplyEffectsBytes failed: %v", err)
	}

	eff1498, ok1498 := g.EffectsByID[1498]
	if !ok1498 || eff1498.GroupLabel != "临时配发战备" || eff1498.Synthetic || !strings.Contains(eff1498.Name, "凝固汽油弹空袭") {
		t.Fatalf("unexpected resolved #1498: ok=%v %+v", ok1498, eff1498)
	}
	eff1499, ok1499 := g.EffectsByID[1499]
	if !ok1499 || eff1499.GroupLabel != "临时配发战备" || eff1499.Synthetic || !strings.Contains(eff1499.Name, "“飞鹰”空袭") {
		t.Fatalf("unexpected resolved #1499: ok=%v %+v", ok1499, eff1499)
	}
	if _, ok1500 := g.EffectsByID[1500]; ok1500 {
		t.Fatalf("expected non-stratagem unknown effect #1500 to stay unregistered")
	}
	if len(g.Effects) != baseCount+2 {
		t.Fatalf("expected %d effects after resolving 2 new live stratagems, got %d", baseCount+2, len(g.Effects))
	}

	// Re-applying the same payload must be idempotent.
	if err := g.ApplyEffectsBytes(payload); err != nil {
		t.Fatalf("second ApplyEffectsBytes failed: %v", err)
	}
	if len(g.Effects) != baseCount+2 {
		t.Fatalf("expected idempotent effect count %d, got %d", baseCount+2, len(g.Effects))
	}
}
