package particles_test

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const colorTestSize = 64

// colorTestRig is a software device with the orthographic test camera, a 64x64 offscreen target per format, and a texture bind group layout for the textured particle pipelines.
type colorTestRig struct {
	sr        *gpu.SoftwareRenderer
	dev       *gpu.Device
	cam       *testCameraGPU
	texLayout *gpu.BindGroupLayout
	camPos    math3d.Vec3
	camRight  math3d.Vec3
	camUp     math3d.Vec3
}

func newColorTestRig(t *testing.T) *colorTestRig {
	t.Helper()
	view, proj, eyePos, camRight, camUp, camPos, _ := orthoTestCamera()
	sr := gpu.NewSoftwareRenderer(colorTestSize, colorTestSize, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cam := newTestCameraGPU(t, nil, dev, view, proj, eyePos.Vec4(1), false)
	t.Cleanup(cam.close)
	texLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "color test tex layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	t.Cleanup(func() { _ = texLayout.Close() })
	return &colorTestRig{sr: sr, dev: dev, cam: cam, texLayout: texLayout, camPos: camPos, camRight: camRight, camUp: camUp}
}

// uniformTexture returns a bind group for a 2x2 texture of format filled with c.
func (r *colorTestRig) uniformTexture(t *testing.T, format gpu.TextureFormat, c color.RGBA) *gpu.BindGroup {
	t.Helper()
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{Label: "color test tex", Width: 2, Height: 2, Format: format, Usage: gpu.TextureSampled | gpu.TextureCopyDst})
	if err != nil {
		t.Fatalf("CreateTexture: %v", err)
	}
	t.Cleanup(func() { _ = tex.Close() })
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, c)
		}
	}
	r.dev.WriteTextureRGBA(tex, 0, 0, img)
	samp, err := r.dev.CreateSampler(nil, gpu.SamplerDesc{Label: "color test sampler"})
	if err != nil {
		t.Fatalf("CreateSampler: %v", err)
	}
	t.Cleanup(func() { _ = samp.Close() })
	group, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   "color test tex group",
		Layout:  r.texLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Texture: tex}, {Binding: 1, Sampler: samp}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	t.Cleanup(func() { _ = group.Close() })
	return group
}

// readTarget renders draw into a fresh 64x64 target of format cleared to clear and returns the target's pixels.
func (r *colorTestRig) readTarget(t *testing.T, format gpu.TextureFormat, clear core.Color, draw func(pass *gpu.RenderPass)) []byte {
	t.Helper()
	target, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:  "color test target",
		Width:  colorTestSize,
		Height: colorTestSize,
		Format: format,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture %v: %v", format, err)
	}
	t.Cleanup(func() { _ = target.Close() })
	enc := r.dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: target, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clear}},
	})
	pass.SetBindGroup(0, r.cam.group)
	draw(pass)
	pass.End()
	r.dev.Submit(enc.Finish())
	r.sr.WaitIdle()
	if err := r.sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	var (
		pixels  []byte
		readErr error
	)
	r.dev.ReadTexture(target, gpu.TextureRegion{Width: colorTestSize, Height: colorTestSize}, func(rgba []byte, err error) {
		pixels = append([]byte(nil), rgba...)
		readErr = err
	})
	r.sr.WaitIdle()
	if readErr != nil || len(pixels) != colorTestSize*colorTestSize*4 {
		t.Fatalf("ReadTexture %v: len=%d err=%v", format, len(pixels), readErr)
	}
	return pixels
}

// drawBillboards renders e's particles through a pipeline built from opts (with the rig's camera and, when texGroup is set, texture layouts) into a target of format and returns the center pixel.
func (r *colorTestRig) drawBillboards(t *testing.T, format gpu.TextureFormat, opts particles.ParticlePipelineOptions, texGroup *gpu.BindGroup, e *particles.Emitter3D, clear core.Color) color.RGBA {
	t.Helper()
	opts.CameraLayout = r.cam.layout
	opts.ColorFormat = format
	if texGroup != nil {
		opts.TextureLayout = r.texLayout
	}
	pipe, err := particles.NewParticlePipeline(nil, r.dev, opts)
	if err != nil {
		t.Fatalf("NewParticlePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	gp, err := particles.NewGPUParticles3D(nil, r.dev, particles.GPUParticles3DOptions{Capacity: 4, Flipbook: opts.Flipbook})
	if err != nil {
		t.Fatalf("NewGPUParticles3D: %v", err)
	}
	t.Cleanup(func() { _ = gp.Close() })
	if err := gp.Upload(e, r.camRight, r.camUp); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	px := r.readTarget(t, format, clear, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, r.cam.group)
		if texGroup != nil {
			pass.SetBindGroup(1, texGroup)
		}
		gp.Draw(pass)
	})
	return centerOf(px)
}

