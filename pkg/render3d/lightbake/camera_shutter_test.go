package lightbake_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// shutterVersusFrames renders built with a shutter open from 0 to 1 and as the average of frames still renders spread evenly over it, and returns both with one still render at the middle.
func shutterVersusFrames(t *testing.T, built *scenemodel.Built, opts lightbake.CameraRenderOptions, steps, frames int, pose func(time float64) *scene3d.Camera) (blur, average, middle *lightbake.CameraImage) {
	t.Helper()
	render := func(cam *scene3d.Camera, o lightbake.CameraRenderOptions) *lightbake.CameraImage {
		img, err := lightbake.RenderCamera(built, cam, o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	o := opts
	o.Samples = opts.Samples / frames
	average = &lightbake.CameraImage{Width: opts.Width, Height: opts.Height, Pix: make([]math3d.Vec3, opts.Width*opts.Height)}
	for k := range frames {
		o.Seed = uint64(k + 100)
		for i, c := range render(pose((float64(k)+0.5)/float64(frames)), o).Pix {
			average.Pix[i] = average.Pix[i].Add(c.Scale(1 / float32(frames)))
		}
	}
	middle = render(pose(0.5), opts)
	opts.Shutter = &lightbake.CameraShutter{Close: 1, Steps: steps, Pose: func(time float64) (*scene3d.Camera, error) { return pose(time), nil }}
	return render(pose(0), opts), average, middle
}

// rmsBetween returns the root mean square of the difference between two images over the pixels in picks, or all of them.
func rmsBetween(a, b *lightbake.CameraImage, in func(x, y int) bool) float64 {
	var sum float64
	n := 0
	for i := range a.Pix {
		if in == nil || in(i%a.Width, i/a.Width) {
			sum += float64(a.Pix[i].Sub(b.Pix[i]).LenSq())
			n++
		}
	}
	return math.Sqrt(sum / float64(max(n, 1)))
}

// assertBlurred checks that blur is the average of still frames, and that this could fail, since the still middle frame is far from it.
func assertBlurred(t *testing.T, what string, blur, average, middle *lightbake.CameraImage, limit float64, in func(x, y int) bool) {
	t.Helper()
	got, still := rmsBetween(blur, average, in), rmsBetween(middle, average, in)
	t.Logf("%s: the blur is %.4f rms from the average of still frames, the middle frame %.4f", what, got, still)
	if !(got <= limit) {
		t.Errorf("%s: the blur is %.4f rms from the average of still frames, want at most %v", what, got, limit)
	}
	if !(still >= 3*got) {
		t.Errorf("%s: the still middle frame is as close as %.4f rms, so the test proves nothing", what, still)
	}
}

const spinSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 12, scaleZ: 12, material: materials/white.material.yaml}
      - {id: blade, mesh: box, "y": 1, scaleX: 2, scaleY: 0.2, scaleZ: 0.3, material: materials/white.material.yaml}
      - {id: sun, rotX: -0.55, light: {kind: directional, intensity: 2}}
`

func drawableNamed(t *testing.T, built *scenemodel.Built, object string) *scenemodel.Drawable {
	t.Helper()
	i := slices.IndexFunc(built.Drawables, func(d *scenemodel.Drawable) bool { return d.Object == object })
	if i < 0 {
		t.Fatalf("no drawable of object %q", object)
	}
	return built.Drawables[i]
}

// TestShutterBlursRotationAndItsShadow turns a blade a third of a turn about the vertical while the shutter is open and checks the blur of the blade and of its shadow on the floor against still frames.
func TestShutterBlursRotationAndItsShadow(t *testing.T) {
	built := buildTestScene(t, spinSceneYAML, whiteMatteFS)
	blade := drawableNamed(t, built, "blade").Node
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6, Z: 1}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Z: -0.6}, math3d.Vec3Up())
	const size = 64
	blur, average, middle := shutterVersusFrames(t, built, lightbake.CameraRenderOptions{Width: size, Height: size, Samples: 256, DirectOnly: true, Seed: 1}, 5, 32, func(f float64) *scene3d.Camera {
		blade.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(f)*2))
		return cam
	})
	assertBlurred(t, "blade and shadow", blur, average, middle, 0.015, nil)
	// Everything the blade never covers and the sun always would light is floor under its shadow.
	hits := make([]bool, size*size)
	for k := range 41 {
		blade.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(k)/20))
		for _, c := range []math3d.Vec3{{X: -0.5, Y: -0.5}, {X: 0.5, Y: 0.5}} {
			for a := range 21 {
				for b := range 11 {
					p := blade.WorldMatrix().TransformPoint(math3d.Vec3{X: float32(a)/20 - 0.5, Y: c.Y, Z: float32(b)/10 - 0.5})
					if s, _, ok := cam.WorldToScreen(p, size, size); ok {
						for dy := -2; dy <= 2; dy++ {
							for dx := -2; dx <= 2; dx++ {
								if x, y := int(s.X)+dx, int(s.Y)+dy; x >= 0 && y >= 0 && x < size && y < size {
									hits[y*size+x] = true
								}
							}
						}
					}
				}
			}
		}
	}
	shadow := func(x, y int) bool { return !hits[y*size+x] && average.At(x, y).X < 0.9*average.At(0, 0).X }
	n := 0
	for y := range size {
		for x := range size {
			if shadow(x, y) {
				n++
			}
		}
	}
	if n < 40 {
		t.Fatalf("only %d pixels show shadow alone", n)
	}
	assertBlurred(t, "shadow alone", blur, average, middle, 0.02, shadow)
}

// TestShutterBlursSkinnedMesh plays RiggedSimple's clip while the shutter is open and checks the blur of the bending mesh and its shadow against still frames.
func TestShutterBlursSkinnedMesh(t *testing.T) {
	dir := filepath.Join("..", "..", "gltf", "testdata", "khronos", "RiggedSimple", "glTF")
	assets := scenemodel.NewAssets(os.DirFS(dir))
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: man, "y": 0.9, scaleX: 0.2, scaleY: 0.2, scaleZ: 0.2, model: RiggedSimple.gltf}
      - {id: wall, mesh: box, "y": 0.9, posZ: -1, scaleX: 8, scaleY: 8, scaleZ: 0.1}
      - {id: sun, rotX: -0.3, rotY: 0.5, light: {kind: directional, intensity: 3}}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), assets)
	if err != nil {
		t.Fatal(err)
	}
	model, err := assets.Model("RiggedSimple.gltf")
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(model)
	if err != nil {
		t.Fatal(err)
	}
	skin := drawableNamed(t, built, "man").Skin
	if skin == nil {
		t.Fatal("RiggedSimple built no skinned drawable")
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.9, Z: 3.2}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 0.9}, math3d.Vec3Up())
	blur, average, middle := shutterVersusFrames(t, built, lightbake.CameraRenderOptions{Width: 64, Height: 64, Samples: 256, DirectOnly: true, Seed: 1}, 9, 32, func(f float64) *scene3d.Camera {
		player.Seek(time.Duration((0.2 + 0.6*f) * float64(time.Second)))
		skin.ApplyPose(player.Pose())
		return cam
	})
	assertBlurred(t, "skinned mesh", blur, average, middle, 0.016, nil)
}

// TestShutterBlursDecalsLabelsAndCamera moves a decal over a plane, and a camera a billboarded label turns toward.
func TestShutterBlursDecalsLabelsAndCamera(t *testing.T) {
	red := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range 16 {
		red.SetNRGBA(i%4, i/4, color.NRGBA{R: 255, A: 255})
	}
	mfs := fstest.MapFS{"fx/red.png": {Data: encodePNG(t, red)}, "fx/sheet.png": {Data: encodePNG(t, spriteSheet())}}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	built := buildTestScene(t, `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 12, scaleZ: 12, material: materials/white.material.yaml}
      - {id: mark, "y": 0.5, rotX: -1.5708, decal: {texture: fx/red.png, size: [1, 1, 2]}}
      - {id: sprite, x: 1.5, "y": 1, sprite3d: {texture: fx/sheet.png, frames: [2, 1], pixelSize: 0.05}}
      - {id: sign, x: -1.2, "y": 1, label3d: {text: "EXIT", size: 0.8, billboard: true}}
      - {id: sun, rotX: -0.9, light: {kind: directional, intensity: 2}}
