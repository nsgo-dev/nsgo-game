package scenemodel

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestDynamicPhysicalSkyKeepsAtmosphere checks the runtime re-bake of a sky with SkyDoc.Update: it bakes the scene's atmosphere rather than Earth's, and editing a field of SkyDoc.Atmosphere in place changes the fingerprint that triggers the re-bake.
func TestDynamicPhysicalSkyKeepsAtmosphere(t *testing.T) {
	radius, height, altitude := float32(1e6), float32(2e4), float32(5e4)
	sky := &sceneformat.SkyDoc{
		Kind:         sceneformat.SkyPhysical,
		RadianceSize: 8,
		SunDiskScale: 1,
		Update:       "everyFrame",
		Atmosphere: &sceneformat.SkyAtmosphereDoc{
			PlanetRadius:     &radius,
			AtmosphereHeight: &height,
			ObserverAltitude: &altitude,
		},
	}
	r := &Renderer{built: &Built{}}
	r.built.Environment.Doc.Sky = sky

	fp := computeSkyFingerprint(&r.built.Environment, nil, nil)
	got, err := r.rebakeDynamicSkySource(fp)
	if err != nil {
		t.Fatal(err)
	}
	p := render3d.PhysicalSky{
		SunDirection: physicalSkyDefaultSun,
		SunColor:     [3]float32{1, 1, 1},
		SunDiskScale: sky.SunDiskScale,
		Rotation:     physicalSkyRotation(sky.Rotation),
		GroundColor:  physicalSkyGroundAlbedo,
		Atmosphere:   physicalSkyAtmosphere(sky.Atmosphere),
	}
	want, err := render3d.PhysicalSkyHDRCubemap(p, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("dynamic re-bake ignored SkyDoc.Atmosphere")
	}
	p.Atmosphere = nil
	earth, err := render3d.PhysicalSkyHDRCubemap(p, 8)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(got, earth) {
		t.Fatal("the configured atmosphere bakes the same sky as Earth's; the test does not distinguish them")
	}

	*sky.Atmosphere.ObserverAltitude = 10
	if computeSkyFingerprint(&r.built.Environment, nil, nil) == fp {
		t.Fatal("editing SkyDoc.Atmosphere in place left the sky fingerprint unchanged")
	}
}
