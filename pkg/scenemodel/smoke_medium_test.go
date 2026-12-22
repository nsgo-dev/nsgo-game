package scenemodel_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestSmokeDomainMediumVolume checks that a domain's medium is its runtime volume without the light transmittance, and that asking for it leaves the runtime volume's alone.
func TestSmokeDomainMediumVolume(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	built.SeekTime(250 * time.Millisecond)
	d := built.SmokeDomains[0]
	lights := render3d.LightRig{Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 1}}}
	lit, ok := d.RuntimeVolume(nil, lights)
	if !ok {
		t.Fatal("no runtime volume")
	}
	shade := slices.Clone(lit.DensityVolume.Grid.LightTransmittance)
	m, ok := d.MediumVolume()
	if !ok {
		t.Fatal("no medium volume")
	}
	g, h := m.DensityVolume.Grid, lit.DensityVolume.Grid
	if len(g.LightTransmittance) != 0 || !slices.Equal(g.Density, h.Density) || !slices.Equal(g.Temperature, h.Temperature) || g.NX != h.NX || g.NY != h.NY || g.NZ != h.NZ {
		t.Error("the medium's grid is not the runtime volume's without light transmittance")
	}
	if m.Density != lit.Density || m.Color != lit.Color || m.Anisotropy != lit.Anisotropy || m.Transform != lit.Transform || m.DensityVolume.Fire != lit.DensityVolume.Fire || m.DensityVolume.Fire == nil {
		t.Error("the medium differs from the runtime volume")
	}
	if len(shade) == 0 || !slices.Equal(shade, lit.DensityVolume.Grid.LightTransmittance) {
		t.Error("asking for the medium changed the runtime volume's light transmittance")
	}
	d.Node.SetVisible(false)
	if _, ok := d.MediumVolume(); ok {
		t.Error("a hidden domain has a medium")
	}
}
