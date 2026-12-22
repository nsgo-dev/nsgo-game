package editor

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// ApplicationMenu builds the desktop application menu bar (File, Edit, View, Project, Help)
// directly from the editor's unified command registry, keeping labels, shortcuts,
// enabled/checked states, and actions identical to keyboard shortcuts and the command palette.
// Every shortcut uses core.MenuNotEditing so text fields never lose editing keys.
func (e *Editor) ApplicationMenu() []desktop.MenuItem {
	e.initBuiltinCommands()
	byID := make(map[string]EditorCommand, len(e.commands)+8)
	for _, cmd := range e.Commands() {
		byID[cmd.ID] = cmd
	}

	cmdItem := func(id, labelOverride string, radio bool) desktop.MenuItem {
		cmd, ok := byID[id]
		if !ok {
			return desktop.MenuItem{Label: labelOverride, Disabled: true}
		}
		label := cmd.Label
		if labelOverride != "" {
			label = labelOverride
		}
		disabled := cmd.Enabled != nil && !cmd.Enabled()
		checkable := cmd.Checked != nil
		checked := checkable && cmd.Checked()
		cmdID := cmd.ID
		return desktop.MenuItem{
			Label:     label,
			Shortcut:  cmd.Shortcut,
			Disabled:  disabled,
			Checkable: checkable,
			Checked:   checked,
			Radio:     radio && checkable,
			When:      core.MenuNotEditing,
			OnSelect: func() {
				active, ok := e.Command(cmdID)
				if !ok {
					return
				}
				if active.Enabled != nil && !active.Enabled() {
					return
				}
				if err := active.Run(); err != nil {
					e.report(err)
				}
			},
		}
	}

	sep := desktop.MenuItem{Separator: true}

	// File menu
	fileMenu := desktop.MenuItem{
		Label: e.T("menu.file"),
		Items: []desktop.MenuItem{
			cmdItem(CmdNewProject, e.T("menu.newProject"), false),
			{
				Label: e.T("menu.new"),
				Items: []desktop.MenuItem{
					cmdItem(CmdNewRig, e.T("menu.newRig"), false),
					cmdItem(CmdNewGridMap, e.T("menu.newGridMap"), false),
					cmdItem(CmdNewTileset, e.T("menu.newTileset"), false),
				},
			},
			cmdItem(CmdOpenProject, e.T("menu.openProject"), false),
			cmdItem(CmdStartScreen, e.T("menu.startScreen"), false),
			sep,
			cmdItem(CmdSave, e.T("menu.save"), false),
			cmdItem(CmdCloseTab, e.T("menu.closeTab"), false),
			sep,
			cmdItem(CmdOpenInstancedScene, e.T("menu.openInstancedScene"), false),
			cmdItem(CmdOpenBaseScene, e.T("menu.openBaseScene"), false),
			sep,
			cmdItem(CmdEditorSettings, e.T("menu.editorSettings"), false),
			cmdItem(CmdShortcutsSettings, e.T("menu.shortcutsSettings"), false),
			cmdItem(CmdPermissionsSettings, e.T("menu.permissions"), false),
			sep,
			cmdItem(CmdExport, e.T("menu.export"), false),
		},
	}

	// Edit menu
	editMenu := desktop.MenuItem{
		Label: e.T("menu.edit"),
		Items: []desktop.MenuItem{
			cmdItem(CmdUndo, e.T("menu.undo"), false),
			cmdItem(CmdRedo, e.T("menu.redo"), false),
			sep,
			cmdItem(CmdCut, e.T("menu.cut"), false),
			cmdItem(CmdCopy, e.T("menu.copy"), false),
			cmdItem(CmdPaste, e.T("menu.paste"), false),
			cmdItem(CmdPasteInto, e.T("menu.pasteInto"), false),
			cmdItem(CmdDuplicate, e.T("menu.duplicate"), false),
			cmdItem(CmdDelete, e.T("menu.delete"), false),
			sep,
			cmdItem(CmdGroup, e.T("menu.group"), false),
			cmdItem(CmdUngroup, e.T("menu.ungroup"), false),
			{
				Label: e.T("menu.alignAndDistribute"),
				Items: []desktop.MenuItem{
					cmdItem(CmdAlignLeft2D, e.T("cmd.alignLeft2d.label"), false),
					cmdItem(CmdAlignCenterX2D, e.T("cmd.alignCenterX2d.label"), false),
					cmdItem(CmdAlignRight2D, e.T("cmd.alignRight2d.label"), false),
					sep,
					cmdItem(CmdAlignTop2D, e.T("cmd.alignTop2d.label"), false),
					cmdItem(CmdAlignCenterY2D, e.T("cmd.alignCenterY2d.label"), false),
					cmdItem(CmdAlignBottom2D, e.T("cmd.alignBottom2d.label"), false),
					sep,
					cmdItem(CmdDistributeHorizontal2D, e.T("cmd.distributeHorizontal2d.label"), false),
					cmdItem(CmdDistributeVertical2D, e.T("cmd.distributeVertical2d.label"), false),
				},
			},
			sep,
			cmdItem(CmdTogglePath2DClosed, e.T("menu.togglePath2dClosed"), false),
			cmdItem(CmdDeleteBezierPoint, e.T("menu.deleteBezierPoint"), false),
			cmdItem(CmdTogglePath3DClosed, e.T("menu.togglePath3dClosed"), false),
			cmdItem(CmdDeletePath3DPoint, e.T("menu.deletePath3dPoint"), false),
			sep,
			cmdItem(CmdDropToGround3D, e.T("cmd.dropToGround3d.label"), false),
			cmdItem(CmdDropToGroundAlign3D, e.T("cmd.dropToGroundAlign3d.label"), false),
			sep,
			cmdItem(CmdRevertOverrides, e.T("menu.revertOverrides"), false),
			cmdItem(CmdApplyOverridesToSource, e.T("menu.applyOverridesToSource"), false),
			cmdItem(CmdMakeInstanceLocal, e.T("menu.makeInstanceLocal"), false),
			sep,
			cmdItem(CmdCopyTileRegion, e.T("menu.copyTileRegion"), false),
			cmdItem(CmdCutTileRegion, e.T("menu.cutTileRegion"), false),
			cmdItem(CmdPasteTileRegion, e.T("menu.pasteTileRegion"), false),
		},
	}

	// View > Tools submenu (built-in 2D/3D tools + active plugin tools)
	toolItems := []desktop.MenuItem{
		cmdItem(CmdToolSelect, e.T("menu.select"), true),
		cmdItem(CmdToolMove, e.T("menu.move"), true),
		cmdItem(CmdToolRotate, e.T("menu.rotate"), true),
		cmdItem(CmdToolScale, e.T("menu.scale"), true),
		cmdItem(CmdToolPan, e.T("menu.pan"), true),
		cmdItem(CmdToolPlace, e.T("menu.place"), true),
		cmdItem(CmdToolPaintTile, e.T("menu.paintTile"), true),
		cmdItem(CmdToolEraseTile, e.T("menu.eraseTile"), true),
		cmdItem(CmdToolFillTile, e.T("menu.fillTile"), true),
		cmdItem(CmdToolPickTile, e.T("menu.pickTile"), true),
		cmdItem(CmdToolTerrain, e.T("menu.terrain"), true),
		cmdItem(CmdToolRectTile, e.T("menu.rectTile"), true),
		cmdItem(CmdToolLineTile, e.T("menu.lineTile"), true),
		cmdItem(CmdToolStampTile, e.T("menu.stampTile"), true),
		cmdItem(CmdToolRandomTile, e.T("menu.randomTile"), true),
		cmdItem(CmdToolNavTestPath, e.T("menu.navTestPath"), true),
		cmdItem(CmdTogglePivotMode2D, e.T("menu.togglePivotMode2d"), false),
		sep,
		cmdItem(CmdGridMapPaint, e.T("menu.gridMapPaint"), false),
		cmdItem(CmdGridMapErase, e.T("menu.gridMapErase"), false),
		cmdItem(CmdGridMapPick, e.T("menu.gridMapPick"), false),
		cmdItem(CmdGridMapBoxFill, e.T("menu.gridMapBoxFill"), false),
		sep,
		cmdItem(CmdTogglePlaceSnap3D, e.T("menu.placeSnap3d"), false),
		cmdItem(CmdTogglePlaceAlign3D, e.T("menu.placeAlign3d"), false),
	}
	var pluginToolItems []desktop.MenuItem
	for _, p := range e.activePlugins() {
		for _, t := range p.Tools {
			pName, tID := p.Name, t.ID
			tLabel := e.translatePluginText(p, t.LabelKey, t.Label)
			pluginToolItems = append(pluginToolItems, desktop.MenuItem{
				Label:     tLabel,
				Disabled:  e.Playing(),
				Checkable: true,
				Checked:   e.Tool == ToolPlugin && e.pluginTool == (pluginToolRef{pName, tID}),
				Radio:     true,
				When:      core.MenuNotEditing,
				OnSelect: func() {
					if e.Playing() {
						return
					}
					e.ensureViewModeForPluginTool(pName, tID)
					e.report(e.SetPluginTool(pName, tID))
				},
			})
		}
	}
	if len(pluginToolItems) > 0 {
		toolItems = append(toolItems, sep)
		toolItems = append(toolItems, pluginToolItems...)
	}

	// View > 3D Gizmo submenu
	gizmoItems := []desktop.MenuItem{
		cmdItem(CmdGizmoTranslate, e.T("menu.translate"), true),
		cmdItem(CmdGizmoRotate, e.T("menu.rotate"), true),
		cmdItem(CmdGizmoScale, e.T("menu.scale"), true),
		cmdItem(CmdGizmoCollider, e.T("menu.collider"), true),
		sep,
		cmdItem(CmdGizmoSpace3D, e.T("cmd.gizmoSpace3d.label"), false),
		sep,
		cmdItem(CmdGizmoPivotMedian3D, e.T("cmd.gizmoPivotMedian3d.label"), true),
		cmdItem(CmdGizmoPivotIndividual3D, e.T("cmd.gizmoPivotIndividual3d.label"), true),
		cmdItem(CmdGizmoPivotActive3D, e.T("cmd.gizmoPivotActive3d.label"), true),
	}

	// View > 3D Shading submenu
	shadingItems := []desktop.MenuItem{
		cmdItem(CmdShadingLit, e.T("menu.shadingLit"), true),
		cmdItem(CmdShadingUnlit, e.T("menu.shadingUnlit"), true),
		cmdItem(CmdShadingWire, e.T("menu.shadingWireframe"), true),
	}

	// View > Overlays submenu (2D overlays + 3D viewport overlays)
	var overlayMenuItems []desktop.MenuItem
	for _, ov := range e.ViewportOverlays() {
		ovID := ov.ID
		overlayMenuItems = append(overlayMenuItems, desktop.MenuItem{
			Label:     e.overlayDisplayName(ov),
			Disabled:  e.Playing() || e.ViewMode != ViewMode2D,
			Checkable: true,
			Checked:   e.ViewportOverlayEnabled(ovID),
			When:      core.MenuNotEditing,
			OnSelect: func() {
				if e.Playing() || e.ViewMode != ViewMode2D {
					return
				}
				e.report(e.ToggleViewportOverlay(ovID))
			},
		})
	}
	overlayMenuItems = append(overlayMenuItems,
		sep,
		cmdItem(CmdToggleLODOverlay, e.T("menu.lodOverlay"), false),
		cmdItem(CmdToggleOccluders, e.T("menu.occludersOverlay"), false),
		cmdItem(CmdToggleRenderStats, e.T("menu.renderStatsOverlay"), false),
	)

	// View > Panels submenu (show/hide built-in panels, active plugin panels, and Reset Layout)
	dockHidden := e.fullWindowScreenOpen() ||
		(e.SettingsOpen() && !e.Playing()) ||
		e.LeftRailMode() == LeftRailAssets
	var builtinPanelItems []desktop.MenuItem
	var pluginPanelItems []desktop.MenuItem
	for _, info := range e.Panels() {
		key := info.Key
		item := desktop.MenuItem{
			Label:     info.Title,
			Disabled:  dockHidden || !info.Available,
			Checkable: true,
			Checked:   info.Visible,
			When:      core.MenuNotEditing,
			OnSelect: func() {
				e.TogglePanel(key)
			},
		}
		if info.Plugin != "" {
			pluginPanelItems = append(pluginPanelItems, item)
		} else {
			builtinPanelItems = append(builtinPanelItems, item)
		}
	}
	panelItems := builtinPanelItems
	if len(pluginPanelItems) > 0 {
		panelItems = append(panelItems, sep)
		panelItems = append(panelItems, pluginPanelItems...)
	}
	panelItems = append(panelItems, sep, cmdItem(CmdResetLayout, e.T("menu.resetLayout"), false))

	// View menu
	viewMenu := desktop.MenuItem{
		Label: e.T("menu.view"),
		Items: []desktop.MenuItem{
			cmdItem(CmdAskAgent, e.T("menu.askAgent"), false),
			cmdItem(CmdCommandPalette, e.T("menu.commandPalette"), false),
			cmdItem(CmdShortcutsSheet, e.T("menu.shortcutsSheet"), false),
			cmdItem(CmdToggleTasks, e.T("menu.tasks"), true),
			cmdItem(CmdHistoryPanel, e.T("menu.history"), false),
			sep,
			{Label: e.T("menu.panels"), Items: panelItems},
			cmdItem(CmdResetLayout, e.T("menu.resetLayout"), false),
			sep,
			cmdItem(CmdAgentTab, e.T("menu.agentPanel"), false),
			cmdItem(CmdInspectorTab, e.T("menu.inspectorPanel"), false),
			sep,
			cmdItem(CmdView2D, e.T("menu.view2d"), true),
			cmdItem(CmdView3D, e.T("menu.view3d"), true),
			cmdItem(CmdView3DCamera, e.T("menu.view3dCamera"), false),
			cmdItem(CmdViewport3DLayout, e.T("cmd.viewport3dLayout.label"), false),
			cmdItem(CmdEnvironmentPanel, e.T("menu.environmentPanel"), false),
			cmdItem(CmdBakeExport3D, e.T("menu.bakeExport3d"), false),
			cmdItem(CmdFrameSelection, e.T("menu.frameSelection"), false),
			cmdItem(CmdToggleLightingPreview, e.T("menu.lightingPreview"), false),
			cmdItem(CmdToggleNavMesh2D, e.T("menu.navMesh2dOverlay"), false),
			{Label: e.T("menu.overlays"), Items: overlayMenuItems},
			{
				Label: e.T("menu.sketch"),
				Items: []desktop.MenuItem{
					cmdItem(CmdSketchToggle, "", false),
					sep,
					cmdItem(CmdSketchToolPen, "", true),
					cmdItem(CmdSketchToolArrow, "", true),
					cmdItem(CmdSketchToolBox, "", true),
					cmdItem(CmdSketchToolText, "", true),
					cmdItem(CmdSketchAddMarkAtCursor, "", false),
					sep,
					cmdItem(CmdSketchUndoMark, "", false),
					cmdItem(CmdSketchToggleMarks, "", false),
					cmdItem(CmdSketchClear, "", false),
					cmdItem(CmdSketchDone, "", false),
					sep,
					cmdItem(CmdSketchSend, "", false),
					cmdItem(CmdSketchApproveReading, "", false),
					cmdItem(CmdSketchCorrectMark, "", false),
					sep,
					cmdItem(CmdSketchToggleReviewOverlay, "", false),
					cmdItem(CmdSketchKeepReview, "", false),
					cmdItem(CmdSketchRevertReview, "", false),
				},
			},
			sep,
			cmdItem(CmdNavMeshOverlay, e.T("menu.navMeshOverlay"), false),
			cmdItem(CmdNavMeshPanel, e.T("menu.navMeshPanel"), false),
			sep,
			cmdItem(CmdToggleAllShapes, e.T("menu.toggleAllShapes"), false),
			cmdItem(CmdToggleShowGrid, e.T("menu.toggleShowGrid"), false),
			cmdItem(CmdToggleShowRulers, e.T("menu.toggleShowRulers"), false),
			cmdItem(CmdClearGuides2D, e.T("menu.clearGuides2d"), false),
			cmdItem(CmdToggleSnapGrid, e.T("menu.toggleSnapGrid"), false),
			cmdItem(CmdToggleSnapPixel, e.T("menu.toggleSnapPixel"), false),
			cmdItem(CmdToggleSmartSnap, e.T("menu.toggleSmartSnap"), false),
			cmdItem(CmdToggleSnapRotation, e.T("menu.toggleSnapRotation"), false),
			cmdItem(CmdToggleSnapScale, e.T("menu.toggleSnapScale"), false),
			cmdItem(CmdToggleSnapVertex, e.T("cmd.toggleSnapVertex.label"), false),
			cmdItem(CmdSnapSettings, e.T("menu.snapSettings"), false),
			sep,
			{Label: e.T("menu.tools"), Items: toolItems},
			{Label: e.T("menu.gizmo3d"), Items: gizmoItems},
			{Label: e.T("menu.shading3d"), Items: shadingItems},
		},
	}

	// Project menu
	playLabel := e.T("menu.play")
	if e.Playing() {
		playLabel = e.T("menu.stop")
	}
	projectItems := []desktop.MenuItem{
		cmdItem(CmdPlayStop, playLabel, false),
		cmdItem(CmdPlayMark, e.T("menu.playMark"), false),
		cmdItem(CmdAskFrozenFrame, e.T("menu.askFrozenFrame"), false),
		cmdItem(CmdRunGame, e.T("menu.runGame"), false),
		cmdItem(CmdDebugGame, e.T("menu.debugGame"), false),
		sep,
		cmdItem(CmdProjectSettings, e.T("menu.projectSettings"), false),
		cmdItem(CmdAudioMixer, e.T("menu.audioMixer"), false),
		cmdItem(CmdLocalization, e.T("menu.localization"), false),
		cmdItem(CmdHUDLayout, e.T("menu.hudLayout"), false),
		cmdItem(CmdProfiler, e.T("menu.profiler"), false),
		cmdItem(CmdVisualLog, e.T("menu.visualLog"), false),
		cmdItem(CmdParticleEditor, e.T("menu.particleEditor"), false),
		cmdItem(CmdMaterialEditor, e.T("menu.materialEditor"), false),
		cmdItem(CmdTerrainEditor, e.T("menu.terrainEditor"), false),
		cmdItem(CmdBuildRelease, e.T("menu.buildRelease"), false),
		sep,
		cmdItem(CmdFindUsages, e.T("menu.findUsages"), false),
		cmdItem(CmdCheckProblems, e.T("menu.checkProblems"), false),
		cmdItem(CmdGeneratedAssets, e.T("menu.generatedAssets"), false),
		cmdItem(CmdPlaytestReport, e.T("menu.playtestReport"), false),
		cmdItem(CmdChanges, e.T("menu.changes"), false),
		cmdItem(CmdConnectAgent, e.T("menu.connectAgent"), false),
		cmdItem(CmdMergeConflicts, e.T("menu.mergeConflicts"), false),
	}

	// Expose active plugin commands under Project > Plugins when present.
	var pluginCmdItems []desktop.MenuItem
	for _, p := range e.activePlugins() {
		for _, pc := range p.Commands {
			id := pluginCommandID(p.Name, pc.ID)
			pluginCmdItems = append(pluginCmdItems, cmdItem(id, e.translatePluginText(p, pc.LabelKey, pc.Label), false))
		}
	}
	if len(pluginCmdItems) > 0 {
		projectItems = append(projectItems, sep, desktop.MenuItem{
			Label: e.T("menu.plugins"),
			Items: pluginCmdItems,
		})
	}

	projectMenu := desktop.MenuItem{
		Label: e.T("menu.project"),
		Items: projectItems,
	}

	// Help menu
	helpMenu := desktop.MenuItem{
		Label: e.T("menu.help"),
		Items: []desktop.MenuItem{
			cmdItem(CmdReplayTips, e.T("menu.replayTips"), false),
			sep,
			cmdItem(CmdShortcutsSheet, e.T("menu.shortcutsSheet"), false),
			sep,
			cmdItem(CmdExportDiagnostics, e.T("menu.exportDiagnostics"), false),
			cmdItem(CmdCheckForUpdates, e.T("menu.checkForUpdates"), false),
		},
	}

	return []desktop.MenuItem{fileMenu, editMenu, viewMenu, projectMenu, helpMenu}
}

