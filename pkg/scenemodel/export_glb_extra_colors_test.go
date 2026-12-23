package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBRoundTripExtraColors checks that a GLB primitive with COLOR_0 (FLOAT VEC4), COLOR_1 (normalized UNSIGNED_BYTE VEC3) and COLOR_2 (normalized UNSIGNED_SHORT VEC4) round-trips through gltf.Load -> scenemodel.Build -> scenemodel.ExportGLB -> gltf.Load with all three color sets intact (#4853).
func TestExportGLBRoundTripExtraColors(t *testing.T) {
	var bin bytes.Buffer
	putF32 := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	// 0: POSITION (3 VEC3 float = 36 bytes, off 0)
	putF32(0, 0, 0, 1, 0, 0, 0, 1, 0)
	// 1: NORMAL (3 VEC3 float = 36 bytes, off 36)
	putF32(0, 0, 1, 0, 0, 1, 0, 0, 1)
	// 2: COLOR_0 (3 VEC4 float = 48 bytes, off 72)
	wantC0 := []math3d.Vec4{
		{X: 1, Y: 0.25, Z: 0, W: 0.75},
		{X: 0, Y: 1, Z: 0.5, W: 1},
		{X: 0.25, Y: 0.5, Z: 1, W: 0.5},
	}
	for _, c := range wantC0 {
		putF32(c.X, c.Y, c.Z, c.W)
	}
	// 3: COLOR_1 (3 VEC3 UNSIGNED_BYTE normalized, stride 4 = 12 bytes, off 120)
	c1Raw := [][3]uint8{{255, 0, 128}, {0, 255, 64}, {64, 128, 255}}
	wantC1 := make([]math3d.Vec4, 3)
	for i, c := range c1Raw {
		bin.Write([]byte{c[0], c[1], c[2], 0})
		wantC1[i] = math3d.Vec4{X: float32(c[0]) / 255, Y: float32(c[1]) / 255, Z: float32(c[2]) / 255, W: 1}
	}
	// 4: COLOR_2 (3 VEC4 UNSIGNED_SHORT normalized = 24 bytes, off 132)
	c2Raw := [][4]uint16{{65535, 0, 32768, 65535}, {0, 65535, 0, 32768}, {16384, 32768, 49152, 65535}}
	wantC2 := make([]math3d.Vec4, 3)
	for i, c := range c2Raw {
		for _, v := range c {
			_ = binary.Write(&bin, binary.LittleEndian, v)
		}
		wantC2[i] = math3d.Vec4{
			X: float32(c[0]) / 65535,
			Y: float32(c[1]) / 65535,
			Z: float32(c[2]) / 65535,
			W: float32(c[3]) / 65535,
		}
	}

	root := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []any{
			map[string]any{"nodes": []int{0}},
		},
		"nodes": []any{
			map[string]any{"name": "tri", "mesh": 0},
		},
		"meshes": []any{
			map[string]any{
				"primitives": []any{
					map[string]any{
						"attributes": map[string]int{
							"POSITION": 0,
							"NORMAL":   1,
							"COLOR_0":  2,
							"COLOR_1":  3,
							"COLOR_2":  4,
						},
					},
				},
			},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 3, "componentType": 5121, "normalized": true, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 4, "componentType": 5123, "normalized": true, "count": 3, "type": "VEC4"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 36, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": 36, "byteLength": 36, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": 72, "byteLength": 48, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": 120, "byteLength": 12, "byteStride": 4, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": 132, "byteLength": 24, "target": 34962},
		},
		"buffers": []any{
			map[string]any{"byteLength": bin.Len()},
		},
	}
	jsonBytes, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	srcGLB, err := glb.Encode(jsonBytes, bin.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{"models/tri.glb": {Data: srcGLB}}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: tri\n        model: models/tri.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	part := built.Drawables[0].Parts[0]
	if !slices.Equal(part.VertexColors, wantC0) || !slices.Equal(part.Mesh.LinearColors, wantC0) {
		t.Fatalf("built COLOR_0 = %v, want %v", part.VertexColors, wantC0)
	}
	if len(part.Mesh.ExtraColors) != 2 || !slices.Equal(part.Mesh.ExtraColors[0], wantC1) || !slices.Equal(part.Mesh.ExtraColors[1], wantC2) {
		t.Fatalf("built ExtraColors = %v, want [%v, %v]", part.Mesh.ExtraColors, wantC1, wantC2)
	}

	var report scenemodel.ExportReport
	outGLB := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("ExportGLB skipped %+v, want nothing", report.Skipped)
	}
	validateGLBSpec(t, outGLB)

	reloaded, err := gltf.Load(outGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := reloaded.Meshes[0].Primitives[0]
	if len(prim.Colors) != 3 {
		t.Fatalf("reloaded %d color sets, want 3", len(prim.Colors))
	}
	if !slices.Equal(prim.Colors[0], wantC0) || !slices.Equal(prim.Colors[1], wantC1) || !slices.Equal(prim.Colors[2], wantC2) {
		t.Fatalf("reloaded colors = %v, want [%v, %v, %v]", prim.Colors, wantC0, wantC1, wantC2)
	}

	// Second export is deterministic byte for byte.
	fsys2 := fstest.MapFS{"models/tri.glb": {Data: outGLB}}
	built2, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys2))
	if err != nil {
		t.Fatal(err)
	}
	outGLB2 := exportBytes(t, built2, scenemodel.ExportOptions{})
	for _, name := range []string{"COLOR_0", "COLOR_1", "COLOR_2"} {
		if !bytes.Equal(glbAttributeBytes(t, outGLB, name), glbAttributeBytes(t, outGLB2, name)) {
			t.Fatalf("%s bytes changed across second round-trip", name)
		}
	}
}