`, mfs)
	mark := built.Decals[0].Node
	pose := func(f float64) *scene3d.Camera {
		mark.SetPosition(math3d.Vec3{X: float32(2*f - 1), Y: 0.5, Z: 1})
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: float32(f), Y: 3, Z: 5}, math3d.DegToRad(50), 4.0/3.0, 0.1, 50)
		cam.LookAt(math3d.Vec3{Y: 0.5}, math3d.Vec3Up())
		return cam
	}
	opts := lightbake.CameraRenderOptions{Width: 64, Height: 48, Samples: 256, DirectOnly: true, Seed: 1}
	blur, average, middle := shutterVersusFrames(t, built, opts, 9, 32, pose)
	assertBlurred(t, "decal, label, sprite and camera", blur, average, middle, 0.016, nil)
}

// TestShutterPoses checks when Pose is called, what a nil camera means, that zero Steps are DefaultShutterSteps, that an error from Pose stops the render, and that bad options do before the scene is touched.
func TestShutterPoses(t *testing.T) {
	built := buildTestScene(t, spinSceneYAML, whiteMatteFS)
	blade := drawableNamed(t, built, "blade").Node
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5, Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	var times []float64
	render := func(steps int, camera *scene3d.Camera) *lightbake.CameraImage {
		times = nil
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 24, Height: 24, Samples: 4, Seed: 1, Shutter: &lightbake.CameraShutter{Open: -0.5, Close: 0.5, Steps: steps, Pose: func(time float64) (*scene3d.Camera, error) {
			times = append(times, time)
			blade.SetPosition(math3d.Vec3{X: float32(time), Y: 1})
			return camera, nil
		}}})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	explicit := render(lightbake.DefaultShutterSteps, cam)
	if want := []float64{-0.5, 0, 0.5}; !slices.Equal(times, want) {
		t.Errorf("Pose was called at %v, want %v", times, want)
	}
	if !slices.Equal(render(0, nil).Pix, explicit.Pix) {
		t.Error("zero Steps and a nil camera render differently from the defaults they stand for")
	}
	if len(times) != lightbake.DefaultShutterSteps {
		t.Errorf("zero Steps took %d poses", len(times))
	}
	if !slices.Equal(render(3, nil).Pix, explicit.Pix) {
		t.Error("a second render with the same seed differs")
	}

	boom := errors.New("boom")
	opts := lightbake.CameraRenderOptions{Width: 4, Height: 4, Samples: 1, Shutter: &lightbake.CameraShutter{Close: 1, Pose: func(float64) (*scene3d.Camera, error) { return nil, boom }}}
	if _, err := lightbake.RenderCamera(built, cam, opts); !errors.Is(err, boom) {
		t.Errorf("an error from Pose came back as %v", err)
	}
	called := false
	opts.Shutter = &lightbake.CameraShutter{Close: 1, Steps: 1, Pose: func(float64) (*scene3d.Camera, error) { called = true; return nil, nil }}
	if _, err := lightbake.RenderCamera(built, cam, opts); err == nil || called {
		t.Errorf("one step: error %v, Pose called %v", err, called)
	}
	// Changing the kind of projection partway has nothing in between.
	opts.Shutter = &lightbake.CameraShutter{Close: 1, Pose: func(f float64) (*scene3d.Camera, error) {
		if f == 1 {
			return scene3d.NewOrthographicCamera(cam.Pos, 2, 1, 0.1, 50), nil
		}
		return cam, nil
	}}
	if _, err := lightbake.RenderCamera(built, cam, opts); err == nil {
		t.Error("a camera that turns orthographic is accepted")
	}
}

// TestShutterBlursMeshEditedInPlace has Pose write to a drawable's own vertices and a terrain's heights, as simulated cloths and terrain edits do, so each pose must be kept from the next one's writes.
func TestShutterBlursMeshEditedInPlace(t *testing.T) {
	built := buildTestScene(t, spinSceneYAML, whiteMatteFS)
	mesh := &drawableNamed(t, built, "blade").Parts[0].Mesh
	rest := slices.Clone(mesh.Positions)
	mesh.Positions = slices.Clone(rest)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6, Z: 1}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Z: -0.6}, math3d.Vec3Up())
	opts := lightbake.CameraRenderOptions{Width: 48, Height: 48, Samples: 256, DirectOnly: true, Seed: 1}
	blur, average, middle := shutterVersusFrames(t, built, opts, 3, 32, func(f float64) *scene3d.Camera {
		for i, p := range rest {
			mesh.Positions[i] = math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z + 6*float32(f)}
		}
		return cam
	})
	assertBlurred(t, "mesh", blur, average, middle, 0.02, nil)

	built = buildTestScene(t, fmt.Sprintf(terrainSceneYAML, ""), terrainFS(t, ""))
	heights := built.TerrainList[0].Heightmap.Heights
	ground := slices.Clone(heights)
	cam = terrainCamera()
	blur, average, middle = shutterVersusFrames(t, built, opts, 3, 32, func(f float64) *scene3d.Camera {
		for i, h := range ground {
			heights[i] = h + 0.3*float32(f)
		}
		return cam
	})
	assertBlurred(t, "terrain", blur, average, middle, 0.02, nil)
}

// TestShutterTurnsLightsWithTheirNodes sweeps a slanted sun about the vertical between two poses. It keeps its height above the horizon on the way, as a mesh on its node would, where the shortest way between its two directions passes much higher.
func TestShutterTurnsLightsWithTheirNodes(t *testing.T) {
	built := buildTestScene(t, spinSceneYAML, whiteMatteFS)
	sun := built.Lights[0].Node
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6, Z: 1}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Z: -0.6}, math3d.Vec3Up())
	opts := lightbake.CameraRenderOptions{Width: 48, Height: 48, Samples: 256, DirectOnly: true, Seed: 1}
	blur, average, middle := shutterVersusFrames(t, built, opts, 2, 32, func(f float64) *scene3d.Camera {
		sun.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(f)*2-1).Mul(math3d.QuatFromAxisAngle(math3d.Vec3Right(), -0.55)))
		return cam
	})
	assertBlurred(t, "sun", blur, average, middle, 0.02, nil)
}

// TestShutterVolumes keeps a fog volume still beside a ball that moves, and checks that fog which moves itself is an error only when it is traced.
func TestShutterVolumes(t *testing.T) {
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - id: ball
        mesh: sphere
      - id: fog
        scaleX: 3
        fogVolume:
          shape: box
          density: 0.5
`, nil)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(50), 1, 0.1, 50)
	render := func(object string, volumes *lightbake.VolumeOptions) error {
		node := built.Objects[object]
		if node == nil {
			t.Fatalf("no node for %q", object)
		}
		_, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 8, Height: 8, Samples: 1, Volumes: volumes, Shutter: &lightbake.CameraShutter{Close: 1, Pose: func(time float64) (*scene3d.Camera, error) {
			node.SetPosition(math3d.Vec3{X: float32(time)})
			return nil, nil
		}}})
		return err
	}
	if err := render("ball", &lightbake.VolumeOptions{}); err != nil {
		t.Error(err)
	}
	if err := render("fog", nil); err != nil {
		t.Error(err)
	}
	if err := render("fog", &lightbake.VolumeOptions{}); err == nil || !strings.Contains(err.Error(), "fog volume or smoke domain changes") {
		t.Errorf("error %v, want one about the moving fog", err)
	}
}
