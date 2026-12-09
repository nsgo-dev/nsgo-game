package assetcheck_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"
)

// skinnedSetsGLTF returns a glTF model whose one triangle is skinned to six joints, every vertex with JOINTS_0 = joints0 / WEIGHTS_0 = weights0 and JOINTS_1 = joints1 / WEIGHTS_1 = weights1.
func skinnedSetsGLTF(joints0, joints1 [4]byte, weights0, weights1 [4]float32) string {
	var bin bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(f))
	}
	for _, js := range [][4]byte{joints0, joints1} {
		for range 3 {
			bin.Write(js[:])
		}
	}
	for _, ws := range [][4]float32{weights0, weights1} {
		for range 3 {
			for _, w := range ws {
				_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(w))
			}
		}
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "scenes": [{"nodes": [0, 1, 2, 3, 4, 5, 6]}],
  "nodes": [
    {"name": "Body", "mesh": 0, "skin": 0},
    {"name": "J0"}, {"name": "J1"}, {"name": "J2"}, {"name": "J3"}, {"name": "J4"}, {"name": "J5"}
  ],
  "skins": [{"joints": [1, 2, 3, 4, 5, 6]}],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0, "JOINTS_0": 1, "JOINTS_1": 2, "WEIGHTS_0": 3, "WEIGHTS_1": 4}}]}],
  "accessors": [
    {"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]},
    {"bufferView": 1, "componentType": 5121, "count": 3, "type": "VEC4"},
    {"bufferView": 2, "componentType": 5121, "count": 3, "type": "VEC4"},
    {"bufferView": 3, "componentType": 5126, "count": 3, "type": "VEC4"},
    {"bufferView": 4, "componentType": 5126, "count": 3, "type": "VEC4"}
  ],
  "bufferViews": [
    {"buffer": 0, "byteOffset": 0, "byteLength": 36},
    {"buffer": 0, "byteOffset": 36, "byteLength": 12},
    {"buffer": 0, "byteOffset": 48, "byteLength": 12},
    {"buffer": 0, "byteOffset": 60, "byteLength": 48},
    {"buffer": 0, "byteOffset": 108, "byteLength": 48}
  ],
  "buffers": [{"byteLength": %d, "uri": %q}]
}`, bin.Len(), uri)
}

// TestSkinInfluencesOverFourWarn checks that game check warns, without failing, about a skinned model whose vertices have more than four joint influences across JOINTS_n / WEIGHTS_n, and stays silent for four influences split over two sets (#3676).
func TestSkinInfluencesOverFourWarn(t *testing.T) {
	scene := "version: 4\nname: Rig\nlayers:\n  - name: main\n    objects:\n      - id: body\n        model: models/rig.gltf\n"
	check := func(model string) []string {
		t.Helper()
		fsys := project(t)
		fsys["scenes/rig.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		fsys["models/rig.gltf"] = &fstest.MapFile{Data: []byte(model)}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("problems:\n%s", problems(r))
		}
		var warnings []string
		for _, w := range r.Warnings {
			if w.File == "models/rig.gltf" {
				warnings = append(warnings, w.Message)
			}
		}
		return warnings
	}

	got := check(skinnedSetsGLTF([4]byte{0, 1, 2, 3}, [4]byte{4, 5, 0, 0}, [4]float32{0.05, 0.1, 0.15, 0.2}, [4]float32{0.3, 0.2, 0, 0}))
	want := "3 skinned vertices have more than four joint influences; each keeps its four largest, dropping up to 15.0% of a vertex's weight"
	if len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for six influences = %q, want one containing %q", got, want)
	}

	if got := check(skinnedSetsGLTF([4]byte{0, 1, 0, 0}, [4]byte{2, 3, 0, 0}, [4]float32{0.4, 0.1, 0, 0}, [4]float32{0.3, 0.2, 0, 0})); len(got) != 0 {
		t.Errorf("warnings for four influences = %q, want none", got)
	}
}
