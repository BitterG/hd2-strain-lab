package uiapp

import (
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"hd2-strain-lab/internal/bridge"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/config"
	"hd2-strain-lab/internal/version"
)

var (
	planetFilterLabels = []string{"全部", "超级地球", "终结族", "机器人", "光能者", "已配置", "战役中", "有城市"}
	ownerOptions       = []string{"保持原样 (0)", "超级地球 (1)", "终结族 (2)", "机器人 (3)", "光能者 (4)"}
	campTypeOptions    = []string{"常规解放 (0)", "城市/特殊 (3)", "防守战役 (4)"}
	campRaceOptions    = []string{"自动推断 (0)", "终结族 (2)", "机器人 (3)", "光能者 (4)"}
	effectFilterGroups = []string{
		"全部", "仅已选",
		"敌情与变种", "兵种激增", "临时配发战备", "冷却与重装", "作战增减益",
		"弹药与补给", "星球环境与通路", "空间站与战术行动", "设施与星球标记",
		"配套星图词条", "未解效果",
	}
)

func (a *App) buildResizeHandle(c *ui.Context, key string, side DockSide, winW float32) {
	h := ui.Box(c.Key(key)).Width(6).FillHeight().Shrink(0).Cursor(ui.CursorResizeColumn)
	dx, _, held := h.Dragged()
	if held && dx != 0 {
		if side == DockLeft {
			a.leftSidebarW = a.clampSidebarWidth(a.leftSidebarW+dx, winW)
		} else {
			a.rightSidebarW = a.clampSidebarWidth(a.rightSidebarW-dx, winW)
		}
	}
	if _, _, ended := h.DragEnded(); ended {
		a.persistLayoutSettings()
	}
	if h.DoubleClicked() {
		if side == DockLeft {
			a.leftSidebarW = float32(config.DefaultLeftSidebarWidth)
		} else {
			a.rightSidebarW = float32(config.DefaultRightSidebarWidth)
		}
		a.persistLayoutSettings()
	}
	h.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, BgDeep, 0)
		lineW := float32(1)
		col := BorderSub
		if held || h.Hovered() {
			lineW = 2
			col = CyanActive
		}
		p.Fill(ui.Rect{X: r.X + (r.W-lineW)/2, Y: r.Y, W: lineW, H: r.H}, col, 0)
	})
}

func (a *App) attachPanelDrag(el ui.Element, panel PanelID, winW float32) {
	el.Cursor(ui.CursorGrab).Drag(panelDragPayload{Panel: panel})
	if el.Dragging() {
		a.frameDraggingPanel = panel
	}
	if pt, missed := el.DragMissed(); missed && winW > 0 {
		if pt.X >= winW*0.55 {
			a.dockPanel(panel, DockRight)
		} else if pt.X <= winW*0.45 {
			a.dockPanel(panel, DockLeft)
		}
	}
}

func (a *App) buildDockSidebar(c *ui.Context, side DockSide, width float32, panels []PanelID, winW float32) {
	col := ui.Column(c.Key("dock-" + string(side))).Width(width).FillHeight().Shrink(0).Background(BgMid).Padding(10).Gap(8)
	overPayload, isOver := ui.DragOver[panelDragPayload](col)
	if dropPayload, dropped := ui.Drop[panelDragPayload](col); dropped {
		a.dockPanel(dropPayload.Panel, side)
	}
	showDropBanner := isOver && a.panelSide(overPayload.Panel) != side
	if showDropBanner {
		col.Border(2, CyanActive)
	} else if side == DockLeft {
		col.BorderWidth(0, 1, 0, 0).BorderColor(BorderSub)
	} else {
		col.BorderWidth(0, 0, 0, 1).BorderColor(BorderSub)
	}

	col.Children(func() {
		if showDropBanner {
			lbl := "松手吸附到左侧"
			if side == DockRight {
				lbl = "松手吸附到右侧"
			}
			ui.Box(c.Key("drop-banner-"+string(side))).Shrink(0).FillWidth().Padding(6, 10).Radius(6).
				Background(CyanActive.Alpha(0.18)).Border(1, CyanActive).Center().Children(func() {
				ui.Text(c, lbl).FontSize(a.fs(11.5)).Bold().TextColor(CyanBright)
			})
		}

		if len(panels) == 0 {
			hint := "拖到此处吸附到左侧"
			if side == DockRight {
				hint = "拖到此处吸附到右侧"
			}
			ui.Box(c.Key("drop-empty-"+string(side))).Grow(1).FillWidth().Padding(10).Radius(8).
				Background(BgCard.Alpha(0.5)).Border(1, CyanActive.Alpha(0.5)).Center().Children(func() {
				ui.Text(c, hint).FontSize(a.fs(11)).TextColor(CyanActive)
			})
			return
		}

		alone := len(panels) == 1
		for _, pid := range panels {
			switch pid {
			case PanelPlanetNav:
				a.buildPlanetNavCard(c, alone, winW)
			case PanelConsole:
				a.buildConsoleCard(c, winW, width)
			case PanelEffectPicker:
				a.buildEffectPickerCard(c, winW)
			}
		}
	})
}

func (a *App) buildPlanetNavCard(c *ui.Context, alone bool, winW float32) {
	_, winH := c.Size()
	if !a.showPlanetNav {
		ui.Row(c.Key("planet-nav-card")).Shrink(0).FillWidth().Padding(8, 10).Radius(8).Background(BgCard).Border(1, BorderSub).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			hdr := ui.Row(c.Key("toggle-planet-nav")).Grow(1).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "⋮⋮ ▶ 星球导航").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
				ui.Textf(c, "%d 颗", len(a.galaxy.Planets)).FontSize(a.fs(11)).TextColor(TextMute)
			})
			a.attachPanelDrag(hdr, PanelPlanetNav, winW)
			if hdr.Clicked() {
				a.showPlanetNav = true
			}
			if ui.Button(c.Key("btn-toggle-planet-nav"), "展开").Clicked() {
				a.showPlanetNav = true
			}
		})
		return
	}

	card := ui.Column(c.Key("planet-nav-card")).FillWidth().Clip().Padding(8).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub)
	if alone {
		card.Grow(1).MinHeight(180)
	} else {
		var navH float32
		if len(a.selectedIDs) == 0 {
			navH = 290
			if winH > 0 {
				navH = min(float32(360), max(float32(235), winH*0.43))
			}
		} else {
			navH = 225
			if winH > 0 {
				navH = min(float32(255), max(float32(180), winH*0.30))
			}
		}
		card.Shrink(0).Height(navH)
	}

	filtered := a.filteredPlanets()
	countText := fmt.Sprintf("%d 颗", len(a.galaxy.Planets))
	if a.hasActivePlanetFilter() {
		countText = fmt.Sprintf("%d / %d 颗", len(filtered), len(a.galaxy.Planets))
	}

	card.Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			hdr := ui.Row(c.Key("toggle-planet-nav")).Grow(1).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "⋮⋮ ▼ 星球导航").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
				ui.Text(c, countText).FontSize(a.fs(11)).TextColor(TextMute)
			})
			a.attachPanelDrag(hdr, PanelPlanetNav, winW)
			if hdr.Clicked() {
				a.showPlanetNav = false
			}
			if ui.Button(c.Key("btn-toggle-planet-nav"), "收起").Clicked() {
				a.showPlanetNav = false
			}
		})

		ui.SearchField(c.Key("planet-search"), &a.planetQuery).Placeholder("名称 / 地貌 / 天气 / 城市 / ID").FillWidth().Shrink(0)

		// Filter pills
		ui.Row(c).Shrink(0).Wrap().Gap(4).Children(func() {
			for i, lbl := range planetFilterLabels {
				active := a.planetFilter == i
				btn := ui.Box(c.Key(fmt.Sprintf("pf-%d", i))).Padding(3, 8).Radius(999).Cursor(ui.CursorPointer)
				if active {
					btn.Background(HD2GoldDim).Border(1, HD2Gold)
				} else {
					btn.Background(BgMid).Border(1, BorderSub)
				}
				btn.Children(func() {
					col := TextDim
					if active {
						col = HD2Gold
					}
					ui.Text(c, lbl).FontSize(a.fs(11)).TextColor(col)
				})
				if btn.Clicked() {
					a.planetFilter = i
				}
			}
		})

		biomeOpts := make([]string, 0, len(a.galaxy.BiomeOptions)+1)
		biomeOpts = append(biomeOpts, "全部地貌")
		biomeOpts = append(biomeOpts, a.galaxy.BiomeOptions...)
		hazardOpts := make([]string, 0, len(a.galaxy.HazardOptions)+2)
		hazardOpts = append(hazardOpts, "全部天气", "无特殊天气")
		hazardOpts = append(hazardOpts, a.galaxy.HazardOptions...)
		ui.Row(c).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Children(func() {
				ui.Select(c.Key("planet-biome-filter"), &a.planetBiomeFilter, biomeOpts).FillWidth()
			})
			ui.Column(c).Grow(1).Children(func() {
				ui.Select(c.Key("planet-hazard-filter"), &a.planetHazardFilter, hazardOpts).FillWidth()
			})
			if (a.planetBiomeFilter != "" && a.planetBiomeFilter != "全部地貌") ||
				(a.planetHazardFilter != "" && a.planetHazardFilter != "全部天气") {
				if ui.Button(c.Key("planet-env-reset"), "重置").Clicked() {
					a.planetBiomeFilter = "全部地貌"
					a.planetHazardFilter = "全部天气"
				}
			}
		})

		targetMap := a.targetMap()
		selSet := make(map[int]bool, len(a.selectedIDs))
		for _, id := range a.selectedIDs {
			selSet[id] = true
		}

		ui.List(c.Key("planet-list"), &a.planetListState, len(filtered)).Grow(1).FillWidth().KeepScrollbars(true).
			ItemKey(func(i int) any { return filtered[i].ID }).
			Rows(func(row ui.ListRow) {
				pl := filtered[row.Index]
				isSel := selSet[pl.ID]
				tgt, hasTgt := targetMap[pl.ID]

				r := ui.Row(row.Context).FillWidth().Padding(6, 8).Gap(8).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
				if isSel {
					r.Background(ui.RGBA(81, 217, 199, 0.16)).Border(1, CyanActive.Alpha(0.75))
				} else if row.Hovered() {
					r.Background(BgCardHover)
				}
				r.Children(func() {
					ui.Box(row.Context).Size(8, 8).Radius(4).Background(FactionColor(pl.Owner)).Shrink(0)
					ui.Column(row.Context).Grow(1).Gap(1).Children(func() {
						ui.Row(row.Context).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Text(row.Context, pl.DisplayName()).FontSize(a.fs(12)).Bold().TextColor(TextPrimary)
							ui.Textf(row.Context, "#%d", pl.ID).FontSize(a.fs(10)).TextColor(TextMute)
						})
						sub := pl.SectorZH
						if sub != "" {
							sub += "星区"
						}
						if pl.NameEN != "" {
							if sub != "" {
								sub += " · "
							}
							sub += pl.NameEN
						}
						if pl.BiomeZH != "" {
							if sub != "" {
								sub += " · "
							}
							sub += pl.BiomeZH
						}
						if len(pl.Regions) > 0 {
							if sub != "" {
								sub += " · "
							}
							sub += fmt.Sprintf("%d城", len(pl.Regions))
						}
						ui.Text(row.Context, sub).FontSize(a.fs(10)).TextColor(TextMute)
					})
					if hasTgt {
						badgeCol := CyanActive
						txt := "已配"
						if !tgt.Enabled {
							badgeCol = TextMute
							txt = "暂停"
						}
						ui.Box(row.Context).Padding(2, 6).Radius(999).Background(badgeCol.Alpha(0.18)).Border(1, badgeCol.Alpha(0.65)).Children(func() {
							ui.Text(row.Context, txt).FontSize(a.fs(10)).TextColor(badgeCol)
						})
					} else if pl.IsDefense {
						ui.Box(row.Context).Padding(2, 5).Radius(999).Background(RedDanger.Alpha(0.2)).Children(func() {
							ui.Text(row.Context, "防").FontSize(a.fs(10)).TextColor(RedDanger)
						})
					} else if pl.HasCampaign {
						ui.Textf(row.Context, "%.0f%%", pl.LiberationPct()).FontSize(a.fs(10)).TextColor(HD2Gold)
					}
				})
				if r.Clicked() {
					a.handleMapSelect(pl.ID, c.Modifiers())
					a.starMap.FocusPlanet(pl)
				}
			})
	})
}

