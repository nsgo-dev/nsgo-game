package editor_test

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func testMeshEditorAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: image.NewRGBA(image.Rect(0, 0, 128, 128)),
			Size:   core.Size{Width: 128, Height: 128},
		},
		Frames: map[string]sprite.Frame{
			"cape":  {Name: "cape", X: 0, Y: 0, W: 40, H: 60, Width: 40, Height: 60},
			"torso": {Name: "torso", X: 40, Y: 0, W: 24, H: 36, Width: 24, Height: 36},
		},
	}
}

func newCapeRigidEditor(t *testing.T) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, sceneformat.AtlasMap{"hero": testMeshEditorAtlas()})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.NewRig("cape_hero", "hero"); err != nil {
		t.Fatalf("NewRig: %v", err)
	}
	if err := ed.AddRigBone("cape1", "root", 0, 20, 0, 20); err != nil {
		t.Fatalf("AddRigBone cape1: %v", err)
	}
	if err := ed.AddRigBone("cape2", "cape1", 0, 20, 0, 20); err != nil {
		t.Fatalf("AddRigBone cape2: %v", err)
	}
	if err := ed.AddRigSlot("cape", "root", "", 1); err != nil {
		t.Fatalf("AddRigSlot cape: %v", err)
	}
	if err := ed.AddRigSkin("default"); err != nil {
		t.Fatalf("AddRigSkin default: %v", err)
	}
	if err := ed.AttachRigFrame("default", "cape", "cape", 20, 0); err != nil {
		t.Fatalf("AttachRigFrame cape: %v", err)
	}
	ed.SetRigCanvasSize(400, 300)
	ed.SelectRigSlot("cape")
	return ed
}

func assertWeightsNormalized(t *testing.T, m *skeletal.MeshAttachment) {
	t.Helper()
	nVerts := len(m.Vertices) / 2
	if len(m.Weights) != nVerts {
		t.Fatalf("len(Weights) = %d, want %d", len(m.Weights), nVerts)
	}
	for vi, ws := range m.Weights {
		if len(ws) == 0 || len(ws) > editor.RigMeshMaxWeights {
			t.Fatalf("vertex %d has %d weights, want [1, %d]", vi, len(ws), editor.RigMeshMaxWeights)
		}
		var sum float32
		for _, w := range ws {
			if math.IsNaN(float64(w.Weight)) || math.IsInf(float64(w.Weight), 0) || !(w.Weight > 0) {
				t.Fatalf("vertex %d has invalid weight %+v", vi, w)
			}
			if w.Weight == 0 && math.Signbit(float64(w.Weight)) {
				t.Fatalf("vertex %d has negative zero weight", vi)
			}
			sum += w.Weight
		}
		if !(math.Abs(float64(sum-1.0)) <= 1e-4) {
			t.Fatalf("vertex %d weights sum to %v, want 1.0 (%+v)", vi, sum, ws)
		}
	}
}

func TestRigConvertSpriteToMeshAndRoundTrip(t *testing.T) {
	ed := newCapeRigidEditor(t)
	rigidYAML, err := ed.SaveRigYAML()
	if err != nil {
		t.Fatalf("SaveRigYAML before convert: %v", err)
	}

	// Reject invalid conversion options.
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		Width: float32(math.NaN()),
	}); err == nil {
		t.Fatal("expected error for NaN Width")
	}
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		InteriorPoints: []math2d.Vec2{{X: 1.2, Y: 0.5}},
	}); err == nil {
		t.Fatal("expected error for out-of-range interior point")
	}

	// Convert with 1x1 boundary hull + 1 interior Steiner point -> 5 verts, 4 tris.
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX:        1,
		SubdivY:        1,
		InteriorPoints: []math2d.Vec2{{X: 0.5, Y: 0.5}},
	}); err != nil {
		t.Fatalf("ConvertRigAttachmentToMesh: %v", err)
	}
	mesh, ok := ed.RigMeshAttachment("default", "cape")
	if !ok {
		t.Fatal("RigMeshAttachment returned false after conversion")
	}
	if gotVerts := len(mesh.Vertices) / 2; gotVerts != 5 {
		t.Fatalf("got %d vertices, want 5", gotVerts)
	}
	if gotTris := len(mesh.Triangles) / 3; gotTris != 4 {
		t.Fatalf("got %d triangles, want 4", gotTris)
	}
	// Check exact normalized UVs [0..1], vertices relative to OriginX=20, OriginY=0, and initial slot bone weight.
	for i := range len(mesh.UVs) / 2 {
		u, v := mesh.UVs[2*i], mesh.UVs[2*i+1]
		if !(u >= 0) || !(u <= 1) || !(v >= 0) || !(v <= 1) {
			t.Fatalf("vertex %d UV (%v, %v) outside [0, 1]", i, u, v)
		}
		wantX := u*40 - 20
		wantY := v * 60
		if !(math.Abs(float64(mesh.Vertices[2*i]-wantX)) <= 1e-4) || !(math.Abs(float64(mesh.Vertices[2*i+1]-wantY)) <= 1e-4) {
			t.Fatalf("vertex %d = (%v,%v), want (%v,%v)", i, mesh.Vertices[2*i], mesh.Vertices[2*i+1], wantX, wantY)
		}
		if len(mesh.Weights[i]) != 1 || mesh.Weights[i][0].Bone != "root" || mesh.Weights[i][0].Weight != 1 {
			t.Fatalf("vertex %d initial weight = %+v, want [{root 1}]", i, mesh.Weights[i])
		}
	}
	assertWeightsNormalized(t, mesh)

	// Already a mesh -> refuse second conversion.
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{}); err == nil {
		t.Fatal("expected error converting slot that already has a mesh")
	}

	// Save YAML and reload via pkg/skeletal to verify full validation and runtime DeformedMesh parity.
	savedYAML, err := ed.SaveRigYAML()
	if err != nil {
		t.Fatalf("SaveRigYAML: %v", err)
	}
	loaded, err := skeletal.Load(savedYAML)
	if err != nil {
		t.Fatalf("skeletal.Load: %v\n%s", err, savedYAML)
	}
	skel := skeletal.NewSkeleton(loaded, testMeshEditorAtlas())
	verts, tris, ok := skel.DeformedMesh("cape", nil)
	if !ok || len(verts) != 10 || len(tris) != 12 {
		t.Fatalf("DeformedMesh = ok:%v verts:%d tris:%d", ok, len(verts), len(tris))
	}

	// Undo restores rigid attachment exactly, and Redo restores mesh.
	if !ed.Undo() {
		t.Fatal("Undo conversion returned false")
	}
	if _, hasMesh := ed.RigMeshAttachment("default", "cape"); hasMesh {
		t.Fatal("mesh still present after Undo")
	}
	afterUndoYAML, err := ed.SaveRigYAML()
	if err != nil {
		t.Fatalf("SaveRigYAML after Undo: %v", err)
	}
	if string(afterUndoYAML) != string(rigidYAML) {
		t.Fatalf("Undo did not restore rigid YAML:\ngot:\n%s\nwant:\n%s", afterUndoYAML, rigidYAML)
	}
	if !ed.Redo() {
		t.Fatal("Redo conversion returned false")
	}
	if m2, ok := ed.RigMeshAttachment("default", "cape"); !ok || len(m2.Vertices) != 10 {
		t.Fatalf("Redo did not restore 5-vertex mesh: ok=%v", ok)
	}

	// Also verify default grid subdivision (2x2 -> 9 verts, 8 tris).
	if !ed.Undo() {
		t.Fatal("Undo returned false")
	}
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{}); err != nil {
		t.Fatalf("ConvertRigAttachmentToMesh default grid: %v", err)
	}
	gridMesh, ok := ed.RigMeshAttachment("default", "cape")
	if !ok || len(gridMesh.Vertices)/2 != 9 || len(gridMesh.Triangles)/3 != 8 {
		t.Fatalf("default 2x2 grid = verts:%d tris:%d, want 9 verts 8 tris", len(gridMesh.Vertices)/2, len(gridMesh.Triangles)/3)
	}
}

