package scenemodel

import (
	"encoding/hex"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
)

// csgMeshKey builds a union of a csg.mesh operand at models/box.glb, holding glb, and a subtracted slot, and returns the hex CSG cache key of that subtree.
func csgMeshKey(t *testing.T, glb []byte) string {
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
            csg: {shape: mesh, mesh: models/box.glb}
          - id: slot
            csg: {shape: box, size: [0.3, 3, 3], op: subtract}
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(doc, scene3d.NewNode("root"), NewAssets(fstest.MapFS{"models/box.glb": {Data: glb}})); err != nil {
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