func (a *App) buildConsoleCard(c *ui.Context, winW, dockW float32) {
	ui.Column(c.Key("console-card")).Grow(1).FillWidth().MinHeight(180).Gap(8).Children(func() {
		dragBar := ui.Row(c.Key("drag-console-hdr")).Shrink(0).FillWidth().Padding(5, 8).Radius(6).
			Background(BgCard).Border(1, BorderSub).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "⋮⋮ 控制台（长按拖动可吸附左右）").FontSize(a.fs(11)).Bold().TextColor(TextDim)
			sideLbl := "左侧"
			if a.panelSide(PanelConsole) == DockRight {
				sideLbl = "右侧"
			}
			ui.Text(c, sideLbl).FontSize(a.fs(10)).TextColor(TextMute)
		})
		a.attachPanelDrag(dragBar, PanelConsole, winW)

		a.buildRightTabs(c, dockW)

		switch a.rightTab {
		case 0:
			a.buildVariantTab(c)
		case 1:
			a.buildArmoryTab(c)
		case 2:
			a.buildProxyTab(c)
		default:
			a.buildTerrainTab(c)
		}
	})
}

var rightTabLabels = []string{"星球变种配置", "装备解锁", "代理下发与连接", "地形地貌"}

func tabNeedWidth(label string, fontSize float32) float32 {
	// Conservative width estimate for CJK text + 6px horizontal padding + borders.
	return float32(utf8.RuneCountInString(label))*fontSize*1.20 + 20
}

func layoutTabRows(labels []string, availW, fontSize float32) [][]int {
	const gap = float32(4)
	rowFits := func(indices []int) bool {
		var need float32
		for i, idx := range indices {
			if i > 0 {
				need += gap
			}
			need += tabNeedWidth(labels[idx], fontSize)
		}
		return need <= availW
	}

	var rows [][]int
	var cur []int
	var curW float32
	for i, lbl := range labels {
		w := tabNeedWidth(lbl, fontSize)
		addW := w
		if len(cur) > 0 {
			addW += gap
		}
		if len(cur) > 0 && curW+addW > availW {
			rows = append(rows, cur)
			cur = []int{i}
			curW = w
		} else {
			cur = append(cur, i)
			curW += addW
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}

	// Avoid leaving a single orphan tab on row 2 when a balanced split fits.
	if len(rows) == 2 && len(rows[1]) == 1 && len(labels) >= 4 {
		split := (len(labels) + 1) / 2
		r0 := make([]int, 0, split)
		r1 := make([]int, 0, len(labels)-split)
		for i := 0; i < split; i++ {
			r0 = append(r0, i)
		}
		for i := split; i < len(labels); i++ {
			r1 = append(r1, i)
		}
		if rowFits(r0) && rowFits(r1) {
			return [][]int{r0, r1}
		}
	}
	return rows
}

func (a *App) buildRightTabs(c *ui.Context, dockW float32) {
	contentW := dockW - 20
	availW := max(float32(120), contentW-14)
	rows := layoutTabRows(rightTabLabels, availW, a.fs(13))
	ui.Column(c.Key("right-tabs-compact")).Shrink(0).FillWidth().Gap(4).Children(func() {
		for rIdx, indices := range rows {
			ui.ToggleGroup(c.Key(fmt.Sprintf("right-tabs-row-%d", rIdx)), func() {
				for _, idx := range indices {
					on := a.rightTab == idx
					weight := float32(utf8.RuneCountInString(rightTabLabels[idx])) + 1.5
					if ui.Toggle(c.Key(fmt.Sprintf("right-tab-%d", idx)), &on, rightTabLabels[idx]).
						Padding(4, 6).Grow(weight).Changed() {
						a.rightTab = idx
					}
				}
			}).FillWidth()
		}
	})
}

func (a *App) buildVariantTab(c *ui.Context) {
	// 1. Selected planets header & actions
	if len(a.selectedIDs) == 0 {
		ui.Column(c).Padding(12).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
			ui.Text(c, "未选中星球").FontSize(a.fs(13)).Bold().TextColor(HD2Gold)
			ui.Text(c, "在左侧「星球导航」或中央星图上单击星球即可开始编辑变种与战役配置；按住 Ctrl 单击可多选并批量下发。").FontSize(a.fs(11.5)).TextColor(TextDim)
		})
		if len(a.plan.GlobalEffects) > 0 {
			a.buildCustomGlobalEffectsCard(c)
		}
		if len(a.galaxy.GlobalEffects) > 0 || len(a.plan.DisabledGlobalEffects) > 0 {
			a.buildGlobalEffectsCard(c)
		}
		if len(a.plan.EffectValueOverrides) > 0 {
			a.buildGlobalValueOverridesCard(c)
		}
		a.buildConfiguredList(c)
		return
	}

	a.buildSelectedSummaryCard(c)
	ui.Scroll(c.Key("variant-detail-scroll")).Grow(1).FillWidth().KeepScrollbars(true).Children(func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			if len(a.plan.GlobalEffects) > 0 {
				a.buildCustomGlobalEffectsCard(c)
			}
			a.buildEffectsInspectorCard(c)
			a.buildCampaignConfigCard(c)
			a.buildPlanetRegionsCard(c)
		})
	})
	a.buildVariantFooter(c)
}

