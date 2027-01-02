package lightbake_test

import (
	"fmt"
	"math"
	"testing"
	"testing/fstest"
)

// specularPlaneYAML is a 4 m plane of a material, seen from above, under one light: %s is the kind and place of the light.
const specularPlaneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: plane
        mesh: plane
        scaleX: 4
        scaleZ: 4
        material: materials/plane.material.yaml
      - id: lamp
        %s
`

var specularLights = map[string]string{
	"directional": "rotX: -1.22\n        light: {kind: directional, intensity: 2%s}",
	"point":       "\"y\": 1.2\n        x: 0.5\n        light: {kind: point, intensity: 2, range: 6%s}",
	"spot":        "\"y\": 2\n        rotX: -1.5708\n        light: {kind: spot, intensity: 4, range: 8, innerCone: 30, outerCone: 50%s}",
	"area":        "\"y\": 1.5\n        rotX: -1.5708\n        light: {kind: area, intensity: 3, size: [1, 0.6]%s}",
}

// TestSpecularOfALight checks in the rasterizer and the path tracer that a light with specular 0 leaves a black dielectric and a clear coat over it dark, lights a matte surface as it did, and that half of it gives the mean of the two.
func TestSpecularOfALight(t *testing.T) {
	const w, h = 16, 16
	for kind, light := range specularLights {
		for name, mat := range map[string]string{
			"black":  "baseColor: '#000000'\nroughness: 0.4\n",
			"coated": "baseColor: '#000000'\nroughness: 0.6\nclearcoat: 1\nclearcoatRoughness: 0.3\n",
			"white":  "baseColor: '#e0e0e0'\nroughness: 0.4\n",
			"metal":  "baseColor: '#e0c080'\nmetallic: 1\nroughness: 0.5\n",
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				mean := func(specular string) (traced, raster float64) {
					tr, ra := renderBoth(t, fmt.Sprintf(specularPlaneYAML, fmt.Sprintf(light, specular)), fstest.MapFS{"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\n" + mat)}}, w, h)
					for y := range h {
						for x := range w {
							traced += float64(tr(x, y))
							raster += float64(ra(x, y))
						}
					}
					return traced / (w * h), raster / (w * h)
				}
				whole, wholeR := mean("")
				none, noneR := mean(", specular: 0")
				half, halfR := mean(", specular: 0.5")
				for _, c := range []struct {
					renderer          string
					whole, none, half float64
				}{{"path tracer", whole, none, half}, {"rasterizer", wholeR, noneR, halfR}} {
					if !(c.whole > 1e-4) {
						t.Fatalf("%s: the light gives %v", c.renderer, c.whole)
					}
					if name == "white" {
						if !(c.none < c.whole && c.none > 0.6*c.whole) {
							t.Errorf("%s: without specular a white surface has %v of %v", c.renderer, c.none, c.whole)
						}
					} else if !(c.none <= 1e-5) {
						t.Errorf("%s: without specular the surface still has %v of %v", c.renderer, c.none, c.whole)
					}
					if want := (c.whole + c.none) / 2; !(math.Abs(c.half-want) <= 0.02*c.whole) {
						t.Errorf("%s: half the specular gives %v, want %v", c.renderer, c.half, want)
					}
				}
				if d := math.Abs(none - noneR); !(d <= 0.05*whole) {
					t.Errorf("without specular the path tracer has %v and the rasterizer %v", none, noneR)
				}
			})
		}
	}
}
