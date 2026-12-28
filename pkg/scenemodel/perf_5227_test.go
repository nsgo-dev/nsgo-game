package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestCrossGLBTextureDedupSharedPointerAndGPUUpload(t *testing.T) {
	sharedJPEG := perf5227EncodeJPEG(t, 64, 7)
	sharedPNG := perf5227EncodePNG(t, 64, 11)

	glbA := perf5227MakeTexturedGridGLB(
		t, 1, 2, 2,
		perf5227GLBImage{
			bytes:    sharedJPEG,
			mimeType: "image/jpeg",
			name:     "albedo_a",
			sampler:  map[string]any{"name": "SamplerA", "magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
		},
		&perf5227GLBImage{
			bytes:    sharedPNG,
			mimeType: "image/png",
			name:     "normal_a",
		},
	)
	glbB := perf5227MakeTexturedGridGLB(
		t, 2, 2, 2,
		perf5227GLBImage{
			bytes:    sharedJPEG,
			mimeType: "image/jpeg",
			name:     "albedo_b",
			// Same filtering/wrapping as SamplerA, different debug label: must still deduplicate.
			sampler: map[string]any{"name": "SamplerB", "magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
		},
		&perf5227GLBImage{
			bytes:    sharedPNG,
			mimeType: "image/png",
			name:     "normal_b",
		},
	)
	glbC := perf5227MakeTexturedGridGLB(
		t, 3, 2, 2,
		perf5227GLBImage{
			bytes:    sharedJPEG,
			mimeType: "image/jpeg",
			name:     "albedo_c_nearest_clamp",
			// Different sampler (nearest + clamp-to-edge + no mipmaps): must NOT alias glbA/glbB.
			sampler: map[string]any{"magFilter": 9728, "minFilter": 9728, "wrapS": 33071, "wrapT": 33071},
		},
		nil,
	)

	files := fstest.MapFS{
		"models/a.glb": {Data: glbA},
		"models/b.glb": {Data: glbB},
		"models/c.glb": {Data: glbC},
	}

	docAll := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "obj_a", Model: "models/a.glb"},
				{ID: "obj_b", Model: "models/b.glb", X: 2},
				{ID: "obj_c", Model: "models/c.glb", X: 4},
			},
		}},
	}
	docOne := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "obj_a", Model: "models/a.glb"}},
		}},
	}
	docTwo := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "obj_a", Model: "models/a.glb"},
				{ID: "obj_b", Model: "models/b.glb", X: 2},
			},
		}},
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 2, Z: 5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	for _, packed := range []bool{false, true} {
		name := "decoded"
		if packed {
			name = "packed"
		}
		t.Run(name, func(t *testing.T) {
			assets := NewAssets(files)
			if packed {
				assets.KeepImagesPacked()
			}
			built, err := Build(docAll, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(built.Drawables) != 3 {
				t.Fatalf("drawables = %d, want 3", len(built.Drawables))
			}
			matA := built.Drawables[0].Parts[0].Material
			matB := built.Drawables[1].Parts[0].Material
			matC := built.Drawables[2].Parts[0].Material

			if matA.BaseColorTexture == nil || matB.BaseColorTexture == nil || matC.BaseColorTexture == nil {
				t.Fatal("missing base color textures")
			}
			if matA.BaseColorTexture != matB.BaseColorTexture {
				t.Fatalf("distinct GLBs with identical JPEG and sampler produced different *Texture pointers: %p != %p", matA.BaseColorTexture, matB.BaseColorTexture)
			}
			if matA.NormalTexture == nil || matA.NormalTexture != matB.NormalTexture {
				t.Fatalf("distinct GLBs with identical PNG normal maps produced different *Texture pointers: %p != %p", matA.NormalTexture, matB.NormalTexture)
			}
			if matC.BaseColorTexture == matA.BaseColorTexture {
				t.Fatalf("distinct sampler settings aliased to the same *Texture pointer %p", matC.BaseColorTexture)
			}
			if matC.BaseColorTexture.Sampler == matA.BaseColorTexture.Sampler || matC.BaseColorTexture.Mipmaps == matA.BaseColorTexture.Mipmaps {
				t.Fatalf("expected distinct sampler/mipmaps for C (%+v, mips=%v) vs A (%+v, mips=%v)",
					matC.BaseColorTexture.Sampler, matC.BaseColorTexture.Mipmaps,
					matA.BaseColorTexture.Sampler, matA.BaseColorTexture.Mipmaps)
			}

			// Verify ExportGLB works cleanly with shared *Texture pointers across GLBs.
			var exported bytes.Buffer
			if err := ExportGLB(built, &exported, ExportOptions{}); err != nil {
				t.Fatalf("ExportGLB: %v", err)
			}
			if exported.Len() == 0 {
				t.Fatal("ExportGLB wrote 0 bytes")
			}

			// Verify GPU upload deduplication: 2 GLBs sharing textures use the exact same
			// uploaded texture count and GPU texture bytes as 1 GLB.
			measureGPU := func(d *sceneformat.SceneDoc) (texCount int, resBytes, statBytes uint64) {
				a := NewAssets(files)
				if packed {
					a.KeepImagesPacked()
				}
				b, err := Build(d, scene3d.NewScene().Root(), a)
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				defer sr.Close()
				r, err := NewRenderer(nil, sr.Device(), b, RendererOptions{
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				defer r.Close()
				stats, err := r.PrepareScene(cam)
				if err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				return len(r.textures), r.residentTextureBytes, stats.TextureBytes
			}

			cnt1, res1, stat1 := measureGPU(docOne)
			cnt2, res2, stat2 := measureGPU(docTwo)
			if cnt1 != 2 || cnt2 != cnt1 {
				t.Fatalf("GPU texture count: 1-GLB=%d, 2-GLB=%d, want both 2", cnt1, cnt2)
			}
			if res2 != res1 || stat2 != stat1 {
				t.Fatalf("GPU texture bytes grew for duplicate embedded textures: 1-GLB (res=%d, stats=%d) vs 2-GLB (res=%d, stats=%d)",
					res1, stat1, res2, stat2)
			}
		})
	}
}

type customMapModelResolver struct {
	docs map[string]*gltf.Document
}

func (r customMapModelResolver) Model(path string) (*gltf.Document, error) {
	doc, ok := r.docs[path]
	if !ok {
		return nil, fmt.Errorf("missing model %q", path)
	}
	return doc, nil
}

func TestCrossGLBTextureDedupPerBuilderFallback(t *testing.T) {
	sharedPNG := perf5227EncodePNG(t, 32, 3)
	glbA := perf5227MakeTexturedGridGLB(t, 1, 2, 2, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)
	glbB := perf5227MakeTexturedGridGLB(t, 2, 2, 2, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)
	glbC := perf5227MakeTexturedGridGLB(t, 3, 2, 2, perf5227GLBImage{
		bytes:    sharedPNG,
		mimeType: "image/png",
		sampler:  map[string]any{"magFilter": 9728, "minFilter": 9728, "wrapS": 33071, "wrapT": 33071},
	}, nil)

	docA, err := gltf.Load(glbA, nil)
	if err != nil {
		t.Fatal(err)
	}
	docB, err := gltf.Load(glbB, nil)
	if err != nil {
		t.Fatal(err)
	}
	docC, err := gltf.Load(glbC, nil)
	if err != nil {
		t.Fatal(err)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Model: "models/a.glb"},
				{ID: "b", Model: "models/b.glb", X: 2},
				{ID: "c", Model: "models/c.glb", X: 4},
			},
		}},
	}
	res := customMapModelResolver{docs: map[string]*gltf.Document{
		"models/a.glb": docA,
		"models/b.glb": docB,
		"models/c.glb": docC,
	}}
	built, err := Build(sceneDoc, scene3d.NewScene().Root(), res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	texA := built.Drawables[0].Parts[0].Material.BaseColorTexture
	texB := built.Drawables[1].Parts[0].Material.BaseColorTexture
	texC := built.Drawables[2].Parts[0].Material.BaseColorTexture
	if texA == nil || texA != texB {
		t.Fatalf("per-builder fallback did not deduplicate identical embedded PNG: %p vs %p", texA, texB)
	}
	if texC == nil || texC == texA {
		t.Fatalf("per-builder fallback aliased distinct sampler to %p", texC)
	}
}

