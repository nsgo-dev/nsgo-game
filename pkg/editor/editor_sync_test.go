package editor_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEditorSyncDemoAtlasesAndProjectSwitchClearsDemoComponents(t *testing.T) {
	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatalf("NewDemo: %v", err)
	}
	atlases := editor.DemoAtlasMap()
	for _, name := range []string{"tiles", "actors"} {
		a, ok := atlases[name]
		if !ok || a == nil {
			t.Fatalf("DemoAtlasMap missing %q", name)
		}
		if a.Image.Pixels == nil || a.Image.Pixels.Bounds().Dx() == 0 || a.Image.Pixels.Bounds().Dy() == 0 {
			t.Fatalf("DemoAtlasMap[%q] has nil or empty pixel image", name)
		}
	}

	// Switching from Demo to a project whose scene uses custom components outside the demo physics registry must succeed.
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Custom Comp Game\nid: dev.example.custom\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := "version: 4\nname: Main\nvirtualWidth: 960\nvirtualHeight: 540\nlayers:\n  - name: world\n    objects:\n      - id: npc\n        name: NPC\n        x: 10\n        y: 20\n        components:\n          customQuest:\n            stage: 2\n"
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject from Demo failed: %v", err)
	}
	npc, _, _ := ed.FindObject("npc")
	if npc == nil {
		t.Fatal("opened project scene has no npc object")
	}
	quest, ok := npc.Components["customQuest"].(map[string]any)
	if !ok {
		t.Fatalf("npc components = %#v, want customQuest kept", npc.Components)
	}
	if stage, ok := quest["stage"].(int); !ok || stage != 2 {
		t.Fatalf("customQuest.stage = %#v, want 2", quest["stage"])
	}
}

