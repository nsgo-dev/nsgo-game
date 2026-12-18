package gametime_test

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDayNightSampleAndApply2D3D(t *testing.T) {
	dn := gametime.DefaultDayNight()
	if err := gametime.ValidateDayNight(dn); err != nil {
		t.Fatalf("ValidateDayNight(DefaultDayNight): %v", err)
	}

	// Noon vs midnight brightness and 3D light validation across the entire 24h cycle.
	noon := dn.Sample(12)
	midnight := dn.Sample(0)

	_, _, _, noonAlpha := noon.Ambient.Components()
	_, _, _, nightAlpha := midnight.Ambient.Components()
	if noonAlpha >= 0.05 {
		t.Fatalf("noon ambient alpha = %v, want ~0 (bright daylight)", noonAlpha)
	}
	if nightAlpha <= 0.5 {
		t.Fatalf("midnight ambient alpha = %v, want > 0.5 (dark night overlay)", nightAlpha)
	}
	if noon.Intensity <= midnight.Intensity {
		t.Fatalf("noon intensity (%v) should exceed midnight intensity (%v)", noon.Intensity, midnight.Intensity)
	}

	// Check every 15 minutes around the clock including wrap-around past 24h and negative hours.
	var dirLight render3d.DirectionalLight
	var rig render3d.LightRig
	var scene2d lights2d.Scene
	for step := -16; step <= 112; step++ {
		h := float64(step) * 0.25
		s := dn.Sample(h)
		s.Apply2D(&scene2d)
		s.Apply3D(&dirLight)
		s.ApplyLightRig(&rig)
		if err := dirLight.Validate(); err != nil {
			t.Fatalf("hour %v: DirectionalLight.Validate: %v", h, err)
		}
		if err := rig.Validate(); err != nil {
			t.Fatalf("hour %v: LightRig.Validate: %v", h, err)
		}
		if math.Abs(float64(dirLight.Direction.Len())-1.0) > 1e-4 {
			t.Fatalf("hour %v: non-unit sun direction %+v", h, dirLight.Direction)
		}
	}

	// NaN, Inf, and tiny negative wrap-around inputs must produce finite valid lights with Hour in [0, 24).
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1e-17, -math.SmallestNonzeroFloat64, -24.0} {
		s := dn.Sample(bad)
		if s.Hour < 0 || s.Hour >= 24 || math.Signbit(s.Hour) {
			t.Fatalf("Sample(%v).Hour = %v (signbit=%v), want in [0, 24) without -0", bad, s.Hour, math.Signbit(s.Hour))
		}
		s.Apply3D(&dirLight)
		if err := dirLight.Validate(); err != nil {
			t.Fatalf("bad hour %v produced invalid DirectionalLight: %v", bad, err)
		}
	}

	// SampleClock interpolates smoothly with sub-minute Partial progress.
	clk, err := gametime.NewClock(gametime.DefaultCalendar())
	if err != nil {
		t.Fatal(err)
	}
	clk.SkipTo(12)
	sNoon := dn.SampleClock(clk)
	clk.Step(30 * time.Second) // 30 minutes -> 12:30
	s1230 := dn.SampleClock(clk)
	if s1230.Hour <= sNoon.Hour {
		t.Fatalf("SampleClock did not advance: noon=%v, 12:30=%v", sNoon.Hour, s1230.Hour)
	}

	// A 20-hour calendar day maps onto the 24-hour gradient by day fraction: clock 10:00 is the gradient's noon.
	cal20 := gametime.DefaultCalendar()
	cal20.HoursPerDay = 20
	clk20, err := gametime.NewClock(cal20)
	if err != nil {
		t.Fatal(err)
	}
	clk20.SkipTo(10)
	if got := dn.SampleClock(clk20).Hour; math.Abs(got-12) > 1e-9 {
		t.Fatalf("20-hour clock at 10:00 sampled gradient hour %v, want 12", got)
	}

	// Nil safety.
	var nilDN *gametime.DayNight
	sNil := nilDN.SampleClock(nil)
	sNil.Apply2D(nil)
	sNil.Apply3D(nil)
	sNil.ApplyLightRig(nil)
}

