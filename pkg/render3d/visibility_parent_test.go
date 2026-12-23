package render3d_test

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// hlodParentRange is the range of an HLOD proxy that fades in over [20, 24].
var hlodParentRange = render3d.VisibilityRange{Begin: 20, BeginMargin: 4, Fade: render3d.VisibilityFadeDependencies}

func TestVisibilityRangeLinkedToHandsOff(t *testing.T) {
	child, ok := render3d.VisibilityRange{Begin: 2, BeginMargin: 1, End: 99, EndMargin: 7, Fade: render3d.VisibilityFadeSelf}.LinkedTo(hlodParentRange)
	if !ok {
		t.Fatal("LinkedTo refused a parent with a positive begin")
	}
	want := render3d.VisibilityRange{Begin: 2, BeginMargin: 1, End: 24, EndMargin: 4, Fade: render3d.VisibilityFadeDependencies}
	if child != want {
		t.Fatalf("LinkedTo = %+v, want %+v", child, want)
	}
	if err := child.Validate(); err != nil {
		t.Fatalf("linked range Validate: %v", err)
	}
	for _, p := range []render3d.VisibilityRange{{Fade: render3d.VisibilityFadeDependencies}, {Begin: float32(math.Inf(1))}, {Begin: 5, BeginMargin: float32(math.NaN())}} {
		if _, ok := (render3d.VisibilityRange{}).LinkedTo(p); ok {
			t.Fatalf("LinkedTo(%+v) ok, want false for a parent drawn at every distance", p)
		}
	}

	// Outside the band exactly one of the two is drawn; inside it both are, with fades summing to 1 that dither complementary pixels.
	for i := 0; i <= 160; i++ {
		d := float32(i) * 0.25
		pv, pf, pinv := hlodParentRange.EvaluateBands(d, d, false)
		cv, cf, cinv := child.EvaluateBands(d, d, false)
		if cinv != (d > 2 && d < 3) {
			t.Fatalf("d=%v: child inverted = %v, want inverted only while it fades in over its own begin band", d, cinv)
		}
		switch {
		case d < 2:
			if pv || cv {
				t.Fatalf("d=%v: parent %v child %v, want neither inside the child's own begin", d, pv, cv)
			}
		case !(d <= 3) && d <= 20 || !(d < 24):
			if pv == cv || (pv && pf != 1) || (cv && cf != 1) {
				t.Fatalf("d=%v: parent (%v, %v) child (%v, %v), want exactly one fully drawn", d, pv, pf, cv, cf)
			}
		case !(d <= 20) && d < 24:
			if !pv || !cv || !pinv || !(math.Abs(float64(pf+cf-1)) <= 1e-6) {
				t.Fatalf("d=%v: parent (%v, %v, inverted %v) child (%v, %v), want both with fades summing to 1 and the parent inverted", d, pv, pf, pinv, cv, cf)
			}
			for y := range 4 {
				for x := range 4 {
					if render3d.VisibilityDitherKeepInverted(pf, true, x, y) == render3d.VisibilityDitherKeep(cf, x, y) {
						t.Fatalf("d=%v pixel (%d,%d): parent keeps %v, child keeps %v, want exactly one", d, x, y, render3d.VisibilityDitherKeepInverted(pf, true, x, y), render3d.VisibilityDitherKeep(cf, x, y))
					}
				}
			}
		}
	}

	// Without a link, dependencies evaluates as self does, inverted only while fading in.
	self := render3d.VisibilityRange{Begin: 10, BeginMargin: 4, End: 50, EndMargin: 8, Fade: render3d.VisibilityFadeSelf}
	deps := self
	deps.Fade = render3d.VisibilityFadeDependencies
	for _, d := range []float32{9, 11, 12, 20, 45, 49, 51} {
		sv, sf := self.Evaluate(d, false)
		dv, df, dinv := deps.EvaluateBands(d, d, false)
		if sv != dv || sf != df {
			t.Fatalf("d=%v: self (%v, %v) dependencies (%v, %v)", d, sv, sf, dv, df)
		}
		if _, _, sinv := self.EvaluateBands(d, d, false); sinv {
			t.Fatalf("d=%v: self range dithers inverted", d)
		}
		if wantInv := d > 10 && d < 14; dinv != wantInv {
			t.Fatalf("d=%v: dependencies inverted = %v, want %v", d, dinv, wantInv)
		}
	}
}