func (a *App) buildSelectedSummaryCard(c *ui.Context) {
	// Summary header of selected planet(s)
	ui.Column(c).Shrink(0).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, CyanActive.Alpha(0.45)).Children(func() {
		if len(a.selectedIDs) == 1 {
			pid := a.selectedIDs[0]
			pl := a.galaxy.PlanetsByID[pid]
			name := fmt.Sprintf("星球 #%d", pid)
			sub := ""
			owner := 0
			lib := 0.0
			if pl != nil {
				name = fmt.Sprintf("%s (#%d)", pl.DisplayName(), pid)
				sub = fmt.Sprintf("%s · %s星区", pl.NameEN, pl.SectorZH)
				owner = pl.Owner
				lib = pl.LiberationPct()
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).Gap(2).Grow(1).Children(func() {
					ui.Text(c, name).FontSize(a.fs(14)).Bold().TextColor(CyanBright)
					if sub != "" {
						ui.Text(c, sub).FontSize(a.fs(11)).TextColor(TextDim)
					}
				})
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if a.draftDirty() {
						ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.75)).Children(func() {
							ui.Text(c, "未保存").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
						})
					}
					if owner > 0 {
						fc := FactionColor(owner)
						lbl := fmt.Sprintf("%s · %.1f%%", catalog.FactionNameZH(owner), lib)
						if pl != nil && pl.IsDefense {
							fc = RedDanger
							lbl = fmt.Sprintf("防守战 · %.1f%%", lib)
						}
						ui.Box(c).Padding(3, 8).Radius(999).Background(fc.Alpha(0.18)).Border(1, fc.Alpha(0.7)).Children(func() {
							ui.Text(c, lbl).FontSize(a.fs(10.5)).TextColor(fc)
						})
					}
				})
			})
			if pl != nil {
				ui.Row(c).Wrap().Gap(4).Children(func() {
					ui.Box(c).Padding(2, 7).Radius(999).Background(BgMid).Border(1, BorderSub).Children(func() {
						ui.Text(c, "地貌: "+pl.BiomeDisplay()).FontSize(a.fs(10)).TextColor(TextDim)
					})
					if len(pl.HazardsZH) == 0 {
						ui.Box(c).Padding(2, 7).Radius(999).Background(BgMid).Border(1, BorderSub).Children(func() {
							ui.Text(c, "无特殊天气").FontSize(a.fs(10)).TextColor(TextMute)
						})
					} else {
						for _, hz := range pl.HazardsZH {
							ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.45)).Children(func() {
								ui.Text(c, hz).FontSize(a.fs(10)).TextColor(HD2Gold)
							})
						}
					}
					if len(pl.Regions) > 0 {
						ui.Box(c).Padding(2, 7).Radius(999).Background(CyanActive.Alpha(0.14)).Border(1, CyanActive.Alpha(0.55)).Children(func() {
							ui.Textf(c, "城市分区 ×%d", len(pl.Regions)).FontSize(a.fs(10)).TextColor(CyanActive)
						})
					}
					if a.plan.Terrain.Enabled {
						if ov, hasOv := a.plan.Terrain.OverrideFor(pl.ID); hasOv {
							lbl := fmt.Sprintf("地形已换: #%d", ov.SourceSettingsHash)
							if te, ok := catalog.LoadTerrain().ByHash(ov.SourceSettingsHash); ok {
								lbl = "地形已换: " + te.BiomeZH
							}
							tPill := ui.Box(c.Key("sum-terrain-pill")).Padding(2, 7).Radius(999).
								Background(GreenOK.Alpha(0.16)).Border(1, GreenOK.Alpha(0.65)).Cursor(ui.CursorPointer).Children(func() {
								ui.Text(c, lbl).FontSize(a.fs(10)).Bold().TextColor(GreenOK)
							})
							if tPill.Clicked() {
								a.rightTab = 3
							}
						}
					}
				})
			}
		} else {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Textf(c, "已批量选中 %d 颗星球", len(a.selectedIDs)).FontSize(a.fs(14)).Bold().TextColor(CyanBright)
					if a.draftDirty() {
						ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.75)).Children(func() {
							ui.Text(c, "未保存").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
						})
					}
				})
				if ui.Button(c.Key("clr-sel"), "取消多选").Clicked() {
					a.selectedIDs = a.selectedIDs[:1]
					a.syncDraftFromSelection()
				}
			})
			var names []string
			for _, id := range a.selectedIDs {
				if pl := a.galaxy.PlanetsByID[id]; pl != nil {
					names = append(names, pl.DisplayName())
				} else {
					names = append(names, fmt.Sprintf("#%d", id))
				}
				if len(names) >= 5 {
					break
				}
			}
			more := ""
			if len(a.selectedIDs) > 5 {
				more = fmt.Sprintf(" 等 %d 颗", len(a.selectedIDs))
			}
			ui.Text(c, strings.Join(names, "、")+more).FontSize(a.fs(11)).TextColor(TextDim)
		}

		ui.Row(c).Gap(6).Children(func() {
			if ui.PrimaryButton(c.Key("apply-sel"), "保存并下发到代理").Grow(1).Clicked() {
				if err := a.applyDraftToSelection(c); err != nil {
					c.Toast(err.Error())
				} else {
					c.Toast("已保存并热重载下发到代理")
				}
			}
			copyLbl := "拷贝效果到..."
			if a.starMap.PickingCopyTarget {
				copyLbl = "取消拷贝"
			}
			if ui.Button(c.Key("copy-eff-to"), copyLbl).Clicked() {
				a.startCopyEffects(c)
			}
			if a.anySelectedConfigured() {
				if ui.Button(c.Key("del-sel"), "移除方案").Clicked() {
					if err := a.removeSelectionTargets(); err != nil {
						c.Toast("移除失败: " + err.Error())
					} else {
						c.Toast("已移除选中星球的变种方案")
					}
				}
			}
		})
	})
}

func (a *App) buildCustomGlobalEffectsCard(c *ui.Context) {
	ui.Column(c).Shrink(0).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, CyanActive.Alpha(0.55)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "全星系配发效果 / 临时战备 (%d)", len(a.plan.GlobalEffects)).FontSize(a.fs(12.5)).Bold().TextColor(CyanBright)
			if ui.Button(c.Key("clr-cust-glb"), "清空全星系配发").Clicked() {
				if err := a.clearCustomGlobalEffects(); err != nil {
					c.Toast(err.Error())
				} else {
					c.Toast("已清空全星系配发效果并下发到代理")
				}
			}
		})
		ui.Text(c, "以下战备/效果将同步配发至全银河所有星球（无需逐星配置，点击 × 移除；扩展战备 #9xxx 需开着代理启动一次游戏完成注册）。").FontSize(a.fs(10.5)).TextColor(TextDim)
		ui.Row(c).Wrap().Gap(4).Children(func() {
			for _, eid := range a.plan.GlobalEffects {
				chip := ui.Row(c.Key(fmt.Sprintf("cglb-%d", eid))).Padding(3, 7).Gap(5).AlignItems(ui.Center).
					Radius(999).Background(CyanActive.Alpha(0.16)).Border(1, CyanActive.Alpha(0.75)).Cursor(ui.CursorPointer)
				chip.Children(func() {
					ui.Textf(c, "%s #%d", a.effectDisplayName(eid), eid).FontSize(a.fs(10.5)).TextColor(CyanBright)
					ui.Text(c, "×").FontSize(a.fs(11)).Bold().TextColor(TextPrimary)
				})
				if chip.Clicked() {
					if err := a.toggleCustomGlobalEffect(eid); err != nil {
						c.Toast(err.Error())
					} else {
						c.Toast("已更新全星系配发并下发到代理")
					}
				}
			}
		})
	})
}

func (a *App) buildGlobalEffectsCard(c *ui.Context) {
	seen := make(map[int]bool, len(a.galaxy.GlobalEffects)+len(a.plan.DisabledGlobalEffects))
	var allGlobal []int
	for _, eid := range a.galaxy.GlobalEffects {
		if !seen[eid] {
			seen[eid] = true
			allGlobal = append(allGlobal, eid)
		}
	}
	for _, eid := range a.plan.DisabledGlobalEffects {
		if !seen[eid] {
			seen[eid] = true
			allGlobal = append(allGlobal, eid)
		}
	}
	slices.Sort(allGlobal)

	globalDisSet := make(map[int]bool, len(a.plan.DisabledGlobalEffects))
	for _, eid := range a.plan.DisabledGlobalEffects {
		globalDisSet[eid] = true
	}
	hasActiveGlobal := false
	for _, eid := range allGlobal {
		if !globalDisSet[eid] {
			hasActiveGlobal = true
			break
		}
	}

	ui.Column(c).Shrink(0).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, HD2Gold.Alpha(0.45)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "官方全星系效果 (%d)", len(allGlobal)).FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
			ui.Row(c).Gap(4).Children(func() {
				if hasActiveGlobal {
					if ui.Button(c.Key("dis-all-glb"), "全部全局取消").Clicked() {
						if err := a.disableAllGlobalEffects(allGlobal); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已全局取消全部全星系效果并下发")
						}
					}
				}
				if len(a.plan.DisabledGlobalEffects) > 0 {
					if ui.Button(c.Key("rst-all-glb"), "恢复全部").Clicked() {
						if err := a.restoreAllGlobalEffects(); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已恢复全部官方全星系效果")
						}
					}
				}
			})
		})
		ui.Text(c, "官方通过全星系事件下发的临时战备/全局效果，点击即可在全银河范围内取消并立即下发到代理。").FontSize(a.fs(10.5)).TextColor(TextDim)
		ui.Row(c).Wrap().Gap(4).Children(func() {
			for _, eid := range allGlobal {
				isDisabled := globalDisSet[eid]
				chipCol := HD2Gold
				label := fmt.Sprintf("%s #%d", a.effectDisplayName(eid), eid)
				action := "全局取消"
				if isDisabled {
					chipCol = RedDanger
					label = "[已全局取消] " + label
					action = "恢复"
				}
				chip := ui.Row(c.Key(fmt.Sprintf("glb-%d", eid))).Padding(3, 7).Gap(5).AlignItems(ui.Center).
					Radius(999).Background(chipCol.Alpha(0.14)).Border(1, chipCol.Alpha(0.55)).Cursor(ui.CursorPointer)
				chip.Children(func() {
					ui.Text(c, label).FontSize(a.fs(10.5)).TextColor(chipCol)
					ui.Text(c, action).FontSize(a.fs(10)).Bold().TextColor(TextPrimary)
				})
				if chip.Clicked() {
					if err := a.toggleDisableGlobalEffect(eid); err != nil {
						c.Toast(err.Error())
					} else if isDisabled {
						c.Toast("已恢复全星系效果并下发到代理")
					} else {
						c.Toast("已全局取消全星系效果并下发到代理")
					}
				}
			}
		})
	})
}

