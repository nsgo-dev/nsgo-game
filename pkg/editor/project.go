package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ErrNoProject is returned by EditProject and SaveProject before OpenProject has opened a game.yaml.
var ErrNoProject = errors.New("editor: no project open")

// OpenProject opens the game's project file: path is a game.yaml or the directory holding one. When the project names a main scene (project.Autoload.MainScene), it opens that scene too, as OpenFile does, with the view the project's ViewStateFile keeps for it. It empties the undo history either way, so no step can bring back a project opened before. The registered plugins the project names under plugins: turn on, and the status bar names those it lists that this editor was built without (MissingPlugins). With ProjectAssets set, Resolver becomes a project.Resolver over the project's directory before the scene opens, and a scene left open when the project names no main scene is built again against it. On an error it leaves the editor as it was.
func (e *Editor) OpenProject(path string) error {
	return e.openProject(path, "", false)
}

// OpenProjectScene opens the project file at path, a game.yaml or the directory holding one, as OpenProject does, and the scene file at scene, an OS path such as one inside the project's directory, in place of the project's main scene. A scene inside the project's directory gets its path from the project root as ScenePath, which Resolver names scene files by, so PlaceScene refuses an instance that leads back to it. On an error it leaves the editor as it was.
func (e *Editor) OpenProjectScene(path, scene string) error {
	return e.openProject(path, scene, true)
}

