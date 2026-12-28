package scenemodel

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererParticlesMaterialTextureStaysSRGBInLinearOutput(t *testing.T) {
	tex := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	tex.SetNRGBA(0, 0, color.NRGBA{R: 128, G: 96, B: 64, A: 255})
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, tex); err != nil {
		t.Fatalf("encode texture: %v", err)
	}
	fsys := fstest.MapFS{
		"materials/particle.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Particle\ntexture: textures/particle.png\n")},
		"textures/particle.png":            {Data: pngData.Bytes()},
		"fx/particle.particles3d.yaml":     {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 1\nlifetimeMin: 1s\nlifetimeMax: 1s\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID: "particles", Material: "materials/particle.material.yaml",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/particle.particles3d.yaml"},
		}}}},
	}
	for _, linear := range []bool{false, true} {
		t.Run(fmt.Sprintf("linear_%v", linear), func(t *testing.T) {
			built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA16Float, DepthFormat: gpu.FormatDepth24Plus, LinearOutput: linear})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if len(r.handles) == 0 || len(r.handles[0].emitters) != 1 {
				t.Fatalf("particle GPU resources = %#v, want one emitter", r.handles)
			}
			texGPU := r.handles[0].emitters[0].tex
			if texGPU == nil {
				t.Fatal("particle material texture was not uploaded")
			}
			if !texGPU.SRGB() {
				t.Fatalf("particle material texture format = %v, want sRGB", texGPU.Format())
			}
		})
	}
}

const particleColorSize = 32

// particleColorPNG returns a 2x2 PNG filled with c.
func particleColorPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode texture: %v", err)
	}
	return buf.Bytes()
}

func particleColorAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"textures/grey.png":            {Data: particleColorPNG(t, color.NRGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff})},
		"textures/white.png":           {Data: particleColorPNG(t, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})},
		"materials/grey.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Grey\ntexture: textures/grey.png\n")},
		"fx/big.particles3d.yaml":      {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 20\nsizeMax: 20\n")},
	}
}