func TestQueueVisibilityOriginsSwitchLinkedChildrenTogether(t *testing.T) {
	box := func(x float32) math3d.AABB {
		return math3d.AABB{Min: math3d.Vec3{X: x - 1, Y: -1, Z: -1}, Max: math3d.Vec3{X: x + 1, Y: 1, Z: 1}}
	}
	parentCenter := math3d.Vec3{}
	child, _ := render3d.VisibilityRange{Fade: render3d.VisibilityFadeDependencies}.LinkedTo(hlodParentRange)
	items := []render3d.DrawItem{
		{ID: 1, WorldBounds: box(0), Visibility: hlodParentRange, VisibilityOrigins: render3d.VisibilityOrigins{Begin: parentCenter, End: parentCenter, Set: true}},
		{ID: 2, WorldBounds: box(-8), Visibility: child, VisibilityOrigins: render3d.VisibilityOrigins{Begin: math3d.Vec3{X: -8}, End: parentCenter, Set: true}},
		{ID: 3, WorldBounds: box(8), Visibility: child, VisibilityOrigins: render3d.VisibilityOrigins{Begin: math3d.Vec3{X: 8}, End: parentCenter, Set: true}},
	}
	var q render3d.Queue
	viewProj := math3d.Ortho(-100, 100, -100, 100, -100, 100)
	// The camera sits at x=8, level with one child, so the children's own distances differ by several units; measured from the parent's centre, every item switches together.
	for _, tc := range []struct {
		z        float32
		visible  []uint64
		inverted uint64
	}{
		{z: 17, visible: []uint64{2, 3}},
		{z: 21, visible: []uint64{1, 2, 3}, inverted: 1},
		{z: 25, visible: []uint64{1}},
	} {
		camPos := math3d.Vec3{X: 8, Z: tc.z}
		// Measured from the parent's centre: sqrt(64 + z^2) is about 18.8, 22.5 and 26.2.
		plan := q.Build(viewProj, camPos, items)
		var got []uint64
		for _, rd := range plan.Opaque {
			got = append(got, rd.ID)
			if rd.InvertDither != (rd.ID == tc.inverted) {
				t.Fatalf("z=%v: item %d InvertDither = %v", tc.z, rd.ID, rd.InvertDither)
			}
		}
		if len(got) != len(tc.visible) {
			t.Fatalf("z=%v: visible %v, want %v", tc.z, got, tc.visible)
		}
		for _, id := range tc.visible {
			if !q.Visible(id) {
				t.Fatalf("z=%v: item %d not visible, plan %v", tc.z, id, got)
			}
		}
	}

	// With the zero VisibilityOrigins each child measures from its own bounds and the far one switches late.
	for i := range items {
		items[i].VisibilityOrigins = render3d.VisibilityOrigins{}
	}
	q.Build(viewProj, math3d.Vec3{X: 8, Z: 23}, items)
	if q.Visible(2) == q.Visible(3) {
		t.Fatalf("own-bounds distances: children visible %v and %v, want them to differ", q.Visible(2), q.Visible(3))
	}
}

