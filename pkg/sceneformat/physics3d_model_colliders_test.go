package sceneformat_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// unitCubeGLTF returns a glTF whose single mesh is a unit cube centered on the origin, with nodesJSON as its nodes and every node a root of its one scene.
func unitCubeGLTF(nodesJSON string, roots []int) []byte {
	verts := [8][3]float32{
		{-0.5, -0.5, -0.5}, {0.5, -0.5, -0.5}, {0.5, 0.5, -0.5}, {-0.5, 0.5, -0.5},
		{-0.5, -0.5, 0.5}, {0.5, -0.5, 0.5}, {0.5, 0.5, 0.5}, {-0.5, 0.5, 0.5},
	}
	indices := []uint16{
		4, 5, 6, 4, 6, 7,
		1, 0, 3, 1, 3, 2,
		5, 1, 2, 5, 2, 6,
		0, 4, 7, 0, 7, 3,
		7, 6, 2, 7, 2, 3,
		0, 1, 5, 0, 5, 4,
	}
	var bin bytes.Buffer
	for _, v := range verts {
		_ = binary.Write(&bin, binary.LittleEndian, v)
	}
	idxOffset := bin.Len()
	for _, ix := range indices {
		_ = binary.Write(&bin, binary.LittleEndian, ix)
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	rootStrs := make([]string, len(roots))
	for i, r := range roots {
		rootStrs[i] = fmt.Sprint(r)
	}
	return []byte(fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [%s]}],
  "nodes": %s,
  "meshes": [{"name": "Cube", "primitives": [{"attributes": {"POSITION": 0}, "indices": 1}]}],
  "buffers": [{"uri": "data:application/octet-stream;base64,%s", "byteLength": %d}],
  "bufferViews": [
    {"buffer": 0, "byteOffset": 0, "byteLength": %d},
    {"buffer": 0, "byteOffset": %d, "byteLength": %d}
  ],
  "accessors": [
    {"bufferView": 0, "componentType": 5126, "count": 8, "type": "VEC3", "min": [-0.5,-0.5,-0.5], "max": [0.5,0.5,0.5]},
    {"bufferView": 1, "componentType": 5123, "count": %d, "type": "SCALAR"}
  ]
}`, strings.Join(rootStrs, ","), nodesJSON, base64.StdEncoding.EncodeToString(bin.Bytes()), bin.Len(), idxOffset, idxOffset, len(indices)*2, len(indices)))
}

// cupGLTF is a cup 2 wide, 1 tall and 1 deep standing on y = 0: a drawn visual node and its convex decomposition into a floor 0.2 thick and two walls 0.5 thick.
var cupGLTF = unitCubeGLTF(`[
  {"name": "Cup", "mesh": 0, "translation": [0, 0.5, 0], "scale": [2, 1, 1]},
  {"name": "Cup-floor-convcolonly", "mesh": 0, "translation": [0, 0.1, 0], "scale": [2, 0.2, 1]},
  {"name": "Cup-left-convcolonly", "mesh": 0, "translation": [-0.75, 0.5, 0], "scale": [0.5, 1, 1]},
  {"name": "Cup-right-convcolonly", "mesh": 0, "translation": [0.75, 0.5, 0], "scale": [0.5, 1, 1]}
]`, []int{0, 1, 2, 3})

// slabGLTF is static level geometry: a drawn node and a collision-only triangle mesh 4 wide and 0.5 tall standing on y = 0.
var slabGLTF = unitCubeGLTF(`[
  {"name": "Slab", "mesh": 0, "translation": [0, 0.25, 0], "scale": [4, 0.5, 4]},
  {"name": "Slab-colonly", "mesh": 0, "translation": [0, 0.25, 0], "scale": [4, 0.5, 4]}
]`, []int{0, 1})

func modelCollidersAssets() sceneformat.FSAssets {
	return sceneformat.FSAssets{FS: fstest.MapFS{
		"models/cup.gltf":  &fstest.MapFile{Data: cupGLTF},
		"models/slab.gltf": &fstest.MapFile{Data: slabGLTF},
	}}
}

func floorObject() sceneformat.ObjectDoc {
	return sceneformat.ObjectDoc{
		ID: "floor", Y: -0.5,
		Components: map[string]any{
			"collider3d": map[string]any{"version": 1, "shape": "box", "width": 20.0, "height": 1.0, "depth": 20.0},
		},
	}
}

func buildModelCollidersScene(t *testing.T, resolver sceneformat.AssetResolver, objs ...sceneformat.ObjectDoc) *sceneformat.PhysicsScene {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: 3, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objs}}}
	if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err != nil {
		t.Fatalf("ValidateComponents: %v", err)
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	return ps
}

func stepPhysics(ps *sceneformat.PhysicsScene, seconds float64) {
	for range int(seconds * 60) {
		ps.Step(time.Second / 60)
	}
}

func TestBuildPhysics3DModelCollidersMakeDynamicCompound(t *testing.T) {
	ps := buildModelCollidersScene(t, modelCollidersAssets(),
		floorObject(),
		sceneformat.ObjectDoc{
			ID: "cup", Y: 1, Model: "models/cup.gltf",
			Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0}},
		},
		sceneformat.ObjectDoc{
			ID: "ball", Y: 3,
			Components: map[string]any{
				"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 0.1},
				"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.2},
			},
		},
	)
	cup := ps.Bodies3D["cup"]
	if cup == nil || cup.Shape.Kind != physics3d.ShapeCompound || len(cup.Shape.Children) != 3 {
		t.Fatalf("cup shape = %+v, want a compound of 3 children", cup)
	}
	for i, c := range cup.Shape.Children {
		if c.Shape.Kind != physics3d.ShapeConvexHull {
			t.Fatalf("cup child %d kind = %v, want ShapeConvexHull", i, c.Shape.Kind)
		}
	}
	if cup.Static || cup.InvMass == 0 {
		t.Fatalf("cup body is not dynamic: %+v", cup)
	}
	stepPhysics(ps, 4)
	if got := ps.Bodies3D["cup"].Pos.Y; !(math.Abs(float64(got)) <= 0.05) {
		t.Fatalf("cup rests at y = %v, want 0 (standing on the floor)", got)
	}
	// The ball rests on the cup's floor (0.2 + 0.2) inside the walls, not on a single hull's top (1 + 0.2).
	if got := ps.Bodies3D["ball"].Pos.Y; !(math.Abs(float64(got)-0.4) <= 0.06) {
		t.Fatalf("ball rests at y = %v, want 0.4 inside the cup", got)
	}
}

func TestBuildPhysics3DModelCollidersOptOutAndExplicitCollider(t *testing.T) {
	ps := buildModelCollidersScene(t, modelCollidersAssets(),
		sceneformat.ObjectDoc{
			ID: "optout", Model: "models/cup.gltf",
			Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "dynamic", "modelColliders": false}},
		},
		sceneformat.ObjectDoc{
			ID: "explicit", X: 5, Model: "models/cup.gltf",
			Components: map[string]any{
				"body3d":     map[string]any{"version": 1, "kind": "dynamic"},
				"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.5},
			},
		},
		sceneformat.ObjectDoc{
			ID: "nobody", X: 10, Model: "models/cup.gltf",
		},
	)
	if b := ps.Bodies3D["optout"]; b == nil || b.Shape.Kind != physics3d.ShapeBox || b.Shape.Box.HalfExtents != (physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}) {
		t.Fatalf("optout shape = %+v, want the default unit box", b)
	}
	if b := ps.Bodies3D["explicit"]; b == nil || b.Shape.Kind != physics3d.ShapeSphere {
		t.Fatalf("explicit shape = %+v, want its collider3d sphere", b)
	}
	if _, ok := ps.Bodies3D["nobody"]; ok {
		t.Fatal("an object without body3d or collider3d got a body from its model")
	}
}

func TestBuildPhysics3DModelCollidersWithoutModelResolverKeepBox(t *testing.T) {
	ps := buildModelCollidersScene(t, nil, sceneformat.ObjectDoc{
		ID: "cup", Model: "models/cup.gltf",
		Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "dynamic"}},
	})
	if b := ps.Bodies3D["cup"]; b == nil || b.Shape.Kind != physics3d.ShapeBox {
		t.Fatalf("cup shape = %+v, want the default box when models cannot be loaded", b)
	}
}

func TestBuildPhysics3DModelCollidersStaticTriMeshAndDynamicHull(t *testing.T) {
	quarter := float32(0.25)
	ps := buildModelCollidersScene(t, modelCollidersAssets(),
		sceneformat.ObjectDoc{
			ID: "slab", Model: "models/slab.gltf",
			Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "static"}},
		},
		sceneformat.ObjectDoc{
			ID: "crate", Y: 3, Model: "models/slab.gltf", ScaleX: &quarter, ScaleY: &quarter, ScaleZ: &quarter,
			Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "dynamic"}},
		},
	)
	if tm := ps.TriMeshes3D["slab"]; tm == nil || len(tm.Triangles) != 12 {
		t.Fatalf("slab trimesh = %+v, want the -colonly node's 12 triangles", tm)
	}
	if _, ok := ps.Bodies3D["slab"]; ok {
		t.Fatal("a static model with only triangle-mesh colliders got a body too")
	}
	crate := ps.Bodies3D["crate"]
	if crate == nil || crate.Shape.Kind != physics3d.ShapeConvexHull {
		t.Fatalf("crate shape = %+v, want its -colonly node as a hull on a dynamic body", crate)
	}
	stepPhysics(ps, 3)
	// The slab's top is at 0.5 and the crate, its -colonly node scaled by 0.25, spans y 0 to 0.125 from its origin.
	if got := ps.Bodies3D["crate"].Pos.Y; !(math.Abs(float64(got)-0.5) <= 0.05) {
		t.Fatalf("crate rests at y = %v, want 0.5 on the slab", got)
	}
}

func TestBuildPhysics3DCollider3DShapesCompound(t *testing.T) {
	ps := buildModelCollidersScene(t, modelCollidersAssets(),
		floorObject(),
		sceneformat.ObjectDoc{
			ID: "dumbbell", Y: 2,
			Components: map[string]any{
				"body3d": map[string]any{"version": 1, "kind": "dynamic"},
				"collider3d": map[string]any{"version": 1, "shapes": []any{
					map[string]any{"shape": "sphere", "radius": 0.3, "offsetX": -1.0},
					map[string]any{"shape": "sphere", "radius": 0.3, "offsetX": 1.0},
					map[string]any{"shape": "box", "width": 2.0, "height": 0.1, "depth": 0.1},
				}},
			},
		},
		sceneformat.ObjectDoc{
			ID: "walls", X: 6, Model: "models/cup.gltf",
			Components: map[string]any{
				"body3d": map[string]any{"version": 1, "kind": "kinematic"},
				"collider3d": map[string]any{"version": 1, "shapes": []any{
					map[string]any{"shape": "convex", "node": "Cup-left-convcolonly"},
					map[string]any{"shape": "convex", "node": "Cup-right-convcolonly", "isTrigger": true},
				}},
			},
		},
	)
	db := ps.Bodies3D["dumbbell"]
	if db == nil || db.Shape.Kind != physics3d.ShapeCompound || len(db.Shape.Children) != 3 {
		t.Fatalf("dumbbell shape = %+v, want a compound of 3 children", db)
	}
	stepPhysics(ps, 3)
	if got := ps.Bodies3D["dumbbell"].Pos.Y; !(math.Abs(float64(got)-0.3) <= 0.05) {
		t.Fatalf("dumbbell rests at y = %v, want 0.3 on its spheres", got)
	}

	walls := ps.Bodies3D["walls"]
	if walls == nil || walls.Shape.Kind != physics3d.ShapeCompound || len(walls.Shape.Children) != 2 {
		t.Fatalf("walls shape = %+v, want a compound of 2 hulls", walls)
	}
	left := walls.Shape.Children[0].LocalShape().Bounds()
	if !(math.Abs(float64(left.Min().X)+1) <= 1e-4) || !(math.Abs(float64(left.Max().X)+0.5) <= 1e-4) || !(math.Abs(float64(left.Max().Y)-1) <= 1e-4) {
		t.Fatalf("left wall hull bounds = %+v, want x -1..-0.5 and top at y 1", left)
	}
	if !walls.Shape.Children[1].Trigger || walls.Shape.Children[0].Trigger {
		t.Fatalf("trigger flags = %v, %v; want false, true", walls.Shape.Children[0].Trigger, walls.Shape.Children[1].Trigger)
	}
}

func TestCollider3DShapesValidation(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	for _, tc := range []struct {
		name   string
		shapes any
		want   string
	}{
		{"not a list", "box", "want a list of shape mappings"},
		{"not a mapping", []any{"box"}, "shape 0 must be a mapping"},
		{"unknown field", []any{map[string]any{"shape": "box", "colour": "red"}}, `shape 0 field "colour"`},
		{"concave shape", []any{map[string]any{"shape": "trimesh"}}, `shape 0 field "shape"`},
		{"node on a box", []any{map[string]any{"shape": "box"}, map[string]any{"shape": "box", "node": "Wall"}}, `shape 1 field "node"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := reg.Resolve("collider3d", map[string]any{"shapes": tc.shapes})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Resolve error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	got, err := sceneformat.ParseColliderShapes3D([]any{map[string]any{"shape": "sphere"}})
	if err != nil || len(got) != 1 || got[0]["radius"] != 0.5 || got[0]["isTrigger"] != false {
		t.Fatalf("ParseColliderShapes3D = %v, %v; want one sphere with defaults filled in", got, err)
	}
}

