package gltf_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
)

// skinSets describes a skinned triangle with two JOINTS_n/WEIGHTS_n sets, each vertex sharing the same influences.
type skinSets struct {
	j0         [4]uint16
	w0         [4]float32
	j1         [4]uint16
	w1         [4]float32
	j1Short    bool // JOINTS_1 as UNSIGNED_SHORT instead of UNSIGNED_BYTE
	w1Type     int  // WEIGHTS_1 componentType: 5126 float, 5121 normalized byte, 5123 normalized short
	skinJoints int
	noW1       bool
}

func (s skinSets) doc(t *testing.T) []byte {
	t.Helper()
	if s.w1Type == 0 {
		s.w1Type = 5126
	}
	var offJ1, offW1 int
	extra := func(b *bytes.Buffer) {
		base := b.Len()
		for range 3 {
			b.Write([]byte{byte(s.j0[0]), byte(s.j0[1]), byte(s.j0[2]), byte(s.j0[3])})
		}
		for range 3 {
			appendFloat32s(b, s.w0[:]...)
		}
		offJ1 = b.Len() - base
		for range 3 {
			if s.j1Short {
				appendUint16s(b, s.j1[:]...)
			} else {
				b.Write([]byte{byte(s.j1[0]), byte(s.j1[1]), byte(s.j1[2]), byte(s.j1[3])})
			}
		}
		pad4(b, 0)
		offW1 = b.Len() - base
		for range 3 {
			switch s.w1Type {
			case 5121:
				for _, w := range s.w1 {
					b.WriteByte(byte(math.Round(float64(w) * 255)))
				}
			case 5123:
				for _, w := range s.w1 {
					appendUint16s(b, uint16(math.Round(float64(w)*65535)))
				}
			default:
				appendFloat32s(b, s.w1[:]...)
			}
		}
		pad4(b, 0)
	}
	return triangleDoc(t, unitTri, [3]uint16{0, 1, 2}, extra, func(doc map[string]any) {
		jt := 5121
		if s.j1Short {
			jt = 5123
		}
		w1 := map[string]any{"bufferView": 2, "byteOffset": offW1, "componentType": s.w1Type, "count": 3, "type": "VEC4"}
		if s.w1Type != 5126 {
			w1["normalized"] = true
		}
		doc["accessors"] = append(doc["accessors"].([]any),
			map[string]any{"bufferView": 2, "byteOffset": 0, "componentType": 5121, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 2, "byteOffset": 12, "componentType": 5126, "count": 3, "type": "VEC4"},
			map[string]any{"bufferView": 2, "byteOffset": offJ1, "componentType": jt, "count": 3, "type": "VEC4"},
			w1,
		)
		attrs := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
		attrs["JOINTS_0"], attrs["WEIGHTS_0"], attrs["JOINTS_1"] = 2, 3, 4
		if !s.noW1 {
			attrs["WEIGHTS_1"] = 5
		}
		joints := []any{}
		for i := range s.skinJoints {
			joints = append(joints, i+1)
		}
		nodes := []any{map[string]any{"mesh": 0, "skin": 0}}
		for range s.skinJoints {
			nodes = append(nodes, map[string]any{})
		}
		doc["nodes"] = nodes
		doc["skins"] = []any{map[string]any{"joints": joints}}
	})
}

// The issue's repro: 30% of the weight on joint 0 in set 0 and 70% on joint 1 in set 1.
var reproSets = skinSets{j0: [4]uint16{0, 0, 0, 0}, w0: [4]float32{0.3, 0, 0, 0}, j1: [4]uint16{1, 0, 0, 0}, w1: [4]float32{0.7, 0, 0, 0}, skinJoints: 2}

