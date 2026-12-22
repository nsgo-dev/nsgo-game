package editor

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"
)

// Built-in editor command IDs registered in the unified command registry.
const (
	CmdNewProject             = "file.newProject"
	CmdNewRig                 = "file.newRig"
	CmdNewGridMap             = "file.newGridMap"
	CmdNewTileset             = "file.newTileset"
	CmdOpenProject            = "file.openProject"
	CmdStartScreen            = "file.startScreen"
	CmdSave                   = "file.save"
	CmdCloseTab               = "file.closeTab"
	CmdNextTab                = "view.nextTab"
	CmdPrevTab                = "view.prevTab"
	CmdOpenInstancedScene     = "scene.openInstanced"
	CmdOpenBaseScene          = "scene.openBase"
	CmdUndo                   = "edit.undo"
	CmdRedo                   = "edit.redo"
	CmdCopy                   = "edit.copy"
	CmdCut                    = "edit.cut"
	CmdPaste                  = "edit.paste"
	CmdPasteInto              = "edit.pasteInto"
	CmdDelete                 = "edit.delete"
	CmdDuplicate              = "edit.duplicate"
	CmdGroup                  = "edit.group"
	CmdUngroup                = "edit.ungroup"
	CmdToolSelect             = "tool.select"
	CmdToolMove               = "tool.move"
	CmdToolRotate             = "tool.rotate"
	CmdToolScale              = "tool.scale"
	CmdToolPan                = "tool.pan"
	CmdToolPlace              = "tool.place"
	CmdToolPaintTile          = "tool.paint"
	CmdToolEraseTile          = "tool.erase"
	CmdToolFillTile           = "tool.fill"
	CmdToolPickTile           = "tool.pick"
	CmdToolTerrain            = "tool.terrain"
	CmdToolRectTile           = "tool.rect"
	CmdToolLineTile           = "tool.line"
	CmdToolStampTile          = "tool.stamp"
	CmdToolRandomTile         = "tool.random"
	CmdCopyTileRegion         = "tile.copy"
	CmdCutTileRegion          = "tile.cut"
	CmdPasteTileRegion        = "tile.paste"
	CmdToolNavTestPath        = "tool.navTestPath"
	CmdTogglePivotMode2D      = "gizmo.2d.pivotMode"
	CmdTogglePath2DClosed     = "path2d.toggleClosed"
	CmdDeleteBezierPoint      = "path2d.deletePoint"
	CmdTogglePath3DClosed     = "path3d.toggleClosed"
	CmdDeletePath3DPoint      = "path3d.deletePoint"
	CmdGridMapPaint           = "gridmap.paint"
	CmdGridMapErase           = "gridmap.erase"
	CmdGridMapPick            = "gridmap.pick"
	CmdGridMapBoxFill         = "gridmap.boxFill"
	CmdTogglePlaceSnap3D      = "place3d.snap"
	CmdTogglePlaceAlign3D     = "place3d.align"
	CmdGizmoTranslate         = "gizmo.translate"
	CmdGizmoRotate            = "gizmo.rotate"
	CmdGizmoScale             = "gizmo.scale"
	CmdGizmoCollider          = "gizmo.collider"
	CmdFitCollider3D          = "edit.fitCollider3d"
	CmdView2D                 = "view.mode2d"
	CmdView3D                 = "view.mode3d"
	CmdShadingLit             = "view.shading.lit"
	CmdShadingUnlit           = "view.shading.unlit"
	CmdShadingWire            = "view.shading.wireframe"
	CmdToggleLODOverlay       = "view.3d.lod"
	CmdToggleOccluders        = "view.3d.occluders"
	CmdToggleRenderStats      = "view.3d.renderStats"
	CmdNavMeshPanel           = "view.navmesh"
	CmdNavMeshOverlay         = "view.navmesh.overlay"
	CmdBakeNavMesh3D          = "project.bakeNavMesh3D"
	CmdFrameSelection         = "view.frame"
	CmdToggleLightingPreview  = "view.lighting"
	CmdToggleAllShapes        = "view.shapes"
	CmdToggleSnapGrid         = "view.snap"
	CmdSnapSettings           = "view.snap.settings"
	CmdToggleShowGrid         = "view.grid"
	CmdToggleShowRulers       = "view.rulers"
	CmdToggleSnapPixel        = "view.snap.pixel"
	CmdToggleSnapRotation     = "view.snap.rotation"
	CmdToggleSnapScale        = "view.snap.scale"
	CmdToggleSnapVertex       = "view.snap.vertex"
	CmdToggleSmartSnap        = "view.snap.smart"
	CmdClearGuides2D          = "view.guides.clear"
	CmdAlignLeft2D            = "edit.align.left"
	CmdAlignCenterX2D         = "edit.align.centerX"
	CmdAlignRight2D           = "edit.align.right"
	CmdAlignTop2D             = "edit.align.top"
	CmdAlignCenterY2D         = "edit.align.centerY"
	CmdAlignBottom2D          = "edit.align.bottom"
	CmdDistributeHorizontal2D = "edit.distribute.horizontal"
	CmdDistributeVertical2D   = "edit.distribute.vertical"
	CmdToggleNavMesh2D        = "view.navmesh2d"
	CmdViewportOverlays       = "view.overlays"
	CmdAskAgent               = "agent.askInPlace"
	CmdAgentTab               = "view.agentTab"
	CmdInspectorTab           = "view.inspectorTab"
	CmdCommandPalette         = "view.palette"
	CmdShortcutsSheet         = "view.shortcuts"
	CmdToggleTasks            = "agent.tasks"
	CmdHistoryPanel           = "view.history"
	CmdResetLayout            = "view.resetLayout"
	CmdPlayStop               = "project.play"
	CmdRunGame                = "project.run"
	CmdDebugGame              = "project.debugGame"
	CmdProjectSettings        = "project.settings"
	CmdAudioMixer             = "project.mixer"
	CmdInputMap               = "project.inputMap"
	CmdLocalization           = "project.l10n"
	CmdParticleEditor         = "project.particles"
	CmdHUDLayout              = "project.hud"
	CmdMaterialEditor         = "project.material"
	CmdExport                 = "project.export"
	CmdBuildRelease           = "project.buildRelease"
	CmdProfiler               = "project.profiler"
	CmdVisualLog              = "project.visualLog"
	CmdOutputPanel            = "view.output"
	CmdProblemsPanel          = "view.problems"
	CmdSearchPanel            = "view.search"
	CmdDataTable              = "project.dataTable"
	CmdLibraryPanel           = "view.library"
	CmdAnimate                = "project.animate"
	CmdBuildAssets            = "project.buildAssets"
	CmdStopGame               = "project.stopGame"
	CmdRunOpenScene           = "project.runOpenScene"
	CmdLayersPanel            = "view.layers"
	CmdFileBrowser            = "view.fileBrowser"
	CmdAssetBrowser           = "view.assetBrowser"
	CmdTerrainEditor          = "project.terrain"
	CmdCheckProblems          = "project.check"
	CmdFindUsages             = "project.findUsages"
	CmdEditorSettings         = "editor.settings"
	CmdShortcutsSettings      = "editor.shortcuts"
	CmdChanges                = "git.changes"
	CmdMergeConflicts         = "git.mergeConflicts"
	CmdPlaytestReport         = "project.playtestReport"
	CmdToggleAssetsMode       = "view.assets"
	CmdMakeInstanceLocal      = "scene.makeLocal"
	CmdApplyOverridesToSource = "scene.applyOverridesToSource"
	CmdRevertOverrides        = "scene.revertOverrides"
	CmdGeneratedAssets        = "project.generatedAssets"
	CmdConnectAgent           = "agent.connect"
	CmdReviewCode             = "agent.reviewCode"
	CmdAgentPanel             = "view.agent"
	CmdAttachReferenceImage   = "agent.attachImage"
	CmdPlayMark               = "play.mark"
	CmdAskFrozenFrame         = "play.askFrozenFrame"
	CmdPermissionsSettings    = "settings.permissions"
	// The 3D viewport's axis views and projection: each axis view looks at the camera's Target along a world axis (SetView3D), and the orthographic command switches between perspective and orthographic (SetOrthographic3D).
	CmdView3DFront            = "view.3d.front"
	CmdView3DBack             = "view.3d.back"
	CmdView3DRight            = "view.3d.right"
	CmdView3DLeft             = "view.3d.left"
	CmdView3DTop              = "view.3d.top"
	CmdView3DBottom           = "view.3d.bottom"
	CmdView3DOrthographic     = "view.3d.orthographic"
	CmdView3DCamera           = "view.3d.camera"
	CmdGizmoSpace3D           = "gizmo.3d.space"
	CmdGizmoPivot3D           = "gizmo.3d.pivot"
	CmdGizmoPivotMedian3D     = "gizmo.3d.pivot.median"
	CmdGizmoPivotIndividual3D = "gizmo.3d.pivot.individual"
	CmdGizmoPivotActive3D     = "gizmo.3d.pivot.active"
	CmdViewport3DLayout       = "view.3d.layout"
	CmdViewport3DLayoutSingle = "view.3d.layout.single"
	CmdViewport3DLayoutSplit  = "view.3d.layout.split"
	CmdViewport3DLayoutQuad   = "view.3d.layout.quad"
	CmdDropToGround3D         = "edit.3d.dropToGround"
	CmdDropToGroundAlign3D    = "edit.3d.dropToGroundAlign"
	CmdEnvironmentPanel       = "scene.environment"
	CmdBakeExport3D           = "scene.bakeExport3d"
	CmdAddReflectionProbe     = "scene.addReflectionProbe"
	CmdAddLightProbeGrid      = "scene.addLightProbeGrid"
	CmdAddDirectionalLight    = "scene.addDirectionalLight"
	CmdAddPointLight          = "scene.addPointLight"
	CmdAddSpotLight           = "scene.addSpotLight"
	CmdAddAreaLight           = "scene.addAreaLight"
	CmdAddCamera3D            = "scene.addCamera3D"
	CmdAddMeshBox             = "scene.addMeshBox"
	CmdAddMeshSphere          = "scene.addMeshSphere"
	CmdAddCSGBox              = "scene.addCSGBox"
	CmdAddFogVolume           = "scene.addFogVolume"
	CmdAddSmokeDomain         = "scene.addSmokeDomain"
	CmdAddDecal               = "scene.addDecal"
	CmdAddLabel3D             = "scene.addLabel3D"
	CmdAddPath3D              = "scene.addPath3D"
	CmdAddSoundEmitter        = "scene.addSoundEmitter"
	CmdAddSoundZone           = "scene.addSoundZone"
	CmdView3DIsometric        = "view.3d.isometric"
	CmdBakeProbes3D           = "project.bakeProbes3D"
	CmdReplayTips             = "help.replayTips"
	CmdCheckForUpdates        = "help.checkForUpdates"
	CmdExportDiagnostics      = "help.exportDiagnostics"
	CmdReviewNext             = "review.next"
	CmdReviewPrev             = "review.prev"
	CmdReviewNote             = "review.note"
	CmdReviewToggleRevert     = "review.toggleRevert"
	CmdReviewPeekBefore       = "review.peekBefore"
	CmdReviewKeep             = "review.keep"
	CmdReviewRevertAll        = "review.revertAll"
	CmdNewAgentThread         = "agent.newThread"
	// Viewport sketch layer commands (issue #1025).
	CmdSketchToggle              = "sketch.toggle"
	CmdSketchToolPen             = "sketch.tool.pen"
	CmdSketchToolArrow           = "sketch.tool.arrow"
	CmdSketchToolBox             = "sketch.tool.box"
	CmdSketchToolText            = "sketch.tool.text"
	CmdSketchAddMarkAtCursor     = "sketch.addMarkAtCursor"
	CmdSketchUndoMark            = "sketch.undoMark"
	CmdSketchToggleMarks         = "sketch.toggleMarks"
	CmdSketchClear               = "sketch.clear"
	CmdSketchDone                = "sketch.done"
	CmdSketchSend                = "sketch.send"
	CmdSketchApproveReading      = "sketch.approveReading"
	CmdSketchCorrectMark         = "sketch.correctMark"
	CmdSketchToggleReviewOverlay = "sketch.toggleReviewOverlay"
	CmdSketchKeepReview          = "sketch.keepReview"
	CmdSketchRevertReview        = "sketch.revertReview"
	CmdKeepAgentTurn             = "agent.turn.keep"
	CmdRevertAgentTurn           = "agent.turn.revert"
	CmdStopAgentTurn             = "agent.turn.stop"
)

// CmdSaveCameraBookmark3D returns the command ID that saves the active 3D camera into bookmark slot (1..9).
func CmdSaveCameraBookmark3D(slot int) string {
	return fmt.Sprintf("view.3d.bookmark.save.%d", slot)
}

// CmdRecallCameraBookmark3D returns the command ID that recalls 3D camera bookmark slot (1..9).
func CmdRecallCameraBookmark3D(slot int) string {
	return fmt.Sprintf("view.3d.bookmark.recall.%d", slot)
}

var (
	// ErrCommandNotFound is returned by ExecuteCommand when no active command has the requested ID.
	ErrCommandNotFound = errors.New("editor: command not found")
	// ErrCommandDisabled is returned by ExecuteCommand when the target command is currently disabled.
	ErrCommandDisabled = errors.New("editor: command is disabled")
)

// EditorCommand describes an invocable command in the editor's unified command registry,
// shared by keyboard shortcuts, the desktop menu bar, and the command palette.
type EditorCommand struct {
	// ID uniquely identifies the command (for example "file.save" or "plugin.health.heal-all").
	ID string
	// Label is the display title shown in menus and the command palette.
	Label string
	// Description is optional explanatory text shown in the command palette.
	Description string
	// Category groups the command in the command palette (for example "File", "Edit", "Tools", "View", "Project").
	Category string
	// Keywords are extra search terms matched by the command palette.
	Keywords []string
	// Scope identifies the keyboard scope this command belongs to (for example ScopeGlobal, ScopeViewport, ScopeViewport2D, ScopeViewport3D, ScopeTile, ScopeSceneTree, ScopeAnimation, ScopePlay). Empty defaults to ScopeGlobal.
	Scope string
	// Shortcut is the canonical primary NSGo key shortcut (using "mod" for Command on Apple platforms and Ctrl elsewhere), or empty when unbound.
	Shortcut string
	// AlternateShortcuts are optional additional shortcuts that invoke the same command (such as "backspace" alongside "delete").
	AlternateShortcuts []string
	// Enabled reports whether the command can run right now; nil means always enabled.
	Enabled func() bool
	// Checked reports whether the command represents an active mode or open toggle; nil for non-toggle commands.
	Checked func() bool
	// Run executes the command.
	Run func() error
}

// NormalizeShortcut validates and normalizes raw into NSGo's canonical shortcut form
// (modifiers in order mod, ctrl, alt, shift, meta followed by the lowercase key name).
// An empty or whitespace-only string returns "", nil.
func NormalizeShortcut(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if hasControl(trimmed) {
		return "", fmt.Errorf("editor: shortcut %q contains control characters", raw)
	}
	parts := strings.Split(strings.ToLower(trimmed), "+")
	if len(parts) == 0 {
		return "", fmt.Errorf("editor: invalid shortcut %q", raw)
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" {
		return "", fmt.Errorf("editor: shortcut %q is missing a key", raw)
	}
	if strings.IndexFunc(key, unicode.IsSpace) >= 0 {
		return "", fmt.Errorf("editor: shortcut %q key %q must not contain spaces", raw, key)
	}
	switch key {
	case "return":
		key = "enter"
	case "del":
		key = "delete"
	case "esc":
		key = "escape"
	case "mod", "ctrl", "control", "alt", "option", "shift", "meta", "cmd", "command":
		return "", fmt.Errorf("editor: shortcut %q must end with a non-modifier key", raw)
	}

	alias := map[string]string{
		"mod":     "mod",
		"ctrl":    "ctrl",
		"control": "ctrl",
		"alt":     "alt",
		"option":  "alt",
		"shift":   "shift",
		"meta":    "meta",
		"cmd":     "meta",
		"command": "meta",
	}
	seen := make(map[string]bool, len(parts)-1)
	for _, m := range parts[:len(parts)-1] {
		m = strings.TrimSpace(m)
		canon, ok := alias[m]
		if !ok {
			return "", fmt.Errorf("editor: shortcut %q has unknown modifier %q", raw, m)
		}
		if seen[canon] {
			return "", fmt.Errorf("editor: shortcut %q repeats modifier %q", raw, canon)
		}
		seen[canon] = true
	}

	var out []string
	for _, m := range []string{"mod", "ctrl", "alt", "shift", "meta"} {
		if seen[m] {
			out = append(out, m)
		}
	}
	out = append(out, key)
	return strings.Join(out, "+"), nil
}

// FormatShortcut formats shortcut for display on targetOS using NSGo's platform conventions
// (for example "mod+s" renders as "⌘S" on macOS and "Ctrl+S" on Windows and Linux).
func FormatShortcut(shortcut string, targetOS core.OS) string {
	norm, err := NormalizeShortcut(shortcut)
	if err != nil {
		return shortcut
	}
	if norm == "" {
		return ""
	}
	apple := targetOS == core.OSMacOS || targetOS == core.OSIOS
	return core.KeyLabel(norm, targetOS, apple, "")
}

// shortcutCollisionKeys returns the platform-resolved shortcut strings that a canonical
// shortcut occupies on Apple platforms (mod -> meta) and non-Apple platforms (mod -> ctrl).
// Two shortcuts clash if they share any collision key.
func shortcutCollisionKeys(canonical string) []string {
	if canonical == "" {
		return nil
	}
	resolve := func(modTarget string) string {
		parts := strings.Split(canonical, "+")
		key := parts[len(parts)-1]
		seen := make(map[string]bool, len(parts)-1)
		for _, m := range parts[:len(parts)-1] {
			if m == "mod" {
				m = modTarget
			}
			seen[m] = true
		}
		var out []string
		for _, m := range []string{"ctrl", "alt", "shift", "meta"} {
			if seen[m] {
				out = append(out, m)
			}
		}
		out = append(out, key)
		return strings.Join(out, "+")
	}
	appleKey := resolve("meta")
	otherKey := resolve("ctrl")
	if appleKey == otherKey {
		return []string{appleKey}
	}
	return []string{appleKey, otherKey}
}

// shortcutsForCommand returns every non-empty canonical shortcut owned by cmd.
func shortcutsForCommand(cmd EditorCommand) []string {
	var out []string
	if cmd.Shortcut != "" {
		out = append(out, cmd.Shortcut)
	}
	for _, alt := range cmd.AlternateShortcuts {
		if alt != "" && !slices.Contains(out, alt) {
			out = append(out, alt)
		}
	}
	return out
}

func validateCommandID(id string) error {
	if id == "" {
		return errors.New("editor: command has no ID")
	}
	if strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("editor: command ID %q must have no spaces or control characters", id)
	}
	return nil
}