func (a *App) buildEffectsInspectorCard(c *ui.Context) {
	// Native Effects & Added Custom Effects Inspector
	nativeEffects := a.selectedNativeEffects()
	disSet := make(map[int]bool, len(a.draft.DisabledNativeEffects))
	for _, eid := range a.draft.DisabledNativeEffects {
		disSet[eid] = true
	}
	globalDisSet := make(map[int]bool, len(a.plan.DisabledGlobalEffects))
	for _, eid := range a.plan.DisabledGlobalEffects {
		globalDisSet[eid] = true
	}
	hasAnyActiveNative := false
	for _, eid := range nativeEffects {
		if !disSet[eid] && !globalDisSet[eid] {
			hasAnyActiveNative = true
			break
		}
	}

	ui.Column(c).Shrink(0).Padding(9).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
		// 1) Native Effects on the planet
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "原版自带效果 (%d)", len(nativeEffects)).FontSize(a.fs(12)).Bold().TextColor(ColorHumans)
			if len(nativeEffects) > 0 {
				ui.Row(c).Gap(4).Children(func() {
					if hasAnyActiveNative {
						if ui.Button(c.Key("dis-all-nat"), "全部取消").Clicked() {
							a.disableAllNativeEffects(nativeEffects)
						}
					}
					if len(a.draft.DisabledNativeEffects) > 0 {
						if ui.Button(c.Key("rst-all-nat"), "恢复全部").Clicked() {
							a.restoreAllNativeEffects()
						}
					}
				})
			}
		})
		if len(nativeEffects) == 0 {
			ui.Text(c, "该星球在当前战况中没有原版自带效果").FontSize(a.fs(11)).TextColor(TextMute)
		} else {
			ui.Row(c).Wrap().Gap(4).Children(func() {
				for _, eid := range nativeEffects {
					isGlobal := a.galaxy.IsGlobalEffect(eid)
					isGlobalDisabled := globalDisSet[eid]
					isLocalDisabled := disSet[eid]

					chipCol := ColorHumans
					label := fmt.Sprintf("%s #%d", a.effectDisplayName(eid), eid)
					if isGlobal {
						chipCol = HD2Gold
						label = "[全星系] " + label
					}
					action := "取消"
					if isGlobalDisabled {
						chipCol = RedDanger
						label = "[已全局取消] " + label
						action = "恢复全局"
					} else if isLocalDisabled {
						chipCol = RedDanger
						label = "[已取消] " + label
						action = "恢复"
					}
					chip := ui.Row(c.Key(fmt.Sprintf("nat-%d", eid))).Padding(3, 7).Gap(5).AlignItems(ui.Center).
						Radius(999).Background(chipCol.Alpha(0.14)).Border(1, chipCol.Alpha(0.55)).Cursor(ui.CursorPointer)
					chip.Children(func() {
						ui.Text(c, label).FontSize(a.fs(10.5)).TextColor(chipCol)
						ui.Text(c, action).FontSize(a.fs(10)).Bold().TextColor(TextPrimary)
					})
					if chip.Clicked() {
						if isGlobalDisabled {
							if err := a.toggleDisableGlobalEffect(eid); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已恢复全星系效果并下发到代理")
							}
						} else {
							a.toggleDisableNativeEffect(eid)
						}
					}
				}
			})
			if len(a.galaxy.GlobalEffects) > 0 {
				hasActiveGlobal := false
				hasDisabledGlobal := false
				for _, eid := range a.galaxy.GlobalEffects {
					if globalDisSet[eid] {
						hasDisabledGlobal = true
					} else {
						hasActiveGlobal = true
					}
				}
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "全星系事件：").FontSize(a.fs(10.5)).TextColor(TextDim)
					if hasActiveGlobal {
						if ui.Button(c.Key("nat-dis-all-glb"), "一键全局取消全星系效果").Clicked() {
							if err := a.disableAllGlobalEffects(a.galaxy.GlobalEffects); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已全局取消全星系效果并下发到代理")
							}
						}
					}
					if hasDisabledGlobal {
						if ui.Button(c.Key("nat-rst-all-glb"), "恢复全局效果").Clicked() {
							if err := a.restoreAllGlobalEffects(); err != nil {
								c.Toast(err.Error())
							} else {
								c.Toast("已恢复全部官方全星系效果")
							}
						}
					}
				})
			}
		}

		ui.Divider(c)

		// 2) Added Custom Effects on the planet
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "已添加自定义效果 (%d)", len(a.draft.Effects)).FontSize(a.fs(12)).Bold().TextColor(CyanActive)
			if len(a.draft.Effects) > 0 {
				if ui.Button(c.Key("clr-eff-top"), "清空已添加").Clicked() {
					a.draft.Effects = nil
				}
			}
		})
		if len(a.draft.Effects) == 0 {
			ui.Text(c, "尚未添加自定义效果，请在左侧「星系效果与变种」点击勾选").FontSize(a.fs(11)).TextColor(TextMute)
		} else {
			ui.Row(c).Wrap().Gap(4).Children(func() {
				for _, eid := range a.draft.Effects {
					chip := ui.Row(c.Key(fmt.Sprintf("add-%d", eid))).Padding(3, 7).Gap(5).AlignItems(ui.Center).
						Radius(999).Background(CyanActive.Alpha(0.15)).Border(1, CyanActive.Alpha(0.70)).Cursor(ui.CursorPointer)
					chip.Children(func() {
						ui.Textf(c, "%s #%d", a.effectDisplayName(eid), eid).FontSize(a.fs(10.5)).TextColor(CyanBright)
						ui.Text(c, "×").FontSize(a.fs(11)).Bold().TextColor(TextPrimary)
					})
					if chip.Clicked() {
						a.toggleDraftEffect(eid)
					}
				}
			})
		}

		if editable := a.editableNumericEffectsForSelection(); len(editable) > 0 {
			ui.Divider(c)
			hasAnyOv := false
			for _, eid := range editable {
				if _, ok := a.plan.EffectValueOverrides[eid]; ok {
					hasAnyOv = true
					break
				}
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "实验：自定义数值覆盖（重启游戏生效）").FontSize(a.fs(11.5)).Bold().TextColor(HD2Gold)
				if hasAnyOv || len(a.plan.EffectValueOverrides) > 0 {
					if ui.Button(c.Key("clr-val-ov"), "清空覆盖").Clicked() {
						if err := a.clearAllEffectValueOverrides(); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已清空全部自定义数值覆盖")
						}
					}
				}
			})
			ui.Text(c, "改写 /GalacticWarEffects 数值，需在启动前配置或重启游戏生效，建议仅单人/私房测试。").FontSize(a.fs(10)).TextColor(TextDim)

			ui.Column(c).Gap(6).Children(func() {
				for _, eid := range editable {
					spec, ok := a.galaxy.EffectValueSpec(eid)
					if !ok {
						continue
					}
					ov, hasOv := a.plan.EffectValueOverrides[eid]
					val := float64(spec.Default)
					if hasOv {
						val = float64(ov)
						a.valueOverrideInputs[eid] = val
					} else if cur, okIn := a.valueOverrideInputs[eid]; okIn {
						val = cur
					}

					meta := fmt.Sprintf("原版 %d%s", spec.Default, spec.Unit)
					if !spec.HasLive {
						meta = fmt.Sprintf("单位 %s", spec.Unit)
					}
					if hasOv {
						meta += fmt.Sprintf(" · 已覆盖 %d%s", ov, spec.Unit)
					}

					ui.Column(c).Padding(6, 8).Gap(4).Radius(6).Background(BgMid).Border(1, BorderSub).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
							ui.Textf(c, "%s #%d", a.effectDisplayName(eid), eid).FontSize(a.fs(10.5)).TextColor(TextPrimary).Grow(1)
							ui.Text(c, meta).FontSize(a.fs(10)).TextColor(TextDim)
						})
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							if ui.NumberInput(c.Key(fmt.Sprintf("val-ov-%d", eid)), &val, spec.Min, spec.Max, spec.Step).Grow(1).Changed() {
								a.valueOverrideInputs[eid] = val
								if err := a.setEffectValueOverride(eid, int(math.Round(val))); err != nil {
									c.Toast(err.Error())
								}
							}
							ui.Text(c, spec.Unit).FontSize(a.fs(10.5)).TextColor(TextDim)
							if hasOv {
								if ui.Button(c.Key(fmt.Sprintf("rst-ov-%d", eid)), "恢复").Clicked() {
									if err := a.clearEffectValueOverride(eid); err != nil {
										c.Toast(err.Error())
									} else {
										c.Toast(fmt.Sprintf("已恢复 #%d 官方原版数值", eid))
									}
								}
							}
						})
					})
				}
			})
		}
	})
}

func (a *App) buildGlobalValueOverridesCard(c *ui.Context) {
	ids := make([]int, 0, len(a.plan.EffectValueOverrides))
	for eid := range a.plan.EffectValueOverrides {
		ids = append(ids, eid)
	}
	slices.Sort(ids)

	ui.Column(c).Shrink(0).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, HD2Gold.Alpha(0.45)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "实验：自定义数值覆盖 (%d)", len(ids)).FontSize(a.fs(12)).Bold().TextColor(HD2Gold)
			if ui.Button(c.Key("clr-all-ov-unsel"), "清空全部").Clicked() {
				if err := a.clearAllEffectValueOverrides(); err != nil {
					c.Toast(err.Error())
				} else {
					c.Toast("已清空全部自定义数值覆盖")
				}
			}
		})
		ui.Text(c, "将在代理拦截 /GalacticWarEffects 时改写下方数值，重启游戏生效。").FontSize(a.fs(10)).TextColor(TextDim)
		ui.Row(c).Wrap().Gap(4).Children(func() {
			for _, eid := range ids {
				ov := a.plan.EffectValueOverrides[eid]
				unit := ""
				if spec, ok := a.galaxy.EffectValueSpec(eid); ok {
					unit = spec.Unit
				}
				chip := ui.Row(c.Key(fmt.Sprintf("g-ov-%d", eid))).Padding(3, 7).Gap(5).AlignItems(ui.Center).
					Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.7)).Cursor(ui.CursorPointer)
				chip.Children(func() {
					ui.Textf(c, "%s #%d → %d%s", a.effectDisplayName(eid), eid, ov, unit).FontSize(a.fs(10.5)).TextColor(HD2Gold)
					ui.Text(c, "恢复").FontSize(a.fs(10)).Bold().TextColor(TextPrimary)
				})
				if chip.Clicked() {
					if err := a.clearEffectValueOverride(eid); err != nil {
						c.Toast(err.Error())
					} else {
						c.Toast(fmt.Sprintf("已恢复 #%d 官方原版数值", eid))
					}
				}
			}
		})
	})
}

func (a *App) buildPlanetRegionsCard(c *ui.Context) {
	if len(a.selectedIDs) != 1 {
		return
	}
	pl := a.galaxy.PlanetsByID[a.selectedIDs[0]]
	if pl == nil || len(pl.Regions) == 0 {
		return
	}
	availCount := 0
	for _, reg := range pl.Regions {
		if reg.IsAvailable {
			availCount++
		}
	}
	ui.Column(c).Shrink(0).Padding(9).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "城市与分区（%d 处）", len(pl.Regions)).FontSize(a.fs(12)).Bold().TextColor(HD2Gold)
			if availCount > 0 {
				ui.Textf(c, "当前开放 %d 处", availCount).FontSize(a.fs(10.5)).TextColor(GreenOK)
			} else {
				ui.Text(c, "原生城市定义").FontSize(a.fs(10.5)).TextColor(TextMute)
			}
		})
		for _, reg := range pl.Regions {
			ui.Row(c).FillWidth().Padding(6, 8).Gap(6).Radius(6).Background(BgMid).Border(1, BorderSub).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, reg.DisplayName()).FontSize(a.fs(11.5)).Bold().TextColor(TextPrimary)
						ui.Box(c).Padding(1, 6).Radius(999).Background(CyanActive.Alpha(0.14)).Border(1, CyanActive.Alpha(0.45)).Children(func() {
							ui.Text(c, reg.SizeLabelZH()).FontSize(a.fs(9.5)).TextColor(CyanActive)
						})
					})
					if reg.HasLiveStatus {
						availTxt := "未开放"
						if reg.IsAvailable {
							availTxt = "已开放"
						}
						ui.Textf(c, "#%d · 归属: %s · %s · 解放: %.1f%% · %d 人",
							reg.RegionIndex, catalog.FactionNameZH(reg.Owner), availTxt, reg.LiberationPct(), reg.Players).
							FontSize(a.fs(10)).TextColor(TextDim)
					} else {
						ui.Textf(c, "#%d · 休眠（初始化分区可启用） · 上限 %.0f万",
							reg.RegionIndex, reg.MaxHealth/10000.0).
							FontSize(a.fs(10)).TextColor(TextMute)
					}
				})
				if reg.HasLiveStatus {
					badgeCol := TextMute
					badgeTxt := "关闭"
					if reg.IsAvailable {
						badgeCol = GreenOK
						badgeTxt = "开放"
					}
					ui.Box(c).Padding(2, 7).Radius(999).Background(badgeCol.Alpha(0.16)).Border(1, badgeCol.Alpha(0.6)).Children(func() {
						ui.Text(c, badgeTxt).FontSize(a.fs(10)).TextColor(badgeCol)
					})
				}
			})
		}
	})
}

