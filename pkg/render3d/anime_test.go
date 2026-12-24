package render3d_test

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestAnimeMaterialTagAndSurfaceCPU(t *testing.T) {
	kinds := []struct {
		kind render3d.AnimeMaterialKind
		name string
		cls  float32
	}{
		{render3d.AnimeKindGouacheArch, "gouache_arch", render3d.AnimeGBufClassArch},
		{render3d.AnimeKindGouacheGround, "gouache_ground", render3d.AnimeGBufClassGround},
		{render3d.AnimeKindGouacheFoliage, "gouache_foliage", render3d.AnimeGBufClassFoliage},
		{render3d.AnimeKindCelSubject, "cel_subject", render3d.AnimeGBufClassCel},
		{render3d.AnimeKindLuminous, "luminous", render3d.AnimeGBufClassLuminous},
	}

	for _, tc := range kinds {
		if !tc.kind.Valid() {
			t.Errorf("kind %v should be valid", tc.kind)
		}
		if got := tc.kind.String(); got != tc.name {
			t.Errorf("kind.String() = %q, want %q", got, tc.name)
		}
		for _, sub := range []float32{0.0, 1.0, 2.5, 4.25} {
			packed := render3d.PackAnimeCustomTag(tc.kind, sub)
			gotKind, gotSub := render3d.UnpackAnimeCustomTag(packed)
			if gotKind != tc.kind {
				t.Errorf("UnpackAnimeCustomTag(Pack(%v, %v)) kind = %v", tc.kind, sub, gotKind)
			}
			if !(math.Abs(float64(gotSub-sub)) <= 1e-4) {
				t.Errorf("UnpackAnimeCustomTag(Pack(%v, %v)) sub = %v", tc.kind, sub, gotSub)
			}
		}
		if got := render3d.AnimeGBufferClass(tc.kind, 0.1, 1.0, false); !(math.Abs(float64(got-tc.cls)) <= 1e-5) {
			t.Errorf("AnimeGBufferClass(%v) = %v, want %v", tc.kind, got, tc.cls)
		}
	}

	if render3d.AnimeMaterialKind(99).Valid() {
		t.Error("out-of-range AnimeMaterialKind(99) reported Valid()")
	}
	if got := render3d.AnimeMaterialKind(99).String(); got != "unknown" {
		t.Errorf("AnimeMaterialKind(99).String() = %q, want unknown", got)
	}
	if gotKind, _ := render3d.UnpackAnimeCustomTag(-1.0); gotKind != render3d.AnimeKindGouacheArch {
		t.Errorf("negative tag unpacked to %v, want AnimeKindGouacheArch", gotKind)
	}
	// Daytime unlit luminous fixture falls back to crisp cel ink until NightGlow > 0.25.
	if got := render3d.AnimeGBufferClass(render3d.AnimeKindLuminous, 0.0, 0.0, false); got != render3d.AnimeGBufClassCel {
		t.Errorf("daytime luminous class = %v, want %v", got, render3d.AnimeGBufClassCel)
	}
	// High emissive peak auto-promotes non-luminous materials to AnimeGBufClassLuminous.
	if got := render3d.AnimeGBufferClass(render3d.AnimeKindGouacheArch, 1.2, 0.9, false); got != render3d.AnimeGBufClassLuminous {
		t.Errorf("emissive promotion class = %v, want %v", got, render3d.AnimeGBufClassLuminous)
	}
	// forceArch overrides class to AnimeGBufClassArch.
	if got := render3d.AnimeGBufferClass(render3d.AnimeKindCelSubject, 2.0, 1.0, true); got != render3d.AnimeGBufClassArch {
		t.Errorf("forceArch class = %v, want %v", got, render3d.AnimeGBufClassArch)
	}

	// Nyquist-band-limited diagonal glass bands highlight close-up panes and fade out cleanly at large derivative widths.
	if hi := render3d.AnimeGlassBands(0.25, 0.02); !(hi >= 0.8) {
		t.Errorf("AnimeGlassBands(0.25, 0.02) = %.3f, want >= 0.8", hi)
	}
	if farBand := render3d.AnimeGlassBands(0.25, 0.50); farBand != 0 {
		t.Errorf("AnimeGlassBands(0.25, 0.50) = %.3f, want 0", farBand)
	}

	env := render3d.DefaultAnimeEnv()
	baseIn := render3d.AnimeSurfaceInput{
		WorldPos:           math3d.Vec3{X: 2.3, Y: 1.7, Z: -4.1},
		GeomNormal:         math3d.Vec3{X: 0.2, Y: 0.9, Z: 0.35}.Norm(),
		ViewDir:            math3d.Vec3{Z: 1},
		Dist:               12.0,
		BaseColor:          math3d.Vec3{X: 0.62, Y: 0.48, Z: 0.36},
		Roughness:          0.55,
		Metallic:           0.1,
		ShadowVis:          1.0,
		AmbientOcc:         0.92,
		WorldUVFilterWidth: 0.01,
		BandFilterWidth:    0.04,
	}

	// 1. Gouache architecture exhibits organic triplanar brushwork variation across world positions.
	inArchA := baseIn
	inArchA.GeomNormal = math3d.Vec3{Z: 1}
	inArchA.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 0.0)
	inArchB := inArchA
	inArchB.WorldPos = math3d.Vec3{X: 5.9, Y: 3.1, Z: -4.1}
	cA := render3d.EvaluateAnimeSurface(inArchA, env)
	cB := render3d.EvaluateAnimeSurface(inArchB, env)
	diffArch := math.Abs(float64(cA[0]-cB[0])) + math.Abs(float64(cA[1]-cB[1])) + math.Abs(float64(cA[2]-cB[2]))
	if !(diffArch >= 0.015) {
		t.Errorf("gouache architecture showed no brushwork variation across world space: cA=%v cB=%v", cA, cB)
	}

	// 2. Damp gouache ground darkens and shifts cool relative to dry sunlit ground.
	inDry := baseIn
	inDry.GeomNormal = math3d.Vec3Up()
	inDry.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheGround, 0.0)
	inWet := inDry
	inWet.Damp = 0.85
	inWet.Puddle = 0.40
	inWet.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheGround, 1.0)
	cDry := render3d.EvaluateAnimeSurface(inDry, env)
	cWet := render3d.EvaluateAnimeSurface(inWet, env)
	if !(cWet[0] < cDry[0]-0.03) {
		t.Errorf("wet gouache ground did not darken/cool warm red channel: dry=%v wet=%v", cDry, cWet)
	}

	// 3. Cel subject track produces clean contrast between sunlit and shadowed bands plus posterized local light pools.
	inCelLit := baseIn
	inCelLit.GeomNormal = env.SunDir
	inCelLit.ViewDir = env.SunDir
	inCelLit.Roughness = 0.08
	inCelLit.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 2.0)
	inCelLit.LocalLights = math3d.Vec3{X: 0.45, Y: 0.25, Z: 0.10}
	inCelShad := inCelLit
	inCelShad.ShadowVis = 0.0
	inCelShad.LocalLights = math3d.Vec3Zero()
	cCelLit := render3d.EvaluateAnimeSurface(inCelLit, env)
	cCelShad := render3d.EvaluateAnimeSurface(inCelShad, env)
	lumaLit := 0.2126*cCelLit[0] + 0.7152*cCelLit[1] + 0.0722*cCelLit[2]
	lumaShad := 0.2126*cCelShad[0] + 0.7152*cCelShad[1] + 0.0722*cCelShad[2]
	if !(lumaLit > lumaShad+0.20) {
		t.Errorf("cel lit luma %.3f not distinctly brighter than shadow band %.3f", lumaLit, lumaShad)
	}

	// 4. Luminous track preserves HDR halation carry above 1.0 at night for downstream film halation.
	nightEnv := env
	nightEnv.NightGlow = 1.25
	nightEnv.SunColor = math3d.Vec3{X: 0.05, Y: 0.06, Z: 0.10}
	inLum := baseIn
	inLum.Emissive = math3d.Vec3{X: 1.4, Y: 0.85, Z: 0.30}
	inLum.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindLuminous, 0.0)
	cLum := render3d.EvaluateAnimeSurface(inLum, nightEnv)
	if !(max(cLum[0], max(cLum[1], cLum[2])) > 1.05) {
		t.Errorf("luminous night surface did not preserve HDR peak > 1.05: %v", cLum)
	}

	// 5. Layered cerulean aerial haze shifts distant background colors toward cool sky blue when HazeEnabled is set.
	hazeEnv := env
	hazeEnv.HazeEnabled = true
	cNear := render3d.EvaluateAnimeSurface(inArchA, hazeEnv)
	farIn := inArchA
	farIn.Dist = 480.0
	cFar := render3d.EvaluateAnimeSurface(farIn, hazeEnv)
	if !(cFar[2] > cNear[2]+0.08) {
		t.Errorf("distant gouache surface did not pick up cerulean aerial haze: near=%v far=%v", cNear, cFar)
	}
}