// roadGLTF is a road of two collider nodes of the kind suffix names (for example "boxcolonly"), an icy left half 6 wide with its top at y 0.5 and a gravel right half 2 cm lower so a crate steps down onto it instead of catching the seam, each with extrasFmt formatted with its friction and surface ("" for none).
func roadGLTF(suffix, extrasFmt string) []byte {
	extras := func(friction float64, surface string) string {
		if extrasFmt == "" {
			return ""
		}
		return fmt.Sprintf(`, "extras": `+extrasFmt, friction, surface)
	}
	return unitCubeGLTF(fmt.Sprintf(`[
  {"name": "Ice-%s", "mesh": 0, "translation": [-3, 0.25, 0], "scale": [6, 0.5, 4]%s},
  {"name": "Gravel-%s", "mesh": 0, "translation": [3, 0.24, 0], "scale": [6, 0.48, 4]%s}
]`, suffix, extras(0, "ice"), suffix, extras(1, "gravel")), []int{0, 1})
}

// slideCrateAcrossRoad builds a static object drawing model and a 0.5 m crate pushed at 4 m/s along +X from x = -5, and returns the scene with the crate's X position and velocity after 0.5 s, while it is still on the left half, and after 4 s.
func slideCrateAcrossRoad(t *testing.T, model []byte) (ps *sceneformat.PhysicsScene, midX, midVX, endX, endVX float32) {
	t.Helper()
	ps = buildModelCollidersScene(t, sceneformat.FSAssets{FS: fstest.MapFS{"models/road.gltf": &fstest.MapFile{Data: model}}},
		sceneformat.ObjectDoc{
			ID: "road", Model: "models/road.gltf",
			Components: map[string]any{"body3d": map[string]any{"version": 1, "kind": "static"}},
		},
		sceneformat.ObjectDoc{
			ID: "crate", X: -5, Y: 0.75,
			Components: map[string]any{
				"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "vx": 4.0, "lockRotation": true},
				"collider3d": map[string]any{"version": 1, "shape": "box", "width": 0.5, "height": 0.5, "depth": 0.5},
			},
		},
	)
	stepPhysics(ps, 0.5)
	crate := ps.Bodies3D["crate"]
	midX, midVX = crate.Pos.X, crate.Vel.X
	stepPhysics(ps, 3.5)
	return ps, midX, midVX, crate.Pos.X, crate.Vel.X
}