func (a *App) buildCampaignConfigCard(c *ui.Context) {
	// Campaign & Owner Settings (collapsible card)
	ui.Column(c).Shrink(0).Padding(9).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			hdrLbl := "▶ 战役与归属参数（展开）"
			if a.showCampaignCfg {
				hdrLbl = "▼ 战役与归属参数"
			}
			hdrBtn := ui.Box(c.Key("toggle-camp-cfg")).Padding(2, 4).Cursor(ui.CursorPointer).Children(func() {
				ui.Text(c, hdrLbl).FontSize(a.fs(12)).Bold().TextColor(HD2Gold)
			})
			if hdrBtn.Clicked() {
				a.showCampaignCfg = !a.showCampaignCfg
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "启用").FontSize(a.fs(11.5)).TextColor(TextDim)
				ui.Switch(c.Key("sw-en"), &a.draft.Enabled)
			})
		})
		if !a.showCampaignCfg {
			return
		}

		ui.Row(c).Wrap().Gap(10).Children(func() {
			if ui.Checkbox(c.Key("chk-camp"), &a.draft.Campaign, "开启战役").Changed() && a.draft.Campaign {
				if a.selectedHasNativeRegions() {
					a.draft.ForceOpen = true
					a.draft.OpenRegions = true
					a.draft.InitializeRegions = true
					if a.draft.CampaignRace == 0 {
						a.draft.CampaignRace = a.selectedInferredRace()
						a.draftRaceStr = findOptionByInt(campRaceOptions, a.draft.CampaignRace)
					}
				}
			}
			if ui.Checkbox(c.Key("chk-force"), &a.draft.ForceOpen, "强制开放(0血量)").Changed() && a.draft.ForceOpen {
				a.draft.Campaign = true
				if a.selectedHasNativeRegions() {
					a.draft.OpenRegions = true
					a.draft.InitializeRegions = true
				}
				if a.draft.CampaignRace == 0 {
					a.draft.CampaignRace = a.selectedInferredRace()
					a.draftRaceStr = findOptionByInt(campRaceOptions, a.draft.CampaignRace)
				}
				if a.draft.CampaignType != 4 && a.draft.Owner == 0 {
					a.draft.Owner = a.draft.CampaignRace
					a.draftOwnerStr = findOptionByInt(ownerOptions, a.draft.Owner)
				}
			}
			ui.Checkbox(c.Key("chk-openreg"), &a.draft.OpenRegions, "开放分区")
			if ui.Checkbox(c.Key("chk-initreg"), &a.draft.InitializeRegions, "初始化/补齐分区").Changed() && a.draft.InitializeRegions {
				a.draft.Campaign = true
				a.draft.ForceOpen = true
				if a.draft.CampaignRace < 2 || a.draft.CampaignRace > 4 {
					a.draft.CampaignRace = a.selectedInferredRace()
					a.draftRaceStr = findOptionByInt(campRaceOptions, a.draft.CampaignRace)
				}
			}
		})

		ui.Row(c).Gap(6).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "星球归属").FontSize(a.fs(10.5)).TextColor(TextMute)
				if ui.Select(c.Key("sel-owner"), &a.draftOwnerStr, ownerOptions).FillWidth().Changed() {
					a.draft.Owner = parseLeadingOptionInt(a.draftOwnerStr, 0)
				}
			})
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "战役类型").FontSize(a.fs(10.5)).TextColor(TextMute)
				if ui.Select(c.Key("sel-ctype"), &a.draftTypeStr, campTypeOptions).FillWidth().Changed() {
					a.draft.CampaignType = parseLeadingOptionInt(a.draftTypeStr, 0)
					switch a.draft.CampaignType {
					case 3:
						a.draft.Campaign = true
						a.draft.ForceOpen = true
						a.draft.OpenRegions = true
						if a.selectedHasNativeRegions() {
							a.draft.InitializeRegions = true
						}
						if a.draft.CampaignRace < 2 || a.draft.CampaignRace > 4 {
							a.draft.CampaignRace = a.selectedInferredRace()
							a.draftRaceStr = findOptionByInt(campRaceOptions, a.draft.CampaignRace)
						}
						if a.draft.Owner == 0 || a.draft.Owner == 1 {
							a.draft.Owner = a.draft.CampaignRace
							a.draftOwnerStr = findOptionByInt(ownerOptions, a.draft.Owner)
						}
					case 4:
						a.draft.Campaign = true
						a.draft.Owner = 1
						a.draftOwnerStr = ownerOptions[1]
						if a.draft.CampaignRace < 2 || a.draft.CampaignRace > 4 {
							a.draft.CampaignRace = a.selectedInferredRace()
							a.draftRaceStr = findOptionByInt(campRaceOptions, a.draft.CampaignRace)
						}
					}
				}
			})
		})

		ui.Row(c).Gap(6).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "作战敌人").FontSize(a.fs(10.5)).TextColor(TextMute)
				if ui.Select(c.Key("sel-race"), &a.draftRaceStr, campRaceOptions).FillWidth().Changed() {
					a.draft.CampaignRace = parseLeadingOptionInt(a.draftRaceStr, 0)
					if a.draft.ForceOpen && a.draft.CampaignType != 4 && a.draft.CampaignRace >= 2 {
						a.draft.Owner = a.draft.CampaignRace
						a.draftOwnerStr = findOptionByInt(ownerOptions, a.draft.Owner)
					}
				}
			})
			ui.Column(c).Width(115).Gap(2).Children(func() {
				ui.Text(c, "作战槽数量").FontSize(a.fs(10.5)).TextColor(TextMute)
				if ui.NumberInput(c.Key("num-cnt"), &a.draftCountF, 1, 200, 1).FillWidth().Changed() {
					a.draft.CampaignCount = int(a.draftCountF)
				}
			})
		})

		if a.draft.CampaignType == 4 {
			ui.Column(c).Padding(8).Gap(6).Radius(6).Background(ui.RGBA(239, 68, 68, 0.10)).Border(1, RedDanger.Alpha(0.4)).Children(func() {
				srcText := "未选择进攻来源"
				if a.draft.DefenseSource >= 0 {
					if sp := a.galaxy.PlanetsByID[a.draft.DefenseSource]; sp != nil {
						srcText = fmt.Sprintf("%s (#%d)", sp.DisplayName(), sp.ID)
					} else {
						srcText = fmt.Sprintf("星球 #%d", a.draft.DefenseSource)
					}
				}
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "进攻来源: "+srcText).FontSize(a.fs(11.5)).TextColor(TextPrimary)
					lbl := "从星图拾取"
					if a.starMap.PickingSource {
						lbl = "拾取中..."
					}
					if ui.Button(c.Key("pick-src"), lbl).Clicked() {
						a.starMap.PickingSource = !a.starMap.PickingSource
					}
				})
				ui.Row(c).Gap(6).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, "入侵等级").FontSize(a.fs(10)).TextColor(TextMute)
						if ui.NumberInput(c.Key("def-lvl"), &a.draftDefLevelF, 1, 100, 1).FillWidth().Changed() {
							a.draft.DefenseLevel = int(a.draftDefLevelF)
						}
					})
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, "时长(小时)").FontSize(a.fs(10)).TextColor(TextMute)
						if ui.NumberInput(c.Key("def-hrs"), &a.draftDefHoursF, 1, 168, 1).FillWidth().Changed() {
							a.draft.DefenseHours = int(a.draftDefHoursF)
						}
					})
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, "防守作战数").FontSize(a.fs(10)).TextColor(TextMute)
						if ui.NumberInput(c.Key("def-cnt"), &a.draftDefCountF, 1, 200, 1).FillWidth().Changed() {
							a.draft.DefenseCount = int(a.draftDefCountF)
						}
					})
				})
			})
		}
	})
}