func centerOf(px []byte) color.RGBA {
	off := (colorTestSize/2*colorTestSize + colorTestSize/2) * 4
	return color.RGBA{R: px[off], G: px[off+1], B: px[off+2], A: px[off+3]}
}

func nearRGBA(got, want color.RGBA, tol uint8) bool {
	ch := func(a, b uint8) bool { return max(a, b)-min(a, b) <= tol }
	return ch(got.R, want.R) && ch(got.G, want.G) && ch(got.B, want.B)
}

func singleParticle(c core.Color, blend particles.ParticleBlendMode) *particles.Emitter3D {
	e := &particles.Emitter3D{MaxParticles: 4, LifetimeMin: time.Hour, SizeMin: 2, SizeMax: 2, Color: c, Blend: blend}
	e.Burst(1)
	return e
}

// TestParticlePipelineWritesForTargetColorSpace checks that an sRGB 0x808080 particle color, and a white particle over an sRGB 0x808080 texture, come out as 0x808080 on targets that store encoded values (RGBA8Unorm, BGRA8Unorm) and on an sRGB target, and as the linear value under LinearOutput, so particles match sprites and materials (#4558).
func TestParticlePipelineWritesForTargetColorSpace(t *testing.T) {
	r := newColorTestRig(t)
	grey := color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}
	// sRGB 0x80 decodes to 0.2158 linear, which an 8-bit unorm target stores as 55.
	linearGrey := color.RGBA{R: 55, G: 55, B: 55, A: 0xff}
	greyTex := r.uniformTexture(t, gpu.FormatRGBA8UnormSRGB, grey)
	whiteTex := r.uniformTexture(t, gpu.FormatRGBA8UnormSRGB, color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})

	type variant struct {
		name  string
		opts  particles.ParticlePipelineOptions
		tex   *gpu.BindGroup
		color core.Color
	}
	variants := []variant{
		{"solid", particles.ParticlePipelineOptions{}, nil, core.RGBA(0x808080, 1)},
		{"soft_circle", particles.ParticlePipelineOptions{SoftCircle: true}, nil, core.RGBA(0x808080, 1)},
		{"textured_tint", particles.ParticlePipelineOptions{}, whiteTex, core.RGBA(0x808080, 1)},
		{"textured_texel", particles.ParticlePipelineOptions{}, greyTex, core.RGBA(0xffffff, 1)},
		{"flipbook_texel", particles.ParticlePipelineOptions{Flipbook: true}, greyTex, core.RGBA(0xffffff, 1)},
	}
	for _, format := range []gpu.TextureFormat{gpu.FormatRGBA8Unorm, gpu.FormatBGRA8Unorm, gpu.FormatRGBA8UnormSRGB} {
		for _, v := range variants {
			for _, blend := range []particles.ParticleBlendMode{particles.BlendAlpha, particles.BlendPremultiplied} {
				t.Run(fmt.Sprintf("%v/%s/%v", format, v.name, blend), func(t *testing.T) {
					opts := v.opts
					opts.Blend = blend
					got := r.drawBillboards(t, format, opts, v.tex, singleParticle(v.color, blend), core.RGB(0x000000))
					if !nearRGBA(got, grey, 2) {
						t.Errorf("center = %+v, want %+v", got, grey)
					}
				})
			}
		}
	}
	for _, v := range variants {
		t.Run("linear_output/"+v.name, func(t *testing.T) {
			opts := v.opts
			opts.LinearOutput = true
			got := r.drawBillboards(t, gpu.FormatRGBA8Unorm, opts, v.tex, singleParticle(v.color, particles.BlendAlpha), core.RGB(0x000000))
			if !nearRGBA(got, linearGrey, 2) {
				t.Errorf("center = %+v, want linear %+v", got, linearGrey)
			}
		})
	}
}

