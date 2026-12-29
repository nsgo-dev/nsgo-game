package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func encodeTestPNG5268(t testing.TB, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestJPEG5268(t testing.TB, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gpuTextureDimsFor(t *testing.T, r *Renderer, tex *Texture, srgb bool) (uint32, uint32) {
	t.Helper()
	key := makeTextureResKey(tex, srgb)
	st, ok := r.textures[key]
	if !ok || st == nil || st.gpu == nil {
		t.Fatalf("GPU texture not found for %q (key maxDim=%d)", tex.Name, key.maxDim)
	}
	return st.gpu.Width(), st.gpu.Height()
}

// TestTextureMaxDimPrecedenceAndModes verifies global Assets.MaxTextureDimension,
// per-model / per-image Assets.MaxTextureDimensionFor overrides (both smaller
// and larger than global cap, plus <= 0 fallback and nil clear), and parity
// across eager decode, KeepImagesPacked unpackAhead, and SceneUploader streaming.
func TestTextureMaxDimPrecedenceAndModes(t *testing.T) {
	img512A := encodeTestJPEG5268(t, 512, 512, color.RGBA{R: 210, G: 90, B: 60, A: 255})
	img512Norm := encodeTestPNG5268(t, 512, 512, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
	img512B := encodeTestJPEG5268(t, 512, 512, color.RGBA{R: 60, G: 170, B: 100, A: 255})
	img512C := encodeTestJPEG5268(t, 512, 512, color.RGBA{R: 70, G: 100, B: 220, A: 255})
	sampler := map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497}

	heroGLB := perf5227MakeTexturedGridGLB(t, 10, 2, 2,
		perf5227GLBImage{bytes: img512A, mimeType: "image/jpeg", name: "hero_albedo", sampler: sampler},
		&perf5227GLBImage{bytes: img512Norm, mimeType: "image/png", name: "hero_normal", sampler: sampler},
	)
	propGLB := perf5227MakeTexturedGridGLB(t, 11, 2, 2,
		perf5227GLBImage{bytes: img512B, mimeType: "image/jpeg", name: "prop_albedo", sampler: sampler},
		nil,
	)
	fallbackGLB := perf5227MakeTexturedGridGLB(t, 12, 2, 2,
		perf5227GLBImage{bytes: img512C, mimeType: "image/jpeg", name: "fallback_albedo", sampler: sampler},
		nil,
	)

	files := fstest.MapFS{
		"models/hero.glb":     {Data: heroGLB},
		"models/prop.glb":     {Data: propGLB},
		"models/fallback.glb": {Data: fallbackGLB},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "models/hero.glb", X: -2},
				{ID: "prop", Model: "models/prop.glb", X: 0},
				{ID: "fallback", Model: "models/fallback.glb", X: 2},
			},
		}},
	}

	// Global cap = 256:
	// - hero_albedo: override LARGER than global -> 512
	// - hero_normal: override SMALLER than global -> 128
	// - prop (by modelPath): override SMALLER -> 64
	// - fallback: callback returns 0 / -1 -> inherits global 256
	callback := func(modelPath, imageName string) int {
		switch {
		case modelPath == "models/hero.glb" && imageName == "hero_albedo":
			return 512
		case modelPath == "models/hero.glb" && imageName == "hero_normal":
			return 128
		case strings.HasPrefix(modelPath, "models/prop"):
			return 64
		case modelPath == "models/fallback.glb":
			return -1
		default:
			return 0
		}
	}

	for _, mode := range []struct {
		name   string
		packed bool
		stream bool
	}{
		{name: "eager_decode", packed: false, stream: false},
		{name: "packed_unpack_ahead", packed: true, stream: false},
		{name: "packed_uploader_stream", packed: true, stream: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			assets := NewAssets(files).MaxTextureDimension(256).MaxTextureDimensionFor(callback)
			if mode.packed {
				assets.KeepImagesPacked()
			}
			built, err := Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatal(err)
			}

			heroMat := built.Drawables[0].Parts[0].Material
			propMat := built.Drawables[1].Parts[0].Material
			fallMat := built.Drawables[2].Parts[0].Material

			if got := heroMat.BaseColorTexture.MaxDimension; got != 512 {
				t.Fatalf("hero_albedo MaxDimension = %d, want 512", got)
			}
			if got := heroMat.NormalTexture.MaxDimension; got != 128 {
				t.Fatalf("hero_normal MaxDimension = %d, want 128", got)
			}
			if got := propMat.BaseColorTexture.MaxDimension; got != 64 {
				t.Fatalf("prop_albedo MaxDimension = %d, want 64", got)
			}
			if got := fallMat.BaseColorTexture.MaxDimension; got != 256 {
				t.Fatalf("fallback_albedo MaxDimension = %d, want 256", got)
			}

			if !mode.packed {
				if b := heroMat.BaseColorTexture.Image.Bounds(); b.Dx() != 512 || b.Dy() != 512 {
					t.Errorf("eager hero_albedo bounds = %dx%d, want 512x512", b.Dx(), b.Dy())
				}
				if b := heroMat.NormalTexture.Image.Bounds(); b.Dx() != 128 || b.Dy() != 128 {
					t.Errorf("eager hero_normal bounds = %dx%d, want 128x128", b.Dx(), b.Dy())
				}
				if b := propMat.BaseColorTexture.Image.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
					t.Errorf("eager prop_albedo bounds = %dx%d, want 64x64", b.Dx(), b.Dy())
				}
				if b := fallMat.BaseColorTexture.Image.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
					t.Errorf("eager fallback_albedo bounds = %dx%d, want 256x256", b.Dx(), b.Dy())
				}
			}

			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			defer sr.Close()
			opts := RendererOptions{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			}
			var u *render3d.Uploader
			if mode.stream {
				u = render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{
					BytesPerFrame:   2 << 20,
					ChunkBytes:      512 << 10,
					Workers:         2,
					MaxDecodedBytes: 16 << 20,
				})
				defer func() { _ = u.Close() }()
				opts.SceneUploader = u
			}
			r, err := NewRenderer(nil, sr.Device(), built, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if mode.stream {
				stepUntilReady5241(t, u, r.SceneReady)
			}

			checkGPU := func(label string, tex *Texture, srgb bool, want uint32) {
				t.Helper()
				w, h := gpuTextureDimsFor(t, r, tex, srgb)
				if w != want || h != want {
					t.Errorf("%s GPU dims = %dx%d, want %dx%d", label, w, h, want, want)
				}
			}
			checkGPU("hero_albedo", heroMat.BaseColorTexture, true, 512)
			checkGPU("hero_normal", heroMat.NormalTexture, false, 128)
			checkGPU("prop_albedo", propMat.BaseColorTexture, true, 64)
			checkGPU("fallback_albedo", fallMat.BaseColorTexture, true, 256)
		})
	}

	// Verify MaxTextureDimensionFor(nil) clears the callback and falls back to global cap.
	assetsCleared := NewAssets(files).MaxTextureDimension(128).MaxTextureDimensionFor(callback).MaxTextureDimensionFor(nil)
	builtCleared, err := Build(doc, scene3d.NewScene().Root(), assetsCleared)
	if err != nil {
		t.Fatal(err)
	}
	if got := builtCleared.Drawables[0].Parts[0].Material.BaseColorTexture.MaxDimension; got != 128 {
		t.Fatalf("after clearing callback, hero_albedo MaxDimension = %d, want 128", got)
	}
}

