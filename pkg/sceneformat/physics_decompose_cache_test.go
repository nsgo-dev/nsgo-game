package sceneformat

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestCachedCompoundFromMeshReusesDecomposition(t *testing.T) {
	// An L-shaped prop: two boxes sharing a corner, written as one non-indexed triangle list.
	box := func(mn, mx math3d.Vec3) []math3d.Vec3 {
		c := [8]math3d.Vec3{
			{X: mn.X, Y: mn.Y, Z: mn.Z}, {X: mx.X, Y: mn.Y, Z: mn.Z}, {X: mx.X, Y: mx.Y, Z: mn.Z}, {X: mn.X, Y: mx.Y, Z: mn.Z},
			{X: mn.X, Y: mn.Y, Z: mx.Z}, {X: mx.X, Y: mn.Y, Z: mx.Z}, {X: mx.X, Y: mx.Y, Z: mx.Z}, {X: mn.X, Y: mx.Y, Z: mx.Z},
		}
		var out []math3d.Vec3
		for _, k := range []int{4, 5, 6, 4, 6, 7, 1, 0, 3, 1, 3, 2, 5, 1, 2, 5, 2, 6, 0, 4, 7, 0, 7, 3, 7, 6, 2, 7, 2, 3, 0, 1, 5, 0, 5, 4} {
			out = append(out, c[k])
		}
		return out
	}
	verts := append(box(math3d.Vec3{}, math3d.Vec3{X: 2, Y: 0.5, Z: 1}), box(math3d.Vec3{Y: 0.5}, math3d.Vec3{X: 0.5, Y: 2, Z: 1})...)
	opts := physics3d.DecomposeOptions{MaxHulls: 8}

	first, err := cachedCompoundFromMesh(verts, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if first.Kind != physics3d.ShapeCompound || len(first.Children) < 2 {
		t.Fatalf("decomposed L = %+v, want a compound of at least 2 hulls", first)
	}
	key := decomposeCacheKey(verts, nil, opts)
	decomposedCompounds.mu.Lock()
	_, cached := decomposedCompounds.shapes[key]
	size := len(decomposedCompounds.shapes)
	decomposedCompounds.mu.Unlock()
	if !cached {
		t.Fatal("decomposition was not cached")
	}

	// Mutating a returned shape must not leak into later results.
	first.Children[0].Offset = physics3d.Vec3{X: 100}
	second, err := cachedCompoundFromMesh(verts, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if second.Children[0].Offset == first.Children[0].Offset {
		t.Fatal("cached compound shares its children with an earlier result")
	}
	want, err := physics3d.CompoundFromMesh(verts, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second, want) {
		t.Fatalf("cached compound = %+v, want %+v", second, want)
	}
	decomposedCompounds.mu.Lock()
	after := len(decomposedCompounds.shapes)
	decomposedCompounds.mu.Unlock()
	if after != size {
		t.Fatalf("cache grew from %d to %d entries on a repeated build", size, after)
	}

	// Different options are a different entry.
	if decomposeCacheKey(verts, nil, physics3d.DecomposeOptions{MaxHulls: 4}) == key {
		t.Fatal("cache key ignores options")
	}
}