func TestAnimeSurfaceWGSLParityWithCPU(t *testing.T) {
	// Verify that AnimeSurfaceWGSL and AnimeGBufferHelpersWGSL compile cleanly and match
	// EvaluateAnimeSurface / AnimeGBufferClass across all 5 AnimeMaterialKind tracks.
	const parityWGSL = `
struct ParityVSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_parity(@builtin(vertex_index) vid: u32) -> ParityVSOut {
	var out: ParityVSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
` + render3d.AnimeGBufferHelpersWGSL + render3d.AnimeSurfaceWGSL + `
@fragment
fn fs_parity(in: ParityVSOut) -> @location(0) vec4<f32> {
	let col_idx = u32(clamp(floor(in.uv.x * 6.0), 0.0, 5.0));
	let env = default_anime_env(
		normalize(vec3<f32>(0.42, 0.78, 0.46)),
		vec3<f32>(1.05, 0.98, 0.88),
		vec3<f32>(0.32, 0.46, 0.78),
	);

	var s: AnimeSurfaceInput;
	s.world_pos = vec3<f32>(3.25, 1.85, -6.5);
	s.geom_normal = normalize(vec3<f32>(0.25, 0.85, 0.45));
	s.view_dir = vec3<f32>(0.0, 0.0, 1.0);
	s.dist = 12.0;
	s.base_color = vec3<f32>(0.58, 0.46, 0.34);
	s.metallic = 0.08;
	s.roughness = 0.52;
	s.raw_tag = 0.0;
	s.shadow_vis = 0.85;
	s.ambient_occ = 0.90;
	s.damp = 0.0;
	s.puddle = 0.0;
	s.local_lights = vec3<f32>(0.18, 0.12, 0.05);
	s.emissive = vec3<f32>(0.0);

	if (col_idx == 0u) {
		s.raw_tag = 1.0; // GouacheArch subTag=1
		return shade_anime_surface_filtered(s, env, 0.01, 0.06);
	}
	if (col_idx == 1u) {
		s.geom_normal = vec3<f32>(0.0, 1.0, 0.0);
		s.damp = 0.75;
		s.raw_tag = 8.0 + 1.0; // GouacheGround damp
		return shade_anime_surface_filtered(s, env, 0.01, 0.06);
	}
	if (col_idx == 2u) {
		s.raw_tag = 16.0; // GouacheFoliage
		return shade_anime_surface_filtered(s, env, 0.01, 0.06);
	}
	if (col_idx == 3u) {
		s.roughness = 0.12;
		s.raw_tag = 24.0 + 2.0; // CelSubject glossy
		return shade_anime_surface_filtered(s, env, 0.01, 0.06);
	}
	if (col_idx == 4u) {
		s.emissive = vec3<f32>(0.65, 0.42, 0.15);
		s.raw_tag = 32.0; // Luminous
		return shade_anime_surface_filtered(s, env, 0.01, 0.06);
	}
	// Column 5 checks encode_anime_gbuf + eval_anime_gbuf_class.
	let cls = eval_anime_gbuf_class(24.0, vec3<f32>(0.0), 1.0, false);
	return encode_anime_gbuf(s.geom_normal, true, cls);
}
`

	const w, h = 60, 8
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	mod, err := gpu.CompileWGSL(parityWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL(AnimeSurfaceWGSL): %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:    "anime.parity",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_parity"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_parity"},
		Primitive: gpu.PrimitiveState{
			Topology: gpu.TopologyTriangleList,
			CullMode: gpu.CullNone,
		},
		Targets: []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	pass.SetPipeline(pipe)
	pass.Draw(3, 0)
	pass.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	env := render3d.DefaultAnimeEnv()
	base := render3d.AnimeSurfaceInput{
		WorldPos:           math3d.Vec3{X: 3.25, Y: 1.85, Z: -6.5},
		GeomNormal:         math3d.Vec3{X: 0.25, Y: 0.85, Z: 0.45}.Norm(),
		ViewDir:            math3d.Vec3{Z: 1},
		Dist:               12.0,
		BaseColor:          math3d.Vec3{X: 0.58, Y: 0.46, Z: 0.34},
		Metallic:           0.08,
		Roughness:          0.52,
		ShadowVis:          0.85,
		AmbientOcc:         0.90,
		LocalLights:        math3d.Vec3{X: 0.18, Y: 0.12, Z: 0.05},
		WorldUVFilterWidth: 0.01,
		BandFilterWidth:    0.06,
	}

	clampLDR := func(c [4]float32) [4]float32 {
		for i := range 4 {
			if c[i] < 0 {
				c[i] = 0
			} else if c[i] > 1 {
				c[i] = 1
			}
		}
		return c
	}

	cases := []struct {
		name string
		x    int
		want [4]float32
	}{
		{
			name: "gouache_arch",
			x:    5,
			want: func() [4]float32 {
				in := base
				in.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 1.0)
				return clampLDR(render3d.EvaluateAnimeSurface(in, env))
			}(),
		},
		{
			name: "gouache_ground_damp",
			x:    15,
			want: func() [4]float32 {
				in := base
				in.GeomNormal = math3d.Vec3Up()
				in.Damp = 0.75
				in.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheGround, 1.0)
				return clampLDR(render3d.EvaluateAnimeSurface(in, env))
			}(),
		},
		{
			name: "gouache_foliage",
			x:    25,
			want: func() [4]float32 {
				in := base
				in.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheFoliage, 0.0)
				return clampLDR(render3d.EvaluateAnimeSurface(in, env))
			}(),
		},
		{
			name: "cel_subject",
			x:    35,
			want: func() [4]float32 {
				in := base
				in.Roughness = 0.12
				in.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 2.0)
				return clampLDR(render3d.EvaluateAnimeSurface(in, env))
			}(),
		},
		{
			name: "luminous_clamped_ldr",
			x:    45,
			want: func() [4]float32 {
				in := base
				in.Emissive = math3d.Vec3{X: 0.65, Y: 0.42, Z: 0.15}
				in.CustomTag = render3d.PackAnimeCustomTag(render3d.AnimeKindLuminous, 0.0)
				return clampLDR(render3d.EvaluateAnimeSurface(in, env))
			}(),
		},
		{
			name: "gbuffer_encode",
			x:    55,
			want: [4]float32{
				base.GeomNormal.X*0.5 + 0.5,
				base.GeomNormal.Y*0.5 + 0.5,
				base.GeomNormal.Z*0.5 + 0.5,
				render3d.AnimeGBufClassCel,
			},
		},
	}

	for _, tc := range cases {
		px := img.RGBAAt(tc.x, h/2)
		got := [4]float32{
			float32(px.R) / 255.0,
			float32(px.G) / 255.0,
			float32(px.B) / 255.0,
			float32(px.A) / 255.0,
		}
		for ch := range 4 {
			if !(math.Abs(float64(got[ch]-tc.want[ch])) <= 0.025) {
				t.Errorf("%s channel %d: GPU=%.3f CPU=%.3f", tc.name, ch, got[ch], tc.want[ch])
			}
		}
	}
}

