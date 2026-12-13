package proxy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
)

const (
	// defaultArmoryStratagemTemplate is Eagle Airstrike (0x49CFDA04), the preferred live
	// equippable cat-10 stratagem template for personal Armory preview unlocks.
	defaultArmoryStratagemTemplate uint32 = 0x49CFDA04
)

var (
	preferredWeaponTemplates = map[uint32]uint32{
		0x7DE53646: 0xE673DCC8,
		0x7349AF9A: 0x7C816371,
		0xC9F609BA: 0xA7977F98,
	}
	defaultWeaponTemplates = map[string]uint32{
		"primary":   0xAA035309,
		"secondary": 0xA7977F98,
		"throwable": 0xBE376EA8,
	}
	armoryPreviewCategories = map[int]bool{
		0:  true,
		1:  true,
		3:  true,
		4:  true,
		5:  true,
		7:  true,
		8:  true,
		9:  true,
		11: true,
		23: true,
	}
	weaponSeriesRe = regexp.MustCompile(`^([A-Z0-9/]+)-(\d+)`)
)

func weaponSeries(model string) (string, string) {
	m := weaponSeriesRe.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(model)))
	if len(m) == 3 {
		return m[1], m[2]
	}
	return "", ""
}

func unwrapProgressionRows(doc any) (rows []any, wrapper map[string]any, isWrapped bool, err error) {
	if m, ok := asMap(doc); ok {
		r, okRows := asSlice(m["items"])
		if !okRows {
			return nil, nil, false, fmt.Errorf("物品目录对象缺少 items 数组")
		}
		rows = r
		wrapper = m
		isWrapped = true
	} else {
		r, okRows := asSlice(doc)
		if !okRows {
			return nil, nil, false, fmt.Errorf("物品目录结构不兼容")
		}
		rows = r
	}
	for _, item := range rows {
		if _, ok := asMap(item); !ok {
			return nil, nil, false, fmt.Errorf("物品目录条目格式不兼容")
		}
	}
	return rows, wrapper, isWrapped, nil
}

// ExtractProgressionIDs indexes live /api/Progression/items rows by progressionCategory,
// grouping category-2 attachment licenses by their parent weapon mixId.
func ExtractProgressionIDs(raw []byte) (map[int][]uint32, map[uint32][]uint32, error) {
	doc, err := decodeJSONAny(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("物品目录 JSON 解析失败: %w", err)
	}
	rows, _, _, err := unwrapProgressionRows(doc)
	if err != nil {
		return nil, nil, err
	}
	items := make(map[int][]uint32)
	attachments := make(map[uint32][]uint32)
	for _, r := range rows {
		rm, ok := asMap(r)
		if !ok {
			continue
		}
		cat, okCat := asInt(rm["progressionCategory"])
		mixID, okMix := asUint32(rm["mixId"])
		if !okCat || !okMix || mixID == 0 {
			continue
		}
		if cat == 2 {
			if parentID, okP := asUint32(rm["parentId"]); okP && parentID > 0 {
				attachments[parentID] = append(attachments[parentID], mixID)
			}
		} else if armoryPreviewCategories[cat] {
			items[cat] = append(items[cat], mixID)
		}
	}
	return items, attachments, nil
}

type weaponTemplateCandidate struct {
	itemID uint32
	prefix string
	num    string
	row    map[string]any
}

func betterWeaponTemplate(a, b weaponTemplateCandidate, preferred uint32, seriesPrefix, seriesNum string, defaultID uint32) bool {
	boolRank := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	rankA := [4]int{
		boolRank(preferred != 0 && a.itemID == preferred),
		boolRank(seriesPrefix != "" && a.prefix == seriesPrefix && a.num == seriesNum),
		boolRank(seriesPrefix != "" && a.prefix == seriesPrefix),
		boolRank(a.itemID == defaultID),
	}
	rankB := [4]int{
		boolRank(preferred != 0 && b.itemID == preferred),
		boolRank(seriesPrefix != "" && b.prefix == seriesPrefix && b.num == seriesNum),
		boolRank(seriesPrefix != "" && b.prefix == seriesPrefix),
		boolRank(b.itemID == defaultID),
	}
	for i := range rankA {
		if rankA[i] != rankB[i] {
			return rankA[i] > rankB[i]
		}
	}
	return a.itemID < b.itemID
}

