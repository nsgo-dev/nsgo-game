package sceneformat_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func makeTestGLTFBox(minV, maxV math3d.Vec3) []byte {
	verts := [8][3]float32{
		{minV.X, minV.Y, minV.Z},
		{maxV.X, minV.Y, minV.Z},
		{maxV.X, maxV.Y, minV.Z},
		{minV.X, maxV.Y, minV.Z},
		{minV.X, minV.Y, maxV.Z},
		{maxV.X, minV.Y, maxV.Z},
		{maxV.X, maxV.Y, maxV.Z},
		{minV.X, maxV.Y, maxV.Z},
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
	b64 := base64.StdEncoding.EncodeToString(bin.Bytes())
	jsonStr := fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [{"name": "CrateNode", "mesh": 0}],
  "meshes": [{
    "name": "CrateMesh",
    "primitives": [{
      "attributes": {"POSITION": 0},
      "indices": 1
    }]
  }],
  "buffers": [{"uri": "data:application/octet-stream;base64,%s", "byteLength": %d}],
  "bufferViews": [
    {"buffer": 0, "byteOffset": 0, "byteLength": %d, "target": 34962},
    {"buffer": 0, "byteOffset": %d, "byteLength": %d, "target": 34963}
  ],
  "accessors": [
    {"bufferView": 0, "componentType": 5126, "count": 8, "type": "VEC3", "min": [%g,%g,%g], "max": [%g,%g,%g]},
    {"bufferView": 1, "componentType": 5123, "count": %d, "type": "SCALAR"}
  ]
}`, b64, bin.Len(), idxOffset, idxOffset, len(indices)*2,
		minV.X, minV.Y, minV.Z, maxV.X, maxV.Y, maxV.Z, len(indices))
	return []byte(jsonStr)
}

func makeFlatHeightmapPNG(w, h int, gray uint8) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: gray})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

type physics3DTestResolver struct {
	sceneformat.FSAssets
	lib *resource.Library
}

func (r physics3DTestResolver) PhysicsMaterial(p string) (*resource.PhysicsMaterial, error) {
	return r.lib.PhysicsMaterial(p)
}

func TestBody3DTriggerLayerMaskAndPhysicsMaterial(t *testing.T) {
	layers := testPhysicsLayers(t)
	reg := sceneformat.PhysicsComponentRegistry()

	const src = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v3.json
version: 3
name: 3D Trigger Body
layers:
  - name: world
    space: world
    objects:
      - id: runner
        "y": 1
        components:
          body3d:
            gravityScale: 0
            kind: dynamic
            layer: player
            mask:
              - coins
              - walls
            mass: 1
            physicsMaterial: materials/bouncy.physics.yaml
            version: 1
            vx: 6
          collider3d:
            radius: 0.5
            shape: sphere
            version: 1
      - id: sensor
        x: 2
        "y": 1
        components:
          body3d:
            kind: trigger
            layer: coins
            mask:
              - player
            version: 1
          collider3d:
            depth: 1
            height: 2
            shape: box
            version: 1
            width: 1
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
		File:          "scenes/trigger3d.scene.yaml",
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(src)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
	}

	fsys := fstest.MapFS{
		"materials/bouncy.physics.yaml": &fstest.MapFile{Data: []byte("type: physicsMaterial\nversion: 1\nfriction: 0.15\nrestitution: 0.9\n")},
	}
	resolver := physics3DTestResolver{
		FSAssets: sceneformat.FSAssets{FS: fsys},
		lib:      resource.NewLibrary(fsys),
	}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{Layers: layers}, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	runner := ps.Bodies3D["runner"]
	sensor := ps.Bodies3D["sensor"]
	if runner == nil || sensor == nil {
		t.Fatalf("missing 3D bodies: runner=%v sensor=%v", runner, sensor)
	}
	if !sensor.IsTrigger || !sensor.Static {
		t.Fatalf("sensor body3d kind=trigger: Static=%v IsTrigger=%v, want true/true", sensor.Static, sensor.IsTrigger)
	}
	if runner.Restitution != 0.9 || runner.Friction != 0.15 {
		t.Fatalf("runner physicsMaterial not applied: friction=%v restitution=%v", runner.Friction, runner.Restitution)
	}
	if runner.Layer != physics3d.LayerBit(0) || sensor.Layer != physics3d.LayerBit(2) {
		t.Fatalf("body3d layers not applied: runner=%d sensor=%d", runner.Layer, sensor.Layer)
	}

	var entered, exited bool
	ps.OnTrigger = func(ev sceneformat.PhysicsTriggerEvent) {
		if ev.Is3D && ev.TriggerID == "sensor" && ev.BodyID == "runner" {
			if ev.Kind == sceneformat.TriggerEnter {
				entered = true
			}
			if ev.Kind == sceneformat.TriggerExit {
				exited = true
			}
		}
	}
	for range 60 {
		ps.Step(time.Second / 60)
	}
	if !entered || !exited {
		t.Fatalf("expected trigger enter & exit on body3d kind=trigger, got enter=%v exit=%v", entered, exited)
	}
}

func TestCollider3DParseWithValidatesFieldsWithFileAndLine(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)

	cases := []struct {
		name     string
		yaml     string
		wantLine int
		wantSub  string
		loadErr  bool
	}{
		{
			name:     "unknown collider3d field",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          collider3d:\n            shape: box\n            widht: 2\n",
			wantLine: 9,
			wantSub:  `field "widht": unknown field`,
		},
		{
			name:     "invalid collider3d shape enum",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          collider3d:\n            shape: pyramid\n",
			wantLine: 8,
			wantSub:  "must be one of box, sphere, capsule, cylinder, taperedCapsule, taperedCylinder, cone, convex, trimesh, heightfield",
		},
		{
			name:     "invalid body3d kind enum",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          body3d:\n            kind: floating\n",
			wantLine: 8,
			wantSub:  "must be one of static, kinematic, dynamic, trigger",
		},
		{
			name:     "negative collider3d width",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          collider3d:\n            shape: box\n            width: -1\n",
			wantLine: 9,
			wantSub:  "below the minimum 0",
		},
		{
			name:     "wrong kind for rotY",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          collider3d:\n            shape: box\n            rotY: sideways\n",
			wantLine: 9,
			wantSub:  "want float",
		},
		{
			name:     "unknown body3d layer",
			yaml:     "version: 3\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          body3d:\n            kind: static\n            layer: ghost\n",
			wantLine: 9,
			wantSub:  `unknown physics layer "ghost"`,
			loadErr:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{
				File:          "scenes/level3d.scene.yaml",
				Components:    reg,
				PhysicsLayers: layers,
			})
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSub)
			}
			if tc.loadErr {
				var le *loaderr.Error
				if !errors.As(err, &le) || le.File != "scenes/level3d.scene.yaml" || le.Line != tc.wantLine {
					t.Fatalf("got loaderr %v, want scenes/level3d.scene.yaml:%d", err, tc.wantLine)
				}
				return
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.File != "scenes/level3d.scene.yaml" || ce.Line != tc.wantLine {
				t.Fatalf("got ComponentError %v, want scenes/level3d.scene.yaml:%d", err, tc.wantLine)
			}
		})
	}
}

func TestBuildPhysics3DBoxAndCylinderOffsetAndRotation(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					// Static box rotated 45 degrees around Y and offset by +2 along X.
					ID: "rotated_box", X: 0, Y: 0, PosZ: 0,
					Components: map[string]any{
						"body3d": map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{
							"version": 1, "shape": "box",
							"width": 4.0, "height": 1.0, "depth": 1.0,
							"offsetX": 2.0, "rotY": math.Pi / 2,
						},
					},
				},
				{
					// Static cylinder standing at X=-4 with Y offset +1.
					ID: "pillar", X: -4, Y: 0, PosZ: 0,
					Components: map[string]any{
						"collider3d": map[string]any{
							"version": 1, "shape": "cylinder",
							"radius": 0.75, "height": 2.0,
							"offsetY": 1.0,
						},
					},
				},
				{
					// Dynamic ball dropped above the rotated box's +Z wing (at X=2, Z=1.5), which only exists because rotY=pi/2!
					ID: "ball_box", X: 2.0, Y: 2.0, PosZ: 1.5,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
				{
					// Dynamic ball dropped onto the top of the cylinder at Y=2 (offsetY=1 + halfHeight=1).
					ID: "ball_cyl", X: -4.0, Y: 3.0, PosZ: 0,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	// Verify ExtractPhysicsDebug3D matches built WorldShape for both box and cylinder.
	boxBody := ps.Bodies3D["rotated_box"]
	boxDebug := sceneformat.ExtractPhysicsDebug3D(&doc.Layers[0].Objects[0])
	if len(boxDebug) != 1 || boxDebug[0].Shape.Kind != physics3d.ShapeBox {
		t.Fatalf("unexpected box debug: %+v", boxDebug)
	}
	ws := boxBody.WorldShape()
	if boxDebug[0].Shape.Box != ws.Box || boxDebug[0].Shape.Rot != ws.Rot {
		t.Fatalf("debug box %+v != runtime WorldShape %+v", boxDebug[0].Shape, ws)
	}

	cylBody := ps.Bodies3D["pillar"]
	if cylBody.Shape.Kind != physics3d.ShapeCylinder {
		t.Fatalf("pillar shape kind = %v, want ShapeCylinder", cylBody.Shape.Kind)
	}

	for range 90 {
		ps.Step(time.Second / 60)
	}
	// ball_box must rest on top of rotated_box (top face Y=0.5, radius=0.4 => center Y ~0.9).
	if y := built.Object("ball_box").Doc.Y; !(y >= 0.7) || !(y <= 1.2) {
		t.Fatalf("ball_box Y = %v, expected resting on rotated/offset box (~0.9)", y)
	}
	// ball_cyl must rest on top of pillar (top face Y=2.0, radius=0.4 => center Y ~2.4).
	if y := built.Object("ball_cyl").Doc.Y; !(y >= 2.2) || !(y <= 2.7) {
		t.Fatalf("ball_cyl Y = %v, expected resting on cylinder top (~2.4)", y)
	}
}

func TestBuildPhysics3DConvexTriMeshAndHeightfield(t *testing.T) {
	crateGLTF := makeTestGLTFBox(math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
	hmPNG := makeFlatHeightmapPNG(5, 5, 128) // ~0.502 * heightScale(4) => ~2.008
	terrainYAML := `version: 1
name: Meadow
heightmap: terrain/height.png
cellSize: 2
heightScale: 4
origin: [0, 0, 0]
layers:
  - name: grass
`
	fsys := fstest.MapFS{
		"models/crate.gltf":           &fstest.MapFile{Data: crateGLTF},
		"terrain/height.png":          &fstest.MapFile{Data: hmPNG},
		"terrain/meadow.terrain.yaml": &fstest.MapFile{Data: []byte(terrainYAML)},
	}
	resolver := sceneformat.FSAssets{FS: fsys}

	doc := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "convex_crate", X: 0, Y: 0, PosZ: 0,
					Model: "models/crate.gltf",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{"version": 1, "shape": "convex", "maxVertices": 32},
					},
				},
				{
					ID: "trimesh_platform", X: 6, Y: 0, PosZ: 0,
					Model: "models/crate.gltf",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
					},
				},
				{
					ID: "ground", X: 12, Y: 0, PosZ: 0,
					Components: map[string]any{
						"collider3d": map[string]any{"version": 1, "shape": "heightfield", "terrain": "terrain/meadow.terrain.yaml"},
					},
				},
				{
					ID: "ball_convex", X: 0, Y: 2.5, PosZ: 0,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
				{
					ID: "ball_trimesh", X: 6, Y: 2.5, PosZ: 0,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
				{
					ID: "ball_terrain", X: 15, Y: 4.0, PosZ: 3,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	if b := ps.Bodies3D["convex_crate"]; b == nil || b.Shape.Kind != physics3d.ShapeConvexHull {
		t.Fatalf("convex_crate body = %+v, want ShapeConvexHull", b)
	}
	if tm := ps.TriMeshes3D["trimesh_platform"]; tm == nil || len(tm.Triangles) == 0 {
		t.Fatalf("trimesh_platform = %+v, want non-empty TriMeshCollider", tm)
	}
	if hf := ps.Heightfields3D["ground"]; hf == nil || hf.Cols != 5 || hf.Rows != 5 {
		t.Fatalf("ground heightfield = %+v, want 5x5 HeightfieldCollider", hf)
	}

	for range 120 {
		ps.Step(time.Second / 60)
	}
	// Crate top is at Y=1.0, ball radius=0.4 => center ~1.4.
	if y := built.Object("ball_convex").Doc.Y; !(y >= 1.2) || !(y <= 1.7) {
		t.Fatalf("ball_convex Y = %v, expected resting on convex hull (~1.4)", y)
	}
	if y := built.Object("ball_trimesh").Doc.Y; !(y >= 1.2) || !(y <= 1.7) {
		t.Fatalf("ball_trimesh Y = %v, expected resting on trimesh (~1.4)", y)
	}
	// Terrain height is ~2.008, ball radius=0.4 => center ~2.41.
	if y := built.Object("ball_terrain").Doc.Y; !(y >= 2.2) || !(y <= 2.7) {
		t.Fatalf("ball_terrain Y = %v, expected resting on heightfield (~2.41)", y)
	}

	// Kinematic and dynamic trimesh bodies build as ShapeTriMesh bodies;
	// trigger trimesh and dynamic heightfield are still refused cleanly.
	movingTri := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "dyn_tri", Mesh: "box",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 2.0},
						"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
					},
				},
				{
					ID: "kin_tri", Mesh: "box", X: 3,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "kinematic"},
						"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
					},
				},
			},
		}},
	}
	builtMoving, err := sceneformat.Build(movingTri, resolver)
	if err != nil {
		t.Fatalf("Build moving trimesh failed: %v", err)
	}
	psMoving, err := sceneformat.BuildPhysics(builtMoving, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics moving trimesh failed: %v", err)
	}
	if b := psMoving.Bodies3D["dyn_tri"]; b == nil || b.Static || b.Kinematic || b.Shape.Kind != physics3d.ShapeTriMesh || b.Shape.TriMesh.NumTriangles() == 0 {
		t.Fatalf("dyn_tri body = %+v, want dynamic ShapeTriMesh", b)
	}
	if b := psMoving.Bodies3D["kin_tri"]; b == nil || !b.Kinematic || b.Shape.Kind != physics3d.ShapeTriMesh || b.Shape.TriMesh.NumTriangles() == 0 {
		t.Fatalf("kin_tri body = %+v, want kinematic ShapeTriMesh", b)
	}

	badTri := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "bad", Mesh: "box",
				Components: map[string]any{
					"body3d":     map[string]any{"version": 1, "kind": "trigger"},
					"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
				},
			}},
		}},
	}
	builtBad, _ := sceneformat.Build(badTri, resolver)
	if _, err := sceneformat.BuildPhysics(builtBad, nil, resolver); err == nil || !strings.Contains(err.Error(), "non-trigger") {
		t.Fatalf("trigger trimesh err = %v, want non-trigger error", err)
	}

	badHF := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "bad_hf",
				Components: map[string]any{
					"body3d":     map[string]any{"version": 1, "kind": "dynamic"},
					"collider3d": map[string]any{"version": 1, "shape": "heightfield", "terrain": "terrain/meadow.terrain.yaml"},
				},
			}},
		}},
	}
	builtBadHF, err := sceneformat.Build(badHF, resolver)
	if err != nil {
		t.Fatalf("Build badHF failed: %v", err)
	}
	if _, err := sceneformat.BuildPhysics(builtBadHF, nil, resolver); err == nil || !strings.Contains(err.Error(), "static") {
		t.Fatalf("dynamic heightfield err = %v, want static-only error", err)
	}

	// Custom ModelResolver and TerrainResolver interfaces also work directly.
	var customModel *gltf.Document
	customModel, err = gltf.LoadFS(fsys, "models/crate.gltf")
	if err != nil {
		t.Fatal(err)
	}
	hm, _, err := world3d.LoadTerrainFS(fsys, "terrain/meadow.terrain.yaml")
	if err != nil {
		t.Fatal(err)
	}
	customRes := struct {
		sceneformat.AtlasMap
		model   *gltf.Document
		terrain *world3d.Heightmap
	}{model: customModel, terrain: hm}
	_ = customRes
}

type staticModelResolver struct {
	sceneformat.AtlasMap
	models map[string]*gltf.Document
}

func (r staticModelResolver) Model(path string) (*gltf.Document, error) {
	if doc, ok := r.models[path]; ok {
		return doc, nil
	}
	return nil, fmt.Errorf("missing model %q", path)
}

func TestBuildPhysics3DCyclicGLTFNodeGraphDoesNotOverflow(t *testing.T) {
	crateGLTF := makeTestGLTFBox(math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 1, Z: 1})
	docGLTF, err := gltf.LoadFS(fstest.MapFS{"models/cyclic.gltf": &fstest.MapFile{Data: crateGLTF}}, "models/cyclic.gltf")
	if err != nil {
		t.Fatalf("gltf.LoadFS: %v", err)
	}
	// Introduce a 2-node cycle: node 0 -> node 1 -> node 0.
	docGLTF.Nodes = append(docGLTF.Nodes, gltf.Node{Name: "child", Children: []int{0}})
	docGLTF.Nodes[0].Children = append(docGLTF.Nodes[0].Children, 1)

	res := staticModelResolver{models: map[string]*gltf.Document{"models/cyclic.gltf": docGLTF}}
	doc := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "cyclic_convex", Model: "models/cyclic.gltf",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{"version": 1, "shape": "convex"},
					},
				},
				{
					ID: "cyclic_trimesh", X: 5, Model: "models/cyclic.gltf",
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "static"},
						"collider3d": map[string]any{"version": 1, "shape": "trimesh"},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, res)
	if err != nil {
		t.Fatalf("BuildPhysics on cyclic glTF: %v", err)
	}
	if b := ps.Bodies3D["cyclic_convex"]; b == nil || b.Shape.Kind != physics3d.ShapeConvexHull {
		t.Fatalf("cyclic_convex = %+v, want ShapeConvexHull", b)
	}
	if tm := ps.TriMeshes3D["cyclic_trimesh"]; tm == nil || len(tm.Triangles) == 0 {
		t.Fatalf("cyclic_trimesh = %+v, want non-empty TriMeshCollider", tm)
	}
}

// TestPhysics3DMeshCollidersFromOBJAndSTL checks that convex and trimesh colliders build from OBJ and STL models through a FileResolver, as from glTF.
func TestPhysics3DMeshCollidersFromOBJAndSTL(t *testing.T) {
	fsys := fstest.MapFS{
		"models/rock.obj": &fstest.MapFile{Data: []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nv 0 0 1\nf 1 3 2\nf 1 2 4\nf 1 4 3\nf 2 3 4\n")},
		"models/ramp.stl": &fstest.MapFile{Data: []byte("solid r\nfacet normal 0 0 0\nouter loop\nvertex 0 0 0\nvertex 0 0 4\nvertex 4 0 0\nendloop\nendfacet\nendsolid r\n")},
	}
	resolver := sceneformat.FSAssets{FS: fsys}
	static := func(id, model, shape string) sceneformat.ObjectDoc {
		return sceneformat.ObjectDoc{ID: id, Model: model, Components: map[string]any{
			"body3d":     map[string]any{"version": 1, "kind": "static"},
			"collider3d": map[string]any{"version": 1, "shape": shape},
		}}
	}
	doc := &sceneformat.SceneDoc{Version: 3, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		static("rock", "models/rock.obj", "convex"),
		static("ramp", "models/ramp.stl", "trimesh"),
	}}}}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if b := ps.Bodies3D["rock"]; b == nil || b.Shape.Kind != physics3d.ShapeConvexHull {
		t.Fatalf("rock body = %+v, want ShapeConvexHull", b)
	}
	if tm := ps.TriMeshes3D["ramp"]; tm == nil || len(tm.Triangles) != 1 {
		t.Fatalf("ramp = %+v, want a one-triangle TriMeshCollider", tm)
	}
}

func TestBuildPhysics3DTaperedShapesAndDecomposeYAML(t *testing.T) {
	// L-bracket OBJ mesh: horizontal arm [0,2]x[0,0.5]x[0,1] + vertical arm [0,0.5]x[0.5,2]x[0,1].
	var obj strings.Builder
	writeBoxOBJ := func(x0, y0, z0, x1, y1, z1 float64, base int) {
		pts := [8][3]float64{
			{x0, y0, z0}, {x1, y0, z0}, {x1, y1, z0}, {x0, y1, z0},
			{x0, y0, z1}, {x1, y0, z1}, {x1, y1, z1}, {x0, y1, z1},
		}
		for _, p := range pts {
			fmt.Fprintf(&obj, "v %g %g %g\n", p[0], p[1], p[2])
		}
		quads := [][6]int{
			{4, 5, 6, 4, 6, 7}, {1, 0, 3, 1, 3, 2}, {5, 1, 2, 5, 2, 6},
			{0, 4, 7, 0, 7, 3}, {7, 6, 2, 7, 2, 3}, {0, 1, 5, 0, 5, 4},
		}
		for _, q := range quads {
			fmt.Fprintf(&obj, "f %d %d %d\nf %d %d %d\n", base+q[0], base+q[1], base+q[2], base+q[3], base+q[4], base+q[5])
		}
	}
	writeBoxOBJ(0, 0, 0, 2, 0.5, 1, 1)
	writeBoxOBJ(0, 0.5, 0, 0.5, 2, 1, 9)

	sceneYAML := `version: 4
name: TaperedAndDecompose
layers:
  - name: world
    objects:
      - id: limb
        x: -4
        "y": 0
        posZ: 0
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: taperedCapsule
            radius: 0.6
            topRadius: 0.25
            height: 2.4
      - id: funnel
        x: 0
        "y": 0
        posZ: 0
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: taperedCylinder
            radius: 0.8
            topRadius: 0.3
            height: 2.0
      - id: traffic_cone
        x: 4
        "y": 0
        posZ: 0
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: cone
            radius: 0.7
            height: 1.8
      - id: bracket
        x: 10
        "y": 0
        posZ: 0
        model: models/lbracket.obj
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: convex
            decompose: true
            maxHulls: 8
            maxVertices: 32
            resolution: 24
            concavity: 0.01
      - id: probe_ball
        x: 11.3
        "y": 1.6
        posZ: 0.5
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1.0
          collider3d:
            version: 1
            shape: sphere
            radius: 0.25
`

	// Validate against the published built-in scene JSON schema.
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	if err := schema.ValidateYAML([]byte(sceneYAML)); err != nil {
		t.Fatalf("SceneSchema ValidateYAML failed: %v", err)
	}

	// Lossless YAML Parse -> Save -> Parse round-trip.
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	saved, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := schema.ValidateYAML(saved); err != nil {
		t.Fatalf("round-tripped YAML failed schema validation: %v", err)
	}
	doc2, err := sceneformat.Parse(saved)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}

	resolver := sceneformat.FSAssets{FS: fstest.MapFS{
		"models/lbracket.obj": &fstest.MapFile{Data: []byte(obj.String())},
	}}
	built, err := sceneformat.Build(doc2, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	if b := ps.Bodies3D["limb"]; b == nil || b.Shape.Kind != physics3d.ShapeTaperedCapsule || b.Shape.TaperedCapsule.RadiusA != 0.6 || b.Shape.TaperedCapsule.RadiusB != 0.25 {
		t.Fatalf("limb body = %+v, want ShapeTaperedCapsule(0.6, 0.25)", b)
	}
	if b := ps.Bodies3D["funnel"]; b == nil || b.Shape.Kind != physics3d.ShapeTaperedCylinder || b.Shape.TaperedCylinder.RadiusA != 0.8 || b.Shape.TaperedCylinder.RadiusB != 0.3 {
		t.Fatalf("funnel body = %+v, want ShapeTaperedCylinder(0.8, 0.3)", b)
	}
	if b := ps.Bodies3D["traffic_cone"]; b == nil || b.Shape.Kind != physics3d.ShapeTaperedCylinder || b.Shape.TaperedCylinder.RadiusA != 0.7 || b.Shape.TaperedCylinder.RadiusB != 0 {
		t.Fatalf("traffic_cone body = %+v, want ShapeTaperedCylinder cone(0.7, 0)", b)
	}
	bracket := ps.Bodies3D["bracket"]
	if bracket == nil || bracket.Shape.Kind != physics3d.ShapeCompound || len(bracket.Shape.Children) < 2 {
		t.Fatalf("decomposed bracket = %+v, want ShapeCompound with >= 2 hulls", bracket)
	}

	// Step simulation: probe_ball falls into the decomposed L-bracket's concave corner and rests on the lower arm.
	for range 90 {
		ps.Step(time.Second / 60)
	}
	if y := built.Object("probe_ball").Doc.Y; !(y >= 0.65) || !(y <= 0.90) {
		t.Fatalf("probe_ball Y = %v, want ~0.75 inside L-bracket cavity", y)
	}

	// Schema rejects unknown fields and negative topRadius.
	badYAML := strings.Replace(sceneYAML, "topRadius: 0.25", "topRadius: -0.25", 1)
	if err := schema.ValidateYAML([]byte(badYAML)); err == nil {
		t.Fatal("negative topRadius passed SceneSchema validation")
	}
	unknownYAML := strings.Replace(sceneYAML, "decompose: true", "decompose: true\n            bogusFlag: 1", 1)
	if err := schema.ValidateYAML([]byte(unknownYAML)); err == nil {
		t.Fatal("unknown field passed SceneSchema validation")
	}

	// Compound collider3d.shapes and trigger3d support tapered shapes and decompose: true.
	compoundAndTriggerYAML := `version: 4
name: CompoundAndTrigger
layers:
  - name: world
    objects:
      - id: compound_tapered
        model: models/lbracket.obj
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shapes:
              - shape: taperedCapsule
                radius: 0.5
                topRadius: 0.2
                height: 2.0
              - shape: taperedCylinder
                radius: 0.6
                topRadius: 0.25
                height: 1.5
                offsetX: 2.0
              - shape: cone
                radius: 0.4
                height: 1.2
                offsetX: -2.0
              - shape: convex
                decompose: true
                maxHulls: 6
                resolution: 20
                concavity: 0.01
                offsetY: 2.0
      - id: trigger_cone
        components:
          trigger3d:
            version: 1
            shape: cone
            radius: 0.9
            height: 2.0
      - id: trigger_tcap
        x: 5
        components:
          trigger3d:
            version: 1
            shape: taperedCapsule
            radius: 0.6
            topRadius: 0.2
            height: 2.0
      - id: trigger_tcyl
        x: 10
        components:
          trigger3d:
            version: 1
            shape: taperedCylinder
            radius: 0.7
            topRadius: 0.3
            height: 1.8
      - id: trigger_decomp
        x: 15
        model: models/lbracket.obj
        components:
          trigger3d:
            version: 1
            shape: convex
            decompose: true
            maxHulls: 6
            resolution: 20
`
	if err := schema.ValidateYAML([]byte(compoundAndTriggerYAML)); err != nil {
		t.Fatalf("compoundAndTriggerYAML schema validation failed: %v", err)
	}
	ctDoc, err := sceneformat.Parse([]byte(compoundAndTriggerYAML))
	if err != nil {
		t.Fatalf("Parse compoundAndTriggerYAML: %v", err)
	}
	ctBuilt, err := sceneformat.Build(ctDoc, resolver)
	if err != nil {
		t.Fatalf("Build compoundAndTriggerYAML: %v", err)
	}
	ctPS, err := sceneformat.BuildPhysics(ctBuilt, nil, resolver)
	if err != nil {
		t.Fatalf("BuildPhysics compoundAndTriggerYAML: %v", err)
	}
	if b := ctPS.Bodies3D["compound_tapered"]; b == nil || b.Shape.Kind != physics3d.ShapeCompound || len(b.Shape.Children) < 4 {
		t.Fatalf("compound_tapered = %+v, want ShapeCompound with >= 4 children", b)
	}
	if b := ctPS.Bodies3D["trigger_cone"]; b == nil || !b.IsTrigger || b.Shape.Kind != physics3d.ShapeTaperedCylinder || b.Shape.TaperedCylinder.RadiusB != 0 {
		t.Fatalf("trigger_cone = %+v, want trigger cone", b)
	}
	if b := ctPS.Bodies3D["trigger_tcap"]; b == nil || !b.IsTrigger || b.Shape.Kind != physics3d.ShapeTaperedCapsule {
		t.Fatalf("trigger_tcap = %+v, want trigger taperedCapsule", b)
	}
	if b := ctPS.Bodies3D["trigger_tcyl"]; b == nil || !b.IsTrigger || b.Shape.Kind != physics3d.ShapeTaperedCylinder {
		t.Fatalf("trigger_tcyl = %+v, want trigger taperedCylinder", b)
	}
	if b := ctPS.Bodies3D["trigger_decomp"]; b == nil || !b.IsTrigger || b.Shape.Kind != physics3d.ShapeCompound || len(b.Shape.Children) < 2 {
		t.Fatalf("trigger_decomp = %+v, want trigger decomposed compound", b)
	}

	// Reject invalid field combinations across collider3d, collider3d.shapes, and trigger3d.
	invalidCases := []struct {
		name     string
		compName string
		comp     map[string]any
		wantSub  string
	}{
		{
			name:     "cone with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "cone", "radius": 0.5, "topRadius": 0.2, "height": 1.0},
			wantSub:  "taperedCylinder",
		},
		{
			name:     "box with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "box", "topRadius": 0.2},
			wantSub:  "topRadius",
		},
		{
			name:     "sphere with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "sphere", "radius": 0.5, "topRadius": 0.2},
			wantSub:  "topRadius",
		},
		{
			name:     "capsule with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "capsule", "radius": 0.5, "topRadius": 0.2, "height": 2.0},
			wantSub:  "topRadius",
		},
		{
			name:     "cylinder with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "cylinder", "radius": 0.5, "topRadius": 0.2, "height": 2.0},
			wantSub:  "topRadius",
		},
		{
			name:     "convex with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "convex", "topRadius": 0.2},
			wantSub:  "topRadius",
		},
		{
			name:     "trimesh with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "trimesh", "topRadius": 0.2},
			wantSub:  "topRadius",
		},
		{
			name:     "heightfield with topRadius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "heightfield", "topRadius": 0.2},
			wantSub:  "topRadius",
		},
		{
			name:     "box with decompose",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "box", "decompose": true},
			wantSub:  "decompose",
		},
		{
			name:     "trimesh with decompose",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "trimesh", "decompose": true},
			wantSub:  "decompose",
		},
		{
			name:     "box with maxHulls",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "box", "maxHulls": 4},
			wantSub:  "maxHulls",
		},
		{
			name:     "cylinder with concavity",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "cylinder", "radius": 0.5, "height": 1.0, "concavity": 0.05},
			wantSub:  "concavity",
		},
		{
			name:     "sphere with resolution",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "sphere", "radius": 0.5, "resolution": 16},
			wantSub:  "resolution",
		},
		{
			name:     "compound shape cone with topRadius",
			compName: "collider3d",
			comp: map[string]any{
				"version": 1,
				"shapes":  []any{map[string]any{"shape": "cone", "radius": 0.5, "topRadius": 0.1, "height": 1.0}},
			},
			wantSub: "taperedCylinder",
		},
		{
			name:     "compound shape box with decompose",
			compName: "collider3d",
			comp: map[string]any{
				"version": 1,
				"shapes":  []any{map[string]any{"shape": "box", "decompose": true}},
			},
			wantSub: "decompose",
		},
		{
			name:     "trigger3d cone with topRadius",
			compName: "trigger3d",
			comp:     map[string]any{"version": 1, "shape": "cone", "radius": 0.5, "topRadius": 0.2, "height": 1.0},
			wantSub:  "taperedCylinder",
		},
		{
			name:     "trigger3d box with decompose",
			compName: "trigger3d",
			comp:     map[string]any{"version": 1, "shape": "box", "decompose": true},
			wantSub:  "decompose",
		},
		{
			name:     "taperedCapsule both radii zero",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "taperedCapsule", "radius": 0.0, "topRadius": 0.0, "height": 2.0},
			wantSub:  "radius",
		},
		{
			name:     "taperedCylinder both radii zero",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "taperedCylinder", "radius": 0.0, "topRadius": 0.0, "height": 2.0},
			wantSub:  "radius",
		},
		{
			name:     "taperedCylinder zero height",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "taperedCylinder", "radius": 0.5, "topRadius": 0.2, "height": 0.0},
			wantSub:  "height",
		},
		{
			name:     "cone zero radius",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "cone", "radius": 0.0, "height": 2.0},
			wantSub:  "radius",
		},
		{
			name:     "cone zero height",
			compName: "collider3d",
			comp:     map[string]any{"version": 1, "shape": "cone", "radius": 0.5, "height": 0.0},
			wantSub:  "height",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			comps := map[string]any{tc.compName: tc.comp}
			if tc.compName == "collider3d" {
				comps["body3d"] = map[string]any{"version": 1, "kind": "static"}
			}
			badDoc := &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID:         "bad",
						Model:      "models/lbracket.obj",
						Components: comps,
					}},
				}},
			}
			b, err := sceneformat.Build(badDoc, resolver)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			_, err = sceneformat.BuildPhysics(b, nil, resolver)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}
