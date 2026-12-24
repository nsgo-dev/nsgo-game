package postfx_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// tintFromTexSource is a custom Kage effect that blends the input toward the single texel at (0.5, 0.5) of its auxiliary Texture.
const tintFromTexSource = `package main

var Amount float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	size := TextureSize()
	if !(Amount > 0) || !(size.x >= 1 && size.y >= 1) || !(c.a > 0) {
		return c
	}
	t := Texture(vec2(0.5, 0.5)) * min(c.a, 1.0)
	return c + (t - c) * min(Amount, 1.0)
}
`

func tintFromTexEffect(tex core.ImageSource) postfx.Effect {
	return postfx.Effect{
		Name:    "tint-from-tex",
		Source:  tintFromTexSource,
		Texture: tex,
		Reference: func(in postfx.Input, u core.Uniforms, x, y float64) [4]float64 {
			c := in.At(x, y)
			amt := postfx.Float(u, "Amount")
			tw, th := in.TextureSize()
			if !(amt > 0) || !(tw >= 1 && th >= 1) || !(c[3] > 0) {
				return c
			}
			t := in.TextureAt(0.5, 0.5)
			ca := math.Min(c[3], 1)
			k := math.Min(amt, 1)
			for i := range c {
				c[i] += (t[i]*ca - c[i]) * k
			}
			return c
		},
	}
}

func makePaletteSource(version uint64, rows ...[]core.Color) core.ImageSource {
	img := postfx.PaletteImage(rows...)
	return core.ImageSource{
		Pixels:  img,
		Size:    core.Size{Width: core.Points(img.Bounds().Dx()), Height: core.Points(img.Bounds().Dy())},
		Version: version,
	}
}

func TestOverCompilesAndTranslatesAllChains(t *testing.T) {
	pal := makePaletteSource(1,
		[]core.Color{core.RGB(0x38bdf8), core.RGB(0xf97316)},
		[]core.Color{core.RGB(0xa855f7), core.RGB(0x22c55e)},
	)
	ramp := makePaletteSource(2,
		[]core.Color{core.RGB(0x0f172a), core.RGB(0x38bdf8), core.RGB(0xf8fafc)},
	)
	tintTex := makePaletteSource(3, []core.Color{core.RGB(0xf43f5e)})

	cases := []struct {
		name    string
		effects []postfx.Effect
	}{
		{"vignette", []postfx.Effect{postfx.VignetteEffect()}},
		{"flash", []postfx.Effect{postfx.FlashEffect()}},
		{"shake", []postfx.Effect{postfx.ShakeEffect()}},
		{"bloom", []postfx.Effect{postfx.Bloom()}},
		{"crt", []postfx.Effect{postfx.CRT()}},
		{"lens-distortion", []postfx.Effect{postfx.LensDistortionEffect()}},
		{"chromatic-aberration", []postfx.Effect{postfx.ChromaticAberrationEffect()}},
		{"film-grain", []postfx.Effect{postfx.FilmGrainEffect()}},
		{"full-lens-chain", []postfx.Effect{
			postfx.LensDistortionEffect(),
			postfx.ChromaticAberrationEffect(),
			postfx.VignetteEffect(),
			postfx.FilmGrainEffect(),
		}},
		{"duplicate-film-grain", []postfx.Effect{postfx.FilmGrainEffect(), postfx.FilmGrainEffect()}},
		{"colorvision-none", []postfx.Effect{postfx.ColorVisionEffect(postfx.ColorVisionNone, 1, false)}},
		{"colorvision-high-contrast", []postfx.Effect{postfx.ColorVisionEffect(postfx.ColorVisionHighContrast, 0.8, true)}},
		{"colorvision-protanopia-sim", []postfx.Effect{postfx.ColorVisionEffect(postfx.ColorVisionProtanopia, 1, false)}},
		{"colorvision-deuteranopia-correct", []postfx.Effect{postfx.ColorVisionEffect(postfx.ColorVisionDeuteranopia, 0.75, true)}},
		{"colorvision-tritanopia-correct", []postfx.Effect{postfx.ColorVisionEffect(postfx.ColorVisionTritanopia, 0.5, true)}},
		{"shake-flash", []postfx.Effect{postfx.ShakeEffect(), postfx.FlashEffect()}},
		{"bloom-crt-vignette", []postfx.Effect{postfx.Bloom(), postfx.CRT(), postfx.VignetteEffect()}},
		{"palette-swap", []postfx.Effect{postfx.PaletteSwap(pal)}},
		{"palette-ramp", []postfx.Effect{postfx.PaletteRamp(ramp)}},
		{"custom-invert", []postfx.Effect{invert}},
		{"custom-invert-blur", []postfx.Effect{invert, blur}},
		{"custom-textured-kage", []postfx.Effect{tintFromTexEffect(tintTex)}},
		{"mixed-custom-builtin-textured", []postfx.Effect{
			invert,
			postfx.PaletteSwap(pal),
			postfx.VignetteEffect(),
			postfx.PaletteRamp(ramp),
			postfx.FlashEffect(),
		}},
		{"full-pipeline", []postfx.Effect{
			postfx.ShakeEffect(),
			postfx.Bloom(),
			postfx.CRT(),
			postfx.LensDistortionEffect(),
			postfx.ChromaticAberrationEffect(),
			postfx.VignetteEffect(),
			postfx.FilmGrainEffect(),
			postfx.ColorVisionEffect(postfx.ColorVisionDeuteranopia, 0.5, true),
			postfx.PaletteSwap(pal),
			postfx.FlashEffect(),
		}},
		{"duplicate-effects", []postfx.Effect{postfx.FlashEffect(), postfx.FlashEffect()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chain := postfx.MustCompile(tc.effects...)
			se, ok := (postfx.Over{Chain: chain, Children: []core.Node{core.Canvas{}}}).Render(nil).(core.ShaderEffect)
			if !ok {
				t.Fatalf("Over rendered %T, want core.ShaderEffect", (postfx.Over{Chain: chain}).Render(nil))
			}
			if !hasShaderCompiler {
				if se.Program != nil {
					t.Fatalf("Over Program = %v, want nil under nsgo_noshader", se.Program)
				}
				return
			}
			if se.Program != chain.Program() || se.Program == nil {
				t.Fatalf("Over Program = %v, want chain's compiled Kage program %v", se.Program, chain.Program())
			}
			src, err := nsgotest.TranslateShader(se.Program)
			if err != nil {
				t.Fatalf("TranslateShader failed: %v", err)
			}
			for backend, code := range map[string]string{
				"MSL":  src.MSL,
				"HLSL": src.HLSL,
				"GLSL": src.GLSL,
				"GLES": src.GLES,
			} {
				if code == "" || !strings.Contains(code, "nsgoShader(") {
					t.Errorf("%s output missing nsgoShader:\n%s", backend, code)
				}
				if strings.Contains(code, "?(") {
					t.Errorf("%s output contains untranslated IR:\n%s", backend, code)
				}
			}

			scr, ok := (postfx.OverScreen{Chain: chain}).Render(nil).(core.ScreenEffect)
			if !ok {
				t.Fatal("OverScreen did not render core.ScreenEffect")
			}
			if scr.Program != se.Program {
				t.Fatal("OverScreen did not reuse the chain's compiled Kage program")
			}
		})
	}
}

