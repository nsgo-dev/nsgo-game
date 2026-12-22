package editor

import (
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	demoArtOnce    sync.Once
	demoTilesRGBA  *image.RGBA
	demoActorsRGBA *image.RGBA
)

func initDemoArt() {
	demoArtOnce.Do(func() {
		// 32x16 tileset: frame "1" (stone wall) at [0..16), frame "2" (slate floor) at [16..32).
		tiles := image.NewRGBA(image.Rect(0, 0, 32, 16))
		fill := func(img *image.RGBA, x0, y0, w, h int, c color.RGBA) {
			for y := y0; y < y0+h; y++ {
				for x := x0; x < x0+w; x++ {
					img.SetRGBA(x, y, c)
				}
			}
		}
		// Tile 1: beveled stone wall
		fill(tiles, 0, 0, 16, 16, color.RGBA{0x3a, 0x45, 0x5d, 0xff})
		fill(tiles, 0, 0, 16, 2, color.RGBA{0x55, 0x65, 0x86, 0xff})
		fill(tiles, 0, 14, 16, 2, color.RGBA{0x22, 0x29, 0x3a, 0xff})
		fill(tiles, 0, 7, 16, 1, color.RGBA{0x27, 0x30, 0x44, 0xff})
		fill(tiles, 7, 0, 1, 8, color.RGBA{0x27, 0x30, 0x44, 0xff})
		fill(tiles, 13, 8, 1, 8, color.RGBA{0x27, 0x30, 0x44, 0xff})
		// Tile 2: clean dungeon flagstone floor
		fill(tiles, 16, 0, 16, 16, color.RGBA{0x26, 0x2e, 0x42, 0xff})
		fill(tiles, 17, 1, 14, 14, color.RGBA{0x2c, 0x36, 0x4d, 0xff})
		fill(tiles, 18, 2, 5, 5, color.RGBA{0x31, 0x3d, 0x56, 0xff})
		fill(tiles, 25, 9, 5, 5, color.RGBA{0x31, 0x3d, 0x56, 0xff})
		demoTilesRGBA = tiles

		// 32x16 actors: frame "hero" at [0..16), frame "torch" at [16..32).
		actors := image.NewRGBA(image.Rect(0, 0, 32, 16))
		// Hero: cobalt cloak, gold trim, warm visor
		fill(actors, 5, 2, 6, 5, color.RGBA{0x60, 0xa5, 0xfa, 0xff})  // helm
		fill(actors, 6, 4, 4, 2, color.RGBA{0xfd, 0xe6, 0x8a, 0xff})  // visor
		fill(actors, 4, 7, 8, 6, color.RGBA{0x25, 0x63, 0xeb, 0xff})  // tunic
		fill(actors, 5, 10, 6, 1, color.RGBA{0xf5, 0x9e, 0x0b, 0xff}) // belt
		fill(actors, 5, 13, 2, 3, color.RGBA{0x1e, 0x29, 0x3b, 0xff}) // left boot
		fill(actors, 9, 13, 2, 3, color.RGBA{0x1e, 0x29, 0x3b, 0xff}) // right boot
		// Torch: wooden handle + glowing flame
		fill(actors, 23, 8, 2, 7, color.RGBA{0x92, 0x56, 0x2a, 0xff})
		fill(actors, 22, 7, 4, 2, color.RGBA{0x64, 0x74, 0x8b, 0xff})
		fill(actors, 21, 3, 6, 4, color.RGBA{0xf9, 0x73, 0x16, 0xff})
		fill(actors, 22, 2, 4, 4, color.RGBA{0xfb, 0xbf, 0x24, 0xff})
		fill(actors, 23, 3, 2, 2, color.RGBA{0xfe, 0xf3, 0xc7, 0xff})
		demoActorsRGBA = actors
	})
}

