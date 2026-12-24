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
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDayNightSampleAndApply2D(t *testing.T) {
	dn := gametime.DefaultDayNight()
	if err := gametime.ValidateDayNight(dn); err != nil {
		t.Fatalf("ValidateDayNight(DefaultDayNight): %v", err)
	}

	// Noon vs midnight brightness.
	noon := dn.Sample(12)
	midnight := dn.Sample(0)

	_, _, _, noonAlpha := noon.Ambient.Components()
	_, _, _, nightAlpha := midnight.Ambient.Components()
	if !(noonAlpha < 0.05) {
		t.Fatalf("noon ambient alpha = %v, want ~0 (bright daylight)", noonAlpha)
	}
	if !(nightAlpha > 0.5) {
		t.Fatalf("midnight ambient alpha = %v, want > 0.5 (dark night overlay)", nightAlpha)
	}
	if !(noon.Intensity > midnight.Intensity) {
		t.Fatalf("noon intensity (%v) should exceed midnight intensity (%v)", noon.Intensity, midnight.Intensity)
	}

	// Check every 15 minutes around the clock including wrap-around past 24h and negative hours.
	var scene2d lights2d.Scene
	for step := -16; step <= 112; step++ {
		h := float64(step) * 0.25
		s := dn.Sample(h)
		s.Apply2D(&scene2d)
		if scene2d.Ambient != s.Ambient {
			t.Fatalf("hour %v: Apply2D set ambient %v, want %v", h, scene2d.Ambient, s.Ambient)
		}
		if !(math.Abs(float64(s.SunDirection.Len())-1.0) <= 1e-4) {
			t.Fatalf("hour %v: non-unit sun direction %+v", h, s.SunDirection)
		}
	}

	// NaN, Inf, and tiny negative wrap-around inputs must produce Hour in [0, 24).
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1e-17, -math.SmallestNonzeroFloat64, -24.0} {
		s := dn.Sample(bad)
		if !(s.Hour >= 0) || !(s.Hour < 24) || math.Signbit(s.Hour) {
			t.Fatalf("Sample(%v).Hour = %v (signbit=%v), want in [0, 24) without -0", bad, s.Hour, math.Signbit(s.Hour))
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
	if !(s1230.Hour > sNoon.Hour) {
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
	if got := dn.SampleClock(clk20).Hour; !(math.Abs(got-12) <= 1e-9) {
		t.Fatalf("20-hour clock at 10:00 sampled gradient hour %v, want 12", got)
	}

	// Nil safety.
	var nilDN *gametime.DayNight
	sNil := nilDN.SampleClock(nil)
	sNil.Apply2D(nil)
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
	if !(float64(sunsetSky.R)/float64(max(1, sunsetSky.B)) > float64(noonSky.R)/float64(max(1, noonSky.B))) {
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

func loadDayNightFixture(t *testing.T, name string) *gametime.DayNight {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	dn, err := gametime.ParseDayNight(data)
	if err != nil {
		t.Fatalf("ParseDayNight(%s): %v", name, err)
	}
	return dn
}

func near32(a, b float32) bool { return math.Abs(float64(a)-float64(b)) <= 1e-5 }

func nearVec3(a, b math3d.Vec3) bool { return near32(a.X, b.X) && near32(a.Y, b.Y) && near32(a.Z, b.Z) }

func TestDayNightEnvironmentTracks(t *testing.T) {
	dn := loadDayNightFixture(t, "daynight_environment.yaml")

	midnight := dn.Sample(0)
	if !midnight.HasFogColor || !midnight.HasFogDensity || !midnight.HasSkyZenith || !midnight.HasSkyHorizon || !midnight.HasExposure || !midnight.HasMoon {
		t.Fatalf("midnight sample is missing a keyed track: %+v", midnight)
	}
	if midnight.Exposure != 2 || !near32(midnight.FogDensity, 0.03) || !near32(midnight.MoonIntensity, 0.25) {
		t.Fatalf("midnight exposure %v, fogDensity %v, moonIntensity %v; want 2, 0.03, 0.25", midnight.Exposure, midnight.FogDensity, midnight.MoonIntensity)
	}

	// fogDensity is keyed only at 0 and 12, so 06:00 and 18:00 (wrapping to midnight) both fall halfway between 0.03 and 0.005.
	for _, h := range []float64{6, 18} {
		if got := dn.Sample(h).FogDensity; !near32(got, 0.0175) {
			t.Errorf("hour %v fogDensity = %v, want 0.0175 between the stops that key it", h, got)
		}
	}
	// exposure is keyed on every stop: 21:15 is halfway from 18:30 (1.3) to midnight (2).
	if got := dn.Sample(21.25).Exposure; !near32(got, 1.65) {
		t.Errorf("hour 21.25 exposure = %v, want 1.65", got)
	}
	// moonDirection is keyed at 0 and 12 with mirrored x and z, so 06:00 points straight down.
	dawn := dn.Sample(6)
	if !nearVec3(dawn.MoonDirection, math3d.Vec3{X: 0, Y: -1, Z: 0}) {
		t.Errorf("hour 6 moonDirection = %+v, want straight down", dawn.MoonDirection)
	}
	if got := dn.Sample(3).MoonIntensity; !near32(got, 0.15) {
		t.Errorf("hour 3 moonIntensity = %v, want 0.15", got)
	}
	// moonColor is keyed only at midnight, so it holds all day.
	if noon := dn.Sample(12); noon.MoonColor != midnight.MoonColor || noon.MoonIntensity != 0 {
		t.Errorf("noon moon color %+v intensity %v, want %+v and 0", noon.MoonColor, noon.MoonIntensity, midnight.MoonColor)
	}
	for step := 0; step < 96; step++ {
		s := dn.Sample(float64(step) * 0.25)
		if !(math.Abs(float64(s.MoonDirection.Len())-1) <= 1e-4) {
			t.Fatalf("hour %v: non-unit moon direction %+v", s.Hour, s.MoonDirection)
		}
	}
}

func TestDayNightEnvironmentColorsInterpolateLikeSunColor(t *testing.T) {
	dn := &gametime.DayNight{
		Version: gametime.DayNightFormatVersion,
		Stops: []gametime.DayNightStop{
			{Hour: 0, Ambient: "#00000080", SunColor: "#203040", SunDirection: [3]float32{0, -1, 0}, Intensity: 1, FogColor: "#203040", SkyZenith: "#203040", SkyHorizon: "#203040", MoonColor: "#203040", MoonDirection: &[3]float32{0, -1, 0}, MoonIntensity: new(float32(1))},
			{Hour: 12, Ambient: "#00000000", SunColor: "#f0c080", SunDirection: [3]float32{0, -1, 0}, Intensity: 1, FogColor: "#f0c080", SkyZenith: "#f0c080", SkyHorizon: "#f0c080", MoonColor: "#f0c080"},
		},
	}
	if err := gametime.ValidateDayNight(dn); err != nil {
		t.Fatal(err)
	}
	for _, h := range []float64{0, 3, 6, 9, 12, 17, 23.5} {
		s := dn.Sample(h)
		for name, got := range map[string]math3d.Vec3{"fogColor": s.FogColor, "skyZenith": s.SkyZenith, "skyHorizon": s.SkyHorizon, "moonColor": s.MoonColor} {
			if got != s.SunColor {
				t.Errorf("hour %v %s = %+v, want sunColor's linear %+v", h, name, got, s.SunColor)
			}
		}
	}
}

func TestDayNightWithoutEnvironmentTracksSamplesUnchanged(t *testing.T) {
	plain := loadDayNightFixture(t, "daynight.yaml")
	def := gametime.DefaultDayNight()
	var nilDN *gametime.DayNight
	for step := -4; step < 100; step++ {
		h := float64(step) * 0.25
		for _, s := range []gametime.DayNightSample{plain.Sample(h), def.Sample(h), nilDN.Sample(h)} {
			if s.HasFogColor || s.HasFogDensity || s.HasSkyZenith || s.HasSkyHorizon || s.HasExposure || s.HasMoon {
				t.Fatalf("hour %v: gradient without environment fields reported a track: %+v", h, s)
			}
			if s.FogColor != (math3d.Vec3{}) || s.FogDensity != 0 || s.SkyZenith != (math3d.Vec3{}) || s.SkyHorizon != (math3d.Vec3{}) || s.Exposure != 0 || s.MoonColor != (math3d.Vec3{}) || s.MoonDirection != (math3d.Vec3{}) || s.MoonIntensity != 0 {
				t.Fatalf("hour %v: gradient without environment fields set environment values: %+v", h, s)
			}
		}
	}
	// Environment tracks do not change the sun and ambient fields of the stops they sit on.
	env := loadDayNightFixture(t, "daynight_environment.yaml")
	stripped := &gametime.DayNight{Version: env.Version, HoursPerDay: env.HoursPerDay}
	for _, st := range env.Stops {
		stripped.Stops = append(stripped.Stops, gametime.DayNightStop{Hour: st.Hour, Ambient: st.Ambient, SunColor: st.SunColor, SunDirection: st.SunDirection, Intensity: st.Intensity, AmbientIntensity: st.AmbientIntensity})
	}
	for step := 0; step < 96; step++ {
		h := float64(step) * 0.25
		got, want := env.Sample(h), stripped.Sample(h)
		if got.Ambient != want.Ambient || got.AmbientLinear != want.AmbientLinear || got.AmbientIntensity != want.AmbientIntensity || got.SunColor != want.SunColor || got.SunDirection != want.SunDirection || got.Intensity != want.Intensity {
			t.Fatalf("hour %v: environment tracks changed the sun or ambient: %+v vs %+v", h, got, want)
		}
	}
}

func TestDayNightSingleStopEnvironmentTracks(t *testing.T) {
	data := []byte("version: 1\nstops:\n  - hour: 9\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n    fogDensity: 0.02\n    exposure: 0.5\n    moonDirection: [0, -2, 0]\n    moonIntensity: 0.3\n")
	dn, err := gametime.ParseDayNight(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []float64{0, 9, 20} {
		s := dn.Sample(h)
		if !s.HasFogDensity || !near32(s.FogDensity, 0.02) || !s.HasExposure || s.Exposure != 0.5 || s.HasFogColor || s.HasSkyZenith {
			t.Fatalf("hour %v: single-stop tracks %+v", h, s)
		}
		if !s.HasMoon || s.MoonDirection != (math3d.Vec3{X: 0, Y: -1, Z: 0}) || !near32(s.MoonIntensity, 0.3) || s.MoonColor != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
			t.Fatalf("hour %v: single-stop moon %+v, want unit direction and white default color", h, s)
		}
	}
}
