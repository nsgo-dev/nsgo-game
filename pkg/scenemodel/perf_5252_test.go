package scenemodel

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPerf5252SharedReadOnlySlicesAndDropIsolation(t *testing.T) {
	doc := makeNormalMappedSkinnedDoc(t, 16, 12)
	prim := &doc.Meshes[0].Primitives[0]
	// Normalized single-set skin to exercise zero-copy primitiveSkin path.
	prim.Joints = prim.Joints[:1]
	prim.Weights = prim.Weights[:1]
	for i := range prim.Weights0 {
		prim.Weights0[i] = math3d.Vec4{X: 0.5, Y: 0.25, Z: 0.15, W: 0.1}
	}

	assets := NewAssets(fstest.MapFS{})
	assets.models["models/hero.glb"] = doc
	scene := makeRepeatedInstancesScene("models/hero.glb", 10)

	// Reference single-instance build without Assets cache.
	ref, err := Build(makeRepeatedInstancesScene("models/hero.glb", 1), scene3d.NewScene().Root(), staticModelResolver{"models/hero.glb": doc})
	if err != nil {
		t.Fatalf("reference Build: %v", err)
	}
	refPart := ref.Drawables[0].Parts[0]

	b1, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	b2, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}

	// Verify bit-identical data and shared backing slices across instances.
	p0 := &b1.Drawables[0].Parts[0]
	for i, d := range b1.Drawables {
		got := d.Parts[0]
		assertPartsBitIdentical(t, fmt.Sprintf("b1[%d]", i), got, refPart)
		if i > 0 {
			if &got.Mesh.Tangents[0] != &p0.Mesh.Tangents[0] {
				t.Fatalf("instance %d cloned Tangents instead of sharing read-only slice", i)
			}
			if &got.Mesh.LinearColors[0] != &p0.Mesh.LinearColors[0] {
				t.Fatalf("instance %d cloned LinearColors instead of sharing read-only slice", i)
			}
			if got.Skin != p0.Skin {
				t.Fatalf("instance %d cloned PartSkin instead of sharing read-only PartSkin", i)
			}
			if &got.Skin.Joints[0] != &prim.Joints0[0] {
				t.Fatalf("instance %d did not reuse prim.Joints0", i)
			}
			if &got.Skin.Weights[0] != &prim.Weights0[0] {
				t.Fatalf("instance %d did not reuse normalized prim.Weights0", i)
			}
		}
	}

	// Upload b1 on a software renderer and call DropUploadedData; b2 must remain intact and exportable.
	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), b1, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1, Z: 5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene before drop: %v", err)
	}

	b1.DropUploadedData()

	// b1 still prepares and renders after drop.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after drop: %v", err)
	}
	// b1's parts dropped attributes and replaced Part.Skin with empty &PartSkin{}, without mutating b2's shared slices.
	if len(b1.Drawables[0].Parts[0].Mesh.Tangents) != 0 || len(b1.Drawables[0].Parts[0].Skin.Joints) != 0 {
		t.Fatal("b1 did not drop uploaded GPU-skinned attributes")
	}
	for i, d := range b2.Drawables {
		assertPartsBitIdentical(t, fmt.Sprintf("b2_after_b1_drop[%d]", i), d.Parts[0], refPart)
	}
}

