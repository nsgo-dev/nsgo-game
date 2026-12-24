package world3d_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func det3(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Dot(c1.Cross(c2))
}

func near(a, b math3d.Vec3) bool {
	return math.Abs(float64(a.X-b.X)) < 1e-5 && math.Abs(float64(a.Y-b.Y)) < 1e-5 && math.Abs(float64(a.Z-b.Z)) < 1e-5
}

func TestGridOrientationMirroredMatrices(t *testing.T) {
	seen := make(map[math3d.Mat4]uint8, world3d.GridOrientationCountWithMirrors)
	for o := range uint8(world3d.GridOrientationCountWithMirrors) {
		m := world3d.GridOrientationMat4(o)
		mirrored := o >= world3d.GridOrientationMirrored
		if world3d.GridOrientationIsMirrored(o) != mirrored {
			t.Fatalf("GridOrientationIsMirrored(%d) = %v, want %v", o, !mirrored, mirrored)
		}
		wantDet := float32(1)
		if mirrored {
			wantDet = -1
			// Orientation 24+r negates local X, then applies rotation r.
			rot := world3d.GridOrientationMat4(o - world3d.GridOrientationMirrored)
			p := math3d.Vec3{X: 0.3, Y: -0.7, Z: 0.9}
			if got, want := m.TransformPoint(p), rot.TransformPoint(math3d.Vec3{X: -p.X, Y: p.Y, Z: p.Z}); !near(got, want) {
				t.Fatalf("orientation %d maps %v to %v, want rotation %d of the mirrored point, %v", o, p, got, o-world3d.GridOrientationMirrored, want)
			}
		}
		if d := det3(m); d != wantDet {
			t.Fatalf("det(GridOrientationMat4(%d)) = %v, want %v", o, d, wantDet)
		}
		if prev, dup := seen[m]; dup {
			t.Fatalf("orientations %d and %d share a matrix", prev, o)
		}
		seen[m] = o
		if got, ok := world3d.FindGridOrientation(m); !ok || got != o {
			t.Fatalf("FindGridOrientation(GridOrientationMat4(%d)) = (%d, %v), want (%d, true)", o, got, ok, o)
		}
		for _, axis := range []world3d.GridAxis{world3d.GridAxisX, world3d.GridAxisY, world3d.GridAxisZ} {
			if r := world3d.RotateGridOrientation(o, axis, 1); world3d.GridOrientationIsMirrored(r) != mirrored {
				t.Fatalf("RotateGridOrientation(%d, %d, 1) = %d changed handedness", o, axis, r)
			}
			mo := world3d.MirrorGridOrientation(o, axis)
			if world3d.GridOrientationIsMirrored(mo) == mirrored {
				t.Fatalf("MirrorGridOrientation(%d, %d) = %d kept handedness", o, axis, mo)
			}
			if back := world3d.MirrorGridOrientation(mo, axis); back != o {
				t.Fatalf("MirrorGridOrientation twice across axis %d took %d to %d", axis, o, back)
			}
		}
	}
	if got := world3d.MirrorGridOrientation(0, world3d.GridAxisX); got != world3d.GridOrientationMirrored {
		t.Fatalf("MirrorGridOrientation(0, X) = %d, want %d", got, world3d.GridOrientationMirrored)
	}
	// A world Z mirror of the identity is a local X mirror turned 180 degrees about +Y.
	if got := world3d.MirrorGridOrientation(0, world3d.GridAxisZ); got != world3d.GridOrientationMirrored+2 {
		t.Fatalf("MirrorGridOrientation(0, Z) = %d, want %d", got, world3d.GridOrientationMirrored+2)
	}
}

