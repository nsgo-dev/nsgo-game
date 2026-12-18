package navbake3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"slices"
	"testing"
)

func TestTriangleIndicesInBoundsReturnsStableCopy(t *testing.T) {
	var g Geometry
	g.AddTriangle(math3d.Vec3{}, math3d.Vec3{X: 8}, math3d.Vec3{Z: 8}, LayerAll)
	got := g.TriangleIndicesInBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 9, Y: 1, Z: 9}})
	if !slices.Equal(got, []int{0}) {
		t.Fatalf("indices=%v", got)
	}
	got[0] = 99
	if again := g.TriangleIndicesInBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 9, Y: 1, Z: 9}}); !slices.Equal(again, []int{0}) {
		t.Fatalf("query mutated index=%v", again)
	}
}
