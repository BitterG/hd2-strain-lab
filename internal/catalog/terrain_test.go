package catalog

import (
	"encoding/json"
	"testing"

	"hd2-strain-lab/assets"
)

func TestTerrainCatalogIntegrityAndWarInfoAlignment(t *testing.T) {
	cat := LoadTerrain()
	if cat.Build != 27243501 {
		t.Fatalf("expected build 27243501, got %d", cat.Build)
	}
	if len(cat.Ordered) != 438 {
		t.Fatalf("expected 438 terrain entries, got %d", len(cat.Ordered))
	}
	seen := make(map[uint32]bool, len(cat.Ordered))
	templates := 0
	unused := 0
	for _, e := range cat.Ordered {
		if e.SettingsHash == 0 || seen[e.SettingsHash] {
			t.Fatalf("invalid or duplicate settingsHash: %d (%s)", e.SettingsHash, e.InternalName)
		}
		seen[e.SettingsHash] = true
		if e.IsTemplate {
			templates++
			assess := EvaluateTerrainSwap(nil, e, nil)
			if assess.Risk != TerrainRiskBlocked {
				t.Fatalf("expected template row %s (%d) to be blocked, got risk=%v", e.InternalName, e.SettingsHash, assess.Risk)
			}
		} else if !e.InOfficialWarInfo {
			unused++
		}
		if e.BiomeHash == 0 {
			t.Fatalf("missing biomeHash for %s (%d)", e.InternalName, e.SettingsHash)
		}
	}
	if templates != 32 {
		t.Fatalf("expected 32 template rows, got %d", templates)
	}
	if unused != 133 {
		t.Fatalf("expected 133 unused non-template rows, got %d", unused)
	}

	var wi struct {
		PlanetInfos []struct {
			Index           int    `json:"index"`
			SettingsHash    uint32 `json:"settingsHash"`
			PlanetBiomeID32 uint32 `json:"planetBiomeId32"`
		} `json:"planetInfos"`
	}
	if err := json.Unmarshal(assets.WarInfoJSON, &wi); err != nil {
		t.Fatalf("unmarshal war_info.json failed: %v", err)
	}
	if len(wi.PlanetInfos) != 273 {
		t.Fatalf("expected 273 WarInfo planets, got %d", len(wi.PlanetInfos))
	}
	for _, pi := range wi.PlanetInfos {
		entry, ok := cat.ByHash(pi.SettingsHash)
		if !ok {
			t.Fatalf("planet #%d settingsHash %d missing from terrain catalog", pi.Index, pi.SettingsHash)
		}
		if entry.BiomeHash != pi.PlanetBiomeID32 {
			t.Fatalf("planet #%d (%s) biomeHash mismatch: catalog=%d warInfo=%d",
				pi.Index, entry.InternalName, entry.BiomeHash, pi.PlanetBiomeID32)
		}
	}
}

func TestTerrainSwapAssessmentSameAndCrossLayout(t *testing.T) {
	galaxy, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	cat := LoadTerrain()
	pineTar, ok := cat.ByHash(2994862260)
	if !ok {
		t.Fatalf("PINE TAR (2994862260) missing from terrain catalog")
	}
	if pineTar.PlanetLayoutID != 0xCE7369C5 {
		t.Fatalf("expected PINE TAR layout 0xCE7369C5, got 0x%08X", pineTar.PlanetLayoutID)
	}

	// Find a swamp planet without regions (same layout 0xCE7369C5)
	var sameLayoutNoReg *Planet
	var sameLayoutWithReg *Planet
	for _, p := range galaxy.Planets {
		if p.PlanetLayoutID == 0xCE7369C5 {
			if len(p.Regions) == 0 && sameLayoutNoReg == nil {
				sameLayoutNoReg = p
			}
			if len(p.Regions) > 0 && sameLayoutWithReg == nil {
				sameLayoutWithReg = p
			}
		}
	}
	if sameLayoutNoReg == nil {
		t.Fatalf("expected at least one 0xCE7369C5 planet without native regions")
	}
	safeAssess := EvaluateTerrainSwap(sameLayoutNoReg, pineTar, nil)
	if !safeAssess.SameLayout || safeAssess.Risk != TerrainRiskSafe {
		t.Fatalf("expected Safe same-layout swap for %s (#%d) -> PINE TAR, got %+v",
			sameLayoutNoReg.NameEN, sameLayoutNoReg.ID, safeAssess)
	}

	if sameLayoutWithReg != nil {
		cautionAssess := EvaluateTerrainSwap(sameLayoutWithReg, pineTar, nil)
		if !cautionAssess.SameLayout || !cautionAssess.TargetHasRegions || cautionAssess.Risk != TerrainRiskCaution {
			t.Fatalf("expected Caution swap for city planet %s (#%d) -> PINE TAR, got %+v",
				sameLayoutWithReg.NameEN, sameLayoutWithReg.ID, cautionAssess)
		}
	}

	// TRANDOR (#100) has moor_tundra (0xED22EEFE) != PINE TAR (0xCE7369C5)
	trandor := galaxy.PlanetsByID[100]
	if trandor == nil {
		t.Fatalf("expected TRANDOR (#100) in galaxy")
	}
	crossAssess := EvaluateTerrainSwap(trandor, pineTar, nil)
	if crossAssess.SameLayout || crossAssess.Risk != TerrainRiskHigh {
		t.Fatalf("expected High risk cross-layout swap for TRANDOR -> PINE TAR, got %+v", crossAssess)
	}

	// RecommendedHashForBiome prefers unused non-template rows
	h, ok := cat.RecommendedHashForBiome("coniferous_base", true)
	if !ok {
		t.Fatalf("expected recommended hash for coniferous_base")
	}
	rec, _ := cat.ByHash(h)
	if rec.IsTemplate || rec.InOfficialWarInfo {
		t.Fatalf("expected unused non-template coniferous_base hash, got %+v", rec)
	}
}
