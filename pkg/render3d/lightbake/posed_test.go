package lightbake_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// posedSceneYAML is a model in front of a magenta sky, lit by one sun, with no floor, so every pixel that is not sky belongs to the model's silhouette. %s is the model's object block.
const posedSceneYAML = `version: 4
environment:
  sky:
    kind: color
    color: "#ff00ff"
layers:
  - name: world
    objects:
%s      - id: sun
        rotX: -0.6
        rotY: 0.4
        light:
          kind: directional
          intensity: 3
`

// silhouette returns the pixels of a w x h linear image (read through at) that are not the magenta sky.
func silhouette(w, h int, at func(x, y int) math3d.Vec3) []bool {
	mask := make([]bool, w*h)
	for y := range h {
		for x := range w {
			c := at(x, y)
			mask[y*w+x] = c.Sub(math3d.Vec3{X: 1, Z: 1}).Len() > 0.6
		}
	}
	return mask
}

// iou returns the intersection over union of two silhouettes and the size of the first.
func iou(a, b []bool) (float64, int) {
	var inter, union, na int
	for i := range a {
		if a[i] {
			na++
		}
		if a[i] && b[i] {
			inter++
		}
		if a[i] || b[i] {
			union++
		}
	}
	return float64(inter) / float64(max(union, 1)), na
}

// silhouettes path-traces and rasterizes built from cam and returns both silhouettes.
func silhouettes(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) (traced, raster []bool) {
	t.Helper()
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 6})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	ra, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	return silhouette(w, h, tr.At), silhouette(w, h, func(x, y int) math3d.Vec3 {
		c := ra.At(x, y)
		return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
	})
}

// TestRenderCameraTracesSkinnedMeshInClipPose plays RiggedSimple's clip to 0.5 s, applies the pose, and checks that the path-traced silhouette is the one the rasterizer draws at that time, not the bind pose's.
func TestRenderCameraTracesSkinnedMeshInClipPose(t *testing.T) {
	dir := filepath.Join("..", "..", "gltf", "testdata", "khronos", "RiggedSimple", "glTF")
	assets := scenemodel.NewAssets(os.DirFS(dir))
	doc, err := sceneformat.Parse(fmt.Appendf(nil, posedSceneYAML, `      - id: man
        "y": 0.9
        scaleX: 0.2
        scaleY: 0.2
        scaleZ: 0.2
        model: RiggedSimple.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), assets)
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 160, 160
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.9, Z: 3.2}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 0.9}, math3d.Vec3Up())
	bindTraced, _ := silhouettes(t, built, cam, w, h)

	model, err := assets.Model("RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(model)
	if err != nil {
		t.Fatal(err)
	}
	player.Seek(500 * time.Millisecond)
	var skin *scenemodel.Skin
	for _, d := range built.Drawables {
		if d.Skin != nil {
			skin = d.Skin
		}
	}
	if skin == nil {
		t.Fatal("RiggedSimple built no skinned drawable")
	}
	skin.ApplyPose(player.Pose())
	traced, raster := silhouettes(t, built, cam, w, h)

	match, n := iou(traced, raster)
	stale, _ := iou(bindTraced, raster)
	t.Logf("silhouette at 0.5 s: %d pixels; IoU with the rasterizer %.4f, bind pose's IoU %.4f", n, match, stale)
	if n < 200 {
		t.Fatalf("silhouette has %d pixels: the model is not in view", n)
	}
	if !(stale <= 0.9) {
		t.Fatalf("bind pose IoU %.4f: the clip at 0.5 s barely moves the model, so the test proves nothing", stale)
	}
	if !(match >= 0.97) {
		t.Errorf("path-traced silhouette IoU with the rasterizer %.4f, want at least 0.97", match)
	}
}

// TestRenderCameraTracesMorphedMesh sets AnimatedMorphCube's morph weights and checks that the path-traced silhouette follows the blended shape the rasterizer draws.
func TestRenderCameraTracesMorphedMesh(t *testing.T) {
	dir := filepath.Join("..", "..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	doc, err := sceneformat.Parse(fmt.Appendf(nil, posedSceneYAML, `      - id: cube
        rotY: 0.6
        rotX: 0.4
        scaleX: 1
        scaleY: 1
        scaleZ: 1
        model: AnimatedMorphCube.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 160, 160
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	restTraced, _ := silhouettes(t, built, cam, w, h)
	var morphed *scenemodel.Drawable
	for _, d := range built.Drawables {
		if len(d.MorphTargetNames()) > 0 {
			morphed = d
		}
	}
	if morphed == nil {
		t.Fatal("AnimatedMorphCube built no morphed drawable")
	}
	if err := morphed.SetMorphWeights([]float32{1, 1}); err != nil {
		t.Fatal(err)
	}
	traced, raster := silhouettes(t, built, cam, w, h)
	match, n := iou(traced, raster)
	stale, _ := iou(restTraced, raster)
	t.Logf("morphed silhouette: %d pixels; IoU with the rasterizer %.4f, rest shape's IoU %.4f", n, match, stale)
	if n < 200 {
		t.Fatalf("silhouette has %d pixels: the model is not in view", n)
	}
	if !(stale <= 0.95) {
		t.Fatalf("rest shape IoU %.4f: the weights barely change the silhouette", stale)
	}
	if !(match >= 0.97) {
		t.Errorf("path-traced silhouette IoU with the rasterizer %.4f, want at least 0.97", match)
	}
}