// initBuiltinCommands populates the editor's built-in command registry.
func (e *Editor) initBuiltinCommands() {
	if len(e.commands) > 0 {
		return
	}
	notPlaying := func() bool {
		return !e.fullWindowScreenOpen() && !e.Playing()
	}
	canEdit := func() bool {
		return notPlaying() && !e.HistoryPreviewActive()
	}
	inEditor := func() bool {
		return !e.fullWindowScreenOpen()
	}
	hasProject := func() bool {
		return !e.fullWindowScreenOpen() && e.Project != nil
	}

	e.commands = []EditorCommand{
		{
			ID:          CmdNewProject,
			Label:       "New Project...",
			Description: "Open the Start Screen to create a new project from a template",
			Category:    "File",
			Keywords:    []string{"new", "create", "template", "start", "project"},
			Shortcut:    "mod+n",
			Run: func() error {
				e.SetStartScreenOpen(true)
				return nil
			},
		},
		{
			ID:          CmdNewAgentThread,
			Label:       "New Agent Thread",
			Description: "Start a new empty agent thread for the open scene",
			Category:    "Agent",
			Keywords:    []string{"new", "thread", "agent", "chat", "session"},
			Scope:       ScopeAgent,
			Shortcut:    "mod+n",
			Enabled: func() bool {
				return !e.CodeReviewOpen() && !e.Playing() && e.RightRailTab() == RightRailAgent
			},
			Run: func() error {
				e.NewAgentThread()
				return nil
			},
		},
		{
			ID:          CmdNewRig,
			Label:       "New Rig…",
			Description: "Create a new 2D skeletal rig (*.skel.yaml) and open it in the Rig Editor",
			Category:    "File",
			Keywords:    []string{"new", "rig", "skeletal", "skeleton", "bones", "skel", "animation"},
			Enabled:     func() bool { return hasProject() && !e.Playing() },
			Run:         func() error { return e.OpenNewAssetDialog(NewAssetRig, "") },
		},
		{
			ID:          CmdNewGridMap,
			Label:       "New GridMap…",
			Description: "Create a new 3D GridMap (*.gridmap.yaml) and open it for 3D painting",
			Category:    "File",
			Keywords:    []string{"new", "gridmap", "grid", "3d", "modular", "voxel", "mesh"},
			Enabled:     func() bool { return hasProject() && !e.Playing() },
			Run:         func() error { return e.OpenNewAssetDialog(NewAssetGridMap, "") },
		},
		{
			ID:          CmdNewTileset,
			Label:       "New Tileset…",
			Description: "Create a new YAML tileset (*.tileset.yaml) and open it in the Tileset Editor",
			Category:    "File",
			Keywords:    []string{"new", "tileset", "tile", "tilemap", "terrain", "collision", "yaml"},
			Enabled:     func() bool { return hasProject() && !e.Playing() },
			Run:         func() error { return e.OpenNewAssetDialog(NewAssetTileset, "") },
		},
		{
			ID:          CmdOpenProject,
			Label:       "Open Project...",
			Description: "Choose a project folder to open in the editor",
			Category:    "File",
			Keywords:    []string{"open", "folder", "project", "switch"},
			Shortcut:    "mod+o",
			Run:         func() error { return e.BrowseAndOpenProject() },
		},
		{
			ID:          CmdStartScreen,
			Label:       "Start Screen",
			Description: "Show the Start Screen with recent projects, templates, and demo",
			Category:    "File",
			Keywords:    []string{"start", "welcome", "recent", "projects", "demo"},
			Run: func() error {
				e.SetStartScreenOpen(true)
				return nil
			},
		},
		{
			ID:          CmdSave,
			Label:       "Save",
			Description: "Save the active scene and project changes",
			Category:    "File",
			Keywords:    []string{"write", "persist", "yaml"},
			Shortcut:    "mod+s",
			Enabled:     notPlaying,
			Run: func() error {
				if err := e.Save(); err != nil {
					e.notifyExplicitSaveFailure(e.SceneLabel(), err, e.Save)
					return err
				}
				e.clearExplicitSaveFailedToast()
				return nil
			},
		},
		{
			ID:          CmdCloseTab,
			Label:       "Close Scene Tab",
			Description: "Close the active scene tab, asking first if it has unsaved changes",
			Category:    "File",
			Keywords:    []string{"close", "tab", "scene"},
			Shortcut:    "mod+w",
			Enabled:     notPlaying,
			Run:         func() error { return e.RequestCloseTab(e.ActiveTab()) },
		},
		{
			ID:          CmdOpenInstancedScene,
			Label:       "Open Instanced Scene",
			Description: "Open the scene instanced by the selected object in a tab",
			Category:    "File",
			Keywords:    []string{"open", "instance", "prefab", "scene", "tab"},
			Enabled:     func() bool { return hasProject() && !e.Playing() && e.selectedObjectInstancesScene() },
			Run:         func() error { return e.OpenInstancedScene(e.SelectedID) },
		},
		{
			ID:          CmdOpenBaseScene,
			Label:       "Open Base Scene",
			Description: "Open the base scene inherited by the active scene in a tab",
			Category:    "File",
			Keywords:    []string{"open", "base", "inherits", "parent", "scene", "tab"},
			Enabled:     func() bool { return hasProject() && !e.Playing() && e.Doc != nil && e.Doc.Inherits != "" },
			Run:         func() error { return e.OpenBaseScene() },
		},
		{
			ID:          CmdMakeInstanceLocal,
			Label:       "Make Instance Local",
			Description: "Replace the selected scene instance with a local copy of its resolved objects",
			Category:    "Edit",
			Keywords:    []string{"instance", "prefab", "local", "unpack", "detach", "scene"},
			Enabled:     func() bool { return notPlaying() && e.selectedObjectInstancesScene() },
			Run:         func() error { return e.MakeInstanceLocal(e.SelectedID) },
		},
		{
			ID:          CmdApplyOverridesToSource,
			Label:       "Apply Overrides to Source",
			Description: "Write the selected scene instance's overrides back to its source scene file",
			Category:    "Edit",
			Keywords:    []string{"instance", "prefab", "override", "apply", "source", "save"},
			Enabled: func() bool {
				if !hasProject() || !notPlaying() || e.SelectedID == "" {
					return false
				}
				info := e.ObjectOverrideInfo(e.SelectedID)
				if info.Origin == ObjectInstanced {
					return e.InstanceOverrideCount(info.InstanceID) > 0
				}
				return e.selectedObjectInstancesScene() && e.InstanceOverrideCount(e.SelectedID) > 0
			},
			Run: func() error { return e.ApplyOverridesToSource(e.SelectedID) },
		},
		{
			ID:          CmdRevertOverrides,
			Label:       "Revert All Overrides",
			Description: "Clear all overrides on the selected scene instance, instanced object, or inherited object",
			Category:    "Edit",
			Keywords:    []string{"override", "revert", "reset", "instance", "inherit", "prefab"},
			Enabled: func() bool {
				if !notPlaying() || e.SelectedID == "" {
					return false
				}
				return e.ObjectHasAnyOverride(e.SelectedID) || e.InstanceOverrideCount(e.SelectedID) > 0
			},
			Run: func() error { return e.RevertObjectOverrides(e.SelectedID) },
		},
		{
			ID:          CmdNextTab,
			Label:       "Next Scene Tab",
			Description: "Switch to the next open scene tab",
			Category:    "View",
			Keywords:    []string{"tab", "next", "scene", "switch"},
			Enabled:     func() bool { return notPlaying() && e.TabCount() > 1 },
			Run: func() error {
				n := e.TabCount()
				if n <= 1 {
					return nil
				}
				return e.SelectTab((e.ActiveTab() + 1) % n)
			},
		},
		{
			ID:          CmdPrevTab,
			Label:       "Previous Scene Tab",
			Description: "Switch to the previous open scene tab",
			Category:    "View",
			Keywords:    []string{"tab", "previous", "prev", "scene", "switch"},
			Enabled:     func() bool { return notPlaying() && e.TabCount() > 1 },
			Run: func() error {
				n := e.TabCount()
				if n <= 1 {
					return nil
				}
				return e.SelectTab((e.ActiveTab() + n - 1) % n)
			},
		},
		{
			ID:          CmdUndo,
			Label:       "Undo",
			Description: "Undo the last edit",
			Category:    "Edit",
			Keywords:    []string{"revert", "history"},
			Shortcut:    "mod+z",
			Enabled:     func() bool { return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.Playing() && e.canUndo() },
			Run: func() error {
				e.Undo()
				return nil
			},
		},
		{
			ID:          CmdRedo,
			Label:       "Redo",
			Description: "Re-apply the last undone edit",
			Category:    "Edit",
			Keywords:    []string{"repeat", "history"},
			Shortcut:    "mod+shift+z",
			Enabled:     func() bool { return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.Playing() && e.canRedo() },
			Run: func() error {
				e.Redo()
				return nil
			},
		},
		{
			ID:          CmdCopy,
			Label:       "Copy",
			Description: "Copy the selected objects or tile region to the clipboard",
			Category:    "Edit",
			Keywords:    []string{"copy", "clipboard", "yaml", "object", "tile"},
			Shortcut:    "mod+c",
			Enabled: func() bool {
				if !notPlaying() {
					return false
				}
				return e.allSelectedObjectsAreLocal() || (e.ViewMode == ViewMode2D && e.hasTileSel)
			},
			Run: func() error {
				if e.ViewMode == ViewMode2D && e.hasTileSel && (isTileTool(e.Tool) || !e.allSelectedObjectsAreLocal()) {
					_, err := e.CopySelectedTileRegion()
					return err
				}
				_, err := e.CopySelected()
				return err
			},
		},
		{
			ID:          CmdCut,
			Label:       "Cut",
			Description: "Cut the selected objects or tile region to the clipboard",
			Category:    "Edit",
			Keywords:    []string{"cut", "clipboard", "yaml", "object", "tile"},
			Shortcut:    "mod+x",
			Enabled: func() bool {
				if !canEdit() {
					return false
				}
				return e.allSelectedObjectsAreLocal() || (e.ViewMode == ViewMode2D && e.hasTileSel)
			},
			Run: func() error {
				if e.ViewMode == ViewMode2D && e.hasTileSel && (isTileTool(e.Tool) || !e.allSelectedObjectsAreLocal()) {
					_, err := e.CutSelectedTileRegion()
					return err
				}
				_, err := e.CutSelected()
				return err
			},
		},
		{
			ID:          CmdPaste,
			Label:       "Paste",
			Description: "Paste objects from the clipboard onto the active layer, or paste a copied tile region",
			Category:    "Edit",
			Keywords:    []string{"paste", "clipboard", "yaml", "object", "tile"},
			Shortcut:    "mod+v",
			Enabled:     canEdit,
			Run: func() error {
				if e.ViewMode == ViewMode2D && isTileTool(e.Tool) && !e.tileClipboard.Empty() && e.lastClipboardKind == clipboardTile {
					if col, row, ok := e.HoveredTile(); ok {
						return e.PasteTileRegion(e.ActiveLayer, col, row)
					}
					if sel, ok := e.TileSelection(); ok {
						return e.PasteTileRegion(e.ActiveLayer, sel.Col0, sel.Row0)
					}
					e.activeStamp = e.tileClipboard.Clone()
					e.SetTool(ToolStampTile)
					return nil
				}
				_, err := e.Paste()
				return err
			},
		},
		{
			ID:          CmdPasteInto,
			Label:       "Paste as Child",
			Description: "Paste objects from the clipboard as children of the selected object",
			Category:    "Edit",
			Keywords:    []string{"paste", "child", "parent", "clipboard", "yaml", "object"},
			Shortcut:    "mod+shift+v",
			Enabled:     func() bool { return canEdit() && e.selectedObjectIsLocal() },
			Run: func() error {
				_, err := e.PasteInto(e.SelectedID)
				return err
			},
		},
		{
			ID:                 CmdDelete,
			Label:              "Delete Selected Object",
			Description:        "Remove the currently selected object from the scene",
			Category:           "Edit",
			Keywords:           []string{"remove", "object", "erase"},
			Scope:              ScopeViewport,
			Shortcut:           "delete",
			AlternateShortcuts: []string{"backspace"},
			Enabled: func() bool {
				return canEdit() && (e.allSelectedObjectsAreLocal() || e.SelectedRoomID() != "" ||
					(e.ViewMode == ViewMode2D && e.SelectionCount() == 1 && e.hasSelectedBezierPoint2D()) ||
					(e.ViewMode == ViewMode3D && e.SelectionCount() == 1 && e.hasSelectedPath3DPoint()))
			},
			Run: func() error {
				if e.ViewMode == ViewMode2D && e.SelectionCount() == 1 && e.hasSelectedBezierPoint2D() {
					return e.DeleteSelectedBezierPoint2D()
				}
				if e.ViewMode == ViewMode3D && e.SelectionCount() == 1 && e.hasSelectedPath3DPoint() {
					return e.DeleteSelectedPath3DPoint()
				}
				if e.allSelectedObjectsAreLocal() {
					return e.DeleteSelected()
				}
				if rid := e.SelectedRoomID(); rid != "" {
					return e.DeleteRoom(rid)
				}
				return nil
			},
		},
		{
			ID:          CmdDuplicate,
			Label:       "Duplicate Selected Object",
			Description: "Clone the currently selected object on the same layer",
			Category:    "Edit",
			Keywords:    []string{"clone", "copy", "object"},
			Scope:       ScopeViewport,
			Shortcut:    "mod+d",
			Enabled:     func() bool { return canEdit() && e.allSelectedObjectsAreLocal() },
			Run: func() error {
				_, err := e.DuplicateSelected()
				return err
			},
		},
		{
			ID:          CmdGroup,
			Label:       "Group Selected Objects",
			Description: "Wrap the selected objects under a new empty parent at their common centre",
			Category:    "Edit",
			Keywords:    []string{"group", "parent", "container", "hierarchy", "object"},
			Scope:       ScopeViewport,
			Shortcut:    "mod+g",
			Enabled:     func() bool { return canEdit() && e.allSelectedObjectsAreLocal() },
			Run: func() error {
				_, err := e.GroupSelected()
				return err
			},
		},
		{
			ID:          CmdUngroup,
			Label:       "Ungroup Selected Object",
			Description: "Lift the selected object's children out while keeping their world transforms",
			Category:    "Edit",
			Keywords:    []string{"ungroup", "unparent", "children", "hierarchy", "object"},
			Scope:       ScopeViewport,
			Shortcut:    "mod+shift+g",
			Enabled: func() bool {
				if !canEdit() || e.SelectedID == "" {
					return false
				}
				o, _, _ := e.FindObject(e.SelectedID)
				return o != nil && len(o.Children) > 0
			},
			Run: func() error {
				_, err := e.UngroupSelected()
				return err
			},
		},
		{
			ID:          CmdToolSelect,
			Label:       "Tool: Select",
			Description: "Switch to the Select viewport tool",
			Category:    "Tools",
			Keywords:    []string{"select", "pointer", "cursor", "2d"},
			Scope:       ScopeViewport,
			Shortcut:    "v",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolSelect },
			Run: func() error {
				e.SetTool(ToolSelect)
				return nil
			},
		},
		{
			ID:                 CmdToolMove,
			Label:              "Tool: Move",
			Description:        "Switch to the Move viewport tool",
			Category:           "Tools",
			Keywords:           []string{"move", "translate", "drag", "2d", "3d"},
			Scope:              ScopeViewport,
			Shortcut:           "w",
			AlternateShortcuts: []string{"m"},
			Enabled:            notPlaying,
			Checked:            func() bool { return e.Tool == ToolMove },
			Run: func() error {
				e.SetTool(ToolMove)
				return nil
			},
		},
		{
			ID:          CmdToolRotate,
			Label:       "Tool: Rotate",
			Description: "Switch to the Rotate viewport tool",
			Category:    "Tools",
			Keywords:    []string{"rotate", "turn", "angle", "2d", "3d"},
			Scope:       ScopeViewport,
			Shortcut:    "e",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.Tool == ToolRotate },
			Run: func() error {
				e.SetTool(ToolRotate)
				return nil
			},
		},
		{
			ID:          CmdToolScale,
			Label:       "Tool: Scale",
			Description: "Switch to the Scale viewport tool",
			Category:    "Tools",
			Keywords:    []string{"scale", "resize", "size", "2d", "3d"},
			Scope:       ScopeViewport,
			Shortcut:    "r",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.Tool == ToolScale },
			Run: func() error {
				e.SetTool(ToolScale)
				return nil
			},
		},
		{
			ID:          CmdToolPan,
			Label:       "Tool: Pan",
			Description: "Switch to the Pan viewport camera tool (or hold Space)",
			Category:    "Tools",
			Keywords:    []string{"pan", "hand", "camera", "drag", "2d", "3d"},
			Scope:       ScopeViewport,
			Shortcut:    "space",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.Tool == ToolPan },
			Run: func() error {
				e.SetTool(ToolPan)
				return nil
			},
		},
		{
			ID:          CmdToolPlace,
			Label:       "Tool: Place",
			Description: "Switch to the Place viewport tool: an object in 2D, the selected model in 3D",
			Category:    "Tools",
			Keywords:    []string{"place", "spawn", "add", "object", "model", "2d", "3d"},
			Scope:       ScopeViewport,
			Shortcut:    "p",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.Tool == ToolPlace },
			Run: func() error {
				e.SetTool(ToolPlace)
				return nil
			},
		},
		{
			ID:          CmdToolPaintTile,
			Label:       "Tool: Paint Tile",
			Description: "Switch to the Paint Tile brush",
			Category:    "Tools",
			Keywords:    []string{"paint", "brush", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "b",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolPaintTile },
			Run: func() error {
				e.SetTool(ToolPaintTile)
				return nil
			},
		},
		{
			ID:          CmdToolEraseTile,
			Label:       "Tool: Erase Tile",
			Description: "Switch to the Erase Tile tool",
			Category:    "Tools",
			Keywords:    []string{"erase", "clear", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "e",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolEraseTile },
			Run: func() error {
				e.SetTool(ToolEraseTile)
				return nil
			},
		},
		{
			ID:          CmdToolFillTile,
			Label:       "Tool: Fill Tile",
			Description: "Switch to the Flood Fill Tile tool",
			Category:    "Tools",
			Keywords:    []string{"fill", "bucket", "flood", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "g",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolFillTile },
			Run: func() error {
				e.SetTool(ToolFillTile)
				return nil
			},
		},
		{
			ID:          CmdToolPickTile,
			Label:       "Tool: Pick Tile",
			Description: "Switch to the Pick Tile tool (pick the tile under the pointer, then switch to Paint Tile)",
			Category:    "Tools",
			Keywords:    []string{"pick", "eyedropper", "pipette", "sample", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolPickTile },
			Run: func() error {
				e.SetTool(ToolPickTile)
				return nil
			},
		},
		{
			ID:          CmdToolTerrain,
			Label:       "Tool: Terrain",
			Description: "Switch to the Terrain autotile brush",
			Category:    "Tools",
			Keywords:    []string{"terrain", "autotile", "blob", "brush", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "t",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolTerrain },
			Run: func() error {
				e.SetTool(ToolTerrain)
				return nil
			},
		},
		{
			ID:          CmdToolRectTile,
			Label:       "Tool: Rectangle Tile",
			Description: "Switch to the Rectangle Tile brush (drag to fill, right-drag to erase)",
			Category:    "Tools",
			Keywords:    []string{"rect", "rectangle", "box", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "u",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolRectTile },
			Run: func() error {
				e.SetTool(ToolRectTile)
				return nil
			},
		},
		{
			ID:          CmdToolLineTile,
			Label:       "Tool: Line Tile",
			Description: "Switch to the Line Tile brush (Bresenham line; right-drag to erase)",
			Category:    "Tools",
			Keywords:    []string{"line", "bresenham", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "l",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolLineTile },
			Run: func() error {
				e.SetTool(ToolLineTile)
				return nil
			},
		},
		{
			ID:          CmdToolStampTile,
			Label:       "Tool: Stamp Tile",
			Description: "Switch to the Stamp Tile brush (paint patterns, right-drag to select region)",
			Category:    "Tools",
			Keywords:    []string{"stamp", "pattern", "paste", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "c",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolStampTile },
			Run: func() error {
				e.SetTool(ToolStampTile)
				return nil
			},
		},
		{
			ID:          CmdToolRandomTile,
			Label:       "Tool: Random Tile",
			Description: "Switch to the Random Tile brush (deterministic weighted tile pick)",
			Category:    "Tools",
			Keywords:    []string{"random", "scatter", "weighted", "seed", "tile", "tilemap", "2d"},
			Scope:       ScopeTile,
			Shortcut:    "n",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolRandomTile },
			Run: func() error {
				e.SetTool(ToolRandomTile)
				return nil
			},
		},
		{
			ID:          CmdCopyTileRegion,
			Label:       "Copy Tile Region",
			Description: "Copy the selected tilemap region to the tile clipboard",
			Category:    "Edit",
			Keywords:    []string{"copy", "tile", "region", "stamp", "clipboard"},
			Scope:       ScopeTile,
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D && e.hasTileSel },
			Run: func() error {
				_, err := e.CopySelectedTileRegion()
				return err
			},
		},
		{
			ID:          CmdCutTileRegion,
			Label:       "Cut Tile Region",
			Description: "Cut the selected tilemap region to the tile clipboard",
			Category:    "Edit",
			Keywords:    []string{"cut", "tile", "region", "stamp", "clipboard"},
			Scope:       ScopeTile,
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D && e.hasTileSel },
			Run: func() error {
				_, err := e.CutSelectedTileRegion()
				return err
			},
		},
		{
			ID:          CmdPasteTileRegion,
			Label:       "Paste Tile Region",
			Description: "Paste the tile clipboard at the hovered cell or activate it as the Stamp brush",
			Category:    "Edit",
			Keywords:    []string{"paste", "tile", "region", "stamp", "clipboard"},
			Scope:       ScopeTile,
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D && !e.tileClipboard.Empty() },
			Run: func() error {
				if col, row, ok := e.HoveredTile(); ok {
					return e.PasteTileRegion(e.ActiveLayer, col, row)
				}
				if sel, ok := e.TileSelection(); ok {
					return e.PasteTileRegion(e.ActiveLayer, sel.Col0, sel.Row0)
				}
				e.activeStamp = e.tileClipboard.Clone()
				e.SetTool(ToolStampTile)
				return nil
			},
		},
		{
			ID:          CmdToolNavTestPath,
			Label:       "Tool: Test Nav Path",
			Description: "Press start and end points in the 2D viewport to preview the path pathfind.NavMesh finds",
			Category:    "Tools",
			Keywords:    []string{"nav", "navmesh", "path", "test", "preview", "ai", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.Tool == ToolNavTestPath },
			Run: func() error {
				e.SetViewMode(ViewMode2D)
				e.SetTool(ToolNavTestPath)
				return nil
			},
		},
		{
			ID:          CmdTogglePivotMode2D,
			Label:       "Edit 2D Pivot",
			Description: "Toggle interactive on-canvas 2D pivot-point editing (keeps sprite visually stationary; hold Alt to skip position compensation)",
			Category:    "Tools",
			Keywords:    []string{"pivot", "origin", "anchor", "gizmo", "sprite", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "shift+p",
			Enabled:     func() bool { return canEdit() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.ViewMode == ViewMode2D && e.PivotEditMode2D() },
			Run: func() error {
				e.SetPivotEditMode2D(!e.PivotEditMode2D())
				return nil
			},
		},
		{
			ID:          CmdTogglePath2DClosed,
			Label:       "Path2D: Toggle Closed Loop",
			Description: "Toggle whether the selected object's 2D Bézier path connects its last anchor back to the first",
			Category:    "Edit",
			Keywords:    []string{"path2d", "bezier", "spline", "curve", "closed", "loop", "2d"},
			Scope:       ScopeViewport2D,
			Enabled: func() bool {
				if !canEdit() {
					return false
				}
				_, _, _, ok := e.selectedBezierClosedComponent()
				return ok
			},
			Checked: func() bool {
				_, _, closed, ok := e.selectedBezierClosedComponent()
				return ok && closed
			},
			Run: func() error {
				objID, comp, closed, ok := e.selectedBezierClosedComponent()
				if !ok {
					return nil
				}
				return e.SetPath2DClosed(objID, comp, !closed)
			},
		},
		{
			ID:          CmdDeleteBezierPoint,
			Label:       "Path2D: Delete Selected Point",
			Description: "Remove the selected Bézier anchor point from the selected object's 2D path (minimum 2 points)",
			Category:    "Edit",
			Keywords:    []string{"path2d", "bezier", "spline", "curve", "delete", "remove", "knot", "point", "2d"},
			Scope:       ScopeViewport2D,
			Enabled: func() bool {
				return canEdit() && e.ViewMode == ViewMode2D && e.hasSelectedBezierPoint2D()
			},
			Run: func() error {
				return e.DeleteSelectedBezierPoint2D()
			},
		},
		{
			ID:          CmdTogglePath3DClosed,
			Label:       "Path3D: Toggle Closed Loop",
			Description: "Toggle whether the selected 3D Path connects its last knot back to the first",
			Category:    "Edit",
			Keywords:    []string{"path3d", "bezier", "spline", "curve", "closed", "loop", "3d"},
			Scope:       ScopeViewport3D,
			Enabled: func() bool {
				if !canEdit() {
					return false
				}
				_, _, ok := e.selectedPath3DClosed()
				return ok
			},
			Checked: func() bool {
				_, closed, ok := e.selectedPath3DClosed()
				return ok && closed
			},
			Run: func() error {
				objID, closed, ok := e.selectedPath3DClosed()
				if !ok {
					return nil
				}
				return e.SetPath3DClosed(objID, !closed)
			},
		},
		{
			ID:          CmdDeletePath3DPoint,
			Label:       "Path3D: Delete Selected Point",
			Description: "Remove the selected knot from the selected object's 3D path (minimum 2 points)",
			Category:    "Edit",
			Keywords:    []string{"path3d", "bezier", "spline", "curve", "delete", "remove", "knot", "point", "3d"},
			Scope:       ScopeViewport3D,
			Enabled: func() bool {
				return canEdit() && e.ViewMode == ViewMode3D && e.hasSelectedPath3DPoint()
			},
			Run: func() error {
				return e.DeleteSelectedPath3DPoint()
			},
		},
		gridMapToolCommand(e, CmdGridMapPaint, "GridMap: Paint", "Toggle the 3D GridMap Paint tool to paint mesh tiles on the active floor", GridMapToolPaint, notPlaying, "paint", "brush"),
		gridMapToolCommand(e, CmdGridMapErase, "GridMap: Erase", "Toggle the 3D GridMap Erase tool to clear cells on the active floor", GridMapToolErase, notPlaying, "erase", "clear", "delete"),
		gridMapToolCommand(e, CmdGridMapPick, "GridMap: Pick", "Toggle the 3D GridMap Pick tool to sample a cell's tile and orientation", GridMapToolPick, notPlaying, "pick", "eyedropper", "sample"),
		gridMapToolCommand(e, CmdGridMapBoxFill, "GridMap: Box Fill", "Toggle the 3D GridMap Box Fill tool to fill a dragged rectangle on the active floor", GridMapToolBoxFill, notPlaying, "box", "fill", "rect", "rectangle"),
		{
			ID:          CmdTogglePlaceSnap3D,
			Label:       "3D Place: Snap to Grid",
			Description: "Toggle grid snapping for models placed on the 3D ground plane",
			Category:    "Tools",
			Keywords:    []string{"place", "snap", "grid", "model", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.PlaceSnap3D },
			Run: func() error {
				return e.SetPlaceOptions3D(e.PlaceHeight3D, !e.PlaceSnap3D, e.PlaceAlign3D)
			},
		},
		{
			ID:          CmdTogglePlaceAlign3D,
			Label:       "3D Place: Align to Surface",
			Description: "Toggle aligning placed 3D models to the surface normal",
			Category:    "Tools",
			Keywords:    []string{"place", "align", "normal", "surface", "model", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.PlaceAlign3D },
			Run: func() error {
				return e.SetPlaceOptions3D(e.PlaceHeight3D, e.PlaceSnap3D, !e.PlaceAlign3D)
			},
		},
		{
			ID:          CmdGizmoTranslate,
			Label:       "3D Gizmo: Translate",
			Description: "Switch the 3D transform gizmo to Translate mode",
			Category:    "3D Gizmo",
			Keywords:    []string{"gizmo", "translate", "move", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "w",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.GizmoMode == Gizmo3DTranslate },
			Run: func() error {
				e.SetGizmoMode3D(Gizmo3DTranslate)
				return nil
			},
		},
		{
			ID:          CmdGizmoRotate,
			Label:       "3D Gizmo: Rotate",
			Description: "Switch the 3D transform gizmo to Rotate mode",
			Category:    "3D Gizmo",
			Keywords:    []string{"gizmo", "rotate", "turn", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "e",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.GizmoMode == Gizmo3DRotate },
			Run: func() error {
				e.SetGizmoMode3D(Gizmo3DRotate)
				return nil
			},
		},
		{
			ID:          CmdGizmoScale,
			Label:       "3D Gizmo: Scale",
			Description: "Switch the 3D transform gizmo to Scale mode",
			Category:    "3D Gizmo",
			Keywords:    []string{"gizmo", "scale", "resize", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "r",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.GizmoMode == Gizmo3DScale },
			Run: func() error {
				e.SetGizmoMode3D(Gizmo3DScale)
				return nil
			},
		},
		{
			ID:          CmdGizmoCollider,
			Label:       "3D Gizmo: Collider",
			Description: "Switch the 3D gizmo to Collider size handles",
			Category:    "3D Gizmo",
			Keywords:    []string{"gizmo", "collider", "physics", "handles", "size", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "shift+c",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.GizmoMode == Gizmo3DCollider },
			Run: func() error {
				e.SetGizmoMode3D(Gizmo3DCollider)
				return nil
			},
		},
		{
			ID:          CmdFitCollider3D,
			Label:       "Fit 3D Collider to Model Bounds",
			Description: "Fit the selected object's 3D collider to its mesh or glTF model bounds",
			Category:    "3D Gizmo",
			Keywords:    []string{"collider", "fit", "bounds", "model", "physics", "3d"},
			Scope:       ScopeViewport3D,
			Enabled: func() bool {
				if !notPlaying() || e.SelectedID == "" {
					return false
				}
				o, _, _ := e.FindObject(e.SelectedID)
				return o != nil && (o.Model != "" || o.Mesh != "")
			},
			Run: func() error {
				return e.FitCollider3DToBounds(e.SelectedID)
			},
		},
		{
			ID:          CmdView2D,
			Label:       "Switch to 2D View",
			Description: "Show the 2D scene viewport",
			Category:    "View",
			Keywords:    []string{"2d", "viewport", "mode"},
			Shortcut:    "alt+2",
			Enabled:     inEditor,
			Checked:     func() bool { return e.ViewMode == ViewMode2D },
			Run: func() error {
				e.SetViewMode(ViewMode2D)
				return nil
			},
		},
		{
			ID:          CmdView3D,
			Label:       "Switch to 3D View",
			Description: "Show the 3D orbit and gizmo viewport",
			Category:    "View",
			Keywords:    []string{"3d", "viewport", "mode"},
			Shortcut:    "alt+3",
			Enabled:     inEditor,
			Checked:     func() bool { return e.ViewMode == ViewMode3D },
			Run: func() error {
				e.SetViewMode(ViewMode3D)
				return nil
			},
		},
		{
			ID:          CmdShadingLit,
			Label:       "3D Shading: Lit",
			Description: "Light the 3D viewport's geometry with the scene's lights",
			Category:    "View",
			Keywords:    []string{"shading", "lit", "lights", "3d"},
			Scope:       ScopeViewport3D,
			Checked:     func() bool { return e.Shading3D == Shading3DLit },
			Run: func() error {
				e.SetShading3D(Shading3DLit)
				return nil
			},
		},
		{
			ID:          CmdShadingUnlit,
			Label:       "3D Shading: Unlit",
			Description: "Draw the 3D viewport's geometry at its base colors, without lights",
			Category:    "View",
			Keywords:    []string{"shading", "unlit", "albedo", "flat", "3d"},
			Scope:       ScopeViewport3D,
			Checked:     func() bool { return e.Shading3D == Shading3DUnlit },
			Run: func() error {
				e.SetShading3D(Shading3DUnlit)
				return nil
			},
		},
		{
			ID:          CmdShadingWire,
			Label:       "3D Shading: Wireframe",
			Description: "Light the 3D viewport's geometry and draw its triangle edges over it",
			Category:    "View",
			Keywords:    []string{"shading", "wireframe", "edges", "triangles", "3d"},
			Scope:       ScopeViewport3D,
			Checked:     func() bool { return e.Shading3D == Shading3DWireframe },
			Run: func() error {
				e.SetShading3D(Shading3DWireframe)
				return nil
			},
		},
		{
			ID:          CmdToggleLODOverlay,
			Label:       "Show 3D LOD Overlay",
			Description: "Toggle per-object active LOD labels and color-coding in the 3D viewport",
			Category:    "View",
			Keywords:    []string{"lod", "level of detail", "overlay", "3d", "debug"},
			Scope:       ScopeViewport3D,
			Enabled:     inEditor,
			Checked:     func() bool { return e.ShowLODOverlay },
			Run: func() error {
				e.SetShowLODOverlay(!e.ShowLODOverlay)
				return nil
			},
		},
		{
			ID:          CmdToggleOccluders,
			Label:       "Show 3D Occluders",
			Description: "Toggle occluder volume wireframes in the 3D viewport",
			Category:    "View",
			Keywords:    []string{"occluder", "occlusion", "culling", "overlay", "3d", "debug"},
			Scope:       ScopeViewport3D,
			Enabled:     inEditor,
			Checked:     func() bool { return e.ShowOccluders },
			Run: func() error {
				e.SetShowOccluders(!e.ShowOccluders)
				return nil
			},
		},
		{
			ID:          CmdToggleRenderStats,
			Label:       "Show 3D Render Stats",
			Description: "Toggle the RenderStats HUD overlay in the 3D viewport",
			Category:    "View",
			Keywords:    []string{"stats", "renderstats", "draws", "tris", "overlay", "hud", "3d", "debug"},
			Scope:       ScopeViewport3D,
			Enabled:     inEditor,
			Checked:     func() bool { return e.ShowRenderStats },
			Run: func() error {
				e.SetShowRenderStats(!e.ShowRenderStats)
				return nil
			},
		},
		{
			ID:          CmdNavMeshPanel,
			Label:       "3D NavMesh Bake Panel",
			Description: "Toggle the 3D navigation mesh bake settings panel",
			Category:    "View",
			Keywords:    []string{"navmesh", "navigation", "bake", "3d", "panel"},
			Scope:       ScopeViewport3D,
			Checked:     func() bool { return e.NavMeshPanelOpen() },
			Run: func() error {
				e.SetNavMeshPanelOpen(!e.NavMeshPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdNavMeshOverlay,
			Label:       "Show 3D NavMesh Overlay",
			Description: "Toggle drawing the baked 3D navigation mesh over the 3D viewport",
			Category:    "View",
			Keywords:    []string{"navmesh", "navigation", "overlay", "3d", "debug"},
			Scope:       ScopeViewport3D,
			Checked:     func() bool { return e.ShowNavMesh3D },
			Run: func() error {
				e.SetShowNavMesh3D(!e.ShowNavMesh3D)
				return nil
			},
		},
		{
			ID:          CmdBakeNavMesh3D,
			Label:       "Bake 3D NavMesh",
			Description: "Bake a 3D navigation mesh from the open scene's static geometry",
			Category:    "Project",
			Keywords:    []string{"navmesh", "navigation", "bake", "3d", "recast"},
			Enabled:     notPlaying,
			Run: func() error {
				_, err := e.BakeNavMesh3D()
				return err
			},
		},
		{
			ID:          CmdFrameSelection,
			Label:       "Frame Selection",
			Description: "Center the viewport camera on the selected object or scene",
			Category:    "View",
			Keywords:    []string{"focus", "camera", "center", "zoom"},
			Scope:       ScopeViewport,
			Shortcut:    "f",
			Enabled:     inEditor,
			Run: func() error {
				e.FrameSelection()
				return nil
			},
		},
		view3DCommand(e, CmdView3DFront, View3DFront, "1", "front"),
		view3DCommand(e, CmdView3DBack, View3DBack, "ctrl+1", "back", "rear"),
		view3DCommand(e, CmdView3DRight, View3DRight, "3", "right", "side"),
		view3DCommand(e, CmdView3DLeft, View3DLeft, "ctrl+3", "left", "side"),
		view3DCommand(e, CmdView3DTop, View3DTop, "7", "top", "plan"),
		view3DCommand(e, CmdView3DBottom, View3DBottom, "ctrl+7", "bottom", "under"),
		{
			ID:          CmdView3DOrthographic,
			Label:       "3D View: Orthographic",
			Description: "Switch the 3D viewport between perspective and orthographic projection",
			Category:    "View",
			Keywords:    []string{"orthographic", "ortho", "perspective", "projection", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "5",
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.Camera3D.Orthographic },
			Run: func() error {
				e.SetOrthographic3D(!e.Camera3D.Orthographic)
				return nil
			},
		},
		{
			ID:          CmdGizmoSpace3D,
			Label:       "3D Gizmo: Local / Global Space",
			Description: "Toggle the 3D transform gizmo between local object axes and global world axes",
			Category:    "3D Gizmo",
			Keywords:    []string{"local", "global", "world", "space", "gizmo", "axes", "orientation", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "t",
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.GizmoSpace3D == GizmoSpaceLocal },
			Run: func() error {
				e.ToggleGizmoSpace3D()
				return nil
			},
		},
		{
			ID:          CmdGizmoPivot3D,
			Label:       "3D Gizmo: Cycle Pivot Mode",
			Description: "Cycle the multi-object 3D transform gizmo pivot between Median, Individual Origins, and Active Element",
			Category:    "3D Gizmo",
			Keywords:    []string{"pivot", "median", "individual", "active", "origin", "center", "gizmo", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "alt+.",
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode3D },
			Run: func() error {
				e.CycleGizmoPivot3D()
				return nil
			},
		},
		{
			ID:          CmdGizmoPivotMedian3D,
			Label:       "3D Pivot: Median Point",
			Description: "Transform multi-selected 3D objects around their bounding-box centroid",
			Category:    "3D Gizmo",
			Keywords:    []string{"pivot", "median", "centroid", "center", "gizmo", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.GizmoPivot3D == GizmoPivotMedian },
			Run: func() error {
				e.SetGizmoPivot3D(GizmoPivotMedian)
				return nil
			},
		},
		{
			ID:          CmdGizmoPivotIndividual3D,
			Label:       "3D Pivot: Individual Origins",
			Description: "Rotate and scale each selected 3D object around its own origin",
			Category:    "3D Gizmo",
			Keywords:    []string{"pivot", "individual", "origin", "local", "gizmo", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.GizmoPivot3D == GizmoPivotIndividual },
			Run: func() error {
				e.SetGizmoPivot3D(GizmoPivotIndividual)
				return nil
			},
		},
		{
			ID:          CmdGizmoPivotActive3D,
			Label:       "3D Pivot: Active Element",
			Description: "Transform multi-selected 3D objects around the primary active object's origin",
			Category:    "3D Gizmo",
			Keywords:    []string{"pivot", "active", "primary", "origin", "gizmo", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.GizmoPivot3D == GizmoPivotActive },
			Run: func() error {
				e.SetGizmoPivot3D(GizmoPivotActive)
				return nil
			},
		},
		{
			ID:          CmdViewport3DLayout,
			Label:       "3D Layout: Cycle Single / 2-Pane / Quad",
			Description: "Cycle the 3D viewport between single-pane, 2-pane split, and 4-pane quad-view layouts",
			Category:    "View",
			Keywords:    []string{"quad", "split", "layout", "pane", "viewport", "multi", "ortho", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "ctrl+alt+q",
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.Viewport3DLayout() != Viewport3DLayoutSingle },
			Run: func() error {
				e.CycleViewport3DLayout()
				return nil
			},
		},
		{
			ID:          CmdViewport3DLayoutSingle,
			Label:       "3D Layout: Single Pane",
			Description: "Show a single 3D viewport pane",
			Category:    "View",
			Keywords:    []string{"single", "layout", "pane", "viewport", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.Viewport3DLayout() == Viewport3DLayoutSingle },
			Run: func() error {
				e.SetViewport3DLayout(Viewport3DLayoutSingle)
				return nil
			},
		},
		{
			ID:          CmdViewport3DLayoutSplit,
			Label:       "3D Layout: 2-Pane Split",
			Description: "Show Perspective and Top orthographic 3D panes side by side",
			Category:    "View",
			Keywords:    []string{"split", "2-pane", "dual", "layout", "viewport", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.Viewport3DLayout() == Viewport3DLayoutSplit },
			Run: func() error {
				e.SetViewport3DLayout(Viewport3DLayoutSplit)
				return nil
			},
		},
		{
			ID:          CmdViewport3DLayoutQuad,
			Label:       "3D Layout: Quad View",
			Description: "Show a 4-pane quad-view layout (Perspective, Top, Front, and Right orthographic)",
			Category:    "View",
			Keywords:    []string{"quad", "4-pane", "ortho", "top", "front", "right", "layout", "viewport", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.Viewport3DLayout() == Viewport3DLayoutQuad },
			Run: func() error {
				e.SetViewport3DLayout(Viewport3DLayoutQuad)
				return nil
			},
		},
		{
			ID:          CmdDropToGround3D,
			Label:       "Drop Selected to Ground",
			Description: "Align the bottom bounding box of selected 3D objects onto the surface beneath them",
			Category:    "Edit",
			Keywords:    []string{"drop", "ground", "floor", "snap", "terrain", "place", "align", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "end",
			Enabled:     func() bool { return canEdit() && e.ViewMode == ViewMode3D && len(e.draggableSelectedIDs()) > 0 },
			Run: func() error {
				return e.DropSelectedToGround3D(false)
			},
		},
		{
			ID:          CmdDropToGroundAlign3D,
			Label:       "Drop Selected to Ground (Align Normal)",
			Description: "Drop selected 3D objects onto the surface beneath them and align their up axis to the surface normal",
			Category:    "Edit",
			Keywords:    []string{"drop", "ground", "normal", "slope", "align", "terrain", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "shift+end",
			Enabled:     func() bool { return canEdit() && e.ViewMode == ViewMode3D && len(e.draggableSelectedIDs()) > 0 },
			Run: func() error {
				return e.DropSelectedToGround3D(true)
			},
		},
		{
			ID:          CmdToggleLightingPreview,
			Label:       "Toggle 2D Lighting Preview",
			Description: "Show or hide live 2D lights, occluder shadows, and ambient darkness in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"light", "lighting", "shadow", "ambient", "occluder", "preview", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.ShowLightingPreview },
			Run: func() error {
				e.SetShowLightingPreview(!e.ShowLightingPreview)
				return nil
			},
		},
		{
			ID:          CmdToggleAllShapes,
			Label:       "Show All Component Shapes",
			Description: "Toggle drawing component shape fields for all visible objects in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"shapes", "collider", "trigger", "polygon", "handles", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ShowAllShapes },
			Run: func() error {
				e.SetShowAllShapes(!e.ShowAllShapes)
				return nil
			},
		},
		{
			ID:          CmdToggleSnapGrid,
			Label:       "Snap to Grid",
			Description: "Toggle grid snapping for object placement, drags, 2D handles, and 3D translate gizmos",
			Category:    "View",
			Keywords:    []string{"snap", "grid", "align", "handles", "2d", "3d"},
			Scope:       ScopeViewport2D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.SnapToGrid },
			Run: func() error {
				e.SetSnapToGrid(!e.SnapToGrid)
				return nil
			},
		},
		{
			ID:          CmdToggleShowGrid,
			Label:       "Show Snap Grid",
			Description: "Toggle the 2D snap grid overlay in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"grid", "overlay", "snap", "lines", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ShowGrid },
			Run: func() error {
				e.SetShowGrid(!e.ShowGrid)
				return nil
			},
		},
		{
			ID:          CmdToggleShowRulers,
			Label:       "Show 2D Rulers",
			Description: "Toggle top and left world-coordinate rulers in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"rulers", "ticks", "guides", "measure", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "shift+r",
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.ShowRulers },
			Run: func() error {
				e.SetShowRulers(!e.ShowRulers)
				return nil
			},
		},
		{
			ID:          CmdToggleSmartSnap,
			Label:       "Smart Snap (2D)",
			Description: "Toggle magnetic snapping to visible sibling object edges and centers in 2D drags",
			Category:    "View",
			Keywords:    []string{"snap", "smart", "sibling", "align", "edges", "center", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "shift+s",
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.SmartSnap },
			Run: func() error {
				e.SetSmartSnap(!e.SmartSnap)
				return nil
			},
		},
		{
			ID:          CmdClearGuides2D,
			Label:       "Clear 2D Guides",
			Description: "Remove all horizontal and vertical guide lines from the active 2D scene",
			Category:    "View",
			Keywords:    []string{"guides", "rulers", "clear", "remove", "delete", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode2D && e.hasGuides2D() },
			Run: func() error {
				e.ClearGuides2D()
				return nil
			},
		},
		{
			ID:          CmdAlignLeft2D,
			Label:       "Align Left",
			Description: "Align the left edges of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "left", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+left",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignLeft) },
		},
		{
			ID:          CmdAlignCenterX2D,
			Label:       "Align Center Horizontal",
			Description: "Align the horizontal centers of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "center", "horizontal", "x", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+h",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignCenterX) },
		},
		{
			ID:          CmdAlignRight2D,
			Label:       "Align Right",
			Description: "Align the right edges of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "right", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+right",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignRight) },
		},
		{
			ID:          CmdAlignTop2D,
			Label:       "Align Top",
			Description: "Align the top edges of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "top", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+up",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignTop) },
		},
		{
			ID:          CmdAlignCenterY2D,
			Label:       "Align Center Vertical",
			Description: "Align the vertical centers of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "center", "vertical", "y", "middle", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+v",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignCenterY) },
		},
		{
			ID:          CmdAlignBottom2D,
			Label:       "Align Bottom",
			Description: "Align the bottom edges of selected 2D objects",
			Category:    "Edit",
			Keywords:    []string{"align", "bottom", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "alt+shift+down",
			Enabled:     e.canAlign2D,
			Run:         func() error { return e.AlignObjects2D(AlignBottom) },
		},
		{
			ID:          CmdDistributeHorizontal2D,
			Label:       "Distribute Horizontally",
			Description: "Distribute three or more selected 2D objects evenly horizontally",
			Category:    "Edit",
			Keywords:    []string{"distribute", "space", "horizontal", "even", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "ctrl+alt+h",
			Enabled:     e.canDistribute2D,
			Run:         func() error { return e.DistributeObjects2D(DistributeHorizontal) },
		},
		{
			ID:          CmdDistributeVertical2D,
			Label:       "Distribute Vertically",
			Description: "Distribute three or more selected 2D objects evenly vertically",
			Category:    "Edit",
			Keywords:    []string{"distribute", "space", "vertical", "even", "layout", "2d"},
			Scope:       ScopeViewport2D,
			Shortcut:    "ctrl+alt+v",
			Enabled:     e.canDistribute2D,
			Run:         func() error { return e.DistributeObjects2D(DistributeVertical) },
		},
		{
			ID:          CmdToggleSnapPixel,
			Label:       "Snap to Pixels",
			Description: "Toggle whole-point (pixel) snapping for object placement and drags",
			Category:    "View",
			Keywords:    []string{"snap", "pixel", "integer", "whole", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.SnapToPixel },
			Run: func() error {
				e.SetSnapToPixel(!e.SnapToPixel)
				return nil
			},
		},
		{
			ID:          CmdToggleSnapRotation,
			Label:       "Snap Rotation",
			Description: "Toggle rotation step snapping for 2D and 3D rotation drags",
			Category:    "View",
			Keywords:    []string{"snap", "rotation", "angle", "degrees", "2d", "3d"},
			Scope:       ScopeViewport,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.SnapRotation },
			Run: func() error {
				e.SetSnapRotation(!e.SnapRotation)
				return nil
			},
		},
		{
			ID:          CmdToggleSnapScale,
			Label:       "Snap Scale",
			Description: "Toggle scale step snapping for 2D and 3D scale drags",
			Category:    "View",
			Keywords:    []string{"snap", "scale", "resize", "step", "2d", "3d"},
			Scope:       ScopeViewport,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.SnapScale },
			Run: func() error {
				e.SetSnapScale(!e.SnapScale)
				return nil
			},
		},
		{
			ID:          CmdToggleSnapVertex,
			Label:       "Vertex Snap (3D)",
			Description: "Toggle 3D vertex and surface snapping (or hold V while dragging in 3D)",
			Category:    "View",
			Keywords:    []string{"snap", "vertex", "corner", "surface", "mesh", "3d"},
			Scope:       ScopeViewport3D,
			Shortcut:    "alt+v",
			Enabled:     func() bool { return notPlaying() && e.ViewMode == ViewMode3D },
			Checked:     func() bool { return e.SnapVertex },
			Run: func() error {
				e.SetSnapVertex(!e.SnapVertex)
				return nil
			},
		},
		{
			ID:          CmdSnapSettings,
			Label:       "Snap Settings",
			Description: "Open or close the Snap Settings popover (grid overlay, grid step, auto tile size, pixel, rotation, and scale snapping)",
			Category:    "View",
			Keywords:    []string{"snap", "grid", "settings", "popover", "auto", "step", "pixel", "rotation", "scale", "2d", "3d"},
			Scope:       ScopeViewport,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.SnapSettingsPopoverOpen() },
			Run: func() error {
				e.ToggleSnapSettingsPopover()
				return nil
			},
		},
		{
			ID:          CmdToggleAssetsMode,
			Label:       "Asset Drawer",
			Description: "Switch the left rail between Scene and Assets drawer mode",
			Category:    "View",
			Keywords:    []string{"assets", "drawer", "sprites", "audio", "fonts", "tiles", "unused", "missing"},
			Scope:       ScopeGlobal,
			Enabled:     inEditor,
			Checked:     func() bool { return e.LeftRailMode() == LeftRailAssets },
			Run: func() error {
				if e.LeftRailMode() == LeftRailAssets {
					e.SetLeftRailMode(LeftRailScene)
				} else {
					e.SetLeftRailMode(LeftRailAssets)
				}
				return nil
			},
		},
		{
			ID:          CmdView3DCamera,
			Label:       "3D View: Scene Camera",
			Description: "Look through the scene's active 3D camera",
			Category:    "View",
			Keywords:    []string{"camera", "scene", "look", "through", "3d", "preview"},
			Scope:       ScopeViewport3D,
			Shortcut:    "0",
			Enabled:     func() bool { return e.ViewMode == ViewMode3D && (e.LookThroughCamera3D() || e.HasSceneCamera3D()) },
			Checked:     func() bool { return e.LookThroughCamera3D() },
			Run: func() error {
				return e.SetLookThroughCamera3D(!e.LookThroughCamera3D())
			},
		},
		{
			ID:          CmdEnvironmentPanel,
			Label:       "Scene Environment",
			Description: "Toggle the Scene Environment settings panel (sky, ambient, fog, tonemapping)",
			Category:    "View",
			Keywords:    []string{"environment", "sky", "fog", "ibl", "tonemapping", "exposure", "lighting", "3d"},
			Enabled:     func() bool { return e.Doc != nil },
			Checked:     func() bool { return e.EnvironmentPanelOpen() },
			Run: func() error {
				e.SetEnvironmentPanelOpen(!e.EnvironmentPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdBakeExport3D,
			Label:       "3D Bake, Render & Export",
			Description: "Toggle the 3D Bake, Path-Trace Render & GLB Export panel (lightmaps, CSG bake, path tracer, glTF GLB)",
			Category:    "View",
			Keywords:    []string{"bake", "lightmap", "csg", "pathtrace", "render", "glb", "gltf", "export", "3d"},
			Enabled:     func() bool { return e.Doc != nil },
			Checked:     func() bool { return e.BakeExport3DOpen() },
			Run: func() error {
				e.SetBakeExport3DOpen(!e.BakeExport3DOpen())
				return nil
			},
		},
		{
			ID:          CmdToggleNavMesh2D,
			Label:       "Toggle 2D NavMesh Overlay",
			Description: "Show or hide the built 2D navigation mesh polygons, portals, and region outlines in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"nav", "navmesh", "navigation", "region", "overlay", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.ShowNavMesh2D },
			Run: func() error {
				e.SetShowNavMesh2D(!e.ShowNavMesh2D)
				return nil
			},
		},
		{
			ID:          CmdViewportOverlays,
			Label:       "Viewport Overlays",
			Description: "Open or close the 2D viewport Overlays popover (collision shapes, triggers, connections, patrol paths, navigation, camera bounds, labels)",
			Category:    "View",
			Keywords:    []string{"overlays", "collision", "triggers", "connections", "patrol", "navigation", "camera", "bounds", "labels", "2d"},
			Scope:       ScopeViewport2D,
			Enabled:     func() bool { return !e.Playing() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.OverlaysPopoverOpen() },
			Run: func() error {
				e.ToggleOverlaysPopover()
				return nil
			},
		},
		{
			ID:          CmdAddReflectionProbe,
			Label:       "Add Reflection Probe",
			Description: "Place a 3D reflection probe on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"reflection", "probe", "cubemap", "ibl", "3d", "bake"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run: func() error {
				_, err := e.AddReflectionProbe3D()
				return err
			},
		},
		{
			ID:          CmdAddLightProbeGrid,
			Label:       "Add Light Probe Grid",
			Description: "Place a 3D light probe grid on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"light", "probe", "grid", "irradiance", "sh", "gi", "3d", "bake"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run: func() error {
				_, err := e.AddLightProbeGrid3D()
				return err
			},
		},
		{
			ID:          CmdAddDirectionalLight,
			Label:       "Add Directional Light",
			Description: "Place a directional sun light on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"light", "directional", "sun", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddLight3D(sceneformat.LightDirectional); return err },
		},
		{
			ID:          CmdAddPointLight,
			Label:       "Add Point Light",
			Description: "Place a 3D point light on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"light", "point", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddLight3D(sceneformat.LightPoint); return err },
		},
		{
			ID:          CmdAddSpotLight,
			Label:       "Add Spot Light",
			Description: "Place a 3D spot light on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"light", "spot", "cone", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddLight3D(sceneformat.LightSpot); return err },
		},
		{
			ID:          CmdAddAreaLight,
			Label:       "Add Area Light",
			Description: "Place a 3D rectangular area light on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"light", "area", "rect", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddLight3D(sceneformat.LightArea); return err },
		},
		{
			ID:          CmdAddCamera3D,
			Label:       "Add 3D Camera",
			Description: "Place a 3D perspective camera on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"camera", "3d", "perspective", "lens"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddCamera3D(sceneformat.ProjectionPerspective); return err },
		},
		{
			ID:          CmdAddMeshBox,
			Label:       "Add 3D Box",
			Description: "Place a 3D box mesh on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"mesh", "box", "cube", "primitive", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddMesh3D(sceneformat.MeshBox); return err },
		},
		{
			ID:          CmdAddMeshSphere,
			Label:       "Add 3D Sphere",
			Description: "Place a 3D sphere mesh on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"mesh", "sphere", "primitive", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddMesh3D(sceneformat.MeshSphere); return err },
		},
		{
			ID:          CmdAddCSGBox,
			Label:       "Add CSG Box",
			Description: "Place a CSG box primitive on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"csg", "box", "solid", "boolean", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddCSG3D("box"); return err },
		},
		{
			ID:          CmdAddFogVolume,
			Label:       "Add Fog Volume",
			Description: "Place a local volumetric fog box on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"fog", "volume", "atmosphere", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddFogVolume3D(); return err },
		},
		{
			ID:          CmdAddSmokeDomain,
			Label:       "Add Smoke Domain",
			Description: "Place a 3D smoke/fire simulation domain on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"smoke", "fire", "fluid", "domain", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddSmokeDomain3D(); return err },
		},
		{
			ID:          CmdAddDecal,
			Label:       "Add 3D Decal",
			Description: "Place a projected 3D decal on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"decal", "projection", "texture", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddDecal3D(); return err },
		},
		{
			ID:          CmdAddLabel3D,
			Label:       "Add 3D Label",
			Description: "Place a world-space 3D text label on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"label", "text", "sdf", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddLabel3D(); return err },
		},
		{
			ID:          CmdAddPath3D,
			Label:       "Add 3D Path",
			Description: "Place a 3D spline path on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"path", "spline", "curve", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddPath3D(); return err },
		},
		{
			ID:          CmdAddSoundEmitter,
			Label:       "Add Sound Emitter",
			Description: "Place a spatial sound emitter on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"sound", "audio", "emitter", "sfx"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddSoundEmitter(); return err },
		},
		{
			ID:          CmdAddSoundZone,
			Label:       "Add Sound Zone",
			Description: "Place an audio bus zone volume on the active world layer",
			Category:    "Edit",
			Keywords:    []string{"sound", "audio", "zone", "reverb"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return notPlaying() && e.Doc != nil },
			Run:         func() error { _, err := e.AddSoundZone(); return err },
		},
		{
			ID:          CmdView3DIsometric,
			Label:       "3D View: Isometric",
			Description: "Orbit the 3D camera to a 3/4 isometric angle",
			Category:    "View",
			Keywords:    []string{"view", "isometric", "iso", "3d", "camera"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return e.ViewMode == ViewMode3D },
			Run:         func() error { e.SetView3D(View3DIsometric); return nil },
		},
		saveCameraBookmark3DCommand(e, 1),
		saveCameraBookmark3DCommand(e, 2),
		saveCameraBookmark3DCommand(e, 3),
		saveCameraBookmark3DCommand(e, 4),
		saveCameraBookmark3DCommand(e, 5),
		saveCameraBookmark3DCommand(e, 6),
		saveCameraBookmark3DCommand(e, 7),
		saveCameraBookmark3DCommand(e, 8),
		saveCameraBookmark3DCommand(e, 9),
		recallCameraBookmark3DCommand(e, 1),
		recallCameraBookmark3DCommand(e, 2),
		recallCameraBookmark3DCommand(e, 3),
		recallCameraBookmark3DCommand(e, 4),
		recallCameraBookmark3DCommand(e, 5),
		recallCameraBookmark3DCommand(e, 6),
		recallCameraBookmark3DCommand(e, 7),
		recallCameraBookmark3DCommand(e, 8),
		recallCameraBookmark3DCommand(e, 9),
		{
			ID:          CmdBakeProbes3D,
			Label:       "Bake Reflection & Light Probes",
			Description: "Bake all reflection probe cubemaps and light probe grids in the scene",
			Category:    "Project",
			Keywords:    []string{"bake", "reflection", "light", "probe", "cubemap", "sh", "hdr", "ibl", "3d"},
			Scope:       ScopeViewport3D,
			Enabled:     func() bool { return notPlaying() && e.HasProbes3D() },
			Run: func() error {
				_, err := e.BakeAllProbes3D()
				return err
			},
		},
		{
			ID:          CmdAskAgent,
			Label:       "Ask the Agent About Selection",
			Description: "Open the anchored in-place composer to ask the agent about the selection or open scene",
			Category:    "View",
			Keywords:    []string{"ask", "agent", "ai", "mcp", "selection", "composer", "in place"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+l",
			Enabled:     func() bool { return !e.askInPlaceBlocked() },
			Checked:     func() bool { return e.AskInPlaceOpen() },
			Run: func() error {
				return e.OpenAskInPlace()
			},
		},
		{
			ID:          CmdAgentTab,
			Label:       "Agent Panel",
			Description: "Switch the right panel to the Agent thread",
			Category:    "View",
			Keywords:    []string{"agent", "ai", "chat", "thread", "panel", "mcp"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+1",
			Enabled: func() bool {
				return inEditor() && !e.Playing() && !e.SettingsOpen() && !e.ConnectDialogOpen() && e.AgentMode() != AgentModeNone
			},
			Checked: func() bool { return e.RightRailTab() == RightTabAgent },
			Run: func() error {
				e.SetRightRailTab(RightTabAgent)
				e.revealPanelIfHiddenOrInactive(PanelInspector)
				return nil
			},
		},
		{
			ID:          CmdInspectorTab,
			Label:       "Inspector Panel",
			Description: "Switch the right panel to the Property Inspector",
			Category:    "View",
			Keywords:    []string{"inspector", "properties", "panel"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+2",
			Enabled: func() bool {
				return inEditor() && !e.Playing() && !e.SettingsOpen() && !e.ConnectDialogOpen()
			},
			Checked: func() bool { return e.RightRailTab() == RightTabInspector },
			Run: func() error {
				e.SetRightRailTab(RightTabInspector)
				e.revealPanelIfHiddenOrInactive(PanelInspector)
				return nil
			},
		},
		{
			ID:          CmdCommandPalette,
			Label:       "Command Palette",
			Description: "Search and run editor commands, plugin tools, panels, and project files",
			Category:    "View",
			Keywords:    []string{"commands", "search", "quick", "open", "palette"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+k",
			Run: func() error {
				e.ToggleCommandPalette()
				return nil
			},
		},
		{
			ID:          CmdResetLayout,
			Label:       "Reset Layout",
			Description: "Restore the default dock panel layout",
			Category:    "View",
			Keywords:    []string{"reset", "layout", "dock", "panels", "default", "restore"},
			Enabled:     inEditor,
			Run: func() error {
				e.ResetLayout()
				return nil
			},
		},
		{
			ID:          CmdShortcutsSheet,
			Label:       "Keyboard Shortcuts",
			Description: "Show the keyboard shortcuts reference sheet grouped by scope",
			Category:    "View",
			Keywords:    []string{"shortcuts", "keybindings", "keys", "cheatsheet", "help"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+/",
			Checked:     func() bool { return e.ShortcutsSheetOpen() },
			Run: func() error {
				e.ToggleShortcutsSheet()
				return nil
			},
		},
		{
			ID:          CmdToggleTasks,
			Label:       "Background Tasks",
			Description: "Toggle the Agent background task list panel",
			Category:    "View",
			Keywords:    []string{"agent", "tasks", "queue", "parallel", "background", "review"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+shift+t",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.TasksPanelOpen() },
			Run: func() error {
				e.ToggleTasksPanel()
				if e.TasksPanelOpen() {
					e.revealPanelIfHiddenOrInactive(PanelInspector)
				}
				return nil
			},
		},
		{
			ID:          CmdHistoryPanel,
			Label:       "History",
			Description: "Toggle the unified History timeline of your edits, agent turns, and saved points",
			Category:    "View",
			Keywords:    []string{"history", "timeline", "undo", "checkpoints", "restore", "preview", "agent"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+y",
			Enabled:     notPlaying,
			Checked:     func() bool { return e.HistoryPanelOpen() },
			Run: func() error {
				e.ToggleHistoryPanel()
				if e.HistoryPanelOpen() {
					e.revealPanelIfHiddenOrInactive(PanelInspector)
				}
				return nil
			},
		},
		{
			ID:                 CmdPlayStop,
			Label:              "Play / Stop",
			Description:        "Toggle play-in-editor simulation",
			Category:           "Project",
			Keywords:           []string{"play", "stop", "preview", "simulate"},
			Scope:              ScopePlay,
			Shortcut:           "mod+p",
			AlternateShortcuts: []string{"f5"},
			Enabled:            inEditor,
			Run:                func() error { return e.TogglePlay() },
		},
		{
			ID:          CmdPlayMark,
			Label:       "Mark Play Moment",
			Description: "Add a mark at the current Play frame with the rolling 60 s input replay attached",
			Category:    "Project",
			Keywords:    []string{"play", "mark", "flag", "replay", "moment"},
			Scope:       ScopePlay,
			Shortcut:    "alt+f",
			Enabled:     func() bool { return inEditor() && (e.Playing() || e.RemoteConnected()) },
			Run: func() error {
				_, err := e.AddPlayMark()
				return err
			},
		},
		{
			ID:          CmdAskFrozenFrame,
			Label:       "Something Looks Wrong",
			Description: "Pause Play mode and ask the agent about the frozen frame with replay and live state attached",
			Category:    "Project",
			Keywords:    []string{"play", "ask", "agent", "freeze", "frozen", "frame", "bug", "replay"},
			Scope:       ScopePlay,
			Shortcut:    "mod+l",
			Enabled:     func() bool { return inEditor() && (e.Playing() || e.RemoteConnected()) },
			Run:         func() error { return e.OpenAskFrozenFrame() },
		},
		{
			ID:          CmdRunGame,
			Label:       "Run Game",
			Description: "Launch the game using Editor.OnRunGame, go tool game dev, or play-in-editor",
			Category:    "Project",
			Keywords:    []string{"run", "launch", "start", "game"},
			Scope:       ScopePlay,
			Shortcut:    "mod+r",
			Enabled:     func() bool { return inEditor() && (e.OnRunGame != nil || e.GoToolchainOK()) },
			Run:         func() error { return e.runGameCommand() },
		},
		{
			ID:          CmdDebugGame,
			Label:       "Debug Game",
			Description: "Launch the game under the Delve debugger with go tool game dev -debug and surface the address an IDE attaches to",
			Category:    "Project",
			Keywords:    []string{"debug", "delve", "breakpoint", "attach", "run", "game"},
			Scope:       ScopePlay,
			Shortcut:    "mod+shift+d",
			Enabled:     func() bool { return hasProject() && !e.GameRunning() },
			Run:         func() error { return e.DebugGame() },
		},
		{
			ID:          CmdProjectSettings,
			Label:       "Project Settings",
			Description: "Toggle the Project Settings panel",
			Category:    "Project",
			Keywords:    []string{"settings", "game.yaml", "config", "panel"},
			Shortcut:    "mod+shift+,",
			Enabled:     hasProject,
			Checked:     func() bool { return e.ProjectSettingsOpen() },
			Run: func() error {
				e.SetProjectSettingsOpen(!e.ProjectSettingsOpen())
				return nil
			},
		},
		{
			ID:          CmdAudioMixer,
			Label:       "Audio Bus Mixer",
			Description: "Toggle the Audio Bus Mixer panel",
			Category:    "Project",
			Keywords:    []string{"audio", "sound", "mixer", "bus", "panel"},
			Enabled:     hasProject,
			Checked:     func() bool { return e.AudioMixerOpen() },
			Run: func() error {
				e.SetAudioMixerOpen(!e.AudioMixerOpen())
				return nil
			},
		},
		{
			ID:          CmdInputMap,
			Label:       "Input Map",
			Description: "Toggle the Input Map settings page",
			Category:    "Project",
			Keywords:    []string{"input", "controls", "keys", "gamepad", "bindings", "actions", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     hasProject,
			Checked:     func() bool { return e.InputMapOpen() },
			Run: func() error {
				e.SetInputMapOpen(!e.InputMapOpen())
				return nil
			},
		},
		{
			ID:          CmdOutputPanel,
			Label:       "Output",
			Description: "Toggle the Output log panel",
			Category:    "View",
			Keywords:    []string{"output", "log", "logs", "console", "panel"},
			Scope:       ScopeGlobal,
			Checked:     func() bool { return e.OutputPanelOpen() },
			Run: func() error {
				e.SetOutputPanelOpen(!e.OutputPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdProblemsPanel,
			Label:       "Agent Problem Panel",
			Description: "Toggle the right-rail Agent problem-fix panel",
			Category:    "View",
			Keywords:    []string{"problems", "errors", "warnings", "diagnostics", "agent", "fix", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     hasProject,
			Checked:     func() bool { return e.ProblemAgentPanelOpen() },
			Run: func() error {
				e.SetProblemAgentPanelOpen(!e.ProblemAgentPanelOpen())
				if e.ProblemAgentPanelOpen() {
					e.revealPanelIfHiddenOrInactive(PanelInspector)
				}
				return nil
			},
		},
		{
			ID:          CmdSearchPanel,
			Label:       "Project Search & References",
			Description: "Toggle the Project Search and References panel",
			Category:    "View",
			Keywords:    []string{"search", "find", "references", "grep", "project", "panel"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+shift+f",
			Enabled:     hasProject,
			Checked:     func() bool { return e.SearchOpen() },
			Run: func() error {
				e.SetSearchOpen(!e.SearchOpen())
				return nil
			},
		},
		{
			ID:          CmdDataTable,
			Label:       "Data Table",
			Description: "Open or toggle the Data Table editor panel",
			Category:    "Project",
			Keywords:    []string{"data", "table", "yaml", "spreadsheet", "rows", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.DataTable() != nil },
			Run: func() error {
				if e.DataTable() != nil {
					return e.CloseDataTable()
				}
				return e.OpenDataTableYAML("data/table.yaml", []byte("version: 1\nrows: []\n"))
			},
		},
		{
			ID:          CmdLibraryPanel,
			Label:       "Library",
			Description: "Toggle the Asset Pack Library panel",
			Category:    "View",
			Keywords:    []string{"library", "packs", "assets", "store", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return e.Library != nil },
			Checked:     func() bool { return e.LibraryPanelOpen() },
			Run: func() error {
				e.SetLibraryPanelOpen(!e.LibraryPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdAnimate,
			Label:       "Animate",
			Description: "Create or open an animation clip for the selected object",
			Category:    "Project",
			Keywords:    []string{"animate", "animation", "clip", "timeline", "keyframes"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return notPlaying() && e.SelectedID != "" && e.clip == nil },
			Run: func() error {
				return e.NewClip("", "New clip", time.Second)
			},
		},
		{
			ID:          CmdBuildAssets,
			Label:       "Build Assets",
			Description: "Run go tool game assets for the open project and reload changed atlases",
			Category:    "Project",
			Keywords:    []string{"build", "assets", "atlas", "textures", "sprites"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return hasProject() && notPlaying() && !e.AssetsBuilding() },
			Run:         func() error { return e.BuildAssets() },
		},
		{
			ID:          CmdStopGame,
			Label:       "Stop Game",
			Description: "Stop the running game process",
			Category:    "Project",
			Keywords:    []string{"stop", "kill", "game", "run"},
			Scope:       ScopePlay,
			Enabled:     func() bool { return e.GameRunning() },
			Run:         func() error { return e.StopGame() },
		},
		{
			ID:          CmdRunOpenScene,
			Label:       "Run From Open Scene",
			Description: "Toggle launching the game directly at the currently open scene",
			Category:    "Project",
			Keywords:    []string{"run", "current", "scene", "open"},
			Scope:       ScopePlay,
			Enabled:     func() bool { return hasProject() && !e.GameRunning() },
			Checked:     func() bool { return e.RunStartAtOpenScene() },
			Run: func() error {
				e.SetRunStartAtOpenScene(!e.RunStartAtOpenScene())
				return nil
			},
		},
		{
			ID:          CmdLayersPanel,
			Label:       "Layers Panel",
			Description: "Toggle the Layers panel for managing scene layers",
			Category:    "View",
			Keywords:    []string{"layers", "parallax", "order", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     inEditor,
			Checked:     func() bool { return e.LayersPanelOpen() },
			Run: func() error {
				e.SetLayersPanelOpen(!e.LayersPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdFileBrowser,
			Label:       "Project Files Browser",
			Description: "Toggle the full Project Files browser panel",
			Category:    "View",
			Keywords:    []string{"files", "browser", "project", "move", "rename", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     hasProject,
			Checked:     func() bool { return e.FileBrowserOpen() },
			Run: func() error {
				e.SetFileBrowserOpen(!e.FileBrowserOpen())
				return nil
			},
		},
		{
			ID:          CmdAssetBrowser,
			Label:       "Asset Browser",
			Description: "Toggle the Asset Browser panel",
			Category:    "View",
			Keywords:    []string{"assets", "sprites", "prefabs", "browser", "panel"},
			Scope:       ScopeGlobal,
			Enabled:     inEditor,
			Checked:     func() bool { return e.AssetBrowserOpen() },
			Run: func() error {
				e.SetAssetBrowserOpen(!e.AssetBrowserOpen())
				return nil
			},
		},
		{
			ID:          CmdTerrainEditor,
			Label:       "3D Terrain Editor",
			Description: "Toggle the 3D terrain sculpting and painting panel",
			Category:    "Project",
			Keywords:    []string{"terrain", "heightmap", "sculpt", "foliage", "3d", "panel"},
			Scope:       ScopeViewport3D,
			Enabled:     notPlaying,
			Checked:     func() bool { return e.TerrainOpen() },
			Run: func() error {
				if e.TerrainOpen() {
					e.CloseTerrain()
					return nil
				}
				if e.ViewMode != ViewMode3D {
					e.SetViewMode(ViewMode3D)
				}
				if e.autoOpenSceneTerrain() {
					return nil
				}
				return e.NewTerrain(NewTerrainOptions{})
			},
		},
		{
			ID:          CmdLocalization,
			Label:       "Localization Strings",
			Description: "Toggle the Localization string table panel",
			Category:    "Project",
			Keywords:    []string{"l10n", "strings", "translations", "locales", "panel"},
			Enabled:     notPlaying,
			Checked:     func() bool { return e.LocalizationOpen() },
			Run: func() error {
				if e.LocalizationOpen() {
					return e.CloseLocalizations()
				}
				return e.openDefaultLocalizations()
			},
		},
		{
			ID:          CmdParticleEditor,
			Label:       "Particle Emitter Editor",
			Description: "Toggle the Particle Emitter Editor panel with live preview",
			Category:    "Project",
			Keywords:    []string{"particles", "emitter", "vfx", "fx", "curves", "panel"},
			Enabled:     notPlaying,
			Checked:     func() bool { return e.ParticleEmitterOpen() },
			Run: func() error {
				if e.ParticleEmitterOpen() {
					return e.CloseParticleEmitter()
				}
				return e.NewParticleEmitter()
			},
		},
		{
			ID:          CmdHUDLayout,
			Label:       "HUD & Menu Layout",
			Description: "Toggle the multi-size, multi-language HUD and menu layout screen",
			Category:    "Project",
			Keywords:    []string{"hud", "menu", "ui", "screen", "layout", "safe area", "anchors", "locale", "overflow"},
			Shortcut:    "mod+shift+u",
			// HUD Layout is itself a full-window screen, so the toggle stays enabled while it is open to close it.
			Enabled: func() bool { return notPlaying() || (e.HUDLayoutOpen() && !e.Playing()) },
			Checked: func() bool { return e.HUDLayoutOpen() },
			Run: func() error {
				e.SetHUDLayoutOpen(!e.HUDLayoutOpen())
				return nil
			},
		},
		{
			ID:          CmdMaterialEditor,
			Label:       "Material Editor",
			Description: "Toggle the Material Editor panel with live 3D and 2D preview",
			Category:    "Project",
			Keywords:    []string{"material", "pbr", "roughness", "metallic", "color", "texture", "surface", "panel"},
			Enabled:     notPlaying,
			Checked:     func() bool { return e.MaterialOpen() },
			Run: func() error {
				if e.MaterialOpen() {
					return e.CloseMaterial()
				}
				if obj, _ := e.SelectedObject(); obj != nil && obj.Material != "" {
					return e.OpenMaterial(obj.Material)
				}
				return e.NewMaterial()
			},
		},
		{
			ID:          CmdExport,
			Label:       "Export & Release",
			Description: "Toggle the Export & Release Build panel",
			Category:    "Project",
			Keywords:    []string{"export", "release", "build", "package", "panel"},
			Shortcut:    "mod+shift+e",
			Enabled:     hasProject,
			Checked:     func() bool { return e.ExportPanelOpen() },
			Run: func() error {
				e.SetExportPanelOpen(!e.ExportPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdBuildRelease,
			Label:       "Build & Release Screen",
			Description: "Open the Build and Release screen with readiness, pre-build checks, and release size comparison",
			Category:    "Project",
			Keywords:    []string{"build", "release", "export", "readiness", "signing", "budgets", "presets", "publish"},
			Shortcut:    "mod+shift+r",
			Scope:       ScopeGlobal,
			Enabled: func() bool {
				return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.ReviewOpen() && !e.MergeConflictOpen() && !e.Playing() && (e.BuildReleaseScreenOpen() || e.Project != nil)
			},
			Checked: func() bool { return e.BuildReleaseScreenOpen() },
			Run: func() error {
				if e.BuildReleaseScreenOpen() {
					e.CloseBuildReleaseScreen()
					return nil
				}
				return e.OpenBuildReleaseScreen()
			},
		},
		{
			ID:          CmdProfiler,
			Label:       "Profiler",
			Description: "Toggle the Profiler panel for the running game",
			Category:    "Project",
			Keywords:    []string{"profiler", "perf", "performance", "fps", "frame", "zones", "trace", "memory", "gc", "panel"},
			Shortcut:    "mod+shift+m",
			Checked:     func() bool { return e.ProfilerOpen() },
			Run: func() error {
				e.SetProfilerOpen(!e.ProfilerOpen())
				return nil
			},
		},
		{
			ID:          CmdVisualLog,
			Label:       "Visual Log",
			Description: "Toggle the Visual Log panel for recorded per-step entity logs and debug shapes",
			Category:    "Project",
			Keywords:    []string{"visual", "vlog", "log", "debugger", "gameplay", "shapes", "timeline", "scrub", "panel"},
			Checked:     func() bool { return e.VisualLogOpen() },
			Run: func() error {
				e.SetVisualLogOpen(!e.VisualLogOpen())
				return nil
			},
		},
		{
			ID:          CmdCheckProblems,
			Label:       "Check Problems",
			Description: "Re-run asset and project validation checks",
			Category:    "Project",
			Keywords:    []string{"problems", "diagnostics", "validate", "lint"},
			Shortcut:    "mod+shift+b",
			Enabled:     hasProject,
			Run: func() error {
				e.CheckProblems()
				return nil
			},
		},
		{
			ID:          CmdFindUsages,
			Label:       "Find Usages",
			Description: "Find every usage of the selected prefab, scene, or file across scenes, variants, data tables, and Go code, and rename it safely in one review",
			Category:    "Project",
			Keywords:    []string{"usages", "references", "find", "rename", "refactor", "prefab", "scene"},
			Scope:       ScopeGlobal,
			Shortcut:    "shift+f12",
			Enabled: func() bool {
				if e.StartScreenOpen() || e.FirstRunFullScreenOpen() || e.MergeConflictOpen() || e.PlaytestReportOpen() || e.HUDLayoutOpen() || e.Playing() || e.Project == nil {
					return false
				}
				if e.UsagesScreenOpen() {
					return true
				}
				target, _ := e.findUsagesTarget()
				return target != ""
			},
			Checked: func() bool { return e.UsagesScreenOpen() },
			Run: func() error {
				return e.OpenUsagesScreen("")
			},
		},
		{
			ID:          CmdEditorSettings,
			Label:       "Editor Settings",
			Description: "Configure editor language, appearance, viewport, and keyboard shortcuts",
			Category:    "File",
			Keywords:    []string{"preferences", "settings", "language", "chinese", "english", "appearance", "theme", "dark", "light", "viewport", "snap", "grid", "shortcuts"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+,",
			Checked:     func() bool { return e.SettingsOpen() },
			Run: func() error {
				if e.SettingsOpen() {
					e.CloseSettings()
					return nil
				}
				e.OpenSettingsPage(e.SettingsPage())
				return nil
			},
		},
		{
			ID:          CmdShortcutsSettings,
			Label:       "Settings: Keyboard Shortcuts",
			Description: "Search, rebind, swap, and reset keyboard shortcuts per scope",
			Category:    "File",
			Keywords:    []string{"shortcuts", "keybindings", "rebind", "keys", "preferences", "settings"},
			Scope:       ScopeGlobal,
			Checked:     func() bool { return e.EditorSettingsOpen() && e.EditorSettingsTab() == EditorSettingsTabShortcuts },
			Run: func() error {
				e.OpenShortcutsSettings()
				return nil
			},
		},
		{
			ID:          CmdPermissionsSettings,
			Label:       "Permissions",
			Description: "Configure agent MCP permission profiles and first-match-wins rules",
			Category:    "Project",
			Keywords:    []string{"permissions", "rules", "profile", "cautious", "balanced", "autonomous", "mcp", "agent", "settings"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return !e.Playing() },
			Checked:     func() bool { return e.PermissionsSettingsOpen() },
			Run: func() error {
				if e.Playing() {
					return ErrPlaying
				}
				e.SetPermissionsSettingsOpen(!e.PermissionsSettingsOpen())
				return nil
			},
		},
		{
			ID:          CmdChanges,
			Label:       "Changes & Commit",
			Description: "Compare modified scenes, data, code, and assets against HEAD and commit with a drafted message",
			Category:    "Project",
			Keywords:    []string{"changes", "git", "diff", "commit", "push", "pull", "branch", "pr"},
			Scope:       ScopeGlobal,
			Enabled: func() bool {
				return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.MergeConflictOpen() && !e.Playing() && (e.ChangesOpen() || e.Project != nil || e.FilePath != "")
			},
			Checked: func() bool { return e.ChangesOpen() },
			Run: func() error {
				if e.ChangesOpen() {
					e.CloseChangesPanel()
					return nil
				}
				return e.OpenChangesPanel()
			},
		},
		{
			ID:          CmdConnectAgent,
			Label:       "Connect an Agent",
			Description: "Connect Claude Code, Codex, or another MCP client to this project",
			Category:    "Project",
			Keywords:    []string{"agent", "mcp", "claude", "codex", "connect", "install"},
			Scope:       ScopeGlobal,
			Checked:     func() bool { return e.ConnectDialogOpen() },
			Run: func() error {
				if e.ConnectDialogOpen() {
					e.CloseConnectDialog()
					return nil
				}
				e.OpenConnectDialog()
				return nil
			},
		},
		{
			ID:          CmdReviewCode,
			Label:       "Review Agent Go Changes",
			Description: "Open the file-by-file Go code review with nsgo check and nsgo test",
			Category:    "Project",
			Keywords:    []string{"review", "go", "code", "diff", "check", "test", "confirm", "agent"},
			Scope:       ScopeGlobal,
			Enabled: func() bool {
				return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.MergeConflictOpen() && !e.Playing() && e.HasPendingCodeReview()
			},
			Checked: func() bool { return e.CodeReviewOpen() },
			Run: func() error {
				if e.CodeReviewOpen() {
					e.CloseCodeReview()
					return nil
				}
				e.OpenCodeReview("")
				return nil
			},
		},
		{
			ID:          CmdAgentPanel,
			Label:       "Agent Panel",
			Description: "Toggle the right sidebar between the Agent panel and the Inspector",
			Category:    "View",
			Keywords:    []string{"agent", "chat", "composer", "mcp", "inspector"},
			Scope:       ScopeGlobal,
			Enabled: func() bool {
				return !e.fullWindowScreenOpen() && !e.SettingsOpen() && e.AgentMode() != AgentModeNone
			},
			Checked: func() bool { return e.AgentPanelOpen() },
			Run: func() error {
				e.SetAgentPanelOpen(!e.AgentPanelOpen())
				return nil
			},
		},
		{
			ID:          CmdAttachReferenceImage,
			Label:       "Attach Reference Image",
			Description: "Attach a PNG, JPEG, or WebP reference image to the next agent request",
			Category:    "Project",
			Keywords:    []string{"agent", "image", "reference", "attach", "brief", "pin"},
			Scope:       ScopeGlobal,
			Enabled: func() bool {
				return !e.Playing() && e.AgentMode() != AgentModeNone
			},
			Run: func() error {
				e.SetAgentPanelOpen(true)
				e.PickAndAttachAgentReferenceImages()
				return nil
			},
		},
		{
			ID:          CmdMergeConflicts,
			Label:       "Resolve Scene Merge Conflicts",
			Description: "Open the object-by-object scene conflict resolver for an active Git merge, rebase, cherry-pick, revert, or stash conflict",
			Category:    "Project",
			Keywords:    []string{"merge", "rebase", "cherry-pick", "revert", "stash", "conflict", "git", "resolve", "scene", "agent"},
			Enabled:     func() bool { return !e.Playing() && (e.MergeConflictOpen() || e.Project != nil || e.FilePath != "") },
			Checked:     func() bool { return e.MergeConflictOpen() },
			Run: func() error {
				if e.MergeConflictOpen() {
					e.CloseMergeConflict()
					return nil
				}
				return e.OpenMergeConflict("")
			},
		},
		{
			ID:          CmdPlaytestReport,
			Label:       "Playtest Report",
			Description: "Open the Playtest Report screen with goals met or missed, charts, and the agent's read",
			Category:    "Project",
			Keywords:    []string{"playtest", "report", "bot", "goals", "metrics", "chart", "heatmap", "replay"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+shift+y",
			Enabled: func() bool {
				return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.ReviewOpen() && !e.MergeConflictOpen() && !e.Playing()
			},
			Checked: func() bool { return e.PlaytestReportOpen() },
			Run: func() error {
				e.SetPlaytestReportOpen(!e.PlaytestReportOpen())
				return nil
			},
		},
		{
			ID:          CmdGeneratedAssets,
			Label:       "Generated Assets",
			Description: "Generate image and sound candidates via MCP generator servers, inspect style and licenses, and pick a candidate",
			Category:    "Project",
			Keywords:    []string{"generate", "assets", "mcp", "candidates", "license", "source", "brief", "sprite", "sound"},
			Enabled: func() bool {
				return !e.StartScreenOpen() && !e.FirstRunFullScreenOpen() && !e.ReviewOpen() && !e.MergeConflictOpen() && !e.Playing()
			},
			Checked: func() bool { return e.AssetGeneratorOpen() },
			Run: func() error {
				e.SetAssetGeneratorOpen(!e.AssetGeneratorOpen())
				return nil
			},
		},
		{
			ID:          CmdCheckForUpdates,
			Label:       "Check for Updates",
			Description: "Check for a newer version of the editor and install it",
			Category:    "Help",
			Keywords:    []string{"help", "update", "upgrade", "version", "release", "install"},
			Scope:       ScopeGlobal,
			Enabled:     func() bool { return e.scope != nil },
			Run: func() error {
				// updater shows what it finds in an alert of its own, or the store's update flow, so there is nothing to report here.
				updater.Check(e.scope)
				return nil
			},
		},
		{
			ID:          CmdReplayTips,
			Label:       "Replay tips",
			Description: "Reset dismissed first-run review tips so they show again",
			Category:    "Help",
			Keywords:    []string{"help", "tips", "replay", "onboarding", "first run", "review"},
			Scope:       ScopeGlobal,
			Run: func() error {
				return e.ReplayTips()
			},
		},
		{
			ID:          CmdExportDiagnostics,
			Label:       "Export Diagnostics",
			Description: "Save the editor's redacted diagnostics logs and a manifest as a zip",
			Category:    "Help",
			Keywords:    []string{"help", "diagnostics", "logs", "zip", "bug", "report"},
			Scope:       ScopeGlobal,
			Run:         e.ExportDiagnostics,
		},
		{
			ID:          CmdReviewNext,
			Label:       "Review: Next Change",
			Description: "Move to the next change in the open agent review and frame it",
			Category:    "Review",
			Keywords:    []string{"review", "next", "change", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "j",
			Enabled:     func() bool { return e.ReviewOpen() && !e.reviewModalBlocking() },
			Run: func() error {
				e.StepReviewChange(+1)
				return nil
			},
		},
		{
			ID:          CmdReviewPrev,
			Label:       "Review: Previous Change",
			Description: "Move to the previous change in the open agent review and frame it",
			Category:    "Review",
			Keywords:    []string{"review", "previous", "prev", "change", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "k",
			Enabled:     func() bool { return e.ReviewOpen() && !e.reviewModalBlocking() },
			Run: func() error {
				e.StepReviewChange(-1)
				return nil
			},
		},
		{
			ID:          CmdReviewNote,
			Label:       "Review: Note for the Agent",
			Description: "Open the inline note composer on the focused change in Review",
			Category:    "Review",
			Keywords:    []string{"review", "note", "comment", "redo", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "c",
			Enabled: func() bool {
				return e.ReviewOpen() && !e.reviewModalBlocking() && !e.ReviewViewingReadOnlyRound() && e.review.focusedID != ""
			},
			Run: func() error {
				return e.OpenFocusedReviewNoteComposer()
			},
		},
		{
			ID:          CmdReviewToggleRevert,
			Label:       "Review: Revert or Restore",
			Description: "Revert or restore the focused change or file group in Review",
			Category:    "Review",
			Keywords:    []string{"review", "revert", "restore", "toggle", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "x",
			Enabled: func() bool {
				return e.ReviewOpen() && !e.reviewModalBlocking() && !e.ReviewViewingReadOnlyRound()
			},
			Run: func() error {
				e.ToggleFocusedReviewRevert()
				return nil
			},
		},
		{
			ID:          CmdReviewPeekBefore,
			Label:       "Review: Peek Before Request",
			Description: "Hold B to peek at the scene as it was before the agent request",
			Category:    "Review",
			Keywords:    []string{"review", "before", "peek", "compare", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "b",
			Enabled:     func() bool { return e.ReviewOpen() && !e.reviewModalBlocking() },
			Run: func() error {
				// Holding B is driven live by core.KeyHeld in ReviewScreenView; invoking the command directly toggles peek.
				e.ToggleReviewPeekBefore()
				return nil
			},
		},
		{
			ID:          CmdReviewKeep,
			Label:       "Review: Keep Changes",
			Description: "Keep all non-reverted changes in the open review as one undo step",
			Category:    "Review",
			Keywords:    []string{"review", "keep", "apply", "accept", "agent"},
			Scope:       ScopeReview,
			Shortcut:    "mod+enter",
			Enabled:     func() bool { return e.reviewKeepShortcutAllowed() },
			Run: func() error {
				if err := e.KeepTurnReview(); err != nil && !errors.Is(err, ErrReviewBlocked) {
					return err
				}
				return nil
			},
		},
		{
			ID:                 CmdReviewRevertAll,
			Label:              "Review: Revert All",
			Description:        "Open confirmation to revert all changes in the open review",
			Category:           "Review",
			Keywords:           []string{"review", "revert", "discard", "all", "agent"},
			Scope:              ScopeReview,
			Shortcut:           "mod+backspace",
			AlternateShortcuts: []string{"mod+delete"},
			Enabled:            func() bool { return e.ReviewOpen() && !e.reviewModalBlocking() },
			Run: func() error {
				e.OpenReviewRevertAllDialog()
				return nil
			},
		},
		{
			ID:          CmdSketchToggle,
			Label:       "Sketch on Viewport",
			Description: "Toggle the session-only viewport sketch layer for the agent",
			Category:    "Tools",
			Keywords:    []string{"sketch", "draw", "annotate", "agent", "viewport", "marks"},
			Scope:       ScopeViewport2D,
			Shortcut:    "d",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D },
			Checked:     func() bool { return e.SketchActive() },
			Run: func() error {
				e.ToggleSketch()
				if e.SketchPanelOpen() {
					e.revealPanelIfHiddenOrInactive(PanelInspector)
				}
				return nil
			},
		},
		{
			ID:          CmdSketchToolPen,
			Label:       "Sketch Tool: Pen",
			Description: "Draw a freehand polyline mark on the viewport sketch layer",
			Category:    "Tools",
			Keywords:    []string{"sketch", "pen", "freehand", "line", "polyline"},
			Scope:       ScopeSketch,
			Shortcut:    "p",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Checked:     func() bool { return e.SketchActive() && e.SketchTool() == SketchToolPen },
			Run: func() error {
				e.SetSketchTool(SketchToolPen)
				return nil
			},
		},
		{
			ID:          CmdSketchToolArrow,
			Label:       "Sketch Tool: Arrow",
			Description: "Draw a directed arrow mark on the viewport sketch layer",
			Category:    "Tools",
			Keywords:    []string{"sketch", "arrow", "pointer", "direction"},
			Scope:       ScopeSketch,
			Shortcut:    "a",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Checked:     func() bool { return e.SketchActive() && e.SketchTool() == SketchToolArrow },
			Run: func() error {
				e.SetSketchTool(SketchToolArrow)
				return nil
			},
		},
		{
			ID:          CmdSketchToolBox,
			Label:       "Sketch Tool: Box",
			Description: "Draw a rectangular area mark on the viewport sketch layer",
			Category:    "Tools",
			Keywords:    []string{"sketch", "box", "rect", "rectangle", "area"},
			Scope:       ScopeSketch,
			Shortcut:    "b",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Checked:     func() bool { return e.SketchActive() && e.SketchTool() == SketchToolBox },
			Run: func() error {
				e.SetSketchTool(SketchToolBox)
				return nil
			},
		},
		{
			ID:          CmdSketchToolText,
			Label:       "Sketch Tool: Text",
			Description: "Place a labelled text mark on the viewport sketch layer",
			Category:    "Tools",
			Keywords:    []string{"sketch", "text", "label", "note", "callout"},
			Scope:       ScopeSketch,
			Shortcut:    "t",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Checked:     func() bool { return e.SketchActive() && e.SketchTool() == SketchToolText },
			Run: func() error {
				e.SetSketchTool(SketchToolText)
				return nil
			},
		},
		{
			ID:          CmdSketchAddMarkAtCursor,
			Label:       "Sketch: Add Mark at Cursor",
			Description: "Place a numbered sketch mark at the current cursor or viewport center",
			Category:    "Tools",
			Keywords:    []string{"sketch", "add", "insert", "mark", "keyboard"},
			Scope:       ScopeSketch,
			Shortcut:    "i",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Run: func() error {
				e.AddSketchMarkAtCursor("")
				return nil
			},
		},
		{
			ID:          CmdSketchUndoMark,
			Label:       "Sketch: Undo Last Mark",
			Description: "Undo the most recent change to the viewport sketch layer",
			Category:    "Edit",
			Keywords:    []string{"sketch", "undo", "mark", "remove"},
			Scope:       ScopeSketch,
			Shortcut:    "mod+z",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() && e.CanUndoSketchMark()
			},
			Run: func() error {
				e.UndoLastSketchMark()
				return nil
			},
		},
		{
			ID:          CmdSketchToggleMarks,
			Label:       "Sketch: Hide / Show Marks",
			Description: "Temporarily hide or show sketch marks on the viewport without clearing them",
			Category:    "View",
			Keywords:    []string{"sketch", "hide", "show", "visibility", "marks"},
			Scope:       ScopeSketch,
			Shortcut:    "h",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && (e.SketchActive() || e.SketchMarkCount() > 0)
			},
			Checked: func() bool { return e.SketchMarksHidden() },
			Run: func() error {
				e.ToggleSketchMarksHidden()
				return nil
			},
		},
		{
			ID:          CmdSketchClear,
			Label:       "Sketch: Clear Marks",
			Description: "Clear all sketch marks from the viewport sketch layer",
			Category:    "Edit",
			Keywords:    []string{"sketch", "clear", "delete", "marks"},
			Scope:       ScopeSketch,
			Shortcut:    "mod+shift+backspace",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchMarkCount() > 0 },
			Run: func() error {
				e.ClearSketch()
				return nil
			},
		},
		{
			ID:          CmdSketchDone,
			Label:       "Sketch: Finish Sketch Mode",
			Description: "Leave sketch drawing mode while keeping drawn marks until sent or cleared",
			Category:    "Tools",
			Keywords:    []string{"sketch", "done", "finish", "exit"},
			Scope:       ScopeSketch,
			Shortcut:    "shift+d",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchActive() },
			Run: func() error {
				e.FinishSketch()
				return nil
			},
		},
		{
			ID:          CmdSketchSend,
			Label:       "Sketch: Send to Agent",
			Description: "Send the viewport sketch marks in scene coordinates and rendered PNG to the agent",
			Category:    "Tools",
			Keywords:    []string{"sketch", "send", "agent", "request", "prompt"},
			Scope:       ScopeSketch,
			Shortcut:    "mod+enter",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchAttached() && e.SketchMarkCount() > 0 && !e.SketchHoldActive()
			},
			Run: func() error {
				_, err := e.SendSketch(e.SketchPromptDraft())
				return err
			},
		},
		{
			ID:          CmdSketchApproveReading,
			Label:       "Sketch: Go Ahead",
			Description: "Approve the agent's sketch reading and release the scene_edit confirmation hold",
			Category:    "Tools",
			Keywords:    []string{"sketch", "approve", "go ahead", "confirm", "agent", "reading"},
			Scope:       ScopeViewport2D,
			Shortcut:    "mod+enter",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchHoldActive() && e.SketchReading() != nil
			},
			Run: func() error { return e.ApproveSketchReading() },
		},
		{
			ID:          CmdSketchCorrectMark,
			Label:       "Sketch: Correct a Mark",
			Description: "Reopen sketch mode with the targeted mark selected to correct it",
			Category:    "Tools",
			Keywords:    []string{"sketch", "correct", "mark", "edit", "reading"},
			Scope:       ScopeViewport2D,
			Shortcut:    "shift+m",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchReading() != nil && e.SketchMarkCount() > 0
			},
			Run: func() error {
				target := e.SelectedSketchMark()
				if target <= 0 {
					target = 1
				}
				return e.CorrectSketchMark(target)
			},
		},
		{
			ID:          CmdSketchToggleReviewOverlay,
			Label:       "Review: Toggle Sketch Overlay",
			Description: "Lay the sent sketch faintly over the reviewed result in the 2D viewport",
			Category:    "View",
			Keywords:    []string{"sketch", "review", "overlay", "compare", "toggle"},
			Scope:       ScopeViewport2D,
			Shortcut:    "o",
			Enabled: func() bool {
				return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && (e.SketchReviewOpen() || e.TileReviewOpen()) && e.SketchMarkCount() > 0
			},
			Checked: func() bool { return e.SketchReviewOverlayVisible() },
			Run: func() error {
				e.ToggleSketchReviewOverlay()
				return nil
			},
		},
		{
			ID:          CmdSketchKeepReview,
			Label:       "Review: Keep Changes and Clear Sketch",
			Description: "Keep the agent's post-sketch scene edits and clear the viewport sketch layer",
			Category:    "Edit",
			Keywords:    []string{"sketch", "review", "keep", "accept", "clear"},
			Scope:       ScopeViewport2D,
			Shortcut:    "mod+shift+enter",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchReviewOpen() },
			Run:         func() error { return e.KeepSketchReview() },
		},
		{
			ID:          CmdSketchRevertReview,
			Label:       "Review: Revert Changes and Keep Sketch",
			Description: "Revert the agent's post-sketch scene edits while keeping the sketch marks to send again",
			Category:    "Edit",
			Keywords:    []string{"sketch", "review", "revert", "undo", "keep marks"},
			Scope:       ScopeViewport2D,
			Shortcut:    "mod+backspace",
			Enabled:     func() bool { return !e.sketchBlockedByScreen() && e.ViewMode == ViewMode2D && e.SketchReviewOpen() },
			Run:         func() error { return e.RevertSketchReview() },
		},
		{
			ID:          CmdKeepAgentTurn,
			Label:       "Keep Agent Turn",
			Description: "Keep the remaining changes in the open agent turn as one undo step",
			Category:    "Edit",
			Keywords:    []string{"agent", "turn", "keep", "accept", "review"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+enter",
			Enabled: func() bool {
				if !notPlaying() || e.PermissionsDraftOpen() || e.AgentReviewOpen() ||
					e.SettingsOpen() || e.ConnectDialogOpen() || e.PendingTurnPromptOpen() ||
					e.SketchActive() || e.SketchHoldActive() || e.SketchReviewOpen() || e.agentTurn == nil {
					return false
				}
				return e.agentTurn.status == AgentTurnPending || e.agentTurn.status == AgentTurnStopped
			},
			Run: func() error { return e.KeepAgentTurn() },
		},
		{
			ID:          CmdRevertAgentTurn,
			Label:       "Revert Agent Turn",
			Description: "Revert all files touched by the open agent turn to their pre-request state",
			Category:    "Edit",
			Keywords:    []string{"agent", "turn", "revert", "discard", "review"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+backspace",
			Enabled: func() bool {
				if !notPlaying() || e.PermissionsDraftOpen() || e.AgentReviewOpen() ||
					e.SettingsOpen() || e.ConnectDialogOpen() || e.PendingTurnPromptOpen() ||
					e.SketchActive() || e.SketchHoldActive() || e.SketchReviewOpen() || e.agentTurn == nil {
					return false
				}
				return e.agentTurn.status == AgentTurnPending || e.agentTurn.status == AgentTurnStopped
			},
			Run: func() error { return e.RevertAgentTurn() },
		},
		{
			ID:          CmdStopAgentTurn,
			Label:       "Stop Agent",
			Description: "Stop the active agent turn; changes made so far stay pending for review",
			Category:    "Project",
			Keywords:    []string{"agent", "turn", "stop", "cancel"},
			Scope:       ScopeGlobal,
			Shortcut:    "mod+.",
			Enabled:     func() bool { return e.AgentTurnWorking() },
			Run:         func() error { return e.StopAgentTurn() },
		},
	}
}

// registeredShortcutOwners returns a map from platform-resolved shortcut key to the command ID
// that owns it across all built-in, custom, and registered plugin commands.
func (e *Editor) registeredShortcutOwners() map[string]string {
	e.initBuiltinCommands()
	owners := make(map[string]string, len(e.commands)*2)
	add := func(id string, shortcuts ...string) {
		for _, sc := range shortcuts {
			for _, ck := range shortcutCollisionKeys(sc) {
				owners[ck] = id
			}
		}
	}
	for _, c := range e.commands {
		add(c.ID, shortcutsForCommand(c)...)
	}
	for _, p := range e.plugins {
		for _, pc := range p.Commands {
			if pc.Shortcut != "" {
				add(pluginCommandID(p.Name, pc.ID), pc.Shortcut)
			}
		}
	}
	return owners
}

// registeredShortcutOwnersInScope returns a map from platform-resolved shortcut key to the command ID
// that owns it within scope across all built-in, custom, and registered plugin commands.
func (e *Editor) registeredShortcutOwnersInScope(scope string) map[string]string {
	e.initBuiltinCommands()
	wantScope := normalizeCommandScope(scope)
	owners := make(map[string]string, len(e.commands))
	add := func(id string, shortcuts ...string) {
		for _, sc := range shortcuts {
			for _, ck := range shortcutCollisionKeys(sc) {
				owners[ck] = id
			}
		}
	}
	for _, c := range e.commands {
		if normalizeCommandScope(c.Scope) != wantScope {
			continue
		}
		add(c.ID, shortcutsForCommand(c)...)
	}
	for _, p := range e.plugins {
		for _, pc := range p.Commands {
			if pc.Shortcut != "" && normalizeCommandScope(pc.Scope) == wantScope {
				add(pluginCommandID(p.Name, pc.ID), pc.Shortcut)
			}
		}
	}
	return owners
}

func (e *Editor) hasRegisteredCommandID(id string) bool {
	e.initBuiltinCommands()
	for _, c := range e.commands {
		if c.ID == id {
			return true
		}
	}
	for _, p := range e.plugins {
		for _, pc := range p.Commands {
			if pluginCommandID(p.Name, pc.ID) == id {
				return true
			}
		}
	}
	return false
}

// RegisterCommand adds a custom command to the editor's unified command registry.
// It refuses an empty or invalid ID, missing Label or Run, a duplicate ID, an invalid
// shortcut, or any shortcut that clashes with an existing built-in, custom, or plugin shortcut.
func (e *Editor) RegisterCommand(cmd EditorCommand) error {
	e.initBuiltinCommands()
	if err := validateCommandID(cmd.ID); err != nil {
		return err
	}
	if strings.TrimSpace(cmd.Label) == "" {
		return fmt.Errorf("editor: command %q has no label", cmd.ID)
	}
	if cmd.Run == nil {
		return fmt.Errorf("editor: command %q has no Run function", cmd.ID)
	}
	if e.hasRegisteredCommandID(cmd.ID) {
		return fmt.Errorf("editor: command %q is already registered", cmd.ID)
	}

	normPrimary, err := NormalizeShortcut(cmd.Shortcut)
	if err != nil {
		return fmt.Errorf("editor: command %q: %w", cmd.ID, err)
	}
	cmd.Shortcut = normPrimary

	var normAlts []string
	for _, alt := range cmd.AlternateShortcuts {
		n, err := NormalizeShortcut(alt)
		if err != nil {
			return fmt.Errorf("editor: command %q: %w", cmd.ID, err)
		}
		if n != "" {
			normAlts = append(normAlts, n)
		}
	}
	cmd.AlternateShortcuts = normAlts

	explicitScope := strings.TrimSpace(cmd.Scope) != ""
	cmd.Scope = normalizeCommandScope(cmd.Scope)
	owners := e.registeredShortcutOwners()
	if explicitScope {
		owners = e.registeredShortcutOwnersInScope(cmd.Scope)
	}
	local := make(map[string]bool)
	for _, sc := range shortcutsForCommand(cmd) {
		for _, ck := range shortcutCollisionKeys(sc) {
			if existing, clash := owners[ck]; clash {
				return fmt.Errorf("editor: command %q shortcut %q clashes with command %q", cmd.ID, sc, existing)
			}
			if local[ck] {
				return fmt.Errorf("editor: command %q repeats shortcut %q", cmd.ID, sc)
			}
			local[ck] = true
		}
	}

	cmd.Keywords = slices.Clone(cmd.Keywords)
	e.commands = append(e.commands, cmd)
	e.notify()
	return nil
}

func pluginCommandID(pluginName, cmdID string) string {
	return "plugin." + pluginName + "." + cmdID
}

// builtinCommandKeys maps built-in command IDs to their localization keys for label, description and category.
var builtinCommandKeys = map[string][3]string{
	CmdNewProject:                {"cmd.newProject.label", "cmd.newProject.desc", "cmd.category.file"},
	CmdNewRig:                    {"cmd.newRig.label", "cmd.newRig.desc", "cmd.category.file"},
	CmdNewGridMap:                {"cmd.newGridMap.label", "cmd.newGridMap.desc", "cmd.category.file"},
	CmdNewTileset:                {"cmd.newTileset.label", "cmd.newTileset.desc", "cmd.category.file"},
	CmdOpenProject:               {"cmd.openProject.label", "cmd.openProject.desc", "cmd.category.file"},
	CmdStartScreen:               {"cmd.startScreen.label", "cmd.startScreen.desc", "cmd.category.file"},
	CmdSave:                      {"cmd.save.label", "cmd.save.desc", "cmd.category.file"},
	CmdCloseTab:                  {"cmd.closeTab.label", "cmd.closeTab.desc", "cmd.category.file"},
	CmdUndo:                      {"cmd.undo.label", "cmd.undo.desc", "cmd.category.edit"},
	CmdRedo:                      {"cmd.redo.label", "cmd.redo.desc", "cmd.category.edit"},
	CmdCopy:                      {"cmd.copy.label", "cmd.copy.desc", "cmd.category.edit"},
	CmdCut:                       {"cmd.cut.label", "cmd.cut.desc", "cmd.category.edit"},
	CmdPaste:                     {"cmd.paste.label", "cmd.paste.desc", "cmd.category.edit"},
	CmdPasteInto:                 {"cmd.pasteInto.label", "cmd.pasteInto.desc", "cmd.category.edit"},
	CmdDelete:                    {"cmd.delete.label", "cmd.delete.desc", "cmd.category.edit"},
	CmdDuplicate:                 {"cmd.duplicate.label", "cmd.duplicate.desc", "cmd.category.edit"},
	CmdGroup:                     {"cmd.group.label", "cmd.group.desc", "cmd.category.edit"},
	CmdUngroup:                   {"cmd.ungroup.label", "cmd.ungroup.desc", "cmd.category.edit"},
	CmdToolSelect:                {"cmd.toolSelect.label", "cmd.toolSelect.desc", "cmd.category.tools"},
	CmdToolMove:                  {"cmd.toolMove.label", "cmd.toolMove.desc", "cmd.category.tools"},
	CmdToolRotate:                {"cmd.toolRotate.label", "cmd.toolRotate.desc", "cmd.category.tools"},
	CmdToolScale:                 {"cmd.toolScale.label", "cmd.toolScale.desc", "cmd.category.tools"},
	CmdToolPan:                   {"cmd.toolPan.label", "cmd.toolPan.desc", "cmd.category.tools"},
	CmdToolPlace:                 {"cmd.toolPlace.label", "cmd.toolPlace.desc", "cmd.category.tools"},
	CmdToolPaintTile:             {"cmd.toolPaintTile.label", "cmd.toolPaintTile.desc", "cmd.category.tools"},
	CmdToolEraseTile:             {"cmd.toolEraseTile.label", "cmd.toolEraseTile.desc", "cmd.category.tools"},
	CmdToolFillTile:              {"cmd.toolFillTile.label", "cmd.toolFillTile.desc", "cmd.category.tools"},
	CmdToolPickTile:              {"cmd.toolPickTile.label", "cmd.toolPickTile.desc", "cmd.category.tools"},
	CmdToolTerrain:               {"cmd.toolTerrain.label", "cmd.toolTerrain.desc", "cmd.category.tools"},
	CmdToolRectTile:              {"cmd.toolRectTile.label", "cmd.toolRectTile.desc", "cmd.category.tools"},
	CmdToolLineTile:              {"cmd.toolLineTile.label", "cmd.toolLineTile.desc", "cmd.category.tools"},
	CmdToolStampTile:             {"cmd.toolStampTile.label", "cmd.toolStampTile.desc", "cmd.category.tools"},
	CmdToolRandomTile:            {"cmd.toolRandomTile.label", "cmd.toolRandomTile.desc", "cmd.category.tools"},
	CmdToolNavTestPath:           {"cmd.toolNavTestPath.label", "cmd.toolNavTestPath.desc", "cmd.category.tools"},
	CmdTogglePivotMode2D:         {"cmd.togglePivotMode2d.label", "cmd.togglePivotMode2d.desc", "cmd.category.tools"},
	CmdTogglePath2DClosed:        {"cmd.togglePath2dClosed.label", "cmd.togglePath2dClosed.desc", "cmd.category.edit"},
	CmdDeleteBezierPoint:         {"cmd.deleteBezierPoint.label", "cmd.deleteBezierPoint.desc", "cmd.category.edit"},
	CmdTogglePath3DClosed:        {"cmd.togglePath3dClosed.label", "cmd.togglePath3dClosed.desc", "cmd.category.edit"},
	CmdDeletePath3DPoint:         {"cmd.deletePath3dPoint.label", "cmd.deletePath3dPoint.desc", "cmd.category.edit"},
	CmdGridMapPaint:              {"cmd.gridMapPaint.label", "cmd.gridMapPaint.desc", "cmd.category.tools"},
	CmdGridMapErase:              {"cmd.gridMapErase.label", "cmd.gridMapErase.desc", "cmd.category.tools"},
	CmdGridMapPick:               {"cmd.gridMapPick.label", "cmd.gridMapPick.desc", "cmd.category.tools"},
	CmdGridMapBoxFill:            {"cmd.gridMapBoxFill.label", "cmd.gridMapBoxFill.desc", "cmd.category.tools"},
	CmdTogglePlaceSnap3D:         {"cmd.placeSnap3d.label", "cmd.placeSnap3d.desc", "cmd.category.tools"},
	CmdTogglePlaceAlign3D:        {"cmd.placeAlign3d.label", "cmd.placeAlign3d.desc", "cmd.category.tools"},
	CmdGizmoTranslate:            {"cmd.gizmoTranslate.label", "cmd.gizmoTranslate.desc", "cmd.category.gizmo3d"},
	CmdGizmoRotate:               {"cmd.gizmoRotate.label", "cmd.gizmoRotate.desc", "cmd.category.gizmo3d"},
	CmdGizmoScale:                {"cmd.gizmoScale.label", "cmd.gizmoScale.desc", "cmd.category.gizmo3d"},
	CmdGizmoCollider:             {"cmd.gizmoCollider.label", "cmd.gizmoCollider.desc", "cmd.category.gizmo3d"},
	CmdGizmoSpace3D:              {"cmd.gizmoSpace3d.label", "cmd.gizmoSpace3d.desc", "cmd.category.gizmo3d"},
	CmdGizmoPivot3D:              {"cmd.gizmoPivot3d.label", "cmd.gizmoPivot3d.desc", "cmd.category.gizmo3d"},
	CmdGizmoPivotMedian3D:        {"cmd.gizmoPivotMedian3d.label", "cmd.gizmoPivotMedian3d.desc", "cmd.category.gizmo3d"},
	CmdGizmoPivotIndividual3D:    {"cmd.gizmoPivotIndividual3d.label", "cmd.gizmoPivotIndividual3d.desc", "cmd.category.gizmo3d"},
	CmdGizmoPivotActive3D:        {"cmd.gizmoPivotActive3d.label", "cmd.gizmoPivotActive3d.desc", "cmd.category.gizmo3d"},
	CmdViewport3DLayout:          {"cmd.viewport3dLayout.label", "cmd.viewport3dLayout.desc", "cmd.category.view"},
	CmdViewport3DLayoutSingle:    {"cmd.viewport3dLayoutSingle.label", "cmd.viewport3dLayoutSingle.desc", "cmd.category.view"},
	CmdViewport3DLayoutSplit:     {"cmd.viewport3dLayoutSplit.label", "cmd.viewport3dLayoutSplit.desc", "cmd.category.view"},
	CmdViewport3DLayoutQuad:      {"cmd.viewport3dLayoutQuad.label", "cmd.viewport3dLayoutQuad.desc", "cmd.category.view"},
	CmdDropToGround3D:            {"cmd.dropToGround3d.label", "cmd.dropToGround3d.desc", "cmd.category.edit"},
	CmdDropToGroundAlign3D:       {"cmd.dropToGroundAlign3d.label", "cmd.dropToGroundAlign3d.desc", "cmd.category.edit"},
	CmdView2D:                    {"cmd.view2d.label", "cmd.view2d.desc", "cmd.category.view"},
	CmdView3D:                    {"cmd.view3d.label", "cmd.view3d.desc", "cmd.category.view"},
	CmdView3DFront:               {"cmd.view3dFront.label", "cmd.view3dFront.desc", "cmd.category.view"},
	CmdView3DBack:                {"cmd.view3dBack.label", "cmd.view3dBack.desc", "cmd.category.view"},
	CmdView3DRight:               {"cmd.view3dRight.label", "cmd.view3dRight.desc", "cmd.category.view"},
	CmdView3DLeft:                {"cmd.view3dLeft.label", "cmd.view3dLeft.desc", "cmd.category.view"},
	CmdView3DTop:                 {"cmd.view3dTop.label", "cmd.view3dTop.desc", "cmd.category.view"},
	CmdView3DBottom:              {"cmd.view3dBottom.label", "cmd.view3dBottom.desc", "cmd.category.view"},
	CmdView3DCamera:              {"cmd.view3dCamera.label", "cmd.view3dCamera.desc", "cmd.category.view"},
	CmdShadingLit:                {"cmd.shadingLit.label", "cmd.shadingLit.desc", "cmd.category.view"},
	CmdShadingUnlit:              {"cmd.shadingUnlit.label", "cmd.shadingUnlit.desc", "cmd.category.view"},
	CmdShadingWire:               {"cmd.shadingWire.label", "cmd.shadingWire.desc", "cmd.category.view"},
	CmdToggleLODOverlay:          {"cmd.lodOverlay.label", "cmd.lodOverlay.desc", "cmd.category.view"},
	CmdToggleOccluders:           {"cmd.occludersOverlay.label", "cmd.occludersOverlay.desc", "cmd.category.view"},
	CmdToggleRenderStats:         {"cmd.renderStatsOverlay.label", "cmd.renderStatsOverlay.desc", "cmd.category.view"},
	CmdSnapSettings:              {"cmd.snapSettings.label", "cmd.snapSettings.desc", "cmd.category.view"},
	CmdNavMeshPanel:              {"cmd.navMeshPanel.label", "cmd.navMeshPanel.desc", "cmd.category.view"},
	CmdNavMeshOverlay:            {"cmd.navMeshOverlay.label", "cmd.navMeshOverlay.desc", "cmd.category.view"},
	CmdBakeNavMesh3D:             {"cmd.bakeNavMesh3d.label", "cmd.bakeNavMesh3d.desc", "cmd.category.project"},
	CmdFrameSelection:            {"cmd.frameSelection.label", "cmd.frameSelection.desc", "cmd.category.view"},
	CmdView3DOrthographic:        {"cmd.view3dOrtho.label", "cmd.view3dOrtho.desc", "cmd.category.view"},
	CmdToggleLightingPreview:     {"cmd.lightingPreview.label", "cmd.lightingPreview.desc", "cmd.category.view"},
	CmdToggleNavMesh2D:           {"cmd.navMesh2dOverlay.label", "cmd.navMesh2dOverlay.desc", "cmd.category.view"},
	CmdAskAgent:                  {"cmd.askAgent.label", "cmd.askAgent.desc", "cmd.category.view"},
	CmdAgentTab:                  {"cmd.agentTab.label", "cmd.agentTab.desc", "cmd.category.view"},
	CmdInspectorTab:              {"cmd.inspectorTab.label", "cmd.inspectorTab.desc", "cmd.category.view"},
	CmdCommandPalette:            {"cmd.commandPalette.label", "cmd.commandPalette.desc", "cmd.category.view"},
	CmdResetLayout:               {"cmd.resetLayout.label", "cmd.resetLayout.desc", "cmd.category.view"},
	CmdShortcutsSheet:            {"cmd.shortcutsSheet.label", "cmd.shortcutsSheet.desc", "cmd.category.view"},
	CmdToggleTasks:               {"cmd.tasks.label", "cmd.tasks.desc", "cmd.category.view"},
	CmdHistoryPanel:              {"cmd.historyPanel.label", "cmd.historyPanel.desc", "cmd.category.view"},
	CmdProblemsPanel:             {"cmd.problemsPanel.label", "cmd.problemsPanel.desc", "cmd.category.view"},
	CmdSearchPanel:               {"cmd.searchPanel.label", "cmd.searchPanel.desc", "cmd.category.view"},
	CmdPlayStop:                  {"cmd.playStop.label", "cmd.playStop.desc", "cmd.category.project"},
	CmdPlayMark:                  {"cmd.playMark.label", "cmd.playMark.desc", "cmd.category.project"},
	CmdAskFrozenFrame:            {"cmd.askFrozenFrame.label", "cmd.askFrozenFrame.desc", "cmd.category.project"},
	CmdRunGame:                   {"cmd.runGame.label", "cmd.runGame.desc", "cmd.category.project"},
	CmdDebugGame:                 {"cmd.debugGame.label", "cmd.debugGame.desc", "cmd.category.project"},
	CmdProjectSettings:           {"cmd.projectSettings.label", "cmd.projectSettings.desc", "cmd.category.project"},
	CmdAudioMixer:                {"cmd.audioMixer.label", "cmd.audioMixer.desc", "cmd.category.project"},
	CmdLocalization:              {"cmd.localization.label", "cmd.localization.desc", "cmd.category.project"},
	CmdHUDLayout:                 {"cmd.hudLayout.label", "cmd.hudLayout.desc", "cmd.category.project"},
	CmdMaterialEditor:            {"cmd.materialEditor.label", "cmd.materialEditor.desc", "cmd.category.project"},
	CmdExport:                    {"cmd.export.label", "cmd.export.desc", "cmd.category.project"},
	CmdBuildRelease:              {"cmd.buildRelease.label", "cmd.buildRelease.desc", "cmd.category.project"},
	CmdProfiler:                  {"cmd.profiler.label", "cmd.profiler.desc", "cmd.category.project"},
	CmdVisualLog:                 {"cmd.visualLog.label", "cmd.visualLog.desc", "cmd.category.project"},
	CmdCheckProblems:             {"cmd.checkProblems.label", "cmd.checkProblems.desc", "cmd.category.project"},
	CmdFindUsages:                {"cmd.findUsages.label", "cmd.findUsages.desc", "cmd.category.project"},
	CmdPlaytestReport:            {"cmd.playtestReport.label", "cmd.playtestReport.desc", "cmd.category.project"},
	CmdEditorSettings:            {"cmd.editorSettings.label", "cmd.editorSettings.desc", "cmd.category.file"},
	CmdShortcutsSettings:         {"cmd.shortcutsSettings.label", "cmd.shortcutsSettings.desc", "cmd.category.file"},
	CmdConnectAgent:              {"cmd.connectAgent.label", "cmd.connectAgent.desc", "cmd.category.project"},
	CmdReviewCode:                {"cmd.reviewCode.label", "cmd.reviewCode.desc", "cmd.category.project"},
	CmdAgentPanel:                {"cmd.agentPanel.label", "cmd.agentPanel.desc", "cmd.category.view"},
	CmdAttachReferenceImage:      {"cmd.attachReferenceImage.label", "cmd.attachReferenceImage.desc", "cmd.category.project"},
	CmdPermissionsSettings:       {"cmd.permissionsSettings.label", "cmd.permissionsSettings.desc", "cmd.category.project"},
	CmdMergeConflicts:            {"cmd.mergeConflicts.label", "cmd.mergeConflicts.desc", "cmd.category.project"},
	CmdToggleAssetsMode:          {"cmd.assetDrawer.label", "cmd.assetDrawer.desc", "cmd.category.view"},
	CmdCheckForUpdates:           {"cmd.checkForUpdates.label", "cmd.checkForUpdates.desc", "cmd.category.help"},
	CmdReplayTips:                {"cmd.replayTips.label", "cmd.replayTips.desc", "cmd.category.help"},
	CmdExportDiagnostics:         {"cmd.exportDiagnostics.label", "cmd.exportDiagnostics.desc", "cmd.category.help"},
	CmdReviewNext:                {"cmd.reviewNext.label", "cmd.reviewNext.desc", "cmd.category.review"},
	CmdReviewPrev:                {"cmd.reviewPrev.label", "cmd.reviewPrev.desc", "cmd.category.review"},
	CmdReviewNote:                {"cmd.reviewNote.label", "cmd.reviewNote.desc", "cmd.category.review"},
	CmdReviewToggleRevert:        {"cmd.reviewToggleRevert.label", "cmd.reviewToggleRevert.desc", "cmd.category.review"},
	CmdReviewPeekBefore:          {"cmd.reviewPeekBefore.label", "cmd.reviewPeekBefore.desc", "cmd.category.review"},
	CmdReviewKeep:                {"cmd.reviewKeep.label", "cmd.reviewKeep.desc", "cmd.category.review"},
	CmdReviewRevertAll:           {"cmd.reviewRevertAll.label", "cmd.reviewRevertAll.desc", "cmd.category.review"},
	CmdNewAgentThread:            {"cmd.newAgentThread.label", "cmd.newAgentThread.desc", "cmd.category.agent"},
	CmdSketchToggle:              {"cmd.sketchToggle.label", "cmd.sketchToggle.desc", "cmd.category.tools"},
	CmdSketchToolPen:             {"cmd.sketchToolPen.label", "cmd.sketchToolPen.desc", "cmd.category.tools"},
	CmdSketchToolArrow:           {"cmd.sketchToolArrow.label", "cmd.sketchToolArrow.desc", "cmd.category.tools"},
	CmdSketchToolBox:             {"cmd.sketchToolBox.label", "cmd.sketchToolBox.desc", "cmd.category.tools"},
	CmdSketchToolText:            {"cmd.sketchToolText.label", "cmd.sketchToolText.desc", "cmd.category.tools"},
	CmdSketchAddMarkAtCursor:     {"cmd.sketchAddMark.label", "cmd.sketchAddMark.desc", "cmd.category.tools"},
	CmdSketchUndoMark:            {"cmd.sketchUndoMark.label", "cmd.sketchUndoMark.desc", "cmd.category.edit"},
	CmdSketchToggleMarks:         {"cmd.sketchToggleMarks.label", "cmd.sketchToggleMarks.desc", "cmd.category.view"},
	CmdSketchClear:               {"cmd.sketchClear.label", "cmd.sketchClear.desc", "cmd.category.edit"},
	CmdSketchDone:                {"cmd.sketchDone.label", "cmd.sketchDone.desc", "cmd.category.tools"},
	CmdSketchSend:                {"cmd.sketchSend.label", "cmd.sketchSend.desc", "cmd.category.tools"},
	CmdSketchApproveReading:      {"cmd.sketchApproveReading.label", "cmd.sketchApproveReading.desc", "cmd.category.tools"},
	CmdSketchCorrectMark:         {"cmd.sketchCorrectMark.label", "cmd.sketchCorrectMark.desc", "cmd.category.tools"},
	CmdSketchToggleReviewOverlay: {"cmd.sketchReviewOverlay.label", "cmd.sketchReviewOverlay.desc", "cmd.category.view"},
	CmdSketchKeepReview:          {"cmd.sketchKeepReview.label", "cmd.sketchKeepReview.desc", "cmd.category.edit"},
	CmdSketchRevertReview:        {"cmd.sketchRevertReview.label", "cmd.sketchRevertReview.desc", "cmd.category.edit"},
	CmdKeepAgentTurn:             {"cmd.keepAgentTurn.label", "cmd.keepAgentTurn.desc", "cmd.category.edit"},
	CmdRevertAgentTurn:           {"cmd.revertAgentTurn.label", "cmd.revertAgentTurn.desc", "cmd.category.edit"},
	CmdStopAgentTurn:             {"cmd.stopAgentTurn.label", "cmd.stopAgentTurn.desc", "cmd.category.project"},
	CmdOpenInstancedScene:        {"cmd.openInstancedScene.label", "cmd.openInstancedScene.desc", "cmd.category.file"},
	CmdOpenBaseScene:             {"cmd.openBaseScene.label", "cmd.openBaseScene.desc", "cmd.category.file"},
	CmdMakeInstanceLocal:         {"cmd.makeInstanceLocal.label", "cmd.makeInstanceLocal.desc", "cmd.category.edit"},
	CmdApplyOverridesToSource:    {"cmd.applyOverridesToSource.label", "cmd.applyOverridesToSource.desc", "cmd.category.edit"},
	CmdRevertOverrides:           {"cmd.revertOverrides.label", "cmd.revertOverrides.desc", "cmd.category.edit"},
	CmdNextTab:                   {"cmd.nextTab.label", "cmd.nextTab.desc", "cmd.category.view"},
	CmdPrevTab:                   {"cmd.prevTab.label", "cmd.prevTab.desc", "cmd.category.view"},
	CmdCopyTileRegion:            {"cmd.copyTileRegion.label", "cmd.copyTileRegion.desc", "cmd.category.edit"},
	CmdCutTileRegion:             {"cmd.cutTileRegion.label", "cmd.cutTileRegion.desc", "cmd.category.edit"},
	CmdPasteTileRegion:           {"cmd.pasteTileRegion.label", "cmd.pasteTileRegion.desc", "cmd.category.edit"},
	CmdFitCollider3D:             {"cmd.fitCollider3d.label", "cmd.fitCollider3d.desc", "cmd.category.gizmo3d"},
	CmdToggleAllShapes:           {"cmd.toggleAllShapes.label", "cmd.toggleAllShapes.desc", "cmd.category.view"},
	CmdToggleSnapGrid:            {"cmd.toggleSnapGrid.label", "cmd.toggleSnapGrid.desc", "cmd.category.view"},
	CmdToggleShowGrid:            {"cmd.toggleShowGrid.label", "cmd.toggleShowGrid.desc", "cmd.category.view"},
	CmdToggleShowRulers:          {"cmd.toggleShowRulers.label", "cmd.toggleShowRulers.desc", "cmd.category.view"},
	CmdToggleSnapPixel:           {"cmd.toggleSnapPixel.label", "cmd.toggleSnapPixel.desc", "cmd.category.view"},
	CmdToggleSnapRotation:        {"cmd.toggleSnapRotation.label", "cmd.toggleSnapRotation.desc", "cmd.category.view"},
	CmdToggleSnapScale:           {"cmd.toggleSnapScale.label", "cmd.toggleSnapScale.desc", "cmd.category.view"},
	CmdToggleSnapVertex:          {"cmd.toggleSnapVertex.label", "cmd.toggleSnapVertex.desc", "cmd.category.view"},
	CmdToggleSmartSnap:           {"cmd.toggleSmartSnap.label", "cmd.toggleSmartSnap.desc", "cmd.category.view"},
	CmdClearGuides2D:             {"cmd.clearGuides2d.label", "cmd.clearGuides2d.desc", "cmd.category.view"},
	CmdAlignLeft2D:               {"cmd.alignLeft2d.label", "cmd.alignLeft2d.desc", "cmd.category.edit"},
	CmdAlignCenterX2D:            {"cmd.alignCenterX2d.label", "cmd.alignCenterX2d.desc", "cmd.category.edit"},
	CmdAlignRight2D:              {"cmd.alignRight2d.label", "cmd.alignRight2d.desc", "cmd.category.edit"},
	CmdAlignTop2D:                {"cmd.alignTop2d.label", "cmd.alignTop2d.desc", "cmd.category.edit"},
	CmdAlignCenterY2D:            {"cmd.alignCenterY2d.label", "cmd.alignCenterY2d.desc", "cmd.category.edit"},
	CmdAlignBottom2D:             {"cmd.alignBottom2d.label", "cmd.alignBottom2d.desc", "cmd.category.edit"},
	CmdDistributeHorizontal2D:    {"cmd.distributeHorizontal2d.label", "cmd.distributeHorizontal2d.desc", "cmd.category.edit"},
	CmdDistributeVertical2D:      {"cmd.distributeVertical2d.label", "cmd.distributeVertical2d.desc", "cmd.category.edit"},
	CmdEnvironmentPanel:          {"cmd.environmentPanel.label", "cmd.environmentPanel.desc", "cmd.category.view"},
	CmdBakeExport3D:              {"cmd.bakeExport3d.label", "cmd.bakeExport3d.desc", "cmd.category.view"},
	CmdViewportOverlays:          {"cmd.viewportOverlays.label", "cmd.viewportOverlays.desc", "cmd.category.view"},
	CmdAddReflectionProbe:        {"cmd.addReflectionProbe.label", "cmd.addReflectionProbe.desc", "cmd.category.edit"},
	CmdAddLightProbeGrid:         {"cmd.addLightProbeGrid.label", "cmd.addLightProbeGrid.desc", "cmd.category.edit"},
	CmdAddDirectionalLight:       {"cmd.addDirectionalLight.label", "cmd.addDirectionalLight.desc", "cmd.category.edit"},
	CmdAddPointLight:             {"cmd.addPointLight.label", "cmd.addPointLight.desc", "cmd.category.edit"},
	CmdAddSpotLight:              {"cmd.addSpotLight.label", "cmd.addSpotLight.desc", "cmd.category.edit"},
	CmdAddAreaLight:              {"cmd.addAreaLight.label", "cmd.addAreaLight.desc", "cmd.category.edit"},
	CmdAddCamera3D:               {"cmd.addCamera3D.label", "cmd.addCamera3D.desc", "cmd.category.edit"},
	CmdAddMeshBox:                {"cmd.addMeshBox.label", "cmd.addMeshBox.desc", "cmd.category.edit"},
	CmdAddMeshSphere:             {"cmd.addMeshSphere.label", "cmd.addMeshSphere.desc", "cmd.category.edit"},
	CmdAddCSGBox:                 {"cmd.addCSGBox.label", "cmd.addCSGBox.desc", "cmd.category.edit"},
	CmdAddFogVolume:              {"cmd.addFogVolume.label", "cmd.addFogVolume.desc", "cmd.category.edit"},
	CmdAddSmokeDomain:            {"cmd.addSmokeDomain.label", "cmd.addSmokeDomain.desc", "cmd.category.edit"},
	CmdAddDecal:                  {"cmd.addDecal.label", "cmd.addDecal.desc", "cmd.category.edit"},
	CmdAddLabel3D:                {"cmd.addLabel3D.label", "cmd.addLabel3D.desc", "cmd.category.edit"},
	CmdAddPath3D:                 {"cmd.addPath3D.label", "cmd.addPath3D.desc", "cmd.category.edit"},
	CmdAddSoundEmitter:           {"cmd.addSoundEmitter.label", "cmd.addSoundEmitter.desc", "cmd.category.edit"},
	CmdAddSoundZone:              {"cmd.addSoundZone.label", "cmd.addSoundZone.desc", "cmd.category.edit"},
	CmdView3DIsometric:           {"cmd.view3dIsometric.label", "cmd.view3dIsometric.desc", "cmd.category.view"},
	CmdBakeProbes3D:              {"cmd.bakeProbes3d.label", "cmd.bakeProbes3d.desc", "cmd.category.project"},
	CmdInputMap:                  {"cmd.inputMap.label", "cmd.inputMap.desc", "cmd.category.project"},
	CmdOutputPanel:               {"cmd.outputPanel.label", "cmd.outputPanel.desc", "cmd.category.view"},
	CmdDataTable:                 {"cmd.dataTable.label", "cmd.dataTable.desc", "cmd.category.project"},
	CmdLibraryPanel:              {"cmd.libraryPanel.label", "cmd.libraryPanel.desc", "cmd.category.view"},
	CmdAnimate:                   {"cmd.animate.label", "cmd.animate.desc", "cmd.category.project"},
	CmdBuildAssets:               {"cmd.buildAssets.label", "cmd.buildAssets.desc", "cmd.category.project"},
	CmdStopGame:                  {"cmd.stopGame.label", "cmd.stopGame.desc", "cmd.category.project"},
	CmdRunOpenScene:              {"cmd.runOpenScene.label", "cmd.runOpenScene.desc", "cmd.category.project"},
	CmdLayersPanel:               {"cmd.layersPanel.label", "cmd.layersPanel.desc", "cmd.category.view"},
	CmdFileBrowser:               {"cmd.fileBrowser.label", "cmd.fileBrowser.desc", "cmd.category.view"},
	CmdAssetBrowser:              {"cmd.assetBrowser.label", "cmd.assetBrowser.desc", "cmd.category.view"},
	CmdTerrainEditor:             {"cmd.terrainEditor.label", "cmd.terrainEditor.desc", "cmd.category.project"},
	CmdParticleEditor:            {"cmd.particleEditor.label", "cmd.particleEditor.desc", "cmd.category.project"},
	CmdChanges:                   {"cmd.changes.label", "cmd.changes.desc", "cmd.category.project"},
	CmdGeneratedAssets:           {"cmd.generatedAssets.label", "cmd.generatedAssets.desc", "cmd.category.project"},
}

// Commands returns all currently active commands in deterministic order:
// built-in and custom commands followed by the commands of active plugins,
// with each command's normalized Scope and effective user shortcut applied.
func (e *Editor) Commands() []EditorCommand {
	e.initBuiltinCommands()
	out := make([]EditorCommand, 0, len(e.commands))
	for _, c := range e.commands {
		if keys, ok := builtinCommandKeys[c.ID]; ok {
			c.Label = e.T(keys[0])
			c.Description = e.T(keys[1])
			c.Category = e.T(keys[2])
		} else if slotStr, ok := strings.CutPrefix(c.ID, "view.3d.bookmark.save."); ok {
			c.Label = e.T("cmd.view3dBookmarkSave.label", l10n.Param("slot", slotStr))
			c.Description = e.T("cmd.view3dBookmarkSave.desc", l10n.Param("slot", slotStr))
			c.Category = e.T("cmd.category.view")
		} else if slotStr, ok := strings.CutPrefix(c.ID, "view.3d.bookmark.recall."); ok {
			c.Label = e.T("cmd.view3dBookmarkRecall.label", l10n.Param("slot", slotStr))
			c.Description = e.T("cmd.view3dBookmarkRecall.desc", l10n.Param("slot", slotStr))
			c.Category = e.T("cmd.category.view")
		}
		c.Scope = normalizeCommandScope(c.Scope)
		if e.settings.Shortcuts != nil {
			if custom, overridden := e.settings.Shortcuts[c.ID]; overridden {
				c.Shortcut = custom
				c.AlternateShortcuts = nil
			}
		}
		out = append(out, c)
	}
	for _, p := range e.activePlugins() {
		for _, pc := range p.Commands {
			cmd := pc
			fullID := pluginCommandID(p.Name, cmd.ID)
			cat := e.translatePluginText(p, cmd.CategoryKey, cmd.Category)
			if cat == "" {
				cat = p.Name
			}
			var enabled func() bool
			if cmd.Enabled != nil {
				fn := cmd.Enabled
				enabled = func() bool { return fn(e) }
			}
			runFn := cmd.Run
			keywords := append([]string{p.Name, cmd.ID}, cmd.Keywords...)
			sc := cmd.Shortcut
			if e.settings.Shortcuts != nil {
				if custom, overridden := e.settings.Shortcuts[fullID]; overridden {
					sc = custom
				}
			}
			out = append(out, EditorCommand{
				ID:          fullID,
				Label:       e.translatePluginText(p, cmd.LabelKey, cmd.Label),
				Description: e.translatePluginText(p, cmd.DescriptionKey, cmd.Description),
				Category:    cat,
				Keywords:    keywords,
				Scope:       normalizeCommandScope(cmd.Scope),
				Shortcut:    sc,
				Enabled:     enabled,
				Run:         func() error { return runFn(e) },
			})
		}
	}
	return out
}

// Command returns the active command with ID id, or false if no active command has that ID.
func (e *Editor) Command(id string) (EditorCommand, bool) {
	e.initBuiltinCommands()
	for _, c := range e.commands {
		if c.ID != id {
			continue
		}
		if keys, ok := builtinCommandKeys[c.ID]; ok {
			c.Label = e.T(keys[0])
			c.Description = e.T(keys[1])
			c.Category = e.T(keys[2])
		} else if slotStr, ok := strings.CutPrefix(c.ID, "view.3d.bookmark.save."); ok {
			c.Label = e.T("cmd.view3dBookmarkSave.label", l10n.Param("slot", slotStr))
			c.Description = e.T("cmd.view3dBookmarkSave.desc", l10n.Param("slot", slotStr))
			c.Category = e.T("cmd.category.view")
		} else if slotStr, ok := strings.CutPrefix(c.ID, "view.3d.bookmark.recall."); ok {
			c.Label = e.T("cmd.view3dBookmarkRecall.label", l10n.Param("slot", slotStr))
			c.Description = e.T("cmd.view3dBookmarkRecall.desc", l10n.Param("slot", slotStr))
			c.Category = e.T("cmd.category.view")
		}
		c.Scope = normalizeCommandScope(c.Scope)
		if e.settings.Shortcuts != nil {
			if custom, overridden := e.settings.Shortcuts[c.ID]; overridden {
				c.Shortcut = custom
				c.AlternateShortcuts = nil
			}
		}
		return c, true
	}
	for _, p := range e.activePlugins() {
		for _, pc := range p.Commands {
			fullID := pluginCommandID(p.Name, pc.ID)
			if fullID != id {
				continue
			}
			cmd := pc
			cat := e.translatePluginText(p, cmd.CategoryKey, cmd.Category)
			if cat == "" {
				cat = p.Name
			}
			var enabled func() bool
			if cmd.Enabled != nil {
				fn := cmd.Enabled
				enabled = func() bool { return fn(e) }
			}
			runFn := cmd.Run
			keywords := append([]string{p.Name, cmd.ID}, cmd.Keywords...)
			sc := cmd.Shortcut
			if e.settings.Shortcuts != nil {
				if custom, overridden := e.settings.Shortcuts[fullID]; overridden {
					sc = custom
				}
			}
			return EditorCommand{
				ID:          fullID,
				Label:       e.translatePluginText(p, cmd.LabelKey, cmd.Label),
				Description: e.translatePluginText(p, cmd.DescriptionKey, cmd.Description),
				Category:    cat,
				Keywords:    keywords,
				Scope:       normalizeCommandScope(cmd.Scope),
				Shortcut:    sc,
				Enabled:     enabled,
				Run:         func() error { return runFn(e) },
			}, true
		}
	}
	return EditorCommand{}, false
}

// ExecuteCommand runs the active command with ID id.
// It returns ErrCommandNotFound if id is not active and ErrCommandDisabled if the command is disabled.
func (e *Editor) ExecuteCommand(id string) error {
	cmd, ok := e.Command(id)
	if !ok {
		return fmt.Errorf("%w: %q", ErrCommandNotFound, id)
	}
	if cmd.Enabled != nil && !cmd.Enabled() {
		return fmt.Errorf("%w: %q", ErrCommandDisabled, id)
	}
	err := cmd.Run()
	if err != nil {
		e.report(err)
	}
	return err
}

// TriggerShortcut finds the highest-priority enabled active command bound to shortcut and runs it.
// It returns true if a matching enabled command executed.
func (e *Editor) TriggerShortcut(shortcut string) bool {
	norm, err := NormalizeShortcut(shortcut)
	if err != nil || norm == "" {
		return false
	}
	cmd, ok := e.resolveShortcutCommand(norm)
	if !ok {
		return false
	}
	if err := cmd.Run(); err != nil {
		e.report(err)
	}
	return true
}

// DeleteSelected deletes the currently selected object(s) as one undoable step.
// When nothing is selected, it returns nil without modifying history.
func (e *Editor) DeleteSelected() error {
	if e.playing {
		return ErrPlaying
	}
	ids := e.topSelectedIDs()
	if len(ids) == 0 {
		return nil
	}
	if len(ids) == 1 {
		return e.DeleteObject(ids[0])
	}
	e.cancelActiveObjectDrags()
	roots, err := e.normalizeObjectSelection(ids)
	if err != nil {
		return err
	}
	if len(roots) == 1 {
		return e.DeleteObject(roots[0])
	}
	label := fmt.Sprintf("Delete %d objects", len(roots))
	return e.deleteRootObjects(roots, label, fmt.Sprintf("Deleted %d objects", len(roots)))
}

// DuplicateObject clones object id on the same layer (and under the same parent) next to
// the original with fresh unique IDs for it and its descendants, rewriting internal connections
// and overrides to the new IDs, selects the duplicate, and returns its new ID as one undoable command.
func (e *Editor) DuplicateObject(id string) (string, error) {
	ids, err := e.DuplicateObjects(id)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	return ids[0], nil
}

// DuplicateSelected duplicates the currently selected object(s) in one undoable step
// and returns the primary duplicate's ID.
func (e *Editor) DuplicateSelected() (string, error) {
	if e.playing {
		return "", ErrPlaying
	}
	ids := e.topSelectedIDs()
	if len(ids) == 0 {
		return "", nil
	}
	dups, err := e.DuplicateObjects(ids...)
	if err != nil || len(dups) == 0 {
		return "", err
	}
	return dups[len(dups)-1], nil
}

// TogglePlay starts play-in-editor if stopped, or stops it and restores the pre-play snapshot if playing.
func (e *Editor) TogglePlay() error {
	if e.Playing() {
		return e.Stop()
	}
	return e.Play()
}

// runGameCommand backs CmdRunGame: it invokes Editor.OnRunGame when configured,
// otherwise launches `go tool game dev` via RunGame when a project is open,
// otherwise starts play-in-editor when a UI scope is attached.
func (e *Editor) runGameCommand() error {
	if e.OnRunGame != nil {
		if err := e.OnRunGame(); err != nil {
			e.report(err)
			return err
		}
		return nil
	}
	if e.Project != nil && e.ProjectPath != "" {
		return e.RunGame()
	}
	if e.scope != nil {
		if !e.Playing() {
			return e.Play()
		}
		return nil
	}
	err := errors.New("editor: no run handler configured (set Editor.OnRunGame or attach a UI scope)")
	e.report(err)
	return err
}

// FrameSelection centers the active 2D or 3D viewport camera on the selected object,
// or on all scene objects (or the origin) when nothing is selected.
// In 2D mode it delegates to FrameSelection2D, moving the independent editor View2D
// without mutating SceneDoc.Camera.
func (e *Editor) FrameSelection() bool {
	if e == nil || e.Doc == nil {
		return false
	}
	if e.ViewMode == ViewMode3D {
		return e.frameSelection3D()
	}
	return e.FrameSelection2D()
}

func (e *Editor) frameSelection3D() bool {
	e.endFly3D()
	e.scene3D()
	if sel := e.SelectedObjects(); len(sel) > 0 {
		bmin, bmax := e.objectAABB3D(sel[0])
		for _, o := range sel[1:] {
			mn, mx := e.objectAABB3D(o)
			for axis := range 3 {
				if mn[axis] < bmin[axis] {
					bmin[axis] = mn[axis]
				}
				if mx[axis] > bmax[axis] {
					bmax[axis] = mx[axis]
				}
			}
		}
		e.frameAABB3D(bmin, bmax)
		if len(sel) == 1 {
			e.Status = "Framed " + sel[0].ID
		} else {
			e.Status = fmt.Sprintf("Framed %d objects", len(sel))
		}
		e.notify()
		return true
	}
	objs := e.Objects3D()
	if len(objs) == 0 {
		e.Camera3D = DefaultOrbitCamera3D()
		e.Status = "Framed scene"
		e.notify()
		return true
	}
	bmin, bmax := e.objectAABB3D(objs[0].Doc)
	for _, ref := range objs[1:] {
		mn, mx := e.objectAABB3D(ref.Doc)
		for axis := 0; axis < 3; axis++ {
			if mn[axis] < bmin[axis] {
				bmin[axis] = mn[axis]
			}
			if mx[axis] > bmax[axis] {
				bmax[axis] = mx[axis]
			}
		}
	}
	e.frameAABB3D(bmin, bmax)
	e.Status = "Framed scene"
	e.notify()
	return true
}

func (e *Editor) frameAABB3D(bmin, bmax [3]float32) {
	center := [3]float32{
		(bmin[0] + bmax[0]) * 0.5,
		(bmin[1] + bmax[1]) * 0.5,
		(bmin[2] + bmax[2]) * 0.5,
	}
	dx := float64(bmax[0] - bmin[0])
	dy := float64(bmax[1] - bmin[1])
	dz := float64(bmax[2] - bmin[2])
	radius := 0.5 * math.Sqrt(dx*dx+dy*dy+dz*dz)
	_, fov, _, _ := e.Camera3D.effectiveParams()
	var dist float32
	if e.Camera3D.Orthographic {
		// The orthographic view is OrthoHeight high whatever the eye's distance, so the distance is the one whose height holds the bounds' sphere, with the same margin, across the narrower side of the view.
		halfH := radius * 1.4
		if w, h := e.CanvasSize(); w > 0 && h > 0 && w < h {
			halfH *= float64(h / w)
		}
		dist = float32(halfH / math.Tan(fov*0.5))
	} else {
		sinHalf := math.Sin(fov * 0.5)
		if sinHalf < 0.1 {
			sinHalf = 0.5
		}
		dist = float32((radius / sinHalf) * 1.4)
	}
	minDist := minOrbitDistance
	if radius < 0.01 {
		minDist = 2
	}
	if dist < minDist {
		dist = minDist
	}
	if dist > maxOrbitDistance {
		dist = maxOrbitDistance
	}
	e.Camera3D.Target = center
	e.Camera3D.Distance = dist
	if near := clampNear3D(dist); e.Camera3D.Near > near {
		e.Camera3D.Near = near
	}
	if far := dist * 20; far > e.Camera3D.Far {
		e.Camera3D.Far = far
	}
}

// gridMapToolCommand builds a built-in command that toggles a 3D GridMap editing tool, switching into 3D view if needed.
func gridMapToolCommand(e *Editor, id, label, desc string, tool GridMapTool, enabled func() bool, keywords ...string) EditorCommand {
	return EditorCommand{
		ID:          id,
		Label:       label,
		Description: desc,
		Category:    "Tools",
		Keywords:    append([]string{"gridmap", "tile", "mesh", "3d"}, keywords...),
		Scope:       ScopeViewport3D,
		Enabled:     enabled,
		Checked:     func() bool { return e.ViewMode == ViewMode3D && e.GridMapTool() == tool },
		Run: func() error {
			if e.ViewMode != ViewMode3D {
				e.SetViewMode(ViewMode3D)
				e.SetGridMapTool(tool)
				return nil
			}
			if e.GridMapTool() == tool {
				e.SetGridMapTool(GridMapToolNone)
			} else {
				e.SetGridMapTool(tool)
			}
			return nil
		},
	}
}

// view3DCommand is the command that turns the 3D viewport to the axis view v, bound to shortcut; it runs only in the 3D view.
func view3DCommand(e *Editor, id string, v View3D, shortcut string, keywords ...string) EditorCommand {
	return EditorCommand{
		ID:          id,
		Label:       "3D View: " + v.String(),
		Description: "Look at the 3D viewport's target from the " + strings.ToLower(v.String()),
		Category:    "View",
		Keywords:    append([]string{"axis", "view", "camera", "3d"}, keywords...),
		Scope:       ScopeViewport3D,
		Shortcut:    shortcut,
		Enabled:     func() bool { return e.ViewMode == ViewMode3D },
		Checked: func() bool {
			cur, ok := e.Camera3D.AxisView()
			return ok && cur == v
		},
		Run: func() error {
			e.SetView3D(v)
			return nil
		},
	}
}

func saveCameraBookmark3DCommand(e *Editor, slot int) EditorCommand {
	s := strconv.Itoa(slot)
	return EditorCommand{
		ID:          CmdSaveCameraBookmark3D(slot),
		Label:       "3D Camera: Save Bookmark " + s,
		Description: "Save the current 3D camera into bookmark slot " + s,
		Category:    "View",
		Keywords:    []string{"camera", "bookmark", "save", "slot", "3d", s},
		Scope:       ScopeViewport3D,
		Shortcut:    "ctrl+shift+" + s,
		Enabled:     func() bool { return e.ViewMode == ViewMode3D },
		Run: func() error {
			e.SaveCameraBookmark3D(slot)
			return nil
		},
	}
}

func recallCameraBookmark3DCommand(e *Editor, slot int) EditorCommand {
	s := strconv.Itoa(slot)
	return EditorCommand{
		ID:          CmdRecallCameraBookmark3D(slot),
		Label:       "3D Camera: Recall Bookmark " + s,
		Description: "Restore the 3D camera saved in bookmark slot " + s,
		Category:    "View",
		Keywords:    []string{"camera", "bookmark", "recall", "restore", "slot", "3d", s},
		Scope:       ScopeViewport3D,
		Shortcut:    "alt+shift+" + s,
		Enabled: func() bool {
			if e.ViewMode != ViewMode3D {
				return false
			}
			_, ok := e.CameraBookmark3D(slot)
			return ok
		},
		Run: func() error {
			e.RecallCameraBookmark3D(slot)
			return nil
		},
	}
}

// bindShortcuts registers NSGo keyboard bindings for every active command in EditorView.
// Every binding uses core.KeyNotEditing so shortcuts are ignored while any text field has focus,
// deduplicates keys shared across different scopes with scope-aware priority dispatch,
// and re-binds automatically whenever active plugins or user shortcut overrides change.
// ScopeReview commands are bound separately inside ReviewScreenView (bindReviewShortcuts) so
// single-key Review shortcuts ('j', 'k', 'x', 'b', 'mod+enter', 'mod+backspace') only intercept
// keys while Review is open and never steal keys from Viewport/GridMap or other screens.
// shortcutBindingSignature builds the exact shortcut signature for bindShortcuts without
// allocating the full localized Commands() slice or running ~600 l10n lookups on every revision.
func (e *Editor) shortcutBindingSignature() string {
	e.initBuiltinCommands()
	var b strings.Builder
	b.Grow(len(e.commands) * 24)
	overrides := e.settings.Shortcuts
	for i := range e.commands {
		c := &e.commands[i]
		if normalizeCommandScope(c.Scope) == ScopeReview {
			continue
		}
		sc := c.Shortcut
		alts := c.AlternateShortcuts
		if overrides != nil {
			if custom, overridden := overrides[c.ID]; overridden {
				sc = custom
				alts = nil
			}
		}
		if sc != "" {
			b.WriteString(c.ID)
			b.WriteByte(0)
			b.WriteString(sc)
			b.WriteByte(0)
		}
		for j, alt := range alts {
			if alt == "" || alt == sc {
				continue
			}
			dup := false
			for k := 0; k < j; k++ {
				if alts[k] == alt {
					dup = true
					break
				}
			}
			if !dup {
				b.WriteString(c.ID)
				b.WriteByte(0)
				b.WriteString(alt)
				b.WriteByte(0)
			}
		}
	}
	for _, p := range e.activePlugins() {
		for i := range p.Commands {
			pc := &p.Commands[i]
			if normalizeCommandScope(pc.Scope) == ScopeReview {
				continue
			}
			fullID := pluginCommandID(p.Name, pc.ID)
			sc := pc.Shortcut
			if overrides != nil {
				if custom, overridden := overrides[fullID]; overridden {
					sc = custom
				}
			}
			if sc != "" {
				b.WriteString(fullID)
				b.WriteByte(0)
				b.WriteString(sc)
				b.WriteByte(0)
			}
		}
	}
	return b.String()
}

func (e *Editor) bindShortcuts(cx *core.Scope, rev *core.Signal[uint64]) {
	sig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return e.shortcutBindingSignature()
	})
	cx.Effect(func() {
		_ = sig.Get()
		seen := make(map[string]struct{})
		for _, cmd := range e.Commands() {
			if normalizeCommandScope(cmd.Scope) == ScopeReview {
				continue
			}
			for _, sc := range shortcutsForCommand(cmd) {
				if _, dup := seen[sc]; dup {
					continue
				}
				seen[sc] = struct{}{}
				key := sc
				// Space is held in the viewport to pan (viewport.go spaceHeld) and activates
				// focused buttons, switches, checkboxes, and radios across the UI; never bind
				// a root-scope OnKey("space") that consumes Space before focused controls see it.
				if key == "space" {
					continue
				}
				cx.OnKeyWith(key, core.KeyOptions{When: core.KeyNotEditing}, func() {
					e.dispatchBoundShortcut(key)
				})
			}
		}
	})
}

func (e *Editor) dispatchBoundShortcut(key string) {
	if e.shortcutCaptureActive || e.CapturingKey() {
		return
	}
	if e.PendingAgentPermissionCardFocused() && !e.CodeReviewOpen() {
		switch key {
		case "mod+enter":
			e.AllowPermissionOnce()
			return
		case "alt+enter":
			e.AllowPermissionAlways()
			return
		case "mod+backspace", "mod+delete":
			e.DenyPermission()
			return
		}
	}
	active, ok := e.resolveShortcutCommand(key)
	if !ok {
		if key == "mod+enter" {
			e.handleGlobalModEnter()
		}
		return
	}
	if active.ID == CmdToolPaintTile && key == "b" && (e.TileReviewOpen() || e.ReviewOpen()) && e.ViewMode == ViewMode2D && !e.Playing() {
		return
	}
	if active.ID == CmdReviewPeekBefore && key == "b" && e.ReviewOpen() {
		// Holding B in ReviewScreenView is tracked continuously by core.KeyHeld(cx, "b");
		// do not flip peek on initial keydown so KeyDown/KeyUp works cleanly as a hold.
		return
	}
	if err := active.Run(); err != nil {
		e.report(err)
	}
}

// bindReviewShortcuts binds ScopeReview command shortcuts inside ReviewScreenView's own scope.
// Keeping these bindings scoped to ReviewScreenView ensures they are active ONLY while Review
// is open and automatically released when Review closes, preventing Review keys like 'x' or
// 'mod+enter' from shadowing Viewport/GridMap or other screens under NSGo's newest-wins dispatch.
func (e *Editor) bindReviewShortcuts(cx *core.Scope, rev *core.Signal[uint64]) {
	sig := core.NewMemo(cx, func() string {
		_ = rev.Get()
		var b strings.Builder
		for _, cmd := range e.Commands() {
			if normalizeCommandScope(cmd.Scope) != ScopeReview {
				continue
			}
			for _, sc := range shortcutsForCommand(cmd) {
				b.WriteString(cmd.ID)
				b.WriteByte(0)
				b.WriteString(sc)
				b.WriteByte(0)
			}
		}
		return b.String()
	})
	cx.Effect(func() {
		_ = sig.Get()
		seen := make(map[string]struct{})
		for _, cmd := range e.Commands() {
			if normalizeCommandScope(cmd.Scope) != ScopeReview {
				continue
			}
			for _, sc := range shortcutsForCommand(cmd) {
				if _, dup := seen[sc]; dup {
					continue
				}
				seen[sc] = struct{}{}
				key := sc
				cx.OnKeyWith(key, core.KeyOptions{When: core.KeyNotEditing}, func() {
					if e.shortcutCaptureActive {
						return
					}
					active, ok := e.resolveShortcutCommand(key)
					if !ok {
						return
					}
					if active.ID == CmdReviewPeekBefore && key == "b" && e.ReviewOpen() {
						// Holding B in ReviewScreenView is tracked continuously by core.KeyHeld(cx, "b");
						// do not flip peek on initial keydown so KeyDown/KeyUp works cleanly as a hold.
						return
					}
					if err := active.Run(); err != nil {
						e.report(err)
					}
				})
			}
		}
	})
}

// Ensure time import is used cleanly when needed by future command helpers.
var _ = time.Second