func TestAnimeGBufferTargetAndStaticPipeline(t *testing.T) {
	const w, h = 64, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	if _, err := gpu.CompileWGSL(render3d.AnimeStaticGBufferWGSLAt(1, 0)); err != nil {
		t.Fatalf("CompileWGSL(AnimeStaticGBufferWGSLAt): %v", err)
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()

	pal, err := render3d.NewStaticMaterialPalette(nil, dev, []render3d.StaticPaletteSlot{
		{
			Material:  render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Alpha: 1, Roughness: 0.8},
			CustomTag: render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheGround, 0),
		},
		{
			Material:  render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.2}, Alpha: 1, Roughness: 0.3},
			CustomTag: render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 2),
		},
		{
			Material:  render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 0.8, Z: 0.4}, Alpha: 1, Roughness: 0.4, Emissive: math3d.Vec3{X: 1.5, Y: 1.1, Z: 0.4}},
			CustomTag: render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 0),
		},
	}, false)
	if err != nil {
		t.Fatalf("NewStaticMaterialPalette: %v", err)
	}
	defer func() { _ = pal.Close() }()

	gbuf, err := render3d.NewAnimeGBufferTarget(nil, dev, render3d.AnimeGBufferTargetOptions{
		Width:       w,
		Height:      h,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewAnimeGBufferTarget: %v", err)
	}
	defer func() { _ = gbuf.Close() }()

	if !gbuf.Valid() || gbuf.Width() != w || gbuf.Height() != h || gbuf.DepthFormat() != gpu.FormatDepth32Float ||
		gbuf.RenderTarget() == nil || gbuf.ColorTexture() == nil || gbuf.DepthTexture() == nil {
		t.Fatalf("unexpected AnimeGBufferTarget state")
	}

	layouts := []*gpu.BindGroupLayout{render3d.CameraGroup: camBuf.Layout(), 1: pal.Layout()}
	pipe, err := render3d.NewAnimeStaticGBufferPipeline(nil, dev, 1, 0, render3d.AnimeStaticGBufferPipelineOptions{
		Layouts:     layouts,
		CullMode:    gpu.CullNone,
		DepthFormat: gbuf.DepthFormat(),
	})
	if err != nil {
		t.Fatalf("NewAnimeStaticGBufferPipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	archPipe, err := render3d.NewAnimeStaticGBufferPipeline(nil, dev, 1, 0, render3d.AnimeStaticGBufferPipelineOptions{
		Layouts:     layouts,
		CullMode:    gpu.CullNone,
		DepthFormat: gbuf.DepthFormat(),
		ForceArch:   true,
	})
	if err != nil {
		t.Fatalf("NewAnimeStaticGBufferPipeline(ForceArch): %v", err)
	}
	defer func() { _ = archPipe.Close() }()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.8, Z: 0},
			{X: 0.5, Y: -0.8, Z: 0},
			{X: 0.5, Y: 0.8, Z: 0},
			{X: -0.5, Y: 0.8, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	tex := render3d.UnboundStaticTextureKey()
	batch, err := render3d.BuildStaticMegaBatch(nil, dev, []render3d.StaticBatchSource{
		{Mesh: quad, World: math3d.Translate(math3d.Vec3{X: -1.3, Z: -3}), MaterialSlot: 0, Textures: tex},
		{Mesh: quad, World: math3d.Translate(math3d.Vec3{X: 0.0, Z: -3}), MaterialSlot: 1, Textures: tex},
		{Mesh: quad, World: math3d.Translate(math3d.Vec3{X: 1.3, Z: -3}), MaterialSlot: 2, Textures: tex},
	}, render3d.StaticMegaBatchOptions{CellX: 32, CellZ: 32})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch: %v", err)
	}
	defer func() { _ = batch.Close() }()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 1}, 3.6, float32(w)/float32(h), 0.1, 20)
	cam.LookAt(math3d.Vec3{Z: -3}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	// Blit gbuf.ColorTexture() onto the software swapchain so we can inspect RGBA channels directly.
	const inspectBlitWGSL = `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VSOut {
	var out: VSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
@group(0) @binding(0) var t: texture_2d<f32>;
@group(0) @binding(1) var s: sampler;
@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(t, s, in.uv, 0.0);
}
`
	blitMod, err := gpu.CompileWGSL(inspectBlitWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL blit: %v", err)
	}
	blitLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc blit: %v", err)
	}
	defer func() { _ = blitLayout.Close() }()
	blitPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:    gpu.ShaderStage{Module: blitMod, EntryPoint: "vs_main"},
		Fragment:  gpu.ShaderStage{Module: blitMod, EntryPoint: "fs_main"},
		Layouts:   []*gpu.BindGroupLayout{blitLayout},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline blit: %v", err)
	}
	defer func() { _ = blitPipe.Close() }()
	samp, err := dev.CreateSampler(nil, gpu.SamplerDesc{MinFilter: gpu.FilterNearest, MagFilter: gpu.FilterNearest})
	if err != nil {
		t.Fatalf("CreateSampler: %v", err)
	}
	defer func() { _ = samp.Close() }()
	blitBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout: blitLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: gbuf.ColorTexture()},
			{Binding: 1, Sampler: samp},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc blit: %v", err)
	}
	defer func() { _ = blitBG.Close() }()

	enc := dev.BeginEncoder()
	pass := gbuf.BeginPass(enc)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pal.Bind(pass, 1)
	vis := batch.FilterVisible(render3d.StaticCullParams{ViewProj: cam.ViewProj(), Eye: cam.Pos}, nil)
	draws := batch.Draws()
	var lastVB, lastIB *gpu.Buffer
	for _, idx := range vis.DrawsFor(render3d.StaticPipeOpaque) {
		draws[idx].Draw(pass, &lastVB, &lastIB)
	}
	pass.End()

	outPass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
	})
	outPass.SetPipeline(blitPipe)
	outPass.SetBindGroup(0, blitBG)
	outPass.Draw(3, 0)
	outPass.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	// Top corner is sky (alpha == 0.00, RGB == 0.5, 0.5, 1.0).
	skyPx := img.RGBAAt(1, 1)
	if skyPx.A != 0 || skyPx.B < 245 {
		t.Errorf("sky G-Buffer clear = %+v, want alpha=0 and +Z normal", skyPx)
	}

	checkClassAtWorld := func(label string, wx float32, wantCls float32) {
		pt, _, ok := cam.WorldToScreen(math3d.Vec3{X: wx, Y: 0, Z: -3}, w, h)
		if !ok {
			t.Fatalf("%s out of screen", label)
		}
		px := img.RGBAAt(int(pt.X), int(pt.Y))
		gotCls := float32(px.A) / 255.0
		if !(math.Abs(float64(gotCls-wantCls)) <= 0.02) {
			t.Errorf("%s G-Buffer alpha class = %.3f, want %.3f (px=%+v)", label, gotCls, wantCls, px)
		}
		// Normal is (0, 0, +1) -> (128, 128, 255).
		if px.B < 245 {
			t.Errorf("%s G-Buffer +Z normal B = %d, want >= 245", label, px.B)
		}
	}
	checkClassAtWorld("gouache_ground", -1.3, render3d.AnimeGBufClassGround)
	checkClassAtWorld("cel_subject", 0.0, render3d.AnimeGBufClassCel)
	checkClassAtWorld("emissive_promoted_luminous", 1.3, render3d.AnimeGBufClassLuminous)

	if err := gbuf.Resize(dev, 32, 16); err != nil {
		t.Fatalf("gbuf.Resize: %v", err)
	}
	if gbuf.Width() != 32 || gbuf.Height() != 16 {
		t.Errorf("gbuf size after Resize = %dx%d, want 32x16", gbuf.Width(), gbuf.Height())
	}
}

