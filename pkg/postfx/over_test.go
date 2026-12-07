package postfx_test

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/postfx"
	"github.com/nsgo-dev/game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestOverCompilesAndTranslatesAllBuiltinNonTexturedEffects(t *testing.T) {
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
		{"full-pipeline", []postfx.Effect{
			postfx.ShakeEffect(),
			postfx.Bloom(),
			postfx.CRT(),
			postfx.LensDistortionEffect(),
			postfx.ChromaticAberrationEffect(),
			postfx.VignetteEffect(),
			postfx.FilmGrainEffect(),
			postfx.ColorVisionEffect(postfx.ColorVisionDeuteranopia, 0.5, true),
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
			if se.Program == nil {
				t.Fatal("Over left Program nil for built-in non-textured chain")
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
				t.Fatal("OverScreen did not reuse the chain's compiled WGSL program")
			}
		})
	}
}

func TestOverSpriteBatchCanvasMountsShaderAndPreservesTouches(t *testing.T) {
	// Build a minimal 16x16 sprite atlas with a bright cyan square sprite.
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 2; y < 14; y++ {
		for x := 2; x < 14; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 56, G: 189, B: 248, A: 255})
		}
	}
	atlas := &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Size: core.Size{Width: 16, Height: 16}, Version: 1},
		Frames: map[string]sprite.Frame{
			"ship": {Name: "ship", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16, PivotX: 8, PivotY: 8},
		},
	}
	batch := &sprite.Batch{Atlas: atlas}
	ship := sprite.NewSprite(atlas.Frames["ship"])
	ship.X, ship.Y = 32, 24
	batch.Sprites = []*sprite.Sprite{&ship}

	chain := postfx.MustCompile(postfx.ShakeEffect(), postfx.VignetteEffect(), postfx.FlashEffect())
	uniforms := []core.Uniforms{
		{"Amplitude": 4.0, "Time": 0.25, "Frequency": 12.0, "Phase": []float64{0.1, 0.2, 0.3, 0.4}},
		{"Strength": 0.5, "Radius": 0.3, "Softness": 0.5, "Color": core.RGB(0x000000)},
		{"Amount": 0.25, "Color": core.RGB(0xffffff)},
	}

	var pressed, touched, drew bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return postfx.Over{
			TestID:   "world-over",
			Chain:    chain,
			Uniforms: uniforms,
			Style:    core.Style{Width: core.Pt(64), Height: core.Pt(48)},
			Children: []core.Node{
				core.View{
					TestID:  "world-hit",
					Style:   core.Style{Width: core.Pt(64), Height: core.Pt(48)},
					OnPress: func(core.PressEvent) { pressed = true },
					OnTouch: func(core.TouchEvent) { touched = true },
					Children: []core.Node{
						core.Canvas{
							TestID: "world-canvas",
							Style:  core.Style{Width: core.Pt(64), Height: core.Pt(48)},
							Draw: func(d *core.Drawing, _ core.Size) {
								drew = true
								batch.Draw(d)
							},
						},
					},
				},
			},
		}
	}, nsgotest.Size(64, 48))

	if !drew {
		t.Fatal("child core.Canvas with sprite.Batch did not draw")
	}

	sh := app.FindMounted("id:world-over").Shader
	if sh == nil {
		t.Fatal("Over mounted no shader")
	}
	if sh.Role != nsgotest.ShaderEffect || !sh.WGSL {
		t.Fatalf("Over mounted role=%v WGSL=%v, want ShaderEffect WGSL=true", sh.Role, sh.WGSL)
	}
	if sh.Pictures == 0 {
		t.Fatal("Over shader does not request a picture of its children")
	}
	if sh.Overflow != 4 {
		t.Fatalf("Over Overflow = %v, want 4 derived from Shake Amplitude", sh.Overflow)
	}
	for _, want := range []float64{4.0, 0.25, 12.0, 0.5} {
		if !slices.Contains(sh.Lanes, want) {
			t.Fatalf("Over Lanes = %v, missing uniform value %v", sh.Lanes, want)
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
		Touches: []core.Touch{{ID: 1, PagePosition: core.Point{X: 32, Y: 24}, Changed: true}},
	})
	if !touched {
		t.Fatal("child inside Over did not receive touch event")
	}

	// The same chain and uniforms drive Chain.Reference headless for pixel verification.
	frame := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 24 - 6; y < 24+6; y++ {
		for x := 32 - 6; x < 32+6; x++ {
			frame.SetRGBA(x, y, color.RGBA{R: 56, G: 189, B: 248, A: 255})
		}
	}
	ref, err := chain.Reference(frame, 64, 48, uniforms)
	if err != nil {
		t.Fatalf("Chain.Reference failed: %v", err)
	}
	// Flash Amount=0.25 toward white lifts background pixels from (0,0,0,0) to (64,64,64,64).
	corner := ref.RGBAAt(0, 0)
	if math.Abs(float64(corner.R)-64) > 2 || math.Abs(float64(corner.A)-64) > 2 {
		t.Fatalf("reference corner = %+v, want near {64 64 64 64}", corner)
	}
}