func TestEditorSyncAutoViewMode3DAndShadingAndCreation(t *testing.T) {
	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	scene3D := `version: 4
name: Keep 3D
virtualWidth: 1280
virtualHeight: 720
environment:
  sky:
    kind: physical
  glow:
    intensity: 0.7
layers:
  - name: world
    objects:
      - id: sun
        name: Sun
        y: 8
        light:
          kind: directional
          intensity: 2.0
      - id: cam
        name: MainCam
        y: 3
        z: 8
        camera:
          fov: 55
          current: true
`
	if err := ed.OpenYAML([]byte(scene3D)); err != nil {
		t.Fatalf("OpenYAML 3D: %v", err)
	}
	if ed.ViewMode != editor.ViewMode3D {
		t.Fatalf("ViewMode = %v, want ViewMode3D on 3D scene open", ed.ViewMode)
	}

	// Verify new shading modes, grid toggle, and isometric preset.
	for _, m := range []editor.Shading3D{editor.Shading3DNormal, editor.Shading3DDepth, editor.Shading3DObjectID, editor.Shading3DLit} {
		ed.SetShading3D(m)
		if ed.Shading3D != m {
			t.Fatalf("Shading3D = %v, want %v", ed.Shading3D, m)
		}
	}
	if err := ed.ExecuteCommand(editor.CmdView3DIsometric); err != nil {
		t.Fatalf("CmdView3DIsometric: %v", err)
	}

	// Verify all new 3D object creation commands and EditObjectDoc undo/redo.
	if _, err := ed.AddMesh3D(sceneformat.MeshBox); err != nil {
		t.Fatalf("AddMesh3D(box): %v", err)
	}
	csgID, err := ed.AddCSG3D("box")
	if err != nil {
		t.Fatalf("AddCSG3D: %v", err)
	}
	if _, err := ed.AddFogVolume3D(); err != nil {
		t.Fatalf("AddFogVolume3D: %v", err)
	}
	if _, err := ed.AddSmokeDomain3D(); err != nil {
		t.Fatalf("AddSmokeDomain3D: %v", err)
	}
	// The Demo Room has no project images, so a decal would have no texture to resolve.
	if _, err := ed.AddDecal3D(); err == nil {
		t.Fatal("AddDecal3D without a project image succeeded, want an error")
	}
	if _, err := ed.AddLabel3D(); err != nil {
		t.Fatalf("AddLabel3D: %v", err)
	}
	if _, err := ed.AddPath3D(); err != nil {
		t.Fatalf("AddPath3D: %v", err)
	}
	if _, err := ed.AddSoundEmitter(); err != nil {
		t.Fatalf("AddSoundEmitter: %v", err)
	}
	if _, err := ed.AddSoundZone(); err != nil {
		t.Fatalf("AddSoundZone: %v", err)
	}

	// Undoable EditObjectDoc mutation on CSG object.
	if err := ed.EditObjectDoc(csgID, "Set CSG modulate", func(o *sceneformat.ObjectDoc) {
		o.Modulate = "#ff8844"
	}); err != nil {
		t.Fatalf("EditObjectDoc: %v", err)
	}
	obj, _, _ := ed.FindObject(csgID)
	if obj == nil || obj.Modulate != "#ff8844" {
		t.Fatalf("Modulate after EditObjectDoc = %v, want #ff8844", obj)
	}
	ed.Undo()
	obj, _, _ = ed.FindObject(csgID)
	if obj == nil || obj.Modulate != "" {
		t.Fatalf("Modulate after Undo = %q, want empty", obj.Modulate)
	}
	ed.Redo()
	obj, _, _ = ed.FindObject(csgID)
	if obj == nil || obj.Modulate != "#ff8844" {
		t.Fatalf("Modulate after Redo = %q, want #ff8844", obj.Modulate)
	}

	// An invalid color is refused and leaves the object and the history as they were.
	undoBefore := ed.History.Len()
	if err := ed.EditObjectDoc(csgID, "Set CSG modulate", func(o *sceneformat.ObjectDoc) {
		o.Modulate = "red"
	}); err == nil {
		t.Fatal("EditObjectDoc with modulate \"red\" succeeded, want a validation error")
	}
	obj, _, _ = ed.FindObject(csgID)
	if obj == nil || obj.Modulate != "#ff8844" {
		t.Fatalf("Modulate after refused edit = %q, want #ff8844", obj.Modulate)
	}
	if got := ed.History.Len(); got != undoBefore {
		t.Fatalf("undo depth after refused edit = %d, want %d", got, undoBefore)
	}
}

