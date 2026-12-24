package sceneformat_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// kitGLTF is a mesh library of one tile, "block", a unit cube.
var kitGLTF = unitCubeGLTF(`[{"name": "block", "mesh": 0}]`, []int{0})

// kitGridMap is a row of three blocks, a block on its own and a mirrored block turned a quarter about +Y.
const kitGridMap = `version: 1
meshLibrary: models/kit.gltf
boxes:
  - {min: [0, 0, 0], max: [2, 0, 0], tile: block}
cells:
  - {at: [0, 0, 3], tile: block}
  - {at: [5, 0, 0], tile: block, orientation: 25}
`

func gridMapAssets() sceneformat.FSAssets {
	return sceneformat.FSAssets{FS: fstest.MapFS{
		"models/kit.gltf":         &fstest.MapFile{Data: kitGLTF},
		"levels/kit.gridmap.yaml": &fstest.MapFile{Data: []byte(kitGridMap)},
	}}
}

// referenceGridBodies returns the bodies world3d.GridMap.AddCollidersToWorld adds for kitGridMap, tagged tag.
func referenceGridBodies(t *testing.T, tag string) []*physics3d.Body {
	t.Helper()
	lib, err := world3d.LoadMeshLibraryFromGLTF(kitGLTF)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := world3d.ParseGridMap([]byte(kitGridMap))
	if err != nil {
		t.Fatal(err)
	}
	g, err := doc.Build(lib)
	if err != nil {
		t.Fatal(err)
	}
	return g.AddCollidersToWorld(physics3d.NewWorld(), world3d.GridColliderOptions{Tag: tag})
}

func nearPhysics3(a, b physics3d.Vec3, tol float64) bool {
	return math.Abs(float64(a.X-b.X)) <= tol && math.Abs(float64(a.Y-b.Y)) <= tol && math.Abs(float64(a.Z-b.Z)) <= tol
}

func gridMapScene(t *testing.T, objs ...sceneformat.ObjectDoc) *sceneformat.PhysicsScene {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objs}}}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	built, err := sceneformat.Build(doc, gridMapAssets())
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, gridMapAssets())
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	return ps
}

func TestBuildPhysicsGridMapCollidersBoxesMatchAddCollidersToWorld(t *testing.T) {
	moved := sceneformat.ObjectDoc{ID: "moved", X: 10, PosZ: -4, RotY: math.Pi / 2, GridMap: "levels/kit.gridmap.yaml", GridMapColliders: sceneformat.GridMapCollidersBoxes}
	ps := gridMapScene(t,
		sceneformat.ObjectDoc{ID: "level", GridMap: "levels/kit.gridmap.yaml", GridMapColliders: sceneformat.GridMapCollidersBoxes},
		moved,
		sceneformat.ObjectDoc{ID: "plain", X: 20, GridMap: "levels/kit.gridmap.yaml"},
	)
	if got := len(ps.GridMapBodies3D["plain"]); got != 0 || ps.TriMeshes3D["plain"] != nil {
		t.Fatalf("grid map without gridMapColliders got %d bodies, want none", got)
	}

	want := referenceGridBodies(t, "level")
	got := ps.GridMapBodies3D["level"]
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("level has %d grid map bodies, want the %d AddCollidersToWorld makes", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if !g.Static || g.Tag != "level" || g.Friction != w.Friction || g.Shape.Kind != physics3d.ShapeBox ||
			!nearPhysics3(g.Pos, w.Pos, 1e-6) || !nearPhysics3(g.Shape.Box.HalfExtents, w.Shape.Box.HalfExtents, 1e-6) {
			t.Fatalf("level body %d = (static %v, tag %q, pos %v, half %v), want (true, %q, %v, %v)", i, g.Static, g.Tag, g.Pos, g.Shape.Box.HalfExtents, "level", w.Pos, w.Shape.Box.HalfExtents)
		}
		if !slices.Contains(ps.World3D.Bodies(), g) {
			t.Fatalf("level body %d is not in World3D", i)
		}
	}

	// The moved object's boxes are the same boxes placed with the object.
	world := sceneformat.ObjectLocalTransform3D(&moved)
	rot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	got = ps.GridMapBodies3D["moved"]
	if len(got) != len(want) {
		t.Fatalf("moved has %d grid map bodies, want %d", len(got), len(want))
	}
	for i, w := range want {
		p := world.TransformPoint(math3d.Vec3{X: w.Pos.X, Y: w.Pos.Y, Z: w.Pos.Z})
		if g := got[i]; !nearPhysics3(g.Pos, physics3d.Vec3{X: p.X, Y: p.Y, Z: p.Z}, 1e-4) || !(math.Abs(float64(g.Rot.Dot(rot))) >= 1-1e-6) || !nearPhysics3(g.Shape.Box.HalfExtents, w.Shape.Box.HalfExtents, 1e-6) {
			t.Fatalf("moved body %d = (pos %v, rot %v), want (%v, %v)", i, g.Pos, g.Rot, p, rot)
		}
	}

	// A ball dropped on the row comes to rest on top of it, at y = 1 + radius.
	ball := ps.World3D.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 1.5, Y: 3, Z: 0.5}, 1))
	stepPhysics(ps, 3)
	if y := ball.Pos.Y; !(math.Abs(float64(y)-1.25) <= 0.05) {
		t.Fatalf("ball rests at y = %v, want 1.25 on the grid map's colliders", y)
	}
}

