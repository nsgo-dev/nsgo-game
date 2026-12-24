package gltf

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func makeTransformedSceneDoc() *Document {
	// Parent node translates (+10, 0, 0); child node rotates +90deg around Z and scales (2, 1, 1).
	// Mesh is a single CCW triangle in XY plane: (0,0,0), (1,0,0), (0,1,0), normal (0,0,1).
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(math.Pi/2))
	return &Document{
		Scene:  0,
		Scenes: []Scene{{Name: "Main", Roots: []int{0}}},
		Nodes: []Node{
			{
				Name:        "Root",
				Parent:      -1,
				Children:    []int{1},
				Translation: math3d.Vec3{X: 10, Y: 0, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Mesh:        -1,
			},
			{
				Name:        "TriChild",
				Parent:      0,
				Translation: math3d.Vec3Zero(),
				Rotation:    rot,
				Scale:       math3d.Vec3{X: 2, Y: 1, Z: 1},
				Mesh:        0,
			},
		},
		Meshes: []Mesh{
			{
				Name: "TriMesh",
				Primitives: []Primitive{
					{
						Mode:     ModeTriangles,
						Material: 0,
						Positions: []math3d.Vec3{
							{X: 0, Y: 0, Z: 0},
							{X: 1, Y: 0, Z: 0},
							{X: 0, Y: 1, Z: 0},
						},
						Normals: []math3d.Vec3{
							{X: 0, Y: 0, Z: 1},
							{X: 0, Y: 0, Z: 1},
							{X: 0, Y: 0, Z: 1},
						},
						TexCoords0: []math3d.Vec2{
							{X: 0, Y: 1},
							{X: 1, Y: 1},
							{X: 0, Y: 0},
						},
						Colors0: []math3d.Vec4{
							{X: 1, Y: 0, Z: 0, W: 1},
							{X: 0, Y: 1, Z: 0, W: 0.5},
							{X: 0, Y: 0, Z: 1, W: 1},
						},
						Indices: []uint32{0, 1, 2},
						Custom: map[string]CustomAttribute{
							"_weight": {ComponentType: ComponentFloat, Components: 1, Data: []float32{0.25, 0.5, 0.75}},
						},
					},
				},
			},
		},
		Materials: []Material{
			{
				Name:            "Painted",
				BaseColorFactor: math3d.Vec4{X: 0.8, Y: 0.4, Z: 0.2, W: 0.9},
				MetallicFactor:  0.25,
				RoughnessFactor: 0.6,
				EmissiveFactor:  math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3},
				AlphaMode:       AlphaBlend,
				BaseColorTexture: &TextureRef{
					TextureIndex: 0,
					Transform: &TextureTransform{
						Scale:  [2]float32{2, 3},
						Offset: [2]float32{0.1, 0.25},
					},
				},
				EmissiveTexture: &TextureRef{TextureIndex: 1},
				NormalTexture:   &TextureRef{TextureIndex: 2, Scale: 0.75},
			},
		},
		Textures: []Texture{
			{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1},
			{Source: 1, Sampler: -1, BasisSource: -1, WebPSource: -1},
			{Source: 2, Sampler: -1, BasisSource: -1, WebPSource: -1},
		},
		Images: []Image{
			{Name: "albedo", MimeType: "image/png", BufferView: -1},
			{Name: "emit", MimeType: "image/png", BufferView: -1},
			{Name: "norm", MimeType: "image/png", BufferView: -1},
		},
	}
}

