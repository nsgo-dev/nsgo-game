package daynight3d_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime/daynight3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestApplyDirectionalAndLightRigAcrossTheDay(t *testing.T) {
	dn := gametime.DefaultDayNight()

	// Check every 15 minutes around the clock including wrap-around past 24h and negative hours.
	var dirLight render3d.DirectionalLight
	var rig render3d.LightRig
	for step := -16; step <= 112; step++ {
		h := float64(step) * 0.25
		s := dn.Sample(h)
		daynight3d.ApplyDirectional(s, &dirLight)
		daynight3d.ApplyLightRig(s, &rig)
		if err := dirLight.Validate(); err != nil {
			t.Fatalf("hour %v: DirectionalLight.Validate: %v", h, err)
		}
		if err := rig.Validate(); err != nil {
			t.Fatalf("hour %v: LightRig.Validate: %v", h, err)
		}
		if !(math.Abs(float64(dirLight.Direction.Len())-1.0) <= 1e-4) {
			t.Fatalf("hour %v: non-unit sun direction %+v", h, dirLight.Direction)
		}
		if dirLight.Intensity != s.Intensity || dirLight.Color != s.SunColor {
			t.Fatalf("hour %v: directional light %+v does not match sample %+v", h, dirLight, s)
		}
		if rig.Ambient.Color != s.AmbientLinear || rig.Ambient.Intensity != s.AmbientIntensity {
			t.Fatalf("hour %v: rig ambient %+v does not match sample %+v", h, rig.Ambient, s)
		}
	}

	// NaN, Inf, and tiny negative wrap-around hours must produce finite valid lights.
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1e-17, -math.SmallestNonzeroFloat64, -24.0} {
		daynight3d.ApplyDirectional(dn.Sample(bad), &dirLight)
		if err := dirLight.Validate(); err != nil {
			t.Fatalf("bad hour %v produced invalid DirectionalLight: %v", bad, err)
		}
	}
}

func TestApplyClampsNonFiniteAndNegativeSamples(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	down := math3d.Vec3{X: 0, Y: -1, Z: 0}
	for _, tc := range []struct {
		name string
		dir  math3d.Vec3
	}{
		{name: "nan direction", dir: math3d.Vec3{X: nan, Y: 1, Z: 0}},
		{name: "inf direction", dir: math3d.Vec3{X: 0, Y: inf, Z: 0}},
		{name: "zero direction", dir: math3d.Vec3{}},
	} {
		s := gametime.DayNightSample{
			SunDirection:     tc.dir,
			SunColor:         math3d.Vec3{X: nan, Y: -1, Z: inf},
			Intensity:        -2,
			AmbientLinear:    math3d.Vec3{X: -0.5, Y: nan, Z: inf},
			AmbientIntensity: nan,
		}
		var rig render3d.LightRig
		daynight3d.ApplyLightRig(s, &rig)
		if len(rig.Directional) != 1 {
			t.Fatalf("%s: rig has %d directional lights, want 1", tc.name, len(rig.Directional))
		}
		sun := rig.Directional[0]
		if sun.Direction != down {
			t.Errorf("%s: direction = %+v, want %+v", tc.name, sun.Direction, down)
		}
		if sun.Color != (math3d.Vec3{}) || sun.Intensity != 0 {
			t.Errorf("%s: sun color %+v intensity %v, want zero", tc.name, sun.Color, sun.Intensity)
		}
		if rig.Ambient.Color != (math3d.Vec3{}) || rig.Ambient.Intensity != 0 {
			t.Errorf("%s: ambient %+v, want zero", tc.name, rig.Ambient)
		}
		if err := rig.Validate(); err != nil {
			t.Errorf("%s: LightRig.Validate: %v", tc.name, err)
		}
	}
}