func TestBuildPhysics3DGridMapCollidersMeshFacesOutward(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Kit
layers:
  - name: world
    objects:
      - {id: solid, gridMap: levels/kit.gridmap.yaml, gridMapColliders: mesh}
      - {id: boxed, x: 20, gridMap: levels/kit.gridmap.yaml, gridMapColliders: boxes}
`))
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewNode(""))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.BuildPhysics3D(nodes, nil, nil, gridMapAssets())
	if err != nil {
		t.Fatalf("BuildPhysics3D: %v", err)
	}
	if got, want := len(built.GridMapBodies["boxed"]), len(referenceGridBodies(t, "boxed")); got != want {
		t.Fatalf("BuildPhysics3D made %d grid map bodies, want %d", got, want)
	}
	tm := built.TriMeshes["solid"]
	if tm == nil || tm.Tag != "solid" {
		t.Fatalf("solid trimesh = %+v, want one tagged solid", tm)
	}
	if got := len(tm.Triangles); got != 5*12 {
		t.Fatalf("solid trimesh has %d triangles, want 60 (5 cubes of 12)", got)
	}
	// Every triangle of the isolated cells, the mirrored one included, faces away from its cube's center.
	for _, center := range []physics3d.Vec3{{X: 0.5, Y: 0.5, Z: 3.5}, {X: 5.5, Y: 0.5, Z: 0.5}} {
		faces := 0
		for _, tri := range tm.Triangles {
			c := tri.A.Add(tri.B).Add(tri.C).Scale(1.0 / 3)
			if !nearPhysics3(c, center, 0.5+1e-4) {
				continue
			}
			faces++
			if n := tri.B.Sub(tri.A).Cross(tri.C.Sub(tri.A)); !(n.Dot(c.Sub(center)) > 0) {
				t.Fatalf("triangle %v of the cube at %v faces inward", tri, center)
			}
		}
		if faces != 12 {
			t.Fatalf("cube at %v has %d triangles, want 12", center, faces)
		}
	}
}

func TestGridMapCollidersValidation(t *testing.T) {
	cases := []struct {
		name, scene, want string
	}{
		{"without gridMap", "version: 4\nname: S\nlayers:\n  - name: w\n    objects:\n      - {id: a, mesh: box, gridMapColliders: boxes}\n", "gridMapColliders requires gridMap"},
		{"unknown mode", "version: 4\nname: S\nlayers:\n  - name: w\n    objects:\n      - {id: a, gridMap: levels/kit.gridmap.yaml, gridMapColliders: hull}\n", `gridMapColliders "hull" must be`},
		{"old version", "version: 3\nname: S\nlayers:\n  - name: w\n    objects:\n      - {id: a, gridMap: levels/kit.gridmap.yaml, gridMapColliders: boxes}\n", "gridMapColliders needs version 4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.scene))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestGridMapCollidersOverride(t *testing.T) {
	inner := `version: 4
name: Room
layers:
  - name: w
    objects:
      - {id: floor, gridMap: levels/kit.gridmap.yaml}
`
	outer := `version: 4
name: Level
layers:
  - name: w
    objects:
      - id: room
        scene: rooms/room.scene.yaml
        overrides:
          floor: {gridMapColliders: mesh}
`
	assets := gridMapAssets()
	assets.FS.(fstest.MapFS)["rooms/room.scene.yaml"] = &fstest.MapFile{Data: []byte(inner)}
	doc, err := sceneformat.Parse([]byte(outer))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := sceneformat.Resolve(doc, assets)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var floor *sceneformat.ObjectDoc
	var find func(objs []sceneformat.ObjectDoc)
	find = func(objs []sceneformat.ObjectDoc) {
		for i := range objs {
			if strings.HasSuffix(objs[i].ID, "floor") {
				floor = &objs[i]
			}
			find(objs[i].Children)
		}
	}
	for _, l := range resolved.Layers {
		find(l.Objects)
	}
	if floor == nil || floor.GridMapColliders != sceneformat.GridMapCollidersMesh {
		t.Fatalf("resolved floor = %+v, want gridMapColliders mesh from the override", floor)
	}
}
