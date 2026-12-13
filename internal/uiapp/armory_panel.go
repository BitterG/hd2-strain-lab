package uiapp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
)

type armoryListEntry struct {
	id             uint32
	kind           string
	name           string
	meta           string
	searchable     string
	bulkUnlocked   bool
	manualSelected bool
}

func (a *App) commitArmory(next config.ArmoryPlan) error {
	candidate := a.plan.Clone()
	candidate.Armory = next.Clone()
	return a.commitPlan(candidate)
}

func (a *App) toggleArmoryItem(id uint32) error {
	arm := a.plan.Armory.Clone()
	idx := slices.Index(arm.Items, id)
	if idx >= 0 {
		arm.Items = slices.Delete(arm.Items, idx, idx+1)
	} else {
		arm.Items = append(arm.Items, id)
		arm.Enabled = true
	}
	return a.commitArmory(arm)
}

func parseArmoryIDs(input string) ([]uint32, error) {
	fields := strings.FieldsFunc(input, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 {
		return nil, fmt.Errorf("请输入至少一个物品 ID（十进制或 0x 十六进制）")
	}
	seen := make(map[uint32]bool, len(fields))
	out := make([]uint32, 0, len(fields))
	for _, tok := range fields {
		v, err := strconv.ParseUint(tok, 0, 32)
		if err != nil || v == 0 {
			return nil, fmt.Errorf("无效的物品 ID: %s", tok)
		}
		id := uint32(v)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func (a *App) filteredArmoryEntries(cat *catalog.ArmoryCatalog) []armoryListEntry {
	manualSet := make(map[uint32]bool, len(a.plan.Armory.Items))
	for _, id := range a.plan.Armory.Items {
		manualSet[id] = true
	}
	arm := a.plan.Armory
	qTokens := strings.Fields(strings.ToLower(strings.TrimSpace(a.armoryQuery)))

	matchesQuery := func(searchable string) bool {
		if len(qTokens) == 0 {
			return true
		}
		compact := strings.ReplaceAll(searchable, " ", "")
		for _, tok := range qTokens {
			if !strings.Contains(searchable, tok) && !strings.Contains(compact, tok) {
				return false
			}
		}
		return true
	}

	entries := make([]armoryListEntry, 0, len(cat.UnlockableWeapons)+len(cat.PreviewStratagems))
	for _, w := range cat.UnlockableWeapons {
		switch a.armorySubFilter {
		case 1:
			if w.Kind != "primary" {
				continue
			}
		case 2:
			if w.Kind != "secondary" {
				continue
			}
		case 3:
			if w.Kind != "throwable" {
				continue
			}
		case 4:
			continue
		case 5:
			if !manualSet[w.ID] {
				continue
			}
		}
		hexID := fmt.Sprintf("0x%08X", w.ID)
		name := w.DisplayName()
		kindLbl := w.KindLabelZH()
		searchable := strings.ToLower(fmt.Sprintf("%s %s %s %s %s %d %s", name, w.Name, w.ZH, w.Code, kindLbl, w.ID, hexID))
		if !matchesQuery(searchable) {
			continue
		}
		bulk := arm.Enabled && ((w.Kind == "primary" && arm.UnlockPrimary) ||
			(w.Kind == "secondary" && arm.UnlockSecondary) ||
			(w.Kind == "throwable" && arm.UnlockThrowable))
		entries = append(entries, armoryListEntry{
			id:             w.ID,
			kind:           w.Kind,
			name:           name,
			meta:           fmt.Sprintf("%s · %s", kindLbl, hexID),
			searchable:     searchable,
			bulkUnlocked:   bulk,
			manualSelected: manualSet[w.ID],
		})
	}

	if a.armorySubFilter == 0 || a.armorySubFilter == 4 || a.armorySubFilter == 5 {
		for _, s := range cat.PreviewStratagems {
			if a.armorySubFilter == 5 && !manualSet[s.ID] {
				continue
			}
			hexID := fmt.Sprintf("0x%08X", s.ID)
			name := s.DisplayName()
			aliases := strings.Join(s.Names, " ")
			searchable := strings.ToLower(fmt.Sprintf("%s %s %s %s %s 实验性战备 秃鹫 %d %s", name, s.Name, s.ZH, s.CallIn, aliases, s.ID, hexID))
			if !matchesQuery(searchable) {
				continue
			}
			meta := fmt.Sprintf("实验性战备 · %s", hexID)
			if s.CallIn != "" {
				meta = fmt.Sprintf("实验性战备 · %s · %s", s.CallIn, hexID)
			}
			entries = append(entries, armoryListEntry{
				id:             s.ID,
				kind:           "stratagem",
				name:           name,
				meta:           meta,
				searchable:     searchable,
				bulkUnlocked:   arm.Enabled && arm.UnlockStratagems,
				manualSelected: manualSet[s.ID],
			})
		}
	}

	return entries
}

func (a *App) buildArmoryTab(c *ui.Context) {
	cat := catalog.LoadArmory()
	st := a.proxySrv.Stats()
	arm := a.plan.Armory

	ui.Scroll(c.Key("armory-scroll")).Grow(1).FillWidth().KeepScrollbars(true).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			// Card 1: Master switch & live delivery status
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					ui.Text(c, "本地军械库装备解锁").FontSize(a.fs(13)).Bold().TextColor(HD2Gold)
					switch {
					case arm.Enabled && arm.HasAnyUnlock() && st.Running && st.ArmoryInventoryHits > 0 && st.AppliedArmoryDigest == arm.Digest():
						ui.Box(c).Padding(2, 8).Radius(999).Background(GreenOK.Alpha(0.18)).Border(1, GreenOK).Children(func() {
							ui.Text(c, "已送达游戏").FontSize(a.fs(10)).Bold().TextColor(GreenOK)
						})
					case arm.Enabled && arm.HasAnyUnlock():
						ui.Box(c).Padding(2, 8).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.75)).Children(func() {
							ui.Text(c, "待重启游戏生效").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
						})
					default:
						ui.Box(c).Padding(2, 8).Radius(999).Background(TextMute.Alpha(0.18)).Children(func() {
							ui.Text(c, "未启用").FontSize(a.fs(10)).TextColor(TextDim)
						})
					}
				})

				enabled := arm.Enabled
				if ui.Checkbox(c.Key("arm-enable"), &enabled, "启用本地装备解锁（游戏启动登录读取目录与库存时生效）").Changed() {
					next := arm.Clone()
					next.Enabled = enabled
					if err := a.commitArmory(next); err != nil {
						c.Toast("保存失败: " + err.Error())
					} else if enabled {
						c.Toast("已启用本地装备解锁（请保持代理开启并重启游戏生效）")
					} else {
						c.Toast("已关闭本地装备解锁")
					}
				}

				ui.Text(c, "提示：物品目录与库存仅在游戏启动登录时读取一次。修改装备解锁方案后，请保持代理开启并完全重启游戏生效；仅影响本机军械库预览。").FontSize(a.fs(10.5)).TextColor(TextMute)

				if !st.Running && arm.Enabled && arm.HasAnyUnlock() {
					ui.Text(c, "当前代理尚未启动：请切到「代理下发与连接」点击启动代理后再从 Steam 启动游戏。").FontSize(a.fs(10.5)).TextColor(ColorTerminids)
				}
				if st.ArmoryInventoryHits > 0 || st.ArmoryItemsHits > 0 {
					statusLine := fmt.Sprintf("本次会话库存已注入 +%d 项 · 目录补齐 +%d 项", st.ArmoryInventoryAdded, st.ArmoryItemsAdded)
					if st.ArmoryMissingTemplates > 0 {
						statusLine += fmt.Sprintf("（%d 项缺少模板）", st.ArmoryMissingTemplates)
					}
					ui.Text(c, statusLine).FontSize(a.fs(10.5)).TextColor(CyanBright)
				}

				ui.Row(c).Gap(6).Children(func() {
					if ui.PrimaryButton(c.Key("arm-unlock-all-core"), "一键全开六大类").Grow(1).Clicked() {
						next := arm.Clone()
						next.Enabled = true
						next.UnlockPrimary = true
						next.UnlockSecondary = true
						next.UnlockThrowable = true
						next.UnlockStratagems = true
						next.UnlockArmor = true
						next.UnlockBoosters = true
						if err := a.commitArmory(next); err != nil {
							c.Toast("保存失败: " + err.Error())
						} else {
							c.Toast("已开启主武器/副武器/投掷物/战备/护甲/强化全部解锁")
						}
					}
					if ui.Button(c.Key("arm-clear-all"), "清空并关闭").Grow(1).Clicked() {
						if err := a.commitArmory(config.ArmoryPlan{}); err != nil {
							c.Toast("重置失败: " + err.Error())
						} else {
							c.Toast("已关闭并清空装备解锁")
						}
					}
				})
			})

			// Card 2: Bulk category toggles (6 core categories + weapon attachments companion)
			ui.Column(c).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Text(c, "按分类批量解锁").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)

				next := arm.Clone()
				changed := false
				autoEnable := false

				pVal := next.UnlockPrimary
				if ui.Checkbox(c.Key("arm-cat-primary"), &pVal, fmt.Sprintf("主武器 (全部 %d 把)", cat.PrimaryCount)).Changed() {
					next.UnlockPrimary = pVal
					changed = true
					if pVal {
						autoEnable = true
					}
				}
				sVal := next.UnlockSecondary
				if ui.Checkbox(c.Key("arm-cat-secondary"), &sVal, fmt.Sprintf("副武器 (全部 %d 把)", cat.SecondaryCount)).Changed() {
					next.UnlockSecondary = sVal
					changed = true
					if sVal {
						autoEnable = true
					}
				}
				tVal := next.UnlockThrowable
				if ui.Checkbox(c.Key("arm-cat-throwable"), &tVal, fmt.Sprintf("投掷物 (全部 %d 种)", cat.ThrowableCount)).Changed() {
					next.UnlockThrowable = tVal
					changed = true
					if tVal {
						autoEnable = true
					}
				}
				stVal := next.UnlockStratagems
				if ui.Checkbox(c.Key("arm-cat-stratagems"), &stVal, fmt.Sprintf("战备 (全部 %d 项许可 + %d 项秃鹫系列)", len(cat.StratagemLicenses), len(cat.PreviewStratagems))).Changed() {
					next.UnlockStratagems = stVal
					changed = true
					if stVal {
						autoEnable = true
					}
				}
				arVal := next.UnlockArmor
				if ui.Checkbox(c.Key("arm-cat-armor"), &arVal, fmt.Sprintf("护甲 (全部护甲 / 头盔 / 披风，%d 项)", len(cat.ProgressionItemIDs[3]))).Changed() {
					next.UnlockArmor = arVal
					changed = true
					if arVal {
						autoEnable = true
					}
				}
				bVal := next.UnlockBoosters
				if ui.Checkbox(c.Key("arm-cat-boosters"), &bVal, fmt.Sprintf("强化 (全部强化增益，%d 项)", len(cat.ProgressionItemIDs[5]))).Changed() {
					next.UnlockBoosters = bVal
					changed = true
					if bVal {
						autoEnable = true
					}
				}

				ui.Divider(c)

				attVal := next.UnlockAttachments
				if ui.Checkbox(c.Key("arm-cat-attachments"), &attVal, "全部武器配件 (解锁主/副武器改装配件许可)").Changed() {
					next.UnlockAttachments = attVal
					changed = true
					if attVal {
						autoEnable = true
					}
				}

				if changed {
					if autoEnable {
						next.Enabled = true
					}
					if err := a.commitArmory(next); err != nil {
						c.Toast("保存装备解锁方案失败: " + err.Error())
					}
				}
			})

			// Card 3: Individual equipment search & multi-select + custom mixId input
			ui.Column(c).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "单件装备自选 (%d 项已自选)", len(arm.Items)).FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
					if len(arm.Items) > 0 {
						if ui.Button(c.Key("arm-clr-items"), "清空自选").Clicked() {
							next := arm.Clone()
							next.Items = nil
							if err := a.commitArmory(next); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已清空单件自选装备")
							}
						}
					}
				})

				ui.SearchField(c.Key("arm-search"), &a.armoryQuery).Placeholder("搜索中文 / 英文 / 型号 (如 AR-23) / 0xID").FillWidth().Shrink(0)

				filters := []struct {
					id    int
					label string
				}{
					{0, "全部装备"},
					{1, "主武器"},
					{2, "副武器"},
					{3, "投掷物"},
					{4, "实验性战备"},
					{5, fmt.Sprintf("已自选 (%d)", len(arm.Items))},
				}
				ui.Row(c).Wrap().Gap(4).Children(func() {
					for _, f := range filters {
						active := a.armorySubFilter == f.id
						chip := ui.Box(c.Key(fmt.Sprintf("arm-f-%d", f.id))).Padding(2, 7).Radius(999).Cursor(ui.CursorPointer)
						if active {
							chip.Background(HD2GoldDim).Border(1, HD2Gold)
						} else {
							chip.Background(BgMid).Border(1, BorderSub)
						}
						chip.Children(func() {
							col := TextDim
							if active {
								col = HD2Gold
							}
							ui.Text(c, f.label).FontSize(a.fs(10)).TextColor(col)
						})
						if chip.Clicked() {
							a.armorySubFilter = f.id
						}
					}
				})

				rows := a.filteredArmoryEntries(cat)
				if len(rows) == 0 {
					ui.Box(c).Height(64).FillWidth().Center().Radius(6).Background(BgDeep).Border(1, BorderSub).Children(func() {
						ui.Text(c, "没有匹配的装备条目").FontSize(a.fs(11)).TextColor(TextMute)
					})
				} else {
					list := ui.List(c.Key("arm-item-list"), &a.armoryListState, len(rows)).
						Height(250 * a.panelScale(1.0, 1.2)).FillWidth().KeepScrollbars(true)
					list.ItemKey(func(i int) any { return rows[i].id }).
						Rows(func(row ui.ListRow) {
							ent := rows[row.Index]
							r := ui.Row(row.Context).FillWidth().Padding(5, 8).Gap(8).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
							if ent.manualSelected {
								r.Background(ui.RGBA(81, 217, 199, 0.14)).Border(1, CyanActive.Alpha(0.65))
							} else if ent.bulkUnlocked {
								r.Background(GreenOK.Alpha(0.10)).Border(1, GreenOK.Alpha(0.35))
							} else if row.Hovered() {
								r.Background(BgCardHover)
							}
							r.Children(func() {
								box := ui.Box(row.Context).Size(15, 15).Radius(4).Center().Shrink(0)
								if ent.manualSelected {
									box.Background(CyanActive)
									box.Children(func() {
										ui.Text(row.Context, "✓").FontSize(a.fs(10.5)).Bold().TextColor(BgDeep)
									})
								} else if ent.bulkUnlocked {
									box.Background(GreenOK.Alpha(0.75))
									box.Children(func() {
										ui.Text(row.Context, "✓").FontSize(a.fs(10.5)).Bold().TextColor(BgDeep)
									})
								} else {
									box.Border(1, TextMute)
								}
								ui.Column(row.Context).Grow(1).Gap(1).Children(func() {
									ui.Row(row.Context).AlignItems(ui.Center).Gap(5).Children(func() {
										ui.Text(row.Context, ent.name).FontSize(a.fs(11.5)).TextColor(TextPrimary)
										if ent.bulkUnlocked && !ent.manualSelected {
											ui.Text(row.Context, "[整类已开]").FontSize(a.fs(9.5)).TextColor(GreenOK)
										}
									})
									ui.Text(row.Context, ent.meta).FontSize(a.fs(10)).TextColor(TextMute)
								})
							})
							if r.Clicked() {
								if err := a.toggleArmoryItem(ent.id); err != nil {
									c.Toast(err.Error())
								}
							}
						})
				}

				ui.Divider(c)

				ui.Text(c, "补充自定义物品 mixId（可选，支持十进制或 0x 十六进制）").FontSize(a.fs(10.5)).TextColor(TextDim)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("arm-custom-input"), &a.armoryCustomIDInput).
						Placeholder("如 0x7DE53646, 2112173638").Grow(1)
					if ui.Button(c.Key("arm-custom-add"), "添加").Clicked() {
						ids, err := parseArmoryIDs(a.armoryCustomIDInput)
						if err != nil {
							c.Toast(err.Error())
						} else {
							next := arm.Clone()
							next.Enabled = true
							next.Items = append(next.Items, ids...)
							if err := a.commitArmory(next); err != nil {
								c.Toast(err.Error())
							} else {
								a.armoryCustomIDInput = ""
								c.Toast(fmt.Sprintf("已添加 %d 个自定义装备 ID", len(ids)))
							}
						}
					}
				})

				// Render chips for custom IDs not covered by weapons or preview stratagems so they can be removed.
				var customIDs []uint32
				for _, id := range arm.Items {
					if _, isW := cat.WeaponsByID[id]; isW {
						continue
					}
					if cat.PreviewStratagemSet[id] {
						continue
					}
					customIDs = append(customIDs, id)
				}
				if len(customIDs) > 0 {
					ui.Row(c).Wrap().Gap(4).Children(func() {
						for _, id := range customIDs {
							cid := id
							pill := ui.Box(c.Key(fmt.Sprintf("arm-cid-%d", cid))).Padding(2, 7).Radius(999).
								Background(BgMid).Border(1, CyanActive.Alpha(0.55)).Cursor(ui.CursorPointer).Children(func() {
								ui.Textf(c, "0x%08X ×", cid).FontSize(a.fs(10)).TextColor(CyanBright)
							})
							if pill.Clicked() {
								if err := a.toggleArmoryItem(cid); err != nil {
									c.Toast(err.Error())
								}
							}
						}
					})
				}
			})
		})
	})
}
