package scenemodel

import (
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func makeMorphedSkinnedDoc(tb testing.TB, segU, segV, nTargets int) *gltf.Document {
	tb.Helper()
	doc := makeNormalMappedSkinnedDoc(tb, segU, segV)
	prim := &doc.Meshes[0].Primitives[0]
	nVerts := len(prim.Positions)
	targets := make([]gltf.MorphTarget, nTargets)
	for ti := range nTargets {
		deltas := make([]math3d.Vec3, nVerts)
		scale := float32(0.05) * float32(ti+1)
		for i := range deltas {
			deltas[i] = math3d.Vec3{Y: scale}
		}
		targets[ti] = gltf.MorphTarget{Positions: deltas}
	}
	prim.Targets = targets
	doc.Meshes[0].Weights = make([]float32, nTargets)
	return doc
}

func BenchmarkPass9_Build66InstancedMorphedSkinned(b *testing.B) {
	// Mirrors Kaji Office 1F: 66 instanced skinned characters across 6 morphed models (16 targets each).
	assets := NewAssets(fstest.MapFS{})
	const nModels = 6
	const nInstances = 66
	paths := make([]string, nModels)
	for mi := range nModels {
		p := "models/staff_" + string(rune('a'+mi)) + ".glb"
		paths[mi] = p
		assets.models[p] = makeMorphedSkinnedDoc(b, 24, 16, 16)
	}
	objs := make([]sceneformat.ObjectDoc, nInstances)
	for i := range nInstances {
		objs[i] = sceneformat.ObjectDoc{
			ID:    "staff_" + string(rune('A'+i/26)) + string(rune('a'+i%26)),
			X:     float32(i%11) * 2.5,
			PosZ:  float32(i/11) * 2.5,
			RotY:  float32(i) * 0.15,
			Model: paths[i%nModels],
		}
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "office66",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	if len(warm.Drawables) != nInstances {
		b.Fatalf("drawables = %d, want %d", len(warm.Drawables), nInstances)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != nInstances {
			b.Fatalf("drawables = %d", len(built.Drawables))
		}
	}
}

func BenchmarkPass9_DownscaleYCbCr420_2048to512_SRGB(b *testing.B) {
	yc := image.NewYCbCr(image.Rect(0, 0, 2048, 2048), image.YCbCrSubsampleRatio420)
	for i := range yc.Y {
		yc.Y[i] = uint8(i*7 + 13)
	}
	for i := range yc.Cb {
		yc.Cb[i] = uint8(i*3 + 96)
		yc.Cr[i] = uint8(i*5 + 160)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pb, err := decodeRGBA8MaybeDownscale(yc, 512, true)
		if err != nil {
			b.Fatal(err)
		}
		if pb.Width != 512 || pb.Height != 512 {
			b.Fatalf("got %dx%d", pb.Width, pb.Height)
		}
	}
}

func BenchmarkPass9_DownscaleYCbCr420_2048to1024_SRGB(b *testing.B) {
	yc := image.NewYCbCr(image.Rect(0, 0, 2048, 2048), image.YCbCrSubsampleRatio420)
	for i := range yc.Y {
		yc.Y[i] = uint8(i*7 + 13)
	}
	for i := range yc.Cb {
		yc.Cb[i] = uint8(i*3 + 96)
		yc.Cr[i] = uint8(i*5 + 160)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		pb, err := decodeRGBA8MaybeDownscale(yc, 1024, true)
		if err != nil {
			b.Fatal(err)
		}
		if pb.Width != 1024 || pb.Height != 1024 {
			b.Fatalf("got %dx%d", pb.Width, pb.Height)
		}
	}
}
