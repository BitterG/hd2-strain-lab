package uiapp

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
	"hd2-strain-lab/internal/version"
)

func TestUIViewSelectPlanetAndDispatch(t *testing.T) {
	t.Setenv("HD2_MY_CPV_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)
	if !tt.HasText("HD2 Strain Lab · 星球变种工坊") {
		t.Fatalf("expected header title, got texts: %v", tt.Texts())
	}

	// Click planet #1 (克伦达斯II) in the left planet navigator
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("click planet #1 failed: %v", err)
	}
	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 1 {
		t.Fatalf("expected selected planet 1, got %v", app.selectedIDs)
	}

	// Toggle an effect in the effect picker
	if len(app.galaxy.Effects) == 0 {
		t.Fatalf("expected non-empty effect catalog")
	}
	firstEff := app.galaxy.Effects[0]
	if err := tt.Click(firstEff.Name); err != nil {
		t.Fatalf("click effect %q failed: %v", firstEff.Name, err)
	}
	if len(app.draft.Effects) != 1 || app.draft.Effects[0] != firstEff.ID {
		t.Fatalf("expected draft effect %d, got %v", firstEff.ID, app.draft.Effects)
	}

	// Dispatch config
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("click dispatch failed: %v", err)
	}
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 1 {
		t.Fatalf("expected saved target for planet 1, got %+v", app.plan.Targets)
	}

	// Switch to Proxy tab and start/stop proxy
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("启动代理服务"); err != nil {
		t.Fatalf("start proxy failed: %v", err)
	}
	if !app.proxySrv.Stats().Running {
		t.Fatalf("expected proxy server running")
	}
	if err := tt.Click("停止代理"); err != nil {
		t.Fatalf("stop proxy failed: %v", err)
	}
	if app.proxySrv.Stats().Running {
		t.Fatalf("expected proxy server stopped")
	}
}