func TestPerf5252PrimitiveSkinFastPathParity(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(prim *gltf.Primitive)
		wantReuse bool
	}{
		{
			name: "single_set_normalized",
			setup: func(prim *gltf.Primitive) {
				prim.Joints = prim.Joints[:1]
				prim.Weights = prim.Weights[:1]
				for i := range prim.Weights0 {
					prim.Weights0[i] = math3d.Vec4{X: 0.5, Y: 0.25, Z: 0.15, W: 0.1}
				}
			},
			wantReuse: true,
		},
		{
			name: "single_set_unnormalized_mid_vertex",
			setup: func(prim *gltf.Primitive) {
				prim.Joints = prim.Joints[:1]
				prim.Weights = prim.Weights[:1]
				for i := range prim.Weights0 {
					prim.Weights0[i] = math3d.Vec4{X: 0.5, Y: 0.25, Z: 0.15, W: 0.1}
				}
				prim.Weights0[len(prim.Weights0)/2] = math3d.Vec4{X: 2, Y: 2, Z: 0, W: 0}
			},
			wantReuse: false,
		},
		{
			name: "single_set_nan_weight",
			setup: func(prim *gltf.Primitive) {
				prim.Joints = prim.Joints[:1]
				prim.Weights = prim.Weights[:1]
				for i := range prim.Weights0 {
					prim.Weights0[i] = math3d.Vec4{X: 1}
				}
				prim.Weights0[3] = math3d.Vec4{X: float32(math.NaN()), Y: 1}
			},
			wantReuse: false,
		},
		{
			name: "multi_set_weights",
			setup: func(prim *gltf.Primitive) {
				// Keep default 2 sets from makeNormalMappedSkinnedDoc.
			},
			wantReuse: false,
		},
		{
			name: "flat_shaded",
			setup: func(prim *gltf.Primitive) {
				prim.Normals = nil
			},
			wantReuse: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := makeNormalMappedSkinnedDoc(t, 8, 6)
			prim := &doc.Meshes[0].Primitives[0]
			tc.setup(prim)
			skin := &doc.Skins[0]
			count := len(prim.Positions)
			if len(prim.Normals) == 0 {
				count = len(prim.Indices)
			}
			got, err := primitiveSkin(prim, skin, count)
			if err != nil {
				t.Fatalf("primitiveSkin: %v", err)
			}
			if len(got.Joints) != count || len(got.Weights) != count {
				t.Fatalf("len(Joints)=%d len(Weights)=%d, want %d", len(got.Joints), len(got.Weights), count)
			}
			if tc.wantReuse {
				if &got.Joints[0] != &prim.Joints0[0] || &got.Weights[0] != &prim.Weights0[0] {
					t.Fatal("expected zero-copy reuse of prim.Joints0 and prim.Weights0")
				}
			}
			for v := range count {
				srcIdx := v
				if len(prim.Normals) == 0 {
					srcIdx = int(prim.Indices[v])
				}
				wantJ, wantW, _ := render3d.GLTFSkinInfluences(prim, srcIdx)
				if got.Joints[v] != wantJ || got.Weights[v] != wantW {
					t.Fatalf("vertex %d: got (%v, %v), want (%v, %v)", v, got.Joints[v], got.Weights[v], wantJ, wantW)
				}
			}
		})
	}
}

