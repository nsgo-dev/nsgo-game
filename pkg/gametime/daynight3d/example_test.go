package daynight3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime/daynight3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func ExampleApplyLightRig() {
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	clk.SkipTo(12)
	sample := gametime.DefaultDayNight().SampleClock(clk)

	var sun render3d.DirectionalLight
	var rig render3d.LightRig
	daynight3d.ApplyDirectional(sample, &sun)
	daynight3d.ApplyLightRig(sample, &rig)

	fmt.Printf("intensity=%.2f valid3d=%v\n", sun.Intensity, sun.Validate() == nil && rig.Validate() == nil)
	// Output:
	// intensity=1.35 valid3d=true
}

// Example_scene drives a built scene's gradient sky, fog, exposure and moonlight from a day-night gradient that keys them. Run it once a frame before Renderer.Prepare.
func Example_scene() {
	doc, err := sceneformat.Parse([]byte(`version: 4
name: valley
environment:
  sky: {kind: gradient, zenith: '#3a6fd8', horizon: '#bcd6f2', ground: '#30302a'}
  fog: {mode: exp2, color: '#b8c8d8', density: 0.01}
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.8
        light: {kind: directional, color: '#fff8eb', intensity: 1.35}
`))
	if err != nil {
		panic(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		panic(err)
	}
	dn, err := gametime.ParseDayNight([]byte(`version: 1
stops:
  - hour: 0
    ambient: '#0d1633b8'
    sunDirection: [0.25, -0.94, 0.22]
    intensity: 0
    fogColor: '#121a2b'
    fogDensity: 0.03
    skyZenith: '#050a1a'
    skyHorizon: '#1a2338'
    exposure: 2
    moonDirection: [-0.3, -0.9, 0.3]
    moonIntensity: 0.25
  - hour: 12
    ambient: '#ffffff00'
    sunDirection: [0.08, -0.98, 0.18]
    intensity: 1.35
    fogColor: '#b8c8d8'
    fogDensity: 0.01
    skyZenith: '#3a6fd8'
    skyHorizon: '#bcd6f2'
    exposure: 1
    moonDirection: [0.3, -0.9, -0.3]
    moonIntensity: 0
`))
	if err != nil {
		panic(err)
	}
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	clk.SkipTo(0)
	sample := dn.SampleClock(clk)

	env := &built.Environment
	daynight3d.ApplyFog(sample, &env.Fog)
	daynight3d.ApplyExposure(sample, &env.ToneMap)
	zenith, horizon := env.SkyZenith, env.SkyHorizon
	daynight3d.ApplySkyGradient(sample, &zenith, &horizon)
	if err := env.SetGradientSky(zenith, horizon); err != nil {
		panic(err)
	}
	rig := built.LightRig()
	daynight3d.ApplyLightRig(sample, &rig)
	// Pass rig to Renderer.Prepare; the renderer reads the sky, fog and exposure from built.Environment each frame.

	fmt.Printf("fog density=%.2f exposure=%.0f lights=%d moon=%.2f\n", env.Fog.Density, env.ToneMap.Exposure, len(rig.Directional), rig.Directional[1].Intensity)
	// Output:
	// fog density=0.03 exposure=2 lights=2 moon=0.25
}
