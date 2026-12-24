package postfx_test

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLensDistortionIdentityAndBarrelPincushion(t *testing.T) {
	chain := postfx.MustCompile(postfx.LensDistortionEffect())
	frame := sceneFrame()

	// Identity: K1=0, K2=0, Scale=1 (and omitted/non-positive/NaN defaults) reproduce input pixels exactly.
	for name, u := range map[string][]core.Uniforms{
		"nil":            nil,
		"identity":       {{"K1": 0, "K2": 0, "Scale": 1}},
		"omitted scale":  {{"K1": 0, "K2": 0}},
		"negative scale": {{"K1": 0, "K2": 0, "Scale": -2}},
		"nan uniforms":   {{"K1": math.NaN(), "K2": math.NaN(), "Scale": math.NaN()}},
	} {
		got, err := chain.Reference(frame, 32, 18, u)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got.Pix, frame.Pix) {
			t.Errorf("%s changed the frame", name)
		}
	}

	// Barrel distortion (positive K1) pulls corners inward so out-of-frame samples read transparent.
	barrel, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"K1": 0.4, "Scale": 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]int{{0, 0}, {63, 0}, {0, 35}, {63, 35}} {
		if c := barrel.RGBAAt(pt[0], pt[1]); c.A != 0 {
			t.Errorf("barrel corner (%d, %d) = %v, want transparent", pt[0], pt[1], c)
		}
	}
	// Scale > 1 zooms in on the sampled image so corners pulled in by barrel distortion stay filled.
	zoomed, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"K1": 0.4, "Scale": 1.4}})
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]int{{0, 0}, {63, 0}, {0, 35}, {63, 35}} {
		if c := zoomed.RGBAAt(pt[0], pt[1]); c.A == 0 {
			t.Errorf("zoomed barrel corner (%d, %d) is still transparent", pt[0], pt[1])
		}
	}

	// Pincushion distortion (negative K1) stretches corners outward, sampling inside the frame so corners stay opaque.
	pin, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"K1": -0.35, "Scale": 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]int{{0, 0}, {63, 0}, {0, 35}, {63, 35}} {
		if c := pin.RGBAAt(pt[0], pt[1]); c.A != 255 {
			t.Errorf("pincushion corner (%d, %d) = %v, want opaque sampled pixel", pt[0], pt[1], c)
		}
	}
	if bytes.Equal(barrel.Pix, pin.Pix) {
		t.Fatal("barrel and pincushion drew identical images")
	}

	// Single-tap check in fused chain: LensDistortionEffect calls upstream once.
	fused := postfx.MustCompile(invert, postfx.LensDistortionEffect())
	if got := strings.Count(fused.Source(), "p0_Effect("); got != 2 {
		t.Errorf("LensDistortionEffect calls upstream %d times (expected 1 definition + 1 call = 2):\n%s", got, fused.Source())
	}
}