func TestRigMeshVertexDragInsertDeleteTriangleUVAndDeformSync(t *testing.T) {
	ed := newCapeRigidEditor(t)
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX:        1,
		SubdivY:        1,
		InteriorPoints: []math2d.Vec2{{X: 0.5, Y: 0.5}},
	}); err != nil {
		t.Fatal(err)
	}

	// Add an animation with Deform keyframes so we verify insert/delete keep Deform arrays synchronized!
	if err := ed.AddRigAnimation("flutter", time.Second, true); err != nil {
		t.Fatal(err)
	}
	initDeform := []float32{0, 0, 1, 2, 3, 4, 5, 6, 7, 8}
	if err := ed.KeyRigSlotDeform("flutter", "cape", 500*time.Millisecond, initDeform, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatalf("KeyRigSlotDeform: %v", err)
	}
	// Return to Setup (Bind Pose) mode for geometry editing.
	if err := ed.SelectRigAnimation(""); err != nil {
		t.Fatal(err)
	}
	ed.SetRigTool(editor.RigToolMeshEdit)

	// 1. Interactive vertex drag in Setup mode + zero-delta drag early-out + cancel before programmatic edit.
	v4Pos, ok := ed.RigMeshVertexCanvasPos("cape", 4)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos(4) = false")
	}
	histBefore := ed.History.Index()
	if h := ed.BeginRigDrag(v4Pos.X, v4Pos.Y); h != editor.RigHandleMeshVertex {
		t.Fatalf("BeginRigDrag(v4) = %v, want RigHandleMeshVertex", h)
	}
	// Zero-delta drag (return to start) must push 0 undo entries.
	ed.UpdateRigDrag(v4Pos.X+10, v4Pos.Y+10)
	ed.UpdateRigDrag(v4Pos.X, v4Pos.Y)
	if ed.EndRigDrag() {
		t.Fatal("zero-delta EndRigDrag returned true, want false")
	}
	if ed.History.Index() != histBefore {
		t.Fatalf("zero-delta drag pushed undo entry: %d -> %d", histBefore, ed.History.Index())
	}

	// Real single-vertex drag by (+10, -6) canvas pts (zoom=2 -> (+5, -3) world/local units).
	if h := ed.BeginRigDrag(v4Pos.X, v4Pos.Y); h != editor.RigHandleMeshVertex {
		t.Fatalf("BeginRigDrag(v4) = %v, want RigHandleMeshVertex", h)
	}
	ed.UpdateRigDrag(v4Pos.X+10, v4Pos.Y-6)
	if !ed.EndRigDrag() {
		t.Fatal("EndRigDrag returned false")
	}
	if ed.History.Index() != histBefore+1 {
		t.Fatalf("history index = %d, want %d", ed.History.Index(), histBefore+1)
	}
	m, _ := ed.RigMeshAttachment("default", "cape")
	if !(math.Abs(float64(m.Vertices[8]-5)) <= 1e-3) || !(math.Abs(float64(m.Vertices[9]-27)) <= 1e-3) {
		t.Fatalf("dragged v4 = (%v,%v), want (5,27)", m.Vertices[8], m.Vertices[9])
	}

	// Multi-vertex drag: select vertices 0 and 1, drag vertex 0 by (+4, +2) canvas pts -> (+2, +1) world.
	ed.SelectRigMeshVertices([]int{0, 1})
	v0Pos, _ := ed.RigMeshVertexCanvasPos("cape", 0)
	if h := ed.BeginRigDrag(v0Pos.X, v0Pos.Y); h != editor.RigHandleMeshVertex {
		t.Fatalf("multi BeginRigDrag = %v", h)
	}
	ed.UpdateRigDrag(v0Pos.X+4, v0Pos.Y+2)
	if !ed.EndRigDrag() {
		t.Fatal("multi EndRigDrag = false")
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	if !(math.Abs(float64(m.Vertices[0]-(-18))) <= 1e-3) || !(math.Abs(float64(m.Vertices[1]-1)) <= 1e-3) ||
		!(math.Abs(float64(m.Vertices[2]-22)) <= 1e-3) || !(math.Abs(float64(m.Vertices[3]-1)) <= 1e-3) {
		t.Fatalf("multi-drag v0=(%v,%v) v1=(%v,%v), want (-18,1) and (22,1)", m.Vertices[0], m.Vertices[1], m.Vertices[2], m.Vertices[3])
	}

	// Active drag must cancel cleanly before a programmatic edit (SetMeshVertexUV).
	v0Pos, _ = ed.RigMeshVertexCanvasPos("cape", 0)
	if h := ed.BeginRigDrag(v0Pos.X, v0Pos.Y); h != editor.RigHandleMeshVertex {
		t.Fatalf("BeginRigDrag before programmatic edit = %v", h)
	}
	ed.UpdateRigDrag(v0Pos.X+30, v0Pos.Y+30)
	if err := ed.SetMeshVertexUV("default", "cape", 0, 0.1, 0.2); err != nil {
		t.Fatalf("SetMeshVertexUV: %v", err)
	}
	if ed.DraggingRig() != editor.RigHandleNone {
		t.Fatal("active drag was not cancelled before programmatic edit")
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	// Vertex 0 position must be pre-drag (-18, 1), NOT (+30,+30) dragged!
	if !(math.Abs(float64(m.Vertices[0]-(-18))) <= 1e-3) || !(math.Abs(float64(m.UVs[0]-0.1)) <= 1e-4) || !(math.Abs(float64(m.UVs[1]-0.2)) <= 1e-4) {
		t.Fatalf("after cancelled drag + UV edit: pos=(%v,%v) uv=(%v,%v)", m.Vertices[0], m.Vertices[1], m.UVs[0], m.UVs[1])
	}

	// Reject NaN/Inf and out-of-bounds UV/vertex edits.
	if err := ed.SetMeshVertexUV("default", "cape", 0, float32(math.Inf(1)), 0); err == nil {
		t.Fatal("expected error for Inf UV")
	}
	if err := ed.MoveRigMeshVertex("default", "cape", 99, 0, 0); err == nil {
		t.Fatal("expected error for out-of-bounds vertex index")
	}
	if err := ed.MoveRigMeshVertex("default", "cape", 0, float32(math.NaN()), 0); err == nil {
		t.Fatal("expected error for NaN vertex coordinate")
	}

	// 2. Insert vertex inside mesh -> syncs SlotTimeline.Deform across animations and stays loadable!
	insIdx, err := ed.InsertRigMeshVertex("default", "cape", 0, 10)
	if err != nil {
		t.Fatalf("InsertRigMeshVertex: %v", err)
	}
	if insIdx != 5 {
		t.Fatalf("InsertRigMeshVertex returned %d, want 5", insIdx)
	}
	defKeys := ed.RigData().Animations["flutter"].Slots["cape"].Deform
	if len(defKeys) != 1 || len(defKeys[0].Offsets) != 12 {
		t.Fatalf("after insert, deform offsets len = %d, want 12", len(defKeys[0].Offsets))
	}
	if saved, err := ed.SaveRigYAML(); err != nil {
		t.Fatalf("SaveRigYAML after insert: %v", err)
	} else if _, err := skeletal.Load(saved); err != nil {
		t.Fatalf("skeletal.Load after insert: %v", err)
	}

	// Split edge (2, 3) at midpoint -> 7 vertices, deform offsets len 14.
	splitIdx, err := ed.SplitRigMeshEdge("default", "cape", 2, 3, 0.5)
	if err != nil {
		t.Fatalf("SplitRigMeshEdge: %v", err)
	}
	if splitIdx != 6 {
		t.Fatalf("SplitRigMeshEdge returned %d, want 6", splitIdx)
	}
	defKeys = ed.RigData().Animations["flutter"].Slots["cape"].Deform
	if len(defKeys[0].Offsets) != 14 {
		t.Fatalf("after edge split, deform offsets len = %d, want 14", len(defKeys[0].Offsets))
	}

	// 3. Delete interior vertex 4 -> fills hole, remaps indices, syncs deform offsets back to 12!
	if err := ed.DeleteRigMeshVertex("default", "cape", 4); err != nil {
		t.Fatalf("DeleteRigMeshVertex(4): %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	if len(m.Vertices)/2 != 6 || len(m.Triangles) < 3 {
		t.Fatalf("after delete(4): verts=%d tris=%d", len(m.Vertices)/2, len(m.Triangles)/3)
	}
	defKeys = ed.RigData().Animations["flutter"].Slots["cape"].Deform
	if len(defKeys[0].Offsets) != 12 {
		t.Fatalf("after delete(4), deform offsets len = %d, want 12", len(defKeys[0].Offsets))
	}
	if saved, err := ed.SaveRigYAML(); err != nil {
		t.Fatalf("SaveRigYAML after delete: %v", err)
	} else if _, err := skeletal.Load(saved); err != nil {
		t.Fatalf("skeletal.Load after delete: %v", err)
	}

	// 4. Triangle editing & RetriangulateMesh + validation.
	triCountBefore := len(m.Triangles) / 3
	if err := ed.RemoveMeshTriangle("default", "cape", 0); err != nil {
		t.Fatalf("RemoveMeshTriangle: %v", err)
	}
	m2, _ := ed.RigMeshAttachment("default", "cape")
	if len(m2.Triangles)/3 != triCountBefore-1 {
		t.Fatalf("after RemoveMeshTriangle: got %d tris, want %d", len(m2.Triangles)/3, triCountBefore-1)
	}
	// Re-add the removed triangle with reversed winding (should normalize and succeed).
	t0, t1, t2 := int(m.Triangles[0]), int(m.Triangles[1]), int(m.Triangles[2])
	if err := ed.AddMeshTriangle("default", "cape", t0, t2, t1); err != nil {
		t.Fatalf("AddMeshTriangle: %v", err)
	}
	// Duplicate triangle must be rejected.
	if err := ed.AddMeshTriangle("default", "cape", t0, t1, t2); err == nil {
		t.Fatal("expected error adding duplicate triangle")
	}
	// Degenerate triangle (duplicate vertex index) must be rejected.
	if err := ed.AddMeshTriangle("default", "cape", 0, 0, 1); err == nil {
		t.Fatal("expected error adding degenerate triangle")
	}
	// Out-of-bounds triangle index must be rejected.
	if err := ed.AddMeshTriangle("default", "cape", 0, 1, 99); err == nil {
		t.Fatal("expected error adding out-of-bounds triangle")
	}
	if err := ed.RetriangulateMesh("default", "cape"); err != nil {
		t.Fatalf("RetriangulateMesh: %v", err)
	}

	// 5. Deleting down to 3 vertices works; deleting the 3rd vertex is refused!
	for {
		cur, _ := ed.RigMeshAttachment("default", "cape")
		if len(cur.Vertices)/2 <= 3 {
			break
		}
		if err := ed.DeleteRigMeshVertex("default", "cape", len(cur.Vertices)/2-1); err != nil {
			t.Fatalf("DeleteRigMeshVertex down to 3: %v", err)
		}
	}
	if err := ed.DeleteRigMeshVertex("default", "cape", 0); err == nil {
		t.Fatal("expected error deleting vertex when only 3 vertices remain")
	}
	// Undo restores vertex count cleanly.
	if !ed.Undo() {
		t.Fatal("Undo after delete returned false")
	}
	if cur, _ := ed.RigMeshAttachment("default", "cape"); len(cur.Vertices)/2 != 4 {
		t.Fatalf("after Undo, verts = %d, want 4", len(cur.Vertices)/2)
	}
}

func TestRigMeshBoneBindingAutoWeightsPaintSmoothAndHeatmap(t *testing.T) {
	ed := newCapeRigidEditor(t)
	// Add 3 extra bones (total 6 bones > MaxVertexWeights=4) to prove top-4 truncation + sum=1 normalization!
	if err := ed.AddRigBone("cape3", "cape2", 0, 15, 0, 15); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigBone("left_wing", "root", -18, 10, 0, 12); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigBone("right_wing", "root", 18, 10, 0, 12); err != nil {
		t.Fatal(err)
	}
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX: 2,
		SubdivY: 3,
	}); err != nil {
		t.Fatal(err)
	}

	// Bind and unbind bones explicitly.
	if err := ed.BindRigMeshBone("default", "cape", "cape1"); err != nil {
		t.Fatalf("BindRigMeshBone: %v", err)
	}
	if err := ed.BindRigMeshBone("default", "cape", "cape2"); err != nil {
		t.Fatalf("BindRigMeshBone: %v", err)
	}
	bound := ed.RigMeshBoundBones("default", "cape")
	if len(bound) != 3 {
		t.Fatalf("bound bones = %v, want 3 (cape1, cape2, root)", bound)
	}

	// Auto-bind across all 6 bones: top-4 normalized weights summing to 1.0!
	allBones := []string{"root", "cape1", "cape2", "cape3", "left_wing", "right_wing"}
	if err := ed.AutoBindMeshWeights("default", "cape", allBones); err != nil {
		t.Fatalf("AutoBindMeshWeights: %v", err)
	}
	m, _ := ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)

	// Bottom center vertex (y=60, x=0) should have strictly higher cape2+cape3 weight than top center vertex (y=0, x=0).
	weightOf := func(ws []skeletal.MeshWeight, bone string) float32 {
		for _, w := range ws {
			if w.Bone == bone {
				return w.Weight
			}
		}
		return 0
	}
	topIdx := 1     // (0, 0)
	bottomIdx := 10 // (0, 60)
	topRoot := weightOf(m.Weights[topIdx], "root")
	botRoot := weightOf(m.Weights[bottomIdx], "root")
	if !(topRoot > botRoot) {
		t.Fatalf("expected top vertex root weight (%v) > bottom vertex root weight (%v)", topRoot, botRoot)
	}

	// Unbind cape3 -> no vertex references cape3 and all weights stay normalized.
	if err := ed.UnbindRigMeshBone("default", "cape", "cape3"); err != nil {
		t.Fatalf("UnbindRigMeshBone: %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)
	for vi, ws := range m.Weights {
		if !(weightOf(ws, "cape3") <= 0) {
			t.Fatalf("vertex %d still references unbound bone cape3: %+v", vi, ws)
		}
	}

	// Paint brush stroke: multiple dabs coalesce into ONE undo command!
	ed.SetRigTool(editor.RigToolWeightPaint)
	if err := ed.SetRigWeightBrush(editor.RigWeightBrushConfig{
		Mode:     editor.RigBrushPaintWeight,
		Radius:   25,
		Strength: 0.6,
	}); err != nil {
		t.Fatalf("SetRigWeightBrush: %v", err)
	}
	if err := ed.SetRigWeightBone("cape2"); err != nil {
		t.Fatalf("SetRigWeightBone: %v", err)
	}

	// Zero-delta stroke far outside mesh -> pushes 0 undo entries.
	histBefore := ed.History.Index()
	if err := ed.BeginRigWeightStroke("default", "cape", "cape2"); err != nil {
		t.Fatalf("BeginRigWeightStroke: %v", err)
	}
	if ed.PaintRigWeightAt(5, 5) {
		t.Fatal("PaintRigWeightAt far outside mesh reported changed=true")
	}
	if ed.EndRigWeightStroke() {
		t.Fatal("zero-delta EndRigWeightStroke returned true")
	}
	if ed.History.Index() != histBefore {
		t.Fatalf("zero-delta weight stroke pushed undo entry: %d -> %d", histBefore, ed.History.Index())
	}

	// Multi-dab paint stroke on top vertex -> raises cape2 weight and pushes 1 undo step.
	topCanvas, ok := ed.RigMeshVertexCanvasPos("cape", topIdx)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos(topIdx) = false")
	}
	beforeTopCape2 := weightOf(m.Weights[topIdx], "cape2")
	if err := ed.BeginRigWeightStroke("default", "cape", "cape2"); err != nil {
		t.Fatal(err)
	}
	if !ed.IsDragging() {
		t.Fatal("IsDragging() = false during active weight paint stroke")
	}
	if !ed.PaintRigWeightAt(topCanvas.X, topCanvas.Y) {
		t.Fatal("PaintRigWeightAt(top) returned false")
	}
	ed.PaintRigWeightAt(topCanvas.X+2, topCanvas.Y+2)
	if !ed.EndRigWeightStroke() {
		t.Fatal("EndRigWeightStroke returned false")
	}
	if ed.History.Index() != histBefore+1 {
		t.Fatalf("multi-dab stroke pushed %d undo entries, want 1", ed.History.Index()-histBefore)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)
	afterTopCape2 := weightOf(m.Weights[topIdx], "cape2")
	if !(afterTopCape2 > beforeTopCape2) {
		t.Fatalf("paint stroke did not increase cape2 weight on top vertex: %v -> %v", beforeTopCape2, afterTopCape2)
	}

	// Smooth brush stroke reduces sharp contrast between adjacent vertices in one undo step.
	if err := ed.SetRigWeightBrush(editor.RigWeightBrushConfig{
		Mode:     editor.RigBrushSmoothWeight,
		Radius:   35,
		Strength: 0.5,
	}); err != nil {
		t.Fatal(err)
	}
	histBeforeSmooth := ed.History.Index()
	if err := ed.BeginRigWeightStroke("default", "cape", "cape2"); err != nil {
		t.Fatal(err)
	}
	ed.PaintRigWeightAt(topCanvas.X, topCanvas.Y)
	if !ed.EndRigWeightStroke() {
		t.Fatal("smooth EndRigWeightStroke returned false")
	}
	if ed.History.Index() != histBeforeSmooth+1 {
		t.Fatalf("smooth stroke pushed %d undo entries, want 1", ed.History.Index()-histBeforeSmooth)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)

	// CancelRigWeightStroke restores exact pre-stroke state without touching history.
	beforeCancelYAML, _ := ed.SaveRigYAML()
	histBeforeCancel := ed.History.Index()
	if err := ed.SetRigWeightBrush(editor.RigWeightBrushConfig{
		Mode:     editor.RigBrushSubtractWeight,
		Radius:   40,
		Strength: 0.9,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.BeginRigWeightStroke("default", "cape", "cape2"); err != nil {
		t.Fatal(err)
	}
	ed.PaintRigWeightAt(topCanvas.X, topCanvas.Y)
	if !ed.CancelRigWeightStroke() {
		t.Fatal("CancelRigWeightStroke returned false")
	}
	if ed.History.Index() != histBeforeCancel {
		t.Fatalf("CancelRigWeightStroke changed history: %d -> %d", histBeforeCancel, ed.History.Index())
	}
	afterCancelYAML, _ := ed.SaveRigYAML()
	if string(afterCancelYAML) != string(beforeCancelYAML) {
		t.Fatal("CancelRigWeightStroke did not restore exact pre-stroke YAML")
	}

	// Verify active weight stroke cancels cleanly on Undo, mode switch, OpenDemo, and SaveRigYAML.
	if err := ed.BeginRigWeightStroke("default", "cape", "cape2"); err != nil {
		t.Fatal(err)
	}
	ed.PaintRigWeightAt(topCanvas.X, topCanvas.Y)
	if _, err := ed.SaveRigYAML(); err != nil {
		t.Fatal(err)
	}
	if ed.RigWeightStrokeActive() {
		t.Fatal("SaveRigYAML did not cancel active weight stroke")
	}

	// Render bone-weight heatmap overlay on DrawRigViewport and confirm fill ops are emitted.
	d := core.NewDrawing(nil)
	ed.DrawRigViewport(d, core.Size{Width: 400, Height: 300})
	fillCount := 0
	for _, op := range d.Ops {
		if op.Kind == core.DrawFill {
			fillCount++
		}
	}
	if fillCount < 12 {
		t.Fatalf("DrawRigViewport with weight heatmap emitted only %d fill ops", fillCount)
	}

	// Verify RenameRigBone updates mesh weights and DeleteRigBone refuses deleting a weighted bone.
	if err := ed.RenameRigBone("cape2", "cape_mid"); err != nil {
		t.Fatalf("RenameRigBone: %v", err)
	}
	if err := ed.DeleteRigBone("cape_mid"); err == nil {
		t.Fatal("DeleteRigBone allowed deleting bone still weighted by mesh")
	}
	if saved, err := ed.SaveRigYAML(); err != nil {
		t.Fatalf("SaveRigYAML after weight edits: %v", err)
	} else if _, err := skeletal.Load(saved); err != nil {
		t.Fatalf("skeletal.Load after weight edits: %v", err)
	}

	// OpenDemo during active stroke cancels cleanly and closes rig.
	if err := ed.BeginRigWeightStroke("default", "cape", "cape_mid"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDemo(); err != nil {
		t.Fatalf("OpenDemo: %v", err)
	}
	if ed.RigOpen() || ed.RigWeightStrokeActive() {
		t.Fatal("OpenDemo left rig or weight stroke active")
	}
}

func TestRigFFDDeformKeyframingSaveReloadAndRuntimeEvaluation(t *testing.T) {
	ed := newCapeRigidEditor(t)
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX:        1,
		SubdivY:        1,
		InteriorPoints: []math2d.Vec2{{X: 0.5, Y: 0.5}},
	}); err != nil {
		t.Fatal(err)
	}
	// Assign multi-bone weights so we verify world->rest inverse skinning with rotated bones!
	if err := ed.AutoBindMeshWeights("default", "cape", []string{"root", "cape1", "cape2"}); err != nil {
		t.Fatal(err)
	}

	// Create an animation that rotates cape1 and cape2 over 1s!
	if err := ed.AddRigAnimation("wave", time.Second, true); err != nil {
		t.Fatal(err)
	}
	if err := ed.KeyRigBoneRotate("wave", "cape1", 0, 0, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}
	if err := ed.KeyRigBoneRotate("wave", "cape1", time.Second, 0.8, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}
	if err := ed.KeyRigBoneRotate("wave", "cape2", 0, 0, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}
	if err := ed.KeyRigBoneRotate("wave", "cape2", time.Second, 0.6, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}

	// Seek to t = 0.25s in Animate mode.
	targetTime := 250 * time.Millisecond
	ed.SeekRig(targetTime)
	ed.SetRigTool(editor.RigToolMeshEdit)

	// Record initial world position of vertex 3 (bottom-right corner) at t = 0.25s.
	vIdx := 3
	startCanvas, ok := ed.RigMeshVertexCanvasPos("cape", vIdx)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos(3) = false")
	}
	startWX, startWY := ed.RigCanvasToWorld(startCanvas.X, startCanvas.Y)

	// Drag deformed vertex 3 by (+16, -10) canvas pts -> (+8, -5) world units at zoom=2!
	if h := ed.BeginRigDrag(startCanvas.X, startCanvas.Y); h != editor.RigHandleMeshDeform {
		t.Fatalf("BeginRigDrag in animate mode = %v, want RigHandleMeshDeform", h)
	}
	ed.UpdateRigDrag(startCanvas.X+16, startCanvas.Y-10)
	if !ed.EndRigDrag() {
		t.Fatal("EndRigDrag FFD returned false")
	}

	// Verify SlotTimeline.Deform keyframe recorded at 250ms!
	tl := ed.RigData().Animations["wave"].Slots["cape"]
	if len(tl.Deform) != 1 || tl.Deform[0].Time != targetTime {
		t.Fatalf("SlotTimeline.Deform = %+v, want 1 keyframe at %v", tl.Deform, targetTime)
	}

	// Save .skel.yaml to disk, reload via pkg/skeletal, evaluate at t = 0.25s, and verify exact deformed world position!
	tmpPath := filepath.Join(t.TempDir(), "cape_ffd.skel.yaml")
	if err := ed.SaveRigFile(tmpPath); err != nil {
		t.Fatalf("SaveRigFile: %v", err)
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	reloaded, err := skeletal.Load(raw)
	if err != nil {
		t.Fatalf("skeletal.Load(saved FFD): %v\n%s", err, raw)
	}
	gameSkel := skeletal.NewSkeleton(reloaded, testMeshEditorAtlas())
	if err := gameSkel.Play("wave", true); err != nil {
		t.Fatalf("gameSkel.Play: %v", err)
	}
	gameSkel.Update(targetTime)
	gotVerts, _, ok := gameSkel.DeformedMesh("cape", nil)
	if !ok {
		t.Fatal("reloaded DeformedMesh returned ok=false")
	}
	wantWX := startWX + 8
	wantWY := startWY - 5
	gotWX := gotVerts[2*vIdx]
	gotWY := gotVerts[2*vIdx+1]
	if !(math.Abs(float64(gotWX-wantWX)) <= 1e-2) || !(math.Abs(float64(gotWY-wantWY)) <= 1e-2) {
		t.Fatalf("reloaded deformed vertex %d at t=0.25s = (%v, %v), want (%v, %v)", vIdx, gotWX, gotWY, wantWX, wantWY)
	}

	// Verify mode switch (Animate -> Setup) cancels any in-progress FFD drag cleanly.
	curCanvas, _ := ed.RigMeshVertexCanvasPos("cape", vIdx)
	if h := ed.BeginRigDrag(curCanvas.X, curCanvas.Y); h != editor.RigHandleMeshDeform {
		t.Fatalf("second BeginRigDrag = %v", h)
	}
	ed.UpdateRigDrag(curCanvas.X+40, curCanvas.Y+40)
	if err := ed.SelectRigAnimation(""); err != nil {
		t.Fatalf("SelectRigAnimation setup switch: %v", err)
	}
	if ed.DraggingRig() != editor.RigHandleNone {
		t.Fatal("mode switch Setup <-> Animate did not cancel FFD drag")
	}

	// Switch back to Animate mode, verify ResetRigDeformVertices and ClearRigDeformKeyframe + Undo/Redo!
	if err := ed.SelectRigAnimation("wave"); err != nil {
		t.Fatal(err)
	}
	ed.SeekRig(targetTime)
	if err := ed.ResetRigDeformVertices("wave", "cape", targetTime, []int{vIdx}); err != nil {
		t.Fatalf("ResetRigDeformVertices: %v", err)
	}
	// After resetting the only moved vertex, offsets collapse to nil (undeformed).
	if got := ed.RigData().Animations["wave"].Slots["cape"].Deform[0].Offsets; len(got) != 0 {
		t.Fatalf("after ResetRigDeformVertices, offsets = %v, want empty", got)
	}
	if err := ed.ClearRigDeformKeyframe("wave", "cape", targetTime); err != nil {
		t.Fatalf("ClearRigDeformKeyframe: %v", err)
	}
	if _, hasSlot := ed.RigData().Animations["wave"].Slots["cape"]; hasSlot {
		t.Fatal("expected empty SlotTimeline removed after ClearRigDeformKeyframe")
	}

	// Undo ClearRigDeformKeyframe + Undo ResetRigDeformVertices restores exact FFD keyframe!
	if !ed.Undo() {
		t.Fatal("Undo ClearRigDeformKeyframe failed")
	}
	if !ed.Undo() {
		t.Fatal("Undo ResetRigDeformVertices failed")
	}
	restoredTL := ed.RigData().Animations["wave"].Slots["cape"]
	if len(restoredTL.Deform) != 1 || len(restoredTL.Deform[0].Offsets) != 10 {
		t.Fatalf("restored deform key = %+v, want 10 floats", restoredTL.Deform)
	}
}

func TestRigMeshUIPanelControlsAndEscapeCancelsStroke(t *testing.T) {
	ed := newCapeRigidEditor(t)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 820))

	// Switch to Mesh tab and convert rigid attachment via UI button.
	app.Press("id:rig-tab-mesh")
	app.Settle()
	app.Press("id:rig-mesh-convert")
	app.Settle()

	if _, ok := ed.RigMeshAttachment("default", "cape"); !ok {
		t.Fatal("pressing rig-mesh-convert did not create mesh attachment")
	}

	// Pressing rig-mesh-insert-vertex twice consecutively on the default 2x2 mesh must succeed both times!
	app.Press("id:rig-mesh-insert-vertex")
	app.Settle()
	if m, ok := ed.RigMeshAttachment("default", "cape"); !ok || len(m.Vertices)/2 != 10 {
		t.Fatalf("after 1st UI insert vertex: ok=%v verts=%d, want 10", ok, len(m.Vertices)/2)
	}
	if err := ed.RigError(); err != nil {
		t.Fatalf("RigError after 1st UI insert vertex: %v", err)
	}
	app.Press("id:rig-mesh-insert-vertex")
	app.Settle()
	if m, ok := ed.RigMeshAttachment("default", "cape"); !ok || len(m.Vertices)/2 != 11 {
		t.Fatalf("after 2nd UI insert vertex: ok=%v verts=%d, want 11", ok, len(m.Vertices)/2)
	}
	if err := ed.RigError(); err != nil {
		t.Fatalf("RigError after 2nd UI insert vertex: %v", err)
	}

	// Trigger Auto Weights and switch to Weight Paint tool via UI buttons.
	app.Press("id:rig-weight-auto")
	app.Settle()
	app.Press("id:rig-tool-weights")
	app.Settle()
	if ed.RigTool() != editor.RigToolWeightPaint {
		t.Fatalf("RigTool = %v, want RigToolWeightPaint", ed.RigTool())
	}
	if !ed.RigWeightHeatmap() {
		t.Fatal("entering Weight Paint tool should turn on heatmap by default")
	}
	// Heatmap toggle can still be manually toggled off even while in Weight Paint mode.
	app.Press("id:rig-weight-heatmap")
	app.Settle()
	if ed.RigWeightHeatmap() {
		t.Fatal("rig-weight-heatmap toggle did not turn off heatmap")
	}

	// Start a weight paint stroke and verify Escape cancels it cleanly!
	if err := ed.BeginRigWeightStroke("default", "cape", "cape1"); err != nil {
		t.Fatalf("BeginRigWeightStroke: %v", err)
	}
	app.Settle()
	if !ed.RigWeightStrokeActive() {
		t.Fatal("RigWeightStrokeActive = false")
	}
	app.Key("escape")
	app.Settle()
	if ed.RigWeightStrokeActive() {
		t.Fatal("Escape did not cancel active weight paint stroke")
	}
}