func TestExportOBJRoundTripWithTransformsAndMTL(t *testing.T) {
	doc := makeTransformedSceneDoc()
	objBytes, mtlBytes, err := ExportOBJ(doc, OBJExportOptions{MTLName: "scene.mtl"})
	if err != nil {
		t.Fatal(err)
	}
	if len(mtlBytes) == 0 {
		t.Fatal("expected non-empty MTL bytes")
	}

	var pngBuf bytes.Buffer
	if err := encodePNG(&pngBuf); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"scene.obj":  {Data: objBytes},
		"scene.mtl":  {Data: mtlBytes},
		"albedo.png": {Data: pngBuf.Bytes()},
		"emit.png":   {Data: pngBuf.Bytes()},
		"norm.png":   {Data: pngBuf.Bytes()},
	}
	reloaded, err := LoadModelFS(fsys, "scene.obj")
	if err != nil {
		t.Fatalf("reload exported OBJ: %v\nOBJ:\n%s\nMTL:\n%s", err, objBytes, mtlBytes)
	}
	if len(reloaded.Nodes) != 1 || reloaded.Nodes[0].Name != "TriChild" {
		t.Fatalf("nodes = %+v", reloaded.Nodes)
	}
	prim := reloaded.Meshes[0].Primitives[0]
	// Expected baked world positions:
	// (0,0,0) -> (10,0,0)
	// (1,0,0) -> scale(2,1,1)=(2,0,0) -> rotZ(90)=(0,2,0) -> +(10,0,0)=(10,2,0)
	// (0,1,0) -> scale(2,1,1)=(0,1,0) -> rotZ(90)=(-1,0,0) -> +(10,0,0)=(9,0,0)
	wantPos := []math3d.Vec3{{X: 10, Y: 0, Z: 0}, {X: 10, Y: 2, Z: 0}, {X: 9, Y: 0, Z: 0}}
	for i, w := range wantPos {
		if !prim.Positions[prim.Indices[i]].ApproxEqual(w, 1e-4) {
			t.Fatalf("pos[%d] = %+v, want %+v", i, prim.Positions[prim.Indices[i]], w)
		}
		if !prim.Normals[prim.Indices[i]].ApproxEqual(math3d.Vec3{Z: 1}, 1e-4) {
			t.Fatalf("norm[%d] = %+v, want (0,0,1)", i, prim.Normals[prim.Indices[i]])
		}
	}
	// Check UV flip round-trip.
	wantUV := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 0}}
	for i, w := range wantUV {
		got := prim.TexCoords0[prim.Indices[i]]
		if !(math.Abs(float64(got.X-w.X)) <= 1e-4) || !(math.Abs(float64(got.Y-w.Y)) <= 1e-4) {
			t.Fatalf("uv[%d] = %+v, want %+v", i, got, w)
		}
	}

	mat := reloaded.Materials[0]
	if !mat.BaseColorFactor.ApproxEqual(math3d.Vec4{X: 0.8, Y: 0.4, Z: 0.2, W: 0.9}, 1e-4) {
		t.Fatalf("BaseColorFactor = %+v", mat.BaseColorFactor)
	}
	if mat.AlphaMode != AlphaBlend {
		t.Fatalf("AlphaMode = %v, want BLEND", mat.AlphaMode)
	}
	if !(math.Abs(float64(mat.RoughnessFactor-0.6)) <= 1e-4) || !(math.Abs(float64(mat.MetallicFactor-0.25)) <= 1e-4) {
		t.Fatalf("roughness=%v metallic=%v", mat.RoughnessFactor, mat.MetallicFactor)
	}
	if !mat.EmissiveFactor.ApproxEqual(math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3}, 1e-4) {
		t.Fatalf("EmissiveFactor = %+v", mat.EmissiveFactor)
	}
	if mat.BaseColorTexture == nil || mat.BaseColorTexture.Transform == nil {
		t.Fatalf("expected BaseColorTexture with KHR_texture_transform")
	}
	tt := mat.BaseColorTexture.Transform
	if !(math.Abs(float64(tt.Scale[0]-2)) <= 1e-4) || !(math.Abs(float64(tt.Scale[1]-3)) <= 1e-4) ||
		!(math.Abs(float64(tt.Offset[0]-0.1)) <= 1e-4) || !(math.Abs(float64(tt.Offset[1]-0.25)) <= 1e-4) {
		t.Fatalf("KHR_texture_transform = %+v, want scale [2,3] offset [0.1,0.25]", tt)
	}
	if mat.EmissiveTexture == nil || mat.NormalTexture == nil || !(math.Abs(float64(mat.NormalTexture.Scale-0.75)) <= 1e-4) {
		t.Fatalf("emissive=%+v normal=%+v", mat.EmissiveTexture, mat.NormalTexture)
	}
}

