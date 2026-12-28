package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hd2-strain-lab/assets"
)

const (
	FactionHumans     = 1
	FactionTerminids  = 2
	FactionAutomatons = 3
	FactionIlluminate = 4
)

func FactionNameZH(f int) string {
	switch f {
	case FactionHumans:
		return "超级地球"
	case FactionTerminids:
		return "终结族"
	case FactionAutomatons:
		return "机器人"
	case FactionIlluminate:
		return "光能者"
	default:
		return "未知"
	}
}

type Effect struct {
	ID                int      `json:"id"`
	EffectType        int      `json:"effectType"`
	MixID             uint32   `json:"mixId,omitempty"`
	Name              string   `json:"name"`
	EnglishName       string   `json:"englishName"`
	Native            string   `json:"native"`
	Description       string   `json:"description"`
	GroupKey          string   `json:"groupKey"`
	GroupLabel        string   `json:"groupLabel"`
	Aliases           []string `json:"aliases"`
	RefNote           string   `json:"reference_note"`
	Experimental      bool     `json:"experimental"`
	Synthetic         bool     `json:"synthetic,omitempty"`
	CallInCode        string   `json:"code,omitempty"`
	StratagemCategory string   `json:"stratagemCategory,omitempty"`
}

// SyntheticStratagem describes an extended temporary stratagem (#9001..#9100)
// synthesized into /api/WarSeason/GalacticWarEffects (and /api/Progression/items when absent).
type SyntheticStratagem struct {
	EffectID     int      `json:"effectId"`
	ItemID       uint32   `json:"itemId"`
	MixID        uint32   `json:"mixId"`
	Uses         uint32   `json:"uses,omitempty"`
	Name         string   `json:"name"`
	EnglishName  string   `json:"englishName"`
	InternalName string   `json:"internalName"`
	Code         string   `json:"code,omitempty"`
	Category     string   `json:"category,omitempty"`
	Description  string   `json:"description,omitempty"`
	Aliases      []string `json:"aliases,omitempty"`
}

type stratagemsCatalogFile struct {
	Source     string               `json:"source"`
	Stratagems []SyntheticStratagem `json:"stratagems"`
}

var (
	syntheticStratOnce   sync.Once
	syntheticStratList   []SyntheticStratagem
	syntheticStratByEID  map[int]SyntheticStratagem
)

func loadSyntheticStratagems() {
	syntheticStratOnce.Do(func() {
		var file stratagemsCatalogFile
		if err := json.Unmarshal(assets.StratagemsJSON, &file); err != nil {
			syntheticStratByEID = make(map[int]SyntheticStratagem)
			return
		}
		syntheticStratList = file.Stratagems
		syntheticStratByEID = make(map[int]SyntheticStratagem, len(file.Stratagems))
		for _, s := range file.Stratagems {
			if s.EffectID > 0 {
				syntheticStratByEID[s.EffectID] = s
			}
		}
	})
}

// SyntheticStratagems returns a copy of all extended temporary stratagem definitions.
func SyntheticStratagems() []SyntheticStratagem {
	loadSyntheticStratagems()
	out := make([]SyntheticStratagem, len(syntheticStratList))
	copy(out, syntheticStratList)
	return out
}

// SyntheticStratagemByEffectID looks up an extended temporary stratagem by synthetic GalacticWarEffects ID.
func SyntheticStratagemByEffectID(eid int) (SyntheticStratagem, bool) {
	loadSyntheticStratagems()
	s, ok := syntheticStratByEID[eid]
	return s, ok
}

// IsSyntheticStratagemEffect reports whether eid is a built-in synthetic temporary stratagem effect ID.
func IsSyntheticStratagemEffect(eid int) bool {
	loadSyntheticStratagems()
	_, ok := syntheticStratByEID[eid]
	return ok
}

// PlanetRegion represents a city or megafactory sector on a planet.
type PlanetRegion struct {
	PlanetIndex        int     `json:"planet_index"`
	RegionIndex        int     `json:"region_index"`
	SettingsHash       uint64  `json:"settings_hash"`
	NameEN             string  `json:"name_en"`
	NameZH             string  `json:"name_zh"`
	TypeEN             string  `json:"type_en"`
	TypeZH             string  `json:"type_zh"`
	FactionEN          string  `json:"faction_en"`
	FactionZH          string  `json:"faction_zh"`
	RegionSize         int     `json:"region_size"`
	MaxHealth          float64 `json:"max_health"`
	HasLiveStatus      bool    `json:"has_live_status"`
	Owner              int     `json:"owner"`
	Health             float64 `json:"health"`
	Players            int     `json:"players"`
	IsAvailable        bool    `json:"is_available"`
	AvailabilityFactor float64 `json:"availability_factor"`
}

func (r PlanetRegion) ShortName() string {
	if r.NameZH != "" {
		return r.NameZH
	}
	if r.NameEN != "" {
		return r.NameEN
	}
	return fmt.Sprintf("分区 #%d", r.RegionIndex)
}

func (r PlanetRegion) DisplayName() string {
	if r.NameZH != "" && r.NameEN != "" {
		return fmt.Sprintf("%s (%s)", r.NameZH, r.NameEN)
	}
	return r.ShortName()
}

func (r PlanetRegion) SizeLabelZH() string {
	if r.TypeZH != "" {
		return r.TypeZH
	}
	switch r.RegionSize {
	case 0:
		return "定居点"
	case 1:
		return "城镇"
	case 2:
		return "城市"
	case 3:
		return "大都市"
	default:
		return "分区"
	}
}