func TestOverAnimatedUniformsAndUniformsFunc(t *testing.T) {
	chain := postfx.MustCompile(postfx.ShakeEffect(), postfx.FlashEffect())
	var shake *postfx.Shake
	var flash *postfx.Flash
	var flashAmt *core.Signal[float64]

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shake = postfx.NewShake(cx, postfx.ShakeConfig{Seed: 7})
		flash = postfx.NewFlash(cx, postfx.FlashConfig{Color: core.RGB(0x38BDF8)})
		flashAmt = core.NewSignal(cx, 0.15)
		return core.View{Children: []core.Node{
			postfx.Over{
				TestID:          "animated-over",
				Chain:           chain,
				Uniforms:        []core.Uniforms{shake.Uniforms(), flash.Uniforms()},
				MaxSampleOffset: 8,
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
			core.View{
				TestID:  "bump",
				Style:   core.Style{Width: core.Pt(20), Height: core.Pt(20)},
				OnPress: func(core.PressEvent) { flashAmt.Set(0.6) },
			},
		}}
	})

	sh := app.FindMounted("id:animated-over").Shader
	if sh == nil || sh.Role != nsgotest.ShaderEffect || !sh.WGSL {
		t.Fatalf("animated Over shader = %+v, want WGSL ShaderEffect", sh)
	}
	if sh.Overflow != 8 {
		t.Fatalf("animated Over Overflow = %v, want 8", sh.Overflow)
	}
	// Shake binds 6 animated nodes (Amplitude, Time, 4 Phase lanes) + Flash binds 1 (Amount).
	if len(sh.Nodes) < 7 {
		t.Fatalf("animated Over bound %d animated nodes, want >= 7: %v", len(sh.Nodes), sh.Nodes)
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
	app.Press("id:bump")
	react = app.FindMounted("id:reactive-over").Shader
	if react == nil || !slices.Contains(react.Lanes, 0.6) {
		t.Fatalf("reactive Over updated lanes = %v, want 0.6", react)
	}
}

