package gamewidget_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var (
	windowlessCanvasShaderOnce sync.Once
	windowlessCanvasShaderOK   bool
	windowlessCanvasShaderErr  error
)

// supportsWindowlessCanvasShaders probes whether nsgotest.Render executes Kage DrawShader ops on this OS.
// Workaround for https://github.com/nsgo-dev/nsgo/issues/3447: macOS executes DrawShader in nsgotest.Render,
// while Linux/Windows windowless rendering leaves canvas shaders unset.
func supportsWindowlessCanvasShaders(t *testing.T) bool {
	t.Helper()
	windowlessCanvasShaderOnce.Do(func() {
		prog, err := core.CompileShader(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(1, 0, 0, 1)
}
`)
		if err != nil {
			if errors.Is(err, errors.ErrUnsupported) {
				return
			}
			windowlessCanvasShaderErr = err
			return
		}
		d := &core.Drawing{}
		d.DrawShader(prog.Paint(nil), 0, 0, 4, 4)
		img, err := nsgotest.Render(d, core.Size{Width: 4, Height: 4}, 1)
		if err != nil {
			if !errors.Is(err, nsgotest.ErrNoPlayer) {
				windowlessCanvasShaderErr = err
			}
			return
		}
		c := img.RGBAAt(2, 2)
		windowlessCanvasShaderOK = c.R > 200 && c.A > 200
	})
	if windowlessCanvasShaderErr != nil {
		t.Fatalf("probe windowless canvas shader support: %v", windowlessCanvasShaderErr)
	}
	if !windowlessCanvasShaderOK && runtime.GOOS == "darwin" {
		if _, err := gamewidget.PresetShader(gamewidget.PresetSheenSweep); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatal("nsgotest.Render failed to execute DrawShader on macOS")
		}
	}
	return windowlessCanvasShaderOK
}

func shadersCompiled(t *testing.T) bool {
	t.Helper()
	_, err := gamewidget.PresetShader(gamewidget.PresetSheenSweep)
	if errors.Is(err, errors.ErrUnsupported) {
		return false
	}
	if err != nil {
		t.Fatalf("PresetShader(sheen_sweep): %v", err)
	}
	return true
}

func makeSolidImage(w, h int, c color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return core.ImageSource{
		Pixels:  img,
		Version: 1,
		Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func makeGradientNoiseImage(w, h int) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8((x * 255) / max(w-1, 1))
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return core.ImageSource{
		Pixels:  img,
		Version: 1,
		Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func countDrawOps(d *core.Drawing) (drawShaders, shadedImages, plainImages, saves, restores int) {
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawShader:
			drawShaders++
		case core.DrawImage:
			if op.Shader != (core.ShaderPaint{}) {
				shadedImages++
			} else {
				plainImages++
			}
		case core.DrawSave:
			saves++
		case core.DrawRestore:
			restores++
		}
	}
	return
}

func TestBuiltinShaderPresetsCompile(t *testing.T) {
	presets := gamewidget.UIMaterialPresets()
	if len(presets) != 5 {
		t.Fatalf("UIMaterialPresets count = %d, want 5", len(presets))
	}
	for _, preset := range presets {
		src, ok := gamewidget.PresetShaderSource(preset)
		if !ok || src == "" {
			t.Fatalf("PresetShaderSource(%q) missing", preset)
		}
		_, compileErr := core.CompileShader(src)
		prog, err := gamewidget.PresetShader(preset)
		if errors.Is(compileErr, errors.ErrUnsupported) {
			if prog != nil || !errors.Is(err, errors.ErrUnsupported) {
				t.Fatalf("nsgo_noshader PresetShader(%q) = (%v, %v), want (nil, ErrUnsupported)", preset, prog, err)
			}
			continue
		}
		if compileErr != nil {
			t.Fatalf("core.CompileShader(%q): %v", preset, compileErr)
		}
		if err != nil || prog == nil {
			t.Fatalf("PresetShader(%q) = (%v, %v)", preset, prog, err)
		}
	}
}

func TestStyleBoxShaderOpsAndFallback(t *testing.T) {
	bounds := core.Bounds{Origin: core.Point{X: 10, Y: 20}, Size: core.Size{Width: 80, Height: 40}}

	// Procedural DrawShader with Padding and ClipRadius.
	mat := gamewidget.NeonGlowBorder(core.Uniforms{"Time": 0.5})
	mat.Padding = core.All(6)
	mat.ClipRadius = gamewidget.UniformCorners(8)
	box := &gamewidget.StyleBox{
		Kind:        gamewidget.StyleBoxShader,
		Fill:        core.RGB(0x182436),
		BorderColor: core.RGB(0x38bdf8),
		BorderWidth: core.All(2),
		Radius:      gamewidget.UniformCorners(6),
		Material:    mat,
	}

	d := &core.Drawing{}
	box.Draw(d, bounds)
	// Subsequent image draw after StyleBox.Draw must remain unshaded.
	sprite := makeSolidImage(8, 8, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	d.DrawImageIn(sprite, 0, 0, 8, 8)

	if shadersCompiled(t) {
		drawShaders, shadedImages, plainImages, saves, restores := countDrawOps(d)
		if drawShaders != 1 || shadedImages != 0 || plainImages != 1 {
			t.Fatalf("StyleBoxShader fill ops: drawShaders=%d shadedImages=%d plainImages=%d, want 1/0/1", drawShaders, shadedImages, plainImages)
		}
		if saves != restores || saves == 0 {
			t.Fatalf("unbalanced Save/Restore: saves=%d restores=%d", saves, restores)
		}
		var shaderOp core.DrawOp
		for _, op := range d.Ops {
			if op.Kind == core.DrawShader {
				shaderOp = op
				break
			}
		}
		if shaderOp.X != 4 || shaderOp.Y != 14 || shaderOp.W != 92 || shaderOp.H != 52 {
			t.Fatalf("expanded DrawShader rect = (%v,%v,%v,%v), want (4,14,92,52)", shaderOp.X, shaderOp.Y, shaderOp.W, shaderOp.H)
		}

		// StyleBoxShader with NineSlice auto-switches to SetShader/ClearShader.
		imgBox := &gamewidget.StyleBox{
			Kind: gamewidget.StyleBoxShader,
			Image: gamewidget.NineSlice{
				Image: sprite,
				Src:   core.Bounds{Size: core.Size{Width: 8, Height: 8}},
				Left:  2, Top: 2, Right: 2, Bottom: 2,
			},
			Material: gamewidget.SheenSweep(core.Uniforms{"Time": 0.4}),
		}
		dImg := &core.Drawing{}
		imgBox.Draw(dImg, bounds)
		dImg.DrawImageIn(sprite, 0, 0, 8, 8)
		drawShaders, shadedImages, plainImages, saves, restores = countDrawOps(dImg)
		if drawShaders != 0 || shadedImages == 0 || plainImages != 1 {
			t.Fatalf("StyleBoxShader nine-slice ops: drawShaders=%d shadedImages=%d plainImages=%d, want 0/>0/1", drawShaders, shadedImages, plainImages)
		}
		if saves != restores {
			t.Fatalf("unbalanced Save/Restore on nine-slice StyleBoxShader: saves=%d restores=%d", saves, restores)
		}
	} else if d.Shaded() {
		t.Fatal("nsgo_noshader StyleBoxShader must fall back cleanly without shading")
	}

	// Fallback when Material is disabled draws flat Fill/Border and emits zero shader ops.
	mat.Disabled = true
	dFallback := &core.Drawing{}
	box.Draw(dFallback, bounds)
	drawShaders, shadedImages, _, saves, restores := countDrawOps(dFallback)
	if drawShaders != 0 || shadedImages != 0 || saves != restores {
		t.Fatalf("disabled StyleBoxShader emitted shaders: drawShaders=%d shadedImages=%d saves=%d restores=%d", drawShaders, shadedImages, saves, restores)
	}
	fbImg := gametest.RenderOps(110, 80, dFallback, gametest.RenderOptions{Background: color.RGBA{A: 255}})
	if got := fbImg.RGBAAt(50, 40); got != (color.RGBA{R: 0x18, G: 0x24, B: 0x36, A: 255}) {
		t.Fatalf("StyleBoxShader fallback center pixel = %v, want flat fill #182436", got)
	}

	// StyleBoxShader with nil Program (simulating nsgo_noshader) falls back to FallbackColor.
	nilProgBox := &gamewidget.StyleBox{
		Kind:     gamewidget.StyleBoxShader,
		Material: &gamewidget.UIMaterial{FallbackColor: core.RGB(0x22c55e)},
	}
	dNil := &core.Drawing{}
	nilProgBox.Draw(dNil, bounds)
	if dNil.Shaded() {
		t.Fatal("nil-program StyleBoxShader must not mark drawing as shaded")
	}
	nilImg := gametest.RenderOps(110, 80, dNil, gametest.RenderOptions{Background: color.RGBA{A: 255}})
	if got := nilImg.RGBAAt(50, 40); got != (color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 255}) {
		t.Fatalf("nil-program StyleBoxShader fallback pixel = %v, want #22c55e", got)
	}
}

func TestWidgetMaterialsEmitOpsAndRestoreState(t *testing.T) {
	sprite := makeSolidImage(16, 16, color.RGBA{R: 100, G: 180, B: 240, A: 255})
	ns := &gamewidget.NineSlice{
		Image: sprite,
		Src:   core.Bounds{Size: core.Size{Width: 16, Height: 16}},
		Left:  4, Top: 4, Right: 4, Bottom: 4,
	}

	panel := &gamewidget.Panel{
		Width:    80,
		Height:   40,
		Material: gamewidget.NeonGlowBorder(),
	}
	btn := &gamewidget.Button{
		Text:     "Go",
		Width:    80,
		Height:   32,
		Material: gamewidget.SheenSweep(),
	}
	bar := &gamewidget.ProgressBar{
		Min:      0,
		Max:      100,
		Value:    60,
		Width:    100,
		Height:   16,
		Material: gamewidget.SheenSweep(),
	}
	imgProg := &gamewidget.ImageProgress{
		Min:      0,
		Max:      1,
		Value:    0.75,
		Progress: ns,
		Width:    48,
		Height:   48,
		Material: gamewidget.RadialCooldownGlow(),
	}
	imgW := &gamewidget.Image{
		Image:    sprite,
		HasImage: true,
		Width:    32,
		Height:   32,
		Material: gamewidget.ChromaticGlitch(),
	}
	rect := &gamewidget.ColorRect{
		Color:    core.RGB(0xef4444),
		Width:    40,
		Height:   20,
		Material: gamewidget.Dissolve(core.Uniforms{"Progress": 0.4}),
	}

	root := gamewidget.NewRoot(&gamewidget.VBox{
		Spacing:  4,
		Children: []gamewidget.Widget{panel, btn, bar, imgProg, imgW, rect},
	})
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 200, Height: 260}})
	d.DrawImageIn(sprite, 0, 0, 8, 8)

	drawShaders, shadedImages, plainImages, saves, restores := countDrawOps(d)
	if shadersCompiled(t) {
		if drawShaders != 4 {
			t.Fatalf("DrawShader ops = %d, want 4 (Panel, Button, ProgressBar, ColorRect)", drawShaders)
		}
		if shadedImages < 2 {
			t.Fatalf("shaded image ops = %d, want >= 2 (ImageProgress NineSlice + Image)", shadedImages)
		}
		if plainImages != 1 {
			t.Fatalf("trailing plain image ops = %d, want 1 (state must be restored cleanly)", plainImages)
		}
	} else if d.Shaded() {
		t.Fatal("nsgo_noshader widgets must not mark drawing as shaded")
	}
	if saves != restores {
		t.Fatalf("unbalanced Save/Restore: saves=%d restores=%d", saves, restores)
	}

	// Theme.DisableShaders forces clean flat/image fallback across the entire tree.
	th := gamewidget.DefaultTheme()
	th.DisableShaders = true
	root.Theme = &th
	dDisabled := &core.Drawing{}
	root.Draw(dDisabled, core.Bounds{Size: core.Size{Width: 200, Height: 260}})
	if dDisabled.Shaded() {
		t.Fatal("Theme.DisableShaders must suppress all shader ops")
	}
	fb := gametest.RenderOps(200, 260, dDisabled, gametest.RenderOptions{Background: color.RGBA{A: 255}})
	rc := rect.Bounds()
	cx, cy := int(rc.Origin.X+rc.Size.Width/2), int(rc.Origin.Y+rc.Size.Height/2)
	if got := fb.RGBAAt(cx, cy); got != (color.RGBA{R: 0xef, G: 0x44, B: 0x44, A: 255}) {
		t.Fatalf("ColorRect fallback pixel = %v, want #ef4444", got)
	}
}

func TestUIMaterialAnimatedNodeBindsSlot(t *testing.T) {
	if !shadersCompiled(t) {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	var drawSlots int
	var shaded bool
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock := core.NewAnimatedValue(cx, 0)
		box := &gamewidget.ColorRect{
			Width:    60,
			Height:   30,
			Material: gamewidget.SheenSweep(core.Uniforms{"Time": clock}),
		}
		root := gamewidget.NewRoot(box)
		return core.Canvas{
			Style: core.Style{Width: core.Pt(60), Height: core.Pt(30)},
			Draw: func(d *core.Drawing, sz core.Size) {
				root.Draw(d, core.Bounds{Size: sz})
				drawSlots = len(d.Slots)
				shaded = d.Shaded()
			},
		}
	}, nsgotest.Size(60, 30))

	if !shaded {
		t.Fatal("animated UIMaterial did not mark Drawing as shaded")
	}
	if drawSlots != 1 {
		t.Fatalf("animated UIMaterial bound %d Drawing.Slots, want 1 (Time AnimatedValue)", drawSlots)
	}
}

func TestPresetShadersRenderDistinctPixels(t *testing.T) {
	if !supportsWindowlessCanvasShaders(t) {
		t.Skip("windowless nsgotest.Render canvas shaders unavailable on this platform")
	}
	const W, H = 64, 64
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}
	renderMat := func(m *gamewidget.UIMaterial) *image.RGBA {
		d := &core.Drawing{}
		if !m.Draw(d, bounds) {
			t.Fatal("UIMaterial.Draw returned false")
		}
		img, err := nsgotest.Render(d, core.Size{Width: W, Height: H}, 1)
		if err != nil {
			t.Fatalf("nsgotest.Render: %v", err)
		}
		return img
	}

	// 1. SheenSweep: at Time=0.5, Speed=1.0 -> center=0.0 (passes through UV (0.5, 0.5)), brighter than corner.
	sheenImg := renderMat(gamewidget.SheenSweep(core.Uniforms{
		"Time":       0.5,
		"Speed":      1.0,
		"Angle":      0.0,
		"Width":      0.2,
		"Intensity":  1.0,
		"BaseColor":  core.RGB(0x102030),
		"SheenColor": core.RGB(0xffffff),
	}))
	center := sheenImg.RGBAAt(32, 32)
	far := sheenImg.RGBAAt(4, 32)
	if int(center.R) <= int(far.R)+100 {
		t.Errorf("SheenSweep center=%v should be much brighter than off-band pixel=%v", center, far)
	}

	// 2. NeonGlowBorder: border pixel glows brightly with cyan while deep interior stays dark base color.
	neonImg := renderMat(gamewidget.NeonGlowBorder(core.Uniforms{
		"Time":           0.0,
		"BaseColor":      core.RGB(0x0a1020),
		"GlowColor":      core.RGB(0x00ffff),
		"SecondaryColor": core.RGBA(0x00ffff, 0),
		"BorderWidth":    3.0,
		"GlowRadius":     6.0,
		"CornerRadius":   6.0,
		"Intensity":      1.4,
	}))
	edgePx := neonImg.RGBAAt(32, 2)
	midPx := neonImg.RGBAAt(32, 32)
	if int(edgePx.G) <= int(midPx.G)+120 || int(edgePx.B) <= int(midPx.B)+120 {
		t.Errorf("NeonGlowBorder edge=%v should glow cyan brighter than interior=%v", edgePx, midPx)
	}

	// 3. Dissolve with horizontal gradient noise texture: left dissolved (transparent), middle orange burn edge, right intact blue.
	dissolveMat := gamewidget.Dissolve(core.Uniforms{
		"Progress":  0.4,
		"EdgeWidth": 0.15,
		"EdgeColor": core.RGB(0xff6600),
		"BaseColor": core.RGB(0x1040c0),
	})
	dissolveMat.Images = []core.ImageSource{makeGradientNoiseImage(W, H)}
	disImg := renderMat(dissolveMat)
	leftPx := disImg.RGBAAt(6, 32)
	burnPx := disImg.RGBAAt(30, 32)
	rightPx := disImg.RGBAAt(58, 32)
	if leftPx.A != 0 {
		t.Errorf("Dissolve left pixel=%v should be eroded (A==0)", leftPx)
	}
	if burnPx.A < 200 || burnPx.R <= burnPx.B {
		t.Errorf("Dissolve edge pixel=%v should show orange burn edge (R > B)", burnPx)
	}
	if rightPx.A < 200 || rightPx.B <= rightPx.R+80 {
		t.Errorf("Dissolve intact right pixel=%v should preserve blue BaseColor", rightPx)
	}

	// 4. ChromaticGlitch in SetShader mode over a white center stripe on transparent background shifts R vs B horizontally.
	stripe := image.NewRGBA(image.Rect(0, 0, W, H))
	for y := 8; y < H-8; y++ {
		for x := 24; x < 40; x++ {
			stripe.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	glitchWidget := &gamewidget.Image{
		Image:    core.ImageSource{Pixels: stripe, Version: 1, Size: core.Size{Width: W, Height: H}},
		HasImage: true,
		Width:    W,
		Height:   H,
		Material: gamewidget.ChromaticGlitch(core.Uniforms{
			"Time":      0.25,
			"Intensity": 1.0,
			"Shift":     6.0,
			"Scanlines": 8.0,
		}),
	}
	root := gamewidget.NewRoot(glitchWidget)
	dGlitch := &core.Drawing{}
	root.Draw(dGlitch, bounds)
	glitchImg, err := nsgotest.Render(dGlitch, core.Size{Width: W, Height: H}, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render ChromaticGlitch: %v", err)
	}
	foundSplit := false
	for y := 10; y < H-10 && !foundSplit; y++ {
		for x := 14; x < 50; x++ {
			px := glitchImg.RGBAAt(x, y)
			if px.A > 0 && absDiffU8(px.R, px.B) > 80 {
				foundSplit = true
				break
			}
		}
	}
	if !foundSplit {
		t.Error("ChromaticGlitch SetShader produced no horizontal RGB channel separation")
	}

	// 5. RadialCooldownGlow at Progress=0.5 clockwise from 12 o'clock (-pi/2): right half ready (bright), left half darkened cooldown.
	radialImg := renderMat(gamewidget.RadialCooldownGlow(core.Uniforms{
		"Progress":      0.5,
		"Time":          0.0,
		"StartAngle":    -math.Pi / 2,
		"Clockwise":     true,
		"BaseColor":     core.RGB(0x40c080),
		"CooldownColor": core.RGBA(0x000000, 0.85),
		"GlowColor":     core.RGB(0x38bdf8),
		"EdgeWidth":     0.05,
		"Intensity":     1.0,
	}))
	readyPx := radialImg.RGBAAt(52, 32)
	coolPx := radialImg.RGBAAt(12, 32)
	if int(readyPx.G) <= int(coolPx.G)+80 {
		t.Errorf("RadialCooldownGlow ready side=%v should be much brighter than cooldown side=%v", readyPx, coolPx)
	}
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestScreenMaterialRoundTripValidationAndBuild(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "materials.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gamewidget.ParseScreen(data)
	if err != nil {
		t.Fatalf("ParseScreen(materials.screen.yaml): %v", err)
	}
	encoded, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen(materials.screen.yaml): %v", err)
	}
	if !bytes.Equal(encoded, data) {
		t.Fatalf("materials.screen.yaml round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, data)
	}

	// Clone must deep-copy material uniforms and textures.
	cloned := doc.Clone()
	cloned.Nodes[0].Material.Uniforms["time"] = 99.0
	if doc.Nodes[0].Material.Uniforms["time"] == 99.0 {
		t.Fatal("ScreenDoc.Clone shared Material.Uniforms map")
	}

	// BuildScreen wires preset materials and textures cleanly.
	noise := makeGradientNoiseImage(8, 8)
	icon := makeSolidImage(16, 16, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Sprites: func(path, _ string) (core.ImageSource, core.Bounds, bool) {
			if path == "art/ui/noise.png" {
				return noise, core.Bounds{Size: core.Size{Width: 8, Height: 8}}, true
			}
			return icon, core.Bounds{Size: core.Size{Width: 16, Height: 16}}, true
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	if m := built.Material("card_panel"); m == nil || m.Preset != gamewidget.PresetNeonGlowBorder {
		t.Fatalf("card_panel material = %+v", m)
	}
	if m := built.Material("dissolve_bar"); m == nil || len(m.Images) != 1 {
		t.Fatalf("dissolve_bar material = %+v, want 1 auxiliary noise texture", m)
	}
	d := &core.Drawing{}
	built.Draw(d, core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	drawShaders, shadedImages, _, saves, restores := countDrawOps(d)
	if shadersCompiled(t) {
		if drawShaders < 3 || shadedImages < 1 || saves != restores {
			t.Fatalf("built screen shader ops: drawShaders=%d shadedImages=%d saves=%d restores=%d", drawShaders, shadedImages, saves, restores)
		}
	} else if saves != restores || d.Shaded() {
		t.Fatalf("nsgo_noshader built screen: shaded=%v saves=%d restores=%d", d.Shaded(), saves, restores)
	}

	// Strict YAML validation refusals.
	invalid := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown field in material",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      bogus: 1\n",
			want: "bogus",
		},
		{
			name: "missing preset and shader",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      mode: fill\n",
			want: "either preset or shader",
		},
		{
			name: "both preset and shader",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      shader: custom.kage\n",
			want: "cannot set both",
		},
		{
			name: "unknown preset",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: rainbow_pulse\n",
			want: "unknown preset",
		},
		{
			name: "unknown preset uniform",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        bogusUniform: 1.0\n",
			want: "unknown uniform",
		},
		{
			name: "mismatched float uniform (string)",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        width: wide\n",
			want: "expects a finite number",
		},
		{
			name: "mismatched float uniform (bool)",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        intensity: true\n",
			want: "expects a finite number",
		},
		{
			name: "mismatched color uniform (number)",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        sheenColor: 123\n",
			want: "expects a CSS color string",
		},
		{
			name: "invalid color uniform string",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        baseColor: notacolor\n",
			want: "invalid color",
		},
		{
			name: "mismatched bool uniform (int)",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: radial_cooldown_glow\n      uniforms:\n        clockwise: 1\n",
			want: "expects a boolean",
		},
		{
			name: "out-of-range dissolve progress",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: dissolve\n      uniforms:\n        progress: 1.5\n",
			want: "must be <= 1",
		},
		{
			name: "non-positive sheen width",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      uniforms:\n        width: 0\n",
			want: "must be > 0",
		},
		{
			name: "unsupported node type",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: label\n    material:\n      preset: sheen_sweep\n",
			want: "does not support material",
		},
		{
			name: "invalid material mode",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: sheen_sweep\n      mode: blend\n",
			want: "unknown mode",
		},
		{
			name: "invalid texture path",
			yaml: "version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: color_rect\n    material:\n      preset: dissolve\n      textures:\n        - ../escape.png\n",
			want: "invalid path",
		},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := gamewidget.ParseScreen([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("ParseScreen accepted invalid YAML:\n%s", tc.yaml)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
		})
	}
}

func TestScreenMaterialCustomShaderAndV2Override(t *testing.T) {
	customProg, err := core.CompileShader(`package main

var Tint vec4
var Scale float

func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(Tint.rgb*Tint.a*clamp(Scale, 0, 1), Tint.a)
}
`)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}
	fsys := fstest.MapFS{
		"part.screen.yaml": &fstest.MapFile{
			Data: []byte("version: 1\ndesignWidth: 200\ndesignHeight: 100\nnodes:\n  - id: card\n    type: color_rect\n    width: 100\n    height: 40\n"),
		},
	}
	hostYAML := `version: 2
designWidth: 640
designHeight: 360
nodes:
  - id: panel
    screen: part.screen.yaml
    overrides:
      card:
        material:
          shader: shaders/custom.kage
          uniforms:
            Tint: '#22c55e'
            Scale: 0.75
`
	doc, err := gamewidget.ParseScreen([]byte(hostYAML))
	if err != nil {
		t.Fatalf("ParseScreen v2 override: %v", err)
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{
		Shaders: func(name string) (*core.ShaderProgram, error) {
			if name == "shaders/custom.kage" {
				return customProg, nil
			}
			return nil, errors.New("not found")
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen custom shader: %v", err)
	}
	if m := built.Material("panel/card"); m == nil || m.Program != customProg {
		t.Fatalf("panel/card material = %+v, want customProg", m)
	}

	// Mismatched uniform lane count on custom shader is refused by BuildScreen.
	badDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 320
designHeight: 180
nodes:
  - id: card
    type: color_rect
    width: 60
    height: 30
    material:
      shader: shaders/custom.kage
      uniforms:
        Scale: '#22c55e'
`))
	if err != nil {
		t.Fatalf("ParseScreen custom bad lane: %v", err)
	}
	if _, err := gamewidget.BuildScreen(badDoc, gamewidget.ScreenBuildOptions{
		Shaders: func(string) (*core.ShaderProgram, error) { return customProg, nil },
	}); err == nil || !strings.Contains(err.Error(), "expects 1 lanes") {
		t.Fatalf("BuildScreen bad lane error = %v, want lane mismatch error", err)
	}
}

