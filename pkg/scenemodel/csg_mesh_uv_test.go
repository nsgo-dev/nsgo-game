package scenemodel_test

import (
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// csgMeshUVScene draws models/box.gltf as a root csg.mesh object.
const csgMeshUVScene = `version: 4
layers:
  - name: level
    objects:
      - id: body
        csg: {shape: mesh, mesh: models/box.gltf}
`

// unitBoxGLTF encodes the unit box without colors, with its UVs when uvs is set, and, when half is set, a second primitive repeating the box without TEXCOORD_0.
func unitBoxGLTF(t *testing.T, uvs, half bool) []byte {
	t.Helper()
	spec := vcBoxSpec(t, vcRedToBlue)
	spec.colors = nil
	if !uvs {
		spec.uvs = nil
	}
	data := buildVCGLTF(t, spec)
	if !half {
		return data
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	mesh := doc["meshes"].([]any)[0].(map[string]any)
	prim := mesh["primitives"].([]any)[0].(map[string]any)
	attrs := map[string]any{}
	for k, v := range prim["attributes"].(map[string]any) {
		if k != "TEXCOORD_0" {
			attrs[k] = v
		}
	}
	bare := map[string]any{}
	for k, v := range prim {
		bare[k] = v
	}
	bare["attributes"] = attrs
	mesh["primitives"] = append(mesh["primitives"].([]any), bare)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// boxProjected reports whether uv is p projected onto the axis plane n is closest to, the projection csg.FromMesh gives a mesh without UVs.
func boxProjected(p, n math3d.Vec3, uv math3d.Vec2) bool {
	ax, ay, az := abs32(n.X), abs32(n.Y), abs32(n.Z)
	want := math3d.Vec2{X: p.X, Y: p.Y}
	switch {
	case ay >= ax && ay >= az:
		want = math3d.Vec2{X: p.X, Y: p.Z}
	case ax >= ay && ax >= az:
		want = math3d.Vec2{X: p.Z, Y: p.Y}
	}
	return abs32(uv.X-want.X) < 1e-5 && abs32(uv.Y-want.Y) < 1e-5
}

// TestCSGMeshUVs checks that a csg.mesh file without TEXCOORD_0 gets the box-projected UVs csg.FromMesh documents instead of UV (0, 0) on every vertex, and that a file with TEXCOORD_0 keeps its own (#3725).
func TestCSGMeshUVs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		uvs, half     bool
		wantProjected bool
	}{
		{"without TEXCOORD_0", false, false, true},
		{"without TEXCOORD_0 on two primitives", false, true, true},
		{"with TEXCOORD_0", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenemodel.ClearCSGCache()
			built := buildUVScene(t, csgMeshUVScene, fstest.MapFS{"models/box.gltf": {Data: unitBoxGLTF(t, tc.uvs, tc.half)}})
			if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
				t.Fatalf("got %d drawables, want one with one part", len(built.Drawables))
			}
			m := built.Drawables[0].Parts[0].Mesh
			if len(m.UVs) != len(m.Positions) || len(m.Indices) == 0 {
				t.Fatalf("%d UVs and %d indices for %d positions", len(m.UVs), len(m.Indices), len(m.Positions))
			}
			projected, own := 0, 0
			for k := 0; k+2 < len(m.Indices); k += 3 {
				a, b, c := m.Positions[m.Indices[k]], m.Positions[m.Indices[k+1]], m.Positions[m.Indices[k+2]]
				n := b.Sub(a).Cross(c.Sub(a))
				for _, idx := range m.Indices[k : k+3] {
					uv := m.UVs[idx]
					if boxProjected(m.Positions[idx], n, uv) {
						projected++
					}
					// The unit box's own UVs run from 0 to 1 across each face.
					if (uv.X == 0 || uv.X == 1) && (uv.Y == 0 || uv.Y == 1) {
						own++
					}
				}
			}
			total := len(m.Indices)
			if tc.wantProjected && projected != total {
				t.Fatalf("%d of %d triangle corners carry box-projected UVs, want all", projected, total)
			}
			if !tc.wantProjected && own != total {
				t.Fatalf("%d of %d triangle corners carry the file's UVs, want all", own, total)
			}
		})
	}
}

