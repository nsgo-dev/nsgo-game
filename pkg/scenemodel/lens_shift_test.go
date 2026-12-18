package scenemodel_test

import (
	"fmt"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

func lensShiftSceneYAML(shiftY float32) string {
	return fmt.Sprintf(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Lens Shift
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          intensity: 3
      - id: tower
        "y": 4
        scaleX: 2
        scaleY: 8
        scaleZ: 2
        mesh: box
      - id: floor
        scaleX: 20
        scaleZ: 20
        mesh: plane
      - id: cam
        "y": 1.6
        posZ: 12
        camera:
          projection: perspective
          fov: 50
          shiftY: %g
          current: true
`, shiftY)
}

func TestSceneCameraHonoursLensShift(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ShiftCameras",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "persp",
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(50),
						ShiftX:     sceneformat.Float32(-0.1),
						ShiftY:     sceneformat.Float32(0.25),
						Current:    true,
					},
				},
				{
					ID: "ortho",
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoHeight: sceneformat.Float32(8),
						ShiftX:      sceneformat.Float32(0.2),
						ShiftY:      sceneformat.Float32(-0.3),
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	persp, ok := built.ActiveCamera(16.0 / 9.0)
	if !ok {
		t.Fatal("ActiveCamera returned ok=false")
	}
	if persp.Projection.ShiftX != -0.1 || persp.Projection.ShiftY != 0.25 {
		t.Fatalf("perspective camera shift = (%v, %v), want (-0.1, 0.25)", persp.Projection.ShiftX, persp.Projection.ShiftY)
	}
	if len(built.Cameras) != 2 {
		t.Fatalf("len(Cameras) = %d, want 2", len(built.Cameras))
	}
	ortho := built.Cameras[1].SceneCamera(16.0 / 9.0)
	if ortho.Projection.ShiftX != 0.2 || ortho.Projection.ShiftY != -0.3 {
		t.Fatalf("orthographic camera shift = (%v, %v), want (0.2, -0.3)", ortho.Projection.ShiftX, ortho.Projection.ShiftY)
	}
}

// TestLensShiftGoldenRenders draws #3279's repro scene with shiftY: 0 and shiftY: 0.25 and compares them against testdata/golden/lens_shift_zero.png and testdata/golden/lens_shift_up.png. UPDATE_GOLDEN=1 rewrites the references.
func TestLensShiftGoldenRenders(t *testing.T) {
	const w, h = 160, 120
	renderShift := func(shiftY float32) *image.RGBA {
		doc, err := sceneformat.Parse([]byte(lensShiftSceneYAML(shiftY)))
		if err != nil {
			t.Fatalf("Parse(shiftY=%g): %v", shiftY, err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build(shiftY=%g): %v", shiftY, err)
		}
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatalf("shiftY=%g: no active camera", shiftY)
		}
		return renderSceneWithCamera(t, built, w, h, cam)
	}

	imgZero := renderShift(0)
	imgUp := renderShift(0.25)

	assertReference(t, gametest.GoldenPath("", "lens_shift_zero"), imgZero)
	assertReference(t, gametest.GoldenPath("", "lens_shift_up"), imgUp)

	clear := core.RGB(clearHex)
	cr, cg, cb, _ := clear.Components()
	wantClearR, wantClearG, wantClearB := uint8(cr*255+0.5), uint8(cg*255+0.5), uint8(cb*255+0.5)
	isClear := func(img *image.RGBA, x, y int) bool {
		c := img.RGBAAt(x, y)
		return c.R == wantClearR && c.G == wantClearG && c.B == wantClearB
	}

	// With shiftY=0, the tower reaches past the top edge of the frame at x=w/2.
	if isClear(imgZero, w/2, 0) {
		t.Fatal("shiftY=0: expected tower to be clipped at the top edge (y=0), got clear background")
	}

	// With shiftY=0.25, the tower's top sits cleanly inside the frame below a band of clear sky.
	if !isClear(imgUp, w/2, 0) || !isClear(imgUp, w/2, 5) {
		t.Fatal("shiftY=0.25: expected clear background above the tower's top")
	}
	towerTopY := -1
	for y := 0; y < h; y++ {
		if !isClear(imgUp, w/2, y) {
			towerTopY = y
			break
		}
	}
	if towerTopY <= 5 || towerTopY >= h/2 {
		t.Fatalf("shiftY=0.25: tower top y = %d, want clearly inside the upper half below clear sky", towerTopY)
	}

	// Find the tower's horizontal span at a row near its top and a row well below its top (still above the horizon where background flanks the tower). Both rows must have identical left and right edges because lens shift keeps vertical edges parallel to the image edges.
	spanAt := func(y int) (left, right int) {
		left, right = -1, -1
		for x := 0; x < w; x++ {
			if !isClear(imgUp, x, y) {
				if left == -1 {
					left = x
				}
				right = x
			}
		}
		return left, right
	}
	topL, topR := spanAt(towerTopY + 8)
	midL, midR := spanAt(towerTopY + 36)
	if topL < 0 || midL < 0 || topR <= topL {
		t.Fatalf("failed to detect tower span: top=(%d,%d), mid=(%d,%d)", topL, topR, midL, midR)
	}
	if topL != midL || topR != midR {
		t.Fatalf("shiftY=0.25: tower vertical edges converged or tilted: top span [%d,%d] != lower span [%d,%d]", topL, topR, midL, midR)
	}
}