func TestUIMaterialEdgeCasesClipRadiusAndStyleBoxKinds(t *testing.T) {
	// ParseUIMaterialMode / ParseUIMaterialPreset round-trips and rejections.
	for _, tc := range []struct {
		s    string
		want gamewidget.UIMaterialMode
	}{
		{"auto", gamewidget.UIMaterialAuto},
		{"fill", gamewidget.UIMaterialFill},
		{"shade", gamewidget.UIMaterialShade},
	} {
		got, ok := gamewidget.ParseUIMaterialMode(tc.s)
		if !ok || got != tc.want || got.String() != tc.s {
			t.Fatalf("ParseUIMaterialMode(%q) = (%v, %v), String=%q", tc.s, got, ok, got.String())
		}
	}
	if _, ok := gamewidget.ParseUIMaterialMode("other"); ok {
		t.Fatal("ParseUIMaterialMode accepted unknown mode")
	}
	for _, p := range gamewidget.UIMaterialPresets() {
		if got, ok := gamewidget.ParseUIMaterialPreset(string(p)); !ok || got != p {
			t.Fatalf("ParseUIMaterialPreset(%q) = (%q, %v)", p, got, ok)
		}
	}
	if _, ok := gamewidget.ParseUIMaterialPreset("unknown"); ok {
		t.Fatal("ParseUIMaterialPreset accepted unknown preset")
	}

	// Custom ShaderMaterial safely ignores undeclared and mismatched uniforms without panicking.
	prog, err := core.CompileShader(`package main

var Amount float

func Fragment(dst vec4, pos vec2) vec4 {
	v := clamp(Amount, 0, 1)
	return vec4(v, 0, 1-v, 1)
}
`)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}
	mat := gamewidget.NewShaderMaterial(prog, core.Uniforms{
		"Amount":      0.8,
		"Undeclared":  123,
		"WrongLanes":  []float64{1, 2, 3},
		"Unsupported": struct{}{},
	})
	cloned := mat.Clone().SetUniform("Amount", 0.5)
	if mat.Uniforms["Amount"] != 0.8 || cloned.Uniforms["Amount"] != 0.5 {
		t.Fatalf("Clone/SetUniform aliased: orig=%v clone=%v", mat.Uniforms["Amount"], cloned.Uniforms["Amount"])
	}
	paint, ok := cloned.ShaderPaint(core.Bounds{Size: core.Size{Width: 32, Height: 32}}, gamewidget.WidgetState{}, 0)
	if !ok || paint == (core.ShaderPaint{}) {
		t.Fatal("ShaderPaint failed for valid custom shader")
	}
	paintMat := gamewidget.NewPaintMaterial(paint)
	dPaint := &core.Drawing{}
	if !paintMat.Draw(dPaint, core.Bounds{Size: core.Size{Width: 32, Height: 32}}) || !dPaint.Shaded() {
		t.Fatal("NewPaintMaterial.Draw did not emit shaded op")
	}

	// StyleBoxImage and StyleBoxFlat with Material emit SetShader / DrawShader and restore cleanly.
	sprite := makeSolidImage(12, 12, color.RGBA{R: 180, G: 200, B: 220, A: 255})
	imgBox := &gamewidget.StyleBox{
		Kind: gamewidget.StyleBoxImage,
		Image: gamewidget.NineSlice{
			Image: sprite,
			Src:   core.Bounds{Size: core.Size{Width: 12, Height: 12}},
			Left:  3, Top: 3, Right: 3, Bottom: 3,
		},
		Material: gamewidget.SheenSweep(),
	}
	d1 := &core.Drawing{}
	imgBox.Draw(d1, core.Bounds{Size: core.Size{Width: 48, Height: 24}})
	d1.DrawImageIn(sprite, 0, 0, 8, 8)
	ds1, si1, pi1, sv1, rs1 := countDrawOps(d1)
	if ds1 != 0 || si1 == 0 || pi1 != 1 || sv1 != rs1 {
		t.Fatalf("StyleBoxImage+Material ops: ds=%d si=%d pi=%d saves=%d restores=%d", ds1, si1, pi1, sv1, rs1)
	}

	flatBox := &gamewidget.StyleBox{
		Kind:     gamewidget.StyleBoxFlat,
		Fill:     core.RGB(0x223344),
		Radius:   gamewidget.UniformCorners(6),
		Material: gamewidget.SheenSweep(),
	}
	d2 := &core.Drawing{}
	flatBox.Draw(d2, core.Bounds{Size: core.Size{Width: 48, Height: 24}})
	ds2, _, _, sv2, rs2 := countDrawOps(d2)
	if ds2 != 1 || sv2 != rs2 {
		t.Fatalf("StyleBoxFlat+Material ops: ds=%d saves=%d restores=%d", ds2, sv2, rs2)
	}

	// ClipRadius clips corners of DrawShader output when canvas shaders render pixels.
	if supportsWindowlessCanvasShaders(t) {
		clipped := gamewidget.NewShaderMaterial(prog, core.Uniforms{"Amount": 1.0})
		clipped.ClipRadius = gamewidget.UniformCorners(16)
		dClip := &core.Drawing{}
		clipped.Draw(dClip, core.Bounds{Size: core.Size{Width: 48, Height: 48}})
		img, err := nsgotest.Render(dClip, core.Size{Width: 48, Height: 48}, 1)
		if err != nil {
			t.Fatalf("nsgotest.Render clipped shader: %v", err)
		}
		if corner := img.RGBAAt(1, 1); corner.A != 0 {
			t.Errorf("ClipRadius corner pixel = %v, want transparent", corner)
		}
		if center := img.RGBAAt(24, 24); center.R < 200 || center.A < 200 {
			t.Errorf("ClipRadius center pixel = %v, want opaque red", center)
		}
	}
}

