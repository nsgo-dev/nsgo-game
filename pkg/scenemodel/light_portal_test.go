package scenemodel_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestPortalLightLightsNothing checks that the rasterizer gives an area light with portal set no light, whatever its intensity and shadows, while the light stays in Built.Lights for the path tracer.
func TestPortalLightLightsNothing(t *testing.T) {
	for _, portal := range []bool{false, true} {
		field := ""
		if portal {
			field = ", portal: true"
		}
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - {id: window, light: {kind: area, size: [2, 1], intensity: 20, shadows: true" + field + "}}\n"))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(built.Lights) != 1 {
			t.Fatalf("portal %v: %d built lights, want 1", portal, len(built.Lights))
		}
		if _, local := built.SceneLights(); (len(local) == 0) != portal {
			t.Errorf("portal %v: rasterizer gets %d local lights", portal, len(local))
		}
	}
}

// TestPortalTakesNoShadowBudget checks that portals, which cast no shadow, do not count toward the shadow limit spot and area lights share.
func TestPortalTakesNoShadowBudget(t *testing.T) {
	for _, portal := range []bool{false, true} {
		var src strings.Builder
		src.WriteString("version: 4\nlayers:\n  - name: world\n    objects:\n")
		for i := range render3d.MaxShadowedSpotLights + 1 {
			fmt.Fprintf(&src, "      - {id: window%d, light: {kind: area, size: [2, 1], shadows: true, portal: %v}}\n", i, portal)
		}
		doc, err := sceneformat.Parse([]byte(src.String()))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
		if err != nil {
			t.Fatal(err)
		}
		if d := built.ShadowDiagnostics(); (len(d) == 0) != portal {
			t.Errorf("portal %v: shadow diagnostics %v", portal, d)
		}
	}
}
