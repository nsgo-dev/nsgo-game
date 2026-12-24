package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type glbPrimSpec struct {
	mode      gltf.PrimitiveMode
	positions []math3d.Vec3
	colors    []math3d.Vec4
	indices   []uint16
	scalars   map[string][]float32
	material  int
}

type glbNodeSpec struct {
	name        string
	mesh        int // -1 for none
	translation *[3]float32
	children    []int
}

type glbMatSpec struct {
	name            string
	baseColorFactor [4]float32
	emissiveFactor  *[3]float32
	alphaMode       string
	alphaCutoff     *float32
	unlit           bool
}

func buildTestGLB(t *testing.T, nodes []glbNodeSpec, roots []int, meshes [][]glbPrimSpec, mats []glbMatSpec) []byte {
	t.Helper()

	var bin []byte
	type bvDesc struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	type accDesc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var bufferViews []bvDesc
	var accessors []accDesc

	pad4 := func() {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
	}
	appendVec3 := func(pts []math3d.Vec3) int {
		pad4()
		off := len(bin)
		minV := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
		maxV := minV
		for _, p := range pts {
			for _, f := range [3]float32{p.X, p.Y, p.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
			minV[0] = min(minV[0], p.X)
			minV[1] = min(minV[1], p.Y)
			minV[2] = min(minV[2], p.Z)
			maxV[0] = max(maxV[0], p.X)
			maxV[1] = max(maxV[1], p.Y)
			maxV[2] = max(maxV[2], p.Z)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bv,
			ComponentType: 5126,
			Count:         len(pts),
			Type:          "VEC3",
			Min:           minV[:],
			Max:           maxV[:],
		})
		return acc
	}
	appendVec4 := func(cols []math3d.Vec4) int {
		pad4()
		off := len(bin)
		for _, c := range cols {
			for _, f := range [4]float32{c.X, c.Y, c.Z, c.W} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bv,
			ComponentType: 5126,
			Count:         len(cols),
			Type:          "VEC4",
		})
		return acc
	}
	appendScalar := func(vals []float32) int {
		pad4()
		off := len(bin)
		for _, v := range vals {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bv,
			ComponentType: 5126,
			Count:         len(vals),
			Type:          "SCALAR",
		})
		return acc
	}
	appendIndices := func(idxs []uint16) int {
		pad4()
		off := len(bin)
		for _, idx := range idxs {
			bin = binary.LittleEndian.AppendUint16(bin, idx)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bv,
			ComponentType: 5123,
			Count:         len(idxs),
			Type:          "SCALAR",
		})
		return acc
	}

	gltfMeshes := make([]map[string]any, len(meshes))
	for mi, primSpecs := range meshes {
		prims := make([]map[string]any, len(primSpecs))
		for pi, ps := range primSpecs {
			attrs := map[string]int{"POSITION": appendVec3(ps.positions)}
			if len(ps.colors) > 0 {
				attrs["COLOR_0"] = appendVec4(ps.colors)
			}
			for name, vals := range ps.scalars {
				attrs[name] = appendScalar(vals)
			}
			p := map[string]any{
				"mode":       int(ps.mode),
				"attributes": attrs,
				"material":   ps.material,
			}
			if len(ps.indices) > 0 {
				p["indices"] = appendIndices(ps.indices)
			}
			prims[pi] = p
		}
		gltfMeshes[mi] = map[string]any{"primitives": prims}
	}

	gltfNodes := make([]map[string]any, len(nodes))
	for ni, ns := range nodes {
		n := map[string]any{"name": ns.name}
		if ns.mesh >= 0 {
			n["mesh"] = ns.mesh
		}
		if ns.translation != nil {
			n["translation"] = ns.translation[:]
		}
		if len(ns.children) > 0 {
			n["children"] = ns.children
		}
		gltfNodes[ni] = n
	}

	hasUnlit := false
	gltfMats := make([]map[string]any, len(mats))
	for mi, ms := range mats {
		m := map[string]any{
			"name": ms.name,
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": ms.baseColorFactor[:],
				"metallicFactor":  0.0,
				"roughnessFactor": 1.0,
			},
		}
		if ms.emissiveFactor != nil {
			m["emissiveFactor"] = ms.emissiveFactor[:]
		}
		if ms.alphaMode != "" {
			m["alphaMode"] = ms.alphaMode
		}
		if ms.alphaCutoff != nil {
			m["alphaCutoff"] = *ms.alphaCutoff
		}
		if ms.unlit {
			hasUnlit = true
			m["extensions"] = map[string]any{"KHR_materials_unlit": map[string]any{}}
		}
		gltfMats[mi] = m
	}

	pad4()
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": roots}},
		"nodes":       gltfNodes,
		"meshes":      gltfMeshes,
		"materials":   gltfMats,
		"accessors":   accessors,
		"bufferViews": bufferViews,
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
	}
	if hasUnlit {
		doc["extensionsUsed"] = []string{"KHR_materials_unlit"}
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal test GLB JSON: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	var glb []byte
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, bin...)
	return glb
}

