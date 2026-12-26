package editor_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type editorLODModelResolver struct {
	models   map[string]*gltf.Document
	sidecars map[string]*importsettings.File
}

func (r *editorLODModelResolver) Model(path string) (*gltf.Document, error) {
	return r.models[path], nil
}

func (r *editorLODModelResolver) ImportSettings(path string) (*importsettings.File, error) {
	if r.sidecars == nil {
		return nil, nil
	}
	return r.sidecars[path], nil
}

func testTwoLODResolver(t *testing.T, ratio float32) (*editorLODModelResolver, uint64, uint64) {
	t.Helper()
	high, err := scenemodel.PrimitiveMesh(sceneformat.MeshSphere)
	if err != nil {
		t.Fatal(err)
	}
	low, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	toGLTF := func(name string, m render3d.Mesh) gltf.Mesh {
		return gltf.Mesh{
			Name: name,
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Positions:  m.Positions,
				Normals:    m.Normals,
				TexCoords0: m.UVs,
				Indices:    m.Indices,
				Material:   -1,
			}},
		}
	}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Nodes: []gltf.Node{
			{Name: "Pillar", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "Pillar_LOD1", Mesh: 1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Meshes: []gltf.Mesh{
			toGLTF("Pillar", high),
			toGLTF("Pillar_LOD1", low),
		},
	}
	res := &editorLODModelResolver{
		models: map[string]*gltf.Document{"models/pillar.glb": doc},
		sidecars: map[string]*importsettings.File{
			"models/pillar.glb": {
				Version: importsettings.CurrentVersion,
				Model: &importsettings.Model{
					LODs: []importsettings.ModelLOD{
						{MinScreenRatio: ratio},
						{MinScreenRatio: 0},
					},
				},
			},
		},
	}
	return res, uint64(len(high.Indices) / 3), uint64(len(low.Indices) / 3)
}

func hasFillText(d *core.Drawing, want string) bool {
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText && d.OpText(&op) == want {
			return true
		}
	}
	return false
}

// TestEditor3DViewportLODSwitchesAtDeclaredRatio verifies acceptance criterion 1:
// a model with two LODs switches at the declared screen-ratio threshold in the
// editor 3D viewport, updating the LOD badge drawn on the canvas, the RenderStats
// overlay, and the 3D inspector readout.
func TestEditor3DViewportLODSwitchesAtDeclaredRatio(t *testing.T) {
	const threshold float32 = 0.30
	resolver, highTris, lowTris := testTwoLODResolver(t, threshold)

	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "pillar", Name: "Pillar", Model: "models/pillar.glb"},
	)
	ed.ModelResolver = resolver
	ed.SelectObject("pillar")

	// Start near enough that projected screen ratio >= 0.30 -> LOD0.
	ed.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 0, 0},
		Yaw:      0,
		Pitch:    0,
		Distance: 3,
		FOV:      float32(math.Pi / 4),
		Near:     0.1,
		Far:      100,
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 720))

	if lv, ok := ed.ObjectLOD3D("pillar"); !ok || lv != 0 {
		t.Fatalf("near ObjectLOD3D(pillar) = (%d, %v), want (0, true)", lv, ok)
	}
	nearStats := ed.RenderStats3D()
	if nearStats.Triangles != highTris {
		t.Fatalf("near RenderStats.Triangles = %d, want %d", nearStats.Triangles, highTris)
	}
	if !hasFillText(app.Find("id:editor-viewport").Drawing, "LOD0") {
		t.Fatal("expected 3D viewport DrawOps to draw LOD0 label when close")
	}
	if txt := app.Find("id:viewport3d-render-stats").Text; !strings.Contains(txt, "pillar=LOD0") {
		t.Fatalf("viewport3d-render-stats = %q, want pillar=LOD0", txt)
	}
	if txt := app.Find("id:inspector-lod-active").Text; !strings.Contains(txt, "LOD 0") {
		t.Fatalf("inspector-lod-active = %q, want LOD 0", txt)
	}

	// Dolly camera back so projected screen ratio drops below 0.30 -> switches to LOD1.
	app.Post(func() {
		ed.Camera3D.Distance = 12
		ed.SetShowLODOverlay(true) // keep enabled
		// Trigger a revision update via camera wheel or explicit Zoom.
		ed.HandleViewport3DWheel(-1)
	})
	app.Settle()

	if lv, ok := ed.ObjectLOD3D("pillar"); !ok || lv != 1 {
		t.Fatalf("far ObjectLOD3D(pillar) = (%d, %v), want (1, true)", lv, ok)
	}
	farStats := ed.RenderStats3D()
	if farStats.Triangles != lowTris {
		t.Fatalf("far RenderStats.Triangles = %d, want %d", farStats.Triangles, lowTris)
	}
	if !hasFillText(app.Find("id:editor-viewport").Drawing, "LOD1") {
		t.Fatal("expected 3D viewport DrawOps to draw LOD1 label when far")
	}
	if txt := app.Find("id:viewport3d-render-stats").Text; !strings.Contains(txt, "pillar=LOD1") {
		t.Fatalf("viewport3d-render-stats = %q, want pillar=LOD1", txt)
	}
	if txt := app.Find("id:inspector-lod-active").Text; !strings.Contains(txt, "LOD 1") {
		t.Fatalf("inspector-lod-active = %q, want LOD 1", txt)
	}

	// Toggling the LOD overlay button hides the LOD badge on the canvas.
	app.Post(func() { ed.SetShowLODOverlay(false) })
	app.Settle()
	if ed.ShowLODOverlay {
		t.Fatal("ShowLODOverlay remained true after pressing toggle")
	}
	if hasFillText(app.Find("id:editor-viewport").Drawing, "LOD1") {
		t.Fatal("expected LOD1 label to be hidden when ShowLODOverlay is false")
	}

	// Toggling the Stats button hides the RenderStats HUD overlay.
	app.Post(func() { ed.SetShowRenderStats(false) })
	app.Settle()
	if ed.ShowRenderStats {
		t.Fatal("ShowRenderStats remained true after pressing toggle")
	}
}

