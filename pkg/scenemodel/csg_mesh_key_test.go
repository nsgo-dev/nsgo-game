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
