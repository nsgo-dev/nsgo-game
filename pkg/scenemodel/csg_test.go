package scenemodel_test

import (
	"fmt"
	"image"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const csgRoomSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: room
        csg:
          op: union
          collision: true
          collisionLayer: 1
          collisionMask: 3
        children:
          - id: shell
            csg: {shape: box, size: [10, 4, 8]}
            material: materials/plaster.material.yaml
          - id: hollow
            csg: {shape: box, size: [9.6, 3.8, 7.6], op: subtract}
            material: materials/inner.material.yaml
          - id: door
            csg: {shape: box, size: [1, 2.4, 1.6], op: subtract}
            material: materials/trim.material.yaml
            x: 4.8
            y: -0.7
            posZ: 0
          - id: window
            csg: {shape: box, size: [2.2, 1.4, 1.0], op: subtract}
            material: materials/trim.material.yaml
            x: 0
            y: 0.3
            posZ: 3.9
      - id: ground
        csg:
          op: union
          collision: true
        children:
          - id: slab
            csg: {shape: box, size: [24, 0.2, 24]}
            material: materials/plaster.material.yaml
            y: -2.1
`

func csgTestAssetsFS() fstest.MapFS {
	return fstest.MapFS{
		"materials/plaster.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Plaster\nbaseColor: '#d9d2c5'\nroughness: 0.9\n")},
		"materials/inner.material.yaml":   &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Inner\nbaseColor: '#5c7a99'\nroughness: 0.85\n")},
		"materials/trim.material.yaml":    &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: Trim\nbaseColor: '#c96f4b'\nroughness: 0.6\n")},
	}
}

func csgTestAssets() *scenemodel.Assets {
	return scenemodel.NewAssets(csgTestAssetsFS())
}

func TestCSGRoomBuildColliderAndDoorwayWalkthrough(t *testing.T) {
	scenemodel.ClearCSGCache()
	doc, err := sceneformat.Parse([]byte(csgRoomSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Only root combiners ("room" and "ground") become drawables; CSG children are consumed.
	if len(built.Drawables) != 2 {
		t.Fatalf("Drawables = %d, want 2 (room and ground)", len(built.Drawables))
	}
	roomDrawable := built.Drawables[0]
	if roomDrawable.Object != "room" {
		t.Fatalf("first drawable = %q, want room", roomDrawable.Object)
	}
	// Exterior plaster, interior blue walls, and terracotta door/window trim => 3 parts.
	if len(roomDrawable.Parts) != 3 {
		t.Fatalf("room parts = %d, want 3 materials", len(roomDrawable.Parts))
	}

	// Verify collider generation with Layer and Mask.
	tm := built.CSGColliders["room"]
	if tm == nil || len(tm.Triangles) == 0 {
		t.Fatalf("missing room CSG TriMeshCollider")
	}
	if tm.Layer != 1 || tm.Mask != 3 || tm.Tag != "room" {
		t.Fatalf("room collider metadata = (tag=%q, layer=%d, mask=%d), want (room, 1, 3)", tm.Tag, tm.Layer, tm.Mask)
	}

	// Register colliders in a physics3d world and walk a CharacterController through the subtracted doorway!
	w := physics3d.NewWorld()
	added := built.AddCSGCollidersToWorld(w)
	if len(added) != 2 {
		t.Fatalf("AddCSGCollidersToWorld added %d, want 2", len(added))
	}

	// Walk through doorway at z = 0 from x = 2.0 to outside x >= 6.0.
	walker := physics3d.NewCharacterController(physics3d.Vec3{X: 2.0, Y: -1.89, Z: 0}, 0.35, 1.8)
	for range 120 {
		walker.Move(w, physics3d.Vec3{X: 4.0}, time.Second/60)
	}
	if !(walker.Pos.X >= 6.0) {
		t.Fatalf("character blocked by doorway: pos = %v, want X >= 6.0", walker.Pos)
	}

	// Walk into solid wall at z = 2.5: must be blocked before x = 4.6.
	blocked := physics3d.NewCharacterController(physics3d.Vec3{X: 2.0, Y: -1.89, Z: 2.5}, 0.35, 1.8)
	for range 120 {
		blocked.Move(w, physics3d.Vec3{X: 4.0}, time.Second/60)
	}
	if !(blocked.Pos.X <= 4.6) {
		t.Fatalf("character passed through solid wall: pos = %v, want X <= 4.6", blocked.Pos)
	}
}

func TestCSGRoomGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(csgRoomSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "csg_room"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 9.5, Y: 4.8, Z: 10.5}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 60)
	cam.LookAt(math3d.Vec3{X: 1.0, Y: -0.2, Z: 0.5}, math3d.Vec3Up())

	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.6, Y: -0.7, Z: -0.5},
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 3.0,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "csg_room",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	assertReference(t, gametest.GoldenPath("", "csg_room"), img)
}

func TestCSGPolygonPathTorusMeshAndBake(t *testing.T) {
	fsys := csgTestAssetsFS()
	fsys["models/crate.glb"] = &fstest.MapFile{Data: crateGLB(t)}
	assets := scenemodel.NewAssets(fsys)

	yamlSrc := `version: 4
layers:
  - name: world
    objects:
      - id: road_path
        path3d:
          points:
            - p: [0, 0, 0]
              out: [0, 0, -2]
            - p: [3, 0, -6]
              in: [-2, 0, 0]
      - id: complex
        csg: {op: union, collision: true}
        children:
          - id: road
            csg:
              shape: polygon
              points: [[-0.5, 0], [0.5, 0], [0.5, 0.2], [-0.5, 0.2]]
              mode: path
              path: road_path
              interval: 0.5
              rotation: pathFollow
            material: materials/plaster.material.yaml
          - id: ring
            csg: {shape: torus, radius: 1.5, tubeRadius: 0.3, segments: 16, rings: 8}
            material: materials/trim.material.yaml
            y: 1.5
          - id: crate_cut
            csg: {shape: mesh, mesh: models/crate.glb, op: union}
            x: -3
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) < 2 {
		t.Fatalf("unexpected drawables: %d", len(built.Drawables))
	}
	if built.CSGColliders["complex"] == nil || len(built.CSGColliders["complex"].Triangles) == 0 {
		t.Fatal("expected non-empty TriMeshCollider for complex CSG")
	}

	glb, tris, err := scenemodel.BakeCSG(doc, "complex", assets)
	if err != nil {
		t.Fatalf("BakeCSG: %v", err)
	}
	if tris == 0 || len(glb) == 0 {
		t.Fatalf("BakeCSG returned empty output: tris=%d bytes=%d", tris, len(glb))
	}
	loaded, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load baked CSG: %v", err)
	}
	if len(loaded.Meshes) != 1 || len(loaded.Meshes[0].Primitives) < 2 {
		t.Fatalf("baked GLB meshes = %d primitives = %d", len(loaded.Meshes), len(loaded.Meshes[0].Primitives))
	}
}