func TestBuildPhysics3DModelCollidersPerNodeSurfaces(t *testing.T) {
	const surfaced = `{"collider": {"friction": %v, "surface": %q}}`
	for _, tc := range []struct {
		name, suffix string
	}{
		{"compound of boxes", "boxcolonly"},
		{"static triangle mesh", "colonly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Without per-node values the road's own friction stops the crate on the left half, as before.
			_, _, _, endX, endVX := slideCrateAcrossRoad(t, roadGLTF(tc.suffix, ""))
			if !(endX <= -2) || !(math.Abs(float64(endVX)) <= 0.05) {
				t.Fatalf("crate on a plain road ends at x %v moving %v, want it stopped on the left half", endX, endVX)
			}

			ps, midX, midVX, endX, endVX := slideCrateAcrossRoad(t, roadGLTF(tc.suffix, surfaced))
			if !(midX <= -2) || !(midVX >= 3.9) {
				t.Fatalf("crate on the ice is at x %v moving %v after 0.5 s, want it still sliding at about 4 m/s", midX, midVX)
			}
			if !(endX >= 0.3) || !(endX <= 3) || !(math.Abs(float64(endVX)) <= 0.05) {
				t.Fatalf("crate ends at x %v moving %v, want it stopped on the gravel near the seam", endX, endVX)
			}
			for _, probe := range []struct {
				x    float32
				name string
			}{{-3, "ice"}, {3, "gravel"}} {
				hit, ok := ps.World3D.RaycastFirst(physics3d.Vec3{X: probe.x, Y: 2}, physics3d.Vec3{X: probe.x, Y: -1})
				if m := hit.Material(); !ok || m == nil || m.Name != probe.name {
					t.Fatalf("ray at x %v hit %+v with material %+v, want %q", probe.x, hit, m, probe.name)
				}
			}
		})
	}
}
