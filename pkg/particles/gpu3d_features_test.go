package particles_test

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestGPUParticles3DGoldenSubEmitterOnDeath(t *testing.T) {
	view, proj, eyePos, camRight, camUp, _, _ := orthoTestCamera()
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
	t.Cleanup(cam.close)

	pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
		CameraLayout: cam.layout,
		Blend:        particles.BlendAlpha,
	})
	if err != nil {
		t.Fatalf("NewParticlePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	gp, err := particles.NewGPUParticles3D(nil, dev, particles.GPUParticles3DOptions{Capacity: 8})
	if err != nil {
		t.Fatalf("NewGPUParticles3D: %v", err)
	}
	t.Cleanup(func() { _ = gp.Close() })

	// Parent particle is red and lives 100ms; on death it spawns a large green child at the center.
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 4,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  100 * time.Millisecond,
		SizeMin:      2,
		SizeMax:      2,
		Color:        core.RGBA(0xff0000, 1),
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtEnd,
			Amount: 1,
			Config: particles.Emitter3DConfig{
				MaxParticles: 4,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				SizeMin:      2,
				SizeMax:      2,
				Color:        core.RGBA(0x00ff00, 1),
			},
		}},
		Seed: 1,
	})
	e.Burst(1)

	renderCenter := func() color.RGBA {
		if err := gp.Upload(e, camRight, camUp); err != nil {
			t.Fatalf("Upload: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, cam.group)
		gp.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image().RGBAAt(32, 32)
	}

	// Before death: center is red.
	if got := renderCenter(); got.R < 250 || got.G > 5 {
		t.Fatalf("before death center = %+v, want red", got)
	}

	// Advance past parent lifetime -> parent gone, green death sub-emitter renders.
	e.Step(150 * time.Millisecond)
	if e.Count() != 0 || e.TotalCount() != 1 {
		t.Fatalf("counts after death = (own=%d, total=%d), want (0, 1)", e.Count(), e.TotalCount())
	}
	if got := renderCenter(); got.G < 250 || got.R > 5 {
		t.Fatalf("after death center = %+v, want green", got)
	}
}

func TestGPUParticles3DGoldenPlaneBounce(t *testing.T) {
	view, proj, eyePos, camRight, camUp, _, _ := orthoTestCamera()
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
	t.Cleanup(cam.close)

	pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
		CameraLayout: cam.layout,
		Blend:        particles.BlendAlpha,
	})
	if err != nil {
		t.Fatalf("NewParticlePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	gp, err := particles.NewGPUParticles3D(nil, dev, particles.GPUParticles3DOptions{Capacity: 4})
	if err != nil {
		t.Fatalf("NewGPUParticles3D: %v", err)
	}
	t.Cleanup(func() { _ = gp.Close() })

	// Particle drops from y=1 toward plane y=-1 and bounces back up above y=0 into the upper half of the frame.
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Y: 1},
		Direction:    math3d.Vec3{Y: -1},
		SpeedMin:     4,
		SpeedMax:     4,
		MaxParticles: 4,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		SizeMin:      0.8,
		SizeMax:      0.8,
		Color:        core.RGBA(0x00ffff, 1),
		Colliders: []particles.Collider3D{
			particles.PlaneCollider3D(math3d.Vec3{Y: -1}, math3d.Vec3Up(), 1.0, 0),
		},
	})
	e.Burst(1)
	for range 10 {
		e.Step(100 * time.Millisecond) // 0.5s down to y=-1, 0.5s back up to y=+1
	}

	if err := gp.Upload(e, camRight, camUp); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, cam.group)
	gp.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	// Ortho [-2,2] maps y=+1 to pixel row 16 (top quarter), y=-1 to row 48.
	wantRGBA(t, sr.Image(), 32, 16, color.RGBA{R: 0, G: 255, B: 255, A: 255}, 4)
	wantRGBA(t, sr.Image(), 32, 48, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 4)
}

