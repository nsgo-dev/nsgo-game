package editor

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// FilesView renders the file browser: the files and directories of the open project (ProjectFiles), an Open button that opens the selected scene in the editor (OpenScene), and a path field with a Move button that renames or moves the selected file through MoveFile, so every reference to it follows and Undo moves it back. Pressing a row selects it and puts its path in the field, and pressing a scene file (*.scene.yaml, *.scene.yml, or one listed under autoload.scenes, as OpenProblem names scenes) twice opens it as Open does; while the scene or project has unsaved edits, opening asks first in EditorView, which shows the prompt, and is refused elsewhere. Refresh lists the files again after something outside the editor changed them. It renders nothing while no project is open.
func FilesView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	type targetDraft struct {
		rev  uint64
		text string
	}
	draft := core.NewSignal(cx, targetDraft{})
	targetText := func() string {
		_ = rev.Get()
		d := draft.Get()
		if d.rev == ed.selectedFileRev && ed.selectedFileRev != 0 {
			return d.text
		}
		return ed.SelectedFile
	}
	refresh := core.NewSignal(cx, 0)
	// The listing reads the disk, so it is made again only when the project or its files change, not on every edit.
	listing := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return fmt.Sprintf("%s\x00%d\x00%d", ed.ProjectPath, ed.filesRev, refresh.Get())
	})
	type listed struct {
		files []ProjectFile
		err   error
	}
	files := core.NewMemoFunc(cx, func() listed {
		_ = listing.Get()
		got, err := ed.ProjectFiles()
		return listed{got, err}
	}, func(a, b listed) bool { return slices.Equal(a.files, b.files) && a.err == b.err })
	// current is the selected path while the project still holds it: after an undo moves it away, nothing is selected and the field is empty.
	current := core.NewMemo(cx, func() string {
		_ = rev.Get()
		s := ed.SelectedFile
		if s == "" || !slices.ContainsFunc(files.Get().files, func(f ProjectFile) bool { return f.Path == s }) {
			return ""
		}
		return s
	})
	open := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.Project != nil && ed.ProjectPath != ""
	})

	list := core.Dynamic(func(cx *core.Scope) core.Node {
		l := files.Get()
		if err := l.err; err != nil {
			return core.Text{
				TestID:  "files-error",
				Content: err.Error(),
				Style:   core.Style{FontSize: 11, Color: colors.Muted()},
			}
		}
		rows := make([]core.Node, 0, len(l.files))
		for _, f := range l.files {
			p := f.Path
			isDir := f.Dir
			name := path.Base(p)
			if isDir {
				name += "/"
			}
			isScene := !isDir && isProjectScene(ed.Project, p)
			rowChildren := []core.Node{core.Text{
				Content: name,
				Style:   core.Style{FontSize: 12, Color: colors.Text(), FlexGrow: 1, FlexShrink: core.Shrink(1)},
			}}
			if isScene {
				rowChildren = append(rowChildren, ui.Button{
					TestID:  "files-place-" + p,
					Text:    "+",
					Label:   ed.T("files.placeSceneLabel"),
					Size:    ui.SizeSmall,
					Variant: ui.ButtonSecondary,
					Disabled: func() bool {
						_ = rev.Get()
						return ed.Playing() || p == ed.ScenePath
					},
					OnPress: func() {
						cx, cy := ed.defaultPlacePos()
						_, err := ed.PlaceScene(ed.ActiveLayer, p, cx, cy)
						ed.report(err)
					},
				})
			}
			rowView := core.View{
				TestID: "files-row-" + p,
				StyleFunc: func() core.Style {
					bg := colors.Inset()
					if current.Get() == p {
						bg = colors.Raised()
					}
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          4,
						Padding:      core.Symmetric(3, 6),
						Margin:       core.Edges{Left: core.Points(6 * strings.Count(p, "/"))},
						CornerRadius: 4,
						Background:   bg,
						FocusVisible: ed.Palette(cx).FocusRing(-2),
					}
				},
				OnPress: func(ev core.PressEvent) {
					ed.SelectFile(p)
					if ev.Clicks == 2 && !isDir && !ed.Playing() {
						switch {
						case isMaterialFile(p):
							ed.report(ed.OpenMaterialProjectFile(p))
						case isStatesFile(p):
							ed.report(ed.OpenStatesProjectFile(p))
						case isAnimGraphFile(p):
							ed.report(ed.OpenAnimGraphProjectFile(p))
						case isBehaviorTreeFile(p):
							ed.report(ed.OpenBehaviorTreeProjectFile(p))
						case isYarnFile(p):
							ed.report(ed.OpenYarnProjectFile(p))
						case isCutsceneFile(p):
							ed.report(ed.OpenCutsceneProjectFile(p))
						case isTilesetFile(p):
							ed.report(ed.OpenTilesetProjectFile(p))
						case isTerrainFile(p):
							ed.report(ed.OpenTerrainProjectFile(p))
						case isParticleFilePath(p):
							ed.report(ed.OpenParticleEmitterProjectFile(p))
						case isParticles3DFilePath(p):
							ed.report(ed.OpenParticles3DProjectFile(p))
						case isRoomsFile(p):
							ed.report(ed.OpenRoomsProjectFile(p))
						case isRigFile(p):
							ed.report(ed.OpenRigProjectFile(p, ""))
						case isGridMapFile(p):
							ed.report(ed.OpenGridMapProjectFile(p))
						case isDataTableFile(p):
							ed.report(ed.OpenDataTableProjectFile(p))
						case isAnimationFile(p):
							ed.report(ed.OpenClipProjectFile(p))
						case isScreenFile(p):
							ed.report(ed.OpenHUDScreen(p))
						case isPlaytestReportFile(p):
							ed.report(ed.OpenPlaytestReportFile(p))
						case isProjectScene(ed.Project, p) && p != ed.ScenePath:
							ed.report(ed.RequestOpenScene(p))
						}
					}
				},
				Children: rowChildren,
			}
			var trigger core.Node = rowView
			if isScene {
				trigger = dragdrop.Source{
					View: rowView,
					Data: func() any {
						if ed.Playing() || p == ed.ScenePath {
							return nil
						}
						return sceneFileDrag{path: p}
					},
					Preview: func(any) core.Node {
						return core.Text{
							Content: name,
							Style: core.Style{
								FontSize:     12,
								Padding:      core.Symmetric(4, 8),
								CornerRadius: 4,
								Color:        colors.Text(),
								Background:   colors.Raised(),
							},
						}
					},
				}
			}
			ctxDir := p
			if !isDir {
				ctxDir = path.Dir(p)
				if ctxDir == "." {
					ctxDir = ""
				}
			}
			rows = append(rows, ui.ContextMenu{
				TestID:  "files-menu-" + p,
				Trigger: trigger,
				Children: []core.Node{
					ui.MenuItem{
						TestID:   "files-ctx-find-usages-" + p,
						Text:     ed.T("files.findUsages"),
						Shortcut: "⇧F12",
						Disabled: func() bool { _ = rev.Get(); return ed.Playing() },
						OnSelect: func() {
							ed.SelectFile(p)
							ed.report(ed.OpenUsagesScreen(p))
						},
					},
					ui.MenuItem{
						TestID:   "files-ctx-rename-safely-" + p,
						Text:     ed.T("files.renameSafely"),
						Shortcut: "F2",
						Disabled: func() bool { _ = rev.Get(); return ed.Playing() },
						OnSelect: func() {
							ed.SelectFile(p)
							if err := ed.OpenUsagesScreen(p); err != nil {
								ed.report(err)
								return
							}
							ed.report(ed.StartSafeRename())
						},
					},
					ui.MenuSeparator{},
					ui.MenuItem{
						TestID:   "files-ctx-new-rig-" + p,
						Text:     ed.T("menu.newRig"),
						Disabled: func() bool { _ = rev.Get(); return ed.Playing() || ed.ProjectPath == "" },
						OnSelect: func() {
							ed.report(ed.OpenNewAssetDialog(NewAssetRig, ctxDir))
						},
					},
					ui.MenuItem{
						TestID:   "files-ctx-new-gridmap-" + p,
						Text:     ed.T("menu.newGridMap"),
						Disabled: func() bool { _ = rev.Get(); return ed.Playing() || ed.ProjectPath == "" },
						OnSelect: func() {
							ed.report(ed.OpenNewAssetDialog(NewAssetGridMap, ctxDir))
						},
					},
					ui.MenuItem{
						TestID:   "files-ctx-new-tileset-" + p,
						Text:     ed.T("menu.newTileset"),
						Disabled: func() bool { _ = rev.Get(); return ed.Playing() || ed.ProjectPath == "" },
						OnSelect: func() {
							ed.report(ed.OpenNewAssetDialog(NewAssetTileset, ctxDir))
						},
					},
					pluginContextMenuNodes{
						ed:           ed,
						rev:          rev,
						target:       TargetFile,
						ref:          ContextRef{File: p},
						testIDPrefix: "files-ctx",
						leadingSep:   true,
						disabled:     func() bool { _ = rev.Get(); return ed.Playing() },
					},
				},
			})
		}
		return core.View{Style: core.Style{Gap: 1}, Children: rows}
	})

	return core.Show{
		When: open.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "file-browser",
				Style: dockedStyle(cx, core.Style{
					FlexGrow:    1,
					FlexBasis:   core.Pt(0),
					Background:  colors.Surface(),
					Borders:     core.Edges{Top: 1},
					BorderColor: colors.Line(),
					Padding:     core.All(6),
					Gap:         4,
				}),
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Text{
								TestID:  "files-title",
								Content: ed.T("files.title"),
								Style:   core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text(), FlexGrow: 1},
							},
							ui.Button{
								TestID:  "files-open",
								Text:    ed.T("files.open"),
								Label:   ed.T("files.openLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									p := current.Get()
									if ed.Playing() || p == "" || slices.ContainsFunc(files.Get().files, func(f ProjectFile) bool { return f.Path == p && f.Dir }) {
										return true
									}
									if isMaterialFile(p) || isStatesFile(p) || isAnimGraphFile(p) || isBehaviorTreeFile(p) || isYarnFile(p) || isCutsceneFile(p) || isTilesetFile(p) || isParticleFilePath(p) || isParticles3DFilePath(p) || isRoomsFile(p) || isRigFile(p) || isGridMapFile(p) || isTerrainFile(p) || isDataTableFile(p) || isAnimationFile(p) || isScreenFile(p) || isPlaytestReportFile(p) {
										return false
									}
									return p == ed.ScenePath || !isProjectScene(ed.Project, p)
								},
								OnPress: func() {
									if p := current.Get(); p != "" {
										switch {
										case isMaterialFile(p):
											ed.report(ed.OpenMaterialProjectFile(p))
										case isStatesFile(p):
											ed.report(ed.OpenStatesProjectFile(p))
										case isAnimGraphFile(p):
											ed.report(ed.OpenAnimGraphProjectFile(p))
										case isBehaviorTreeFile(p):
											ed.report(ed.OpenBehaviorTreeProjectFile(p))
										case isYarnFile(p):
											ed.report(ed.OpenYarnProjectFile(p))
										case isCutsceneFile(p):
											ed.report(ed.OpenCutsceneProjectFile(p))
										case isTilesetFile(p):
											ed.report(ed.OpenTilesetProjectFile(p))
										case isParticleFilePath(p):
											ed.report(ed.OpenParticleEmitterProjectFile(p))
										case isParticles3DFilePath(p):
											ed.report(ed.OpenParticles3DProjectFile(p))
										case isRoomsFile(p):
											ed.report(ed.OpenRoomsProjectFile(p))
										case isRigFile(p):
											ed.report(ed.OpenRigProjectFile(p, ""))
										case isGridMapFile(p):
											ed.report(ed.OpenGridMapProjectFile(p))
										case isTerrainFile(p):
											ed.report(ed.OpenTerrainProjectFile(p))
										case isDataTableFile(p):
											ed.report(ed.OpenDataTableProjectFile(p))
										case isAnimationFile(p):
											ed.report(ed.OpenClipProjectFile(p))
										case isScreenFile(p):
											ed.report(ed.OpenHUDScreen(p))
										case isPlaytestReportFile(p):
											ed.report(ed.OpenPlaytestReportFile(p))
										default:
											ed.report(ed.RequestOpenScene(p))
										}
									}
								},
							},
							ui.Button{
								TestID:  "files-place-scene",
								Text:    ed.T("files.placeScene"),
								Label:   ed.T("files.placeSceneLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									p := current.Get()
									if ed.Playing() || p == "" || p == ed.ScenePath {
										return true
									}
									if slices.ContainsFunc(files.Get().files, func(f ProjectFile) bool { return f.Path == p && f.Dir }) {
										return true
									}
									return !isProjectScene(ed.Project, p)
								},
								OnPress: func() {
									if p := current.Get(); p != "" {
										cx, cy := ed.defaultPlacePos()
										_, err := ed.PlaceScene(ed.ActiveLayer, p, cx, cy)
										ed.report(err)
									}
								},
							},
							ui.Button{
								TestID:  "files-refresh",
								Text:    ed.T("files.refresh"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								OnPress: func() {
									refresh.Set(refresh.Get() + 1)
									ed.report(ed.RefreshSearch())
								},
							},
						},
					},
					ui.ScrollView{
						Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
						Children: []core.Node{ownDragArea(cx, list)},
					},
					specInputField(cx, ed, ui.Input{
						TestID:   "files-path",
						Label:    ed.T("files.newPathLabel"),
						Disabled: func() bool { return current.Get() == "" },
						Value: func() string {
							if current.Get() == "" {
								return ""
							}
							return targetText()
						},
						OnChange: func(v string) {
							draft.Set(targetDraft{rev: ed.selectedFileRev, text: v})
						},
					}),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TestID:  "files-move",
								Text:    ed.T("files.move"),
								Label:   ed.T("files.moveLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									from, to := current.Get(), strings.TrimSpace(targetText())
									return ed.Playing() || from == "" || to == "" || to == from
								},
								OnPress: func() {
									from, to := current.Get(), strings.TrimSpace(targetText())
									if from == "" {
										return
									}
									if err := ed.MoveFile(from, to); err != nil {
										ed.report(err)
										return
									}
									ed.SelectFile(to)
								},
							},
							ui.Button{
								TestID:  "files-open-table",
								Text:    ed.T("files.openTable"),
								Label:   ed.T("files.openTableLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									if ed.Playing() {
										return true
									}
									from := current.Get()
									if from == "" {
										return true
									}
									ext := strings.ToLower(path.Ext(from))
									return ext != ".yaml" && ext != ".yml"
								},
								OnPress: func() {
									from := current.Get()
									if from == "" {
										return
									}
									if err := ed.OpenDataTableProjectFile(from); err != nil {
										ed.report(err)
									}
								},
							},
							core.Show{
								When: func() bool {
									_ = rev.Get()
									return isTilesetFile(current.Get())
								},
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID:  "files-open-tileset",
										Text:    ed.T("filesExtra.editTileset"),
										Label:   ed.T("filesExtra.editTilesetLabel"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonSecondary,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing()
										},
										OnPress: func() {
											from := current.Get()
											if from == "" {
												return
											}
											if err := ed.OpenTilesetProjectFile(from); err != nil {
												ed.report(err)
											}
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									_ = rev.Get()
									from := current.Get()
									return from != "" && isTerrainFile(from)
								},
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID:  "files-open-terrain",
										Text:    ed.T("filesExtra.terrain"),
										Label:   ed.T("filesExtra.terrainLabel"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonSecondary,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing()
										},
										OnPress: func() {
											from := current.Get()
											if from == "" {
												return
											}
											if err := ed.OpenTerrainProjectFile(from); err != nil {
												ed.report(err)
											}
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									_ = rev.Get()
									from := current.Get()
									return from != "" && isRigFile(from)
								},
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID:  "files-open-rig",
										Text:    ed.T("filesExtra.openRig"),
										Label:   ed.T("filesExtra.openRigLabel"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonSecondary,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing()
										},
										OnPress: func() {
											from := current.Get()
											if from == "" {
												return
											}
											ed.report(ed.OpenRigProjectFile(from, ""))
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									_ = rev.Get()
									from := current.Get()
									return from != "" && isGridMapFile(from)
								},
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID:  "files-open-gridmap",
										Text:    ed.T("filesExtra.openGridMap"),
										Label:   ed.T("filesExtra.openGridMapLabel"),
										Size:    ui.SizeSmall,
										Variant: ui.ButtonSecondary,
										Disabled: func() bool {
											_ = rev.Get()
											return ed.Playing()
										},
										OnPress: func() {
											from := current.Get()
											if from == "" {
												return
											}
											ed.report(ed.OpenGridMapProjectFile(from))
										},
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool {
							_ = rev.Get()
							from := current.Get()
							return from != "" && isMaterialFile(from)
						},
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TestID:  "files-open-material",
								Text:    ed.T("files.editMaterial"),
								Label:   ed.T("files.editMaterialLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Playing()
								},
								OnPress: func() {
									if from := current.Get(); from != "" {
										ed.report(ed.OpenMaterialProjectFile(from))
									}
								},
							}
						},
					},
					core.Show{
						When: func() bool {
							_ = rev.Get()
							from := current.Get()
							return from != "" && isParticles3DFilePath(from)
						},
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TestID:  "files-open-particles3d",
								Text:    ed.T("particles3d.editVFX"),
								Label:   ed.T("particles3d.editVFXLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Playing()
								},
								OnPress: func() {
									if from := current.Get(); from != "" {
										ed.report(ed.OpenParticles3DProjectFile(from))
									}
								},
							}
						},
					},
					core.Show{
						When: func() bool {
							_ = rev.Get()
							from := current.Get()
							return from != "" && isParticleFilePath(from)
						},
						Then: func(cx *core.Scope) core.Node {
							return ui.Button{
								TestID:  "files-open-emitter",
								Text:    ed.T("filesExtra.openEmitter"),
								Label:   ed.T("filesExtra.openEmitterLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									_ = rev.Get()
									return ed.Playing()
								},
								OnPress: func() {
									if from := current.Get(); from != "" {
										if err := ed.OpenParticleEmitterProjectFile(from); err != nil {
											ed.report(err)
										}
									}
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.ToggleButton{
								TestID: "files-search",
								Text:   ed.T("files.search"),
								Label:  ed.T("files.searchLabel"),
								On: func() bool {
									_ = rev.Get()
									return ed.SearchOpen()
								},
								OnChange: func(on bool) {
									ed.SetSearchOpen(on)
								},
							},
							ui.Button{
								TestID:  "files-find-refs",
								Text:    ed.T("files.findRefs"),
								Label:   ed.T("files.findRefsLabel"),
								Size:    ui.SizeSmall,
								Variant: ui.ButtonSecondary,
								Disabled: func() bool {
									return current.Get() == ""
								},
								OnPress: func() {
									from := current.Get()
									if from == "" {
										return
									}
									if _, err := ed.ShowReferences(from); err != nil {
										ed.report(err)
									}
								},
							},
						},
					},
				},
			}
		},
	}
}
