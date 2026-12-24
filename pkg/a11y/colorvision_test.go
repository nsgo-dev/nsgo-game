package a11y_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestColorVisionFilterFromSettingsAndAssist(t *testing.T) {
	// Default / none returns no filter.
	if _, ok := a11y.ColorVisionFilter(save.DefaultSettings().Accessibility); ok {
		t.Fatal("expected ColorVisionFilter(default) to return false")
	}
	if _, ok := a11y.ColorVisionFilter(save.AccessibilitySettings{ColorBlindMode: "normal"}); ok {
		t.Fatal("expected ColorVisionFilter(normal) to return false")
	}
	if _, ok := a11y.ColorVisionFilter(save.AccessibilitySettings{
		ColorBlindMode:        "protanopia",
		ColorBlindSeverity:    0,
		ColorBlindSeveritySet: true,
	}); ok {
		t.Fatal("expected ColorVisionFilter with explicit 0 severity to return false")
	}

	// Unset severity defaults to 1.0 when a deficiency mode is chosen.
	eff, ok := a11y.ColorVisionFilter(save.AccessibilitySettings{ColorBlindMode: "deuteranopia"})
	if !ok {
		t.Fatal("expected ColorVisionFilter(deuteranopia) to return true")
	}
	chain := postfx.MustCompile(eff)
	frame := image.NewRGBA(image.Rect(0, 0, 2, 1))
	frame.SetRGBA(0, 0, color.RGBA{0xCC, 0x22, 0x22, 255})
	frame.SetRGBA(1, 0, color.RGBA{0x22, 0xAA, 0x22, 255})
	got, err := chain.Reference(frame, 2, 1, nil)
	if err != nil {
		t.Fatalf("Reference: %v", err)
	}
	if got.RGBAAt(0, 0) == frame.RGBAAt(0, 0) {
		t.Fatal("expected deuteranopia correction filter to alter red swatch")
	}

	// Assist exposes ColorBlindSeverity and ColorVisionFilter backed by shared settings store.
	var assist *a11y.Assist
	var store *save.DefaultSettingsStore
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store = save.NewStorageSettingsStore(cx.Storage(), "cvd_test")
		assist = a11y.NewAssistFromSettings(cx, store)
		return core.View{}
	})
	app.Settle()

	if assist.ColorBlindSeverity() != 1.0 {
		t.Fatalf("default ColorBlindSeverity = %v, want 1.0", assist.ColorBlindSeverity())
	}
	if _, ok := assist.ColorVisionFilter(); ok {
		t.Fatal("expected no filter when ColorVision is normal")
	}

	app.Post(func() {
		if err := assist.SetColorVision(a11y.VisionProtanopia); err != nil {
			t.Errorf("SetColorVision: %v", err)
		}
		if err := assist.SetColorBlindSeverity(0.75); err != nil {
			t.Errorf("SetColorBlindSeverity: %v", err)
		}
	})
	app.Settle()

	if !(math.Abs(assist.ColorBlindSeverity()-0.75) <= 1e-6) {
		t.Fatalf("ColorBlindSeverity = %v, want 0.75", assist.ColorBlindSeverity())
	}
	if _, ok := assist.ColorVisionFilter(); !ok {
		t.Fatal("expected active ColorVisionFilter for protanopia at 0.75")
	}

	// Setting explicit severity 0 disables the filter without clearing the mode.
	app.Post(func() {
		if err := assist.SetColorBlindSeverity(0); err != nil {
			t.Errorf("SetColorBlindSeverity(0): %v", err)
		}
	})
	app.Settle()
	if assist.ColorBlindSeverity() != 0 {
		t.Fatalf("ColorBlindSeverity = %v, want 0", assist.ColorBlindSeverity())
	}
	if _, ok := assist.ColorVisionFilter(); ok {
		t.Fatal("expected ColorVisionFilter to be disabled at severity 0")
	}
}