// animeSceneWGSL renders test 3D geometry into both HDR scene color and optional RGBA8Unorm AnimeGBufferTarget.
const animeSceneWGSL = render3d.CameraWGSL + render3d.AnimeGBufferHelpersWGSL + render3d.AnimeSurfaceWGSL + `
struct AnimeTestVertIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) color: vec4<f32>, // rgb = base_color or HDR emissive, a = packed anime custom_tag (negative => HDR emissive lantern)
}

struct AnimeTestVertOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) color: vec4<f32>,
}

@vertex
fn vs_scene(in: AnimeTestVertIn) -> AnimeTestVertOut {
	var out: AnimeTestVertOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.world_pos = in.pos;
	out.normal = in.normal;
	out.color = in.color;
	return out;
}

@fragment
fn fs_scene(in: AnimeTestVertOut) -> @location(0) vec4<f32> {
	var env = default_anime_env(
		normalize(vec3<f32>(0.42, 0.78, 0.46)),
		vec3<f32>(1.05, 0.98, 0.88),
		vec3<f32>(0.32, 0.46, 0.78),
	);
	let to_eye = camera.eye.xyz - in.world_pos * camera.eye.w;
	let dist = max(length(to_eye), 1e-4);
	var s: AnimeSurfaceInput;
	s.world_pos = in.world_pos;
	s.geom_normal = normalize(in.normal);
	s.view_dir = to_eye / dist;
	s.dist = dist;
	s.metallic = 0.0;
	s.roughness = 0.55;
	s.shadow_vis = 1.0;
	s.ambient_occ = 1.0;
	s.damp = 0.0;
	s.puddle = 0.0;
	s.local_lights = vec3<f32>(0.0);
	if (in.color.a < -0.5) {
		s.base_color = vec3<f32>(0.2, 0.15, 0.1);
		s.emissive = in.color.rgb;
		s.raw_tag = 32.0; // AnimeKindLuminous
		env.night_glow = 1.0;
	} else {
		s.base_color = in.color.rgb;
		s.emissive = vec3<f32>(0.0);
		s.raw_tag = in.color.a;
	}
	return shade_anime_surface_env(s, env, -1.0);
}

@fragment
fn fs_gbuf(in: AnimeTestVertOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	if (in.color.a < -0.5) {
		return encode_anime_gbuf(in.normal, front_facing, 0.94);
	}
	let cls = eval_anime_gbuf_class(in.color.a, vec3<f32>(0.0), 0.0, false);
	return encode_anime_gbuf(in.normal, front_facing, cls);
}
`