// TestEditor3DViewportOccluderWallCullsAndDraws verifies acceptance criterion 2:
// an occluder wall culls objects behind it, RenderStats.Occluded reports them in
// the viewport HUD overlay, and the editor draws the occluder volume.
func TestEditor3DViewportOccluderWallCullsAndDraws(t *testing.T) {
	wallSize := [3]float32{12, 8, 1}
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{
			ID:       "wall",
			Name:     "Occluder Wall",
			PosZ:     -4,
			Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderBox, Size: &wallSize},
		},
		sceneformat.ObjectDoc{ID: "hidden_a", X: 0, Y: 0, PosZ: -10, Mesh: sceneformat.MeshBox},
		sceneformat.ObjectDoc{ID: "hidden_b", X: 1.5, Y: 0, PosZ: -12, Mesh: sceneformat.MeshSphere},
		sceneformat.ObjectDoc{ID: "front", X: 0, Y: 0, PosZ: -1, Mesh: sceneformat.MeshBox},
	)
	ed.Camera3D = editor.OrbitCamera3D{
		Target:   [3]float32{0, 0, -10},
		Yaw:      0,
		Pitch:    0,
		Distance: 15, // Eye at (0, 0, 5) looking down -Z through wall at z=-4
		FOV:      float32(math.Pi / 3),
		Near:     0.1,
		Far:      100,
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 720))

	stats := ed.RenderStats3D()
	if stats.Occluded != 2 {
		t.Fatalf("RenderStats3D().Occluded = %d, want 2 (stats=%s)", stats.Occluded, stats.Summary())
	}
	if !ed.ObjectOccluded3D("hidden_a") || !ed.ObjectOccluded3D("hidden_b") {
		t.Fatalf("expected hidden_a and hidden_b to be occluded, got (%v, %v)", ed.ObjectOccluded3D("hidden_a"), ed.ObjectOccluded3D("hidden_b"))
	}
	if ed.ObjectOccluded3D("front") {
		t.Fatal("front object in front of wall should not be occluded")
	}

	if txt := app.Find("id:viewport3d-render-stats").Text; !strings.Contains(txt, "Occluded: 2") {
		t.Fatalf("viewport3d-render-stats = %q, want Occluded: 2", txt)
	}
	if !hasFillText(app.Find("id:editor-viewport").Drawing, "OCC BOX") {
		t.Fatal("expected 3D viewport to draw OCC BOX occluder visualization")
	}

	// Toggling the Occluders toolbar button hides the occluder drawing.
	app.Post(func() { ed.SetShowOccluders(false) })
	app.Settle()
	if ed.ShowOccluders {
		t.Fatal("ShowOccluders remained true after pressing toggle")
	}
	if hasFillText(app.Find("id:editor-viewport").Drawing, "OCC BOX") {
		t.Fatal("expected OCC BOX visualization to hide when ShowOccluders is false")
	}

	// Editing an object's occluder through SetObjectOccluder supports Undo/Redo.
	if err := ed.SetObjectOccluder("front", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel, DoubleSided: true}); err != nil {
		t.Fatalf("SetObjectOccluder(front, model): %v", err)
	}
	if obj, _, _ := ed.FindObject("front"); obj.Occluder == nil || obj.Occluder.Mode != sceneformat.OccluderModel || !obj.Occluder.DoubleSided {
		t.Fatalf("front.Occluder after set = %+v", obj.Occluder)
	}
	if !ed.Undo() {
		t.Fatal("Undo SetObjectOccluder failed")
	}
	if obj, _, _ := ed.FindObject("front"); obj.Occluder != nil {
		t.Fatalf("front.Occluder after undo = %+v, want nil", obj.Occluder)
	}
}