func TestUIViewStarMapInteraction(t *testing.T) {
	t.Setenv("HD2_MY_CPV_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// Verify Super Earth (0) and Crimsica (78) projected coordinates are populated
	xy0, ok0 := app.starMap.screenXY[0]
	xy78, ok78 := app.starMap.screenXY[78]
	if !ok0 || !ok78 {
		t.Fatalf("expected projected planet coordinates for 0 and 78")
	}

	// Click directly on Super Earth on the star map canvas
	tt.ClickAt(xy0[0], xy0[1])
	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 0 {
		t.Fatalf("expected clicking map at (%.1f,%.1f) to select planet 0, got %v", xy0[0], xy0[1], app.selectedIDs)
	}

	// Toggle 2D flat mode via map toolbar button
	if err := tt.Click("2.5D 倾角"); err != nil {
		t.Fatalf("toggle 2D mode failed: %v", err)
	}
	if app.starMap.Tilt3D {
		t.Fatalf("expected Tilt3D=false after toggle")
	}

	// Verify mouse wheel zooms the star map
	prevZoom := app.starMap.Zoom
	tt.Wheel(xy78[0], xy78[1], 0, -120)
	if app.starMap.Zoom <= prevZoom {
		t.Fatalf("expected zoom to increase on wheel up, prev=%.2f now=%.2f", prevZoom, app.starMap.Zoom)
	}
}

func TestStarMapPerspectiveBottomLargerThanTop(t *testing.T) {
	m := NewStarMapState()
	m.Tilt3D = true
	r := ui.Rect{X: 0, Y: 0, W: 800, H: 700}

	// Bottom (y = -0.5) must be larger than Top (y = +0.5)
	bx1, _, dsBot := m.project(-0.3, -0.5, r)
	bx2, _, _ := m.project(0.3, -0.5, r)
	tx1, _, dsTop := m.project(-0.3, 0.5, r)
	tx2, _, _ := m.project(0.3, 0.5, r)

	if dsBot <= dsTop {
		t.Fatalf("expected bottom depthScale (%.4f) > top depthScale (%.4f)", dsBot, dsTop)
	}
	if (bx2 - bx1) <= (tx2 - tx1) {
		t.Fatalf("expected bottom width (%.2f) > top width (%.2f)", bx2-bx1, tx2-tx1)
	}

	// Round-trip project -> unproject
	sx, sy, _ := m.project(0.35, -0.42, r)
	wx, wy := m.unproject(sx, sy, r)
	if math.Abs(wx-0.35) > 1e-4 || math.Abs(wy-(-0.42)) > 1e-4 {
		t.Fatalf("unproject mismatch: got (%.5f, %.5f), want (0.35, -0.42)", wx, wy)
	}
}

func TestUIViewTuringNativeAndCustomEffects(t *testing.T) {
	t.Setenv("HD2_MY_CPV_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// Click Turing (#126) directly on the star map canvas
	xy126, ok126 := app.starMap.screenXY[126]
	if !ok126 {
		t.Fatalf("expected projected coordinates for Turing (#126)")
	}
	tt.ClickAt(xy126[0], xy126[1])

	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 126 {
		t.Fatalf("expected planet 126 selected, got %v", app.selectedIDs)
	}

	// Should display Turing's native effects (3 planet-local + 2 active galaxy-wide in status_sample.json)
	if !tt.HasText("原版自带效果 (5)") {
		t.Fatalf("expected Turing native effects count 5 in UI, texts: %v", tt.Texts())
	}

	// Cancel all native effects
	if err := tt.Click("全部取消"); err != nil {
		t.Fatalf("click cancel all native failed: %v", err)
	}
	if len(app.draft.DisabledNativeEffects) != 5 {
		t.Fatalf("expected 5 disabled native effects, got %v", app.draft.DisabledNativeEffects)
	}

	// Add a custom effect and verify it appears in "已添加自定义效果 (1)"
	firstEff := app.galaxy.Effects[0]
	if err := tt.Click(firstEff.Name); err != nil {
		t.Fatalf("click effect failed: %v", err)
	}
	if !tt.HasText("已添加自定义效果 (1)") {
		t.Fatalf("expected added custom effects count 1")
	}

	// Dispatch and verify saved plan
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	if len(app.plan.Targets) != 1 || len(app.plan.Targets[0].DisabledNativeEffects) != 5 || len(app.plan.Targets[0].Effects) != 1 {
		t.Fatalf("unexpected saved target for Turing: %+v", app.plan.Targets)
	}
}

func TestUIViewDeleteConfiguredTargetsNoPanic(t *testing.T) {
	t.Setenv("HD2_MY_CPV_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// Configure two planets (#1 and #126)
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("click planet #1 failed: %v", err)
	}
	firstEff := app.galaxy.Effects[0]
	if err := tt.Click(firstEff.Name); err != nil {
		t.Fatalf("click effect failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("save planet #1 failed: %v", err)
	}

	xy126, ok126 := app.starMap.screenXY[126]
	if !ok126 {
		t.Fatalf("expected projected coordinates for planet #126")
	}
	tt.ClickAt(xy126[0], xy126[1])
	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 126 {
		t.Fatalf("expected planet 126 selected, got %v", app.selectedIDs)
	}
	if err := tt.Click(firstEff.Name); err != nil {
		t.Fatalf("click effect for #126 failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("save planet #126 failed: %v", err)
	}
	if len(app.plan.Targets) != 2 {
		t.Fatalf("expected 2 configured targets, got %d", len(app.plan.Targets))
	}

	// Switch to configured targets list view and delete the first target (index 0 of 2), then the remaining target.
	if err := tt.Click("查看全部已配置"); err != nil {
		t.Fatalf("click view all configured failed: %v", err)
	}
	if !tt.HasText("已配置星球方案 (2)") {
		t.Fatalf("expected configured targets panel (2)")
	}
	if err := tt.Click("删"); err != nil {
		t.Fatalf("click delete first target failed: %v", err)
	}
	if len(app.plan.Targets) != 1 {
		t.Fatalf("expected 1 target left after first delete, got %d", len(app.plan.Targets))
	}
	if err := tt.Click("删"); err != nil {
		t.Fatalf("click delete last target failed: %v", err)
	}
	if len(app.plan.Targets) != 0 {
		t.Fatalf("expected 0 targets left after deleting last, got %d", len(app.plan.Targets))
	}
}

func TestUIViewCopyPlanetEffectsToAnotherPlanet(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// Select Turing (#126) which has native effects in offline snapshot
	xy126, ok126 := app.starMap.screenXY[126]
	if !ok126 {
		t.Fatalf("expected projected coordinates for Turing (#126)")
	}
	tt.ClickAt(xy126[0], xy126[1])
	native := app.selectedNativeEffects()
	if len(native) < 2 {
		t.Fatalf("expected >= 2 native effects on Turing, got %v", native)
	}

	// Cancel the first native effect and add one custom effect
	app.toggleDisableNativeEffect(native[0])
	firstEff := app.galaxy.Effects[0]
	if err := tt.Click(firstEff.Name); err != nil {
		t.Fatalf("click custom effect failed: %v", err)
	}
	destNative := app.galaxy.PlanetsByID[1].ActiveEffects
	expectedCount := 1 // firstEff
	for _, eid := range native[1:] {
		if !slices.Contains(destNative, eid) {
			expectedCount++
		}
	}

	// Click "拷贝效果到..." then select destination planet #1 (克伦达斯II)
	if err := tt.Click("拷贝效果到..."); err != nil {
		t.Fatalf("click copy effects button failed: %v", err)
	}
	if !app.starMap.PickingCopyTarget {
		t.Fatalf("expected PickingCopyTarget true")
	}
	if !tt.HasText("请点击目标星球") {
		t.Fatalf("expected copy banner on star map")
	}

	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("click destination planet #1 failed: %v", err)
	}
	if app.starMap.PickingCopyTarget {
		t.Fatalf("expected PickingCopyTarget cleared after selecting destination")
	}
	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 1 {
		t.Fatalf("expected selection moved to destination planet 1, got %v", app.selectedIDs)
	}
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 1 {
		t.Fatalf("expected dispatched target for planet 1, got %+v", app.plan.Targets)
	}
	if got := len(app.plan.Targets[0].Effects); got != expectedCount {
		t.Fatalf("expected %d copied effects on planet 1, got %v", expectedCount, app.plan.Targets[0].Effects)
	}
}

func TestUIViewFontScaleSettingAndPersistence(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)
	if math.Abs(app.settings.FontScale-1.0) > 1e-6 || app.theme.FontSize != 13 {
		t.Fatalf("expected default font scale 1.0 (13pt), got scale=%v size=%v", app.settings.FontScale, app.theme.FontSize)
	}

	// Step up via header A+ button
	if err := tt.Click("A+"); err != nil {
		t.Fatalf("click header A+ failed: %v", err)
	}
	if math.Abs(app.settings.FontScale-1.05) > 1e-6 {
		t.Fatalf("expected font scale 1.05 after A+, got %v", app.settings.FontScale)
	}

	// Switch to proxy/settings tab and pick preset "特大 130%"
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("特大 130%"); err != nil {
		t.Fatalf("click preset 130%% failed: %v", err)
	}
	if math.Abs(app.settings.FontScale-1.30) > 1e-6 || app.theme.FontSize != 17 {
		t.Fatalf("expected font scale 1.30 (17pt), got scale=%v size=%v", app.settings.FontScale, app.theme.FontSize)
	}

	// Verify persistence on disk
	loaded, err := config.LoadSettings(prof)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if math.Abs(loaded.FontScale-1.30) > 1e-6 {
		t.Fatalf("expected persisted FontScale 1.30, got %v", loaded.FontScale)
	}

	// Step down via header A- then reset via percentage button
	if err := tt.Click("A-"); err != nil {
		t.Fatalf("click header A- failed: %v", err)
	}
	if math.Abs(app.settings.FontScale-1.25) > 1e-6 {
		t.Fatalf("expected font scale 1.25 after A-, got %v", app.settings.FontScale)
	}
	if err := tt.Click("125%"); err != nil {
		t.Fatalf("click reset percentage button failed: %v", err)
	}
	if math.Abs(app.settings.FontScale-1.0) > 1e-6 {
		t.Fatalf("expected font scale reset to 1.0, got %v", app.settings.FontScale)
	}
}

func TestUIViewCyberstanAutoRegionSetup(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// Select Cyberstan (#260) on the star map
	xy260, ok260 := app.starMap.screenXY[260]
	if !ok260 {
		t.Fatalf("expected projected coordinates for Cyberstan (#260)")
	}
	tt.ClickAt(xy260[0], xy260[1])
	if len(app.selectedIDs) != 1 || app.selectedIDs[0] != 260 {
		t.Fatalf("expected Cyberstan (#260) selected, got %v", app.selectedIDs)
	}
	if !app.showCampaignCfg {
		t.Fatalf("expected campaign config panel auto-expanded for Cyberstan (#260)")
	}

	// Clicking "开启战役" on Cyberstan (#260) should automatically enable ForceOpen, OpenRegions, InitializeRegions and infer Race=3 (Automatons)
	if err := tt.Click("开启战役"); err != nil {
		t.Fatalf("click 开启战役 failed: %v", err)
	}
	if !app.draft.Campaign || !app.draft.ForceOpen || !app.draft.OpenRegions || !app.draft.InitializeRegions || app.draft.CampaignRace != 3 {
		t.Fatalf("expected auto-linked Cyberstan campaign flags (Campaign/ForceOpen/OpenRegions/InitializeRegions/Race=3), got %+v", app.draft)
	}

	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("click dispatch failed: %v", err)
	}
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 260 || !app.plan.Targets[0].InitializeRegions {
		t.Fatalf("expected saved Cyberstan target with InitializeRegions=true, got %+v", app.plan.Targets)
	}
}

func TestUIViewEditedPlanetEffectPickerRemainsVisible(t *testing.T) {
	cases := []struct {
		name      string
		w, h      int
		fontScale float64
		numEffs   int
		defense   bool
	}{
		{"standard_many_effects_defense", 1380, 860, 1.0, 12, true},
		{"1080p_125dpi_edited", 1280, 760, 1.0, 6, false},
		{"1080p_150dpi_min_window", 1080, 680, 1.0, 4, false},
		{"large_font_130pct", 1380, 860, 1.30, 6, false},
		{"1080p_150dpi_font_125pct", 1080, 680, 1.25, 5, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())
			app, err := NewApp()
			if err != nil {
				t.Fatalf("NewApp failed: %v", err)
			}
			defer app.stopProxy()
			app.setFontScale(tc.fontScale)

			var effs []int
			for i := 0; i < tc.numEffs && i < len(app.galaxy.Effects); i++ {
				effs = append(effs, app.galaxy.Effects[i].ID)
			}
			tgt := config.DefaultTarget(126) // Turing (#126) also has native effects
			tgt.Effects = effs
			tgt.Campaign = true
			tgt.ForceOpen = true
			if tc.defense {
				tgt.CampaignType = 4
				tgt.Owner = 1
				tgt.CampaignRace = 2
				tgt.DefenseSource = 1
			}
			app.plan.Targets = []config.PlanetTarget{tgt}

			tt := ui.NewTester(app.View, tc.w, tc.h)
			app.handleMapSelect(126, 0)
			tt.Frame()

			firstEff := app.galaxy.Effects[0]
			rEff, okEff := tt.Find(firstEff.Name)
			if !okEff || rEff.W <= 0 || rEff.H <= 0 {
				t.Fatalf("expected effect row %q visible in picker, got ok=%v rect=%+v", firstEff.Name, okEff, rEff)
			}
			rFooter, okFooter := tt.Find("查看全部已配置")
			if !okFooter {
				t.Fatalf("expected footer button visible")
			}
			if rEff.Y+rEff.H > float32(tc.h) {
				t.Fatalf("effect row (%+v) overflows window height (%d)", rEff, tc.h)
			}
			if rEff.X+rEff.W >= rFooter.X {
				t.Fatalf("expected effect row (%+v) in left sidebar before right footer (%+v)", rEff, rFooter)
			}
			// Verify clicking an effect row in the picker actually works
			if err := tt.Click(firstEff.Name); err != nil {
				t.Fatalf("clicking effect %q in picker failed: %v", firstEff.Name, err)
			}
			if len(app.draft.Effects) != tc.numEffs-1 {
				t.Fatalf("expected toggling effect to update draft effects to %d, got %d", tc.numEffs-1, len(app.draft.Effects))
			}
		})
	}

	// Verify selecting a variants-only configured planet auto-collapses campaign config
	t.Run("variants_only_target_collapses_campaign_cfg", func(t *testing.T) {
		t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())
		app, err := NewApp()
		if err != nil {
			t.Fatalf("NewApp failed: %v", err)
		}
		defer app.stopProxy()

		tgt := config.DefaultTarget(78)
		tgt.Effects = []int{app.galaxy.Effects[0].ID}
		app.plan.Targets = []config.PlanetTarget{tgt}

		_ = ui.NewTester(app.View, 1380, 860)
		app.handleMapSelect(1, 0) // unconfigured inactive planet -> expands
		if !app.showCampaignCfg {
			t.Fatalf("expected showCampaignCfg=true for unconfigured inactive planet")
		}
		app.handleMapSelect(78, 0) // configured variants-only planet -> collapses
		if app.showCampaignCfg {
			t.Fatalf("expected showCampaignCfg=false for variants-only configured planet")
		}
	})
}

