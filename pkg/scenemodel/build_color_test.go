package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// colorQuad is the four vertices of the glTF fixtures in colorGLTF, each with its own COLOR_0 so a test can tell from a built vertex's position which color it must carry.
var colorQuad = []struct {
	pos   math3d.Vec3
	color math3d.Vec4
}{
	{math3d.Vec3{X: -1, Z: 1}, math3d.Vec4{X: 1, W: 1}},
	{math3d.Vec3{X: 1, Z: 1}, math3d.Vec4{Y: 1, W: 0.5}},
	{math3d.Vec3{X: 1, Z: -1}, math3d.Vec4{Z: 1, W: 1}},
	{math3d.Vec3{X: -1, Z: -1}, math3d.Vec4{X: 1, Y: 1, W: 0.25}},
}

// colorAccessor selects how colorGLTF stores COLOR_0.
type colorAccessor int

const (
	colorNone colorAccessor = iota
	colorVec4Float
	colorVec3Float
	colorVec4UnsignedByte
)

// colorGLTF returns a glTF document drawing colorQuad with mode (4 triangles, 5 strip), with normals when normals is set, with indices when indices is not empty, and with COLOR_0 stored as colors says.
func colorGLTF(t *testing.T, mode int, normals bool, indices []uint16, colors colorAccessor) []byte {
	t.Helper()
	var bin bytes.Buffer
	var views []map[string]any
	var accessors []map[string]any
	attrs := map[string]any{}
	add := func(write func(), count int, typ string, componentType int, normalized bool) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		off := bin.Len()
		write()
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": bin.Len() - off})
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": componentType, "count": count, "type": typ}
		if normalized {
			acc["normalized"] = true
		}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	floats := func(vals ...float32) func() {
		return func() {
			for _, v := range vals {
				_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
			}
		}
	}
	var pos, nrm, vec4, vec3 []float32
	var bytes4 []byte
	for _, v := range colorQuad {
		pos = append(pos, v.pos.X, v.pos.Y, v.pos.Z)
		nrm = append(nrm, 0, 1, 0)
		vec4 = append(vec4, v.color.X, v.color.Y, v.color.Z, v.color.W)
		vec3 = append(vec3, v.color.X, v.color.Y, v.color.Z)
		for _, c := range []float32{v.color.X, v.color.Y, v.color.Z, v.color.W} {
			bytes4 = append(bytes4, byte(c*255+0.5))
		}
	}
	attrs["POSITION"] = add(floats(pos...), 4, "VEC3", 5126, false)
	accessors[len(accessors)-1]["min"] = []float32{-1, 0, -1}
	accessors[len(accessors)-1]["max"] = []float32{1, 0, 1}
	if normals {
		attrs["NORMAL"] = add(floats(nrm...), 4, "VEC3", 5126, false)
	}
	switch colors {
	case colorVec4Float:
		attrs["COLOR_0"] = add(floats(vec4...), 4, "VEC4", 5126, false)
	case colorVec3Float:
		attrs["COLOR_0"] = add(floats(vec3...), 4, "VEC3", 5126, false)
	case colorVec4UnsignedByte:
		attrs["COLOR_0"] = add(func() { bin.Write(bytes4) }, 4, "VEC4", 5121, true)
	}
	prim := map[string]any{"attributes": attrs, "mode": mode}
	if len(indices) > 0 {
		prim["indices"] = add(func() { _ = binary.Write(&bin, binary.LittleEndian, indices) }, len(indices), "SCALAR", 5123, false)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []map[string]any{{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"meshes":      []map[string]any{{"primitives": []map[string]any{prim}}},
		"nodes":       []map[string]any{{"mesh": 0}},
		"scenes":      []map[string]any{{"nodes": []int{0}}},
		"scene":       0,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// colorPart builds a scene placing model with opts and returns its only part.
func colorPart(t *testing.T, model []byte, files fstest.MapFS, sceneYAML string, opts scenemodel.BuildOptions) scenemodel.Part {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"models/quad.gltf": {Data: model}}
	for k, v := range files {
		fsys[k] = v
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), opts)
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	var parts []scenemodel.Part
	for _, d := range built.Drawables {
		parts = append(parts, d.Parts...)
	}
	if len(parts) != 1 {
		t.Fatalf("built %d parts, want 1", len(parts))
	}
	return parts[0]
}

const colorSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: quad
        model: models/quad.gltf
`

// checkCornerColors reports a part whose VertexColors are not one per mesh vertex, each the COLOR_0 of the glTF vertex at that position (with alpha 1 when opaque, as a VEC3 COLOR_0 reads).
func checkCornerColors(t *testing.T, p scenemodel.Part, tol float32, opaque bool) {
	t.Helper()
	if len(p.VertexColors) != len(p.Mesh.Positions) {
		t.Fatalf("%d vertex colors for %d positions", len(p.VertexColors), len(p.Mesh.Positions))
	}
	for i, pos := range p.Mesh.Positions {
		found := false
		for _, v := range colorQuad {
			if v.pos.ApproxEqual(pos, 1e-6) {
				found = true
				want := v.color
				if opaque {
					want.W = 1
				}
				if !p.VertexColors[i].ApproxEqual(want, tol) {
					t.Errorf("vertex %d at %v has color %v, want %v", i, pos, p.VertexColors[i], want)
				}
			}
		}
		if !found {
			t.Fatalf("vertex %d at %v is not a fixture vertex", i, pos)
		}
	}
}

func TestBuildKeepsCOLOR0AlignedWithMesh(t *testing.T) {
	cases := []struct {
		name    string
		mode    int
		normals bool
		indices []uint16
		colors  colorAccessor
		tol     float32
		corners int
	}{
		{"indexed list with normals, VEC4 float", 4, true, []uint16{0, 1, 2, 0, 2, 3}, colorVec4Float, 1e-6, 4},
		{"indexed list without normals, VEC4 float", 4, false, []uint16{0, 1, 2, 0, 2, 3}, colorVec4Float, 1e-6, 6},
		{"strip with normals, VEC3 float", 5, true, nil, colorVec3Float, 1e-6, 4},
		{"strip without normals, VEC4 unsigned byte", 5, false, nil, colorVec4UnsignedByte, 1.0 / 255, 6},
		{"indexed strip without normals, VEC4 float", 5, false, []uint16{3, 0, 2, 1}, colorVec4Float, 1e-6, 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := colorPart(t, colorGLTF(t, tc.mode, tc.normals, tc.indices, tc.colors), nil, colorSceneYAML, scenemodel.BuildOptions{})
			if len(p.Mesh.Positions) != tc.corners {
				t.Fatalf("mesh has %d vertices, want %d", len(p.Mesh.Positions), tc.corners)
			}
			checkCornerColors(t, p, tc.tol, tc.colors == colorVec3Float)
		})
	}
}

func TestBuildWithoutCOLOR0LeavesVertexColorsNil(t *testing.T) {
	p := colorPart(t, colorGLTF(t, 4, true, []uint16{0, 1, 2, 0, 2, 3}, colorNone), nil, colorSceneYAML, scenemodel.BuildOptions{})
	if p.VertexColors != nil {
		t.Fatalf("VertexColors = %v, want nil", p.VertexColors)
	}
}

func TestBuildCopiesCOLOR0PerCornerForLightmapSidecar(t *testing.T) {
	indices := []uint16{0, 1, 2, 0, 2, 3}
	cornerUV2 := make([]math3d.Vec2, len(indices))
	for i := range cornerUV2 {
		cornerUV2[i] = math3d.Vec2{X: float32(i) / 8, Y: 0.5}
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(cornerUV2)
	if err != nil {
		t.Fatal(err)
	}
	rgbm, err := render3d.EncodeRGBMImage([]math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 1, Y: 1, Z: 1}}, 2, 2, 8)
	if err != nil {
		t.Fatal(err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbm); err != nil {
		t.Fatal(err)
	}
	sceneYAML := colorSceneYAML + `        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/quad.lightmap_0.png", Width: 2, Height: 2, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "quad",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/quad.uv2.bin", VertexCount: len(cornerUV2), PerCorner: true},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"scenes/quad.lightmaps.yaml": {Data: sidecar},
		"scenes/quad.lightmap_0.png": {Data: lmPNG.Bytes()},
		"scenes/quad.uv2.bin":        {Data: uv2Bin},
	}
	p := colorPart(t, colorGLTF(t, 4, true, indices, colorVec4Float), files, sceneYAML, scenemodel.BuildOptions{ScenePath: "scenes/quad.scene.yaml"})
	if p.Lightmap == nil || !p.Lightmap.FromSidecar || len(p.Mesh.Positions) != len(indices) {
		t.Fatalf("part was not expanded per corner by the sidecar: lightmap %+v, %d vertices", p.Lightmap, len(p.Mesh.Positions))
	}
	checkCornerColors(t, p, 1e-6, false)
}
