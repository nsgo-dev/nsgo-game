package lightbake_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// mirroredBallSceneYAML is issue #3804's repro: a sphere on a floor under a sun, against a black sky; %g is the sphere's scaleX and %s the lightmap block both objects get, empty for RenderCamera.
const mirroredBallSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
layers:
  - name: world
    objects:
      - {id: floor, mesh: box, "y": -0.1, scaleX: 6, scaleY: 0.2, scaleZ: 6%[2]s}
      - {id: ball, mesh: sphere, "y": 0.6, scaleX: %[1]g%[2]s}
      - id: sun
        rotX: -0.9
        rotY: 0.6
        light: {kind: directional, intensity: 3, bake: static}
      - id: cam
        "y": 1.6
        posZ: 4
        rotX: -0.25
        camera: {fov: 45, current: true}
`

// TestRenderCameraMirroredMeshMatchesUnmirrored renders the repro with the sphere at scaleX 1 and -1: the sphere is symmetric, so both must path-trace alike, where a mirrored sphere used to be culled from the front and render black.
func TestRenderCameraMirroredMeshMatchesUnmirrored(t *testing.T) {
	const w, h = 64, 36
	render := func(scaleX float32) []uint8 {
		doc, err := sceneformat.Parse(fmt.Appendf(nil, mirroredBallSceneYAML, scaleX, ""))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
		if err != nil {
			t.Fatal(err)
		}
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("no active camera")
		}
		img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, Seed: 2})
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	plain, mirrored := render(1), render(-1)
	center := (h/2*w + w/2) * 4
	var sum, worst int
	for i := 0; i < len(plain); i += 4 {
		for k := range 3 {
			d := int(plain[i+k]) - int(mirrored[i+k])
			d = max(d, -d)
			sum += d
			worst = max(worst, d)
		}
	}
	mean := float64(sum) / float64(w*h*3)
	t.Logf("center pixel: scaleX 1 = %d, scaleX -1 = %d; mean channel difference %.2f, largest %d", plain[center], mirrored[center], mean, worst)
	if plain[center] < 150 {
		t.Fatalf("unmirrored sphere's center pixel %d: the sphere is not lit in view", plain[center])
	}
	if d := int(plain[center]) - int(mirrored[center]); d > 8 || d < -8 {
		t.Errorf("mirrored sphere's center pixel %d, want within 8 of the unmirrored %d", mirrored[center], plain[center])
	}
	if !(mean <= 2) {
		t.Errorf("mean channel difference %.2f between the mirrored and unmirrored renders, want at most 2", mean)
	}
}

// TestBakeSceneMirroredMeshMatchesUnmirrored bakes the repro with both objects static and checks that the mirrored sphere's lightmap, drawn by the rasterizer, lights it as the unmirrored one's does.
func TestBakeSceneMirroredMeshMatchesUnmirrored(t *testing.T) {
	const w, h = 64, 36
	render := func(scaleX float32) []float32 {
		doc, err := sceneformat.Parse(fmt.Appendf(nil, mirroredBallSceneYAML, scaleX, ", lightmap: {static: true}"))
		if err != nil {
			t.Fatal(err)
		}
		opts := lightbake.DefaultOptions()
		opts.Resolution = 256
		opts.TexelsPerUnit = 24
		opts.Samples = 32
		opts.Bounces = 1
		opts.Format = lightbake.AtlasHDR
		opts.ProbeCounts = [3]int{2, 2, 2}
		opts.ProbeSamples = 16
		baked, err := lightbake.BakeScene(doc, nil, "scenes/ball.scene.yaml", opts)
		if err != nil {
			t.Fatal(err)
		}
		bakedFS := fstest.MapFS{}
		for k, data := range baked.Files {
			bakedFS[k] = &fstest.MapFile{Data: data}
		}
		built, err := scenemodel.BuildWith(doc, scene3d.NewNode(""), scenemodel.NewAssets(bakedFS), scenemodel.BuildOptions{ScenePath: "scenes/ball.scene.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		if !built.HasLightmaps() {
			t.Fatal("baked scene has no lightmaps")
		}
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("no active camera")
		}
		ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
		if err != nil {
			t.Fatal(err)
		}
		defer ir.Close()
		img, err := ir.RenderLinear(cam)
		if err != nil {
			t.Fatal(err)
		}
		// The sphere's lit top, a 5x3 block of pixels above the image center.
		var lum []float32
		for y := h/2 - 6; y <= h/2-4; y++ {
			for x := w/2 - 2; x <= w/2+2; x++ {
				c := img.At(x, y)
				lum = append(lum, 0.2126*c[0]+0.7152*c[1]+0.0722*c[2])
			}
		}
		return lum
	}
	plain, mirrored := render(1), render(-1)
	var ps, ms float32
	for i := range plain {
		ps += plain[i]
		ms += mirrored[i]
	}
	t.Logf("sphere top's mean linear luminance: scaleX 1 = %.4f, scaleX -1 = %.4f", ps/float32(len(plain)), ms/float32(len(plain)))
	if !(ps > 0) {
		t.Fatal("the unmirrored sphere's top is black")
	}
	if d := ms/ps - 1; !(math.Abs(float64(d)) <= 0.05) {
		t.Errorf("mirrored sphere's baked top %.4f, want within 5%% of the unmirrored %.4f", ms/float32(len(plain)), ps/float32(len(plain)))
	}
}

// TestRenderCameraTracesMirroringSkin mirrors RiggedSimple's root joint, so the skin mirrors the cylinder while its node does not, and checks that the path tracer draws the silhouette and shading the rasterizer draws, which flips the part's front faces for it (#3642): the same silhouette, and shading that tracks the rasterizer's pixel for pixel as closely as it does for the unmirrored model.
func TestRenderCameraTracesMirroringSkin(t *testing.T) {
	dir := filepath.Join("..", "..", "gltf", "testdata", "khronos", "RiggedSimple", "glTF")
	doc, err := sceneformat.Parse(fmt.Appendf(nil, posedSceneYAML, `      - id: man
        "y": 0.9
        rotY: 0.5
        scaleX: 0.2
        scaleY: 0.2
        scaleZ: 0.2
        model: RiggedSimple.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 160, 160
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.9, Z: 3.2}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 0.9}, math3d.Vec3Up())
	// measure returns the silhouette IoU, the path-traced to rasterized mean luminance ratio over the pixels both draw, and the correlation of their luminances there.
	measure := func(mirror bool) (match, ratio, corr float64) {
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(os.DirFS(dir)))
		if err != nil {
			t.Fatal(err)
		}
		var skinned *scenemodel.Drawable
		for _, d := range built.Drawables {
			if d.Skin != nil {
				skinned = d
			}
		}
		if skinned == nil {
			t.Fatal("RiggedSimple built no skinned drawable")
		}
		if mirror {
			root := built.Objects["man"].FindByName("Bone")
			if root == nil {
				t.Fatal("RiggedSimple has no Bone joint")
			}
			local := root.Local
			local.Scale.X = -local.Scale.X
			root.SetLocal(local)
		}
		if got := skinned.PartMirrored(0); got != mirror {
			t.Fatalf("PartMirrored = %v with the root joint mirrored %v", got, mirror)
		}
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
		rasterAt := func(x, y int) math3d.Vec3 {
			c := ra.At(x, y)
			return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
		}
		traced, raster := silhouette(w, h, tr.At), silhouette(w, h, rasterAt)
		match, n := iou(traced, raster)
		if n < 200 {
			t.Fatalf("silhouette has %d pixels: the model is not in view", n)
		}
		lum := func(c math3d.Vec3) float64 { return float64(0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z) }
		var tl, rl []float64
		for y := range h {
			for x := range w {
				if traced[y*w+x] && raster[y*w+x] {
					tl = append(tl, lum(tr.At(x, y)))
					rl = append(rl, lum(rasterAt(x, y)))
				}
			}
		}
		tm, _ := meanStd(tl)
		rm, _ := meanStd(rl)
		return match, tm / rm, correlation(tl, rl)
	}
	plainIoU, plainRatio, plainCorr := measure(false)
	match, ratio, corr := measure(true)
	t.Logf("unmirrored: IoU %.4f, pathtrace/raster luminance %.3f, correlation %.3f; mirrored skin: IoU %.4f, luminance %.3f, correlation %.3f", plainIoU, plainRatio, plainCorr, match, ratio, corr)
	if !(match >= 0.97) {
		t.Errorf("mirrored skin's silhouette IoU with the rasterizer %.4f, want at least 0.97", match)
	}
	if d := ratio/plainRatio - 1; !(math.Abs(d) <= 0.05) {
		t.Errorf("mirrored skin's pathtrace/raster luminance %.3f, want within 5%% of the unmirrored model's %.3f", ratio, plainRatio)
	}
	if !(corr >= plainCorr-0.05) {
		t.Errorf("mirrored skin's pixel correlation with the rasterizer %.3f, want within 0.05 of the unmirrored model's %.3f", corr, plainCorr)
	}
}

