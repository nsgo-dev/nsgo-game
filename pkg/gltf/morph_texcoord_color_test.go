package gltf_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestMorphTargetTexCoordAndColorDeltas checks that TEXCOORD_n and COLOR_n target attributes decode into MorphTarget.TexCoords and Colors at their set number, with a VEC3 color delta leaving alpha alone, a normalized signed accessor unpacked, and a set the primitive lacks ignored (#5003).
func TestMorphTargetTexCoordAndColorDeltas(t *testing.T) {
	var bin bytes.Buffer
	posOff := appendFloat32s(&bin, 0, 0, 0, 1, 0, 0, 0, 1, 0)
	uv0Off := appendFloat32s(&bin, 0, 0, 1, 0, 0, 1)
	uv1Off := appendFloat32s(&bin, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5)
	col0Off := appendFloat32s(&bin, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)
	dPosOff := appendFloat32s(&bin, 0, 0, 1, 0, 0, 1, 0, 0, 1)
	dUV1Off := appendFloat32s(&bin, 0.25, 0, 0, 0.25, -0.25, 0)
	dCol0Off := appendFloat32s(&bin, -0.5, 0, 0, 0, -0.5, 0, 0, 0, -0.5)
	// TEXCOORD_0 delta as normalized SHORT: 16384/32767 and -32767/32767.
	dUV0Off := bin.Len()
	for _, v := range []int16{16384, 0, 0, -32767, 32767, 32767} {
		bin.WriteByte(byte(uint16(v)))
		bin.WriteByte(byte(uint16(v) >> 8))
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	view := func(off, n int) map[string]any {
		return map[string]any{"buffer": 0, "byteOffset": off, "byteLength": n}
	}
	raw := map[string]any{
		"asset":   map[string]any{"version": "2.0"},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			view(posOff, 36), view(uv0Off, 24), view(uv1Off, 24), view(col0Off, 48),
			view(dPosOff, 36), view(dUV1Off, 24), view(dCol0Off, 36), view(dUV0Off, 12),
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC2"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5126, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 4, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 5, "componentType": 5126, "count": 3, "type": "VEC2"},
			map[string]any{"bufferView": 6, "componentType": 5126, "count": 3, "type": "VEC3"},
			map[string]any{"bufferView": 7, "componentType": 5122, "normalized": true, "count": 3, "type": "VEC2"},
		},
		"meshes": []any{map[string]any{
			"primitives": []any{map[string]any{
				"attributes": map[string]int{"POSITION": 0, "TEXCOORD_0": 1, "TEXCOORD_1": 2, "COLOR_0": 3},
				"targets": []any{
					map[string]int{"POSITION": 4, "TEXCOORD_1": 5},
					map[string]int{"TEXCOORD_0": 7, "COLOR_0": 6, "COLOR_1": 6},
				},
			}},
		}},
		"nodes": []any{map[string]any{"mesh": 0}},
	}
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(buildGLB(jsonBytes, bin.Bytes()), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	targets := doc.Meshes[0].Primitives[0].Targets
	if len(targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(targets))
	}
	t0, t1 := targets[0], targets[1]
	if len(t0.TexCoords) != 2 || t0.TexCoords[0] != nil || len(t0.TexCoords[1]) != 3 {
		t.Fatalf("target 0 TexCoords = %v, want [nil, 3 deltas]", t0.TexCoords)
	}
	if t0.TexCoords[1][2] != (math3d.Vec2{X: -0.25}) {
		t.Fatalf("target 0 TEXCOORD_1[2] = %v, want (-0.25, 0)", t0.TexCoords[1][2])
	}
	if t0.Colors != nil {
		t.Fatalf("target 0 Colors = %v, want nil", t0.Colors)
	}
	if len(t1.TexCoords) != 1 || len(t1.TexCoords[0]) != 3 {
		t.Fatalf("target 1 TexCoords = %v, want one set of 3", t1.TexCoords)
	}
	if got := t1.TexCoords[0][0]; !got.ApproxEqual(math3d.Vec2{X: 16384.0 / 32767}, 1e-6) {
		t.Fatalf("target 1 TEXCOORD_0[0] = %v, want normalized 16384/32767", got)
	}
	if got := t1.TexCoords[0][1]; got != (math3d.Vec2{Y: -1}) {
		t.Fatalf("target 1 TEXCOORD_0[1] = %v, want (0, -1)", got)
	}
	// COLOR_1 is not a primitive attribute, so only COLOR_0 is read.
	if len(t1.Colors) != 1 || len(t1.Colors[0]) != 3 {
		t.Fatalf("target 1 Colors = %v, want one set of 3", t1.Colors)
	}
	if got := t1.Colors[0][1]; got != (math3d.Vec4{Y: -0.5}) {
		t.Fatalf("target 1 COLOR_0[1] = %v, want (0, -0.5, 0, 0)", got)
	}
}
