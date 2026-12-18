package lightbake_test

import (
	"bytes"
	"fmt"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestAreaLightRectShapeMatchesUnset checks that shape: rect bakes and rasterizes byte-identical to an area light without a shape, and that shape: disk reaches both.
func TestAreaLightRectShapeMatchesUnset(t *testing.T) {
	mfs := fstest.MapFS{"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#b0b0b0'\nroughness: 1\n")}}
	parse := func(shape string) *sceneformat.SceneDoc {
		t.Helper()
		src := fmt.Sprintf(areaBakeSceneYAML, areaBakeCubeYAML, 1.5, 1.5, 40.0)
		if shape != "" {
			src = strings.Replace(src, "          size: [1.5, 1.5]\n", "          size: [1.5, 1.5]\n          shape: "+shape+"\n", 1)
		}
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if got := doc.Layers[0].Objects[2].Light.Shape; got != sceneformat.AreaShape(shape) {
			t.Fatalf("parsed shape %q, want %q", got, shape)
		}
		return doc
	}
	bake := func(doc *sceneformat.SceneDoc) map[string][]byte {
		t.Helper()
		opts := lightbake.DefaultOptions()
		opts.Resolution = 64
		opts.Samples = 16
		opts.DirectOnly = true
		opts.Denoise = lightbake.DenoiseNone
		opts.ProbeCounts = [3]int{2, 2, 2}
		opts.ProbeSamples = 4
		baked, err := lightbake.BakeScene(doc, scenemodel.NewAssets(mfs), "scenes/area.scene.yaml", opts)
		if err != nil {
			t.Fatalf("BakeScene: %v", err)
		}
		return baked.Files
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 8, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	render := func(doc *sceneformat.SceneDoc) []byte {
		t.Helper()
		built, err := scenemodel.BuildWith(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs), scenemodel.BuildOptions{ScenePath: "scenes/area.scene.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		// Real-time: the rasterizer shades the light only when it is not baked.
		built.Lights[0].Doc.Bake = ""
		ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 48, Height: 48})
		if err != nil {
			t.Fatal(err)
		}
		defer ir.Close()
		img, err := ir.Render(cam)
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	equalFiles := func(a, b map[string][]byte) bool { return maps.EqualFunc(a, b, bytes.Equal) }

	unset, rect, disk := parse(""), parse("rect"), parse("disk")
	unsetFiles := bake(unset)
	if !equalFiles(unsetFiles, bake(rect)) {
		t.Error("shape: rect bakes different files from an unset shape")
	}
	if equalFiles(unsetFiles, bake(disk)) {
		t.Error("shape: disk bakes the same files as a rectangle")
	}
	unsetPix := render(unset)
	if !bytes.Equal(unsetPix, render(rect)) {
		t.Error("shape: rect rasterizes differently from an unset shape")
	}
	if bytes.Equal(unsetPix, render(disk)) {
		t.Error("shape: disk rasterizes the same as a rectangle")
	}
}