func TestImageProgressRadialCooldownShadeAtZero(t *testing.T) {
	if !shadersCompiled(t) {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	sprite := makeSolidImage(16, 16, color.RGBA{R: 120, G: 200, B: 255, A: 255})
	ns := &gamewidget.NineSlice{
		Image: sprite,
		Src:   core.Bounds{Size: core.Size{Width: 16, Height: 16}},
		Left:  2, Top: 2, Right: 2, Bottom: 2,
	}
	mat := gamewidget.RadialCooldownGlow()
	mat.Mode = gamewidget.UIMaterialShade
	ip := &gamewidget.ImageProgress{
		Min:      0,
		Max:      1,
		Value:    0, // frac == 0 must still draw full shaded cooldown sector
		Progress: ns,
		Width:    48,
		Height:   48,
		Material: mat,
	}
	root := gamewidget.NewRoot(ip)
	d := &core.Drawing{}
	root.Draw(d, core.Bounds{Size: core.Size{Width: 48, Height: 48}})
	drawShaders, shadedImages, _, saves, restores := countDrawOps(d)
	if drawShaders != 0 || shadedImages == 0 || saves != restores {
		t.Fatalf("ImageProgress RadialCooldownGlow Mode=Shade Value=0 ops: drawShaders=%d shadedImages=%d saves=%d restores=%d", drawShaders, shadedImages, saves, restores)
	}
	// Mode=Fill at Value=0 must emit DrawShader over the full rect.
	mat.Mode = gamewidget.UIMaterialFill
	dFill := &core.Drawing{}
	root.Draw(dFill, core.Bounds{Size: core.Size{Width: 48, Height: 48}})
	drawShaders, shadedImages, _, saves, restores = countDrawOps(dFill)
	if drawShaders != 1 || shadedImages != 0 || saves != restores {
		t.Fatalf("ImageProgress RadialCooldownGlow Mode=Fill Value=0 ops: drawShaders=%d shadedImages=%d saves=%d restores=%d", drawShaders, shadedImages, saves, restores)
	}
}

func TestStyleBoxShadowNotDoubleDrawnOrLeakedOnFallback(t *testing.T) {
	bounds := core.Bounds{Origin: core.Point{X: 12, Y: 12}, Size: core.Size{Width: 48, Height: 32}}
	shadowColor := core.RGB(0x112233)
	countShadowFills := func(d *core.Drawing) int {
		var cur core.Color
		n := 0
		for _, op := range d.Ops {
			switch op.Kind {
			case core.DrawFillColor:
				cur = op.Color
			case core.DrawFill:
				if cur == shadowColor {
					n++
				}
			}
		}
		return n
	}

	// StyleBoxShader with nil program falls back to drawFlat: shadow must draw exactly once (not twice).
	flatFallback := &gamewidget.StyleBox{
		Kind:     gamewidget.StyleBoxShader,
		Fill:     core.RGB(0x223344),
		Shadow:   gamewidget.BoxShadow{Color: shadowColor, Size: 2, Offset: core.Point{X: 2, Y: 2}},
		Material: &gamewidget.UIMaterial{}, // nil program -> prepareFill returns false
	}
	d1 := &core.Drawing{}
	flatFallback.Draw(d1, bounds)
	if got := countShadowFills(d1); got != 1 {
		t.Fatalf("StyleBoxShader flat fallback shadow fills = %d, want 1", got)
	}

	// StyleBoxFlat with nil-program Material falls back to drawFlat: shadow must draw exactly once.
	flatBox := &gamewidget.StyleBox{
		Kind:     gamewidget.StyleBoxFlat,
		Fill:     core.RGB(0x223344),
		Shadow:   gamewidget.BoxShadow{Color: shadowColor, Size: 2, Offset: core.Point{X: 2, Y: 2}},
		Material: &gamewidget.UIMaterial{},
	}
	d2 := &core.Drawing{}
	flatBox.Draw(d2, bounds)
	if got := countShadowFills(d2); got != 1 {
		t.Fatalf("StyleBoxFlat fallback shadow fills = %d, want 1", got)
	}

	// StyleBoxShader with FallbackColor-only and empty Material with non-finite/collapsed Padding: zero shadow leaked.
	collapsed := &gamewidget.StyleBox{
		Kind:   gamewidget.StyleBoxShader,
		Shadow: gamewidget.BoxShadow{Color: shadowColor, Size: 2},
		Material: &gamewidget.UIMaterial{
			Preset:        gamewidget.PresetSheenSweep,
			Padding:       core.Edges{Left: -100, Right: -100}, // collapses expanded width <= 0
			FallbackColor: core.RGB(0x334455),
		},
	}
	d3 := &core.Drawing{}
	collapsed.Draw(d3, bounds)
	if got := countShadowFills(d3); got != 1 {
		t.Fatalf("collapsed StyleBoxShader shadow fills = %d, want 1 (from drawFlat fallback only)", got)
	}
	if d3.Shaded() {
		t.Fatal("collapsed StyleBoxShader must not emit DrawShader")
	}
}

func TestUIMaterialSanitizesTypedNilNonFiniteAndMismatchedUniforms(t *testing.T) {
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	nan64 := math.NaN()
	inf64 := math.Inf(-1)

	prog, err := core.CompileShader(`package main

var Scalar float
var Arr3 [3]float
var Tint vec4

func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(Tint.rgb*Tint.a, Tint.a)
}
`)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	// Typed-nil AnimatedNode, NaN/Inf uniforms, NaN/Inf Padding/ClipRadius, and Color -> [3]float mismatch must not panic.
	var typedNil *core.AnimatedValue
	mat := gamewidget.NewShaderMaterial(prog, core.Uniforms{
		"Scalar": typedNil,
		"Arr3":   core.RGB(0xff0000), // 4-lane Color on non-vec3 [3]float would panic in core without guard
		"Tint":   core.RGB(0x22c55e),
	})
	mat.Padding = core.Edges{Left: core.Points(nan32), Top: core.Points(inf32)}
	mat.ClipRadius = gamewidget.CornerRadii{TopLeft: nan32, TopRight: inf32, BottomRight: -5, BottomLeft: 4}
	d := &core.Drawing{}
	if !mat.Draw(d, core.Bounds{Size: core.Size{Width: 40, Height: 20}}) || !d.Shaded() {
		t.Fatal("UIMaterial with typed-nil/mismatched/non-finite fields should degrade gracefully and still draw valid uniforms")
	}
	for _, op := range d.Ops {
		if op.Kind == core.DrawShader {
			if math.IsNaN(float64(op.X)) || math.IsInf(float64(op.X), 0) ||
				math.IsNaN(float64(op.Y)) || math.IsInf(float64(op.Y), 0) ||
				math.IsNaN(float64(op.W)) || math.IsInf(float64(op.W), 0) ||
				math.IsNaN(float64(op.H)) || math.IsInf(float64(op.H), 0) {
				t.Fatalf("DrawShader emitted non-finite rect: %+v", op)
			}
		}
	}

	// NaN/Inf scalar and slice uniforms are skipped without panicking.
	matNaN := gamewidget.NewShaderMaterial(prog, core.Uniforms{
		"Scalar": nan64,
		"Arr3":   []float64{1, inf64, 3},
		"Tint":   []float32{1, nan32, 0, 1},
	})
	if _, ok := matNaN.ShaderPaint(core.Bounds{Size: core.Size{Width: 20, Height: 20}}, gamewidget.WidgetState{}, nan32); !ok {
		t.Fatal("ShaderPaint with NaN/Inf uniforms should skip invalid entries and succeed")
	}

	// Color AnimatedNode bound to a scalar float uniform must not panic.
	var painted bool
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v := core.NewAnimatedValue(cx, 0)
		colorNode := core.Interpolate(v, core.Interpolation{
			Input:  []float64{0, 1},
			Colors: []core.Color{core.RGB(0xff0000), core.RGB(0x0000ff)},
		})
		m := gamewidget.NewShaderMaterial(prog, core.Uniforms{
			"Scalar": colorNode, // 4-channel color node on 1-lane float
			"Tint":   core.RGB(0x38bdf8),
		})
		_, painted = m.ShaderPaint(core.Bounds{Size: core.Size{Width: 20, Height: 20}}, gamewidget.WidgetState{}, 0)
		return core.View{}
	})
	if !painted {
		t.Fatal("color AnimatedNode mismatched on scalar float should drop only that uniform and still paint")
	}
}

