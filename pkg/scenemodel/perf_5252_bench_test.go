package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func makeLargePackedTestGLB(tb testing.TB, imgSize int) ([]byte, []byte) {
	tb.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, imgSize, imgSize))
	for y := range imgSize {
		for x := range imgSize {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x*7 + y*13) & 0xff),
				G: uint8((x*11 ^ y*5) & 0xff),
				B: uint8((x*3 + y*17) & 0xff),
				A: 255,
			})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		tb.Fatal(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		tb.Fatal(err)
	}
	return jpgBuf.Bytes(), pngBuf.Bytes()
}

func BenchmarkBuildInstancedSkinned50(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 24)
	assets := NewAssets(fstest.MapFS{})
	assets.models["models/hero.glb"] = doc
	scene := makeRepeatedInstancesScene("models/hero.glb", 50)

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, 50)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 50 {
			b.Fatalf("drawables = %d, want 50", len(built.Drawables))
		}
	}
}

func BenchmarkBuildInstancedSkinnedSingleSet50(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 24)
	prim := &doc.Meshes[0].Primitives[0]
	// Normalize weights and keep single skinning set (standard glTF character export).
	prim.Joints = prim.Joints[:1]
	prim.Weights = prim.Weights[:1]
	for i := range prim.Weights0 {
		prim.Weights0[i] = math3d.Vec4{X: 0.5, Y: 0.25, Z: 0.15, W: 0.1}
	}
	scene := makeRepeatedInstancesScene("models/hero.glb", 50)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		assets := NewAssets(fstest.MapFS{})
		assets.models["models/hero.glb"] = doc
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 50 {
			b.Fatalf("drawables = %d, want 50", len(built.Drawables))
		}
	}
}

func BenchmarkBuildInstancedSkinnedMorph50(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 24)
	prim := &doc.Meshes[0].Primitives[0]
	nVerts := len(prim.Positions)
	deltas := make([]math3d.Vec3, nVerts)
	for i := range deltas {
		deltas[i] = math3d.Vec3{Y: 0.05}
	}
	prim.Targets = []gltf.MorphTarget{{Positions: deltas}}
	doc.Meshes[0].Weights = []float32{0}

	assets := NewAssets(fstest.MapFS{})
	assets.models["models/hero_morph.glb"] = doc
	scene := makeRepeatedInstancesScene("models/hero_morph.glb", 50)

	warm, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		b.Fatal(err)
	}
	assertBuiltHasTangents(b, warm, 50)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 50 {
			b.Fatalf("drawables = %d, want 50", len(built.Drawables))
		}
	}
}

func BenchmarkBuildKeepImagesPacked(b *testing.B) {
	jpgBytes, pngBytes := makeLargePackedTestGLB(b, 256)
	doc := makeNormalMappedSkinnedDoc(b, 16, 12)
	// Replace embedded 4x4 PNG with realistic ~100KB JPEG + ~200KB PNG in one GLB buffer.
	buf := make([]byte, 0, len(jpgBytes)+len(pngBytes))
	buf = append(buf, jpgBytes...)
	pngOff := len(buf)
	buf = append(buf, pngBytes...)
	doc.Buffers = []gltf.Buffer{{Data: buf, ByteLength: len(buf)}}
	doc.BufferViews = []gltf.BufferView{
		{Buffer: 0, ByteOffset: 0, ByteLength: len(jpgBytes)},
		{Buffer: 0, ByteOffset: pngOff, ByteLength: len(pngBytes)},
	}
	doc.Images = []gltf.Image{
		{Name: "albedo", MimeType: "image/jpeg", BufferView: 0},
		{Name: "normal", MimeType: "image/png", BufferView: 1},
	}
	doc.Textures = []gltf.Texture{
		{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1},
		{Source: 1, Sampler: -1, BasisSource: -1, WebPSource: -1},
	}
	doc.Materials[0].BaseColorTexture = &gltf.TextureRef{TextureIndex: 0}
	doc.Materials[0].NormalTexture = &gltf.TextureRef{TextureIndex: 1, Scale: 1}

	fsys := fstest.MapFS{
		"materials/wall.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Wall\ntexture: textures/wall.jpg\n")},
		"textures/wall.jpg":            {Data: jpgBytes},
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "models/hero.glb"},
				{ID: "wall", Mesh: "box", Material: "materials/wall.material.yaml"},
			},
		}},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		assets := NewAssets(fsys).KeepImagesPacked()
		assets.models["models/hero.glb"] = doc
		built, err := Build(scene, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 2 {
			b.Fatalf("drawables = %d, want 2", len(built.Drawables))
		}
	}
}
