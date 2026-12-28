package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeTerrainAndCloneIsolation(t *testing.T) {
	plan := Plan{
		Schema: 2,
		Terrain: TerrainPlan{
			Enabled: true,
			Overrides: []TerrainOverride{
				{Planet: 43, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1678797801, Note: "PINE TAR"},
				{Planet: 9, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1025193891},
			},
		},
	}
	norm, err := NormalizeTerrain(plan)
	if err != nil {
		t.Fatalf("NormalizeTerrain failed: %v", err)
	}
	if len(norm.Overrides) != 2 || norm.Overrides[0].Planet != 9 || norm.Overrides[1].Planet != 43 {
		t.Fatalf("expected overrides sorted by planet index, got %+v", norm.Overrides)
	}

	// Clone isolation
	cp := plan.Clone()
	cp.Terrain.Overrides[0].Planet = 99
	if plan.Terrain.Overrides[0].Planet != 43 {
		t.Fatalf("expected Plan.Clone to isolate Terrain.Overrides slice")
	}

	// Reject duplicate planet
	dup := Plan{
		Schema: 2,
		Terrain: TerrainPlan{
			Enabled: true,
			Overrides: []TerrainOverride{
				{Planet: 9, SourceSettingsHash: 2994862260},
				{Planet: 9, SourceSettingsHash: 539364379},
			},
		},
	}
	if _, err := NormalizeTerrain(dup); err == nil {
		t.Fatalf("expected duplicate planet override to fail")
	}

	// Reject zero source hash and same expected==source
	badHash := Plan{
		Schema:  2,
		Terrain: TerrainPlan{Overrides: []TerrainOverride{{Planet: 9, SourceSettingsHash: 0}}},
	}
	if _, err := NormalizeTerrain(badHash); err == nil {
		t.Fatalf("expected zero SourceSettingsHash to fail")
	}
	sameHash := Plan{
		Schema: 2,
		Terrain: TerrainPlan{
			Overrides: []TerrainOverride{{Planet: 9, SourceSettingsHash: 1025193891, ExpectedSettingsHash: 1025193891}},
		},
	}
	if _, err := NormalizeTerrain(sameHash); err == nil {
		t.Fatalf("expected expected==source to fail")
	}
}

func TestTerrainPlanPersistenceAndBackwardsCompat(t *testing.T) {
	dir := t.TempDir()

	// Legacy JSON without terrain field loads cleanly with zero TerrainPlan
	legacy := `{"schema":2,"targets":[{"planet":1,"enabled":true,"effects":[1202]}]}`
	if err := writeAtomicFile(dir+"/war-targets.json", []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPlan(dir)
	if err != nil {
		t.Fatalf("LoadPlan legacy failed: %v", err)
	}
	if !loaded.Terrain.IsZero() {
		t.Fatalf("expected zero TerrainPlan for legacy JSON, got %+v", loaded.Terrain)
	}
	// omitempty/omitzero keeps legacy JSON clean when Terrain is zero
	raw, _ := json.Marshal(loaded)
	if strings.Contains(string(raw), `"terrain"`) {
		t.Fatalf("expected zero TerrainPlan omitted from JSON, got %s", string(raw))
	}

	// Save and reload non-zero TerrainPlan
	loaded.Terrain = TerrainPlan{
		Enabled: true,
		Overrides: []TerrainOverride{
			{Planet: 9, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1025193891, Note: "PINE TAR"},
		},
	}
	if err := SavePlan(dir, loaded); err != nil {
		t.Fatalf("SavePlan failed: %v", err)
	}
	reloaded, err := LoadPlan(dir)
	if err != nil {
		t.Fatalf("LoadPlan reloaded failed: %v", err)
	}
	if !reloaded.Terrain.Enabled || len(reloaded.Terrain.Overrides) != 1 || reloaded.Terrain.Overrides[0].SourceSettingsHash != 2994862260 {
		t.Fatalf("unexpected reloaded terrain plan: %+v", reloaded.Terrain)
	}
}

func TestTerrainSyncCodeRoundTripAndTamperDetection(t *testing.T) {
	src := TerrainPlan{
		Enabled:             true,
		KeepOriginalBiomeID: true,
		AllowExperimental:   false,
		Overrides: []TerrainOverride{
			{Planet: 43, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1678797801, Note: "PINE TAR"},
			{Planet: 9, SourceSettingsHash: 539364379, ExpectedSettingsHash: 1025193891},
		},
	}
	code, err := EncodeTerrainSyncCode(src)
	if err != nil {
		t.Fatalf("EncodeTerrainSyncCode failed: %v", err)
	}
	if !strings.HasPrefix(code, "HSL-T1-") {
		t.Fatalf("unexpected prefix: %s", code)
	}

	decoded, err := DecodeTerrainSyncCode("  " + code + "\n")
	if err != nil {
		t.Fatalf("DecodeTerrainSyncCode failed: %v", err)
	}
	if !decoded.Enabled || !decoded.KeepOriginalBiomeID || decoded.AllowExperimental {
		t.Fatalf("flags mismatch after decode: %+v", decoded)
	}
	if len(decoded.Overrides) != 2 || decoded.Overrides[0].Planet != 9 || decoded.Overrides[1].Planet != 43 {
		t.Fatalf("overrides mismatch after decode: %+v", decoded.Overrides)
	}

	// Empty plan cannot encode
	if _, err := EncodeTerrainSyncCode(TerrainPlan{}); err == nil {
		t.Fatalf("expected error encoding empty terrain plan")
	}
	// Wrong prefix rejected
	if _, err := DecodeTerrainSyncCode("BAD-" + code); err == nil {
		t.Fatalf("expected error decoding wrong prefix")
	}
	// Tampered character fails CRC
	b := []byte(code)
	if b[len(b)-1] == 'A' {
		b[len(b)-1] = 'B'
	} else {
		b[len(b)-1] = 'A'
	}
	if _, err := DecodeTerrainSyncCode(string(b)); err == nil {
		t.Fatalf("expected CRC failure on tampered sync code")
	}
}