func TestRigFFDZeroDeltaAndSingularJacobianCommitZeroHistory(t *testing.T) {
	ed := newCapeRigidEditor(t)
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX: 1,
		SubdivY: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigAnimation("wave", time.Second, true); err != nil {
		t.Fatal(err)
	}
	ed.SeekRig(250 * time.Millisecond)
	ed.SetRigTool(editor.RigToolMeshEdit)

	// 1. Zero-delta drag (e.g. GestureBegan calling UpdateRigDrag at the exact start point, or dragging away and back).
	v0Canvas, ok := ed.RigMeshVertexCanvasPos("cape", 0)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos(0) = false")
	}
	histBefore := ed.History.Index()
	if h := ed.BeginRigDrag(v0Canvas.X, v0Canvas.Y); h != editor.RigHandleMeshDeform {
		t.Fatalf("BeginRigDrag = %v, want RigHandleMeshDeform", h)
	}
	ed.UpdateRigDrag(v0Canvas.X, v0Canvas.Y)
	if ed.EndRigDrag() {
		t.Fatal("zero-delta FFD EndRigDrag returned true, want false")
	}
	if ed.History.Index() != histBefore {
		t.Fatalf("zero-delta FFD drag pushed undo entry: %d -> %d", histBefore, ed.History.Index())
	}
	if len(ed.RigData().Animations["wave"].Slots) != 0 {
		t.Fatalf("zero-delta FFD drag created spurious slot timeline: %+v", ed.RigData().Animations["wave"].Slots)
	}

	// Drag away then return to exact start point -> also zero deform keyframes & zero undo entries.
	if h := ed.BeginRigDrag(v0Canvas.X, v0Canvas.Y); h != editor.RigHandleMeshDeform {
		t.Fatalf("BeginRigDrag = %v, want RigHandleMeshDeform", h)
	}
	ed.UpdateRigDrag(v0Canvas.X+20, v0Canvas.Y-12)
	ed.UpdateRigDrag(v0Canvas.X, v0Canvas.Y)
	if ed.EndRigDrag() {
		t.Fatal("round-trip zero-delta FFD EndRigDrag returned true, want false")
	}
	if ed.History.Index() != histBefore {
		t.Fatalf("round-trip zero-delta FFD drag pushed undo entry: %d -> %d", histBefore, ed.History.Index())
	}
	if len(ed.RigData().Animations["wave"].Slots) != 0 {
		t.Fatalf("round-trip zero-delta FFD drag left spurious slot timeline: %+v", ed.RigData().Animations["wave"].Slots)
	}

	// 2. Singular Jacobian (root bone scaled to ScaleX=0 at current animation time) -> 0 keyframes & 0 undo entries.
	if err := ed.KeyRigBoneScale("wave", "root", 250*time.Millisecond, 0, 1, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}
	ed.SeekRig(250 * time.Millisecond)
	v0Canvas, ok = ed.RigMeshVertexCanvasPos("cape", 0)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos(0) with zero-scale bone = false")
	}
	histSingular := ed.History.Index()
	if h := ed.BeginRigDrag(v0Canvas.X, v0Canvas.Y); h != editor.RigHandleMeshDeform {
		t.Fatalf("singular BeginRigDrag = %v, want RigHandleMeshDeform", h)
	}
	ed.UpdateRigDrag(v0Canvas.X+30, v0Canvas.Y+20)
	if ed.EndRigDrag() {
		t.Fatal("singular-Jacobian FFD EndRigDrag returned true, want false")
	}
	if ed.History.Index() != histSingular {
		t.Fatalf("singular-Jacobian FFD drag pushed undo entry: %d -> %d", histSingular, ed.History.Index())
	}
	if len(ed.RigData().Animations["wave"].Slots) != 0 {
		t.Fatalf("singular-Jacobian FFD drag created spurious deform keyframe: %+v", ed.RigData().Animations["wave"].Slots)
	}
}