func TestAssetsClearAndForgetInvalidateDigestCache(t *testing.T) {
	sharedPNG := perf5227EncodePNG(t, 16, 5)
	files := fstest.MapFS{
		"models/a.glb": {Data: perf5227MakeTexturedGridGLB(t, 1, 2, 2, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)},
		"models/b.glb": {Data: perf5227MakeTexturedGridGLB(t, 2, 2, 2, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)},
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Model: "models/a.glb"},
				{ID: "b", Model: "models/b.glb", X: 2},
			},
		}},
	}
	assets := NewAssets(files)

	built1, err := Build(sceneDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	tex1 := built1.Drawables[0].Parts[0].Material.BaseColorTexture
	if tex1 != built1.Drawables[1].Parts[0].Material.BaseColorTexture {
		t.Fatal("Build 1 did not share texture across GLBs")
	}
	assets.mu.Lock()
	digestLen := len(assets.gltfTexturesByDigest)
	assets.mu.Unlock()
	if digestLen != 1 {
		t.Fatalf("gltfTexturesByDigest len = %d, want 1", digestLen)
	}

	assets.Clear()
	assets.mu.Lock()
	afterClearTex := len(assets.gltfTextures)
	afterClearDigest := len(assets.gltfTexturesByDigest)
	assets.mu.Unlock()
	if afterClearTex != 0 || afterClearDigest != 0 {
		t.Fatalf("after Clear: gltfTextures=%d, gltfTexturesByDigest=%d, want 0, 0", afterClearTex, afterClearDigest)
	}

	built2, err := Build(sceneDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}
	tex2 := built2.Drawables[0].Parts[0].Material.BaseColorTexture
	if tex2 == tex1 {
		t.Fatal("Build 2 reused texture pointer from before Clear()")
	}
	if tex2 != built2.Drawables[1].Parts[0].Material.BaseColorTexture {
		t.Fatal("Build 2 did not share texture across GLBs")
	}

	built2.DropUploadedData()
	if _, ok := tex2.Image.(*render3d.DroppedImage); !ok {
		t.Fatalf("expected tex2.Image to be *render3d.DroppedImage after DropUploadedData, got %T", tex2.Image)
	}
	assets.mu.Lock()
	afterForgetTex := len(assets.gltfTextures)
	afterForgetDigest := len(assets.gltfTexturesByDigest)
	assets.mu.Unlock()
	if afterForgetTex != 0 || afterForgetDigest != 0 {
		t.Fatalf("after DropUploadedData/forget: gltfTextures=%d, gltfTexturesByDigest=%d, want 0, 0", afterForgetTex, afterForgetDigest)
	}

	built3, err := Build(sceneDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build 3: %v", err)
	}
	tex3 := built3.Drawables[0].Parts[0].Material.BaseColorTexture
	if tex3 == tex2 {
		t.Fatal("Build 3 reused dropped texture pointer from before DropUploadedData()")
	}
	if _, ok := tex3.Image.(*render3d.DroppedImage); ok {
		t.Fatal("Build 3 returned a dropped image after forget()")
	}
	if tex3 != built3.Drawables[1].Parts[0].Material.BaseColorTexture {
		t.Fatal("Build 3 did not share texture across GLBs")
	}
}