type stratagemTemplateCandidate struct {
	itemID        uint32
	isConsumable  bool
	freeLevelZero bool
	row           map[string]any
}

func betterStratagemTemplate(a, b stratagemTemplateCandidate) bool {
	boolRank := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	rankA := [3]int{
		boolRank(a.itemID == defaultArmoryStratagemTemplate),
		boolRank(a.isConsumable),
		boolRank(a.freeLevelZero),
	}
	rankB := [3]int{
		boolRank(b.itemID == defaultArmoryStratagemTemplate),
		boolRank(b.isConsumable),
		boolRank(b.freeLevelZero),
	}
	for i := range rankA {
		if rankA[i] != rankB[i] {
			return rankA[i] > rankB[i]
		}
	}
	return a.itemID < b.itemID
}

// RewriteArmoryCatalog clones missing selected weapon and preview stratagem definitions
// into GET /api/Progression/items using only original live rows as templates.
func RewriteArmoryCatalog(raw []byte, armory config.ArmoryPlan, cat *catalog.ArmoryCatalog) ([]byte, int, int, error) {
	norm, err := config.NormalizeArmory(config.Plan{Schema: 2, Armory: armory})
	if err != nil {
		return raw, 0, 0, err
	}
	if !norm.Enabled || cat == nil {
		return raw, 0, 0, nil
	}

	selectedWeapons := make(map[uint32]bool)
	for _, w := range cat.UnlockableWeapons {
		if (w.Kind == "primary" && norm.UnlockPrimary) ||
			(w.Kind == "secondary" && norm.UnlockSecondary) ||
			(w.Kind == "throwable" && norm.UnlockThrowable) {
			selectedWeapons[w.ID] = true
		}
	}
	for _, id := range norm.Items {
		if _, ok := cat.WeaponsByID[id]; ok {
			selectedWeapons[id] = true
		}
	}

	selectedStratagems := make(map[uint32]bool)
	if norm.UnlockStratagems {
		for _, sid := range cat.PreviewStratagemIDs {
			selectedStratagems[sid] = true
		}
	} else {
		for _, id := range norm.Items {
			if cat.PreviewStratagemSet[id] {
				selectedStratagems[id] = true
			}
		}
	}

	if len(selectedWeapons) == 0 && len(selectedStratagems) == 0 {
		return raw, 0, 0, nil
	}

	doc, err := decodeJSONAny(raw)
	if err != nil {
		return raw, 0, 0, fmt.Errorf("物品目录 JSON 解析失败: %w", err)
	}
	copied := deepCopyJSON(doc)
	rows, wrapper, isWrapped, err := unwrapProgressionRows(copied)
	if err != nil {
		return raw, 0, 0, err
	}

	// Index original rows only so synthetic additions never act as templates.
	existingIDs := make(map[uint32]bool, len(rows)*2)
	templatesByKind := make(map[string][]weaponTemplateCandidate, 3)
	var stratCands []stratagemTemplateCandidate

	for _, r := range rows {
		rm := r.(map[string]any)
		itemID, okI := asUint32(rm["itemId"])
		mixID, okM := asUint32(rm["mixId"])
		if okI && itemID > 0 {
			existingIDs[itemID] = true
		}
		if okM && mixID > 0 {
			existingIDs[mixID] = true
		}
		if okI && okM && itemID > 0 && itemID == mixID {
			if w, okW := cat.WeaponsByID[itemID]; okW {
				pre, num := weaponSeries(w.Model())
				templatesByKind[w.Kind] = append(templatesByKind[w.Kind], weaponTemplateCandidate{
					itemID: itemID,
					prefix: pre,
					num:    num,
					row:    rm,
				})
			}
		}
		if catID, okCat := asInt(rm["progressionCategory"]); okCat && catID == StratagemProgressionCategory &&
			okI && okM && itemID > 0 && mixID > 0 && !cat.PreviewStratagemSet[itemID] {
			cons, _ := rm["isConsumable"].(bool)
			freeLvlZero := false
			if lvl, okL := asInt(rm["requiredLevel"]); okL && lvl == 0 {
				if bp, okBP := asSlice(rm["buyPrice"]); okBP && len(bp) == 0 {
					freeLvlZero = true
				}
			}
			stratCands = append(stratCands, stratagemTemplateCandidate{
				itemID:        itemID,
				isConsumable:  cons,
				freeLevelZero: freeLvlZero,
				row:           rm,
			})
		}
	}

	added := 0
	missing := 0

	// 1. Missing selected weapons
	neededWeapons := make([]uint32, 0, len(selectedWeapons))
	for id := range selectedWeapons {
		if !existingIDs[id] {
			neededWeapons = append(neededWeapons, id)
		}
	}
	slices.Sort(neededWeapons)
	for _, targetID := range neededWeapons {
		w := cat.WeaponsByID[targetID]
		cands := templatesByKind[w.Kind]
		if len(cands) == 0 {
			missing++
			continue
		}
		sPre, sNum := weaponSeries(w.Model())
		preferred := preferredWeaponTemplates[targetID]
		defaultID := defaultWeaponTemplates[w.Kind]
		best := cands[0]
		for _, cand := range cands[1:] {
			if betterWeaponTemplate(cand, best, preferred, sPre, sNum, defaultID) {
				best = cand
			}
		}
		cloned := deepCopyJSON(best.row).(map[string]any)
		cloned["itemId"] = targetID
		cloned["mixId"] = targetID
		rows = append(rows, cloned)
		existingIDs[targetID] = true
		added++
	}

	// 2. Missing selected experimental preview stratagems (Buzzard strikes)
	neededStrats := make([]uint32, 0, len(selectedStratagems))
	for sid := range selectedStratagems {
		if !existingIDs[sid] {
			neededStrats = append(neededStrats, sid)
		}
	}
	slices.Sort(neededStrats)
	if len(neededStrats) > 0 {
		if len(stratCands) == 0 {
			missing += len(neededStrats)
		} else {
			best := stratCands[0]
			for _, cand := range stratCands[1:] {
				if betterStratagemTemplate(cand, best) {
					best = cand
				}
			}
			for _, sid := range neededStrats {
				cloned := deepCopyJSON(best.row).(map[string]any)
				cloned["itemId"] = sid
				cloned["mixId"] = sid
				// Clear ship-module upgrade tags (e.g. Eagle +1 use) so Buzzard Mini-Nuke uses stay accurate.
				cloned["tags"] = []any{}
				rows = append(rows, cloned)
				existingIDs[sid] = true
				added++
			}
			// Ensure companion Buzzard Rearm is registered even when extended temporary stratagems are disabled.
			if !existingIDs[BuzzardRearmItemID] {
				rearm := deepCopyJSON(best.row).(map[string]any)
				delete(rearm, "parentId")
				rearm["itemId"] = BuzzardRearmItemID
				rearm["mixId"] = BuzzardRearmItemID
				rearm["isConsumable"] = false
				rearm["requiredLevel"] = 0
				rearm["progressionCategory"] = StratagemProgressionCategory
				rearm["tags"] = []any{}
				rearm["requiredItems"] = []any{}
				rearm["buyPrice"] = []any{}
				rearm["sellPrice"] = []any{}
				rows = append(rows, rearm)
				existingIDs[BuzzardRearmItemID] = true
				added++
			}
		}
	}

	if added == 0 {
		return raw, 0, missing, nil
	}

	var outBytes []byte
	if isWrapped {
		wrapper["items"] = rows
		outBytes, err = json.Marshal(wrapper)
	} else {
		outBytes, err = json.Marshal(rows)
	}
	if err != nil {
		return raw, 0, missing, err
	}
	return outBytes, added, missing, nil
}

