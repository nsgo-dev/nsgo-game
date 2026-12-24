package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// skySpotDir is the source direction of the bright spot in skySpotHDR: left of and slightly above the camera's forward axis, so at yaw 0 it shows in the background and at yaw 90 degrees it turns behind the camera, where only the chrome sphere reflects it.
var skySpotDir = math3d.Vec3{X: -0.5, Y: 0.15, Z: -1}.Norm()

// skySpotHDR encodes a dim equirectangular panorama with one bright disc around skySpotDir, laid out as render3d.CubemapFromHDREquirectangular reads it.
func skySpotHDR(t *testing.T) []byte {
	t.Helper()
	img, err := render3d.NewHDRImage(128, 64)
	if err != nil {
		t.Fatal(err)
	}
	cosRadius := math.Cos(5 * math.Pi / 180)
	for y := range img.Height {
		theta := (float64(y) + 0.5) / float64(img.Height) * math.Pi
		for x := range img.Width {
			phi := ((float64(x)+0.5)/float64(img.Width) - 0.5) * 2 * math.Pi
			d := math3d.Vec3{X: float32(math.Sin(theta) * math.Cos(phi)), Y: float32(math.Cos(theta)), Z: float32(math.Sin(theta) * math.Sin(phi))}
			col := [3]float32{0.04, 0.05, 0.07}
			if float64(d.Dot(skySpotDir)) > cosRadius {
				col = [3]float32{40, 36, 30}
			}
			img.Set(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := render3d.EncodeHDR(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func skyRotationFS(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"env/spot.hdr":                   {Data: skySpotHDR(t)},
		"materials/chrome.material.yaml": {Data: []byte("version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 1\nroughness: 0.1\n")},
	}
}

func skyRotationDoc(sky sceneformat.SkyDoc) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Sky rotation",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sky,
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Tonemapping:      sceneformat.TonemapACES,
			Exposure:         sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "ball", Mesh: sceneformat.MeshSphere, PosZ: -3, Material: "materials/chrome.material.yaml"},
			},
		}},
	}
}

