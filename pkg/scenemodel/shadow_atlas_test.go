package scenemodel_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

func TestShadowedSpotLightsReturnsVisibleDocumentOrderAndCap(t *testing.T) {
	const spots = render3d.MaxShadowedSpotLights + 3
	objects := make([]sceneformat.ObjectDoc, 0, spots+2)
	for i := range spots {
		objects = append(objects, sceneformat.ObjectDoc{ID: "spot" + fmt.Sprint(i), Light: &sceneformat.LightDoc{
			Kind: sceneformat.LightSpot, Shadows: true, Range: float32(i + 1),
			Shadow: sceneformat.ShadowSettings{Bias: float32(i+1) * 0.001, NormalBias: float32(i+1) * 0.01},
		}})
	}
	// Neither a spot light without shadows nor a shadow-casting point light is a spot shadow caster.
	objects = append([]sceneformat.ObjectDoc{
		{ID: "unshadowed", Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, Range: 100}},
		{ID: "point", Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Shadows: true, Range: 200}},
	}, objects...)
	objects[3].Visible = sceneformat.Bool(false) // spot1
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objects}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Lights[4].Node.SetEnabled(false) // spot2

	// spot0 and spot3..spot6 remain: five casters, one more than the atlas holds.
	if got, want := built.ShadowedSpotLightCount(), render3d.MaxShadowedSpotLights+1; got != want {
		t.Fatalf("ShadowedSpotLightCount = %d, want %d", got, want)
	}
	got := built.ShadowedSpotLights()
	if len(got) != render3d.MaxShadowedSpotLights {
		t.Fatalf("len(ShadowedSpotLights) = %d, want %d", len(got), render3d.MaxShadowedSpotLights)
	}
	wantIdx := []int{0, 3, 4, 5}
	for i, idx := range wantIdx {
		s := got[i]
		if want := "spot" + fmt.Sprint(idx); s.Object != want {
			t.Errorf("spot[%d].Object = %q, want %q", i, s.Object, want)
		}
		if want := float32(idx + 1); s.Light.Range != want {
			t.Errorf("spot[%d].Light.Range = %v, want %v", i, s.Light.Range, want)
		}
		if want := float32(idx+1) * 0.001; s.Shadow.Bias != want {
			t.Errorf("spot[%d].Shadow.Bias = %v, want %v", i, s.Shadow.Bias, want)
		}
		if want := float32(idx+1) * 0.01; s.Shadow.NormalBias != want {
			t.Errorf("spot[%d].Shadow.NormalBias = %v, want %v", i, s.Shadow.NormalBias, want)
		}
	}
}

func TestShadowedSpotLightsNilBuilt(t *testing.T) {
	var built *scenemodel.Built
	if got := built.ShadowedSpotLights(); got != nil {
		t.Fatalf("nil Built ShadowedSpotLights = %#v, want nil", got)
	}
	if got := built.ShadowedSpotLightCount(); got != 0 {
		t.Fatalf("nil Built ShadowedSpotLightCount = %d, want 0", got)
	}
}