func TestMaterialModeRespectedOnColorRectScreenCanvasImageAndProgressBar(t *testing.T) {
	sprite := makeSolidImage(16, 16, color.RGBA{R: 80, G: 160, B: 240, A: 255})

	// ColorRect with Mode=UIMaterialShade must NOT emit DrawShader; falls back to flat Color.
	shadeMat := gamewidget.SheenSweep()
	shadeMat.Mode = gamewidget.UIMaterialShade
	cr := &gamewidget.ColorRect{Color: core.RGB(0xef4444), Width: 32, Height: 24, Material: shadeMat}
	dCR := &core.Drawing{}
	gamewidget.NewRoot(cr).Draw(dCR, core.Bounds{Size: core.Size{Width: 32, Height: 24}})
	if dCR.Shaded() {
		t.Fatal("ColorRect with Mode=UIMaterialShade must not emit DrawShader")
	}

	// ScreenCanvas with Mode=UIMaterialShade must NOT emit DrawShader.
	sc := &gamewidget.ScreenCanvas{Background: core.RGB(0x112233), Width: 32, Height: 24, Material: shadeMat}
	dSC := &core.Drawing{}
	gamewidget.NewRoot(sc).Draw(dSC, core.Bounds{Size: core.Size{Width: 32, Height: 24}})
	if dSC.Shaded() {
		t.Fatal("ScreenCanvas with Mode=UIMaterialShade must not emit DrawShader")
	}

	// Image with Mode=UIMaterialFill and failing drawFill (nil program) must draw plain image, NOT SetShader.
	badFillMat := &gamewidget.UIMaterial{Mode: gamewidget.UIMaterialFill}
	im := &gamewidget.Image{Image: sprite, HasImage: true, Width: 32, Height: 24, Material: badFillMat}
	dIm := &core.Drawing{}
	gamewidget.NewRoot(im).Draw(dIm, core.Bounds{Size: core.Size{Width: 32, Height: 24}})
	ds, si, pi, _, _ := countDrawOps(dIm)
	if ds != 0 || si != 0 || pi != 1 {
		t.Fatalf("Image with failing Mode=Fill ops: drawShaders=%d shadedImages=%d plainImages=%d, want 0/0/1", ds, si, pi)
	}

	// ProgressBar with shaded NineSlice track must use theme.Accent (NOT Material.FallbackColor) for the fill bar.
	if shadersCompiled(t) {
		ns := &gamewidget.NineSlice{
			Image: sprite,
			Src:   core.Bounds{Size: core.Size{Width: 16, Height: 16}},
			Left:  2, Top: 2, Right: 2, Bottom: 2,
		}
		pbMat := gamewidget.SheenSweep()
		pbMat.FallbackColor = core.RGB(0xff00ff)
		pb := &gamewidget.ProgressBar{
			Min: 0, Max: 100, Value: 50, Width: 100, Height: 20,
			NineSlice: ns,
			Material:  pbMat,
		}
		th := gamewidget.DefaultTheme()
		th.Accent = core.RGB(0x00cc44)
		r := gamewidget.NewRoot(pb)
		r.Theme = &th
		dPB := &core.Drawing{}
		r.Draw(dPB, core.Bounds{Size: core.Size{Width: 100, Height: 20}})
		var cur core.Color
		for _, op := range dPB.Ops {
			switch op.Kind {
			case core.DrawFillColor:
				cur = op.Color
			case core.DrawFill:
				if cur == pbMat.FallbackColor {
					t.Fatal("ProgressBar used Material.FallbackColor for fill bar even though shadedTrack succeeded")
				}
			}
		}
	}
}