func makeSpriteBatchFixture() (*sprite.Batch, core.Size) {
	// 32x16 atlas with two crisp 16x16 sprites (cyan ship on left, orange star on right).
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := 2; y < 14; y++ {
		for x := 2; x < 14; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0x38, G: 0xbd, B: 0xf8, A: 255})
		}
		for x := 18; x < 30; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0xf9, G: 0x73, B: 0x16, A: 255})
		}
	}
	atlas := &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Size: core.Size{Width: 32, Height: 16}, Version: 1},
		Frames: map[string]sprite.Frame{
			"ship": {Name: "ship", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16, PivotX: 8, PivotY: 8},
			"star": {Name: "star", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16, PivotX: 8, PivotY: 8},
		},
	}
	batch := &sprite.Batch{Atlas: atlas}
	ship := sprite.NewSprite(atlas.Frames["ship"])
	ship.X, ship.Y = 20, 24
	star := sprite.NewSprite(atlas.Frames["star"])
	star.X, star.Y = 44, 24
	batch.Sprites = []*sprite.Sprite{&ship, &star}
	return batch, core.Size{Width: 64, Height: 48}
}

// assertImageNear verifies that got and want have the same bounds and differ by at most maxDiff per channel.
func assertImageNear(t *testing.T, label string, got, want *image.RGBA, maxDiff int) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s bounds = %v, want %v", label, got.Bounds(), want.Bounds())
	}
	worst, worstX, worstY := 0, 0, 0
	var gotWorst, wantWorst color.RGBA
	b := want.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g := got.RGBAAt(x, y)
			w := want.RGBAAt(x, y)
			d := max(absInt(int(g.R)-int(w.R)), absInt(int(g.G)-int(w.G)), absInt(int(g.B)-int(w.B)), absInt(int(g.A)-int(w.A)))
			if d > worst {
				worst, worstX, worstY, gotWorst, wantWorst = d, x, y, g, w
			}
		}
	}
	if worst > maxDiff {
		t.Fatalf("%s max channel diff = %d (> %d) at (%d,%d): got=%+v want=%+v", label, worst, maxDiff, worstX, worstY, gotWorst, wantWorst)
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func renderCanvasFixture(t *testing.T, drawing *core.Drawing, size core.Size) (*image.RGBA, bool) {
	t.Helper()
	img, err := nsgotest.Render(drawing, size, 1)
	if err == nil {
		return img, true
	}
	if !errors.Is(err, nsgotest.ErrNoPlayer) {
		t.Fatalf("nsgotest.Render canvas failed: %v", err)
	}
	// Fallback on targets without a windowless player: rasterize ops on CPU so reference assertions still run.
	return gametest.RenderOps(int(size.Width), int(size.Height), drawing, gametest.RenderOptions{}), false
}

var (
	windowlessCanvasShaderOnce sync.Once
	windowlessCanvasShaderOK   bool
	windowlessCanvasShaderErr  error
)

// supportsWindowlessCanvasShaders probes whether nsgotest.Render can execute Kage DrawShader ops here: false in an nsgo_noshader build or without a renderer (nsgotest.ErrNoPlayer). A renderer that draws but skips the shader fails the test.
func supportsWindowlessCanvasShaders(t *testing.T) bool {
	t.Helper()
	windowlessCanvasShaderOnce.Do(func() {
		prog, err := core.CompileShader(`//kage:unit pixels
package main

func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(1, 0, 0, 1)
}
`)
		if err != nil {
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
		if !windowlessCanvasShaderOK {
			windowlessCanvasShaderErr = fmt.Errorf("nsgotest.Render drew %v for a red DrawShader", c)
		}
	})
	if windowlessCanvasShaderErr != nil {
		t.Fatalf("probe windowless canvas shader support: %v", windowlessCanvasShaderErr)
	}
	return windowlessCanvasShaderOK
}

func TestOverSpriteBatchCanvasMatchesReferenceAndPreservesTouches(t *testing.T) {
	batch, size := makeSpriteBatchFixture()
	w, h := int(size.Width), int(size.Height)

	palA := makePaletteSource(10,
		[]core.Color{core.RGB(0x38bdf8), core.RGB(0xf97316)},
		[]core.Color{core.RGB(0xa855f7), core.RGB(0x22c55e)},
	)
	palB := makePaletteSource(11,
		[]core.Color{core.RGB(0x38bdf8), core.RGB(0xf97316)},
		[]core.Color{core.RGB(0xf43f5e), core.RGB(0x3b82f6)},
	)
	ramp := makePaletteSource(12,
		[]core.Color{core.RGB(0x0f172a), core.RGB(0x10b981), core.RGB(0xfef08a)},
	)
	tintTex := makePaletteSource(13, []core.Color{core.RGB(0xec4899)})
	// Key colors matching inverted ship/star colors (0xff-0x38=0xc7, 0xff-0xbd=0x42, 0xff-0xf8=0x07).
	invPal := makePaletteSource(14,
		[]core.Color{core.RGB(0xc74207)},
		[]core.Color{core.RGB(0x22c55e)},
	)

	cases := []struct {
		name         string
		effects      []postfx.Effect
		uniforms     []core.Uniforms
		textures     []core.ImageSource
		wantOverflow float64
		wantAuxCount int
		wantMaxDiff  int
	}{
		{
			name:        "builtin-flash",
			effects:     []postfx.Effect{postfx.FlashEffect()},
			uniforms:    []core.Uniforms{{"Amount": 0.4, "Color": core.RGB(0xffffff)}},
			wantMaxDiff: 2,
		},
		{
			name:        "builtin-vignette",
			effects:     []postfx.Effect{postfx.VignetteEffect()},
			uniforms:    []core.Uniforms{{"Strength": 0.75, "Radius": 0.25, "Softness": 0.5, "Color": core.RGB(0x100820)}},
			wantMaxDiff: 2,
		},
		{
			name:    "builtin-shake-vignette-flash",
			effects: []postfx.Effect{postfx.ShakeEffect(), postfx.VignetteEffect(), postfx.FlashEffect()},
			uniforms: []core.Uniforms{
				{"Amplitude": 4.0, "Time": 0.25, "Frequency": 12.0, "Phase": []float64{0.1, 0.2, 0.3, 0.4}},
				{"Strength": 0.5, "Radius": 0.3, "Softness": 0.5, "Color": core.RGB(0x000000)},
				{"Amount": 0.25, "Color": core.RGB(0xffffff)},
			},
			wantOverflow: 4,
			wantMaxDiff:  3,
		},
		{
			name:         "builtin-bloom",
			effects:      []postfx.Effect{postfx.Bloom()},
			// Radius 2.5 keeps every tap off a texel edge. At an odd whole Radius such as 3 the inner ring's axis taps land half a radius (1.5) from a pixel center, exactly on an edge, where a nearest read takes whichever neighbour the GPU's float rounding gives (AMD Metal differs from Apple and from Reference).
			uniforms:     []core.Uniforms{{"Threshold": 0.4, "Intensity": 1.2, "Radius": 2.5}},
			wantOverflow: 2.5,
			wantMaxDiff:  3,
		},
		{
			name:        "builtin-crt",
			effects:     []postfx.Effect{postfx.CRT()},
			uniforms:    []core.Uniforms{{"Curvature": 0.2, "Scanlines": 0.4, "Lines": 24}},
			wantMaxDiff: 3,
		},
		{
			name:         "textured-palette-swap",
			effects:      []postfx.Effect{postfx.PaletteSwap(palA)},
			uniforms:     []core.Uniforms{{"Amount": 1.0, "Row": 1.0}},
			wantAuxCount: 1,
			wantMaxDiff:  2,
		},
		{
			name:         "textured-palette-swap-override",
			effects:      []postfx.Effect{postfx.PaletteSwap(palA)},
			uniforms:     []core.Uniforms{{"Amount": 1.0, "Row": 1.0}},
			textures:     []core.ImageSource{palB},
			wantAuxCount: 1,
			wantMaxDiff:  2,
		},
		{
			name:         "textured-palette-ramp",
			effects:      []postfx.Effect{postfx.PaletteRamp(ramp)},
			uniforms:     []core.Uniforms{{"Amount": 0.9, "Row": 0.0}},
			wantAuxCount: 1,
			wantMaxDiff:  2,
		},
		{
			name:        "custom-kage-invert-blur",
			effects:     []postfx.Effect{invert, blur},
			uniforms:    []core.Uniforms{{"Amount": 0.8}, {"Offset": 2.0}},
			wantMaxDiff: 2,
		},
		{
			name:         "custom-kage-textured",
			effects:      []postfx.Effect{tintFromTexEffect(tintTex)},
			uniforms:     []core.Uniforms{{"Amount": 0.5}},
			wantAuxCount: 1,
			wantMaxDiff:  2,
		},
		{
			name: "multipass-custom-textured-builtin",
			effects: []postfx.Effect{
				invert,
				postfx.PaletteSwap(invPal),
				postfx.VignetteEffect(),
				postfx.FlashEffect(),
			},
			uniforms: []core.Uniforms{
				{"Amount": 1.0},
				{"Amount": 1.0, "Row": 1.0},
				{"Strength": 0.4, "Radius": 0.25, "Softness": 0.5, "Color": core.RGB(0x000000)},
				{"Amount": 0.15, "Color": core.RGB(0xffffff)},
			},
			wantAuxCount: 1,
			wantMaxDiff:  3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chain := postfx.MustCompile(tc.effects...)
			var pressed, touched, drew bool
			var capturedDrawing *core.Drawing

			overNode := postfx.Over{
				TestID:   "world-over",
				Chain:    chain,
				Uniforms: tc.uniforms,
				Textures: tc.textures,
				Style:    core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)},
				Children: []core.Node{
					core.View{
						TestID:  "world-hit",
						Style:   core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)},
						OnPress: func(core.PressEvent) { pressed = true },
						OnTouch: func(core.TouchEvent) { touched = true },
						Children: []core.Node{
							core.Canvas{
								TestID: "world-canvas",
								Style:  core.Style{Width: core.Pt(size.Width), Height: core.Pt(size.Height)},
								Draw: func(d *core.Drawing, s core.Size) {
									drew = true
									// Draw a solid dark background + sprite.Batch so every pixel has known premultiplied content.
									d.SetFillColor(core.RGB(0x0b1220))
									d.FillRect(0, 0, float32(s.Width), float32(s.Height))
									batch.Draw(d)
								},
							},
						},
					},
				},
			}

			app := nsgotest.Start(t, func(*core.Scope) core.Node {
				return overNode
			}, nsgotest.Size(size.Width, size.Height))

			if !drew {
				t.Fatal("child core.Canvas with sprite.Batch did not draw")
			}

			sh := app.FindMounted("id:world-over").Shader
			if !hasShaderCompiler {
				if sh != nil {
					t.Fatalf("expected nil Shader under nsgo_noshader, got %+v", sh)
				}
				return
			}
			if sh == nil {
				t.Fatal("Over mounted no shader")
			}
			if sh.Role != nsgotest.ShaderEffect || sh.WGSL {
				t.Fatalf("Over mounted role=%v WGSL=%v, want Kage ShaderEffect (WGSL=false)", sh.Role, sh.WGSL)
			}
			if sh.Pictures == 0 {
				t.Fatal("Over shader does not request a picture of its children")
			}
			if sh.Overflow != tc.wantOverflow {
				t.Fatalf("Over Overflow = %v, want %v", sh.Overflow, tc.wantOverflow)
			}
			if tc.wantAuxCount == 0 {
				if len(sh.Images) != 0 {
					t.Fatalf("Over Images = %+v, want empty for non-textured chain", sh.Images)
				}
			} else {
				if len(sh.Images) != 1+tc.wantAuxCount || !sh.Images[0].Empty() {
					t.Fatalf("Over Images = %+v, want [empty, %d auxiliary images]", sh.Images, tc.wantAuxCount)
				}
				wantAux := chain.EffectImages(tc.textures)
				for i, wantImg := range wantAux {
					if sh.Images[i+1].Version != wantImg.Version || sh.Images[i+1].Pixels == nil {
						t.Fatalf("Over aux image[%d] = %+v, want version %d with pixels", i, sh.Images[i+1], wantImg.Version)
					}
				}
			}

			// Children inside Over must continue to receive presses and touches.
			app.Press("id:world-hit")
			if !pressed {
				t.Fatal("child inside Over did not receive press event")
			}
			app.Report(nsgotest.Event{
				Kind:    nsgotest.EventTouch,
				Phase:   core.GestureBegan,
				Touches: []core.Touch{{ID: 1, PagePosition: core.Point{X: 20, Y: 24}, Changed: true}},
			})
			if !touched {
				t.Fatal("child inside Over did not receive touch event")
			}

			// Capture the sprite.Batch canvas pixels and compare Chain.ReferenceWithTextures against GPU execution of Over's Kage program.
			capturedDrawing = app.Find("world-canvas").Drawing
			capturedFrame, hasGPU := renderCanvasFixture(t, capturedDrawing, size)
			ref, err := chain.ReferenceWithTextures(capturedFrame, w, h, tc.uniforms, tc.textures)
			if err != nil {
				t.Fatalf("Chain.ReferenceWithTextures failed: %v", err)
			}

			// Ensure the effect chain actually transformed pixels compared to the raw canvas frame.
			changed := 0
			for i := 0; i < len(capturedFrame.Pix); i += 4 {
				if capturedFrame.Pix[i] != ref.Pix[i] || capturedFrame.Pix[i+1] != ref.Pix[i+1] || capturedFrame.Pix[i+2] != ref.Pix[i+2] {
					changed++
				}
			}
			if changed == 0 {
				t.Fatal("Chain.ReferenceWithTextures changed 0 pixels; test fixture did not exercise the effect")
			}

			if hasGPU && supportsWindowlessCanvasShaders(t) {
				se := overNode.Render(nil).(core.ShaderEffect)
				imgs := make([]core.ImageSource, 1+len(se.Images))
				imgs[0] = core.ImageSource{Pixels: capturedFrame, Size: size, Version: 1}
				copy(imgs[1:], se.Images)
				outDraw := &core.Drawing{}
				outDraw.DrawShader(se.Program.Paint(se.Uniforms, imgs...), 0, 0, float32(w), float32(h))
				gpuOut, err := nsgotest.Render(outDraw, size, 1)
				if err != nil {
					t.Fatalf("nsgotest.Render Over Kage shader failed: %v", err)
				}
				assertImageNear(t, tc.name+" GPU vs Reference", gpuOut, ref, tc.wantMaxDiff)
			}
		})
	}
}