func TestGridMapMirroredCellCollidersAndInstances(t *testing.T) {
	lib := world3d.NewMeshLibrary()
	// A tile that fills only the +X half of its cell, so its mirror image fills the -X half.
	half := math3d.AABB{Min: math3d.Vec3{X: 0, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	id := lib.Add(world3d.MeshTileDef{Name: "half", MeshID: 3, LocalBounds: half, ColliderBoxes: []math3d.AABB{half}})
	g := world3d.NewGridMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, lib)
	g.SetCell(world3d.GridCoord{}, id, 0)
	g.SetCell(world3d.GridCoord{X: 2}, id, world3d.GridOrientationMirrored)

	if cell, _ := g.Cell(world3d.GridCoord{X: 2}); cell.Orientation != world3d.GridOrientationMirrored {
		t.Fatalf("mirrored cell orientation = %d, want %d (SetCell must keep mirrored orientations)", cell.Orientation, world3d.GridOrientationMirrored)
	}
	boxes := g.ColliderBoxes()
	want := []math3d.AABB{
		{Min: math3d.Vec3{X: 0.5, Y: 0, Z: 0}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		{Min: math3d.Vec3{X: 2, Y: 0, Z: 0}, Max: math3d.Vec3{X: 2.5, Y: 1, Z: 1}},
	}
	if len(boxes) != len(want) {
		t.Fatalf("ColliderBoxes = %v, want %v", boxes, want)
	}
	for i := range want {
		if !near(boxes[i].Min, want[i].Min) || !near(boxes[i].Max, want[i].Max) {
			t.Fatalf("ColliderBoxes[%d] = %v, want %v", i, boxes[i], want[i])
		}
	}

	batches := g.BuildInstances(nil, nil)
	if len(batches) != 1 || len(batches[0].Transforms) != 2 {
		t.Fatalf("BuildInstances = %+v, want one batch of 2", batches)
	}
	mirroredInstances := 0
	for _, xf := range batches[0].Transforms {
		if det3(xf) < 0 {
			mirroredInstances++
		}
	}
	if mirroredInstances != 1 {
		t.Fatalf("%d mirrored instance transforms, want 1", mirroredInstances)
	}

	doc, err := g.ToDoc("m", "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := world3d.EncodeGridMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "orientation: 24") {
		t.Fatalf("encoded grid map lost the mirrored orientation:\n%s", data)
	}
	back, err := world3d.ParseGridMap(data)
	if err != nil {
		t.Fatalf("ParseGridMap(mirrored): %v", err)
	}
	g2, err := back.Build(lib)
	if err != nil {
		t.Fatal(err)
	}
	if cell, _ := g2.Cell(world3d.GridCoord{X: 2}); cell.Orientation != world3d.GridOrientationMirrored {
		t.Fatalf("round-tripped orientation = %d, want %d", cell.Orientation, world3d.GridOrientationMirrored)
	}
}

// doorLibraryGLTF holds a flat tile and a door tile made of a frame and a door its nodes place: the door's top node sits at x = 10 in the authoring file, is scaled 2x on Y, and its child moves the door 0.25 along +X and turns it 90 degrees about +Y.
const doorLibraryGLTF = `{
	"asset": {"version": "2.0"},
	"nodes": [
		{"name": "floor", "mesh": 0},
		{"name": "door_frame", "mesh": 0, "translation": [10, 0, 0], "scale": [1, 2, 1], "children": [2]},
		{"name": "door", "mesh": 1, "translation": [0.25, 0, 0], "rotation": [0, 0.70710678, 0, 0.70710678]}
	],
	"meshes": [
		{"name": "box", "primitives": [{"attributes": {"POSITION": 0}, "material": 1}]},
		{"name": "slab", "primitives": [{"attributes": {"POSITION": 1}, "material": 2}]}
	],
	"accessors": [
		{"min": [-0.5, -0.5, -0.5], "max": [0.5, 0.5, 0.5]},
		{"min": [-0.25, 0, -0.05], "max": [0.25, 0.5, 0.05]}
	]
}`

func TestLoadMeshLibraryFromGLTFAppliesNodeTransforms(t *testing.T) {
	lib, err := world3d.LoadMeshLibraryFromGLTF([]byte(doorLibraryGLTF))
	if err != nil {
		t.Fatal(err)
	}
	if lib.Len() != 2 {
		t.Fatalf("lib.Len() = %d, want 2: a child node is a part of its top node's tile, not a tile of its own", lib.Len())
	}
	if _, ok := lib.ByName("door"); ok {
		t.Fatal(`child node "door" became a tile`)
	}
	floor, _ := lib.ByName("floor")
	if floor.MeshID != 0 || floor.MaterialID != 1 || floor.Parts != nil {
		t.Fatalf("floor = %+v, want mesh 0, material 1 and no parts", floor)
	}
	frame, ok := lib.ByName("door_frame")
	if !ok {
		t.Fatal("door_frame not found")
	}
	if frame.MeshID != 0 || frame.MaterialID != 1 || len(frame.Parts) != 2 {
		t.Fatalf("door_frame = %+v, want mesh 0, material 1 and 2 parts", frame)
	}
	// The top node's translation is left out; its scale and the child's transform apply.
	frameXform := frame.Parts[0].Transform
	if p := frameXform.TransformPoint(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}); !near(p, math3d.Vec3{X: 0.5, Y: 1, Z: 0.5}) {
		t.Fatalf("frame part maps (0.5, 0.5, 0.5) to %v, want (0.5, 1, 0.5)", p)
	}
	door := frame.Parts[1]
	if door.MeshID != 1 || door.MaterialID != 2 {
		t.Fatalf("door part = %+v, want mesh 1, material 2", door)
	}
	// Door local (0.25, 0.5, 0): turned 90 degrees about +Y to (0, 0.5, -0.25), moved 0.25 along X, then scaled 2x on Y.
	if p := door.Transform.TransformPoint(math3d.Vec3{X: 0.25, Y: 0.5}); !near(p, math3d.Vec3{X: 0.25, Y: 1, Z: -0.25}) {
		t.Fatalf("door part maps (0.25, 0.5, 0) to %v, want (0.25, 1, -0.25)", p)
	}
	wantBounds := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -1, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 1, Z: 0.5}}
	if !near(frame.LocalBounds.Min, wantBounds.Min) || !near(frame.LocalBounds.Max, wantBounds.Max) {
		t.Fatalf("door_frame LocalBounds = %v, want %v", frame.LocalBounds, wantBounds)
	}

	g := world3d.NewGridMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, lib)
	g.SetCell(world3d.GridCoord{X: 3}, frame.ID, 0)
	batches := g.BuildInstances(nil, nil)
	if len(batches) != 2 {
		t.Fatalf("BuildInstances = %+v, want a batch for each part's mesh", batches)
	}
	for _, b := range batches {
		if len(b.Transforms) != 1 {
			t.Fatalf("batch %d/%d has %d transforms, want 1", b.MeshID, b.MaterialID, len(b.Transforms))
		}
		var part world3d.MeshTilePart
		for _, p := range frame.Parts {
			if p.MeshID == b.MeshID {
				part = p
			}
		}
		want := g.CellTransform(world3d.GridCoord{X: 3}, 0).Mul(part.Transform)
		if b.Transforms[0] != want || b.MaterialID != part.MaterialID {
			t.Fatalf("mesh %d instance = %v (material %d), want the cell transform times the part's, %v (material %d)", b.MeshID, b.Transforms[0], b.MaterialID, want, part.MaterialID)
		}
	}
}

