package scenemodel

import (
	"image/color"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererParticles3DStatsBlendsCaptureAndClose(t *testing.T) {
	const (
		width  = 96
		height = 64
	)
	fov := float32(45)
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "ParticlesStats",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "cam",
					Y:      1,
					PosZ:   4,
					Camera: &sceneformat.Camera3DDoc{FOV: &fov, Current: true},
				},
				{
					ID:   "floor",
					Mesh: "plane",
				},
			},
		}},
	}
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(width, height)
	cam, ok := built.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("missing active camera")
	}

	// Baseline stats with no particles.
	baseStats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene baseline: %v", err)
	}
	if baseStats.Particles != 0 {
		t.Fatalf("baseline Particles = %d, want 0", baseStats.Particles)
	}

	makeEmitter := func(blend particles.ParticleBlendMode, pos math3d.Vec3, count int) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     pos,
			MaxParticles: 64,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			SizeMin:      0.2,
			SizeMax:      0.2,
			Color:        core.RGBA(0xff8800, 1),
			Blend:        blend,
			Seed:         11,
		})
		if count > 0 {
			e.Burst(count)
		}
		return e
	}

	eAdd := makeEmitter(particles.BlendAdditive, math3d.Vec3{X: -0.5, Y: 1}, 5)
	eAlpha := makeEmitter(particles.BlendAlpha, math3d.Vec3{X: 0, Y: 1}, 3)
	ePremul := makeEmitter(particles.BlendPremultiplied, math3d.Vec3{X: 0.5, Y: 1}, 2)
	eEmpty := makeEmitter(particles.BlendAlpha, math3d.Vec3{Y: 1}, 0)

	// Nil entries and empty emitters must be tolerated and contribute 0 draw calls.
	r.SetParticles3D(nil, eAdd, eEmpty, eAlpha, ePremul)
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene with particles: %v", err)
	}
	const wantParticles = 5 + 3 + 2
	if stats.Particles != wantParticles {
		t.Fatalf("stats.Particles = %d, want %d", stats.Particles, wantParticles)
	}
	if stats.GPUParticles != 0 {
		t.Fatalf("stats.GPUParticles = %d, want 0 (CPU emitters)", stats.GPUParticles)
	}
	if got := stats.TransparentDraws - baseStats.TransparentDraws; got != 3 {
		t.Fatalf("added TransparentDraws = %d, want 3 (3 non-empty emitters)", got)
	}
	if got := stats.TotalDrawCalls - baseStats.TotalDrawCalls; got != 3 {
		t.Fatalf("added TotalDrawCalls = %d, want 3", got)
	}
	if got := stats.Triangles - baseStats.Triangles; got != 2*wantParticles {
		t.Fatalf("added Triangles = %d, want %d", got, 2*wantParticles)
	}
	if got := stats.Vertices - baseStats.Vertices; got != 4*wantParticles {
		t.Fatalf("added Vertices = %d, want %d", got, 4*wantParticles)
	}

	// Record via Draw, RecordScene and CaptureFrame to exercise every draw path.
	desc := gpu.RenderPassDesc{
		Label:            "particles3d.test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x080808)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, desc)
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("RecordScene error: %v", err)
	}

	enc = sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(desc)
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("Draw error: %v", err)
	}

	if render3d.FrameCaptureEnabled() {
		cf, err := r.CaptureFrame(desc, width, height, render3d.FrameCaptureOptions{})
		if err != nil {
			t.Fatalf("CaptureFrame: %v", err)
		}
		if cf == nil {
			t.Fatal("CaptureFrame returned nil frame")
		}
		foundParticleDraw := false
		for _, p := range cf.Passes {
			for _, d := range p.Draws {
				if d.Shader == "particles3d" {
					foundParticleDraw = true
				}
			}
		}
		if !foundParticleDraw {
			t.Fatal("CaptureFrame did not record any particles3d draw")
		}
	}

	// Hold references to allocated GPUParticles3D buffers so we can verify Close releases them.
	var allocated []*particles.GPUParticles3D
	for _, slot := range r.particleExtBuffers {
		if slot.gpu != nil {
			if !slot.gpu.Valid() {
				t.Fatal("expected GPUParticles3D buffer to be valid before Close")
			}
			allocated = append(allocated, slot.gpu)
		}
	}
	if len(allocated) != 3 {
		t.Fatalf("allocated GPUParticles3D buffers = %d, want 3", len(allocated))
	}

	// Clearing removes emitters from stats.
	r.SetParticles3D()
	clearedStats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene cleared: %v", err)
	}
	if clearedStats.Particles != 0 || clearedStats.TransparentDraws != baseStats.TransparentDraws {
		t.Fatalf("cleared stats = %+v, want baseline %+v", clearedStats, baseStats)
	}

	// Close releases every particle buffer and pipeline.
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for i, buf := range allocated {
		if buf.Valid() {
			t.Fatalf("GPUParticles3D buffer[%d] still valid after Renderer.Close", i)
		}
	}
	if len(r.particleExtBuffers) != 0 || len(r.particleEmitters) != 0 || len(r.particleDraws) != 0 || len(r.particleSceneDraws) != 0 {
		t.Fatalf("renderer still holds particle slices after Close")
	}
	if len(r.particlePipes) != 0 {
		t.Fatalf("particlePipes not empty after Close: %d remaining", len(r.particlePipes))
	}

	// Safe no-ops on nil and closed renderers.
	var nilRenderer *Renderer
	nilRenderer.SetParticles3D(eAdd)
	r.SetParticles3D(eAdd)
}