// particleColorScene returns a scene holding the object YAML obj, with a glow environment when glow is set.
func particleColorScene(t *testing.T, obj string, glow bool) *sceneformat.SceneDoc {
	t.Helper()
	env := ""
	if glow {
		env = "environment:\n  sky: {kind: color, color: \"#000000\"}\n  glow: {intensity: 1, threshold: 0.9}\n"
	}
	src := "version: 4\nname: ParticleColor\n" + env + "layers:\n  - name: world\n    objects:\n      - id: subject\n" + obj
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// renderParticleColorCenter builds doc, lets setup burst its emitters, records the scene with RecordScene into an offscreen target of format through an orthographic camera, and returns the target's center pixel in RGBA order.
func renderParticleColorCenter(t *testing.T, doc *sceneformat.SceneDoc, format gpu.TextureFormat, setup func(*Built)) (color.RGBA, *Renderer) {
	t.Helper()
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(particleColorAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if setup != nil {
		setup(built)
	}
	sr := gpu.NewSoftwareRendererFromConfig(particleColorSize, particleColorSize, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{Label: "particle-color", ColorFormat: format, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	target, err := dev.CreateTexture(nil, gpu.TextureDesc{Label: "particle-color target", Width: particleColorSize, Height: particleColorSize, Format: format, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc})
	if err != nil {
		t.Fatalf("CreateTexture %v: %v", format, err)
	}
	t.Cleanup(func() { _ = target.Close() })
	depth, err := dev.CreateTexture(nil, gpu.TextureDesc{Label: "particle-color depth", Width: particleColorSize, Height: particleColorSize, Format: gpu.FormatDepth24Plus, Usage: gpu.TextureRenderAttachment})
	if err != nil {
		t.Fatalf("CreateTexture depth: %v", err)
	}
	t.Cleanup(func() { _ = depth.Close() })
	r.SetViewport(particleColorSize, particleColorSize)
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label:            "particle-color",
		ColorAttachments: []gpu.ColorAttachment{{Texture: target, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	var (
		px      []byte
		readErr error
	)
	dev.ReadTexture(target, gpu.TextureRegion{Width: particleColorSize, Height: particleColorSize}, func(rgba []byte, err error) {
		px = append([]byte(nil), rgba...)
		readErr = err
	})
	sr.WaitIdle()
	if readErr != nil || len(px) != particleColorSize*particleColorSize*4 {
		t.Fatalf("ReadTexture: len=%d err=%v", len(px), readErr)
	}
	off := (particleColorSize/2*particleColorSize + particleColorSize/2) * 4
	return color.RGBA{R: px[off], G: px[off+1], B: px[off+2], A: px[off+3]}, r
}

func particleColorNear(a, b color.RGBA, tol uint8) bool {
	ch := func(x, y uint8) bool { return max(x, y)-min(x, y) <= tol }
	return ch(a.R, b.R) && ch(a.G, b.G) && ch(a.B, b.B)
}

func burstParticleColor(c core.Color) func(*Built) {
	return func(b *Built) {
		em := b.Emitter3D("subject").Emitter
		em.Color = c
		em.Burst(1)
	}
}

// TestRendererParticlesMatchSpritesInEveryColorSpace checks that an untextured 0x808080 particle draws the pixel a sprite3d tinted 0x808080 draws, in a glow scene (which forces LinearOutput and an HDR target), on a BGRA8Unorm target and on an sRGB target, and that a white particle over a 0x808080 material texture draws 0x808080 on the display targets (#4558).
func TestRendererParticlesMatchSpritesInEveryColorSpace(t *testing.T) {
	grey := color.RGBA{R: 0x80, G: 0x80, B: 0x80, A: 0xff}
	const (
		particleObj = "        particles3d: {file: fx/big.particles3d.yaml}\n"
		texturedObj = "        material: materials/grey.material.yaml\n        particles3d: {file: fx/big.particles3d.yaml}\n"
		spriteObj   = "        modulate: \"#808080\"\n        sprite3d: {texture: textures/white.png, pixelSize: 10}\n"
	)
	cases := []struct {
		name   string
		format gpu.TextureFormat
		glow   bool
	}{
		{"glow", gpu.FormatRGBA8Unorm, true},
		{"bgra8unorm", gpu.FormatBGRA8Unorm, false},
		{"rgba8unorm_srgb", gpu.FormatRGBA8UnormSRGB, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sprite, _ := renderParticleColorCenter(t, particleColorScene(t, spriteObj, tc.glow), tc.format, nil)
			particle, r := renderParticleColorCenter(t, particleColorScene(t, particleObj, tc.glow), tc.format, burstParticleColor(core.RGBA(0x808080, 1)))
			if tc.glow && !r.opts.LinearOutput {
				t.Fatal("glow scene did not force LinearOutput")
			}
			if !particleColorNear(particle, sprite, 2) {
				t.Errorf("particle = %+v, want the sprite's %+v", particle, sprite)
			}
			if !tc.glow && !particleColorNear(sprite, grey, 2) {
				t.Errorf("sprite = %+v, want %+v", sprite, grey)
			}
			if tc.glow {
				return
			}
			textured, _ := renderParticleColorCenter(t, particleColorScene(t, texturedObj, false), tc.format, burstParticleColor(core.RGBA(0xffffff, 1)))
			if !particleColorNear(textured, grey, 2) {
				t.Errorf("textured particle = %+v, want %+v", textured, grey)
			}
		})
	}
}

// TestRendererParticlePipelineKeySeparatesLinearPasses checks that a LinearOutput renderer keeps separate particle pipelines for its linear lit pass and its sRGB-encoding unlit pass, which share a color format and sample count (#4558).
func TestRendererParticlePipelineKeySeparatesLinearPasses(t *testing.T) {
	built, err := Build(particleColorScene(t, "        particles3d: {file: fx/big.particles3d.yaml}\n", false), scene3d.NewScene().Root(), NewAssets(particleColorAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Emitter3D("subject").Emitter.Burst(1)
	sr := gpu.NewSoftwareRenderer(particleColorSize, particleColorSize, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA16Float, DepthFormat: gpu.FormatDepth24Plus, LinearOutput: true})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene lit: %v", err)
	}
	if err := r.SetShading(ShadingUnlit); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene unlit: %v", err)
	}
	base := particlePipeKey{blend: particles.BlendAlpha, colorFormat: gpu.FormatRGBA16Float, sampleCount: r.opts.SampleCount}
	linearKey, encodedKey := base, base
	linearKey.linear = true
	lin, enc := r.particlePipes[linearKey], r.particlePipes[encodedKey]
	if lin == nil || enc == nil || lin == enc {
		t.Fatalf("particle pipelines: linear %p, encoded %p in %v; want two distinct pipelines", lin, enc, r.particlePipes)
	}
}

// TestRendererPremultipliedParticlesTakeStraightColor checks that blend: premultiplied takes straight Color and AlphaCurve input in a scene: a particle whose AlphaCurve reaches 0 fades to the clear color. TestRendererDrawsParticles3DBlendModesAndDepthSorting covers straight half-transparent red over opaque blue (#4558).
func TestRendererPremultipliedParticlesTakeStraightColor(t *testing.T) {
	assets := particleColorAssets(t)
	assets["fx/premul.particles3d.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nblend: premultiplied\nmaxParticles: 4\nlifetimeMin: 1s\nlifetimeMax: 1s\nsizeMin: 20\nsizeMax: 20\ncolor: \"#ff0000\"\nalphaCurve: [{t: 0, value: 1}, {t: 1, value: 0}]\n")}
	doc := particleColorScene(t, "        particles3d: {file: fx/premul.particles3d.yaml}\n", false)
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(assets))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	em := built.Emitter3D("subject").Emitter
	if em.Blend != particles.BlendPremultiplied {
		t.Fatalf("Blend = %v, want premultiplied", em.Blend)
	}
	em.Burst(1)
	em.Step(995 * time.Millisecond)
	if em.Count() != 1 {
		t.Fatalf("live particles = %d, want 1 just before the end of its life", em.Count())
	}
	sr := gpu.NewSoftwareRendererFromConfig(particleColorSize, particleColorSize, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(particleColorSize, particleColorSize)
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if got, want := sr.Image().RGBAAt(particleColorSize/2, particleColorSize/2), (color.RGBA{A: 255}); !particleColorNear(got, want, 3) {
		t.Errorf("premultiplied particle at the end of its life = %+v, want the clear color %+v", got, want)
	}
}
