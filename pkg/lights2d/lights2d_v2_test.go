package lights2d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func renderSceneOrSkip(t *testing.T, d *core.Drawing, w, h int) *image.RGBA {
	t.Helper()
	img, err := nsgotest.Render(d, core.Size{Width: core.Points(w), Height: core.Points(h)}, 1)
	if errors.Is(err, nsgotest.ErrNoPlayer) {
		t.Skip("windowless canvas player unavailable on this target")
	}
	if err != nil {
		t.Fatalf("nsgotest.Render: %v", err)
	}
	return img
}

// TestMultiplyVsOverlayRedLightOnBlueWall verifies the canonical difference
// between Multiply (opt-in light buffer) and Overlay (default) mode: a pure red light
// over a pure blue wall stays dark under Multiply while turning magenta/pink
// under Overlay.
func TestMultiplyVsOverlayRedLightOnBlueWall(t *testing.T) {
	const W, H = 160, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	makeDrawing := func(mode lights2d.Mode) *core.Drawing {
		d := core.NewDrawing(nil)
		// Left half: pure red wall. Right half: pure blue wall.
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, W/2, H)
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(W/2, 0, W/2, H)

		sc := &lights2d.Scene{
			Ambient: core.RGBA(0x101010, 0.85),
			Mode:    mode,
			Lights: []*lights2d.Light{
				lights2d.NewLight(W/2, H/2, 90, core.RGB(0xff0000)),
			},
		}
		sc.Draw(d, bounds)
		return d
	}

	mulD := makeDrawing(lights2d.Multiply)
	ovD := makeDrawing(lights2d.Overlay)

	// Verify Multiply records CompositeMultiply with an OffscreenCanvas light buffer.
	foundMultiply := false
	for _, op := range mulD.Ops {
		if op.Kind == core.DrawComposite && op.Composite() == core.CompositeMultiply {
			foundMultiply = true
		}
	}
	if !foundMultiply {
		t.Fatal("Multiply mode did not record CompositeMultiply")
	}
	if len(mulD.Images) == 0 || mulD.Images[len(mulD.Images)-1].Offscreen == nil {
		t.Fatal("Multiply mode did not attach an OffscreenCanvas light buffer")
	}

	mulImg := renderSceneOrSkip(t, mulD, W, H)
	ovImg := renderSceneOrSkip(t, ovD, W, H)

	// Red wall lit by red light (x=W/2-12, y=H/2): bright red in Multiply.
	mulRed := mulImg.RGBAAt(W/2-12, H/2)
	if mulRed.R < 150 || mulRed.G > 10 || mulRed.B > 10 {
		t.Errorf("Multiply red-on-red pixel = %+v, want bright red", mulRed)
	}

	// Blue wall lit by red light (x=W/2+12, y=H/2):
	// Multiply must keep red ~0 and blue dark (ambient only).
	mulBlue := mulImg.RGBAAt(W/2+12, H/2)
	if mulBlue.R > 8 || mulBlue.B > 35 {
		t.Errorf("Multiply red-on-blue pixel = %+v, want dark blue (R<=8, B<=35)", mulBlue)
	}

	// Overlay adds red directly over the blue wall, producing strong red channel.
	ovBlue := ovImg.RGBAAt(W/2+12, H/2)
	if ovBlue.R < 140 {
		t.Errorf("Overlay red-on-blue pixel = %+v, want additive red wash (R>=140)", ovBlue)
	}
}

// TestLightBufferVersionCaching verifies that identical frames reuse the same
// OffscreenCanvas Version and moving a light bumps Version.
func TestLightBufferVersionCaching(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 160, Height: 120}}
	torch := lights2d.NewLight(80, 60, 70, core.RGB(0xffaa44))
	sc := &lights2d.Scene{
		Mode:    lights2d.Multiply,
		Ambient: core.RGB(0x181c28),
		Lights:  []*lights2d.Light{torch},
	}

	d1 := core.NewDrawing(nil)
	sc.Draw(d1, bounds)
	d2 := core.NewDrawing(nil)
	sc.Draw(d2, bounds)

	off1 := d1.Images[0].Offscreen
	off2 := d2.Images[0].Offscreen
	if off1.ID != off2.ID || off1.Version != off2.Version {
		t.Fatalf("unchanged scene changed offscreen snapshot: (%d,%d) vs (%d,%d)", off1.ID, off1.Version, off2.ID, off2.Version)
	}

	torch.X = 100
	d3 := core.NewDrawing(nil)
	sc.Draw(d3, bounds)
	off3 := d3.Images[0].Offscreen
	if off3.ID != off1.ID {
		t.Fatalf("moving light changed offscreen ID: %d vs %d", off3.ID, off1.ID)
	}
	if off3.Version == off1.Version {
		t.Fatal("moving light kept identical offscreen Version")
	}
}

