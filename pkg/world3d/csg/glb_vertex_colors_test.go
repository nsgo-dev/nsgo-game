package csg_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// coloredUnion is the redToBlue box (material 0) united with an uncolored box on top (material 1), so the result carries LinearColors with white on the second material's faces.
func coloredUnion(t *testing.T) csg.Result {
	t.Helper()
	colored, err := csg.FromMesh(coloredBoxMesh(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	u, err := colored.Union(plain.Transform(math3d.Translate(math3d.Vec3{Y: 1.2})).WithMaterial(1))
	if err != nil {
		t.Fatal(err)
	}
	res := u.ToMesh()
	if len(res.Mesh.LinearColors) != len(res.Mesh.Positions) {
		t.Fatalf("result has %d colors for %d positions", len(res.Mesh.LinearColors), len(res.Mesh.Positions))
	}
	return res
}

func colorGLBOptions(vertexColors bool) csg.GLBOptions {
	return csg.GLBOptions{Name: "painted", Materials: []csg.GLBMaterial{
		{Name: "paint", Roughness: 0.7, VertexColors: vertexColors},
		{Name: "cap", Roughness: 0.5},
	}}
}

// TestEncodeGLBWritesVertexColors checks that the colors of a material that sets VertexColors round-trip through gltf.Load as COLOR_0, and that a material without it gets no COLOR_0 (#3715).
func TestEncodeGLBWritesVertexColors(t *testing.T) {
	res := coloredUnion(t)
	data, err := csg.EncodeGLB(res, colorGLBOptions(true))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	subs := res.SubMeshes()
	if len(doc.Meshes) != 1 || len(doc.Meshes[0].Primitives) != len(subs) {
		t.Fatalf("decoded %d meshes, want one with %d primitives", len(doc.Meshes), len(subs))
	}
	for i, prim := range doc.Meshes[0].Primitives {
		sm := subs[i]
		if sm.MaterialID != 0 {
			if prim.Colors0 != nil {
				t.Errorf("primitive %d (material %d without VertexColors) has %d COLOR_0 values", i, sm.MaterialID, len(prim.Colors0))
			}
			continue
		}
		if len(prim.Colors0) != len(sm.Mesh.LinearColors) {
			t.Fatalf("primitive %d has %d COLOR_0 values, want %d", i, len(prim.Colors0), len(sm.Mesh.LinearColors))
		}
		var red, blue int
		for j, c := range prim.Colors0 {
			if c != sm.Mesh.LinearColors[j] {
				t.Fatalf("primitive %d COLOR_0[%d] = %v, want %v", i, j, c, sm.Mesh.LinearColors[j])
			}
			if c.X > 0.9 && c.Z < 0.1 {
				red++
			}
			if c.Z > 0.9 && c.X < 0.1 {
				blue++
			}
		}
		if red == 0 || blue == 0 {
			t.Errorf("primitive %d holds %d red and %d blue vertices, want both ends of the box", i, red, blue)
		}
	}
}

// TestEncodeGLBWithoutVertexColorsIsUnchanged checks that a colored result whose materials do not set VertexColors encodes exactly as the same result without colors, and pins the encoding of an uncolored result to the bytes EncodeGLB wrote before COLOR_0 (#3715).
func TestEncodeGLBWithoutVertexColorsIsUnchanged(t *testing.T) {
	res := coloredUnion(t)
	colored, err := csg.EncodeGLB(res, colorGLBOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	res.Mesh.LinearColors = nil
	plain, err := csg.EncodeGLB(res, colorGLBOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(colored, plain) {
		t.Fatal("colors are written for materials without VertexColors")
	}
	if flagged, err := csg.EncodeGLB(res, colorGLBOptions(true)); err != nil || !bytes.Equal(flagged, plain) {
		t.Fatalf("VertexColors changes the encoding of a result without colors (err %v)", err)
	}

	box, err := csg.Box(math3d.Vec3{X: 1, Y: 2, Z: 3})
	if err != nil {
		t.Fatal(err)
	}
	data, err := csg.EncodeGLB(box.ToMesh(), csg.GLBOptions{Name: "box", Materials: []csg.GLBMaterial{{Name: "stone", Roughness: 0.8, VertexColors: true}}})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got, want := hex.EncodeToString(sum[:]), "4b8d0f65a816537eaa5a5ac0e30f0567b2e2c4646a53c1063905842fa09815d8"; got != want {
		t.Fatalf("uncolored box GLB sha256 = %s, want %s", got, want)
	}
}