func renderDayNightVillageScene(w, h int, hour float64) *image.RGBA {
	dn := gametime.DefaultDayNight()
	sample := dn.Sample(hour)
	_, _, _, darkness := sample.Ambient.Components()

	scene := &lights2d.Scene{}
	scene.SetLightComposite(core.CompositeSourceOver)
	if darkness > 0.15 {
		glow := float32(math.Min(0.45, darkness*0.55))
		scene.Lights = []*lights2d.Light{
			// Warm cottage window glow and porch lantern appear as dusk and night fall.
			lights2d.NewLight(float32(w)*0.30, float32(h)*0.55, 34, core.RGBA(0xffc266, glow)),
			lights2d.NewLight(float32(w)*0.72, float32(h)*0.54, 28, core.RGBA(0xffae42, glow)),
		}
	}
	sample.Apply2D(scene)

	d := core.NewDrawing(nil)
	// Sky backdrop.
	d.SetFillColor(core.RGB(0x7ec0ee))
	d.FillRect(0, 0, float32(w), float32(h)*0.58)
	// Distant rolling hills.
	d.SetFillColor(core.RGB(0x69a36a))
	d.FillRect(0, float32(h)*0.48, float32(w), float32(h)*0.12)
	// Meadow ground.
	d.SetFillColor(core.RGB(0x549b52))
	d.FillRect(0, float32(h)*0.58, float32(w), float32(h)*0.42)
	// Dirt path.
	d.SetFillColor(core.RGB(0xc4a472))
	d.FillRect(0, float32(h)*0.76, float32(w), float32(h)*0.11)
	// Trees in background.
	for _, tx := range []float32{0.07, 0.52, 0.86} {
		d.SetFillColor(core.RGB(0x63452c))
		d.FillRect(float32(w)*tx+6, float32(h)*0.49, 6, 18)
		d.SetFillColor(core.RGB(0x3a7a3e))
		d.FillRect(float32(w)*tx, float32(h)*0.37, 18, 16)
	}
	// Farm cottage chimney, body, roof, door, and window.
	d.SetFillColor(core.RGB(0x7a4b3a))
	d.FillRect(float32(w)*0.35, float32(h)*0.32, 10, 18)
	d.SetFillColor(core.RGB(0xe8d9be))
	d.FillRect(float32(w)*0.18, float32(h)*0.44, float32(w)*0.24, float32(h)*0.24)
	d.SetFillColor(core.RGB(0xa64432))
	d.FillRect(float32(w)*0.15, float32(h)*0.38, float32(w)*0.30, float32(h)*0.08)
	d.SetFillColor(core.RGB(0x6e472b))
	d.FillRect(float32(w)*0.20, float32(h)*0.56, 14, 22)
	d.SetFillColor(core.RGB(0xffe184))
	d.FillRect(float32(w)*0.28, float32(h)*0.51, 16, 14)
	// Lantern post.
	d.SetFillColor(core.RGB(0x4a3828))
	d.FillRect(float32(w)*0.72-2, float32(h)*0.54, 4, float32(h)*0.18)
	d.SetFillColor(core.RGB(0xffd275))
	d.FillRect(float32(w)*0.72-4, float32(h)*0.50, 8, 8)

	scene.Draw(d, core.Bounds{Size: core.Size{Width: core.Points(w), Height: core.Points(h)}})
	return gametest.RenderOps(w, h, d)
}

func averageLuma(img *image.RGBA) float64 {
	b := img.Bounds()
	var sum float64
	var count int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func TestDayNightRenderedTintBeforeAfter(t *testing.T) {
	const w, h = 320, 180
	noonImg := renderDayNightVillageScene(w, h, 12.0)
	sunsetImg := renderDayNightVillageScene(w, h, 17.5)
	midnightImg := renderDayNightVillageScene(w, h, 0.0)

	noonLuma := averageLuma(noonImg)
	sunsetLuma := averageLuma(sunsetImg)
	midnightLuma := averageLuma(midnightImg)
	if !(noonLuma > sunsetLuma && sunsetLuma > midnightLuma) {
		t.Fatalf("expected noon luma (%.1f) > sunset (%.1f) > midnight (%.1f)", noonLuma, sunsetLuma, midnightLuma)
	}

	// Verify sunset warms the sky pixel relative to noon (higher R/B ratio).
	noonSky := noonImg.RGBAAt(16, 16)
	sunsetSky := sunsetImg.RGBAAt(16, 16)
	if float64(sunsetSky.R)/float64(max(1, sunsetSky.B)) <= float64(noonSky.R)/float64(max(1, noonSky.B)) {
		t.Fatalf("expected sunset sky %+v to be warmer than noon sky %+v", sunsetSky, noonSky)
	}

	if os.Getenv("UPDATE_DAYNIGHT_SCREENSHOTS") == "1" {
		dir := filepath.Join("..", "..", "docs", "screenshots", "day-night")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writePNG := func(name string, img *image.RGBA) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		writePNG("noon.png", noonImg)
		writePNG("sunset.png", sunsetImg)
		writePNG("midnight.png", midnightImg)
	}
}