// TestQueueDoesNotInstanceInvertedWithPlainFade checks that an HLOD parent fading in and an object it replaces fading out at the same fade, sharing mesh, material and pipeline, land in separate InstanceBatches, since one instanced draw carries a single dither pattern (#4086).
func TestQueueDoesNotInstanceInvertedWithPlainFade(t *testing.T) {
	child, _ := render3d.VisibilityRange{Fade: render3d.VisibilityFadeDependencies}.LinkedTo(hlodParentRange)
	origins := render3d.VisibilityOrigins{Set: true}
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	items := []render3d.DrawItem{
		{ID: 1, MeshID: 1, MaterialID: 1, WorldBounds: bounds, Visibility: hlodParentRange, VisibilityOrigins: origins},
		{ID: 2, MeshID: 1, MaterialID: 1, WorldBounds: bounds, Visibility: child, VisibilityOrigins: origins},
	}
	var q render3d.Queue
	// At distance 22 from the shared origin both fade at 0.5, the parent in the inverted pattern.
	plan := q.Build(math3d.Ortho(-100, 100, -100, 100, -100, 100), math3d.Vec3{Z: 22}, items)
	if len(plan.Opaque) != 2 || plan.Opaque[0].Fade != plan.Opaque[1].Fade || plan.Opaque[0].InvertDither == plan.Opaque[1].InvertDither {
		t.Fatalf("opaque draws %+v, want two at one fade with opposite patterns", plan.Opaque)
	}
	if len(plan.Batches) != 2 {
		t.Fatalf("%d instance batches, want 2: the inverted and plain patterns cannot share one draw", len(plan.Batches))
	}
}

// TestQueueHLODFadeInWithLODCrossFade checks how an HLOD parent fading in combines with LOD cross-fading: its only draw inverts the dither without being an LOD secondary, which scenemodel gives separate per-draw state and skips for lightmapped meshes, and while its LODs cross-fade their own complementary patterns take the place of the inverted fade (#4086).
func TestQueueHLODFadeInWithLODCrossFade(t *testing.T) {
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	item := render3d.DrawItem{ID: 1, MeshID: 1, WorldBounds: bounds, Visibility: hlodParentRange, VisibilityOrigins: render3d.VisibilityOrigins{Set: true}}
	viewProj := math3d.Ortho(-100, 100, -100, 100, -100, 100)
	q := render3d.Queue{LODCrossFade: 0.2}

	// Distance 22 is the middle of the parent's begin band.
	plan := q.Build(viewProj, math3d.Vec3{Z: 22}, []render3d.DrawItem{item})
	if len(plan.Opaque) != 1 || !plan.Opaque[0].InvertDither || plan.Opaque[0].LODSecondary || !(math.Abs(float64(plan.Opaque[0].Fade-0.5)) <= 1e-6) {
		t.Fatalf("fading-in parent draws %+v, want one inverted primary draw at fade 0.5", plan.Opaque)
	}

	// With LODs switching at 22 (band [17.6, 22] at LODCrossFade 0.2), distance 21 cross-fades them: the primary keeps the plain pattern and the secondary the inverted one.
	item.LODs = []render3d.LODLevel{{MeshID: 1, MaxDistance: 22}, {MeshID: 2}}
	plan = q.Build(viewProj, math3d.Vec3{Z: 21}, []render3d.DrawItem{item})
	if len(plan.Opaque) != 2 {
		t.Fatalf("cross-fading parent draws %+v, want two", plan.Opaque)
	}
	for _, rd := range plan.Opaque {
		secondary := rd.LODIndex == 1
		if rd.InvertDither != secondary || rd.LODSecondary != secondary {
			t.Fatalf("cross-fading parent draw %+v: want InvertDither and LODSecondary only on the secondary LOD", rd)
		}
	}
}