// TestParticlePipelinePremultipliesStraightColor checks that BlendPremultiplied takes straight Color and AlphaCurve input: half-transparent red over blue blends to purple like BlendAlpha does, and a particle whose AlphaCurve reaches 0 fades to the clear color instead of staying an additive red blob (#4558).
func TestParticlePipelinePremultipliesStraightColor(t *testing.T) {
	r := newColorTestRig(t)
	whiteTex := r.uniformTexture(t, gpu.FormatRGBA8UnormSRGB, color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	variants := []struct {
		name string
		opts particles.ParticlePipelineOptions
		tex  *gpu.BindGroup
	}{
		{"solid", particles.ParticlePipelineOptions{}, nil},
		{"textured", particles.ParticlePipelineOptions{}, whiteTex},
		{"flipbook", particles.ParticlePipelineOptions{Flipbook: true}, whiteTex},
	}
	for _, v := range variants {
		t.Run(v.name+"/half_over_blue", func(t *testing.T) {
			for _, tc := range []struct {
				format gpu.TextureFormat
				want   color.RGBA
			}{
				{gpu.FormatRGBA8Unorm, color.RGBA{R: 128, G: 0, B: 128, A: 255}},
				// An sRGB target blends in linear: 0.5 red + 0.5 blue encode to 188.
				{gpu.FormatRGBA8UnormSRGB, color.RGBA{R: 188, G: 0, B: 188, A: 255}},
			} {
				opts := v.opts
				opts.Blend = particles.BlendPremultiplied
				got := r.drawBillboards(t, tc.format, opts, v.tex, singleParticle(core.RGBA(0xff0000, 0.5), particles.BlendPremultiplied), core.RGB(0x0000ff))
				if !nearRGBA(got, tc.want, 5) {
					t.Errorf("%v: center = %+v, want %+v", tc.format, got, tc.want)
				}
			}
		})
		t.Run(v.name+"/alpha_curve_fades_out", func(t *testing.T) {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				MaxParticles: 4,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				SizeMin:      2,
				SizeMax:      2,
				Color:        core.RGBA(0xff0000, 1),
				AlphaCurve:   particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
				Blend:        particles.BlendPremultiplied,
			})
			e.Burst(1)
			e.Step(995 * time.Millisecond)
			if e.Count() != 1 {
				t.Fatalf("live particles = %d, want 1 just before the end of its life", e.Count())
			}
			opts := v.opts
			opts.Blend = particles.BlendPremultiplied
			got := r.drawBillboards(t, gpu.FormatRGBA8Unorm, opts, v.tex, e, core.RGB(0x000000))
			if want := (color.RGBA{A: 255}); !nearRGBA(got, want, 3) {
				t.Errorf("center at the end of life = %+v, want the clear color %+v", got, want)
			}
		})
	}
}

// TestMeshAndTrailPipelinesPremultiplyStraightColor checks that the mesh-particle and trail pipelines also premultiply straight input under BlendPremultiplied, so it renders as BlendAlpha does over an opaque target (#4558).
func TestMeshAndTrailPipelinesPremultiplyStraightColor(t *testing.T) {
	r := newColorTestRig(t)
	blue := core.RGB(0x0000ff)

	t.Run("mesh", func(t *testing.T) {
		mesh := particles.MeshData3D{
			Positions: []math3d.Vec3{{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		}
		render := func(blend particles.ParticleBlendMode) color.RGBA {
			pipe, err := particles.NewMeshParticlePipeline(nil, r.dev, particles.MeshParticlePipelineOptions{CameraLayout: r.cam.layout, ColorFormat: gpu.FormatRGBA8Unorm, Blend: blend})
			if err != nil {
				t.Fatalf("NewMeshParticlePipeline: %v", err)
			}
			t.Cleanup(func() { _ = pipe.Close() })
			mp, err := particles.NewGPUMeshParticles3D(nil, r.dev, mesh, particles.GPUMeshParticles3DOptions{Capacity: 2})
			if err != nil {
				t.Fatalf("NewGPUMeshParticles3D: %v", err)
			}
			t.Cleanup(func() { _ = mp.Close() })
			e := particles.NewEmitter3D(particles.Emitter3DConfig{MaxParticles: 2, LifetimeMin: time.Hour, SizeMin: 2, SizeMax: 2, Color: core.RGBA(0xff0000, 0.5), Blend: blend})
			e.Burst(1)
			if err := mp.Upload(e); err != nil {
				t.Fatalf("Upload: %v", err)
			}
			return centerOf(r.readTarget(t, gpu.FormatRGBA8Unorm, blue, func(pass *gpu.RenderPass) {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(0, r.cam.group)
				mp.Draw(pass)
			}))
		}
		alpha, premul := render(particles.BlendAlpha), render(particles.BlendPremultiplied)
		if alpha.R < 40 || alpha.B < 100 {
			t.Fatalf("alpha-blended mesh particle = %+v, want shaded red over blue", alpha)
		}
		if !nearRGBA(premul, alpha, 2) {
			t.Errorf("premultiplied mesh particle = %+v, want the alpha-blended %+v", premul, alpha)
		}
	})

	t.Run("trail", func(t *testing.T) {
		render := func(blend particles.ParticleBlendMode) color.RGBA {
			pipe, err := particles.NewTrail3DPipeline(nil, r.dev, particles.Trail3DPipelineOptions{CameraLayout: r.cam.layout, ColorFormat: gpu.FormatRGBA8Unorm, Blend: blend})
			if err != nil {
				t.Fatalf("NewTrail3DPipeline: %v", err)
			}
			t.Cleanup(func() { _ = pipe.Close() })
			gt, err := particles.NewGPUParticleTrails3D(nil, r.dev, particles.GPUParticleTrails3DOptions{Capacity: 64})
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
				Blend:        blend,
				Trail:        &particles.Trail3DConfig{Mode: particles.Trail3DRibbon, MaxPoints: 16, Lifetime: 2 * time.Second, Width: 0.6, Color: core.RGBA(0xff0000, 0.5)},
			})
			e.Burst(1)
			for range 10 {
				e.Step(100 * time.Millisecond)
			}
			if err := gt.Upload(e, r.camPos, r.camRight, r.camUp); err != nil {
				t.Fatalf("Upload: %v", err)
			}
			return centerOf(r.readTarget(t, gpu.FormatRGBA8Unorm, blue, func(pass *gpu.RenderPass) {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(0, r.cam.group)
				gt.Draw(pass)
			}))
		}
		alpha, premul := render(particles.BlendAlpha), render(particles.BlendPremultiplied)
		if alpha.R < 40 || alpha.B < 40 {
			t.Fatalf("alpha-blended trail = %+v, want red over blue", alpha)
		}
		if !nearRGBA(premul, alpha, 2) {
			t.Errorf("premultiplied trail = %+v, want the alpha-blended %+v", premul, alpha)
		}
	})
}