func TestNewMeshLibraryFromNodesMatchesLoader(t *testing.T) {
	// The door_frame hierarchy of doorLibraryGLTF, given as decoded nodes.
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	nodes := []world3d.MeshLibraryNode{
		{Name: "floor", Mesh: 0, Local: math3d.Mat4Identity()},
		{Name: "door_frame", Mesh: 0, Children: []int{2}, Local: math3d.TRS(math3d.Vec3{X: 10}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 2, Z: 1})},
		{Name: "door", Mesh: 1, Local: math3d.TRS(math3d.Vec3{X: 0.25}, rot, math3d.Vec3One())},
	}
	meshes := []world3d.MeshLibraryMesh{
		{Name: "box", MaterialID: 1, Bounds: math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}},
		{Name: "slab", MaterialID: 2, Bounds: math3d.AABB{Min: math3d.Vec3{X: -0.25, Z: -0.05}, Max: math3d.Vec3{X: 0.25, Y: 0.5, Z: 0.05}}},
	}
	got := world3d.NewMeshLibraryFromNodes(nodes, meshes).Items()
	loaded, err := world3d.LoadMeshLibraryFromGLTF([]byte(doorLibraryGLTF))
	if err != nil {
		t.Fatal(err)
	}
	want := loaded.Items()
	if len(got) != len(want) {
		t.Fatalf("NewMeshLibraryFromNodes made %d tiles, LoadMeshLibraryFromGLTF %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].MeshID != want[i].MeshID || len(got[i].Parts) != len(want[i].Parts) {
			t.Fatalf("tile %d = %+v, want %+v", i, got[i], want[i])
		}
		for j := range want[i].Parts {
			a, b := got[i].Parts[j].Transform, want[i].Parts[j].Transform
			for k := range a {
				if !(math.Abs(float64(a[k]-b[k])) <= 1e-5) {
					t.Fatalf("tile %q part %d transform = %v, want %v", want[i].Name, j, a, b)
				}
			}
		}
	}
}

func TestLoadMeshLibraryFromGLTFRejectsBadHierarchies(t *testing.T) {
	const meshes = `"meshes": [{"primitives": [{"attributes": {}}]}]`
	cases := []struct {
		name, nodes, wantField string
	}{
		{"child out of range", `[{"name": "a", "mesh": 0, "children": [5]}]`, "nodes[0].children[0]"},
		{"two parents", `[{"name": "a", "children": [2]}, {"name": "b", "children": [2]}, {"name": "c", "mesh": 0}]`, "nodes[1].children[0]"},
		{"cycle", `[{"name": "a", "mesh": 0, "children": [1]}, {"name": "b", "children": [0]}]`, "nodes[0].children"},
		{"short matrix", `[{"name": "a", "mesh": 0, "matrix": [1, 0, 0]}]`, "nodes[0].matrix"},
		{"zero rotation", `[{"name": "a", "mesh": 0, "rotation": [0, 0, 0, 0]}]`, "nodes[0].rotation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := world3d.LoadMeshLibraryFromGLTF([]byte(`{"asset": {"version": "2.0"}, "nodes": ` + tc.nodes + `, ` + meshes + `}`))
			if err == nil || !strings.Contains(err.Error(), tc.wantField) {
				t.Fatalf("error = %v, want one naming %s", err, tc.wantField)
			}
		})
	}
}
