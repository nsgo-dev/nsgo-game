package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type vcGLTFSpec struct {
	positions   []math3d.Vec3
	normals     []math3d.Vec3
	uvs         []math3d.Vec2
	indices     []uint16
	mode        int // 0 defaults to 4 (TRIANGLES)
	colors      []math3d.Vec4
	colorType   string // "VEC3" or "VEC4"
	colorU8     bool   // true => normalized UNSIGNED_BYTE; false => FLOAT
	colorU16    bool   // true => normalized UNSIGNED_SHORT
	baseColor   [4]float32
	metallic    float32
	roughness   float32
	alphaMode   string
	alphaCutoff *float32
	doubleSided bool
	unlit       bool
	skinned     bool
}

func buildVCGLTF(t testing.TB, spec vcGLTFSpec) []byte {
	t.Helper()
	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}
	var views []map[string]any
	addView := func(data []byte, target int) int {
		pad4()
		v := map[string]any{"buffer": 0, "byteOffset": bin.Len(), "byteLength": len(data)}
		if target != 0 {
			v["target"] = target
		}
		views = append(views, v)
		bin.Write(data)
		return len(views) - 1
	}
	var accessors []map[string]any
	addAcc := func(a map[string]any) int {
		accessors = append(accessors, a)
		return len(accessors) - 1
	}

	posBuf := make([]byte, 0, len(spec.positions)*12)
	minP := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxP := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for _, p := range spec.positions {
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.X))
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.Y))
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.Z))
		minP[0], maxP[0] = min(minP[0], p.X), max(maxP[0], p.X)
		minP[1], maxP[1] = min(minP[1], p.Y), max(maxP[1], p.Y)
		minP[2], maxP[2] = min(minP[2], p.Z), max(maxP[2], p.Z)
	}
	attrs := map[string]int{
		"POSITION": addAcc(map[string]any{
			"bufferView":    addView(posBuf, 34962),
			"componentType": 5126,
			"count":         len(spec.positions),
			"type":          "VEC3",
			"min":           minP[:],
			"max":           maxP[:],
		}),
	}
	if len(spec.normals) > 0 {
		b := make([]byte, 0, len(spec.normals)*12)
		for _, n := range spec.normals {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(n.X))
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(n.Y))
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(n.Z))
		}
		attrs["NORMAL"] = addAcc(map[string]any{
			"bufferView":    addView(b, 34962),
			"componentType": 5126,
			"count":         len(spec.normals),
			"type":          "VEC3",
		})
	}
	if len(spec.uvs) > 0 {
		b := make([]byte, 0, len(spec.uvs)*8)
		for _, uv := range spec.uvs {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(uv.X))
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(uv.Y))
		}
		attrs["TEXCOORD_0"] = addAcc(map[string]any{
			"bufferView":    addView(b, 34962),
			"componentType": 5126,
			"count":         len(spec.uvs),
			"type":          "VEC2",
		})
	}
	if len(spec.colors) > 0 {
		cType := spec.colorType
		if cType == "" {
			cType = "VEC4"
		}
		nComp := 4
		if cType == "VEC3" {
			nComp = 3
		}
		var b []byte
		compType := 5126
		normalized := false
		switch {
		case spec.colorU8:
			compType = 5121
			normalized = true
			toU8 := func(f float32) byte {
				if f <= 0 {
					return 0
				}
				if f >= 1 {
					return 255
				}
				return byte(math.Round(float64(f) * 255))
			}
			for _, c := range spec.colors {
				b = append(b, toU8(c.X), toU8(c.Y), toU8(c.Z))
				if nComp == 4 {
					b = append(b, toU8(c.W))
				}
			}
		case spec.colorU16:
			compType = 5123
			normalized = true
			toU16 := func(f float32) uint16 {
				if f <= 0 {
					return 0
				}
				if f >= 1 {
					return 65535
				}
				return uint16(math.Round(float64(f) * 65535))
			}
			for _, c := range spec.colors {
				b = binary.LittleEndian.AppendUint16(b, toU16(c.X))
				b = binary.LittleEndian.AppendUint16(b, toU16(c.Y))
				b = binary.LittleEndian.AppendUint16(b, toU16(c.Z))
				if nComp == 4 {
					b = binary.LittleEndian.AppendUint16(b, toU16(c.W))
				}
			}
		default:
			for _, c := range spec.colors {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.X))
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.Y))
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.Z))
				if nComp == 4 {
					b = binary.LittleEndian.AppendUint32(b, math.Float32bits(c.W))
				}
			}
		}
		acc := map[string]any{
			"bufferView":    addView(b, 34962),
			"componentType": compType,
			"count":         len(spec.colors),
			"type":          cType,
		}
		if normalized {
			acc["normalized"] = true
		}
		attrs["COLOR_0"] = addAcc(acc)
	}
	if spec.skinned {
		jb := make([]byte, len(spec.positions)*4)
		wb := make([]byte, 0, len(spec.positions)*16)
		for range spec.positions {
			wb = binary.LittleEndian.AppendUint32(wb, math.Float32bits(1))
			wb = binary.LittleEndian.AppendUint32(wb, 0)
			wb = binary.LittleEndian.AppendUint32(wb, 0)
			wb = binary.LittleEndian.AppendUint32(wb, 0)
		}
		attrs["JOINTS_0"] = addAcc(map[string]any{
			"bufferView":    addView(jb, 34962),
			"componentType": 5121,
			"count":         len(spec.positions),
			"type":          "VEC4",
		})
		attrs["WEIGHTS_0"] = addAcc(map[string]any{
			"bufferView":    addView(wb, 34962),
			"componentType": 5126,
			"count":         len(spec.positions),
			"type":          "VEC4",
		})
	}

	prim := map[string]any{
		"attributes": attrs,
		"material":   0,
	}
	if spec.mode != 0 {
		prim["mode"] = spec.mode
	}
	if len(spec.indices) > 0 {
		ib := make([]byte, 0, len(spec.indices)*2)
		for _, idx := range spec.indices {
			ib = binary.LittleEndian.AppendUint16(ib, idx)
		}
		prim["indices"] = addAcc(map[string]any{
			"bufferView":    addView(ib, 34963),
			"componentType": 5123,
			"count":         len(spec.indices),
			"type":          "SCALAR",
		})
	}

	baseColor := spec.baseColor
	if baseColor == [4]float32{} {
		baseColor = [4]float32{1, 1, 1, 1}
	}
	roughness := spec.roughness
	if roughness == 0 {
		roughness = 0.85
	}
	mat := map[string]any{
		"name": "vc_mat",
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": baseColor[:],
			"metallicFactor":  spec.metallic,
			"roughnessFactor": roughness,
		},
		"doubleSided": spec.doubleSided,
	}
	if spec.alphaMode != "" {
		mat["alphaMode"] = spec.alphaMode
	}
	if spec.alphaCutoff != nil {
		mat["alphaCutoff"] = *spec.alphaCutoff
	}
	if spec.unlit {
		mat["extensions"] = map[string]any{"KHR_materials_unlit": map[string]any{}}
	}

	node := map[string]any{"name": "Painted", "mesh": 0}
	nodes := []any{node}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       nodes,
		"meshes":      []any{map[string]any{"name": "PaintedMesh", "primitives": []any{prim}}},
		"materials":   []any{mat},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]any{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())}},
	}
	if spec.unlit {
		doc["extensionsUsed"] = []string{"KHR_materials_unlit"}
	}
	if spec.skinned {
		nodes = append(nodes, map[string]any{"name": "RootJoint"})
		node["skin"] = 0
		doc["nodes"] = nodes
		doc["scenes"] = []any{map[string]any{"nodes": []int{0, 1}}}
		doc["skins"] = []any{map[string]any{"joints": []int{1}}}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return out
}

func vcQuadSpec(hx, hy float32, colors []math3d.Vec4) vcGLTFSpec {
	n := math3d.Vec3{Z: 1}
	return vcGLTFSpec{
		positions: []math3d.Vec3{
			{X: -hx, Y: -hy, Z: 0},
			{X: hx, Y: -hy, Z: 0},
			{X: hx, Y: hy, Z: 0},
			{X: -hx, Y: hy, Z: 0},
		},
		normals:   []math3d.Vec3{n, n, n, n},
		uvs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		indices:   []uint16{0, 1, 2, 0, 2, 3},
		colors:    colors,
		colorType: "VEC4",
	}
}

func vcBoxSpec(t testing.TB, colorsForPos func(p math3d.Vec3) math3d.Vec4) vcGLTFSpec {
	t.Helper()
	box, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	idx := make([]uint16, len(box.Indices))
	for i, v := range box.Indices {
		idx[i] = uint16(v)
	}
	colors := make([]math3d.Vec4, len(box.Positions))
	for i, p := range box.Positions {
		colors[i] = colorsForPos(p)
	}
	return vcGLTFSpec{
		positions: box.Positions,
		normals:   box.Normals,
		uvs:       box.UVs,
		indices:   idx,
		colors:    colors,
		colorType: "VEC4",
	}
}