// bindApplicationMenu keeps the desktop application menu synchronized with editor state
// while skipping updates on high-frequency animation frames that do not alter menu state.
func (e *Editor) bindApplicationMenu(cx *core.Scope, rev *core.Signal[uint64]) {
	sig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		canUngroup := false
		if e.SelectedID != "" {
			if o, _, _ := e.FindObject(e.SelectedID); o != nil && len(o.Children) > 0 {
				canUngroup = true
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s|%v|%s|%v|%d|%v|%v|%v|%v|%v|%v|%v|%v|%v|%s|%v|%v|%v|%v|%v|%v|%d|%v|%v|%v|%d|%d|%d|%d|%d|%d|%s|%s|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%v|%d|%d|%v|%v|%v|%d|%s|%v|%v|%v|%s|%v|%v|%d|%v|%s|%d|%v|%s|%v|%v|%v|%v|%v|%d|%d|%v|%v|%v|%v|%v|%v|%v",
			e.ResolvedLanguage(),
			e.SettingsOpen(),
			e.SettingsPage(),
			e.EditorSettingsOpen(),
			e.EditorSettingsTab(),
			e.ShortcutsSheetOpen(),
			e.PermissionsSettingsOpen(),
			e.HistoryPanelOpen(),
			e.StartScreenOpen(),
			e.ChangesOpen(),
			e.CodeReviewOpen(),
			e.MergeConflictOpen(),
			e.PlaytestReportOpen(),
			e.UsagesScreenOpen(),
			e.SelectedFile,
			e.AssetGeneratorOpen(),
			e.Playing(),
			e.RemoteConnected(),
			e.canUndo(),
			e.canRedo(),
			e.SelectedID != "" || e.SelectedRoomID() != "",
			len(e.SelectedIDs()),
			e.allSelectedObjectsAreLocal(),
			e.selectedObjectIsLocal(),
			canUngroup,
			e.ViewMode,
			e.Tool,
			e.GridMapTool(),
			e.GizmoMode,
			e.GizmoSpace3D,
			e.Shading3D,
			e.pluginTool.plugin,
			e.pluginTool.id,
			e.Project != nil,
			e.ProjectSettingsOpen(),
			e.AudioMixerOpen(),
			e.LocalizationOpen(),
			e.ParticleEmitterOpen(),
			e.HUDLayoutOpen(),
			e.MaterialOpen(),
			e.ExportPanelOpen(),
			e.ProfilerOpen(),
			e.VisualLogOpen(),
			e.ShowLightingPreview,
			e.ShowNavMesh2D,
			e.ShowNavMesh3D,
			e.ShowLODOverlay,
			e.ShowOccluders,
			e.ShowRenderStats,
			e.PlaceSnap3D,
			e.PlaceAlign3D,
			e.OverlaysPopoverOpen(),
			e.SnapSettingsPopoverOpen(),
			e.NavMeshPanelOpen(),
			e.ShowAllShapes,
			e.ShowGrid,
			e.SnapToGrid,
			e.SnapToPixel,
			e.SnapRotation,
			e.SnapScale,
			e.hasTileSel,
			!e.tileClipboard.Empty(),
			e.LookThroughCamera3D(),
			e.HasSceneCamera3D(),
			e.EnvironmentPanelOpen(),
			e.TabCount(),
			e.ActiveTab(),
			e.Doc != nil && e.Doc.Inherits != "",
			e.selectedObjectInstancesScene(),
			e.ObjectHasAnyOverride(e.SelectedID),
			e.InstanceOverrideCount(e.SelectedID),
			e.shortcutsDigest(),
			e.BuildReleaseScreenOpen(),
			e.ConnectDialogOpen(),
			e.AgentPanelOpen(),
			e.AgentMode(),
			e.AskInPlaceOpen(),
			e.TasksPanelOpen(),
			e.FirstRunStage(),
			e.SketchActive(),
			e.SketchTool(),
			e.SketchMarkCount(),
			e.SketchMarksHidden(),
			e.SketchHoldState(),
			e.SketchReviewOpen(),
			e.SketchReviewOverlayVisible(),
			e.ReviewOpen(),
			e.DataTableReviewOpen(),
			e.CutsceneOpen(),
			e.LeftRailMode(),
			e.dock.rev,
			e.OutputPanelOpen(),
			e.SearchOpen(),
			e.clip != nil,
			e.States() != nil,
			e.Library != nil,
			e.TerrainOpen(),
			e.RigOpen(),
		)
		fmt.Fprintf(&b, "|%v|%v|%d|%d|%v|%v|%v|%v|%v", e.BakeExport3DOpen(), e.SnapVertex, e.GizmoPivot3D, e.Viewport3DLayout(), e.ShowRulers, e.SmartSnap, e.hasGuides2D(), e.canAlign2D(), e.canDistribute2D())
		for _, info := range e.Panels() {
			b.WriteByte('|')
			b.WriteString(info.Key)
			if info.Visible {
				b.WriteString(":1")
			} else {
				b.WriteString(":0")
			}
			if info.Available {
				b.WriteString(":a")
			} else {
				b.WriteString(":u")
			}
		}
		for _, ov := range e.ViewportOverlays() {
			b.WriteByte('|')
			b.WriteString(ov.ID)
			if e.ViewportOverlayEnabled(ov.ID) {
				b.WriteString(":1")
			} else {
				b.WriteString(":0")
			}
		}
		for _, p := range e.activePlugins() {
			b.WriteByte('|')
			b.WriteString(p.Name)
			for _, t := range p.Tools {
				b.WriteByte(':')
				b.WriteString(t.ID)
			}
			for _, c := range p.Commands {
				b.WriteByte(';')
				b.WriteString(c.ID)
				b.WriteByte('=')
				b.WriteString(c.Shortcut)
				if c.Enabled != nil {
					if c.Enabled(e) {
						b.WriteString(":1")
					} else {
						b.WriteString(":0")
					}
				}
			}
		}
		return b.String()
	})
	cx.Effect(func() {
		_ = sig.Get()
		desktop.SetApplicationMenu(cx, e.ApplicationMenu())
	})
}
