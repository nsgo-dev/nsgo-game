package render3d_test

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSampleAtmosphereCycle(t *testing.T) {
	day := render3d.SampleAtmosphere(13.5)
	night := render3d.SampleAtmosphere(22.5)
	dusk := render3d.SampleAtmosphere(17.5)

	if day.SunIntensity <= night.SunIntensity {
		t.Fatalf("expected day SunIntensity (%v) > night (%v)", day.SunIntensity, night.SunIntensity)
	}
	if night.NightGlow <= day.NightGlow {
		t.Fatalf("expected night NightGlow (%v) > day (%v)", night.NightGlow, day.NightGlow)
	}
	if dusk.GlowStrength <= night.GlowStrength {
		t.Fatalf("expected dusk GlowStrength (%v) > night (%v)", dusk.GlowStrength, night.GlowStrength)
	}
	if len(render3d.DefaultAtmospherePresets()) != 5 {
		t.Fatalf("expected 5 default presets")
	}
}

func TestAtmosphereAndCSMWGSLCompile(t *testing.T) {
	combined := render3d.CameraWGSL + render3d.LightWGSL +
		render3d.AtmosphereWGSLAt(3, 2) +
		render3d.CSMWGSLAt(3, 4) + `
@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> @builtin(position) vec4<f32> {
	return vec4<f32>(0.0, 0.0, 0.0, 1.0);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	let n = vec3<f32>(0.0, 1.0, 0.0);
	let v = vec3<f32>(0.0, 0.0, 1.0);
	let vis = sample_csm_shadow(vec3<f32>(0.0, 0.0, 0.0), n);
	let lit = shade_pbr_shadowed(vec3<f32>(0.0, 0.0, 0.0), n, v, vec3<f32>(0.8, 0.8, 0.8), 0.0, 0.5, vis)
		+ eval_hemisphere_ibl(n, v, vec3<f32>(0.8, 0.8, 0.8), 0.0, 0.5);
	let fogged = apply_aerial_fog(lit, 100.0, v);
	return vec4<f32>(aces_tonemap(fogged), 1.0);
}
`
	if _, err := gpu.CompileWGSL(combined); err != nil {
		t.Fatalf("combined Atmosphere+CSM WGSL failed to compile: %v", err)
	}
}

func TestSampleAtmosphereKeyframesWrapAtMidnight(t *testing.T) {
	keys := []render3d.AtmosphereKeyframe{
		{Hour: 6, Zenith: "ff0000", MidSky: "ff0000", Horizon: "ff0000", GlowColor: "ff0000", SunColor: "ff0000", HemiSky: "ff0000", HemiGround: "ff0000", FogColor: "ff0000"},
		{Hour: 12, Zenith: "00ff00", MidSky: "00ff00", Horizon: "00ff00", GlowColor: "00ff00", SunColor: "00ff00", HemiSky: "00ff00", HemiGround: "00ff00", FogColor: "00ff00"},
		{Hour: 18, Zenith: "0000ff", MidSky: "0000ff", Horizon: "0000ff", GlowColor: "0000ff", SunColor: "0000ff", HemiSky: "0000ff", HemiGround: "0000ff", FogColor: "0000ff"},
	}
	midnight := render3d.SampleAtmosphereKeyframes(0, keys)
	wrapped := render3d.SampleAtmosphereKeyframes(24, keys)
	if midnight.Zenith != wrapped.Zenith {
		t.Fatalf("midnight and 24:00 differ: %+v vs %+v", midnight.Zenith, wrapped.Zenith)
	}
	if midnight.Zenith.X < 0.45 || midnight.Zenith.X > 0.55 || midnight.Zenith.Z < 0.45 || midnight.Zenith.Z > 0.55 {
		t.Fatalf("midnight did not interpolate across the final-to-first segment: %+v", midnight.Zenith)
	}
}