func TestExportGLBRoundTripPointCloudRadius(t *testing.T) {
	positions := []math3d.Vec3{
		{X: 0, Y: 0.5, Z: -1},
		{X: 1.25, Y: -0.5, Z: 0.25},
		{X: -0.75, Y: 2, Z: 3},
	}
	colors := []math3d.Vec4{
		{X: 1, Y: 0.2, Z: 0.1, W: 0.8},
		{X: 0.1, Y: 0.9, Z: 0.2, W: 0.6},
		{X: 0.2, Y: 0.3, Z: 1, W: 1},
	}
	radii := []float32{0.05, 0.125, 0.25}
	ids := []float32{1, 2, 3}
	cutoff := float32(0.4)
	emissive := [3]float32{0.25, 0.1, 0.05}

	srcGLB := buildTestGLB(t,
		[]glbNodeSpec{{name: "CloudNode", mesh: 0, translation: &[3]float32{0.5, 1.0, -2.0}}},
		[]int{0},
		[][]glbPrimSpec{{{
			mode:      gltf.ModePoints,
			positions: positions,
			colors:    colors,
			scalars:   map[string][]float32{"_RADIUS": radii, "_ID": ids},
			material:  0,
		}}},
		[]glbMatSpec{{
			name:            "CloudMat",
			baseColorFactor: [4]float32{0.8, 0.7, 0.6, 0.9},
			emissiveFactor:  &emissive,
			alphaMode:       "MASK",
			alphaCutoff:     &cutoff,
			unlit:           true,
		}},
	)
	srcDoc, err := gltf.Load(srcGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load source: %v", err)
	}

	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: cloud_obj
        x: 2
        "y": 3
        posZ: -1
        model: models/cloud.glb
`))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), pointTestModelResolver{"models/cloud.glb": srcDoc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.PointClouds) != 1 {
		t.Fatalf("built.PointClouds = %d, want 1", len(built.PointClouds))
	}

	for _, flatten := range []bool{false, true} {
		name := "hierarchical"
		if flatten {
			name = "flatten"
		}
		t.Run(name, func(t *testing.T) {
			var report scenemodel.ExportReport
			opts := scenemodel.ExportOptions{Flatten: flatten, Report: &report}
			data := exportBytes(t, built, opts)
			if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{Flatten: flatten})) {
				t.Fatal("ExportGLB is not deterministic")
			}
			validateGLBSpec(t, data)
			if len(report.Skipped) != 0 {
				t.Fatalf("unexpected skipped items: %+v", report.Skipped)
			}

			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load exported: %v", err)
			}
			if len(loaded.Meshes) != 1 || len(loaded.Meshes[0].Primitives) != 1 {
				t.Fatalf("meshes=%d prims=%d, want 1 mesh with 1 primitive", len(loaded.Meshes), len(loaded.Meshes[0].Primitives))
			}
			prim := loaded.Meshes[0].Primitives[0]
			if prim.Mode != gltf.ModePoints {
				t.Fatalf("prim.Mode = %d, want ModePoints (%d)", prim.Mode, gltf.ModePoints)
			}
			if !slices.Equal(prim.Positions, positions) {
				t.Fatalf("positions = %v, want %v", prim.Positions, positions)
			}
			if !slices.Equal(prim.Colors0, colors) {
				t.Fatalf("colors = %v, want %v", prim.Colors0, colors)
			}
			gotRadius, ok := prim.Custom["_RADIUS"]
			if !ok || gotRadius.Components != 1 || !slices.Equal(gotRadius.Data, radii) {
				t.Fatalf("_RADIUS = %+v (ok=%v), want scalar %v", gotRadius, ok, radii)
			}
			gotID, ok := prim.Custom["_ID"]
			if !ok || gotID.Components != 1 || !slices.Equal(gotID.Data, ids) {
				t.Fatalf("_ID = %+v (ok=%v), want scalar %v", gotID, ok, ids)
			}
			if prim.Material < 0 || prim.Material >= len(loaded.Materials) {
				t.Fatalf("invalid material index %d", prim.Material)
			}
			mat := loaded.Materials[prim.Material]
			if mat.Name != "CloudMat" || !mat.Unlit || mat.AlphaMode != gltf.AlphaMask || !(math.Abs(float64(mat.AlphaCutoff-cutoff)) <= 1e-6) {
				t.Fatalf("material = %+v, want CloudMat unlit MASK cutoff=0.4", mat)
			}
			assertExportVec3Near(t, "emissive", mat.EmissiveFactor, math3d.Vec3{X: 0.25, Y: 0.1, Z: 0.05}, 1e-5)

			// Verify node placement.
			cloudNodeIdx := slices.IndexFunc(loaded.Nodes, func(n gltf.Node) bool { return n.Name == "CloudNode" })
			if cloudNodeIdx < 0 {
				t.Fatalf("CloudNode not found in exported nodes: %+v", loaded.Nodes)
			}
			if flatten {
				assertExportVec3Near(t, "flattened translation", loaded.Nodes[cloudNodeIdx].Translation, math3d.Vec3{X: 2.5, Y: 4.0, Z: -3.0}, 1e-5)
			} else {
				assertExportVec3Near(t, "local translation", loaded.Nodes[cloudNodeIdx].Translation, math3d.Vec3{X: 0.5, Y: 1.0, Z: -2.0}, 1e-5)
			}

			// Re-import through scenemodel.Build and verify exact PointCloudDrawable round-trip.
			rtScene, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: rt
        model: models/rt.glb
`))
			if err != nil {
				t.Fatal(err)
			}
			rtBuilt, err := scenemodel.Build(rtScene, scene3d.NewScene().Root(), pointTestModelResolver{"models/rt.glb": loaded})
			if err != nil {
				t.Fatalf("Build round-trip: %v", err)
			}
			if len(rtBuilt.PointClouds) != 1 {
				t.Fatalf("rtBuilt.PointClouds = %d, want 1", len(rtBuilt.PointClouds))
			}
			rtPC := rtBuilt.PointClouds[0]
			if !rtPC.SizeAttenuation || rtPC.Size != 1 {
				t.Fatalf("rtPC Size=%v SizeAttenuation=%v, want 1 / true", rtPC.Size, rtPC.SizeAttenuation)
			}
			wantSizes := []float32{0.1, 0.25, 0.5}
			if !slices.Equal(rtPC.Cloud.Sizes, wantSizes) {
				t.Fatalf("rtPC.Cloud.Sizes = %v, want %v", rtPC.Cloud.Sizes, wantSizes)
			}
			assertExportVec3Near(t, "rt world pos", rtPC.Node.WorldTransform().Pos, math3d.Vec3{X: 2.5, Y: 4.0, Z: -3.0}, 1e-5)
		})
	}
}

