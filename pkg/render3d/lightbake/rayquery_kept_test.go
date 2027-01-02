package lightbake

import (
	"image/color"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestKeptCameraOnDevice renders a scene again and again on each ray-query device, changing something in between, and holds every picture to the one of a render that knows nothing of those before. It also checks what each change brings to the device again.
func TestKeptCameraOnDevice(t *testing.T) {
	base := cameraParityScene(t, Material{BaseColor: math3d.Vec3One(), BaseColorTexture: uvTestMap(), Roughness: 0.4, AlphaMode: render3d.AlphaMask, Alpha: 1, AlphaCutoff: 0.2})
	cubemap, err := render3d.NewHDRCubemap(4)
	if err != nil {
		t.Fatal(err)
	}
	for f := range cubemap.Faces {
		for i := range cubemap.Faces[f] {
			cubemap.Faces[f][i] = [3]float32{float32(f) * 0.3, float32(i) * 0.1, 0.5}
		}
	}
	cookie := patternImage(4, func(x, y int) color.NRGBA { return color.NRGBA{R: 255, G: uint8(40 * x), B: uint8(40 * y), A: 255} })
	spot := func(intensity float32) StaticLight {
		return StaticLight{Kind: LightSpot, Position: math3d.Vec3{Y: 3}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: intensity, OuterConeAngle: 0.7, Projector: cookie}
	}
	type change struct {
		name string
		edit func(*Scene)
		opts func(*CameraRenderOptions)
		// rebuilt says that the geometry goes to the device again, and compiled that the picture needs another shader.
		rebuilt, compiled bool
	}
	changes := []change{
		{name: "nothing", edit: func(*Scene) {}},
		{name: "a lamp", edit: func(s *Scene) { s.Lights[1].Intensity = 9 }},
		{name: "no lights", edit: func(s *Scene) { s.Lights = nil }, compiled: true},
		{name: "the lights again", edit: func(*Scene) {}},
		{name: "a cookie", edit: func(s *Scene) { s.Lights[1] = spot(20) }, rebuilt: true},
		{name: "a cookie on a dimmer lamp", edit: func(s *Scene) { s.Lights[1] = spot(5) }},
		{name: "a cubemap", edit: func(s *Scene) { s.Sky = Sky{Enabled: true, Cubemap: cubemap} }},
		{name: "a portal", edit: func(s *Scene) {
			s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{Z: 2, Y: 1}, Direction: math3d.Vec3{Z: -1}, Width: 2, Height: 2})
		}, compiled: true},
		{name: "another portal", edit: func(s *Scene) {
			s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{X: 2, Y: 1}, Direction: math3d.Vec3{X: -1}, Width: 1, Height: 2})
		}},
		{name: "no sky", edit: func(s *Scene) { s.Sky = Sky{} }, compiled: true},
		{name: "a moved ball", edit: func(s *Scene) { s.Meshes[2].World = s.Meshes[2].World.Mul(math3d.Translate(math3d.Vec3{X: 0.4})) }, rebuilt: true},
		{name: "another image size", edit: func(*Scene) {}, opts: func(o *CameraRenderOptions) { o.Width, o.Samples = 11, 3 }, rebuilt: true},
		{name: "a denoiser's guides", edit: func(*Scene) {}, opts: func(o *CameraRenderOptions) { o.Passes = PassDenoise }, compiled: true},
	}
	for name, use := range parityDevices(t) {
		for _, mode := range []rqSceneMode{rqSceneCameraFull, rqSceneCameraWavefront} {
			kept := &keptCamera{}
			opts := CameraRenderOptions{Width: 9, Height: 7, Samples: 2, Bounces: 3, Seed: 5, EnvironmentSampling: true}
			if mode == rqSceneCameraWavefront {
				opts.Passes = PassNormal
			}
			use(&opts)
			var last *rqScene
			var triangles, lights *gpu.Buffer
			pipelines := 0
			for i, c := range changes {
				scene := *base
				scene.Meshes, scene.Lights = slices.Clone(base.Meshes), slices.Clone(base.Lights)
				c.edit(&scene)
				o := opts
				if c.opts != nil {
					c.opts(&o)
				}
				want, err := renderSceneCamera(&scene, cameraParityCamera(), o)
				if err != nil {
					t.Fatal(err)
				}
				got, err := renderKeptCamera(&scene, cameraParityCamera(), o, kept)
				if err != nil {
					t.Fatal(err)
				}
				if got.FallbackReason != want.FallbackReason || (got.FallbackReason == "") != (o.Passes&PassNormal == 0) {
					t.Fatalf("%s, %s: fallback %q, want %q", name, c.name, got.FallbackReason, want.FallbackReason)
				}
				if !slices.Equal(got.Pix, want.Pix) {
					t.Errorf("%s, mode %d, %s: the kept scene renders other pixels", name, mode, c.name)
				}
				if o.Passes&PassNormal == 0 != (mode == rqSceneCameraFull) {
					continue
				}
				sc := kept.device.scenes[mode]
				if sc == nil {
					t.Fatalf("%s, mode %d, %s: no scene is kept", name, mode, c.name)
				}
				if i > 0 && mode == rqSceneCameraFull {
					if rebuilt := sc != last; rebuilt != c.rebuilt {
						t.Errorf("%s, %s: the geometry was uploaded again: %v, want %v", name, c.name, rebuilt, c.rebuilt)
					}
					if compiled := len(kept.device.pipelines) > pipelines; compiled != c.compiled {
						t.Errorf("%s, %s: another shader was compiled: %v, want %v", name, c.name, compiled, c.compiled)
					}
				}
				if sc.triBuf != triangles && triangles.Valid() || sc.lightBuf != lights && lights.Valid() {
					t.Errorf("%s, mode %d, %s: what was replaced stays on the device", name, mode, c.name)
				}
				last, pipelines, triangles, lights = sc, len(kept.device.pipelines), sc.triBuf, sc.lightBuf
			}
			if last.lightBuf == nil || !last.triBuf.Valid() {
				t.Fatalf("%s: nothing is on the device, so what follows proves nothing", name)
			}
			buffers := append([]*gpu.Buffer{last.triBuf, last.lightBuf, last.emissiveBuf, last.texBuf, last.skyCubeBuf, last.matAuxBuf}, last.vertBufs...)
			tlas, blases := last.tlas, last.blases
			kept.device.close()
			for i, b := range buffers {
				if b.Valid() {
					t.Errorf("%s: buffer %d outlives the kept scene", name, i)
				}
			}
			if tlas.Valid() || slices.ContainsFunc(blases, (*gpu.BLAS).Valid) {
				t.Errorf("%s: an acceleration structure outlives the kept scene", name)
			}
		}
	}
}

