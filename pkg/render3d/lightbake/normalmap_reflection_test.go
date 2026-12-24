package lightbake_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

// tiltedNormalMap returns issue #3801's 2x2 tangent-space normal map: normals tilted 60 degrees toward +T and -T on the top row, +B and -B below.
func tiltedNormalMap() *image.NRGBA {
	s, c := math.Sin(math.Pi/3), math.Cos(math.Pi/3)
	enc := func(x, y, z float64) color.NRGBA {
		q := func(f float64) uint8 { return uint8(math.Round((f*0.5 + 0.5) * 255)) }
		return color.NRGBA{R: q(x), G: q(y), B: q(z), A: 255}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, enc(s, 0, c))
	img.SetNRGBA(1, 0, enc(-s, 0, c))
	img.SetNRGBA(0, 1, enc(0, s, c))
	img.SetNRGBA(1, 1, enc(0, -s, c))
	return img
}

const furnaceFloorSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#808080"}
  iblIntensity: 1
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 40, scaleZ: 40, material: materials/metal.material.yaml}
      - id: cam
        "y": 1
        posZ: 4
        rotX: -0.35
        camera: {fov: 40, current: true}
`

// TestRenderCameraNormalMapKeepsReflectionsAboveSurface is issue #3801's furnace check, extended by #3819 to rough surfaces: under a uniform grey sky a white metal floor reflects the sky whatever its normal, so the normal-mapped floor must keep the flat floor's mean at every roughness, with no black pixels where the map tilts the normal. A bent normal's GGX lobe still straddles the triangle and loses the part below it, 9% at roughness 0.3; the microsurface reflects every direction above it.
//
// A white dielectric floor pins what the microsurface leaves out: its diffuse lobe still shades with the bent normal, whose cosine lobe loses the part below the triangle, so the normal-mapped plastic floor stays up to about 4% darker than the flat one at this 60° tilt (see the microsurface type), and must not be darker than that or brighter than the flat floor.
func TestRenderCameraNormalMapKeepsReflectionsAboveSurface(t *testing.T) {
	const w, h = 48, 27
	floor := func(t *testing.T, metallic, roughness float64, bumpy bool) (mean float64, dark int, n int) {
		material := fmt.Sprintf("type: material\nversion: 1\nbaseColor: '#ffffff'\nmetallic: %g\nroughness: %g\nuv: {scale: [8, 8]}\n", metallic, roughness)
		mfs := fstest.MapFS{"textures/n.png": {Data: encodePNG(t, tiltedNormalMap())}}
		if bumpy {
			material += "normalMap:\n  texture: textures/n.png\n"
		}
		mfs["materials/metal.material.yaml"] = &fstest.MapFile{Data: []byte(material)}
		built := buildTestScene(t, furnaceFloorSceneYAML, mfs)
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("scene has no active camera")
		}
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, Bounces: 4, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		// The floor fills the lower half of the frame.
		for y := h / 2; y < h; y++ {
			for x := range w {
				c := img.At(x, y)
				l := float64(0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z)
				mean += l
				if l < 0.05 {
					dark++
				}
				n++
			}
		}
		return mean / float64(n), dark, n
	}
	for _, c := range []struct {
		name               string
		metallic, min, max float64
	}{{"metal", 1, -0.015, 0.015}, {"plastic", 0, -0.05, 0.015}} {
		for _, roughness := range []float64{0.02, 0.1, 0.3, 0.6} {
			t.Run(fmt.Sprintf("%s/roughness=%g", c.name, roughness), func(t *testing.T) {
				flat, flatDark, n := floor(t, c.metallic, roughness, false)
				bumpy, bumpyDark, _ := floor(t, c.metallic, roughness, true)
				t.Logf("floor mean: flat %.4f (%d/%d below 0.05), normal-mapped %.4f (%d/%d below 0.05)", flat, flatDark, n, bumpy, bumpyDark, n)
				if d := bumpy/flat - 1; !(d >= c.min) || !(d <= c.max) {
					t.Errorf("normal-mapped floor mean %.4f is %+.1f%% off the flat floor's %.4f, want within %+.1f%% to %+.1f%%", bumpy, 100*d, flat, 100*c.min, 100*c.max)
				}
				if bumpyDark > 0 || flatDark > 0 {
					t.Errorf("%d normal-mapped and %d flat floor pixels below 0.05, want none", bumpyDark, flatDark)
				}
			})
		}
	}
}

// litFloorSceneYAML is furnaceFloorSceneYAML in the dark, lit by a square area light 200 units away in front of the camera, 30 degrees above the floor, where the floor's grazing reflection points.
const litFloorSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  iblIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 40, scaleZ: 40, material: materials/floor.material.yaml}
      - id: cam
        "y": 1
        posZ: 4
        rotX: -0.35
        camera: {fov: 40, current: true}
      - id: panel
        "y": 100
        posZ: -173.2
        rotX: -2.618
        light: {kind: area, size: [10, 10], intensity: 40000}
`

// TestRenderCameraNormalMapLastVertexTakesWholeSurface checks that light sampling at a normal-mapped path's last vertex covers the glossy light that reflects downward off the mapped facet first, which BSDF sampling reaches only along the microsurface's random walk: the normal-mapped floor lit by an area light must render the same DirectOnly, where light sampling alone lights it, as with bounces, where a sampled direction can reach the light too and the floor, alone in the scene, adds no interreflection. Light sampling of a punctual light, which no sampled direction reaches, takes the same path. Without the walk the DirectOnly floor loses that share where the map tilts toward the view, 3% at roughness 0.15 and 6% at 0.3 for white metal.
func TestRenderCameraNormalMapLastVertexTakesWholeSurface(t *testing.T) {
	const w, h = 48, 27
	floor := func(t *testing.T, material string, opts lightbake.CameraRenderOptions) float64 {
		mfs := fstest.MapFS{
			"textures/n.png":                {Data: encodePNG(t, tiltedNormalMap())},
			"materials/floor.material.yaml": {Data: []byte(material + "uv: {scale: [8, 8]}\nnormalMap:\n  texture: textures/n.png\n")},
		}
		built := buildTestScene(t, litFloorSceneYAML, mfs)
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("scene has no active camera")
		}
		opts.Width, opts.Height, opts.Seed = w, h, 1
		img, err := lightbake.RenderCamera(built, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		var mean float64
		n := 0
		for y := h / 2; y < h; y++ {
			for x := range w {
				c := img.At(x, y)
				mean += float64(0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z)
				n++
			}
		}
		return mean / float64(n)
	}
	for _, roughness := range []float64{0.15, 0.3} {
		t.Run(fmt.Sprintf("roughness=%g", roughness), func(t *testing.T) {
			material := fmt.Sprintf("type: material\nversion: 1\nbaseColor: '#ffffff'\nmetallic: 1\nroughness: %g\n", roughness)
			direct := floor(t, material, lightbake.CameraRenderOptions{Samples: 256, DirectOnly: true})
			bounced := floor(t, material, lightbake.CameraRenderOptions{Samples: 256, Bounces: 2})
			t.Logf("normal-mapped floor mean: DirectOnly %.4f, with bounces %.4f", direct, bounced)
			if d := direct/bounced - 1; !(math.Abs(d) <= 0.015) {
				t.Errorf("DirectOnly floor mean %.4f is %+.1f%% off the %.4f with bounces, want within 1.5%%", direct, 100*d, bounced)
			}
		})
	}
}