func TestOverAnimatedUniformsUniformsFuncTexturesFuncAndOnError(t *testing.T) {
	chain := postfx.MustCompile(postfx.ShakeEffect(), postfx.FlashEffect())
	palA := makePaletteSource(1,
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x00ff00)},
	)
	palB := makePaletteSource(2,
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x0000ff)},
	)
	palChain := postfx.MustCompile(postfx.PaletteSwap(palA))

	var shake *postfx.Shake
	var flash *postfx.Flash
	var flashAmt *core.Signal[float64]
	var useSecondPal *core.Signal[bool]
	var gotErr error

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shake = postfx.NewShake(cx, postfx.ShakeConfig{Seed: 7})
		flash = postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0x38BDF8)})
		flashAmt = core.NewSignal(cx, 0.15)
		useSecondPal = core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			postfx.Over{
				TestID:          "animated-over",
				Chain:           chain,
				Uniforms:        []core.Uniforms{shake.Uniforms(), flash.Uniforms()},
				MaxSampleOffset: 8,
				OnError:         func(err error) { gotErr = err },
				Style:           core.Style{Width: core.Pt(100), Height: core.Pt(80)},
				Children:        []core.Node{core.Canvas{Style: core.Style{Width: core.Pt(100), Height: core.Pt(80)}}},
			},
			postfx.Over{
				TestID:       "reactive-over",
				Chain:        postfx.MustCompile(postfx.FlashEffect()),
				UniformsFunc: func() []core.Uniforms { return []core.Uniforms{{"Amount": flashAmt.Get()}} },
				Style:        core.Style{Width: core.Pt(100), Height: core.Pt(80)},
				Children:     []core.Node{core.Canvas{Style: core.Style{Width: core.Pt(100), Height: core.Pt(80)}}},
			},
			postfx.Over{
				TestID:   "reactive-tex-over",
				Chain:    palChain,
				Uniforms: []core.Uniforms{{"Amount": 1.0, "Row": 1.0}},
				TexturesFunc: func() []core.ImageSource {
					if useSecondPal.Get() {
						return []core.ImageSource{palB}
					}
					return []core.ImageSource{palA}
				},
				Style:    core.Style{Width: core.Pt(100), Height: core.Pt(80)},
				Children: []core.Node{core.Canvas{Style: core.Style{Width: core.Pt(100), Height: core.Pt(80)}}},
			},
			core.View{
				TestID:  "bump",
				Style:   core.Style{Width: core.Pt(20), Height: core.Pt(20)},
				OnPress: func(core.PressEvent) { flashAmt.Set(0.6); useSecondPal.Set(true) },
			},
		}}
	})

	if !hasShaderCompiler {
		if app.FindMounted("id:animated-over").Shader != nil {
			t.Fatal("expected nil Shader under nsgo_noshader")
		}
		return
	}
	sh := app.FindMounted("id:animated-over").Shader
	if sh == nil || sh.Role != nsgotest.ShaderEffect || sh.WGSL {
		t.Fatalf("animated Over shader = %+v, want Kage ShaderEffect", sh)
	}
	if sh.Overflow != 8 {
		t.Fatalf("animated Over Overflow = %v, want 8", sh.Overflow)
	}
	// Shake binds 6 animated nodes (Amplitude, Time, 4 Phase lanes) + Flash binds 1 (Amount).
	if len(sh.Nodes) < 7 {
		t.Fatalf("animated Over bound %d animated nodes, want >= 7: %v", len(sh.Nodes), sh.Nodes)
	}
	if gotErr != nil {
		t.Fatalf("unexpected OnError on valid Kage Over: %v", gotErr)
	}

	app.Post(func() {
		if !shake.Trigger(6, 200*time.Millisecond) {
			t.Error("shake.Trigger returned false")
		}
		if !flash.Trigger(0.4, 200*time.Millisecond) {
			t.Error("flash.Trigger returned false")
		}
	})
	app.Advance(50 * time.Millisecond)

	react := app.FindMounted("id:reactive-over").Shader
	if react == nil || !slices.Contains(react.Lanes, 0.15) {
		t.Fatalf("reactive Over initial lanes = %v, want 0.15", react)
	}
	texSh := app.FindMounted("id:reactive-tex-over").Shader
	if texSh == nil || len(texSh.Images) != 2 || !texSh.Images[0].Empty() || texSh.Images[1].Version != 1 {
		t.Fatalf("reactive TexturesFunc initial images = %+v, want [empty, v1]", texSh)
	}

	app.Press("id:bump")
	react = app.FindMounted("id:reactive-over").Shader
	if react == nil || !slices.Contains(react.Lanes, 0.6) {
		t.Fatalf("reactive Over updated lanes = %v, want 0.6", react)
	}
	texSh = app.FindMounted("id:reactive-tex-over").Shader
	if texSh == nil || len(texSh.Images) != 2 || !texSh.Images[0].Empty() || texSh.Images[1].Version != 2 {
		t.Fatalf("reactive TexturesFunc updated images = %+v, want [empty, v2]", texSh)
	}

	// Verify OnError callback is forwarded to core.ShaderEffect.
	var forwarded error
	sentinel := errors.New("shader unsupported")
	se := (postfx.Over{
		Chain:   chain,
		OnError: func(err error) { forwarded = err },
	}).Render(nil).(core.ShaderEffect)
	if se.OnError == nil {
		t.Fatal("Over did not forward OnError to core.ShaderEffect")
	}
	se.OnError(sentinel)
	if forwarded != sentinel {
		t.Fatalf("Over OnError received %v, want %v", forwarded, sentinel)
	}
}