func TestLoadDecodesSecondSkinSet(t *testing.T) {
	for _, tc := range []struct {
		name    string
		j1Short bool
		w1Type  int
		tol     float32
	}{
		{"byte joints float weights", false, 5126, 1e-6},
		{"short joints normalized byte weights", true, 5121, 1.0 / 255},
		{"byte joints normalized short weights", false, 5123, 1.0 / 65535},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := reproSets
			s.j1Short, s.w1Type = tc.j1Short, tc.w1Type
			doc, err := gltf.Load(s.doc(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			p := &doc.Meshes[0].Primitives[0]
			if len(p.JointSets) != 2 || len(p.WeightSets) != 2 {
				t.Fatalf("sets = %d joints, %d weights, want 2 each", len(p.JointSets), len(p.WeightSets))
			}
			if &p.JointSets[0][0] != &p.Joints0[0] || &p.WeightSets[0][0] != &p.Weights0[0] {
				t.Fatal("set 0 is not Joints0/Weights0")
			}
			for v := range 3 {
				if p.JointSets[1][v] != [4]uint16{1, 0, 0, 0} || math.Abs(float64(p.WeightSets[1][v].X-0.7)) > float64(tc.tol) {
					t.Fatalf("vertex %d set 1 = %v %v", v, p.JointSets[1][v], p.WeightSets[1][v])
				}
				js, ws, dropped := p.Influences(v)
				if js[0] != 1 || js[1] != 0 || ws.X < ws.Y || dropped != 0 {
					t.Fatalf("vertex %d influences = %v %v dropped %v, want joint 1 first and nothing dropped", v, js, ws, dropped)
				}
			}
		})
	}
}

func TestLoadValidatesSecondSkinSet(t *testing.T) {
	past := reproSets
	past.j1 = [4]uint16{2, 0, 0, 0}
	wantLoadError(t, past.doc(t), "JOINTS_1 joint 2 is past skin 0's 2 joints")

	nan := reproSets
	nan.w1 = [4]float32{float32(math.NaN()), 0, 0, 0}
	wantLoadError(t, nan.doc(t), "WEIGHTS_1 element 0 is not finite")

	unpaired := reproSets
	unpaired.noW1 = true
	wantLoadError(t, unpaired.doc(t), "JOINTS_1 without WEIGHTS_1")
}

func TestInfluencesKeepsTopFourAcrossSets(t *testing.T) {
	p := gltf.Primitive{
		Joints0:  [][4]uint16{{0, 1, 2, 3}, {0, 1, 2, 3}, {0, 1, 0, 0}},
		Weights0: []math3d.Vec4{{X: 0.1, Y: 0.2, Z: 0.05, W: 0.05}, {X: 0.4, Y: 0.3, Z: 0.2, W: 0.1}, {X: 0.25, Y: 0.25}},
	}
	p.JointSets = [][][4]uint16{p.Joints0, {{4, 5, 2, 0}, {4, 0, 0, 0}, {1, 0, 0, 0}}}
	p.WeightSets = [][]math3d.Vec4{p.Weights0, {{X: 0.4, Y: 0.15, Z: 0.05}, {}, {X: 0.5}}}

	// Vertex 0: joints 0..5 with joint 2 named twice (0.05 + 0.05); the largest weight lives in set 1.
	js, ws, dropped := p.Influences(0)
	if js != [4]uint16{4, 1, 5, 0} || ws != (math3d.Vec4{X: 0.4, Y: 0.2, Z: 0.15, W: 0.1}) {
		t.Fatalf("vertex 0 = %v %v, want joints 4 1 5 0 with 0.4 0.2 0.15 0.1", js, ws)
	}
	// Joint 2 (0.1) ties joint 0 (0.1) and loses because joint 0 comes first; joint 3 (0.05) is dropped too, 0.15 of 1.0.
	if math.Abs(float64(dropped-0.15)) > 1e-6 {
		t.Fatalf("vertex 0 dropped = %v, want 0.15", dropped)
	}
	// Vertex 1: set 1 is zero, so set 0 comes back unchanged.
	if js, ws, dropped := p.Influences(1); js != p.Joints0[1] || ws != p.Weights0[1] || dropped != 0 {
		t.Fatalf("vertex 1 = %v %v %v, want set 0 unchanged", js, ws, dropped)
	}
	// Vertex 2: joint 1 is named in both sets and adds up to 0.75.
	if js, ws, _ := p.Influences(2); js[0] != 1 || ws.X != 0.75 || js[1] != 0 || ws.Y != 0.25 || ws.Z != 0 {
		t.Fatalf("vertex 2 = %v %v, want joint 1 at 0.75 then joint 0 at 0.25", js, ws)
	}
	if l := p.InfluenceLoss(); l.Vertices != 1 || math.Abs(float64(l.MaxDropped-0.15)) > 1e-6 {
		t.Fatalf("InfluenceLoss = %+v, want 1 vertex, 0.15", l)
	}
	single := gltf.Primitive{Joints0: p.Joints0, Weights0: p.Weights0}
	if l := single.InfluenceLoss(); l != (gltf.InfluenceLoss{}) {
		t.Fatalf("single-set InfluenceLoss = %+v, want zero", l)
	}
}