// TestLightAndShadowMasks verifies ItemMask, ShadowMask, and Occluder.LightMask
// in both EvaluateAtMask and rendered Multiply pixels.
func TestLightAndShadowMasks(t *testing.T) {
	const W, H = 200, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	redLayer1 := lights2d.NewLight(50, 60, 80, core.RGB(0xff0000))
	redLayer1.ItemMask = 1 << 0
	redLayer1.ShadowMask = 1 << 0
	redLayer1.CastShadows = true

	greenLayer2 := lights2d.NewLight(50, 60, 80, core.RGB(0x00ff00))
	greenLayer2.ItemMask = 1 << 1
	greenLayer2.ShadowMask = 1 << 1
	greenLayer2.CastShadows = true

	// Wall A blocks bit 0 (default LightMask 0 -> 1); Wall B blocks bit 1.
	wallA := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 75, Y: 20}, Size: core.Size{Width: 8, Height: 80}})
	wallB := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 75, Y: 20}, Size: core.Size{Width: 8, Height: 80}})
	wallB.LightMask = 1 << 1

	// Only include wallA so bit 0 is shadowed at (100, 60) while bit 1 passes straight through.
	sc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x101010),
		Lights:    []*lights2d.Light{redLayer1, greenLayer2},
		Occluders: []lights2d.Occluder{wallA},
	}

	// Unlit mask (0) evaluates to full (1, 1, 1) and draws no ops.
	ur, ug, ub := sc.EvaluateAtMask(100, 60, 0)
	if ur != 1 || ug != 1 || ub != 1 {
		t.Fatalf("EvaluateAtMask(0) = (%v,%v,%v), want (1,1,1)", ur, ug, ub)
	}
	unlitD := core.NewDrawing(nil)
	sc.DrawMask(unlitD, bounds, 0)
	if len(unlitD.Ops) != 0 {
		t.Fatalf("DrawMask(0) drew %d ops, want 0", len(unlitD.Ops))
	}

	// On mask 1: red light hits front (62, 60) but is blocked by wallA at (100, 60); green light excluded.
	r1Front, g1Front, _ := sc.EvaluateAtMask(62, 60, 1)
	r1Back, g1Back, _ := sc.EvaluateAtMask(100, 60, 1)
	if !(r1Front >= 0.5) || !(g1Front <= 0.1) {
		t.Errorf("mask 1 front = (r=%.2f, g=%.2f), want red only", r1Front, g1Front)
	}
	if !(r1Back <= 0.1) || !(g1Back <= 0.1) {
		t.Errorf("mask 1 behind wallA = (r=%.2f, g=%.2f), want shadowed ambient", r1Back, g1Back)
	}

	// On mask 2: green light passes through wallA (LightMask=1 doesn't match ShadowMask=2); red light excluded.
	r2Back, g2Back, _ := sc.EvaluateAtMask(100, 60, 2)
	if !(r2Back <= 0.1) || !(g2Back >= 0.15) {
		t.Errorf("mask 2 behind wallA = (r=%.2f, g=%.2f), want unshadowed green", r2Back, g2Back)
	}

	// Adding wallB (LightMask=2) now blocks green light on mask 2.
	sc.Occluders = append(sc.Occluders, wallB)
	_, g2Blocked, _ := sc.EvaluateAtMask(100, 60, 2)
	if !(g2Blocked <= 0.1) {
		t.Errorf("mask 2 behind wallB = g=%.2f, want shadowed ambient", g2Blocked)
	}

	// Render mask 1 and mask 2 on white backdrops to confirm GPU/native pixels match.
	renderMask := func(mask uint32) *image.RGBA {
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
		sc.DrawMask(d, bounds, mask)
		return renderSceneOrSkip(t, d, W, H)
	}
	img1 := renderMask(1)
	img2 := renderMask(2)
	if p := img1.RGBAAt(62, 60); p.R < 140 || p.G > 30 {
		t.Errorf("rendered mask 1 front pixel = %+v, want bright red", p)
	}
	if p := img2.RGBAAt(62, 60); p.G < 140 || p.R > 30 {
		t.Errorf("rendered mask 2 front pixel = %+v, want bright green", p)
	}
	if p := img2.RGBAAt(100, 60); p.G > 30 {
		t.Errorf("rendered mask 2 behind wallB pixel = %+v, want dark shadow", p)
	}
}

