package gametest_test

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestRenderOpsColorVisionSimulationAndCorrection(t *testing.T) {
	pal := a11y.PaletteFor(a11y.VisionNormal)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "swatches",
			Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
			Draw: func(d *core.Drawing, _ core.Size) {
				d.SetFillColor(pal.Player).FillRect(0, 0, 16, 16)
				d.SetFillColor(pal.Enemy).FillRect(16, 0, 16, 16)
			},
		}
	}, nsgotest.Size(32, 16))
	app.Settle()

	swatches := app.Find("id:swatches").Drawing
	raw := gametest.RenderOps(32, 16, swatches)
	sim := gametest.RenderOps(32, 16, swatches, gametest.RenderOptions{
		ColorVision: a11y.VisionDeuteranopia,
	})

	// Left swatch pixel matches a11y.Simulate(pal.Player, VisionDeuteranopia).
	wantPlayer := a11y.Simulate(pal.Player, a11y.VisionDeuteranopia)
	wr, wg, wb, _ := wantPlayer.Components()
	px := sim.RGBAAt(4, 4)
	if int(px.R) != int(wr*255+0.5) || int(px.G) != int(wg*255+0.5) || int(px.B) != int(wb*255+0.5) {
		t.Fatalf("simulated left swatch = %v, want ~(%d,%d,%d)", px, int(wr*255+0.5), int(wg*255+0.5), int(wb*255+0.5))
	}

	// Okabe-Ito Player vs Enemy stays distinguishable under every deficiency.
	left := image.Rect(0, 0, 16, 16)
	right := image.Rect(16, 0, 32, 16)
	for _, mode := range []a11y.ColorVision{
		a11y.VisionProtanopia,
		a11y.VisionDeuteranopia,
		a11y.VisionTritanopia,
	} {
		gametest.AssertColorDistinguishable(t, mode, pal.Player, pal.Enemy, 40)
		gametest.AssertRegionsDistinguishable(t, raw, left, right, mode, 40)
	}

	// RenderOps with ColorVisionCorrect applies daltonization, raising simulated distance for red/green.
	rgApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "rg",
			Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
			Draw: func(d *core.Drawing, _ core.Size) {
				d.SetFillColor(core.RGB(0xCC3333)).FillRect(0, 0, 16, 16)
				d.SetFillColor(core.RGB(0x3E7B2E)).FillRect(16, 0, 16, 16)
			},
		}
	}, nsgotest.Size(32, 16))
	rgApp.Settle()
	rgDrawing := rgApp.Find("id:rg").Drawing

	rgUncorr := gametest.RenderOps(32, 16, rgDrawing, gametest.RenderOptions{
		ColorVision: a11y.VisionProtanopia,
	})
	rgCorr := gametest.RenderOps(32, 16, rgDrawing, gametest.RenderOptions{
		ColorVision:        a11y.VisionProtanopia,
		ColorVisionCorrect: true,
	})
	rgCorrSim := gametest.SimulateColorVision(rgCorr, a11y.VisionProtanopia, 1.0)

	dBefore := gametest.ColorDistance(gametest.AverageRegionColor(rgUncorr, left), gametest.AverageRegionColor(rgUncorr, right))
	dAfter := gametest.ColorDistance(gametest.AverageRegionColor(rgCorrSim, left), gametest.AverageRegionColor(rgCorrSim, right))
	if !(dAfter > dBefore+10) {
		t.Fatalf("expected corrected red/green distance %.1f > uncorrected %.1f + 10", dAfter, dBefore)
	}

	// AverageRegionColor handles empty/transparent regions cleanly.
	blank := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if got := gametest.AverageRegionColor(blank, image.Rect(0, 0, 4, 4)); got != core.Transparent {
		t.Fatalf("AverageRegionColor(blank) = %#08x, want Transparent", uint32(got))
	}
	blank.SetRGBA(1, 1, color.RGBA{200, 100, 50, 255})
	if got := gametest.AverageRegionColor(blank, image.Rect(0, 0, 4, 4)); got>>8 != 0xC86432 {
		t.Fatalf("AverageRegionColor(single opaque) RGB = %#06x, want 0xc86432", uint32(got>>8))
	}
}