// TestPreparedCameraOnDevice checks that Prepare leaves the shaders of later renders on the device, one for each kind of picture, that those renders then compile nothing and are the same as without it, and that it does nothing for a render the device does not trace alone.
func TestPreparedCameraOnDevice(t *testing.T) {
	lit := texturedRow(t, 2, 6, 8)
	bare := *lit
	bare.Lights = nil
	bare.Environment.IBLIntensity = 0
	cam := camerasAround(1)[0]
	for name, use := range parityDevices(t) {
		t.Run(name, func(t *testing.T) {
			scene, err := PrepareCameraScene(lit)
			if err != nil {
				t.Fatal(err)
			}
			defer scene.Close()
			opts := CameraRenderOptions{Width: 6, Height: 4, Samples: 2, Bounces: 2, Seed: 3, EnvironmentSampling: true, HardwareWholePaths: true}
			use(&opts)
			prepare := func(built *scenemodel.Built, o CameraRenderOptions, want int) {
				t.Helper()
				if err := scene.Update(built); err != nil {
					t.Fatal(err)
				}
				if err := scene.Prepare(cam, o); err != nil {
					t.Fatal(err)
				}
				if n := len(scene.kept.device.pipelines); n != want {
					t.Errorf("the device has %d shaders, want %d", n, want)
				}
			}
			onHost := opts
			onHost.Caustics = &CausticsOptions{}
			prepare(lit, onHost, 0)
			onHost = opts
			onHost.Passes = PassNormal
			prepare(lit, onHost, 0)
			prepare(&bare, opts, 1)
			prepare(&bare, opts, 1)
			prepare(lit, opts, 2)
			for _, built := range []*scenemodel.Built{lit, &bare} {
				if err := scene.Update(built); err != nil {
					t.Fatal(err)
				}
				got, err := scene.Render(cam, opts)
				if err != nil {
					t.Fatal(err)
				}
				want, err := RenderCamera(built, cam, opts)
				if err != nil {
					t.Fatal(err)
				}
				if got.FallbackReason != "" {
					t.Fatalf("falls back: %s", got.FallbackReason)
				}
				if !slices.Equal(got.Pix, want.Pix) {
					t.Error("the prepared scene renders other pixels")
				}
			}
			if n := len(scene.kept.device.pipelines); n != 2 {
				t.Errorf("the renders left %d shaders, want the 2 prepared", n)
			}
		})
	}
}