// hookedFS wraps an fs.FS with an optional per-Open hook for concurrency tests.
type hookedFS struct {
	base   fs.FS
	onOpen func(name string)
}

func (h *hookedFS) Open(name string) (fs.File, error) {
	if h.onOpen != nil {
		h.onOpen(name)
	}
	return h.base.Open(name)
}

func TestAssetsModelConcurrentSingleflightAndParallel(t *testing.T) {
	sharedPNG := perf5227EncodePNG(t, 16, 1)
	glb0 := perf5227MakeTexturedGridGLB(t, 0, 4, 4, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)
	glb1 := perf5227MakeTexturedGridGLB(t, 1, 4, 4, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)

	t.Run("same_path_singleflight", func(t *testing.T) {
		var openCount atomic.Int32
		entered := make(chan struct{})
		release := make(chan struct{})
		var enterOnce sync.Once

		fsys := &hookedFS{
			base: fstest.MapFS{"models/same.glb": {Data: glb0}},
			onOpen: func(name string) {
				if name != "models/same.glb" {
					return
				}
				openCount.Add(1)
				enterOnce.Do(func() {
					close(entered)
					<-release
				})
			},
		}
		assets := NewAssets(fsys)

		const callers = 16
		docs := make([]*gltf.Document, callers)
		errs := make([]error, callers)
		var wg sync.WaitGroup
		wg.Add(callers)
		for i := range callers {
			go func(idx int) {
				defer wg.Done()
				docs[idx], errs[idx] = assets.Model("models/same.glb")
			}(i)
		}

		// Wait until the singleflight leader is inside Open, give peers a moment to queue on modelInflight, then release.
		<-entered
		time.Sleep(15 * time.Millisecond)
		close(release)
		wg.Wait()

		for i := range callers {
			if errs[i] != nil {
				t.Fatalf("caller %d error: %v", i, errs[i])
			}
			if docs[i] == nil || docs[i] != docs[0] {
				t.Fatalf("caller %d got %p, want shared %p", i, docs[i], docs[0])
			}
		}
		// One singleflight load opens the path twice: once for lfsContentError and once for gltf.LoadModelFS.
		if got := openCount.Load(); got != 2 {
			t.Fatalf("Open count = %d, want 2 (1 singleflight load across %d callers)", got, callers)
		}
	})

	t.Run("distinct_paths_parallel", func(t *testing.T) {
		p0Arrived := make(chan struct{})
		p1Arrived := make(chan struct{})
		var p0Once, p1Once sync.Once
		var timedOut atomic.Bool

		fsys := &hookedFS{
			base: fstest.MapFS{
				"models/p0.glb": {Data: glb0},
				"models/p1.glb": {Data: glb1},
			},
			onOpen: func(name string) {
				switch name {
				case "models/p0.glb":
					p0Once.Do(func() {
						close(p0Arrived)
						select {
						case <-p1Arrived:
						case <-time.After(5 * time.Second):
							timedOut.Store(true)
						}
					})
				case "models/p1.glb":
					p1Once.Do(func() {
						close(p1Arrived)
						select {
						case <-p0Arrived:
						case <-time.After(5 * time.Second):
							timedOut.Store(true)
						}
					})
				}
			},
		}
		assets := NewAssets(fsys)

		var wg sync.WaitGroup
		wg.Add(2)
		var err0, err1 error
		var doc0, doc1 *gltf.Document
		go func() {
			defer wg.Done()
			doc0, err0 = assets.Model("models/p0.glb")
		}()
		go func() {
			defer wg.Done()
			doc1, err1 = assets.Model("models/p1.glb")
		}()
		wg.Wait()

		if timedOut.Load() {
			t.Fatal("distinct Assets.Model calls did not execute concurrently (barrier timed out)")
		}
		if err0 != nil || err1 != nil || doc0 == nil || doc1 == nil || doc0 == doc1 {
			t.Fatalf("got (%p, %v) and (%p, %v)", doc0, err0, doc1, err1)
		}
	})

	t.Run("clear_during_inflight_prevents_stale_cache", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		var enterOnce sync.Once

		fsys := &hookedFS{
			base: fstest.MapFS{"models/slow.glb": {Data: glb0}},
			onOpen: func(name string) {
				if name == "models/slow.glb" {
					enterOnce.Do(func() {
						close(entered)
						<-release
					})
				}
			},
		}
		assets := NewAssets(fsys)

		done := make(chan *gltf.Document, 1)
		go func() {
			doc, err := assets.Model("models/slow.glb")
			if err != nil {
				t.Errorf("in-flight Model error: %v", err)
			}
			done <- doc
		}()

		<-entered
		assets.Clear()
		close(release)
		staleDoc := <-done
		if staleDoc == nil {
			t.Fatal("in-flight load returned nil")
		}

		assets.mu.Lock()
		_, cached := assets.models["models/slow.glb"]
		assets.mu.Unlock()
		if cached {
			t.Fatal("stale in-flight load repopulated assets.models after Clear()")
		}

		freshDoc, err := assets.Model("models/slow.glb")
		if err != nil {
			t.Fatalf("reload after Clear: %v", err)
		}
		if freshDoc == staleDoc {
			t.Fatal("reload after Clear returned stale document pointer")
		}
	})
}