func buildSkyEnvironment(t *testing.T, sky sceneformat.SkyDoc) scenemodel.Environment {
	t.Helper()
	built, err := scenemodel.Build(skyRotationDoc(sky), scene3d.NewScene().Root(), scenemodel.NewAssets(skyRotationFS(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	env := built.Environment
	if env.SkyCubemap == nil || env.IBLPrefilter == nil {
		t.Fatalf("sky %q built no cubemap or prefilter", sky.Kind)
	}
	return env
}

// peakDirection returns the direction of the brightest texel on the base level of cm.
func peakDirection(cm *render3d.HDRCubemap) math3d.Vec3 {
	best := float32(-1)
	var dir math3d.Vec3
	for face := range 6 {
		for py := range cm.Size {
			for px := range cm.Size {
				c := cm.Faces[face][py*cm.Size+px]
				if lum := c[0] + c[1] + c[2]; lum > best {
					best = lum
					u := (float32(px) + 0.5) / float32(cm.Size)
					v := (float32(py) + 0.5) / float32(cm.Size)
					dir = render3d.CubeFaceDirection(gpu.CubeFace(face), u, v).Norm()
				}
			}
		}
	}
	return dir
}

// assertIrradianceRotated checks that the rotated irradiance at n equals the unrotated irradiance at rotation^-1 * n, within tol of the largest channel seen.
func assertIrradianceRotated(t *testing.T, plain, rotated render3d.IrradianceSH, rotation math3d.Mat4, tol float32) {
	t.Helper()
	normals := []math3d.Vec3{
		{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1},
		math3d.Vec3{X: 0.6, Y: 0.3, Z: -0.74}.Norm(),
		math3d.Vec3{X: -0.2, Y: -0.7, Z: 0.68}.Norm(),
	}
	var scale float32
	for _, n := range normals {
		for _, v := range plain.Evaluate(n) {
			scale = max(scale, v)
		}
	}
	inverse := rotation.Transpose()
	for _, n := range normals {
		got := rotated.Evaluate(n)
		want := plain.Evaluate(inverse.TransformDir(n))
		for ch := range 3 {
			if d := got[ch] - want[ch]; !(d <= tol*scale) || !(d >= -tol*scale) {
				t.Fatalf("irradiance at %v channel %d = %v, want %v (the unrotated SH rotated by the sky rotation)", n, ch, got[ch], want[ch])
			}
		}
	}
}

func TestBuildEnvironmentRotatesHDRSkyAndIBL(t *testing.T) {
	// radianceSize 0 derives a 32-texel skybox that the IBL reuses; 64 makes the IBL rebake its own 32-texel cube, which must turn with the skybox.
	for _, radianceSize := range []uint32{0, 64} {
		plain := buildSkyEnvironment(t, sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/spot.hdr", RadianceSize: radianceSize})
		const cosTol = 0.97 // about 14 degrees: a few texels of the 16-texel prefilter base level
		if d := peakDirection(plain.SkyCubemap).Dot(skySpotDir); !(d >= cosTol) {
			t.Fatalf("radianceSize %d: unrotated sky peak is %v from the spot (dot %v)", radianceSize, peakDirection(plain.SkyCubemap), d)
		}
		for _, angles := range [][3]float32{{0, math.Pi / 2, 0}, {math.Pi / 2, 0, 0}, {0, 0, math.Pi / 2}, {0.4, 1.1, -0.3}} {
			rotation, ok := scenemodel.SkyRotationMatrix(angles)
			if !ok {
				t.Fatalf("SkyRotationMatrix(%v) reported no rotation", angles)
			}
			want := rotation.TransformDir(skySpotDir)
			env := buildSkyEnvironment(t, sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/spot.hdr", Rotation: angles, RadianceSize: radianceSize})
			if got := peakDirection(env.SkyCubemap); !(got.Dot(want) >= cosTol) {
				t.Errorf("radianceSize %d rotation %v: skybox peak %v, want %v", radianceSize, angles, got, want)
			}
			if got := peakDirection(env.IBLPrefilter); !(got.Dot(want) >= cosTol) {
				t.Errorf("radianceSize %d rotation %v: prefilter peak %v, want %v with the skybox", radianceSize, angles, got, want)
			}
			assertIrradianceRotated(t, plain.IBLIrradiance, env.IBLIrradiance, rotation, 0.05)
		}
	}
}

func TestBuildEnvironmentRotatesGradientSkyAndIBL(t *testing.T) {
	sky := sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#ff2010", Horizon: "#404040", Ground: "#1030ff"}
	plain := buildSkyEnvironment(t, sky)
	zenith := plain.SkyCubemap.Sample(math3d.Vec3{Y: 1})
	ground := plain.SkyCubemap.Sample(math3d.Vec3{Y: -1})
	if !(zenith[0] > zenith[2]) || !(ground[2] > ground[0]) {
		t.Fatalf("unrotated gradient zenith %v ground %v, want a red zenith and a blue ground", zenith, ground)
	}
	for _, angles := range [][3]float32{{math.Pi / 2, 0, 0}, {0, 0, math.Pi / 2}, {math.Pi, 0, 0}, {0.4, 1.1, -0.3}} {
		rotation, _ := scenemodel.SkyRotationMatrix(angles)
		sky.Rotation = angles
		env := buildSkyEnvironment(t, sky)
		up := rotation.TransformDir(math3d.Vec3{Y: 1})
		for _, c := range []struct {
			dir  math3d.Vec3
			want [3]float32
		}{{up, zenith}, {up.Scale(-1), ground}} {
			got := env.SkyCubemap.Sample(c.dir)
			for ch := range 3 {
				if !math3d.ApproxEqual(got[ch], c.want[ch], 0.02) {
					t.Fatalf("rotation %v: sky at %v = %v, want %v", angles, c.dir, got, c.want)
				}
			}
		}
		assertIrradianceRotated(t, plain.IBLIrradiance, env.IBLIrradiance, rotation, 0.03)
	}
	// A yaw leaves a gradient sky unchanged: it depends only on the height of a direction.
	sky.Rotation = [3]float32{0, 1.3, 0}
	yawed := buildSkyEnvironment(t, sky)
	assertIrradianceRotated(t, plain.IBLIrradiance, yawed.IBLIrradiance, math3d.Mat4Identity(), 0.03)
}

func TestSkyRotationMatrixZeroIsUnrotated(t *testing.T) {
	m, ok := scenemodel.SkyRotationMatrix([3]float32{})
	if ok || m != math3d.Mat4Identity() {
		t.Fatalf("SkyRotationMatrix(zero) = %v, %v; want the identity and false", m, ok)
	}
	// The order is Rz * Ry * Rx about fixed axes, like an object's rotX, rotY and rotZ.
	m, _ = scenemodel.SkyRotationMatrix([3]float32{0.3, -0.7, 1.1})
	want := math3d.RotateZ(1.1).Mul(math3d.RotateY(-0.7)).Mul(math3d.RotateX(0.3))
	if !m.ApproxEqual(want, 1e-6) {
		t.Fatalf("SkyRotationMatrix = %v, want Rz * Ry * Rx = %v", m, want)
	}
}

// renderSkyRotation draws the chrome sphere under the spot sky turned by yaw through scenemodel.Renderer in an nsgotest GPU view.
func renderSkyRotation(t *testing.T, yaw float32, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	const w, h = 160, 100
	doc := skyRotationDoc(sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/spot.hdr", Rotation: [3]float32{0, yaw, 0}})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(skyRotationFS(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	var r *scenemodel.Renderer
	opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "sky-view",
			Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{Label: "sky-rotation", DepthFormat: gpu.FormatDepth24Plus})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				fw, fh := frame.Size()
				r.SetViewport(float32(fw), float32(fh))
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					Label:            "sky-rotation",
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0))}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				r.DrawSky(pass)
				r.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:sky-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

// TestSkyRotationGoldenFullAndNoGPUCompute renders an HDR sky with one bright spot around a chrome sphere at yaw 0 and yaw 90 degrees and compares both with testdata/golden/sky_rotation_yaw*.png under the full and NoGPUCompute profiles. At yaw 0 the spot shows in the background left of the sphere; at yaw 90 it has turned behind the camera and shows only as the sphere's reflection. UPDATE_GOLDEN=1 rewrites the references.
func TestSkyRotationGoldenFullAndNoGPUCompute(t *testing.T) {
	shots := map[string]*image.RGBA{}
	for _, c := range []struct {
		name string
		yaw  float32
	}{{"sky_rotation_yaw0", 0}, {"sky_rotation_yaw90", math.Pi / 2}} {
		full := renderSkyRotation(t, c.yaw)
		noCompute := renderSkyRotation(t, c.yaw, nsgotest.NoGPUCompute())
		if d, x, y := maxChannelDiff(full, noCompute); d > 2 {
			t.Errorf("%s: full and NoGPUCompute profiles differ by %d at (%d, %d)", c.name, d, x, y)
		}
		assertReference(t, gametest.GoldenPath("", c.name), full)
		shots[c.name] = full
	}
	// The spot leaves the background and the sphere's reflection changes, so the two frames must differ visibly.
	if d, _, _ := maxChannelDiff(shots["sky_rotation_yaw0"], shots["sky_rotation_yaw90"]); d < 64 {
		t.Fatalf("yaw 0 and yaw 90 frames differ by at most %d per channel, want the turned sky to show", d)
	}
}
