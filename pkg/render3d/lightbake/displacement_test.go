package lightbake_test

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestRenderCameraDisplacesSceneMaterials raises a wall by a constant map, from a material file's displacement block and from glTF's KHR_materials_displacement, and checks the wall's place by the sphere of light around a point light: the radiance under the light is that of a wall as far away as the map says.
func TestRenderCameraDisplacesSceneMaterials(t *testing.T) {
	grey := image.NewGray16(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		grey.SetGray16(i%2, i/2, color.Gray16{Y: 0x8000})
	}
	const value = float64(0x8000) / 0xffff
	wall := func(ext map[string]any) []byte {
		q := testQuad(4, 4)
		q.material = map[string]any{"pbrMetallicRoughness": map[string]any{"metallicFactor": 0, "roughnessFactor": 1}}
		if ext != nil {
			q.material["extensions"] = map[string]any{"KHR_materials_displacement": ext}
			q.extensions = []string{"KHR_materials_displacement"}
			q.images = [][]byte{encodePNG(t, grey)}
		}
		return gltfJSON(t, q)
	}
	texture := map[string]any{"index": 0}
	file := func(s string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("type: material\nversion: 1\nroughness: 1\n" + s)}
	}
	mfs := fstest.MapFS{
		"flat.gltf":                       {Data: wall(nil)},
		"offset.gltf":                     {Data: wall(map[string]any{"displacementGeometryFactor": 0.4, "displacementGeometryOffset": 0.1, "displacementGeometryTexture": texture})},
		"untextured.gltf":                 {Data: wall(map[string]any{"displacementGeometryFactor": 0.4, "displacementGeometryOffset": 0.1})},
		"grey.png":                        {Data: encodePNG(t, grey)},
		"materials/flat.material.yaml":    file(""),
		"materials/default.material.yaml": file("displacement:\n  texture: grey.png\n  midlevel: 0\n"),
		"materials/deep.material.yaml":    file("displacement:\n  texture: grey.png\n  scale: -0.6\n  midlevel: 0\n"),
		"materials/vector.material.yaml":  file("displacement:\n  texture: grey.png\n  scale: 0.5\n  midlevel: 0\n  vector: true\n"),
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 0.02, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	render := func(object string) (*lightbake.CameraImage, error) {
		built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: wall, `+object+`}
      - {id: lamp, posZ: 1, light: {kind: point, intensity: 2, range: 50}}
`, mfs)
		return lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 1, Height: 1, Samples: 1, DirectOnly: true, Displacement: &lightbake.DisplacementOptions{EdgeLength: 0.5}})
	}
	atHeight := func(z float64) float32 {
		t.Helper()
		img, err := render("model: flat.gltf, posZ: " + strconv.FormatFloat(z, 'g', -1, 64))
		if err != nil {
			t.Fatal(err)
		}
		if img.Displacement != (lightbake.DisplacementStats{}) {
			t.Fatalf("flat wall reports %+v", img.Displacement)
		}
		return img.Pix[0].X
	}
	for _, tc := range []struct {
		object string
		height float64
	}{
		{"model: offset.gltf", 0.4*value + 0.1},
		{"model: untextured.gltf", 0},
		{"model: flat.gltf, material: materials/flat.material.yaml", 0},
		{"model: flat.gltf, material: materials/default.material.yaml", 0.1 * value},
		{"model: flat.gltf, material: materials/deep.material.yaml", -0.6 * value},
		{"model: flat.gltf, material: materials/vector.material.yaml", 0.5 * value},
	} {
		img, err := render(tc.object)
		if err != nil {
			t.Errorf("%s: %v", tc.object, err)
			continue
		}
		if got, want := img.Pix[0].X, atHeight(tc.height); !(want > 0) || !(math.Abs(float64(got/want-1)) <= 1e-3) {
			t.Errorf("%s: radiance %v, want the %v of a wall at %v", tc.object, got, want, tc.height)
		}
		if diced := img.Displacement.Meshes == 1 && img.Displacement.Triangles > 100; diced != (tc.height != 0) {
			t.Errorf("%s: stats = %+v", tc.object, img.Displacement)
		}
	}
	// A map that cannot be applied fails the render with the object's name instead of leaving it flat.
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: wall, model: flat.gltf, material: materials/default.material.yaml}
`, mfs)
	built.Drawables[0].Parts[0].Material.Displacement = render3d.DisplacementFeature{Scale: float32(math.NaN())}
	if _, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 1, Height: 1, Samples: 1}); err == nil || !strings.Contains(err.Error(), `"wall"`) {
		t.Errorf("NaN scale: error %v, want it to name the wall", err)
	}
}