// RewriteArmoryInventory injects unlocked equipment mixIds into GET /api/Progression/inventory
// without modifying owned items or any other top-level inventory fields.
func RewriteArmoryInventory(raw []byte, armory config.ArmoryPlan, cat *catalog.ArmoryCatalog, itemIDs map[int][]uint32, attachmentIDs map[uint32][]uint32) ([]byte, int, error) {
	norm, err := config.NormalizeArmory(config.Plan{Schema: 2, Armory: armory})
	if err != nil {
		return raw, 0, err
	}
	if !norm.Enabled || cat == nil {
		return raw, 0, nil
	}
	if itemIDs == nil {
		itemIDs = cat.ProgressionItemIDs
	}
	if attachmentIDs == nil {
		attachmentIDs = cat.AttachmentUnlockIDs
	}

	doc, err := decodeJSONObject(raw)
	if err != nil {
		return raw, 0, fmt.Errorf("库存 JSON 解析失败: %w", err)
	}
	copied := deepCopyJSON(doc).(map[string]any)
	itemsSlice, ok := asSlice(copied["items"])
	if !ok {
		return raw, 0, fmt.Errorf("库存响应缺少 items 数组")
	}

	owned := make(map[uint32]bool, len(itemsSlice))
	for _, r := range itemsSlice {
		rm, okM := asMap(r)
		if !okM {
			return raw, 0, fmt.Errorf("库存条目格式不兼容")
		}
		mixID, okID := asUint32(rm["mixId"])
		if !okID {
			return raw, 0, fmt.Errorf("库存条目缺少有效 mixId")
		}
		owned[mixID] = true
	}

	added := 0
	addMix := func(id uint32) {
		if id == 0 || owned[id] {
			return
		}
		owned[id] = true
		itemsSlice = append(itemsSlice, map[string]any{
			"mixId":        id,
			"amount":       1,
			"isDiscovered": false,
		})
		added++
	}

	// 1. Manually selected items
	for _, id := range norm.Items {
		addMix(id)
	}

	// 2. Weapons (primary / secondary / throwable)
	for _, w := range cat.UnlockableWeapons {
		if (w.Kind == "primary" && norm.UnlockPrimary) ||
			(w.Kind == "secondary" && norm.UnlockSecondary) ||
			(w.Kind == "throwable" && norm.UnlockThrowable) {
			addMix(w.ID)
		}
	}
	if norm.UnlockPrimary && norm.UnlockSecondary && norm.UnlockThrowable {
		for _, id := range itemIDs[1] {
			addMix(id)
		}
	}

	// 3. Stratagems (cat-11 licenses + preview Buzzard strikes)
	if norm.UnlockStratagems {
		for _, id := range itemIDs[11] {
			addMix(id)
		}
		for _, id := range cat.PreviewStratagemIDs {
			addMix(id)
		}
	}

	// 4. Armor, helmets & capes (progressionCategory 3)
	if norm.UnlockArmor {
		for _, id := range itemIDs[3] {
			addMix(id)
		}
	}

	// 5. Boosters (progressionCategory 5)
	if norm.UnlockBoosters {
		for _, id := range itemIDs[5] {
			addMix(id)
		}
	}

	// 6. Weapon attachments (progressionCategory 2)
	if norm.UnlockAttachments && len(attachmentIDs) > 0 {
		parents := make([]uint32, 0, len(attachmentIDs))
		for p := range attachmentIDs {
			parents = append(parents, p)
		}
		slices.Sort(parents)
		for _, p := range parents {
			for _, id := range attachmentIDs[p] {
				addMix(id)
			}
		}
	}

	if added == 0 {
		return raw, 0, nil
	}

	copied["items"] = itemsSlice
	outBytes, err := json.Marshal(copied)
	if err != nil {
		return raw, 0, err
	}
	return outBytes, added, nil
}
