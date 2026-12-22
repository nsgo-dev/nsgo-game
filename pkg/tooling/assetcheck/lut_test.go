package assetcheck_test

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func encodePNGBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestCheckSceneColorLUT(t *testing.T) {
	validCube := []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n")
	id4, err := render3d.IdentityLUT(4)
	if err != nil {
		t.Fatal(err)
	}
	stripImg, err := id4.StripImage()
	if err != nil {
		t.Fatal(err)
	}
	validStripPNG := encodePNGBytes(t, stripImg)
	badStripPNG := encodePNGBytes(t, image.NewNRGBA(image.Rect(0, 0, 10, 4)))

	cubeScene := "version: 4\nname: Graded\nenvironment:\n  adjustments:\n    lut: luts/look.cube\nlayers:\n  - name: world\n"
	pngScene := "version: 4\nname: GradedPNG\nenvironment:\n  adjustments:\n    lut: luts/look.png\nlayers:\n  - name: world\n"

	t.Run("valid cube", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(cubeScene)},
			"luts/look.cube":      {Data: validCube},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	t.Run("valid strip png", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(pngScene)},
			"luts/look.png":       {Data: validStripPNG},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	t.Run("missing cube", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(cubeScene)},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "scenes/g.scene.yaml" || rep.Problems[0].Line != 5 {
			t.Fatalf("problems = %v, want 1 problem at scenes/g.scene.yaml:5", rep.Problems)
		}
	})

	t.Run("corrupt cube", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(cubeScene)},
			"luts/look.cube":      {Data: []byte("LUT_3D_SIZE 2\n0 0 0\n")},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "luts/look.cube" || !strings.Contains(rep.Problems[0].Message, "LUT") {
			t.Fatalf("problems = %v, want LUT parse error on luts/look.cube", rep.Problems)
		}
	})

	t.Run("invalid strip dimensions png", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(pngScene)},
			"luts/look.png":       {Data: badStripPNG},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "luts/look.png" || !strings.Contains(rep.Problems[0].Message, "height*height") {
			t.Fatalf("problems = %v, want strip dimension error on luts/look.png", rep.Problems)
		}
	})

	valid3DL := []byte("0 1023\n0 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n")
	dlScene := "version: 4\nname: Graded3DL\nenvironment:\n  adjustments:\n    lut: luts/look.3dl\nlayers:\n  - name: world\n"

	t.Run("valid 3dl", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(dlScene)},
			"luts/look.3dl":       {Data: valid3DL},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	t.Run("corrupt 3dl", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{
			"scenes/g.scene.yaml": {Data: []byte(dlScene)},
			"luts/look.3dl":       {Data: []byte("0 1023\n0 0 0\n")},
		})
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "luts/look.3dl" || !strings.Contains(rep.Problems[0].Message, "LUT") {
			t.Fatalf("problems = %v, want LUT parse error on luts/look.3dl", rep.Problems)
		}
	})
}