func TestExportOBJNoMaterialsAndMixedPrimitives(t *testing.T) {
	// Two meshes: one with UVs+normals, one with positions only. ExportOBJ must emit a uniform layout so LoadModelFS reloads cleanly.
	doc := &Document{
		Meshes: []Mesh{
			{
				Name: "Textured",
				Primitives: []Primitive{{
					Mode:       ModeTriangles,
					Material:   -1,
					Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
					Normals:    []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}},
					TexCoords0: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
				}},
			},
			{
				Name: "Plain",
				Primitives: []Primitive{{
					Mode:      ModeTriangles,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 2, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0}, {X: 2, Y: 1, Z: 0}},
				}},
			},
		},
	}
	objBytes, mtlBytes, err := ExportOBJ(doc)
	if err != nil {
		t.Fatal(err)
	}
	if mtlBytes != nil {
		t.Fatalf("expected nil mtlBytes for unmaterialed doc, got %q", mtlBytes)
	}
	reloaded, err := LoadModelFS(fstest.MapFS{"mixed.obj": {Data: objBytes}}, "mixed.obj")
	if err != nil {
		t.Fatalf("reload mixed OBJ: %v\n%s", err, objBytes)
	}
	if len(reloaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want 2", len(reloaded.Meshes))
	}
}

func TestExportSTLRoundTripBinaryAndASCII(t *testing.T) {
	// Include a mirrored node (negative X scale) to verify winding reversal keeps outward normals valid.
	doc := &Document{
		Scene:  0,
		Scenes: []Scene{{Roots: []int{0, 1}}},
		Nodes: []Node{
			{
				Name:        "Strip",
				Parent:      -1,
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3One(),
				Translation: math3d.Vec3{X: 1, Y: 2, Z: 3},
				Mesh:        0,
			},
			{
				Name:     "Mirrored",
				Parent:   -1,
				Rotation: math3d.QuatIdentity(),
				Scale:    math3d.Vec3{X: -1, Y: 1, Z: 1},
				Mesh:     1,
			},
		},
		Meshes: []Mesh{
			{
				Primitives: []Primitive{{
					Mode:     ModeTriangleStrip,
					Material: -1,
					Positions: []math3d.Vec3{
						{X: 0, Y: 0, Z: 0},
						{X: 1, Y: 0, Z: 0},
						{X: 0, Y: 1, Z: 0},
						{X: 1, Y: 1, Z: 0},
					},
				}},
			},
			{
				Primitives: []Primitive{{
					Mode:     ModeTriangles,
					Material: -1,
					Positions: []math3d.Vec3{
						{X: 0, Y: 0, Z: 0},
						{X: 1, Y: 0, Z: 0},
						{X: 0, Y: 1, Z: 0},
					},
				}},
			},
		},
	}

	for _, tc := range []struct {
		name string
		opts STLExportOptions
	}{
		{"binary", STLExportOptions{Format: STLBinary, Name: "solid_test"}},
		{"ascii", STLExportOptions{Format: STLASCII, Name: "part"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := ExportSTL(doc, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if tc.opts.Format == STLBinary {
				if bytes.HasPrefix(data, []byte("solid")) {
					t.Fatal("binary STL header must not start with \"solid\"")
				}
				if got := binary.LittleEndian.Uint32(data[80:84]); got != 3 || len(data) != 84+3*50 {
					t.Fatalf("binary STL header count=%d len=%d, want 3 and %d", got, len(data), 84+3*50)
				}
			}
			reloaded, err := LoadModelFS(fstest.MapFS{"out.stl": {Data: data}}, "out.stl")
			if err != nil {
				t.Fatalf("reload %s STL: %v", tc.name, err)
			}
			prim := reloaded.Meshes[0].Primitives[0]
			if len(prim.Positions) != 9 {
				t.Fatalf("positions = %d, want 9 (3 triangles)", len(prim.Positions))
			}
			// All 3 triangles should face +Z (strip triangles both +Z, mirrored triangle winding flipped to keep +Z).
			for i, n := range prim.Normals {
				if !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-4) {
					t.Fatalf("normal[%d] = %+v, want (0,0,1)", i, n)
				}
			}
		})
	}
}

