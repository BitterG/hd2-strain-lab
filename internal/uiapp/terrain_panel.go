package uiapp

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
)

func (a *App) commitTerrain(next config.TerrainPlan) error {
	candidate := a.plan.Clone()
	candidate.Terrain = next.Clone()
	return a.commitPlan(candidate)
}

func (a *App) applyTerrainToSelection(source catalog.TerrainEntry) error {
	if len(a.selectedIDs) == 0 {
		return fmt.Errorf("请先在左侧或星图选中一颗星球")
	}
	next := a.plan.Terrain.Clone()
	next.Enabled = true
	byPlanet := make(map[int]config.TerrainOverride, len(next.Overrides)+len(a.selectedIDs))
	for _, ov := range next.Overrides {
		byPlanet[ov.Planet] = ov
	}
	for _, pid := range a.selectedIDs {
		var expected uint32
		if pl := a.galaxy.PlanetsByID[pid]; pl != nil {
			expected = pl.SettingsHash
		}
		if expected != 0 && expected == source.SettingsHash {
			delete(byPlanet, pid)
			continue
		}
		byPlanet[pid] = config.TerrainOverride{
			Planet:               pid,
			SourceSettingsHash:   source.SettingsHash,
			ExpectedSettingsHash: expected,
			Note:                 source.PlanetName(),
		}
	}
	next.Overrides = next.Overrides[:0]
	for _, ov := range byPlanet {
		next.Overrides = append(next.Overrides, ov)
	}
	slices.SortFunc(next.Overrides, func(x, y config.TerrainOverride) int {
		return x.Planet - y.Planet
	})
	return a.commitTerrain(next)
}

func (a *App) removeTerrainOverride(planetID int) error {
	next := a.plan.Terrain.Clone()
	kept := make([]config.TerrainOverride, 0, len(next.Overrides))
	for _, ov := range next.Overrides {
		if ov.Planet != planetID {
			kept = append(kept, ov)
		}
	}
	next.Overrides = kept
	return a.commitTerrain(next)
}

func (a *App) applyTerrainSyncCode(raw string) (int, error) {
	decoded, err := config.DecodeTerrainSyncCode(raw)
	if err != nil {
		return 0, err
	}
	if err := a.commitTerrain(decoded); err != nil {
		return 0, err
	}
	return len(decoded.Overrides), nil
}

func (a *App) liveSettingsHashCounts() map[uint32]int {
	counts := make(map[uint32]int, len(a.galaxy.Planets))
	for _, p := range a.galaxy.Planets {
		if p.SettingsHash != 0 {
			counts[p.SettingsHash]++
		}
	}
	return counts
}

type terrainCandidateRow struct {
	entry  catalog.TerrainEntry
	assess catalog.TerrainSwapAssessment
}