func TestGPUParticles3DGoldenAttractor(t *testing.T) {
	view, proj, eyePos, camRight, camUp, _, _ := orthoTestCamera()
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
	t.Cleanup(cam.close)

	pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
		CameraLayout: cam.layout,
		Blend:        particles.BlendAlpha,
	})
	if err != nil {
		t.Fatalf("NewParticlePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	gp, err := particles.NewGPUParticles3D(nil, dev, particles.GPUParticles3DOptions{Capacity: 4})
	if err != nil {
		t.Fatalf("NewGPUParticles3D: %v", err)
	}
	t.Cleanup(func() { _ = gp.Close() })

	// Start particle at x=-1, strong attractor at x=+1 pulls it into the right half of the viewport.
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{X: -1},
		MaxParticles: 4,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		SizeMin:      1.0,
		SizeMax:      1.0,
		Color:        core.RGBA(0xffaa00, 1),
		Attractors: []particles.Attractor3D{
			particles.SphereAttractor3D(math3d.Vec3{X: 1}, 5, 16, 0),
		},
	})
	e.Burst(1)
	for range 5 {
		e.Step(100 * time.Millisecond)
	}
	if !(e.Particle(0).Position.X > 0.5) {
		t.Fatalf("attractor did not pull particle right: pos=%v", e.Particle(0).Position)
	}

	if err := gp.Upload(e, camRight, camUp); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, cam.group)
	gp.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	// Left side at x=-1 (pixel x=16) should now be empty; right side near x=+1 (pixel x=48) is orange.
	wantRGBA(t, sr.Image(), 16, 32, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 4)
	gotRight := sr.Image().RGBAAt(48, 32)
	if gotRight.R < 240 || gotRight.G < 150 {
		t.Fatalf("expected attracted particle on right side, got pixel (48,32)=%+v", gotRight)
	}
}

func TestGPUParticles3DGoldenFlipbook(t *testing.T) {
	view, proj, eyePos, camRight, camUp, _, _ := orthoTestCamera()
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
	t.Cleanup(cam.close)

	// Build a 2x2 flipbook atlas texture (8x8 RGBA):
	// Frame 0 (TL): Red, Frame 1 (TR): Green, Frame 2 (BL): Blue, Frame 3 (BR): Yellow.
	atlas := image.NewRGBA(image.Rect(0, 0, 8, 8))
	quadColors := [4]color.RGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 255},
		{R: 0, G: 0, B: 255, A: 255},
		{R: 255, G: 255, B: 0, A: 255},
	}
	for y := range 8 {
		for x := range 8 {
			q := (y/4)*2 + (x / 4)
			atlas.SetRGBA(x, y, quadColors[q])
		}
	}

	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:  "flipbook atlas",
		Width:  8,
		Height: 8,
		Format: gpu.FormatRGBA8Unorm,
		Usage:  gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	dev.WriteTextureRGBA(tex, 0, 0, atlas)

	samp, err := dev.CreateSampler(nil, gpu.SamplerDesc{
		MinFilter: gpu.FilterNearest,
		MagFilter: gpu.FilterNearest,
	})
	if err != nil {
		t.Fatalf("CreateSampler: %v", err)
	}
	t.Cleanup(func() { _ = samp.Close() })

	texLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc tex: %v", err)
	}
	t.Cleanup(func() { _ = texLayout.Close() })

	texGroup, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout: texLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex},
			{Binding: 1, Sampler: samp},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc tex: %v", err)
	}
	t.Cleanup(func() { _ = texGroup.Close() })

	pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
		CameraLayout:  cam.layout,
		TextureLayout: texLayout,
		Blend:         particles.BlendAlpha,
		Flipbook:      true,
	})
	if err != nil {
		t.Fatalf("NewParticlePipeline flipbook: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	gp, err := particles.NewGPUParticles3D(nil, dev, particles.GPUParticles3DOptions{
		Capacity: 4,
		Flipbook: true,
	})
	if err != nil {
		t.Fatalf("NewGPUParticles3D flipbook: %v", err)
	}
	t.Cleanup(func() { _ = gp.Close() })

	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 4,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		SizeMin:      2,
		SizeMax:      2,
		Color:        core.RGBA(0xffffff, 1),
		Flipbook:     particles.Flipbook3D{Columns: 2, Rows: 2, FPS: 2, Loop: true},
	})
	e.Burst(1)

	for frame, want := range quadColors {
		if frame > 0 {
			e.Step(500 * time.Millisecond) // 1 frame at 2 FPS
		}
		if err := gp.Upload(e, camRight, camUp); err != nil {
			t.Fatalf("Upload frame %d: %v", frame, err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, cam.group)
		pass.SetBindGroup(1, texGroup)
		gp.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer frame %d: %v", frame, err)
		}
		wantRGBA(t, sr.Image(), 32, 32, want, 6)
	}
}