// DemoAtlasMap returns the sprite atlases used by the editor's built-in Demo Room scene.
func DemoAtlasMap() sceneformat.AtlasMap {
	initDemoArt()
	return sceneformat.AtlasMap{
		"tiles": {
			Image: core.ImageSource{
				URI:    "asset:tiles.png",
				Pixels: demoTilesRGBA,
				Size:   core.Size{Width: 32, Height: 16},
			},
			Frames: map[string]sprite.Frame{
				"1": {Name: "1", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
				"2": {Name: "2", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			},
		},
		"actors": {
			Image: core.ImageSource{
				URI:    "asset:actors.png",
				Pixels: demoActorsRGBA,
				Size:   core.Size{Width: 32, Height: 16},
			},
			Frames: map[string]sprite.Frame{
				"hero":  {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
				"torch": {Name: "torch", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			},
		},
	}
}

// DemoSceneDoc returns a fresh copy of the editor's built-in Demo Room scene document.
func DemoSceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		Name:            "Demo Room",
		VirtualWidth:    320,
		VirtualHeight:   180,
		BackgroundColor: "#141824",
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "floor",
				Space: sceneformat.SpaceWorld,
				Order: 0,
				Tilemap: &sceneformat.TilemapDoc{
					TileWidth:  16,
					TileHeight: 16,
					Width:      8,
					Height:     5,
					Tileset:    "tiles",
					Data: []int{
						1, 1, 1, 1, 1, 1, 1, 1,
						1, 2, 2, 2, 2, 2, 2, 1,
						1, 2, 0, 0, 0, 0, 2, 1,
						1, 2, 2, 2, 2, 2, 2, 1,
						1, 1, 1, 1, 1, 1, 1, 1,
					},
				},
			},
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Order: 10,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:      "hero",
						Name:    "Hero",
						X:       64,
						Y:       40,
						OriginX: 8,
						OriginY: 8,
						Z:       5,
						Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
						Components: map[string]any{
							sceneformat.Body2DComponentName: map[string]any{
								"version":      sceneformat.PhysicsComponentVersion,
								"kind":         "dynamic",
								"mass":         1.0,
								"gravityScale": 0.0,
								"vx":           24.0,
							},
							sceneformat.Collider2DComponentName: map[string]any{
								"version": sceneformat.PhysicsComponentVersion,
								"shape":   "box",
								"width":   16.0,
								"height":  16.0,
							},
						},
						Properties: map[string]any{
							"hp":     10,
							"tag":    "player",
							"active": true,
						},
					},
				},
			},
		},
	}
}

// DemoComponentRegistry returns the built-in 2D and 3D physics component registry used by the Demo Room scene.
func DemoComponentRegistry() *sceneformat.ComponentRegistry {
	return sceneformat.PhysicsComponentRegistry()
}

// NewDemo constructs an Editor preloaded with the built-in Demo Room scene, atlases, component registry, and play update callback.
func NewDemo() (*Editor, error) {
	ed, err := New(DemoSceneDoc(), DemoAtlasMap())
	if err != nil {
		return nil, err
	}
	if err := ed.SetComponentRegistry(DemoComponentRegistry()); err != nil {
		return nil, err
	}
	ed.demoComponents = true
	ed.WireDefaultAgentDrafters()
	ed.SetActiveLayer("actors")
	ed.SelectObject("hero")
	ed.attachDemoPlayUpdate()
	ed.markSceneSaved()
	return ed, nil
}

func (e *Editor) attachDemoPlayUpdate() {
	var elapsed float64
	e.OnPlayUpdate = func(scene *sceneformat.BuiltScene, dt time.Duration) {
		elapsed += dt.Seconds()
		if hero := scene.Object("hero"); hero != nil && hero.Sprite != nil {
			dx := float32(math.Cos(elapsed*2) * 20 * dt.Seconds())
			hero.Sprite.X += dx
			hero.Doc.X = hero.Sprite.X
		}
	}
}