// TestAnyMaterialOnDevice checks that with AnyMaterial plain, textured, coated and glass balls are traced with one shader, and that it renders what the shaders made for each do but for rounding.
func TestAnyMaterialOnDevice(t *testing.T) {
	textured := texturedRow(t, 2, 6, 8)
	with := func(edit func(*scenemodel.Material)) *scenemodel.Built {
		b := *textured
		b.Drawables = slices.Clone(b.Drawables)
		for i, d := range b.Drawables {
			c := *d
			c.Parts = slices.Clone(c.Parts)
			for j := range c.Parts {
				edit(&c.Parts[j].Material)
			}
			b.Drawables[i] = &c
		}
		return &b
	}
	scenes := map[string]*scenemodel.Built{
		"textured": textured,
		"plain":    with(func(m *scenemodel.Material) { m.BaseColorTexture, m.MetallicRoughnessTexture = nil, nil }),
		"coated":   with(func(m *scenemodel.Material) { m.Clearcoat = 1 }),
		"glass":    with(func(m *scenemodel.Material) { m.Transmission = 1 }),
	}
	cam := camerasAround(1)[0]
	for name, use := range parityDevices(t) {
		t.Run(name, func(t *testing.T) {
			scene, err := PrepareCameraScene(textured)
			if err != nil {
				t.Fatal(err)
			}
			defer scene.Close()
			opts := CameraRenderOptions{Width: 12, Height: 8, Samples: 4, Bounces: 3, Seed: 3, EnvironmentSampling: true, HardwareWholePaths: true}
			use(&opts)
			for look, built := range scenes {
				want, err := RenderCamera(built, cam, opts)
				if err != nil {
					t.Fatal(err)
				}
				if err := scene.Update(built); err != nil {
					t.Fatal(err)
				}
				shared := opts
				shared.AnyMaterial = true
				got, err := scene.Render(cam, shared)
				if err != nil {
					t.Fatal(err)
				}
				if got.FallbackReason != "" {
					t.Fatalf("%s: falls back: %s", look, got.FallbackReason)
				}
				for i, c := range got.Pix {
					if d := c.Sub(want.Pix[i]).Len(); !(d <= 1e-3*(1+want.Pix[i].Len())) {
						t.Errorf("%s: pixel %d is %v, and %v with the shader of its own", look, i, c, want.Pix[i])
						break
					}
				}
			}
			if n := len(scene.kept.device.pipelines); n != 1 {
				t.Errorf("the device has %d shaders for %d looks, want 1", n, len(scenes))
			}
		})
	}
}