func TestChromaticAberrationIdentityCenterAndGreenChannel(t *testing.T) {
	chain := postfx.MustCompile(postfx.ChromaticAberrationEffect())
	// Use an odd-sized high-contrast test frame so the exact geometric center lands on a pixel center.
	frame := image.NewRGBA(image.Rect(0, 0, 33, 19))
	for y := range 19 {
		for x := range 33 {
			c := color.RGBA{uint8((x * 7) % 256), uint8((y * 13) % 256), uint8(((x + y) * 9) % 256), 255}
			if (x/3+y/3)%2 == 0 {
				c = color.RGBA{240, 120, 40, 255}
			}
			frame.SetRGBA(x, y, c)
		}
	}

	// Amount = 0 (and omitted / non-finite) reproduces the input pixels exactly.
	for name, u := range map[string][]core.Uniforms{
		"nil":  nil,
		"zero": {{"Amount": 0}},
		"nan":  {{"Amount": math.NaN()}},
		"inf":  {{"Amount": math.Inf(1)}},
	} {
		got, err := chain.Reference(frame, 33, 19, u)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got.Pix, frame.Pix) {
			t.Errorf("%s changed the frame", name)
		}
	}

	// Non-zero Amount leaves the center pixel and every pixel's green channel unchanged, while shifting R and B away from the center.
	got, err := chain.Reference(frame, 33, 19, []core.Uniforms{{"Amount": 0.12}})
	if err != nil {
		t.Fatal(err)
	}
	if cGot, cWant := got.RGBAAt(16, 9), frame.RGBAAt(16, 9); cGot != cWant {
		t.Fatalf("center pixel = %v, want unchanged %v", cGot, cWant)
	}
	shifted := 0
	for y := range 19 {
		for x := range 33 {
			a, b := got.RGBAAt(x, y), frame.RGBAAt(x, y)
			if a.G != b.G {
				t.Fatalf("pixel (%d, %d) green = %d, want unchanged %d", x, y, a.G, b.G)
			}
			if a.A != b.A {
				t.Fatalf("pixel (%d, %d) alpha = %d, want unchanged %d", x, y, a.A, b.A)
			}
			if a.R != b.R || a.B != b.B {
				shifted++
			}
		}
	}
	if shifted == 0 {
		t.Fatal("chromatic aberration with Amount=0.12 did not shift any red or blue pixels")
	}

	// Custom Center keeps the custom optical center unshifted and changes the fringe elsewhere.
	offCenter, err := chain.Reference(frame, 33, 19, []core.Uniforms{{"Amount": 0.12, "Center": []float64{0.25, 0.25}}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(offCenter.Pix, got.Pix) {
		t.Fatal("custom Center produced the same picture as default center")
	}

	// Three-tap check in fused chain: ChromaticAberrationEffect calls upstream three times (1 def + 3 calls = 4).
	fused := postfx.MustCompile(invert, postfx.ChromaticAberrationEffect())
	if count := strings.Count(fused.Source(), "p0_Effect("); count != 4 {
		t.Errorf("ChromaticAberrationEffect upstream occurrences = %d, want 4 (1 def + 3 taps):\n%s", count, fused.Source())
	}
}

func TestFilmGrainIdentityDeterminismAndZeroMean(t *testing.T) {
	chain := postfx.MustCompile(postfx.FilmGrainEffect())
	frame := sceneFrame()

	// Strength = 0 (and negative / NaN) reproduces input pixels exactly.
	for name, u := range map[string][]core.Uniforms{
		"nil":      nil,
		"zero":     {{"Strength": 0, "Seed": 7, "Frame": 3}},
		"negative": {{"Strength": -0.5, "Seed": 7, "Frame": 3}},
		"nan":      {{"Strength": math.NaN(), "Seed": 7, "Frame": 3}},
	} {
		got, err := chain.Reference(frame, 32, 18, u)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got.Pix, frame.Pix) {
			t.Errorf("%s changed the frame", name)
		}
	}

	// Determinism: same Seed/Frame produces byte-identical output across runs.
	runA, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"Strength": 0.12, "Size": 1, "Seed": 7, "Frame": 2}})
	if err != nil {
		t.Fatal(err)
	}
	runB, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"Strength": 0.12, "Size": 1, "Seed": 7, "Frame": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(runA.Pix, runB.Pix) {
		t.Fatal("same Seed and Frame produced different pixels across runs")
	}

	// Different Seed or different Frame changes output (including high values > 4096).
	diffSeed, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"Strength": 0.12, "Size": 1, "Seed": 8, "Frame": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(runA.Pix, diffSeed.Pix) {
		t.Fatal("different Seed produced identical pixels")
	}
	diffFrame, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"Strength": 0.12, "Size": 1, "Seed": 7, "Frame": 3}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(runA.Pix, diffFrame.Pix) {
		t.Fatal("different Frame produced identical pixels")
	}
	highSeed, err := chain.Reference(frame, 64, 36, []core.Uniforms{{"Strength": 0.12, "Size": 1, "Seed": 7 + 4096, "Frame": 2}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(runA.Pix, highSeed.Pix) {
		t.Fatal("Seed + 4096 collided with Seed")
	}

	// Larger grain cell Size produces coherent blocks of identical noise on a flat frame.
	gray := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(gray, gray.Rect, image.NewUniform(color.RGBA{128, 128, 128, 255}), image.Point{}, draw.Src)
	coarse, err := chain.Reference(gray, 64, 64, []core.Uniforms{{"Strength": 0.2, "Size": 4, "Seed": 3, "Frame": 0}})
	if err != nil {
		t.Fatal(err)
	}
	for by := 0; by < 64; by += 4 {
		for bx := 0; bx < 64; bx += 4 {
			want := coarse.RGBAAt(bx, by)
			for dy := range 4 {
				for dx := range 4 {
					if got := coarse.RGBAAt(bx+dx, by+dy); got != want {
						t.Fatalf("4x4 grain cell (%d,%d)+(%d,%d) = %v, want %v", bx, by, dx, dy, got, want)
					}
				}
			}
		}
	}

	// Zero-mean check over a flat mid-gray frame: mean luminance shift stays within a small tolerance.
	noisy, err := chain.Reference(gray, 64, 64, []core.Uniforms{{"Strength": 0.2, "Size": 1, "Seed": 7, "Frame": 0}})
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	var varied int
	for y := range 64 {
		for x := range 64 {
			c := noisy.RGBAAt(x, y)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("luminance grain at (%d, %d) broke neutrality: %v", x, y, c)
			}
			if c.A != 255 {
				t.Fatalf("alpha at (%d, %d) = %d, want 255", x, y, c.A)
			}
			if c.R != 128 {
				varied++
			}
			sum += float64(c.R)
		}
	}
	if varied == 0 {
		t.Fatal("film grain produced no variation on gray frame")
	}
	meanShift := math.Abs(sum/(64*64) - 128)
	if !(meanShift <= 2.0) {
		t.Fatalf("mean luminance shift = %.3f levels on flat gray, want <= 2.0 (zero-mean noise)", meanShift)
	}

	// Transparent pixels stay transparent (zero grain added outside alpha).
	empty := image.NewRGBA(image.Rect(0, 0, 8, 8))
	emptyOut, err := chain.Reference(empty, 8, 8, []core.Uniforms{{"Strength": 1, "Seed": 1, "Frame": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(emptyOut.Pix, func(b uint8) bool { return b != 0 }) {
		t.Fatalf("transparent frame gained non-zero pixels: %v", emptyOut.Pix[:16])
	}

	// Single-tap check in fused chain.
	fused := postfx.MustCompile(invert, postfx.FilmGrainEffect())
	if count := strings.Count(fused.Source(), "p0_Effect("); count != 2 {
		t.Errorf("FilmGrainEffect upstream occurrences = %d, want 2 (1 def + 1 tap):\n%s", count, fused.Source())
	}
}

func TestLensEffectsTranslateToAllShaderBackendsAndMountOnView(t *testing.T) {
	cases := []struct {
		name     string
		effs     []postfx.Effect
		uniforms []core.Uniforms
	}{
		{"lens-distortion", []postfx.Effect{postfx.LensDistortionEffect()}, []core.Uniforms{lensUniforms}},
		{"chromatic-aberration", []postfx.Effect{postfx.ChromaticAberrationEffect()}, []core.Uniforms{chromaticAberrationUniforms}},
		{"film-grain", []postfx.Effect{postfx.FilmGrainEffect()}, []core.Uniforms{filmGrainUniforms}},
		{
			"full-lens-chain",
			[]postfx.Effect{postfx.LensDistortionEffect(), postfx.ChromaticAberrationEffect(), postfx.VignetteEffect(), postfx.FilmGrainEffect()},
			[]core.Uniforms{lensUniforms, chromaticAberrationUniforms, vignetteUniforms, filmGrainUniforms},
		},
	}

	if !hasShaderCompiler {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chain := postfx.MustCompile(tc.effs...)
			sources, err := nsgotest.TranslateShader(chain.Program())
			if err != nil {
				t.Fatalf("TranslateShader(%s): %v", tc.name, err)
			}
			if sources.MSL == "" || sources.HLSL == "" || sources.GLSL == "" || sources.GLES == "" {
				t.Fatalf("TranslateShader(%s) produced empty backend output: msl=%d hlsl=%d glsl=%d gles=%d",
					tc.name, len(sources.MSL), len(sources.HLSL), len(sources.GLSL), len(sources.GLES))
			}

			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return postfx.View{
					Chain:    chain,
					Frame:    core.ImageSource{Pixels: sceneFrame(), Version: 1},
					Uniforms: tc.uniforms,
					Style:    core.Style{Width: core.Pt(64), Height: core.Pt(36)},
					TestID:   "lens-view",
				}
			}, nsgotest.Size(core.Points(64), core.Points(36)))
			sh := app.FindMounted("id:lens-view").Shader
			if sh == nil {
				t.Fatalf("%s: view mounted no shader", tc.name)
			}
			if sh.Role != nsgotest.ShaderFill || sh.WGSL {
				t.Fatalf("%s: role=%v WGSL=%v, want Kage ShaderFill", tc.name, sh.Role, sh.WGSL)
			}

			// On a real GPU target (-target), capture the rendered view and verify it matches Reference within tolerance.
			if nsgotest.Target() != "" {
				want, err := chain.Reference(sceneFrame(), 64, 36, tc.uniforms)
				if err != nil {
					t.Fatalf("Reference: %v", err)
				}
				got := app.Capture()
				if got.Bounds().Dx() >= 64 && got.Bounds().Dy() >= 36 {
					var diffs int
					for y := range 36 {
						for x := range 64 {
							a := color.RGBAModel.Convert(got.At(x, y)).(color.RGBA)
							b := want.RGBAAt(x, y)
							if absDiffU8(a.R, b.R) > 4 || absDiffU8(a.G, b.G) > 4 || absDiffU8(a.B, b.B) > 4 {
								diffs++
							}
						}
					}
					if !(float64(diffs)/(64*36) <= 0.02) {
						t.Fatalf("%s GPU output differed from Reference on %d/%d pixels", tc.name, diffs, 64*36)
					}
				}
			}
		})
	}

	// Verify animated uniforms bind on the frame clock without commits.
	chain := postfx.MustCompile(postfx.LensDistortionEffect(), postfx.ChromaticAberrationEffect(), postfx.FilmGrainEffect())
	var clock *core.AnimatedValue
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock = postfx.Clock(cx, time.Second)
		return postfx.View{
			Chain: chain,
			Frame: core.ImageSource{Pixels: sceneFrame(), Version: 1},
			Uniforms: []core.Uniforms{
				{"K1": clock, "Scale": 1.05},
				{"Amount": clock},
				{"Strength": 0.1, "Frame": clock},
			},
			Style:  core.Style{Width: core.Pt(64), Height: core.Pt(36)},
			TestID: "animated-lens",
		}
	})
	sh := app.FindMounted("id:animated-lens").Shader
	if sh == nil {
		t.Fatal("animated lens view mounted no shader")
	}
	nodeHits := 0
	for _, n := range sh.Nodes {
		if n.Node == clock.AnimatedNodeID() {
			nodeHits++
		}
	}
	if nodeHits != 3 {
		t.Fatalf("animated clock bound to %d lanes, want 3 (K1, Amount, Frame): %v", nodeHits, sh.Nodes)
	}
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