func TestExportPLYRoundTripAllFormatsMeshAndPointCloud(t *testing.T) {
	meshDoc := makeTransformedSceneDoc()
	for _, tc := range []struct {
		name string
		opts PLYExportOptions
	}{
		{"binary_le", PLYExportOptions{Format: PLYBinaryLittleEndian}},
		{"binary_be", PLYExportOptions{Format: PLYBinaryBigEndian}},
		{"ascii_uchar", PLYExportOptions{Format: PLYASCII}},
		{"binary_le_float_color", PLYExportOptions{Format: PLYBinaryLittleEndian, FloatColors: true}},
	} {
		t.Run("mesh_"+tc.name, func(t *testing.T) {
			data, err := ExportPLY(meshDoc, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			reloaded, err := LoadPLYBytes(data)
			if err != nil {
				t.Fatalf("reload PLY (%s): %v", tc.name, err)
			}
			prim := reloaded.Meshes[0].Primitives[0]
			if prim.Mode != ModeTriangles || len(prim.Positions) != 3 || len(prim.Indices) != 3 {
				t.Fatalf("primitive = mode:%v pos:%d idx:%d", prim.Mode, len(prim.Positions), len(prim.Indices))
			}
			if !prim.Positions[1].ApproxEqual(math3d.Vec3{X: 10, Y: 2, Z: 0}, 1e-4) {
				t.Fatalf("pos[1] = %+v, want (10,2,0)", prim.Positions[1])
			}
			if !prim.Normals[0].ApproxEqual(math3d.Vec3{Z: 1}, 1e-4) {
				t.Fatalf("norm[0] = %+v, want (0,0,1)", prim.Normals[0])
			}
			tol := 1.0 / 255.0
			if tc.opts.FloatColors {
				tol = 1e-6
			}
			if !(math.Abs(float64(prim.Colors0[1].W-0.5)) <= tol) {
				t.Fatalf("color[1].W = %v, want ~0.5", prim.Colors0[1].W)
			}
			if prim.TexCoords0[0] != (math3d.Vec2{X: 0, Y: 1}) {
				t.Fatalf("uv[0] = %+v", prim.TexCoords0[0])
			}
			wAttr, ok := prim.Custom["_weight"]
			if !ok || len(wAttr.Data) != 3 || wAttr.Data[2] != 0.75 {
				t.Fatalf("_weight = %+v", wAttr)
			}
		})
	}

	// Point cloud round-trip (ModePoints, colors, normals, custom scalar attributes).
	pcDoc := &Document{
		Meshes: []Mesh{{
			Name: "Scan",
			Primitives: []Primitive{{
				Mode:      ModePoints,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -4, Y: 5, Z: -6}},
				Colors0:   []math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}, {X: 0, Y: 0.5, Z: 1, W: 0.25}},
				Custom: map[string]CustomAttribute{
					"_reflectance": {ComponentType: ComponentFloat, Components: 1, Data: []float32{0.9, 0.1}},
				},
			}},
		}},
	}
	for _, fmtOpt := range []PLYFormat{PLYASCII, PLYBinaryLittleEndian, PLYBinaryBigEndian} {
		data, err := ExportPLY(pcDoc, PLYExportOptions{Format: fmtOpt})
		if err != nil {
			t.Fatal(err)
		}
		reloaded, err := LoadPLYBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		prim := reloaded.Meshes[0].Primitives[0]
		if prim.Mode != ModePoints || len(prim.Indices) != 0 || len(prim.Positions) != 2 {
			t.Fatalf("point cloud round-trip mode=%v pos=%d idx=%d", prim.Mode, len(prim.Positions), len(prim.Indices))
		}
		if prim.Positions[1] != (math3d.Vec3{X: -4, Y: 5, Z: -6}) {
			t.Fatalf("pos[1] = %+v", prim.Positions[1])
		}
		if got := prim.Custom["_reflectance"].Data; len(got) != 2 || got[0] != 0.9 || got[1] != 0.1 {
			t.Fatalf("_reflectance = %+v", got)
		}
	}

	// Line primitives exported as PLY edges without failing.
	lineDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModeLineLoop,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}},
			}},
		}},
	}
	linePLY, err := ExportPLY(lineDoc, PLYExportOptions{Format: PLYASCII})
	if err != nil {
		t.Fatalf("ExportPLY line loop: %v", err)
	}
	if !strings.Contains(string(linePLY), "element edge 3") {
		t.Fatalf("expected element edge 3 in line PLY:\n%s", linePLY)
	}
}

