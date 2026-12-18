package lightbake_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// testGLTF is one indexed triangle-list primitive and its material, written by gltfJSON as a .gltf with embedded buffers.
type testGLTF struct {
	positions, normals []math3d.Vec3
	uvs                []math3d.Vec2 // optional TEXCOORD_0
	colors             []math3d.Vec4 // optional COLOR_0 (VEC4 float, linear)
	indices            []uint16
	// material is the glTF material object; images lists PNG files that its textures (texture i uses image i) reference, all with sampler, or the default sampler when it is nil.
	material   map[string]any
	extensions []string
	images     [][]byte
	sampler    map[string]any
}

// gltfJSON encodes g.
func gltfJSON(t *testing.T, g testGLTF) []byte {
	t.Helper()
	var bin []byte
	var views, accessors []map[string]any
	add := func(data []byte, count int, typ string, ctype int, minMax bool, comps int) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": len(bin), "byteLength": len(data)})
		bin = append(bin, data...)
		a := map[string]any{"bufferView": len(views) - 1, "componentType": ctype, "count": count, "type": typ}
		if minMax {
			lo, hi := make([]float32, comps), make([]float32, comps)
			for c := range comps {
				lo[c], hi[c] = math.MaxFloat32, -math.MaxFloat32
			}
			for i := range count {
				for c := range comps {
					v := math.Float32frombits(binary.LittleEndian.Uint32(data[(i*comps+c)*4:]))
					lo[c], hi[c] = min(lo[c], v), max(hi[c], v)
				}
			}
			a["min"], a["max"] = lo, hi
		}
		accessors = append(accessors, a)
		return len(accessors) - 1
	}
	floats := func(vs ...float32) []byte {
		out := make([]byte, 0, len(vs)*4)
		for _, v := range vs {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
		return out
	}
	var pos, nrm, uv, col []float32
	for _, p := range g.positions {
		pos = append(pos, p.X, p.Y, p.Z)
	}
	for _, n := range g.normals {
		nrm = append(nrm, n.X, n.Y, n.Z)
	}
	for _, u := range g.uvs {
		uv = append(uv, u.X, u.Y)
	}
	for _, c := range g.colors {
		col = append(col, c.X, c.Y, c.Z, c.W)
	}
	const float, ushort = 5126, 5123
	attrs := map[string]any{
		"POSITION": add(floats(pos...), len(g.positions), "VEC3", float, true, 3),
		"NORMAL":   add(floats(nrm...), len(g.normals), "VEC3", float, false, 3),
	}
	if len(g.uvs) > 0 {
		attrs["TEXCOORD_0"] = add(floats(uv...), len(g.uvs), "VEC2", float, false, 2)
	}
	if len(g.colors) > 0 {
		attrs["COLOR_0"] = add(floats(col...), len(g.colors), "VEC4", float, false, 4)
	}
	var idx []byte
	for _, i := range g.indices {
		idx = binary.LittleEndian.AppendUint16(idx, i)
	}
	indices := add(idx, len(g.indices), "SCALAR", ushort, false, 0)
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"mesh": 0}},
		"meshes":      []any{map[string]any{"primitives": []any{map[string]any{"attributes": attrs, "indices": indices, "material": 0}}}},
		"materials":   []any{g.material},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]any{"byteLength": len(bin), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)}},
	}
	if len(g.extensions) > 0 {
		doc["extensionsUsed"] = g.extensions
	}
	if len(g.images) > 0 {
		var images, textures []any
		for i, png := range g.images {
			images = append(images, map[string]any{"uri": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
			tex := map[string]any{"source": i}
			if g.sampler != nil {
				tex["sampler"] = 0
			}
			textures = append(textures, tex)
		}
		doc["images"], doc["textures"] = images, textures
		if g.sampler != nil {
			doc["samplers"] = []any{g.sampler}
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// testQuad returns a w x h quad in the XY plane facing +Z, centered on the origin, with UVs (0, 0) at the top left.
func testQuad(w, h float32) testGLTF {
	x, y := w/2, h/2
	return testGLTF{
		positions: []math3d.Vec3{{X: -x, Y: y}, {X: x, Y: y}, {X: x, Y: -y}, {X: -x, Y: -y}},
		normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		uvs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		indices:   []uint16{0, 3, 2, 0, 2, 1},
	}
}

// testBox returns a unit cube centered on the origin with flat face normals, and with UVs, each face spanning [0, 1]^2 (on the +Z face U runs along +X and V along -Y), when withUVs is set.
func testBox(withUVs bool) testGLTF {
	var g testGLTF
	axes := []math3d.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}
	for _, n := range axes {
		// a and b span the face with a x b = n, so the corners below wind counter-clockwise seen from outside.
		b := math3d.Vec3{Y: 1}
		if n.Y != 0 {
			b = math3d.Vec3{Z: 1}
		}
		a := b.Cross(n)
		c := n.Scale(0.5)
		base := uint16(len(g.positions))
		for _, s := range [][2]float32{{-0.5, -0.5}, {0.5, -0.5}, {0.5, 0.5}, {-0.5, 0.5}} {
			g.positions = append(g.positions, c.Add(a.Scale(s[0])).Add(b.Scale(s[1])))
			g.normals = append(g.normals, n)
			if withUVs {
				g.uvs = append(g.uvs, math3d.Vec2{X: s[0] + 0.5, Y: 0.5 - s[1]})
			}
		}
		g.indices = append(g.indices, base, base+1, base+2, base, base+2, base+3)
	}
	return g
}