func TestAnimePostPassAndStackRendering(t *testing.T) {
	const w, h = 128, 96
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()

	mod, err := gpu.CompileWGSL(animeSceneWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	vLayout := gpu.VertexBufferLayout{
		Stride: 10 * 4,
		Attributes: []gpu.VertexAttribute{
			{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
			{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
			{Location: 2, Offset: 6 * 4, Format: gpu.VertexFloat32x4},
		},
	}
	scenePipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "anime.test.scene",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_scene"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_scene"},
		Layouts:       []*gpu.BindGroupLayout{render3d.CameraGroup: camBuf.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline scene: %v", err)
	}
	defer func() { _ = scenePipe.Close() }()

	gbufPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "anime.test.gbuf",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_scene"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_gbuf"},
		Layouts:       []*gpu.BindGroupLayout{render3d.CameraGroup: camBuf.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{vLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth32Float, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline gbuf: %v", err)
	}
	defer func() { _ = gbufPipe.Close() }()

	// Build a scene with:
	// 1. A tilted receding flat gouache wall on the left (tests 1/z planar invariance: zero false interior ink lines).
	// 2. A cel-shaded foreground cube in the center-left (tests crisp cel silhouette + 90-degree internal normal crease).
	// 3. A bright HDR luminous lantern panel on the right against dark sky (tests luminous ink suppression + 80s film halation).
	var verts []float32
	wallNormal := math3d.Vec3{X: 0.45, Y: 0.0, Z: 0.893}.Norm()
	wallTag := render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 0)
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -3.4, Y: -2.2, Z: -3.2},
		math3d.Vec3{X: -1.1, Y: -2.2, Z: -4.35},
		math3d.Vec3{X: -1.1, Y: 2.2, Z: -4.35},
		math3d.Vec3{X: -3.4, Y: 2.2, Z: -3.2},
		wallNormal, [3]float32{0.82, 0.78, 0.70}, wallTag)

	celTag := render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 0)
	verts = post3dAppendBox(verts, math3d.Vec3{X: -0.45, Y: -0.1, Z: -1.2}, math3d.Vec3{X: 0.55, Y: 0.55, Z: 0.55}, [3]float32{0.86, 0.42, 0.34}, celTag)

	// HDR luminous lantern panel on the right (mode -1.0 => HDR emissive).
	verts = post3dAppendBox(verts, math3d.Vec3{X: 1.45, Y: 0.1, Z: -1.5}, math3d.Vec3{X: 0.32, Y: 0.42, Z: 0.25}, [3]float32{2.2, 1.35, 0.45}, -1.0)

	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "anime.test.vb",
		Usage: gpu.UsageVertex,
		Data:  post3dPackFloats(verts),
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer func() { _ = vb.Close() }()
	vertCount := uint32(len(verts) / 10)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.4, Y: 0.6, Z: 3.4}, math3d.DegToRad(46), float32(w)/float32(h), 0.2, 80.0)
	cam.LookAt(math3d.Vec3{X: 0.0, Y: 0.0, Z: -1.5}, math3d.Vec3Up())

	gbuf, err := render3d.NewAnimeGBufferTarget(nil, dev, render3d.AnimeGBufferTargetOptions{
		Width:       w,
		Height:      h,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewAnimeGBufferTarget: %v", err)
	}
	defer func() { _ = gbuf.Close() }()

	animeCfg := render3d.AnimePostConfigFromCamera(cam)
	animeCfg.InkStrength = 1.0
	animeCfg.HalationIntensity = 1.15
	animeCfg.StarburstIntensity = 1.0
	animeCfg.Vignette = 0.0
	animeCfg.FilmShadowLift = 0.0

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth32Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		EnableAnime:  true,
		Anime:        animeCfg,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	defer func() { _ = stack.Close() }()
	if stack.Anime() == nil || !stack.Anime().Valid() {
		t.Fatal("stack.Anime() is nil or invalid")
	}

	fc := render3d.NewFrameCapture()
	stack.SetFrameCapture(fc)

	renderStack := func(enableAnime, useGBuf, externalDepthOnly bool, cfg render3d.AnimePostConfig) *image.RGBA {
		if err := stack.SetAnime(enableAnime, cfg); err != nil {
			t.Fatalf("SetAnime: %v", err)
		}
		if useGBuf {
			stack.SetAnimeGBuffer(gbuf.ColorTexture(), gbuf.DepthTexture())
		} else {
			stack.SetAnimeGBuffer(nil, nil)
		}
		camBuf.WriteCamera(cam)
		enc := dev.BeginEncoder()

		if useGBuf {
			gp := gbuf.BeginPass(enc)
			gp.SetPipeline(gbufPipe)
			gp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			gp.SetVertexBuffer(0, vb, 0)
			gp.Draw(vertCount, 0)
			gp.End()
		}

		sp := stack.BeginScenePass(enc, core.RGB(0x090c14))
		sp.SetPipeline(scenePipe)
		sp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		sp.SetVertexBuffer(0, vb, 0)
		sp.Draw(vertCount, 0)
		sp.End()

		var err error
		if externalDepthOnly {
			// Simulates a 4x MSAA forward renderer passing resolved 1x color with depthTex == nil
			// while relying on the 1x depth texture bound via SetAnimeGBuffer.
			err = stack.Apply(dev, enc, stack.SceneTarget().Color, nil, nil)
		} else {
			err = stack.ApplyScene(dev, enc, nil)
		}
		if err != nil {
			t.Fatalf("PostStack3D apply: %v", err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	// 1. Raw un-inked / un-halated baseline vs G-Buffer anime post-processed frame.
	noInkNoHalCfg := animeCfg
	noInkNoHalCfg.InkStrength = 0
	noInkNoHalCfg.HalationIntensity = 0
	noInkNoHalCfg.StandSoftness = 0
	noInkNoHalCfg.ChromaticWarmth = 0
	rawImg := renderStack(false, false, false, animeCfg)

	fc.Arm(render3d.FrameCaptureOptions{SkipTargetReadback: true})
	fc.BeginFrame(w, h)
	gbufImg := renderStack(true, true, false, animeCfg)
	fc.FinishFrame(dev)
	captured := fc.Last()
	if captured == nil || len(captured.Passes) == 0 || captured.Passes[0].Label != "post.anime" {
		t.Errorf("FrameCapture did not record post.anime pass: %+v", captured)
	}

	// 4x MSAA external resolve path (depthTex == nil, depth supplied by SetAnimeGBuffer) must match ApplyScene.
	msaaResolvePathImg := renderStack(true, true, true, animeCfg)
	if diff := post3dMaxChannelDiff(gbufImg, msaaResolvePathImg); diff > 1 {
		t.Errorf("external 1x G-Buffer depth path differed from ApplyScene by %d", diff)
	}

	// Depth-only fallback mode (no G-Buffer texture).
	depthOnlyImg := renderStack(true, false, false, animeCfg)

	// Verify silhouette & crease ink darkening on the foreground cel cube in BOTH G-Buffer and depth-only modes.
	cubeMinPt, _, ok1 := cam.WorldToScreen(math3d.Vec3{X: -1.1, Y: -0.75, Z: -0.6}, w, h)
	cubeMaxPt, _, ok2 := cam.WorldToScreen(math3d.Vec3{X: 0.25, Y: 0.65, Z: -1.8}, w, h)
	if !ok1 || !ok2 {
		t.Fatalf("cube bounds out of view")
	}
	x0 := max(2, min(int(cubeMinPt.X), int(cubeMaxPt.X))-4)
	x1 := min(w-2, max(int(cubeMinPt.X), int(cubeMaxPt.X))+4)
	y0 := max(2, min(int(cubeMinPt.Y), int(cubeMaxPt.Y))-4)
	y1 := min(h-2, max(int(cubeMinPt.Y), int(cubeMaxPt.Y))+4)

	countInkPixels := func(after *image.RGBA) int {
		inked := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if post3dLuma(rawImg, x, y)-post3dLuma(after, x, y) > 0.10 {
					inked++
				}
			}
		}
		return inked
	}
	if n := countInkPixels(gbufImg); n < 35 {
		t.Errorf("G-Buffer mode drew only %d ink pixels around cel cube, want >= 35", n)
	}
	if n := countInkPixels(depthOnlyImg); n < 30 {
		t.Errorf("depth-only fallback mode drew only %d ink pixels around cel cube, want >= 30", n)
	}

	// Verify 1/z planar invariance: interior of the tilted receding flat wall must NOT suffer false depth-staircase ink lines.
	wallInteriorPt, _, okWall := cam.WorldToScreen(math3d.Vec3{X: -2.4, Y: 0.0, Z: -3.7}, w, h)
	if !okWall {
		t.Fatal("tilted wall center out of view")
	}
	wx, wy := int(wallInteriorPt.X), int(wallInteriorPt.Y)
	for y := max(2, wy-4); y <= min(h-3, wy+4); y++ {
		for x := max(2, wx-4); x <= min(w-3, wx+4); x++ {
			dropGBuf := post3dLuma(rawImg, x, y) - post3dLuma(gbufImg, x, y)
			dropDepth := post3dLuma(rawImg, x, y) - post3dLuma(depthOnlyImg, x, y)
			if !(dropGBuf <= 0.06) {
				t.Fatalf("false ink line inside tilted flat wall (G-Buffer) at (%d,%d): luma drop %.3f", x, y, dropGBuf)
			}
			if !(dropDepth <= 0.06) {
				t.Fatalf("false ink line inside tilted flat wall (depth-only) at (%d,%d): luma drop %.3f", x, y, dropDepth)
			}
		}
	}

	// Verify 1980s warm film-base halation around the bright HDR lantern on the right half of the image,
	// while preserving the crisp bright lantern core (not darkened by ink lines).
	lanternPt, _, okLantern := cam.WorldToScreen(math3d.Vec3{X: 1.45, Y: 0.1, Z: -1.5}, w, h)
	if !okLantern {
		t.Fatal("lantern out of view")
	}
	lx, ly := int(lanternPt.X), int(lanternPt.Y)
	if coreLuma := post3dLuma(gbufImg, lx, ly); !(coreLuma >= 0.85) {
		t.Errorf("luminous lantern core was darkened unexpectedly: luma=%.3f, want >= 0.85", coreLuma)
	}
	warmHaloPixels := 0
	for y := max(0, ly-18); y < min(h, ly+18); y++ {
		for x := max(w/2, lx-18); x < min(w, lx+18); x++ {
			rawC := rawImg.RGBAAt(x, y)
			halC := gbufImg.RGBAAt(x, y)
			// Dark sky pixel around lantern receives warm amber-red halation (R gain > B gain).
			if rawC.R < 25 && int(halC.R)-int(rawC.R) >= 12 && int(halC.R) > int(halC.B) {
				warmHaloPixels++
			}
		}
	}
	if warmHaloPixels < 25 {
		t.Errorf("expected >= 25 warm amber/crimson film-halation pixels around HDR lantern, got %d", warmHaloPixels)
	}

	// Disabling ink and halation leaves the image nearly identical to raw passthrough.
	cleanImg := renderStack(true, true, false, noInkNoHalCfg)
	if diff := post3dMaxChannelDiff(rawImg, cleanImg); diff > 3 {
		t.Errorf("zero-ink zero-halation AnimePostPass differed from raw passthrough by %d, want <= 3", diff)
	}

	// Orthographic camera update via PostStack3D.SetCamera must validate and render cleanly without false planar rings.
	orthoCam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0.3, Y: 0.4, Z: 4.0}, 5.0, float32(w)/float32(h), -2.0, 30.0)
	orthoCam.LookAt(math3d.Vec3{Z: -1.5}, math3d.Vec3Up())
	if err := stack.SetCamera(orthoCam); err != nil {
		t.Fatalf("SetCamera(orthoCam): %v", err)
	}
	if !stack.Anime().Config().Orthographic {
		t.Error("expected stack.Anime().Config().Orthographic == true after SetCamera(orthoCam)")
	}
	cam = orthoCam
	_ = renderStack(true, false, false, stack.Anime().Config())
}