// renderFadedQuads draws a quad per uniform over the same pixels with LitPBRWGSL into a 32x32 frame cleared to blue and returns the frame.
func renderFadedQuads(t *testing.T, uniforms ...render3d.PBRDrawUniform) *image.RGBA {
	t.Helper()
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	camBuf.WriteCamera(cam)
	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{{X: -3, Y: -3}, {X: 3, Y: -3}, {X: 3, Y: 3}, {X: -3, Y: 3}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })
	var draws []*render3d.PBRDrawBuffer
	for _, u := range uniforms {
		var shared *gpu.BindGroupLayout
		if len(draws) > 0 {
			shared = draws[0].Layout()
		}
		db, err := render3d.NewPBRDrawBuffer(nil, dev, shared, u, false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		draws = append(draws, db)
	}
	mod, err := gpu.CompileWGSL(render3d.LitPBRWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "hlod_dither_test",
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), lightBuf.Layout(), draws[0].Layout()},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x0000ff)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
	for _, db := range draws {
		pass.SetBindGroup(render3d.PBRDrawGroup, db.BindGroup())
		quad.Draw(pass)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return sr.Image()
}

func emissiveDraw(rgb math3d.Vec3, fade float32, inverted bool) render3d.PBRDrawUniform {
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{Emissive: rgb, Roughness: 1})
	u.Fade, u.InvertDither = fade, inverted
	return u
}

func TestGPUInvertedDitherFillsTheDroppedPixels(t *testing.T) {
	red, green := math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}
	for _, f := range []float32{0.25, 0.5, 0.8} {
		// The object fading out (normal pattern) draws first; the one fading in (inverted) fills what it dropped.
		img := renderFadedQuads(t, emissiveDraw(red, 1-f, false), emissiveDraw(green, f, true))
		for y := range 32 {
			for x := range 32 {
				c := img.RGBAAt(x, y)
				isRed, isGreen := c.R > 200 && c.G < 50, c.G > 200 && c.R < 50
				if isRed == isGreen {
					t.Fatalf("fade %v pixel (%d,%d) = %v, want exactly one of the two objects", f, x, y, c)
				}
				if isRed != render3d.VisibilityDitherKeep(1-f, x, y) || isGreen != render3d.VisibilityDitherKeepInverted(f, true, x, y) {
					t.Fatalf("fade %v pixel (%d,%d) red %v green %v, want VisibilityDitherKeep / VisibilityDitherKeepInverted", f, x, y, isRed, isGreen)
				}
			}
		}
	}
	// Without the inverted bit both draw the same pattern and the middle of the band shows the background through holes.
	img := renderFadedQuads(t, emissiveDraw(red, 0.5, false), emissiveDraw(green, 0.5, false))
	holes := 0
	for y := range 32 {
		for x := range 32 {
			if c := img.RGBAAt(x, y); c.B > 200 && c.R < 50 && c.G < 50 {
				holes++
			}
		}
	}
	if holes != 32*32/2 {
		t.Fatalf("same-pattern hand-off holes = %d, want %d", holes, 32*32/2)
	}
}

// fadeTestWGSL is a custom WGSL material that colors a full-screen quad red and applies its draw's visibility fade with visibility_dither_discard, which it does not declare.
const fadeTestWGSL = `struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> VOut {
	var out: VOut;
	out.clip = pbr_draw.model * vec4<f32>(pos, 1.0);
	return out;
}

@fragment
fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	if (visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	return vec4<f32>(1.0, 0.0, 0.0, 1.0);
}
`

// fadeTestKage is a Kage surface shader coloring its mesh red.
const fadeTestKage = `package main

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	return vec4(1.0, 0.0, 0.0, 1.0)
}
`

