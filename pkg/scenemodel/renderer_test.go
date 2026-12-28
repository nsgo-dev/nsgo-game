package scenemodel_test

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	renderWidth  = 192
	renderHeight = 144
	clearHex     = 0x10141c
)

// levelLights is a dim blue ambient fill and a warm key light from the upper right.
var levelLights = render3d.LightRig{
	Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.28, Z: 0.35}, Intensity: 1},
	Directional: []render3d.DirectionalLight{{
		Direction: math3d.Vec3{X: -0.45, Y: -0.8, Z: -0.4},
		Color:     math3d.Vec3{X: 1, Y: 0.95, Z: 0.85},
		Intensity: 3,
	}},
}

// levelCamera looks down at the middle of the level from the front right.
func levelCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.6, Y: 3.1, Z: 4.6}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{Y: 0.4}, math3d.Vec3Up())
	return cam
}

// renderLevel draws built with a Renderer on a software GPU and returns the image.
func renderLevel(t *testing.T, built *scenemodel.Built) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	return renderLevelShaded(t, built, scenemodel.ShadingLit)
}

// renderLevelShaded is renderLevel with the renderer's shading set to shading.
func renderLevelShaded(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	return renderLevelSampled(t, built, shading, 1)
}

// renderLevelSampled is renderLevelShaded on a software GPU whose swapchain has samples samples per pixel, drawn by a Renderer created with the same RendererOptions.SampleCount.
func renderLevelSampled(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading, samples int) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(renderWidth, renderHeight, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "level", SampleCount: samples})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	if got := r.SampleCount(); got != samples {
		t.Fatalf("SampleCount() = %d, want %d", got, samples)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading(%v): %v", shading, err)
	}
	if r.Shading() != shading {
		t.Fatalf("Shading() = %v after SetShading(%v)", r.Shading(), shading)
	}
	stats, err := r.Prepare(levelCamera(), levelLights)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "level",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img, stats
}

// projectPoint returns the pixel the world point p lands on.
func projectPoint(cam *scene3d.Camera, p math3d.Vec3) (int, int) {
	clip := cam.ViewProj().MulVec4(p.Vec4(1))
	x := (clip.X/clip.W + 1) / 2 * renderWidth
	y := (1 - clip.Y/clip.W) / 2 * renderHeight
	return int(x), int(y)
}

// TestLevelRendersLitAndTextured draws the test project's level, a textured GLB crate with its brass lid, a second lid from the same model, a stone floor, a teal sphere and a translucent glass capsule, and compares it with testdata/golden/level.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestLevelRendersLitAndTextured(t *testing.T) {
	_, built := buildLevel(t)
	img, stats := renderLevel(t, built)
	assertReference(t, gametest.GoldenPath("", "level"), img)

	if stats.TotalItems != 6 || stats.VisibleItems != 6 || stats.TransparentDraws != 1 {
		t.Errorf("stats total %d visible %d transparent %d, want all 6 parts visible and the glass blended", stats.TotalItems, stats.VisibleItems, stats.TransparentDraws)
	}
	cam := levelCamera()
	clear := core.RGB(clearHex)
	cr, cg, cb, _ := clear.Components()
	isClear := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		return c.R == uint8(cr*255+0.5) && c.G == uint8(cg*255+0.5) && c.B == uint8(cb*255+0.5)
	}
	if !isClear(0, 0) || !isClear(renderWidth-1, 0) {
		t.Error("the top corners should show the clear color above the floor")
	}

	// The crate's front face shows both colors of its checkerboard texture.
	crate := built.Objects["crate"].Children()[0]
	world := crate.WorldMatrix()
	light, dark := 0, 0
	for _, u := range []float32{-0.35, -0.15, 0.05, 0.25} {
		for _, v := range []float32{-0.35, -0.15, 0.05, 0.25} {
			x, y := projectPoint(cam, world.TransformPoint(math3d.Vec3{X: u, Y: v, Z: 0.5}))
			c := img.RGBAAt(x, y)
			switch {
			case c.R > 120 && c.R > c.B+60:
				light++
			case c.R < 90 && c.R >= c.B:
				dark++
			}
		}
	}
	if light == 0 || dark == 0 {
		t.Errorf("crate face samples: %d light and %d dark planks, want both", light, dark)
	}

	// The sphere is lit: its side toward the key light is brighter than the side away from it.
	ball := built.Objects["ball"].WorldTransform().Pos
	lx, ly := projectPoint(cam, ball.Add(math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.15}))
	sx, sy := projectPoint(cam, ball.Add(math3d.Vec3{X: -0.3, Y: -0.3, Z: 0.15}))
	lit, shade := img.RGBAAt(lx, ly), img.RGBAAt(sx, sy)
	if int(lit.G)+int(lit.B) <= int(shade.G)+int(shade.B)+30 {
		t.Errorf("ball lit side %v is not brighter than its shaded side %v", lit, shade)
	}
	if lit.G <= lit.R {
		t.Errorf("ball %v should be teal", lit)
	}

	// Hiding the crate removes it from the render.
	built.Objects["crate"].SetVisible(false)
	hidden, _ := renderLevel(t, built)
	x, y := projectPoint(cam, world.TransformPoint(math3d.Vec3{Z: 0.5}))
	if hidden.RGBAAt(x, y) == img.RGBAAt(x, y) {
		t.Error("hiding the crate's object left the crate drawn")
	}
}

