package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

func TestActiveCameraResolvesFocalLengthAndShift(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{
				Current:     true,
				FocalLength: sceneformat.Float32(50),
				ShiftY:      sceneformat.Float32(0.2),
			}}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		aspect  float32
		wantDeg float64
	}{{16.0 / 9, 22.895}, {9.0 / 16, 39.598}} {
		cam, ok := built.ActiveCamera(tc.aspect)
		if !ok {
			t.Fatal("no active camera")
		}
		if got := float64(cam.Projection.FOVY) * 180 / math.Pi; !(math.Abs(got-tc.wantDeg) <= 0.01) {
			t.Fatalf("aspect %v: FOVY = %v degrees, want about %v", tc.aspect, got, tc.wantDeg)
		}
		if cam.Projection.ShiftX != 0 || cam.Projection.ShiftY != 0.2 {
			t.Fatalf("aspect %v: shift = (%v, %v), want (0, 0.2)", tc.aspect, cam.Projection.ShiftX, cam.Projection.ShiftY)
		}
	}
}

func focalLengthRenderSceneYAML(cameraFields string) string {
	return fmt.Sprintf(`version: 4
name: Lens
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          intensity: 3
      - id: cam
        posZ: 8
        "y": 0
        camera:
          current: true
%s
      - id: box
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        mesh: box
`, cameraFields)
}

func TestFocalLengthRendererMatchesComputedFOVAndChangesFraming(t *testing.T) {
	const w, h = 160, 90
	aspect := float32(w) / float32(h)

	renderWith := func(cameraFields string) *image.RGBA {
		doc, err := sceneformat.Parse([]byte(focalLengthRenderSceneYAML(cameraFields)))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(aspect)
		if !ok {
			t.Fatal("no active camera")
		}
		return renderSceneWithCamera(t, built, w, h, cam)
	}

	img50 := renderWith("          focalLength: 50\n          sensorWidth: 36\n          sensorFit: auto")
	fov50Deg := math3d.RadToDeg(scene3d.FOVYFromFocalLength(50, 36, 24, scene3d.SensorFitAuto, aspect))
	imgFOV := renderWith(fmt.Sprintf("          fov: %.7g", fov50Deg))
	if !bytes.Equal(img50.Pix, imgFOV.Pix) {
		t.Fatal("50 mm focalLength render differs from helper-computed fov render")
	}

	img24 := renderWith("          focalLength: 24\n          sensorWidth: 36\n          sensorFit: auto")
	img85 := renderWith("          focalLength: 85\n          sensorWidth: 36\n          sensorFit: auto")

	clear := core.RGB(clearHex)
	cr, cg, cb, _ := clear.Components()
	wantR, wantG, wantB := uint8(cr*255+0.5), uint8(cg*255+0.5), uint8(cb*255+0.5)
	countNonClear := func(img *image.RGBA) int {
		n := 0
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := img.RGBAAt(x, y)
				if c.R != wantR || c.G != wantG || c.B != wantB {
					n++
				}
			}
		}
		return n
	}

	pix24 := countNonClear(img24)
	pix50 := countNonClear(img50)
	pix85 := countNonClear(img85)
	if pix24 <= 0 || pix50 <= pix24 || pix85 <= pix50 {
		t.Fatalf("expected subject coverage to grow with focal length: 24mm=%d, 50mm=%d, 85mm=%d", pix24, pix50, pix85)
	}
}