func TestUIViewGlobalEffectDisplayAndCancel(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	liveStatus := []byte(`{
		"warId": 801,
		"time": 87746480,
		"planetStatus": [
			{"index": 0, "owner": 1, "health": 1000000, "players": 100, "position": {"x": 0, "y": 0}},
			{"index": 78, "owner": 2, "health": 500000, "players": 50, "position": {"x": 0.4, "y": 0.2}},
			{"index": 126, "owner": 1, "health": 1000000, "players": 20, "position": {"x": 0.3, "y": 0.3}}
		],
		"planetActiveEffects": [],
		"globalEvents": [
			{"eventId": 1501121, "effectIds": [1194], "planetIndices": [], "expireTime": 87885416}
		]
	}`)
	if err := app.galaxy.ApplyStatusBytes(liveStatus, "live"); err != nil {
		t.Fatalf("ApplyStatusBytes failed: %v", err)
	}

	tt := ui.NewTester(app.View, 1380, 860)

	// 1. Unselected view shows "官方全星系效果 (1)" and #1194
	if !tt.HasText("官方全星系效果 (1)") {
		t.Fatalf("expected global effects card header in unselected view, texts: %v", tt.Texts())
	}
	if !tt.HasText("临时配发：轨道凝固汽油弹火力网 #1194") {
		t.Fatalf("expected effect #1194 chip in global effects card, texts: %v", tt.Texts())
	}

	// Click to globally cancel #1194
	if err := tt.Click("临时配发：轨道凝固汽油弹火力网 #1194"); err != nil {
		t.Fatalf("click global effect #1194 failed: %v", err)
	}
	if !slices.Equal(app.plan.DisabledGlobalEffects, []int{1194}) {
		t.Fatalf("expected DisabledGlobalEffects [1194], got %v", app.plan.DisabledGlobalEffects)
	}

	// Verify persistence when configuring a planet via commitTargetMap
	app.handleMapSelect(78, 0)
	tt.Frame()
	if !tt.HasText("[已全局取消] [全星系] 临时配发：轨道凝固汽油弹火力网 #1194") {
		t.Fatalf("expected globally disabled badge on selected planet view, texts: %v", tt.Texts())
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	if !slices.Equal(app.plan.DisabledGlobalEffects, []int{1194}) {
		t.Fatalf("expected DisabledGlobalEffects [1194] preserved after commitTargetMap, got %v", app.plan.DisabledGlobalEffects)
	}

	loaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if !slices.Equal(loaded.DisabledGlobalEffects, []int{1194}) {
		t.Fatalf("expected persisted DisabledGlobalEffects [1194], got %v", loaded.DisabledGlobalEffects)
	}

	// Restore global effect via selected planet inspector button, then test per-planet cancel
	if err := tt.Click("恢复全局效果"); err != nil {
		t.Fatalf("click 恢复全局效果 failed: %v", err)
	}
	if len(app.plan.DisabledGlobalEffects) != 0 {
		t.Fatalf("expected DisabledGlobalEffects cleared, got %v", app.plan.DisabledGlobalEffects)
	}
	if !tt.HasText("[全星系] 临时配发：轨道凝固汽油弹火力网 #1194") {
		t.Fatalf("expected restored global effect chip on selected planet view, texts: %v", tt.Texts())
	}
	if err := tt.Click("[全星系] 临时配发：轨道凝固汽油弹火力网 #1194"); err != nil {
		t.Fatalf("click per-planet cancel failed: %v", err)
	}
	if !slices.Equal(app.draft.DisabledNativeEffects, []int{1194}) {
		t.Fatalf("expected per-planet DisabledNativeEffects [1194], got %v", app.draft.DisabledNativeEffects)
	}
}

func TestUIEffectFilterGroupsCoverAllCatalogGroups(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	for _, eff := range app.galaxy.Effects {
		if !slices.Contains(effectFilterGroups, eff.GroupLabel) {
			t.Fatalf("effect #%d (%q) groupLabel %q is not reachable in UI effectFilterGroups", eff.ID, eff.Name, eff.GroupLabel)
		}
	}
}

func TestUIViewCollapsiblePlanetNavAndLeftEffectPicker(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1280, 760)
	if !app.showPlanetNav {
		t.Fatalf("expected showPlanetNav=true initially")
	}
	if !tt.HasText("SUPER EARTH") || !tt.HasText("克伦达斯II") || !tt.HasText("星系效果与变种（请先选中星球）") {
		t.Fatalf("expected planet nav and left effect picker visible initially, texts=%v", tt.Texts())
	}

	// Select planet #1 so draft editing is active
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("click planet #1 failed: %v", err)
	}
	firstEff := app.galaxy.Effects[0]
	rExpanded, okExp := tt.Find(firstEff.Name)
	if !okExp {
		t.Fatalf("expected effect row %q visible when nav expanded", firstEff.Name)
	}

	// Collapse planet nav -> planet list hidden, effect picker expands upward
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起 failed: %v", err)
	}
	if app.showPlanetNav {
		t.Fatalf("expected showPlanetNav=false after 收起")
	}
	if tt.HasText("SUPER EARTH") || !tt.HasText("▶ 星球导航") {
		t.Fatalf("expected planet list hidden when collapsed")
	}
	rCollapsed, okCol := tt.Find(firstEff.Name)
	if !okCol {
		t.Fatalf("expected effect row %q visible when nav collapsed", firstEff.Name)
	}
	if rCollapsed.Y >= rExpanded.Y {
		t.Fatalf("expected effect picker to expand upward after collapsing nav: collapsedY=%.1f expandedY=%.1f", rCollapsed.Y, rExpanded.Y)
	}

	// Expand planet nav again
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("click 展开 failed: %v", err)
	}
	if !app.showPlanetNav || !tt.HasText("SUPER EARTH") || !tt.HasText("▼ 星球导航") {
		t.Fatalf("expected planet nav restored after 展开")
	}

	// Verify dedicated 兵种激增 chip vs 敌情与变种 chip
	if err := tt.Click("兵种激增"); err != nil {
		t.Fatalf("click 兵种激增 failed: %v", err)
	}
	if !tt.HasText("移动工厂激增 (+50% 生成)") {
		t.Fatalf("expected surge effect in 兵种激增 group")
	}
	if err := tt.Click("敌情与变种"); err != nil {
		t.Fatalf("click 敌情与变种 failed: %v", err)
	}
	if !tt.HasText("掠食变种") {
		t.Fatalf("expected strain effect in 敌情与变种 group")
	}
	if tt.HasText("移动工厂激增 (+50% 生成)") {
		t.Fatalf("did not expect surge effect in 敌情与变种 group")
	}
}