// TestTextureMaxDimDirectOverrideOnBuilt verifies callers can directly inspect
// and override Texture.MaxDimension on a Built scene before NewRenderer /
// Renderer.Add in eager decode, KeepImagesPacked unpackAhead, and SceneUploader
// streaming modes.
func TestTextureMaxDimDirectOverrideOnBuilt(t *testing.T) {
	img512 := encodeTestPNG5268(t, 512, 256, color.NRGBA{R: 180, G: 120, B: 60, A: 255})
	sampler := map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497}
	glb := perf5227MakeTexturedGridGLB(t, 20, 2, 2,
		perf5227GLBImage{bytes: img512, mimeType: "image/png", name: "banner", sampler: sampler},
		nil,
	)
	files := fstest.MapFS{"models/banner.glb": {Data: glb}}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "b", Model: "models/banner.glb"}}}},
	}

	for _, mode := range []struct {
		name   string
		packed bool
		stream bool
	}{
		{name: "eager_direct_override", packed: false, stream: false},
		{name: "packed_direct_override", packed: true, stream: false},
		{name: "stream_direct_override", packed: true, stream: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			assets := NewAssets(files)
			if mode.packed {
				assets.KeepImagesPacked()
			}
			built, err := Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatal(err)
			}
			tex := built.Drawables[0].Parts[0].Material.BaseColorTexture
			if tex.MaxDimension != 0 {
				t.Fatalf("initial MaxDimension = %d, want 0", tex.MaxDimension)
			}
			// Override directly on the Built texture before uploading.
			tex.MaxDimension = 128

			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			defer sr.Close()
			opts := RendererOptions{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			}
			var u *render3d.Uploader
			if mode.stream {
				u = render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{
					BytesPerFrame:   2 << 20,
					ChunkBytes:      512 << 10,
					Workers:         2,
					MaxDecodedBytes: 16 << 20,
				})
				defer func() { _ = u.Close() }()
				opts.SceneUploader = u
			}
			r, err := NewRenderer(nil, sr.Device(), built, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if mode.stream {
				stepUntilReady5241(t, u, r.SceneReady)
			}
			w, h := gpuTextureDimsFor(t, r, tex, true)
			if w != 128 || h != 64 {
				t.Fatalf("direct MaxDimension=128 on 512x256 -> GPU %dx%d, want 128x64", w, h)
			}
		})
	}
}

