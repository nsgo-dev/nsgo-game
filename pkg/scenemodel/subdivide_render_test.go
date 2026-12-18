package scenemodel_test

import (
	"image"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// renderSubdivideScene builds src and draws it on the software GPU from a camera at eye looking at the origin.
func renderSubdivideScene(t *testing.T, label, src string, eye math3d.Vec3) *image.RGBA {
	t.Helper()
	scenemodel.ClearCSGCache()
	doc, err := sceneformat.Parse([]byte(src))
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
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: label})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(40), float32(renderWidth)/renderHeight, 0.1, 40)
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
		Label:            label,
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
	out := sr.Image()
	img := image.NewRGBA(out.Bounds())
	copy(img.Pix, out.Pix)
	return img
}

// TestSubdivideBoxLevelsGoldenRender draws mesh: box without subdivide and at levels 1, 2 and 3, left to right (#3208).
func TestSubdivideBoxLevelsGoldenRender(t *testing.T) {
	img := renderSubdivideScene(t, "subdivide_box_levels", `version: 4
layers:
  - name: world
    objects:
      - {id: l0, mesh: box, x: -2.1, material: materials/plaster.material.yaml}
      - {id: l1, mesh: box, x: -0.7, subdivide: {levels: 1}, material: materials/plaster.material.yaml}
      - {id: l2, mesh: box, x: 0.7, subdivide: {levels: 2}, material: materials/plaster.material.yaml}
      - {id: l3, mesh: box, x: 2.1, subdivide: {levels: 3}, material: materials/plaster.material.yaml}
`, math3d.Vec3{X: 0, Y: 2.4, Z: 6.4})
	assertReference(t, gametest.GoldenPath("", "subdivide_box_levels"), img)
}

// TestSubdivideCSGBowlGoldenRender draws the CSG bowl of #3208 without subdivide (left) and at level 2 (right), with two materials.
func TestSubdivideCSGBowlGoldenRender(t *testing.T) {
	const bowl = `        csg: {op: union}
        children:
          - {id: OUTER, csg: {shape: box, size: [1, 1, 1]}, material: materials/plaster.material.yaml}
          - {id: INNER, csg: {shape: box, size: [0.8, 0.8, 0.8], op: subtract}, material: materials/trim.material.yaml, "y": 0.2}
`
	src := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sharp\n        x: -0.9\n" + replaceIDs(bowl, "a") +
		"      - id: soft\n        x: 0.9\n        subdivide: {levels: 2}\n" + replaceIDs(bowl, "b")
	img := renderSubdivideScene(t, "subdivide_csg_bowl", src, math3d.Vec3{X: 0, Y: 2.6, Z: 3.4})
	assertReference(t, gametest.GoldenPath("", "subdivide_csg_bowl"), img)
}

// replaceIDs gives the bowl's children IDs unique to one copy.
func replaceIDs(s, suffix string) string {
	return strings.NewReplacer("OUTER", "outer_"+suffix, "INNER", "inner_"+suffix).Replace(s)
}