func TestExportGLBRoundTripPointCloudSize(t *testing.T) {
	positions := []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -1, Y: 0, Z: 0.5}}
	sizes := []float32{1.5, 2.75}
	srcGLB := buildTestGLB(t,
		[]glbNodeSpec{{name: "SizedCloud", mesh: 0}},
		[]int{0},
		[][]glbPrimSpec{{{
			mode:      gltf.ModePoints,
			positions: positions,
			scalars:   map[string][]float32{"_SIZE": sizes},
			material:  0,
		}}},
		[]glbMatSpec{{name: "Mat", baseColorFactor: [4]float32{1, 1, 1, 1}}},
	)
	srcDoc, err := gltf.Load(srcGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: obj
        model: models/sized.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), pointTestModelResolver{"models/sized.glb": srcDoc})
	if err != nil {
		t.Fatal(err)
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := loaded.Meshes[0].Primitives[0]
	if prim.Mode != gltf.ModePoints {
		t.Fatalf("prim.Mode = %d, want ModePoints", prim.Mode)
	}
	if len(prim.Colors0) != 0 {
		t.Fatalf("unexpected COLOR_0: %v", prim.Colors0)
	}
	if _, hasRadius := prim.Custom["_RADIUS"]; hasRadius {
		t.Fatal("unexpected _RADIUS on screen-space sized cloud")
	}
	gotSize, ok := prim.Custom["_SIZE"]
	if !ok || gotSize.Components != 1 || !slices.Equal(gotSize.Data, sizes) {
		t.Fatalf("_SIZE = %+v (ok=%v), want scalar %v", gotSize, ok, sizes)
	}
}

func TestExportGLBPointCloudHiddenDisabledAndEmptySkipped(t *testing.T) {
	srcGLB := buildTestGLB(t,
		[]glbNodeSpec{{name: "Pts", mesh: 0}},
		[]int{0},
		[][]glbPrimSpec{{{
			mode:      gltf.ModePoints,
			positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
			material:  0,
		}}},
		[]glbMatSpec{{name: "Mat", baseColorFactor: [4]float32{1, 1, 1, 1}}},
	)
	srcDoc, err := gltf.Load(srcGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: vis_cloud
        model: models/p.glb
      - id: hid_cloud
        visible: false
        model: models/p.glb
      - id: dis_cloud
        model: models/p.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), pointTestModelResolver{"models/p.glb": srcDoc})
	if err != nil {
		t.Fatal(err)
	}
	built.Objects["dis_cloud"].Enabled = false
	emptyNode := scene3d.NewNode("empty_cloud")
	built.Layers["world"].AddChild(emptyNode)
	built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
		Node:   emptyNode,
		Object: "empty_cloud",
	})

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 1 {
		t.Fatalf("exported meshes = %d, want 1", len(loaded.Meshes))
	}
	var skippedTargets []string
	for _, s := range report.Skipped {
		if s.Kind == "point_cloud" {
			skippedTargets = append(skippedTargets, s.Target)
		}
	}
	wantSkipped := []string{"hid_cloud", "dis_cloud", "empty_cloud"}
	if !slices.Equal(skippedTargets, wantSkipped) {
		t.Fatalf("skipped point_cloud targets = %v, want %v", skippedTargets, wantSkipped)
	}

	// NodeVisibility exports the hidden cloud with KHR_node_visibility and still skips disabled & empty.
	var visReport scenemodel.ExportReport
	visData := exportBytes(t, built, scenemodel.ExportOptions{NodeVisibility: true, Report: &visReport})
	validateGLBSpec(t, visData)
	visLoaded, err := gltf.Load(visData, nil)
	if err != nil {
		t.Fatal(err)
	}
	hiddenFound := false
	for _, n := range visLoaded.Nodes {
		if n.Name == "hid_cloud" && n.Hidden {
			hiddenFound = true
		}
	}
	if !hiddenFound {
		t.Fatalf("expected hid_cloud to be exported with KHR_node_visibility hidden=true")
	}
	var visSkipped []string
	for _, s := range visReport.Skipped {
		if s.Kind == "point_cloud" {
			visSkipped = append(visSkipped, s.Target)
		}
	}
	if !slices.Equal(visSkipped, []string{"dis_cloud", "empty_cloud"}) {
		t.Fatalf("NodeVisibility skipped = %v, want [dis_cloud empty_cloud]", visSkipped)
	}
}