func TestCustomMaterialsApplyVisibilityFade(t *testing.T) {
	for _, tc := range []struct {
		name     string
		lang     render3d.ShaderLanguage
		src      string
		inverted bool
	}{
		{"wgsl", render3d.ShaderWGSL, fadeTestWGSL, false},
		{"wgsl inverted", render3d.ShaderWGSL, fadeTestWGSL, true},
		{"kage", render3d.ShaderKage, fadeTestKage, false},
		{"kage inverted", render3d.ShaderKage, fadeTestKage, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const size = 16
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{})
			u.Fade, u.InvertDither = 0.75, tc.inverted
			draw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, u, false)
			if err != nil {
				t.Fatalf("NewPBRDrawBuffer: %v", err)
			}
			t.Cleanup(func() { _ = draw.Close() })
			desc := render3d.CustomShaderDesc{Label: "fade-" + tc.name, Language: tc.lang, Source: tc.src, DrawLayout: draw.Layout()}
			mat, err := render3d.NewCustomMaterial(nil, dev, desc)
			if err != nil {
				t.Fatalf("NewCustomMaterial: %v", err)
			}
			t.Cleanup(func() { _ = mat.Close() })
			quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
				Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0.5}, {X: 1, Y: -1, Z: 0.5}, {X: 1, Y: 1, Z: 0.5}, {X: -1, Y: 1, Z: 0.5}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
				UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
				Indices:   []uint32{0, 1, 2, 0, 2, 3},
			}, render3d.MeshUpload{Label: "screen"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			t.Cleanup(func() { _ = quad.Close() })
			if err := mat.Sync(dev); err != nil {
				t.Fatalf("Sync: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			})
			mat.Bind(pass)
			pass.SetBindGroup(render3d.PBRDrawGroup, draw.BindGroup())
			quad.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			kept := 0
			for y := range size {
				for x := range size {
					want := render3d.VisibilityDitherKeep(0.75, x, y)
					if tc.inverted {
						want = render3d.VisibilityDitherKeepInverted(0.75, true, x, y)
					}
					got := img.RGBAAt(x, y).R > 200
					if got != want {
						t.Fatalf("pixel (%d,%d) drawn %v, want %v", x, y, got, want)
					}
					if got {
						kept++
					}
				}
			}
			if kept != size*size*3/4 {
				t.Fatalf("kept %d pixels, want %d", kept, size*size*3/4)
			}
		})
	}
}

func TestCustomWGSLKeepsItsOwnDitherThreshold(t *testing.T) {
	// A shader that copies visibility_dither_threshold, as shaders did before the engine supplied it, compiles unchanged.
	own := strings.Replace(fadeTestWGSL, "if (visibility_dither_discard(pbr_draw.visibility.y & 65535u, pbr_draw.visibility.y, in.clip.xy)) {", "if (1.0 - f32(pbr_draw.visibility.y & 65535u) / 65535.0 <= visibility_dither_threshold(in.clip.xy)) {", 1) + `
fn visibility_dither_threshold(frag_xy: vec2<f32>) -> f32 {
	return 0.5;
}
`
	var layout gpu.BindGroupLayout
	for name, src := range map[string]string{"own threshold": own, "engine helper": fadeTestWGSL} {
		desc := render3d.CustomShaderDesc{Label: name, Language: render3d.ShaderWGSL, Source: src, DrawLayout: &layout}
		if err := render3d.CompileCheckDesc(desc); err != nil {
			t.Fatalf("%s: CompileCheckDesc: %v", name, err)
		}
		wgsl, err := render3d.CustomShaderWGSL(desc)
		if err != nil {
			t.Fatalf("%s: CustomShaderWGSL: %v", name, err)
		}
		if n := strings.Count(wgsl, "fn visibility_dither_threshold("); n != 1 {
			t.Fatalf("%s: %d declarations of visibility_dither_threshold, want 1", name, n)
		}
	}
	// A WGSL error after the prepended helpers still reports the shader's own line.
	bad := strings.Replace(fadeTestWGSL, "return vec4<f32>(1.0, 0.0, 0.0, 1.0);", "return vec4<f32>(1.0, 0.0, 0.0, undefined_name);", 1)
	err := render3d.CompileCheckDesc(render3d.CustomShaderDesc{Label: "bad", Language: render3d.ShaderWGSL, Source: bad, DrawLayout: &layout})
	var ce *render3d.CustomMaterialError
	if !errors.As(err, &ce) || ce.Line != strings.Count(bad[:strings.Index(bad, "undefined_name")], "\n")+1 {
		t.Fatalf("error = %v, want one on the shader's own line", err)
	}
}