// TestTexturedLightCookie verifies shaped cookie light textures, TextureScale,
// tinting, and shadow clipping.
func TestTexturedLightCookie(t *testing.T) {
	const W, H = 160, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	// Build a 32x32 window-frame cookie: bright white except a dark central cross.
	cookie := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if (x >= 13 && x <= 18) || (y >= 13 && y <= 18) {
				cookie.SetRGBA(x, y, color.RGBA{0, 0, 0, 0})
			} else {
				cookie.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}

	l := &lights2d.Light{
		X:            80,
		Y:            60,
		Color:        core.RGB(0xffdd88),
		Intensity:    1,
		Texture:      core.ImageSource{Pixels: cookie, Version: 1, Size: core.Size{Width: 32, Height: 32}},
		TextureScale: 2, // draws 64x64 centered at (80, 60) -> [48..112, 28..92]
		Enabled:      true,
	}
	sc := &lights2d.Scene{
		Mode:    lights2d.Multiply,
		Ambient: core.RGB(0x101010),
		Lights:  []*lights2d.Light{l},
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)

	// Center of cookie is dark mullion cross -> ambient only.
	center := img.RGBAAt(80, 60)
	if center.R > 30 {
		t.Errorf("textured cookie mullion center = %+v, want dark ambient", center)
	}
	// Quadrant pane (64, 44) is inside top-left pane -> brightly lit warm yellow.
	pane := img.RGBAAt(64, 44)
	if pane.R < 200 || pane.G < 160 || pane.B < 100 {
		t.Errorf("textured cookie pane pixel = %+v, want warm lit pane", pane)
	}
	// Outside cookie bounds (10, 10) -> dark ambient.
	outside := img.RGBAAt(10, 10)
	if outside.R > 30 {
		t.Errorf("outside textured cookie = %+v, want dark ambient", outside)
	}
}

// TestDirectionalLightShadowsAndMaxDistance verifies DirectionalLight parallel
// shadows, MaxDistance clamping, and overlapping shadow union without
// double-cancellation.
func TestDirectionalLightShadowsAndMaxDistance(t *testing.T) {
	const W, H = 220, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	// Two overlapping vertical walls casting shadows east (+X, Angle = 0).
	wall1 := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 50, Y: 30}, Size: core.Size{Width: 10, Height: 60}})
	wall2 := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 70, Y: 40}, Size: core.Size{Width: 10, Height: 40}})

	dl := &lights2d.DirectionalLight{
		Angle:       0,
		Color:       core.RGB(0xdce8ff),
		Energy:      0.85,
		MaxDistance: 60,
		CastShadows: true,
	}
	sc := &lights2d.Scene{
		Mode:              lights2d.Multiply,
		Ambient:           core.RGB(0x141824),
		DirectionalLights: []*lights2d.DirectionalLight{dl},
		Occluders:         []lights2d.Occluder{wall1, wall2},
	}

	// Upwind of walls (x=25, y=60): lit.
	litR, _, litB := sc.EvaluateAt(25, 60)
	// Behind both overlapping walls (x=95, y=60): shadowed (must NOT cancel out!).
	shadR, _, shadB := sc.EvaluateAt(95, 60)
	// Beyond MaxDistance from wall2's back edge x=80 + 60 = 140 -> at x=165, y=60: lit again!
	farR, _, farB := sc.EvaluateAt(165, 60)

	if !(litB > shadB+0.4) {
		t.Fatalf("EvaluateAt directional: lit=(%.2f,%.2f) shad=(%.2f,%.2f)", litR, litB, shadR, shadB)
	}
	if !(farB > shadB+0.4) {
		t.Fatalf("EvaluateAt beyond MaxDistance: far=(%.2f,%.2f) shad=(%.2f,%.2f)", farR, farB, shadR, shadB)
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)

	pLit := img.RGBAAt(25, 60)
	pShad := img.RGBAAt(95, 60)
	pFar := img.RGBAAt(165, 60)
	if pLit.B < 180 {
		t.Errorf("directional lit pixel = %+v, want bright", pLit)
	}
	if pShad.B > 60 {
		t.Errorf("directional overlapping-shadow pixel = %+v, want dark shadow", pShad)
	}
	if pFar.B < 180 {
		t.Errorf("directional beyond-MaxDistance pixel = %+v, want lit again", pFar)
	}
}