// TestExportGLBRoundTripMAT4CustomAttribute checks that an underscore-prefixed MAT4 custom attribute round-trips through gltf.Load -> scenemodel.Build -> scenemodel.ExportGLB -> gltf.Load with all 16 float32s per vertex intact (#4853).
func TestExportGLBRoundTripMAT4CustomAttribute(t *testing.T) {
	mats := make([]float32, 3*16)
	for i := range mats {
		mats[i] = float32(i+1) * 0.25
	}
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Custom: map[string]render3d.VertexAttribute{
			"_LOCAL_XFORM": {Format: render3d.VertexAttributeFloat, Components: 16, Data: mats},
		},
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, uvSetsBuilt("tri", mesh), scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("ExportGLB skipped %+v, want nothing", report.Skipped)
	}
	validateGLBSpec(t, data)

	js := parseExportedGLBJSON(t, data)
	attrs := js["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	acc := js["accessors"].([]any)[int(attrs["_LOCAL_XFORM"].(float64))].(map[string]any)
	if acc["type"] != "MAT4" || acc["componentType"] != float64(gltf.ComponentFloat) || acc["count"] != float64(3) {
		t.Fatalf("_LOCAL_XFORM accessor = %v, want 3 FLOAT MAT4", acc)
	}

	fsys := fstest.MapFS{"models/tri.glb": {Data: data}}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: tri\n        model: models/tri.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	gotBuilt := built.Drawables[0].Parts[0].Mesh.Custom["_LOCAL_XFORM"]
	if gotBuilt.Components != 16 || !slices.Equal(gotBuilt.Data, mats) {
		t.Fatalf("built _LOCAL_XFORM = %+v, want 16-component float matching mats", gotBuilt)
	}

	again := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(again, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotLoaded := loaded.Meshes[0].Primitives[0].Custom["_LOCAL_XFORM"]
	if gotLoaded.Components != 16 || !slices.Equal(gotLoaded.Data, mats) {
		t.Fatalf("reloaded _LOCAL_XFORM = %+v, want 16-component float matching mats", gotLoaded)
	}
}

// TestExportGLBExtraColorsGapsAndSharing checks that ExtraColors sets after a missing lower set are skipped and reported as "extra_color_set", that parts sharing a MeshID with different ExtraColors get their own accessors, and that single-color meshes remain unchanged (#4853).
func TestExportGLBExtraColorsGapsAndSharing(t *testing.T) {
	c0 := []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}}
	c1 := []math3d.Vec4{{X: 0.2, W: 1}, {Y: 0.4, W: 1}, {Z: 0.6, W: 1}}
	c2 := []math3d.Vec4{{X: 0.8, W: 1}, {Y: 0.9, W: 1}, {Z: 0.1, W: 1}}

	// ExtraColors without COLOR_0 is skipped and reported.
	noC0 := render3d.Mesh{
		Positions:   []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:     []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		ExtraColors: [][]math3d.Vec4{c1},
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, uvSetsBuilt("tri", noC0), scenemodel.ExportOptions{Report: &report})
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool {
		return s.Kind == "extra_color_set" && strings.Contains(s.Detail, "COLOR_0")
	}) {
		t.Fatalf("skipped = %+v, want extra_color_set mentioning COLOR_0", report.Skipped)
	}
	if glbAttributeBytes(t, data, "COLOR_1") != nil {
		t.Fatalf("COLOR_1 was written despite missing COLOR_0")
	}

	// Single-color mesh writes only COLOR_0 and no COLOR_1.
	single := render3d.Mesh{
		Positions:    []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		LinearColors: c0,
	}
	report = scenemodel.ExportReport{}
	singleGLB := exportBytes(t, uvSetsBuilt("single", single), scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("single-color skipped = %+v, want none", report.Skipped)
	}
	if glbAttributeBytes(t, singleGLB, "COLOR_0") == nil || glbAttributeBytes(t, singleGLB, "COLOR_1") != nil {
		t.Fatalf("single-color mesh must export COLOR_0 only")
	}

	// Two drawables sharing MeshID with different ExtraColors get distinct COLOR_1 accessors.
	mA := render3d.Mesh{
		Positions:    []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		LinearColors: c0,
		ExtraColors:  [][]math3d.Vec4{c1},
	}
	mB := render3d.Mesh{
		Positions:    []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		LinearColors: c0,
		ExtraColors:  [][]math3d.Vec4{c2},
	}
	mat := scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1}
	shared := &scenemodel.Built{Drawables: []*scenemodel.Drawable{
		{Node: scene3d.NewNode("a"), Object: "a", Parts: []scenemodel.Part{{Mesh: mA, MeshID: 1, Material: mat}}},
		{Node: scene3d.NewNode("b"), Object: "b", Parts: []scenemodel.Part{{Mesh: mB, MeshID: 1, Material: mat}}},
	}}
	sharedGLB := exportBytes(t, shared, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(sharedGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("got %d meshes, want 2 distinct meshes for differing ExtraColors", len(loaded.Meshes))
	}
	if !slices.Equal(loaded.Meshes[0].Primitives[0].Colors[1], c1) || !slices.Equal(loaded.Meshes[1].Primitives[0].Colors[1], c2) {
		t.Fatalf("shared MeshID ExtraColors collided: mesh0=%v, mesh1=%v",
			loaded.Meshes[0].Primitives[0].Colors[1], loaded.Meshes[1].Primitives[0].Colors[1])
	}

	// Coarser LOD missing COLOR_1 that level 0 carries is reported as "extra_color_set".
	lodReport := scenemodel.ExportReport{}
	lodBuilt := uvSetsBuilt("lod_tri", mA,
		scenemodel.PartLOD{Mesh: mA, MaxDistance: 10},
		scenemodel.PartLOD{Mesh: single, MaxDistance: 50},
	)
	_ = exportBytes(t, lodBuilt, scenemodel.ExportOptions{LODs: true, Report: &lodReport})
	if !slices.ContainsFunc(lodReport.Skipped, func(s scenemodel.ExportSkipped) bool {
		return s.Kind == "extra_color_set" && s.Target == "lod_tri" && strings.Contains(s.Detail, "LOD level 1 has no COLOR_1")
	}) {
		t.Fatalf("LOD skipped = %+v, want extra_color_set for LOD level 1 missing COLOR_1", lodReport.Skipped)
	}

	// Negative and NaN ExtraColors are rejected by ExportGLB.
	for _, tc := range []struct {
		name string
		bad  math3d.Vec4
	}{
		{"negative", math3d.Vec4{X: -0.1, Y: 0, Z: 0, W: 1}},
		{"NaN", math3d.Vec4{X: float32(math.NaN()), Y: 0, Z: 0, W: 1}},
	} {
		badMesh := render3d.Mesh{
			Positions:    []math3d.Vec3{{}, {X: 1}, {Y: 1}},
			Normals:      []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			LinearColors: c0,
			ExtraColors:  [][]math3d.Vec4{{tc.bad, {W: 1}, {W: 1}}},
		}
		var buf bytes.Buffer
		if err := scenemodel.ExportGLB(uvSetsBuilt("bad", badMesh), &buf, scenemodel.ExportOptions{}); err == nil {
			t.Fatalf("ExportGLB accepted %s ExtraColors, want error", tc.name)
		}
	}

	// Skinned and morphed drawables preserve ExtraColors through ExportGLB.
	joint := scene3d.NewNode("Joint0")
	skinnedNode := scene3d.NewNode("skinned")
	skinnedDrawable := &scenemodel.Drawable{
		Node:   skinnedNode,
		Object: "skinned",
		Skin: &scenemodel.Skin{
			Joints:      []*scene3d.Node{joint},
			InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
		},
		Parts: []scenemodel.Part{{
			Mesh:         mA,
			VertexColors: c0,
			MeshID:       10,
			Material:     mat,
			Skin: &scenemodel.PartSkin{
				Joints:  [][4]uint16{{}, {}, {}},
				Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
			},
		}},
	}
	if err := skinnedDrawable.SetMorphTargets(0, []scenemodel.MorphTarget{{
		Name:      "bump",
		Positions: []math3d.Vec3{{Y: 0.1}, {Y: 0.1}, {Y: 0.1}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := skinnedDrawable.SetMorphWeights([]float32{0.5}); err != nil {
		t.Fatal(err)
	}
	smBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{skinnedDrawable},
		Skins:     []*scenemodel.Skin{skinnedDrawable.Skin},
	}
	smGLB := exportBytes(t, smBuilt, scenemodel.ExportOptions{})
	validateGLBSpec(t, smGLB)
	smLoaded, err := gltf.Load(smGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	smPrim := smLoaded.Meshes[0].Primitives[0]
	if len(smPrim.Colors) != 2 || !slices.Equal(smPrim.Colors[1], c1) {
		t.Fatalf("skinned+morphed ExportGLB Colors = %v, want COLOR_1=%v", smPrim.Colors, c1)
	}
	if len(smPrim.Targets) != 1 || len(smPrim.Joints0) != 3 {
		t.Fatalf("skinned+morphed ExportGLB lost targets=%d or joints=%d", len(smPrim.Targets), len(smPrim.Joints0))
	}
}