func TestApplyLightRigKeepsExtraDirectionalLights(t *testing.T) {
	second := render3d.DirectionalLight{Direction: math3d.Vec3{X: 1, Y: 0, Z: 0}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.25}
	rig := render3d.LightRig{Directional: []render3d.DirectionalLight{{}, second}}
	s := gametime.DefaultDayNight().Sample(12)
	daynight3d.ApplyLightRig(s, &rig)
	if len(rig.Directional) != 2 || rig.Directional[1] != second {
		t.Fatalf("ApplyLightRig changed lights beyond the first: %+v", rig.Directional)
	}
	if rig.Directional[0].Intensity != s.Intensity {
		t.Fatalf("primary intensity = %v, want %v", rig.Directional[0].Intensity, s.Intensity)
	}
}

func TestApplyNilIsNoOp(t *testing.T) {
	s := gametime.DefaultDayNight().Sample(12)
	daynight3d.ApplyDirectional(s, nil)
	daynight3d.ApplyLightRig(s, nil)
	s = environmentGradient(t).Sample(12)
	daynight3d.ApplyFog(s, nil)
	daynight3d.ApplyExposure(s, nil)
	daynight3d.ApplySkyGradient(s, nil, nil)
	if daynight3d.ApplyMoon(s, nil) {
		t.Error("ApplyMoon(nil) reported true")
	}
}

func environmentGradient(t *testing.T) *gametime.DayNight {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "daynight_environment.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dn, err := gametime.ParseDayNight(data)
	if err != nil {
		t.Fatal(err)
	}
	return dn
}

func TestApplyEnvironmentTracks(t *testing.T) {
	dn := environmentGradient(t)
	for step := 0; step < 96; step++ {
		s := dn.Sample(float64(step) * 0.25)

		fog := render3d.Fog{Mode: render3d.FogExp2, Color: math3d.Vec3{X: 9, Y: 9, Z: 9}, Density: 9, MaxOpacity: 0.8, HeightEnabled: true, HeightDensity: 0.4}
		daynight3d.ApplyFog(s, &fog)
		if fog.Color != s.FogColor || fog.Density != s.FogDensity {
			t.Fatalf("hour %v: fog color %+v density %v, want %+v %v", s.Hour, fog.Color, fog.Density, s.FogColor, s.FogDensity)
		}
		if fog.Mode != render3d.FogExp2 || fog.MaxOpacity != 0.8 || !fog.HeightEnabled || fog.HeightDensity != 0.4 {
			t.Fatalf("hour %v: ApplyFog changed fields the gradient does not key: %+v", s.Hour, fog)
		}
		if err := fog.Validate(); err != nil {
			t.Fatalf("hour %v: Fog.Validate: %v", s.Hour, err)
		}

		tm := render3d.DefaultToneMapOptions()
		daynight3d.ApplyExposure(s, &tm)
		if tm.Exposure != s.Exposure || tm.Operator != render3d.ToneMapACES {
			t.Fatalf("hour %v: tone map %+v, want exposure %v and ACES kept", s.Hour, tm, s.Exposure)
		}

		var zenith, horizon math3d.Vec3
		daynight3d.ApplySkyGradient(s, &zenith, &horizon)
		if zenith != s.SkyZenith || horizon != s.SkyHorizon {
			t.Fatalf("hour %v: sky %+v %+v, want %+v %+v", s.Hour, zenith, horizon, s.SkyZenith, s.SkyHorizon)
		}

		var rig render3d.LightRig
		daynight3d.ApplyLightRig(s, &rig)
		if len(rig.Directional) != 2 {
			t.Fatalf("hour %v: rig has %d directional lights, want sun and moon", s.Hour, len(rig.Directional))
		}
		moon := rig.Directional[1]
		if moon.Direction != s.MoonDirection || moon.Color != s.MoonColor || moon.Intensity != s.MoonIntensity {
			t.Fatalf("hour %v: moon %+v does not match sample %+v", s.Hour, moon, s)
		}
		if err := rig.Validate(); err != nil {
			t.Fatalf("hour %v: LightRig.Validate: %v", s.Hour, err)
		}
		// A rig reused across frames keeps one moon rather than appending another.
		daynight3d.ApplyLightRig(s, &rig)
		if len(rig.Directional) != 2 {
			t.Fatalf("hour %v: reapplying grew the rig to %d directional lights", s.Hour, len(rig.Directional))
		}
	}
}

