package catalog

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"hd2-strain-lab/assets"
)

// TerrainEntry describes a single settingsHash row from verified build 27243501/26926980
// generated_planet_data.dl_bin, enriched with layout topology, biome template hash, and risk flags.
type TerrainEntry struct {
	SettingsHash          uint32  `json:"settingsHash"`
	InternalName          string  `json:"internalName"`
	Name                  *string `json:"name"`
	LowlandRegion         string  `json:"lowlandRegion"`
	HighlandRegion        string  `json:"highlandRegion"`
	Setup                 *string `json:"setup"`
	PlanetLayoutID        uint32  `json:"planetLayoutId"`
	PlanetType            int     `json:"planetType"`
	BiomeHash             uint32  `json:"biomeHash"`
	BiomeKey              string  `json:"biomeKey"`
	BiomeZH               string  `json:"biomeZH"`
	GameplayModifierCount int     `json:"gameplayModifierCount"`
	IsTemplate            bool    `json:"isTemplate"`
	IsDevOrTutorial       bool    `json:"isDevOrTutorial"`
	HasOperationTags      bool    `json:"hasOperationTags"`
	HasResourceOverrides  bool    `json:"hasResourceOverrides"`
	IsSpecialWorld        bool    `json:"isSpecialWorld"`
	InOfficialWarInfo     bool    `json:"inOfficialWarInfo"`
}

// PlanetName returns the source planet's English display name or internal name fallback.
func (e TerrainEntry) PlanetName() string {
	if e.Name != nil && strings.TrimSpace(*e.Name) != "" {
		return strings.TrimSpace(*e.Name)
	}
	return e.InternalName
}

// DisplayName formats the biome Chinese label paired with the source planet name.
func (e TerrainEntry) DisplayName() string {
	biome := strings.TrimSpace(e.BiomeZH)
	if biome == "" {
		biome = e.BiomeKey
	}
	name := e.PlanetName()
	if name == "" {
		return biome
	}
	if biome == "" {
		return name
	}
	return fmt.Sprintf("%s · %s", biome, name)
}

// SetupPath returns the setup asset path or empty string for abstract template rows.
func (e TerrainEntry) SetupPath() string {
	if e.Setup == nil {
		return ""
	}
	return *e.Setup
}

// TerrainCatalog holds all 438 verified terrain entries indexed by settingsHash.
type TerrainCatalog struct {
	Build             int                     `json:"build"`
	PlanetTableSHA256 string                  `json:"planetTableSha256"`
	Ordered           []TerrainEntry          `json:"planets"`
	byHash            map[uint32]TerrainEntry `json:"-"`
}

var (
	terrainOnce    sync.Once
	terrainCatalog *TerrainCatalog
)

// LoadTerrain returns the singleton embedded TerrainCatalog.
func LoadTerrain() *TerrainCatalog {
	terrainOnce.Do(func() {
		var cat TerrainCatalog
		if err := json.Unmarshal(assets.TerrainCatalogJSON, &cat); err != nil {
			cat.byHash = make(map[uint32]TerrainEntry)
			terrainCatalog = &cat
			return
		}
		cat.byHash = make(map[uint32]TerrainEntry, len(cat.Ordered))
		for _, entry := range cat.Ordered {
			if entry.SettingsHash > 0 {
				cat.byHash[entry.SettingsHash] = entry
			}
		}
		terrainCatalog = &cat
	})
	return terrainCatalog
}

// LayoutGroupNameZH maps each verified PlanetLayoutId territory graph to a short Chinese label.
func LayoutGroupNameZH(layoutID uint32) string {
	switch layoutID {
	case 0xB611DACC:
		return "沙荒/岩浆组"
	case 0x8B44C705:
		return "冰川/高原/绿洲组"
	case 0xED22EEFE:
		return "落叶林/苔原组"
	case 0x8A296155:
		return "火山/死寂丛林组"
	case 0xCE7369C5:
		return "针叶林/沼泽/裂隙组"
	case 0x3FF42A99:
		return "离子/异界丛林组"
	case 0x09CED25A:
		return "冻土荒原组"
	case 0xA8C9DF22:
		return "离子赤原组"
	case 0x47E0984C:
		return "幽灵沼泽组"
	case 0xF3B52DB1:
		return "超级地球独占"
	case 0x7DF35C33:
		return "赛博斯坦独占"
	case 0:
		return "未知布局"
	default:
		return fmt.Sprintf("布局 0x%08X", layoutID)
	}
}

// TerrainRiskLevel classifies multiplayer compatibility risk for a WarInfo terrain swap.
type TerrainRiskLevel int

const (
	TerrainRiskSafe TerrainRiskLevel = iota
	TerrainRiskCaution
	TerrainRiskHigh
	TerrainRiskBlocked
)