func TestExportGLBRoundTripLinePrimitives(t *testing.T) {
	segPos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 0}}
	segIdx := []uint16{0, 1, 1, 2}
	segCols := []math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}, {X: 0, Y: 1, Z: 0, W: 0.5}, {X: 0, Y: 0, Z: 1, W: 0.25}}
	segRadii := []float32{0.02, 0.015, 0.005}

	stripPos := []math3d.Vec3{{X: -1, Y: 0, Z: 0}, {X: 0, Y: 0.5, Z: 0}, {X: 1, Y: 0, Z: 0}}
	stripCols := []math3d.Vec4{{X: 0.2, Y: 0.8, Z: 0.3, W: 1}, {X: 0.3, Y: 0.7, Z: 0.4, W: 1}, {X: 0.4, Y: 0.6, Z: 0.5, W: 1}}

	loopPos := []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 0, Y: 1, Z: 1}}

	srcGLB := buildTestGLB(t,
		[]glbNodeSpec{
			{name: "HairSegments", mesh: 0, translation: &[3]float32{1, 0, 0}},
			{name: "WireStrip", mesh: 1, translation: &[3]float32{0, 2, 0}},
			{name: "OutlineLoop", mesh: 2, translation: &[3]float32{0, 0, 3}},
		},
		[]int{0, 1, 2},
		[][]glbPrimSpec{
			{{
				mode:      gltf.ModeLines,
				positions: segPos,
				indices:   segIdx,
				colors:    segCols,
				scalars:   map[string][]float32{"_RADIUS": segRadii},
				material:  0,
			}},
			{{
				mode:      gltf.ModeLineStrip,
				positions: stripPos,
				colors:    stripCols,
				material:  1,
			}},
			{{
				mode:      gltf.ModeLineLoop,
				positions: loopPos,
				material:  1,
			}},
		},
		[]glbMatSpec{
			{name: "HairMat", baseColorFactor: [4]float32{0.6, 0.4, 0.2, 0.75}, alphaMode: "BLEND"},
			{name: "WireMat", baseColorFactor: [4]float32{0.1, 0.9, 0.9, 1.0}, unlit: true},
		},
	)
	srcDoc, err := gltf.Load(srcGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: curves
        x: 5
        model: models/lines.glb
      - id: hidden_curves
        visible: false
        model: models/lines.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), lineTestModelResolver{"models/lines.glb": srcDoc})
	if err != nil {
		t.Fatal(err)
	}

	for _, flatten := range []bool{false, true} {
		name := "hierarchical"
		if flatten {
			name = "flatten"
		}
		t.Run(name, func(t *testing.T) {
			var report scenemodel.ExportReport
			data := exportBytes(t, built, scenemodel.ExportOptions{Flatten: flatten, Report: &report})
			if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{Flatten: flatten})) {
				t.Fatal("ExportGLB is not deterministic")
			}
			validateGLBSpec(t, data)

			// Hidden curves (3 line drawables) should be reported as skipped.
			skippedLines := 0
			for _, s := range report.Skipped {
				if s.Kind == "line" && s.Target == "hidden_curves" {
					skippedLines++
				}
			}
			if skippedLines != 3 {
				t.Fatalf("skipped hidden line count = %d, want 3 (report=%+v)", skippedLines, report.Skipped)
			}

			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			findPrim := func(nodeName string) (gltf.Node, gltf.Primitive) {
				idx := slices.IndexFunc(loaded.Nodes, func(n gltf.Node) bool { return n.Name == nodeName })
				if idx < 0 || loaded.Nodes[idx].Mesh < 0 {
					t.Fatalf("node %q with mesh not found in %+v", nodeName, loaded.Nodes)
				}
				m := loaded.Meshes[loaded.Nodes[idx].Mesh]
				if len(m.Primitives) != 1 {
					t.Fatalf("node %q prim count = %d, want 1", nodeName, len(m.Primitives))
				}
				return loaded.Nodes[idx], m.Primitives[0]
			}

			segNode, segPrim := findPrim("HairSegments")
			if segPrim.Mode != gltf.ModeLines {
				t.Fatalf("HairSegments mode = %d, want ModeLines", segPrim.Mode)
			}
			if !slices.Equal(segPrim.Positions, segPos) {
				t.Fatalf("HairSegments positions = %v, want %v", segPrim.Positions, segPos)
			}
			wantIdx32 := []uint32{0, 1, 1, 2}
			if !slices.Equal(segPrim.Indices, wantIdx32) {
				t.Fatalf("HairSegments indices = %v, want %v", segPrim.Indices, wantIdx32)
			}
			if !slices.Equal(segPrim.Colors0, segCols) {
				t.Fatalf("HairSegments colors = %v, want %v", segPrim.Colors0, segCols)
			}
			gotR, ok := segPrim.Custom["_RADIUS"]
			if !ok || gotR.Components != 1 || !slices.Equal(gotR.Data, segRadii) {
				t.Fatalf("HairSegments _RADIUS = %+v (ok=%v), want %v", gotR, ok, segRadii)
			}
			if loaded.Materials[segPrim.Material].Name != "HairMat" || loaded.Materials[segPrim.Material].AlphaMode != gltf.AlphaBlend {
				t.Fatalf("HairSegments material = %+v", loaded.Materials[segPrim.Material])
			}
			if flatten {
				assertExportVec3Near(t, "flattened HairSegments pos", segNode.Translation, math3d.Vec3{X: 6, Y: 0, Z: 0}, 1e-5)
			} else {
				assertExportVec3Near(t, "local HairSegments pos", segNode.Translation, math3d.Vec3{X: 1, Y: 0, Z: 0}, 1e-5)
			}

			_, stripPrim := findPrim("WireStrip")
			if stripPrim.Mode != gltf.ModeLineStrip || !slices.Equal(stripPrim.Positions, stripPos) || !slices.Equal(stripPrim.Colors0, stripCols) {
				t.Fatalf("WireStrip mismatch: mode=%d pos=%v cols=%v", stripPrim.Mode, stripPrim.Positions, stripPrim.Colors0)
			}

			_, loopPrim := findPrim("OutlineLoop")
			if loopPrim.Mode != gltf.ModeLineLoop || !slices.Equal(loopPrim.Positions, loopPos) || len(loopPrim.Colors0) != 0 {
				t.Fatalf("OutlineLoop mismatch: mode=%d pos=%v cols=%v", loopPrim.Mode, loopPrim.Positions, loopPrim.Colors0)
			}
		})
	}
}