func TestAnimePostProfilesAndDeviceLoss(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", []nsgotest.Option{nsgotest.Size(64, 48)}},
		{"no_gpu_compute", []nsgotest.Option{nsgotest.Size(64, 48), nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				viewStack *render3d.PostStack3D
				viewGBuf  *render3d.AnimeGBufferTarget
				viewPipe  *post3dScenePipeline
				viewVB    *gpu.Buffer
				frames    int
				applyErr  error
			)
			viewCam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(50), 64.0/48.0, 0.2, 30)
			viewCam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			boxVerts := post3dAppendBox(nil, math3d.Vec3Zero(), math3d.Vec3{X: 0.65, Y: 0.65, Z: 0.65}, [3]float32{1.8, 1.1, 0.45}, 1.0)

			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "anime-post-view",
					Style:       core.Style{Width: core.Pt(64), Height: core.Pt(48)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						if viewStack == nil {
							var err error
							viewGBuf, err = render3d.NewAnimeGBufferTarget(cx, d, render3d.AnimeGBufferTargetOptions{
								Width:       64,
								Height:      48,
								DepthFormat: gpu.FormatDepth32Float,
								Retained:    true,
							})
							if err != nil {
								applyErr = err
								return
							}
							viewStack, err = render3d.NewPostStack3D(cx, d, render3d.PostStack3DOptions{
								Width:        64,
								Height:       48,
								ColorFormat:  gpu.FormatRGBA16Float,
								DepthFormat:  gpu.FormatDepth32Float,
								OutputFormat: d.SurfaceFormat(),
								Retained:     true,
								EnableAnime:  true,
								Anime:        render3d.AnimePostConfigFromCamera(viewCam),
							})
							if err != nil {
								applyErr = err
								return
							}
							viewVB, err = d.CreateBuffer(cx, gpu.BufferDesc{
								Usage:    gpu.UsageVertex,
								Data:     post3dPackFloats(boxVerts),
								Retained: true,
							})
							if err != nil {
								applyErr = err
								return
							}
						}
						viewPipe = newPost3dScenePipeline(t, cx, d, viewStack.ColorFormat(), viewStack.DepthFormat())
					},
					OnFrame: func(frame *gpu.Frame) {
						if viewStack == nil || viewGBuf == nil || viewPipe == nil || viewVB == nil {
							return
						}
						viewPipe.cam.WriteCamera(viewCam)
						gp := viewGBuf.BeginPass(frame)
						gp.End()
						pass := viewStack.BeginScenePass(frame, core.RGB(0x080c14))
						viewPipe.draw(pass, viewVB, uint32(len(boxVerts)/10))
						pass.End()
						viewStack.SetAnimeGBuffer(viewGBuf.ColorTexture(), nil)
						if err := viewStack.ApplyScene(frame.Device(), frame, nil); err != nil {
							applyErr = err
							return
						}
						frame.Submit()
						frames++
					},
				})
			}, tc.opts...)

			app.Advance(32 * time.Millisecond)
			if applyErr != nil {
				t.Fatalf("gpu.View anime post error: %v", applyErr)
			}
			if frames == 0 {
				t.Fatal("gpu.View rendered 0 frames")
			}
			img, err := app.GPUReadPixels("id:anime-post-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			if l := post3dLuma(img, 32, 24); !(l >= 0.45) {
				t.Errorf("center pixel luma = %.3f, want >= 0.45", l)
			}

			app.TriggerGPUDeviceLost("id:anime-post-view", nsgotest.GPULostContextLost, "context lost")
			app.RestoreGPUDevice("id:anime-post-view")
			prev := frames
			app.Advance(32 * time.Millisecond)
			if applyErr != nil {
				t.Fatalf("after device restore: %v", applyErr)
			}
			if frames <= prev {
				t.Fatalf("no frames drawn after device restore (before=%d after=%d)", prev, frames)
			}
			restored, err := app.GPUReadPixels("id:anime-post-view")
			if err != nil {
				t.Fatalf("GPUReadPixels after restore: %v", err)
			}
			if l := post3dLuma(restored, 32, 24); !(l >= 0.45) {
				t.Errorf("center pixel luma after restore = %.3f, want >= 0.45", l)
			}
		})
	}
}