// TestBuildPreservesGLTFVertexColors verifies that Build preserves glTF COLOR_0 on Part.VertexColors across VEC3 float, VEC4 normalized UNSIGNED_BYTE, VEC4 normalized UNSIGNED_SHORT, flat-shaded (no normals), triangle strips, skinned primitives, and invalid hand-built documents (#3195, #3600).
func TestBuildPreservesGLTFVertexColors(t *testing.T) {
	c0 := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
	c1 := math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}
	c2 := math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}
	c3 := math3d.Vec4{X: 1, Y: 1, Z: 0, W: 0.5}

	vec3Spec := vcQuadSpec(0.5, 0.5, []math3d.Vec4{c0, c1, c2, {X: 1, Y: 1, Z: 0, W: 0.2}})
	vec3Spec.colorType = "VEC3"

	u8Spec := vcQuadSpec(0.5, 0.5, []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0, Y: 1, Z: 0, W: 1},
		{X: 0, Y: 0, Z: 1, W: 0.5},
		{X: 1, Y: 1, Z: 0, W: 0},
	})
	u8Spec.colorU8 = true

	u16Spec := vcQuadSpec(0.5, 0.5, []math3d.Vec4{c0, c1, c2, c3})
	u16Spec.colorU16 = true

	// Flat-shaded (no normals) indexed triangle strip.
	stripFlat := vcGLTFSpec{
		positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: -1, Y: 1, Z: 0},
			{X: 1, Y: 1, Z: 0},
		},
		mode:      int(gltf.ModeTriangleStrip),
		colors:    []math3d.Vec4{c0, c1, c2, c3},
		colorType: "VEC4",
	}

	skinnedSpec := vcQuadSpec(0.5, 0.5, []math3d.Vec4{c0, c1, c2, c3})
	skinnedSpec.skinned = true

	plainSpec := vcQuadSpec(0.5, 0.5, nil)

	fsys := fstest.MapFS{
		"models/vec3.gltf":       {Data: buildVCGLTF(t, vec3Spec)},
		"models/u8.gltf":         {Data: buildVCGLTF(t, u8Spec)},
		"models/u16.gltf":        {Data: buildVCGLTF(t, u16Spec)},
		"models/strip_flat.gltf": {Data: buildVCGLTF(t, stripFlat)},
		"models/skinned.gltf":    {Data: buildVCGLTF(t, skinnedSpec)},
		"models/plain.gltf":      {Data: buildVCGLTF(t, plainSpec)},
	}
	assets := scenemodel.NewAssets(fsys)

	buildOne := func(model string) scenemodel.Part {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "o", Model: model}},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatalf("Build(%s): %v", model, err)
		}
		if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
			t.Fatalf("Build(%s): got %d drawables, want 1 drawable with 1 part", model, len(built.Drawables))
		}
		return built.Drawables[0].Parts[0]
	}

	pVec3 := buildOne("models/vec3.gltf")
	if len(pVec3.VertexColors) != len(pVec3.Mesh.Positions) {
		t.Fatalf("vec3: got %d colors for %d positions", len(pVec3.VertexColors), len(pVec3.Mesh.Positions))
	}
	if !pVec3.VertexColors[3].ApproxEqual(math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1}, 1e-5) {
		t.Errorf("vec3 vertex 3 = %v, want alpha expanded to 1", pVec3.VertexColors[3])
	}

	pU8 := buildOne("models/u8.gltf")
	if len(pU8.VertexColors) != 4 {
		t.Fatalf("u8: got %d colors, want 4", len(pU8.VertexColors))
	}
	if !pU8.VertexColors[2].ApproxEqual(math3d.Vec4{X: 0, Y: 0, Z: 1, W: 128.0 / 255.0}, 1e-3) {
		t.Errorf("u8 vertex 2 = %v, want ~(0, 0, 1, 0.5)", pU8.VertexColors[2])
	}

	pU16 := buildOne("models/u16.gltf")
	if !pU16.VertexColors[3].ApproxEqual(c3, 1e-4) {
		t.Errorf("u16 vertex 3 = %v, want %v", pU16.VertexColors[3], c3)
	}

	// Flat-shaded strip: 4 strip verts -> 2 triangles = 6 non-indexed corners [0,1,2, 2,1,3].
	pFlat := buildOne("models/strip_flat.gltf")
	if len(pFlat.Mesh.Positions) != 6 || len(pFlat.Mesh.Indices) != 0 || len(pFlat.VertexColors) != 6 {
		t.Fatalf("strip_flat: pos=%d idx=%d colors=%d, want 6, 0, 6", len(pFlat.Mesh.Positions), len(pFlat.Mesh.Indices), len(pFlat.VertexColors))
	}
	wantFlat := []math3d.Vec4{c0, c1, c2, c2, c1, c3}
	for i, w := range wantFlat {
		if !pFlat.VertexColors[i].ApproxEqual(w, 1e-6) {
			t.Errorf("strip_flat corner %d = %v, want %v", i, pFlat.VertexColors[i], w)
		}
	}

	// Skinned primitive with COLOR_0 keeps VertexColors on Part and attaches Part.Skin; Renderer draws its vertex colors (#3600, verified in TestSceneVertexColorMirroredShadowHDRAndSkinned and TestSkinnedGLTFVertexColorsBindPoseAndPosed).
	pSkin := buildOne("models/skinned.gltf")
	if pSkin.Skin == nil {
		t.Fatalf("skinned primitive has nil Part.Skin")
	}
	if len(pSkin.VertexColors) != len(pSkin.Mesh.Positions) {
		t.Errorf("skinned primitive has %d vertex colors for %d positions", len(pSkin.VertexColors), len(pSkin.Mesh.Positions))
	}

	// Uncolored primitive keeps VertexColors == nil.
	pPlain := buildOne("models/plain.gltf")
	if pPlain.VertexColors != nil {
		t.Errorf("plain primitive got non-nil VertexColors: %v", pPlain.VertexColors)
	}

	// Hand-constructed gltf.Document with mismatched or non-finite COLOR_0 fails Build cleanly.
	for _, badCase := range []struct {
		name   string
		colors []math3d.Vec4
	}{
		{"mismatched count", []math3d.Vec4{c0}},
		{"NaN component", []math3d.Vec4{c0, c1, {X: float32(math.NaN()), W: 1}}},
		{"Inf component", []math3d.Vec4{c0, c1, {Y: float32(math.Inf(1)), W: 1}}},
	} {
		t.Run(badCase.name, func(t *testing.T) {
			badDoc := &gltf.Document{
				Scene:  0,
				Scenes: []gltf.Scene{{Roots: []int{0}}},
				Nodes:  []gltf.Node{{Name: "Bad", Mesh: 0, Parent: -1, Skin: -1, Camera: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
				Meshes: []gltf.Mesh{{
					Name: "BadMesh",
					Primitives: []gltf.Primitive{{
						Mode:      gltf.ModeTriangles,
						Material:  -1,
						Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
						Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
						Colors0:   badCase.colors,
					}},
				}},
			}
			sceneDoc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "bad", Model: "bad.gltf"}}}},
			}
			if _, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), modelMap{"bad.gltf": badDoc}); err == nil {
				t.Errorf("Build accepted %s COLOR_0", badCase.name)
			}
		})
	}
}

type modelMap map[string]*gltf.Document

func (m modelMap) Model(path string) (*gltf.Document, error) {
	if d, ok := m[path]; ok {
		return d, nil
	}
	return nil, os.ErrNotExist
}