func TestOverScreenMountsWholeSurfaceShaderAndReactsToUniformsFunc(t *testing.T) {
	chain := postfx.MustCompile(postfx.Bloom(), postfx.FlashEffect())
	var amount *core.Signal[float64]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		amount = core.NewSignal(cx, 0.2)
		return core.View{TestID: "screen-root", Children: []core.Node{
			postfx.OverScreen{
				Chain: chain,
				Uniforms: []core.Uniforms{
					{"Threshold": 0.6, "Intensity": 1.2, "Radius": 5},
					{"Amount": 0.2, "Color": core.RGB(0xffffff)},
				},
				UniformsFunc: func() []core.Uniforms {
					return []core.Uniforms{
						{"Threshold": 0.6, "Intensity": 1.2, "Radius": 5},
						{"Amount": amount.Get(), "Color": core.RGB(0xffffff)},
					}
				},
			},
			core.View{
				TestID:  "flash-btn",
				Style:   core.Style{Width: core.Pt(30), Height: core.Pt(30)},
				OnPress: func(core.PressEvent) { amount.Set(0.8) },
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

	sh := findScreenShader()
	if sh == nil || !sh.WGSL || sh.Pictures == 0 {
		t.Fatalf("OverScreen shader = %+v, want WGSL ShaderScreen with content picture", sh)
	}
	if sh.Overflow != 5 {
		t.Fatalf("OverScreen Overflow = %v, want 5 derived from Bloom Radius", sh.Overflow)
	}
	if !slices.Contains(sh.Lanes, 0.2) {
		t.Fatalf("OverScreen initial lanes = %v, want 0.2", sh.Lanes)
	}
	app.Press("id:flash-btn")
	sh = findScreenShader()
	if sh == nil || !slices.Contains(sh.Lanes, 0.8) {
		t.Fatalf("OverScreen updated lanes = %v, want 0.8", sh)
	}
}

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

func TestOverFallbacksAndUniformValidation(t *testing.T) {
	// Empty chain leaves Program nil (zero-cost passthrough).
	empty := postfx.MustCompile()
	if se := (postfx.Over{Chain: empty, Children: []core.Node{core.Canvas{}}}).Render(nil).(core.ShaderEffect); se.Program != nil {
		t.Fatalf("empty chain Over Program = %v, want nil", se.Program)
	}
	if scr := (postfx.OverScreen{Chain: empty}).Render(nil).(core.ScreenEffect); scr.Program != nil {
		t.Fatalf("empty chain OverScreen Program = %v, want nil", scr.Program)
	}

	// Custom Kage effect runs its compiled Kage program directly in Over and OverScreen.
	customChain := postfx.MustCompile(invert)
	se := (postfx.Over{
		Chain:    customChain,
		Uniforms: []core.Uniforms{{"Amount": 0.5}},
		Children: []core.Node{core.Canvas{TestID: "world"}},
	}).Render(nil).(core.ShaderEffect)
	if se.Program != customChain.Program() || len(se.Children) != 1 {
		t.Fatalf("custom Kage Over = %#v, want Chain.Program() with child preserved", se)
	}
	if len(se.Images) != 0 {
		t.Fatalf("custom Kage Over Images = %v, want empty", se.Images)
	}
	scr := (postfx.OverScreen{
		Chain:    customChain,
		Uniforms: []core.Uniforms{{"Amount": 0.5}},
	}).Render(nil).(core.ScreenEffect)
	if scr.Program != customChain.Program() {
		t.Fatalf("custom Kage OverScreen Program = %v, want Chain.Program()", scr.Program)
	}

	// Textured built-in effect (PaletteSwap) runs its Kage program and binds auxiliary Images.
	pal := postfx.PaletteImage(
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x00ff00)},
	)
	palSrc := core.ImageSource{Pixels: pal, Version: 1}
	palChain := postfx.MustCompile(postfx.PaletteSwap(palSrc))
	se = (postfx.Over{
		Chain:    palChain,
		Uniforms: []core.Uniforms{{"Amount": 1, "Row": 1}},
		Children: []core.Node{core.Canvas{}},
	}).Render(nil).(core.ShaderEffect)
	if se.Program != palChain.Program() {
		t.Fatalf("PaletteSwap Over Program = %v, want Chain.Program()", se.Program)
	}
	if len(se.Images) != 1 || !se.Images[0].Same(palSrc) {
		t.Fatalf("PaletteSwap Over Images = %+v, want [palSrc]", se.Images)
	}

	// Textures override replaces the effect's default texture; TexturesFunc wires ImagesFunc.
	altPal := postfx.PaletteImage(
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x0000ff)},
	)
	altSrc := core.ImageSource{Pixels: altPal, Version: 2}
	se = (postfx.Over{
		Chain:    palChain,
		Uniforms: []core.Uniforms{{"Amount": 1, "Row": 1}},
		Textures: []core.ImageSource{altSrc},
		Children: []core.Node{core.Canvas{}},
	}).Render(nil).(core.ShaderEffect)
	if len(se.Images) != 1 || !se.Images[0].Same(altSrc) {
		t.Fatalf("PaletteSwap Over override Images = %+v, want [altSrc]", se.Images)
	}
	se = (postfx.Over{
		Chain:        palChain,
		TexturesFunc: func() []core.ImageSource { return []core.ImageSource{altSrc} },
	}).Render(nil).(core.ShaderEffect)
	if se.ImagesFunc == nil || len(se.ImagesFunc()) != 1 || !se.ImagesFunc()[0].Same(altSrc) {
		t.Fatalf("PaletteSwap Over ImagesFunc did not return [altSrc]")
	}

	// Unknown uniform or mismatched texture panics consistently with View.
	assertPanics := func(name string, fn func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		fn()
	}
	vChain := postfx.MustCompile(postfx.VignetteEffect())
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
		(postfx.Over{Chain: vChain, Textures: []core.ImageSource{palSrc}}).Render(nil)
	})
	assertPanics("OverScreen texture for non-textured effect", func() {
		(postfx.OverScreen{Chain: vChain, Textures: []core.ImageSource{palSrc}}).Render(nil)
	})
	assertPanics("Over nil chain with textures", func() {
		(postfx.Over{Textures: []core.ImageSource{palSrc}}).Render(nil)
	})
	assertPanics("OverScreen nil chain with textures", func() {
		(postfx.OverScreen{Textures: []core.ImageSource{palSrc}}).Render(nil)
	})
}