// TestTextureMaxDimDeduplication verifies that two models embedding byte-identical
// images with DIFFERENT resolved MaxDimension values do NOT collide or corrupt
// each other (preserving the higher-res user at full resolution), while two models
// with the SAME resolved MaxDimension still deduplicate to one *Texture and one
// GPU texture.
func TestTextureMaxDimDeduplication(t *testing.T) {
	sharedBytes := encodeTestJPEG5268(t, 512, 512, color.RGBA{R: 190, G: 140, B: 80, A: 255})
	sampler := map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497}

	glbHero := perf5227MakeTexturedGridGLB(t, 30, 2, 2,
		perf5227GLBImage{bytes: sharedBytes, mimeType: "image/jpeg", name: "shared", sampler: sampler}, nil)
	glbPropA := perf5227MakeTexturedGridGLB(t, 31, 2, 2,
		perf5227GLBImage{bytes: sharedBytes, mimeType: "image/jpeg", name: "shared", sampler: sampler}, nil)
	glbPropB := perf5227MakeTexturedGridGLB(t, 32, 2, 2,
		perf5227GLBImage{bytes: sharedBytes, mimeType: "image/jpeg", name: "shared", sampler: sampler}, nil)

	files := fstest.MapFS{
		"models/hero.glb":   {Data: glbHero},
		"models/prop_a.glb": {Data: glbPropA},
		"models/prop_b.glb": {Data: glbPropB},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Deliberately place prop_a BEFORE hero to prove the lower-res prop
				// never poisons the higher-res hero via digest deduplication.
				{ID: "prop_a", Model: "models/prop_a.glb", X: -2},
				{ID: "hero", Model: "models/hero.glb", X: 0},
				{ID: "prop_b", Model: "models/prop_b.glb", X: 2},
			},
		}},
	}

	for _, packed := range []bool{false, true} {
		name := "decoded"
		if packed {
			name = "packed"
		}
		t.Run(name, func(t *testing.T) {
			assets := NewAssets(files).MaxTextureDimensionFor(func(modelPath, _ string) int {
				if modelPath == "models/hero.glb" {
					return 512
				}
				return 128
			})
			if packed {
				assets.KeepImagesPacked()
			}
			built, err := Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatal(err)
			}
			texPropA := built.Drawables[0].Parts[0].Material.BaseColorTexture
			texHero := built.Drawables[1].Parts[0].Material.BaseColorTexture
			texPropB := built.Drawables[2].Parts[0].Material.BaseColorTexture

			if texPropA != texPropB {
				t.Fatalf("prop_a and prop_b with identical bytes and maxDim=128 did not deduplicate")
			}
			if texHero == texPropA {
				t.Fatalf("hero (maxDim=512) erroneously aliased prop_a (maxDim=128)")
			}

			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			defer sr.Close()
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()

			wHero, hHero := gpuTextureDimsFor(t, r, texHero, true)
			wProp, hProp := gpuTextureDimsFor(t, r, texPropA, true)
			if wHero != 512 || hHero != 512 {
				t.Errorf("hero GPU texture = %dx%d, want 512x512", wHero, hHero)
			}
			if wProp != 128 || hProp != 128 {
				t.Errorf("prop GPU texture = %dx%d, want 128x128", wProp, hProp)
			}
			// Exactly 2 distinct scene textures on GPU (hero@512 + shared prop@128).
			if len(r.textures) != 2 {
				t.Errorf("distinct GPU textures = %d, want 2", len(r.textures))
			}
		})
	}
}