// TestSceneVertexColorsGoldenFullAndNoGPUCompute verifies acceptance #1 & #2: a scene placing a VEC3 float COLOR_0 model and a VEC4 normalized UNSIGNED_BYTE COLOR_0 model (both with white baseColorFactor and no textures) beside an uncolored reference object renders with the vertex colors identically on the software GPU and on nsgotest Full and NoGPUCompute profiles, matching testdata/golden/vertex_colors.png (#3195).
func TestSceneVertexColorsGoldenFullAndNoGPUCompute(t *testing.T) {
	// Left object: VEC3 float COLOR_0 gradient triangle (pure red / green / blue corners).
	triSpec := vcGLTFSpec{
		positions: []math3d.Vec3{
			{X: -0.9, Y: -0.75, Z: 0},
			{X: 0.9, Y: -0.75, Z: 0},
			{X: 0.0, Y: 0.85, Z: 0},
		},
		normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		colors: []math3d.Vec4{
			{X: 1, Y: 0.05, Z: 0.05, W: 1},
			{X: 0.05, Y: 1, Z: 0.05, W: 1},
			{X: 0.05, Y: 0.1, Z: 1, W: 1},
		},
		colorType: "VEC3",
		roughness: 0.85,
	}

	// Right object: VEC4 normalized UNSIGNED_BYTE COLOR_0 quad with distinct cyan / magenta / yellow / orange corners.
	quadSpec := vcQuadSpec(0.75, 0.75, []math3d.Vec4{
		{X: 0.05, Y: 0.9, Z: 0.95, W: 1},
		{X: 0.95, Y: 0.1, Z: 0.85, W: 1},
		{X: 0.95, Y: 0.9, Z: 0.05, W: 1},
		{X: 0.95, Y: 0.4, Z: 0.05, W: 1},
	})
	quadSpec.colorU8 = true
	quadSpec.roughness = 0.85

	fsys := fstest.MapFS{
		"models/tri_vec3.gltf": {Data: buildVCGLTF(t, triSpec)},
		"models/quad_u8.gltf":  {Data: buildVCGLTF(t, quadSpec)},
	}
	assets := scenemodel.NewAssets(fsys)

	sceneYAML := fmt.Sprintf(`version: %d
name: VertexColors
environment:
  sky:
    kind: color
    color: "#141820"
  ambientColor: "#ffffff"
  ambientIntensity: 0.45
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4.2
        camera:
          current: true
      - id: sun
        rotX: -0.35
        rotY: 0.25
        light:
          kind: directional
          intensity: 2.4
      - id: tri_vec3
        x: -1.1
        model: models/tri_vec3.gltf
      - id: quad_u8
        x: 1.05
        model: models/quad_u8.gltf
      - id: plain_ref
        "y": -1.05
        scaleX: 0.55
        scaleY: 0.35
        scaleZ: 0.35
        mesh: box
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	const (
		w = 192
		h = 128
	)
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "vertex_colors"), img)

	// Project inset sample points through the scene's active camera so pixel checks track exact shape locations.
	camWorld := scene3d.NewScene()
	camBuilt, err := scenemodel.Build(doc, camWorld.Root(), assets)
	if err != nil {
		t.Fatalf("Build for projection: %v", err)
	}
	cam, ok := camBuilt.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	sampleAt := func(p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) / 2 * w)
		y := int((1 - clip.Y/clip.W) / 2 * h)
		return img.RGBAAt(x, y)
	}

	// Verify the left triangle shows distinct red (bottom-left), green (bottom-right), and blue (top) regions.
	bl := sampleAt(math3d.Vec3{X: -1.1 - 0.65, Y: -0.60, Z: 0})
	br := sampleAt(math3d.Vec3{X: -1.1 + 0.65, Y: -0.60, Z: 0})
	top := sampleAt(math3d.Vec3{X: -1.1, Y: 0.60, Z: 0})
	if bl.R <= bl.G+50 || bl.R <= bl.B+50 {
		t.Errorf("tri bottom-left pixel = %v, want strongly red", bl)
	}
	if br.G <= br.R+50 || br.G <= br.B+50 {
		t.Errorf("tri bottom-right pixel = %v, want strongly green", br)
	}
	if top.B <= top.R+50 || top.B <= top.G+40 {
		t.Errorf("tri top pixel = %v, want strongly blue", top)
	}

	// Verify the right VEC4 UNSIGNED_BYTE quad shows cyan (bottom-left), magenta (bottom-right), yellow (top-right).
	qBL := sampleAt(math3d.Vec3{X: 1.05 - 0.60, Y: -0.60, Z: 0})
	qBR := sampleAt(math3d.Vec3{X: 1.05 + 0.60, Y: -0.60, Z: 0})
	qTR := sampleAt(math3d.Vec3{X: 1.05 + 0.60, Y: 0.60, Z: 0})
	if qBL.G <= qBL.R+40 || qBL.B <= qBL.R+40 {
		t.Errorf("quad bottom-left pixel = %v, want cyan", qBL)
	}
	if qBR.R <= qBR.G+40 || qBR.B <= qBR.G+40 {
		t.Errorf("quad bottom-right pixel = %v, want magenta", qBR)
	}
	if qTR.R <= qTR.B+40 || qTR.G <= qTR.B+40 {
		t.Errorf("quad top-right pixel = %v, want yellow", qTR)
	}

	// Render through live gpu.View on both Full and nsgotest.NoGPUCompute profiles and assert exact parity.
	var profileImgs [2]*image.RGBA
	profiles := []struct {
		name        string
		opts        []nsgotest.Option
		wantCluster bool
	}{
		{"full", nil, true},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}, false},
	}
	for pi, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			world := scene3d.NewScene()
			built, err := scenemodel.Build(doc, world.Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			cam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok {
				t.Fatal("ActiveCamera returned false")
			}
			var r *scenemodel.Renderer
			var initErr error
			drew := false
			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "vc-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						r, initErr = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
							Label:       "vc-" + prof.name,
							DepthFormat: gpu.FormatDepth24Plus,
							Retained:    true,
						})
					},
					OnFrame: func(frame *gpu.Frame) {
						if r == nil {
							return
						}
						fw, fh := frame.Size()
						r.SetViewport(float32(fw), float32(fh))
						if _, err := r.PrepareScene(cam); err != nil {
							t.Errorf("PrepareScene: %v", err)
							return
						}
						r.RecordScene(frame, gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: r.ClearColor(core.RGB(0x141820)),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1,
							},
						})
						frame.Submit()
						drew = true
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)
			if initErr != nil {
				t.Fatalf("NewRenderer (%s): %v", prof.name, initErr)
			}
			if !drew {
				t.Fatalf("gpu.View did not draw on %s profile", prof.name)
			}
			if sys := r.ClusteredLights(); sys == nil || sys.IsClustered() != prof.wantCluster {
				t.Errorf("%s profile clustered=%v, want %v", prof.name, sys != nil && sys.IsClustered(), prof.wantCluster)
			}
			shot, err := app.GPUReadPixels("id:vc-view")
			if err != nil {
				t.Fatalf("GPUReadPixels (%s): %v", prof.name, err)
			}
			profileImgs[pi] = shot
			_, diffPixels := gametest.DiffImageTolerant(shot, img, 2)
			if diffPixels > 0 {
				t.Errorf("%s profile differed from software golden at %d pixels", prof.name, diffPixels)
			}
		})
	}
	if profileImgs[0] == nil || profileImgs[1] == nil {
		t.Fatal("missing full or NoGPUCompute GPUReadPixels capture")
	}
	if !bytes.Equal(profileImgs[0].Pix, profileImgs[1].Pix) {
		_, n := gametest.DiffImageTolerant(profileImgs[0], profileImgs[1], 1)
		if n > 0 {
			t.Errorf("full vs NoGPUCompute profiles differed at %d pixels", n)
		}
	}
}

// TestSceneVertexColorAlphaMaskBlendAndOpaque verifies acceptance #3: vertex color alpha participates in alphaMode MASK cutoffs and BLEND compositing, while OPAQUE ignores alpha (#3195).
func TestSceneVertexColorAlphaMaskBlendAndOpaque(t *testing.T) {
	cutoff := float32(0.5)

	// MASK quad: left half alpha 0.95 (kept red), right half alpha 0.05 (discarded, showing blue backdrop).
	maskSpec := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 1, Y: 0.05, Z: 0.05, W: 0.95},
		{X: 1, Y: 0.05, Z: 0.05, W: 0.05},
		{X: 1, Y: 0.05, Z: 0.05, W: 0.05},
		{X: 1, Y: 0.05, Z: 0.05, W: 0.95},
	})
	maskSpec.colorU8 = true
	maskSpec.alphaMode = "MASK"
	maskSpec.alphaCutoff = &cutoff

	// BLEND quad: uniform red with alpha ~0.5 blended over blue sky/backdrop.
	blendSpec := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 0.5},
		{X: 1, Y: 0, Z: 0, W: 0.5},
		{X: 1, Y: 0, Z: 0, W: 0.5},
		{X: 1, Y: 0, Z: 0, W: 0.5},
	})
	blendSpec.colorU8 = true
	blendSpec.alphaMode = "BLEND"

	// OPAQUE quad with low vertex alpha 0.1: must render opaque green, ignoring alpha.
	opaqueSpec := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 0, Y: 1, Z: 0, W: 0.1},
		{X: 0, Y: 1, Z: 0, W: 0.1},
		{X: 0, Y: 1, Z: 0, W: 0.1},
		{X: 0, Y: 1, Z: 0, W: 0.1},
	})
	opaqueSpec.colorU8 = true
	opaqueSpec.alphaMode = "OPAQUE"

	fsys := fstest.MapFS{
		"models/mask.gltf":   {Data: buildVCGLTF(t, maskSpec)},
		"models/blend.gltf":  {Data: buildVCGLTF(t, blendSpec)},
		"models/opaque.gltf": {Data: buildVCGLTF(t, opaqueSpec)},
	}
	assets := scenemodel.NewAssets(fsys)

	renderOne := func(model string, shading scenemodel.Shading) *image.RGBA {
		sceneYAML := fmt.Sprintf(`version: %d
name: AlphaVC
environment:
  sky:
    kind: color
    color: "#0000ff"
  ambientColor: "#ffffff"
  ambientIntensity: 1.0
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: sun
        light:
          kind: directional
          intensity: 2.0
      - id: quad
        model: %s
`, sceneformat.CurrentVersion, model)
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 96, Shading: shading})
		if err != nil {
			t.Fatalf("RenderImage(%s, %s): %v", model, shading, err)
		}
		return img
	}

	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		t.Run(shading.String(), func(t *testing.T) {
			maskImg := renderOne("models/mask.gltf", shading)
			kept := maskImg.RGBAAt(28, 48)
			cut := maskImg.RGBAAt(68, 48)
			if kept.R <= kept.B+60 {
				t.Errorf("MASK left pixel = %v, want kept red", kept)
			}
			if cut.B <= cut.R+120 {
				t.Errorf("MASK right pixel = %v, want discarded showing blue background", cut)
			}

			blendImg := renderOne("models/blend.gltf", shading)
			mid := blendImg.RGBAAt(48, 48)
			if mid.R < 70 || mid.B < 70 || mid.G > 40 {
				t.Errorf("BLEND center pixel = %v, want red blended over blue", mid)
			}

			opaqueImg := renderOne("models/opaque.gltf", shading)
			op := opaqueImg.RGBAAt(48, 48)
			if op.G <= op.B+100 || op.B > 30 {
				t.Errorf("OPAQUE low-alpha center pixel = %v, want opaque green ignoring vertex alpha", op)
			}
		})
	}
}

// TestSceneVertexColorsUnlitAndMaterialOverride verifies acceptance #4 & #5: ShadingUnlit multiplies by COLOR_0, and an object with a material: override keeps applying COLOR_0 on top of the overriding material's base color (#3195).
func TestSceneVertexColorsUnlitAndMaterialOverride(t *testing.T) {
	// Quad with white/yellow-tinted vertex color: left red (1, 0.2, 0.2), right cyan (0.2, 1, 1).
	quadSpec := vcQuadSpec(0.85, 0.85, []math3d.Vec4{
		{X: 1, Y: 0.2, Z: 0.2, W: 1},
		{X: 0.2, Y: 1, Z: 1, W: 1},
		{X: 0.2, Y: 1, Z: 1, W: 1},
		{X: 1, Y: 0.2, Z: 0.2, W: 1},
	})
	quadSpec.colorType = "VEC3"

	// Material override: pure yellow (#ffff00) removes blue while keeping red and green!
	// Left (red * yellow) -> red; Right (cyan * yellow) -> green (blue killed by yellow override!).
	fsys := fstest.MapFS{
		"models/quad.gltf":               {Data: buildVCGLTF(t, quadSpec)},
		"materials/yellow.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Yellow\nbaseColor: '#ffff00'\nroughness: 1\n")},
	}
	assets := scenemodel.NewAssets(fsys)

	// 1. Unlit with no material override: right half is cyan (high G and high B).
	unlitYAML := fmt.Sprintf(`version: %d
name: UnlitVC
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: quad
        model: models/quad.gltf
`, sceneformat.CurrentVersion)
	unlitDoc, err := sceneformat.Parse([]byte(unlitYAML))
	if err != nil {
		t.Fatal(err)
	}
	unlitImg, err := scenemodel.RenderImage(unlitDoc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 96, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage(unlit): %v", err)
	}
	uLeft := unlitImg.RGBAAt(30, 48)
	uRight := unlitImg.RGBAAt(66, 48)
	if uLeft.R <= uLeft.G+60 || uLeft.R <= uLeft.B+60 {
		t.Errorf("unlit left = %v, want red", uLeft)
	}
	if uRight.G <= uRight.R+60 || uRight.B <= uRight.R+60 {
		t.Errorf("unlit right = %v, want cyan", uRight)
	}

	// 2. With yellow material override: left stays red, right becomes green (cyan * yellow = green!).
	overrideYAML := fmt.Sprintf(`version: %d
name: OverrideVC
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: quad
        model: models/quad.gltf
        material: materials/yellow.material.yaml
`, sceneformat.CurrentVersion)
	overrideDoc, err := sceneformat.Parse([]byte(overrideYAML))
	if err != nil {
		t.Fatal(err)
	}
	overrideImg, err := scenemodel.RenderImage(overrideDoc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 96, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage(override): %v", err)
	}
	oLeft := overrideImg.RGBAAt(30, 48)
	oRight := overrideImg.RGBAAt(66, 48)
	if oLeft.R <= oLeft.G+60 || oLeft.B > 10 {
		t.Errorf("override left = %v, want red (red * yellow)", oLeft)
	}
	if oRight.G <= oRight.R+60 || oRight.B > 10 {
		t.Errorf("override right = %v, want green (cyan * yellow)", oRight)
	}
}

// TestSceneVertexColorMirroredShadowHDRAndSkinned covers mirrored negative scale, shadow casting, HDR LinearOutput, and skinned rendering on vertex-colored glTF models (#3195, #3600).
func TestSceneVertexColorMirroredShadowHDRAndSkinned(t *testing.T) {
	boxSpec := vcBoxSpec(t, func(p math3d.Vec3) math3d.Vec4 {
		if p.X < 0 {
			return math3d.Vec4{X: 1, Y: 0.1, Z: 0.1, W: 1} // red on -X
		}
		return math3d.Vec4{X: 0.1, Y: 0.2, Z: 1, W: 1} // blue on +X
	})
	boxSpec.colorType = "VEC3"

	skinSpec := vcQuadSpec(0.8, 0.8, []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
	})
	skinSpec.skinned = true

	fsys := fstest.MapFS{
		"models/vc_box.gltf":  {Data: buildVCGLTF(t, boxSpec)},
		"models/skinned.gltf": {Data: buildVCGLTF(t, skinSpec)},
	}
	assets := scenemodel.NewAssets(fsys)

	// 1. Mirrored + shadow-casting colored box on a white floor:
	//    - scaleX: -1 puts the blue (+X) side on the left and red (-X) side on the right!
	//    - directional shadow casts a dark shadow on the floor!
	//    - HDR LinearOutput renders identically with vertex colors.
	shadowScene := fmt.Sprintf(`version: %d
name: MirroredShadowVC
environment:
  ambientColor: "#ffffff"
  ambientIntensity: 0.25
layers:
  - name: main
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: cam
        "y": 1.6
        posZ: 3.4
        rotX: -0.4
        camera:
          current: true
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          intensity: 2.5
          shadows: true
      - id: box
        "y": 0.5
        scaleX: -1
        model: models/vc_box.gltf
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(shadowScene))
	if err != nil {
		t.Fatal(err)
	}
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 160, Height: 120})
	if err != nil {
		t.Fatalf("RenderImage(mirrored shadow): %v", err)
	}
	// Mirrored in X: left side of box is blue, right side is red.
	boxLeft := img.RGBAAt(68, 64)
	boxRight := img.RGBAAt(92, 64)
	if boxLeft.B <= boxLeft.R+40 {
		t.Errorf("mirrored box left = %v, want blue (+X mirrored to -X)", boxLeft)
	}
	if boxRight.R <= boxRight.B+40 {
		t.Errorf("mirrored box right = %v, want red (-X mirrored to +X)", boxRight)
	}
	// Check that a shadow is cast onto the floor (darker floor pixels vs lit floor pixels).
	litFloor := img.RGBAAt(145, 95)
	minFloorLuma := 255
	for y := 60; y < 115; y++ {
		for x := 15; x < 145; x++ {
			c := img.RGBAAt(x, y)
			// Neutral gray floor pixels (R≈G≈B)
			if absDiff(c.R, c.G) < 8 && absDiff(c.G, c.B) < 8 {
				if int(c.R) < minFloorLuma {
					minFloorLuma = int(c.R)
				}
			}
		}
	}
	if minFloorLuma >= int(litFloor.R)-30 {
		t.Errorf("colored box cast no visible shadow on floor: lit=%v minGray=%d", litFloor, minFloorLuma)
	}

	// HDR LinearOutput renders through coloredLinearShaderWGSL and matches within tolerance.
	hdrImg, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 160, Height: 120, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage(HDR): %v", err)
	}
	_, diffHDR := gametest.DiffImageTolerant(hdrImg, img, 3)
	if diffHDR > 160*120/200 {
		t.Errorf("HDR vs direct render differed at %d pixels", diffHDR)
	}

	// 2. Skinned primitive with red COLOR_0 renders its red vertex color (#3600).
	skinScene := fmt.Sprintf(`version: %d
name: SkinnedVC
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: skinned
        model: models/skinned.gltf
`, sceneformat.CurrentVersion)
	skinDoc, err := sceneformat.Parse([]byte(skinScene))
	if err != nil {
		t.Fatal(err)
	}
	skinImg, err := scenemodel.RenderImage(skinDoc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage(skinned): %v", err)
	}
	c := skinImg.RGBAAt(32, 32)
	if c.R < 240 || c.G > 15 || c.B > 15 {
		t.Errorf("skinned primitive center = %v, want red vertex color", c)
	}
}

