package scenemodel

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRendererParticles3DSetAfterPrepareReportsUploadFailure covers emitters SetParticles3D sets between Prepare and a draw call: the draw call uploads them and has no error result, so a failed upload must reach the next PrepareScene (or CaptureFrame) instead of being dropped.
func TestRendererParticles3DSetAfterPrepareReportsUploadFailure(t *testing.T) {
	const width, height = 64, 48
	fov := float32(45)
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "ParticlesSyncError",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Y: 1, PosZ: 4, Camera: &sceneformat.Camera3DDoc{FOV: &fov, Current: true}},
				{ID: "floor", Mesh: "plane"},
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
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(width, height)
	cam, ok := built.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("missing active camera")
	}

	limit := sr.Device().Limits().MaxBufferSize
	if limit == 0 {
		t.Skip("software device reports no buffer size limit")
	}
	newEmitter := func(maxParticles int) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 1},
			MaxParticles: maxParticles,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			SizeMin:      0.2,
			SizeMax:      0.2,
			Color:        core.RGBA(0xff8800, 1),
			Blend:        particles.BlendAlpha,
			Seed:         7,
		})
		e.Burst(4)
		return e
	}
	// The renderer sizes an external emitter's instance buffer for MaxParticles, so this one cannot get a buffer and its upload fails.
	tooBig := newEmitter(int(limit/particles.ParticleInstanceStride) + 1)
	good := newEmitter(64)

	desc := gpu.RenderPassDesc{
		Label:            "particles3d.sync",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x080808)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	}
	recordScene := func() {
		t.Helper()
		enc := sr.Device().BeginEncoder()
		r.RecordScene(enc, desc)
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("RecordScene: %v", err)
		}
	}
	draw := func() {
		t.Helper()
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(desc)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("Draw: %v", err)
		}
	}
	wantUploadErr := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("error = nil, want the failed particles3d buffer upload")
		}
		if !strings.Contains(err.Error(), "particles3d buffer") {
			t.Fatalf("error = %v, want the failed particles3d buffer upload", err)
		}
	}

	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	r.SetParticles3D(tooBig)
	recordScene()
	draw()
	// Clearing the list makes the next PrepareScene's own upload succeed, so only the recorded failure can make it return an error.
	r.SetParticles3D()
	stats, err := r.PrepareScene(cam)
	wantUploadErr(err)
	if stats.Particles != 0 {
		t.Fatalf("stats.Particles = %d with the failure, want 0 for the cleared list", stats.Particles)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after the failure was reported: %v", err)
	}

	// A list set after a failed one is uploaded by the next draw call rather than waiting for Prepare.
	r.SetParticles3D(tooBig)
	draw()
	r.SetParticles3D(good)
	draw()
	if len(r.particleDraws) != 1 {
		t.Fatalf("particle draws = %d after setting a valid emitter, want 1", len(r.particleDraws))
	}
	if _, err := r.PrepareScene(cam); err == nil {
		t.Fatal("PrepareScene error = nil, want the earlier failed upload")
	}

	if !render3d.FrameCaptureEnabled() {
		return
	}
	// Slot 0 already holds the valid emitter's buffer, which the renderer reuses, so the oversized emitter goes to a slot that still needs one.
	r.SetParticles3D(good, tooBig)
	_, err = r.CaptureFrame(desc, width, height, render3d.FrameCaptureOptions{})
	wantUploadErr(err)
	r.SetParticles3D()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after CaptureFrame returned the failure: %v", err)
	}
}
