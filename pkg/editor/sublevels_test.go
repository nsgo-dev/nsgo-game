package editor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func setupSubLevelProject(t *testing.T) (dir string, rootRaw, geoRaw, lightRaw []byte, ed *editor.Editor) {
	t.Helper()
	dir = t.TempDir()

	gameYAML := []byte("version: 2\nname: SubLevelTeam\nid: dev.example.sublevels\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")
	rootRaw = []byte(`# hand-kept persistent root comment
version: 4
name: Courtyard
dataLayers:
  - name: geo
    file: levels/level_geo.scene.yaml
  - name: lighting
    file: levels/level_lighting.layer.yaml
layers:
  - name: main
    objects:
      - id: player
        x: 0
        y: 0
        mesh: box
connections:
  - from: player
    event: scene.ping
    to: door
    handler: scene.hide
`)
	geoRaw = []byte(`# geometry sub-level
version: 4
layers:
  - name: main
    objects:
      - id: door
        x: 10
        y: 20
        mesh: box
`)
	lightRaw = []byte(`# lighting sub-level comment that must survive untouched saves
version: 4
layers:
  - name: main
    objects:
      - id: lamp
        x: 30
        y: 40
        mesh: sphere
`)

	mustWrite := func(rel string, data []byte) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("game.yaml", gameYAML)
	mustWrite("levels/root.scene.yaml", rootRaw)
	mustWrite("levels/level_geo.scene.yaml", geoRaw)
	mustWrite("levels/level_lighting.layer.yaml", lightRaw)

	var err error
	ed, err = editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectAssets = true
	if err := ed.OpenProject(filepath.Join(dir, "game.yaml")); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenScene("levels/root.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}
	return dir, rootRaw, geoRaw, lightRaw, ed
}

func TestSubLevelEditAndSaveLeavesUntouchedFilesByteForByteIdentical(t *testing.T) {
	dir, rootRaw, _, lightRaw, ed := setupSubLevelProject(t)

	if ed.HasUnsavedChanges() {
		t.Fatal("freshly opened multi-file scene should have no unsaved changes")
	}
	sls := ed.SubLevels()
	if len(sls) != 2 || sls[0].Name != "geo" || sls[1].Name != "lighting" {
		t.Fatalf("SubLevels = %+v, want [geo lighting]", sls)
	}
	if ed.ObjectSubLevel("player") != "" || ed.ObjectSubLevel("door") != "geo" || ed.ObjectSubLevel("lamp") != "lighting" {
		t.Fatalf("ObjectSubLevel mismatch: player=%q door=%q lamp=%q",
			ed.ObjectSubLevel("player"), ed.ObjectSubLevel("door"), ed.ObjectSubLevel("lamp"))
	}

	// Edit existing object in sub-level A ("geo") and place a new object into active sub-level "geo".
	if err := ed.MoveObject("door", 55, 66); err != nil {
		t.Fatalf("MoveObject(door): %v", err)
	}
	if err := ed.SetActiveSubLevel("geo"); err != nil {
		t.Fatalf("SetActiveSubLevel(geo): %v", err)
	}
	placedID, err := ed.PlaceObject("main", sceneformat.ObjectDoc{ID: "pillar", X: 12, Y: 34, Mesh: sceneformat.MeshCylinder})
	if err != nil {
		t.Fatalf("PlaceObject in active sub-level geo: %v", err)
	}
	if placedID != "pillar" || ed.ObjectSubLevel("pillar") != "geo" {
		t.Fatalf("placed object id=%q subLevel=%q, want pillar in geo", placedID, ed.ObjectSubLevel("pillar"))
	}

	// Only sub-level "geo" must be dirty; "lighting" and persistent root must remain clean.
	if !ed.SubLevelDirty("geo") {
		t.Fatal("geo sub-level should be dirty")
	}
	if ed.SubLevelDirty("lighting") {
		t.Fatal("lighting sub-level should NOT be dirty")
	}
	if ed.SceneDirty() {
		t.Fatal("persistent root scene should NOT be dirty")
	}
	if !ed.HasUnsavedChanges() {
		t.Fatal("HasUnsavedChanges should be true when a sub-level is dirty")
	}

	// Save writes ONLY modified sub-level A ("geo"); sub-level B and root stay byte-for-byte unchanged.
	if err := ed.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if ed.SubLevelDirty("geo") || ed.HasUnsavedChanges() {
		t.Fatal("all dirty flags should clear after Save")
	}

	gotRoot, err := os.ReadFile(filepath.Join(dir, "levels", "root.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotRoot, rootRaw) {
		t.Fatalf("persistent root file was modified on Save!\n--- want ---\n%s\n--- got ---\n%s", rootRaw, gotRoot)
	}

	gotLight, err := os.ReadFile(filepath.Join(dir, "levels", "level_lighting.layer.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotLight, lightRaw) {
		t.Fatalf("untouched sub-level B was modified on Save!\n--- want ---\n%s\n--- got ---\n%s", lightRaw, gotLight)
	}

	gotGeo, err := os.ReadFile(filepath.Join(dir, "levels", "level_geo.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotGeo), "id: pillar") || !strings.Contains(string(gotGeo), "x: 55") {
		t.Fatalf("saved sub-level A missing expected edits:\n%s", gotGeo)
	}

	// game check (assetcheck.Check) validates the saved multi-file project cleanly.
	report, err := assetcheck.Check(os.DirFS(dir))
	if err != nil {
		t.Fatalf("assetcheck.Check: %v", err)
	}
	if len(report.Problems) != 0 {
		t.Fatalf("assetcheck problems after Save = %v, want none", report.Problems)
	}
}

func TestSubLevelMoveObjectsUndoRedoAndDirtyTracking(t *testing.T) {
	_, _, _, _, ed := setupSubLevelProject(t)

	// Move "door" from "geo" -> "lighting".
	ed.SelectObject("door")
	if err := ed.MoveSelectedToSubLevel("lighting"); err != nil {
		t.Fatalf("MoveSelectedToSubLevel(lighting): %v", err)
	}
	if ed.ObjectSubLevel("door") != "lighting" {
		t.Fatalf("ObjectSubLevel(door) = %q, want lighting", ed.ObjectSubLevel("door"))
	}
	if !ed.SubLevelDirty("geo") || !ed.SubLevelDirty("lighting") {
		t.Fatalf("expected both geo and lighting dirty, got geo=%v lighting=%v", ed.SubLevelDirty("geo"), ed.SubLevelDirty("lighting"))
	}
	if ed.SceneDirty() {
		t.Fatal("persistent root should remain clean when moving between two sub-levels")
	}

	// Undo restores "door" back to "geo" and clears dirty flags on both sub-levels.
	if !ed.Undo() {
		t.Fatal("Undo returned false")
	}
	if ed.ObjectSubLevel("door") != "geo" {
		t.Fatalf("after Undo, ObjectSubLevel(door) = %q, want geo", ed.ObjectSubLevel("door"))
	}
	if ed.SubLevelDirty("geo") || ed.SubLevelDirty("lighting") || ed.HasUnsavedChanges() {
		t.Fatalf("after Undo, dirty flags should be clean: geo=%v lighting=%v unsaved=%v",
			ed.SubLevelDirty("geo"), ed.SubLevelDirty("lighting"), ed.HasUnsavedChanges())
	}

	// Redo moves "door" back to "lighting".
	if !ed.Redo() {
		t.Fatal("Redo returned false")
	}
	if ed.ObjectSubLevel("door") != "lighting" {
		t.Fatalf("after Redo, ObjectSubLevel(door) = %q, want lighting", ed.ObjectSubLevel("door"))
	}
	if !ed.SubLevelDirty("geo") || !ed.SubLevelDirty("lighting") {
		t.Fatal("after Redo, both geo and lighting should be dirty again")
	}

	// Move "door" from "lighting" into persistent root (""), then Undo back.
	if err := ed.MoveObjectsToSubLevel([]string{"door"}, ""); err != nil {
		t.Fatalf("MoveObjectsToSubLevel(persistent): %v", err)
	}
	if ed.ObjectSubLevel("door") != "" || !ed.SceneDirty() {
		t.Fatalf("expected door in persistent root with SceneDirty=true, got sub=%q dirty=%v", ed.ObjectSubLevel("door"), ed.SceneDirty())
	}
	if !ed.Undo() {
		t.Fatal("Undo persistent move returned false")
	}
	if ed.ObjectSubLevel("door") != "lighting" || ed.SceneDirty() {
		t.Fatalf("after Undo persistent move, sub=%q SceneDirty=%v", ed.ObjectSubLevel("door"), ed.SceneDirty())
	}
}

func TestSubLevelViewportVisibilityLoadedLockAndPanel(t *testing.T) {
	_, _, _, _, ed := setupSubLevelProject(t)

	// Toggle visibility off -> hidden in 2D and 3D viewports without dirtying YAML.
	if err := ed.SetSubLevelVisible("lighting", false); err != nil {
		t.Fatalf("SetSubLevelVisible(false): %v", err)
	}
	if ed.Built.Objects["lamp"] == nil || !ed.Built.Objects["lamp"].Hidden {
		t.Fatal("lamp should be Hidden=true in 2D BuiltScene")
	}
	s3d, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D: %v", err)
	}
	if s3d.Objects["lamp"] == nil || s3d.Objects["lamp"].Visible {
		t.Fatal("lamp should be Visible=false in 3D Scene3D")
	}
	if ed.SubLevelDirty("lighting") {
		t.Fatal("toggling viewport visibility must not dirty sub-level YAML")
	}

	// Toggle loaded off -> removed from both 2D BuiltScene and 3D Scene3D.
	if err := ed.SetSubLevelLoaded("lighting", false); err != nil {
		t.Fatalf("SetSubLevelLoaded(false): %v", err)
	}
	if ed.Built.Objects["lamp"] != nil {
		t.Fatal("unloaded sub-level object lamp should be absent from 2D BuiltScene")
	}
	s3d, err = ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D after unload: %v", err)
	}
	if s3d.Objects["lamp"] != nil {
		t.Fatal("unloaded sub-level object lamp should be absent from 3D Scene3D")
	}

	// Reloading restores lamp in 2D and 3D.
	if err := ed.SetSubLevelLoaded("lighting", true); err != nil {
		t.Fatalf("SetSubLevelLoaded(true): %v", err)
	}
	if ed.Built.Objects["lamp"] == nil {
		t.Fatal("reloaded lamp should be present in 2D BuiltScene")
	}
	s3d, err = ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D after reload: %v", err)
	}
	if s3d.Objects["lamp"] == nil {
		t.Fatal("reloaded lamp should be present in 3D Scene3D")
	}

	// Locking a sub-level marks its objects locked and blocks moves/placements into it.
	if err := ed.SetSubLevelLocked("geo", true); err != nil {
		t.Fatalf("SetSubLevelLocked(true): %v", err)
	}
	if !ed.ObjectLocked("door") {
		t.Fatal("ObjectLocked(door) should be true when geo sub-level is locked")
	}
	if err := ed.MoveObjectsToSubLevel([]string{"door"}, "lighting"); err == nil {
		t.Fatal("expected error moving object out of locked sub-level")
	}
	if err := ed.SetActiveSubLevel("geo"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.PlaceObject("main", sceneformat.ObjectDoc{ID: "blocked"}); err == nil {
		t.Fatal("expected error placing object into locked active sub-level")
	}

	// Dock panel toggle works cleanly.
	ed.SetWorldLayersPanelOpen(true)
	if !ed.WorldLayersPanelOpen() {
		t.Fatal("WorldLayersPanelOpen should be true")
	}
}

func TestSubLevelUniqueLayerNoPanicAndChildMoveBakesWorldTransform(t *testing.T) {
	dir := t.TempDir()
	gameYAML := []byte("version: 2\nname: UniqueLayer\nid: dev.example.uniquelayer\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")
	rootRaw := []byte(`version: 4
name: Root
dataLayers:
  - name: extras
    file: levels/extras.layer.yaml
layers:
  - name: main
    objects:
      - id: parent_box
        x: 100
        y: 50
        children:
          - id: child_box
            x: 20
            y: 10
`)
	extrasRaw := []byte(`version: 4
layers:
  - name: sub_only_layer
    objects:
      - id: sub_obj
        x: 10
        y: 20
        mesh: box
`)
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), gameYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "levels"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "levels", "root.scene.yaml"), rootRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "levels", "extras.layer.yaml"), extrasRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectAssets = true
	if err := ed.OpenProject(filepath.Join(dir, "game.yaml")); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenScene("levels/root.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}

	// Regression #1: sub_obj lives on sub_only_layer which does not exist in e.Doc.Layers (li == -1).
	// Selecting, snapping/dragging, and editing must not panic.
	ed.SelectObject("sub_obj")
	if err := ed.MoveObject("sub_obj", 42, 84); err != nil {
		t.Fatalf("MoveObject on sub-level-only layer: %v", err)
	}
	if err := ed.EditObjectDoc("sub_obj", "Rename", func(o *sceneformat.ObjectDoc) {
		o.Name = "RenamedSubObj"
	}); err != nil {
		t.Fatalf("EditObjectDoc on sub-level-only layer: %v", err)
	}
	if ed.SceneDirty() {
		t.Fatal("EditObjectDoc on sub-level object must not dirty persistent root scene")
	}

	// Regression #16: moving child_box out of parent_box into extras bakes parent world transform (120, 60),
	// and Undo restores exact local transform (20, 10) under parent_box.
	if err := ed.MoveObjectsToSubLevel([]string{"child_box"}, "extras"); err != nil {
		t.Fatalf("MoveObjectsToSubLevel(child_box): %v", err)
	}
	moved, _, _ := ed.FindObject("child_box")
	if moved == nil {
		t.Fatal("child_box missing after move to extras")
	}
	if moved.X != 120 || moved.Y != 60 {
		t.Fatalf("moved child_box world pos = (%v, %v), want (120, 60)", moved.X, moved.Y)
	}
	if !ed.History.Undo() {
		t.Fatal("Undo failed")
	}
	restored, _, _ := ed.FindObject("child_box")
	if restored == nil || restored.X != 20 || restored.Y != 10 {
		t.Fatalf("restored child_box local pos = (%v, %v), want (20, 10)", restored.X, restored.Y)
	}
}