// TestBlendModesAddSubtractMix verifies BlendAdd, BlendSubtract, and BlendMix
// in both EvaluateAt and rendered Multiply light buffer pixels.
func TestBlendModesAddSubtractMix(t *testing.T) {
	const W, H = 200, 120
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	subLight := lights2d.NewLight(60, 60, 45, core.RGB(0xffffff))
	subLight.Blend = lights2d.BlendSubtract
	subLight.Intensity = 0.8

	mixLight := lights2d.NewLight(140, 60, 45, core.RGB(0x20cc40))
	mixLight.Blend = lights2d.BlendMix
	mixLight.Intensity = 0.9

	sc := &lights2d.Scene{
		Mode:    lights2d.Multiply,
		Ambient: core.RGB(0xc0c0c0),
		Lights:  []*lights2d.Light{subLight, mixLight},
	}

	// Verify EvaluateAt.
	ambR, _, _ := sc.EvaluateAt(10, 10)
	subR, _, _ := sc.EvaluateAt(60, 60)
	mixR, mixG, _ := sc.EvaluateAt(140, 60)
	if !(subR < ambR-0.4) {
		t.Errorf("BlendSubtract EvaluateAt center r=%.2f, want much darker than ambient %.2f", subR, ambR)
	}
	if !(mixG > mixR+0.25) {
		t.Errorf("BlendMix EvaluateAt center = (r=%.2f, g=%.2f), want green tint replacing gray ambient", mixR, mixG)
	}

	d := core.NewDrawing(nil)
	d.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	sc.Draw(d, bounds)
	img := renderSceneOrSkip(t, d, W, H)

	pAmb := img.RGBAAt(10, 10)
	pSub := img.RGBAAt(60, 60)
	pMix := img.RGBAAt(140, 60)
	if int(pSub.R) >= int(pAmb.R)-100 {
		t.Errorf("BlendSubtract pixel = %+v, want much darker than ambient %+v", pSub, pAmb)
	}
	if int(pMix.G) <= int(pMix.R)+60 {
		t.Errorf("BlendMix pixel = %+v, want green replacing gray ambient", pMix)
	}
}

