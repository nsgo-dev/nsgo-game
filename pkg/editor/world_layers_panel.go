package editor

import (
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const persistentRootRowKey = ""

// WorldLayersView renders the World Layers / Sub-Levels panel: the persistent
// root scene followed by every file-backed sub-level (DataLayerDoc.File).
// Pressing a row makes it the active target for newly placed objects; each
// sub-level row offers load/unload, viewport visibility, and lock toggles plus
// dirty indicators and a context menu to move selected objects or save that
// sub-level individually.
func WorldLayersView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	colors := ui.ColorsOf(cx)
	selection := ui.NewSelection(cx, false)
	editsOff := func() bool { _ = rev.Get(); return ed.Playing() }

	var cached []SubLevelInfo
	cachedRev := ^uint64(0)
	subLevels := func() []SubLevelInfo {
		_ = rev.Get()
		if r := ed.Revision(); r != cachedRev || cached == nil {
			cached, cachedRev = ed.SubLevels(), r
		}
		return cached
	}
	roots := func() []any {
		sls := subLevels()
		out := make([]any, 0, len(sls)+1)
		out = append(out, persistentRootRowKey)
		for i := range sls {
			out = append(out, sls[i].Name)
		}
		return out
	}

	cx.Effect(func() {
		cur, ok := selection.Cursor().(string)
		if !ok {
			return
		}
		cx.Untrack(func() {
			if ed.ActiveSubLevel() != cur {
				_ = ed.SetActiveSubLevel(cur)
			}
		})
	})
	cx.Effect(func() {
		_ = rev.Get()
		cx.Untrack(func() {
			active := ed.ActiveSubLevel()
			if cur, ok := selection.Cursor().(string); !ok || cur != active {
				selection.Set(active)
			}
		})
	})

	row := func(cx *core.Scope, item ui.TreeItem) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			name, _ := item.Key().(string)
			return worldLayerRow(cx, ed, rev, subLevels, name, editsOff)
		})
	}

	hasSel := func() bool {
		_ = rev.Get()
		return ed.SelectedID != "" || ed.SelectionCount() > 0
	}

	return core.View{
		TestID: "world-layers-panel",
		Style: dockedStyle(cx, core.Style{
			Height:      core.Pt(200),
			FlexShrink:  core.NoShrink,
			Background:  colors.Surface(),
			Borders:     core.Edges{Top: 1, Right: 1},
			BorderColor: colors.Line(),
			Padding:     core.All(8),
			Gap:         6,
		}),
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
				Children: []core.Node{
					core.Text{
						TestID:  "world-layers-title",
						Content: ed.T("worldLayers.title"),
						Style:   core.Style{FontSize: 13, FontWeight: 700, Color: colors.Text(), FlexGrow: 1},
					},
					ui.IconButton{
						TestID:   "world-layers-move-selected",
						Label:    ed.T("worldLayers.moveToActive"),
						Icon:     lucide.ArrowRight,
						Size:     22,
						IconSize: 14,
						Disabled: func() bool { return editsOff() || !hasSel() },
						OnPress:  func() { ed.report(ed.MoveSelectedToSubLevel(ed.ActiveSubLevel())) },
					},
					ui.IconButton{
						TestID:   "world-layers-save",
						Label:    ed.T("worldLayers.saveDirty"),
						Icon:     lucide.Save,
						Size:     22,
						IconSize: 14,
						Disabled: func() bool { _ = rev.Get(); return editsOff() || !ed.AnySubLevelDirty() },
						OnPress: func() {
							if _, err := ed.SaveDirtySubLevels(); err != nil {
								ed.report(err)
							}
						},
					},
				},
			},
			ui.Tree{
				TestID:    "world-layers-list",
				Label:     ed.T("worldLayers.title"),
				Roots:     roots,
				Children:  func(any) []any { return nil },
				Expanded:  func(any) bool { return false },
				Selection: selection,
				RowLabel: func(key any) string {
					name, _ := key.(string)
					if name == persistentRootRowKey {
						return ed.T("worldLayers.persistent")
					}
					return ed.T("worldLayers.rowLabel", l10n.Param("name", name))
				},
				Row: row,
				Style: core.Style{
					FlexGrow:     1,
					FlexBasis:    core.Pt(0),
					FocusVisible: ed.Palette(cx).FocusRing(-2),
				},
				RowStyle: core.Style{
					FocusVisible: ed.Palette(cx).FocusRing(-2),
				},
			},
		},
	}
}