func TestRendererParticles3DExternalAlphaEmittersSortAcrossEmitters(t *testing.T) {
	const width, height = 64, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	renderAndCenter := func(t *testing.T, built *Built, setBefore bool, ext ...*particles.Emitter3D) (*Renderer, color.RGBA) {
		t.Helper()
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(width, height)
		if err := r.SetShading(ShadingUnlit); err != nil {
			t.Fatalf("SetShading: %v", err)
		}
		if setBefore {
			r.SetParticles3D(ext...)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
		} else {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			r.SetParticles3D(ext...)
		}
		desc := gpu.RenderPassDesc{
			Label:            "particles3d.ext.sort",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGBA(0x000000, 1)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		}
		enc := sr.Device().BeginEncoder()
		r.RecordScene(enc, desc)
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return r, sr.Image().RGBAAt(width/2, height/2)
	}

	makeEmitter := func(z float32, col core.Color, seed uint64) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Z: z},
			Blend:        particles.BlendAlpha,
			MaxParticles: 2,
			LifetimeMin:  time.Hour,
			LifetimeMax:  time.Hour,
			SizeMin:      2,
			SizeMax:      2,
			Color:        col,
			Seed:         seed,
		})
		e.Burst(1)
		return e
	}

	assertColorNear := func(t *testing.T, got, want color.RGBA, tol int) {
		t.Helper()
		diff := func(a, b uint8) int {
			d := int(a) - int(b)
			if d < 0 {
				return -d
			}
			return d
		}
		if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol {
			t.Fatalf("center pixel = %+v, want %+v (±%d)", got, want, tol)
		}
	}

	t.Run("near_first_external_alpha_pair_blends_far_to_near", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main"}}}
		built, err := Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		near := makeEmitter(2, core.RGBA(0xff0000, 0.5), 1)
		far := makeEmitter(-2, core.RGBA(0x0000ff, 1), 2)
		r, px := renderAndCenter(t, built, true, near, far)
		if len(r.particleDraws) != 2 {
			t.Fatalf("particleDraws length = %d, want 2", len(r.particleDraws))
		}
		if r.particleDraws[0].name != "particles3d[1]" || r.particleDraws[1].name != "particles3d[0]" {
			t.Fatalf("particleDraws order = [%s, %s], want [particles3d[1], particles3d[0]]", r.particleDraws[0].name, r.particleDraws[1].name)
		}
		// Far opaque blue draws before near 50% red -> purple (~128, 0, 127).
		assertColorNear(t, px, color.RGBA{R: 128, G: 0, B: 127, A: 255}, 5)
	})

	t.Run("global_depth_order_across_builtin_and_external_emitters", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/builtin.particles3d.yaml": {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 2\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
				{ID: "builtin_near", PosZ: 2, Particles3D: &sceneformat.Particles3DRef{File: "fx/builtin.particles3d.yaml"}},
			}}},
		}
		for _, setBefore := range []bool{true, false} {
			built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			bi := built.Emitter3D("builtin_near").Emitter
			bi.Color = core.RGBA(0xff0000, 0.5)
			bi.Burst(1)
			extFar := makeEmitter(-2, core.RGBA(0x0000ff, 1), 3)
			r, px := renderAndCenter(t, built, setBefore, extFar)
			if len(r.particleDraws) != 2 {
				t.Fatalf("setBefore=%v: particleDraws length = %d, want 2", setBefore, len(r.particleDraws))
			}
			if r.particleDraws[0].name != "particles3d[0]" || r.particleDraws[1].name != "builtin_near" {
				t.Fatalf("setBefore=%v: particleDraws order = [%s, %s], want [particles3d[0], builtin_near]", setBefore, r.particleDraws[0].name, r.particleDraws[1].name)
			}
			assertColorNear(t, px, color.RGBA{R: 128, G: 0, B: 127, A: 255}, 5)
		}
	})
}