// TestUnlitShadingIgnoresTheLights draws the level unlit: the sphere is one flat teal on its lit and shaded sides, its material's base color, and the crate still shows its texture.
func TestUnlitShadingIgnoresTheLights(t *testing.T) {
	_, built := buildLevel(t)
	lit, _ := renderLevel(t, built)
	img, stats := renderLevelShaded(t, built, scenemodel.ShadingUnlit)
	if stats.VisibleItems != 6 {
		t.Errorf("unlit stats visible %d, want 6", stats.VisibleItems)
	}
	cam := levelCamera()
	ball := built.Objects["ball"].WorldTransform().Pos
	lx, ly := projectPoint(cam, ball.Add(math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.15}))
	sx, sy := projectPoint(cam, ball.Add(math3d.Vec3{X: -0.3, Y: -0.3, Z: 0.15}))
	a, b := img.RGBAAt(lx, ly), img.RGBAAt(sx, sy)
	if absDiff(a.R, b.R) > 2 || absDiff(a.G, b.G) > 2 || absDiff(a.B, b.B) > 2 {
		t.Errorf("unlit ball sides %v and %v differ, want one flat color", a, b)
	}
	if a.G <= a.R || a.B <= a.R {
		t.Errorf("unlit ball %v should be teal", a)
	}
	if lit.RGBAAt(sx, sy) == b {
		t.Error("the ball's shaded side looks the same lit and unlit")
	}

	crate := built.Objects["crate"].Children()[0]
	world := crate.WorldMatrix()
	colors := map[[3]uint8]bool{}
	for _, u := range []float32{-0.35, -0.15, 0.05, 0.25} {
		for _, v := range []float32{-0.35, -0.15, 0.05, 0.25} {
			x, y := projectPoint(cam, world.TransformPoint(math3d.Vec3{X: u, Y: v, Z: 0.5}))
			c := img.RGBAAt(x, y)
			colors[[3]uint8{c.R, c.G, c.B}] = true
		}
	}
	if len(colors) < 2 {
		t.Errorf("unlit crate face shows %d colors, want its checkerboard", len(colors))
	}
}