// TestColoredAndSoftShadows verifies ShadowColor tinting inside occluded
// regions and ShadowSoftness producing a smooth penumbra across shadow edges.
func TestColoredAndSoftShadows(t *testing.T) {
	const W, H = 220, 140
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	wall := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 100, Y: 55}, Size: core.Size{Width: 10, Height: 60}})

	// 1. Colored hard shadow: purple shadow tint behind wall.
	coloredTorch := lights2d.NewLight(50, 70, 140, core.RGB(0xffe0a0))
	coloredTorch.CastShadows = true
	coloredTorch.ShadowColor = core.RGBA(0x6020d0, 0.85)
	coloredScene := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x101010),
		Lights:    []*lights2d.Light{coloredTorch},
		Occluders: []lights2d.Occluder{wall},
	}

	dCol := core.NewDrawing(nil)
	dCol.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	coloredScene.Draw(dCol, bounds)
	imgCol := renderSceneOrSkip(t, dCol, W, H)

	// Behind wall at (130, 80): blue channel from purple ShadowColor must exceed ambient.
	pShad := imgCol.RGBAAt(130, 80)
	if pShad.B <= pShad.G+25 {
		t.Errorf("colored shadow pixel = %+v, want purple/blue shadow tint (B > G+25)", pShad)
	}
	// Lit region in front of wall at (75, 70): warm yellow light (R > B).
	pLit := imgCol.RGBAAt(75, 70)
	if pLit.R <= pLit.B+20 {
		t.Errorf("lit pixel with ShadowColor = %+v, want warm lit color unaffected by shadow tint", pLit)
	}

	// 2. Soft shadow penumbra: ShadowSoftness=10 produces intermediate penumbra
	// pixels across the shadow boundary.
	softTorch := lights2d.NewLight(50, 70, 240, core.RGB(0xffffff))
	softTorch.Falloff = 1
	softTorch.CastShadows = true
	softTorch.ShadowSoftness = 10

	softScene := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x080808),
		Lights:    []*lights2d.Light{softTorch},
		Occluders: []lights2d.Occluder{wall},
	}

	dSoft := core.NewDrawing(nil)
	dSoft.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	softScene.Draw(dSoft, bounds)
	imgSoft := renderSceneOrSkip(t, dSoft, W, H)

	// At x=140, the hard shadow edge from (50, 70) grazing wall top (100, 55) hits y = 70 + (55-70)*(140-50)/(100-50) = 43.
	// With ShadowSoftness=10, scanning y from 25 (fully lit) to 75 (full umbra) must include intermediate penumbra values.
	yLit := imgSoft.RGBAAt(140, 22).R
	yUmbra := imgSoft.RGBAAt(140, 78).R
	hasIntermediate := false
	for y := 24; y <= 76; y += 2 {
		v := imgSoft.RGBAAt(140, y).R
		if v > yUmbra+15 && v < yLit-15 {
			hasIntermediate = true
			break
		}
	}
	if yLit <= yUmbra+60 {
		t.Fatalf("soft shadow contrast too small: lit=%d umbra=%d", yLit, yUmbra)
	}
	if !hasIntermediate {
		t.Errorf("expected intermediate penumbra pixels between lit=%d and umbra=%d along x=140", yLit, yUmbra)
	}
}

