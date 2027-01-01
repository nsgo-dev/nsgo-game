package lightbake_test

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRenderCameraVolumeAbsorption path-traces a glTF slab of glass 0.5 thick before a white wall, and checks that each way of tracing shows the wall times attenuationColor^(0.5/attenuationDistance), and that volumes that absorb nothing leave the picture as it is.
func TestRenderCameraVolumeAbsorption(t *testing.T) {
	const w, h = 16, 16
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 0.5, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	render := func(t *testing.T, volume map[string]any, edit func(*lightbake.CameraRenderOptions)) *lightbake.CameraImage {
		t.Helper()
		slab := testBox(false)
		extensions := map[string]any{"KHR_materials_transmission": map[string]any{"transmissionFactor": 1}}
		slab.extensions = []string{"KHR_materials_transmission"}
		if volume != nil {
			extensions["KHR_materials_volume"] = volume
			slab.extensions = append(slab.extensions, "KHR_materials_volume")
		}
		slab.material = map[string]any{
			"pbrMetallicRoughness": map[string]any{"metallicFactor": 0, "roughnessFactor": 0},
			"extensions":           extensions,
		}
		built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: slab, model: slab.gltf, scaleX: 4, scaleY: 4, scaleZ: 0.5}
      - {id: wall, mesh: plane, posZ: -2, rotX: 1.5707963, scaleX: 10, scaleZ: 10, material: white.material.yaml}
`, fstest.MapFS{
			"slab.gltf":           {Data: gltfJSON(t, slab)},
			"white.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nunlit: true\n")},
		})
		o := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, Bounces: 2, Seed: 3}
		edit(&o)
		img, err := lightbake.RenderCamera(built, cam, o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	mean := func(img *lightbake.CameraImage) (sum math3d.Vec3) {
		for y := range h {
			for x := range w {
				sum = sum.Add(img.At(x, y).Scale(1.0 / (w * h)))
			}
		}
		return sum
	}
	hardware := func(t *testing.T, rayQuery bool) *gpu.HardwareRenderer {
		t.Helper()
		hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
		if err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() { hw.Close() })
		if d := hw.Device(); !d.Features().StorageBuffers || rayQuery && !(d.SupportsRayQuery() && d.SupportsCompute()) {
			t.Skip("the adapter lacks what this way of tracing needs")
		}
		return hw
	}
	for name, setup := range map[string]func(*testing.T) func(*lightbake.CameraRenderOptions){
		"CPU": func(*testing.T) func(*lightbake.CameraRenderOptions) { return func(*lightbake.CameraRenderOptions) {} },
		"software ray queries": func(t *testing.T) func(*lightbake.CameraRenderOptions) {
			sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
			t.Cleanup(func() { sr.Close() })
			return func(o *lightbake.CameraRenderOptions) { o.GPUDevice, o.GPUWaiter = sr.Device(), sr }
		},
		"hardware": func(t *testing.T) func(*lightbake.CameraRenderOptions) {
			hw := hardware(t, false)
			return func(o *lightbake.CameraRenderOptions) { o.Hardware = hw }
		},
		"hardware ray queries": func(t *testing.T) func(*lightbake.CameraRenderOptions) {
			hw := hardware(t, true)
			return func(o *lightbake.CameraRenderOptions) { o.Hardware, o.HardwareRayQuery = hw, true }
		},
	} {
		t.Run(name, func(t *testing.T) {
			edit := setup(t)
			clear := render(t, nil, edit)
			base := mean(clear)
			if !(base.X > 0.5) {
				t.Fatalf("clear glass shows %v of a white wall", base)
			}
			color := math3d.Vec3{X: 0.3, Y: 0.6, Z: 0.9}
			got := mean(render(t, map[string]any{"thicknessFactor": 1, "attenuationDistance": 0.25, "attenuationColor": []float32{color.X, color.Y, color.Z}}, edit))
			for c, v := range [3][3]float32{{got.X, base.X, color.X}, {got.Y, base.Y, color.Y}, {got.Z, base.Z, color.Z}} {
				if want := v[2] * v[2]; !(math.Abs(float64(v[0]/v[1]-want)) <= 0.02) {
					t.Errorf("channel %d: the slab lets %v through, want %v", c, v[0]/v[1], want)
				}
			}
			if black := mean(render(t, map[string]any{"thicknessFactor": 1, "attenuationDistance": 0.25, "attenuationColor": []float32{0, 0, 0}}, edit)); !(black.X <= 0.01*base.X) {
				t.Errorf("a black volume lets %v of %v through", black, base)
			}
			for name, volume := range map[string]map[string]any{
				"no distance":  {"thicknessFactor": 1, "attenuationColor": []float32{0.3, 0.6, 0.9}},
				"white":        {"thicknessFactor": 1, "attenuationDistance": 0.25},
				"no thickness": {"attenuationDistance": 0.25, "attenuationColor": []float32{0.3, 0.6, 0.9}},
			} {
				if !slices.Equal(render(t, volume, edit).Pix, clear.Pix) {
					t.Errorf("a volume with %s changes the picture", name)
				}
			}
		})
	}
}