func (r PlanetRegion) LiberationPct() float64 {
	if !r.HasLiveStatus || r.MaxHealth <= 0 {
		return 0
	}
	if r.Owner == FactionHumans {
		return 100
	}
	v := (1.0 - r.Health/r.MaxHealth) * 100.0
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

type Planet struct {
	ID               int            `json:"id"`
	NameEN           string         `json:"en"`
	NameZH           string         `json:"zh"`
	SectorEN         string         `json:"sector_en"`
	SectorZH         string         `json:"sector_zh"`
	X                float64        `json:"x"`
	Y                float64        `json:"y"`
	Owner            int            `json:"owner"`
	InitialOwner     int            `json:"initial_owner"`
	Health           float64        `json:"health"`
	MaxHealth        float64        `json:"max_health"`
	Players          int            `json:"players"`
	RegenPerSec      float64        `json:"regen_per_sec"`
	ActiveEffects    []int          `json:"active_effects"`
	HasCampaign      bool           `json:"has_campaign"`
	CampaignType     int            `json:"campaign_type"`
	CampaignRace     int            `json:"campaign_race"`
	CampaignCount    int            `json:"campaign_count"`
	IsDefense        bool           `json:"is_defense"`
	EventHealth      float64        `json:"event_health"`
	EventMaxHealth   float64        `json:"event_max_health"`
	Waypoints        []int          `json:"waypoints"`
	HasNativeRegions bool           `json:"has_native_regions"`
	SettingsHash     uint32         `json:"settings_hash,omitempty"`
	PlanetBiomeID32  uint32         `json:"planet_biome_id32,omitempty"`
	PlanetNameID32   uint32         `json:"planet_name_id32,omitempty"`
	PlanetLayoutID   uint32         `json:"planet_layout_id,omitempty"`
	BiomeKey         string         `json:"biome_key"`
	BiomeEN          string         `json:"biome_en"`
	BiomeZH          string         `json:"biome_zh"`
	HazardKeys       []string       `json:"hazard_keys"`
	HazardsZH        []string       `json:"hazards_zh"`
	Regions          []PlanetRegion `json:"regions"`
	Hidden           bool           `json:"hidden"`
	InGloom          bool           `json:"in_gloom"`
	InTCS            bool           `json:"in_tcs"`
	Unlisted         bool           `json:"unlisted"`
}

func (p *Planet) BiomeDisplay() string {
	if p == nil {
		return "未知地貌"
	}
	if p.BiomeZH != "" {
		return p.BiomeZH
	}
	if p.BiomeEN != "" {
		return p.BiomeEN
	}
	return "未知地貌"
}

func (p *Planet) HazardsSummary() string {
	if p == nil || len(p.HazardsZH) == 0 {
		return "无特殊天气"
	}
	return strings.Join(p.HazardsZH, " / ")
}

// InferEnemyRace returns the planet's active or native enemy faction (2=Terminids, 3=Automatons, 4=Illuminate).
func (p *Planet) InferEnemyRace() int {
	if p == nil {
		return FactionTerminids
	}
	if p.CampaignRace >= 2 && p.CampaignRace <= 4 {
		return p.CampaignRace
	}
	if p.Owner >= 2 && p.Owner <= 4 {
		return p.Owner
	}
	for _, eid := range p.ActiveEffects {
		if eid == 1361 {
			return FactionAutomatons
		}
	}
	if p.InitialOwner >= 2 && p.InitialOwner <= 4 {
		return p.InitialOwner
	}
	return FactionTerminids
}

func (p *Planet) DisplayName() string {
	if p.NameZH != "" {
		return p.NameZH
	}
	if p.NameEN != "" {
		return p.NameEN
	}
	return fmt.Sprintf("星球 #%d", p.ID)
}

func (p *Planet) LiberationPct() float64 {
	if p.IsDefense && p.EventMaxHealth > 0 {
		v := (1.0 - p.EventHealth/p.EventMaxHealth) * 100.0
		if v < 0 {
			return 0
		}
		if v > 100 {
			return 100
		}
		return v
	}
	if p.Owner == FactionHumans {
		return 100
	}
	if p.MaxHealth <= 0 {
		return 0
	}
	v := (1.0 - p.Health/p.MaxHealth) * 100.0
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

type Edge struct {
	From int
	To   int
}

type BattleRoute struct {
	Source   int
	Target   int
	Attacker int
}

type SectorInfo struct {
	Name        string
	PlanetCount int
	RegionCount int
	LibPct      float64
	EnemyRaces  []int
	Dominant    int // 1 if all Humans, else dominant enemy race
	HasEnemy    bool
	CentroidX   float64
	CentroidY   float64
	Rings       [][][2]float64 // Outer boundary rings in galaxy coordinates
}

type regionMetaEntry struct {
	NameEN    string `json:"name_en"`
	NameZH    string `json:"name_zh"`
	Type      string `json:"type"`
	TypeZH    string `json:"type_zh"`
	Faction   string `json:"faction"`
	FactionZH string `json:"faction_zh"`
}

type planetMetadataFile struct {
	Source string `json:"source"`
	Biomes map[string]struct {
		NameEN string `json:"name_en"`
		NameZH string `json:"name_zh"`
		Desc   string `json:"desc"`
	} `json:"biomes"`
	Hazards map[string]struct {
		NameEN string `json:"name_en"`
		NameZH string `json:"name_zh"`
		Desc   string `json:"desc"`
	} `json:"hazards"`
	Planets map[string]struct {
		Biome   string   `json:"biome"`
		Hazards []string `json:"hazards"`
	} `json:"planets"`
	Regions map[string]regionMetaEntry `json:"regions"`
}

type GalaxyData struct {
	WarID                int
	LayoutVersion        int
	StatusTime           float64
	Planets              []*Planet
	PlanetsByID          map[int]*Planet
	Edges                []Edge
	BattleRoutes         []BattleRoute
	Sectors              []*SectorInfo
	SectorsByName        map[string]*SectorInfo
	Effects              []Effect
	EffectsByID          map[int]Effect
	stratagemByMixID     map[uint32]Effect
	LiveEffectValues     map[int][2]int
	LiveEffectValueTypes map[int][2]int
	GlobalEffects        []int
	GroupLabels          []string // Ordered group labels for effect picker
	BiomeOptions         []string
	HazardOptions        []string
	regionMeta           map[uint64]regionMetaEntry
	LastUpdatedAt        time.Time
	LiveSourceNote       string
}

// EffectValueSpec describes an editable numerical parameter for a safe GalacticWarEffects entry.
type EffectValueSpec struct {
	Slot    int
	Unit    string
	Min     float64
	Max     float64
	Step    float64
	Default int
	HasLive bool
}

// EffectValueRule returns the editable value slot, unit, and bounds for safe numeric effectTypes.
func EffectValueRule(effectType, valueType int) (slot int, unit string, minV, maxV, step float64, ok bool) {
	switch effectType {
	case 21: // Extraction time
		return 1, "秒", -120, 300, 5, true
	case 23: // Eagle rearm time
		if valueType == 1 {
			return 0, "秒", -120, 300, 5, true
		}
		return 0, "%", -95, 300, 5, true
	case 24: // Vehicle fuel
		return 0, "%", -95, 500, 10, true
	case 25: // Starting ammo
		return 0, "%", -90, 500, 10, true
	case 36: // Stratagem cooldown
		if valueType == 2 {
			return 1, "%", -99, 500, 5, true
		}
		return 1, "秒", -300, 600, 10, true
	case 56: // Ammo pickups
		if valueType == 1 {
			return 0, "弹匣", -5, 20, 1, true
		}
		return 0, "%", -90, 500, 10, true
	case 61, 63, 80: // Stims
		return 0, "支", -4, 20, 1, true
	case 69: // Reinforcements
		return 0, "次", -10, 50, 1, true
	case 72: // Enemy spawn rate
		return 1, "%", -100, 5000, 25, true
	default:
		return 0, "", 0, 0, 0, false
	}
}

// EffectValueSpec returns the editable numerical specification for eid if it is a safe numeric effect.
func (g *GalaxyData) EffectValueSpec(eid int) (EffectValueSpec, bool) {
	if g == nil {
		return EffectValueSpec{}, false
	}
	eff, ok := g.EffectsByID[eid]
	if !ok {
		return EffectValueSpec{}, false
	}
	slot, _, _, _, _, ok := EffectValueRule(eff.EffectType, 0)
	if !ok {
		return EffectValueSpec{}, false
	}
	valType := 0
	if vt, hasVT := g.LiveEffectValueTypes[eid]; hasVT {
		valType = vt[slot]
	} else if strings.Contains(eff.Name, "%") {
		valType = 2
	} else {
		valType = 1
	}
	slot, unit, minV, maxV, step, ok := EffectValueRule(eff.EffectType, valType)
	if !ok {
		return EffectValueSpec{}, false
	}
	spec := EffectValueSpec{
		Slot: slot,
		Unit: unit,
		Min:  minV,
		Max:  maxV,
		Step: step,
	}
	if vals, hasV := g.LiveEffectValues[eid]; hasV {
		spec.Default = vals[slot]
		spec.HasLive = true
	}
	return spec, true
}

// ApplyEffectsBytes parses live /api/WarSeason/GalacticWarEffects payloads and caches effect values/valueTypes.
func (g *GalaxyData) ApplyEffectsBytes(effectsRaw []byte) error {
	if g == nil || len(effectsRaw) == 0 {
		return nil
	}
	type rawEffectRow struct {
		ID         int       `json:"id"`
		EffectType int       `json:"effectType"`
		Values     []float64 `json:"values"`
		ValueTypes []int     `json:"valueTypes"`
	}
	var rows []rawEffectRow
	trimmed := strings.TrimSpace(string(effectsRaw))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(effectsRaw, &rows); err != nil {
			return err
		}
	} else {
		var wrapper struct {
			GalacticEffects []rawEffectRow `json:"galacticEffects"`
		}
		if err := json.Unmarshal(effectsRaw, &wrapper); err != nil {
			return err
		}
		rows = wrapper.GalacticEffects
	}
	if g.LiveEffectValues == nil {
		g.LiveEffectValues = make(map[int][2]int, len(rows))
	}
	if g.LiveEffectValueTypes == nil {
		g.LiveEffectValueTypes = make(map[int][2]int, len(rows))
	}
	resolvedAdded := false
	for _, row := range rows {
		if row.ID <= 0 {
			continue
		}
		var vals, vts [2]int
		for i := 0; i < 2 && i < len(row.Values); i++ {
			vals[i] = int(math.Round(row.Values[i]))
		}
		for i := 0; i < 2 && i < len(row.ValueTypes); i++ {
			vts[i] = row.ValueTypes[i]
		}
		g.LiveEffectValues[row.ID] = vals
		g.LiveEffectValueTypes[row.ID] = vts

		if g.EffectsByID != nil {
			if _, known := g.EffectsByID[row.ID]; !known && row.EffectType == 32 && len(row.Values) > 0 {
				vf := math.Round(row.Values[0])
				if vf > 0 && vf <= math.MaxUint32 {
					if tpl, ok := g.stratagemByMixID[uint32(vf)]; ok {
						resolved := Effect{
							ID:                row.ID,
							EffectType:        32,
							MixID:             uint32(vf),
							Name:              tpl.Name,
							EnglishName:       tpl.EnglishName,
							Native:            "WEAPONS EXPERIMENTATION",
							GroupKey:          "stratagems",
							GroupLabel:        "临时配发战备",
							Aliases:           slices.Clone(tpl.Aliases),
							Experimental:      true,
							CallInCode:        tpl.CallInCode,
							StratagemCategory: tpl.StratagemCategory,
						}
						g.EffectsByID[row.ID] = resolved
						insertAt := len(g.Effects)
						for i, existing := range g.Effects {
							if existing.Synthetic {
								insertAt = i
								break
							}
						}
						g.Effects = slices.Insert(g.Effects, insertAt, resolved)
						resolvedAdded = true
					}
				}
			}
		}
	}
	if resolvedAdded {
		g.LastUpdatedAt = time.Now()
	}
	return nil
}

// IsGlobalEffect reports whether eid is currently active as a galaxy-wide globalEvent effect.
func (g *GalaxyData) IsGlobalEffect(eid int) bool {
	return g != nil && slices.Contains(g.GlobalEffects, eid)
}

type warCatalogFile struct {
	Effects []Effect `json:"effects"`
	Planets []struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Native string `json:"native"`
	} `json:"planets"`
}