func TestSimulateAtDaltonizeAndColorDistance(t *testing.T) {
	red := core.RGB(0xCC2222)
	green := core.RGB(0x22AA22)

	for _, mode := range []a11y.ColorVision{a11y.VisionProtanopia, a11y.VisionDeuteranopia, a11y.VisionTritanopia} {
		// SimulateAt at 1.0 matches Simulate exactly.
		if got, want := a11y.SimulateAt(red, mode, 1.0), a11y.Simulate(red, mode); got != want {
			t.Errorf("%s: SimulateAt(1.0) = %#08x, want %#08x", mode, uint32(got), uint32(want))
		}
		// SimulateAt at 0 returns original.
		if got := a11y.SimulateAt(red, mode, 0); got != red {
			t.Errorf("%s: SimulateAt(0) = %#08x, want %#08x", mode, uint32(got), uint32(red))
		}
		// ColorVisionSimulation builds a valid effect.
		if _, ok := a11y.ColorVisionSimulation(mode, 1.0); !ok {
			t.Errorf("%s: expected ColorVisionSimulation to return true", mode)
		}
	}
	if _, ok := a11y.ColorVisionSimulation(a11y.VisionNormal, 1.0); ok {
		t.Error("expected ColorVisionSimulation(VisionNormal) to return false")
	}

	// Daltonize raises simulated distance between red and green for red-green deficiencies.
	for _, mode := range []a11y.ColorVision{a11y.VisionProtanopia, a11y.VisionDeuteranopia} {
		before := a11y.ColorDistance(a11y.Simulate(red, mode), a11y.Simulate(green, mode))
		after := a11y.ColorDistance(
			a11y.Simulate(a11y.Daltonize(red, mode, 1.0), mode),
			a11y.Simulate(a11y.Daltonize(green, mode, 1.0), mode),
		)
		if !(after > before+5.0) {
			t.Errorf("%s: Daltonize did not increase simulated distance: before=%.1f after=%.1f", mode, before, after)
		}
	}
}