// TestTextureMaxDimMaterialFiles verifies MaxTextureDimensionFor applies to
// external material-file textures (modelPath == "", imageName == project path)
// via both Assets.Image and Build material files.
func TestTextureMaxDimMaterialFiles(t *testing.T) {
	heroTex := encodeTestPNG5268(t, 256, 256, color.NRGBA{R: 220, G: 80, B: 80, A: 255})
	wallTex := encodeTestPNG5268(t, 256, 128, color.NRGBA{R: 90, G: 90, B: 180, A: 255})

	files := fstest.MapFS{
		"textures/hero.png":            {Data: heroTex},
		"textures/wall.png":            {Data: wallTex},
		"materials/hero.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/hero.png\n")},
		"materials/wall.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/wall.png\n")},
	}

	assets := NewAssets(files).MaxTextureDimension(128).MaxTextureDimensionFor(func(modelPath, imageName string) int {
		if modelPath != "" {
			t.Errorf("material-file callback got non-empty modelPath %q for %q", modelPath, imageName)
		}
		if imageName == "textures/hero.png" {
			return 256
		}
		if imageName == "textures/wall.png" {
			return 64
		}
		return 0
	})

	imgHero, err := assets.Image("textures/hero.png")
	if err != nil {
		t.Fatal(err)
	}
	if b := imgHero.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("Assets.Image hero = %dx%d, want 256x256", b.Dx(), b.Dy())
	}
	imgWall, err := assets.Image("textures/wall.png")
	if err != nil {
		t.Fatal(err)
	}
	if b := imgWall.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
		t.Fatalf("Assets.Image wall = %dx%d, want 64x32", b.Dx(), b.Dy())
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero_box", Mesh: sceneformat.MeshBox, Material: "materials/hero.material.yaml"},
				{ID: "wall_box", Mesh: sceneformat.MeshBox, Material: "materials/wall.material.yaml"},
			},
		}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	tHero := built.Drawables[0].Parts[0].Material.BaseColorTexture
	tWall := built.Drawables[1].Parts[0].Material.BaseColorTexture
	if tHero.MaxDimension != 256 {
		t.Errorf("material hero MaxDimension = %d, want 256", tHero.MaxDimension)
	}
	if tWall.MaxDimension != 64 {
		t.Errorf("material wall MaxDimension = %d, want 64", tWall.MaxDimension)
	}
	if b := tWall.Image.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
		t.Errorf("material wall bounds = %dx%d, want 64x32", b.Dx(), b.Dy())
	}
}

// TestSmoothOutlineMeshNoGeometryCopy verifies smoothOutlineMesh produces
// identical normals to render3d.SmoothOutlineNormals while sharing read-only
// Positions/UVs/Indices without mutating m.Normals.
func TestSmoothOutlineMeshNoGeometryCopy(t *testing.T) {
	pos := []math3d.Vec3{
		{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0},
		{X: 1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: -2}, {X: 1, Y: 1, Z: -2}, {X: 1, Y: 1, Z: 0},
	}
	nrm := []math3d.Vec3{
		{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		{X: 1}, {X: 1}, {X: 1}, {X: 1},
	}
	uvs := make([]math3d.Vec2, len(pos))
	idx := []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7}
	orig := render3d.Mesh{Positions: pos, Normals: nrm, UVs: uvs, Indices: idx}

	ref, err := render3d.SmoothOutlineNormals(orig)
	if err != nil {
		t.Fatal(err)
	}
	got, err := smoothOutlineMesh(orig, nil)
	if err != nil {
		t.Fatal(err)
	}
	if &got.Positions[0] != &orig.Positions[0] || &got.Indices[0] != &orig.Indices[0] {
		t.Fatalf("smoothOutlineMesh unexpectedly copied Positions or Indices")
	}
	if &got.Normals[0] == &orig.Normals[0] {
		t.Fatalf("smoothOutlineMesh aliased input Normals slice")
	}
	for i := range ref.Normals {
		if got.Normals[i] != ref.Normals[i] {
			t.Fatalf("normal[%d] = %v, want %v", i, got.Normals[i], ref.Normals[i])
		}
	}
	// Verify smoothOutlineNormalsInto reuses caller buffer with 0 allocs.
	dst := make([]math3d.Vec3, len(pos))
	reused, err := smoothOutlineNormalsInto(dst, orig, nil)
	if err != nil {
		t.Fatal(err)
	}
	if &reused[0] != &dst[0] {
		t.Fatalf("smoothOutlineNormalsInto did not reuse dst buffer")
	}
	for i := range ref.Normals {
		if reused[i] != ref.Normals[i] {
			t.Fatalf("reused normal[%d] = %v, want %v", i, reused[i], ref.Normals[i])
		}
	}
}