// csgCollider builds a scene whose only object is the CSG combiner "c" written by objectYAML and returns its collider.
func csgCollider(t *testing.T, objectYAML string) *physics3d.TriMeshCollider {
	t.Helper()
	scenemodel.ClearCSGCache()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n" + objectYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tm := built.CSGColliders["c"]
	if tm == nil || len(tm.Triangles) == 0 {
		t.Fatal("missing CSG collider for c")
	}
	return tm
}

// TestCSGOpOnRootAndFirstChild pins the rule CSGDoc.Op documents: a root combiner needs no op and combines its children the same whatever op it names, and the first CSG child starts the result whatever its op.
func TestCSGOpOnRootAndFirstChild(t *testing.T) {
	const children = `        children:
          - {id: a, csg: {shape: box, size: [4, 4, 4]}}
          - {id: b, csg: {shape: box, size: [2, 2, 2]}, x: 2}
`
	want := csgCollider(t, "      - id: c\n        csg: {collision: true}\n"+children)
	if maxX := want.Bounds.Center.X + want.Bounds.HalfExtents.X; !(maxX >= 2.9) {
		t.Fatalf("root combiner without op: bounds %v, want the union reaching x = 3", want.Bounds)
	}
	for _, op := range []string{"union", "subtract", "intersection"} {
		got := csgCollider(t, "      - id: c\n        csg: {op: "+op+", collision: true}\n"+children)
		if len(got.Triangles) != len(want.Triangles) || got.Bounds != want.Bounds {
			t.Errorf("root combiner op %s: %d triangles in %v, want %d in %v as without op", op, len(got.Triangles), got.Bounds, len(want.Triangles), want.Bounds)
		}
	}

	plain := csgCollider(t, "      - id: c\n        csg: {collision: true}\n        children:\n          - {id: a, csg: {shape: box, size: [4, 4, 4]}}\n")
	first := csgCollider(t, "      - id: c\n        csg: {collision: true}\n        children:\n          - {id: a, csg: {shape: box, size: [4, 4, 4], op: subtract}}\n")
	if len(first.Triangles) != len(plain.Triangles) || first.Bounds != plain.Bounds {
		t.Errorf("first child op subtract: %d triangles in %v, want %d in %v as without op", len(first.Triangles), first.Bounds, len(plain.Triangles), plain.Bounds)
	}
}