// OpenDemo replaces the current project or scene with the built-in Demo Room (or invokes Editor.OnOpenDemo when configured),
// clearing project state and undo history and closing the Start Screen.
func (e *Editor) OpenDemo() error {
	if e == nil {
		return nil
	}
	if e.OnOpenDemo != nil {
		if err := e.OnOpenDemo(); err != nil {
			return err
		}
		e.sceneOpenErr = nil
		e.projectLoading = false
		e.projectLoadingPath = ""
		e.proposedNewObjects = nil
		e.setStartScreenEntered()
		e.notify()
		return nil
	}
	if e.playing {
		if err := e.Stop(); err != nil {
			return err
		}
	}
	e.sceneOpenErr = nil
	e.projectLoading = false
	e.projectLoadingPath = ""
	e.proposedNewObjects = nil
	e.CancelInspectorScrub()
	e.resetInspectorSessionState()
	e.resetFirstRunFlow()
	e.drag2D = drag2DState{}
	e.guides2D = Guides2D{}
	e.guideDrag = guideDrag2DState{}
	e.smartSnapLines = nil
	e.stroke = nil
	e.clearTileBrushTransient()
	e.stopClipLoop()
	e.cancelRigInteractions()
	e.stopRigLoop()
	e.stopStatesLoop()
	e.resetCutsceneState()
	e.stopFetch()
	e.stopAudioAudition()
	e.resetAssetDrawerState()
	e.stopParticlePreviewLoop()
	e.stopSceneEmitterLoop()
	e.closeModelPreview()
	e.stopExportBuild()
	e.resetExportPanelCache()
	e.stopAssetsBuild()
	e.resetAutoSaveState()
	e.resetInputMapTransient()
	e.settingsOpen = false
	e.shortcutCaptureActive = false
	_ = e.StopGame()
	e.disableAllPlugins()

	e.Project = nil
	e.ProjectPath = ""
	e.projectSaved = nil
	e.projectSavedOnce = false
	e.resetAgentThreadsForDemo()
	e.CancelFCurveDrag()
	e.CancelNodeGraphInteractions()
	e.animGraph = animGraphEditorState{}
	e.bt = btEditorState{}
	e.yarn = yarnEditorState{}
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
	e.merge = mergeConflictState{}
	e.resetChangesState()
	e.selectFile("")
	e.resetSearchForProject()
	e.clearAllDiskState()
	e.filesRev++
	e.dropStalePluginTool()
	e.dropStaleFocusedPluginPanel()
	e.syncAudioMixer()
	e.resetExportPanelForProject()
	e.resetBuildReleaseForProject()
	e.resetHUDForProject()
	e.hud.open = false
	e.resetPlaytestForProject()
	e.resetPlayMarksForProject()
	e.resetUsagesForProject()
	e.resetContextMenuForProject()
	e.resetAgentComposerForProject()
	e.resetAssetGenForProject()
	e.loadAgentDocsForProject("")
	e.resetViewport3DAgentPrompt(true)
	e.resetAgentReviewForProject()
	e.resetPermissionsForProject()
	e.syncDiskWatchTargets()
	e.resetTextInputFocus()
	e.resetAgentForProject()
	e.resetAutomationsForProject()
	e.resetProblemsForProject()
	e.resetTasksForProject()
	e.resetHistoryPanelForProject()
	e.resetSketchForProject()
	e.resetAgentTurnForProject()
	e.applyViewStateSnap(nil)

	e.Doc = DemoSceneDoc()
	e.Resolver = DemoAtlasMap()
	e.assetsScene = ""
	e.assetsRev++
	e.components = DemoComponentRegistry()
	e.demoComponents = true
	e.FilePath = ""
	e.ScenePath = ""
	e.OnSave = nil
	e.view2DFree = false
	e.inspectAssetFile = false
	e.inspectLayer = false
	e.connPick = nil
	e.marquee = marqueeState{}
	e.CancelTerrainStroke()
	e.CancelScatter3DStroke()
	e.scatter3D.hoverOK = false
	e.cancelActive3DInteractions()
	e.resetPanes3D()
	e.cameraBookmarks3D = nil
	e.guides2D = Guides2D{}
	e.hidden, e.locked, e.layerLocked = nil, nil, nil
	e.ActiveLayer = "actors"
	e.setSelectionQuiet([]string{"hero"}, "hero")
	e.Camera3D = DefaultOrbitCamera3D()
	e.History = e.newTabHistory()
	e.keepTileInPalette()
	e.attachDemoPlayUpdate()
	e.Rebuild()
	e.History.Clear()
	e.markSceneSaved()
	e.resetTabsToActive(false)
	e.setStartScreenEntered()
	e.Status = "Opened Demo Room"
	e.notify()
	return nil
}
