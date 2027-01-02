package scenemodel_test

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// crowdScene is a floor under one shadowed light with a field of small boxes lying on it and, last in the document, a large box hanging over them.
func crowdScene(boxes int, light, castShadow string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `version: 4
name: Crowd
layers:
  - name: world
    objects:
      - {id: cam, "y": 5, posZ: 5, rotX: -0.7853982, camera: {fov: 50, current: true}}
      - {id: lamp, "y": 4, rotX: -1.5707963, light: %s}
      - {id: floor, scaleX: 8, scaleZ: 8, mesh: plane, castShadow: "off"}
`, light)
	side := int(math.Ceil(math.Sqrt(float64(boxes))))
	for i := range boxes {
		x := (float64(i%side)/float64(side-1) - 0.5) * 3
		z := (float64(i/side)/float64(side-1) - 0.5) * 3
		fmt.Fprintf(&b, "      - {id: b%d, x: %.3f, \"y\": 0.01, posZ: %.3f, scaleX: 0.01, scaleY: 0.01, scaleZ: 0.01, mesh: box}\n", i, x, z)
	}
	fmt.Fprintf(&b, "      - {id: big, \"y\": 1.5, scaleX: 0.8, scaleY: 0.2, scaleZ: 0.8, mesh: box, castShadow: %q}\n", castShadow)
	return b.String()
}

func renderCrowd(t *testing.T, doc string) *image.RGBA {
	t.Helper()
	const w, h = 64, 48
	scene, err := sceneformat.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus, PointShadowResolution: 64, ShadowResolution: 128})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	return renderBuiltFrame(t, built, r, sr, w, h)
}

// TestCrowdKeepsTheLargestLocalShadows covers scenes that ask for more casters than a local shadow atlas has slots for: they render, and when more casters than slots are in the light's range, the largest ones keep their shadows.
func TestCrowdKeepsTheLargestLocalShadows(t *testing.T) {
	for name, light := range map[string]string{
		"point": `{kind: point, intensity: 60, range: 12, shadows: true}`,
		"spot":  `{kind: spot, intensity: 200, range: 12, outerCone: 40, shadows: true}`,
	} {
		for _, boxes := range []int{2047, 4200} {
			t.Run(fmt.Sprintf("%s/%d", name, boxes), func(t *testing.T) {
				lit := renderCrowd(t, crowdScene(boxes, light, "off"))
				shadowed := renderCrowd(t, crowdScene(boxes, light, "on"))
				darker := 0
				for i := 0; i < len(lit.Pix); i += 4 {
					if int(lit.Pix[i])-int(shadowed.Pix[i]) > 20 {
						darker++
					}
				}
				if darker < 20 {
					t.Errorf("the large box darkens %d pixels of the floor, want its shadow there", darker)
				}
			})
		}
	}
}
