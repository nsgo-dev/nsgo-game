package editor

import (
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dock"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// dockedPanelKey reports whether a panel view is rendered inside EditorView's ui.DockArea,
// so panel views fill their dock slot instead of keeping fixed standalone dimensions.
var dockedPanelKey = core.NewKey("editor.dockedPanel", false)

func isDockedPanel(cx *core.Scope) bool {
	return dockedPanelKey.Use(cx)
}

// dockedStyle returns a panel container style that fills its dock slot when rendered inside ui.DockArea,
// or fallback when the panel view is embedded standalone outside EditorView.
func dockedStyle(cx *core.Scope, fallback core.Style) core.Style {
	if !isDockedPanel(cx) {
		return fallback
	}
	s := fallback
	s.Width = core.Length{}
	s.Height = core.Length{}
	s.FlexGrow = 1
	s.FlexShrink = core.Shrink(1)
	s.FlexBasis = core.Pt(0)
	s.MinWidth = core.Pt(0)
	s.MinHeight = core.Pt(0)
	s.Overflow = core.Hidden
	s.Borders = core.Edges{}
	return s
}

// editorDockView renders the editor's workspace on NSGo's ui.DockArea, wrapped in a single
// dragdrop.Area so dragging assets and models from docked panels onto the viewport works across regions.
func editorDockView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	dockedPanelKey.Provide(cx, true)
	areaRef := &dock.AreaRef{}
	ed.dock.areaRef = areaRef
	cx.Cleanup(func() {
		if ed.dock.areaRef == areaRef {
			ed.dock.areaRef = nil
		}
	})

	dockSig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return ed.dockSyncKey()
	})
	layoutGetter := func() dock.Layout {
		_ = dockSig.Get()
		return ed.DockLayout()
	}

	return core.View{
		Style: core.Style{
			Direction: core.Row,
			FlexGrow:  1,
			FlexBasis: core.Pt(0),
			MinWidth:  core.Pt(0),
			MinHeight: core.Pt(0),
			Overflow:  core.Hidden,
		},
		Children: []core.Node{
			dragdrop.Area{
				Children: []core.Node{
					ui.DockArea{
						Ref:    areaRef,
						TestID: "editor-dock-area",
						Layout: layoutGetter,
						OnLayoutChange: func(next dock.Layout) {
							ed.SetDockLayout(next)
						},
						Panels: map[string]dock.PanelOptions{
							PanelViewport: {NoClose: true},
						},
						HandleLabel: ed.T("dockExtra.resizePanel"),
						HandleStyleFunc: func() core.Style {
							return core.Style{Background: ed.Palette(cx).Line}
						},
						Style: core.Style{
							FlexGrow:  1,
							FlexBasis: core.Pt(0),
							MinWidth:  core.Pt(0),
							MinHeight: core.Pt(0),
						},
						GroupStyle: core.Style{
							FlexBasis: core.Pt(0),
							Overflow:  core.Hidden,
						},
						ContentStyle: core.Style{
							FlexBasis: core.Pt(0),
							Overflow:  core.Hidden,
						},
						TabBarStyle: core.Style{
							MinHeight: core.Pt(24),
							Overflow:  core.Hidden,
						},
						TabStyle: core.Style{
							Padding: core.Symmetric(0, 8),
						},
						RenderTab: func(cx *core.Scope, tab dock.Tab) core.Node {
							titleMemo := core.NewMemo(cx, func() string {
								_ = rev.Get()
								if tab.Key == PanelSceneTree && ed.LeftRailMode() == LeftRailAssets {
									return ed.T("assetDrawer.modeAssets")
								}
								return ed.panelTitle(tab.Key)
							})
							return core.View{
								TestID: "dock-tab-" + tab.Key,
								Children: []core.Node{
									core.Dynamic(func(cx *core.Scope) core.Node {
										title := titleMemo.Get()
										closeLabel := ""
										if tab.Key != PanelViewport {
											closeLabel = ed.T("dockExtra.closePanel", l10n.Param("title", title))
										}
										return ui.DockTabLabel{
											Tab:        tab,
											Text:       title,
											CloseLabel: closeLabel,
										}
									}),
								},
							}
						},
						RenderDragPreview: func(cx *core.Scope, tab dock.Tab) core.Node {
							return core.View{
								Style: core.Style{
									Padding:      core.Symmetric(4, 10),
									CornerRadius: ui.RadiusSmall,
									BorderWidth:  1,
								},
								StyleFunc: func() core.Style {
									p := ed.Palette(cx)
									return core.Style{
										BorderColor: p.LineRaised,
										Background:  p.Raised,
									}
								},
								Children: []core.Node{
									core.Text{
										Content: ed.panelTitle(tab.Key),
										Style: core.Style{
											FontSize:   12,
											FontWeight: 600,
										},
										StyleFunc: func() core.Style {
											return core.Style{Color: ed.Palette(cx).TextPrimary}
										},
									},
								},
							}
						},
						RenderPanel: func(cx *core.Scope, key string) core.Node {
							return core.View{
								Style: core.Style{
									Position: core.Absolute,
									Top:      core.Pt(0),
									Right:    core.Pt(0),
									Bottom:   core.Pt(0),
									Left:     core.Pt(0),
									Overflow: core.Hidden,
								},
								Children: []core.Node{renderDockedPanel(cx, ed, rev, key)},
							}
						},
						RenderEmpty: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									FlexGrow:       1,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
									core.Text{
										Content: ed.T("dockExtra.noPanelsOpen"),
										Style:   core.Style{FontSize: 12},
										StyleFunc: func() core.Style {
											return core.Style{Color: ed.Palette(cx).TextMuted}
										},
									},
								},
							}
						},
					},
				},
			},
		},
	}
}

func renderDockedPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], key string) core.Node {
	switch key {
	case PanelViewport:
		splitStackRef := &core.Ref{}
		vpRef := ed.focus.ctrl.rootRef(RegionViewport)
		var assetsDragStartH core.Points
		var assetsDragMaxH core.Points
		applyAssetsSplitDrag := func(offset core.Points) {
			raw := assetsDragStartH + offset
			if raw < assetsViewportCollapseSnap {
				ed.SetAssetsViewportHeight(0)
				return
			}
			if assetsDragMaxH > 0 && raw > assetsDragMaxH+40 {
				ed.SetAssetDrawerCollapsed(true)
				return
			}
			clamped := max(minAssetsViewportHeight, raw)
			if assetsDragMaxH > 0 {
				clamped = min(clamped, assetsDragMaxH)
			}
			ed.SetAssetsViewportHeight(clamped)
		}
		return core.View{
			TestID: "editor-center-column",
			Style: core.Style{
				Direction: core.Row,
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinWidth:  core.Pt(0),
				MinHeight: core.Pt(0),
				Overflow:  core.Hidden,
			},
			Children: []core.Node{
				core.View{
					Ref: splitStackRef,
					Style: core.Style{
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						MinWidth:  core.Pt(0),
						MinHeight: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						SceneTabsView(cx, ed, rev),
						playReplayBannerView(ed, rev),
						core.View{
							Ref:    vpRef,
							TestID: "editor-region-viewport",
							Role:   core.RoleRegion,
							Label:  ed.T("region.viewport"),
							Focusable: func() bool {
								return ed.focus.ctrl != nil && ed.focus.ctrl.fallbackRegion.Get() == RegionViewport
							},
							OnFocusIn: func() {
								if ed.focus.ctrl != nil {
									ed.focus.ctrl.onRegionFocusIn(RegionViewport)
								}
							},
							OnFocusOut: func() {
								if ed.focus.ctrl != nil {
									ed.focus.ctrl.onRegionFocusOut(RegionViewport)
								}
							},
							StyleFunc: func() core.Style {
								_ = rev.Get()
								var baseStyle core.Style
								if ed.LeftRailMode() == LeftRailAssets && !ed.AssetDrawerCollapsed() {
									baseStyle = core.Style{
										Height:     core.Pt(ed.AssetsViewportHeight()),
										FlexShrink: core.NoShrink,
										Overflow:   core.Hidden,
									}
								} else {
									baseStyle = core.Style{
										FlexGrow:  1,
										FlexBasis: core.Pt(0),
										MinHeight: core.Pt(88),
										Overflow:  core.Hidden,
									}
								}
								if ed.focus.ctrl == nil {
									return baseStyle
								}
								return ed.focus.ctrl.regionOutlineStyle(RegionViewport, baseStyle)
							},
							Children: []core.Node{
								ViewportView(cx, ed, rev),
								// Draw the inset F6 region ring over the opaque Canvas child so macOS
								// layer compositing never obscures the Viewport region indicator.
								core.Show{
									When: func() bool {
										return ed.focus.ctrl != nil && ed.focus.ctrl.activeRegionRing.Get() == RegionViewport
									},
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											TestID:        "editor-region-viewport-ring",
											PointerEvents: core.PointerEventsNone,
											StyleFunc: func() core.Style {
												return core.Style{
													Position:    core.Absolute,
													Top:         core.Pt(0),
													Right:       core.Pt(0),
													Bottom:      core.Pt(0),
													Left:        core.Pt(0),
													BorderWidth: 2,
													BorderColor: ed.Palette(cx).Accent.Edge,
												}
											},
										}
									},
								},
							},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.LeftRailMode() == LeftRailAssets
							},
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										p := ed.Palette(cx)
										return core.Style{
											Height:         core.Pt(8),
											FlexShrink:     core.NoShrink,
											Position:       core.Relative,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Background:     p.Panel,
											Borders:        core.Edges{Top: 1},
											BorderColor:    p.Line,
										}
									},
									Children: []core.Node{
										core.View{
											PointerEvents: core.PointerEventsNone,
											StyleFunc: func() core.Style {
												return core.Style{
													Width:        core.Pt(32),
													Height:       core.Pt(3),
													CornerRadius: 1.5,
													Background:   ed.Palette(cx).LineRaised,
												}
											},
										},
										ui.ResizeHandle{
											TestID:    "assets-drawer-resize-handle",
											Axis:      base.Vertical,
											Edge:      base.HandleLeading,
											Thickness: 8,
											Label:     ed.T("assetDrawer.resizeLabel"),
											StyleFunc: func() core.Style {
												p := ed.Palette(cx)
												return core.Style{
													Background: core.Transparent,
													GroupStyle: &core.GroupStyle{
														Hover:  &core.Style{Background: p.Accent.Edge, Height: core.Pt(2)},
														Active: &core.Style{Background: p.Accent.Edge, Height: core.Pt(2)},
													},
												}
											},
											OnDragStart: func() {
												if b, ok := vpRef.Bounds(); ok && (b.Size.Height > 0 || ed.AssetsViewportHeight() == 0) {
													assetsDragStartH = b.Size.Height
												} else {
													assetsDragStartH = ed.AssetsViewportHeight()
												}
												if sb, ok := splitStackRef.Bounds(); ok && sb.Size.Height > 0 {
													assetsDragMaxH = max(minAssetsViewportHeight, sb.Size.Height-32-minAssetDrawerHeight)
												} else {
													assetsDragMaxH = 560
												}
											},
											OnDragMove: applyAssetsSplitDrag,
											OnDragEnd:  applyAssetsSplitDrag,
											OnDoublePress: func() {
												ed.ResetAssetsSplit()
											},
										},
									},
								}
							},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.LeftRailMode() == LeftRailAssets
							},
							Then: func(cx *core.Scope) core.Node {
								return AssetDrawerView(cx, ed, rev)
							},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.LeftRailMode() != LeftRailAssets && ed.ViewMode == ViewMode3D && !ed.Playing()
							},
							Then: func(cx *core.Scope) core.Node {
								return Viewport3DModelsStripView(cx, ed, rev)
							},
						},
						ProfilerStripView(cx, ed, rev),
					},
				},
				TilePaletteView(cx, ed, rev),
				GridMapPaletteView(cx, ed, rev),
			},
		}
	case PanelSceneTree:
		return core.View{
			Ref:    ed.focus.ctrl.rootRef(RegionSceneTree),
			TestID: "editor-region-scene-tree",
			Role:   core.RoleRegion,
			Label:  ed.T("region.sceneTree"),
			Focusable: func() bool {
				return ed.focus.ctrl != nil && ed.focus.ctrl.fallbackRegion.Get() == RegionSceneTree
			},
			OnFocusIn: func() {
				if ed.focus.ctrl != nil {
					ed.focus.ctrl.onRegionFocusIn(RegionSceneTree)
				}
			},
			OnFocusOut: func() {
				if ed.focus.ctrl != nil {
					ed.focus.ctrl.onRegionFocusOut(RegionSceneTree)
				}
			},
			StyleFunc: func() core.Style {
				base := core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(0),
					MinHeight:  core.Pt(0),
					Overflow:   core.Hidden,
				}
				if ed.focus.ctrl == nil {
					return base
				}
				return ed.focus.ctrl.regionOutlineStyle(RegionSceneTree, base)
			},
			Children: []core.Node{
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return ed.LeftRailMode() == LeftRailAssets
					},
					Then: func(cx *core.Scope) core.Node {
						return AssetsLeftRailView(cx, ed, rev)
					},
					Else: func(cx *core.Scope) core.Node {
						return leftRailSceneView(cx, ed, rev)
					},
				},
			},
		}
	case PanelLayers:
		return LayersView(cx, ed, rev)
	case PanelWorldLayers:
		return WorldLayersView(cx, ed, rev)
	case PanelAssets:
		return AssetBrowserView(cx, ed, rev)
	case PanelFiles:
		return FilesView(cx, ed, rev)
	case PanelLibrary:
		return LibraryView(cx, ed, rev)
	case PanelInspector:
		return core.View{
			Ref:    ed.focus.ctrl.rootRef(RegionInspector),
			TestID: "editor-region-inspector",
			Role:   core.RoleRegion,
			Label:  ed.T("region.inspector"),
			Focusable: func() bool {
				return ed.focus.ctrl != nil && ed.focus.ctrl.fallbackRegion.Get() == RegionInspector
			},
			OnFocusIn: func() {
				if ed.focus.ctrl != nil {
					ed.focus.ctrl.onRegionFocusIn(RegionInspector)
				}
			},
			OnFocusOut: func() {
				if ed.focus.ctrl != nil {
					ed.focus.ctrl.onRegionFocusOut(RegionInspector)
				}
			},
			StyleFunc: func() core.Style {
				base := core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(0),
					MinHeight:  core.Pt(0),
					Overflow:   core.Hidden,
				}
				if ed.focus.ctrl == nil {
					return base
				}
				return ed.focus.ctrl.regionOutlineStyle(RegionInspector, base)
			},
			Children: []core.Node{
				core.Show{
					When: func() bool {
						_ = rev.Get()
						return !ed.Playing() && ed.HistoryPanelOpen()
					},
					Then: func(cx *core.Scope) core.Node {
						return HistoryPanelView(cx, ed, rev)
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.LeftRailMode() == LeftRailAssets
							},
							Then: func(cx *core.Scope) core.Node {
								return AssetInspectorView(cx, ed, rev)
							},
							Else: func(cx *core.Scope) core.Node {
								return core.Show{
									When: func() bool {
										_ = rev.Get()
										return !ed.Playing() && ed.ProblemAgentPanelOpen()
									},
									Then: func(cx *core.Scope) core.Node {
										return ProblemAgentPanelView(cx, ed, rev)
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool {
												_ = rev.Get()
												return !ed.Playing() && ed.ViewMode == ViewMode2D && ed.TileReviewOpen()
											},
											Then: func(cx *core.Scope) core.Node {
												return TileReviewPanelView(cx, ed, rev)
											},
											Else: func(cx *core.Scope) core.Node {
												return core.Show{
													When: func() bool {
														_ = rev.Get()
														return ed.SketchPanelOpen()
													},
													Then: func(cx *core.Scope) core.Node {
														return SketchPanelView(cx, ed, rev)
													},
													Else: func(cx *core.Scope) core.Node {
														return RightRailView(cx, ed, rev)
													},
												}
											},
										}
									},
								}
							},
						}
					},
				},
			},
		}
	case PanelProblems:
		return ProblemsView(cx, ed, rev)
	case PanelOutput:
		return OutputPanelView(cx, ed, rev)
	case PanelProfiler:
		return ProfilerPanelView(cx, ed, rev)
	case PanelVisualLog:
		return VisualLogPanelView(cx, ed, rev)
	case PanelSearch:
		return SearchPanelView(cx, ed, rev)
	case PanelAnimation:
		return AnimationPanelView(cx, ed, rev)
	case PanelStates:
		return StatesPanelView(cx, ed, rev)
	case PanelAnimGraph:
		return AnimGraphPanelView(cx, ed, rev)
	case PanelBehaviorTree:
		return BehaviorTreePanelView(cx, ed, rev)
	case PanelYarn:
		return YarnPanelView(cx, ed, rev)
	case PanelTileset:
		return TilesetEditorPanelView(cx, ed, rev)
	case PanelTerrain:
		return TerrainPanelView(cx, ed, rev)
	case PanelRig:
		return RigPanelView(cx, ed, rev)
	case PanelParticles:
		return ParticleEditorPanelView(cx, ed, rev)
	case PanelParticles3D:
		return Particles3DPanelView(cx, ed, rev)
	case PanelMaterial:
		return MaterialEditorPanelView(cx, ed, rev)
	case PanelEnvironment:
		return EnvironmentPanelView(cx, ed, rev)
	case PanelBakeExport3D:
		return BakeExport3DPanelView(cx, ed, rev)
	case PanelDataTable:
		return DataTablePanelView(cx, ed, rev)
	case PanelNavMesh:
		return NavMeshPanelView(cx, ed, rev)
	case PanelLocalization:
		return LocalizationPanelView(cx, ed, rev)
	default:
		if p, pn, ok := ed.registeredPluginPanel(key); ok {
			return pluginPanelView(cx, ed, rev, dockedPanel{plugin: p.Name, owner: p, panel: pn})
		}
		return nil
	}
}