func TestUIViewSidebarDragResizeAndPersistence(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)
	left0 := app.leftSidebarW
	right0 := app.rightSidebarW

	// Drag left resize handle right by 80px
	lx := left0 + 3
	tt.Press(lx, 400)
	tt.Move(lx+20, 400)
	tt.Move(lx+50, 400)
	tt.Move(lx+80, 400)
	tt.Release(lx+80, 400)

	if app.leftSidebarW <= left0+40 {
		t.Fatalf("expected leftSidebarW to grow after dragging right: before=%.1f after=%.1f", left0, app.leftSidebarW)
	}

	// Drag right resize handle left by 60px
	rx := float32(1380) - right0 - 3
	tt.Press(rx, 400)
	tt.Move(rx-20, 400)
	tt.Move(rx-40, 400)
	tt.Move(rx-60, 400)
	tt.Release(rx-60, 400)

	if app.rightSidebarW <= right0+30 {
		t.Fatalf("expected rightSidebarW to grow after dragging left: before=%.1f after=%.1f", right0, app.rightSidebarW)
	}

	loaded, err := config.LoadSettings(prof)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if loaded.LeftSidebarWidth != float64(app.leftSidebarW) || loaded.RightSidebarWidth != float64(app.rightSidebarW) {
		t.Fatalf("expected persisted widths (%v, %v), got (%v, %v)", app.leftSidebarW, app.rightSidebarW, loaded.LeftSidebarWidth, loaded.RightSidebarWidth)
	}

	// Reset via proxy settings button
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("重置界面布局"); err != nil {
		t.Fatalf("click 重置界面布局 failed: %v", err)
	}
	if app.leftSidebarW != float32(config.DefaultLeftSidebarWidth) || app.rightSidebarW != float32(config.DefaultRightSidebarWidth) {
		t.Fatalf("expected widths reset to defaults, got left=%.1f right=%.1f", app.leftSidebarW, app.rightSidebarW)
	}
}

func TestUIViewDragPanelBetweenLeftAndRightSidebars(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	rStart, ok := tt.Find("⋮⋮ 星系效果与变种（请先选中星球）")
	if !ok {
		t.Fatalf("expected effect picker header visible, texts=%v", tt.Texts())
	}
	if app.panelSide(PanelEffectPicker) != DockLeft || rStart.X >= 400 {
		t.Fatalf("expected effect picker initially on left side, side=%s rect=%+v", app.panelSide(PanelEffectPicker), rStart)
	}

	// Drag effect picker header from left sidebar to right sidebar
	sx := rStart.X + rStart.W/2
	sy := rStart.Y + rStart.H/2
	tt.Press(sx, sy)
	tt.Move(sx+30, sy)
	tt.Move(700, 300)
	tt.Move(1200, 300)
	tt.Release(1200, 300)

	if app.panelSide(PanelEffectPicker) != DockRight {
		t.Fatalf("expected effect picker docked to right side after drag, got %s", app.panelSide(PanelEffectPicker))
	}
	rRight, okR := tt.Find("⋮⋮ 星系效果与变种（请先选中星球）")
	if !okR || rRight.X <= 700 {
		t.Fatalf("expected effect picker header rendered on right side (>700), got ok=%v rect=%+v", okR, rRight)
	}

	loaded, err := config.LoadSettings(prof)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if loaded.PanelSides["effect_picker"] != "right" {
		t.Fatalf("expected persisted PanelSides[effect_picker]=right, got %v", loaded.PanelSides)
	}

	// Drag effect picker header back from right sidebar to left sidebar
	rx := rRight.X + rRight.W/2
	ry := rRight.Y + rRight.H/2
	tt.Press(rx, ry)
	tt.Move(rx-30, ry)
	tt.Move(700, 300)
	tt.Move(150, 300)
	tt.Release(150, 300)

	if app.panelSide(PanelEffectPicker) != DockLeft {
		t.Fatalf("expected effect picker docked back to left side, got %s", app.panelSide(PanelEffectPicker))
	}
	rLeft, okL := tt.Find("⋮⋮ 星系效果与变种（请先选中星球）")
	if !okL || rLeft.X >= 400 {
		t.Fatalf("expected effect picker header back on left side (<400), got ok=%v rect=%+v", okL, rLeft)
	}
}

func TestUIViewCustomEffectValueOverrideAndPersistence(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	// Seed live values for #1191 (0%)
	if err := app.galaxy.ApplyEffectsBytes([]byte(`[{"id":1191,"effectType":72,"valueTypes":[13,2],"values":[769209189,0]}]`)); err != nil {
		t.Fatalf("ApplyEffectsBytes failed: %v", err)
	}

	tt := ui.NewTester(app.View, 1380, 860)

	// Select planet #1 and add #1191 via "兵种激增" filter
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("click planet #1 failed: %v", err)
	}
	if err := tt.Click("兵种激增"); err != nil {
		t.Fatalf("click 兵种激增 failed: %v", err)
	}
	if err := tt.Click("穿刺虫激增 (+0% 生成)"); err != nil {
		t.Fatalf("click #1191 failed: %v", err)
	}

	if !tt.HasText("实验：自定义数值覆盖（重启游戏生效）") || !tt.HasText("原版 0%") {
		t.Fatalf("expected custom value override section and #1191 live default visible, texts=%v", tt.Texts())
	}

	// Step value via NumberInput "+" button (0 -> 25)
	if err := tt.Click("+"); err != nil {
		t.Fatalf("click NumberInput + failed: %v", err)
	}
	if got := app.plan.EffectValueOverrides[1191]; got != 25 {
		t.Fatalf("expected EffectValueOverrides[1191]=25 after +, got %d", got)
	}

	// Set override to 500 and save target via commitTargetMap ("保存并下发到代理")
	if err := app.setEffectValueOverride(1191, 500); err != nil {
		t.Fatalf("setEffectValueOverride failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已覆盖 500%") {
		t.Fatalf("expected override badge 500%% visible")
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("dispatch failed: %v", err)
	}
	if got := app.plan.EffectValueOverrides[1191]; got != 500 {
		t.Fatalf("expected EffectValueOverrides[1191]=500 preserved across commitTargetMap, got %d", got)
	}

	loaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if loaded.EffectValueOverrides[1191] != 500 {
		t.Fatalf("expected persisted EffectValueOverrides[1191]=500, got %+v", loaded.EffectValueOverrides)
	}

	// Click "恢复" to clear override
	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("click 恢复 failed: %v", err)
	}
	if len(app.plan.EffectValueOverrides) != 0 {
		t.Fatalf("expected EffectValueOverrides cleared, got %+v", app.plan.EffectValueOverrides)
	}
}

func TestUIHotReloadCommitsDirtyDraftAndPersistsAcrossRestart(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	if len(app.galaxy.Effects) < 2 {
		t.Fatalf("expected at least 2 catalog effects")
	}
	effA := app.galaxy.Effects[0]
	effB := app.galaxy.Effects[1]

	tt := ui.NewTester(app.View, 1380, 860)

	// 1. Select planet #1, add effA, save and dispatch.
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("select planet #1 failed: %v", err)
	}
	if err := tt.Click(effA.Name); err != nil {
		t.Fatalf("select effA failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("initial save failed: %v", err)
	}

	// 2. Modify draft to replace effA with effB without clicking "保存并下发到代理".
	if err := tt.Click(effA.Name); err != nil {
		t.Fatalf("uncheck effA failed: %v", err)
	}
	if err := tt.Click(effB.Name); err != nil {
		t.Fatalf("check effB failed: %v", err)
	}
	if !app.draftDirty() || !tt.HasText("未保存") {
		t.Fatalf("expected draftDirty=true and 未保存 indicator visible")
	}

	// 3. Switch to Proxy tab, start proxy, then modify again and click "热重载下发配置".
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("启动代理服务"); err != nil {
		t.Fatalf("start proxy failed: %v", err)
	}
	// Starting proxy should have auto-committed effB.
	if len(app.plan.Targets) != 1 || !slices.Equal(app.plan.Targets[0].Effects, []int{effB.ID}) {
		t.Fatalf("expected effB committed on startProxy, got %+v", app.plan.Targets)
	}

	// Switch back to variant tab, toggle effA back on (so both effB and effA), switch to proxy tab, and hot-reload.
	if err := tt.Click("星球变种配置"); err != nil {
		t.Fatalf("switch back to variant tab failed: %v", err)
	}
	if err := tt.Click(effA.Name); err != nil {
		t.Fatalf("check effA failed: %v", err)
	}
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("热重载下发配置"); err != nil {
		t.Fatalf("click 热重载下发配置 failed: %v", err)
	}
	if app.draftDirty() {
		t.Fatalf("expected draftDirty=false after hot-reload")
	}

	wantEffects := []int{effB.ID, effA.ID}
	if len(app.plan.Targets) != 1 || !slices.Equal(app.plan.Targets[0].Effects, wantEffects) {
		t.Fatalf("expected in-memory plan effects %v, got %+v", wantEffects, app.plan.Targets)
	}

	// Simulate app/PC restart by reloading war-targets.json from disk.
	reloaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if len(reloaded.Targets) != 1 || !slices.Equal(reloaded.Targets[0].Effects, wantEffects) {
		t.Fatalf("expected disk war-targets.json effects %v after restart, got %+v", wantEffects, reloaded.Targets)
	}
}