type starmapFile struct {
	Systems []struct {
		Name    string `json:"name"`
		NameEN  string `json:"name_en"`
		Planets []struct {
			EN string `json:"en"`
			CN string `json:"cn"`
		} `json:"planets"`
	} `json:"systems"`
	Planets map[string]struct {
		CN       string `json:"cn"`
		System   string `json:"system"`
		ID       *int   `json:"ID"`
		SectorEN string `json:"sector_en"`
		Position struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"position"`
	} `json:"planets"`
}

type waypointsFile struct {
	Waypoints map[string][]int `json:"waypoints"`
}

type warInfoRegion struct {
	PlanetIndex  int     `json:"planetIndex"`
	RegionIndex  int     `json:"regionIndex"`
	SettingsHash uint64  `json:"settingsHash"`
	MaxHealth    float64 `json:"maxHealth"`
	RegionSize   int     `json:"regionSize"`
	Flags        int     `json:"flags"`
}

type warInfoJSON struct {
	WarID         int `json:"warId"`
	LayoutVersion int `json:"layoutVersion"`
	PlanetInfos   []struct {
		Index           int    `json:"index"`
		SettingsHash    uint32 `json:"settingsHash"`
		PlanetNameID32  uint32 `json:"planetNameId32"`
		PlanetBiomeID32 uint32 `json:"planetBiomeId32"`
		Position        struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"position"`
		Waypoints    []int   `json:"waypoints"`
		Sector       int     `json:"sector"`
		MaxHealth    float64 `json:"maxHealth"`
		Disabled     bool    `json:"disabled"`
		InitialOwner int     `json:"initialOwner"`
	} `json:"planetInfos"`
	PlanetRegions []warInfoRegion `json:"planetRegions"`
}

