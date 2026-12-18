//go:build !release

package render3d_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestFrameCaptureViewportAndDrawUpToHere(t *testing.T) {
	if !render3d.FrameCaptureEnabled() {
		t.Fatal("FrameCaptureEnabled() = false in !release build")
	}
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// Build a minimal flat-color pipeline that renders colored fullscreen-ish quads at different X positions.
	vpRenderer, err := render3d.NewViewportRenderer(nil, dev)
	if err != nil {
		t.Fatalf("NewViewportRenderer: %v", err)
	}
	defer vpRenderer.Close()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "offscreen_scene",
		Width:       64,
		Height:      64,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	defer rt.Close()

	shaderWGSL := render3d.CameraWGSL + `
struct VSOut {
  @builtin(position) pos: vec4<f32>,
  @location(0) col: vec4<f32>,
}
@vertex fn vs_main(@location(0) p: vec3<f32>, @location(1) n: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
  var out: VSOut;
  out.pos = vec4<f32>(p.x, p.y, p.z, 1.0);
  out.col = vec4<f32>(abs(n.x), abs(n.y), abs(n.z), 1.0);
  return out;
}
@fragment fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
  return in.col;
}
`
	mod, err := gpu.CompileWGSL(shaderWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "capture_test_pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Layouts:       []*gpu.BindGroupLayout{vpRenderer.CameraLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth24Plus,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer pipe.Close()

	// Left triangle (red via normal=(1,0,0)), right triangle (green via normal=(0,1,0)).
	leftMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.9, Y: -0.9, Z: 0.5}, {X: -0.1, Y: -0.9, Z: 0.5}, {X: -0.5, Y: 0.9, Z: 0.5}},
		Normals:   []math3d.Vec3{{X: 1}, {X: 1}, {X: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: 1}},
	}
	rightMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0.1, Y: -0.9, Z: 0.5}, {X: 0.9, Y: -0.9, Z: 0.5}, {X: 0.5, Y: 0.9, Z: 0.5}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: 1}},
	}
	gpuLeft, err := render3d.UploadMesh(nil, dev, leftMesh, render3d.MeshUpload{Label: "left_tri"})
	if err != nil {
		t.Fatalf("UploadMesh left: %v", err)
	}
	defer gpuLeft.Close()
	gpuRight, err := render3d.UploadMesh(nil, dev, rightMesh, render3d.MeshUpload{Label: "right_tri"})
	if err != nil {
		t.Fatalf("UploadMesh right: %v", err)
	}
	defer gpuRight.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 100)
	views := []render3d.CameraView{
		{
			Name:       "offscreen_pass",
			Camera:     cam,
			Target:     rt,
			ClearColor: core.RGB(0x000000),
		},
		{
			Name:       "main_pass",
			Camera:     cam,
			ClearColor: core.RGB(0x000000),
		},
	}

	fc := render3d.NewFrameCapture()
	vpRenderer.SetFrameCapture(fc)

	renderWithLimit := func(maxDraws int) *render3d.CapturedFrame {
		fc.Arm(render3d.FrameCaptureOptions{
			MaxThumbnailWidth:  32,
			MaxThumbnailHeight: 32,
			MaxDraws:           maxDraws,
		})
		enc := dev.BeginEncoder()
		err := vpRenderer.RenderEncoder(dev, enc, render3d.SurfaceDesc{
			Width:    64,
			Height:   64,
			HasDepth: true,
		}, views, func(ctx render3d.ViewportContext) {
			ctx.Pass.SetPipeline(pipe)
			if ctx.FrameCapture == nil || ctx.FrameCapture.RecordDraw(render3d.CapturedDraw{
				ObjectID:      1,
				ObjectName:    "left_actor",
				Mesh:          "left_tri",
				Material:      "mat_red",
				Shader:        "test_unlit",
				PipelineKey:   "pipe:opaque",
				BlendState:    "opaque",
				DepthState:    "less/write",
				InstanceCount: 1,
				Triangles:     1,
				Vertices:      3,
			}) {
				gpuLeft.Draw(ctx.Pass)
			}
			if ctx.FrameCapture == nil || ctx.FrameCapture.RecordDraw(render3d.CapturedDraw{
				ObjectID:      2,
				ObjectName:    "right_actor",
				Mesh:          "right_tri",
				Material:      "mat_green",
				Shader:        "test_unlit",
				PipelineKey:   "pipe:opaque",
				BlendState:    "opaque",
				DepthState:    "less/write",
				InstanceCount: 1,
				Triangles:     1,
				Vertices:      3,
			}) {
				gpuRight.Draw(ctx.Pass)
			}
		})
		if err != nil {
			t.Fatalf("RenderEncoder: %v", err)
		}
		dev.Submit(enc.Finish())
		fc.FinishFrame(dev)
		return fc.Last()
	}

	// 1. Full capture: 2 passes (offscreen_pass then main_pass), 4 total draws, thumbnails populated.
	full := renderWithLimit(0)
	if full == nil {
		t.Fatal("Last() = nil after full capture")
	}
	if fc.Armed() || fc.Active() {
		t.Fatal("FrameCapture stayed armed/active after FinishFrame")
	}
	if full.Version != render3d.FrameCaptureVersion {
		t.Errorf("Version = %d, want %d", full.Version, render3d.FrameCaptureVersion)
	}
	if full.TotalPasses != 2 || len(full.Passes) != 2 {
		t.Fatalf("passes = %d, want 2", len(full.Passes))
	}
	if full.Passes[0].Label != "offscreen_pass" || full.Passes[1].Label != "main_pass" {
		t.Fatalf("pass order = [%q, %q], want [offscreen_pass, main_pass]", full.Passes[0].Label, full.Passes[1].Label)
	}
	if full.TotalDraws != 4 || full.ExecutedDraws != 4 || full.TotalTriangles != 4 {
		t.Fatalf("draws/exec/tris = %d/%d/%d, want 4/4/4", full.TotalDraws, full.ExecutedDraws, full.TotalTriangles)
	}
	for i, p := range full.Passes {
		if len(p.Draws) != 2 {
			t.Fatalf("pass %d draws = %d, want 2", i, len(p.Draws))
		}
		if p.Draws[0].ObjectName != "left_actor" || p.Draws[1].ObjectName != "right_actor" {
			t.Fatalf("pass %d draw names = %q, %q", i, p.Draws[0].ObjectName, p.Draws[1].ObjectName)
		}
		if len(p.Target.PNG) == 0 {
			t.Fatalf("pass %d (%s) missing target thumbnail PNG", i, p.Label)
		}
		img, err := png.Decode(bytes.NewReader(p.Target.PNG))
		if err != nil {
			t.Fatalf("pass %d decode PNG: %v", i, err)
		}
		if img.Bounds().Dx() > 32 || img.Bounds().Dy() > 32 {
			t.Errorf("pass %d thumbnail %dx%d exceeds 32x32 cap", i, img.Bounds().Dx(), img.Bounds().Dy())
		}
	}

	// Verify offscreen thumbnail has BOTH red (left) and green (right) pixels in full capture.
	fullOffImg, _ := png.Decode(bytes.NewReader(full.Passes[0].Target.PNG))
	hasColor := func(img image.Image, pred func(r, g, b uint8) bool) bool {
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
				if pred(c.R, c.G, c.B) {
					return true
				}
			}
		}
		return false
	}
	if !hasColor(fullOffImg, func(r, g, b uint8) bool { return r > 200 && g < 30 }) {
		t.Error("full offscreen pass thumbnail missing red left triangle")
	}
	if !hasColor(fullOffImg, func(r, g, b uint8) bool { return g > 200 && r < 30 }) {
		t.Error("full offscreen pass thumbnail missing green right triangle")
	}

	// 2. "Draw up to here" scrubber: MaxDraws = 1 draws only left_actor (red) and skips draw 2..4!
	step1 := renderWithLimit(1)
	if step1.TotalDraws != 4 || step1.ExecutedDraws != 1 || step1.TotalTriangles != 1 {
		t.Fatalf("MaxDraws=1 totals = draws:%d exec:%d tris:%d, want 4/1/1", step1.TotalDraws, step1.ExecutedDraws, step1.TotalTriangles)
	}
	if step1.Passes[0].Draws[0].Skipped {
		t.Error("draw 1 should NOT be skipped when MaxDraws=1")
	}
	if !step1.Passes[0].Draws[1].Skipped || !step1.Passes[1].Draws[0].Skipped || !step1.Passes[1].Draws[1].Skipped {
		t.Error("draws 2..4 should be marked Skipped when MaxDraws=1")
	}
	step1OffImg, err := png.Decode(bytes.NewReader(step1.Passes[0].Target.PNG))
	if err != nil {
		t.Fatalf("decode step1 PNG: %v", err)
	}
	if !hasColor(step1OffImg, func(r, g, b uint8) bool { return r > 200 && g < 30 }) {
		t.Error("MaxDraws=1 offscreen thumbnail should contain red left triangle")
	}
	if hasColor(step1OffImg, func(r, g, b uint8) bool { return g > 200 && r < 30 }) {
		t.Error("MaxDraws=1 offscreen thumbnail must NOT contain skipped green right triangle")
	}

	// 3. JSON round-trip and concurrent Last()/JSON()/Resources() reads under -race.
	data, err := fc.JSON()
	if err != nil || len(data) == 0 {
		t.Fatalf("fc.JSON(): err=%v len=%d", err, len(data))
	}
	var decoded render3d.CapturedFrame
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded.TotalPasses != 2 || decoded.ExecutedDraws != 1 {
		t.Fatalf("decoded = %+v", decoded)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_ = fc.Last()
				_, _ = fc.JSON()
				_ = render3d.Resources()
			}
		}()
	}
	wg.Wait()
}

