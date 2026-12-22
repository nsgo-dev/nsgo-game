package render3d_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func uploadRGBA8Texture(t *testing.T, dev *gpu.Device, label string, img *image.RGBA) *gpu.Texture {
	t.Helper()
	b := img.Bounds()
	w, h := uint32(b.Dx()), uint32(b.Dy())
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     label,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(%s): %v", label, err)
	}
	dev.WriteTextureMip(tex, 0, 0, img.Pix, uint32(img.Stride))
	return tex
}

func fillRGBAImage(w, h int, fn func(x, y int) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, fn(x, y))
		}
	}
	return img
}

func readbackTextureRGBA8(t *testing.T, sr *gpu.SoftwareRenderer, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	var got []byte
	var rerr error
	sr.Device().ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		got, rerr = append([]byte(nil), b...), err
	})
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if rerr != nil {
		t.Fatalf("ReadTexture: %v", rerr)
	}
	img := image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
	copy(img.Pix, got)
	return img
}

func snapshotSwapchain(sr *gpu.SoftwareRenderer) *image.RGBA {
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestPostComposerCustomShaderPassBeforeAndAfterToneMap(t *testing.T) {
	const w, h = 64, 48
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	// Create HDR scene target with depth, plus normals, velocity, and extra mask texture.
	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "composer.test.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget scene: %v", err)
	}
	defer sceneRT.Close()

	// Draw a mid-depth quad on the right half so depth_tex differs between left (1.0) and right (< 1.0).
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(55), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	sp := newPost3dScenePipeline(t, nil, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float)
	defer sp.pipe.Close()
	defer sp.cam.Close()
	sp.cam.WriteCamera(cam)

	var verts []float32
	verts = post3dAppendBox(verts, math3d.Vec3{X: 0.9, Y: 0, Z: 0}, math3d.Vec3{X: 0.8, Y: 1.5, Z: 0.2}, [3]float32{0.5, 0.2, 0.2}, 1.0)
	vbData := post3dPackFloats(verts)
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "composer.test.vb",
		Size:  uint64(len(vbData)),
		Usage: gpu.UsageVertex,
		Data:  vbData,
	})
	if err != nil {
		t.Fatalf("CreateBuffer vb: %v", err)
	}
	defer vb.Close()

	normalImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		// Top half has strong normal.g = 255, bottom half has 0.
		if y < h/2 {
			return color.RGBA{128, 255, 128, 255}
		}
		return color.RGBA{128, 0, 128, 255}
	})
	normalTex := uploadRGBA8Texture(t, dev, "composer.test.normals", normalImg)
	defer normalTex.Close()

	velImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		// Bottom-left quadrant has strong velocity.r = 255.
		if x < w/2 && y >= h/2 {
			return color.RGBA{255, 0, 0, 255}
		}
		return color.RGBA{0, 0, 0, 255}
	})
	velTex := uploadRGBA8Texture(t, dev, "composer.test.velocity", velImg)
	defer velTex.Close()

	maskImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		// Extra texture boosts blue on the left half.
		if x < w/2 {
			return color.RGBA{0, 0, 255, 255}
		}
		return color.RGBA{0, 0, 0, 255}
	})
	maskTex := uploadRGBA8Texture(t, dev, "composer.test.mask", maskImg)
	defer maskTex.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "test.composer",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}
	defer composer.Close()

	// Pre-tonemap custom WGSL ShaderPass: reads src_color, depth_tex, normal_tex, velocity_tex, and typed Params in HDR.
	prePass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:           "hdr_probe",
		RequiredInputs: render3d.PostInputDepth | render3d.PostInputNormals | render3d.PostInputVelocity,
		UniformSize:    16,
		UniformStruct:  `struct Params { boost: vec4<f32>, }`,
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			let d = textureSampleLevel(depth_tex, depth_sampler, in.uv, 0);
			let n = textureSampleLevel(normal_tex, src_sampler, in.uv, 0.0);
			let v = textureSampleLevel(velocity_tex, src_sampler, in.uv, 0.0);
			// Sky pixels have d >= 0.9999; geometry has d < 0.9999.
			var out_rgb = c.rgb;
			if (d < 0.9999) {
				out_rgb.r = out_rgb.r + params.boost.x;
			}
			out_rgb.g = out_rgb.g + n.g * params.boost.y;
			out_rgb.r = out_rgb.r + v.r * params.boost.z;
			return vec4<f32>(out_rgb, c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass(pre): %v", err)
	}
	type hdrBoost struct{ R, G, Vel, Pad float32 }
	if err := render3d.SetShaderPassParams(prePass, hdrBoost{R: 2.0, G: 0.6, Vel: 0.8}); err != nil {
		t.Fatalf("SetShaderPassParams: %v", err)
	}

	tmPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
		Label:        "test.tonemap",
		TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewToneMapPass: %v", err)
	}
	tmStage := render3d.NewToneMapPostPass(tmPass, render3d.DefaultToneMapOptions())

	// Post-tonemap custom WGSL ShaderPass: reads LDR src_color and extra user texture mask_tex.
	postPass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:        "ldr_mask",
		UniformSize: 16,
		ExtraTextures: []render3d.ShaderPassTextureBinding{
			{Name: "mask_tex", Texture: maskTex, Nearest: true},
		},
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			let m = textureSampleLevel(mask_tex, mask_tex_sampler, in.uv, 0.0);
			let blue_add = m.b * params.data[0].x;
			return vec4<f32>(c.r, c.g, clamp(c.b + blue_add, 0.0, 1.0), c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass(post): %v", err)
	}
	if err := postPass.SetUniformFloat4(0, 0.5, 0, 0, 0); err != nil {
		t.Fatalf("SetUniformFloat4: %v", err)
	}

	if err := composer.AddPass(prePass); err != nil {
		t.Fatalf("AddPass(pre): %v", err)
	}
	if err := composer.AddPass(tmStage); err != nil {
		t.Fatalf("AddPass(tonemap): %v", err)
	}
	if err := composer.AddPass(postPass); err != nil {
		t.Fatalf("AddPass(post): %v", err)
	}

	enc := dev.BeginEncoder()
	scenePass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	sp.draw(scenePass, vb, uint32(len(verts)/10))
	scenePass.End()

	composer.BeginFrame()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{
		SceneColor: sceneRT.Color,
		Depth:      sceneRT.Depth,
		Normals:    normalTex,
		Velocity:   velTex,
		Camera:     render3d.PostCameraUniformsFromCamera(cam),
		DstColor:   nil,
	}); err != nil {
		t.Fatalf("composer.Execute: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := snapshotSwapchain(sr)
	// Top-left (sky, normal.g=1, vel=0, mask.b=1): strong G from normal_tex, strong B from post-tonemap mask_tex, low R.
	tl := img.RGBAAt(8, 8)
	if tl.G < 150 || tl.B < 100 || tl.R > 30 {
		t.Errorf("top-left pixel = %v, want high G (normal_tex) + high B (post mask_tex) + low R", tl)
	}
	// Bottom-left (sky, normal.g=0, vel.r=1, mask.b=1): strong R from velocity_tex, low G, strong B from mask_tex.
	bl := img.RGBAAt(8, h-8)
	if bl.R < 150 || bl.G > 30 || bl.B < 100 {
		t.Errorf("bottom-left pixel = %v, want high R (velocity_tex) + low G + high B (post mask_tex)", bl)
	}
	// Bottom-right on box (depth < 1, normal.g=0, vel=0, mask.b=0): strong HDR R boosted by depth_tex check (linear 2.5 -> ~248 sRGB) while linear 0.2 G/B tone-maps to ~149 sRGB.
	br := img.RGBAAt(w-12, h-12)
	if br.R < 230 || br.G > 165 || br.B > 165 || int(br.R)-int(br.G) < 80 {
		t.Errorf("bottom-right box pixel = %v, want high R (depth_tex HDR boost) well above G/B", br)
	}
}

func TestPostComposerPrevColorLazyAndFeedback(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	redTex := uploadRGBA8Texture(t, dev, "red", fillRGBAImage(w, h, func(_, _ int) color.RGBA {
		return color.RGBA{240, 0, 0, 255}
	}))
	defer redTex.Close()
	greenTex := uploadRGBA8Texture(t, dev, "green", fillRGBAImage(w, h, func(_, _ int) color.RGBA {
		return color.RGBA{0, 240, 0, 255}
	}))
	defer greenTex.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "test.history",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA8Unorm,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}
	defer composer.Close()

	fbPass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:           "feedback",
		RequiredInputs: render3d.PostInputPrevColor,
		FragmentBody: `
			let cur = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			let prv = textureSampleLevel(prev_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(cur.rgb * 0.5 + prv.rgb * 0.5, 1.0);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass: %v", err)
	}
	fbPass.SetEnabled(false)
	if err := composer.AddPass(fbPass); err != nil {
		t.Fatalf("AddPass: %v", err)
	}

	// Execute while disabled: NO history targets should be allocated.
	enc := dev.BeginEncoder()
	composer.BeginFrame()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{SceneColor: redTex}); err != nil {
		t.Fatalf("Execute disabled: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	for _, r := range render3d.Resources() {
		if r.Owner == "post_composer" && r.Kind == render3d.GPUResourceTexture {
			t.Errorf("unexpected composer texture allocated while PrevColor pass is disabled: %+v", r)
		}
	}

	// Enable PrevColor pass and run two frames into swapchain (DstColor == nil).
	fbPass.SetEnabled(true)

	// Frame 0: red input + zero prev_color -> ~120 red, 0 green.
	enc0 := dev.BeginEncoder()
	composer.BeginFrame()
	if err := composer.Execute(dev, enc0, render3d.PostFrameInputs{SceneColor: redTex}); err != nil {
		t.Fatalf("Execute frame 0: %v", err)
	}
	dev.Submit(enc0.Finish())
	sr.WaitIdle()
	f0 := snapshotSwapchain(sr).RGBAAt(w/2, h/2)
	if absInt(int(f0.R)-120) > 4 || f0.G > 4 {
		t.Errorf("frame 0 pixel = %v, want ~(120, 0, 0, 255)", f0)
	}

	// Frame 1: green input + frame 0 (~120 red) prev_color -> ~60 red, ~120 green.
	enc1 := dev.BeginEncoder()
	composer.BeginFrame()
	if err := composer.Execute(dev, enc1, render3d.PostFrameInputs{SceneColor: greenTex}); err != nil {
		t.Fatalf("Execute frame 1: %v", err)
	}
	dev.Submit(enc1.Finish())
	sr.WaitIdle()
	f1 := snapshotSwapchain(sr).RGBAAt(w/2, h/2)
	if absInt(int(f1.R)-60) > 5 || absInt(int(f1.G)-120) > 5 {
		t.Errorf("frame 1 feedback pixel = %v, want ~(60, 120, 0, 255)", f1)
	}
}

func TestPostComposerReorderingTogglingResizeAndLazyPingPong(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	baseTex := uploadRGBA8Texture(t, dev, "base", fillRGBAImage(w, h, func(_, _ int) color.RGBA {
		return color.RGBA{51, 51, 51, 255} // ~0.2
	}))
	defer baseTex.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "test.reorder",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}
	defer composer.Close()

	// Pass A: adds +0.2 to RGB. Pass B: multiplies RGB by 2.0.
	// Order (A, B): (0.2 + 0.2) * 2.0 = 0.8 (~204).
	// Order (B, A): (0.2 * 2.0) + 0.2 = 0.6 (~153).
	passA, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name: "add",
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(clamp(c.rgb + vec3<f32>(0.2), vec3<f32>(0.0), vec3<f32>(1.0)), c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass(A): %v", err)
	}
	passB, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name: "mul",
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(clamp(c.rgb * 2.0, vec3<f32>(0.0), vec3<f32>(1.0)), c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass(B): %v", err)
	}

	if err := composer.AddPass(passA); err != nil {
		t.Fatalf("AddPass(A): %v", err)
	}
	// Single active pass: ZERO ping-pong targets should be allocated!
	runFrame := func(src *gpu.Texture) color.RGBA {
		enc := dev.BeginEncoder()
		composer.BeginFrame()
		if err := composer.Execute(dev, enc, render3d.PostFrameInputs{SceneColor: src}); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return snapshotSwapchain(sr).RGBAAt(w/2, h/2)
	}
	cOnlyA := runFrame(baseTex)
	if absInt(int(cOnlyA.R)-102) > 3 {
		t.Errorf("single pass A output = %v, want ~102", cOnlyA)
	}
	for _, r := range render3d.Resources() {
		if r.Owner == "post_composer" && r.Kind == render3d.GPUResourceTexture {
			t.Errorf("single-pass composer should allocate 0 ping-pong textures, got %+v", r)
		}
	}

	// Add B -> order (A, B) -> ~204.
	if err := composer.AddPass(passB); err != nil {
		t.Fatalf("AddPass(B): %v", err)
	}
	if composer.Len() != 2 || composer.FindPass("mul") != passB {
		t.Fatalf("composer.Len()=%d FindPass(mul)=%v", composer.Len(), composer.FindPass("mul"))
	}
	cAB := runFrame(baseTex)
	if absInt(int(cAB.R)-204) > 4 {
		t.Errorf("order (A, B) output = %v, want ~204", cAB)
	}

	// MovePass(0, 1) -> order (B, A) -> ~153.
	if err := composer.MovePass(0, 1); err != nil {
		t.Fatalf("MovePass: %v", err)
	}
	if composer.Pass(0) != passB || composer.Pass(1) != passA {
		t.Fatal("MovePass(0, 1) did not swap passes")
	}
	cBA := runFrame(baseTex)
	if absInt(int(cBA.R)-153) > 4 {
		t.Errorf("order (B, A) output = %v, want ~153", cBA)
	}

	// Disable B -> only A runs -> ~102.
	passB.SetEnabled(false)
	cDisabledB := runFrame(baseTex)
	if absInt(int(cDisabledB.R)-102) > 3 {
		t.Errorf("B disabled output = %v, want ~102", cDisabledB)
	}
	passB.SetEnabled(true)

	// Resize to 48x36 and render into an offscreen target of that size.
	const w2, h2 = 48, 36
	if err := composer.Resize(dev, w2, h2); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	src2 := uploadRGBA8Texture(t, dev, "base2", fillRGBAImage(w2, h2, func(_, _ int) color.RGBA {
		return color.RGBA{51, 51, 51, 255}
	}))
	defer src2.Close()
	dst2, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "dst2",
		Width:       w2,
		Height:      h2,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget dst2: %v", err)
	}
	defer dst2.Close()

	enc := dev.BeginEncoder()
	composer.BeginFrame()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{SceneColor: src2, DstColor: dst2.Color}); err != nil {
		t.Fatalf("Execute after resize: %v", err)
	}
	dev.Submit(enc.Finish())
	out2 := readbackTextureRGBA8(t, sr, dst2.Color)
	if got := out2.RGBAAt(w2/2, h2/2); absInt(int(got.R)-153) > 4 {
		t.Errorf("resized output = %v, want ~153", got)
	}

	// RemovePassByName detaches without closing.
	removed, ok := composer.RemovePassByName("mul")
	if !ok || removed != passB || composer.Len() != 1 {
		t.Fatalf("RemovePassByName(mul) = (%v, %v), len=%d", removed, ok, composer.Len())
	}
	if err := removed.Close(); err != nil {
		t.Fatalf("Close detached pass: %v", err)
	}
}

func TestLensPassMatchesPostfxReference(t *testing.T) {
	const w, h = 64, 48
	// Colorful pattern with sharp checker + smooth gradients to exercise every lens effect.
	srcImg := fillRGBAImage(w, h, func(x, y int) color.RGBA {
		r := uint8((x * 255) / (w - 1))
		g := uint8((y * 255) / (h - 1))
		b := uint8(((x + y) * 255) / (w + h - 2))
		if (x/8+y/8)%2 == 0 {
			r = uint8(min(int(r)+60, 255))
		}
		return color.RGBA{r, g, b, 255}
	})

	runGPU := func(cfg render3d.LensConfig, nearest bool, dstFmt gpu.TextureFormat) *image.RGBA {
		sr := gpu.NewSoftwareRendererWithConfig(w, h, dstFmt, gpu.FormatUndefined, 1)
		defer sr.Close()
		dev := sr.Device()
		srcTex := uploadRGBA8Texture(t, dev, "lens.src", srcImg)
		defer srcTex.Close()

		lp, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
			Label:         "test.lens",
			TargetFormat:  dstFmt,
			NearestFilter: nearest,
			Config:        cfg,
		})
		if err != nil {
			t.Fatalf("NewLensPass: %v", err)
		}
		defer lp.Close()

		enc := dev.BeginEncoder()
		lp.BeginFrame()
		if err := lp.Apply(dev, enc, srcTex, nil); err != nil {
			t.Fatalf("LensPass.Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return snapshotSwapchain(sr)
	}

	cases := []struct {
		name     string
		cfg      render3d.LensConfig
		effects  []postfx.Effect
		uniforms []core.Uniforms
		maxTol   int
	}{
		{
			name: "barrel_distortion",
			cfg:  render3d.LensConfig{DistortionK1: 0.28, DistortionK2: 0.05, DistortionScale: 1.0},
			effects: []postfx.Effect{postfx.LensDistortionEffect()},
			uniforms: []core.Uniforms{{"K1": 0.28, "K2": 0.05, "Scale": 1.0}},
			maxTol: 2,
		},
		{
			name: "pincushion_distortion",
			cfg:  render3d.LensConfig{DistortionK1: -0.25, DistortionScale: 1.1},
			effects: []postfx.Effect{postfx.LensDistortionEffect()},
			uniforms: []core.Uniforms{{"K1": -0.25, "Scale": 1.1}},
			maxTol: 2,
		},
		{
			name: "chromatic_aberration",
			cfg:  render3d.LensConfig{ChromaticAberration: 0.03, ChromaticCenter: math3d.Vec2{X: 0.45, Y: 0.55}},
			effects: []postfx.Effect{postfx.ChromaticAberrationEffect()},
			uniforms: []core.Uniforms{{"Amount": 0.03, "Center": []float64{0.45, 0.55}}},
			maxTol: 2,
		},
		{
			name: "vignette",
			cfg: render3d.LensConfig{
				VignetteStrength: 0.65,
				VignetteRadius:   0.35,
				VignetteSoftness: 0.45,
				VignetteColor:    math3d.Vec3{X: 0.12, Y: 0.04, Z: 0.2},
			},
			effects: []postfx.Effect{postfx.VignetteEffect()},
			uniforms: []core.Uniforms{{
				"Strength": 0.65,
				"Radius":   0.35,
				"Softness": 0.45,
				"Color":    []float64{0.12, 0.04, 0.2},
			}},
			maxTol: 1,
		},
		{
			name: "film_grain_frame_3",
			cfg: render3d.LensConfig{
				GrainStrength: 0.14,
				GrainSize:     1.5,
				GrainSeed:     7,
				GrainFrame:    3,
			},
			effects: []postfx.Effect{postfx.FilmGrainEffect()},
			uniforms: []core.Uniforms{{
				"Strength": 0.14,
				"Size":     1.5,
				"Seed":     7,
				"Frame":    3,
			}},
			maxTol: 1,
		},
		{
			name: "all_four_combined",
			cfg: render3d.LensConfig{
				DistortionK1:        0.12,
				DistortionK2:        0.02,
				DistortionScale:     1.08,
				ChromaticAberration: 0.015,
				VignetteStrength:    0.45,
				VignetteRadius:      0.4,
				VignetteSoftness:    0.5,
				VignetteColor:       math3d.Vec3{X: 0.05, Y: 0.02, Z: 0.1},
				GrainStrength:       0.08,
				GrainSize:           1.0,
				GrainSeed:           42,
				GrainFrame:          5,
			},
			effects: []postfx.Effect{
				postfx.LensDistortionEffect(),
				postfx.ChromaticAberrationEffect(),
				postfx.VignetteEffect(),
				postfx.FilmGrainEffect(),
			},
			uniforms: []core.Uniforms{
				{"K1": 0.12, "K2": 0.02, "Scale": 1.08},
				{"Amount": 0.015},
				{"Strength": 0.45, "Radius": 0.4, "Softness": 0.5, "Color": []float64{0.05, 0.02, 0.1}},
				{"Strength": 0.08, "Size": 1.0, "Seed": 42, "Frame": 5},
			},
			maxTol: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chain := postfx.MustCompile(tc.effects...)
			ref, err := chain.Reference(srcImg, w, h, tc.uniforms)
			if err != nil {
				t.Fatalf("postfx.Reference: %v", err)
			}
			got := runGPU(tc.cfg, true, gpu.FormatRGBA8Unorm)
			if bytes.Equal(got.Pix, srcImg.Pix) {
				t.Fatal("LensPass produced unchanged output")
			}
			maxD := post3dMaxChannelDiff(got, ref)
			if maxD > tc.maxTol {
				t.Errorf("GPU LensPass vs postfx.Reference max channel diff = %d, want <= %d", maxD, tc.maxTol)
			}
		})
	}

	// Verify barrel distortion corners are transparent (alpha == 0) matching postfx.
	barrel := runGPU(render3d.LensConfig{DistortionK1: 0.4, DistortionScale: 1.0}, true, gpu.FormatRGBA8Unorm)
	for _, pt := range [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
		if c := barrel.RGBAAt(pt[0], pt[1]); c.A != 0 {
			t.Errorf("barrel corner (%d,%d) = %v, want alpha 0", pt[0], pt[1], c)
		}
	}

	// Verify hardware sRGB target does NOT double-gamma-encode compared to RGBA8Unorm.
	vigCfg := render3d.LensConfig{VignetteStrength: 0.5, VignetteRadius: 0.3, VignetteSoftness: 0.5}
	ldrOut := runGPU(vigCfg, false, gpu.FormatRGBA8Unorm)
	srgbOut := runGPU(vigCfg, false, gpu.FormatRGBA8UnormSRGB)
	if d := post3dMaxChannelDiff(ldrOut, srgbOut); d > 2 {
		t.Errorf("LensPass RGBA8Unorm vs RGBA8UnormSRGB max diff = %d, want <= 2 (no double gamma)", d)
	}
}

func TestShaderPassAndLensPassSameEncoderMultiDrawIsolation(t *testing.T) {
	const w, h = 16, 16
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	whiteTex := uploadRGBA8Texture(t, dev, "white", fillRGBAImage(w, h, func(_, _ int) color.RGBA {
		return color.RGBA{255, 255, 255, 255}
	}))
	defer whiteTex.Close()

	rtA, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "rtA", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget rtA: %v", err)
	}
	defer rtA.Close()
	rtB, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "rtB", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget rtB: %v", err)
	}
	defer rtB.Close()

	sp, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:        "tint",
		UniformSize: 16,
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(c.rgb * params.data[0].rgb, c.a);
		`,
	})
	if err != nil {
		t.Fatalf("NewShaderPass: %v", err)
	}
	defer sp.Close()

	// Record > 16 draws (forcing dynamic ring growth mid-encoder!) and check the first and last draw stay isolated.
	enc := dev.BeginEncoder()
	sp.BeginFrame()
	if err := sp.SetUniformFloat4(0, 1, 0, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := sp.Apply(dev, enc, whiteTex, rtA.Color); err != nil {
		t.Fatalf("draw A: %v", err)
	}
	for i := range 20 {
		g := float32(i) / 20.0
		_ = sp.SetUniformFloat4(0, 0, g, 0, 1)
		if err := sp.Apply(dev, enc, whiteTex, nil); err != nil {
			t.Fatalf("draw intermediate %d: %v", i, err)
		}
	}
	if err := sp.SetUniformFloat4(0, 0, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := sp.Apply(dev, enc, whiteTex, rtB.Color); err != nil {
		t.Fatalf("draw B: %v", err)
	}
	dev.Submit(enc.Finish())

	imgA := readbackTextureRGBA8(t, sr, rtA.Color)
	imgB := readbackTextureRGBA8(t, sr, rtB.Color)
	cA := imgA.RGBAAt(w/2, h/2)
	cB := imgB.RGBAAt(w/2, h/2)
	if cA.R < 250 || cA.G > 5 || cA.B > 5 {
		t.Errorf("ShaderPass draw A = %v, want pure red (isolated from later draws)", cA)
	}
	if cB.B < 250 || cB.R > 5 || cB.G > 5 {
		t.Errorf("ShaderPass draw B = %v, want pure blue", cB)
	}

	// Same-encoder isolation for LensPass: vignette red vs vignette blue.
	lp, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{Label: "lens.iso"})
	if err != nil {
		t.Fatalf("NewLensPass: %v", err)
	}
	defer lp.Close()

	enc2 := dev.BeginEncoder()
	lp.BeginFrame()
	_ = lp.SetConfig(render3d.LensConfig{VignetteStrength: 1.0, VignetteRadius: 0.0, VignetteSoftness: 0.001, VignetteColor: math3d.Vec3{X: 1, Y: 0, Z: 0}})
	if err := lp.Apply(dev, enc2, whiteTex, rtA.Color); err != nil {
		t.Fatalf("lens draw A: %v", err)
	}
	_ = lp.SetConfig(render3d.LensConfig{VignetteStrength: 1.0, VignetteRadius: 0.0, VignetteSoftness: 0.001, VignetteColor: math3d.Vec3{X: 0, Y: 0, Z: 1}})
	if err := lp.Apply(dev, enc2, whiteTex, rtB.Color); err != nil {
		t.Fatalf("lens draw B: %v", err)
	}
	dev.Submit(enc2.Finish())

	lA := readbackTextureRGBA8(t, sr, rtA.Color).RGBAAt(0, 0)
	lB := readbackTextureRGBA8(t, sr, rtB.Color).RGBAAt(0, 0)
	if lA.R < 250 || lA.B > 5 {
		t.Errorf("LensPass draw A corner = %v, want red", lA)
	}
	if lB.B < 250 || lB.R > 5 {
		t.Errorf("LensPass draw B corner = %v, want blue", lB)
	}
}