// TestRenderCameraMirroredNormalMapKeepsRelief mirrors TestRenderCameraNormalMapMatchesRasterizer's plane along X (scaleX -4), single- and double-sided, and checks that the path-traced relief still follows the rasterizer's, ridge for ridge.
func TestRenderCameraMirroredNormalMapKeepsRelief(t *testing.T) {
	const n, ridges = 64, 4
	for _, doubleSided := range []bool{false, true} {
		t.Run(fmt.Sprintf("doubleSided=%v", doubleSided), func(t *testing.T) {
			mfs := fstest.MapFS{
				"materials/plane.material.yaml": {Data: fmt.Appendf(nil, "type: material\nversion: 1\nbaseColor: '#c0c0c0'\nroughness: 0.8\ndoubleSided: %v\nnormalMap:\n  texture: textures/ridges.png\n", doubleSided)},
				"textures/ridges.png":           {Data: encodePNG(t, ridgesNormalMap(n, ridges))},
			}
			const w, h = 128, 128
			scene := strings.Replace(fmt.Sprintf(texturedPlaneSceneYAML, "", -0.349, 1.5708), "scaleX: 4", "scaleX: -4", 1)
			traced, raster := renderBoth(t, scene, mfs, w, h)
			tp, rp := columnProfile(traced, w, h), columnProfile(raster, w, h)
			tm, ts := meanStd(tp)
			rm, rs := meanStd(rp)
			corr := correlation(tp, rp)
			t.Logf("mirrored plane: mean luminance pathtrace %.4f, raster %.4f; relief (std/mean) pathtrace %.3f, raster %.3f; profile correlation %.4f", tm, rm, ts/tm, rs/rm, corr)
			if !(rs/rm > 0.2) {
				t.Fatalf("raster relief %.3f: the normal map does not show", rs/rm)
			}
			if d := tm/rm - 1; !(d <= 0.05 && d >= -0.05) {
				t.Errorf("mean luminance: pathtrace %.4f, raster %.4f, want within 5%%", tm, rm)
			}
			if !(corr >= 0.98) {
				t.Errorf("luminance profile correlation %.4f, want at least 0.98: the relief does not follow the rasterizer's", corr)
			}
		})
	}
}
