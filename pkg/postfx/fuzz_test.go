package postfx_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo/core"
)

// FuzzCompile checks that any source either fails to compile with an error naming the effect, or compiles alone and chained after another effect into a program whose source declares the effect under the chain's names.
func FuzzCompile(f *testing.F) {
	for _, src := range []string{
		invertSource,
		blurSource,
		"package main\n\nfunc Effect(pos vec2) vec4 {\n\treturn Input(pos)\n}\n",
		"package main\n\nvar Tint vec4\n\nfunc Effect(pos vec2) vec4 {\n\treturn Input(pos) * Tint\n}\n",
		"package main\n\nfunc Effect(pos vec2) vec4 {\n\tInput := pos\n\treturn vec4(Input, 0, 1)\n}\n",
		"package main\n\nfunc Effect(pos vec2) vec4 {\n\treturn (\n}\n",
		"package main\n\nimport \"math\"\n",
		"",
	} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		e := postfx.Effect{Name: "fuzz", Source: src}
		c, err := postfx.Compile(postfx.Effect{Source: blurSource}, e)
		if err != nil {
			if !strings.HasPrefix(err.Error(), "postfx: ") {
				t.Fatalf("an error without the package's prefix: %v", err)
			}
			return
		}
		if c.Len() != 2 || !strings.Contains(c.Source(), "p1_Effect") {
			t.Fatalf("a chain of %d effects:\n%s", c.Len(), c.Source())
		}
		if _, err := postfx.Compile(e); err != nil {
			t.Fatalf("it compiled chained but not alone: %v", err)
		}
	})
}

// FuzzScreenEffects checks that shake, lens distortion, chromatic aberration, vignette, film grain and flash draw a premultiplied picture at any uniforms, NaN and infinities among them, and that the shake moves the frame no farther than its amplitude.
func FuzzScreenEffects(f *testing.F) {
	f.Add(0.9, 0.35, 0.6, 0.4, 3.0, 0.05, 12.0, 0.3)
	f.Add(1.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0)
	f.Add(-1.0, 2.0, -3.0, -0.5, 1e9, 1e6, -5.0, 100.0)
	f.Add(math.NaN(), math.Inf(1), math.Inf(-1), math.NaN(), math.Inf(1), math.NaN(), 1.0, math.NaN())
	chain := postfx.MustCompile(
		postfx.ShakeEffect(),
		postfx.LensDistortionEffect(),
		postfx.ChromaticAberrationEffect(),
		postfx.VignetteEffect(),
		postfx.FilmGrainEffect(),
		postfx.FlashEffect(),
	)
	lens := postfx.MustCompile(
		postfx.LensDistortionEffect(),
		postfx.ChromaticAberrationEffect(),
		postfx.FilmGrainEffect(),
	)
	shake := postfx.MustCompile(postfx.ShakeEffect())
	f.Fuzz(func(t *testing.T, strength, radius, softness, amount, amplitude, seconds, frequency, phase float64) {
		u := []core.Uniforms{
			{"Amplitude": amplitude, "Time": seconds, "Frequency": frequency, "Phase": []float64{phase, -phase, 2 * phase, 0}},
			{"K1": radius, "K2": softness, "Scale": strength},
			{"Amount": amount, "Center": []float64{seconds, phase}},
			{"Strength": strength, "Radius": radius, "Softness": softness, "Color": []float64{softness, radius, strength}},
			{"Strength": strength, "Size": radius, "Seed": frequency, "Frame": amplitude},
			{"Amount": amount, "Color": core.RGB(0x80ff40)},
		}
		img, err := chain.Reference(sceneFrame(), 16, 9, u)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(img.Pix); i += 4 {
			p := img.Pix[i : i+4]
			if p[0] > p[3] || p[1] > p[3] || p[2] > p[3] {
				t.Fatalf("pixel %d is not premultiplied: %v", i/4, p)
			}
		}
		lensImg, err := lens.Reference(sceneFrame(), 16, 9, []core.Uniforms{u[1], u[2], u[4]})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(lensImg.Pix); i += 4 {
			p := lensImg.Pix[i : i+4]
			if p[0] > p[3] || p[1] > p[3] || p[2] > p[3] {
				t.Fatalf("lens pixel %d is not premultiplied: %v", i/4, p)
			}
		}
		x, y := postfx.ShakeOffset(amplitude, seconds, frequency, [4]float64{phase, -phase, 2 * phase, 0})
		if limit := math.Abs(amplitude) * (1 + 1e-9); !(math.Abs(x) <= limit) || !(math.Abs(y) <= limit) {
			t.Fatalf("offset (%g, %g) past amplitude %g", x, y, amplitude)
		}
		// A uniform that is not finite leaves the frame where it is.
		finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
		if !finite(amplitude) || !finite(seconds) || !finite(frequency) || !finite(phase) {
			if x != 0 || y != 0 {
				t.Fatalf("a uniform that is not finite moved the frame by (%g, %g)", x, y)
			}
			got, err := shake.Reference(sceneFrame(), 16, 9, u[:1])
			if err != nil {
				t.Fatal(err)
			}
			still, _ := shake.Reference(sceneFrame(), 16, 9, nil)
			if !slices.Equal(got.Pix, still.Pix) {
				t.Fatal("a uniform that is not finite drew the frame moved")
			}
		}
	})
}