func TestOverScreenMountsKageAuxTexturesAndUniformsFunc(t *testing.T) {
	palA := makePaletteSource(1,
		[]core.Color{core.RGB(0x38bdf8)},
		[]core.Color{core.RGB(0x22c55e)},
	)
	palB := makePaletteSource(2,
		[]core.Color{core.RGB(0x38bdf8)},
		[]core.Color{core.RGB(0xf43f5e)},
	)
	chain := postfx.MustCompile(postfx.Bloom(), postfx.PaletteSwap(palA), invert, postfx.FlashEffect())
	var amount *core.Signal[float64]
	var swapPal *core.Signal[bool]

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		amount = core.NewSignal(cx, 0.2)
		swapPal = core.NewSignal(cx, false)
		return core.View{TestID: "screen-root", Children: []core.Node{
			postfx.OverScreen{
				Chain: chain,
				Uniforms: []core.Uniforms{
					{"Threshold": 0.6, "Intensity": 1.2, "Radius": 5},
					{"Amount": 1.0, "Row": 1.0},
					{"Amount": 0.5},
					{"Amount": 0.2, "Color": core.RGB(0xffffff)},
				},
				UniformsFunc: func() []core.Uniforms {
					return []core.Uniforms{
						{"Threshold": 0.6, "Intensity": 1.2, "Radius": 5},
						{"Amount": 1.0, "Row": 1.0},
						{"Amount": 0.5},
						{"Amount": amount.Get(), "Color": core.RGB(0xffffff)},
					}
				},
				TexturesFunc: func() []core.ImageSource {
					if swapPal.Get() {
						return []core.ImageSource{nilImg(), palB}
					}
					return []core.ImageSource{nilImg(), palA}
				},
			},
			core.View{
				TestID:  "flash-btn",
				Style:   core.Style{Width: core.Pt(30), Height: core.Pt(30)},
				OnPress: func(core.PressEvent) { amount.Set(0.8); swapPal.Set(true) },
			},
		}}
	})

	findScreenShader := func() *nsgotest.Shader {
		for _, c := range app.FindMounted("id:screen-root").Children {
			if c.Shader != nil && c.Shader.Role == nsgotest.ShaderScreen {
				return c.Shader
			}
		}
		return nil
	}

	if !hasShaderCompiler {
		if findScreenShader() != nil {
			t.Fatal("expected nil OverScreen Shader under nsgo_noshader")
		}
		return
	}
	sh := findScreenShader()
	if sh == nil || sh.WGSL || sh.Pictures == 0 {
		t.Fatalf("OverScreen shader = %+v, want Kage ShaderScreen with content picture", sh)
	}
	if sh.Overflow != 5 {
		t.Fatalf("OverScreen Overflow = %v, want 5 derived from Bloom Radius", sh.Overflow)
	}
	if !slices.Contains(sh.Lanes, 0.2) {
		t.Fatalf("OverScreen initial lanes = %v, want 0.2", sh.Lanes)
	}
	if len(sh.Images) != 2 || !sh.Images[0].Empty() || sh.Images[1].Version != 1 {
		t.Fatalf("OverScreen initial images = %+v, want [empty, palette v1]", sh.Images)
	}

	app.Press("id:flash-btn")
	sh = findScreenShader()
	if sh == nil || !slices.Contains(sh.Lanes, 0.8) {
		t.Fatalf("OverScreen updated lanes = %v, want 0.8", sh.Lanes)
	}
	if len(sh.Images) != 2 || !sh.Images[0].Empty() || sh.Images[1].Version != 2 {
		t.Fatalf("OverScreen updated images = %+v, want [empty, palette v2]", sh.Images)
	}

	// Verify OverScreen forwards OnError to core.ScreenEffect and its Kage program + auxiliary images match ReferenceWithTextures.
	var forwarded error
	sentinel := errors.New("screen shader unsupported")
	screenUniforms := []core.Uniforms{
		{"Threshold": 0.6, "Intensity": 1.2, "Radius": 5},
		{"Amount": 1.0, "Row": 1.0},
		{"Amount": 0.5},
		{"Amount": 0.2, "Color": core.RGB(0xffffff)},
	}
	scr := (postfx.OverScreen{
		Chain:    chain,
		Uniforms: screenUniforms,
		Textures: []core.ImageSource{nilImg(), palB},
		OnError:  func(err error) { forwarded = err },
	}).Render(nil).(core.ScreenEffect)
	if scr.OnError == nil {
		t.Fatal("OverScreen did not forward OnError to core.ScreenEffect")
	}
	scr.OnError(sentinel)
	if forwarded != sentinel {
		t.Fatalf("OverScreen OnError received %v, want %v", forwarded, sentinel)
	}

	batch, size := makeSpriteBatchFixture()
	w, h := int(size.Width), int(size.Height)
	sceneDraw := &core.Drawing{}
	sceneDraw.SetFillColor(core.RGB(0x0b1220))
	sceneDraw.FillRect(0, 0, float32(size.Width), float32(size.Height))
	batch.Draw(sceneDraw)
	capturedFrame, hasGPU := renderCanvasFixture(t, sceneDraw, size)
	ref, err := chain.ReferenceWithTextures(capturedFrame, w, h, screenUniforms, []core.ImageSource{nilImg(), palB})
	if err != nil {
		t.Fatalf("OverScreen Chain.ReferenceWithTextures failed: %v", err)
	}
	if hasGPU && supportsWindowlessCanvasShaders(t) {
		imgs := make([]core.ImageSource, 1+len(scr.Images))
		imgs[0] = core.ImageSource{Pixels: capturedFrame, Size: size, Version: 1}
		copy(imgs[1:], scr.Images)
		outDraw := &core.Drawing{}
		outDraw.DrawShader(scr.Program.Paint(scr.Uniforms, imgs...), 0, 0, float32(w), float32(h))
		gpuOut, err := nsgotest.Render(outDraw, size, 1)
		if err != nil {
			t.Fatalf("nsgotest.Render OverScreen Kage shader failed: %v", err)
		}
		assertImageNear(t, "OverScreen GPU vs Reference", gpuOut, ref, 3)
	}
}