func TestUISwitchPlanetAndViewAllAutoSavesDirtyDraft(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	effA := app.galaxy.Effects[0]
	effB := app.galaxy.Effects[1]
	tt := ui.NewTester(app.View, 1380, 860)

	// Select planet #1 and modify draft without clicking save.
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("select planet #1 failed: %v", err)
	}
	if err := tt.Click(effA.Name); err != nil {
		t.Fatalf("select effA failed: %v", err)
	}

	// Switch to planet #78 (克里姆西卡) -> must auto-save planet #1's dirty draft.
	app.handleMapSelect(78, 0)
	tt.Frame()
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 1 || !slices.Equal(app.plan.Targets[0].Effects, []int{effA.ID}) {
		t.Fatalf("expected planet #1 auto-saved on planet switch, got %+v", app.plan.Targets)
	}

	// Edit planet #78 draft and click "查看全部已配置" -> must auto-save planet #78 too.
	if err := tt.Click(effB.Name); err != nil {
		t.Fatalf("select effB on planet #78 failed: %v", err)
	}
	if err := tt.Click("查看全部已配置"); err != nil {
		t.Fatalf("click 查看全部已配置 failed: %v", err)
	}
	if len(app.selectedIDs) != 0 {
		t.Fatalf("expected selectedIDs cleared, got %v", app.selectedIDs)
	}

	reloaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if len(reloaded.Targets) != 2 || reloaded.Targets[0].Planet != 1 || reloaded.Targets[1].Planet != 78 {
		t.Fatalf("expected both planets saved to disk, got %+v", reloaded.Targets)
	}
}

func TestUIViewFooterShowsGlobalOverridesWhenNoTargets(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	if err := app.setEffectValueOverride(1191, 400); err != nil {
		t.Fatalf("setEffectValueOverride failed: %v", err)
	}

	tt := ui.NewTester(app.View, 1380, 860)
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("select planet #1 failed: %v", err)
	}
	if !tt.HasText("查看全部已配置") {
		t.Fatalf("expected 查看全部已配置 visible when global overrides exist with 0 planet targets")
	}
	if err := tt.Click("查看全部已配置"); err != nil {
		t.Fatalf("click 查看全部已配置 failed: %v", err)
	}
	if !tt.HasText("实验：自定义数值覆盖 (1)") {
		t.Fatalf("expected overview global value overrides card visible")
	}
}

func TestUIHotReloadMultiSelectAndMapClearAutoSave(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	if len(app.galaxy.Effects) < 2 {
		t.Fatalf("expected at least 2 catalog effects")
	}
	effA := app.galaxy.Effects[0]
	effB := app.galaxy.Effects[1]

	tt := ui.NewTester(app.View, 1380, 860)

	// 1. Selecting an untouched unconfigured planet (#0) and clicking header "下发配置" must NOT create an empty target.
	app.handleMapSelect(0, 0)
	tt.Frame()
	if err := tt.Click("下发配置"); err != nil {
		t.Fatalf("click header dispatch failed: %v", err)
	}
	if len(app.plan.Targets) != 0 {
		t.Fatalf("expected 0 targets after dispatching untouched unconfigured planet, got %+v", app.plan.Targets)
	}

	// 2. Configure planet #1 with effA.
	app.handleMapSelect(1, 0)
	tt.Frame()
	if err := tt.Click(effA.Name); err != nil {
		t.Fatalf("select effA failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("save planet #1 failed: %v", err)
	}

	// 3. Ctrl+select unconfigured planet #78 (draft matches planet #1's base so draftDirty() is false,
	//    but selectionNeedsApply() must detect planet #78 differs) and hot-reload from Proxy tab.
	app.handleMapSelect(78, ui.Ctrl)
	tt.Frame()
	if len(app.selectedIDs) != 2 {
		t.Fatalf("expected 2 selected planets, got %v", app.selectedIDs)
	}
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if err := tt.Click("启动代理服务"); err != nil {
		t.Fatalf("start proxy failed: %v", err)
	}
	if !tt.HasText("待游戏拉取最新战况") {
		t.Fatalf("expected delivery status badge 待游戏拉取最新战况 while running before Status hit")
	}
	if !app.proxySrv.Stats().LastStatusAt.IsZero() {
		t.Fatalf("expected LastStatusAt to be zero before any Status hit, got %v", app.proxySrv.Stats().LastStatusAt)
	}
	if err := tt.Click("热重载下发配置"); err != nil {
		t.Fatalf("click 热重载下发配置 failed: %v", err)
	}
	tm := app.targetMap()
	if t1, ok1 := tm[1]; !ok1 || !slices.Equal(t1.Effects, []int{effA.ID}) {
		t.Fatalf("expected planet 1 target with [%d], got %+v (ok=%v)", effA.ID, t1, ok1)
	}
	if t78, ok78 := tm[78]; !ok78 || !slices.Equal(t78.Effects, []int{effA.ID}) {
		t.Fatalf("expected planet 78 target with [%d] after multi-select hot-reload, got %+v (ok=%v)", effA.ID, t78, ok78)
	}

	// 4. Select planet #126, toggle effB, then click map toolbar "清空(1)" -> must auto-save dirty draft.
	if err := tt.Click("星球变种配置"); err != nil {
		t.Fatalf("switch to variant tab failed: %v", err)
	}
	app.handleMapSelect(126, 0)
	tt.Frame()
	if err := tt.Click(effB.Name); err != nil {
		t.Fatalf("select effB on #126 failed: %v", err)
	}
	if !app.draftDirty() {
		t.Fatalf("expected draftDirty=true on planet #126")
	}
	if err := tt.Click("清空(1)"); err != nil {
		t.Fatalf("click map toolbar 清空(1) failed: %v", err)
	}
	if len(app.selectedIDs) != 0 || app.draftDirty() {
		t.Fatalf("expected selection cleared and draft clean after 清空(1), sel=%v dirty=%v", app.selectedIDs, app.draftDirty())
	}
	if t126, ok126 := app.targetMap()[126]; !ok126 || !slices.Equal(t126.Effects, []int{effB.ID}) {
		t.Fatalf("expected planet 126 auto-saved with [%d] on map clear, got %+v (ok=%v)", effB.ID, t126, ok126)
	}
}

func TestUIStatusPollFrequencySettingAndPersistence(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	if app.settings.StatusPollSeconds != config.DefaultStatusPollSeconds {
		t.Fatalf("expected default StatusPollSeconds=%d, got %d", config.DefaultStatusPollSeconds, app.settings.StatusPollSeconds)
	}

	tt := ui.NewTester(app.View, 1380, 1080)
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if !tt.HasText("战况拉取频率: 15秒（本地 5 分钟上游缓存）") {
		t.Fatalf("expected 15s polling header, texts: %v", tt.Texts())
	}

	if err := tt.Click("30秒"); err != nil {
		t.Fatalf("click 30秒 failed: %v", err)
	}
	if app.settings.StatusPollSeconds != 30 {
		t.Fatalf("expected StatusPollSeconds=30 after click, got %d", app.settings.StatusPollSeconds)
	}
	if !tt.HasText("战况拉取频率: 30秒（本地 5 分钟上游缓存）") {
		t.Fatalf("expected updated 30s polling header")
	}

	loaded, err := config.LoadSettings(prof)
	if err != nil || loaded.StatusPollSeconds != 30 {
		t.Fatalf("expected persisted StatusPollSeconds=30, got %+v err=%v", loaded, err)
	}

	app2, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp reload failed: %v", err)
	}
	defer app2.stopProxy()
	if app2.settings.StatusPollSeconds != 30 {
		t.Fatalf("expected reloaded app StatusPollSeconds=30, got %d", app2.settings.StatusPollSeconds)
	}

	if err := tt.Click("官方 300秒"); err != nil {
		t.Fatalf("click 官方 300秒 failed: %v", err)
	}
	if app.settings.StatusPollSeconds != 300 {
		t.Fatalf("expected StatusPollSeconds=300 after click, got %d", app.settings.StatusPollSeconds)
	}
	if !tt.HasText("战况拉取频率: 官方默认 300秒") {
		t.Fatalf("expected official 300s label")
	}
}