func TestOverAndOverScreenMountCustomKageAndTexturedChains(t *testing.T) {
	pal := postfx.PaletteImage(
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x00ff00)},
	)
	pal2 := postfx.PaletteImage(
		[]core.Color{core.RGB(0xff0000)},
		[]core.Color{core.RGB(0x0000ff)},
	)
	src1 := core.ImageSource{Pixels: pal, Version: 1}
	src2 := core.ImageSource{Pixels: pal2, Version: 2}
	chain := postfx.MustCompile(invert, postfx.PaletteSwap(src1))

	var useAlt *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		useAlt = core.NewSignal(cx, false)
		texFn := func() []core.ImageSource {
			if useAlt.Get() {
				return []core.ImageSource{{}, src2}
			}
			return []core.ImageSource{{}, src1}
		}
		return core.View{TestID: "kage-root", Children: []core.Node{
			postfx.Over{
				TestID:       "kage-over",
				Chain:        chain,
				Uniforms:     []core.Uniforms{{"Amount": 0.4}, {"Amount": 1, "Row": 1}},
				TexturesFunc: texFn,
				Style:        core.Style{Width: core.Pt(64), Height: core.Pt(48)},
				Children:     []core.Node{core.Canvas{Style: core.Style{Width: core.Pt(64), Height: core.Pt(48)}}},
			},
			postfx.OverScreen{
				Chain:        chain,
				Uniforms:     []core.Uniforms{{"Amount": 0.2}, {"Amount": 1, "Row": 1}},
				TexturesFunc: texFn,
			},
			core.View{
				TestID:  "swap-pal",
				Style:   core.Style{Width: core.Pt(20), Height: core.Pt(20)},
				OnPress: func(core.PressEvent) { useAlt.Set(true) },
			},
		}}
	}, nsgotest.Size(64, 80))

	sh := app.FindMounted("id:kage-over").Shader
	if sh == nil {
		t.Fatal("Over mounted no Kage shader")
	}
	if sh.Role != nsgotest.ShaderEffect || sh.WGSL {
		t.Fatalf("Over mounted role=%v WGSL=%v, want ShaderEffect WGSL=false", sh.Role, sh.WGSL)
	}
	if sh.Pictures == 0 {
		t.Fatal("Kage Over shader does not request a picture of its children")
	}
	if !slices.Contains(sh.Lanes, 0.4) {
		t.Fatalf("Kage Over Lanes = %v, missing Amount=0.4", sh.Lanes)
	}
	// Slot 0 is reserved for the captured picture; slot 1 holds the PaletteSwap texture.
	if len(sh.Images) != 2 || sh.Images[1].Version != 1 || sh.Images[1].Pixels == nil || sh.Images[1].Pixels.RGBAAt(0, 1) != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("Kage Over Images = %+v, want [zero, version=1 green palette]", sh.Images)
	}

	findScreenShader := func() *nsgotest.Shader {
		for _, c := range app.FindMounted("id:kage-root").Children {
			if c.Shader != nil && c.Shader.Role == nsgotest.ShaderScreen {
				return c.Shader
			}
		}
		return nil
	}
	scr := findScreenShader()
	if scr == nil || scr.WGSL || scr.Pictures == 0 {
		t.Fatalf("Kage OverScreen shader = %+v, want Kage ShaderScreen with content picture", scr)
	}
	if len(scr.Images) != 2 || scr.Images[1].Version != 1 || scr.Images[1].Pixels == nil || scr.Images[1].Pixels.RGBAAt(0, 1) != (color.RGBA{G: 255, A: 255}) {
		t.Fatalf("Kage OverScreen Images = %+v, want [zero, version=1 green palette]", scr.Images)
	}

	app.Press("id:swap-pal")
	sh = app.FindMounted("id:kage-over").Shader
	if len(sh.Images) != 2 || sh.Images[1].Version != 2 || sh.Images[1].Pixels == nil || sh.Images[1].Pixels.RGBAAt(0, 1) != (color.RGBA{B: 255, A: 255}) {
		t.Fatalf("Kage Over updated Images = %+v, want [zero, version=2 blue palette]", sh.Images)
	}
	scr = findScreenShader()
	if len(scr.Images) != 2 || scr.Images[1].Version != 2 || scr.Images[1].Pixels == nil || scr.Images[1].Pixels.RGBAAt(0, 1) != (color.RGBA{B: 255, A: 255}) {
		t.Fatalf("Kage OverScreen updated Images = %+v, want [zero, version=2 blue palette]", scr.Images)
	}
}