func TestSubLevelLockedRejectsInspectorAndAPIMutationsAndRebuilds3D(t *testing.T) {
	_, _, _, _, ed := setupSubLevelProject(t)

	// Verify 3D viewport rebuilds when a sub-level object is edited via MoveObject3D / EditObjectDoc.
	s3dBefore, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D before: %v", err)
	}
	if s3dBefore.Objects["lamp"] == nil {
		t.Fatal("lamp missing from initial Scene3D")
	}
	if err := ed.MoveObject3D("lamp", 99, 12, 5); err != nil {
		t.Fatalf("MoveObject3D(lamp): %v", err)
	}
	s3dAfter, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D after edit: %v", err)
	}
	if got := s3dAfter.Objects["lamp"].Local.Pos.X; got != 99 {
		t.Fatalf("3D lamp Pos.X after MoveObject3D = %v, want 99", got)
	}

	// SaveDirtySubLevels directly clears dirty state and notifies (bumps Revision).
	revBefore := ed.Revision()
	n, err := ed.SaveDirtySubLevels()
	if err != nil {
		t.Fatalf("SaveDirtySubLevels: %v", err)
	}
	if n != 1 || ed.Revision() <= revBefore {
		t.Fatalf("SaveDirtySubLevels = (%d, rev=%d->%d), want (1, incremented)", n, revBefore, ed.Revision())
	}

	// Lock geo sub-level -> Inspector and API mutations must be rejected.
	if err := ed.SetSubLevelLocked("geo", true); err != nil {
		t.Fatalf("SetSubLevelLocked: %v", err)
	}
	if err := ed.EditObjectDoc("door", "Edit locked", func(o *sceneformat.ObjectDoc) { o.X = 500 }); err == nil {
		t.Fatal("EditObjectDoc must reject locked sub-level object")
	}
	if err := ed.SetComponentField("door", "door", "open", true); err == nil {
		t.Fatal("SetComponentField must reject locked sub-level object")
	}
	if err := ed.RemoveComponent("door", "door"); err == nil {
		t.Fatal("RemoveComponent must reject locked sub-level object")
	}
	if err := ed.MoveObject("door", 500, 500); err == nil {
		t.Fatal("MoveObject must reject locked sub-level object")
	}
	if err := ed.SetObjectName("door", "Blocked"); err == nil {
		t.Fatal("SetObjectName must reject locked sub-level object")
	}
}