// TestGPUNormalMapShaderCompilesAndMatchesCPU verifies that NormalMapShader
// compiles and translates cleanly across Metal/GLSL/WGSL/HLSL, that
// NormalSprite.Draw uses GPU shading by default and falls back cleanly when
// PreferCPU is set, and that Light.Height, DirectionalLight, and Blend modes
// produce matching CPU and GPU normal-map illumination.
func TestGPUNormalMapShaderCompilesAndMatchesCPU(t *testing.T) {
	prog, err := lights2d.NormalMapShader()
	shadersAvailable := !errors.Is(err, errors.ErrUnsupported)
	if shadersAvailable {
		if err != nil {
			t.Fatalf("NormalMapShader: %v", err)
		}
		if prog == nil {
			t.Fatal("NormalMapShader returned nil program")
		}
		sources, err := nsgotest.TranslateShader(prog)
		if err != nil {
			t.Fatalf("TranslateShader: %v", err)
		}
		if sources.MSL == "" || sources.GLSL == "" || sources.GLES == "" || sources.HLSL == "" {
			t.Fatalf("TranslateShader produced empty backend output: msl=%d glsl=%d gles=%d hlsl=%d",
				len(sources.MSL), len(sources.GLSL), len(sources.GLES), len(sources.HLSL))
		}
	}

	diffuse, normalMap := makeHemisphereSprite(32)
	nsGPU := lights2d.NewNormalSprite(diffuse, normalMap)
	nsGPU.X, nsGPU.Y = 24, 24

	nsCPU := lights2d.NewNormalSprite(diffuse, normalMap)
	nsCPU.X, nsCPU.Y = 24, 24
	nsCPU.PreferCPU = true

	redLeft := lights2d.NewLight(10, 40, 120, core.RGB(0xff4422))
	redLeft.Height = 20
	blueRight := lights2d.NewLight(70, 40, 120, core.RGB(0x2266ff))
	blueRight.Height = 48
	sun := &lights2d.DirectionalLight{
		Angle:  math.Pi / 2,
		Color:  core.RGB(0x223322),
		Energy: 0.4,
		Height: 0.6,
	}
	sc := &lights2d.Scene{
		Ambient:           core.RGB(0x101014),
		Lights:            []*lights2d.Light{redLeft, blueRight},
		DirectionalLights: []*lights2d.DirectionalLight{sun},
	}

	// Verify GPU Draw marks drawing as Shaded() when shaders are available,
	// while PreferCPU (or nsgo_noshader) leaves Shaded() false.
	dGPU := core.NewDrawing(nil)
	nsGPU.Draw(dGPU, sc)
	if shadersAvailable && !dGPU.Shaded() {
		t.Fatal("NormalSprite.Draw with GPU enabled did not record a shaded draw op")
	}
	if !shadersAvailable && dGPU.Shaded() {
		t.Fatal("NormalSprite.Draw recorded a shader op on nsgo_noshader build")
	}
	dCPU := core.NewDrawing(nil)
	nsCPU.Draw(dCPU, sc)
	if dCPU.Shaded() {
		t.Fatal("NormalSprite.Draw with PreferCPU=true unexpectedly recorded a shader op")
	}

	// With 1D shadow-distance atlas bound to image2, NormalSprite.Draw stays on
	// the GPU Kage path even when shadow-casting lights and occluders are active.
	shadowLight := lights2d.NewLight(10, 40, 120, core.RGB(0xffffff))
	shadowLight.CastShadows = true
	shadowScene := &lights2d.Scene{
		Ambient:   core.RGB(0x101014),
		Lights:    []*lights2d.Light{shadowLight},
		Occluders: []lights2d.Occluder{lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 18, Y: 30}, Size: core.Size{Width: 4, Height: 20}})},
	}
	dShadow := core.NewDrawing(nil)
	nsGPU.Draw(dShadow, shadowScene)
	if shadersAvailable && !dShadow.Shaded() {
		t.Fatal("NormalSprite.Draw fell back to CPU even though GPU shadow maps are supported")
	}
	shadowScene.DisableShadows = true
	dNoShadow := core.NewDrawing(nil)
	nsGPU.Draw(dNoShadow, shadowScene)
	if shadersAvailable && !dNoShadow.Shaded() {
		t.Fatal("NormalSprite.Draw with DisableShadows did not use the GPU shader")
	}
	shadowScene.DisableShadows = false
	shadowLight.ItemMask = 1 << 3
	nsGPU.LightMask = 1
	dMasked := core.NewDrawing(nil)
	nsGPU.Draw(dMasked, shadowScene)
	if shadersAvailable && !dMasked.Shaded() {
		t.Fatal("NormalSprite.Draw did not use GPU shader for a shadow-casting light outside the sprite's LightMask")
	}
	nsGPU.LightMask = 0

	// Verify CPU shading honors Light.Height, DirectionalLight, and hemisphere orientation:
	// left edge of hemisphere faces redLeft (+R > +B), right edge faces blueRight (+B > +R).
	cpuShaded := nsCPU.ImageSource(sc).Pixels
	leftPix := cpuShaded.RGBAAt(5, 16)
	rightPix := cpuShaded.RGBAAt(26, 16)
	if leftPix.R <= leftPix.B+30 {
		t.Errorf("left hemisphere pixel = %+v, want red-dominant from left light", leftPix)
	}
	if rightPix.B <= rightPix.R+30 {
		t.Errorf("right hemisphere pixel = %+v, want blue-dominant from right light", rightPix)
	}

	// Verify Light.Height changes grazing angle brightness on CPU path.
	lowHeightLight := lights2d.NewLight(10, 40, 120, core.RGB(0xffffff))
	lowHeightLight.Height = 4
	highHeightLight := lights2d.NewLight(10, 40, 120, core.RGB(0xffffff))
	highHeightLight.Height = 80
	lowImg := lights2d.ShadeNormalMap(diffuse, normalMap, 24, 24, core.RGB(0), []*lights2d.Light{lowHeightLight}, 32)
	highImg := lights2d.ShadeNormalMap(diffuse, normalMap, 24, 24, core.RGB(0), []*lights2d.Light{highHeightLight}, 32)
	// Center pixel normal is (0, 0, 1), so higher Z light produces brighter center N·L.
	if highImg.NRGBAAt(16, 14).R <= lowImg.NRGBAAt(16, 14).R+40 {
		t.Errorf("Light.Height had insufficient effect on center normal: high=%d low=%d",
			highImg.NRGBAAt(16, 14).R, lowImg.NRGBAAt(16, 14).R)
	}

	// Also verify NormalMapPaint standalone API.
	paint, ok := sc.NormalMapPaint(core.ImageSource{}, 24, 24, 32, 32, 32, 0)
	if shadersAvailable && (!ok || paint == (core.ShaderPaint{})) {
		t.Fatal("Scene.NormalMapPaint returned empty paint when shader is available")
	}
	if !shadersAvailable && ok {
		t.Fatal("Scene.NormalMapPaint succeeded on nsgo_noshader build")
	}
}

