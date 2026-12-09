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

// TestCSGMeshKeyWithoutColorsIsUnchanged pins the cache key of a CSG subtree whose csg.mesh operand has no COLOR_0, as it was before colors were hashed (#3714), so existing cache entries keep their keys.
func TestCSGMeshKeyWithoutColorsIsUnchanged(t *testing.T) {
	ClearCSGCache()
	box, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	glb, err := csg.EncodeGLB(box.ToMesh(), csg.GLBOptions{})
	if err != nil {
		t.Fatal(err)
	}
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
		if got, want := hex.EncodeToString(key[:]), "c48d899c49f46734e28e300244926339961ef4567591e110c19f6cb2c4d20b24"; got != want {
			t.Fatalf("cache key = %s, want %s", got, want)
		}
	}
}
