package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
)

func TestPrimitiveVertexColorsCopiesCOLOR0(t *testing.T) {
	want := []math3d.Vec4{{X: 1, W: 1}, {Y: 0.5, W: 1}}
	prim := &gltf.Primitive{Colors0: want}
	got := primitiveVertexColors(prim)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("primitiveVertexColors = %#v, want %#v", got, want)
	}
	got[0].X = 0
	if prim.Colors0[0].X != 1 {
		t.Fatal("primitiveVertexColors aliases glTF storage")
	}
}

func TestPrimitiveVertexColorsEmpty(t *testing.T) {
	if got := primitiveVertexColors(&gltf.Primitive{}); got != nil {
		t.Fatalf("primitiveVertexColors(empty) = %#v, want nil", got)
	}
}