func TestExportGLBMultiPrimitiveNodeTrianglesPointsLines(t *testing.T) {
	triPos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	ptPos := []math3d.Vec3{{X: 0.5, Y: 0.5, Z: 0.5}}
	ptRadius := []float32{0.1}
	linePos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 2}}
	lineRadius := []float32{0.02, 0.01}

	srcGLB := buildTestGLB(t,
		[]glbNodeSpec{
			{name: "ComboNode", mesh: 0, translation: &[3]float32{1, 2, 3}, children: []int{1}},
			{name: "PointOnlyChild", mesh: 1, translation: &[3]float32{0, 4, 0}},
		},
		[]int{0},
		[][]glbPrimSpec{
			{
				{mode: gltf.ModeTriangles, positions: triPos, material: 0},
				{mode: gltf.ModePoints, positions: ptPos, scalars: map[string][]float32{"_RADIUS": ptRadius}, material: 0},
				{mode: gltf.ModeLines, positions: linePos, scalars: map[string][]float32{"_RADIUS": lineRadius}, material: 0},
			},
			{
				{mode: gltf.ModePoints, positions: ptPos, material: 0},
			},
		},
		[]glbMatSpec{{name: "SharedMat", baseColorFactor: [4]float32{1, 1, 1, 1}}},
	)
	srcDoc, err := gltf.Load(srcGLB, nil)
	if err != nil {
		t.Fatal(err)
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: combo
        model: models/combo.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), pointTestModelResolver{"models/combo.glb": srcDoc})
	if err != nil {
		t.Fatal(err)
	}

	for _, flatten := range []bool{false, true} {
		data := exportBytes(t, built, scenemodel.ExportOptions{Flatten: flatten})
		validateGLBSpec(t, data)
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		// SharedMat should be deduplicated to 1 material across triangles, points, and lines.
		if len(loaded.Materials) != 1 {
			t.Fatalf("flatten=%v materials = %d, want 1 shared material", flatten, len(loaded.Materials))
		}
		comboIdx := slices.IndexFunc(loaded.Nodes, func(n gltf.Node) bool { return n.Name == "ComboNode" })
		if comboIdx < 0 || loaded.Nodes[comboIdx].Mesh < 0 {
			t.Fatalf("flatten=%v ComboNode missing", flatten)
		}
		prims := loaded.Meshes[loaded.Nodes[comboIdx].Mesh].Primitives
		if len(prims) != 3 {
			t.Fatalf("flatten=%v ComboNode prims = %d, want 3", flatten, len(prims))
		}
		if prims[0].Mode != gltf.ModeTriangles || prims[1].Mode != gltf.ModePoints || prims[2].Mode != gltf.ModeLines {
			t.Fatalf("flatten=%v ComboNode modes = [%d, %d, %d], want [4, 0, 1]", flatten, prims[0].Mode, prims[1].Mode, prims[2].Mode)
		}
		childIdx := slices.IndexFunc(loaded.Nodes, func(n gltf.Node) bool { return n.Name == "PointOnlyChild" })
		if childIdx < 0 || loaded.Nodes[childIdx].Mesh < 0 {
			t.Fatalf("flatten=%v PointOnlyChild was pruned!", flatten)
		}
		if flatten {
			assertExportVec3Near(t, "flattened child pos", loaded.Nodes[childIdx].Translation, math3d.Vec3{X: 1, Y: 6, Z: 3}, 1e-5)
		}
	}
}

