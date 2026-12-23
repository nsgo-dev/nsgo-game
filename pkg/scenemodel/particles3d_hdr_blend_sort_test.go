package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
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

func makeSoftCirclePNG(t *testing.T, sz int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	half := float64(sz-1) * 0.5
	for y := range sz {
		for x := range sz {
			dx := (float64(x) - half) / half
			dy := (float64(y) - half) / half
			d := math.Hypot(dx, dy)
			a := 1.0 - d
			if a < 0 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: uint8(math.Round(a * 255))})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode soft circle: %v", err)
	}
	return buf.Bytes()
}

func makeOrthoCam(pos, target math3d.Vec3) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(pos, math.Pi/3, 1, 0.1, 50)
	cam.LookAt(target, math3d.Vec3Up())
	return cam
}

func TestRendererParticles3DHDRBloomAndIdentity(t *testing.T) {
	renderWithIntensity := func(intensity float32, bloom bool) *image.RGBA {
		glowYAML := ""
		if bloom {
			glowYAML = "  glow: {intensity: 1.5, threshold: 1.0, radius: 4}\n"
		}
		sceneYAML := `version: 4
name: hdr_particles
environment:
  sky:
    kind: color
    color: "#000000"
` + glowYAML + `layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 60, near: 0.1, far: 50, current: true}
      - id: glow_part
        particles3d: {file: fx/glow.particles3d.yaml, autostart: false}
`
		partYAML := "version: 1\nblend: alpha\nmaxParticles: 1\nlifetimeMin: 10s\nlifetimeMax: 10s\nsizeMin: 1.2\nsizeMax: 1.2\ncolor: \"#ff8000\"\n"
		if intensity == 4 {
			partYAML += "intensity: 4\n"
		} else if intensity == 1 {
			partYAML += "intensity: 1\n"
		}
		fsys := fstest.MapFS{
			"fx/glow.particles3d.yaml": {Data: []byte(partYAML)},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.Emitters3D[0].Emitter.Burst(1)

		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		r, err := NewRenderer(nil, dev, built, RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(64, 64)
		cam := makeOrthoCam(math3d.Vec3{Z: 4}, math3d.Vec3{})
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore,
			}},
			DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	// 1. intensity: 1 produces pixel-identical output to omitted intensity.
	imgDefault := renderWithIntensity(0, false)
	img1 := renderWithIntensity(1, false)
	if !bytes.Equal(img1.Pix, imgDefault.Pix) {
		t.Fatal("intensity=1 output differs from omitted intensity")
	}

	// 2. With scene bloom on (threshold 1.0), intensity: 4 pushes HDR linear pixels above 1.0
	// and produces a visible bloom halo outside the quad, whereas intensity: 1 does not.
	imgBloom4 := renderWithIntensity(4, true)
	imgBloom1 := renderWithIntensity(1, true)
	halo4 := imgBloom4.RGBAAt(32, 10)
	halo1 := imgBloom1.RGBAAt(32, 10)
	if halo4.R <= halo1.R+10 {
		t.Fatalf("bloom halo at (32,10): intensity=4 R=%d, intensity=1 R=%d, want visible bloom halo (R4 > R1+10)", halo4.R, halo1.R)
	}
}

func TestRendererParticles3DMultiplyOpaqueAlphaClipAndDepthWrite(t *testing.T) {
	t.Run("multiply darkens background", func(t *testing.T) {
		renderMul := func(col core.Color) color.RGBA {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Blend:       particles.BlendMultiply,
				Color:       col,
				SizeMin:     4,
				SizeMax:     4,
				LifetimeMin: 10 * time.Second,
				LifetimeMax: 10 * time.Second,
				Seed:        1,
			})
			e.Burst(1)

			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}
			built, err := Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(32, 32)
			r.SetParticles3D(e)
			cam := makeOrthoCam(math3d.Vec3{Z: 4}, math3d.Vec3{})
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore,
					ClearColor: core.RGB(0xcc6633),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			return sr.Image().RGBAAt(16, 16)
		}

		white := renderMul(core.RGB(0xffffff))
		grey := renderMul(core.RGB(0x808080))
		// White leaves background (204, 102, 51) unchanged; 50% grey halves it (~102, 51, 25).
		if white.R < 195 || white.R > 215 {
			t.Fatalf("multiply white pixel = %+v, want unchanged background R~204", white)
		}
		if grey.R < 92 || grey.R > 112 {
			t.Fatalf("multiply 50%% grey pixel = %+v, want halved background R~102", grey)
		}
	})

	t.Run("opaque writes depth and occludes transparent mesh behind and is occluded by mesh in front", func(t *testing.T) {
		// front_part (z=0, red, opaque, depthWrite=true) sits in front of back_trans (z=-1, blue, alpha-blended
		// and therefore drawn AFTER DrawOpaque in DrawTransparent) and behind front_mesh (z=1, green, opaque,
		// positioned on the left half so right half tests particle occluding back_trans while left half tests
		// front_mesh occluding the particle).
		sceneYAML := `version: 4
name: opaque_depth
layers:
  - name: world
    objects:
      - id: cam
        posZ: 5
        camera: {fov: 60, near: 0.1, far: 50, current: true}
      - id: back_trans
        posZ: -1
        scaleX: 6
        scaleY: 6
        scaleZ: 0.1
        mesh: box
        material: materials/blue_trans.material.yaml
      - id: front_mesh
        x: -0.6
        posZ: 1
        scaleX: 1.2
        scaleY: 4
        scaleZ: 0.1
        mesh: box
        material: materials/green.material.yaml
      - id: front_part
        posZ: 0
        particles3d: {file: fx/solid.particles3d.yaml, autostart: false}
`
		fsys := fstest.MapFS{
			"materials/blue_trans.material.yaml": {Data: []byte("type: material\nversion: 1\nname: BlueTrans\nbaseColor: \"#0000ffcc\"\nalpha:\n  mode: blend\nunlit: true\n")},
			"materials/green.material.yaml":      {Data: []byte("type: material\nversion: 1\nname: Green\nbaseColor: \"#00ff00\"\nunlit: true\n")},
			"fx/solid.particles3d.yaml":          {Data: []byte("version: 1\nblend: opaque\nmaxParticles: 1\nlifetimeMin: 10s\nlifetimeMax: 10s\nsizeMin: 3\nsizeMax: 3\ncolor: \"#ff0000\"\n")},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.Emitters3D[0].Emitter.Burst(1)

		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()
		r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(32, 32)
		cam := makeOrthoCam(math3d.Vec3{Z: 5}, math3d.Vec3{})
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if stats.OpaqueDraws < 2 || stats.TransparentDraws != 1 {
			t.Fatalf("opaque particle stats = %+v, want OpaqueDraws >= 2 and TransparentDraws == 1", stats)
		}

		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		// Right side (x=20, y=16): red opaque particle wrote depth in DrawOpaque, occluding later-drawn blue_trans behind it.
		right := sr.Image().RGBAAt(20, 16)
		if right.R < 200 || right.B > 30 {
			t.Fatalf("right pixel = %+v, want red opaque particle occluding later-drawn transparent mesh behind", right)
		}
		// Left side (x=10, y=16): green opaque front_mesh in front occludes the red particle behind it.
		left := sr.Image().RGBAAt(10, 16)
		if left.G < 200 || left.R > 30 {
			t.Fatalf("left pixel = %+v, want green front_mesh occluding opaque particle behind", left)
		}
	})

	t.Run("alphaCutoff discards below cutoff and writes depth for rest", func(t *testing.T) {
		softPNG := makeSoftCirclePNG(t, 32)
		sceneYAML := `version: 4
name: alphaclip
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 60, near: 0.1, far: 50, current: true}
      - id: clip_part
        material: materials/soft.material.yaml
        particles3d: {file: fx/clip.particles3d.yaml, autostart: false}
`
		fsys := fstest.MapFS{
			"textures/soft.png":            {Data: softPNG},
			"materials/soft.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Soft\ntexture: textures/soft.png\n")},
			"fx/clip.particles3d.yaml":     {Data: []byte("version: 1\nblend: alpha\nalphaCutoff: 0.5\nmaxParticles: 1\nlifetimeMin: 10s\nlifetimeMax: 10s\nsizeMin: 4\nsizeMax: 4\ncolor: \"#00ff00\"\n")},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.Emitters3D[0].Emitter.Burst(1)

		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()
		r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(32, 32)
		cam := makeOrthoCam(math3d.Vec3{Z: 4}, math3d.Vec3{})
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if stats.OpaqueDraws != 1 || stats.TransparentDraws != 0 {
			t.Fatalf("alphaCutoff stats = %+v, want OpaqueDraws=1 TransparentDraws=0", stats)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore,
				ClearColor: core.RGB(0x0000ff),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		// Center (alpha=1.0 >= 0.5) is green; corner (alpha=0 < 0.5) is discarded -> pure blue background.
		center := sr.Image().RGBAAt(16, 16)
		corner := sr.Image().RGBAAt(1, 1)
		if center.G < 200 {
			t.Fatalf("alphaCutoff center = %+v, want green", center)
		}
		if corner.G > 5 || corner.B < 240 {
			t.Fatalf("alphaCutoff corner = %+v, want discarded (pure blue background)", corner)
		}
	})

	t.Run("pipeline cache key includes depthWrite and alphaCutoff", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}
		built, err := Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		p1, err := r.ensureParticlePipeline(particles.BlendAlpha, false, false, false, false, 0)
		if err != nil {
			t.Fatalf("p1: %v", err)
		}
		p2, err := r.ensureParticlePipeline(particles.BlendAlpha, false, false, false, true, 0)
		if err != nil {
			t.Fatalf("p2: %v", err)
		}
		p3, err := r.ensureParticlePipeline(particles.BlendAlpha, false, false, false, true, 0.5)
		if err != nil {
			t.Fatalf("p3: %v", err)
		}
		if p1 == p2 {
			t.Fatal("pipeline cache key did not distinguish depthWrite=false vs depthWrite=true")
		}
		if p2 == p3 {
			t.Fatal("pipeline cache key did not distinguish alphaCutoff=0 vs alphaCutoff=0.5")
		}
		pInf, err := r.ensureParticlePipeline(particles.BlendAlpha, false, false, false, false, float32(math.Inf(1)))
		if err != nil {
			t.Fatalf("pInf: %v", err)
		}
		if pInf != p1 {
			t.Fatal("+Inf alphaCutoff should sanitize to 0 and hit the cutoff=0 cache entry")
		}
	})

	t.Run("auxiliary shading passes skip opaque and alpha-clip particles", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Blend:       particles.BlendOpaque,
			Color:       core.RGB(0xff0000),
			SizeMin:     2,
			SizeMax:     2,
			LifetimeMin: 10 * time.Second,
			LifetimeMax: 10 * time.Second,
			Seed:        1,
		})
		e.Burst(1)

		doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}
		built, err := Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()
		r, err := NewRenderer(nil, dev, built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(16, 16)
		r.SetParticles3D(e)
		cam := makeOrthoCam(math3d.Vec3{Z: 4}, math3d.Vec3{})
		for _, sh := range []Shading{ShadingDepth, ShadingNormal, ShadingObjectID} {
			if err := r.SetShading(sh); err != nil {
				t.Fatalf("SetShading(%v): %v", sh, err)
			}
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene(%v): %v", sh, err)
			}
			if r.hasOpaqueParticles() || r.hasParticles() {
				t.Fatalf("shading %v: expected hasOpaqueParticles/hasParticles to be false", sh)
			}
		}
	})

	t.Run("pipeline prewarmer records and prewarms multiply, opaque, hdr, and depthWrite", func(t *testing.T) {
		sceneYAML := `version: 4
name: prewarm_particles
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 60, near: 0.1, far: 50, current: true}
      - id: mul_part
        particles3d: {file: fx/mul.particles3d.yaml, autostart: false}
      - id: hdr_opaque
        particles3d: {file: fx/hdr_opaque.particles3d.yaml, autostart: false}
`
		fsys := fstest.MapFS{
			"fx/mul.particles3d.yaml":        {Data: []byte("version: 1\nblend: multiply\nmaxParticles: 1\nlifetimeMin: 5s\nlifetimeMax: 5s\n")},
			"fx/hdr_opaque.particles3d.yaml": {Data: []byte("version: 1\nblend: opaque\nintensity: 3\nmaxParticles: 1\nlifetimeMin: 5s\nlifetimeMax: 5s\n")},
		}
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		manifest := DerivePipelineManifest([]*sceneformat.SceneDoc{doc}, nil, nil, PipelineDeriveOptions{
			Assets:      NewAssets(fsys),
			Built:       []*Built{built},
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		var sawMul, sawOpaqueHDR bool
		for _, v := range manifest.Variants {
			if v.Blend == "multiply" {
				sawMul = true
			}
			if v.Blend == "opaque" && v.DepthWrite != nil && *v.DepthWrite {
				for _, f := range v.MaterialFeatures {
					if f == "hdr" {
						sawOpaqueHDR = true
					}
				}
			}
		}
		if !sawMul || !sawOpaqueHDR {
			t.Fatalf("manifest variants missing expected particle variants: sawMul=%v sawOpaqueHDR=%v (variants=%+v)", sawMul, sawOpaqueHDR, manifest.Variants)
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		pw := r.NewPrewarmer(manifest)
		for !pw.Done() {
			pw.Step(0)
		}
		if err := pw.Err(); err != nil {
			t.Fatalf("Prewarmer.Err() = %v", err)
		}
	})
}

func TestRendererParticles3DSortPriorityOverridesDepth(t *testing.T) {
	// Near emitter (z=2) has sortPriority=-1; far emitter (z=-2) has sortPriority=5.
	// sortPriority must place near first and far second (drawn on top), overriding depth.
	near := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Z: 2},
		SortPriority: -1,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         1,
	})
	far := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Z: -2},
		SortPriority: 5,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Seed:         2,
	})
	near.Burst(1)
	far.Burst(1)

	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetParticles3D(far, near)
	cam := makeOrthoCam(math3d.Vec3{Z: 5}, math3d.Vec3{})
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if len(r.particleDraws) != 2 {
		t.Fatalf("particleDraws = %d, want 2", len(r.particleDraws))
	}
	// particles3d[1] is near (sortPriority -1), particles3d[0] is far (sortPriority 5).
	if r.particleDraws[0].name != "particles3d[1]" || r.particleDraws[1].name != "particles3d[0]" {
		t.Fatalf("particleDraws order = [%s, %s], want [particles3d[1] (prio -1), particles3d[0] (prio 5)]",
			r.particleDraws[0].name, r.particleDraws[1].name)
	}
}