// TerrainSwapAssessment summarizes compatibility checks and warnings for swapping a planet's terrain.
type TerrainSwapAssessment struct {
	Risk             TerrainRiskLevel
	SameLayout       bool
	DuplicateHash    bool
	TargetHasRegions bool
	Badge            string
	Warnings         []string
}

// EvaluateTerrainSwap evaluates the risk of replacing planet's WarInfo settingsHash with target.
// liveHashes maps settingsHash -> count in the current live WarInfo (nil disables duplicate detection).
func EvaluateTerrainSwap(planet *Planet, target TerrainEntry, liveHashes map[uint32]int) TerrainSwapAssessment {
	var res TerrainSwapAssessment
	if target.IsTemplate {
		res.Risk = TerrainRiskBlocked
		res.Badge = "实验模板·默认拦截"
		res.Warnings = append(res.Warnings, "抽象基础模板行从未在官方 WarInfo 中作为 settingsHash 使用，默认禁止下发。")
		return res
	}

	var srcLayout uint32
	if planet != nil {
		srcLayout = planet.PlanetLayoutID
		if srcLayout == 0 && planet.SettingsHash != 0 {
			if orig, ok := LoadTerrain().ByHash(planet.SettingsHash); ok {
				srcLayout = orig.PlanetLayoutID
			}
		}
		res.TargetHasRegions = len(planet.Regions) > 0
	}
	res.SameLayout = srcLayout == 0 || srcLayout == target.PlanetLayoutID

	if liveHashes != nil {
		cnt := liveHashes[target.SettingsHash]
		if planet != nil && planet.SettingsHash == target.SettingsHash {
			cnt--
		}
		res.DuplicateHash = cnt > 0
	} else {
		res.DuplicateHash = target.InOfficialWarInfo && (planet == nil || planet.SettingsHash != target.SettingsHash)
	}

	switch {
	case target.IsDevOrTutorial:
		res.Risk = TerrainRiskHigh
		res.Badge = "开发/教学·需同步码"
		res.Warnings = append(res.Warnings, "该地形属于开发/教学/测试行，原版客机易因资源或规则不一致掉线。")
	case target.IsSpecialWorld:
		res.Risk = TerrainRiskHigh
		res.Badge = "特殊地形·需同步码"
		res.Warnings = append(res.Warnings, "该地形带有特殊世界/行动标签或资源覆盖，建议所有客机使用同步码。")
	case !res.SameLayout:
		res.Risk = TerrainRiskHigh
		res.Badge = "跨布局·需同步码"
		res.Warnings = append(res.Warnings, fmt.Sprintf("领土拓扑不同（%s → %s），原版路人客机极易掉线，强烈建议让客机粘贴同步码。",
			LayoutGroupNameZH(srcLayout), LayoutGroupNameZH(target.PlanetLayoutID)))
	case res.TargetHasRegions || res.DuplicateHash:
		res.Risk = TerrainRiskCaution
		if res.TargetHasRegions && res.DuplicateHash {
			res.Badge = "同布局·城市/复用"
		} else if res.TargetHasRegions {
			res.Badge = "同布局·注意城市"
		} else {
			res.Badge = "同布局·复用哈希"
		}
	default:
		res.Risk = TerrainRiskSafe
		res.Badge = "同布局·联机友好"
	}

	if res.TargetHasRegions {
		res.Warnings = append(res.Warnings, "目标星球含原生城市分区，进城行动可能引发主客机状态不一致，建议优先选野外行动或使用同步码。")
	}
	if res.DuplicateHash {
		res.Warnings = append(res.Warnings, "该 settingsHash 已被现役星图星球占用，建议优先选择未占用（隐藏/休眠）的同生态地形以避免冲突。")
	}
	if target.GameplayModifierCount > 0 {
		res.Warnings = append(res.Warnings, "该地形自带环境修饰器，未同步 WarInfo 的原版客机仍可能因关卡生成哈希不同而掉线。")
	}
	return res
}

// ByHash looks up a TerrainEntry by settingsHash.
func (c *TerrainCatalog) ByHash(hash uint32) (TerrainEntry, bool) {
	if c == nil || c.byHash == nil {
		return TerrainEntry{}, false
	}
	e, ok := c.byHash[hash]
	return e, ok
}

// RecommendedHashForBiome returns a preferred settingsHash for biomeKey.
// When preferUnused is true, non-template, non-dev, unused rows are prioritized.
func (c *TerrainCatalog) RecommendedHashForBiome(biomeKey string, preferUnused bool) (uint32, bool) {
	if c == nil {
		return 0, false
	}
	var fallback uint32
	for _, e := range c.Ordered {
		if e.BiomeKey != biomeKey || e.IsTemplate || e.IsDevOrTutorial {
			continue
		}
		if !preferUnused || !e.InOfficialWarInfo {
			return e.SettingsHash, true
		}
		if fallback == 0 {
			fallback = e.SettingsHash
		}
	}
	if fallback != 0 {
		return fallback, true
	}
	return 0, false
}
