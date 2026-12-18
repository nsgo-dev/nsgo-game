package scenemodel_test

import (
	"image"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// A box with a bevel builds the csg package's RoundedBox, a box without one builds exactly Box, and the CSG cache tells bevels apart (#3203).
func TestCSGBoxBevel(t *testing.T) {
	scenemodel.ClearCSGCache()
	for shape, want := range map[string]func() (*csg.Solid, error){
		"{shape: box, size: [1, 2, 1]}":                               func() (*csg.Solid, error) { return csg.Box(math3d.Vec3{X: 1, Y: 2, Z: 1}) },
		"{shape: box, size: [1, 2, 1], bevelSegments: 3}":             func() (*csg.Solid, error) { return csg.Box(math3d.Vec3{X: 1, Y: 2, Z: 1}) },
		"{shape: box, size: [1, 2, 1], bevel: 0.2}":                   func() (*csg.Solid, error) { return csg.RoundedBox(math3d.Vec3{X: 1, Y: 2, Z: 1}, 0.2, 0) },
		"{shape: box, size: [1, 2, 1], bevel: 0.2, bevelSegments: 1}": func() (*csg.Solid, error) { return csg.RoundedBox(math3d.Vec3{X: 1, Y: 2, Z: 1}, 0.2, 1) },
		"{shape: box, size: [1, 2, 1], bevel: 0.3, bevelSegments: 6}": func() (*csg.Solid, error) { return csg.RoundedBox(math3d.Vec3{X: 1, Y: 2, Z: 1}, 0.3, 6) },
		"{shape: plane, size: [1, 0.1, 1]}":                           func() (*csg.Solid, error) { return csg.Box(math3d.Vec3{X: 1, Y: 0.1, Z: 1}) },
	} {
		solid, err := want()
		if err != nil {
			t.Fatal(err)
		}
		wantMesh := solid.ToMesh().Mesh
		got := buildCSGShape(t, shape)
		if !reflect.DeepEqual(got.Positions, wantMesh.Positions) || !reflect.DeepEqual(got.Indices, wantMesh.Indices) {
			t.Errorf("%s mesh differs from the csg package's own shape", shape)
		}
	}
}

const csgBevelSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: block
        csg: {}
        material: materials/plaster.material.yaml
        children:
          - {id: body, csg: {shape: box, size: [1, 1, 1]BEVEL}}
          - {id: hole, csg: {shape: cylinder, radius: 0.2, height: 2, op: subtract}, rotX: 1.5708}
`

// renderCSGBevelScene renders the issue's repro scene: a unit box, rounded with bevel when it is not empty, with a cylinder cut through it.
func renderCSGBevelScene(t *testing.T, bevel string) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(strings.Replace(csgBevelSceneYAML, "BEVEL", bevel, 1)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "csg_bevel"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 1.3, Z: 2.2}, math3d.DegToRad(40), float32(renderWidth)/renderHeight, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.8, Z: -0.4},
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 3.0,
		}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "csg_bevel",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

// The repro scene of #3203 renders a rounded box with a hole cut through it, and the rounding changes the image against the sharp box.
func TestCSGBevelGoldenRender(t *testing.T) {
	sharp := renderCSGBevelScene(t, "")
	rounded := renderCSGBevelScene(t, ", bevel: 0.15, bevelSegments: 4")
	differ := 0
	for i := 0; i < len(sharp.Pix); i += 4 {
		if sharp.Pix[i] != rounded.Pix[i] || sharp.Pix[i+1] != rounded.Pix[i+1] || sharp.Pix[i+2] != rounded.Pix[i+2] {
			differ++
		}
	}
	if differ < renderWidth*renderHeight/100 {
		t.Fatalf("rounded render differs from the sharp one in %d pixels, want at least 1%%", differ)
	}
	assertReference(t, gametest.GoldenPath("", "csg_bevel"), rounded)
}
