package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBWeightFormat verifies issue #4043: the default writes FLOAT WEIGHTS_0 with no normalized flag, and WeightUnsignedByte / WeightUnsignedShort write normalized integers summing to exactly 255 / 65535 per vertex that read back through pkg/gltf within one quantization step of the float weights.
func TestExportGLBWeightFormat(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := built.Skins[0].Drawable.Parts[0].Skin.Weights

	def := exportBytes(t, built, scenemodel.ExportOptions{})
	if explicit := exportBytes(t, built, scenemodel.ExportOptions{WeightFormat: scenemodel.WeightFloat}); !bytes.Equal(def, explicit) {
		t.Fatal("WeightFloat output differs from the default")
	}
	acc, _ := exportedWeightsAccessor(t, def)
	if int(acc["componentType"].(float64)) != int(gltf.ComponentFloat) {
		t.Fatalf("default WEIGHTS_0 = %+v, want FLOAT", acc)
	}
	if _, ok := acc["normalized"]; ok {
		t.Fatalf("default WEIGHTS_0 sets normalized: %+v", acc)
	}

	blended := false
	for _, w := range want {
		if w.X > 0 && w.X < 1 {
			blended = true
			break
		}
	}
	if !blended {
		t.Fatal("fixture has no blended weights to quantize")
	}

	for _, tc := range []struct {
		name   string
		format scenemodel.WeightFormat
		ct     gltf.ComponentType
		total  uint32
	}{
		{"u8", scenemodel.WeightUnsignedByte, gltf.ComponentUnsignedByte, math.MaxUint8},
		{"u16", scenemodel.WeightUnsignedShort, gltf.ComponentUnsignedShort, math.MaxUint16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := exportBytes(t, built, scenemodel.ExportOptions{WeightFormat: tc.format})
			if again := exportBytes(t, built, scenemodel.ExportOptions{WeightFormat: tc.format}); !bytes.Equal(data, again) {
				t.Fatal("ExportGLB is not deterministic")
			}
			acc, raw := exportedWeightsAccessor(t, data)
			if int(acc["componentType"].(float64)) != int(tc.ct) || acc["normalized"] != true {
				t.Fatalf("WEIGHTS_0 = %+v, want componentType %d and normalized", acc, tc.ct)
			}
			cs := int(tc.ct.ByteSize())
			if len(raw) != len(want)*4*cs {
				t.Fatalf("WEIGHTS_0 bufferView holds %d bytes, want %d", len(raw), len(want)*4*cs)
			}
			for i := range want {
				var sum uint32
				for k := range 4 {
					off := (i*4 + k) * cs
					if cs == 1 {
						sum += uint32(raw[off])
					} else {
						sum += uint32(binary.LittleEndian.Uint16(raw[off:]))
					}
				}
				if sum != tc.total {
					t.Fatalf("vertex %d integer weights sum to %d, want %d", i, sum, tc.total)
				}
			}

			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			var got []float32
			for _, m := range loaded.Meshes {
				for _, p := range m.Primitives {
					for _, w := range p.Weights0 {
						got = append(got, w.X, w.Y, w.Z, w.W)
					}
				}
			}
			if len(got) != len(want)*4 {
				t.Fatalf("read back %d weight components, want %d", len(got), len(want)*4)
			}
			step := 1 / float64(tc.total)
			for i, w := range want {
				ws := [4]float32{w.X, w.Y, w.Z, w.W}
				for k := range 4 {
					if d := math.Abs(float64(got[i*4+k] - ws[k])); !(d <= step+1e-6) {
						t.Fatalf("vertex %d weight[%d] = %v, want %v within %g", i, k, got[i*4+k], ws[k], step)
					}
				}
			}
		})
	}

	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{WeightFormat: scenemodel.WeightFormat(9)}); err == nil {
		t.Fatal("ExportGLB accepted an unknown WeightFormat")
	}
}

// TestExportGLBWeightFormatClearsZeroWeightJoints verifies that a weight quantized to 0 clears its JOINTS_0 index, as a zero float weight does, so the Khronos validator reports no ACCESSOR_JOINTS_USED_ZERO_WEIGHT.
func TestExportGLBWeightFormatClearsZeroWeightJoints(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps := built.Skins[0].Drawable.Parts[0].Skin
	ps.Joints[0] = [4]uint16{1, 2, 0, 0}
	ps.Weights[0] = math3d.Vec4{X: 0.999, Y: 0.001}
	ps.Joints[1] = [4]uint16{1, 2, 0, 0}
	ps.Weights[1] = math3d.Vec4{X: 1 - 1e-6, Y: 1e-6}

	for _, tc := range []struct {
		name   string
		format scenemodel.WeightFormat
	}{
		{"float", scenemodel.WeightFloat},
		{"u8", scenemodel.WeightUnsignedByte},
		{"u16", scenemodel.WeightUnsignedShort},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{WeightFormat: tc.format}), nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			tiny := 0
			for _, m := range loaded.Meshes {
				for _, p := range m.Primitives {
					for i, w := range p.Weights0 {
						ws := [4]float32{w.X, w.Y, w.Z, w.W}
						for k := range 4 {
							if ws[k] == 0 && p.Joints0[i][k] != 0 {
								t.Fatalf("vertex %d uses joint %d with zero weight in component %d (joints %v, weights %v)", i, p.Joints0[i][k], k, p.Joints0[i], w)
							}
							if p.Joints0[i][k] == 2 && ws[k] > 0 && ws[k] < 0.01 {
								tiny++
							}
						}
					}
				}
			}
			if wantTiny := map[string]int{"float": 2, "u8": 0, "u16": 1}[tc.name]; tiny != wantTiny {
				t.Fatalf("%d vertices keep a tiny weight on joint 2, want %d", tiny, wantTiny)
			}
		})
	}
}

// exportedWeightsAccessor returns the only WEIGHTS_0 accessor of an exported GLB and the bytes of its bufferView.
func exportedWeightsAccessor(t *testing.T, data []byte) (map[string]any, []byte) {
	t.Helper()
	rawDoc := parseExportedGLBJSON(t, data)
	accs := rawDoc["accessors"].([]any)
	idx := -1
	for _, m := range rawDoc["meshes"].([]any) {
		for _, p := range m.(map[string]any)["primitives"].([]any) {
			a, ok := p.(map[string]any)["attributes"].(map[string]any)["WEIGHTS_0"]
			if !ok {
				continue
			}
			if idx >= 0 && int(a.(float64)) != idx {
				t.Fatal("exported GLB has more than one WEIGHTS_0 accessor")
			}
			idx = int(a.(float64))
		}
	}
	if idx < 0 {
		t.Fatal("exported GLB has no WEIGHTS_0 accessor")
	}
	acc := accs[idx].(map[string]any)
	if _, ok := acc["byteOffset"]; ok {
		t.Fatalf("WEIGHTS_0 accessor has a byteOffset: %+v", acc)
	}
	bv := rawDoc["bufferViews"].([]any)[int(acc["bufferView"].(float64))].(map[string]any)
	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	bin := data[20+jsonLen+8:]
	off := 0
	if o, ok := bv["byteOffset"]; ok {
		off = int(o.(float64))
	}
	return acc, bin[off : off+int(bv["byteLength"].(float64))]
}