// TestSceneVertexColorBakedLightmapPerCornerUV2 verifies that a vertex-colored model with a baked lightmap sidecar (including PerCorner UV2 expansion) preserves and renders vertex colors in both ShadingLit (via PBRLightmapColoredWGSL) and ShadingUnlit (#3195).
func TestSceneVertexColorBakedLightmapPerCornerUV2(t *testing.T) {
	// Indexed quad with red on left, green on right.
	quadSpec := vcQuadSpec(1.0, 1.0, []math3d.Vec4{
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
	})
	quadSpec.colorU8 = true

	// Uniform white baked irradiance lightmap.
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	// 6 per-corner UV2 entries matching the 6 indices of the quad.
	cornerUV2 := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	uv2Bin, err := render3d.EncodeUV2Buffer(cornerUV2)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}

	sceneYAML := fmt.Sprintf(`version: %d
name: LightmapVC
layers:
  - name: main
    objects:
      - id: wall
        model: models/wall.gltf
        lightmap:
          static: true
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/vc.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "wall",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/vc.uv2.bin", VertexCount: len(cornerUV2), PerCorner: true},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"models/wall.gltf":         {Data: buildVCGLTF(t, quadSpec)},
		"scenes/vc.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/vc.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/vc.lightmap_0.png": {Data: pngBuf.Bytes()},
		"scenes/vc.uv2.bin":        {Data: uv2Bin},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/vc.scene.yaml"})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("wall has no lightmap")
	}
	part := built.Drawables[0].Parts[0]
	if len(part.Mesh.Positions) != 6 || len(part.VertexColors) != 6 {
		t.Fatalf("after PerCorner UV2 expansion: pos=%d colors=%d, want 6, 6", len(part.Mesh.Positions), len(part.VertexColors))
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		t.Run(shading.String(), func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lm-vc"})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if err := r.SetShading(shading); err != nil {
				t.Fatalf("SetShading: %v", err)
			}
			if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := sr.Device().BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			sr.Device().Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			img := sr.Image()
			left := img.RGBAAt(28, 48)
			right := img.RGBAAt(68, 48)
			if left.R <= left.G+60 {
				t.Errorf("%s lightmapped left = %v, want red", shading, left)
			}
			if right.G <= right.R+60 {
				t.Errorf("%s lightmapped right = %v, want green", shading, right)
			}
		})
	}
}

// TestSceneKhronosVertexColorTestModel renders the Khronos VertexColorTest glTF sample placed in a scene through scenemodel.Renderer and verifies that colored cells render their distinct hues (#3195).
func TestSceneKhronosVertexColorTestModel(t *testing.T) {
	khronosDir := filepath.Join("..", "gltf", "testdata", "khronos")
	if _, err := os.Stat(filepath.Join(khronosDir, "VertexColorTest", "glTF", "VertexColorTest.gltf")); err != nil {
		t.Skipf("Khronos VertexColorTest sample not present: %v", err)
	}
	assets := scenemodel.NewAssets(os.DirFS(khronosDir))
	sceneYAML := fmt.Sprintf(`version: %d
name: KhronosVC
environment:
  sky:
    kind: color
    color: "#10141c"
  ambientColor: "#ffffff"
  ambientIntensity: 0.6
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3.5
        camera:
          current: true
      - id: sun
        light:
          kind: directional
          intensity: 2.0
      - id: sample
        model: VertexColorTest/glTF/VertexColorTest.gltf
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 160, Height: 120})
	if err != nil {
		t.Fatalf("RenderImage(Khronos VertexColorTest): %v", err)
	}
	// VertexColorTest displays distinct colored swatches (red, green, blue). Verify all three primaries appear strongly.
	var hasRed, hasGreen, hasBlue bool
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 140 && c.R > c.G+60 && c.R > c.B+60 {
				hasRed = true
			}
			if c.G > 140 && c.G > c.R+60 && c.G > c.B+60 {
				hasGreen = true
			}
			if c.B > 140 && c.B > c.R+60 && c.B > c.G+60 {
				hasBlue = true
			}
		}
	}
	if !hasRed || !hasGreen || !hasBlue {
		t.Errorf("Khronos VertexColorTest missing primary vertex color swatches: red=%v green=%v blue=%v", hasRed, hasGreen, hasBlue)
	}
}

