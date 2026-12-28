package scenemodel_test

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const postW, postH = 96, 64

// gradedDoc is renderImageDoc with ACES tone mapping and adj as environment.adjustments.
func gradedDoc(adj *sceneformat.ColorAdjustDoc) *sceneformat.SceneDoc {
	doc := renderImageDoc(true)
	doc.Environment.Tonemapping = sceneformat.TonemapACES
	doc.Environment.Adjustments = adj
	return doc
}

// reproAdjust is the grade from the #3236 repro: brighter, more contrast, nearly desaturated.
func reproAdjust() *sceneformat.ColorAdjustDoc {
	return &sceneformat.ColorAdjustDoc{Brightness: 1.3, Contrast: 1.6, Saturation: 0.2}
}

func buildDoc(t *testing.T, doc *sceneformat.SceneDoc, assets scenemodel.ModelResolver) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// postFrame is a software GPU with a PostTarget and a linear Renderer drawing into it.
type postFrame struct {
	sr   *gpu.SoftwareRenderer
	post *scenemodel.PostTarget
	r    *scenemodel.Renderer
}

func newPostFrame(t *testing.T, built *scenemodel.Built, w, h int, depth gpu.TextureFormat) *postFrame {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm, DepthFormat: depth})
	if err != nil {
		t.Fatalf("NewPostTarget: %v", err)
	}
	t.Cleanup(func() {
		if err := post.Close(); err != nil {
			t.Errorf("PostTarget.Close: %v", err)
		}
	})
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{ColorFormat: post.ColorFormat(), DepthFormat: post.DepthFormat(), LinearOutput: true})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(float32(w), float32(h))
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	return &postFrame{sr: sr, post: post, r: r}
}