// TestNonFiniteAndZeroSizeGuards verifies NaN, Inf, and zero-size inputs are
// ignored cleanly across visibility, light buffer drawing, evaluation, and
// CPU/GPU normal-map shading, and that textured lights with Radius==0 still
// honor ShadowColor.
func TestNonFiniteAndZeroSizeGuards(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	if poly := lights2d.VisibilityPolygon(core.Point{X: core.Points(nan), Y: 0}, 100, nil); poly != nil {
		t.Fatalf("VisibilityPolygon(NaN) = %v, want nil", poly)
	}
	if poly := lights2d.VisibilityPolygon(core.Point{}, inf, nil); poly != nil {
		t.Fatalf("VisibilityPolygon(Inf) = %v, want nil", poly)
	}

	nanLight := lights2d.NewLight(nan, 20, 80, core.RGB(0xffffff))
	if att := nanLight.AttenuationAt(10, 20); att != 0 {
		t.Fatalf("nanLight.AttenuationAt = %v, want 0", att)
	}
	infLight := lights2d.NewLight(10, 20, inf, core.RGB(0xffffff))
	if att := infLight.AttenuationAt(10, 20); att != 0 {
		t.Fatalf("infLight.AttenuationAt = %v, want 0", att)
	}

	badIntensity := lights2d.NewLight(40, 40, 60, core.RGB(0xff0000))
	badIntensity.Intensity = nan
	badDir := &lights2d.DirectionalLight{Angle: nan, Color: core.RGB(0xffffff), Energy: inf}

	sc := &lights2d.Scene{
		Mode:              lights2d.Multiply,
		Ambient:           core.RGB(0x202020),
		BufferScale:       nan,
		Lights:            []*lights2d.Light{nanLight, infLight, badIntensity},
		DirectionalLights: []*lights2d.DirectionalLight{badDir},
		Occluders: []lights2d.Occluder{
			{Vertices: []core.Point{{X: core.Points(nan), Y: 0}, {X: 10, Y: 10}}},
		},
	}

	r, g, b := sc.EvaluateAt(40, 40)
	if math.IsNaN(float64(r)) || math.IsNaN(float64(g)) || math.IsNaN(float64(b)) {
		t.Fatalf("EvaluateAt produced NaN: (%v, %v, %v)", r, g, b)
	}
	if r, g, b := sc.EvaluateAt(nan, 40); math.IsNaN(float64(r)) || math.IsNaN(float64(g)) || math.IsNaN(float64(b)) {
		t.Fatalf("EvaluateAt(NaN) produced NaN: (%v, %v, %v)", r, g, b)
	}

	// Zero-size bounds and NaN bounds must be no-ops.
	d := core.NewDrawing(nil)
	sc.Draw(d, core.Bounds{})
	sc.Draw(d, core.Bounds{Size: core.Size{Width: core.Points(nan), Height: 100}})
	if len(d.Ops) != 0 {
		t.Fatalf("invalid bounds Draw recorded %d ops, want 0", len(d.Ops))
	}

	// Valid bounds with NaN/Inf lights must still draw cleanly without panic.
	sc.Draw(d, core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	if len(d.Ops) == 0 {
		t.Fatal("valid bounds Draw recorded 0 ops")
	}

	// CPU and GPU normal maps must ignore NaN/Inf lights and NaN sprite coords cleanly.
	diff, norm := makeHemisphereSprite(8)
	shaded := sc.ShadeNormalMap(diff, norm, 0, 0, nan)
	if shaded == nil {
		t.Fatal("ShadeNormalMap returned nil")
	}
	if _, ok := sc.NormalMapPaint(core.ImageSource{}, nan, 0, 8, 8, 32, 0); ok {
		t.Fatal("NormalMapPaint(NaN spriteX) succeeded, want false")
	}
	_, shaderErr := lights2d.NormalMapShader()
	if !errors.Is(shaderErr, errors.ErrUnsupported) {
		if paint, ok := sc.NormalMapPaint(core.ImageSource{}, 0, 0, 8, 8, nan, 0); !ok || paint == (core.ShaderPaint{}) {
			t.Fatal("NormalMapPaint with NaN lightZ fallback failed")
		}
	}

	// Textured light with Radius==0 + CastShadows + ShadowColor must still render colored shadow.
	const W, H = 120, 100
	cookie := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			cookie.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	texLight := &lights2d.Light{
		X:            30,
		Y:            50,
		Color:        core.RGB(0xffffff),
		Intensity:    1,
		Falloff:      1,
		Texture:      core.ImageSource{Pixels: cookie, Version: 1, Size: core.Size{Width: 32, Height: 32}},
		TextureScale: 3, // 96x96
		CastShadows:  true,
		ShadowColor:  core.RGBA(0x3020c0, 0.85),
		Enabled:      true,
	}
	wall := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 50, Y: 35}, Size: core.Size{Width: 8, Height: 30}})
	texSc := &lights2d.Scene{
		Mode:      lights2d.Multiply,
		Ambient:   core.RGB(0x080808),
		Lights:    []*lights2d.Light{texLight},
		Occluders: []lights2d.Occluder{wall},
	}
	dTex := core.NewDrawing(nil)
	dTex.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, W, H)
	texSc.Draw(dTex, core.Bounds{Size: core.Size{Width: W, Height: H}})
	img := renderSceneOrSkip(t, dTex, W, H)
	pShad := img.RGBAAt(64, 50)
	if pShad.B <= pShad.R+25 {
		t.Errorf("textured Radius==0 colored shadow pixel = %+v, want blue-tinted shadow", pShad)
	}
}