// TestRendererDynamicAddUploaderVertexColors verifies that dynamically adding and removing a vertex-colored model with render3d.Uploader streams the GPUColoredMesh asynchronously and renders it cleanly (#3195).
func TestRendererDynamicAddUploaderVertexColors(t *testing.T) {
	quadSpec := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 0.1, Y: 0.95, Z: 0.2, W: 1},
		{X: 0.1, Y: 0.95, Z: 0.2, W: 1},
		{X: 0.1, Y: 0.95, Z: 0.2, W: 1},
		{X: 0.1, Y: 0.95, Z: 0.2, W: 1},
	})
	quadSpec.colorU8 = true
	fsys := fstest.MapFS{
		"models/green_quad.gltf": {Data: buildVCGLTF(t, quadSpec)},
	}
	assets := scenemodel.NewAssets(fsys)

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	uploader := render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 64 * 1024})
	t.Cleanup(func() { _ = uploader.Close() })

	world := scene3d.NewScene()
	emptyBuilt, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}, world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, emptyBuilt, scenemodel.RendererOptions{Label: "dyn-vc", Uploader: uploader})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
		t.Fatal(err)
	}

	spawned, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "green", Model: "models/green_quad.gltf"}, world.Root(), assets)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	h, err := r.Add(spawned)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !h.Ready() && time.Now().Before(deadline) {
		uploader.Step()
		if h.Err() != nil {
			t.Fatalf("async upload failed: %v", h.Err())
		}
		time.Sleep(time.Millisecond)
	}
	if !h.Ready() {
		t.Fatalf("handle did not become ready (err=%v)", h.Err())
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	mid := sr.Image().RGBAAt(32, 32)
	if mid.G <= mid.R+100 || mid.G <= mid.B+80 {
		t.Errorf("dynamically streamed colored quad center = %v, want green", mid)
	}
	r.Remove(h)
	if h.Valid() || r.DrawableCount() != 0 {
		t.Errorf("after Remove: valid=%v drawables=%d, want false, 0", h.Valid(), r.DrawableCount())
	}
}

// TestSceneVertexColorsWithNormalMapUnlitAuxAndSSR covers interactions between glTF COLOR_0 and features merged alongside it: tangent-space normal maps (@location(3) color + @location(4) tangent), KHR_materials_unlit in ShadingLit, auxiliary ShadingObjectID with alphaMode MASK, and screen-space reflections without shadow maps (#3195).
func TestSceneVertexColorsWithNormalMapUnlitAuxAndSSR(t *testing.T) {
	makeSolidPNG := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		return buf.Bytes()
	}

	redQuad := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
		{X: 1, Y: 0.05, Z: 0.05, W: 1},
	})
	redQuad.colorType = "VEC3"

	unlitGreen := vcQuadSpec(0.9, 0.9, []math3d.Vec4{
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
		{X: 0.05, Y: 1, Z: 0.05, W: 1},
	})
	unlitGreen.unlit = true

	cutoff := float32(0.5)
	maskSpec := vcGLTFSpec{
		positions: []math3d.Vec3{
			{X: -1, Y: -1}, {X: 0, Y: -1}, {X: 0, Y: 1}, {X: -1, Y: 1},
			{X: 0, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		uvs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 0.5, Y: 1}, {X: 0.5, Y: 0}, {X: 0, Y: 0},
			{X: 0.5, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0.5, Y: 0},
		},
		indices:     []uint16{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
		colors:      []math3d.Vec4{{X: 1, W: 0}, {X: 1, W: 0}, {X: 1, W: 0}, {X: 1, W: 0}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
		colorType:   "VEC4",
		alphaMode:   "MASK",
		alphaCutoff: &cutoff,
	}

	fsys := fstest.MapFS{
		"models/red.gltf":          {Data: buildVCGLTF(t, redQuad)},
		"models/unlit_green.gltf":  {Data: buildVCGLTF(t, unlitGreen)},
		"models/mask.gltf":         {Data: buildVCGLTF(t, maskSpec)},
		"textures/norm_flat.png":   {Data: makeSolidPNG(color.NRGBA{R: 128, G: 128, B: 255, A: 255})},
		"textures/norm_tilted.png": {Data: makeSolidPNG(color.NRGBA{R: 250, G: 128, B: 165, A: 255})},
		"materials/flat.material.yaml": {Data: []byte(`type: material
version: 1
name: Flat
baseColor: "#ffffff"
roughness: 0.9
metallic: 0.0
normalMap:
  texture: textures/norm_flat.png
  scale: 1.0
`)},
		"materials/tilted.material.yaml": {Data: []byte(`type: material
version: 1
name: Tilted
baseColor: "#ffffff"
roughness: 0.9
metallic: 0.0
normalMap:
  texture: textures/norm_tilted.png
  scale: 1.0
`)},
	}
	assets := scenemodel.NewAssets(fsys)

	// 1. Vertex colors + tangent-space normal maps combined (grazing directional light from +X).
	renderNorm := func(matPath string) color.RGBA {
		y := fmt.Sprintf(`version: %d
name: VCNorm
environment:
  sky:
    kind: color
    color: "#000000"
  iblIntensity: 0
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: sun
        rotY: 1.25
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.5
      - id: q
        model: models/red.gltf
        material: %s
`, sceneformat.CurrentVersion, matPath)
		doc, err := sceneformat.Parse([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64})
		if err != nil {
			t.Fatalf("RenderImage(%s): %v", matPath, err)
		}
		return img.RGBAAt(32, 32)
	}
	flatPx := renderNorm("materials/flat.material.yaml")
	tiltedPx := renderNorm("materials/tilted.material.yaml")
	if flatPx.R <= flatPx.G+30 || tiltedPx.R <= tiltedPx.G+60 {
		t.Errorf("normal-mapped colored quad lost red vertex color: flat=%v tilted=%v", flatPx, tiltedPx)
	}
	if int(tiltedPx.R)-int(flatPx.R) < 35 {
		t.Errorf("normal map did not perturb colored quad lighting: flat=%v tilted=%v", flatPx, tiltedPx)
	}

	// 2. KHR_materials_unlit + COLOR_0 in ShadingLit with no lights renders bright green.
	unlitYAML := fmt.Sprintf(`version: %d
name: VCMatUnlit
environment:
  sky:
    kind: color
    color: "#000000"
  iblIntensity: 0
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: q
        model: models/unlit_green.gltf
`, sceneformat.CurrentVersion)
	unlitDoc, err := sceneformat.Parse([]byte(unlitYAML))
	if err != nil {
		t.Fatal(err)
	}
	unlitImg, err := scenemodel.RenderImage(unlitDoc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64})
	if err != nil {
		t.Fatalf("RenderImage(KHR_materials_unlit): %v", err)
	}
	gPx := unlitImg.RGBAAt(32, 32)
	if gPx.G < 180 || gPx.R > 120 || gPx.B > 120 {
		t.Errorf("KHR_materials_unlit colored quad = %v, want bright green", gPx)
	}

	// 3. Auxiliary ShadingObjectID respects vertex-color AlphaMask discard.
	maskYAML := fmt.Sprintf(`version: %d
name: VCAuxMask
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: q
        model: models/mask.gltf
`, sceneformat.CurrentVersion)
	maskDoc, err := sceneformat.Parse([]byte(maskYAML))
	if err != nil {
		t.Fatal(err)
	}
	oidImg, err := scenemodel.RenderImage(maskDoc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64, Shading: scenemodel.ShadingObjectID})
	if err != nil {
		t.Fatalf("RenderImage(ShadingObjectID): %v", err)
	}
	leftOID := oidImg.RGBAAt(20, 32)
	rightOID := [3]uint8{oidImg.RGBAAt(44, 32).R, oidImg.RGBAAt(44, 32).G, oidImg.RGBAAt(44, 32).B}
	wantOID := rgbOf(scenemodel.ObjectIDColor("q"))
	if leftOID.R != 0 || leftOID.G != 0 || leftOID.B != 0 {
		t.Errorf("ShadingObjectID masked-out left half = %v, want clear black", leftOID)
	}
	if rightOID != wantOID {
		t.Errorf("ShadingObjectID opaque right half = %v, want %v", rightOID, wantOID)
	}

	// 4. SSR enabled without shadow maps renders vertex-colored geometry cleanly.
	ssrYAML := fmt.Sprintf(`version: %d
name: VCSSR
environment:
  sky:
    kind: color
    color: "#202428"
  ssr:
    maxSteps: 16
    roughnessCutoff: 0.6
layers:
  - name: main
    objects:
      - id: cam
        posZ: 2.5
        camera:
          current: true
      - id: sun
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.0
      - id: q
        model: models/red.gltf
`, sceneformat.CurrentVersion)
	ssrDoc, err := sceneformat.Parse([]byte(ssrYAML))
	if err != nil {
		t.Fatal(err)
	}
	ssrImg, err := scenemodel.RenderImage(ssrDoc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64})
	if err != nil {
		t.Fatalf("RenderImage(SSR): %v", err)
	}
	ssrPx := ssrImg.RGBAAt(32, 32)
	if ssrPx.R <= ssrPx.G+80 || ssrPx.R <= ssrPx.B+80 {
		t.Errorf("SSR colored quad center = %v, want red", ssrPx)
	}
}

