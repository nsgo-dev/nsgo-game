package anim3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func BenchmarkPass2_Anim3D_40Chars64Bones_StepAndSkin(b *testing.B) {
	doc := buildBenchRigDoc(64, 120)
	players := make([]*anim3d.Player, 40)
	for i := range players {
		p, err := anim3d.NewPlayer(doc)
		if err != nil {
			b.Fatal(err)
		}
		if err := p.Play(0); err != nil {
			b.Fatal(err)
		}
		p.Seek(time.Duration(i*17) * time.Millisecond)
		players[i] = p
	}
	dt := time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, p := range players {
			p.Step(dt)
			mats, err := p.SkinMatrices(0)
			if err != nil {
				b.Fatal(err)
			}
			_ = mats
		}
	}
}

func BenchmarkPass2_Anim3D_ClipSample_64Bones(b *testing.B) {
	doc := buildBenchRigDoc(64, 120)
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		b.Fatal(err)
	}
	clip.Loop = true
	t := time.Duration(0)
	dt := time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		t += dt
		_ = clip.Sample(t)
	}
}

func BenchmarkPass2_Anim3D_BlendPoses_64Bones(b *testing.B) {
	doc := buildBenchRigDoc(64, 120)
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		b.Fatal(err)
	}
	poseA := clip.Sample(250 * time.Millisecond)
	poseB := clip.Sample(750 * time.Millisecond)
	mask := anim3d.NewBoneMask(64, 1)
	b.Run("BlendPoses", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = anim3d.BlendPoses(poseA, poseB, 0.35)
		}
	})
	b.Run("BlendPosesMasked", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = anim3d.BlendPosesMasked(poseA, poseB, 0.35, mask)
		}
	})
}

func BenchmarkAnim3D_70Chars64Bones_StepAndSkinInto(b *testing.B) {
	doc := buildBenchRigDoc(64, 120)
	players := make([]*anim3d.Player, 70)
	for i := range players {
		p, err := anim3d.NewPlayer(doc)
		if err != nil {
			b.Fatal(err)
		}
		if err := p.Play(0); err != nil {
			b.Fatal(err)
		}
		p.Seek(time.Duration(i*17) * time.Millisecond)
		players[i] = p
	}
	dt := time.Second / 60
	mats := make([]math3d.Mat4, 0, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, p := range players {
			p.Step(dt)
			var err error
			mats, err = p.SkinMatricesInto(0, mats[:0])
			if err != nil {
				b.Fatal(err)
			}
		}
	}
}