func worldLayerRow(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], subLevels func() []SubLevelInfo, name string, editsOff func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	hasSel := func() bool {
		_ = rev.Get()
		return ed.SelectedID != "" || ed.SelectionCount() > 0
	}

	if name == persistentRootRowKey {
		isActive := func() bool { _ = rev.Get(); return ed.ActiveSubLevel() == "" }
		isDirty := func() bool { _ = rev.Get(); return ed.SceneDirty() }
		content := core.View{
			TestID: "world-layers-row-persistent",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							TestID: "world-layers-name-persistent",
							ContentFunc: func() string {
								label := ed.T("worldLayers.persistent")
								if isDirty() {
									return label + " *"
								}
								return label
							},
							Style: core.Style{FontSize: 12, Color: colors.Text()},
							StyleFunc: func() core.Style {
								if isActive() {
									return core.Style{FontWeight: 700}
								}
								return core.Style{}
							},
						},
					},
				},
			},
		}
		return ui.ContextMenu{
			TestID:  "world-layers-menu-persistent",
			Style:   core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
			Trigger: content,
			Children: []core.Node{
				ui.MenuItem{
					TestID:   "world-layers-activate-persistent",
					Text:     ed.T("worldLayers.setActive"),
					Disabled: isActive,
					OnSelect: func() { ed.report(ed.SetActiveSubLevel("")) },
				},
				ui.MenuItem{
					TestID:   "world-layers-move-persistent",
					Text:     ed.T("worldLayers.moveHere"),
					Disabled: func() bool { return editsOff() || !hasSel() },
					OnSelect: func() { ed.report(ed.MoveSelectedToSubLevel("")) },
				},
			},
		}
	}

	info := func() SubLevelInfo {
		for _, sl := range subLevels() {
			if sl.Name == name {
				return sl
			}
		}
		return SubLevelInfo{Name: name}
	}
	loaded := func() bool { return info().Loaded }
	hidden := func() bool { return !info().Visible }
	locked := func() bool { return info().Locked }
	dirty := func() bool { return info().Dirty }
	never := func() bool { return false }

	toggle := func(testID string, on func() bool, set func(bool) error, onIcon, offIcon func() *core.SVG, onLabel, offLabel string, disabled func() bool) core.Node {
		return ui.IconButton{
			TestID:   testID,
			Size:     20,
			IconSize: 13,
			Icon: func() *core.SVG {
				if on() {
					return onIcon()
				}
				return offIcon()
			},
			LabelFunc: func() string {
				if on() {
					return onLabel
				}
				return offLabel
			},
			Selected: on,
			Disabled: disabled,
			OnPress:  func() { ed.report(set(!on())) },
		}
	}

	content := core.View{
		TestID: "world-layers-row-" + name,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Text{
						TestID: "world-layers-name-" + name,
						ContentFunc: func() string {
							sl := info()
							if sl.Dirty {
								return sl.Name + " *"
							}
							return sl.Name
						},
						Style: core.Style{FontSize: 12, Color: colors.Text()},
						StyleFunc: func() core.Style {
							sl := info()
							st := core.Style{}
							if sl.LoadErr != "" {
								st.Color = colors.Danger()
							} else if !sl.Loaded || !sl.Visible || sl.Locked {
								st.Color = colors.Muted()
							}
							if sl.Active {
								st.FontWeight = 700
							}
							return st
						},
					},
					core.Text{
						TestID: "world-layers-meta-" + name,
						ContentFunc: func() string {
							sl := info()
							if sl.LoadErr != "" {
								return sl.LoadErr
							}
							meta := subLevelShortFile(sl.File)
							if sl.EditorOnly {
								if meta != "" {
									meta += " · "
								}
								meta += ed.T("worldLayers.editorOnly")
							}
							return meta
						},
						Style: core.Style{FontSize: 10, Color: colors.Muted()},
						StyleFunc: func() core.Style {
							if info().LoadErr != "" {
								return core.Style{Color: colors.Danger()}
							}
							return core.Style{}
						},
					},
				},
			},
			toggle("world-layers-load-"+name, loaded, func(on bool) error { return ed.SetSubLevelLoaded(name, on) }, lucide.FolderOpen, lucide.Folder, ed.T("worldLayers.unloadNamed", l10n.Param("name", name)), ed.T("worldLayers.loadNamed", l10n.Param("name", name)), editsOff),
			toggle("world-layers-eye-"+name, hidden, func(on bool) error { return ed.SetSubLevelVisible(name, !on) }, lucide.EyeOff, lucide.Eye, ed.T("worldLayers.showNamed", l10n.Param("name", name)), ed.T("worldLayers.hideNamed", l10n.Param("name", name)), func() bool { return !loaded() }),
			toggle("world-layers-lock-"+name, locked, func(on bool) error { return ed.SetSubLevelLocked(name, on) }, lucide.Lock, lucide.LockOpen, ed.T("worldLayers.unlockNamed", l10n.Param("name", name)), ed.T("worldLayers.lockNamed", l10n.Param("name", name)), never),
		},
	}

	return ui.ContextMenu{
		TestID:  "world-layers-menu-" + name,
		Style:   core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
		Trigger: content,
		Children: []core.Node{
			ui.MenuItem{
				TestID:   "world-layers-activate-" + name,
				Text:     ed.T("worldLayers.setActive"),
				Disabled: func() bool { return info().Active },
				OnSelect: func() { ed.report(ed.SetActiveSubLevel(name)) },
			},
			ui.MenuItem{
				TestID:   "world-layers-move-" + name,
				Text:     ed.T("worldLayers.moveHere"),
				Disabled: func() bool { return editsOff() || !hasSel() || !loaded() || locked() },
				OnSelect: func() { ed.report(ed.MoveSelectedToSubLevel(name)) },
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID: "world-layers-load-item-" + name,
				TextFunc: func() string {
					if loaded() {
						return ed.T("worldLayers.unload")
					}
					return ed.T("worldLayers.load")
				},
				Disabled: editsOff,
				OnSelect: func() { ed.report(ed.SetSubLevelLoaded(name, !loaded())) },
			},
			ui.MenuItem{
				TestID: "world-layers-hide-item-" + name,
				TextFunc: func() string {
					if hidden() {
						return ed.T("worldLayers.show")
					}
					return ed.T("worldLayers.hide")
				},
				Disabled: func() bool { return !loaded() },
				OnSelect: func() { ed.report(ed.SetSubLevelVisible(name, hidden())) },
			},
			ui.MenuItem{
				TestID: "world-layers-lock-item-" + name,
				TextFunc: func() string {
					if locked() {
						return ed.T("worldLayers.unlock")
					}
					return ed.T("worldLayers.lock")
				},
				OnSelect: func() { ed.report(ed.SetSubLevelLocked(name, !locked())) },
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID:   "world-layers-save-item-" + name,
				Text:     ed.T("worldLayers.save"),
				Disabled: func() bool { return editsOff() || !dirty() },
				OnSelect: func() { ed.report(ed.SaveSubLevel(name)) },
			},
		},
	}
}