func TestSubLevelUnloadedConnectionFieldObjectAndCollisionGuards(t *testing.T) {
	dir := t.TempDir()
	gameYAML := []byte("version: 2\nname: CrossRef\nid: dev.example.crossref\nappVersion: '1'\nwindow: {width: 640, height: 360}\n")
	rootRaw := []byte(`version: 4
name: Hub
dataLayers:
  - name: quest
    state: unloaded
    file: levels/quest.layer.yaml
  - name: missing
    file: levels/does_not_exist.layer.yaml
layers:
  - name: main
    objects:
      - id: lever
        components:
          switch: {}
connections:
  - from: lever
    event: pull
    to: gate
    handler: open
`)
	questRaw := []byte(`version: 4
layers:
  - name: main
    objects:
      - id: gate
        mesh: box
        components:
          gate:
            linkedSwitch: lever
`)
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), gameYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "levels"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "levels", "root.scene.yaml"), rootRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "levels", "quest.layer.yaml"), questRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pull"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "gate",
		Fields: []sceneformat.Field{{
			Name: "linkedSwitch",
			Kind: sceneformat.FieldObject,
		}},
		Handlers: []sceneformat.Handler{{Name: "open"}},
	}); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectAssets = true
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	if err := ed.OpenProject(filepath.Join(dir, "game.yaml")); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenScene("levels/root.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}

	// Regression #4 & #11: quest loads cleanly despite cross-sublevel FieldObject ref; missing reports LoadErr.
	var questInfo, missingInfo editor.SubLevelInfo
	for _, sl := range ed.SubLevels() {
		switch sl.Name {
		case "quest":
			questInfo = sl
		case "missing":
			missingInfo = sl
		}
	}
	if questInfo.LoadErr != "" {
		t.Fatalf("quest sub-level should load without error when ComponentRegistry is set, got %q", questInfo.LoadErr)
	}
	if missingInfo.LoadErr == "" {
		t.Fatal("missing sub-level should report non-empty LoadErr")
	}

	// Regression #10: placing an object with ID "gate" (owned by unloaded quest) must be rejected.
	if _, err := ed.PlaceObject("main", sceneformat.ObjectDoc{ID: "gate"}); err == nil {
		t.Fatal("expected duplicate ID error when placing object colliding with unloaded sub-level")
	}

	// Remove missing layer to verify #3 cleanly: Rebuild and Scene3D succeed while quest is unloaded
	// even though persistent root has a connection referencing gate in quest.
	ed.Doc.DataLayers = ed.Doc.DataLayers[:1]
	ed.Rebuild()
	if ed.BuildErr != nil {
		t.Fatalf("Rebuild with unloaded sub-level referenced by root connection failed: %v", ed.BuildErr)
	}
	if ed.Built == nil || ed.Built.Objects["gate"] != nil {
		t.Fatal("gate should be absent from Built while quest sub-level is unloaded")
	}
	s3d, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D with unloaded sub-level referenced by root connection failed: %v", err)
	}
	if s3d.Objects["gate"] != nil {
		t.Fatal("gate should be absent from Scene3D while quest sub-level is unloaded")
	}
}