// render records the scene into the post target with Renderer.RecordScene, resolves it into the software swapchain, and returns the frame.
func (f *postFrame) render(t *testing.T) *image.RGBA {
	t.Helper()
	dev := f.sr.Device()
	enc := dev.BeginEncoder()
	f.r.RecordScene(enc, f.post.RenderPassDesc(f.r.ClearColor(core.RGB(0x000000))))
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if err := f.post.Resolve(pass); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	f.sr.WaitIdle()
	if err := f.sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := f.sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func renderPost(t *testing.T, built *scenemodel.Built) *image.RGBA {
	t.Helper()
	return newPostFrame(t, built, postW, postH, gpu.FormatDepth24Plus).render(t)
}

func renderImage(t *testing.T, doc *sceneformat.SceneDoc, assets scenemodel.ModelResolver, opts scenemodel.RenderImageOptions) *image.RGBA {
	t.Helper()
	if opts.Width == 0 {
		opts.Width, opts.Height = postW, postH
	}
	img, err := scenemodel.RenderImage(doc, assets, opts)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// maxChannelDiff returns the largest per-channel RGB difference between a and b and where it is.
func maxChannelDiff(a, b *image.RGBA) (d, x, y int) {
	for py := range a.Bounds().Dy() {
		for px := range a.Bounds().Dx() {
			ca, cb := a.RGBAAt(px, py), b.RGBAAt(px, py)
			for _, v := range [...]int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				if v < 0 {
					v = -v
				}
				if v > d {
					d, x, y = v, px, py
				}
			}
		}
	}
	return d, x, y
}

// chroma is the spread between a pixel's largest and smallest channel: 0 for gray.
func chroma(img *image.RGBA, x, y int) int {
	c := img.RGBAAt(x, y)
	return max(int(c.R), int(c.G), int(c.B)) - min(int(c.R), int(c.G), int(c.B))
}

func TestRenderImageAppliesEnvironmentAdjustments(t *testing.T) {
	plain := renderImage(t, gradedDoc(nil), nil, scenemodel.RenderImageOptions{})
	graded := renderImage(t, gradedDoc(reproAdjust()), nil, scenemodel.RenderImageOptions{})
	if bytes.Equal(plain.Pix, graded.Pix) {
		t.Fatal("a scene with environment.adjustments renders the same as without them")
	}
	// Saturation 0.2 drains most of the color from the blue sky and the lit box.
	for _, p := range [][2]int{{0, 0}, {postW / 2, postH / 2}} {
		if g, u := chroma(graded, p[0], p[1]), chroma(plain, p[0], p[1]); g*2 > u {
			t.Errorf("pixel %v chroma graded %d, ungraded %d: want the grade to desaturate it", p, g, u)
		}
	}
	assertReference(t, gametest.GoldenPath("", "render_image_graded"), graded)
}

func TestPostTargetGradesRecordScene(t *testing.T) {
	graded := renderPost(t, buildDoc(t, gradedDoc(reproAdjust()), nil))
	plain := renderPost(t, buildDoc(t, gradedDoc(nil), nil))
	if bytes.Equal(plain.Pix, graded.Pix) {
		t.Fatal("PostTarget.Resolve ignores environment.adjustments")
	}
	// RenderImage takes the same HDR path for a graded scene.
	if ri := renderImage(t, gradedDoc(reproAdjust()), nil, scenemodel.RenderImageOptions{}); !bytes.Equal(ri.Pix, graded.Pix) {
		d, x, y := maxChannelDiff(ri, graded)
		t.Fatalf("RenderImage differs from Renderer.RecordScene through the post target by %d at (%d, %d)", d, x, y)
	}
	assertReference(t, gametest.GoldenPath("", "post_target_graded"), graded)
}

// lutAssets serves the LUTs the LUT tests name: an inverting .cube, a channel-rotating strip PNG and an identity strip PNG.
func lutAssets(t *testing.T) *scenemodel.Assets {
	t.Helper()
	// Rows run red fastest, then green, then blue.
	invert := []byte("LUT_3D_SIZE 2\n1 1 1\n0 1 1\n1 0 1\n0 0 1\n1 1 0\n0 1 0\n1 0 0\n0 0 0\n")
	rotate, err := render3d.ParseCubeLUT([]byte("LUT_3D_SIZE 2\n0 0 0\n0 1 0\n0 0 1\n0 1 1\n1 0 0\n1 1 0\n1 0 1\n1 1 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := render3d.IdentityLUT(8)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(l *render3d.CubeLUT) []byte {
		img, err := l.StripImage()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	return scenemodel.NewAssets(fstest.MapFS{
		"luts/invert.cube":  {Data: invert},
		"luts/rotate.png":   {Data: encode(rotate)},
		"luts/identity.png": {Data: encode(identity)},
	})
}

func TestRenderImageAppliesLUTs(t *testing.T) {
	assets := lutAssets(t)
	ungraded := renderImage(t, gradedDoc(nil), assets, scenemodel.RenderImageOptions{HDR: true})
	lut := func(path string, strength *float32) *sceneformat.SceneDoc {
		return gradedDoc(&sceneformat.ColorAdjustDoc{LUT: path, LUTStrength: strength})
	}

	inverted := renderImage(t, lut("luts/invert.cube", nil), assets, scenemodel.RenderImageOptions{})
	if d, _, _ := maxChannelDiff(inverted, ungraded); d < 128 {
		t.Fatalf("an inverting .cube LUT changes the frame by at most %d, want it inverted", d)
	}
	sky, inv := ungraded.RGBAAt(0, 0), inverted.RGBAAt(0, 0)
	if absDiff(inv.R, 255-sky.R) > 2 || absDiff(inv.B, 255-sky.B) > 2 {
		t.Errorf("inverted sky = %v, want the inverse of %v", inv, sky)
	}
	assertReference(t, gametest.GoldenPath("", "render_image_lut_cube"), inverted)

	rotated := renderImage(t, lut("luts/rotate.png", nil), assets, scenemodel.RenderImageOptions{})
	if rot := rotated.RGBAAt(0, 0); absDiff(rot.G, sky.R) > 2 || absDiff(rot.B, sky.G) > 2 || absDiff(rot.R, sky.B) > 2 {
		t.Errorf("rotated sky = %v, want the channels of %v rotated", rot, sky)
	}
	assertReference(t, gametest.GoldenPath("", "render_image_lut_strip"), rotated)

	if d, x, y := maxChannelDiff(renderImage(t, lut("luts/identity.png", nil), assets, scenemodel.RenderImageOptions{}), ungraded); d > 1 {
		t.Errorf("an identity LUT changes the frame by %d at (%d, %d), want at most 1", d, x, y)
	}
	if muted := renderImage(t, lut("luts/invert.cube", sceneformat.Float32(0)), assets, scenemodel.RenderImageOptions{}); !bytes.Equal(muted.Pix, ungraded.Pix) {
		d, x, y := maxChannelDiff(muted, ungraded)
		t.Errorf("lutStrength 0 differs from no LUT by %d at (%d, %d)", d, x, y)
	}
}

// TestRenderImageHDRMatchesInShaderToneMap renders scenes without adjustments both ways: the HDR post path must stay within 2/255 per channel of the in-shader tone map for every operator, sky and fog.
func TestRenderImageHDRMatchesInShaderToneMap(t *testing.T) {
	const tol = 2
	assets := scenemodel.NewAssets(fstest.MapFS{"sky.hdr": {Data: makeTinyHDRBytes()}})
	skies := map[string]*sceneformat.SkyDoc{
		"color":      {Kind: sceneformat.SkyColor, Color: "#3366ff"},
		"dark-color": {Kind: sceneformat.SkyColor, Color: "#0b0d12"},
		"gradient":   {Kind: sceneformat.SkyGradient},
		"hdr":        {Kind: sceneformat.SkyHDR, HDR: "sky.hdr"},
	}
	ops := []sceneformat.TonemapMode{sceneformat.TonemapNone, sceneformat.TonemapReinhard, sceneformat.TonemapACES, sceneformat.TonemapNeutral, sceneformat.TonemapAgX}
	for name, sky := range skies {
		for _, op := range ops {
			for _, fog := range []bool{false, true} {
				label := name + "/" + string(op)
				if fog {
					label += "/fog"
				}
				t.Run(label, func(t *testing.T) {
					doc := renderImageDoc(true)
					doc.Environment.Sky = sky
					doc.Environment.Tonemapping = op
					doc.Environment.Exposure = sceneformat.Float32(1.4)
					if fog {
						doc.Environment.Fog = &sceneformat.FogDoc{Mode: sceneformat.FogExp, Density: 0.08, Color: "#c0a080"}
					}
					direct := renderImage(t, doc, assets, scenemodel.RenderImageOptions{Width: 32, Height: 24})
					hdr := renderImage(t, doc, assets, scenemodel.RenderImageOptions{Width: 32, Height: 24, HDR: true})
					if d, x, y := maxChannelDiff(direct, hdr); d > tol {
						t.Errorf("HDR path differs from the in-shader tone map by %d at (%d, %d): %v vs %v", d, x, y, hdr.RGBAAt(x, y), direct.RGBAAt(x, y))
					}
				})
			}
		}
	}
}

func TestPostTargetGradesSkyColorBackground(t *testing.T) {
	built := buildDoc(t, gradedDoc(reproAdjust()), nil)
	f := newPostFrame(t, built, postW, postH, gpu.FormatDepth24Plus)
	// Under LinearOutput the clear color is the linear sky color, not the tone-mapped one.
	if got, tonemapped := f.r.ClearColor(core.RGB(0)), built.Environment.SkyClearColor; got == tonemapped {
		t.Fatalf("ClearColor under LinearOutput = tone-mapped SkyClearColor %v, want the linear sky color", got)
	}
	img := f.render(t)
	// The background and the box get the same grade: both lose most of their color.
	plain := renderImage(t, gradedDoc(nil), nil, scenemodel.RenderImageOptions{HDR: true})
	if g, u := chroma(img, 0, 0), chroma(plain, 0, 0); g*2 > u {
		t.Errorf("sky chroma graded %d, ungraded %d: the background skipped the grade", g, u)
	}
}

// depthViewWGSL draws a depth texture as gray: 255 at the far plane, darker nearer.
const depthViewWGSL = `
@group(0) @binding(0) var depth_tex: texture_depth_2d;
@group(0) @binding(1) var depth_samp: sampler;

struct VOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VOut {
	let x = f32((vid << 1u) & 2u);
	let y = f32(vid & 2u);
	var out: VOut;
	out.pos = vec4<f32>(x * 2.0 - 1.0, 1.0 - y * 2.0, 0.0, 1.0);
	out.uv = vec2<f32>(x, y);
	return out;
}

@fragment
fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let d = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	return vec4<f32>(d, d, d, 1.0);
}
`

func TestPostTargetDepthIsSampleableAfterScenePass(t *testing.T) {
	built := buildDoc(t, gradedDoc(nil), nil)
	f := newPostFrame(t, built, postW, postH, gpu.FormatDepth32Float)
	dev := f.sr.Device()
	depth := f.post.DepthTexture()
	if depth == nil || !depth.Valid() {
		t.Fatal("PostTarget.DepthTexture is nil")
	}
	mod, err := gpu.CompileWGSL(depthViewWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	layout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{Entries: []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	}})
	if err != nil {
		t.Fatalf("layout: %v", err)
	}
	samp, err := dev.CreateSampler(nil, gpu.SamplerDesc{MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge})
	if err != nil {
		t.Fatalf("sampler: %v", err)
	}
	group, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{Layout: layout, Entries: []gpu.BindGroupEntry{{Binding: 0, Texture: depth}, {Binding: 1, Sampler: samp}}})
	if err != nil {
		t.Fatalf("bind group: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Layouts:   []*gpu.BindGroupLayout{layout},
		Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("pipeline: %v", err)
	}

	enc := dev.BeginEncoder()
	f.r.RecordScene(enc, f.post.RenderPassDesc(f.r.ClearColor(core.RGB(0))))
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, group)
	pass.Draw(3, 0)
	pass.End()
	dev.Submit(enc.Finish())
	f.sr.WaitIdle()
	if err := f.sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := f.sr.Image()
	if sky := img.RGBAAt(0, 0); sky.R != 255 {
		t.Errorf("depth at the sky = %v, want the far plane (255)", sky)
	}
	if box := img.RGBAAt(postW/2, postH/2); box.R == 255 || box.R == 0 {
		t.Errorf("depth at the box = %v, want a depth between the near and far planes", box)
	}
}

func TestPostTargetSteadyStateAllocatesNothing(t *testing.T) {
	built := buildDoc(t, gradedDoc(reproAdjust()), nil)
	f := newPostFrame(t, built, postW, postH, gpu.FormatDepth24Plus)
	f.render(t)
	dev := f.sr.Device()
	clear := f.r.ClearColor(core.RGB(0))
	var sink gpu.RenderPassDesc
	if allocs := testing.AllocsPerRun(50, func() { sink = f.post.RenderPassDesc(clear) }); allocs != 0 {
		t.Errorf("RenderPassDesc allocated %v times per frame, want 0", allocs)
	}
	_ = sink
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	if allocs := testing.AllocsPerRun(50, func() {
		if err := f.post.Resolve(pass); err != nil {
			t.Fatalf("Resolve: %v", err)
		}
	}); allocs != 0 {
		t.Errorf("Resolve allocated %v times per frame, want 0", allocs)
	}
	pass.End()
	dev.Submit(enc.Finish())
	f.sr.WaitIdle()
}

// renderPostApp renders the graded scene through a PostTarget into an nsgotest GPU view, as a game's OnFrame would.
func renderPostApp(t *testing.T, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	built := buildDoc(t, gradedDoc(reproAdjust()), nil)
	cam, ok := built.ActiveCamera(float32(postW) / postH)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	var (
		post *scenemodel.PostTarget
		r    *scenemodel.Renderer
	)
	opts := append([]nsgotest.Option{nsgotest.Size(postW, postH), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "viewport",
			Style:  core.Style{Width: core.Pt(postW), Height: core.Pt(postH)},
			OnReady: func(dev *gpu.Device) {
				var err error
				post, err = scenemodel.NewPostTarget(cx, dev, built, scenemodel.PostTargetOptions{Width: postW, Height: postH})
				if err != nil {
					t.Fatalf("NewPostTarget: %v", err)
				}
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{ColorFormat: post.ColorFormat(), DepthFormat: post.DepthFormat(), LinearOutput: true})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetViewport(postW, postH)
			},
			OnFrame: func(frame *gpu.Frame) {
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordScene(frame, post.RenderPassDesc(r.ClearColor(core.RGB(0))))
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "display"})
				if err := post.Resolve(pass); err != nil {
					t.Fatalf("Resolve: %v", err)
				}
				pass.End()
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func TestPostTargetDeterministicOnFullAndNoGPUComputeProfiles(t *testing.T) {
	first := renderPostApp(t)
	second := renderPostApp(t)
	if !bytes.Equal(first.Pix, second.Pix) {
		t.Fatal("two runs of the graded post target differ")
	}
	noCompute := renderPostApp(t, nsgotest.NoGPUCompute())
	if !bytes.Equal(noCompute.Pix, renderPostApp(t, nsgotest.NoGPUCompute()).Pix) {
		t.Fatal("two NoGPUCompute runs of the graded post target differ")
	}
	if d, x, y := maxChannelDiff(first, noCompute); d > 1 {
		t.Errorf("full and NoGPUCompute profiles differ by %d at (%d, %d)", d, x, y)
	}
	// A game's view grades the frame as RenderImage does.
	if d, x, y := maxChannelDiff(first, renderImage(t, gradedDoc(reproAdjust()), nil, scenemodel.RenderImageOptions{})); d > 1 {
		t.Errorf("the graded view differs from RenderImage by %d at (%d, %d)", d, x, y)
	}
}
