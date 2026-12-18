package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// customQuadGLTF is a glTF quad with two application-specific attributes: _MASK, a FLOAT SCALAR, and _TINT, a normalized UNSIGNED_BYTE VEC3 padded to a 4-byte stride.
func customQuadGLTF(mask [4]float32, tint [4][3]byte) string {
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	corners := [4][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	for _, c := range corners {
		put(c[0], 0, c[1])
	}
	for range corners {
		put(0, 1, 0)
	}
	put(mask[:]...)
	for _, c := range tint {
		bin.Write([]byte{c[0], c[1], c[2], 0})
	}
	for _, i := range []uint16{0, 2, 1, 0, 3, 2} {
		_ = binary.Write(&bin, binary.LittleEndian, i)
	}
	buf := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"name":"Quad","mesh":0}],
"meshes":[{"name":"Quad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"_MASK":2,"_TINT":3},"indices":4}]}],
"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"VEC3","min":[-1,0,-1],"max":[1,0,1]},{"bufferView":1,"componentType":5126,"count":4,"type":"VEC3"},{"bufferView":2,"componentType":5126,"count":4,"type":"SCALAR"},{"bufferView":3,"componentType":5121,"normalized":true,"count":4,"type":"VEC3"},{"bufferView":4,"componentType":5123,"count":6,"type":"SCALAR"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":48},{"buffer":0,"byteOffset":48,"byteLength":48},{"buffer":0,"byteOffset":96,"byteLength":16},{"buffer":0,"byteOffset":112,"byteLength":16,"byteStride":4},{"buffer":0,"byteOffset":128,"byteLength":12}],
"buffers":[{"byteLength":140,"uri":%q}]}`, buf)
}

// TestExportGLBRoundTripsCustomAttributes builds a glTF model with a _MASK FLOAT SCALAR and a normalized UNSIGNED_BYTE _TINT attribute, exports it and reloads the GLB: both come back under the same names with identical values and component types, shared by two placements, with _TINT's elements padded to the 4-byte stride glTF requires (#4030).
func TestExportGLBRoundTripsCustomAttributes(t *testing.T) {
	mask := [4]float32{0.125, 0.5, -2.75, 1.0 / 3}
	tint := [4][3]byte{{0, 128, 255}, {10, 20, 30}, {255, 0, 7}, {1, 2, 3}}
	src := customQuadGLTF(mask, tint)
	fsys := fstest.MapFS{"models/quad.gltf": {Data: []byte(src)}}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: a
        model: models/quad.gltf
      - id: b
        x: 3
        model: models/quad.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	custom := built.Drawables[0].Parts[0].Mesh.Custom
	if got := custom["_MASK"]; got.Format != render3d.VertexAttributeFloat || got.Components != 1 || !slices.Equal(got.Data, mask[:]) {
		t.Fatalf("built _MASK = %+v, want float scalar %v", got, mask)
	}
	if got := custom["_TINT"]; got.Format != render3d.VertexAttributeUnorm8 || got.Components != 3 {
		t.Fatalf("built _TINT = %+v, want unorm8 VEC3", got)
	}

	source, err := gltf.Load([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := source.Meshes[0].Primitives[0].Custom

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Fatal("ExportGLB is not deterministic")
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("skipped %+v, want nothing", report.Skipped)
	}
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 1 {
		t.Fatalf("meshes = %d, want the two placements to share one", len(loaded.Meshes))
	}
	got := loaded.Meshes[0].Primitives[0].Custom
	for _, name := range []string{"_MASK", "_TINT"} {
		g, w := got[name], want[name]
		if g.ComponentType != w.ComponentType || g.Normalized != w.Normalized || g.Components != w.Components || !slices.Equal(g.Data, w.Data) {
			t.Fatalf("exported %s = %+v, want %+v", name, g, w)
		}
	}

	js := parseExportedGLBJSON(t, data)
	attrs := js["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	acc := js["accessors"].([]any)[int(attrs["_TINT"].(float64))].(map[string]any)
	view := js["bufferViews"].([]any)[int(acc["bufferView"].(float64))].(map[string]any)
	if view["byteStride"] != float64(4) || acc["normalized"] != true {
		t.Fatalf("_TINT accessor %v in buffer view %v, want normalized with byteStride 4", acc, view)
	}
}

// TestExportGLBWritesCodeBuiltCustomAttributes exports render3d meshes given custom attributes in code: two instances sharing a MeshID with their own values each get their own accessor, a generated LOD level without the attribute is reported, and a name without a leading underscore, which glTF reserves, is refused (#4030).
func TestExportGLBWritesCodeBuiltCustomAttributes(t *testing.T) {
	tri := func(wind ...float32) render3d.Mesh {
		m := render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Indices: []uint32{0, 1, 2}}
		if wind != nil {
			m.Custom = map[string]render3d.VertexAttribute{"_WIND": {Format: render3d.VertexAttributeUnorm16, Components: 2, Data: wind}}
		}
		return m
	}
	u16 := func(vs ...uint16) []float32 {
		out := make([]float32, len(vs))
		for i, v := range vs {
			out[i] = float32(v) / 65535.0
		}
		return out
	}
	winds := [][]float32{u16(0, 65535, 1000, 2000, 30000, 40000), u16(7, 8, 9, 10, 11, 12)}
	built := &scenemodel.Built{}
	for i, w := range winds {
		name := fmt.Sprintf("tree%d", i)
		built.Drawables = append(built.Drawables, &scenemodel.Drawable{
			Node:   scene3d.NewNode(name),
			Object: name,
			Parts:  []scenemodel.Part{{Mesh: tri(w...), MeshID: 7, Material: scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1}}},
		})
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	validateGLBSpec(t, data)
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want one per instance values", len(loaded.Meshes))
	}
	for _, n := range loaded.Nodes {
		i := slices.Index([]string{"tree0", "tree1"}, n.Name)
		if i < 0 || n.Mesh < 0 {
			t.Fatalf("unexpected node %q drawing mesh %d", n.Name, n.Mesh)
		}
		got := loaded.Meshes[n.Mesh].Primitives[0].Custom["_WIND"]
		if got.ComponentType != gltf.ComponentUnsignedShort || !got.Normalized || got.Components != 2 || !slices.Equal(got.Data, winds[i]) {
			t.Fatalf("node %q _WIND = %+v, want normalized unsigned short VEC2 %v", n.Name, got, winds[i])
		}
	}

	lod := &scenemodel.Built{Drawables: []*scenemodel.Drawable{{
		Node:   scene3d.NewNode("tree"),
		Object: "tree",
		Parts: []scenemodel.Part{{Mesh: tri(winds[0]...), MeshID: 1, LODs: []scenemodel.PartLOD{
			{Mesh: tri(winds[0]...), MeshID: 1, MinScreenRatio: 0.5},
			{Mesh: tri(), MeshID: 2},
		}}},
	}}}
	var report scenemodel.ExportReport
	exportBytes(t, lod, scenemodel.ExportOptions{LODs: true, Report: &report})
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool {
		return s.Kind == "custom_attribute" && s.Target == "tree"
	}) {
		t.Fatalf("skipped %+v, want the LOD level without _WIND reported", report.Skipped)
	}

	bad := tri()
	bad.Custom = map[string]render3d.VertexAttribute{"WIND": {Components: 1, Data: []float32{0, 0, 0}}}
	built.Drawables[0].Parts[0].Mesh = bad
	if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("ExportGLB with attribute WIND = %v, want render3d.ErrInvalidMesh", err)
	}
}
