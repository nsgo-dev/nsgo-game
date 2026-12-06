package scenemodel

import (
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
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
	for _, buf := range r.particleBuffers {
		if buf != nil {
			if !buf.Valid() {
				t.Fatal("expected GPUParticles3D buffer to be valid before Close")
			}
			allocated = append(allocated, buf)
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
	if len(r.particleBuffers) != 0 || len(r.particleEmitters) != 0 {
		t.Fatalf("renderer still holds particle slices after Close")
	}
	for i, pipe := range r.particlePipes {
		if pipe != nil {
			t.Fatalf("particlePipes[%d] not nil after Close", i)
		}
	}

	// Safe no-ops on nil and closed renderers.
	var nilRenderer *Renderer
	nilRenderer.SetParticles3D(eAdd)
	r.SetParticles3D(eAdd)
}

func TestRendererParticles3DExternalAlphaEmittersSortAcrossEmitters(t *testing.T) {
	const width, height = 96, 64
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID: "cam", PosZ: 4,
				Camera: &sceneformat.Camera3DDoc{Current: true},
			}},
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
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(width, height)
	cam, ok := built.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("missing active camera")
	}
	makeEmitter := func(z float32, seed uint64) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Z: z},
			Blend:        particles.BlendAlpha,
			MaxParticles: 1,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			SizeMin:      0.2,
			SizeMax:      0.2,
			Seed:         seed,
		})
		e.Burst(1)
		return e
	}
	near := makeEmitter(2, 1)
	far := makeEmitter(-1, 2)
	r.SetParticles3D(near, far)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if len(r.particleDrawOrder) != 2 {
		t.Fatalf("particle draw order length = %d, want 2", len(r.particleDrawOrder))
	}
	if got := r.particleEmitters[r.particleDrawOrder[0].index]; got != far {
		t.Fatalf("first alpha emitter = %p, want far emitter %p", got, far)
	}
	if got := r.particleEmitters[r.particleDrawOrder[1].index]; got != near {
		t.Fatalf("second alpha emitter = %p, want near emitter %p", got, near)
	}
}