func nilImg() core.ImageSource { return core.ImageSource{} }

func TestMaxSampleOffsetValidationAndDerivation(t *testing.T) {
	// Compile rejects negative, NaN, and infinite Effect.MaxSampleOffset.
	for _, bad := range []float64{-1, -0.001, math.NaN(), math.Inf(1), math.Inf(-1)} {
		e := postfx.VignetteEffect()
		e.MaxSampleOffset = bad
		if _, err := postfx.Compile(e); err == nil {
			t.Errorf("Compile accepted invalid MaxSampleOffset %v", bad)
		}
	}

	// Nil chain reports 0.
	var nilChain *postfx.Chain
	if got := nilChain.MaxSampleOffset(nil); got != 0 {
		t.Fatalf("nil Chain.MaxSampleOffset = %v, want 0", got)
	}

	// Chained Shake + Bloom sums static numeric reaches.
	chain := postfx.MustCompile(postfx.ShakeEffect(), postfx.Bloom(), postfx.VignetteEffect())
	got := chain.MaxSampleOffset([]core.Uniforms{
		{"Amplitude": 6},
		{"Intensity": 1.5, "Radius": 4},
		{"Strength": 0.5},
	})
	if got != 10 {
		t.Fatalf("Shake(6)+Bloom(4) MaxSampleOffset = %v, want 10", got)
	}

	// Bloom with Intensity <= 0 or absent contributes 0.
	if got := chain.MaxSampleOffset([]core.Uniforms{
		{"Amplitude": 3},
		{"Intensity": 0, "Radius": 12},
	}); got != 3 {
		t.Fatalf("inactive Bloom contributed to MaxSampleOffset: got %v, want 3", got)
	}
	if got := chain.MaxSampleOffset([]core.Uniforms{
		{"Amplitude": math.NaN()},
		{"Intensity": 1, "Radius": math.Inf(1)},
	}); got != 0 {
		t.Fatalf("non-finite uniforms contributed to MaxSampleOffset: got %v, want 0", got)
	}

	// Effect.MaxSampleOffset acts as a floor and sums across custom and built-in passes.
	custom := invert
	custom.MaxSampleOffset = 5
	e2 := postfx.Bloom()
	e2.MaxSampleOffset = 2
	c2 := postfx.MustCompile(custom, e2)
	if got := c2.MaxSampleOffset(nil); got != 7 {
		t.Fatalf("static Effect.MaxSampleOffset sum = %v, want 7", got)
	}
	if got := c2.MaxSampleOffset([]core.Uniforms{nil, {"Intensity": 1, "Radius": 6}}); got != 11 {
		t.Fatalf("static+Bloom MaxSampleOffset = %v, want 11", got)
	}

	// Over and OverScreen take max(explicit, derived) and sanitize invalid explicit offsets.
	se := (postfx.Over{
		Chain:           chain,
		Uniforms:        []core.Uniforms{{"Amplitude": 6}, {"Intensity": 1, "Radius": 4}},
		MaxSampleOffset: 2,
	}).Render(nil).(core.ShaderEffect)
	if se.MaxSampleOffset != 10 {
		t.Fatalf("Over.MaxSampleOffset = %v, want 10 (derived > explicit)", se.MaxSampleOffset)
	}
	se = (postfx.Over{
		Chain:           chain,
		Uniforms:        []core.Uniforms{{"Amplitude": 6}},
		MaxSampleOffset: 15,
	}).Render(nil).(core.ShaderEffect)
	if se.MaxSampleOffset != 15 {
		t.Fatalf("Over.MaxSampleOffset = %v, want 15 (explicit > derived)", se.MaxSampleOffset)
	}
	for _, bad := range []float64{-5, math.NaN(), math.Inf(1)} {
		se = (postfx.Over{MaxSampleOffset: bad}).Render(nil).(core.ShaderEffect)
		if se.MaxSampleOffset != 0 {
			t.Fatalf("Over sanitized %v to %v, want 0", bad, se.MaxSampleOffset)
		}
		scr := (postfx.OverScreen{MaxSampleOffset: bad}).Render(nil).(core.ScreenEffect)
		if scr.MaxSampleOffset != 0 {
			t.Fatalf("OverScreen sanitized %v to %v, want 0", bad, scr.MaxSampleOffset)
		}
	}
}