func (a *App) buildEffectPickerCard(c *ui.Context, winW float32) {
	// Effect Catalog Picker (draggable between left and right sidebars)
	picker := ui.Column(c.Key("eff-picker-card")).Grow(1).FillWidth().MinHeight(160).Clip().Padding(8).Gap(5).Radius(8).Background(BgCard).Border(1, BorderSub)
	picker.Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			hdrText := "⋮⋮ 星系效果与变种（请先选中星球）"
			if a.globalEffectMode {
				hdrText = fmt.Sprintf("⋮⋮ 全星系配发模式 (%d 已选)", len(a.plan.GlobalEffects))
			} else if len(a.selectedIDs) > 0 {
				hdrText = fmt.Sprintf("⋮⋮ 星系效果与变种 (%d 已选)", len(a.draft.Effects))
			}
			hdr := ui.Row(c.Key("drag-eff-hdr")).Grow(1).AlignItems(ui.Center).Children(func() {
				col := HD2Gold
				if a.globalEffectMode {
					col = CyanBright
				}
				ui.Text(c, hdrText).FontSize(a.fs(12.5)).Bold().TextColor(col)
			})
			a.attachPanelDrag(hdr, PanelEffectPicker, winW)
			if a.globalEffectMode {
				if len(a.plan.GlobalEffects) > 0 {
					if ui.Button(c.Key("clr-eff-glb"), "清空全星系").Clicked() {
						if err := a.clearCustomGlobalEffects(); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已清空全星系配发")
						}
					}
				}
			} else if len(a.selectedIDs) > 0 && len(a.draft.Effects) > 0 {
				if ui.Button(c.Key("clr-eff"), "清空效果").Clicked() {
					a.draft.Effects = nil
				}
			}
		})

		// Compact scope selector: per-planet vs galaxy-wide dispatch
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, "作用:").FontSize(a.fs(10)).TextColor(TextMute)
			planetChip := ui.Box(c.Key("scope-planet")).Padding(2, 6).Radius(999).Cursor(ui.CursorPointer)
			if !a.globalEffectMode {
				planetChip.Background(HD2GoldDim).Border(1, HD2Gold)
			} else {
				planetChip.Background(BgMid).Border(1, BorderSub)
			}
			planetChip.Children(func() {
				col := TextDim
				if !a.globalEffectMode {
					col = HD2Gold
				}
				ui.Text(c, "当前星球").FontSize(a.fs(10)).TextColor(col)
			})
			if planetChip.Clicked() {
				a.globalEffectMode = false
			}

			glbLabel := "全星系配发"
			if len(a.plan.GlobalEffects) > 0 {
				glbLabel = fmt.Sprintf("全星系配发 (%d)", len(a.plan.GlobalEffects))
			}
			glbChip := ui.Box(c.Key("scope-global")).Padding(2, 6).Radius(999).Cursor(ui.CursorPointer)
			if a.globalEffectMode {
				glbChip.Background(CyanActive.Alpha(0.18)).Border(1, CyanActive)
			} else {
				glbChip.Background(BgMid).Border(1, BorderSub)
			}
			glbChip.Children(func() {
				col := TextDim
				if a.globalEffectMode {
					col = CyanBright
				}
				ui.Text(c, glbLabel).FontSize(a.fs(10)).TextColor(col)
			})
			if glbChip.Clicked() {
				a.globalEffectMode = true
			}
		})

		ui.SearchField(c.Key("eff-search"), &a.effectQuery).Placeholder("搜索效果中文 / 英文 / 指令 / ID").FillWidth().Shrink(0)

		// Group filter chips
		ui.Row(c).Shrink(0).Wrap().Gap(4).Children(func() {
			for _, g := range effectFilterGroups {
				active := a.effectGroup == g
				chip := ui.Box(c.Key("eg-" + g)).Padding(2, 7).Radius(999).Cursor(ui.CursorPointer)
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
					ui.Text(c, g).FontSize(a.fs(10.5)).TextColor(col)
				})
				if chip.Clicked() {
					a.effectGroup = g
				}
			}
		})

		if a.effectGroup == "临时配发战备" {
			subFilters := []struct {
				id    int
				label string
			}{
				{0, "全部战备"},
				{1, "秃鹫系列"},
				{2, "扩展常规"},
				{3, "官方原版"},
				{4, "任务专属"},
			}
			ui.Row(c).Shrink(0).Wrap().Gap(4).Children(func() {
				for _, sf := range subFilters {
					active := a.stratagemSubFilter == sf.id
					chip := ui.Box(c.Key(fmt.Sprintf("ssf-%d", sf.id))).Padding(1, 6).Radius(999).Cursor(ui.CursorPointer)
					if active {
						chip.Background(CyanActive.Alpha(0.18)).Border(1, CyanActive)
					} else {
						chip.Background(BgMid).Border(1, BorderSub)
					}
					chip.Children(func() {
						col := TextDim
						if active {
							col = CyanBright
						}
						ui.Text(c, sf.label).FontSize(a.fs(10)).TextColor(col)
					})
					if chip.Clicked() {
						a.stratagemSubFilter = sf.id
					}
				}
			})
			ui.Text(c, "单局建议同时配发 ≤6 项临时战备；扩展战备 (#9xxx) 需开着代理启动一次游戏完成注册，之后局间可 15 秒热切换。").FontSize(a.fs(9.5)).TextColor(TextMute)
		}

		effList := a.filteredEffects()
		selEff := make(map[int]bool)
		if a.globalEffectMode {
			for _, eid := range a.plan.GlobalEffects {
				selEff[eid] = true
			}
		} else if len(a.selectedIDs) > 0 {
			for _, eid := range a.draft.Effects {
				selEff[eid] = true
			}
		}

		list := ui.List(c.Key("eff-list"), &a.effectListState, len(effList)).Grow(1).FillWidth().MinHeight(80).KeepScrollbars(true)
		list.ItemKey(func(i int) any { return effList[i].ID }).
			Rows(func(row ui.ListRow) {
				eff := effList[row.Index]
				checked := selEff[eff.ID]
				r := ui.Row(row.Context).FillWidth().Padding(5, 8).Gap(8).AlignItems(ui.Center).Radius(6).Cursor(ui.CursorPointer)
				if checked {
					r.Background(ui.RGBA(81, 217, 199, 0.14)).Border(1, CyanActive.Alpha(0.65))
				} else if row.Hovered() {
					r.Background(BgCardHover)
				}
				r.Children(func() {
					box := ui.Box(row.Context).Size(15, 15).Radius(4).Center().Shrink(0)
					if checked {
						box.Background(CyanActive)
						box.Children(func() {
							ui.Text(row.Context, "✓").FontSize(a.fs(10.5)).Bold().TextColor(BgDeep)
						})
					} else {
						box.Border(1, TextMute)
					}
					ui.Column(row.Context).Grow(1).Gap(1).Children(func() {
						ui.Text(row.Context, eff.Name).FontSize(a.fs(11.5)).TextColor(TextPrimary)
						meta := fmt.Sprintf("#%d", eff.ID)
						if eff.Synthetic {
							meta += " [扩展]"
						}
						if eff.CallInCode != "" {
							meta += " · " + eff.CallInCode
						}
						if eff.GroupLabel != "" {
							meta += " · " + eff.GroupLabel
						}
						if eff.EnglishName != "" && !strings.Contains(eff.EnglishName, "Unresolved") {
							meta += " · " + eff.EnglishName
						}
						ui.Text(row.Context, meta).FontSize(a.fs(10)).TextColor(TextMute)
					})
				})
				if r.Clicked() {
					if a.globalEffectMode {
						if err := a.toggleCustomGlobalEffect(eff.ID); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已更新全星系配发并下发到代理")
						}
					} else if len(a.selectedIDs) == 0 {
						c.Toast("请先在「星球导航」或星图选中一颗星球，或切换到「全星系配发」")
					} else {
						a.toggleDraftEffect(eff.ID)
					}
				}
			})
	})
}

func (a *App) buildVariantFooter(c *ui.Context) {
	// Compact footer showing total configured planets and global overrides
	summary := fmt.Sprintf("总方案: %d 颗星球", len(a.plan.Targets))
	if n := len(a.plan.GlobalEffects); n > 0 {
		summary += fmt.Sprintf(" · 全星系配发 %d", n)
	}
	if n := len(a.plan.DisabledGlobalEffects); n > 0 {
		summary += fmt.Sprintf(" · 全局取消 %d", n)
	}
	if n := len(a.plan.EffectValueOverrides); n > 0 {
		summary += fmt.Sprintf(" · 数值覆盖 %d", n)
	}
	hasAnyConfigured := len(a.plan.Targets) > 0 ||
		len(a.plan.GlobalEffects) > 0 ||
		len(a.plan.DisabledGlobalEffects) > 0 ||
		len(a.plan.EffectValueOverrides) > 0

	ui.Row(c).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(2, 4).Children(func() {
		ui.Text(c, summary).FontSize(a.fs(11)).TextColor(TextDim)
		if hasAnyConfigured {
			if ui.Button(c.Key("view-all-cfg"), "查看全部已配置").Clicked() {
				if a.draftDirty() {
					if err := a.applyDraftToSelection(c); err != nil {
						c.Toast("未保存修改校验失败: " + err.Error())
						return
					}
					c.Toast("已保存当前星球修改")
				}
				a.selectedIDs = nil
				a.syncDraftFromSelection()
			}
		}
	})
}

func (a *App) buildConfiguredList(c *ui.Context) {
	ui.Column(c).Grow(1).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Textf(c, "已配置星球方案 (%d)", len(a.plan.Targets)).FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
			if len(a.plan.Targets) > 0 {
				if ui.Button(c.Key("save-all-cfg"), "全部下发").Clicked() {
					if err := a.saveAndDispatch(); err != nil {
						c.Toast(err.Error())
					} else {
						c.Toast("已热重载下发到代理")
					}
				}
			}
		})
		if len(a.plan.Targets) == 0 {
			ui.Text(c, "暂无已配置星球。请在星图上点击任意星球并勾选效果后点击「保存并下发到代理」。").FontSize(a.fs(11.5)).TextColor(TextMute)
			return
		}
		ui.Scroll(c.Key("cfg-scroll")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Gap(6).Children(func() {
				targets := slices.Clone(a.plan.Targets)
				for _, t := range targets {
					pl := a.galaxy.PlanetsByID[t.Planet]
					name := fmt.Sprintf("星球 #%d", t.Planet)
					if pl != nil {
						name = fmt.Sprintf("%s (#%d)", pl.DisplayName(), t.Planet)
					}
					card := ui.Row(c.Key(fmt.Sprintf("tgt-%d", t.Planet))).Padding(8).Gap(8).AlignItems(ui.Center).Radius(6).
						Background(BgMid).Border(1, BorderSub).Cursor(ui.CursorPointer)
					card.Children(func() {
						en := t.Enabled
						if ui.Switch(c.Key(fmt.Sprintf("tsw-%d", t.Planet)), &en).Changed() {
							if err := a.setTargetEnabled(t.Planet, en); err != nil {
								c.Toast("保存失败: " + err.Error())
							}
						}
						ui.Column(c).Grow(1).Gap(2).Children(func() {
							ui.Text(c, name).FontSize(a.fs(12)).Bold().TextColor(TextPrimary)
							ui.Textf(c, "效果: +%d / -%d · 战役=%v · 归属=%d", len(t.Effects), len(t.DisabledNativeEffects), t.Campaign, t.Owner).FontSize(a.fs(10.5)).TextColor(TextMute)
						})
						if ui.Button(c.Key(fmt.Sprintf("tgo-%d", t.Planet)), "定位").Clicked() {
							a.selectedIDs = []int{t.Planet}
							a.syncDraftFromSelection()
							if pl != nil {
								a.starMap.FocusPlanet(pl)
							}
						}
						if ui.Button(c.Key(fmt.Sprintf("tdel-%d", t.Planet)), "删").Clicked() {
							if err := a.deleteTarget(t.Planet); err != nil {
								c.Toast("删除失败: " + err.Error())
							}
						}
					})
				}
			})
		})
	})
}