func (a *App) filteredTerrainCandidates(selected *catalog.Planet, cat *catalog.TerrainCatalog, liveHashes map[uint32]int) []terrainCandidateRow {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(a.terrainQuery)))
	allowTemplates := a.plan.Terrain.AllowExperimental
	rows := make([]terrainCandidateRow, 0, len(cat.Ordered))
	for _, entry := range cat.Ordered {
		if entry.IsTemplate && !allowTemplates {
			continue
		}
		if selected != nil && selected.SettingsHash != 0 && entry.SettingsHash == selected.SettingsHash {
			continue
		}
		assess := catalog.EvaluateTerrainSwap(selected, entry, liveHashes)
		switch a.terrainSubFilter {
		case 0: // 同布局兼容(推荐)
			if entry.IsTemplate || entry.IsDevOrTutorial || entry.IsSpecialWorld || !assess.SameLayout {
				continue
			}
		case 1: // 隐藏未启用
			if entry.IsTemplate || entry.InOfficialWarInfo {
				continue
			}
		case 2: // 全部可用
			if entry.IsTemplate && !allowTemplates {
				continue
			}
		case 3: // 特殊/开发
			if !entry.IsSpecialWorld && !entry.IsDevOrTutorial && !entry.IsTemplate {
				continue
			}
		}
		if len(tokens) > 0 {
			hexH := fmt.Sprintf("0x%08x", entry.SettingsHash)
			searchable := strings.ToLower(fmt.Sprintf("%s %s %s %s %s %s %s %d %s",
				entry.BiomeZH, entry.BiomeKey, entry.PlanetName(), entry.InternalName,
				entry.LowlandRegion, entry.SetupPath(), catalog.LayoutGroupNameZH(entry.PlanetLayoutID),
				entry.SettingsHash, hexH))
			ok := true
			for _, tok := range tokens {
				if !strings.Contains(searchable, tok) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		rows = append(rows, terrainCandidateRow{entry: entry, assess: assess})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := rows[i], rows[j]
		if ri.assess.Risk != rj.assess.Risk {
			return ri.assess.Risk < rj.assess.Risk
		}
		if ri.entry.InOfficialWarInfo != rj.entry.InOfficialWarInfo {
			return !ri.entry.InOfficialWarInfo
		}
		if ri.entry.BiomeZH != rj.entry.BiomeZH {
			return ri.entry.BiomeZH < rj.entry.BiomeZH
		}
		return ri.entry.PlanetName() < rj.entry.PlanetName()
	})
	return rows
}

func terrainRiskColor(r catalog.TerrainRiskLevel) ui.Color {
	switch r {
	case catalog.TerrainRiskSafe:
		return GreenOK
	case catalog.TerrainRiskCaution:
		return HD2Gold
	case catalog.TerrainRiskHigh:
		return ColorTerminids
	default:
		return RedDanger
	}
}

