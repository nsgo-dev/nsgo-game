package lightbake

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// texturedRow builds count spheres in a row, each a mesh of its own with about 4*rings*rings triangles and a noise of size x size pixels for its color and its roughness.
func texturedRow(tb testing.TB, count, rings, size int) *scenemodel.Built {
	tb.Helper()
	mfs := fstest.MapFS{}
	var doc strings.Builder
	doc.WriteString("version: 4\nenvironment:\n  sky: {kind: gradient, zenith: \"#4060a0\", horizon: \"#d0d0c0\", ground: \"#605040\"}\n  iblIntensity: 1\nlayers:\n  - name: world\n    objects:\n      - {id: sun, rotX: -0.9, rotY: -2.3, light: {kind: directional, intensity: 2}}\n")
	for i := range count {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for y := range size {
			for x := range size {
				h := uint32(x*73856093 ^ y*19349663 ^ i*83492791)
				h ^= h >> 13
				h *= 0x5bd1e995
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(h), G: uint8(h >> 8), B: uint8(h >> 16), A: 255})
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			tb.Fatal(err)
		}
		mfs[fmt.Sprintf("t%d.png", i)] = &fstest.MapFile{Data: buf.Bytes()}
		mfs[fmt.Sprintf("m%d.material.yaml", i)] = &fstest.MapFile{Data: fmt.Appendf(nil, "type: material\nversion: 1\ntexture: t%d.png\nroughnessMap: t%d.png\n", i, i)}
		fmt.Fprintf(&doc, "      - {id: ball%d, mesh: sphere, x: %g, \"y\": 0.5, material: m%d.material.yaml}\n", i, 1.2*(float64(i)-float64(count-1)/2), i)
	}
	parsed, err := sceneformat.Parse([]byte(doc.String()))
	if err != nil {
		tb.Fatal(err)
	}
	built, err := scenemodel.Build(parsed, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		tb.Fatal(err)
	}
	for _, d := range built.Drawables {
		d.Parts[0].Mesh = smoothUVSphere(0.5, 2*rings, rings)
	}
	return built
}

// camerasAround returns n cameras in a circle about the origin.
func camerasAround(n int) []*scene3d.Camera {
	cams := make([]*scene3d.Camera, n)
	for i := range cams {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		cams[i] = scene3d.NewPerspectiveCamera(math3d.Vec3{X: float32(6 * sin), Y: 2, Z: float32(6 * cos)}, math3d.DegToRad(40), 1.5, 0.1, 100)
		cams[i].LookAt(math3d.Vec3{Y: 0.5}, math3d.Vec3Up())
	}
	return cams
}

// TestCameraSceneKeepsGeometry checks what a prepared scene builds again: nothing for another camera, image, light or sky, the structure for rays but not the pixels of the textures when a node moves.
func TestCameraSceneKeepsGeometry(t *testing.T) {
	built := texturedRow(t, 2, 6, 8)
	scene, err := PrepareCameraScene(built)
	if err != nil {
		t.Fatal(err)
	}
	defer scene.Close()
	opts := CameraRenderOptions{Width: 6, Height: 4, Samples: 1, EnvironmentSampling: true}
	render := func(cam *scene3d.Camera, opts CameraRenderOptions) *cameraGeometry {
		t.Helper()
		if _, err := scene.Render(cam, opts); err != nil {
			t.Fatal(err)
		}
		return scene.kept.geometry
	}
	update := func(built *scenemodel.Built) {
		t.Helper()
		if err := scene.Update(built); err != nil {
			t.Fatal(err)
		}
	}
	cams := camerasAround(3)
	first := render(cams[0], opts)
	sky := scene.kept.skies.kept[0].dist
	if render(cams[1], opts) != first {
		t.Error("another camera built the geometry again")
	}
	wide := opts
	wide.Width, wide.Bounces, wide.Seed = 9, 1, 7
	if render(cams[2], wide) != first {
		t.Error("another image size built the geometry again")
	}
	update(built)
	if render(cams[0], opts) != first {
		t.Error("an update without a change built the geometry again")
	}
	if kept := scene.kept.skies.kept; len(kept) != 1 || kept[0].dist != sky {
		t.Error("the distribution of an unchanged sky was worked out again")
	}
	relit := *built
	relit.Lights, relit.Environment.IBLIntensity = nil, 0.25
	update(&relit)
	if render(cams[0], opts) != first {
		t.Error("other lights built the geometry again")
	}
	built.Drawables[0].Node.SetPosition(math3d.Vec3{Y: 2})
	update(built)
	moved := render(cams[0], opts)
	if moved == first {
		t.Fatal("a moved node kept its old geometry")
	}
	if len(moved.textures) == 0 {
		t.Fatal("the scene has no textures, so the test proves nothing")
	}
	for k, tex := range moved.textures {
		if had := first.textures[k]; had == nil || len(tex.pix) == 0 || &tex.pix[0] != &had.pix[0] {
			t.Error("a moved node had a texture decoded again")
		}
	}
}

// BenchmarkCameraViews renders eight small views of a scene with 2K textures and 200 000 triangles, each on its own and from one prepared scene, on the CPU and on the machine's GPU where that has ray queries.
func BenchmarkCameraViews(b *testing.B) {
	built := texturedRow(b, 4, 160, 2048)
	cams := camerasAround(8)
	devices := map[string]CameraRenderOptions{"CPU": {}}
	if hw, err := gpu.NewComputeRenderer(); err == nil {
		defer hw.Close()
		if hw.Device().SupportsHardwareRayQuery() && hw.Device().SupportsCompute() {
			devices["GPU"] = CameraRenderOptions{Hardware: hw, HardwareRayQuery: true}
		}
	}
	for name, opts := range devices {
		opts.Width, opts.Height, opts.Samples, opts.Bounces, opts.EnvironmentSampling = 96, 64, 4, 2, true
		b.Run(name+"/RenderCamera", func(b *testing.B) {
			for b.Loop() {
				for _, cam := range cams {
					if _, err := RenderCamera(built, cam, opts); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
		b.Run(name+"/CameraScene", func(b *testing.B) {
			for b.Loop() {
				scene, err := PrepareCameraScene(built)
				if err != nil {
					b.Fatal(err)
				}
				for _, cam := range cams {
					if _, err := scene.Render(cam, opts); err != nil {
						b.Fatal(err)
					}
				}
				scene.Close()
			}
		})
	}
}