func TestRigMeshWeightsEdgeCasesAutoBindAndBrushCancel(t *testing.T) {
	ed := newCapeRigidEditor(t)
	// Add a zero-length leaf bone and a distant bone to test IDW edge cases.
	if err := ed.AddRigBone("leaf0", "cape2", 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX: 1,
		SubdivY: 1,
	}); err != nil {
		t.Fatal(err)
	}

	// Move vertex 0 directly onto bone root (0, 0) (dist == 0) and vertex 1 far away (2000, 0) (d >= 1000).
	if err := ed.MoveRigMeshVertex("default", "cape", 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveRigMeshVertex("default", "cape", 1, 2000, 0); err != nil {
		t.Fatal(err)
	}
	// Auto-bind across cape1, cape2, leaf0 (intentionally excluding root to verify far vertex does NOT collapse to slotBone root!).
	if err := ed.AutoBindMeshWeights("default", "cape", []string{"cape1", "cape2", "leaf0"}); err != nil {
		t.Fatalf("AutoBindMeshWeights: %v", err)
	}
	m, _ := ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)
	for _, w := range m.Weights[1] {
		if w.Bone == "root" {
			t.Fatalf("distant vertex (d>=1000) collapsed to fallback root bone: %+v", m.Weights[1])
		}
	}
	// Auto-bind including root with vertex 0 at exact bone origin (dist == 0).
	if err := ed.AutoBindMeshWeights("default", "cape", []string{"root", "cape1", "leaf0"}); err != nil {
		t.Fatalf("AutoBindMeshWeights with dist==0 and zero-length bone: %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)

	// SetRigMeshVertexWeights: small positive weight (1e-7) normalizes to 1.0 on that bone (not fallback!).
	if err := ed.SetRigMeshVertexWeights("default", "cape", 0, []skeletal.MeshWeight{{Bone: "cape2", Weight: 1e-7}}); err != nil {
		t.Fatalf("SetRigMeshVertexWeights small: %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	if len(m.Weights[0]) != 1 || m.Weights[0][0].Bone != "cape2" || m.Weights[0][0].Weight != 1 {
		t.Fatalf("small positive weight normalized to %+v, want [{cape2 1}]", m.Weights[0])
	}

	// SetRigMeshVertexWeights: extreme ratio (1e20 + 1e-5) must prune the negligible bone and emit NO Weight: 0 ghost!
	if err := ed.SetRigMeshVertexWeights("default", "cape", 0, []skeletal.MeshWeight{
		{Bone: "cape1", Weight: 1e20},
		{Bone: "cape2", Weight: 1e-5},
	}); err != nil {
		t.Fatalf("SetRigMeshVertexWeights extreme ratio: %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)
	if len(m.Weights[0]) != 1 || m.Weights[0][0].Bone != "cape1" {
		t.Fatalf("extreme ratio weights = %+v, want single [{cape1 1}] with no ghost zero entry", m.Weights[0])
	}

	// SetRigMeshVertexWeights: duplicate bone names are merged cleanly.
	if err := ed.SetRigMeshVertexWeights("default", "cape", 0, []skeletal.MeshWeight{
		{Bone: "cape1", Weight: 0.25},
		{Bone: "cape1", Weight: 0.25},
		{Bone: "cape2", Weight: 0.5},
	}); err != nil {
		t.Fatalf("SetRigMeshVertexWeights duplicates: %v", err)
	}
	m, _ = ed.RigMeshAttachment("default", "cape")
	assertWeightsNormalized(t, m)
	if len(m.Weights[0]) != 2 || !(math.Abs(float64(m.Weights[0][0].Weight-0.5)) <= 1e-4) {
		t.Fatalf("duplicate bone weights = %+v, want two 0.5 weights", m.Weights[0])
	}

	// UnbindRigMeshBone refuses to unbind the last remaining bone on a mesh.
	for _, bn := range ed.RigMeshBoundBones("default", "cape") {
		if bn == "root" {
			continue
		}
		if err := ed.UnbindRigMeshBone("default", "cape", bn); err != nil {
			t.Fatalf("UnbindRigMeshBone(%s): %v", bn, err)
		}
	}
	if err := ed.UnbindRigMeshBone("default", "cape", "root"); err == nil {
		t.Fatal("UnbindRigMeshBone allowed unbinding the last remaining bone")
	}

	// SetRigWeightBrush cancels an active smooth stroke (even with empty bone) cleanly so PaintRigWeightAt cannot paint empty bone.
	if err := ed.SetRigWeightBrush(editor.RigWeightBrushConfig{
		Mode:     editor.RigBrushSmoothWeight,
		Radius:   20,
		Strength: 0.5,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetRigWeightBone(""); err != nil {
		t.Fatal(err)
	}
	ed.SelectRigBone("")
	if err := ed.BeginRigWeightStroke("default", "cape", ""); err != nil {
		t.Fatalf("BeginRigWeightStroke smooth empty bone: %v", err)
	}
	if !ed.RigWeightStrokeActive() {
		t.Fatal("expected active smooth stroke")
	}
	if err := ed.SetRigWeightBrush(editor.RigWeightBrushConfig{
		Mode:     editor.RigBrushPaintWeight,
		Radius:   20,
		Strength: 0.5,
	}); err != nil {
		t.Fatal(err)
	}
	if ed.RigWeightStrokeActive() {
		t.Fatal("SetRigWeightBrush did not cancel active weight stroke")
	}
	v0Canvas, _ := ed.RigMeshVertexCanvasPos("cape", 0)
	if ed.PaintRigWeightAt(v0Canvas.X, v0Canvas.Y) {
		t.Fatal("PaintRigWeightAt painted after stroke was cancelled")
	}
}

func TestRigMeshDeleteUndoDeformCollinearAndDisjointFan(t *testing.T) {
	ed := newCapeRigidEditor(t)
	if err := ed.ConvertRigAttachmentToMesh("default", "cape", editor.RigMeshConvertOptions{
		SubdivX: 1,
		SubdivY: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigAnimation("flutter", time.Second, true); err != nil {
		t.Fatal(err)
	}
	origOffs := []float32{1, 2, 3, 4, 5, 6, 7, 8}
	if err := ed.KeyRigSlotDeform("flutter", "cape", 500*time.Millisecond, origOffs, skeletal.CurveLinear, [4]float32{}); err != nil {
		t.Fatal(err)
	}

	// Delete vertex 1 -> shrinks deform offsets; Undo atomically restores BOTH geometry and exact deform offsets!
	if err := ed.DeleteRigMeshVertex("default", "cape", 1); err != nil {
		t.Fatalf("DeleteRigMeshVertex(1): %v", err)
	}
	if got := ed.RigData().Animations["flutter"].Slots["cape"].Deform[0].Offsets; len(got) != 6 {
		t.Fatalf("after delete, deform len = %d, want 6", len(got))
	}
	if !ed.Undo() {
		t.Fatal("Undo DeleteRigMeshVertex returned false")
	}
	m, _ := ed.RigMeshAttachment("default", "cape")
	if len(m.Vertices)/2 != 4 {
		t.Fatalf("after Undo, verts = %d, want 4", len(m.Vertices)/2)
	}
	restoredOffs := ed.RigData().Animations["flutter"].Slots["cape"].Deform[0].Offsets
	if len(restoredOffs) != len(origOffs) {
		t.Fatalf("after Undo, deform len = %d, want %d", len(restoredOffs), len(origOffs))
	}
	for i := range origOffs {
		if restoredOffs[i] != origOffs[i] {
			t.Fatalf("after Undo, deform[%d] = %v, want %v", i, restoredOffs[i], origOffs[i])
		}
	}

	// Deleting a vertex when the remaining 3 vertices are collinear must be refused (never leave 0 triangles).
	// Move vertices 0, 1, 2 onto y=0 so deleting vertex 3 leaves 3 collinear vertices.
	if err := ed.MoveRigMeshVertex("default", "cape", 0, -20, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveRigMeshVertex("default", "cape", 1, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.MoveRigMeshVertex("default", "cape", 2, 20, 0); err != nil {
		t.Fatal(err)
	}
	if err := ed.DeleteRigMeshVertex("default", "cape", 3); err == nil {
		t.Fatal("DeleteRigMeshVertex allowed deleting vertex leaving 3 collinear vertices with 0 triangles")
	}

	// Non-manifold disjoint-cycle star around a shared pinch vertex (two triangles sharing only vertex 0)
	// must NOT produce corrupt duplicate-vertex hole rings when deleting vertex 0.
	nonManifoldYAML := `version: 1
name: pinch
bones:
  - {name: root}
slots:
  - {name: s, bone: root}
skins:
  default:
    s:
      mesh:
        frame: cape
        uvs: [0.5, 0.5, 0, 0, 1, 0, 0, 1, 1, 1, 0, 0.5, 1, 0.5]
        vertices: [0, 0, -10, -10, 10, -10, -10, 10, 10, 10, -10, 0, 10, 0]
        triangles: [0, 1, 2, 0, 2, 6, 0, 6, 1, 0, 3, 4, 0, 4, 5, 0, 5, 3]
        weights:
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
          - [{bone: root, w: 1}]
`
	if err := ed.OpenRigYAML("pinch.skel.yaml", []byte(nonManifoldYAML), "hero"); err != nil {
		t.Fatalf("OpenRigYAML non-manifold: %v", err)
	}
	if err := ed.DeleteRigMeshVertex("default", "s", 0); err != nil {
		t.Fatalf("DeleteRigMeshVertex on disjoint-cycle pinch: %v", err)
	}
	pm, _ := ed.RigMeshAttachment("default", "s")
	if len(pm.Triangles) < 3 {
		t.Fatalf("disjoint-cycle delete produced %d triangle indices", len(pm.Triangles))
	}
	for i := 0; i+2 < len(pm.Triangles); i += 3 {
		a, b, c := pm.Triangles[i], pm.Triangles[i+1], pm.Triangles[i+2]
		if a == b || b == c || c == a {
			t.Fatalf("disjoint-cycle delete emitted degenerate triangle (%d,%d,%d)", a, b, c)
		}
	}
}

func TestRigThinAspectRatioTriangulationAndInheritedSkinFallback(t *testing.T) {
	thinAtlas := &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: image.NewRGBA(image.Rect(0, 0, 64, 512)),
			Size:   core.Size{Width: 64, Height: 512},
		},
		Frames: map[string]sprite.Frame{
			"ribbon": {Name: "ribbon", X: 0, Y: 0, W: 2, H: 400, Width: 2, Height: 400},
		},
	}
	ed, err := editor.New(nil, sceneformat.AtlasMap{"thin": thinAtlas})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.NewRig("ribbon_rig", "thin"); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigBone("tip", "root", 0, 200, 0, 200); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigSlot("ribbon", "root", "", 1); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddRigSkin("default"); err != nil {
		t.Fatal(err)
	}
	if err := ed.AttachRigFrame("default", "ribbon", "ribbon", 1, 0); err != nil {
		t.Fatal(err)
	}
	ed.SetRigCanvasSize(400, 300)
	ed.SelectRigSlot("ribbon")

	// Convert a 2x400 high-aspect-ratio sprite with an interior Steiner point via Delaunay triangulation.
	if err := ed.ConvertRigAttachmentToMesh("default", "ribbon", editor.RigMeshConvertOptions{
		SubdivX:        1,
		SubdivY:        1,
		InteriorPoints: []math2d.Vec2{{X: 0.5, Y: 0.5}},
	}); err != nil {
		t.Fatalf("ConvertRigAttachmentToMesh 2x400: %v", err)
	}
	m, ok := ed.RigMeshAttachment("default", "ribbon")
	if !ok || len(m.Triangles)/3 != 4 {
		t.Fatalf("2x400 mesh triangles = %d, want 4", len(m.Triangles)/3)
	}
	// Verify total triangulated area equals exact 2 * 400 = 800 (no boundary triangles dropped!).
	var totalArea float64
	for i := 0; i+2 < len(m.Triangles); i += 3 {
		i0, i1, i2 := int(m.Triangles[i]), int(m.Triangles[i+1]), int(m.Triangles[i+2])
		ax, ay := float64(m.Vertices[2*i0]), float64(m.Vertices[2*i0+1])
		bx, by := float64(m.Vertices[2*i1]), float64(m.Vertices[2*i1+1])
		cx, cy := float64(m.Vertices[2*i2]), float64(m.Vertices[2*i2+1])
		totalArea += math.Abs((bx-ax)*(cy-ay)-(by-ay)*(cx-ax)) * 0.5
	}
	if !(math.Abs(totalArea-800) <= 1e-2) {
		t.Fatalf("2x400 mesh total area = %v, want 800", totalArea)
	}
	if err := ed.RetriangulateMesh("default", "ribbon"); err != nil {
		t.Fatalf("RetriangulateMesh 2x400: %v", err)
	}

	// Inherited "default" skin mesh works seamlessly when active skin is "alt" (no override for "ribbon").
	if err := ed.AddRigSkin("alt"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SelectRigSkin("alt"); err != nil {
		t.Fatal(err)
	}
	if _, ok := ed.RigMeshAttachment("", "ribbon"); !ok {
		t.Fatal("RigMeshAttachment(\"\", \"ribbon\") failed under alt skin without override")
	}
	if err := ed.AutoBindMeshWeights("", "ribbon", []string{"root", "tip"}); err != nil {
		t.Fatalf("AutoBindMeshWeights under alt skin: %v", err)
	}
	if err := ed.BeginRigWeightStroke("", "ribbon", "tip"); err != nil {
		t.Fatalf("BeginRigWeightStroke under alt skin: %v", err)
	}
	vPos, ok := ed.RigMeshVertexCanvasPos("ribbon", 0)
	if !ok {
		t.Fatal("RigMeshVertexCanvasPos under alt skin = false")
	}
	ed.PaintRigWeightAt(vPos.X, vPos.Y)
	ed.EndRigWeightStroke()

	if err := ed.AddRigAnimation("sway", time.Second, true); err != nil {
		t.Fatal(err)
	}
	if err := ed.ResetRigDeformVertices("sway", "ribbon", 0, nil); err != nil {
		t.Fatalf("ResetRigDeformVertices under alt skin: %v", err)
	}
}