func TestAnimeValidationAndLifecycle(t *testing.T) {
	nan := float32(math.NaN())
	valid := render3d.DefaultAnimePostConfig()

	for _, tc := range []struct {
		name   string
		mutate func(*render3d.AnimePostConfig)
	}{
		{"neg ink", func(c *render3d.AnimePostConfig) { c.InkStrength = -0.1 }},
		{"ink > 2", func(c *render3d.AnimePostConfig) { c.InkStrength = 2.5 }},
		{"neg max ink dist", func(c *render3d.AnimePostConfig) { c.MaxInkDistance = -1 }},
		{"neg crease dist", func(c *render3d.AnimePostConfig) { c.CreaseMaxDistance = -1 }},
		{"halation > 3", func(c *render3d.AnimePostConfig) { c.HalationIntensity = 3.5 }},
		{"starburst > 3", func(c *render3d.AnimePostConfig) { c.StarburstIntensity = -0.1 }},
		{"softness > 1", func(c *render3d.AnimePostConfig) { c.StandSoftness = 1.2 }},
		{"chromatic > 1", func(c *render3d.AnimePostConfig) { c.ChromaticWarmth = -0.2 }},
		{"shadow lift > 2", func(c *render3d.AnimePostConfig) { c.FilmShadowLift = 2.2 }},
		{"vignette > 1", func(c *render3d.AnimePostConfig) { c.Vignette = 1.5 }},
		{"night > 1", func(c *render3d.AnimePostConfig) { c.NightFactor = -0.1 }},
		{"haze nan", func(c *render3d.AnimePostConfig) { c.HazeInkColor.X = nan }},
		{"haze > 2", func(c *render3d.AnimePostConfig) { c.HazeInkColor.Z = 2.5 }},
		{"bad near/far", func(c *render3d.AnimePostConfig) { c.Near = 10; c.Far = 5 }},
		{"perspective near <= 0", func(c *render3d.AnimePostConfig) { c.Near = 0; c.Far = 10; c.Orthographic = false }},
		{"singular proj", func(c *render3d.AnimePostConfig) { c.ProjMatrix = math3d.Mat4{0: 1} }},
		{"nan inv proj", func(c *render3d.AnimePostConfig) { c.InvProjMatrix = math3d.Mat4{0: nan} }},
	} {
		cfg := valid
		tc.mutate(&cfg)
		if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidPostProcess) {
			t.Errorf("AnimePostConfig(%s).Validate() = %v, want ErrInvalidPostProcess", tc.name, err)
		}
	}

	var (
		nilPass *render3d.AnimePostPass
		nilGBuf *render3d.AnimeGBufferTarget
	)
	if nilPass.Valid() || nilPass.Width() != 0 || nilPass.Height() != 0 || nilPass.Close() != nil {
		t.Error("nil AnimePostPass methods returned unexpected values")
	}
	if nilGBuf.Valid() || nilGBuf.Width() != 0 || nilGBuf.Height() != 0 ||
		nilGBuf.RenderTarget() != nil || nilGBuf.ColorTexture() != nil || nilGBuf.DepthTexture() != nil ||
		nilGBuf.BeginPass(nil) != nil || nilGBuf.Close() != nil {
		t.Error("nil AnimeGBufferTarget methods returned unexpected values")
	}

	if _, err := render3d.NewAnimePostPass(nil, nil, render3d.AnimePostPassOptions{Width: 16, Height: 16, Config: valid}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewAnimePostPass(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewAnimeGBufferTarget(nil, nil, render3d.AnimeGBufferTargetOptions{Width: 16, Height: 16}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewAnimeGBufferTarget(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewAnimeStaticGBufferPipeline(nil, nil, 1, 0, render3d.AnimeStaticGBufferPipelineOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewAnimeStaticGBufferPipeline(nil dev) = %v, want ErrDeviceLost", err)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	if _, err := render3d.NewAnimeStaticGBufferPipeline(nil, dev, 1, 0, render3d.AnimeStaticGBufferPipelineOptions{}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("NewAnimeStaticGBufferPipeline(empty layouts) = %v, want ErrInvalidPostProcess", err)
	}

	pass, err := render3d.NewAnimePostPass(nil, dev, render3d.AnimePostPassOptions{
		Width:  16,
		Height: 16,
		Config: valid,
	})
	if err != nil {
		t.Fatalf("NewAnimePostPass: %v", err)
	}
	if err := pass.Resize(dev, 24, 24); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if pass.Width() != 24 || pass.Height() != 24 {
		t.Errorf("size after Resize = %dx%d, want 24x24", pass.Width(), pass.Height())
	}

	// Mismatched texture size is rejected with ErrInvalidPostProcess.
	smallRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = smallRT.Close() }()
	enc := dev.BeginEncoder()
	if err := pass.Apply(dev, enc, smallRT.Color, smallRT.Depth, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("mismatched input size = %v, want ErrInvalidPostProcess", err)
	}

	if err := pass.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := pass.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if pass.Valid() {
		t.Error("closed AnimePostPass still reports Valid()")
	}
	if err := pass.Apply(dev, enc, smallRT.Color, smallRT.Depth, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("Apply after Close = %v, want ErrInvalidPostProcess", err)
	}
}