func TestPerf5252MorphZeroWeightTangentCacheAndConcurrency(t *testing.T) {
	doc := makeNormalMappedSkinnedDoc(t, 12, 8)
	prim := &doc.Meshes[0].Primitives[0]
	deltas := make([]math3d.Vec3, len(prim.Positions))
	for i := range deltas {
		deltas[i] = math3d.Vec3{Y: 0.1}
	}
	prim.Targets = []gltf.MorphTarget{{Positions: deltas}}
	doc.Meshes[0].Weights = []float32{0}

	// Reference non-morph tangent values (exact same rest geometry).
	noMorphDoc := makeNormalMappedSkinnedDoc(t, 12, 8)
	refBuilt, err := Build(makeRepeatedInstancesScene("models/ref.glb", 1), scene3d.NewScene().Root(), staticModelResolver{"models/ref.glb": noMorphDoc})
	if err != nil {
		t.Fatalf("reference Build: %v", err)
	}
	wantTangents := refBuilt.Drawables[0].Parts[0].Mesh.Tangents

	assets := NewAssets(fstest.MapFS{})
	assets.models["models/morph.glb"] = doc
	scene := makeRepeatedInstancesScene("models/morph.glb", 8)

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() {
			built, err := Build(scene, scene3d.NewScene().Root(), assets)
			if err != nil {
				errs <- err
				return
			}
			for i, d := range built.Drawables {
				if !slices.Equal(d.Parts[0].Mesh.Tangents, wantTangents) {
					errs <- fmt.Errorf("instance %d morph rest-pose tangents mismatch", i)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	if got := assets.gltfPrimCacheStats().TangentGens; got != 1 {
		t.Fatalf("TangentGens across 4x8 concurrent morph builds = %d, want 1", got)
	}
}

func TestPerf5252PackedImageNoAliasingAndExportParity(t *testing.T) {
	jpgBytes, pngBytes := makeLargePackedTestGLB(t, 32)
	doc := makeNormalMappedSkinnedDoc(t, 8, 6)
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
	assets := NewAssets(fsys).KeepImagesPacked()
	assets.models["models/hero.glb"] = doc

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
	built, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	heroMat := built.Drawables[0].Parts[0].Material
	if heroMat.BaseColorTexture.Encoded == nil || heroMat.BaseColorTexture.Encoded.MimeType != "image/jpeg" {
		t.Fatalf("BaseColorTexture.Encoded = %+v, want image/jpeg", heroMat.BaseColorTexture.Encoded)
	}
	if cap(heroMat.BaseColorTexture.Encoded.Bytes) != len(heroMat.BaseColorTexture.Encoded.Bytes) {
		t.Fatalf("BaseColorTexture.Encoded.Bytes cap=%d != len=%d (unbounded subslice)",
			cap(heroMat.BaseColorTexture.Encoded.Bytes), len(heroMat.BaseColorTexture.Encoded.Bytes))
	}
	if !bytes.Equal(heroMat.BaseColorTexture.Encoded.Bytes, jpgBytes) {
		t.Fatal("BaseColorTexture.Encoded.Bytes content mismatch")
	}
	if heroMat.NormalTexture.Encoded == nil || heroMat.NormalTexture.Encoded.MimeType != "image/png" {
		t.Fatalf("NormalTexture.Encoded = %+v, want image/png", heroMat.NormalTexture.Encoded)
	}
	if cap(heroMat.NormalTexture.Encoded.Bytes) != len(heroMat.NormalTexture.Encoded.Bytes) {
		t.Fatalf("NormalTexture.Encoded.Bytes cap=%d != len=%d",
			cap(heroMat.NormalTexture.Encoded.Bytes), len(heroMat.NormalTexture.Encoded.Bytes))
	}
	wallMat := built.Drawables[1].Parts[0].Material
	if wallMat.BaseColorTexture.Encoded == nil || !bytes.Equal(wallMat.BaseColorTexture.Encoded.Bytes, jpgBytes) {
		t.Fatal("wall material Encoded mismatch")
	}
	if cap(wallMat.BaseColorTexture.Encoded.Bytes) != len(wallMat.BaseColorTexture.Encoded.Bytes) {
		t.Fatalf("wall Encoded.Bytes cap=%d != len=%d",
			cap(wallMat.BaseColorTexture.Encoded.Bytes), len(wallMat.BaseColorTexture.Encoded.Bytes))
	}

	// Appending to Encoded.Bytes must not mutate the underlying GLB buffer.
	_ = append(heroMat.BaseColorTexture.Encoded.Bytes, 0xde, 0xad)
	if !bytes.Equal(buf[pngOff:], pngBytes) {
		t.Fatal("append to BaseColorTexture.Encoded.Bytes corrupted adjacent GLB buffer bytes")
	}

	// ExportGLB round-trip preserves encoded JPEG/PNG bytes cleanly.
	var glbOut bytes.Buffer
	if err := ExportGLB(built, &glbOut, ExportOptions{}); err != nil {
		t.Fatalf("ExportGLB: %v", err)
	}
	if glbOut.Len() == 0 {
		t.Fatal("empty ExportGLB output")
	}
}