type twoJointGLBSpec struct {
	bottomColor math3d.Vec4
	topColor    math3d.Vec4
	alphaMode   string
	alphaCutoff *float32
	flatShaded  bool // omit NORMAL to exercise per-corner color + skin expansion
	unlit       bool
}

// buildTwoJointColoredGLB encodes a binary .glb containing a single skinned primitive with COLOR_0, JOINTS_0, and WEIGHTS_0: a bottom quad bound 100% to Joint0 and a top quad bound 100% to Joint1.
func buildTwoJointColoredGLB(t testing.TB, spec twoJointGLBSpec) []byte {
	t.Helper()
	bottom := spec.bottomColor
	if bottom == (math3d.Vec4{}) {
		bottom = math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}
	}
	top := spec.topColor
	if top == (math3d.Vec4{}) {
		top = math3d.Vec4{X: 0.05, Y: 0.15, Z: 1, W: 1}
	}

	positions := []math3d.Vec3{
		// Bottom quad (Joint0): y in [-0.85, -0.05]
		{X: -0.45, Y: -0.85, Z: 0},
		{X: 0.45, Y: -0.85, Z: 0},
		{X: 0.45, Y: -0.05, Z: 0},
		{X: -0.45, Y: -0.05, Z: 0},
		// Top quad (Joint1): y in [0.05, 0.85]
		{X: -0.45, Y: 0.05, Z: 0},
		{X: 0.45, Y: 0.05, Z: 0},
		{X: 0.45, Y: 0.85, Z: 0},
		{X: -0.45, Y: 0.85, Z: 0},
	}
	colors := []math3d.Vec4{bottom, bottom, bottom, bottom, top, top, top, top}
	joints := [][4]byte{
		{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0},
		{1, 0, 0, 0}, {1, 0, 0, 0}, {1, 0, 0, 0}, {1, 0, 0, 0},
	}
	indices := []uint16{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7}

	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}
	var views []map[string]any
	addView := func(data []byte, target int) int {
		pad4()
		v := map[string]any{"buffer": 0, "byteOffset": bin.Len(), "byteLength": len(data)}
		if target != 0 {
			v["target"] = target
		}
		views = append(views, v)
		bin.Write(data)
		return len(views) - 1
	}
	var accessors []map[string]any
	addAcc := func(a map[string]any) int {
		accessors = append(accessors, a)
		return len(accessors) - 1
	}

	posBuf := make([]byte, 0, len(positions)*12)
	for _, p := range positions {
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.X))
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.Y))
		posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(p.Z))
	}
	attrs := map[string]int{
		"POSITION": addAcc(map[string]any{
			"bufferView":    addView(posBuf, 34962),
			"componentType": 5126,
			"count":         len(positions),
			"type":          "VEC3",
			"min":           []float32{-0.45, -0.85, 0},
			"max":           []float32{0.45, 0.85, 0},
		}),
	}
	if !spec.flatShaded {
		nBuf := make([]byte, 0, len(positions)*12)
		for range positions {
			nBuf = binary.LittleEndian.AppendUint32(nBuf, 0)
			nBuf = binary.LittleEndian.AppendUint32(nBuf, 0)
			nBuf = binary.LittleEndian.AppendUint32(nBuf, math.Float32bits(1))
		}
		attrs["NORMAL"] = addAcc(map[string]any{
			"bufferView":    addView(nBuf, 34962),
			"componentType": 5126,
			"count":         len(positions),
			"type":          "VEC3",
		})
	}
	cBuf := make([]byte, 0, len(colors)*16)
	for _, c := range colors {
		cBuf = binary.LittleEndian.AppendUint32(cBuf, math.Float32bits(c.X))
		cBuf = binary.LittleEndian.AppendUint32(cBuf, math.Float32bits(c.Y))
		cBuf = binary.LittleEndian.AppendUint32(cBuf, math.Float32bits(c.Z))
		cBuf = binary.LittleEndian.AppendUint32(cBuf, math.Float32bits(c.W))
	}
	attrs["COLOR_0"] = addAcc(map[string]any{
		"bufferView":    addView(cBuf, 34962),
		"componentType": 5126,
		"count":         len(colors),
		"type":          "VEC4",
	})
	jBuf := make([]byte, 0, len(joints)*4)
	for _, j := range joints {
		jBuf = append(jBuf, j[:]...)
	}
	attrs["JOINTS_0"] = addAcc(map[string]any{
		"bufferView":    addView(jBuf, 34962),
		"componentType": 5121,
		"count":         len(joints),
		"type":          "VEC4",
	})
	wBuf := make([]byte, 0, len(positions)*16)
	for range positions {
		wBuf = binary.LittleEndian.AppendUint32(wBuf, math.Float32bits(1))
		wBuf = binary.LittleEndian.AppendUint32(wBuf, 0)
		wBuf = binary.LittleEndian.AppendUint32(wBuf, 0)
		wBuf = binary.LittleEndian.AppendUint32(wBuf, 0)
	}
	attrs["WEIGHTS_0"] = addAcc(map[string]any{
		"bufferView":    addView(wBuf, 34962),
		"componentType": 5126,
		"count":         len(positions),
		"type":          "VEC4",
	})

	iBuf := make([]byte, 0, len(indices)*2)
	for _, idx := range indices {
		iBuf = binary.LittleEndian.AppendUint16(iBuf, idx)
	}
	prim := map[string]any{
		"attributes": attrs,
		"indices": addAcc(map[string]any{
			"bufferView":    addView(iBuf, 34963),
			"componentType": 5123,
			"count":         len(indices),
			"type":          "SCALAR",
		}),
		"material": 0,
	}
	mat := map[string]any{
		"name": "skinned_vc_mat",
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{1, 1, 1, 1},
			"metallicFactor":  0,
			"roughnessFactor": 0.85,
		},
		"doubleSided": true,
	}
	if spec.alphaMode != "" {
		mat["alphaMode"] = spec.alphaMode
	}
	if spec.alphaCutoff != nil {
		mat["alphaCutoff"] = *spec.alphaCutoff
	}
	if spec.unlit {
		mat["extensions"] = map[string]any{"KHR_materials_unlit": map[string]any{}}
	}
	pad4()
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0, 1}}},
		"nodes": []any{
			map[string]any{"name": "SkinnedChar", "mesh": 0, "skin": 0},
			map[string]any{"name": "Joint0", "children": []int{2}},
			map[string]any{"name": "Joint1"},
		},
		"skins":       []any{map[string]any{"name": "Rig", "joints": []int{1, 2}}},
		"meshes":      []any{map[string]any{"name": "SkinnedMesh", "primitives": []any{prim}}},
		"materials":   []any{mat},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]any{"byteLength": bin.Len()}},
	}
	if spec.unlit {
		doc["extensionsUsed"] = []string{"KHR_materials_unlit"}
	}
	jsonChunk, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for len(jsonChunk)%4 != 0 {
		jsonChunk = append(jsonChunk, ' ')
	}
	binChunk := bin.Bytes()
	totalLen := 12 + 8 + len(jsonChunk) + 8 + len(binChunk)
	var glb bytes.Buffer
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x46546C67)) // "glTF"
	_ = binary.Write(&glb, binary.LittleEndian, uint32(2))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(jsonChunk)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x4E4F534A)) // "JSON"
	glb.Write(jsonChunk)
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(binChunk)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x004E4942)) // "BIN\0"
	glb.Write(binChunk)
	return glb.Bytes()
}