// openProject opens the project file at path and, when withScene is set, the scene file at scene, or else the project's main scene when it names one.
func (e *Editor) openProject(path, scene string, withScene bool) error {
	clearLoading := func() {
		if e.projectLoading || e.projectLoadingPath != "" {
			e.projectLoading = false
			e.projectLoadingPath = ""
			e.notify()
		}
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, project.FileName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		clearLoading()
		return err
	}
	f, err := project.Parse(data)
	if err != nil {
		clearLoading()
		return fmt.Errorf("%s: %w", path, err)
	}
	saved, err := project.Encode(f)
	if err != nil {
		clearLoading()
		return err
	}
	var openedDoc *sceneformat.SceneDoc
	var openedSaved []byte
	var openedRaw []byte
	var openedPath string
	opened := false
	conflictedScene := ""
	// When transitioning out of the built-in Demo Room into a real project, drop the demo-only physics registry so project scenes with custom or non-physics built-in components open cleanly without failing with "unknown component type".
	parseComponents := e.components
	if e.demoComponents {
		parseComponents = nil
	}
	switch a := f.Autoload; {
	case withScene:
		raw, err := os.ReadFile(scene)
		if err != nil {
			openErr := loaderr.Locate(err, scene, nil, "check that the scene exists at this path and can be read")
			e.recordSceneOpenError(scene, openErr)
			return openErr
		}
		doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{
			File:          scene,
			Components:    parseComponents,
			PhysicsLayers: f.PhysicsLayerTable(),
		})
		if err != nil {
			if isSceneConflictFile(raw) {
				conflictedScene = scene
			} else {
				openErr := loaderr.WithFile(err, scene)
				e.recordSceneOpenError(scene, openErr)
				return openErr
			}
		} else {
			enc, err := sceneformat.Encode(doc)
			if err != nil {
				openErr := loaderr.WithFile(err, scene)
				e.recordSceneOpenError(scene, openErr)
				return openErr
			}
			openedDoc, openedSaved, openedRaw, openedPath, opened = doc, enc, raw, scene, true
		}
	case a != nil && a.MainScene != "":
		for _, s := range a.Scenes {
			if s.Name == a.MainScene {
				sceneFile := filepath.Join(filepath.Dir(path), filepath.FromSlash(s.Path))
				raw, err := os.ReadFile(sceneFile)
				if err != nil {
					openErr := fmt.Errorf("editor: main scene %q: %w", s.Name, loaderr.Locate(err, sceneFile, nil, "check that the scene exists at this path and can be read"))
					e.recordSceneOpenError(sceneFile, openErr)
					return openErr
				}
				doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{
					File:          sceneFile,
					Components:    parseComponents,
					PhysicsLayers: f.PhysicsLayerTable(),
				})
				if err != nil {
					if isSceneConflictFile(raw) {
						conflictedScene = sceneFile
					} else {
						openErr := fmt.Errorf("editor: main scene %q: %w", s.Name, loaderr.WithFile(err, sceneFile))
						e.recordSceneOpenError(sceneFile, openErr)
						return openErr
					}
				} else {
					enc, err := sceneformat.Encode(doc)
					if err != nil {
						openErr := fmt.Errorf("editor: main scene %q: %w", s.Name, loaderr.WithFile(err, sceneFile))
						e.recordSceneOpenError(sceneFile, openErr)
						return openErr
					}
					openedDoc, openedSaved, openedRaw, openedPath, opened = doc, enc, raw, sceneFile, true
				}
				break
			}
		}
	}
	e.sceneOpenErr = nil
	e.projectLoading = false
	e.projectLoadingPath = ""
	e.proposedNewObjects = nil
	// Save the views of the project closing before replacing tabs.
	e.saveViewStateQuietly()
	if e.playing {
		_ = e.Stop()
	}
	e.cancelTransientInteraction()
	e.resetInspectorSessionState()
	e.resetAgentForProject()
	e.resetSketchForProject()
	e.clearTileBrushTransient()
	e.inspectAssetFile = false
	e.inspectLayer = false
	e.connPick = nil
	e.stopClipLoop()
	e.cancelRigInteractions()
	e.stopRigLoop()
	e.stopStatesLoop()
	e.resetCutsceneState()
	e.stopFetch()
	e.stopAudioAudition()
	e.resetAssetDrawerState()
	e.stopParticlePreviewLoop()
	e.stopParticles3DPreviewLoop()
	e.CancelParticles3DInteractions()
	e.particles3D = nil
	e.stopSceneEmitterLoop()
	e.closeModelPreview()
	e.stopExportBuild()
	e.resetExportPanelCache()
	e.stopAssetsBuild()
	e.resetAutoSaveState()
	e.resetInputMapTransient()
	if e.ProjectPath != "" && e.ProjectPath != path {
		e.settingsOpen = false
	}
	e.shortcutCaptureActive = false
	_ = e.DisconnectRemote()
	_ = e.StopGame()
	e.CancelFCurveDrag()
	e.CancelNodeGraphInteractions()
	e.animGraph = animGraphEditorState{}
	e.bt = btEditorState{}
	e.yarn = yarnEditorState{}
	e.CancelTerrainStroke()
	e.CancelScatter3DStroke()
	e.scatter3D.hoverOK = false
	e.fcurve = fcurveEditorState{}
	e.clip = nil
	e.clipMeta = clipMeta{}
	e.clipScene = nil
	e.closeClipPlayer()
	e.clipLoading = false
	e.clipErr = nil
	e.clipSaved = nil
	e.table = nil
	e.tableReview = nil
	e.tableSaved = nil
	e.rig = nil
	e.newAssetDialog = newAssetDialogState{}
	e.l10n = nil
	e.stopTileAnimLoop()
	e.tileset = nil
	e.tileReview = nil
	e.clearAgentLiveForSceneReset()
	e.paletteImgCache = paletteFileImageCache{}
	e.ActiveTerrain = ""
	e.particles = nil
	e.material = nil
	e.lookThroughCamera3D = false
	e.envPanelOpen = false
	e.bakeExport3D = bakeExport3DState{}
	if e.ProjectAssets {
		// The scene opened next is read against the project's own assets; syncScenePath then finds them nearest it.
		e.Resolver = project.NewResolver(os.DirFS(filepath.Dir(path)))
		e.assetsScene, e.assetsResolverRev = "", e.assetsRev
	}
	if e.demoComponents {
		e.components = nil
		e.demoComponents = false
	}
	e.disableAllPlugins()
	e.suppressPluginSync = true
	defer func() { e.suppressPluginSync = false }()
	e.Project = f
	e.ProjectPath = path
	e.projectSaved = saved
	e.projectSavedOnce = false
	resetDoc := false
	placeholder := false
	switch {
	case opened:
		e.Doc = openedDoc
		e.sceneSaved = openedSaved
		e.FilePath = openedPath
		e.ScenePath = ""
		e.OnSave = nil
		e.clearSelectionFields()
		e.view2DFree = false
		e.resetPanes3D()
		e.Camera3D = DefaultOrbitCamera3D()
		e.cameraBookmarks3D = nil
		e.guides2D = Guides2D{}
		e.hidden, e.locked, e.layerLocked = nil, nil, nil
		if len(openedDoc.Layers) > 0 {
			e.ActiveLayer = openedDoc.Layers[0].Name
		} else {
			e.ActiveLayer = ""
		}
		e.keepTileInPalette()
		e.History = e.newTabHistory()
		if len(openedRaw) > 0 {
			e.recordSceneDiskSnapshot(openedPath, openedRaw)
		} else if raw, err := os.ReadFile(openedPath); err == nil {
			e.recordSceneDiskSnapshot(openedPath, raw)
		}
		e.resetTabsToActive(false)
	case e.StartScreenOpen():
		e.Doc = DefaultSceneDoc()
		e.FilePath = ""
		e.ScenePath = ""
		e.OnSave = nil
		e.clearSelectionFields()
		e.view2DFree = false
		e.resetPanes3D()
		e.Camera3D = DefaultOrbitCamera3D()
		e.cameraBookmarks3D = nil
		e.guides2D = Guides2D{}
		e.hidden, e.locked, e.layerLocked = nil, nil, nil
		if len(e.Doc.Layers) > 0 {
			e.ActiveLayer = e.Doc.Layers[0].Name
		} else {
			e.ActiveLayer = ""
		}
		e.keepTileInPalette()
		e.History = e.newTabHistory()
		e.clearSceneDiskSnapshot()
		resetDoc = true
		placeholder = true
		e.resetTabsToActive(true)
	default:
		placeholder = e.canReplacePlaceholderTab()
		e.resetPanes3D()
		e.cameraBookmarks3D = nil
		e.guides2D = Guides2D{}
		e.History = e.newTabHistory()
		e.resetTabsToActive(placeholder)
	}

	e.clearClipDiskSnapshot()
	e.recordProjectDiskSnapshot(path, data)
	e.snapshotProjectTree()
	e.snapshotGitHead()
	e.setStartScreenEntered()
	e.selectFile("")
	e.resetSearchForProject()
	e.syncScenePath()
	e.restoreProjectSnapState()
	if opened {
		if sceneDocIs3D(openedDoc) {
			e.ViewMode = ViewMode3D
		}
		e.navMesh3D.config.OutputPath = e.derivedNavMeshPath()
		e.tryAutoloadNavMesh3D()
		e.restoreViewState()
	}
	if opened || e.ProjectAssets || resetDoc {
		e.Rebuild()
	}
	e.snapshotAssetOutputs()
	e.filesRev++
	e.assetsRev++
	if e.ProjectAssets {
		// The resolver was made for this project above and has read nothing that the bump just above could have changed, so it is not refreshed for it.
		e.assetsResolverRev = e.assetsRev
	}
	e.History.Clear()
	e.markSceneSaved()
	e.resetTabsToActive(placeholder)
	e.dropStalePluginTool()
	e.dropStaleFocusedPluginPanel()
	e.syncAudioMixer()
	e.resetExportPanelForProject()
	e.resetBuildReleaseForProject()
	e.loadAutomationsForOpenProject()
	e.loadUsageForProject()
	_ = e.RecordRecentProject(f.Name, filepath.Dir(path))
	e.syncNavMeshForProject()
	e.resetHUDForProject()
	e.resetPlaytestForProject()
	e.resetPlayMarksForProject()
	e.resetTasksForProject()
	e.resetUsagesForProject()
	e.resetContextMenuForProject()
	e.resetAgentComposerForProject()
	e.resetAssetGenForProject()
	e.loadAssetGenJobsForProject()
	e.resetViewport3DAgentPrompt(true)
	e.resetAgentReviewForProject()
	e.resetPermissionsForProject()
	e.syncDiskWatchTargets()
	e.loadAgentThreadsForProject()
	e.resetTextInputFocus()
	e.resetProblemsForProject()
	e.loadAgentDocsForProject(filepath.Dir(path))
	e.resetHistoryPanelForProject()
	e.resetAgentTurnForProject()
	e.Status = e.T("status.openedProject", l10n.Param("path", path))
	if missing := e.MissingPlugins(); len(missing) > 0 {
		e.Status += "; " + e.T("status.missingPlugins", l10n.Param("plugins", strings.Join(missing, ", ")))
	}
	if otherProblems := e.nonMissingPluginProblems(); len(otherProblems) > 0 {
		e.Status += "; " + formatPluginProblems(otherProblems)
	}
	e.merge.open = false
	e.merge.session = nil
	e.merge.rev++
	e.refreshDetectedMergeConflicts()
	e.resetMergeDriverForProject()
	e.RefreshSceneMergeDriverStatus()
	e.resetChangesState()
	e.RefreshChangesCount()
	if conflictedScene != "" {
		if merr := e.OpenMergeConflict(conflictedScene); merr != nil {
			e.Status = e.T("status.openedProject", l10n.Param("path", path)) + "; " + merr.Error()
		}
	}
	e.suppressPluginSync = false
	if enableErrs := e.syncPluginLifecycle(); len(enableErrs) > 0 {
		e.Status += "; " + strings.Join(enableErrs, "; ")
	}
	e.dropStalePluginTool()
	e.dropStaleFocusedPluginPanel()
	e.syncPluginSelectionSnapshot()
	e.notify()
	e.emitPluginEvent(Event{Kind: EventProjectOpened})
	if opened {
		e.emitPluginEvent(Event{Kind: EventSceneOpened, Scene: e.ScenePath})
	}
	e.CheckProblems()
	return nil
}