// wcagLuminance is the WCAG 2.x relative luminance of c, computed independently of the package so the achromatopsia assertions do not share its helper.
func wcagLuminance(c core.Color) float64 {
	lin := func(u float64) float64 {
		if u <= 0.04045 {
			return u / 12.92
		}
		return math.Pow((u+0.055)/1.055, 2.4)
	}
	r, g, b, _ := c.Components()
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func TestAchromatopsiaSimulatesLuminanceEquivalentGrey(t *testing.T) {
	mode, ok := a11y.ParseColorVision(" Achromatopsia ")
	if !ok || mode != a11y.VisionAchromatopsia {
		t.Fatalf("ParseColorVision(achromatopsia) = (%v, %v), want (VisionAchromatopsia, true)", mode, ok)
	}
	if got := a11y.VisionAchromatopsia.String(); got != "achromatopsia" {
		t.Fatalf("VisionAchromatopsia.String() = %q, want achromatopsia", got)
	}

	for _, c := range []core.Color{
		core.RGB(0xE15759), core.RGB(0x59A14F), core.RGB(0x4E79A7), core.RGB(0xF28E2B),
		core.RGB(0x56B4E9), core.RGB(0xF0E442), core.RGB(0xFF0000), core.RGB(0x00FF00),
		core.RGB(0x0000FF), core.RGB(0x123456), core.RGB(0xFFFFFF), core.RGB(0x000000),
		core.Color(0xD982B580),
	} {
		got := a11y.Simulate(c, a11y.VisionAchromatopsia)
		r, g, b := uint8(got>>24), uint8(got>>16), uint8(got>>8)
		if r != g || g != b {
			t.Errorf("Simulate(%#08x, achromatopsia) = %#08x, want a grey", uint32(c), uint32(got))
			continue
		}
		if got&0xff != c&0xff {
			t.Errorf("Simulate(%#08x, achromatopsia) alpha = %#02x, want %#02x", uint32(c), uint32(got&0xff), uint32(c&0xff))
		}
		// The grey is 8-bit, so its luminance can differ from c's only by the rounding to the nearest grey level: less than one level's step either side.
		want := wcagLuminance(c)
		step := 0.0
		for _, n := range []int{int(r) - 1, int(r) + 1} {
			if n < 0 || n > 255 {
				continue
			}
			nb := uint32(n)
			step = math.Max(step, math.Abs(wcagLuminance(core.Color(nb<<24|nb<<16|nb<<8|0xff))-wcagLuminance(got|0xff)))
		}
		if d := math.Abs(wcagLuminance(got) - want); !(d <= step/2+1e-12) {
			t.Errorf("Simulate(%#08x, achromatopsia) = %#08x, luminance %.6f, want %.6f (off by %.6f, half step %.6f)", uint32(c), uint32(got), wcagLuminance(got), want, d, step/2)
		}
		if at := a11y.SimulateAt(c, a11y.VisionAchromatopsia, 1); at != got {
			t.Errorf("SimulateAt(%#08x, achromatopsia, 1) = %#08x, want Simulate's %#08x", uint32(c), uint32(at), uint32(got))
		}
	}

	// Severity blends towards the grey: none leaves the color alone, part keeps some of its chroma.
	red := core.RGB(0xCC2222)
	grey := a11y.Simulate(red, a11y.VisionAchromatopsia)
	if got := a11y.SimulateAt(red, a11y.VisionAchromatopsia, 0); got != red {
		t.Errorf("SimulateAt(red, achromatopsia, 0) = %#08x, want unchanged", uint32(got))
	}
	half := a11y.SimulateAt(red, a11y.VisionAchromatopsia, 0.5)
	dHalf, dFull := a11y.ColorDistance(red, half), a11y.ColorDistance(red, grey)
	if !(dHalf > 0 && dHalf < dFull) || a11y.ColorDistance(half, grey) == 0 {
		t.Errorf("SimulateAt(red, achromatopsia, 0.5) = %#08x, want strictly between %#08x and %#08x", uint32(half), uint32(red), uint32(grey))
	}

	// Achromatopsia has no correction: Daltonize and the settings filter leave colors alone, while the simulation effect is available.
	if got := a11y.Daltonize(red, a11y.VisionAchromatopsia, 1); got != red {
		t.Errorf("Daltonize(red, achromatopsia) = %#08x, want unchanged", uint32(got))
	}
	if _, ok := a11y.ColorVisionFilter(save.AccessibilitySettings{ColorBlindMode: "achromatopsia"}); ok {
		t.Error("ColorVisionFilter(achromatopsia) = true, want false")
	}
	eff, ok := a11y.ColorVisionSimulation(a11y.VisionAchromatopsia, 1)
	if !ok {
		t.Fatal("ColorVisionSimulation(achromatopsia) = false, want true")
	}
	frame := image.NewRGBA(image.Rect(0, 0, 1, 1))
	frame.SetRGBA(0, 0, color.RGBA{0xCC, 0x22, 0x22, 0xff})
	out, err := postfx.MustCompile(eff).Reference(frame, 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	gr, gg, gb := uint8(grey>>24), uint8(grey>>16), uint8(grey>>8)
	if px := out.RGBAAt(0, 0); px != (color.RGBA{gr, gg, gb, 0xff}) {
		t.Errorf("ColorVisionSimulation(achromatopsia) pixel = %v, want %#08x", px, uint32(grey))
	}
}

func TestDeltaE2000OnSRGBColors(t *testing.T) {
	white, black := core.RGB(0xFFFFFF), core.RGB(0x000000)
	if got := a11y.DeltaE2000(white, black); !(math.Abs(got-100) <= 1e-3) {
		t.Errorf("DeltaE2000(white, black) = %.4f, want 100", got)
	}
	for _, c := range []core.Color{white, black, core.RGB(0x56B4E9), core.RGB(0xE69F00)} {
		if got := a11y.DeltaE2000(c, c); got != 0 {
			t.Errorf("DeltaE2000(%#08x, itself) = %v, want 0", uint32(c), got)
		}
	}
	// Alpha is ignored, as in ColorDistance.
	if got := a11y.DeltaE2000(core.Color(0x56B4E9FF), core.Color(0x56B4E900)); got != 0 {
		t.Errorf("DeltaE2000 with different alpha = %v, want 0", got)
	}

	// The same sRGB step is far more visible between dark blues than between light yellows, which is why a single ColorDistance threshold cannot judge a palette.
	darkBlues := a11y.DeltaE2000(core.RGB(0x000040), core.RGB(0x000060))
	lightYellows := a11y.DeltaE2000(core.RGB(0xE0E000), core.RGB(0xE0E020))
	if a11y.ColorDistance(core.RGB(0x000040), core.RGB(0x000060)) != a11y.ColorDistance(core.RGB(0xE0E000), core.RGB(0xE0E020)) {
		t.Fatal("test pairs must share one sRGB distance")
	}
	if !(darkBlues > 2*lightYellows) {
		t.Errorf("DeltaE2000 dark blues = %.2f, light yellows = %.2f; want the dark blue step to measure more than twice as large", darkBlues, lightYellows)
	}

	// Tableau 10's red and green merge under deuteranopia; Okabe-Ito's vermilion and bluish green stay apart.
	tabRed, tabGreen := core.RGB(0xE15759), core.RGB(0x59A14F)
	okVermilion, okGreen := core.RGB(0xD55E00), core.RGB(0x009E73)
	tab := a11y.DeltaE2000(a11y.Simulate(tabRed, a11y.VisionDeuteranopia), a11y.Simulate(tabGreen, a11y.VisionDeuteranopia))
	ok := a11y.DeltaE2000(a11y.Simulate(okVermilion, a11y.VisionDeuteranopia), a11y.Simulate(okGreen, a11y.VisionDeuteranopia))
	if !(tab < 2 && ok > 10) {
		t.Errorf("deuteranopia DeltaE2000: Tableau red/green = %.2f (want < 2), Okabe-Ito vermilion/bluish green = %.2f (want > 10)", tab, ok)
	}
}
