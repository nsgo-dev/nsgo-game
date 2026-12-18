package gltf_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// skinSet is one JOINTS_n / WEIGHTS_n pair of a three-vertex primitive, with the component types its accessors use.
type skinSet struct {
	jointType  int // 5121 UNSIGNED_BYTE or 5123 UNSIGNED_SHORT
	joints     [3][4]uint16
	weightType int // 5126 FLOAT, or 5121 / 5123 normalized
	weights    [3][4]float32
}

// skinSetsDoc returns triangleDoc with a skin of joints joint nodes and one JOINTS_n / WEIGHTS_n pair per entry of sets, stored in bufferView 2. edit may change the JSON further.
func skinSetsDoc(t *testing.T, joints int, sets []skinSet, edit func(doc map[string]any)) []byte {
	t.Helper()
	type accessor struct{ off, componentType int }
	var accs []accessor
	return triangleDoc(t, unitTri, [3]uint16{0, 1, 2}, func(b *bytes.Buffer) {
		base := b.Len()
		for _, s := range sets {
			accs = append(accs, accessor{b.Len() - base, s.jointType})
			for _, v := range s.joints {
				for _, j := range v {
					if s.jointType == 5121 {
						b.WriteByte(byte(j))
					} else {
						_ = binary.Write(b, binary.LittleEndian, j)
					}
				}
			}
			pad4(b, 0)
			accs = append(accs, accessor{b.Len() - base, s.weightType})
			for _, v := range s.weights {
				for _, w := range v {
					switch s.weightType {
					case 5126:
						appendFloat32s(b, w)
					case 5121:
						b.WriteByte(byte(math.Round(float64(w) * 255)))
					default:
						_ = binary.Write(b, binary.LittleEndian, uint16(math.Round(float64(w)*65535)))
					}
				}
			}
			pad4(b, 0)
		}
	}, func(doc map[string]any) {
		attrs := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
		for i, a := range accs {
			acc := map[string]any{"bufferView": 2, "byteOffset": a.off, "componentType": a.componentType, "count": 3, "type": "VEC4"}
			name := "JOINTS_"
			if i%2 == 1 {
				name = "WEIGHTS_"
				if a.componentType != 5126 {
					acc["normalized"] = true
				}
			}
			attrs[name+string(rune('0'+i/2))] = len(doc["accessors"].([]any))
			doc["accessors"] = append(doc["accessors"].([]any), acc)
		}
		nodes := []any{map[string]any{"mesh": 0, "skin": 0}}
		skinJoints := []any{}
		for j := range joints {
			skinJoints = append(skinJoints, j+1)
			nodes = append(nodes, map[string]any{})
		}
		doc["nodes"] = nodes
		doc["skins"] = []any{map[string]any{"joints": skinJoints}}
		if edit != nil {
			edit(doc)
		}
	})
}

func approxVec4(a, b math3d.Vec4, eps float32) bool {
	d := func(x, y float32) bool { return float32(math.Abs(float64(x-y))) <= eps }
	return d(a.X, b.X) && d(a.Y, b.Y) && d(a.Z, b.Z) && d(a.W, b.W)
}

// TestLoadDecodesEverySkinningSet checks that JOINTS_n / WEIGHTS_n past set 0 decode with every component type the spec allows, that Joints0 and Weights0 stay set 0, and that decoding stops at the first missing set (#3676).
func TestLoadDecodesEverySkinningSet(t *testing.T) {
	sets := []skinSet{
		{jointType: 5121, joints: [3][4]uint16{{0, 1, 2, 3}, {0, 0, 0, 0}, {3, 2, 1, 0}}, weightType: 5126, weights: [3][4]float32{{0.4, 0.2, 0.1, 0.1}, {1, 0, 0, 0}, {0.25, 0.25, 0.25, 0.25}}},
		{jointType: 5123, joints: [3][4]uint16{{4, 5, 0, 0}, {300, 0, 0, 0}, {0, 0, 0, 0}}, weightType: 5121, weights: [3][4]float32{{0.2, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}}},
		{jointType: 5121, joints: [3][4]uint16{{6, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}}, weightType: 5123, weights: [3][4]float32{{0.5, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}}},
	}
	doc, err := gltf.Load(skinSetsDoc(t, 301, sets, func(doc map[string]any) {
		// JOINTS_4 after the missing set 3 is past the run of sets and not decoded.
		attrs := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
		attrs["JOINTS_4"] = attrs["JOINTS_0"]
	}), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if len(prim.Joints) != 3 || len(prim.Weights) != 3 {
		t.Fatalf("decoded %d joint sets and %d weight sets, want 3 each", len(prim.Joints), len(prim.Weights))
	}
	if &prim.Joints0[0] != &prim.Joints[0][0] || &prim.Weights0[0] != &prim.Weights[0][0] {
		t.Error("Joints0 / Weights0 are not set 0 of Joints / Weights")
	}
	for si, s := range sets {
		for v := range 3 {
			if prim.Joints[si][v] != s.joints[v] {
				t.Errorf("JOINTS_%d[%d] = %v, want %v", si, v, prim.Joints[si][v], s.joints[v])
			}
			w := s.weights[v]
			want := math3d.Vec4{X: w[0], Y: w[1], Z: w[2], W: w[3]}
			if !approxVec4(prim.Weights[si][v], want, 1.0/255) {
				t.Errorf("WEIGHTS_%d[%d] = %v, want %v", si, v, prim.Weights[si][v], want)
			}
		}
	}
}

// TestLoadValidatesExtraSkinningSets checks that a set past 0 gets set 0's joint range and finiteness checks (#3676).
func TestLoadValidatesExtraSkinningSets(t *testing.T) {
	set0 := skinSet{jointType: 5121, weightType: 5126, weights: [3][4]float32{{1}, {1}, {1}}}
	wantLoadError(t, skinSetsDoc(t, 2, []skinSet{set0, {jointType: 5123, joints: [3][4]uint16{{0}, {0, 0, 2, 0}, {0}}, weightType: 5126}}, nil), "JOINTS_1 vertex 1 joint 2 is past skin 0's 2 joints")

	nan := float32(math.NaN())
	wantLoadError(t, skinSetsDoc(t, 2, []skinSet{set0, {jointType: 5121, weightType: 5126, weights: [3][4]float32{{0}, {0}, {0, nan}}}}, nil), "WEIGHTS_1 element 2 is not finite")

	// WEIGHTS_1 with two elements against three positions.
	wantLoadError(t, skinSetsDoc(t, 2, []skinSet{set0, {jointType: 5121, weightType: 5126}}, func(doc map[string]any) {
		accs := doc["accessors"].([]any)
		accs[len(accs)-1].(map[string]any)["count"] = 2
	}), "attribute WEIGHTS_1 has 2 elements, want 3")
}