// csgMeshCornerUVs builds csgMeshUVScene with models/box.gltf holding gltf and returns the UV of every triangle corner of its mesh, in index order.
func csgMeshCornerUVs(t *testing.T, gltf []byte) []math3d.Vec2 {
	t.Helper()
	scenemodel.ClearCSGCache()
	built := buildUVScene(t, csgMeshUVScene, fstest.MapFS{"models/box.gltf": {Data: gltf}})
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("got %d drawables, want one with one part", len(built.Drawables))
	}
	m := built.Drawables[0].Parts[0].Mesh
	if len(m.UVs) != len(m.Positions) || len(m.Indices) == 0 {
		t.Fatalf("%d UVs and %d indices for %d positions", len(m.UVs), len(m.Indices), len(m.Positions))
	}
	uvs := make([]math3d.Vec2, len(m.Indices))
	for k, idx := range m.Indices {
		uvs[k] = m.UVs[idx]
	}
	return uvs
}

// TestCSGMeshPartialUVs checks that in a csg.mesh file where one primitive has TEXCOORD_0 and another does not, the first keeps its UVs and the second is box-projected exactly as in a file without TEXCOORD_0 (#3738).
func TestCSGMeshPartialUVs(t *testing.T) {
	mixed := csgMeshCornerUVs(t, unitBoxGLTF(t, true, true))
	bare := csgMeshCornerUVs(t, unitBoxGLTF(t, false, true))
	if len(mixed) != len(bare) {
		t.Fatalf("%d corners with TEXCOORD_0 on one primitive, %d without it", len(mixed), len(bare))
	}
	own, projected := 0, 0
	for k, uv := range mixed {
		switch {
		// The unit box's own UVs run from 0 to 1 across each face; its positions, and so its projected UVs, are at -0.5 and 0.5.
		case (uv.X == 0 || uv.X == 1) && (uv.Y == 0 || uv.Y == 1):
			own++
		case uv == bare[k]:
			projected++
		default:
			t.Fatalf("corner %d has UV %v, neither the file's nor the projected %v", k, uv, bare[k])
		}
	}
	if own != len(mixed)/2 || projected != len(mixed)/2 {
		t.Fatalf("%d corners keep the file's UVs and %d are projected, want %d of each", own, projected, len(mixed)/2)
	}
}

// TestCSGMeshWithoutUVsDrawsTexture draws a flat csg.mesh slab from a file without TEXCOORD_0 with the checker material and checks its top shows both checker colors instead of one texel's (#3725).
func TestCSGMeshWithoutUVsDrawsTexture(t *testing.T) {
	scenemodel.ClearCSGCache()
	fsys := uvAssetsFS(t, "")
	fsys["models/box.gltf"] = &fstest.MapFile{Data: unitBoxGLTF(t, false, false)}
	built := buildUVScene(t, `version: 4
layers:
  - name: level
    objects:
      - id: slab
        csg: {shape: mesh, mesh: models/box.gltf}
        material: materials/checker.material.yaml
        scaleX: 10
        scaleY: 0.1
        scaleZ: 10
`, fsys)
	cam := topDownCamera(0)
	img := renderUVScene(t, built, cam, scenemodel.ShadingLit)
	lo, hi := math.MaxInt, 0
	for _, u := range []float32{-4, -2, 2, 4} {
		for _, v := range []float32{-4, -2, 2, 4} {
			x, y := projectPoint(cam, math3d.Vec3{X: u, Y: 0.05, Z: v})
			c := img.RGBAAt(x, y)
			l := int(c.R) + int(c.G) + int(c.B)
			lo, hi = min(lo, l), max(hi, l)
		}
	}
	if hi-lo < 150 {
		t.Fatalf("the slab's top spans luminance %d..%d, want both checker colors", lo, hi)
	}
}