func TestExportGLBCodeBuiltPointCloudAndLine(t *testing.T) {
	ptNode := scene3d.NewNode("CodePoints")
	ptNode.Local.Pos = math3d.Vec3{X: 1, Y: 2, Z: 3}
	lnNode := scene3d.NewNode("CodeLines")
	lnNode.Local.Pos = math3d.Vec3{X: -2, Y: 0, Z: 4}

	built := &scenemodel.Built{
		PointClouds: []*scenemodel.PointCloudDrawable{{
			Node:   ptNode,
			Object: "pts",
			Cloud: render3d.PointCloud{
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}},
				Colors:    []color.RGBA{{R: 255, G: 0, B: 0, A: 255}, {R: 0, G: 255, B: 0, A: 128}},
				Sizes:     []float32{0.2, 0.4},
			},
			Size:            1,
			SizeAttenuation: true,
			Material: scenemodel.Material{
				Name:      "CodePointMat",
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				Roughness: 1,
				Unlit:     true,
			},
		}},
		Lines: []*scenemodel.LineDrawable{{
			Node:   lnNode,
			Object: "lns",
			Mesh: render3d.LineMesh{
				Mode:      render3d.LineModeSegments,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 2, Z: 0}},
				Colors:    []color.RGBA{{R: 0, G: 0, B: 255, A: 255}, {R: 255, G: 255, B: 0, A: 255}},
			},
			Material: scenemodel.Material{
				Name:      "CodeLineMat",
				BaseColor: math3d.Vec4{X: 0.5, Y: 0.5, Z: 0.5, W: 1},
				Roughness: 1,
			},
			Custom: map[string]render3d.VertexAttribute{
				"_RADIUS": {Format: render3d.VertexAttributeFloat, Components: 1, Data: []float32{0.03, 0.01}},
			},
		}},
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	validateGLBSpec(t, data)
	if len(report.Skipped) != 0 {
		t.Fatalf("unexpected skipped: %+v", report.Skipped)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Nodes) != 2 || len(loaded.Meshes) != 2 || len(loaded.Materials) != 2 {
		t.Fatalf("got nodes=%d meshes=%d mats=%d, want 2/2/2", len(loaded.Nodes), len(loaded.Meshes), len(loaded.Materials))
	}
	if loaded.Materials[0].Name != "CodePointMat" || loaded.Materials[1].Name != "CodeLineMat" {
		t.Fatalf("material names = [%q, %q], want [CodePointMat, CodeLineMat]", loaded.Materials[0].Name, loaded.Materials[1].Name)
	}
	ptPrim := loaded.Meshes[0].Primitives[0]
	if ptPrim.Mode != gltf.ModePoints || !slices.Equal(ptPrim.Custom["_RADIUS"].Data, []float32{0.1, 0.2}) {
		t.Fatalf("code points prim = %+v", ptPrim)
	}
	lnPrim := loaded.Meshes[1].Primitives[0]
	if lnPrim.Mode != gltf.ModeLines || !slices.Equal(lnPrim.Custom["_RADIUS"].Data, []float32{0.03, 0.01}) {
		t.Fatalf("code lines prim = %+v", lnPrim)
	}
}

func TestExportGLBPointCloudShortCustomAttrErrorsWithoutPanic(t *testing.T) {
	// Hand-construct an indexed ModePoints glTF document whose _ID custom
	// attribute is shorter than Positions (1 float for 3 positions) so
	// appendMeshPoints must return an error instead of panicking in Gather.
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "BadPoints", Mesh: 0, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name: "BadPointsMesh",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}},
				Indices:   []uint32{0, 2},
				Custom: map[string]gltf.CustomAttribute{
					"_ID": {ComponentType: gltf.ComponentFloat, Components: 1, Data: []float32{42}},
				},
			}},
		}},
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: bad
        model: models/bad.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), pointTestModelResolver{"models/bad.glb": doc}); err == nil {
		t.Fatal("Build succeeded with short custom attribute on indexed ModePoints, want error")
	}
}