func (a *App) buildProxyTab(c *ui.Context) {
	st := a.proxySrv.Stats()
	trusted := a.certsMgr.IsTrusted()

	ui.Scroll(c.Key("proxy-scroll")).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			// 1. Proxy Start/Stop & Dispatch Card
			ui.Column(c).Padding(10).Gap(8).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "代理服务与配置下发").FontSize(a.fs(13)).Bold().TextColor(HD2Gold)
					if st.Running {
						ui.Box(c).Padding(2, 8).Radius(999).Background(GreenOK.Alpha(0.18)).Border(1, GreenOK).Children(func() {
							ui.Textf(c, "运行中 :%d", st.Port).FontSize(a.fs(10.5)).TextColor(GreenOK)
						})
					} else {
						ui.Box(c).Padding(2, 8).Radius(999).Background(TextMute.Alpha(0.18)).Children(func() {
							ui.Text(c, "已停止").FontSize(a.fs(10.5)).TextColor(TextDim)
						})
					}
				})

				ui.Text(c, st.LastMessage).FontSize(a.fs(11.5)).TextColor(TextPrimary)

				ui.Row(c).Gap(8).Children(func() {
					if st.Running {
						if ui.Button(c.Key("stop-px"), "停止代理").Grow(1).Clicked() {
							a.stopProxy()
							c.Toast("代理已停止")
						}
						if ui.PrimaryButton(c.Key("re-push"), "热重载下发配置").Grow(1).Clicked() {
							appliedDraft, err := a.dispatchCurrent(c)
							if err != nil {
								c.Toast(err.Error())
							} else if appliedDraft {
								c.Toast("已保存当前修改并热重载下发到代理")
							} else {
								c.Toast("已热重载方案到运行中的代理")
							}
						}
					} else {
						if ui.PrimaryButton(c.Key("start-px"), "启动代理服务").Grow(1).Clicked() {
							if a.draftDirty() {
								if err := a.applyDraftToSelection(c); err != nil {
									c.Toast("保存当前修改失败: " + err.Error())
									return
								}
							}
							if !trusted {
								c.Toast("提示：尚未信任本机 CA 证书，请先点击下方「安装证书信任」")
							}
							if err := a.startProxy(); err != nil {
								c.Toast("启动代理失败: " + err.Error())
							} else {
								c.Toast("代理已启动并写入 Steam 桥接配置")
							}
						}
					}
				})

				ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Textf(c, "战况命中: %d", st.StatusHits).FontSize(a.fs(11)).TextColor(TextDim)
					if st.StatusCacheHits > 0 {
						ui.Textf(c, "本地缓存命中: %d", st.StatusCacheHits).FontSize(a.fs(11)).TextColor(GreenOK)
					}
					ui.Textf(c, "改写下发: %d", st.Rewrites).FontSize(a.fs(11)).TextColor(CyanActive)
					ui.Textf(c, "目录改写: %d", st.EffectsRewrites).FontSize(a.fs(11)).TextColor(HD2Gold)
					if st.ProgItemsRewrites > 0 {
						ui.Textf(c, "物品表注册: %d", st.ProgItemsRewrites).FontSize(a.fs(11)).TextColor(CyanBright)
					}
					if st.ArmoryInventoryHits > 0 {
						ui.Textf(c, "装备解锁: +%d", st.ArmoryInventoryAdded).FontSize(a.fs(11)).TextColor(GreenOK)
					}
					if st.WarInfoHits > 0 {
						ui.Textf(c, "WarInfo命中: %d", st.WarInfoHits).FontSize(a.fs(11)).TextColor(TextDim)
					}
					if st.WarInfoRewrites > 0 {
						ui.Textf(c, "地形改写: %d", st.WarInfoRewrites).FontSize(a.fs(11)).TextColor(GreenOK)
					}
					ui.Textf(c, "目录数: %d", st.CatalogCount).FontSize(a.fs(11)).TextColor(TextDim)
					if st.Running && a.plan.Terrain.Enabled && a.plan.Terrain.HasAnyOverride() {
						if st.WarInfoHits > 0 && st.AppliedTerrainDigest == a.plan.Terrain.Digest() {
							ui.Box(c).Padding(2, 7).Radius(999).Background(GreenOK.Alpha(0.16)).Border(1, GreenOK.Alpha(0.65)).Children(func() {
								ui.Text(c, "地形已送达游戏").FontSize(a.fs(10)).Bold().TextColor(GreenOK)
							})
						} else {
							ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.65)).Children(func() {
								ui.Text(c, "待重启游戏拉取 WarInfo 生效").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
							})
						}
					}
					if st.Running {
						if !a.settings.DisableExtendedStratagems {
							if st.ItemsCatalogReady && st.EffectsCatalogReady {
								ui.Box(c).Padding(2, 7).Radius(999).Background(CyanActive.Alpha(0.16)).Border(1, CyanActive.Alpha(0.70)).Children(func() {
									ui.Text(c, "全战备扩展表已就绪").FontSize(a.fs(10)).Bold().TextColor(CyanBright)
								})
							} else if a.hasSyntheticStratagemInPlan() {
								ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.65)).Children(func() {
									ui.Text(c, "待启动/重启游戏注册扩展战备表").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
								})
							}
						}
						currentDigest := a.plan.Digest()
						if st.StatusHits > 0 && st.AppliedPlanDigest == currentDigest {
							ui.Box(c).Padding(2, 7).Radius(999).Background(GreenOK.Alpha(0.16)).Border(1, GreenOK.Alpha(0.65)).Children(func() {
								ui.Text(c, "最新配置已送达游戏").FontSize(a.fs(10)).Bold().TextColor(GreenOK)
							})
						} else {
							ui.Box(c).Padding(2, 7).Radius(999).Background(HD2GoldDim).Border(1, HD2Gold.Alpha(0.65)).Children(func() {
								ui.Text(c, "待游戏拉取最新战况").FontSize(a.fs(10)).Bold().TextColor(HD2Gold)
							})
						}
					}
				})
				if st.Running && !st.LastStatusAt.IsZero() {
					currentDigest := a.plan.Digest()
					pollSec := config.NormalizeStatusPollSeconds(a.settings.StatusPollSeconds)
					if st.StatusHits > 0 && st.AppliedPlanDigest == currentDigest {
						ui.Textf(c, "上次战况拉取: %s · 当前配置已同步到游戏", st.LastStatusAt.Format("15:04:05")).FontSize(a.fs(10.5)).TextColor(TextMute)
					} else {
						nextAt := st.LastStatusAt.Add(time.Duration(pollSec) * time.Second)
						if pollSec < config.OfficialStatusPollSeconds {
							ui.Textf(c, "上次战况拉取: %s · 刷新频率 %d秒（本地 5 分钟上游缓存），预计 %s 后回舰或重开星图即自动热更新", st.LastStatusAt.Format("15:04:05"), pollSec, nextAt.Format("15:04:05")).FontSize(a.fs(10.5)).TextColor(TextDim)
						} else {
							ui.Textf(c, "上次战况拉取: %s · 官方默认 5 分钟拉取一次，预计 %s 后回舰或重开星图即自动热更新", st.LastStatusAt.Format("15:04:05"), nextAt.Format("15:04:05")).FontSize(a.fs(10.5)).TextColor(TextDim)
						}
					}
				}
			})

			// 2. Certificate Card
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "1. 本机 TLS 证书 (当前用户信任)").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
					if trusted {
						ui.Text(c, "已信任").FontSize(a.fs(11)).Bold().TextColor(GreenOK)
					} else {
						ui.Text(c, "未信任").FontSize(a.fs(11)).Bold().TextColor(ColorTerminids)
					}
				})
				ui.Textf(c, "仅解密 %s，写入 CurrentUser\\ROOT，不修改整机系统策略或 hosts。", "api.live.prod.thehelldiversgame.com").FontSize(a.fs(11)).TextColor(TextDim)
				thumb := a.certsMgr.Thumbprint()
				if len(thumb) > 16 {
					ui.Textf(c, "指纹: %s...%s", thumb[:10], thumb[len(thumb)-8:]).FontSize(a.fs(10.5)).TextColor(TextMute)
				}
				ui.Row(c).Gap(6).Children(func() {
					if !trusted {
						if ui.PrimaryButton(c.Key("inst-ca"), "安装证书信任").Grow(1).Clicked() {
							if err := a.certsMgr.InstallTrust(); err != nil {
								c.Toast("安装失败: " + err.Error())
							} else {
								c.Toast("已安装 CA 证书到当前用户受信任根证书库")
							}
						}
					} else {
						if ui.Button(c.Key("rem-ca"), "移除证书信任").Grow(1).Clicked() {
							if err := a.certsMgr.RemoveTrust(); err != nil {
								c.Toast("移除失败: " + err.Error())
							} else {
								c.Toast("已从当前用户证书库移除 CA")
							}
						}
					}
					if ui.Button(c.Key("regen-ca"), "重建 CA").Clicked() {
						if st.Running {
							c.Toast("请先停止代理再重建 CA")
						} else if err := a.certsMgr.GenerateCA(); err != nil {
							c.Toast(err.Error())
						} else {
							c.Toast("已生成新 CA（需重新安装信任）")
						}
					}
				})
			})

			// 3. Steam Launch Bridge Card
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Text(c, "2. Steam 启动选项桥接").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)
				ui.Text(c, "将下方命令粘贴到 Steam → 绝地潜兵 2 属性 → 通用 → 启动选项。代理关闭时正常直连游戏。").FontSize(a.fs(11)).TextColor(TextDim)

				exePath, _ := os.Executable()
				launchOpt := bridge.SteamLaunchOption(exePath)
				ui.Box(c).Padding(7, 9).Radius(6).Background(BgDeep).Border(1, BorderSub).Children(func() {
					ui.Text(c, launchOpt).FontSize(a.fs(10.5)).TextColor(CyanBright)
				})
				if ui.Button(c.Key("copy-steam"), "复制 Steam 启动选项").FillWidth().Clicked() {
					c.WriteClipboardThen(launchOpt, func(err error) {
						if err != nil {
							c.Toast("复制失败: " + err.Error())
						} else {
							c.Toast("已复制 Steam 启动选项到剪贴板")
						}
					})
				}
			})

			// 4. UI Font Scale, Upstream Proxy & Policy Settings
			ui.Column(c).Padding(10).Gap(7).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Text(c, "3. 界面字体、加速器与下发选项").FontSize(a.fs(12.5)).Bold().TextColor(HD2Gold)

				pct := int(math.Round(float64(a.fontScale()) * 100))
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "界面字体大小: %d%%", pct).FontSize(a.fs(11.5)).TextColor(TextPrimary)
					ui.Row(c).Gap(4).Children(func() {
						if ui.Button(c.Key("cfg-fs-down"), "-5%").Disabled(a.settings.FontScale <= 0.801).Clicked() {
							a.setFontScale(float64(a.fontScale()) - 0.05)
						}
						if ui.Button(c.Key("cfg-fs-up"), "+5%").Disabled(a.settings.FontScale >= 1.499).Clicked() {
							a.setFontScale(float64(a.fontScale()) + 0.05)
						}
					})
				})
				ui.Row(c).Wrap().Gap(5).Children(func() {
					presets := []struct {
						label string
						scale float64
					}{
						{"小 85%", 0.85},
						{"标准 100%", 1.0},
						{"大 115%", 1.15},
						{"特大 130%", 1.30},
					}
					for _, pr := range presets {
						active := math.Abs(float64(a.fontScale())-pr.scale) < 0.015
						k := c.Key(fmt.Sprintf("fs-%d", int(pr.scale*100)))
						var btn ui.Element
						if active {
							btn = ui.PrimaryButton(k, pr.label)
						} else {
							btn = ui.Button(k, pr.label)
						}
						if btn.Clicked() {
							a.setFontScale(pr.scale)
						}
					}
				})

				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "面板与侧栏布局").FontSize(a.fs(11.5)).TextColor(TextPrimary)
					if ui.Button(c.Key("cfg-reset-layout"), "重置界面布局").Clicked() {
						a.resetLayoutSettings()
						c.Toast("已重置左右栏宽度与面板位置")
					}
				})

				ui.Divider(c)

				pollSec := config.NormalizeStatusPollSeconds(a.settings.StatusPollSeconds)
				if pollSec < config.OfficialStatusPollSeconds {
					ui.Textf(c, "战况拉取频率: %d秒（本地 5 分钟上游缓存）", pollSec).FontSize(a.fs(11.5)).TextColor(TextPrimary)
				} else {
					ui.Text(c, "战况拉取频率: 官方默认 300秒").FontSize(a.fs(11.5)).TextColor(TextPrimary)
				}
				ui.Row(c).Wrap().Gap(5).Children(func() {
					pollPresets := []struct {
						label string
						sec   int
					}{
						{"15秒 (推荐)", 15},
						{"30秒", 30},
						{"60秒", 60},
						{"官方 300秒", 300},
					}
					for _, pr := range pollPresets {
						active := pollSec == pr.sec
						k := c.Key(fmt.Sprintf("cfg-poll-%d", pr.sec))
						var btn ui.Element
						if active {
							btn = ui.PrimaryButton(k, pr.label)
						} else {
							btn = ui.Button(k, pr.label)
						}
						if btn.Clicked() {
							a.settings.StatusPollSeconds = pr.sec
							_ = config.SaveSettings(a.profileDir, a.settings)
							a.proxySrv.UpdateSettings(a.settings)
							c.Toast(fmt.Sprintf("已将战况拉取频率设为 %d 秒（重启一次游戏生效）", pr.sec))
						}
					}
				})
				ui.Text(c, "改写 GameClient 中 GalacticWarStatus 轮询间隔加快局间热更新；启用时代理本地缓存官方原始战况 5 分钟，对官方 0 额外压力（修改后需重启一次游戏生效）。").FontSize(a.fs(10.5)).TextColor(TextMute)

				ui.Divider(c)

				changed := false
				if ui.Checkbox(c.Key("chk-up"), &a.settings.UseUpstreamProxy, "经由上游 HTTP 代理访问游戏 API（配合加速器）").Changed() {
					config.ResetProxyDetectCache()
					changed = true
				}
				if a.settings.UseUpstreamProxy {
					if ui.TextInput(c.Key("in-up"), &a.settings.UpstreamProxyURL).Placeholder("例如 http://127.0.0.1:7890").FillWidth().Changed() {
						config.ResetProxyDetectCache()
						changed = true
					}
					resolvedUp := a.settings.EffectiveUpstreamProxyURL()
					if resolvedUp != "" && strings.TrimSpace(a.settings.UpstreamProxyURL) == "" {
						ui.Text(c, "当前生效上游代理: "+resolvedUp+"（已自动识别本机代理；PlayFab 与游戏 API 均经此代理转发）").FontSize(a.fs(10.5)).TextColor(GreenOK)
					} else if resolvedUp != "" {
						ui.Text(c, "当前生效上游代理: "+resolvedUp+"（PlayFab 与游戏 API 均经此代理转发）").FontSize(a.fs(10.5)).TextColor(GreenOK)
					} else {
						ui.Text(c, "未检测到可用的本机 HTTP 代理端口，当前将直连（若使用 UU/雷神等进程模式加速器，请取消勾选此项）").FontSize(a.fs(10.5)).TextColor(ColorTerminids)
					}
				}
				enableExtStrat := !a.settings.DisableExtendedStratagems
				if ui.Checkbox(c.Key("chk-ext-strat"), &enableExtStrat, "启用全战备临时配发扩展目录（登录时自动注册，含秃鹫等全部战备）").Changed() {
					a.settings.DisableExtendedStratagems = !enableExtStrat
					changed = true
				}
				if ui.Checkbox(c.Key("chk-all-eff"), &a.settings.AllowAllEffects, "允许下发未出现在当前目录的效果（离线/实验模式）").Changed() {
					changed = true
				}
				if changed {
					_ = config.SaveSettings(a.profileDir, a.settings)
					a.proxySrv.UpdateSettings(a.settings)
				}

				ui.Row(c).Gap(6).Children(func() {
					if ui.Button(c.Key("imp-plan"), "导入方案 JSON").Grow(1).Clicked() {
						go a.importPlanDialog()
					}
					if ui.Button(c.Key("exp-plan"), "导出方案 JSON").Grow(1).Clicked() {
						go a.exportPlanDialog()
					}
				})

				ui.Divider(c)

				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					verText := "软件版本: " + version.Tag
					if a.latestRelease != nil {
						verText += " · 发现新版 " + a.latestRelease.TagName
					}
					ui.Text(c, verText).FontSize(a.fs(11.5)).Bold().TextColor(TextDim)
				})
				ui.Row(c).Gap(6).Children(func() {
					chkLbl := "检查更新"
					if a.checkingUpdate {
						chkLbl = "检查中..."
					}
					if ui.Button(c.Key("proxy-check-upd"), chkLbl).Disabled(a.checkingUpdate).Grow(1).Clicked() {
						a.triggerUpdateCheck(true)
					}
					if ui.Button(c.Key("proxy-open-rel"), "GitHub Releases").Grow(1).Clicked() {
						if ui.SafeToOpen(version.ReleasesPageURL) {
							c.OpenURL(version.ReleasesPageURL)
						}
					}
				})
			})

			// 5. Audit Logs
			ui.Column(c).Padding(10).Gap(6).Radius(8).Background(BgCard).Border(1, BorderSub).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "代理审计日志").FontSize(a.fs(12)).Bold().TextColor(TextDim)
					if len(st.Logs) > 0 {
						if ui.Button(c.Key("copy-proxy-logs"), "复制日志").Clicked() {
							c.WriteClipboardThen(strings.Join(st.Logs, "\n"), func(err error) {
								if err != nil {
									c.Toast("复制失败: " + err.Error())
								} else {
									c.Toast("已复制代理审计日志")
								}
							})
						}
					}
				})
				ui.Box(c).Height(130).FillWidth().Padding(8).Radius(6).Background(BgDeep).Border(1, BorderSub).Children(func() {
					ui.Scroll(c.Key("log-scroll")).Fill().Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							if len(st.Logs) == 0 {
								ui.Text(c, "暂无日志").FontSize(a.fs(10.5)).TextColor(TextMute)
							} else {
								for i := len(st.Logs) - 1; i >= 0; i-- {
									ui.Text(c, st.Logs[i]).FontSize(a.fs(10.5)).TextColor(TextDim)
								}
							}
						})
					})
				})
			})
		})
	})
}