// csgRingRadii returns the largest distance from the Y axis of the mesh's vertices on its bottom (y = -height/2) and top (y = +height/2) planes.
func csgRingRadii(m render3d.Mesh, height float32) (bottom, top float32) {
	const eps = 1e-4
	for _, p := range m.Positions {
		r := float32(math.Hypot(float64(p.X), float64(p.Z)))
		switch {
		case math.Abs(float64(p.Y+height/2)) < eps:
			bottom = max(bottom, r)
		case math.Abs(float64(p.Y-height/2)) < eps:
			top = max(top, r)
		}
	}
	return bottom, top
}

func buildCSGShape(t *testing.T, shape string) render3d.Mesh {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, csg: {op: union}, children: [{id: c, csg: " + shape + "}]}]}]\n"))
	if err != nil {
		t.Fatalf("Parse(%s): %v", shape, err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build(%s): %v", shape, err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("Build(%s) drawables = %+v, want one drawable with one part", shape, built.Drawables)
	}
	return built.Drawables[0].Parts[0].Mesh
}

func TestCSGCylinderAndConeTopRadius(t *testing.T) {
	scenemodel.ClearCSGCache()
	for _, tc := range []struct {
		shape       string
		bottom, top float32
	}{
		{"{shape: cylinder, radius: 1, topRadius: 0.5, height: 2, segments: 16}", 1, 0.5},
		{"{shape: cylinder, radius: 0.5, topRadius: 1.5, height: 2, segments: 16}", 0.5, 1.5},
		{"{shape: cone, radius: 1, topRadius: 0.25, height: 2, segments: 16}", 1, 0.25},
		{"{shape: cone, radius: 0, topRadius: 1, height: 2, segments: 16}", 0, 1},
		{"{shape: cylinder, radius: 1, height: 2, segments: 16}", 1, 1},
		{"{shape: cone, radius: 1, height: 2, segments: 16}", 1, 0},
	} {
		bottom, top := csgRingRadii(buildCSGShape(t, tc.shape), 2)
		if !(math.Abs(float64(bottom-tc.bottom)) <= 1e-4) || !(math.Abs(float64(top-tc.top)) <= 1e-4) {
			t.Errorf("%s ring radii = (bottom %v, top %v), want (%v, %v)", tc.shape, bottom, top, tc.bottom, tc.top)
		}
	}

	// Scenes without topRadius build exactly the mesh csg.Cylinder and csg.Cone build.
	for shape, want := range map[string]func() (*csg.Solid, error){
		"{shape: cylinder, radius: 1, height: 2, segments: 16}": func() (*csg.Solid, error) { return csg.Cylinder(1, 2, 16) },
		"{shape: cone, radius: 1, height: 2, segments: 16}":     func() (*csg.Solid, error) { return csg.Cone(1, 2, 16) },
	} {
		solid, err := want()
		if err != nil {
			t.Fatal(err)
		}
		wantMesh := solid.ToMesh().Mesh
		got := buildCSGShape(t, shape)
		if !reflect.DeepEqual(got.Positions, wantMesh.Positions) || !reflect.DeepEqual(got.Indices, wantMesh.Indices) {
			t.Errorf("%s mesh differs from the csg package's own shape", shape)
		}
	}

	// The CSG cache tells frustums with different top radii apart.
	_, first := csgRingRadii(buildCSGShape(t, "{shape: cylinder, radius: 1, topRadius: 0.5, height: 2}"), 2)
	_, second := csgRingRadii(buildCSGShape(t, "{shape: cylinder, radius: 1, topRadius: 0.75, height: 2}"), 2)
	if !(math.Abs(float64(first-0.5)) <= 1e-4) || !(math.Abs(float64(second-0.75)) <= 1e-4) {
		t.Fatalf("top radii across cached builds = %v then %v, want 0.5 then 0.75", first, second)
	}
}

