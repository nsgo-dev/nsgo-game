package scenemodel

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// csgMeshKey builds a union of a csg.mesh operand at models/box.glb, holding glb, and a subtracted slot, and returns the hex CSG cache key of that subtree.
func csgMeshKey(t *testing.T, glb []byte) string {
	t.Helper()
	return csgMeshKeyOf(t, "models/box.glb", glb)
}

// csgMeshKeyOf is csgMeshKey for the model file name holding data.
func csgMeshKeyOf(t *testing.T, name string, data []byte) string {
	t.Helper()
	ClearCSGCache()
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: carved
        csg: {op: union}
        children:
          - id: body
            csg: {shape: mesh, mesh: ` + name + `}
          - id: slot
            csg: {shape: box, size: [0.3, 3, 3], op: subtract}
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(doc, scene3d.NewNode("root"), NewAssets(fstest.MapFS{name: {Data: data}})); err != nil {
		t.Fatal(err)
	}
	csgCache.mu.RLock()
	defer csgCache.mu.RUnlock()
	if len(csgCache.entries) != 1 {
		t.Fatalf("%d cache entries, want 1", len(csgCache.entries))
	}
	for key := range csgCache.entries {
		return hex.EncodeToString(key[:])
	}
	return ""
}

// TestCSGMeshKeyWithoutAttributesIsUnchanged pins the cache key of a CSG subtree whose csg.mesh operand has no NORMAL, TEXCOORD_0 or COLOR_0, as it was before colors (#3714), normals and UVs (#3719) were hashed, so the entries of such meshes keep their keys.
func TestCSGMeshKeyWithoutAttributesIsUnchanged(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	res := box.ToMesh()
	res.Mesh.Normals, res.Mesh.UVs = nil, nil
	glb, err := csg.EncodeGLB(res, csg.GLBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := csgMeshKey(t, glb), "c48d899c49f46734e28e300244926339961ef4567591e110c19f6cb2c4d20b24"; got != want {
		t.Fatalf("cache key = %s, want %s", got, want)
	}
}

// TestCSGMeshKeyRecordsUVs checks that the key of a csg.mesh operand with TEXCOORD_0 is the one it had before missing UVs were box-projected (#3725), and that all-zero UVs, which now draw differently from missing ones, get a key of their own.
func TestCSGMeshKeyRecordsUVs(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	encode := func(uvs []math3d.Vec2) []byte {
		res := box.ToMesh()
		res.Mesh.UVs = uvs
		glb, err := csg.EncodeGLB(res, csg.GLBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return glb
	}
	if got, want := csgMeshKey(t, encode(box.ToMesh().Mesh.UVs)), "2f51b80a54b030367bef98bc18ce0a7eab1c9f4269474a154fd35386bcb37f52"; got != want {
		t.Fatalf("key with TEXCOORD_0 = %s, want %s", got, want)
	}
	zero := csgMeshKey(t, encode(make([]math3d.Vec2, len(box.ToMesh().Mesh.Positions))))
	if missing := csgMeshKey(t, encode(nil)); zero == missing {
		t.Fatalf("all-zero UVs and missing UVs share key %s", zero)
	}
}

// twoBoxGLTF encodes m as a .gltf whose mesh has two primitives sharing m's positions and indices: the first with m's UVs as TEXCOORD_0, or without it when m has none, and the second with second, or without TEXCOORD_0 when second is nil.
func twoBoxGLTF(t *testing.T, m render3d.Mesh, second []math3d.Vec2) []byte {
	t.Helper()
	var buf []byte
	type view struct{ offset, length int }
	var views []view
	add := func(b []byte) int {
		views = append(views, view{len(buf), len(b)})
		buf = append(buf, b...)
		return len(views) - 1
	}
	var pos, idx []byte
	for _, p := range m.Positions {
		pos = binary.LittleEndian.AppendUint32(pos, math.Float32bits(p.X))
		pos = binary.LittleEndian.AppendUint32(pos, math.Float32bits(p.Y))
		pos = binary.LittleEndian.AppendUint32(pos, math.Float32bits(p.Z))
	}
	for _, i := range m.Indices {
		idx = binary.LittleEndian.AppendUint32(idx, i)
	}
	uvs := func(uv []math3d.Vec2) []byte {
		var b []byte
		for _, v := range uv {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v.X))
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v.Y))
		}
		return b
	}
	accessors := []map[string]any{
		{"bufferView": add(pos), "componentType": 5126, "count": len(m.Positions), "type": "VEC3"},
		{"bufferView": add(idx), "componentType": 5125, "count": len(m.Indices), "type": "SCALAR"},
	}
	prim := func(uv []math3d.Vec2) map[string]any {
		attrs := map[string]any{"POSITION": 0}
		if uv != nil {
			accessors = append(accessors, map[string]any{"bufferView": add(uvs(uv)), "componentType": 5126, "count": len(uv), "type": "VEC2"})
			attrs["TEXCOORD_0"] = len(accessors) - 1
		}
		return map[string]any{"attributes": attrs, "indices": 1, "mode": 4}
	}
	prims := []any{prim(m.UVs), prim(second)}
	bufferViews := make([]map[string]any, len(views))
	for i, v := range views {
		bufferViews[i] = map[string]any{"buffer": 0, "byteOffset": v.offset, "byteLength": v.length}
	}
	data, err := json.Marshal(map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"mesh": 0}},
		"meshes":      []any{map[string]any{"primitives": prims}},
		"accessors":   accessors,
		"bufferViews": bufferViews,
		"buffers":     []any{map[string]any{"byteLength": len(buf), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestCSGMeshKeyRecordsPartialUVs checks that a csg.mesh file with TEXCOORD_0 on only some primitives records which vertices have UVs in its key, so it gets a key of its own rather than that of a file whose other primitives have all-zero UVs, or of a file without UVs (#3738).
func TestCSGMeshKeyRecordsPartialUVs(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	m := box.ToMesh().Mesh
	m.Normals = nil
	bare := m
	bare.UVs = nil
	partial := csgMeshKeyOf(t, "models/box.gltf", twoBoxGLTF(t, m, nil))
	zero := csgMeshKeyOf(t, "models/box.gltf", twoBoxGLTF(t, m, make([]math3d.Vec2, len(m.Positions))))
	none := csgMeshKeyOf(t, "models/box.gltf", twoBoxGLTF(t, bare, nil))
	if partial == zero || partial == none {
		t.Fatalf("partial UVs key %s, zero UVs key %s, no UVs key %s, want the first apart from the others", partial, zero, none)
	}
}
