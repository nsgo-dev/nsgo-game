package editor

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func imagesDifferCount(a, b *image.RGBA) int {
	if a == nil || b == nil || len(a.Pix) != len(b.Pix) {
		return -1
	}
	diff := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
			diff++
		}
	}
	return diff
}

func TestViewport3DDiagnosticShadingModesAndZeroLeaks(t *testing.T) {
	beforeRes := len(render3d.Resources())

	ed := openCourtyard(t)
	if _, err := ed.Scene3D(); err != nil {
		t.Fatalf("Scene3D: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(gpuViewWidth, gpuViewHeight, viewport3DDepthFormat)
	r, err := newViewport3DRenderer(ed, sr.Device())
	if err != nil {
		sr.Close()
		t.Fatalf("newViewport3DRenderer: %v", err)
	}

	renderMode := func(mode Shading3D) *image.RGBA {
		t.Helper()
		ed.SetShading3D(mode)
		dev := sr.Device()
		enc := dev.BeginEncoder()
		drew, err := r.render(enc, gpuViewWidth, gpuViewHeight)
		if err != nil {
			t.Fatalf("render(%v): %v", mode, err)
		}
		if !drew {
			t.Fatalf("render(%v) recorded nothing", mode)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer(%v): %v", mode, err)
		}
		src := sr.Image()
		cp := image.NewRGBA(src.Bounds())
		copy(cp.Pix, src.Pix)
		return cp
	}

	lit0 := renderMode(Shading3DLit)
	overdraw := renderMode(Shading3DOverdraw)
	uvChecker := renderMode(Shading3DUVChecker)
	texelDensity := renderMode(Shading3DLightmapTexelDensity)
	csmCascades := renderMode(Shading3DCSMCascades)

	// Each diagnostic mode must produce measurably distinct output from Lit and from one another.
	modes := []struct {
		name string
		img  *image.RGBA
	}{
		{"Overdraw", overdraw},
		{"UVChecker", uvChecker},
		{"LightmapTexelDensity", texelDensity},
		{"CSMCascades", csmCascades},
	}
	for _, m := range modes {
		if d := imagesDifferCount(lit0, m.img); d < 500 {
			t.Errorf("%s differed from Lit on only %d pixels, want >= 500", m.name, d)
		}
	}
	for i := range modes {
		for j := i + 1; j < len(modes); j++ {
			if d := imagesDifferCount(modes[i].img, modes[j].img); d < 500 {
				t.Errorf("%s and %s differed on only %d pixels, want >= 500", modes[i].name, modes[j].name, d)
			}
		}
	}

	// Verify Overdraw heatmap distinguishes 0 draws (dark background) from 1+ draws (colored).
	bgPx := overdraw.RGBAAt(4, 4)
	if bgPx.R > 20 || bgPx.G > 25 || bgPx.B > 35 {
		t.Errorf("Overdraw empty background pixel = %v, want dark charcoal", bgPx)
	}
	hotPixels := 0
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			c := overdraw.RGBAAt(x, y)
			if c.B > 80 || c.G > 80 || c.R > 80 {
				hotPixels++
			}
		}
	}
	if hotPixels < 500 {
		t.Errorf("Overdraw rendered only %d colored geometry pixels, want >= 500", hotPixels)
	}

	// Verify LightmapTexelDensity reacts to Editor.LightmapTexelTarget3D.
	ed.LightmapTexelTarget3D = 256.0
	ed.notify()
	texelDensityHighTarget := renderMode(Shading3DLightmapTexelDensity)
	if d := imagesDifferCount(texelDensity, texelDensityHighTarget); d < 200 {
		t.Errorf("changing LightmapTexelTarget3D changed only %d pixels, want >= 200", d)
	}

	// Verify CSMCascades renders multiple distinct cascade bands across depth in the courtyard.
	var hasRed, hasGreen, hasBlue bool
	for y := range gpuViewHeight {
		for x := range gpuViewWidth {
			c := csmCascades.RGBAAt(x, y)
			if int(c.R) > int(c.G)+40 && int(c.R) > int(c.B)+40 {
				hasRed = true
			}
			if int(c.G) > int(c.R)+40 && int(c.G) > int(c.B)+40 {
				hasGreen = true
			}
			if int(c.B) > int(c.R)+40 && int(c.B) > int(c.G)+20 {
				hasBlue = true
			}
		}
	}
	if !hasGreen || (!hasRed && !hasBlue) {
		t.Errorf("CSMCascades bands detected: red=%v green=%v blue=%v, want multiple distinct cascade colors", hasRed, hasGreen, hasBlue)
	}

	// Switching back to Lit MUST restore pixel-identical Lit output!
	lit1 := renderMode(Shading3DLit)
	if d := imagesDifferCount(lit0, lit1); d != 0 {
		t.Errorf("returning to Shading3DLit differed from initial Lit frame on %d pixels, want 0", d)
	}

	// Toggle modes repeatedly to ensure no resource accumulation or mid-encoder close crashes.
	for range 3 {
		_ = renderMode(Shading3DOverdraw)
		_ = renderMode(Shading3DLit)
	}

	if err := r.close(); err != nil {
		t.Fatalf("r.close: %v", err)
	}
	sr.Close()

	afterRes := len(render3d.Resources())
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%d after=%d", beforeRes, afterRes)
	}
}

func TestViewport3DOverdrawStackedGeometryHotterThanSingleLayer(t *testing.T) {
	// Place two overlapping planes in front of the camera on the right half,
	// and a single plane on the left half; verify Overdraw renders hotter (higher R/G) on the overlapping region.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Overdraw Stack",
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "single", Mesh: "box", X: -2, Y: 0, PosZ: 0, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1)},
				{ID: "stack_a", Mesh: "box", X: 2, Y: 0, PosZ: 0, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1)},
				{ID: "stack_b", Mesh: "box", X: 2, Y: 0, PosZ: 0.4, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1)},
				{ID: "stack_c", Mesh: "box", X: 2, Y: 0, PosZ: 0.8, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1)},
				{ID: "stack_d", Mesh: "box", X: 2, Y: 0, PosZ: 1.2, ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1)},
			},
		}},
	}
	ed, err := New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.SetViewMode(ViewMode3D)
	ed.Camera3D = OrbitCamera3D{
		Target:   [3]float32{0, 0, 0},
		Yaw:      0,
		Pitch:    0,
		Distance: 10,
		FOV:      float32(math.Pi / 3),
		Near:     0.1,
		Far:      100,
	}
	ed.SetShading3D(Shading3DOverdraw)

	v := newSoftwareViewport(t, ed)
	_, img := v.frame()

	sx1, sy1 := projectPixel(ed, math3d.Vec3{X: -2, Y: 0, Z: 0})
	sx2, sy2 := projectPixel(ed, math3d.Vec3{X: 2, Y: 0, Z: 0})
	cSingle := img.RGBAAt(sx1, sy1)
	cStack := img.RGBAAt(sx2, sy2)
	// Single draw should be cool blue (B > R), while 4-box stack should be warm orange/red (R > B).
	if cSingle.B <= cSingle.R {
		t.Errorf("single layer pixel %v at (%d,%d), want cool blue (B > R)", cSingle, sx1, sy1)
	}
	if cStack.R <= cStack.B {
		t.Errorf("4-layer stack pixel %v at (%d,%d), want warm orange/red (R > B)", cStack, sx2, sy2)
	}
}