// TestSetObjectMeshOccluder sets a mesh occluder through the editor: the node it names occludes without being drawn, changing only the node is an edit, one naming neither node nor model is refused, and the model it takes its node from cannot be removed while a mesh occluder without a model file of its own needs it.
func TestSetObjectMeshOccluder(t *testing.T) {
	resolver, _, _ := testTwoLODResolver(t, 0.30)
	resolver.models["models/proxy.glb"] = resolver.models["models/pillar.glb"]
	ed := newTest3DEditor(t, sceneformat.ObjectDoc{ID: "pillar", Name: "Pillar", Model: "models/pillar.glb"})
	ed.ModelResolver = resolver

	if err := ed.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh}); err == nil || !strings.Contains(err.Error(), "needs node or model") {
		t.Fatalf("SetObjectOccluder(mesh without node) = %v, want it refused", err)
	}
	if err := ed.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/proxy.glb", Node: "Pillar_LOD1"}); err != nil {
		t.Fatalf("SetObjectOccluder(mesh, Pillar_LOD1): %v", err)
	}
	if err := ed.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/proxy.glb", Node: "Pillar"}); err != nil {
		t.Fatalf("SetObjectOccluder(mesh, Pillar): %v", err)
	}
	if obj, _, _ := ed.FindObject("pillar"); obj == nil || obj.Occluder == nil || obj.Occluder.Node != "Pillar" {
		t.Fatalf("pillar occluder = %+v, want node Pillar", obj.Occluder)
	}
	if !ed.History.Undo() {
		t.Fatal("Undo of the node change failed")
	}
	if obj, _, _ := ed.FindObject("pillar"); obj.Occluder == nil || obj.Occluder.Node != "Pillar_LOD1" {
		t.Fatalf("pillar occluder after undo = %+v, want node Pillar_LOD1", obj.Occluder)
	}
	if !ed.History.Redo() {
		t.Fatal("Redo of the node change failed")
	}

	// With an occluder file of its own, the occluder no longer needs the object's model.
	if err := ed.SetObjectModel("pillar", ""); err != nil {
		t.Fatalf("SetObjectModel(pillar, \"\") with an occluder file: %v", err)
	}
	built, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D: %v", err)
	}
	if len(built.Occluders) != 1 || built.Occluders[0].Mode != sceneformat.OccluderMesh {
		t.Fatalf("Scene3D occluders = %+v, want one mesh occluder", built.Occluders)
	}
	for _, d := range built.Drawables {
		if d.Object == "pillar" {
			t.Fatalf("pillar draws %+v, want nothing once its model is removed", d)
		}
	}

	if err := ed.SetObjectModel("pillar", "models/pillar.glb"); err != nil {
		t.Fatalf("SetObjectModel(pillar): %v", err)
	}
	if err := ed.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Pillar"}); err != nil {
		t.Fatalf("SetObjectOccluder(mesh, own model node): %v", err)
	}
	if err := ed.SetObjectModel("pillar", ""); err == nil || !strings.Contains(err.Error(), "mesh occluder") {
		t.Fatalf("SetObjectModel(pillar, \"\") with an own-model mesh occluder = %v, want it refused", err)
	}
}

