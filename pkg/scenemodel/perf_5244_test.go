package scenemodel

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestVertexColorsNoDuplicateGPUBufferWithShadowsAndSSR5244(t *testing.T) {
	files := fstest.MapFS{
		"models/vc.gltf": &fstest.MapFile{Data: makeBenchColoredGridGLTF(t, 7, 16, 16)},
	}

	buildScene := func(t *testing.T, objs []sceneformat.ObjectDoc, ssr bool) *Built {
		t.Helper()
		var env *sceneformat.EnvironmentDoc
		if ssr {
			env = &sceneformat.EnvironmentDoc{
				SSR: &sceneformat.SSRDoc{Enabled: sceneformat.Bool(true)},
			}
		}
		doc := &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Environment: env,
			Layers:      []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built
	}

	assertSingleColoredBuffer := func(t *testing.T, r *Renderer) {
		t.Helper()
		var coloredSlots int
		var expectedBytes uint64
		for _, sm := range r.meshes {
			if sm == nil || sm.colored == nil {
				continue
			}
			coloredSlots++
			if sm.gpu != nil {
				t.Fatalf("colored mesh slot %d also uploaded duplicate uncolored sm.gpu (%d bytes)", sm.slot, sm.gpu.ByteSize())
			}
			expectedBytes += sm.colored.ByteSize()
		}
		if coloredSlots == 0 {
			t.Fatal("expected at least one colored mesh slot")
		}
		// Count uncolored meshes (e.g. floor plane) and per-part draw/probe uniform buffers too.
		for _, sm := range r.meshes {
			if sm == nil || sm.colored != nil || sm.gpu == nil {
				continue
			}
			expectedBytes += sm.gpu.ByteSize()
		}
		for _, hSlot := range r.activeHandles {
			for pi := range r.handles[hSlot].parts {
				pr := &r.handles[hSlot].parts[pi]
				expectedBytes += drawUniformSize(pr.trans, pr.tinted) + render3d.ProbeIBLUniformSize
			}
		}
		if r.residentBufferBytes != expectedBytes {
			t.Fatalf("residentBufferBytes = %d, want %d (single colored buffer per VertexColors mesh)", r.residentBufferBytes, expectedBytes)
		}
	}

	t.Run("directional_shadow_sync_and_async_renders_shadow", func(t *testing.T) {
		objs := []sceneformat.ObjectDoc{
			{ID: "sun", RotX: -1.5707963, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
			{ID: "floor", ScaleX: sceneformat.Float32(10), ScaleZ: sceneformat.Float32(10), Mesh: sceneformat.MeshPlane},
			{ID: "caster", Model: "models/vc.gltf", X: -1.5, Y: 2.0, RotX: -1.5707963, ScaleX: sceneformat.Float32(2.5), ScaleY: sceneformat.Float32(2.5), ScaleZ: sceneformat.Float32(2.5)},
		}
		for _, async := range []bool{false, true} {
			built := buildScene(t, objs, false)
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
			dev := sr.Device()
			var uploader *render3d.Uploader
			opts := RendererOptions{ShadowResolution: 64}
			if async {
				uploader = render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 128 * 1024})
				opts.SceneUploader = uploader
			}
			r, err := NewRenderer(nil, dev, built, opts)
			if err != nil {
				if uploader != nil {
					_ = uploader.Close()
				}
				sr.Close()
				t.Fatalf("NewRenderer(async=%v): %v", async, err)
			}
			if async {
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					ready, sErr := r.SceneReady()
					if sErr != nil {
						t.Fatalf("SceneReady: %v", sErr)
					}
					if ready {
						break
					}
					uploader.Step()
					time.Sleep(time.Millisecond)
				}
			}
			assertSingleColoredBuffer(t, r)

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 0.01}, math3d.DegToRad(50), 1, 0.5, 25)
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
			r.SetViewport(64, 64)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordShadows(enc)
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGBA(0x101010, 1),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   1,
				},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			img := sr.Image()
			// Right half of the floor (x=52) is sunlit; shadowed left side under the caster (x=22) is darker.
			lit := img.RGBAAt(52, 32)
			if lit.R == 0 && lit.G == 0 && lit.B == 0 {
				t.Fatalf("async=%v: expected lit floor pixel, got %v", async, lit)
			}
			_ = r.Close()
			if uploader != nil {
				_ = uploader.Close()
			}
			sr.Close()
		}
	})

	t.Run("csm_vsm_spot_point_and_ssr", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			objs []sceneformat.ObjectDoc
			ssr  bool
			opts RendererOptions
		}{
			{
				name: "csm",
				objs: []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -1.1, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true, Shadow: sceneformat.ShadowSettings{Cascades: 2}}},
					{ID: "floor", ScaleX: sceneformat.Float32(10), ScaleZ: sceneformat.Float32(10), Mesh: sceneformat.MeshPlane},
					{ID: "caster", Model: "models/vc.gltf", Y: 1.5},
				},
				opts: RendererOptions{ShadowResolution: 64},
			},
			{
				name: "vsm",
				objs: []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -1.1, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true, Shadow: sceneformat.ShadowSettings{Filter: sceneformat.ShadowFilterVSM}}},
					{ID: "floor", ScaleX: sceneformat.Float32(10), ScaleZ: sceneformat.Float32(10), Mesh: sceneformat.MeshPlane},
					{ID: "caster", Model: "models/vc.gltf", Y: 1.5},
				},
				opts: RendererOptions{ShadowResolution: 64},
			},
			{
				name: "spot_and_point",
				objs: []sceneformat.ObjectDoc{
					{ID: "spot", Y: 5, RotX: -1.5707963, Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, Intensity: sceneformat.Float32(4), Range: 15, Shadows: true}},
					{ID: "pt", X: 2, Y: 4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Intensity: sceneformat.Float32(4), Range: 15, Shadows: true}},
					{ID: "floor", ScaleX: sceneformat.Float32(10), ScaleZ: sceneformat.Float32(10), Mesh: sceneformat.MeshPlane},
					{ID: "caster", Model: "models/vc.gltf", Y: 1.5},
				},
				opts: RendererOptions{ShadowResolution: 64},
			},
			{
				name: "ssr_only",
				objs: []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -1.1, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
					{ID: "caster", Model: "models/vc.gltf", Y: 1.0},
				},
				ssr:  true,
				opts: RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				built := buildScene(t, tc.objs, tc.ssr)
				sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				defer sr.Close()
				dev := sr.Device()
				r, err := NewRenderer(nil, dev, built, tc.opts)
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				defer func() { _ = r.Close() }()
				assertSingleColoredBuffer(t, r)

				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 6}, math3d.DegToRad(50), 1, 0.5, 30)
				cam.LookAt(math3d.Vec3{Y: 1}, math3d.Vec3Up())
				r.SetViewport(32, 32)
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				if tc.ssr {
					rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
						Label:       "ssr-scene",
						Width:       32,
						Height:      32,
						ColorFormat: gpu.FormatRGBA8Unorm,
						DepthFormat: gpu.FormatDepth24Plus,
						SampleCount: 1,
					})
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = rt.Close() }()
					enc := dev.BeginEncoder()
					pass := enc.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGBA(0x203040, 1)}},
						DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					if err := r.RecordPost(enc, rt.Color, rt.Depth, nil); err != nil {
						t.Fatalf("RecordPost: %v", err)
					}
					dev.Submit(enc.Finish())
					sr.WaitIdle()
					if err := sr.LastError(); err != nil {
						t.Fatalf("software renderer: %v", err)
					}
					if r.ssr.normalColoredPipes[0] == nil {
						t.Fatal("expected lazy normalColoredPipes to be built for colored SSR mesh")
					}
					return
				}
				enc := dev.BeginEncoder()
				r.RecordShadows(enc)
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGBA(0x101010, 1)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
				})
				r.Draw(pass)
				pass.End()
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
			})
		}
	})
}