func TestDeltaEDistinguishableAssertions(t *testing.T) {
	// Tableau 10's red and green merge under deuteranopia.
	tabRed, tabGreen := core.RGB(0xE15759), core.RGB(0x59A14F)
	failed, msg := runFailingSubtest(t, func(tb testing.TB) {
		gametest.AssertColorDistinguishableDeltaE(tb, a11y.VisionDeuteranopia, tabRed, tabGreen, gametest.DefaultMinDeltaE)
	})
	if !failed || !strings.Contains(msg, "ΔE00") || !strings.Contains(msg, "deuteranopia") {
		t.Fatalf("AssertColorDistinguishableDeltaE(Tableau red, green) failed=%v msg=%q, want a ΔE00 failure under deuteranopia", failed, msg)
	}

	// DefaultMinDeltaE rests on every pair of the eight Okabe-Ito colors passing it under every dichromacy a11y.Simulate models, and under normal vision.
	okabeIto := []core.Color{
		core.RGB(0x000000), core.RGB(0xE69F00), core.RGB(0x56B4E9), core.RGB(0x009E73),
		core.RGB(0xF0E442), core.RGB(0x0072B2), core.RGB(0xD55E00), core.RGB(0xCC79A7),
	}
	for _, mode := range []a11y.ColorVision{a11y.VisionNormal, a11y.VisionProtanopia, a11y.VisionDeuteranopia, a11y.VisionTritanopia} {
		for i, a := range okabeIto {
			for _, b := range okabeIto[i+1:] {
				gametest.AssertColorDistinguishableDeltaE(t, mode, a, b, gametest.DefaultMinDeltaE)
			}
		}
	}

	// Two colors of equal luminance merge in greyscale, so the achromatopsia simulation must fail them while normal vision passes them.
	frame := image.NewRGBA(image.Rect(0, 0, 2, 1))
	equalRed, equalGreen := core.RGB(0xCC3333), core.RGB(0x3E7B2E)
	frame.SetRGBA(0, 0, color.RGBA{0xCC, 0x33, 0x33, 0xff})
	frame.SetRGBA(1, 0, color.RGBA{0x3E, 0x7B, 0x2E, 0xff})
	left, right := image.Rect(0, 0, 1, 1), image.Rect(1, 0, 2, 1)
	gametest.AssertRegionsDistinguishableDeltaE(t, frame, left, right, a11y.VisionNormal, gametest.DefaultMinDeltaE)
	failed, msg = runFailingSubtest(t, func(tb testing.TB) {
		gametest.AssertRegionsDistinguishableDeltaE(tb, frame, left, right, a11y.VisionAchromatopsia, gametest.DefaultMinDeltaE)
	})
	if !failed || !strings.Contains(msg, "achromatopsia") {
		t.Fatalf("AssertRegionsDistinguishableDeltaE(equal-luminance pair, achromatopsia) failed=%v msg=%q, want a failure", failed, msg)
	}
	failed, _ = runFailingSubtest(t, func(tb testing.TB) {
		gametest.AssertColorDistinguishableDeltaE(tb, a11y.VisionAchromatopsia, equalRed, equalGreen, gametest.DefaultMinDeltaE)
	})
	if !failed {
		t.Fatal("AssertColorDistinguishableDeltaE(equal-luminance pair, achromatopsia) passed, want a failure")
	}

	// The image path simulates achromatopsia exactly as a11y.Simulate does.
	sim := gametest.SimulateColorVision(frame, a11y.VisionAchromatopsia, 1)
	for i, c := range []core.Color{equalRed, equalGreen} {
		want := a11y.Simulate(c, a11y.VisionAchromatopsia)
		if got := gametest.AverageRegionColor(sim, image.Rect(i, 0, i+1, 1)); got != want {
			t.Errorf("SimulateColorVision(achromatopsia) pixel %d = %#08x, want a11y.Simulate's %#08x", i, uint32(got), uint32(want))
		}
	}
}