func TestApplyEnvironmentLeavesUnkeyedFieldsAlone(t *testing.T) {
	s := gametime.DefaultDayNight().Sample(0)
	fog := render3d.Fog{Mode: render3d.FogExp, Color: math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}, Density: 0.02}
	daynight3d.ApplyFog(s, &fog)
	if fog.Color != (math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}) || fog.Density != 0.02 {
		t.Errorf("ApplyFog without fog tracks changed fog to %+v", fog)
	}
	tm := render3d.ToneMapOptions{Exposure: 1.5}
	daynight3d.ApplyExposure(s, &tm)
	if tm.Exposure != 1.5 {
		t.Errorf("ApplyExposure without an exposure track set %v", tm.Exposure)
	}
	zenith, horizon := math3d.Vec3{X: 0.1}, math3d.Vec3{X: 0.2}
	daynight3d.ApplySkyGradient(s, &zenith, &horizon)
	if zenith != (math3d.Vec3{X: 0.1}) || horizon != (math3d.Vec3{X: 0.2}) {
		t.Errorf("ApplySkyGradient without sky tracks changed %+v %+v", zenith, horizon)
	}
	light := render3d.DirectionalLight{Direction: math3d.Vec3{X: 1}, Intensity: 0.3}
	if daynight3d.ApplyMoon(s, &light) || light.Intensity != 0.3 {
		t.Errorf("ApplyMoon without a moon reported true or changed %+v", light)
	}

	// Only fogColor keyed: density stays the scene's.
	only := gametime.DayNightSample{FogColor: math3d.Vec3{X: 0.25}, HasFogColor: true}
	daynight3d.ApplyFog(only, &fog)
	if fog.Color != (math3d.Vec3{X: 0.25}) || fog.Density != 0.02 {
		t.Errorf("ApplyFog with only fogColor keyed = %+v", fog)
	}
}

func TestApplyEnvironmentClampsNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	s := gametime.DayNightSample{
		SunDirection: math3d.Vec3{Y: -1},
		FogColor:     math3d.Vec3{X: nan, Y: -1, Z: inf}, HasFogColor: true,
		FogDensity: -3, HasFogDensity: true,
		SkyZenith: math3d.Vec3{X: inf}, HasSkyZenith: true,
		SkyHorizon: math3d.Vec3{Y: nan}, HasSkyHorizon: true,
		Exposure: nan, HasExposure: true,
		MoonDirection: math3d.Vec3{}, MoonColor: math3d.Vec3{Z: -2}, MoonIntensity: inf, HasMoon: true,
	}
	var fog render3d.Fog
	daynight3d.ApplyFog(s, &fog)
	if fog.Color != (math3d.Vec3{}) || fog.Density != 0 || fog.Validate() != nil {
		t.Errorf("ApplyFog with non-finite sample = %+v", fog)
	}
	tm := render3d.ToneMapOptions{Exposure: 1}
	daynight3d.ApplyExposure(s, &tm)
	if tm.Exposure != 0 {
		t.Errorf("ApplyExposure(NaN) = %v, want 0", tm.Exposure)
	}
	var zenith, horizon math3d.Vec3
	daynight3d.ApplySkyGradient(s, &zenith, &horizon)
	if zenith != (math3d.Vec3{}) || horizon != (math3d.Vec3{}) {
		t.Errorf("ApplySkyGradient with non-finite colors = %+v %+v", zenith, horizon)
	}
	var moon render3d.DirectionalLight
	if !daynight3d.ApplyMoon(s, &moon) {
		t.Fatal("ApplyMoon with HasMoon reported false")
	}
	if moon.Direction != (math3d.Vec3{Y: -1}) || moon.Color != (math3d.Vec3{}) || moon.Intensity != 0 || moon.Validate() != nil {
		t.Errorf("ApplyMoon with non-finite sample = %+v", moon)
	}
}