func TestResourcesMatchRenderStatsAndReleaseCleanly(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	baseTex, baseBuf := render3d.ResourceTotals()

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{Label: "albedo_16x16"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	meshData := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	mesh, err := render3d.UploadMesh(nil, dev, meshData, render3d.MeshUpload{Label: "tri_mesh"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "mini_rt",
		Width:       32,
		Height:      16,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}

	resources := render3d.Resources()
	gotTex, gotBuf := render3d.ResourceTotalsFromList(resources)

	q := render3d.Queue{TextureBytes: gotTex, BufferBytes: gotBuf}
	plan := q.Build(math3d.Mat4Identity(), math3d.Vec3Zero(), nil)

	if plan.Stats.TextureBytes != gotTex {
		t.Fatalf("RenderStats.TextureBytes = %d, want exact sum from Resources() = %d", plan.Stats.TextureBytes, gotTex)
	}
	if plan.Stats.BufferBytes != gotBuf {
		t.Fatalf("RenderStats.BufferBytes = %d, want exact sum from Resources() = %d", plan.Stats.BufferBytes, gotBuf)
	}
	wantDeltaTex := tex.ByteSize() + rt.ByteSize()
	wantDeltaBuf := mesh.ByteSize() + render3d.CameraUniformSize
	if gotTex-baseTex != wantDeltaTex {
		t.Errorf("texture bytes delta = %d, want %d", gotTex-baseTex, wantDeltaTex)
	}
	if gotBuf-baseBuf != wantDeltaBuf {
		t.Errorf("buffer bytes delta = %d, want %d", gotBuf-baseBuf, wantDeltaBuf)
	}

	// Verify deterministic descending Bytes ordering.
	for i := 1; i < len(resources); i++ {
		if resources[i].Bytes > resources[i-1].Bytes {
			t.Errorf("Resources() not sorted descending at %d: %d > %d", i, resources[i].Bytes, resources[i-1].Bytes)
		}
	}

	// Closing every resource must restore exact baseline totals (zero leaks).
	_ = tex.Close()
	_ = mesh.Close()
	_ = rt.Close()
	_ = camBuf.Close()
	// Double-close must also be idempotent and never underflow!
	_ = tex.Close()
	_ = mesh.Close()
	_ = rt.Close()
	_ = camBuf.Close()

	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != baseTex || afterBuf != baseBuf {
		t.Fatalf("after Close totals = tex:%d buf:%d, want baseline tex:%d buf:%d", afterTex, afterBuf, baseTex, baseBuf)
	}
}
