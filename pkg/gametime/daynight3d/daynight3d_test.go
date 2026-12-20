package daynight3d_test

import (
	"math"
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
		if math.Abs(float64(dirLight.Direction.Len())-1.0) > 1e-4 {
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
}