// TestSkinnedGLTFVertexColorsBindPoseAndPosed verifies issue #3600 acceptance criteria for glTF skins: a GLB with COLOR_0 plus JOINTS_0/WEIGHTS_0 draws its vertex colors in both bind pose and posed frames across ShadingLit (with shadows and HDR), ShadingUnlit, NoGPUCompute, MASK/BLEND alpha modes, flat-shaded primitives, material overrides, SSR, and async Uploader streaming.
func TestSkinnedGLTFVertexColorsBindPoseAndPosed(t *testing.T) {
	cutoff := float32(0.5)
	fsys := fstest.MapFS{
		"models/char.glb": {Data: buildTwoJointColoredGLB(t, twoJointGLBSpec{})},
		"models/flat.glb": {Data: buildTwoJointColoredGLB(t, twoJointGLBSpec{flatShaded: true})},
		"models/mask.glb": {Data: buildTwoJointColoredGLB(t, twoJointGLBSpec{
			bottomColor: math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 0.95},
			topColor:    math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 0.05},
			alphaMode:   "MASK",
			alphaCutoff: &cutoff,
		})},
		"models/blend.glb": {Data: buildTwoJointColoredGLB(t, twoJointGLBSpec{
			bottomColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 0.5},
			topColor:    math3d.Vec4{X: 1, Y: 0, Z: 0, W: 0.5},
			alphaMode:   "BLEND",
		})},
		"models/cyan_red.glb": {Data: buildTwoJointColoredGLB(t, twoJointGLBSpec{
			bottomColor: math3d.Vec4{X: 1, Y: 0.1, Z: 0.1, W: 1},
			topColor:    math3d.Vec4{X: 0.1, Y: 1, Z: 1, W: 1},
		})},
		"materials/yellow.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Yellow\nbaseColor: '#ffff00'\nroughness: 1\n")},
	}
	assets := scenemodel.NewAssets(fsys)

	const (
		w = 160
		h = 128
	)
	sampleWorld := func(img *image.RGBA, cam *scene3d.Camera, p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) / 2 * float32(img.Bounds().Dx()))
		y := int((1 - clip.Y/clip.W) / 2 * float32(img.Bounds().Dy()))
		return img.RGBAAt(x, y)
	}
	renderFrame := func(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera) *image.RGBA {
		t.Helper()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: r.ClearColor(core.RGB(0x141820)),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1,
			},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		cp := image.NewRGBA(src.Bounds())
		copy(cp.Pix, src.Pix)
		return cp
	}

	// 1. Bind pose + posed in ShadingLit (with directional shadow on floor) and ShadingUnlit.
	sceneYAML := fmt.Sprintf(`version: %d
name: SkinnedVCScene
environment:
  sky:
    kind: color
    color: "#141820"
  ambientColor: "#ffffff"
  ambientIntensity: 0.45
layers:
  - name: main
    objects:
      - id: floor
        "y": -0.95
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: cam
        "y": 1.5
        posZ: 4.0
        rotX: -0.32
        camera:
          current: true
      - id: sun
        rotX: -0.95
        light:
          kind: directional
          intensity: 2.4
          shadows: true
      - id: char
        castShadow: doubleSided
        model: models/char.glb
`, sceneformat.CurrentVersion)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		t.Run("bind_and_posed_"+shading.String(), func(t *testing.T) {
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			cam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok {
				t.Fatal("ActiveCamera returned false")
			}
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
				Label:       "skinned-vc-" + shading.String(),
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(w, h)
			if err := r.SetShading(shading); err != nil {
				t.Fatalf("SetShading: %v", err)
			}

			// Bind pose: red bottom at (0, -0.45, 0), blue top at (0, 0.45, 0), dark sky at (0.9, 0.45, 0).
			bindImg := renderFrame(t, sr, r, cam)
			botBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0, Y: -0.45, Z: 0})
			topBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0, Y: 0.45, Z: 0})
			rightBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0.9, Y: 0.45, Z: 0})
			if botBind.R <= botBind.G+60 || botBind.R <= botBind.B+60 {
				t.Errorf("bind pose bottom = %v, want strongly red", botBind)
			}
			if topBind.B <= topBind.R+60 || topBind.B <= topBind.G+40 {
				t.Errorf("bind pose top = %v, want strongly blue", topBind)
			}
			if rightBind.B > 60 {
				t.Errorf("bind pose right sky = %v, want dark background", rightBind)
			}

			// Pose Joint1 right by +0.9: blue top quad moves right and keeps its blue vertex color; red bottom stays put.
			j1 := built.Objects["char"].FindByName("Joint1")
			if j1 == nil {
				t.Fatal("Joint1 not found")
			}
			loc := j1.Local
			loc.Pos = math3d.Vec3{X: 0.9}
			j1.SetLocal(loc)

			posedImg := renderFrame(t, sr, r, cam)
			botPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0, Y: -0.45, Z: 0})
			oldTopPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0, Y: 0.45, Z: 0})
			newTopPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0.9, Y: 0.45, Z: 0})
			if botPosed.R <= botPosed.G+60 || botPosed.R <= botPosed.B+60 {
				t.Errorf("posed bottom = %v, want strongly red", botPosed)
			}
			if oldTopPosed.B > 60 {
				t.Errorf("posed old top spot = %v, want cleared dark background", oldTopPosed)
			}
			if newTopPosed.B <= newTopPosed.R+60 || newTopPosed.B <= newTopPosed.G+40 {
				t.Errorf("posed new top spot = %v, want strongly blue", newTopPosed)
			}

			// In lit mode, verify the directional shadow on the floor followed the posed top quad to +X.
			if shading == scenemodel.ShadingLit {
				shadowSpot := math3d.Vec3{X: 0.9, Y: -0.95, Z: -1.0}
				floorBind := sampleWorld(bindImg, cam, shadowSpot)
				floorPosed := sampleWorld(posedImg, cam, shadowSpot)
				if int(floorBind.R)-int(floorPosed.R) < 35 {
					t.Errorf("shadow did not follow posed colored skinned mesh at %v: bind=%v posed=%v", shadowSpot, floorBind, floorPosed)
				}
			}
		})
	}

	// 2. Full vs NoGPUCompute parity on posed skinned colored GLB.
	t.Run("full_vs_no_gpu_compute", func(t *testing.T) {
		var shots [2]*image.RGBA
		for pi, extra := range [][]nsgotest.Option{nil, {nsgotest.NoGPUCompute()}} {
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			j1 := built.Objects["char"].FindByName("Joint1")
			j1.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 0.9}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
			cam, _ := built.ActiveCamera(float32(w) / float32(h))
			var r *scenemodel.Renderer
			var initErr error
			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, extra...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "skinned-vc-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						r, initErr = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
							Label:       "skinned-vc-prof",
							DepthFormat: gpu.FormatDepth24Plus,
							Retained:    true,
						})
					},
					OnFrame: func(frame *gpu.Frame) {
						if r == nil {
							return
						}
						fw, fh := frame.Size()
						r.SetViewport(float32(fw), float32(fh))
						if _, err := r.PrepareScene(cam); err != nil {
							t.Errorf("PrepareScene: %v", err)
							return
						}
						r.RecordScene(frame, gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: r.ClearColor(core.RGB(0x141820)),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1,
							},
						})
						frame.Submit()
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)
			if initErr != nil {
				t.Fatalf("NewRenderer: %v", initErr)
			}
			shot, err := app.GPUReadPixels("id:skinned-vc-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			shots[pi] = shot
			newTop := sampleWorld(shot, cam, math3d.Vec3{X: 0.9, Y: 0.45, Z: 0})
			if newTop.B <= newTop.R+60 || newTop.B <= newTop.G+40 {
				t.Errorf("profile %d posed top = %v, want strongly blue", pi, newTop)
			}
		}
		_, diff := gametest.DiffImageTolerant(shots[0], shots[1], 1)
		if diff > 0 {
			t.Errorf("full vs NoGPUCompute posed skinned vertex color differed at %d pixels", diff)
		}
	})

	// 3. Alpha MASK, alpha BLEND, flat-shaded, material override, and SSR on skinned colored GLBs.
	t.Run("mask_blend_flat_override_ssr", func(t *testing.T) {
		renderSimple := func(model, matOverride, skyColor string, ssr bool, poseJoint string, shift math3d.Vec3) (*image.RGBA, *scene3d.Camera) {
			matLine := ""
			if matOverride != "" {
				matLine = "\n        material: " + matOverride
			}
			ssrBlock := ""
			if ssr {
				ssrBlock = "\n  ssr:\n    maxSteps: 8\n    roughnessCutoff: 0.6"
			}
			y := fmt.Sprintf(`version: %d
name: SkinnedVCSub
environment:
  sky:
    kind: color
    color: %q
  ambientColor: "#ffffff"
  ambientIntensity: 0.8%s
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3.4
        camera:
          current: true
      - id: sun
        light:
          kind: directional
          intensity: 2.0
      - id: char
        model: %s%s
`, sceneformat.CurrentVersion, skyColor, ssrBlock, model, matLine)
			d, err := sceneformat.Parse([]byte(y))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(d, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build(%s): %v", model, err)
			}
			if poseJoint != "" {
				jn := built.Objects["char"].FindByName(poseJoint)
				if jn == nil {
					t.Fatalf("joint %q not found", poseJoint)
				}
				jn.SetLocal(math3d.Transform{Pos: shift, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
			}
			cam, _ := built.ActiveCamera(1)
			sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "sub", DepthFormat: gpu.FormatDepth24Plus})
			if err != nil {
				t.Fatalf("NewRenderer(%s): %v", model, err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(96, 96)
			return renderFrame(t, sr, r, cam), cam
		}

		// MASK: bottom quad (alpha 0.95) kept green and moves with Joint0; top quad (alpha 0.05) discarded to blue sky.
		maskImg, maskCam := renderSimple("models/mask.glb", "", "#0000ff", false, "Joint0", math3d.Vec3{X: 0.7})
		kept := sampleWorld(maskImg, maskCam, math3d.Vec3{X: 0.7, Y: -0.45, Z: 0})
		cut := sampleWorld(maskImg, maskCam, math3d.Vec3{X: 0.7, Y: 0.45, Z: 0})
		if kept.G <= kept.B+60 {
			t.Errorf("skinned MASK kept bottom = %v, want green", kept)
		}
		if cut.B <= cut.R+120 {
			t.Errorf("skinned MASK discarded top = %v, want blue sky", cut)
		}

		// BLEND: red (alpha 0.5) blended over blue sky at posed Joint1 position.
		blendImg, blendCam := renderSimple("models/blend.glb", "", "#0000ff", false, "Joint1", math3d.Vec3{X: 0.7})
		mid := sampleWorld(blendImg, blendCam, math3d.Vec3{X: 0.7, Y: 0.45, Z: 0})
		if mid.R < 60 || mid.B < 60 || mid.G > 40 {
			t.Errorf("skinned BLEND posed top = %v, want red blended over blue", mid)
		}

		// Flat-shaded (no normals): per-corner colors and skinning follow Joint1.
		flatImg, flatCam := renderSimple("models/flat.glb", "", "#10141c", false, "Joint1", math3d.Vec3{X: 0.8})
		flatTop := sampleWorld(flatImg, flatCam, math3d.Vec3{X: 0.8, Y: 0.45, Z: 0})
		if flatTop.B <= flatTop.R+60 || flatTop.B <= flatTop.G+40 {
			t.Errorf("skinned flat-shaded posed top = %v, want blue", flatTop)
		}

		// Material override: yellow (#ffff00) turns cyan top quad green while keeping red bottom quad red.
		ovImg, ovCam := renderSimple("models/cyan_red.glb", "materials/yellow.material.yaml", "#10141c", false, "Joint1", math3d.Vec3{X: 0.8})
		ovBot := sampleWorld(ovImg, ovCam, math3d.Vec3{X: 0, Y: -0.45, Z: 0})
		ovTop := sampleWorld(ovImg, ovCam, math3d.Vec3{X: 0.8, Y: 0.45, Z: 0})
		if ovBot.R <= ovBot.G+50 || ovBot.B > 40 {
			t.Errorf("skinned material override bottom = %v, want red", ovBot)
		}
		if ovTop.G <= ovTop.R+50 || ovTop.B > 40 {
			t.Errorf("skinned material override posed top = %v, want green (cyan * yellow)", ovTop)
		}

		// SSR enabled: both sm.colored and sm.gpu stay synced across pose.
		ssrImg, ssrCam := renderSimple("models/char.glb", "", "#10141c", true, "Joint1", math3d.Vec3{X: 0.8})
		ssrTop := sampleWorld(ssrImg, ssrCam, math3d.Vec3{X: 0.8, Y: 0.45, Z: 0})
		if ssrTop.B <= ssrTop.R+60 || ssrTop.B <= ssrTop.G+40 {
			t.Errorf("skinned SSR posed top = %v, want blue", ssrTop)
		}
	})

	// 4. Async Uploader + Renderer.Add on a skinned colored GLB, then pose after upload completes.
	t.Run("dynamic_add_uploader", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()
		uploader := render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 64 * 1024})
		t.Cleanup(func() { _ = uploader.Close() })

		world := scene3d.NewScene()
		emptyBuilt, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}, world.Root(), assets)
		if err != nil {
			t.Fatal(err)
		}
		r, err := scenemodel.NewRenderer(nil, dev, emptyBuilt, scenemodel.RendererOptions{Label: "dyn-skinned-vc", Uploader: uploader})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(96, 96)
		if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
			t.Fatal(err)
		}

		spawned, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "char", Model: "models/char.glb"}, world.Root(), assets)
		if err != nil {
			t.Fatalf("BuildObject: %v", err)
		}
		h, err := r.Add(spawned)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for !h.Ready() && time.Now().Before(deadline) {
			uploader.Step()
			if h.Err() != nil {
				t.Fatalf("async upload failed: %v", h.Err())
			}
			time.Sleep(time.Millisecond)
		}
		if !h.Ready() {
			t.Fatalf("handle did not become ready (err=%v)", h.Err())
		}

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3.4}, math3d.DegToRad(50), 1, 0.1, 20)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

		// Pose before first draw to confirm async mesh upload + initial pose sync both work.
		j1 := spawned.Objects["char"].FindByName("Joint1")
		j1.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 0.8}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})

		img := renderFrame(t, sr, r, cam)
		bot := sampleWorld(img, cam, math3d.Vec3{X: 0, Y: -0.45, Z: 0})
		top := sampleWorld(img, cam, math3d.Vec3{X: 0.8, Y: 0.45, Z: 0})
		if bot.R <= bot.G+80 || bot.R <= bot.B+80 {
			t.Errorf("dynamic skinned bottom = %v, want red", bot)
		}
		if top.B <= top.R+80 || top.B <= top.G+60 {
			t.Errorf("dynamic skinned posed top = %v, want blue", top)
		}
	})
}

