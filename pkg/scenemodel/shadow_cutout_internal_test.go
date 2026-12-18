//go:build !release

package scenemodel

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestShadowPassesDrawOnlyMaskedPartsAsCutouts captures a frame of a floor under a card for every shadowed light kind and checks the shadow passes' draws: an alpha-masked card is drawn as a cutout caster, while the opaque floor, and the card when its material is opaque, keep the vertex-only depth pipeline (#3800).
func TestShadowPassesDrawOnlyMaskedPartsAsCutouts(t *testing.T) {
	assets := fstest.MapFS{
		"materials/cutout.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff80'\nalpha: {mode: cutout, cutoff: 0.5}\n")},
		"materials/hash.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff80'\nalpha: {mode: hash}\n")},
		"materials/opaque.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\n")},
	}
	lights := []struct{ name, light string }{
		{"directional", "{kind: directional, intensity: 3, shadows: true}"},
		{"cascades", "{kind: directional, intensity: 3, shadows: true, shadow: {cascades: 2, maxDistance: 12}}"},
		{"spot", "{kind: spot, intensity: 3, outerCone: 70, shadows: true}"},
		{"point", "{kind: point, intensity: 3, shadows: true}"},
	}
	for _, lc := range lights {
		for _, mat := range []string{"cutout", "hash", "opaque"} {
			t.Run(lc.name+"/"+mat, func(t *testing.T) {
				src := fmt.Sprintf(`version: 4
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 8, scaleZ: 8}
      - {id: card, mesh: plane, "y": 1, scaleX: 2, scaleZ: 2, material: materials/%s.material.yaml}
      - {id: light, "y": 4, rotX: -1.5707963, light: %s}
      - {id: cam, "y": 6, rotX: -1.5707963, camera: {fov: 60, current: true}}
`, mat, lc.light)
				doc, err := sceneformat.Parse([]byte(src))
				if err != nil {
					t.Fatal(err)
				}
				built, err := Build(doc, scene3d.NewNode(""), NewAssets(assets))
				if err != nil {
					t.Fatal(err)
				}
				ir, err := NewImageRenderer(built, RenderImageOptions{Width: 32, Height: 32})
				if err != nil {
					t.Fatal(err)
				}
				defer ir.Close()
				if _, err := ir.RenderSceneCamera(); err != nil {
					t.Fatal(err)
				}
				rt, err := render3d.NewRenderTexture(nil, ir.sr.Device(), render3d.RenderTextureDesc{Width: 32, Height: 32, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: ir.depthFormat})
				if err != nil {
					t.Fatal(err)
				}
				defer rt.Close()
				frame, err := ir.r.CaptureFrame(rt.PassDesc("scene", core.RGB(0), 1), 32, 32, render3d.FrameCaptureOptions{})
				if err != nil {
					t.Fatal(err)
				}
				drawn := map[string]int{}
				for _, p := range frame.Passes {
					if p.Kind != "shadow" {
						continue
					}
					for _, d := range p.Draws {
						cutout := d.Shader == "shadow_cutout"
						if cutout != strings.HasSuffix(d.PipelineKey, ".cutout") || cutout != (d.BlendState == "alpha_mask") {
							t.Errorf("pass %s: %s drawn with shader %s, pipeline %s, blend %s", p.Label, d.ObjectName, d.Shader, d.PipelineKey, d.BlendState)
						}
						wantCutout := d.ObjectName == "card" && mat != "opaque"
						if cutout != wantCutout {
							t.Errorf("pass %s: %s drawn with shader %s, want cutout %v", p.Label, d.ObjectName, d.Shader, wantCutout)
						}
						drawn[d.ObjectName]++
					}
				}
				if drawn["card"] == 0 || drawn["floor"] == 0 {
					t.Fatalf("shadow passes drew %v, want the card and the floor", drawn)
				}
			})
		}
	}
}