type statusJSON struct {
	WarID        int     `json:"warId"`
	Time         float64 `json:"time"`
	PlanetStatus []struct {
		Index          int     `json:"index"`
		Owner          int     `json:"owner"`
		Health         float64 `json:"health"`
		RegenPerSecond float64 `json:"regenPerSecond"`
		Players        int     `json:"players"`
		Position       struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"position"`
	} `json:"planetStatus"`
	PlanetAttacks []struct {
		Source int `json:"source"`
		Target int `json:"target"`
	} `json:"planetAttacks"`
	Campaigns []struct {
		ID          int `json:"id"`
		PlanetIndex int `json:"planetIndex"`
		Type        int `json:"type"`
		Count       int `json:"count"`
		Race        int `json:"race"`
	} `json:"campaigns"`
	PlanetEvents []struct {
		ID          int     `json:"id"`
		PlanetIndex int     `json:"planetIndex"`
		EventType   int     `json:"eventType"`
		Race        int     `json:"race"`
		Health      float64 `json:"health"`
		MaxHealth   float64 `json:"maxHealth"`
	} `json:"planetEvents"`
	PlanetActiveEffects []struct {
		Index            int `json:"index"`
		GalacticEffectID int `json:"galacticEffectId"`
	} `json:"planetActiveEffects"`
	GlobalEvents []struct {
		EventID       int     `json:"eventId"`
		EffectIDs     []int   `json:"effectIds"`
		PlanetIndices []int   `json:"planetIndices"`
		ExpireTime    float64 `json:"expireTime"`
	} `json:"globalEvents"`
	SpaceStations []struct {
		ID32            uint32 `json:"id32"`
		PlanetIndex     int    `json:"planetIndex"`
		ActiveEffectIDs []int  `json:"activeEffectIds"`
		Flags           int    `json:"flags"`
	} `json:"spaceStations"`
	PlanetRegions []struct {
		PlanetIndex        int     `json:"planetIndex"`
		RegionIndex        int     `json:"regionIndex"`
		Owner              int     `json:"owner"`
		Health             float64 `json:"health"`
		RegerPerSecond     float64 `json:"regerPerSecond"`
		AvailabilityFactor float64 `json:"availabilityFactor"`
		IsAvailable        bool    `json:"isAvailable"`
		Players            int     `json:"players"`
	} `json:"planetRegions"`
}

// LoadEmbedded builds the complete initial GalaxyData from bundled offline assets.
func LoadEmbedded() (*GalaxyData, error) {
	return buildGalaxyData(assets.WarInfoJSON, assets.StatusSampleJSON, "内置离线快照")
}

func buildGalaxyData(warInfoRaw, statusRaw []byte, sourceNote string) (*GalaxyData, error) {
	var wc warCatalogFile
	if err := json.Unmarshal(assets.WarCatalogJSON, &wc); err != nil {
		return nil, fmt.Errorf("解析 war_catalog.json 失败: %w", err)
	}
	var sm starmapFile
	if err := json.Unmarshal(assets.StarmapJSON, &sm); err != nil {
		return nil, fmt.Errorf("解析 starmap.json 失败: %w", err)
	}
	var wp waypointsFile
	if err := json.Unmarshal(assets.WaypointsJSON, &wp); err != nil {
		return nil, fmt.Errorf("解析 waypoints.json 失败: %w", err)
	}
	var pm planetMetadataFile
	if err := json.Unmarshal(assets.PlanetMetadataJSON, &pm); err != nil {
		return nil, fmt.Errorf("解析 planet_metadata.json 失败: %w", err)
	}
	var wi warInfoJSON
	if err := json.Unmarshal(warInfoRaw, &wi); err != nil {
		return nil, fmt.Errorf("解析 WarInfo 失败: %w", err)
	}
	var st statusJSON
	if err := json.Unmarshal(statusRaw, &st); err != nil {
		return nil, fmt.Errorf("解析 Status 失败: %w", err)
	}

	synStrats := SyntheticStratagems()
	allEffects := make([]Effect, 0, len(wc.Effects)+len(synStrats))
	allEffects = append(allEffects, wc.Effects...)
	for _, s := range synStrats {
		allEffects = append(allEffects, Effect{
			ID:                s.EffectID,
			EffectType:        32,
			MixID:             s.MixID,
			Name:              s.Name,
			EnglishName:       s.EnglishName,
			Native:            "WEAPONS EXPERIMENTATION",
			Description:       s.Description,
			GroupKey:          "stratagems",
			GroupLabel:        "临时配发战备",
			Aliases:           slices.Clone(s.Aliases),
			Experimental:      true,
			Synthetic:         true,
			CallInCode:        s.Code,
			StratagemCategory: s.Category,
		})
	}

	g := &GalaxyData{
		WarID:                st.WarID,
		LayoutVersion:        wi.LayoutVersion,
		StatusTime:           st.Time,
		PlanetsByID:          make(map[int]*Planet),
		SectorsByName:        make(map[string]*SectorInfo),
		Effects:              allEffects,
		EffectsByID:          make(map[int]Effect, len(allEffects)),
		stratagemByMixID:     make(map[uint32]Effect, len(synStrats)+80),
		LiveEffectValues:     make(map[int][2]int, len(allEffects)),
		LiveEffectValueTypes: make(map[int][2]int, len(allEffects)),
		regionMeta:           make(map[uint64]regionMetaEntry, len(pm.Regions)),
		LastUpdatedAt:        time.Now(),
		LiveSourceNote:       sourceNote,
	}
	for _, eff := range wc.Effects {
		if eff.EffectType == 32 && eff.MixID > 0 && eff.GroupLabel != "未解效果" && eff.Name != "" {
			en := eff.EnglishName
			if strings.Contains(en, "WEAPONS EXPERIMENTATION") || strings.Contains(en, "Unresolved") {
				en = ""
			} else {
				en = strings.TrimSuffix(en, fmt.Sprintf(" #%d", eff.ID))
			}
			g.stratagemByMixID[eff.MixID] = Effect{
				MixID:             eff.MixID,
				Name:              eff.Name,
				EnglishName:       en,
				CallInCode:        eff.CallInCode,
				StratagemCategory: eff.StratagemCategory,
				Aliases:           slices.Clone(eff.Aliases),
			}
		}
	}
	for _, s := range synStrats {
		if s.MixID == 0 {
			continue
		}
		if _, exists := g.stratagemByMixID[s.MixID]; exists {
			continue
		}
		cleanAliases := make([]string, 0, len(s.Aliases))
		for _, al := range s.Aliases {
			if al == "扩展战备" || al == "合成战备" {
				continue
			}
			cleanAliases = append(cleanAliases, al)
		}
		g.stratagemByMixID[s.MixID] = Effect{
			MixID:             s.MixID,
			Name:              s.Name,
			EnglishName:       s.EnglishName,
			CallInCode:        s.Code,
			StratagemCategory: s.Category,
			Aliases:           cleanAliases,
		}
	}
	for k, entry := range pm.Regions {
		if h, err := strconv.ParseUint(k, 10, 64); err == nil {
			g.regionMeta[h] = entry
		}
	}
	if g.WarID == 0 {
		g.WarID = wi.WarID
	}

	groupSeen := make(map[string]bool)
	for _, eff := range allEffects {
		g.EffectsByID[eff.ID] = eff
		lbl := eff.GroupLabel
		if lbl == "" {
			lbl = "其他"
		}
		if !groupSeen[lbl] {
			groupSeen[lbl] = true
			g.GroupLabels = append(g.GroupLabels, lbl)
		}
	}

	// Build name & sector lookup maps
	cpvNames := make(map[int]struct{ zh, en string }, len(wc.Planets))
	for _, p := range wc.Planets {
		cpvNames[p.ID] = struct{ zh, en string }{p.Name, p.Native}
	}
	starByID := make(map[int]struct {
		cn, en, sysZH, sysEN string
	}, len(sm.Planets))
	for enKey, row := range sm.Planets {
		if row.ID == nil {
			continue
		}
		starByID[*row.ID] = struct {
			cn, en, sysZH, sysEN string
		}{row.CN, enKey, row.System, row.SectorEN}
	}

	// Seed planets from WarInfo
	terrainCat := LoadTerrain()
	for _, info := range wi.PlanetInfos {
		p := &Planet{
			ID:              info.Index,
			X:               info.Position.X,
			Y:               info.Position.Y,
			MaxHealth:       info.MaxHealth,
			Health:          info.MaxHealth,
			InitialOwner:    info.InitialOwner,
			Owner:           info.InitialOwner,
			Waypoints:       append([]int(nil), info.Waypoints...),
			SettingsHash:    info.SettingsHash,
			PlanetBiomeID32: info.PlanetBiomeID32,
			PlanetNameID32:  info.PlanetNameID32,
		}
		if te, ok := terrainCat.ByHash(info.SettingsHash); ok {
			p.PlanetLayoutID = te.PlanetLayoutID
		}
		if smRow, ok := starByID[p.ID]; ok {
			p.NameZH = smRow.cn
			p.NameEN = smRow.en
			p.SectorZH = smRow.sysZH
			p.SectorEN = smRow.sysEN
		}
		if cpv, ok := cpvNames[p.ID]; ok {
			if p.NameZH == "" {
				p.NameZH = cpv.zh
			}
			if p.NameEN == "" {
				p.NameEN = cpv.en
			}
		}
		if p.ID == 264 || p.ID == 265 || p.SectorZH == "" || strings.EqualFold(p.SectorZH, "TBD") {
			p.Unlisted = true
		}
		if pMeta, ok := pm.Planets[strconv.Itoa(p.ID)]; ok {
			p.BiomeKey = pMeta.Biome
			if bMeta, okB := pm.Biomes[pMeta.Biome]; okB {
				p.BiomeEN = bMeta.NameEN
				p.BiomeZH = bMeta.NameZH
			}
			for _, hk := range pMeta.Hazards {
				p.HazardKeys = append(p.HazardKeys, hk)
				if hMeta, okH := pm.Hazards[hk]; okH && hMeta.NameZH != "" {
					p.HazardsZH = append(p.HazardsZH, hMeta.NameZH)
				} else {
					p.HazardsZH = append(p.HazardsZH, hk)
				}
			}
		}
		g.PlanetsByID[p.ID] = p
	}
	rebuildPlanetRegions(g, wi.PlanetRegions)

	// Merge waypoints.json edges as supplement
	for kStr, targets := range wp.Waypoints {
		pid, err := strconv.Atoi(kStr)
		if err != nil {
			continue
		}
		if p, ok := g.PlanetsByID[pid]; ok {
			seen := make(map[int]bool, len(p.Waypoints))
			for _, dst := range p.Waypoints {
				seen[dst] = true
			}
			for _, dst := range targets {
				if !seen[dst] {
					p.Waypoints = append(p.Waypoints, dst)
					seen[dst] = true
				}
			}
		}
	}

	g.applyStatusStruct(&st, sourceNote)
	buildMetadataOptions(g, &pm)
	return g, nil
}

func rebuildPlanetRegions(g *GalaxyData, rawRegions []warInfoRegion) {
	for _, p := range g.PlanetsByID {
		p.HasNativeRegions = false
		p.Regions = nil
	}
	for _, reg := range rawRegions {
		p, ok := g.PlanetsByID[reg.PlanetIndex]
		if !ok {
			continue
		}
		if reg.MaxHealth > 1 {
			p.HasNativeRegions = true
		}
		pr := PlanetRegion{
			PlanetIndex:  reg.PlanetIndex,
			RegionIndex:  reg.RegionIndex,
			SettingsHash: reg.SettingsHash,
			RegionSize:   reg.RegionSize,
			MaxHealth:    reg.MaxHealth,
		}
		if meta, ok := g.regionMeta[reg.SettingsHash]; ok {
			pr.NameEN = meta.NameEN
			pr.NameZH = meta.NameZH
			pr.TypeEN = meta.Type
			pr.TypeZH = meta.TypeZH
			pr.FactionEN = meta.Faction
			pr.FactionZH = meta.FactionZH
		}
		p.Regions = append(p.Regions, pr)
	}
	for _, p := range g.PlanetsByID {
		if len(p.Regions) > 1 {
			slices.SortFunc(p.Regions, func(a, b PlanetRegion) int {
				return cmp.Compare(a.RegionIndex, b.RegionIndex)
			})
		}
	}
}

func buildMetadataOptions(g *GalaxyData, pm *planetMetadataFile) {
	biomeCounts := make(map[string]int)
	hazardPresent := make(map[string]bool)
	for _, p := range g.Planets {
		if p.BiomeZH != "" {
			biomeCounts[p.BiomeZH]++
		}
		for _, hk := range p.HazardKeys {
			hazardPresent[hk] = true
		}
	}
	type biomeItem struct {
		name  string
		count int
	}
	biomes := make([]biomeItem, 0, len(biomeCounts))
	for name, cnt := range biomeCounts {
		biomes = append(biomes, biomeItem{name: name, count: cnt})
	}
	sort.Slice(biomes, func(i, j int) bool {
		if biomes[i].count != biomes[j].count {
			return biomes[i].count > biomes[j].count
		}
		return biomes[i].name < biomes[j].name
	})
	g.BiomeOptions = make([]string, 0, len(biomes))
	for _, b := range biomes {
		g.BiomeOptions = append(g.BiomeOptions, b.name)
	}

	hazardOrder := []string{
		"extreme_cold",
		"intense_heat",
		"thick_fog",
		"rainstorms",
		"blizzards",
		"sandstorms",
		"acid_storms",
		"ion_storms",
		"tremors",
		"volcanic_activity",
		"fire_tornadoes",
		"meteor_storms",
	}
	g.HazardOptions = make([]string, 0, len(hazardOrder))
	for _, hk := range hazardOrder {
		if !hazardPresent[hk] {
			continue
		}
		if hm, ok := pm.Hazards[hk]; ok && hm.NameZH != "" {
			g.HazardOptions = append(g.HazardOptions, hm.NameZH)
		}
	}
}

// ApplyWarInfoBytes updates static planet metadata (including settingsHash,
// planetBiomeId32, planetLayoutId, positions, waypoints, and regions) from raw WarInfo JSON.
func (g *GalaxyData) ApplyWarInfoBytes(warInfoRaw []byte) error {
	if g == nil || len(warInfoRaw) == 0 {
		return nil
	}
	var wi warInfoJSON
	if err := json.Unmarshal(warInfoRaw, &wi); err != nil {
		return err
	}
	if len(wi.PlanetInfos) == 0 {
		return nil
	}
	if wi.WarID > 0 {
		g.WarID = wi.WarID
	}
	if wi.LayoutVersion > 0 {
		g.LayoutVersion = wi.LayoutVersion
	}
	terrainCat := LoadTerrain()
	for _, info := range wi.PlanetInfos {
		if p, ok := g.PlanetsByID[info.Index]; ok {
			if info.MaxHealth > 0 {
				p.MaxHealth = info.MaxHealth
			}
			if len(info.Waypoints) > 0 {
				p.Waypoints = append([]int(nil), info.Waypoints...)
			}
			if info.Position.X != 0 || info.Position.Y != 0 || info.Index == 0 {
				p.X = info.Position.X
				p.Y = info.Position.Y
			}
			if info.SettingsHash != 0 {
				p.SettingsHash = info.SettingsHash
				if te, okT := terrainCat.ByHash(info.SettingsHash); okT {
					p.PlanetLayoutID = te.PlanetLayoutID
				}
			}
			if info.PlanetBiomeID32 != 0 {
				p.PlanetBiomeID32 = info.PlanetBiomeID32
			}
			if info.PlanetNameID32 != 0 {
				p.PlanetNameID32 = info.PlanetNameID32
			}
		}
	}
	if len(wi.PlanetRegions) > 0 {
		rebuildPlanetRegions(g, wi.PlanetRegions)
	}
	return nil
}

// ApplyWarData updates planet metadata from WarInfo (if provided) and live Status.
func (g *GalaxyData) ApplyWarData(warInfoRaw, statusRaw []byte, sourceNote string) error {
	if len(warInfoRaw) > 0 {
		_ = g.ApplyWarInfoBytes(warInfoRaw)
	}
	return g.ApplyStatusBytes(statusRaw, sourceNote)
}

// ApplyStatusBytes updates live planet statuses, campaigns, attacks, effects and sectors from raw Status JSON.
func (g *GalaxyData) ApplyStatusBytes(statusRaw []byte, sourceNote string) error {
	var st statusJSON
	if err := json.Unmarshal(statusRaw, &st); err != nil {
		return err
	}
	if len(st.PlanetStatus) == 0 {
		return fmt.Errorf("Status 缺少 planetStatus")
	}
	g.applyStatusStruct(&st, sourceNote)
	return nil
}

func (g *GalaxyData) applyStatusStruct(st *statusJSON, sourceNote string) {
	if st.WarID > 0 {
		g.WarID = st.WarID
	}
	if st.Time > 0 {
		g.StatusTime = st.Time
	}
	g.LastUpdatedAt = time.Now()
	if sourceNote != "" {
		g.LiveSourceNote = sourceNote
	}

	// Reset dynamic fields
	g.GlobalEffects = g.GlobalEffects[:0]
	for _, p := range g.PlanetsByID {
		p.ActiveEffects = p.ActiveEffects[:0]
		p.HasCampaign = false
		p.CampaignType = 0
		p.CampaignRace = 0
		p.CampaignCount = 0
		p.IsDefense = false
		p.EventHealth = 0
		p.EventMaxHealth = 0
		p.Hidden = false
		p.InGloom = false
		p.InTCS = false
		for i := range p.Regions {
			p.Regions[i].HasLiveStatus = false
			p.Regions[i].Owner = 0
			p.Regions[i].Health = 0
			p.Regions[i].Players = 0
			p.Regions[i].IsAvailable = false
			p.Regions[i].AvailabilityFactor = 0
		}
	}

	for _, ps := range st.PlanetStatus {
		p, ok := g.PlanetsByID[ps.Index]
		if !ok {
			p = &Planet{
				ID:       ps.Index,
				X:        ps.Position.X,
				Y:        ps.Position.Y,
				Unlisted: true,
			}
			g.PlanetsByID[ps.Index] = p
		}
		p.Owner = ps.Owner
		p.Health = ps.Health
		p.RegenPerSec = ps.RegenPerSecond
		p.Players = ps.Players
		if ps.Position.X != 0 || ps.Position.Y != 0 || ps.Index == 0 {
			p.X = ps.Position.X
			p.Y = ps.Position.Y
		}
	}

	addPlanetEffect := func(pid, eid int) {
		if p, ok := g.PlanetsByID[pid]; ok {
			if !slices.Contains(p.ActiveEffects, eid) {
				p.ActiveEffects = append(p.ActiveEffects, eid)
			}
			if eid == 1188 || eid == 1193 {
				p.InGloom = true
			}
			if eid == 1395 {
				p.InTCS = true
			}
			if eid == 1190 {
				p.Hidden = true
			}
		}
	}
	for _, ae := range st.PlanetActiveEffects {
		addPlanetEffect(ae.Index, ae.GalacticEffectID)
	}
	for _, ge := range st.GlobalEvents {
		if len(ge.EffectIDs) == 0 {
			continue
		}
		if ge.ExpireTime > 0 && st.Time > 0 && ge.ExpireTime <= st.Time {
			continue
		}
		if len(ge.PlanetIndices) == 0 {
			for _, eid := range ge.EffectIDs {
				if !slices.Contains(g.GlobalEffects, eid) {
					g.GlobalEffects = append(g.GlobalEffects, eid)
				}
				for pid := range g.PlanetsByID {
					addPlanetEffect(pid, eid)
				}
			}
			continue
		}
		for _, pid := range ge.PlanetIndices {
			for _, eid := range ge.EffectIDs {
				addPlanetEffect(pid, eid)
			}
		}
	}
	slices.Sort(g.GlobalEffects)
	for _, ss := range st.SpaceStations {
		if ss.Flags == 0 && len(ss.ActiveEffectIDs) == 0 {
			continue
		}
		// DSS orbiting a planet displays #1217 (民主空间站) plus its activeEffectIds.
		addPlanetEffect(ss.PlanetIndex, 1217)
		for _, eid := range ss.ActiveEffectIDs {
			addPlanetEffect(ss.PlanetIndex, eid)
		}
	}
	for _, p := range g.PlanetsByID {
		slices.Sort(p.ActiveEffects)
		if p.InGloom {
			p.Hidden = false
		}
	}

	for _, c := range st.Campaigns {
		if p, ok := g.PlanetsByID[c.PlanetIndex]; ok {
			p.HasCampaign = true
			p.CampaignType = c.Type
			p.CampaignRace = c.Race
			p.CampaignCount = c.Count
			if c.Type == 4 {
				p.IsDefense = true
			}
		}
	}
	for _, ev := range st.PlanetEvents {
		if ev.EventType == 1 {
			if p, ok := g.PlanetsByID[ev.PlanetIndex]; ok {
				p.IsDefense = true
				p.EventHealth = ev.Health
				p.EventMaxHealth = ev.MaxHealth
				if p.CampaignRace == 0 {
					p.CampaignRace = ev.Race
				}
			}
		}
	}
	for _, sr := range st.PlanetRegions {
		p, ok := g.PlanetsByID[sr.PlanetIndex]
		if !ok {
			continue
		}
		found := false
		for i := range p.Regions {
			if p.Regions[i].RegionIndex == sr.RegionIndex {
				p.Regions[i].HasLiveStatus = true
				p.Regions[i].Owner = sr.Owner
				p.Regions[i].Health = sr.Health
				p.Regions[i].Players = sr.Players
				p.Regions[i].IsAvailable = sr.IsAvailable
				p.Regions[i].AvailabilityFactor = sr.AvailabilityFactor
				found = true
				break
			}
		}
		if !found {
			p.Regions = append(p.Regions, PlanetRegion{
				PlanetIndex:        sr.PlanetIndex,
				RegionIndex:        sr.RegionIndex,
				HasLiveStatus:      true,
				Owner:              sr.Owner,
				Health:             sr.Health,
				Players:            sr.Players,
				IsAvailable:        sr.IsAvailable,
				AvailabilityFactor: sr.AvailabilityFactor,
			})
			slices.SortFunc(p.Regions, func(a, b PlanetRegion) int {
				return cmp.Compare(a.RegionIndex, b.RegionIndex)
			})
		}
	}

	// Build sorted slice of listed planets
	g.Planets = make([]*Planet, 0, len(g.PlanetsByID))
	for _, p := range g.PlanetsByID {
		if !p.Unlisted && !math.IsNaN(p.X) && !math.IsNaN(p.Y) {
			g.Planets = append(g.Planets, p)
		}
	}
	slices.SortFunc(g.Planets, func(a, b *Planet) int {
		return a.ID - b.ID
	})

	// Build undirected unique edges from waypoints
	edgeSeen := make(map[uint64]bool)
	g.Edges = g.Edges[:0]
	for _, p := range g.Planets {
		for _, dst := range p.Waypoints {
			dp, ok := g.PlanetsByID[dst]
			if !ok || dp.Unlisted {
				continue
			}
			a, b := p.ID, dst
			if a > b {
				a, b = b, a
			}
			key := uint64(a)<<32 | uint64(uint32(b))
			if !edgeSeen[key] {
				edgeSeen[key] = true
				g.Edges = append(g.Edges, Edge{From: p.ID, To: dst})
			}
		}
	}

	// Build battle routes ONLY for planets with active defense campaigns (matching galaxy-map-v2.html)
	g.BattleRoutes = g.BattleRoutes[:0]
	for _, p := range g.Planets {
		if !p.IsDefense {
			continue
		}
		var neighbours []int
		for _, atk := range st.PlanetAttacks {
			if atk.Source == p.ID {
				neighbours = append(neighbours, atk.Target)
			} else if atk.Target == p.ID {
				neighbours = append(neighbours, atk.Source)
			}
		}
		if len(neighbours) == 0 {
			continue
		}
		origin := neighbours[0]
		for _, nb := range neighbours {
			if np, ok := g.PlanetsByID[nb]; ok && np.Owner == p.CampaignRace && p.CampaignRace != 0 {
				origin = nb
				break
			}
		}
		attacker := p.CampaignRace
		if attacker == 0 {
			if op, ok := g.PlanetsByID[origin]; ok {
				attacker = op.Owner
			}
		}
		g.BattleRoutes = append(g.BattleRoutes, BattleRoute{
			Source:   origin,
			Target:   p.ID,
			Attacker: attacker,
		})
	}

	// Compute polar grid sector boundaries and stats
	g.Sectors, g.SectorsByName = BuildSectors(g.Planets)
}

// RefreshFromLiveAPI fetches live WarInfo and Status from HD2's official API.
// If upstreamProxyURL is non-empty it routes through that proxy; otherwise it bypasses env proxies.
func RefreshFromLiveAPI(ctx context.Context, warID int, upstreamProxyURL ...string) (warInfoRaw, statusRaw, effectsRaw []byte, err error) {
	if warID <= 0 {
		warID = 801
	}
	transport := &http.Transport{
		Proxy: nil,
	}
	if len(upstreamProxyURL) > 0 && strings.TrimSpace(upstreamProxyURL[0]) != "" {
		if pu, pErr := url.Parse(strings.TrimSpace(upstreamProxyURL[0])); pErr == nil && pu.Host != "" {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{
		Timeout:   12 * time.Second,
		Transport: transport,
	}
	fetch := func(targetURL string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "HD2-Strain-Lab/1.0")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Accept-Language", "en-US")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
		if resp.StatusCode != http.StatusOK {
			msg := strings.TrimSpace(string(body))
			if len(msg) > 120 {
				msg = msg[:120]
			}
			if msg != "" {
				return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
			}
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if readErr != nil {
			return nil, readErr
		}
		return body, nil
	}

	base := fmt.Sprintf("https://api.live.prod.thehelldiversgame.com/api/WarSeason/%d", warID)
	statusRaw, err = fetch(base + "/Status")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("拉取实时战况失败: %w", err)
	}
	warInfoRaw, _ = fetch(base + "/WarInfo")
	effectsRaw, _ = fetch("https://api.live.prod.thehelldiversgame.com/api/WarSeason/GalacticWarEffects")
	return warInfoRaw, statusRaw, effectsRaw, nil
}