// TestSetInheritedObjectMeshOccluderRaisesVersion sets a mesh occluder on an object a version 3 scene inherits: the override raises the scene to version 4, which the mode needs, as setting it on a local object does, and Undo restores version 3.
func TestSetInheritedObjectMeshOccluderRaisesVersion(t *testing.T) {
	_, ed := setupOverrideProject(t, map[string]string{
		"scenes/level.scene.yaml": "version: 3\ninherits: scenes/base.scene.yaml\nlayers:\n  - name: ground\n",
	})
	if ed.ObjectOrigin("hero") != editor.ObjectInherited || ed.Doc.Version != 3 {
		t.Fatalf("hero origin %v in a version %d scene, want inherited in version 3", ed.ObjectOrigin("hero"), ed.Doc.Version)
	}
	occ := &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/proxy.glb"}
	if err := ed.SetObjectOccluder("hero", occ); err != nil {
		t.Fatalf("SetObjectOccluder(hero, mesh): %v", err)
	}
	if ov := ed.Doc.Overrides["hero"]; ed.Doc.Version != sceneformat.CurrentVersion || ov.Occluder == nil || ov.Occluder.Model != occ.Model {
		t.Fatalf("version %d, Overrides[hero].Occluder = %+v, want version %d and the mesh occluder", ed.Doc.Version, ov.Occluder, sceneformat.CurrentVersion)
	}
	if !ed.History.Undo() {
		t.Fatal("Undo of the mesh occluder override failed")
	}
	if ed.Doc.Version != 3 || ed.Doc.Overrides["hero"].Occluder != nil {
		t.Fatalf("after Undo version %d, Overrides[hero].Occluder = %+v, want version 3 and none", ed.Doc.Version, ed.Doc.Overrides["hero"].Occluder)
	}
}

func TestScene3DUnifiesLODsOccludersModelRemovalAndOrthoViewProj(t *testing.T) {
	// 1. Nil *Editor guard on SetObjectOccluder.
	var nilEd *editor.Editor
	if err := nilEd.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderBox}); err == nil {
		t.Fatal("nil Editor.SetObjectOccluder returned nil error")
	}

	// 2. Scene3D honors ModelResolver + ImportSettingsResolver AND rebuilds on SetObjectOccluder.
	resolver, _, _ := testTwoLODResolver(t, 0.30)
	ed := newTest3DEditor(t,
		sceneformat.ObjectDoc{ID: "pillar", Name: "Pillar", Model: "models/pillar.glb"},
	)
	ed.ModelResolver = resolver

	built1, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D initial: %v", err)
	}
	if len(built1.Drawables) == 0 || len(built1.Drawables[0].Parts) == 0 || len(built1.Drawables[0].Parts[0].LODs) != 2 {
		t.Fatalf("Scene3D did not load sidecar/sibling LODs via ModelResolver: drawables=%d", len(built1.Drawables))
	}
	if len(built1.Occluders) != 0 {
		t.Fatalf("initial Scene3D Occluders = %d, want 0", len(built1.Occluders))
	}

	if err := ed.SetObjectOccluder("pillar", &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}); err != nil {
		t.Fatalf("SetObjectOccluder(model): %v", err)
	}
	built2, err := ed.Scene3D()
	if err != nil {
		t.Fatalf("Scene3D after SetObjectOccluder: %v", err)
	}
	if built2 == built1 || len(built2.Occluders) != 1 {
		t.Fatalf("Scene3D did not rebuild occluders after SetObjectOccluder: same=%v occluders=%d", built2 == built1, len(built2.Occluders))
	}

	// 3. SetObjectModel(id, "") refuses to remove Model while model-mode Occluder is set.
	if err := ed.SetObjectModel("pillar", ""); err == nil || !strings.Contains(err.Error(), "model occluder") {
		t.Fatalf("SetObjectModel(pillar, \"\") with model occluder = %v, want model occluder error", err)
	}
	if err := ed.SetObjectOccluder("pillar", nil); err != nil {
		t.Fatalf("SetObjectOccluder(nil): %v", err)
	}
	if err := ed.SetObjectModel("pillar", ""); err != nil {
		t.Fatalf("SetObjectModel(pillar, \"\") after clearing occluder: %v", err)
	}

	// 4. OrbitCamera3D.ViewProj matches SceneCamera in orthographic mode and at vertical pitch.
	orthoCam := editor.OrbitCamera3D{
		Target:       [3]float32{0, 0, 0},
		Yaw:          0,
		Pitch:        float32(-math.Pi / 2),
		Distance:     10,
		Orthographic: true,
		FOV:          float32(math.Pi / 4),
		Near:         0.1,
		Far:          100,
	}
	gotVP := orthoCam.ViewProj(640, 360)
	wantVP := orthoCam.SceneCamera(640, 360).ViewProj()
	if gotVP != wantVP {
		t.Fatalf("OrbitCamera3D.ViewProj mismatch with SceneCamera in ortho/vertical pitch")
	}
	for i, v := range gotVP {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("ViewProj[%d] = %v is non-finite", i, v)
		}
	}
}