func TestEditorSyncCutsceneNewTracksAndBakeRenderExport3D(t *testing.T) {
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Bake Test\nid: dev.example.bake\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := `version: 4
name: Bake Room
virtualWidth: 960
virtualHeight: 540
environment:
  ambientIntensity: 0.4
  sky:
    kind: gradient
    zenith: "#3b5998"
    ground: "#1d2738"
layers:
  - name: world
    objects:
      - id: floor
        name: Floor
        y: -0.5
        scaleX: 6
        scaleY: 1
        scaleZ: 6
        mesh: box
        modulate: "#8a99ad"
        lightmap:
          static: true
      - id: pillar
        name: Pillar
        y: 0.75
        modulate: "#d97736"
        csg:
          shape: box
          size: [1.5, 1.5, 1.5]
      - id: sun
        name: Sun
        x: 4
        y: 8
        z: 4
        rotX: -0.8
        rotY: 0.5
        light:
          kind: directional
          intensity: 2.5
      - id: cam
        name: MainCam
        y: 3
        z: 6
        rotX: -0.4
        camera:
          fov: 55
          current: true
`
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if ed.ViewMode != editor.ViewMode3D {
		t.Fatalf("ViewMode = %v, want 3D", ed.ViewMode)
	}

	// 1. Real offline raster & path-trace still render.
	img, outPath, err := ed.RenderStill3D(false, 160, 90, 1, 1)
	if err != nil {
		t.Fatalf("RenderStill3D(raster): %v", err)
	}
	if img == nil || img.Bounds().Dx() != 160 || img.Bounds().Dy() != 90 {
		t.Fatalf("unexpected raster preview bounds: %v", img)
	}
	if _, err := os.Stat(filepath.Join(dir, outPath)); err != nil {
		t.Fatalf("raster PNG not written to %s: %v", outPath, err)
	}
	ptImg, ptPath, err := ed.RenderStill3D(true, 64, 36, 2, 1)
	if err != nil {
		t.Fatalf("RenderStill3D(pathtrace): %v", err)
	}
	if ptImg == nil || ptImg.Bounds().Dx() != 64 || ptImg.Bounds().Dy() != 36 {
		t.Fatalf("unexpected pathtrace preview bounds: %v", ptImg)
	}
	if _, err := os.Stat(filepath.Join(dir, ptPath)); err != nil {
		t.Fatalf("pathtrace PNG not written to %s: %v", ptPath, err)
	}

	// 2. Real GLB export.
	glbOut, err := ed.ExportSceneGLB3D("exports/bake_room.glb", false, 24)
	if err != nil {
		t.Fatalf("ExportSceneGLB3D: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, glbOut))
	if err != nil || info.Size() < 128 {
		t.Fatalf("GLB missing or empty: err=%v info=%v", err, info)
	}

	// 3. Real CSG bake to GLB mesh object (undoable!).
	ed.SelectObject("pillar")
	bakedRel, tris, err := ed.BakeSelectedCSG3D()
	if err != nil {
		t.Fatalf("BakeSelectedCSG3D: %v", err)
	}
	if tris <= 0 || !strings.HasSuffix(bakedRel, ".glb") {
		t.Fatalf("unexpected CSG bake output: rel=%q tris=%d", bakedRel, tris)
	}
	if p, _, _ := ed.FindObject("pillar"); p == nil || p.CSG != nil || p.Model != bakedRel {
		t.Fatalf("pillar after CSG bake = %+v, want model %q and no csg", p, bakedRel)
	}
	ed.Undo()
	if p, _, _ := ed.FindObject("pillar"); p == nil || p.CSG == nil || p.Model != "" {
		t.Fatalf("pillar after undoing CSG bake = %+v, want its csg back and no model", p)
	}

	// 4. Real lightmap bake writing *.lightmaps.yaml sidecar + atlas PNG.
	lmRes, err := ed.BakeLightmaps3D(lightbake.Options{Resolution: 64, Samples: 2, Bounces: 1})
	if err != nil {
		t.Fatalf("BakeLightmaps3D: %v", err)
	}
	if lmRes == nil || ed.Doc.Lightmaps == "" {
		t.Fatalf("BakeLightmaps3D did not attach Doc.Lightmaps (res=%v, sidecar=%q)", lmRes, ed.Doc.Lightmaps)
	}

	// 5. Cutscene new TrackKinds + undoable AddTrack/AddClip/DeleteClip.
	cutYAML := "version: 2\nscene: scenes/main.scene.yaml\nlength: 4s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        action: shot\n        pos: [0, 3, 6]\n        lookAt: [0, 0.5, 0]\n"
	if err := ed.OpenCutsceneYAML([]byte(cutYAML)); err != nil {
		t.Fatalf("OpenCutsceneYAML: %v", err)
	}
	// An ik track names its chain with upper, lower and end, never target, so this one is refused and nothing changes.
	if err := ed.AddCutsceneTrack(cutscene.TrackIK, "pillar"); err == nil {
		t.Fatal("AddCutsceneTrack(ik, target) succeeded, want a validation error")
	}
	if n := len(ed.Cutscene().Tracks); n != 1 {
		t.Fatalf("tracks after refused ik track = %d, want 1", n)
	}
	if err := ed.AddCutsceneTrack(cutscene.TrackStretch, "pillar"); err != nil {
		t.Fatalf("AddCutsceneTrack(stretch): %v", err)
	}
	if tr := ed.Cutscene().Tracks[1]; tr.Kind != cutscene.TrackStretch || tr.Object != "pillar" || tr.Target != "" {
		t.Fatalf("added track = %+v, want stretch on object pillar", tr)
	}
	if err := ed.AddCutsceneClip(1); err != nil {
		t.Fatalf("AddCutsceneClip: %v", err)
	}
	if n := len(ed.Cutscene().Tracks[1].Clips); n != 1 {
		t.Fatalf("stretch clips = %d, want 1", n)
	}
	if _, err := ed.SaveCutsceneYAML(); err != nil {
		t.Fatalf("SaveCutsceneYAML after AddCutsceneClip: %v", err)
	}
	if err := ed.DeleteCutsceneClip(1, 0); err != nil {
		t.Fatalf("DeleteCutsceneClip: %v", err)
	}
	if n := len(ed.Cutscene().Tracks[1].Clips); n != 0 {
		t.Fatalf("stretch clips after delete = %d, want 0", n)
	}
	ed.Undo()
	if n := len(ed.Cutscene().Tracks[1].Clips); n != 1 {
		t.Fatalf("stretch clips after undoing delete = %d, want 1", n)
	}
	ed.Redo()
	if n := len(ed.Cutscene().Tracks[1].Clips); n != 0 {
		t.Fatalf("stretch clips after redoing delete = %d, want 0", n)
	}
	if _, err := ed.SaveCutsceneYAML(); err != nil {
		t.Fatalf("SaveCutsceneYAML after DeleteCutsceneClip: %v", err)
	}
	ed.CloseCutscene()

	// 6. Layer appearance/autoscroll + Project Window Fullscreen + Material/Cutscene disk watch + Localized panel titles.
	worldLayer := func() *sceneformat.LayerDoc {
		for i := range ed.Doc.Layers {
			if ed.Doc.Layers[i].Name == "world" {
				return &ed.Doc.Layers[i]
			}
		}
		t.Fatal("scene has no world layer")
		return nil
	}
	if err := ed.SetLayerAppearance("world", "#ffeedd", 0.85); err != nil {
		t.Fatalf("SetLayerAppearance: %v", err)
	}
	if l := worldLayer(); l.Tint != "#ffeedd" || l.Opacity == nil || *l.Opacity != 0.85 {
		t.Fatalf("world layer after SetLayerAppearance: tint=%q opacity=%v", l.Tint, l.Opacity)
	}
	ed.Undo()
	if l := worldLayer(); l.Tint != "" || l.Opacity != nil {
		t.Fatalf("world layer after undoing SetLayerAppearance: tint=%q opacity=%v", l.Tint, l.Opacity)
	}
	ed.Redo()
	if err := ed.SetLayerAppearance("world", "orange", 0.85); err == nil {
		t.Fatal("SetLayerAppearance with tint \"orange\" succeeded, want a validation error")
	}
	if l := worldLayer(); l.Tint != "#ffeedd" {
		t.Fatalf("world layer tint after refused edit = %q, want #ffeedd", l.Tint)
	}
	if err := ed.SetLayerAutoscroll("world", 12, -4); err != nil {
		t.Fatalf("SetLayerAutoscroll: %v", err)
	}
	if l := worldLayer(); l.AutoscrollX != 12 || l.AutoscrollY != -4 {
		t.Fatalf("world layer autoscroll = (%v, %v), want (12, -4)", l.AutoscrollX, l.AutoscrollY)
	}
	ed.Undo()
	if l := worldLayer(); l.AutoscrollX != 0 || l.AutoscrollY != 0 {
		t.Fatalf("world layer autoscroll after undo = (%v, %v), want (0, 0)", l.AutoscrollX, l.AutoscrollY)
	}
	ed.Redo()
	if err := ed.SetProjectWindowFullscreen(true); err != nil {
		t.Fatalf("SetProjectWindowFullscreen: %v", err)
	}
	if ed.Project.Window.Fullscreen == nil || !*ed.Project.Window.Fullscreen {
		t.Fatal("Project.Window.Fullscreen not set")
	}
	if err := ed.SetLanguage(editor.LanguageChinese); err != nil {
		t.Fatalf("SetLanguage(zh): %v", err)
	}
	panels := ed.Panels()
	foundChinesePanel := false
	for _, p := range panels {
		if p.Key == editor.PanelBakeExport3D && p.Title == "3D 烘焙与导出" {
			foundChinesePanel = true
		}
	}
	if !foundChinesePanel {
		t.Fatalf("expected localized Chinese title for PanelBakeExport3D, got panels=%+v", panels)
	}
	if kind := editor.AssetImportKindFor("models/crate.obj"); kind != editor.AssetImportModel {
		t.Fatalf("AssetImportKindFor(.obj) = %v, want AssetImportModel", kind)
	}
	if kind := editor.AssetImportKindFor("models/part.stl"); kind != editor.AssetImportModel {
		t.Fatalf("AssetImportKindFor(.stl) = %v, want AssetImportModel", kind)
	}
	// Verify Material disk reload cleanly reloads external edits.
	matPath := filepath.Join(dir, "materials", "stone.material.yaml")
	if err := os.MkdirAll(filepath.Dir(matPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(matPath, []byte("version: 1\ntype: material\nroughness: 0.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenMaterialProjectFile("materials/stone.material.yaml"); err != nil {
		t.Fatalf("OpenMaterialProjectFile: %v", err)
	}
	if err := os.WriteFile(matPath, []byte("version: 1\ntype: material\nroughness: 0.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	poll := ed.PollDiskChanges()
	foundMatReload := false
	for _, k := range poll.Reloaded {
		if k == editor.DiskFileMaterial {
			foundMatReload = true
		}
	}
	if !foundMatReload {
		t.Fatalf("expected PollDiskChanges to reload modified material, got %+v", poll)
	}

	// A hand-written file that differs from the canonical encoding only in comments or layout is not a change, so idle polls neither reload it nor push undo steps.
	if err := os.WriteFile(matPath, []byte("# hand-written\nversion: 1\ntype: material\nroughness: 0.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenMaterialProjectFile("materials/stone.material.yaml"); err != nil {
		t.Fatalf("OpenMaterialProjectFile(commented): %v", err)
	}
	cutPath := filepath.Join(dir, "cutscenes", "intro.cutscene.yaml")
	if err := os.MkdirAll(filepath.Dir(cutPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cutPath, []byte("# hand-written\n"+cutYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenCutsceneProjectFile("cutscenes/intro.cutscene.yaml"); err != nil {
		t.Fatalf("OpenCutsceneProjectFile: %v", err)
	}
	historyLen := ed.History.Len()
	for i := range 3 {
		if poll := ed.PollDiskChanges(); len(poll.Reloaded) != 0 {
			t.Fatalf("idle poll %d reloaded %v from unchanged hand-written files", i, poll.Reloaded)
		}
	}
	if got := ed.History.Len(); got != historyLen {
		t.Fatalf("history length after idle polls = %d, want %d", got, historyLen)
	}

	// A real external edit to the clean cutscene reloads it.
	if err := os.WriteFile(cutPath, []byte(strings.Replace(cutYAML, "length: 4s", "length: 6s", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	poll = ed.PollDiskChanges()
	foundCutReload := false
	for _, k := range poll.Reloaded {
		if k == editor.DiskFileCutscene {
			foundCutReload = true
		}
	}
	if !foundCutReload {
		t.Fatalf("expected PollDiskChanges to reload modified cutscene, got %+v", poll)
	}
	if got := time.Duration(ed.Cutscene().Length); got != 6*time.Second {
		t.Fatalf("cutscene length after reload = %v, want 6s", got)
	}
	if poll := ed.PollDiskChanges(); len(poll.Reloaded) != 0 {
		t.Fatalf("poll after reload reloaded %v again", poll.Reloaded)
	}
}

// writeSyncProject writes a minimal 3D project with one scene to dir and returns the scene's absolute path.
func writeSyncProject(t *testing.T, dir string) string {
	t.Helper()
	gameYAML := "version: 2\nname: Sync Game\nid: dev.example.sync\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := "version: 4\nname: Main\nvirtualWidth: 960\nvirtualHeight: 540\nlayers:\n  - name: world\n    objects:\n      - id: box\n        name: Box\n        mesh: box\n"
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "main.scene.yaml")
	if err := os.WriteFile(scenePath, []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return scenePath
}

func TestEditorSyncAddDecal3DUsesProjectImage(t *testing.T) {
	dir := t.TempDir()
	writeSyncProject(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, "art"), 0o755); err != nil {
		t.Fatal(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "art", "splat.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	id, err := ed.AddDecal3D()
	if err != nil {
		t.Fatalf("AddDecal3D: %v", err)
	}
	obj, _, _ := ed.FindObject(id)
	if obj == nil || obj.Decal == nil || obj.Decal.Texture != "art/splat.png" {
		t.Fatalf("decal object = %+v, want texture art/splat.png", obj)
	}
}

func TestEditorSyncOpenStartExampleAsksBeforeDiscardingEdits(t *testing.T) {
	current := t.TempDir()
	writeSyncProject(t, current)
	example := t.TempDir()
	exampleScene := writeSyncProject(t, example)

	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(current); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if _, err := ed.AddMesh3D(sceneformat.MeshBox); err != nil {
		t.Fatalf("AddMesh3D: %v", err)
	}
	if !ed.HasUnsavedChanges() {
		t.Fatal("expected unsaved edits after AddMesh3D")
	}
	projectBefore := ed.ProjectPath
	if err := ed.OpenStartExample(exampleScene); err != nil {
		t.Fatalf("OpenStartExample with unsaved edits: %v", err)
	}
	if !ed.UnsavedPromptOpen() {
		t.Fatal("OpenStartExample replaced a project with unsaved edits without asking")
	}
	if ed.ProjectPath != projectBefore {
		t.Fatalf("ProjectPath = %q, want %q kept until the prompt is answered", ed.ProjectPath, projectBefore)
	}

	clean, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	if err := clean.OpenProject(current); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := clean.OpenStartExample(exampleScene); err != nil {
		t.Fatalf("OpenStartExample: %v", err)
	}
	if clean.UnsavedPromptOpen() {
		t.Fatal("OpenStartExample asked although nothing was unsaved")
	}
	if got := filepath.Dir(clean.ProjectPath); !sameDir(t, got, example) {
		t.Fatalf("ProjectPath = %q, want the example project in %q", clean.ProjectPath, example)
	}
	if clean.ScenePath != "scenes/main.scene.yaml" {
		t.Fatalf("ScenePath = %q, want scenes/main.scene.yaml", clean.ScenePath)
	}
}

// sameDir reports whether a and b name the same directory once symlinks such as macOS's /var -> /private/var are resolved.
func sameDir(t *testing.T, a, b string) bool {
	t.Helper()
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}
	return ra == rb
}

func TestEditorSyncPhase2PlayOverridesExportGLBCutsceneUI(t *testing.T) {
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Phase2 Test\nid: dev.example.phase2\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	sceneYAML := `version: 4
name: Phase2 Room
virtualWidth: 960
virtualHeight: 540
layers:
  - name: world
    objects:
      - id: crate
        name: Crate
        mesh: box
      - id: sun
        name: Sun
        rotX: -0.7
        light:
          kind: directional
          intensity: 2
      - id: cam
        name: MainCam
        y: 2.5
        posZ: 7
        camera:
          fov: 55
          current: true
`
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models", "prop.obj"), []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models", "part.stl"), []byte("solid p\nendsolid p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// AddDecal3D textures the decal with a project image, so the project needs one.
	var decalPNG bytes.Buffer
	if err := png.Encode(&decalPNG, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models", "decal.png"), decalPNG.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}

	// 1. ProjectModelFiles includes .obj and .stl.
	models := ed.ProjectModelFiles()
	foundObj, foundStl := false, false
	for _, m := range models {
		if m == "models/prop.obj" {
			foundObj = true
		}
		if m == "models/part.stl" {
			foundStl = true
		}
	}
	if !foundObj || !foundStl {
		t.Fatalf("ProjectModelFiles = %v, want models/prop.obj and models/part.stl", models)
	}

	// 2. ExportSceneGLB3D uses ExportGLB and reports skipped items (lights/cameras).
	if _, err := ed.ExportSceneGLB3D("exports/phase2.glb", false, 24); err != nil {
		t.Fatalf("ExportSceneGLB3D: %v", err)
	}
	if skipped := ed.LastGLBExportSkipped(); len(skipped) == 0 {
		t.Fatalf("expected ExportGLB skipped entries for lights/cameras, got none")
	}

	// 3. SceneRailObjectKind classifies all v4 object kinds accurately.
	csgID, _ := ed.AddCSG3D("box")
	fogID, _ := ed.AddFogVolume3D()
	decalID, _ := ed.AddDecal3D()
	lblID, _ := ed.AddLabel3D()
	pathID, _ := ed.AddPath3D()
	sndID, _ := ed.AddSoundEmitter()
	probeID, _ := ed.AddReflectionProbe3D()
	wantKinds := map[string]string{
		csgID:   "csg",
		fogID:   "volume",
		decalID: "decal",
		lblID:   "label3d",
		pathID:  "path3d",
		sndID:   "sound",
		probeID: "probe",
	}
	for id, want := range wantKinds {
		if got := ed.SceneRailObjectKind(id); got != want {
			t.Fatalf("SceneRailObjectKind(%q) = %q, want %q", id, got, want)
		}
	}

	// 4. Cutscene EditCutsceneTrackClip sets IK PoleTarget with undo/redo.
	cutYAML := "version: 2\nscene: scenes/main.scene.yaml\nlength: 3s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 2, 5]\n        lookAt: [0, 0, 0]\n  - kind: ik\n    upper: arm\n    lower: forearm\n    end: hand\n"
	if err := ed.OpenCutsceneYAML([]byte(cutYAML)); err != nil {
		t.Fatalf("OpenCutsceneYAML: %v", err)
	}
	// An ik track names its chain with upper, lower and end, so one given only a target is refused.
	if err := ed.AddCutsceneTrack(cutscene.TrackIK, "crate"); err == nil {
		t.Fatal("AddCutsceneTrack(ik, crate) succeeded, want a validation error")
	}
	if err := ed.AddCutsceneClip(1); err != nil {
		t.Fatalf("AddCutsceneClip: %v", err)
	}
	if _, err := ed.SaveCutsceneYAML(); err != nil {
		t.Fatalf("SaveCutsceneYAML after AddCutsceneClip: %v", err)
	}
	if err := ed.EditCutsceneTrackClip(1, 0, "Set IK poleTarget", func(_ *cutscene.Track, c *cutscene.Clip) {
		c.Pole = nil
		c.PoleTarget = "sun"
	}); err != nil {
		t.Fatalf("EditCutsceneTrackClip: %v", err)
	}
	ed.Undo()
	ed.Redo()
	ed.CloseCutscene()

	// 5. Built-in component AddComponent populates defaults even when e.components == nil.
	if err := ed.AddComponent("crate", "body3d"); err != nil {
		t.Fatalf("AddComponent(body3d): %v", err)
	}
	obj, _ := ed.FindResolvedObject("crate")
	if obj == nil || obj.Components["body3d"] == nil {
		t.Fatalf("crate missing body3d component after AddComponent")
	}
}

func TestEditorSyncVisualMacOS(t *testing.T) {
	if os.Getenv("EDITOR_SYNC_SHOTS") == "" {
		t.Skip("set EDITOR_SYNC_SHOTS=1 to capture macOS visual acceptance screenshots")
	}
	ed, err := editor.NewDemo()
	if err != nil {
		t.Fatal(err)
	}
	_ = ed.SetLanguage(editor.LanguageChinese)
	_ = ed.SetAppearance(editor.AppearanceDark)
	ed.SetProjectTemplates([]editor.ProjectTemplate{
		{Name: "starter", Title: "Starter", LocalizedTitle: map[string]string{"zh": "空白起步"}, Summary: "Empty scene and game loop", LocalizedSummary: map[string]string{"zh": "空白场景与基础循环"}, Dimension: "2d", Default: true},
		{Name: "action3d", Title: "Action 3D", LocalizedTitle: map[string]string{"zh": "3D 动作冒险"}, Summary: "3D keep, lighting, third-person camera", LocalizedSummary: map[string]string{"zh": "3D 城堡、光照与第三人称相机"}, Dimension: "3d"},
		{Name: "platformer2d", Title: "Platformer 2D", LocalizedTitle: map[string]string{"zh": "2D 横版跳跃"}, Summary: "Tilemap, physics, animated hero", LocalizedSummary: map[string]string{"zh": "瓦片地图、物理与角色动画"}, Dimension: "2d"},
		{Name: "fps3d", Title: "FPS 3D", LocalizedTitle: map[string]string{"zh": "3D 第一人称射击"}, Summary: "First-person arena & PBR lighting", LocalizedSummary: map[string]string{"zh": "第一人称竞技场与 PBR 光照"}, Dimension: "3d"},
	})
	ed.SetStartExamples([]editor.StartExample{
		{ID: "showcase3d", Title: "Showcase 3D", Badge: "3D", Path: "../../examples/showcase3d/assets/square.scene.yaml"},
		{ID: "lantern3d", Title: "Lantern Shrine 3D", Badge: "3D", Path: "../../examples/lantern3d/assets/shrine.scene.yaml"},
	})
	ed.SetStartScreenOpen(true)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()
	app.Screenshot("01-start-screen-zh-dark")

	app.Post(func() { _ = ed.SetAppearance(editor.AppearanceLight) })
	app.Settle()
	app.Screenshot("02-start-screen-zh-light")

	// Open real 3D Showcase scene (Physical sky, Glow/Bloom, cascaded shadows, fog, glTF models, 3D particles).
	showcasePath := ""
	if cwd, err := os.Getwd(); err == nil {
		for cur := cwd; ; {
			cand := filepath.Join(cur, "examples", "showcase3d", "assets", "square.scene.yaml")
			if _, err := os.Stat(cand); err == nil {
				showcasePath = cand
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if showcasePath == "" {
		t.Fatal("could not locate examples/showcase3d/assets/square.scene.yaml from cwd")
	}
	var openErr error
	app.Post(func() {
		_ = ed.SetAppearance(editor.AppearanceDark)
		openErr = ed.OpenStartExample(showcasePath)
		if openErr == nil {
			_ = ed.SetLookThroughCamera3D(true)
			ed.SetEnvironmentPanelOpen(true)
		}
	})
	app.Settle()
	if openErr != nil {
		t.Fatalf("OpenStartExample(showcase3d): %v", openErr)
	}
	app.Screenshot("03-showcase3d-viewport-env-zh")

	// Show 3D Bake, Render & Export panel + Light Inspector!
	app.Post(func() {
		ed.SetEnvironmentPanelOpen(false)
		ed.SetBakeExport3DOpen(true)
		ed.SelectObject("sun")
	})
	app.Settle()
	if !app.Exists("id:bake-export-3d-panel") {
		t.Fatal("bake-export-3d-panel did not render")
	}
	app.Screenshot("04-bake-export-3d-panel-zh")

	// Open Material Editor to verify v4 PBR / Maps / Toon / RenderState UI + Light Inspector.
	var matErr error
	app.Post(func() {
		ed.SetBakeExport3DOpen(false)
		matErr = ed.NewMaterial()
	})
	app.Settle()
	if matErr != nil {
		t.Fatalf("NewMaterial: %v", matErr)
	}
	app.Screenshot("05-material-editor-v4-zh")
}