func (a *App) buildTerrainTab(c *ui.Context) {
	cat := catalog.LoadTerrain()
	st := a.proxySrv.Stats()
	tp := a.plan.Terrain
	liveHashes := a.liveSettingsHashCounts()

	var primary *catalog.Planet
	if len(a.selectedIDs) > 0 {
		primary = a.galaxy.PlanetsByID[a.selectedIDs[0]]
	}

	ui.Scroll(c.Key("terrain-scroll")).Grow(1).FillWidth().KeepScrollbars(true).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			// Card 1: Master switch & WarInfo delivery status
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					ui.Text(c, "星球地形地貌替换（WarInfo）").FontSize(a.fs(13)).Bold().TextColor(HD2Gold)
					switch {
					case tp.Enabled && tp.HasAnyOverride() && st.Running && st.WarInfoHits > 0 && st.AppliedTerrainDigest == tp.Digest():
						ui.Box(c).Padding(2, 8).Radius(999).Background(GreenOK.Alpha(0.18)).Border(1, GreenOK).Children(func() {
							ui.Text(c, "已送达游戏").FontSize(a.fs(10)).Bold().TextColor(GreenOK)
						})
					case tp.Enabled && tp.HasAnyOverride():
						ui.Box(c).Padding(2, 8).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.75)).Children(func() {
							ui.Text(c, "待重启游戏生效").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
						})
					default:
						ui.Box(c).Padding(2, 8).Radius(999).Background(TextMute.Alpha(0.18)).Children(func() {
							ui.Text(c, "未启用").FontSize(a.fs(10)).TextColor(TextDim)
						})
					}
				})

				enabled := tp.Enabled
				if ui.Checkbox(c.Key("ter-enable"), &enabled, "启用星球地形地貌替换（登录读取 WarInfo 时生效）").Changed() {
					next := tp.Clone()
					next.Enabled = enabled
					if err := a.commitTerrain(next); err != nil {
						c.Toast("保存失败: " + err.Error())
					} else if enabled {
						c.Toast("已启用地形地貌替换（保持代理开启并重启游戏生效）")
					} else {
						c.Toast("已关闭地形地貌替换")
					}
				}

				syncBiome := !tp.KeepOriginalBiomeID
				if ui.Checkbox(c.Key("ter-sync-biome"), &syncBiome, "同步更新 planetBiomeId32（推荐，修复原版元数据冲突）").Changed() {
					next := tp.Clone()
					next.KeepOriginalBiomeID = !syncBiome
					if err := a.commitTerrain(next); err != nil {
						c.Toast("保存失败: " + err.Error())
					}
				}
				allowExp := tp.AllowExperimental
				if ui.Checkbox(c.Key("ter-allow-exp"), &allowExp, "解锁实验性抽象模板行（不推荐联机）").Changed() {
					next := tp.Clone()
					next.AllowExperimental = allowExp
					if err := a.commitTerrain(next); err != nil {
						c.Toast("保存失败: " + err.Error())
					}
				}

				ui.Text(c, "提示：WarInfo 仅在游戏启动登录时拉取一次；修改后请保持代理运行并完全重启游戏生效。").FontSize(a.fs(10.5)).TextColor(TextMute)
				if st.WarInfoHits > 0 && st.LastTerrainSummary != "" {
					ui.Textf(c, "上次 WarInfo：%s（命中 %d / 改写 %d）", st.LastTerrainSummary, st.WarInfoHits, st.WarInfoRewrites).
						FontSize(a.fs(10.5)).TextColor(CyanBright)
				}
			})

			// Card 2: Multiplayer anti-drop note & 1-click guest sync code
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Text(c, "客机防掉线与一键同步码").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
				ui.Text(c, "游戏不会通过 P2P RPC 同步 WarInfo。优先选择「同布局·联机友好」且未占用哈希的地形以减少路人客机掉线；使用跨布局、隐藏地貌或城市星时，把同步码发给好友粘贴并重启游戏，可保证主客机一致不掉线。").
					FontSize(a.fs(10.5)).TextColor(TextDim)

				ui.Row(c).Gap(6).Children(func() {
					if ui.Button(c.Key("ter-copy-code"), "复制客机同步码").Disabled(!tp.HasAnyOverride()).Grow(1).Clicked() {
						code, err := config.EncodeTerrainSyncCode(tp)
						if err != nil {
							c.Toast("生成同步码失败: " + err.Error())
						} else {
							c.WriteClipboardThen(code, func(err error) {
								if err != nil {
									c.Toast("复制失败: " + err.Error())
								} else {
									c.Toast("已复制客机地形同步码（HSL-T1-...）")
								}
							})
						}
					}
					if ui.Button(c.Key("ter-clr-all"), "清空全部地形").Disabled(!tp.HasAnyOverride()).Clicked() {
						next := tp.Clone()
						next.Enabled = false
						next.Overrides = nil
						if err := a.commitTerrain(next); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已清空全部地形替换配置")
						}
					}
				})

				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.TextInput(c.Key("ter-sync-in"), &a.terrainSyncInput).
						Placeholder("粘贴房主的 HSL-T1-... 同步码").Grow(1)
					if ui.PrimaryButton(c.Key("ter-sync-apply"), "导入同步码").Clicked() {
						n, err := a.applyTerrainSyncCode(a.terrainSyncInput)
						if err != nil {
							c.Toast(err.Error())
						} else {
							a.terrainSyncInput = ""
							c.Toast(fmt.Sprintf("已导入并启用 %d 颗星球地形同步码（请重启游戏生效）", n))
						}
					}
				})
			})

			// Card 3: Target planet terrain selector
			ui.Column(c).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				if primary == nil {
					ui.Text(c, "选择目标星球").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
					ui.Text(c, "请在左侧「星球导航」或中央星图单击选中一颗入口星球，再从下方列表选择要替换的地形地貌。").
						FontSize(a.fs(11)).TextColor(TextDim)
					return
				}

				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					title := fmt.Sprintf("目标星球: %s (#%d)", primary.DisplayName(), primary.ID)
					if len(a.selectedIDs) > 1 {
						title = fmt.Sprintf("批量目标: %d 颗星球（主: %s）", len(a.selectedIDs), primary.DisplayName())
					}
					ui.Text(c, title).FontSize(a.fs(12.5)).Bold().TextColor(CyanBright).Grow(1)
					if _, hasOv := tp.OverrideFor(primary.ID); hasOv {
						if ui.Button(c.Key("ter-rst-cur"), "恢复原版地形").Clicked() {
							if err := a.removeTerrainOverride(primary.ID); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已移除该星球的地形替换")
							}
						}
					}
				})

				ui.Textf(c, "原版地貌: %s · 布局: %s · 哈希: %d",
					primary.BiomeDisplay(), catalog.LayoutGroupNameZH(primary.PlanetLayoutID), primary.SettingsHash).
					FontSize(a.fs(10.5)).TextColor(TextDim)

				if len(primary.Regions) > 0 {
					ui.Box(c).FillWidth().Padding(5, 8).Radius(6).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.6)).Children(func() {
						ui.Textf(c, "⚠ 含原生城市分区 (%d 处)：进城行动建议让客机粘贴同步码，或优先选野外行动。", len(primary.Regions)).
							FontSize(a.fs(10)).TextColor(HD2Gold)
					})
				}

				if curOv, hasOv := tp.OverrideFor(primary.ID); hasOv {
					targetLbl := fmt.Sprintf("#%d", curOv.SourceSettingsHash)
					if te, ok := cat.ByHash(curOv.SourceSettingsHash); ok {
						targetLbl = te.DisplayName()
					}
					ui.Box(c).FillWidth().Padding(5, 8).Radius(6).Background(GreenOK.Alpha(0.12)).Border(1, GreenOK.Alpha(0.5)).Children(func() {
						ui.Textf(c, "当前替换 → %s", targetLbl).FontSize(a.fs(10.5)).Bold().TextColor(GreenOK)
					})
				}

				ui.SearchField(c.Key("ter-search"), &a.terrainQuery).
					Placeholder("搜索生态 / 来源星 (如 PINE TAR, UVP ALPHA) / 哈希").FillWidth().Shrink(0)

				filters := []struct {
					id    int
					label string
				}{
					{0, "同布局兼容(推荐)"},
					{1, "隐藏未启用"},
					{2, "全部可用"},
					{3, "特殊/开发"},
				}
				ui.Row(c).Wrap().Gap(4).Children(func() {
					for _, f := range filters {
						active := a.terrainSubFilter == f.id
						chip := ui.Box(c.Key(fmt.Sprintf("ter-f-%d", f.id))).Padding(2, 7).Radius(999).Cursor(ui.CursorPointer)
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
							a.terrainSubFilter = f.id
						}
					}
				})

				curOv, hasCurOv := tp.OverrideFor(primary.ID)
				rows := a.filteredTerrainCandidates(primary, cat, liveHashes)
				if len(rows) == 0 {
					ui.Box(c).Height(68).FillWidth().Center().Radius(6).Background(BgDeep).Border(1, BorderSub).Children(func() {
						ui.Text(c, "当前筛选下无匹配地形，可切换「全部可用」或调整搜索词").FontSize(a.fs(10.5)).TextColor(TextMute)
					})
				} else {
					list := ui.List(c.Key("ter-cand-list"), &a.terrainListState, len(rows)).
						Height(240 * a.panelScale(1.0, 1.2)).FillWidth().KeepScrollbars(true)
					list.ItemKey(func(i int) any { return rows[i].entry.SettingsHash }).
						Rows(func(row ui.ListRow) {
							item := rows[row.Index]
							ent := item.entry
							isApplied := hasCurOv && curOv.SourceSettingsHash == ent.SettingsHash
							riskCol := terrainRiskColor(item.assess.Risk)

							r := ui.Row(row.Context).FillWidth().Padding(5, 8).Gap(6).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
							if isApplied {
								r.Background(GreenOK.Alpha(0.16)).Border(1, GreenOK.Alpha(0.7))
							} else if row.Hovered() {
								r.Background(BgCardHover)
							}
							r.Children(func() {
								ui.Column(row.Context).Grow(1).Gap(2).Children(func() {
									ui.Row(row.Context).Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
										ui.Text(row.Context, ent.DisplayName()).FontSize(a.fs(11)).Bold().TextColor(TextPrimary)
										ui.Box(row.Context).Padding(1, 5).Radius(999).Background(riskCol.Alpha(0.16)).Border(1, riskCol.Alpha(0.6)).Children(func() {
											ui.Text(row.Context, item.assess.Badge).FontSize(a.fs(9)).TextColor(riskCol)
										})
										if !ent.InOfficialWarInfo && !ent.IsTemplate {
											ui.Box(row.Context).Padding(1, 5).Radius(999).Background(CyanActive.Alpha(0.14)).Border(1, CyanActive.Alpha(0.55)).Children(func() {
												ui.Text(row.Context, "未占用哈希").FontSize(a.fs(9)).TextColor(CyanBright)
											})
										}
									})
									ui.Textf(row.Context, "%s · %s · %d",
										catalog.LayoutGroupNameZH(ent.PlanetLayoutID), ent.InternalName, ent.SettingsHash).
										FontSize(a.fs(9.5)).TextColor(TextMute)
								})
								if isApplied {
									ui.Text(row.Context, "已选用").FontSize(a.fs(10)).Bold().TextColor(GreenOK)
								}
							})
							if r.Clicked() {
								if err := a.applyTerrainToSelection(ent); err != nil {
									c.Toast(err.Error())
								} else {
									c.Toast(fmt.Sprintf("已设置为 %s（重启游戏生效）", ent.DisplayName()))
								}
							}
						})
				}
			})

			// Card 4: Active terrain overrides list
			ui.Column(c).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "已替换地形 (%d)", len(tp.Overrides)).FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
				})
				if len(tp.Overrides) == 0 {
					ui.Text(c, "暂无地形替换配置").FontSize(a.fs(11)).TextColor(TextMute)
					return
				}
				for _, ov := range tp.Overrides {
					pid := ov.Planet
					pl := a.galaxy.PlanetsByID[pid]
					pName := fmt.Sprintf("星球 #%d", pid)
					origBiome := "未知"
					if pl != nil {
						pName = fmt.Sprintf("%s (#%d)", pl.DisplayName(), pid)
						origBiome = pl.BiomeDisplay()
					}
					dstName := fmt.Sprintf("#%d", ov.SourceSettingsHash)
					badge := ""
					badgeCol := TextDim
					if te, ok := cat.ByHash(ov.SourceSettingsHash); ok {
						dstName = te.DisplayName()
						assess := catalog.EvaluateTerrainSwap(pl, te, liveHashes)
						badge = assess.Badge
						badgeCol = terrainRiskColor(assess.Risk)
					}
					ui.Row(c.Key(fmt.Sprintf("ter-ov-%d", pid))).FillWidth().Padding(6, 8).Gap(6).Radius(6).
						Background(BgMid).Border(1, BorderSub).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						body := ui.Column(c).Grow(1).Gap(2).Cursor(ui.CursorPointer)
						body.Children(func() {
							ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
								ui.Text(c, pName).FontSize(a.fs(11)).Bold().TextColor(TextPrimary)
								if badge != "" {
									ui.Text(c, badge).FontSize(a.fs(9.5)).TextColor(badgeCol)
								}
							})
							ui.Textf(c, "%s → %s", origBiome, dstName).FontSize(a.fs(10)).TextColor(CyanBright)
						})
						if body.Clicked() {
							a.selectedIDs = []int{pid}
							a.syncDraftFromSelection()
							if pl != nil {
								a.starMap.FocusPlanet(pl)
							}
						}
						if ui.Button(c.Key(fmt.Sprintf("ter-del-%d", pid)), "×").Clicked() {
							if err := a.removeTerrainOverride(pid); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已移除地形替换")
							}
						}
					})
				}
			})
		})
	})
}