func (a *App) importPlanDialog() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:  a.win,
		Title:   "导入星球变种方案 JSON",
		Filters: []mygo.FileFilter{{Name: "JSON 文件", Extensions: []string{"json"}}},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	b, err := os.ReadFile(paths[0])
	if err != nil {
		return
	}
	a.win.Update(func() {
		if err := a.importPlanBytes(b); err != nil {
			a.toastMsg = "导入失败: " + err.Error()
		} else {
			a.toastMsg = fmt.Sprintf("已导入 %d 颗星球方案并下发", len(a.plan.Targets))
		}
	})
}

func (a *App) exportPlanDialog() {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      a.win,
		Title:       "导出星球变种方案 JSON",
		DefaultPath: "hd2-cpv-plan.json",
		Filters:     []mygo.FileFilter{{Name: "JSON 文件", Extensions: []string{"json"}}},
	})
	if err != nil || path == "" {
		return
	}
	_ = a.exportPlanFile(path)
}

func parseLeadingOptionInt(s string, fallback int) int {
	l := strings.LastIndex(s, "(")
	r := strings.LastIndex(s, ")")
	if l >= 0 && r > l+1 {
		if v, err := strconv.Atoi(s[l+1 : r]); err == nil {
			return v
		}
	}
	return fallback
}

func findOptionByInt(options []string, v int) string {
	suffix := fmt.Sprintf("(%d)", v)
	for _, opt := range options {
		if strings.HasSuffix(opt, suffix) {
			return opt
		}
	}
	return options[0]
}

func (a *App) assignDefenseSource(pid int) {
	if slices.Contains(a.selectedIDs, pid) {
		return
	}
	a.draft.DefenseSource = pid
	if pl := a.galaxy.PlanetsByID[pid]; pl != nil && pl.Owner >= 2 && pl.Owner <= 4 {
		a.draft.CampaignRace = pl.Owner
		a.draftRaceStr = findOptionByInt(campRaceOptions, pl.Owner)
	}
}