// TestParticlePipelineVariantsHaveEntryPoints checks that every billboard, mesh and trail pipeline variant, including the generated HDR and alpha-cutoff modules and the unlit and lit mesh modules, compiles with the premultiplied and linear fragment entry points the constructors select (#4558).
func TestParticlePipelineVariantsHaveEntryPoints(t *testing.T) {
	r := newColorTestRig(t)
	for _, blend := range []particles.ParticleBlendMode{particles.BlendAlpha, particles.BlendPremultiplied} {
		for _, hdr := range []bool{false, true} {
			for _, cutoff := range []float32{0, 0.5} {
				for _, linear := range []bool{false, true} {
					for _, kind := range []string{"solid", "soft", "textured", "flipbook"} {
						opts := particles.ParticlePipelineOptions{CameraLayout: r.cam.layout, ColorFormat: gpu.FormatRGBA8Unorm, Blend: blend, HDR: hdr, AlphaCutoff: cutoff, LinearOutput: linear, SoftCircle: kind == "soft", Flipbook: kind == "flipbook"}
						if kind == "textured" || kind == "flipbook" {
							opts.TextureLayout = r.texLayout
						}
						pipe, err := particles.NewParticlePipeline(nil, r.dev, opts)
						if err != nil {
							t.Fatalf("NewParticlePipeline(%s blend=%v hdr=%v cutoff=%v linear=%v): %v", kind, blend, hdr, cutoff, linear, err)
						}
						_ = pipe.Close()
					}
				}
				for _, unlit := range []bool{false, true} {
					for _, textured := range []bool{false, true} {
						opts := particles.MeshParticlePipelineOptions{CameraLayout: r.cam.layout, ColorFormat: gpu.FormatRGBA8Unorm, Blend: blend, HDR: hdr, AlphaCutoff: cutoff, Unlit: unlit}
						if textured {
							opts.TextureLayout = r.texLayout
						}
						pipe, err := particles.NewMeshParticlePipeline(nil, r.dev, opts)
						if err != nil {
							t.Fatalf("NewMeshParticlePipeline(textured=%v unlit=%v blend=%v hdr=%v cutoff=%v): %v", textured, unlit, blend, hdr, cutoff, err)
						}
						_ = pipe.Close()
					}
				}
				pipe, err := particles.NewTrail3DPipeline(nil, r.dev, particles.Trail3DPipelineOptions{CameraLayout: r.cam.layout, ColorFormat: gpu.FormatRGBA8Unorm, Blend: blend, HDR: hdr, AlphaCutoff: cutoff})
				if err != nil {
					t.Fatalf("NewTrail3DPipeline(blend=%v hdr=%v cutoff=%v): %v", blend, hdr, cutoff, err)
				}
				_ = pipe.Close()
			}
		}
	}
	for name, src := range map[string]string{"lit": particles.ParticleMeshLitWGSL, "lit textured": particles.ParticleMeshLitTexturedWGSL} {
		entry := "fn fs_main_premul("
		if name == "lit textured" {
			entry = "fn fs_textured_premul("
		}
		if !strings.Contains(src, entry) {
			t.Errorf("%s mesh module lacks %q", name, entry)
		}
	}
}
