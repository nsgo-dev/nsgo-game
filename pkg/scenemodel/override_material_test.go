package scenemodel_test

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const overrideSolidWGSL = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	clearcoat: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0));
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return material.tint;
}
`

func assertRGBANear(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, tol uint8) {
	t.Helper()
	got := img.RGBAAt(x, y)
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol || diff(got.A, want.A) > tol {
		t.Fatalf("pixel (%d, %d) = %v, want %v (tol %d)", x, y, got, want, tol)
	}
}

func TestRendererOverrideMaterialAndRestore(t *testing.T) {
	before := render3d.ResourceSummary()

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "OverrideMaterial",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Left box: opaque red, unlit so normal shading outputs pure red.
				{ID: "left", X: -1.5, PosZ: -5, Mesh: sceneformat.MeshBox},
				// Right box: mirrored negative scale to verify CullNone override renders mirrored meshes too.
				{ID: "right", X: 1.5, PosZ: -5, ScaleX: sceneformat.Float32(-1), Mesh: sceneformat.MeshBox},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			d.Parts[pi].Material.Unlit = true
			if d.Object == "left" {
				d.Parts[pi].Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
			} else {
				d.Parts[pi].Material.BaseColor = math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}
			}
		}
	}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		sw.Close()
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(64, 64)

	overrideMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "override.solid",
		Language:     render3d.ShaderWGSL,
		Source:       overrideSolidWGSL,
		CameraLayout: r.CameraLayout(),
		DrawLayout:   r.DrawLayout(),
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xff00ff)},
		},
		Cull:        gpu.CullNone,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		_ = r.Close()
		sw.Close()
		t.Fatalf("NewCustomMaterial: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 1, 0.1, 50)
	passDesc := gpu.RenderPassDesc{
		Label: "override.test",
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
	}

	renderOnce := func() *image.RGBA {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, passDesc)
		dev.Submit(enc.Finish())
		sw.WaitIdle()
		if err := sw.LastError(); err != nil {
			t.Fatalf("softgpu error: %v", err)
		}
		return sw.Image()
	}

	// 1. Activate override material -> both left and mirrored right boxes render solid magenta.
	r.SetOverrideMaterial(overrideMat)
	if r.OverrideMaterial() != overrideMat {
		t.Fatalf("OverrideMaterial() = %p, want %p", r.OverrideMaterial(), overrideMat)
	}
	img := renderOnce()
	assertRGBANear(t, img, 16, 32, color.RGBA{255, 0, 255, 255}, 4)
	assertRGBANear(t, img, 48, 32, color.RGBA{255, 0, 255, 255}, 4)
	if stats := r.OpaqueBatchStats(); stats.InstancedDraws != 0 || stats.UnbatchedDraws != 2 {
		t.Fatalf("override OpaqueBatchStats = %+v, want InstancedDraws=0 UnbatchedDraws=2", stats)
	}

	// 2. Mutating override material uniform auto-syncs during PrepareScene -> renders cyan.
	if err := overrideMat.SetColor("tint", core.RGB(0x00ffff)); err != nil {
		t.Fatalf("SetColor: %v", err)
	}
	img = renderOnce()
	assertRGBANear(t, img, 16, 32, color.RGBA{0, 255, 255, 255}, 4)
	assertRGBANear(t, img, 48, 32, color.RGBA{0, 255, 255, 255}, 4)

	// 3. Clearing override material back to nil restores normal shading (left=red, right=green).
	r.SetOverrideMaterial(nil)
	if r.OverrideMaterial() != nil {
		t.Fatalf("OverrideMaterial() after nil = %p, want nil", r.OverrideMaterial())
	}
	img = renderOnce()
	// Normal shading applies tone mapping / sRGB encode so verify dominant channels.
	pLeft := img.RGBAAt(16, 32)
	pRight := img.RGBAAt(48, 32)
	if pLeft.R < 180 || pLeft.G > 40 || pLeft.B > 40 {
		t.Fatalf("restored left pixel = %v, want red", pLeft)
	}
	if pRight.G < 180 || pRight.R > 40 || pRight.B > 40 {
		t.Fatalf("restored right pixel = %v, want green", pRight)
	}

	_ = r.Close()
	_ = overrideMat.Close()
	sw.Close()

	after := render3d.ResourceSummary()
	if after.BufferCount != before.BufferCount || after.TextureCount != before.TextureCount || after.PipelineCount != before.PipelineCount {
		t.Fatalf("GPU resource leak: before=%+v after=%+v", before, after)
	}
}

func TestRendererNodeRenderOrderAndSortHooks(t *testing.T) {
	// Two overlapping alpha-blended quads + four identical opaque boxes split across two RenderOrder tiers.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "RenderOrder",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Four identical boxes: b0, b1 in tier 0; b2, b3 in tier 5.
				{ID: "b0", X: -3, Y: 2, PosZ: -6, Mesh: sceneformat.MeshBox},
				{ID: "b1", X: -1, Y: 2, PosZ: -6, Mesh: sceneformat.MeshBox},
				{ID: "b2", X: 1, Y: 2, PosZ: -6, Mesh: sceneformat.MeshBox},
				{ID: "b3", X: 3, Y: 2, PosZ: -6, Mesh: sceneformat.MeshBox},
				// Two overlapping no-depth-test unlit quads at center: near (z=-3, red) and far (z=-5, blue).
				{ID: "quadNear", PosZ: -3, ScaleX: sceneformat.Float32(3), ScaleY: sceneformat.Float32(3), Mesh: sceneformat.MeshBox},
				{ID: "quadFar", PosZ: -5, ScaleX: sceneformat.Float32(3), ScaleY: sceneformat.Float32(3), Mesh: sceneformat.MeshBox},
			},
		}},
	}
	root := scene3d.NewScene().Root()
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			p := &d.Parts[pi]
			switch d.Object {
			case "quadNear":
				p.Material.Unlit = true
				p.Material.NoDepthTest = true
				p.Material.AlphaMode = render3d.AlphaBlend
				p.Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
			case "quadFar":
				p.Material.Unlit = true
				p.Material.NoDepthTest = true
				p.Material.AlphaMode = render3d.AlphaBlend
				p.Material.BaseColor = math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}
			}
		}
	}

	// Group b2 and b3 under a parent node with RenderOrder=5 to verify ancestor propagation too.
	group := scene3d.NewNode("tier5")
	group.RenderOrder = 5
	if err := root.AddChild(group); err != nil {
		t.Fatalf("AddChild: %v", err)
	}
	if err := group.AddChild(built.Objects["b2"]); err != nil {
		t.Fatalf("reparent b2: %v", err)
	}
	if err := group.AddChild(built.Objects["b3"]); err != nil {
		t.Fatalf("reparent b3: %v", err)
	}

	// Make quadFar draw AFTER quadNear by setting RenderOrder: quadFar=10 > quadNear=1.
	built.Objects["quadNear"].RenderOrder = 1
	built.Objects["quadFar"].RenderOrder = 10

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 1, 0.1, 50)
	passDesc := gpu.RenderPassDesc{
		Label: "order.test",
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
	}

	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	plan := r.Plan()
	if len(plan.Opaque) != 4 {
		t.Fatalf("Opaque len = %d, want 4", len(plan.Opaque))
	}
	if plan.Opaque[0].RenderOrder != 0 || plan.Opaque[1].RenderOrder != 0 ||
		plan.Opaque[2].RenderOrder != 5 || plan.Opaque[3].RenderOrder != 5 {
		t.Fatalf("Opaque RenderOrders = [%d,%d,%d,%d], want [0,0,5,5]",
			plan.Opaque[0].RenderOrder, plan.Opaque[1].RenderOrder, plan.Opaque[2].RenderOrder, plan.Opaque[3].RenderOrder)
	}
	if len(plan.Batches) != 2 {
		t.Fatalf("Plan.Batches len = %d, want 2 (split across RenderOrder 0 and 5)", len(plan.Batches))
	}

	enc := dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}

	// Automatic batch instancing must also keep the two RenderOrder tiers separate (2 instanced draws of 2 each).
	if bs := r.OpaqueBatchStats(); bs.InstancedDraws != 2 || bs.InstancedInstances != 4 {
		t.Fatalf("OpaqueBatchStats = %+v, want InstancedDraws=2 InstancedInstances=4", bs)
	}

	// Center pixel must be blue (quadFar with RenderOrder=10 drew AFTER quadNear with RenderOrder=1).
	pCenter := sw.Image().RGBAAt(32, 32)
	if pCenter.B < 180 || pCenter.R > 40 {
		t.Fatalf("center pixel (quadFar RenderOrder 10 > quadNear 1) = %v, want blue", pCenter)
	}

	// Custom TransparentSort hook reverses RenderOrder (descending) -> quadNear (red) now draws last and wins.
	r.SetTransparentSort(func(a, b render3d.ResolvedDraw) int {
		return cmp.Compare(b.RenderOrder, a.RenderOrder)
	})
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene custom sort: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}

	pCenter = sw.Image().RGBAAt(32, 32)
	if pCenter.R < 180 || pCenter.B > 40 {
		t.Fatalf("center pixel with descending TransparentSort = %v, want red", pCenter)
	}
	r.SetTransparentSort(nil)
}

func TestRendererRecordSceneSubViewportAndDecoupledScissor(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "SplitAndScissor",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Large box filling the camera view at z=-3.
				{ID: "wall", PosZ: -3, ScaleX: sceneformat.Float32(10), ScaleY: sceneformat.Float32(10), Mesh: sceneformat.MeshBox},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Drawables[0].Parts[0].Material.Unlit = true
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 1, 0.1, 50)

	// 1. Split-screen: left half red (clears full target to black), right half green (LoadLoad preserves left).
	r.SetViewportRect(0, 0, 32, 64)
	if x, y, w, h, ok := r.ViewportRect(); !ok || x != 0 || y != 0 || w != 32 || h != 64 {
		t.Fatalf("ViewportRect = (%v,%v,%v,%v,%v), want (0,0,32,64,true)", x, y, w, h, ok)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene left: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "split.left",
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
	dev.Submit(enc.Finish())

	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}
	r.SetViewportRect(32, 0, 32, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene right: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "split.right",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}

	img := sw.Image()
	if p := img.RGBAAt(16, 32); p.R < 180 || p.G > 40 {
		t.Fatalf("left half = %v, want red", p)
	}
	if p := img.RGBAAt(48, 32); p.G < 180 || p.R > 40 {
		t.Fatalf("right half = %v, want green", p)
	}

	// 2. Picture-in-picture decoupled scissor: full viewport + central scissor [16..48, 16..48] draws blue only inside scissor.
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}
	r.ClearViewportRect()
	r.SetScissorRect(16, 16, 32, 32)
	if x, y, w, h, ok := r.ScissorRect(); !ok || x != 16 || y != 16 || w != 32 || h != 32 {
		t.Fatalf("ScissorRect = (%v,%v,%v,%v,%v), want (16,16,32,32,true)", x, y, w, h, ok)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene pip: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "pip.scissor",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}

	img = sw.Image()
	if p := img.RGBAAt(32, 32); p.B < 180 || p.R > 40 || p.G > 40 {
		t.Fatalf("center inside scissor = %v, want blue", p)
	}
	if p := img.RGBAAt(8, 32); p.R < 180 || p.B > 40 {
		t.Fatalf("left outside scissor = %v, want preserved red", p)
	}
	if p := img.RGBAAt(56, 32); p.G < 180 || p.B > 40 {
		t.Fatalf("right outside scissor = %v, want preserved green", p)
	}

	// 3. Out-of-bounds / empty scissor skips draws safely without modifying pixels or causing GPU error.
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1}
	r.SetScissorRect(100, 100, 16, 16)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene oob scissor: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "oob.scissor",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}
	if p := sw.Image().RGBAAt(32, 32); p.B < 180 || p.R > 40 {
		t.Fatalf("oob scissor overwrote center pixel: %v, want preserved blue", p)
	}

	r.ClearScissorRect()
	if _, _, _, _, ok := r.ScissorRect(); ok {
		t.Fatal("ScissorRect still active after ClearScissorRect")
	}

	// 4. Overflow-safe clamping on huge SetViewportRect / SetScissorRect sizes.
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 1, W: 1}
	r.SetViewportRect(16, 0, 1e20, 64)
	r.SetScissorRect(16, 0, math.MaxInt32, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene overflow clamp: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "overflow.clamp",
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
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error after overflow clamp: %v", err)
	}
	img = sw.Image()
	if p := img.RGBAAt(8, 32); p.R > 20 || p.G > 20 || p.B > 20 {
		t.Fatalf("left of clamped rect = %v, want black", p)
	}
	if p := img.RGBAAt(40, 32); p.R < 180 || p.B < 180 || p.G > 40 {
		t.Fatalf("inside clamped rect = %v, want magenta", p)
	}
	r.ClearViewportRect()
	r.ClearScissorRect()
}

func TestBuiltAppendDrawItemsPropagatesRenderOrder(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "AppendOrder",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "leaf", PosZ: -4, Mesh: sceneformat.MeshBox},
				{ID: "child", PosZ: -5, Mesh: sceneformat.MeshBox},
			},
		}},
	}
	root := scene3d.NewScene().Root()
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Objects["leaf"].RenderOrder = 7
	parent := scene3d.NewNode("parent")
	parent.RenderOrder = -3
	if err := root.AddChild(parent); err != nil {
		t.Fatalf("AddChild: %v", err)
	}
	if err := parent.AddChild(built.Objects["child"]); err != nil {
		t.Fatalf("reparent child: %v", err)
	}

	items := built.AppendDrawItems(nil)
	if len(items) != 2 {
		t.Fatalf("AppendDrawItems len = %d, want 2", len(items))
	}
	byObj := make(map[string]int, len(items))
	for _, it := range items {
		d, _, ok := built.Part(it.ID)
		if !ok {
			t.Fatalf("built.Part(%d) failed", it.ID)
		}
		byObj[d.Object] = it.RenderOrder
	}
	if byObj["leaf"] != 7 || byObj["child"] != -3 {
		t.Fatalf("AppendDrawItems RenderOrders = %v, want leaf:7 child:-3", byObj)
	}
}

func TestRendererBloomSubViewportNoDoubleApply(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "BloomSubViewport",
		Environment: &sceneformat.EnvironmentDoc{
			Glow: &sceneformat.GlowDoc{
				Intensity: sceneformat.Float32(0.5),
				Threshold: sceneformat.Float32(0.5),
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Centered box covering ~half of the viewport width so double-squishing would shift it off center.
				{ID: "box", PosZ: -4, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), Mesh: sceneformat.MeshBox},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Drawables[0].Parts[0].Material.Unlit = true
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
	built.Drawables[0].Parts[0].Material.Emissive = math3d.Vec3{X: 2, Y: 0, Z: 0}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 0.5, 0.1, 50)
	// Render into the right half [32..64, 0..64]. If bloom double-applied the sub-viewport,
	// the box would land near x=56 instead of centered at x=48 (and x=40 would stay dark!).
	r.SetViewportRect(32, 0, 32, 64)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "bloom.right",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x0000ff),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}
	img := sw.Image()
	// Left half stays clear blue.
	if p := img.RGBAAt(16, 32); p.B < 200 || p.R > 30 {
		t.Fatalf("left half = %v, want clear blue", p)
	}
	// Right half center (x=48) AND left-of-center (x=42) must both be bright red (not double-shifted to x>=48).
	if p := img.RGBAAt(48, 32); p.R < 180 {
		t.Fatalf("right half center (48,32) = %v, want bright red", p)
	}
	if p := img.RGBAAt(42, 32); p.R < 150 {
		t.Fatalf("right half left-of-center (42,32) = %v, want bright red (would fail if bloom double-applied viewport)", p)
	}

	// Empty scissor with LoadLoad must skip bloom/HDR passes and preserve existing pixels.
	r.SetScissorRect(100, 100, 16, 16)
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "bloom.empty.load",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if p := sw.Image().RGBAAt(48, 32); p.R < 180 {
		t.Fatalf("empty scissor LoadLoad altered (48,32) = %v, want preserved red", p)
	}

	// Empty scissor with LoadClear must still clear the target to green.
	enc = dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "bloom.empty.clear",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x00ff00),
		}},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	assertRGBANear(t, sw.Image(), 48, 32, color.RGBA{0, 255, 0, 255}, 4)
}

func TestRendererFogVolumeSubViewportAndScissor(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "FogVolScissor",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "wall", PosZ: -6, ScaleX: sceneformat.Float32(12), ScaleY: sceneformat.Float32(12), Mesh: sceneformat.MeshBox},
				{
					ID:     "mist",
					PosZ:   -3,
					ScaleX: sceneformat.Float32(6),
					ScaleY: sceneformat.Float32(6),
					ScaleZ: sceneformat.Float32(2),
					FogVolume: &sceneformat.FogVolumeDoc{
						Density:  sceneformat.Float32(1.0),
						Color:    "#ffffff",
						Emission: "#ffffff",
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Drawables[0].Parts[0].Material.Unlit = true
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "fog-scissor-rt",
		Width:       64,
		Height:      64,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer rt.Close()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 1, 0.1, 50)
	r.SetScissorRect(16, 16, 32, 32)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, rt.PassDesc("fog.scissor", core.RGB(0x0000ff), 1))
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}

	pix, err := rt.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels: %v", err)
	}
	// Inside scissor: red wall + self-luminous white fog volume (R, G, B all elevated).
	inP := pix.NRGBAAt(32, 32)
	if inP.R < 100 || inP.G < 80 || inP.B < 80 {
		t.Fatalf("inside scissor (32,32) = %v, want red wall + luminous white fog", inP)
	}
	// Outside scissor: untouched clear blue (no fog or wall bleed).
	outP := pix.NRGBAAt(4, 4)
	if outP.B < 240 || outP.R > 10 || outP.G > 10 {
		t.Fatalf("outside scissor (4,4) = %v, want untouched clear blue", outP)
	}
}

func TestRendererOverrideMaterialColoredSkinnedLODAndFallbacks(t *testing.T) {
	// Construct a Built containing:
	// 1) A vertex-colored skinned quad whose joint translates it from X=-3 (bind) to X=+1.5 (posed).
	// 2) A vertex-colored rigid part with LOD 0 (small 0.1 quad) and LOD 1 (large 4x4 quad at MaxDistance/MinScreenRatio).
	// 3) A transmissive part + lit directional light to verify DrawTransmissive & CaptureFrame & fallback paths.
	quadMesh := func(cx, half float32) render3d.Mesh {
		n := math3d.Vec3{Z: 1}
		return render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: cx - half, Y: -half, Z: 0},
				{X: cx + half, Y: -half, Z: 0},
				{X: cx + half, Y: half, Z: 0},
				{X: cx - half, Y: half, Z: 0},
			},
			Normals: []math3d.Vec3{n, n, n, n},
			UVs: []math3d.Vec2{
				{X: 0, Y: 1},
				{X: 1, Y: 1},
				{X: 1, Y: 0},
				{X: 0, Y: 0},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
	}
	white4 := []math3d.Vec4{
		{X: 1, Y: 1, Z: 1, W: 1},
		{X: 1, Y: 1, Z: 1, W: 1},
		{X: 1, Y: 1, Z: 1, W: 1},
		{X: 1, Y: 1, Z: 1, W: 1},
	}

	root := scene3d.NewScene().Root()
	skinNode := scene3d.NewNode("skinnedObj")
	skinNode.SetPosition(math3d.Vec3{Z: -5})
	joint := scene3d.NewNode("joint0")
	// Pose joint +4.5 along X so bind-pose quad at X=-3 moves to X=+1.5!
	joint.SetPosition(math3d.Vec3{X: 4.5})
	_ = root.AddChild(skinNode)
	_ = skinNode.AddChild(joint)

	lodNode := scene3d.NewNode("lodObj")
	lodNode.SetPosition(math3d.Vec3{X: -1.5, Z: -5})
	_ = root.AddChild(lodNode)

	transNode := scene3d.NewNode("transObj")
	transNode.SetPosition(math3d.Vec3{Y: 2.0, Z: -5})
	_ = root.AddChild(transNode)

	skinMesh := quadMesh(-3.0, 0.9)
	lod0Mesh := quadMesh(0, 0.05) // tiny at LOD 0
	lod1Mesh := quadMesh(0, 0.9)  // clearly visible at LOD 1
	transMesh := quadMesh(0, 0.6)

	skin := &scenemodel.Skin{
		Name:        "rig",
		Joints:      []*scene3d.Node{joint},
		InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
	}
	partSkin := &scenemodel.PartSkin{
		Joints: [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}},
		Weights: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 0},
			{X: 1, Y: 0, Z: 0, W: 0},
			{X: 1, Y: 0, Z: 0, W: 0},
			{X: 1, Y: 0, Z: 0, W: 0},
		},
	}
	built := &scenemodel.Built{
		Environment: scenemodel.Environment{
			ToneMap: render3d.ToneMapOptions{Exposure: 1},
		},
		Objects: map[string]*scene3d.Node{
			"skinnedObj": skinNode,
			"lodObj":     lodNode,
			"transObj":   transNode,
		},
		Skins:  []*scenemodel.Skin{skin},
		Meshes: 4,
		Drawables: []*scenemodel.Drawable{
			{
				Node:   skinNode,
				Object: "skinnedObj",
				Skin:   skin,
				Parts: []scenemodel.Part{{
					Mesh:         skinMesh,
					VertexColors: white4,
					MeshID:       0,
					MaterialID:   0,
					Material:     scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}, Unlit: true},
					Skin:         partSkin,
				}},
			},
			{
				Node:   lodNode,
				Object: "lodObj",
				Parts: []scenemodel.Part{{
					Mesh:         lod0Mesh,
					VertexColors: white4,
					MeshID:       1,
					MaterialID:   0,
					Material:     scenemodel.Material{BaseColor: math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}, Unlit: true},
					LODs: []scenemodel.PartLOD{
						{Mesh: lod0Mesh, VertexColors: white4, MeshID: 1, MaxDistance: 1.0, Triangles: 2, Vertices: 4},
						{Mesh: lod1Mesh, VertexColors: white4, MeshID: 2, MaxDistance: 100.0, Triangles: 2, Vertices: 4},
					},
				}},
			},
			{
				Node:   transNode,
				Object: "transObj",
				Parts: []scenemodel.Part{{
					Mesh:       transMesh,
					MeshID:     3,
					MaterialID: 1,
					Material:   scenemodel.Material{BaseColor: math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}, Transmission: 0.9, IOR: 1.5},
				}},
			},
		},
	}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)

	overrideMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "override.colored.skinned.lod",
		Language:     render3d.ShaderWGSL,
		Source:       overrideSolidWGSL,
		CameraLayout: r.CameraLayout(),
		DrawLayout:   r.DrawLayout(),
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xff00ff)},
		},
		Cull:        gpu.CullNone,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	defer overrideMat.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 1, 0.1, 50)
	passDesc := gpu.RenderPassDesc{
		Label: "override.regressions",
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
	}

	// 1. Vertex-colored skinned mesh (posed at X=+1.5) + LOD 1 (at X=-1.5) + transmissive mesh (at Y=+2.0)
	// all render solid magenta under overrideMat, and OpaqueBatchStats excludes transmissive draws (counts only the 2 opaque parts).
	r.SetOverrideMaterial(overrideMat)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	// Also test updating override uniform AFTER PrepareScene (RecordScene must flush dirty uniforms).
	if err := overrideMat.SetColor("tint", core.RGB(0xff0080)); err != nil {
		t.Fatalf("SetColor post-prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}
	img := sw.Image()
	// Posed skinned quad at X=+1.5 -> screen x ≈ 48, y = 32.
	assertRGBANear(t, img, 48, 32, color.RGBA{255, 0, 128, 255}, 4)
	// LOD 1 quad at X=-1.5 (large 0.9 half-size) -> screen x ≈ 16, y = 32 (would be black if LOD 0 tiny 0.05 mesh were uploaded!).
	assertRGBANear(t, img, 16, 32, color.RGBA{255, 0, 128, 255}, 4)
	// Transmissive quad at Y=+2.0 -> screen x = 32, y ≈ 10 (drawn via DrawTransmissive override path!).
	assertRGBANear(t, img, 32, 10, color.RGBA{255, 0, 128, 255}, 4)
	// OpaqueBatchStats counts only opaque override draws (2), not the transmissive draw!
	if bs := r.OpaqueBatchStats(); bs.UnbatchedDraws != 2 || bs.DrawCalls != 2 {
		t.Fatalf("OpaqueBatchStats = %+v, want UnbatchedDraws=2 DrawCalls=2 (excluding transmissive)", bs)
	}

	// 2. CaptureFrame honors both SetOverrideMaterial and SetScissorRect.
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "capture-rt",
		Width:       64,
		Height:      64,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer rt.Close()
	r.SetScissorRect(32, 0, 32, 64)
	if _, err := r.CaptureFrame(rt.PassDesc("cap", core.RGB(0x000000), 1), 64, 64, render3d.FrameCaptureOptions{}); err != nil {
		t.Fatalf("CaptureFrame: %v", err)
	}
	pix, err := rt.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels capture: %v", err)
	}
	// Right half (x=48) inside scissor has override pink; left half (x=16) clipped to black!
	if p := pix.NRGBAAt(48, 32); p.R < 240 || p.G > 10 || p.B < 120 {
		t.Fatalf("CaptureFrame right (48,32) = %v, want override pink", p)
	}
	if p := pix.NRGBAAt(16, 32); p.R > 10 || p.G > 10 || p.B > 10 {
		t.Fatalf("CaptureFrame left (16,32) = %v, want scissor-clipped black", p)
	}
	r.ClearScissorRect()

	// 3. Closed override material falls back cleanly to normal shading (does not draw blank).
	closedMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "override.closed",
		Language:     render3d.ShaderWGSL,
		Source:       overrideSolidWGSL,
		CameraLayout: r.CameraLayout(),
		DrawLayout:   r.DrawLayout(),
		Params:       []render3d.ShaderParamDesc{{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0x00ffff)}},
		Cull:         gpu.CullNone,
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial closed: %v", err)
	}
	_ = closedMat.Close()
	r.SetOverrideMaterial(closedMat)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene closed override: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error closed fallback: %v", err)
	}
	// Fallback to normal shading draws skinnedObj red at (48,32) and lodObj green at (16,32).
	if p := sw.Image().RGBAAt(48, 32); p.R < 180 || p.G > 40 {
		t.Fatalf("closed override fallback (48,32) = %v, want normal red", p)
	}
	if p := sw.Image().RGBAAt(16, 32); p.G < 180 || p.R > 40 {
		t.Fatalf("closed override fallback (16,32) = %v, want normal green", p)
	}

	// 4. Instanced CustomMaterial (non-empty InstanceLayouts) also falls back cleanly to normal shading.
	instMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "override.instanced",
		Language:     render3d.ShaderWGSL,
		Source:       overrideSolidWGSL,
		CameraLayout: r.CameraLayout(),
		DrawLayout:   r.DrawLayout(),
		InstanceLayouts: []render3d.InstanceStreamLayout{{
			Stride: 16,
			Attributes: []render3d.InstanceAttributeDesc{{
				Location: 3,
				Format:   gpu.VertexFloat32x4,
				Offset:   0,
			}},
		}},
		Params:      []render3d.ShaderParamDesc{{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0x00ffff)}},
		Cull:        gpu.CullNone,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial instanced: %v", err)
	}
	defer instMat.Close()
	r.SetOverrideMaterial(instMat)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene instanced override: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if p := sw.Image().RGBAAt(48, 32); p.R < 180 || p.G > 40 {
		t.Fatalf("instanced override fallback (48,32) = %v, want normal red", p)
	}
	r.SetOverrideMaterial(nil)
}

func TestRendererLitSubViewport(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "LitSubViewport",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "box", PosZ: -4, ScaleX: sceneformat.Float32(3), ScaleY: sceneformat.Float32(3), Mesh: sceneformat.MeshBox},
				{
					ID: "sun",
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightDirectional,
						Color:     "#ffffff",
						Intensity: sceneformat.Float32(3.0),
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 1, Y: 0.2, Z: 0.2, W: 1}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	dev := sw.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 64)
	r.SetViewportRect(32, 0, 32, 64)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(60), 0.5, 0.1, 50)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene lit: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "lit.subvp",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000080),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("softgpu error: %v", err)
	}
	img := sw.Image()
	if p := img.RGBAAt(16, 32); p.B < 100 || p.R > 20 {
		t.Fatalf("left half outside lit sub-viewport = %v, want clear navy blue", p)
	}
	if p := img.RGBAAt(48, 32); p.R < 100 || p.R <= p.B {
		t.Fatalf("right half inside lit sub-viewport = %v, want lit red box", p)
	}
}
