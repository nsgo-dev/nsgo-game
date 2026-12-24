package scenemodel_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBMeshopt checks that a meshopt-compressed export loads back to the uncompressed export's geometry: vertex order kept, positions and normals within their filters' error, triangles up to rotation.
func TestExportGLBMeshopt(t *testing.T) {
	_, _, built := buildCompositeExportScene(t)
	plain := exportBytes(t, built, scenemodel.ExportOptions{})
	for _, opts := range []gltf.MeshoptOptions{{}, {KHR: true}} {
		packed := exportBytes(t, built, scenemodel.ExportOptions{Meshopt: &opts})
		if len(packed) >= len(plain) {
			t.Fatalf("%+v: compressed export is %d bytes, uncompressed %d", opts, len(packed), len(plain))
		}
		encoded, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Meshopt: &opts})
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{"ExportGLB": packed, "EncodeGLB": encoded} {
			if !bytes.Contains(data, []byte("_meshopt_compression")) {
				t.Fatalf("%s %+v: no meshopt extension in the output", name, opts)
			}
		}
		want, err := gltf.Load(plain, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := gltf.Load(packed, nil)
		if err != nil {
			t.Fatalf("%+v: load: %v", opts, err)
		}
		if _, err := gltf.Load(encoded, nil); err != nil {
			t.Fatalf("%+v: load EncodeGLB output: %v", opts, err)
		}
		if len(got.Meshes) != len(want.Meshes) || len(got.Meshes) == 0 {
			t.Fatalf("%+v: %d meshes, want %d", opts, len(got.Meshes), len(want.Meshes))
		}
		for mi, m := range want.Meshes {
			for pi, wp := range m.Primitives {
				gp := got.Meshes[mi].Primitives[pi]
				if len(gp.Positions) != len(wp.Positions) || len(gp.Normals) != len(wp.Normals) || len(gp.Indices) != len(wp.Indices) {
					t.Fatalf("%+v: mesh %d primitive %d changed its counts", opts, mi, pi)
				}
				for i, w := range wp.Positions {
					g := gp.Positions[i]
					// 16 mantissa bits under each accessor's largest exponent.
					tol := math.Ldexp(1, -15) * max(1, math.Abs(float64(w.X)), math.Abs(float64(w.Y)), math.Abs(float64(w.Z)), 8)
					if !(math.Abs(float64(g.X-w.X)) <= tol) || !(math.Abs(float64(g.Y-w.Y)) <= tol) || !(math.Abs(float64(g.Z-w.Z)) <= tol) {
						t.Fatalf("%+v: mesh %d primitive %d position %d is %v, want %v", opts, mi, pi, i, g, w)
					}
				}
				for i, w := range wp.Normals {
					g := gp.Normals[i]
					if !(g.Sub(w).Len() <= 0.05) {
						t.Fatalf("%+v: mesh %d primitive %d normal %d is %v, want %v", opts, mi, pi, i, g, w)
					}
				}
				for i := 0; i < len(wp.Indices); i += 3 {
					a, b, c := wp.Indices[i], wp.Indices[i+1], wp.Indices[i+2]
					g := gp.Indices[i : i+3]
					if !(g[0] == a && g[1] == b && g[2] == c) && !(g[0] == b && g[1] == c && g[2] == a) && !(g[0] == c && g[1] == a && g[2] == b) {
						t.Fatalf("%+v: mesh %d primitive %d triangle %d is %v, want %v", opts, mi, pi, i/3, g, wp.Indices[i:i+3])
					}
				}
			}
		}
	}
}