func TestOverFallbacksAndValidation(t *testing.T) {
	// Empty chain and nil chain leave Program nil (zero-cost passthrough).
	empty := postfx.MustCompile()
	if se := (postfx.Over{Chain: empty, Children: []core.Node{core.Canvas{}}}).Render(nil).(core.ShaderEffect); se.Program != nil {
		t.Fatalf("empty chain Over Program = %v, want nil", se.Program)
	}
	if scr := (postfx.OverScreen{Chain: empty}).Render(nil).(core.ScreenEffect); scr.Program != nil {
		t.Fatalf("empty chain OverScreen Program = %v, want nil", scr.Program)
	}
	if se := (postfx.Over{Children: []core.Node{core.Canvas{}}}).Render(nil).(core.ShaderEffect); se.Program != nil {
		t.Fatalf("nil chain Over Program = %v, want nil", se.Program)
	}
	if scr := (postfx.OverScreen{}).Render(nil).(core.ScreenEffect); scr.Program != nil {
		t.Fatalf("nil chain OverScreen Program = %v, want nil", scr.Program)
	}

	// Chain.EffectImages returns nil for non-textured chains and packed auxiliary images for textured chains.
	vChain := postfx.MustCompile(postfx.VignetteEffect())
	if aux := vChain.EffectImages(nil); aux != nil {
		t.Fatalf("non-textured Chain.EffectImages = %+v, want nil", aux)
	}
	palA := makePaletteSource(1, []core.Color{core.RGB(0xff0000)}, []core.Color{core.RGB(0x00ff00)})
	palB := makePaletteSource(2, []core.Color{core.RGB(0xff0000)}, []core.Color{core.RGB(0x0000ff)})
	ramp := makePaletteSource(3, []core.Color{core.RGB(0x000000), core.RGB(0xffffff)})
	mixed := postfx.MustCompile(invert, postfx.PaletteSwap(palA), postfx.VignetteEffect(), postfx.PaletteRamp(ramp))
	if aux := mixed.EffectImages(nil); len(aux) != 2 || aux[0].Version != 1 || aux[1].Version != 3 {
		t.Fatalf("mixed Chain.EffectImages(nil) = %+v, want [v1, v3]", aux)
	}
	if aux := mixed.EffectImages([]core.ImageSource{{}, palB}); len(aux) != 2 || aux[0].Version != 2 || aux[1].Version != 3 {
		t.Fatalf("mixed Chain.EffectImages(override) = %+v, want [v2, v3]", aux)
	}

	// Unknown uniforms and invalid textures panic consistently with View.
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		fn()
	}
	assertPanics("Over unknown uniform", func() {
		(postfx.Over{Chain: vChain, Uniforms: []core.Uniforms{{"NoSuchUniform": 1}}}).Render(nil)
	})
	assertPanics("OverScreen unknown uniform", func() {
		(postfx.OverScreen{Chain: vChain, Uniforms: []core.Uniforms{{"NoSuchUniform": 1}}}).Render(nil)
	})
	assertPanics("Over nil chain with uniforms", func() {
		(postfx.Over{Uniforms: []core.Uniforms{{"Amount": 1}}}).Render(nil)
	})
	assertPanics("OverScreen nil chain with uniforms", func() {
		(postfx.OverScreen{Uniforms: []core.Uniforms{{"Amount": 1}}}).Render(nil)
	})
	assertPanics("Over texture for non-textured effect", func() {
		(postfx.Over{Chain: vChain, Textures: []core.ImageSource{palA}}).Render(nil)
	})
	assertPanics("OverScreen texture for non-textured effect", func() {
		(postfx.OverScreen{Chain: vChain, Textures: []core.ImageSource{palA}}).Render(nil)
	})
	assertPanics("Over nil chain with textures", func() {
		(postfx.Over{Textures: []core.ImageSource{palA}}).Render(nil)
	})
	assertPanics("OverScreen nil chain with textures", func() {
		(postfx.OverScreen{Textures: []core.ImageSource{palA}}).Render(nil)
	})
	assertPanics("Chain.EffectImages too many entries", func() {
		vChain.EffectImages([]core.ImageSource{{}, {}})
	})
}