func TestScreenMaterialPreservesTextureSlotsAndVBoxHBoxPrecedence(t *testing.T) {
	// 1. Auxiliary texture slot preservation when an earlier texture lookup misses.
	texDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 320
designHeight: 180
nodes:
  - id: card
    type: color_rect
    width: 80
    height: 40
    material:
      preset: dissolve
      textures:
        - art/ui/missing.png
        - art/ui/present.png
`))
	if err != nil {
		t.Fatalf("ParseScreen textures: %v", err)
	}
	present := makeGradientNoiseImage(8, 8)
	builtTex, err := gamewidget.BuildScreen(texDoc, gamewidget.ScreenBuildOptions{
		Sprites: func(path, _ string) (core.ImageSource, core.Bounds, bool) {
			if path == "art/ui/present.png" {
				return present, core.Bounds{Size: core.Size{Width: 8, Height: 8}}, true
			}
			return core.ImageSource{}, core.Bounds{}, false
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen textures: %v", err)
	}
	mat := builtTex.Material("card")
	if mat == nil || len(mat.Images) != 2 || mat.Images[0].Pixels != nil || mat.Images[1].Pixels == nil {
		t.Fatalf("texture slots not preserved: %+v", mat.Images)
	}

	// 2. VBox/HBox DrawBackground takes precedence over Material (matching Panel).
	called := false
	vb := &gamewidget.VBox{
		Width:    60,
		Height:   30,
		Material: gamewidget.SheenSweep(),
		DrawBackground: func(d *core.Drawing, b core.Bounds) {
			called = true
			d.SetFillColor(core.RGB(0x112233)).FillRect(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height))
		},
	}
	dVB := &core.Drawing{}
	gamewidget.NewRoot(vb).Draw(dVB, core.Bounds{Size: core.Size{Width: 60, Height: 30}})
	if !called || dVB.Shaded() {
		t.Fatalf("VBox DrawBackground precedence: called=%v shaded=%v, want true/false", called, dVB.Shaded())
	}

	// 3. YAML vbox/hbox with background + cornerRadius + material draws shader (not swallowed by DrawBackground)
	// and falls back to background when Theme.DisableShaders is true.
	boxDoc, err := gamewidget.ParseScreen([]byte(`version: 1
designWidth: 320
designHeight: 180
nodes:
  - id: vpanel
    type: vbox
    width: 80
    height: 40
    background: '#114422'
    cornerRadius: 6
    material:
      preset: sheen_sweep
  - id: hpanel
    type: hbox
    width: 80
    height: 40
    background: '#442211'
    cornerRadius: 6
    material:
      preset: sheen_sweep
`))
	if err != nil {
		t.Fatalf("ParseScreen vbox/hbox material: %v", err)
	}
	builtBoxes, err := gamewidget.BuildScreen(boxDoc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen vbox/hbox material: %v", err)
	}
	dBoxes := &core.Drawing{}
	builtBoxes.Draw(dBoxes, core.Bounds{Size: core.Size{Width: 320, Height: 180}})
	if shadersCompiled(t) {
		ds, _, _, _, _ := countDrawOps(dBoxes)
		if ds != 2 {
			t.Fatalf("YAML vbox/hbox with background+material emitted %d DrawShader ops, want 2", ds)
		}
	}
	th := gamewidget.DefaultTheme()
	th.DisableShaders = true
	builtBoxes.Root.Theme = &th
	dFB := &core.Drawing{}
	builtBoxes.Draw(dFB, core.Bounds{Size: core.Size{Width: 320, Height: 180}})
	if dFB.Shaded() {
		t.Fatal("disabled YAML vbox/hbox must fall back without shading")
	}
	fbImg := gametest.RenderOps(320, 180, dFB, gametest.RenderOptions{Background: color.RGBA{A: 255}})
	hb := builtBoxes.Widget("hpanel").Bounds()
	got := fbImg.RGBAAt(int(hb.Origin.X+hb.Size.Width/2), int(hb.Origin.Y+hb.Size.Height/2))
	if got != (color.RGBA{R: 0x44, G: 0x22, B: 0x11, A: 255}) {
		t.Fatalf("disabled YAML hbox fallback pixel = %v, want #442211", got)
	}
}