func TestExportersEdgeCasesAndValidation(t *testing.T) {
	// Nil document.
	if _, _, err := ExportOBJ(nil); err == nil {
		t.Fatal("ExportOBJ(nil) succeeded")
	}
	if _, err := ExportSTL(nil); err == nil {
		t.Fatal("ExportSTL(nil) succeeded")
	}
	if _, err := ExportPLY(nil); err == nil {
		t.Fatal("ExportPLY(nil) succeeded")
	}

	// Empty document.
	empty := &Document{}
	if _, _, err := ExportOBJ(empty); err == nil {
		t.Fatal("ExportOBJ(empty) succeeded")
	}
	if _, err := ExportSTL(empty); err == nil {
		t.Fatal("ExportSTL(empty) succeeded")
	}
	if _, err := ExportPLY(empty); err == nil {
		t.Fatal("ExportPLY(empty) succeeded")
	}

	// Points-only document rejected clearly by ExportSTL, accepted by ExportPLY and ExportOBJ.
	pointsOnly := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModePoints,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
			}},
		}},
	}
	if _, err := ExportSTL(pointsOnly); err == nil || !strings.Contains(err.Error(), "triangle") {
		t.Fatalf("ExportSTL(pointsOnly) err = %v, want triangle error", err)
	}
	if _, err := ExportPLY(pointsOnly); err != nil {
		t.Fatalf("ExportPLY(pointsOnly): %v", err)
	}
	if _, _, err := ExportOBJ(pointsOnly); err != nil {
		t.Fatalf("ExportOBJ(pointsOnly): %v", err)
	}

	// Non-finite position.
	nanDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: float32(math.NaN()), Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
			}},
		}},
	}
	if _, _, err := ExportOBJ(nanDoc); err == nil {
		t.Fatal("ExportOBJ(NaN) succeeded")
	}
	if _, err := ExportSTL(nanDoc); err == nil {
		t.Fatal("ExportSTL(NaN) succeeded")
	}
	if _, err := ExportPLY(nanDoc); err == nil {
		t.Fatal("ExportPLY(NaN) succeeded")
	}

	// Out-of-bounds index.
	oobDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Indices:   []uint32{0, 1, 99},
			}},
		}},
	}
	if _, _, err := ExportOBJ(oobDoc); err == nil {
		t.Fatal("ExportOBJ(oob) succeeded")
	}
	if _, err := ExportSTL(oobDoc); err == nil {
		t.Fatal("ExportSTL(oob) succeeded")
	}
	if _, err := ExportPLY(oobDoc); err == nil {
		t.Fatal("ExportPLY(oob) succeeded")
	}

	// Invalid accessor bounds attached to primitive.
	badAccDoc := &Document{
		Buffers:     []Buffer{{Data: make([]byte, 8)}},
		BufferViews: []BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: 64}},
		Accessors:   []Accessor{{BufferView: 0, Count: 3, ComponentType: ComponentFloat, Type: AccessorVec3}},
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:       ModeTriangles,
				Material:   -1,
				Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Attributes: map[string]int{"POSITION": 0},
			}},
		}},
	}
	if _, err := ExportSTL(badAccDoc); err == nil || !strings.Contains(err.Error(), "exceeds buffer size") {
		t.Fatalf("ExportSTL(badAccDoc) err = %v, want buffer bounds error", err)
	}

	// Cycle in node hierarchy.
	cycleDoc := &Document{
		Nodes: []Node{
			{Children: []int{1}, Mesh: 0},
			{Children: []int{0}, Mesh: -1},
		},
		Meshes: []Mesh{{Primitives: []Primitive{{Mode: ModeTriangles, Material: -1, Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}}}}},
	}
	if _, err := ExportPLY(cycleDoc); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("ExportPLY(cycleDoc) err = %v, want cycle error", err)
	}
}