func TestExportGLBOddVertexModeLinesWithCustomAttr(t *testing.T) {
	// Non-indexed ModeLines with 3 positions (odd count) trims the dangling
	// vertex and its matching _RADIUS element, then round-trips through ExportGLB.
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "OddLines", Mesh: 0, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name: "OddLinesMesh",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeLines,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 9, Y: 9, Z: 9}},
				Custom: map[string]gltf.CustomAttribute{
					"_RADIUS": {ComponentType: gltf.ComponentFloat, Components: 1, Data: []float32{0.04, 0.02, 0.99}},
				},
			}},
		}},
	}
	sceneDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: odd
        model: models/odd.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), lineTestModelResolver{"models/odd.glb": doc})
	if err != nil {
		t.Fatalf("Build odd-vertex ModeLines: %v", err)
	}
	if len(built.Lines) != 1 || len(built.Lines[0].Mesh.Positions) != 2 {
		t.Fatalf("built.Lines = %+v, want 1 line with 2 trimmed positions", built.Lines)
	}
	if !slices.Equal(built.Lines[0].Custom["_RADIUS"].Data, []float32{0.04, 0.02}) {
		t.Fatalf("trimmed _RADIUS = %v, want [0.04 0.02]", built.Lines[0].Custom["_RADIUS"].Data)
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	prim := loaded.Meshes[0].Primitives[0]
	if prim.Mode != gltf.ModeLines || len(prim.Positions) != 2 || !slices.Equal(prim.Custom["_RADIUS"].Data, []float32{0.04, 0.02}) {
		t.Fatalf("exported odd ModeLines prim = %+v", prim)
	}

	// A short custom attribute on ModeLines must also return an error on Build.
	badDoc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "BadLines", Mesh: 0, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name: "BadLinesMesh",
			Primitives: []gltf.Primitive{{
				Mode:      gltf.ModeLines,
				Material:  -1,
				Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
				Custom: map[string]gltf.CustomAttribute{
					"_RADIUS": {ComponentType: gltf.ComponentFloat, Components: 1, Data: []float32{0.04}},
				},
			}},
		}},
	}
	if _, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), lineTestModelResolver{"models/odd.glb": badDoc}); err == nil {
		t.Fatal("Build succeeded with short custom attribute on ModeLines, want error")
	}
}

func TestExportGLBFlattenSkinnedJointNodeSplitsPointCloud(t *testing.T) {
	// A node that is both a skinned mesh node and a joint in its own skin
	// (requiredJoints[n] == true) must not merge unskinned point cloud primitives
	// onto the skinned mesh under Flatten: true.
	jointNode := scene3d.NewNode("JointMesh")
	jointNode.Local.Pos = math3d.Vec3{X: 1, Y: 2, Z: 3}
	skin := &scenemodel.Skin{
		Name:        "SelfSkin",
		Joints:      []*scene3d.Node{jointNode},
		InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
	}
	triMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	partSkin := &scenemodel.PartSkin{
		Joints:  [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}},
		Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
	}
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   jointNode,
			Object: "joint_mesh",
			Skin:   skin,
			Parts: []scenemodel.Part{{
				Mesh:     triMesh,
				Skin:     partSkin,
				Material: scenemodel.Material{Name: "SkinMat", BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1},
			}},
		}},
		PointClouds: []*scenemodel.PointCloudDrawable{{
			Node:   jointNode,
			Object: "joint_pts",
			Cloud: render3d.PointCloud{
				Positions: []math3d.Vec3{{X: 0.5, Y: 0.5, Z: 0.5}},
			},
			Material: scenemodel.Material{Name: "PtMat", BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1},
		}},
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{Flatten: true})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	var skinnedNodes, pointNodes int
	for _, n := range loaded.Nodes {
		if n.Mesh < 0 {
			continue
		}
		prims := loaded.Meshes[n.Mesh].Primitives
		if n.Skin >= 0 {
			skinnedNodes++
			for _, p := range prims {
				if p.Mode == gltf.ModePoints {
					t.Fatal("unskinned ModePoints primitive was merged onto a skinned mesh node")
				}
			}
		} else {
			for _, p := range prims {
				if p.Mode == gltf.ModePoints {
					pointNodes++
					assertExportVec3Near(t, "split point cloud node pos", n.Translation, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-5)
				}
			}
		}
	}
	if skinnedNodes != 1 || pointNodes != 1 {
		t.Fatalf("skinnedNodes=%d pointNodes=%d, want 1/1", skinnedNodes, pointNodes)
	}
}