// TestEnvelopeSkinnedVertexColorsBindPoseAndPosed verifies issue #3600 acceptance #2: envelope-skinned scene objects (ObjectDoc.Skin) with VertexColors render their vertex colors in bind pose and after posing their joint objects, including shadows and negative-scale winding flips.
func TestEnvelopeSkinnedVertexColorsBindPoseAndPosed(t *testing.T) {
	const (
		w = 160
		h = 128
	)
	sampleWorld := func(img *image.RGBA, cam *scene3d.Camera, p math3d.Vec3) color.RGBA {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		x := int((clip.X/clip.W + 1) / 2 * float32(img.Bounds().Dx()))
		y := int((1 - clip.Y/clip.W) / 2 * float32(img.Bounds().Dy()))
		return img.RGBAAt(x, y)
	}
	renderFrame := func(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera) *image.RGBA {
		t.Helper()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: r.ClearColor(core.RGB(0x141820)),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1,
			},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		cp := image.NewRGBA(src.Bounds())
		copy(cp.Pix, src.Pix)
		return cp
	}

	for _, tc := range []struct {
		name   string
		scaleX float32
	}{
		{"normal_scale", 0.22},
		{"mirrored_scale", -0.22},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sceneYAML := fmt.Sprintf(`version: %d
name: EnvelopeSkinVC
environment:
  sky:
    kind: color
    color: "#141820"
  ambientColor: "#ffffff"
  ambientIntensity: 0.45
layers:
  - name: main
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: cam
        "y": 0.9
        posZ: 3.4
        rotX: -0.05
        camera:
          current: true
      - id: sun
        rotX: -0.95
        rotY: 0.15
        light:
          kind: directional
          intensity: 2.4
          shadows: true
      - id: base
        "y": 0.35
      - id: tip
        "y": 1.35
      - id: limb
        "y": 0.85
        scaleX: %g
        scaleY: 0.55
        scaleZ: 0.22
        mesh: capsule
        skin:
          joints: [base, tip]
          radius: 0.4
          subdivisions: 16
`, sceneformat.CurrentVersion, tc.scaleX)
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(built.Skins) != 1 || built.Skins[0].Drawable == nil || len(built.Skins[0].Drawable.Parts) != 1 {
				t.Fatalf("unexpected envelope skin build: skins=%d", len(built.Skins))
			}
			part := &built.Skins[0].Drawable.Parts[0]
			part.VertexColors = make([]math3d.Vec4, len(part.Mesh.Positions))
			for i, p := range part.Mesh.Positions {
				if p.Y < 0.85 {
					part.VertexColors[i] = math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1} // red lower half
				} else {
					part.VertexColors[i] = math3d.Vec4{X: 0.05, Y: 1, Z: 0.05, W: 1} // green upper half
				}
			}

			cam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok {
				t.Fatal("ActiveCamera returned false")
			}
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
				Label:       "env-vc-" + tc.name,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(w, h)

			// Bind pose: lower half red, upper half green, right side sky.
			bindImg := renderFrame(t, sr, r, cam)
			botBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0, Y: 0.45, Z: 0})
			topBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0, Y: 1.25, Z: 0})
			rightBind := sampleWorld(bindImg, cam, math3d.Vec3{X: 0.75, Y: 1.25, Z: 0})
			if botBind.R <= botBind.G+50 || botBind.R <= botBind.B+50 {
				t.Errorf("bind pose lower limb = %v, want strongly red", botBind)
			}
			if topBind.G <= topBind.R+50 || topBind.G <= topBind.B+50 {
				t.Errorf("bind pose upper limb = %v, want strongly green", topBind)
			}
			if rightBind.G > 60 {
				t.Errorf("bind pose right sky = %v, want dark background", rightBind)
			}

			// Pose tip joint to +X: upper green region moves right and retains green vertex color; lower red base stays red.
			tipNode := built.Objects["tip"]
			tipNode.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 0.75, Y: 1.35}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})

			posedImg := renderFrame(t, sr, r, cam)
			botPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0, Y: 0.40, Z: 0})
			oldTopPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0, Y: 1.30, Z: 0})
			newTopPosed := sampleWorld(posedImg, cam, math3d.Vec3{X: 0.75, Y: 1.30, Z: 0})
			if botPosed.R <= botPosed.G+50 || botPosed.R <= botPosed.B+50 {
				t.Errorf("posed lower limb = %v, want strongly red", botPosed)
			}
			if oldTopPosed.G > 60 {
				t.Errorf("posed old upper spot = %v, want dark background", oldTopPosed)
			}
			if newTopPosed.G <= newTopPosed.R+50 || newTopPosed.G <= newTopPosed.B+50 {
				t.Errorf("posed new upper spot = %v, want strongly green", newTopPosed)
			}

			// Unlit shading also renders the posed vertex colors.
			if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
				t.Fatalf("SetShading(Unlit): %v", err)
			}
			unlitImg := renderFrame(t, sr, r, cam)
			uBot := sampleWorld(unlitImg, cam, math3d.Vec3{X: 0, Y: 0.40, Z: 0})
			uTop := sampleWorld(unlitImg, cam, math3d.Vec3{X: 0.75, Y: 1.30, Z: 0})
			if uBot.R <= uBot.G+80 || uBot.R <= uBot.B+80 {
				t.Errorf("unlit posed lower limb = %v, want strongly red", uBot)
			}
			if uTop.G <= uTop.R+80 || uTop.G <= uTop.B+80 {
				t.Errorf("unlit posed upper limb = %v, want strongly green", uTop)
			}
		})
	}
}