func TestUIBiomeHazardFilterAndRegionDisplay(t *testing.T) {
	t.Setenv("HD2_STRAIN_LAB_PROFILE", t.TempDir())

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	// 1. Search by Chinese city name ("仰齐浜") -> Super Earth (#0)
	app.planetQuery = "仰齐浜"
	res := app.filteredPlanets()
	if len(res) != 1 || res[0].ID != 0 {
		t.Fatalf("expected searching 仰齐浜 to match only planet #0, got %+v", res)
	}

	// 2. Search by weather ("暴风雪")
	app.planetQuery = "暴风雪"
	res = app.filteredPlanets()
	if len(res) == 0 {
		t.Fatalf("expected searching 暴风雪 to return planets")
	}
	for _, pl := range res {
		if !slices.Contains(pl.HazardsZH, "暴风雪") {
			t.Fatalf("planet #%d (%s) returned for 暴风雪 without matching hazard: %v", pl.ID, pl.DisplayName(), pl.HazardsZH)
		}
	}

	// 3. Filter by biome, hazard, "无特殊天气", and "有城市"
	app.planetQuery = ""
	app.planetBiomeFilter = "超级地球都市"
	res = app.filteredPlanets()
	if len(res) != 1 || res[0].ID != 0 {
		t.Fatalf("expected biome 超级地球都市 to match only planet #0, got %d planets", len(res))
	}

	app.planetBiomeFilter = "全部地貌"
	app.planetHazardFilter = "暴风雪"
	res = app.filteredPlanets()
	if len(res) == 0 {
		t.Fatalf("expected hazard 暴风雪 filter to match planets")
	}
	for _, pl := range res {
		if !slices.Contains(pl.HazardsZH, "暴风雪") {
			t.Fatalf("unexpected planet #%d under 暴风雪 filter: %v", pl.ID, pl.HazardsZH)
		}
	}

	app.planetHazardFilter = "无特殊天气"
	res = app.filteredPlanets()
	if len(res) == 0 {
		t.Fatalf("expected 无特殊天气 filter to match planets")
	}
	for _, pl := range res {
		if len(pl.HazardsZH) != 0 {
			t.Fatalf("unexpected planet #%d with hazards %v under 无特殊天气 filter", pl.ID, pl.HazardsZH)
		}
	}

	app.planetHazardFilter = "全部天气"
	app.planetFilter = 7 // 有城市
	res = app.filteredPlanets()
	if len(res) < 50 {
		t.Fatalf("expected 有城市 filter to return >= 50 planets, got %d", len(res))
	}
	for _, pl := range res {
		if len(pl.Regions) == 0 {
			t.Fatalf("planet #%d returned under 有城市 filter without regions", pl.ID)
		}
	}
	app.planetFilter = 0

	// 4. Select Super Earth (#0) and Cyberstan (#260) in UI and verify biome/hazard badges and translated city names render
	tt := ui.NewTester(app.View, 1380, 860)
	app.handleMapSelect(0, 0)
	tt.Frame()
	for _, want := range []string{"地貌: 超级地球都市", "城市与分区（7 处）", "鹰都 (EAGLEOPOLIS)", "仰齐浜 (EQUALITY-ON-SEA)"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Super Earth UI to contain %q, texts=%v", want, tt.Texts())
		}
	}

	app.handleMapSelect(260, 0)
	tt.Frame()
	for _, want := range []string{"地貌: 赛博斯坦巨型工厂", "城市与分区（8 处）", "超越巨型工厂 (TRANSCENDENCE)"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Cyberstan UI to contain %q, texts=%v", want, tt.Texts())
		}
	}
}

func TestUIExtendedTemporaryStratagemsAndGlobalDispatch(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 900)

	// 1. Filter to 临时配发战备 -> 秃鹫系列, select planet #1, pick Buzzard Pursuit Missile (#9001)
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("select planet #1 failed: %v", err)
	}
	if err := tt.Click("临时配发战备"); err != nil {
		t.Fatalf("click 临时配发战备 failed: %v", err)
	}
	if err := tt.Click("秃鹫系列"); err != nil {
		t.Fatalf("click 秃鹫系列 failed: %v", err)
	}
	if !tt.HasText("临时配发：“秃鹫”追踪导弹打击") {
		t.Fatalf("expected Buzzard Pursuit Missile visible in 秃鹫系列 filter, texts=%v", tt.Texts())
	}
	if err := tt.Click("临时配发：“秃鹫”追踪导弹打击"); err != nil {
		t.Fatalf("click Buzzard #9001 failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("save planet #1 failed: %v", err)
	}
	if len(app.plan.Targets) != 1 || !slices.Equal(app.plan.Targets[0].Effects, []int{9001}) {
		t.Fatalf("expected planet #1 effects [9001], got %+v", app.plan.Targets)
	}

	// 2. Switch to 全星系配发 mode and toggle official Buzzard Mini-Nuke (#1439) globally
	if err := tt.Click("全星系配发"); err != nil {
		t.Fatalf("click 全星系配发 scope failed: %v", err)
	}
	if !tt.HasText("#1439 · ↑←↓↓↑↑ · 临时配发战备 · Temporary stratagem: Buzzard Mini-Nuke Strike") {
		t.Fatalf("expected official Buzzard Mini-Nuke #1439 without [扩展] in 秃鹫系列, texts=%v", tt.Texts())
	}
	if !tt.HasText("#1440 · ↑←←→↓↓ · 临时配发战备 · Temporary stratagem: Buzzard Napalm Barrage") {
		t.Fatalf("expected official Buzzard Napalm #1440 without [扩展] in 秃鹫系列, texts=%v", tt.Texts())
	}
	if tt.HasText("#9003") || tt.HasText("#9005") {
		t.Fatalf("expected removed synthetic Buzzards #9003/#9005 absent, texts=%v", tt.Texts())
	}
	if err := tt.Click("临时配发：“秃鹫”迷你核打击"); err != nil {
		t.Fatalf("click Buzzard Mini-Nuke #1439 failed: %v", err)
	}
	if !slices.Equal(app.plan.GlobalEffects, []int{1439}) {
		t.Fatalf("expected plan.GlobalEffects [1439], got %v", app.plan.GlobalEffects)
	}
	if !tt.HasText("全星系配发效果 / 临时战备 (1)") {
		t.Fatalf("expected custom global effects card visible, texts=%v", tt.Texts())
	}

	loaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if !slices.Equal(loaded.GlobalEffects, []int{1439}) {
		t.Fatalf("expected persisted GlobalEffects [1439], got %+v", loaded)
	}
}