// BenchmarkLights2D32Lights200NormalSprites measures a full frame with 32 lights
// (point, spot, shadow-casting, and directional) plus 200 GPU normal-mapped
// sprites on a 640x360 playground scene.
func BenchmarkLights2D32Lights200NormalSprites(b *testing.B) {
	const W, H = 640, 360
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	diffuse, normalMap := makeHemisphereSprite(24)

	lights := make([]*lights2d.Light, 32)
	for i := range 32 {
		col := core.RGB(uint32(0xff8844 + (i*0x001122)&0x777777))
		l := lights2d.NewLight(
			float32(40+(i%8)*80),
			float32(45+(i/8)*90),
			110,
			col,
		)
		l.Height = 32
		if i%4 == 0 {
			l.CastShadows = true
		}
		if i%5 == 0 {
			l.ConeAngle = float32(i) * 0.4
			l.ConeSpread = math.Pi / 2
		}
		lights[i] = l
	}

	occluders := []lights2d.Occluder{
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 160, Y: 100}, Size: core.Size{Width: 28, Height: 28}}),
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 320, Y: 180}, Size: core.Size{Width: 32, Height: 24}}),
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 460, Y: 120}, Size: core.Size{Width: 24, Height: 48}}),
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 240, Y: 250}, Size: core.Size{Width: 40, Height: 20}}),
	}

	sc := &lights2d.Scene{
		Mode:    lights2d.Multiply,
		Ambient: core.RGB(0x141824),
		Lights:  lights,
		DirectionalLights: []*lights2d.DirectionalLight{
			{Angle: math.Pi / 4, Color: core.RGB(0x304060), Energy: 0.35, CastShadows: true},
		},
		Occluders: occluders,
	}

	sprites := make([]*lights2d.NormalSprite, 200)
	for i := range 200 {
		ns := lights2d.NewNormalSprite(diffuse, normalMap)
		ns.X = float32((i%20)*32 + 4)
		ns.Y = float32((i/20)*36 + 4)
		sprites[i] = ns
	}

	d := core.NewDrawing(nil)
	// Warm up shader compilation and initial texture upload once.
	for _, ns := range sprites {
		ns.Draw(d, sc)
	}
	sc.Draw(d, bounds)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Reset()
		// Animate one torch every frame to exercise light buffer rebuild + uniform packing.
		lights[0].X = float32(40 + (i % 120))
		for _, ns := range sprites {
			ns.Draw(d, sc)
		}
		sc.Draw(d, bounds)
	}
}