// csgTubeYAML is issue #3205's repro: a tube of radius r and the given segments swept along the Path3D "route", whose middle point sits at midY.
func csgTubeYAML(r float32, segments int, midY float32) string {
	return fmt.Sprintf(`version: 4
layers:
  - name: world
    objects:
      - id: route
        path3d:
          points:
            - {p: [-2, 0, 0], out: [1, 1.5, 0]}
            - {p: [0, %g, -1], in: [-1, 0, 0.5], out: [1, 0, -0.5]}
            - {p: [2, 0, 0], in: [-1, 1.5, 0]}
      - id: pipe
        csg:
          shape: tube
          path: route
          radius: %g
          segments: %d
          interval: 0.05
          collision: true
`, midY, r, segments)
}

// TestCSGTubeBuildBakeAndCache pins that a tube resolves its Path3D: it builds and bakes, and its cached mesh changes with its radius, its segments and the path's points.
func TestCSGTubeBuildBakeAndCache(t *testing.T) {
	scenemodel.ClearCSGCache()
	build := func(t *testing.T, src string) *physics3d.TriMeshCollider {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(built.Drawables) != 1 {
			t.Fatalf("drawables = %d, want 1", len(built.Drawables))
		}
		c := built.CSGColliders["pipe"]
		if c == nil || len(c.Triangles) == 0 {
			t.Fatal("missing collider for the tube")
		}
		return c
	}
	base := build(t, csgTubeYAML(0.15, 24, 0.5))
	if again := build(t, csgTubeYAML(0.15, 24, 0.5)); !reflect.DeepEqual(again.Triangles, base.Triangles) {
		t.Error("rebuilding the same tube changed its mesh")
	}
	for name, src := range map[string]string{
		"radius":   csgTubeYAML(0.2, 24, 0.5),
		"segments": csgTubeYAML(0.15, 12, 0.5),
		"path":     csgTubeYAML(0.15, 24, 1.5),
	} {
		if c := build(t, src); reflect.DeepEqual(c.Triangles, base.Triangles) {
			t.Errorf("changing the tube's %s reused the cached mesh", name)
		}
	}

	doc, err := sceneformat.Parse([]byte(csgTubeYAML(0.15, 24, 0.5)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	glb, tris, err := scenemodel.BakeCSG(doc, "pipe", csgTestAssets())
	if err != nil {
		t.Fatalf("BakeCSG: %v", err)
	}
	if tris == 0 || len(glb) == 0 {
		t.Fatalf("BakeCSG returned empty output: tris=%d bytes=%d", tris, len(glb))
	}
}

// TestCSGTubeGoldenRender renders issue #3205's pipe as a tube and as the equivalent 24-point polygon sweep: the tube's radial normals shade it round, and the polygon's per-edge normals leave it faceted.
func TestCSGTubeGoldenRender(t *testing.T) {
	var ring strings.Builder
	for k := range 24 {
		a := float64(k) * math.Pi / 12
		if k > 0 {
			ring.WriteString(", ")
		}
		fmt.Fprintf(&ring, "[%.6f, %.6f]", 0.15*math.Cos(a), 0.15*math.Sin(a))
	}
	polygonYAML := strings.Replace(csgTubeYAML(0.15, 24, 0.5), "shape: tube\n", "shape: polygon\n          mode: path\n          points: ["+ring.String()+"]\n", 1)
	polygonYAML = strings.Replace(polygonYAML, "          radius: 0.15\n          segments: 24\n", "", 1)
	for _, tc := range []struct{ name, yaml string }{
		{"csg_tube", csgTubeYAML(0.15, 24, 0.5)},
		{"csg_tube_polygon_sweep", polygonYAML},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -0.9, Y: 1.1, Z: 1.4}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 30)
			cam.LookAt(math3d.Vec3{X: -0.9, Y: 0.55, Z: -0.3}, math3d.Vec3Up())
			lights := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
				Directional: []render3d.DirectionalLight{{
					Direction: math3d.Vec3{X: -0.5, Y: -0.6, Z: -0.6},
					Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
					Intensity: 1.4,
				}},
			}
			if _, err := r.Prepare(cam, lights); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            tc.name,
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			src := sr.Image()
			img := image.NewRGBA(src.Bounds())
			copy(img.Pix, src.Pix)
			assertReference(t, gametest.GoldenPath("", tc.name), img)
		})
	}
}