func TestGPUParticles3DGoldenMeshParticlesAndTrails(t *testing.T) {
	view, proj, eyePos, camRight, camUp, camPos, _ := orthoTestCamera()

	t.Run("mesh_particles", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
		t.Cleanup(cam.close)

		pipe, err := particles.NewMeshParticlePipeline(nil, dev, particles.MeshParticlePipelineOptions{
			CameraLayout: cam.layout,
			DepthFormat:  gpu.FormatDepth24Plus,
			DepthWrite:   true,
			Blend:        particles.BlendAlpha,
		})
		if err != nil {
			t.Fatalf("NewMeshParticlePipeline: %v", err)
		}
		t.Cleanup(func() { _ = pipe.Close() })

		// Front-facing unit square mesh with +Z normals.
		mesh := particles.MeshData3D{
			Positions: []math3d.Vec3{
				{X: -0.5, Y: -0.5, Z: 0},
				{X: 0.5, Y: -0.5, Z: 0},
				{X: 0.5, Y: 0.5, Z: 0},
				{X: -0.5, Y: 0.5, Z: 0},
			},
			Normals: []math3d.Vec3{
				{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
		mp, err := particles.NewGPUMeshParticles3D(nil, dev, mesh, particles.GPUMeshParticles3DOptions{Capacity: 4})
		if err != nil {
			t.Fatalf("NewGPUMeshParticles3D: %v", err)
		}
		t.Cleanup(func() { _ = mp.Close() })

		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: -1},
			MaxParticles: 4,
			LifetimeMin:  time.Hour,
			SizeMin:      1.2,
			SizeMax:      1.2,
			Color:        core.RGBA(0xff0000, 1),
		})
		e.Burst(1)
		e.Position = math3d.Vec3{X: 1}
		e.Color = core.RGBA(0x0000ff, 1)
		e.Burst(1)

		if err := mp.Upload(e); err != nil {
			t.Fatalf("Upload mesh particles: %v", err)
		}
		if mp.Count() != 2 {
			t.Fatalf("mesh particle count = %d, want 2", mp.Count())
		}

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, cam.group)
		mp.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer mesh particles: %v", err)
		}

		img := sr.Image()
		// Left mesh instance at x=-1 (pixel x=16) is shaded red; right at x=+1 (pixel x=48) is shaded blue; center (32) is black.
		left := img.RGBAAt(16, 32)
		right := img.RGBAAt(48, 32)
		if left.R < 100 || left.B > 10 {
			t.Fatalf("left mesh particle pixel = %+v, want shaded red", left)
		}
		if right.B < 100 || right.R > 10 {
			t.Fatalf("right mesh particle pixel = %+v, want shaded blue", right)
		}
		wantRGBA(t, img, 32, 32, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 4)
	})

	for _, mode := range []particles.Trail3DMode{particles.Trail3DRibbon, particles.Trail3DTube} {
		t.Run("trails_"+mode.String(), func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
			t.Cleanup(cam.close)

			pipe, err := particles.NewTrail3DPipeline(nil, dev, particles.Trail3DPipelineOptions{
				CameraLayout: cam.layout,
				Blend:        particles.BlendAlpha,
			})
			if err != nil {
				t.Fatalf("NewTrail3DPipeline: %v", err)
			}
			t.Cleanup(func() { _ = pipe.Close() })

			gt, err := particles.NewGPUParticleTrails3D(nil, dev, particles.GPUParticleTrails3DOptions{Capacity: 64})
			if err != nil {
				t.Fatalf("NewGPUParticleTrails3D: %v", err)
			}
			t.Cleanup(func() { _ = gt.Close() })

			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Position:     math3d.Vec3{X: -1.5},
				Direction:    math3d.Vec3Right(),
				SpeedMin:     3,
				SpeedMax:     3,
				MaxParticles: 4,
				LifetimeMin:  5 * time.Second,
				LifetimeMax:  5 * time.Second,
				Trail: &particles.Trail3DConfig{
					Mode:           mode,
					MaxPoints:      16,
					Lifetime:       2 * time.Second,
					Width:          0.6,
					RadialSegments: 6,
					Color:          core.RGBA(0x00ff88, 1),
				},
			})
			e.Burst(1)
			for range 10 {
				e.Step(100 * time.Millisecond) // sweeps from x=-1.5 to x=+1.5 across center (0,0,0)
			}

			if err := gt.Upload(e, camPos, camRight, camUp); err != nil {
				t.Fatalf("Upload trails: %v", err)
			}
			if gt.VertexCount() == 0 {
				t.Fatal("uploaded trail VertexCount = 0")
			}

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x000000),
				}},
			})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(0, cam.group)
			gt.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer trails: %v", err)
			}

			// Trail crosses the horizontal centerline (32, 32) in green-cyan.
			wantRGBA(t, sr.Image(), 32, 32, color.RGBA{R: 0, G: 255, B: 136, A: 255}, 6)
			wantRGBA(t, sr.Image(), 32, 4, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 4)
		})
	}
}