func TestExportersRegressionEdgeCases(t *testing.T) {
	// 1. ExportOBJ: vnOffset stays aligned when a <3-vertex triangle primitive precedes a normal-bearing primitive.
	shortTriDoc := &Document{
		Meshes: []Mesh{{
			Name: "Mixed",
			Primitives: []Primitive{
				{
					Mode:      ModeTriangles,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}}, // 2 verts -> 0 triangles
				},
				{
					Mode:      ModeTriangles,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
					Normals:   []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}},
				},
			},
		}},
	}
	objBytes, _, err := ExportOBJ(shortTriDoc)
	if err != nil {
		t.Fatalf("ExportOBJ shortTriDoc: %v", err)
	}
	reloaded, err := LoadModelFS(fstest.MapFS{"m.obj": {Data: objBytes}}, "m.obj")
	if err != nil {
		t.Fatalf("reload shortTriDoc OBJ: %v\n%s", err, objBytes)
	}
	if n := reloaded.Meshes[0].Primitives[0].Normals[0]; !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
		t.Fatalf("shortTriDoc normal = %+v, want (0,0,1)", n)
	}

	// 2. ExportOBJ: Material >= 0 followed by Material == -1 resets usemtl instead of leaking material 0.
	// Also test a material actually named "_default" so the reset sentinel avoids colliding with it.
	leakDoc := &Document{
		Materials: []Material{{
			Name:            "_default",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
			RoughnessFactor: 0.5,
		}},
		Meshes: []Mesh{
			{
				Name: "First",
				Primitives: []Primitive{{
					Mode:      ModeTriangles,
					Material:  0,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				}},
			},
			{
				Name: "Second",
				Primitives: []Primitive{{
					Mode:      ModeTriangles,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 2, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0}, {X: 2, Y: 1, Z: 0}},
				}},
			},
		},
	}
	leakOBJ, leakMTL, err := ExportOBJ(leakDoc)
	if err != nil {
		t.Fatalf("ExportOBJ leakDoc: %v", err)
	}
	leakReload, err := LoadModelFS(fstest.MapFS{
		"m.obj":         {Data: leakOBJ},
		"materials.mtl": {Data: leakMTL},
	}, "m.obj")
	if err != nil {
		t.Fatalf("reload leakDoc: %v\nOBJ:\n%s\nMTL:\n%s", err, leakOBJ, leakMTL)
	}
	if len(leakReload.Meshes) != 2 {
		t.Fatalf("leakReload meshes = %d, want 2", len(leakReload.Meshes))
	}
	if leakReload.Meshes[0].Primitives[0].Material != 0 {
		t.Fatalf("First mesh material = %d, want 0", leakReload.Meshes[0].Primitives[0].Material)
	}
	if leakReload.Meshes[1].Primitives[0].Material != -1 {
		t.Fatalf("Second mesh material = %d, want -1 (unmaterialed)", leakReload.Meshes[1].Primitives[0].Material)
	}

	// 3. ExportOBJ: EmissiveTexture with zero EmissiveFactor emits Ke 0 0 0 so reload keeps (0,0,0).
	var pngBuf bytes.Buffer
	if err := encodePNG(&pngBuf); err != nil {
		t.Fatal(err)
	}
	zeroEmitDoc := &Document{
		Materials: []Material{{
			Name:            "DarkEmit",
			BaseColorFactor: math3d.Vec4One(),
			RoughnessFactor: 1,
			EmissiveFactor:  math3d.Vec3Zero(),
			EmissiveTexture: &TextureRef{TextureIndex: 0},
		}},
		Textures: []Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Images:   []Image{{Name: "e", MimeType: "image/png", BufferView: -1}},
		Meshes: []Mesh{{
			Name: "Quad",
			Primitives: []Primitive{{
				Mode:       ModeTriangles,
				Material:   0,
				Positions:  []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				TexCoords0: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
			}},
		}},
	}
	zeOBJ, zeMTL, err := ExportOBJ(zeroEmitDoc)
	if err != nil {
		t.Fatalf("ExportOBJ zeroEmitDoc: %v", err)
	}
	zeReload, err := LoadModelFS(fstest.MapFS{
		"m.obj":         {Data: zeOBJ},
		"materials.mtl": {Data: zeMTL},
		"e.png":         {Data: pngBuf.Bytes()},
	}, "m.obj")
	if err != nil {
		t.Fatalf("reload zeroEmitDoc: %v", err)
	}
	if ef := zeReload.Materials[0].EmissiveFactor; ef != math3d.Vec3Zero() {
		t.Fatalf("reloaded EmissiveFactor = %+v, want (0,0,0)", ef)
	}

	// 4. ExportOBJ: "Box", "Box_1", "Box" deduplicate to three unique object names.
	dupNameDoc := &Document{
		Meshes: []Mesh{
			{Name: "Box", Primitives: []Primitive{{Mode: ModeTriangles, Material: -1, Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}}}},
			{Name: "Box_1", Primitives: []Primitive{{Mode: ModeTriangles, Material: -1, Positions: []math3d.Vec3{{X: 2, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0}, {X: 2, Y: 1, Z: 0}}}}},
			{Name: "Box", Primitives: []Primitive{{Mode: ModeTriangles, Material: -1, Positions: []math3d.Vec3{{X: 4, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 4, Y: 1, Z: 0}}}}},
		},
	}
	dupOBJ, _, err := ExportOBJ(dupNameDoc)
	if err != nil {
		t.Fatalf("ExportOBJ dupNameDoc: %v", err)
	}
	dupReload, err := LoadModelFS(fstest.MapFS{"d.obj": {Data: dupOBJ}}, "d.obj")
	if err != nil {
		t.Fatalf("reload dupNameDoc: %v", err)
	}
	if len(dupReload.Meshes) != 3 {
		t.Fatalf("dupNameDoc reloaded %d meshes, want 3 unique objects\nOBJ:\n%s", len(dupReload.Meshes), dupOBJ)
	}

	// 5. Hand-constructed &Document{Nodes: ..., Meshes: ...} with Scenes: nil (zero Scene: 0).
	handDoc := &Document{
		Nodes: []Node{{Name: "N0", Translation: math3d.Vec3{X: 5, Y: 0, Z: 0}, Mesh: 0}},
		Meshes: []Mesh{{
			Name: "M0",
			Primitives: []Primitive{{
				Mode:      ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
			}},
		}},
	}
	if _, _, err := ExportOBJ(handDoc); err != nil {
		t.Fatalf("ExportOBJ handDoc (Scenes: nil): %v", err)
	}
	if _, err := ExportSTL(handDoc); err != nil {
		t.Fatalf("ExportSTL handDoc (Scenes: nil): %v", err)
	}
	handPLY, err := ExportPLY(handDoc)
	if err != nil {
		t.Fatalf("ExportPLY handDoc (Scenes: nil): %v", err)
	}
	handReload, err := LoadPLYBytes(handPLY)
	if err != nil {
		t.Fatalf("reload handPLY: %v", err)
	}
	if handReload.Meshes[0].Primitives[0].Positions[0] != (math3d.Vec3{X: 5, Y: 0, Z: 0}) {
		t.Fatalf("handDoc pos[0] = %+v, want (5,0,0)", handReload.Meshes[0].Primitives[0].Positions[0])
	}

	// 6. Newline / option injection guards in ExportOBJ and ExportPLY, plus non-finite material factor guard.
	if _, _, err := ExportOBJ(handDoc, OBJExportOptions{MTLName: "bad\nmtllib x.mtl"}); err == nil {
		t.Fatal("ExportOBJ accepted newline in MTLName")
	}
	if _, _, err := ExportOBJ(zeroEmitDoc, OBJExportOptions{TextureNames: map[int]string{0: "-s 2 2 evil.png"}}); err == nil {
		t.Fatal("ExportOBJ accepted leading '-' in TextureNames")
	}
	if _, _, err := ExportOBJ(zeroEmitDoc, OBJExportOptions{TextureNames: map[int]string{0: "a.png\nnewmtl x"}}); err == nil {
		t.Fatal("ExportOBJ accepted newline in TextureNames")
	}
	badURIDoc := *zeroEmitDoc
	badURIDoc.Images = []Image{{URI: "evil\nnewmtl injected.png", BufferView: -1}}
	if _, _, err := ExportOBJ(&badURIDoc); err == nil {
		t.Fatal("ExportOBJ accepted newline in Image.URI")
	}
	badMatDoc := *zeroEmitDoc
	badMatDoc.Materials = []Material{{Name: "Bad", BaseColorFactor: math3d.Vec4{X: float32(math.NaN()), Y: 1, Z: 1, W: 1}, RoughnessFactor: 1}}
	if _, _, err := ExportOBJ(&badMatDoc); err == nil {
		t.Fatal("ExportOBJ accepted NaN BaseColorFactor")
	}
	// PLY custom attribute containing whitespace/newline must be sanitized safely without header injection.
	injectPLYDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModePoints,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
				Custom: map[string]CustomAttribute{
					"_\n": {ComponentType: ComponentFloat, Components: 1, Data: []float32{3.5}},
				},
			}},
		}},
	}
	safePLY, err := ExportPLY(injectPLYDoc, PLYExportOptions{Format: PLYASCII})
	if err != nil {
		t.Fatalf("ExportPLY sanitized custom attr: %v", err)
	}
	if _, err := LoadPLYBytes(safePLY); err != nil {
		t.Fatalf("reloading PLY with sanitized custom attr failed: %v\n%s", err, safePLY)
	}

	// 7. Singular (zero-scale) node matrix exports finite positions and normals without NaN.
	zeroScaleDoc := &Document{
		Nodes: []Node{{
			Name:     "Flat",
			Rotation: math3d.QuatIdentity(),
			Scale:    math3d.Vec3{X: 1, Y: 0, Z: 1},
			Mesh:     0,
		}},
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModeTriangles,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Normals:   []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}},
			}},
		}},
	}
	if _, err := ExportPLY(zeroScaleDoc); err != nil {
		t.Fatalf("ExportPLY singular scale matrix: %v", err)
	}

	// 8. Indexed ModePoints in ExportPLY emits only indexed points in index order.
	idxPointsDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{{
				Mode:      ModePoints,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0}},
				Indices:   []uint32{2, 0},
			}},
		}},
	}
	idxPointsPLY, err := ExportPLY(idxPointsDoc)
	if err != nil {
		t.Fatalf("ExportPLY indexed ModePoints: %v", err)
	}
	idxPointsReload, err := LoadPLYBytes(idxPointsPLY)
	if err != nil {
		t.Fatalf("reload indexed ModePoints PLY: %v", err)
	}
	gotPts := idxPointsReload.Meshes[0].Primitives[0].Positions
	if len(gotPts) != 2 || gotPts[0].X != 3 || gotPts[1].X != 1 {
		t.Fatalf("indexed ModePoints = %+v, want [(3,0,0), (1,0,0)]", gotPts)
	}

	// 9. ModeTriangleFan, ModeLines, and ModeLineStrip coverage.
	topoDoc := &Document{
		Meshes: []Mesh{{
			Primitives: []Primitive{
				{
					Mode:      ModeTriangleFan,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0}},
				},
				{
					Mode:      ModeLines,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}},
				},
				{
					Mode:      ModeLineStrip,
					Material:  -1,
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}},
				},
			},
		}},
	}
	fanSTL, err := ExportSTL(topoDoc)
	if err != nil {
		t.Fatalf("ExportSTL ModeTriangleFan + lines: %v", err)
	}
	if binary.LittleEndian.Uint32(fanSTL[80:84]) != 2 {
		t.Fatalf("STL fan triangle count = %d, want 2", binary.LittleEndian.Uint32(fanSTL[80:84]))
	}
	topoPLY, err := ExportPLY(topoDoc, PLYExportOptions{Format: PLYASCII})
	if err != nil {
		t.Fatalf("ExportPLY topoDoc: %v", err)
	}
	if !strings.Contains(string(topoPLY), "element face 2") || !strings.Contains(string(topoPLY), "element edge 3") {
		t.Fatalf("topoPLY missing expected face/edge counts:\n%s", topoPLY)
	}
}
