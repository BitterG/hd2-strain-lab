package catalog

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"

	"hd2-strain-lab/assets"
)

// ArmoryWeapon describes a weapon or throwable entry from armory_catalog.json.
type ArmoryWeapon struct {
	ID     uint32 `json:"id"`
	Entity string `json:"entity"`
	Kind   string `json:"kind"` // "primary", "secondary", "throwable", "support"
	Code   string `json:"code"`
	Name   string `json:"name"`
	ZH     string `json:"zh"`
}

// IsUnlockable reports whether the weapon is a personal inventory item
// (primary, secondary, or throwable with a non-zero mixId).
func (w ArmoryWeapon) IsUnlockable() bool {
	return w.ID > 0 && (w.Kind == "primary" || w.Kind == "secondary" || w.Kind == "throwable")
}

// Model returns the model code used for series template matching, falling back to English name.
func (w ArmoryWeapon) Model() string {
	if c := strings.TrimSpace(w.Code); c != "" {
		return c
	}
	return strings.TrimSpace(w.Name)
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// DisplayName formats the Chinese display label with model code prefix when not already included.
func (w ArmoryWeapon) DisplayName() string {
	base := strings.TrimSpace(w.ZH)
	if base == "" {
		base = strings.TrimSpace(w.Name)
	}
	code := strings.TrimSpace(w.Code)
	includesCode := false
	if code != "" && len(base) >= len(code) && strings.EqualFold(base[:len(code)], code) {
		if len(base) == len(code) || !isASCIIAlphaNum(base[len(code)]) {
			includesCode = true
		}
	}
	var label string
	switch {
	case !includesCode && code != "" && base != "":
		label = code + " " + base
	case base != "":
		label = base
	case code != "":
		label = code
	default:
		label = "未命名武器"
	}
	return label
}

// KindLabelZH returns the Chinese category label for the weapon kind.
func (w ArmoryWeapon) KindLabelZH() string {
	switch w.Kind {
	case "primary":
		return "主武器"
	case "secondary":
		return "副武器"
	case "throwable":
		return "投掷物"
	default:
		return "支援武器"
	}
}

// ArmoryStratagem describes a stratagem entry from armory_catalog.json.
type ArmoryStratagem struct {
	ID      uint32   `json:"id"`
	Name    string   `json:"name"`
	ZH      string   `json:"zh"`
	Names   []string `json:"names"`
	CallIn  string   `json:"callIn"`
	Preview bool     `json:"preview"`
}

// IsPreviewable reports whether the stratagem is an experimental personal-preview entry (e.g. Buzzard).
func (s ArmoryStratagem) IsPreviewable() bool {
	return s.ID > 0 && s.Preview
}

// DisplayName returns the Chinese name, falling back to English name.
func (s ArmoryStratagem) DisplayName() string {
	if z := strings.TrimSpace(s.ZH); z != "" {
		return z
	}
	return strings.TrimSpace(s.Name)
}

// ArmoryCatalog holds the parsed armory_catalog.json reference tables for equipment unlock.
type ArmoryCatalog struct {
	WeaponBuild         string
	AttachmentBuild     string
	Weapons             []ArmoryWeapon
	UnlockableWeapons   []ArmoryWeapon
	WeaponsByID         map[uint32]ArmoryWeapon
	PrimaryCount        int
	SecondaryCount      int
	ThrowableCount      int
	Stratagems          []ArmoryStratagem
	PreviewStratagems   []ArmoryStratagem
	PreviewStratagemIDs []uint32
	PreviewStratagemSet map[uint32]bool
	StratagemsByID      map[uint32]ArmoryStratagem
	StratagemLicenses   []uint32
	ProgressionItemIDs  map[int][]uint32
	AttachmentUnlockIDs map[uint32][]uint32
}

type armoryCatalogRaw struct {
	WeaponBuild         string              `json:"weaponBuild"`
	AttachmentBuild     string              `json:"attachmentBuild"`
	Weapons             []ArmoryWeapon      `json:"weapons"`
	Stratagems          []ArmoryStratagem   `json:"stratagems"`
	StratagemLicenses   []uint32            `json:"stratagemLicenses"`
	ProgressionItemIDs  map[string][]uint32 `json:"progressionItemIds"`
	AttachmentUnlockIDs map[string][]uint32 `json:"attachmentUnlockIds"`
}

var (
	armoryOnce    sync.Once
	armoryCatalog *ArmoryCatalog
)

func dedupUint32NonZero(in []uint32) []uint32 {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[uint32]bool, len(in))
	out := make([]uint32, 0, len(in))
	for _, id := range in {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// LoadArmory returns the parsed embedded armory catalog singleton.
func LoadArmory() *ArmoryCatalog {
	armoryOnce.Do(func() {
		cat := &ArmoryCatalog{
			WeaponsByID:         make(map[uint32]ArmoryWeapon),
			PreviewStratagemSet: make(map[uint32]bool),
			StratagemsByID:      make(map[uint32]ArmoryStratagem),
			ProgressionItemIDs:  make(map[int][]uint32),
			AttachmentUnlockIDs: make(map[uint32][]uint32),
		}
		var raw armoryCatalogRaw
		if err := json.Unmarshal(assets.ArmoryCatalogJSON, &raw); err != nil {
			armoryCatalog = cat
			return
		}
		cat.WeaponBuild = raw.WeaponBuild
		cat.AttachmentBuild = raw.AttachmentBuild
		cat.Weapons = raw.Weapons
		cat.Stratagems = raw.Stratagems

		for _, w := range raw.Weapons {
			if !w.IsUnlockable() {
				continue
			}
			if _, exists := cat.WeaponsByID[w.ID]; exists {
				continue
			}
			cat.WeaponsByID[w.ID] = w
			cat.UnlockableWeapons = append(cat.UnlockableWeapons, w)
			switch w.Kind {
			case "primary":
				cat.PrimaryCount++
			case "secondary":
				cat.SecondaryCount++
			case "throwable":
				cat.ThrowableCount++
			}
		}

		for _, s := range raw.Stratagems {
			if s.ID == 0 {
				continue
			}
			if _, exists := cat.StratagemsByID[s.ID]; !exists {
				cat.StratagemsByID[s.ID] = s
			}
			if s.IsPreviewable() && !cat.PreviewStratagemSet[s.ID] {
				cat.PreviewStratagemSet[s.ID] = true
				cat.PreviewStratagems = append(cat.PreviewStratagems, s)
				cat.PreviewStratagemIDs = append(cat.PreviewStratagemIDs, s.ID)
			}
		}
		slices.Sort(cat.PreviewStratagemIDs)

		cat.StratagemLicenses = dedupUint32NonZero(raw.StratagemLicenses)

		for k, ids := range raw.ProgressionItemIDs {
			catID, err := strconv.Atoi(k)
			if err != nil {
				continue
			}
			if clean := dedupUint32NonZero(ids); len(clean) > 0 {
				cat.ProgressionItemIDs[catID] = clean
			}
		}
		if len(cat.StratagemLicenses) > 0 {
			cat.ProgressionItemIDs[11] = slices.Clone(cat.StratagemLicenses)
		}

		for k, ids := range raw.AttachmentUnlockIDs {
			parentID, err := strconv.ParseUint(k, 10, 32)
			if err != nil || parentID == 0 {
				continue
			}
			if clean := dedupUint32NonZero(ids); len(clean) > 0 {
				cat.AttachmentUnlockIDs[uint32(parentID)] = clean
			}
		}

		armoryCatalog = cat
	})
	return armoryCatalog
}
