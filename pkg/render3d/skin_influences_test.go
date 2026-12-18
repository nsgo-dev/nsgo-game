package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// twoSetPrimitive returns a one-vertex primitive with the skinning sets given, Joints0 / Weights0 aliasing set 0 as gltf.Load leaves them.
func twoSetPrimitive(joints [][4]uint16, weights []math3d.Vec4) gltf.Primitive {
	p := gltf.Primitive{Mode: gltf.ModeTriangles, Positions: []math3d.Vec3{{}}}
	for i := range joints {
		p.Joints = append(p.Joints, [][4]uint16{joints[i]})
		p.Weights = append(p.Weights, []math3d.Vec4{weights[i]})
	}
	p.Joints0, p.Weights0 = p.Joints[0], p.Weights[0]
	return p
}

func nearInfluence(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-6 }

// TestGLTFSkinInfluencesKeepsLargestAcrossSets checks the selection rule of #3676: influences of every set merge, weights of one joint add up, the four largest are kept and renormalized, and the dropped share is reported only for a vertex with more than four influences.
func TestGLTFSkinInfluencesKeepsLargestAcrossSets(t *testing.T) {
	tests := []struct {
		name        string
		joints      [][4]uint16
		weights     []math3d.Vec4
		wantJoints  [4]uint16
		wantWeights math3d.Vec4
		wantDropped float32
	}{
		{
			// The repro of #3676: the dominant influence lives in set 1.
			name:        "dominant joint in set 1",
			joints:      [][4]uint16{{0, 0, 0, 0}, {1, 0, 0, 0}},
			weights:     []math3d.Vec4{{X: 0.3}, {X: 0.7}},
			wantJoints:  [4]uint16{1, 0, 0, 0},
			wantWeights: math3d.Vec4{X: 0.7, Y: 0.3},
		},
		{
			name:        "six influences keep the four largest",
			joints:      [][4]uint16{{0, 1, 2, 3}, {4, 5, 0, 0}},
			weights:     []math3d.Vec4{{X: 0.05, Y: 0.1, Z: 0.15, W: 0.2}, {X: 0.3, Y: 0.2}},
			wantJoints:  [4]uint16{4, 3, 5, 2},
			wantWeights: math3d.Vec4{X: 0.3 / 0.85, Y: 0.2 / 0.85, Z: 0.2 / 0.85, W: 0.15 / 0.85},
			wantDropped: 0.15,
		},
		{
			name:   "one joint in both sets adds up",
			joints: [][4]uint16{{0, 1, 2, 3}, {0, 0, 0, 0}},
			// Binary-exact weights, so joint 0's sum ties joint 2 exactly and the tie keeps set order.
			weights:     []math3d.Vec4{{X: 0.25, Y: 0.125, Z: 0.5, W: 0.125}, {X: 0.25}},
			wantJoints:  [4]uint16{0, 2, 1, 3},
			wantWeights: math3d.Vec4{X: 0.4, Y: 0.4, Z: 0.1, W: 0.1},
		},
		{
			// Without a positive weight past set 0, set 0 is used exactly as before, unsorted.
			name:        "set 1 all zero",
			joints:      [][4]uint16{{2, 1, 0, 0}, {3, 0, 0, 0}},
			weights:     []math3d.Vec4{{X: 1, Y: 3}, {}},
			wantJoints:  [4]uint16{2, 1, 0, 0},
			wantWeights: math3d.Vec4{X: 0.25, Y: 0.75},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prim := twoSetPrimitive(tt.joints, tt.weights)
			j, w, dropped := render3d.GLTFSkinInfluences(&prim, 0)
			if j != tt.wantJoints {
				t.Errorf("joints = %v, want %v", j, tt.wantJoints)
			}
			if !nearInfluence(w.X, tt.wantWeights.X) || !nearInfluence(w.Y, tt.wantWeights.Y) || !nearInfluence(w.Z, tt.wantWeights.Z) || !nearInfluence(w.W, tt.wantWeights.W) {
				t.Errorf("weights = %v, want %v", w, tt.wantWeights)
			}
			if !nearInfluence(dropped, tt.wantDropped) {
				t.Errorf("dropped = %v, want %v", dropped, tt.wantDropped)
			}
			loss := render3d.GLTFSkinInfluenceLoss(&prim)
			if (loss.Vertices > 0) != (tt.wantDropped > 0) || !nearInfluence(loss.MaxDropped, tt.wantDropped) {
				t.Errorf("GLTFSkinInfluenceLoss = %+v, want max dropped %v", loss, tt.wantDropped)
			}
		})
	}
}

// TestGLTFSkinInfluencesIgnoresIncompleteSets checks that a set whose joints or weights do not cover every vertex is skipped instead of read past its end.
func TestGLTFSkinInfluencesIgnoresIncompleteSets(t *testing.T) {
	prim := twoSetPrimitive([][4]uint16{{0, 0, 0, 0}, {1, 0, 0, 0}}, []math3d.Vec4{{X: 0.3}, {X: 0.7}})
	prim.Joints[1] = nil
	j, w, dropped := render3d.GLTFSkinInfluences(&prim, 0)
	if j != [4]uint16{} || w != (math3d.Vec4{X: 1}) || dropped != 0 {
		t.Fatalf("GLTFSkinInfluences = %v, %v, %v; want set 0 alone", j, w, dropped)
	}
}

// TestSkinnedMeshFromGLTFMergesSkinningSets checks that SkinnedMeshFromGLTF selects influences across sets without changing the primitive's JOINTS_0, and validates weights past set 0.
func TestSkinnedMeshFromGLTFMergesSkinningSets(t *testing.T) {
	prim := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Joints:    [][][4]uint16{{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}}, {{1, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}}},
		Weights:   [][]math3d.Vec4{{{X: 0.3}, {X: 1}, {X: 1}}, {{X: 0.7}, {}, {}}},
	}
	prim.Joints0, prim.Weights0 = prim.Joints[0], prim.Weights[0]
	skin := gltf.Skin{Joints: []int{1, 2}}
	sm, err := render3d.SkinnedMeshFromGLTF(prim, skin)
	if err != nil {
		t.Fatal(err)
	}
	if sm.Joints[0] != [4]uint16{1, 0, 0, 0} || !nearInfluence(sm.Weights[0].X, 0.7) || !nearInfluence(sm.Weights[0].Y, 0.3) {
		t.Errorf("vertex 0 = %v %v, want joint 1 at 0.7 and joint 0 at 0.3", sm.Joints[0], sm.Weights[0])
	}
	if prim.Joints0[0] != [4]uint16{} {
		t.Errorf("SkinnedMeshFromGLTF changed the primitive's JOINTS_0 to %v", prim.Joints0[0])
	}

	prim.Weights[1][2] = math3d.Vec4{Y: -1}
	if _, err := render3d.SkinnedMeshFromGLTF(prim, skin); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Errorf("negative WEIGHTS_1: err = %v, want ErrInvalidSkin", err)
	}
}
