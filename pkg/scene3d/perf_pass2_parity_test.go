package scene3d

import (
	"math/rand/v2"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestPass2_AffineMat4AndLazyWorldTransformParity(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 22))
	randTransform := func() math3d.Transform {
		axis := math3d.Vec3{
			X: rng.Float32()*2 - 1,
			Y: rng.Float32()*2 - 1,
			Z: rng.Float32()*2 - 1,
		}
		if axis.LenSq() < 1e-4 {
			axis = math3d.Vec3Up()
		}
		return math3d.Transform{
			Pos:   math3d.Vec3{X: rng.Float32()*20 - 10, Y: rng.Float32()*20 - 10, Z: rng.Float32()*20 - 10},
			Rot:   math3d.QuatFromAxisAngle(axis.Norm(), rng.Float32()*6.28),
			Scale: math3d.Vec3{X: 0.5 + rng.Float32()*2, Y: 0.5 + rng.Float32()*2, Z: 0.5 + rng.Float32()*2},
		}
	}

	for range 200 {
		a := randTransform()
		b := randTransform()
		ma := a.ToMat4()
		mb := b.ToMat4()
		got := mulAffineMat4(ma, mb)
		want := ma.Mul(mb)
		if !got.ApproxEqual(want, 1e-6) {
			t.Fatalf("mulAffineMat4 mismatch:\ngot  %v\nwant %v", got, want)
		}
		if localToMat4Fast(a) != ma {
			t.Fatalf("localToMat4Fast mismatch for rotated transform")
		}
		aIdentRot := a
		aIdentRot.Rot = math3d.QuatIdentity()
		if !localToMat4Fast(aIdentRot).ApproxEqual(aIdentRot.ToMat4(), 1e-7) {
			t.Fatalf("localToMat4Fast mismatch for identity rotation")
		}
	}

	// Verify lazy WorldTransform stays consistent across UpdateTransforms, SetLocal, and direct mutation.
	sc := NewScene()
	n0 := NewNode("n0")
	n1 := NewNode("n1")
	n2 := NewNode("n2")
	_ = sc.Add(n0)
	_ = n0.AddChild(n1)
	_ = n1.AddChild(n2)

	t0, t1, t2 := randTransform(), randTransform(), randTransform()
	n0.SetLocal(t0)
	n1.SetLocal(t1)
	n2.SetLocal(t2)
	sc.UpdateTransforms()

	wantWT := t0.Mul(t1).Mul(t2)
	gotWT := n2.WorldTransform()
	if !gotWT.ApproxEqual(wantWT, 1e-5) {
		t.Fatalf("lazy WorldTransform after UpdateTransforms = %+v, want %+v", gotWT, wantWT)
	}

	// Repeated SetPosition/SetRotation/SetScale on already-dirty parent must still propagate cleanly.
	t0b := randTransform()
	n0.SetPosition(t0b.Pos)
	n0.SetRotation(t0b.Rot)
	n0.SetScale(t0b.Scale)
	wantWT2 := t0b.Mul(t1).Mul(t2)
	if got := n2.WorldTransform(); !got.ApproxEqual(wantWT2, 1e-5) {
		t.Fatalf("WorldTransform after repeated setters = %+v, want %+v", got, wantWT2)
	}
	wantWM2 := t0b.ToMat4().Mul(t1.ToMat4()).Mul(t2.ToMat4())
	if got := n2.WorldMatrix(); !got.ApproxEqual(wantWM2, 1e-4) {
		t.Fatalf("WorldMatrix after repeated setters = %v, want %v", got, wantWM2)
	}

	// Direct Local mutation must invalidate lazy WorldTransform too.
	t1b := randTransform()
	n1.Local = t1b
	wantWT3 := t0b.Mul(t1b).Mul(t2)
	if got := n2.WorldTransform(); !got.ApproxEqual(wantWT3, 1e-5) {
		t.Fatalf("WorldTransform after direct Local write = %+v, want %+v", got, wantWT3)
	}
}

func TestPass2_PickFastRaySlabParity(t *testing.T) {
	rng := rand.New(rand.NewPCG(33, 44))
	dirs := []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: -1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0.6, Y: -0.8, Z: 0},
		{X: -0.3, Y: 0.5, Z: 0.8},
	}
	for range 200 {
		orig := math3d.Vec3{X: rng.Float32()*10 - 5, Y: rng.Float32()*10 - 5, Z: rng.Float32()*10 - 5}
		minV := math3d.Vec3{X: rng.Float32()*4 - 2, Y: rng.Float32()*4 - 2, Z: rng.Float32()*4 - 2}
		maxV := minV.Add(math3d.Vec3{X: rng.Float32() * 3, Y: rng.Float32() * 3, Z: rng.Float32() * 3})
		maxT := float32(25)
		for _, dir := range dirs {
			fr := makePickFastRay(orig, dir)
			gotT, gotOK := fr.slab(minV, maxV, maxT)
			wantT, wantOK := rayAABBSlab(orig, dir, minV, maxV, maxT)
			if gotOK != wantOK || (gotOK && gotT != wantT) {
				t.Fatalf("pickFastRay.slab mismatch: got (%v,%v) want (%v,%v)", gotT, gotOK, wantT, wantOK)
			}
		}
	}
}