func TestPostComposerBuiltinAdaptersGPUTimerAndFrameCapture(t *testing.T) {
	const w, h = 64, 48
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "builtin.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer sceneRT.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1, Z: 5}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	sp := newPost3dScenePipeline(t, nil, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float)
	defer sp.pipe.Close()
	defer sp.cam.Close()
	sp.cam.WriteCamera(cam)

	var verts []float32
	verts = post3dAppendBox(verts, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 1, Y: 1, Z: 1}, [3]float32{2.5, 1.5, 0.6}, 1.0)
	vbData := post3dPackFloats(verts)
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "builtin.vb", Size: uint64(len(vbData)), Usage: gpu.UsageVertex, Data: vbData})
	if err != nil {
		t.Fatal(err)
	}
	defer vb.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "builtin.composer",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer composer.Close()

	ssao, err := render3d.NewSSAOPass(nil, dev, render3d.SSAOPassOptions{Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, OutputFormat: gpu.FormatRGBA16Float, Config: render3d.DefaultSSAOConfig()})
	if err != nil {
		t.Fatal(err)
	}
	ssr, err := render3d.NewSSRPass(nil, dev, render3d.SSRPassOptions{Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, OutputFormat: gpu.FormatRGBA16Float, Config: render3d.DefaultSSRConfig()})
	if err != nil {
		t.Fatal(err)
	}
	dof, err := render3d.NewDepthOfFieldPass(nil, dev, render3d.DepthOfFieldPassOptions{Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, OutputFormat: gpu.FormatRGBA16Float, Config: render3d.DefaultDepthOfFieldConfig()})
	if err != nil {
		t.Fatal(err)
	}
	bloom, err := render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, OutputFormat: gpu.FormatRGBA16Float, Config: render3d.DefaultBloomConfig()})
	if err != nil {
		t.Fatal(err)
	}
	anime, err := render3d.NewAnimePostPass(nil, dev, render3d.AnimePostPassOptions{Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, OutputFormat: gpu.FormatRGBA16Float, Config: render3d.DefaultAnimePostConfig()})
	if err != nil {
		t.Fatal(err)
	}
	ae, err := render3d.NewAutoExposurePass(nil, dev, render3d.AutoExposurePassOptions{Config: render3d.DefaultAutoExposure()})
	if err != nil {
		t.Fatal(err)
	}
	tmOpts := render3d.DefaultToneMapOptions()
	tmOpts.AutoExposure = ae
	tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatal(err)
	}
	fxaa, err := render3d.NewFXAAPass(nil, dev, render3d.FXAAPassDesc{TargetFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatal(err)
	}
	lens, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.LensConfig{VignetteStrength: 0.35, VignetteRadius: 0.4, VignetteSoftness: 0.5},
	})
	if err != nil {
		t.Fatal(err)
	}

	aeStage := render3d.NewAutoExposurePostPass(ae)
	aeStage.SetConverge(true)

	for _, p := range []render3d.PostPass{
		render3d.NewSSAOPostPass(ssao),
		render3d.NewSSRPostPass(ssr),
		render3d.NewDepthOfFieldPostPass(dof),
		render3d.NewBloomPostPass(bloom),
		render3d.NewAnimeComposerPass(anime),
		aeStage,
		render3d.NewToneMapPostPass(tm, tmOpts),
		render3d.NewFXAAPostPass(fxaa),
		lens,
	} {
		if err := composer.AddPass(p); err != nil {
			t.Fatalf("AddPass(%s): %v", p.Name(), err)
		}
	}
	if err := composer.SetCamera(cam); err != nil {
		t.Fatalf("SetCamera: %v", err)
	}

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	defer timer.Close()
	composer.SetGPUTimer(timer)

	fc := render3d.NewFrameCapture()
	fc.Arm(render3d.FrameCaptureOptions{SkipTargetReadback: true})
	composer.SetFrameCapture(fc)

	enc := dev.BeginEncoder()
	scenePass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x101820)}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	sp.draw(scenePass, vb, uint32(len(verts)/10))
	scenePass.End()

	timer.BeginFrame()
	fc.BeginFrame(w, h)
	composer.BeginFrame()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{
		SceneColor: sceneRT.Color,
		Depth:      sceneRT.Depth,
		Camera:     render3d.PostCameraUniformsFromCamera(cam),
	}); err != nil {
		t.Fatalf("Execute all built-ins: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	fc.FinishFrame(dev)
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	// Verify auto exposure ran and produced a valid adapted state.
	st, err := ae.ReadState(dev)
	if err != nil {
		t.Fatalf("AutoExposure.ReadState: %v", err)
	}
	if math.IsNaN(float64(st.EV)) || math.IsInf(float64(st.EV), 0) {
		t.Errorf("adapted EV is non-finite: %v", st.EV)
	}

	// Verify FrameCapture recorded all 9 post passes in order.
	captured := fc.Last()
	if captured == nil || len(captured.Passes) != 9 {
		n := 0
		if captured != nil {
			n = len(captured.Passes)
		}
		t.Fatalf("captured passes = %d, want 9", n)
	}
	wantNames := []string{
		"post.ssao", "post.ssr", "post.dof", "post.bloom", "post.anime",
		"post.auto_exposure", "post.tonemap", "post.fxaa", "post.lens",
	}
	for i, want := range wantNames {
		if got := captured.Passes[i].Label; got != want {
			t.Errorf("captured.Passes[%d].Label = %q, want %q", i, got, want)
		}
	}

	// Verify GPUTimer recorded timings for all passes.
	if timings := timer.Last(); len(timings) < len(wantNames) {
		t.Errorf("GPUTimer recorded %d labels, want >= %d", len(timings), len(wantNames))
	}
}

func TestPostComposerZeroSteadyStateAllocs(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "alloc.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sceneRT.Close()

	composer, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label:        "alloc.composer",
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    gpu.FormatRGBA8Unorm,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer composer.Close()

	tm, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{TargetFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatal(err)
	}
	shaderPass, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		Name:        "tint",
		UniformSize: 16,
		FragmentBody: `
			let c = textureSampleLevel(src_color, src_sampler, in.uv, 0.0);
			return vec4<f32>(c.rgb * params.data[0].rgb, c.a);
		`,
	})
	if err != nil {
		t.Fatal(err)
	}
	lensPass, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config: render3d.LensConfig{
			ChromaticAberration: 0.005,
			VignetteStrength:    0.3,
			VignetteRadius:      0.4,
			VignetteSoftness:    0.4,
			GrainStrength:       0.05,
			GrainSeed:           1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_ = composer.AddPass(render3d.NewToneMapPostPass(tm, render3d.DefaultToneMapOptions()))
	_ = composer.AddPass(shaderPass)
	_ = composer.AddPass(lensPass)

	// Warm up caches and lazy ping-pong targets.
	inputs := render3d.PostFrameInputs{SceneColor: sceneRT.Color}
	for i := range 2 {
		enc := dev.BeginEncoder()
		composer.BeginFrame()
		_ = shaderPass.SetUniformFloat4(0, 1, 1, 1, 1)
		lensPass.SetGrainFrame(i)
		if err := composer.Execute(dev, enc, inputs); err != nil {
			t.Fatalf("warmup %d: %v", i, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	// Warm up with fixed steady-state params.
	encWarm := dev.BeginEncoder()
	composer.BeginFrame()
	_ = shaderPass.SetUniformFloat4(0, 0.9, 1.0, 0.95, 1.0)
	lensPass.SetGrainFrame(7)
	if err := composer.Execute(dev, encWarm, inputs); err != nil {
		t.Fatalf("warmup steady: %v", err)
	}
	dev.Submit(encWarm.Finish())
	sr.WaitIdle()

	// Measure steady-state allocations on PostComposer + ToneMapPostPass + ShaderPass + LensPass
	// using noopPassRecorder (same pattern as TestGradingAutoExposureSSRZeroAllocs) so NSGo's
	// software command-encoder list allocations are not attributed to render3d.
	var rec noopPassRecorder
	allocs := testing.AllocsPerRun(50, func() {
		composer.BeginFrame()
		_ = shaderPass.SetUniformFloat4(0, 0.9, 1.0, 0.95, 1.0)
		lensPass.SetGrainFrame(7)
		if err := composer.Execute(dev, &rec, inputs); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	})
	if allocs != 0 {
		t.Errorf("steady-state PostComposer.Execute + ToneMapPostPass + ShaderPass + LensPass allocated %v times/run, want 0", allocs)
	}
}

func TestPostComposerResourcesZeroLeaksAndScopeCapture(t *testing.T) {
	const w, h = 32, 24
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "leak.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sceneRT.Close()

	before := render3d.ResourceSummary()

	// Create inside an explicit scope while an outer scope is running to verify
	// NSGo's core.Scope owner-capture rule (disposing inner scope releases everything).
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	outer := root.Child()
	defer outer.Dispose()
	inner := root.Child()

	outer.Run(func() {
		composer, err := render3d.NewPostComposer(inner, dev, render3d.PostComposerOptions{
			Label:        "leak.composer",
			Width:        w,
			Height:       h,
			HDRFormat:    gpu.FormatRGBA16Float,
			LDRFormat:    gpu.FormatRGBA8Unorm,
			OutputFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewPostComposer: %v", err)
		}
		sp, err := render3d.NewShaderPass(inner, dev, render3d.ShaderPassDesc{
			Name:           "leak_shader",
			RequiredInputs: render3d.PostInputPrevColor,
			UniformSize:    16,
			FragmentBody:   `return textureSampleLevel(src_color, src_sampler, in.uv, 0.0) * 0.5 + textureSampleLevel(prev_color, src_sampler, in.uv, 0.0) * 0.5;`,
		})
		if err != nil {
			t.Fatalf("NewShaderPass: %v", err)
		}
		lp, err := render3d.NewLensPass(inner, dev, render3d.LensPassOptions{
			Label:        "leak_lens",
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       render3d.LensConfig{VignetteStrength: 0.4, VignetteRadius: 0.3, VignetteSoftness: 0.5},
		})
		if err != nil {
			t.Fatalf("NewLensPass: %v", err)
		}
		if err := composer.AddPass(sp); err != nil {
			t.Fatal(err)
		}
		if err := composer.AddPass(lp); err != nil {
			t.Fatal(err)
		}

		enc := dev.BeginEncoder()
		composer.BeginFrame()
		if err := composer.Execute(dev, enc, render3d.PostFrameInputs{SceneColor: sceneRT.Color}); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()

		// Trigger resize retirement as well.
		if err := composer.Resize(dev, w*2, h*2); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		composer.BeginFrame()
	})

	mid := render3d.ResourceSummary()
	if mid.BufferCount <= before.BufferCount || mid.PipelineCount <= before.PipelineCount {
		t.Errorf("expected live tracked resources before dispose: before=%+v mid=%+v", before, mid)
	}

	// Disposing inner (NOT outer) must untrack 100% of resources created with inner.
	inner.Dispose()
	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("GPU resource leak after scope disposal: before=%+v after=%+v", before, after)
	}
}

func TestPostComposerValidationAndErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Nil device -> ErrDeviceLost.
	if _, err := render3d.NewPostComposer(nil, nil, render3d.PostComposerOptions{Width: 16, Height: 16}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewPostComposer(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewShaderPass(nil, nil, render3d.ShaderPassDesc{FragmentBody: "return vec4<f32>(1.0);"}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewShaderPass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewLensPass(nil, nil, render3d.LensPassOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewLensPass(nil dev) = %v, want ErrDeviceLost", err)
	}

	// Invalid ShaderPass descriptors.
	if _, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("empty ShaderPassDesc = %v, want ErrInvalidPostProcess", err)
	}
	if _, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		FragmentBody: "return vec4<f32>(1.0);",
		UniformSize:  12, // not multiple of 16
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("unaligned UniformSize = %v, want ErrInvalidPostProcess", err)
	}
	if _, err := render3d.NewShaderPass(nil, dev, render3d.ShaderPassDesc{
		FragmentBody: "this is not valid wgsl @@@@",
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("invalid WGSL = %v, want ErrInvalidPostProcess", err)
	}

	// Invalid LensConfig.
	if _, err := render3d.NewLensPass(nil, dev, render3d.LensPassOptions{
		Config: render3d.LensConfig{VignetteStrength: float32(math.NaN())},
	}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("NaN LensConfig = %v, want ErrInvalidPostProcess", err)
	}
}
