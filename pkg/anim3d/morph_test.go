package anim3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestGraphMorphPlayback(t *testing.T) {
	doc := buildHeroGraphDoc()
	doc.Nodes[1].Translation.Y = .9
	doc.Meshes = []gltf.Mesh{{Primitives: []gltf.Primitive{{Targets: make([]gltf.MorphTarget, 1)}}, Weights: []float32{.1}}}
	doc.Nodes[0].Weights = []float32{.2}
	doc.Animations = append(doc.Animations, gltf.Animation{Name: "Face", Duration: 1, Channels: []gltf.AnimationChannel{{TargetNode: 0, Path: gltf.PathWeights, Stride: 1, Times: []float32{0, 1}, Values: []float32{0, 1}, Interpolation: gltf.InterpolationLinear}}})
	const graph = `type: animgraph
version: 1
model: hero.glb
root:
  layers:
    - name: base
      machine:
        entry: face
        states:
          - {name: face, clip: Face, loop: false}
          - {name: idle, clip: Idle}
`
	g, err := anim3d.ParseGraph([]byte(graph), doc)
	if err != nil {
		t.Fatal(err)
	}
	check := func(p anim3d.Pose, want float32) {
		t.Helper()
		w := p.Morphs[0].Weights
		if len(w) != 1 || !(math.Abs(float64(w[0]-want)) <= 1e-5) {
			t.Fatalf("morph %v, want %v", w, want)
		}
	}
	face := g.Update(500 * time.Millisecond)
	check(face, .5)
	if face.Joints[1].Pos.Y != .9 {
		t.Fatalf("face-only state lost bind offset: %v", face.Joints[1])
	}
	clone := face.Clone()
	clone.Morphs[0].Weights[0] = 2
	check(face, .5)
	check(g.Pose(), .5)
	for _, snapshot := range []anim3d.Pose{
		anim3d.NewModifierStack(g.Rig()).Apply(face, math3d.Mat4Identity()),
		anim3d.NewSpringBones(g.Rig()).Apply(face, math3d.Mat4Identity(), 0),
	} {
		check(snapshot, .5)
		snapshot.Morphs[0].Weights[0] = 9
		check(face, .5)
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := player.Play(len(doc.Animations) - 1); err != nil {
		t.Fatal(err)
	}
	check(player.Update(500*time.Millisecond), .5)
	plain := anim3d.NewPose(len(doc.Nodes))
	check(anim3d.BlendPosesWeighted([]anim3d.Pose{plain, face}, []float32{3, 1}), .275)
	check(anim3d.BlendPosesMasked(face, plain, 1, nil), .5)
	mask := anim3d.NewBoneMask(len(doc.Nodes), 0)
	mask.SetJoint(0, .5)
	check(anim3d.BlendPosesMasked(plain, face, 1, mask), .35)
	delta := anim3d.MakeAdditivePose(face, plain)
	check(anim3d.ApplyAdditivePose(face, delta, 1, mask), .65)
	if !g.Machine("base").SetState("idle", time.Second) {
		t.Fatal("missing idle")
	}
	check(g.Update(500*time.Millisecond), .6)
	if len(g.Update(time.Second).Morphs) != 0 {
		t.Fatal("stale morph on idle")
	}
	if doc.Nodes[0].Weights[0] != .2 {
		t.Fatal("mutated node default")
	}
}

func TestMorphClipSampling(t *testing.T) {
	doc := buildHeroGraphDoc()
	doc.Meshes = []gltf.Mesh{{Primitives: []gltf.Primitive{{Targets: make([]gltf.MorphTarget, 1)}}, Weights: []float32{.2}}}
	for _, tc := range []struct {
		mode   gltf.Interpolation
		values []float32
		want   float32
	}{
		{gltf.InterpolationStep, []float32{.1, .9}, .1},
		{gltf.InterpolationCubicSpline, []float32{0, 0, 2, 0, 1, 0}, .75},
	} {
		doc.Animations[0].Channels = []gltf.AnimationChannel{{TargetNode: 0, Path: gltf.PathWeights, Interpolation: tc.mode, Times: []float32{0, 1}, Values: tc.values, Stride: 1}}
		c, err := anim3d.ClipFromGLTF(doc, 0)
		if err != nil {
			t.Fatal(err)
		}
		tc.values[0] = 5
		p := c.Sample(time.Second / 2)
		w := p.Morphs[0].Weights
		if len(w) != 1 || !(math.Abs(float64(w[0]-tc.want)) <= 1e-5) {
			t.Fatalf("%v: %v", tc.mode, w)
		}
	}
}