func TestBuildParallelPrewarmAndDeterministicErrors(t *testing.T) {
	sharedPNG := perf5227EncodePNG(t, 16, 9)
	glb0 := perf5227MakeTexturedGridGLB(t, 0, 4, 4, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)
	glb1 := perf5227MakeTexturedGridGLB(t, 1, 4, 4, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)
	glb2 := perf5227MakeTexturedGridGLB(t, 2, 4, 4, perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png"}, nil)

	t.Run("build_prewarms_in_parallel_and_preserves_order", func(t *testing.T) {
		if runtime.GOMAXPROCS(0) < 2 {
			t.Skip("requires GOMAXPROCS >= 2")
		}
		var arrived atomic.Int32
		bothArrived := make(chan struct{})
		var closeOnce sync.Once
		var seen sync.Map
		var timedOut atomic.Bool

		fsys := &hookedFS{
			base: fstest.MapFS{
				"models/m0.glb": {Data: glb0},
				"models/m1.glb": {Data: glb1},
				"models/m2.glb": {Data: glb2},
			},
			onOpen: func(name string) {
				if !strings.HasSuffix(name, ".glb") {
					return
				}
				if _, loaded := seen.LoadOrStore(name, struct{}{}); loaded {
					return
				}
				if arrived.Add(1) >= 2 {
					closeOnce.Do(func() { close(bothArrived) })
					return
				}
				select {
				case <-bothArrived:
				case <-time.After(5 * time.Second):
					timedOut.Store(true)
				}
			},
		}

		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:    "obj_0",
						Model: "models/m0.glb",
						Children: []sceneformat.ObjectDoc{
							{ID: "obj_0_child", Model: "models/m1.glb", X: 1},
						},
					},
					{ID: "obj_2", Model: "models/m2.glb", X: 2},
				},
			}},
		}

		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if timedOut.Load() {
			t.Fatal("scenemodel.Build did not pre-warm distinct models concurrently")
		}
		wantOrder := []string{"obj_0", "obj_0_child", "obj_2"}
		if len(built.Drawables) != len(wantOrder) {
			t.Fatalf("drawables = %d, want %d", len(built.Drawables), len(wantOrder))
		}
		for i, want := range wantOrder {
			if built.Drawables[i].Object != want {
				t.Fatalf("drawable[%d].Object = %q, want %q", i, built.Drawables[i].Object, want)
			}
		}
	})

	t.Run("deterministic_error_order", func(t *testing.T) {
		files := fstest.MapFS{
			"models/ok.glb":      {Data: glb0},
			"models/corrupt.glb": {Data: []byte("not a valid glb")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "first_ok", Model: "models/ok.glb"},
					{ID: "first_bad", Model: "models/missing_first.glb"},
					{ID: "second_bad", Model: "models/corrupt.glb"},
					{ID: "third_bad", Model: "models/missing_last.glb"},
				},
			}},
		}
		for range 8 {
			_, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
			if err == nil {
				t.Fatal("expected Build error, got nil")
			}
			var objErr *ObjectError
			if !errors.As(err, &objErr) {
				t.Fatalf("expected *ObjectError, got %T: %v", err, err)
			}
			if objErr.Object != "first_bad" {
				t.Fatalf("ObjectError.Object = %q, want %q (err=%v)", objErr.Object, "first_bad", err)
			}
		}
	})

	t.Run("unloaded_data_layer_not_prewarmed", func(t *testing.T) {
		var openedHidden atomic.Int32
		fsys := &hookedFS{
			base: fstest.MapFS{
				"models/a.glb":      {Data: glb0},
				"models/b.glb":      {Data: glb1},
				"models/hidden.glb": {Data: glb2},
			},
			onOpen: func(name string) {
				if name == "models/hidden.glb" {
					openedHidden.Add(1)
				}
			},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			DataLayers: []sceneformat.DataLayerDoc{
				{Name: "active", State: sceneformat.DataLayerActive},
				{Name: "unloaded", State: sceneformat.DataLayerUnloaded},
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "a", Model: "models/a.glb", DataLayers: []string{"active"}},
					{ID: "b", Model: "models/b.glb", DataLayers: []string{"active"}},
					{ID: "hidden", Model: "models/hidden.glb", DataLayers: []string{"unloaded"}},
				},
			}},
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(built.Drawables) != 2 {
			t.Fatalf("drawables = %d, want 2", len(built.Drawables))
		}
		if got := openedHidden.Load(); got != 0 {
			t.Fatalf("unloaded data layer model was opened %d times during prewarm, want 0", got)
		}
	})
}