// codeBuiltSharedMaterialScene returns a Built whose two point clouds and two lines, each pair with equal geometry on its own node, and one triangle part all draw mat; withID gives the clouds, lines and part MaterialID 3.
func codeBuiltSharedMaterialScene(withID bool) *scenemodel.Built {
	mat := scenemodel.Material{
		Name:      "Shared",
		BaseColor: math3d.Vec4{X: 0.2, Y: 0.4, Z: 0.6, W: 1},
		Roughness: 1,
	}
	positions := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	built := &scenemodel.Built{}
	for i, name := range []string{"CloudA", "CloudB"} {
		n := scene3d.NewNode(name)
		n.Local.Pos = math3d.Vec3{X: float32(i)}
		built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
			Node:          n,
			Object:        name,
			Cloud:         render3d.PointCloud{Positions: positions},
			Material:      mat,
			Size:          4,
			MaterialID:    3,
			HasMaterialID: withID,
		})
	}
	for i, name := range []string{"LineA", "LineB"} {
		n := scene3d.NewNode(name)
		n.Local.Pos = math3d.Vec3{Y: float32(i)}
		built.Lines = append(built.Lines, &scenemodel.LineDrawable{
			Node:          n,
			Object:        name,
			Mesh:          render3d.LineMesh{Mode: render3d.LineModeStrip, Positions: positions},
			Material:      mat,
			MaterialID:    3,
			HasMaterialID: withID,
		})
	}
	tri := scene3d.NewNode("Tri")
	tri.Local.Pos = math3d.Vec3{Z: 1}
	built.Drawables = append(built.Drawables, &scenemodel.Drawable{
		Node:   tri,
		Object: "Tri",
		Parts: []scenemodel.Part{{
			Mesh: render3d.Mesh{
				Positions: positions,
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				Indices:   []uint32{0, 1, 2},
			},
			MeshID:     1,
			Material:   mat,
			MaterialID: 3,
		}},
	})
	return built
}

// exportedNodeMeshes exports built and returns the loaded document with the mesh index of each named node.
func exportedNodeMeshes(t *testing.T, built *scenemodel.Built) (*gltf.Document, map[string]int) {
	t.Helper()
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	validateGLBSpec(t, data)
	if len(report.Skipped) != 0 {
		t.Fatalf("unexpected skipped: %+v", report.Skipped)
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	meshes := make(map[string]int, len(doc.Nodes))
	for _, n := range doc.Nodes {
		meshes[n.Name] = n.Mesh
	}
	return doc, meshes
}

// TestExportGLBCodeBuiltMaterialIDSharesMaterialAndMesh checks that point clouds and lines built in code with HasMaterialID share one glTF material with the part of the same MaterialID, and that copies with equal geometry share one mesh (#5070).
func TestExportGLBCodeBuiltMaterialIDSharesMaterialAndMesh(t *testing.T) {
	doc, meshes := exportedNodeMeshes(t, codeBuiltSharedMaterialScene(true))
	if len(doc.Materials) != 1 || doc.Materials[0].Name != "Shared" {
		t.Fatalf("materials = %+v, want one named Shared", doc.Materials)
	}
	if meshes["CloudA"] < 0 || meshes["CloudA"] != meshes["CloudB"] {
		t.Fatalf("cloud meshes = %d, %d, want one shared mesh", meshes["CloudA"], meshes["CloudB"])
	}
	if meshes["LineA"] < 0 || meshes["LineA"] != meshes["LineB"] {
		t.Fatalf("line meshes = %d, %d, want one shared mesh", meshes["LineA"], meshes["LineB"])
	}
	if len(doc.Meshes) != 3 {
		t.Fatalf("got %d meshes, want 3 (part, points, lines)", len(doc.Meshes))
	}
	for name, mode := range map[string]gltf.PrimitiveMode{"CloudA": gltf.ModePoints, "LineA": gltf.ModeLineStrip, "Tri": gltf.ModeTriangles} {
		prims := doc.Meshes[meshes[name]].Primitives
		if len(prims) != 1 || prims[0].Mode != mode || prims[0].Material != 0 {
			t.Fatalf("%s primitives = %+v, want one mode %d primitive with material 0", name, prims, mode)
		}
	}
}

// TestExportGLBCodeBuiltWithoutMaterialIDWritesOwnMaterials checks that point clouds and lines built in code without HasMaterialID keep writing one glTF material and one mesh each, apart from the part's material, even when they share a Material value and MaterialID (#5070).
func TestExportGLBCodeBuiltWithoutMaterialIDWritesOwnMaterials(t *testing.T) {
	doc, meshes := exportedNodeMeshes(t, codeBuiltSharedMaterialScene(false))
	if len(doc.Materials) != 5 {
		t.Fatalf("got %d materials, want 5 (part, two clouds, two lines)", len(doc.Materials))
	}
	seen := map[int]string{}
	for _, name := range []string{"CloudA", "CloudB", "LineA", "LineB", "Tri"} {
		mi := meshes[name]
		if other, ok := seen[mi]; ok || mi < 0 {
			t.Fatalf("%s mesh %d is shared with %q", name, mi, other)
		}
		seen[mi] = name
	}
}