func absDiff(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func TestRendererRejectsBadInput(t *testing.T) {
	if _, err := scenemodel.NewRenderer(nil, nil, &scenemodel.Built{}, scenemodel.RendererOptions{}); err == nil {
		t.Error("NewRenderer accepted a nil device")
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	if _, err := scenemodel.NewRenderer(nil, sr.Device(), nil, scenemodel.RendererOptions{}); err == nil {
		t.Error("NewRenderer accepted a nil Built")
	}
	_, built := buildLevel(t)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	bad := levelLights
	bad.Ambient.Intensity = -1
	if _, err := r.Prepare(levelCamera(), bad); err == nil || !strings.Contains(err.Error(), "lights") {
		t.Errorf("Prepare with invalid lights = %v", err)
	}
	if _, err := r.Prepare(nil, levelLights); err == nil {
		t.Error("Prepare accepted a nil camera")
	}

	if err := r.SetShading(scenemodel.Shading(7)); err == nil || r.Shading() != scenemodel.ShadingLit {
		t.Errorf("SetShading(7) = %v, shading %v, want an error and lit shading kept", err, r.Shading())
	}
	if got := scenemodel.Shading(7).String(); got != "Shading(7)" {
		t.Errorf("Shading(7).String() = %q", got)
	}

	// A closed renderer refuses to prepare and records nothing, instead of reaching for released resources.
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := r.Prepare(levelCamera(), levelLights); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("Prepare after Close = %v, want an error", err)
	}
	if err := r.SetShading(scenemodel.ShadingUnlit); err == nil {
		t.Error("SetShading after Close succeeded")
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "closed",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
}

// assertReference compares got with the reference PNG at path, allowing a few edge pixels to differ by rounding between CPU architectures (fused multiply-add on arm64), and writes got and a diff image on mismatch. UPDATE_GOLDEN=1 rewrites the reference.
func assertReference(t *testing.T, path string, got *image.RGBA) {
	t.Helper()
	gametest.AssertGoldenTolerant(t, path, got, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
}

// TestLevelRendersIntoMultisampledTarget draws the level into a 4x multisampled swapchain with RendererOptions.SampleCount 4 and checks it matches the single-sampled image everywhere except along edges, where the resolve blends the samples (#3083).
func TestLevelRendersIntoMultisampledTarget(t *testing.T) {
	_, built := buildLevel(t)
	one, _ := renderLevelSampled(t, built, scenemodel.ShadingLit, 1)
	four, _ := renderLevelSampled(t, built, scenemodel.ShadingLit, 4)

	diff := func(a, b color.RGBA) int {
		d := 0
		for _, v := range [...]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
			d = max(d, v, -v)
		}
		return d
	}
	const tol = 8
	clear := core.RGB(clearHex)
	cr, cg, cb, _ := clear.Components()
	clearPx := color.RGBA{R: uint8(cr*255 + 0.5), G: uint8(cg*255 + 0.5), B: uint8(cb*255 + 0.5), A: 255}
	drawn1, drawn4, mismatched, edges := 0, 0, 0, 0
	for y := range renderHeight {
		for x := range renderWidth {
			p1, p4 := one.RGBAAt(x, y), four.RGBAAt(x, y)
			if diff(p1, clearPx) > tol {
				drawn1++
			}
			if diff(p4, clearPx) > tol {
				drawn4++
			}
			// A pixel is on an edge when any neighbor differs from it in the single-sampled image.
			edge := false
			for dy := -1; dy <= 1 && !edge; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx >= 0 && ny >= 0 && nx < renderWidth && ny < renderHeight && diff(p1, one.RGBAAt(nx, ny)) > tol {
						edge = true
						break
					}
				}
			}
			if edge {
				edges++
				continue
			}
			if diff(p1, p4) > tol {
				mismatched++
			}
		}
	}
	if drawn4 == 0 {
		t.Fatal("the 4x image is only the clear color: the renderer's pipelines do not match the multisampled pass")
	}
	if lo, hi := drawn1*95/100, drawn1*105/100; drawn4 < lo || drawn4 > hi {
		t.Errorf("4x image covers %d non-clear pixels, want about the 1x image's %d", drawn4, drawn1)
	}
	if limit := renderWidth * renderHeight / 200; mismatched > limit {
		t.Errorf("%d pixels away from edges differ between 1x and 4x (limit %d, %d edge pixels skipped)", mismatched, limit, edges)
	}
}