// EditProject applies edit to a copy of the open project file and, when the result passes project.Validate, makes it the project as one undoable step labeled label. An edit Validate refuses changes nothing and returns its error; so does any edit while playing (ErrPlaying) or without a project (ErrNoProject).
func (e *Editor) EditProject(label string, edit func(f *project.File)) error {
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if e.Project == nil {
		return ErrNoProject
	}
	next := e.Project.Clone()
	edit(next)
	if err := project.Validate(next); err != nil {
		return err
	}
	e.History.Execute(&projectCmd{ed: e, label: label, before: e.Project.Clone(), after: next})
	return nil
}

// ProjectDirty reports whether the open project differs from the game.yaml it was opened from or last saved to.
func (e *Editor) ProjectDirty() bool {
	if e.Project == nil {
		return false
	}
	data, err := project.Encode(e.Project)
	return err != nil || !bytes.Equal(data, e.projectSaved)
}

// SaveProject writes the open project to ProjectPath in the canonical form project.Encode writes, which keeps no comments, and writes the fields game.yaml owns into the nsgo.yaml beside it when there is one (project.File.SyncNSGo), so the two never disagree.
func (e *Editor) SaveProject() error {
	if e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	if err := e.checkDiskConflict(DiskFileProject, e.ProjectPath, e.disk.projectDisk); err != nil {
		return err
	}
	data, err := project.Encode(e.Project)
	if err != nil {
		return err
	}
	nsgoPath := filepath.Join(filepath.Dir(e.ProjectPath), project.NSGoFileName)
	var nsgo []byte
	old, err := os.ReadFile(nsgoPath)
	switch {
	case err == nil:
		if nsgo, err = e.Project.SyncNSGo(old); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	writer := e.saveWriter()
	if err := writer(e.ProjectPath, data); err != nil {
		return err
	}
	if nsgo != nil && !bytes.Equal(nsgo, old) {
		if err := writer(nsgoPath, nsgo); err != nil {
			return err
		}
	}
	e.projectSaved = data
	e.projectSavedOnce = true
	e.recordProjectDiskSnapshot(e.ProjectPath, data)
	e.refreshAppleTeamIDCache()
	e.noteSavedHistoryFile(project.FileName)
	e.invalidateProjectIndex()
	e.recordSaveSucceededFor(0, true)
	e.Status = "Saved project " + e.ProjectPath
	e.notify()
	e.CheckProblems()
	e.NotifyAutomationFileChanged(e.ProjectPath)
	return nil
}

// projectCmd replaces the project file with after, and back with before.
type projectCmd struct {
	ed            *Editor
	label         string
	before, after *project.File
}

func (c *projectCmd) Label() string { return c.label }

func (c *projectCmd) Do() {
	c.ed.Project = c.after.Clone()
	c.ed.projectEditedPending = true
}

func (c *projectCmd) Undo() {
	c.ed.Project = c.before.Clone()
	c.ed.projectEditedPending = true
}