func TestUIVersionBadgeAndNonBlockingUpdatePopup(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 900)
	if !tt.HasText(version.Tag) {
		t.Fatalf("expected version badge %s in header, texts=%v", version.Tag, tt.Texts())
	}

	releaseURL := "https://github.com/BitterG/hd2-strain-lab/releases/tag/v99.0.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(version.ReleaseInfo{
			TagName: "v99.0.0",
			Name:    "HD2 Strain Lab v99.0.0",
			Body:    "- **新增功能 A**：测试摘要\n- 优化功能 B",
			HTMLURL: releaseURL,
		})
	}))
	defer srv.Close()

	// 1. Simulate startup update check finding v99.0.0
	app.checkUpdateSyncForTest(srv.URL, false)
	tt.Frame()
	if !app.showUpdatePopup {
		t.Fatalf("expected update popup open after finding newer release")
	}
	if !tt.HasText("发现新版本 v99.0.0") || !tt.HasText("⬆ 新版 v99.0.0") {
		t.Fatalf("expected update popup & header pill visible, texts=%v", tt.Texts())
	}

	// 2. While update popup is open, normal planet selection, effect toggle, and dispatch MUST remain unblocked
	if err := tt.Click("克伦达斯II"); err != nil {
		t.Fatalf("clicking planet while update popup open failed: %v", err)
	}
	effs := app.filteredEffects()
	if len(effs) == 0 {
		t.Fatalf("expected non-empty filtered effects")
	}
	if err := tt.Click(effs[0].Name); err != nil {
		t.Fatalf("toggling effect while update popup open failed: %v", err)
	}
	if err := tt.Click("保存并下发到代理"); err != nil {
		t.Fatalf("dispatching while update popup open failed: %v", err)
	}
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 1 || !slices.Contains(app.plan.Targets[0].Effects, effs[0].ID) {
		t.Fatalf("expected planet #1 saved with effect %d while popup open, got %+v", effs[0].ID, app.plan.Targets)
	}
	if !app.showUpdatePopup {
		t.Fatalf("expected non-blocking update popup to remain visible until explicitly dismissed")
	}

	// 3. "稍后" hides popup while keeping header update pill; clicking pill reopens popup
	if err := tt.Click("稍后"); err != nil {
		t.Fatalf("click 稍后 failed: %v", err)
	}
	if app.showUpdatePopup || tt.HasText("发现新版本 v99.0.0") {
		t.Fatalf("expected popup hidden after clicking 稍后")
	}
	if !tt.HasText("⬆ 新版 v99.0.0") {
		t.Fatalf("expected header update pill to remain visible after 稍后")
	}
	if err := tt.Click("⬆ 新版 v99.0.0"); err != nil {
		t.Fatalf("click header update pill failed: %v", err)
	}
	if !app.showUpdatePopup || !tt.HasText("发现新版本 v99.0.0") {
		t.Fatalf("expected popup reopened after clicking header update pill")
	}

	// 4. "前往下载" opens sanitized GitHub release URL and closes popup
	if err := tt.Click("前往下载"); err != nil {
		t.Fatalf("click 前往下载 failed: %v", err)
	}
	if !slices.Contains(tt.OpenedURLs(), releaseURL) {
		t.Fatalf("expected OpenedURLs to contain %q, got %v", releaseURL, tt.OpenedURLs())
	}
	if app.showUpdatePopup {
		t.Fatalf("expected popup closed after 前往下载")
	}

	// 5. Reopen and click "忽略此版" -> persists IgnoredUpdateTag and suppresses next startup check
	if err := tt.Click("⬆ 新版 v99.0.0"); err != nil {
		t.Fatalf("reopen popup failed: %v", err)
	}
	if err := tt.Click("忽略此版"); err != nil {
		t.Fatalf("click 忽略此版 failed: %v", err)
	}
	if app.showUpdatePopup {
		t.Fatalf("expected popup closed after 忽略此版")
	}
	loaded, err := config.LoadSettings(prof)
	if err != nil {
		t.Fatalf("LoadSettings failed: %v", err)
	}
	if loaded.IgnoredUpdateTag != "v99.0.0" {
		t.Fatalf("expected persisted IgnoredUpdateTag=v99.0.0, got %q", loaded.IgnoredUpdateTag)
	}

	// Startup check respects IgnoredUpdateTag
	app.checkUpdateSyncForTest(srv.URL, false)
	tt.Frame()
	if app.showUpdatePopup {
		t.Fatalf("expected startup check to stay suppressed for ignored tag v99.0.0")
	}
	// Manual check still reopens popup
	app.checkUpdateSyncForTest(srv.URL, true)
	tt.Frame()
	if !app.showUpdatePopup {
		t.Fatalf("expected manual check to reopen popup even for ignored tag")
	}
	if err := tt.Click("✕"); err != nil {
		t.Fatalf("click ✕ close button failed: %v", err)
	}
	if app.showUpdatePopup {
		t.Fatalf("expected popup closed after clicking ✕")
	}

	// 6. Proxy tab shows version info and manual check controls
	if err := tt.Click("代理下发与连接"); err != nil {
		t.Fatalf("switch to proxy tab failed: %v", err)
	}
	if !tt.HasText("软件版本: "+version.Tag+" · 发现新版 v99.0.0") || !tt.HasText("检查更新") || !tt.HasText("GitHub Releases") {
		t.Fatalf("expected version & update buttons in proxy tab, texts=%v", tt.Texts())
	}
}

func TestUIViewArmoryUnlockTab(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_MY_CPV_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	tt := ui.NewTester(app.View, 1380, 860)

	// 1. Switch to 装备解锁 tab
	if err := tt.Click("装备解锁"); err != nil {
		t.Fatalf("click 装备解锁 tab failed: %v", err)
	}
	if app.rightTab != 1 || !tt.HasText("本地军械库装备解锁") {
		t.Fatalf("expected rightTab=1 and armory panel visible, rightTab=%d texts=%v", app.rightTab, tt.Texts())
	}

	// 2. Click 一键全开六大类 -> enables all 6 core categories and persists to war-targets.json
	if err := tt.Click("一键全开六大类"); err != nil {
		t.Fatalf("click 一键全开六大类 failed: %v", err)
	}
	if !app.plan.Armory.Enabled ||
		!app.plan.Armory.UnlockPrimary ||
		!app.plan.Armory.UnlockSecondary ||
		!app.plan.Armory.UnlockThrowable ||
		!app.plan.Armory.UnlockStratagems ||
		!app.plan.Armory.UnlockArmor ||
		!app.plan.Armory.UnlockBoosters {
		t.Fatalf("expected all 6 core categories enabled, got %+v", app.plan.Armory)
	}
	if !tt.HasText("装备解锁已开") {
		t.Fatalf("expected header badge 装备解锁已开 when armory enabled")
	}

	// 3. Clear all, then toggle individual weapon row (AR-23 解放者)
	if err := tt.Click("清空并关闭"); err != nil {
		t.Fatalf("click 清空并关闭 failed: %v", err)
	}
	if app.plan.Armory.Enabled || app.plan.Armory.HasAnyUnlock() {
		t.Fatalf("expected armory cleared, got %+v", app.plan.Armory)
	}
	armCat := catalog.LoadArmory()
	if err := tt.Click(fmt.Sprintf("护甲 (全部护甲 / 头盔 / 披风，%d 项)", len(armCat.ProgressionItemIDs[3]))); err != nil {
		t.Fatalf("click armor checkbox failed: %v", err)
	}
	if err := tt.Click(fmt.Sprintf("强化 (全部强化增益，%d 项)", len(armCat.ProgressionItemIDs[5]))); err != nil {
		t.Fatalf("click boosters checkbox failed: %v", err)
	}
	if err := tt.Click("AR-23 解放者"); err != nil {
		t.Fatalf("click AR-23 解放者 failed: %v", err)
	}
	// Verify CE-96 激光枪 appears in the primary weapon selector list and can be toggled
	app.armoryQuery = "CE-96"
	if err := tt.Click("主武器"); err != nil {
		t.Fatalf("click 主武器 filter failed: %v", err)
	}
	if !tt.HasText("CE-96 激光枪") {
		t.Fatalf("expected CE-96 激光枪 visible in primary weapon selector, texts=%v", tt.Texts())
	}
	if err := tt.Click("CE-96 激光枪"); err != nil {
		t.Fatalf("click CE-96 激光枪 failed: %v", err)
	}
	if !app.plan.Armory.Enabled || !app.plan.Armory.UnlockArmor || !app.plan.Armory.UnlockBoosters ||
		!slices.Contains(app.plan.Armory.Items, uint32(2852344585)) ||
		!slices.Contains(app.plan.Armory.Items, uint32(2750498425)) {
		t.Fatalf("unexpected armory plan after individual toggles: %+v", app.plan.Armory)
	}

	// 4. Verify persistence to war-targets.json across reload
	reloaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if !reloaded.Armory.Enabled || !reloaded.Armory.UnlockArmor || !reloaded.Armory.UnlockBoosters ||
		!slices.Contains(reloaded.Armory.Items, uint32(2852344585)) ||
		!slices.Contains(reloaded.Armory.Items, uint32(2750498425)) {
		t.Fatalf("expected persisted armory config after reload, got %+v", reloaded.Armory)
	}

	// 5. Clicking top header proxy button navigates directly to 代理下发与连接 (tab 2)
	if err := tt.Click("● 代理未启动"); err != nil {
		t.Fatalf("click hdr-proxy button failed: %v", err)
	}
	if app.rightTab != 2 || !tt.HasText("代理服务与配置下发") {
		t.Fatalf("expected hdr-proxy button to open proxy tab (rightTab=2), got rightTab=%d", app.rightTab)
	}
}

func TestUIGlobalEffects1437And1438AndDynamicResolution(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_STRAIN_LAB_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	// Seed a future unbundled live type-32 effect (#1499) resolved via mixId 700547364 (Eagle Airstrike)
	if err := app.galaxy.ApplyEffectsBytes([]byte(`[{"id":1499,"effectType":32,"valueTypes":[4,1],"values":[700547364,2]}]`)); err != nil {
		t.Fatalf("ApplyEffectsBytes failed: %v", err)
	}
	liveStatus := []byte(`{
		"warId": 801,
		"time": 89397410,
		"planetStatus": [
			{"index": 0, "owner": 1, "health": 1000000, "players": 100, "position": {"x": 0, "y": 0}}
		],
		"planetActiveEffects": [],
		"globalEvents": [
			{"eventId": 1501138, "effectIds": [1437, 1438, 1499, 9999], "planetIndices": [], "expireTime": 89564107}
		]
	}`)
	if err := app.galaxy.ApplyStatusBytes(liveStatus, "live"); err != nil {
		t.Fatalf("ApplyStatusBytes failed: %v", err)
	}

	tt := ui.NewTester(app.View, 1380, 900)
	for _, want := range []string{
		"官方全星系效果 (4)",
		"临时配发：“飞鹰”凝固汽油弹空袭 #1437",
		"临时配发：AX/FLAM-75 “护卫犬”热狗 #1438",
		"临时配发：“飞鹰”空袭 #1499",
		"未解效果 #9999",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected global effect chip %q visible, texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("未解效果 #9999 #9999") {
		t.Fatalf("unexpected duplicated ID suffix in unresolved chip, texts=%v", tt.Texts())
	}

	if err := tt.Click("临时配发：“飞鹰”凝固汽油弹空袭 #1437"); err != nil {
		t.Fatalf("click global effect #1437 failed: %v", err)
	}
	if err := tt.Click("临时配发：AX/FLAM-75 “护卫犬”热狗 #1438"); err != nil {
		t.Fatalf("click global effect #1438 failed: %v", err)
	}
	if !slices.Equal(app.plan.DisabledGlobalEffects, []int{1437, 1438}) {
		t.Fatalf("expected DisabledGlobalEffects [1437 1438], got %v", app.plan.DisabledGlobalEffects)
	}
}

func TestUIViewTerrainTabAndSyncCode(t *testing.T) {
	prof := t.TempDir()
	t.Setenv("HD2_MY_CPV_PROFILE", prof)

	app, err := NewApp()
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	defer app.stopProxy()

	// Seed a variant target and armory option to prove importing a terrain sync code never clobbers them.
	seedPlan := app.plan.Clone()
	seedPlan.Targets = []config.PlanetTarget{{Planet: 9, Enabled: true, Effects: []int{1202}}}
	seedPlan.Armory = config.ArmoryPlan{Enabled: true, UnlockPrimary: true}
	if err := app.commitPlan(seedPlan); err != nil {
		t.Fatalf("seed commitPlan failed: %v", err)
	}

	tt := ui.NewTester(app.View, 1380, 900)

	// 1. Select swamp planet #9 (FORNSKOGUR II, PlanetLayoutId=0xCE7369C5 — same layout as PINE TAR)
	swamp := app.galaxy.PlanetsByID[9]
	if swamp == nil || swamp.PlanetLayoutID != 0xCE7369C5 {
		t.Fatalf("expected planet #9 with layout 0xCE7369C5, got %+v", swamp)
	}
	app.selectedIDs = []int{9}
	app.syncDraftFromSelection()

	// 2. Switch to 地形地貌 tab (rightTab=3)
	if err := tt.Click("地形地貌"); err != nil {
		t.Fatalf("click 地形地貌 tab failed: %v", err)
	}
	if app.rightTab != 3 || !tt.HasText("星球地形地貌替换（WarInfo）") {
		t.Fatalf("expected rightTab=3 and terrain panel visible, rightTab=%d texts=%v", app.rightTab, tt.Texts())
	}

	// 3. Default filter is 同布局兼容(推荐); search PINE TAR and click it
	app.terrainQuery = "PINE TAR"
	if err := tt.Click("同布局兼容(推荐)"); err != nil {
		t.Fatalf("click filter chip failed: %v", err)
	}
	if !tt.HasText("寒带针叶林 · PINE TAR") {
		t.Fatalf("expected PINE TAR visible under same-layout filter for planet #9, texts=%v", tt.Texts())
	}
	if err := tt.Click("寒带针叶林 · PINE TAR"); err != nil {
		t.Fatalf("click PINE TAR failed: %v", err)
	}
	if !app.plan.Terrain.Enabled || len(app.plan.Terrain.Overrides) != 1 || app.plan.Terrain.Overrides[0].SourceSettingsHash != 2994862260 {
		t.Fatalf("unexpected terrain plan after selecting PINE TAR: %+v", app.plan.Terrain)
	}
	if !tt.HasText("地形替换 ×1") {
		t.Fatalf("expected header badge 地形替换 ×1, texts=%v", tt.Texts())
	}

	// 4. Reload from disk and verify persistence
	reloaded, err := config.LoadPlan(prof)
	if err != nil {
		t.Fatalf("LoadPlan failed: %v", err)
	}
	if !reloaded.Terrain.Enabled || len(reloaded.Terrain.Overrides) != 1 || reloaded.Terrain.Overrides[0].SourceSettingsHash != 2994862260 {
		t.Fatalf("expected persisted terrain override after reload, got %+v", reloaded.Terrain)
	}

	// 5. Generate sync code, clear all terrain, import sync code, verify terrain restored & variants/armory untouched
	syncCode, err := config.EncodeTerrainSyncCode(app.plan.Terrain)
	if err != nil {
		t.Fatalf("EncodeTerrainSyncCode failed: %v", err)
	}
	if err := tt.Click("清空全部地形"); err != nil {
		t.Fatalf("click 清空全部地形 failed: %v", err)
	}
	if app.plan.Terrain.Enabled || len(app.plan.Terrain.Overrides) != 0 {
		t.Fatalf("expected terrain cleared, got %+v", app.plan.Terrain)
	}
	app.terrainSyncInput = syncCode
	if err := tt.Click("导入同步码"); err != nil {
		t.Fatalf("click 导入同步码 failed: %v", err)
	}
	if !app.plan.Terrain.Enabled || len(app.plan.Terrain.Overrides) != 1 || app.plan.Terrain.Overrides[0].SourceSettingsHash != 2994862260 {
		t.Fatalf("expected terrain restored via sync code, got %+v", app.plan.Terrain)
	}
	if len(app.plan.Targets) != 1 || app.plan.Targets[0].Planet != 9 || !app.plan.Armory.UnlockPrimary {
		t.Fatalf("expected importing terrain sync code to preserve Targets and Armory, got targets=%+v armory=%+v",
			app.plan.Targets, app.plan.Armory)
	}
}



