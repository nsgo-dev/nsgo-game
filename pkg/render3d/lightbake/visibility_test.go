package lightbake

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

// wideCamera looks down -Z from z = 5 at the four by two units around the origin.
func wideCamera() *scene3d.Camera {
	return scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 2, 0.1, 100)
}

// flag sets the ray flags of scene's mesh named object and returns scene.
func flag(t *testing.T, scene *Scene, object string, f scenemodel.RayFlags) *Scene {
	t.Helper()
	i := slices.IndexFunc(scene.Meshes, func(m StaticMesh) bool { return m.Object == object })
	if i < 0 {
		t.Fatalf("no object %q", object)
	}
	scene.Meshes[i].rays = f
	return scene
}

// assertImagesClose fails when a channel of a and b differs by more than tol.
func assertImagesClose(t *testing.T, what string, a, b *CameraImage, tol float32) {
	t.Helper()
	for i := range a.Pix {
		if d := a.Pix[i].Sub(b.Pix[i]); !(max(d.X, -d.X, d.Y, -d.Y, d.Z, -d.Z) <= tol) {
			t.Fatalf("%s: pixel %d is %v and %v", what, i, a.Pix[i], b.Pix[i])
		}
	}
}

// TestCameraHiddenPlaneLightsByBounce puts a red card between the camera and a white wall. Hidden from camera rays it must not show, which direct light alone proves exactly, but redden the wall by bounced light.
func TestCameraHiddenPlaneLightsByBounce(t *testing.T) {
	scene := func(card bool, f scenemodel.RayFlags) *Scene {
		s := &Scene{
			Meshes: []StaticMesh{{Object: "wall", Mesh: cameraQuad(3), Material: matteWhite}},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: 0.4, Z: 1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		if card {
			s.Meshes = append(s.Meshes, StaticMesh{Object: "card", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 2}).Mul(math3d.RotateX(math.Pi)), Material: Material{BaseColor: math3d.Vec3{X: 1}, Roughness: 1, IOR: 1, DoubleSided: true}, rays: f})
		}
		return s
	}
	hidden := scenemodel.RayFlags{Hidden: scenemodel.RayCamera}
	o := CameraRenderOptions{Width: 16, Height: 8, Samples: 64, Bounces: 2}
	direct := o
	direct.DirectOnly, direct.Bounces = true, 0
	bare := renderPaths(t, scene(false, hidden), wideCamera(), direct)
	assertImagesBitIdentical(t, renderPaths(t, scene(true, hidden), wideCamera(), direct), bare)

	bare = renderPaths(t, scene(false, hidden), wideCamera(), o)
	lit := renderPaths(t, scene(true, hidden), wideCamera(), o)
	for i, c := range lit.Pix {
		if b := bare.Pix[i]; !(c.X > 1.1*b.X) || !(relErr(c.Y, b.Y) <= 1e-3) || !(relErr(c.Z, b.Z) <= 1e-3) {
			t.Fatalf("pixel %d is %v with the card and %v without, want more red alone", i, c, b)
		}
	}
	// Hidden from diffuse rays as well, it gives nothing.
	assertImagesClose(t, "card hidden from diffuse rays", renderPaths(t, scene(true, scenemodel.RayFlags{Hidden: scenemodel.RayCamera | scenemodel.RayDiffuse}), wideCamera(), o), bare, 1e-5)
	if seen := renderPaths(t, scene(true, scenemodel.RayFlags{}), wideCamera(), o); !(seen.At(8, 4).Y <= 0.01) {
		t.Errorf("a visible card shows %v, want red", seen.At(8, 4))
	}
}

// TestGlossyHiddenObjectLeavesMirror looks at a green box directly on the right and in a slanted mirror on the left.
func TestGlossyHiddenObjectLeavesMirror(t *testing.T) {
	green, blue := math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}
	for name, tc := range map[string]struct {
		hidden         scenemodel.RayKinds
		direct, mirror math3d.Vec3
	}{
		"visible":           {0, green, green},
		"no glossy rays":    {scenemodel.RayGlossy, green, blue},
		"no camera rays":    {scenemodel.RayCamera, blue, green},
		"no diffuse rays":   {scenemodel.RayDiffuse, green, green},
		"no path rays":      {scenemodel.RayPaths, blue, blue},
		"no shadow rays":    {scenemodel.RayShadow, green, green},
		"glossy and camera": {scenemodel.RayGlossy | scenemodel.RayCamera, blue, blue},
	} {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "mirror", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: -1}).Mul(math3d.RotateY(math.Pi / 4)), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1}},
				{Object: "box", Mesh: closedBoxMesh(0.25, 0.75, 2), World: math3d.Translate(math3d.Vec3{X: 1.2}), Material: Material{BaseColor: green, Unlit: true}, rays: scenemodel.RayFlags{Hidden: tc.hidden}},
			},
			Sky: Sky{Enabled: true, SolidColor: blue},
		}
		for _, o := range []CameraRenderOptions{{Samples: 8}, {Samples: 8, TransparentBounces: 4, GlossyBounces: 1}} {
			o.Width, o.Height = 32, 16
			img := renderPaths(t, scene, wideCamera(), o)
			for what, p := range map[string]struct {
				x    int
				want math3d.Vec3
			}{"directly": {25, tc.direct}, "in the mirror": {8, tc.mirror}} {
				if got := img.At(p.x, 8); !(got.Sub(p.want).Len() <= 0.05) {
					t.Errorf("%s: %v %s, want %v", name, got, what, p.want)
				}
			}
			if img.Alpha != nil {
				t.Errorf("%s: ray visibility alone made an alpha channel", name)
			}
		}
	}
}

// catcherScene is a ground facing wideCamera with a ball above it, lit from the side so the ball's shadow falls beside it, and optionally by a black emissive lamp out of view that casts no shadow, so that it only gives light.
func catcherScene(t *testing.T, lamp bool) *Scene {
	s := &Scene{
		Meshes: []StaticMesh{
			{Object: "ground", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3One().Scale(0.6), Roughness: 0.6}},
			{Object: "ball", Mesh: unitSphere(t), World: math3d.Translate(math3d.Vec3{X: -1, Z: 1}).Mul(math3d.Scale(math3d.Vec3One().Scale(0.7))), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.2}, Roughness: 0.5}},
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 2}},
	}
	if lamp {
		s.Meshes = append(s.Meshes, StaticMesh{Object: "lamp", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{X: -3, Z: 3}).Mul(math3d.RotateX(math.Pi)), Material: Material{Roughness: 1, IOR: 1, Emissive: math3d.Vec3One().Scale(4)}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayShadow}})
	}
	return s
}

// only returns scene with only the named objects.
func only(scene *Scene, objects ...string) *Scene {
	s := *scene
	s.Meshes = slices.DeleteFunc(slices.Clone(scene.Meshes), func(m StaticMesh) bool { return !slices.Contains(objects, m.Object) })
	return &s
}

// TestShadowCatcherAlpha checks a shadow catcher against two ordinary renders with the same random numbers: its alpha is the share of its light the ball takes away, and the ball looks as it always does.
func TestShadowCatcherAlpha(t *testing.T) {
	for name, tc := range map[string]struct {
		lamp bool
		o    CameraRenderOptions
	}{
		"sun":          {false, CameraRenderOptions{}},
		"sun and lamp": {true, CameraRenderOptions{Bounces: 2}},
		"direct":       {true, CameraRenderOptions{DirectOnly: true}},
	} {
		tc.o.Width, tc.o.Height, tc.o.Samples = 48, 24, 32
		full := renderPaths(t, catcherScene(t, tc.lamp), wideCamera(), tc.o)
		bare := renderPaths(t, only(catcherScene(t, tc.lamp), "ground", "lamp"), wideCamera(), tc.o)
		got := renderPaths(t, flag(t, catcherScene(t, tc.lamp), "ground", scenemodel.RayFlags{ShadowCatcher: true}), wideCamera(), tc.o)
		if len(got.Alpha) != len(got.Pix) {
			t.Fatalf("%s: %d alpha values for %d pixels", name, len(got.Alpha), len(got.Pix))
		}
		ballCoverage := renderPaths(t, flag(t, catcherScene(t, false), "ground", scenemodel.RayFlags{Holdout: true}), wideCamera(), CameraRenderOptions{Width: 48, Height: 24, Samples: 32, DirectOnly: true}).Alpha
		dark, clear := 0, 0
		for i, a := range got.Alpha {
			switch cover := ballCoverage[i]; {
			case cover == 0:
				want := max(1-luminance(full.Pix[i])/luminance(bare.Pix[i]), 0)
				if !(math.Abs(float64(a-want)) <= 2e-4) || got.Pix[i] != (math3d.Vec3{}) {
					t.Fatalf("%s: pixel %d has alpha %v and color %v, want %v and black", name, i, a, got.Pix[i], want)
				}
				if a > 0.6 {
					dark++
				}
				if a < 0.02 {
					clear++
				}
			case cover == 1:
				if a != 1 || got.Pix[i] != full.Pix[i] {
					t.Fatalf("%s: pixel %d on the ball is %v with alpha %v, want %v and 1", name, i, got.Pix[i], a, full.Pix[i])
				}
			}
		}
		t.Logf("%s: %d dark and %d clear pixels of %d", name, dark, clear, len(got.Alpha))
		if dark < 20 || clear < 400 {
			t.Errorf("%s: %d dark and %d clear pixels, want a shadow on a transparent ground", name, dark, clear)
		}
	}
}

// TestShadowCatcherOptions renders a catcher behind a veil and a cutout with the options that take other paths through the tracer, against ordinary renders with the same options.
func TestShadowCatcherOptions(t *testing.T) {
	veiled := func(lamp bool) *Scene {
		s := catcherScene(t, lamp)
		s.Meshes = append(s.Meshes,
			StaticMesh{Object: "cutout", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 3.2}), Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1}},
			StaticMesh{Object: "glass", Mesh: unitSphere(t), World: math3d.Translate(math3d.Vec3{X: 1.2, Y: -0.5, Z: 0.6}).Mul(math3d.Scale(math3d.Vec3One().Scale(0.6))), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}},
		)
		return s
	}
	for name, o := range map[string]CameraRenderOptions{
		"transparent bounces": {TransparentBounces: 2},
		"transmissive":        {TransmissiveShadows: true},
		"light paths":         {ClampIndirect: 2, DiffuseBounces: 1, FilterGlossy: 1},
		"caustics":            {Caustics: &CausticsOptions{Photons: 4000}, TransmissiveShadows: true},
	} {
		o.Width, o.Height, o.Samples, o.Bounces = 24, 12, 16, 3
		full := renderPaths(t, veiled(true), wideCamera(), o)
		bare := renderPaths(t, only(veiled(true), "ground", "lamp"), wideCamera(), o)
		got := renderPaths(t, flag(t, veiled(true), "ground", scenemodel.RayFlags{ShadowCatcher: true}), wideCamera(), o)
		cover := renderPaths(t, flag(t, veiled(true), "ground", scenemodel.RayFlags{Holdout: true}), wideCamera(), o).Alpha
		n := 0
		for i, a := range got.Alpha {
			if cover[i] != 0 {
				continue
			}
			n++
			want := math3d.Clamp(1-luminance(full.Pix[i])/luminance(bare.Pix[i]), 0, 1)
			if !(math.Abs(float64(a-want)) <= 5e-3) {
				t.Errorf("%s: pixel %d has alpha %v, want %v", name, i, a, want)
			}
		}
		if n < 100 {
			t.Errorf("%s: only %d ground pixels", name, n)
		}
	}
}

// TestHoldoutCutsHole checks that a holdout is transparent black, that the sky behind the scene is transparent, and that everything else looks as it does beside the ordinary object, light and shadows included.
func TestHoldoutCutsHole(t *testing.T) {
	o := CameraRenderOptions{Width: 48, Height: 24, Samples: 16, Bounces: 2}
	scene := func() *Scene {
		s := catcherScene(t, true)
		s.Meshes[0].Mesh = cameraQuad(1.6)
		s.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3One().Scale(0.3)}
		return s
	}
	plain := renderPaths(t, scene(), wideCamera(), o)
	cut := renderPaths(t, flag(t, scene(), "ball", scenemodel.RayFlags{Holdout: true}), wideCamera(), o)
	holes, solid := 0, 0
	for i, a := range cut.Alpha {
		switch a {
		case 0:
			holes++
			if cut.Pix[i] != (math3d.Vec3{}) {
				t.Fatalf("transparent pixel %d is %v", i, cut.Pix[i])
			}
		case 1:
			solid++
			if cut.Pix[i] != plain.Pix[i] {
				t.Fatalf("pixel %d is %v beside a holdout and %v beside the ordinary object", i, cut.Pix[i], plain.Pix[i])
			}
		}
	}
	if cut.Alpha[12*48+12] != 0 || cut.Alpha[12*48+30] != 1 || cut.Alpha[12*48+47] != 0 {
		t.Errorf("alpha %v on the ball, %v on the ground and %v on the sky, want 0, 1 and 0", cut.Alpha[12*48+12], cut.Alpha[12*48+30], cut.Alpha[12*48+47])
	}
	if holes < 200 || solid < 400 {
		t.Errorf("%d transparent and %d opaque pixels", holes, solid)
	}
	bad := flag(t, scene(), "ball", scenemodel.RayFlags{Holdout: true, ShadowCatcher: true})
	if _, err := renderSceneCamera(bad, wideCamera(), o); err == nil || !strings.Contains(err.Error(), `"ball"`) {
		t.Errorf("an object that is both gives error %v", err)
	}
}

// TestHoldoutOverlay covers half of the view with a half-transparent sprite that is a holdout or a shadow catcher.
func TestHoldoutOverlay(t *testing.T) {
	card := overlayMaterial(core.Color(0xff000033))
	scene := func(f scenemodel.RayFlags) *Scene {
		return &Scene{
			Meshes: []StaticMesh{
				{Object: "wall", Mesh: cameraQuad(3), Material: Material{BaseColor: math3d.Vec3One(), Unlit: true}},
				{Object: "card", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{X: 1, Z: 1}), Material: card, rays: f},
			},
		}
	}
	o := CameraRenderOptions{Width: 8, Height: 4, Samples: 4}
	for _, tc := range []struct {
		f          scenemodel.RayFlags
		red, alpha float32
	}{{scenemodel.RayFlags{Holdout: true}, 0.8, 0.8}, {scenemodel.RayFlags{ShadowCatcher: true}, 1, 1}} {
		img := renderPaths(t, scene(tc.f), wideCamera(), o)
		if a, c := img.Alpha[2*8+6], img.At(6, 2); !(relErr(a, tc.alpha) <= 1e-5) || !(relErr(c.X, tc.red) <= 1e-5) || !(relErr(c.Y, tc.red) <= 1e-5) {
			t.Errorf("%+v: the wall behind the card is %v with alpha %v, want %v and %v", tc.f, c, a, tc.red, tc.alpha)
		}
		if img.Alpha[2*8+1] != 1 {
			t.Errorf("%+v: alpha %v beside the card", tc.f, img.Alpha[2*8+1])
		}
	}
}

func TestToneMapPremultipliesAlpha(t *testing.T) {
	img := &CameraImage{Width: 4, Height: 1, Pix: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 0.5, Y: 0.5, Z: 0.5}, {}, {X: 1}}, Alpha: []float32{1, 0.5, 0.5, 0}}
	opts := render3d.DefaultToneMapOptions()
	out := img.ToneMap(opts)
	opaque := (&CameraImage{Width: 1, Height: 1, Pix: []math3d.Vec3{{X: 1, Y: 1, Z: 1}}}).ToneMap(opts).RGBAAt(0, 0)
	if opaque.R < 100 || opaque.R == 255 {
		t.Fatalf("white maps to %v, which cannot tell the order of tone mapping and premultiplying", opaque)
	}
	half := out.RGBAAt(1, 0)
	if out.RGBAAt(0, 0) != opaque || half.A != 128 || !(math.Abs(float64(half.R)-float64(opaque.R)/2) <= 1) {
		t.Errorf("full and half coverage give %v and %v, want %v and half of it", out.RGBAAt(0, 0), half, opaque)
	}
	if got := out.RGBAAt(2, 0); got != (color.RGBA{A: 128}) {
		t.Errorf("a half shadow gives %v", got)
	}
	if got := out.RGBAAt(3, 0); got != (color.RGBA{}) {
		t.Errorf("light over a transparent pixel gives %v", got)
	}
}

// flaggedScene uses every ray flag at once on alphaCornerScene.
func flaggedScene(t *testing.T) *Scene {
	s := alphaCornerScene()
	flag(t, s, "floor", scenemodel.RayFlags{ShadowCatcher: true})
	flag(t, s, "gold", scenemodel.RayFlags{Hidden: scenemodel.RayTransmission})
	flag(t, s, "glass", scenemodel.RayFlags{Hidden: scenemodel.RayDiffuse | scenemodel.RayShadow})
	flag(t, s, "lamp", scenemodel.RayFlags{Hidden: scenemodel.RayShadow | scenemodel.RayGlossy})
	flag(t, s, "veil", scenemodel.RayFlags{Hidden: scenemodel.RayCamera})
	return flag(t, s, "wall", scenemodel.RayFlags{Holdout: true})
}

// TestRayFlagsDeterministic checks that flagged renders do not depend on the worker count and that a sample plan replays an adaptive one, alpha included.
func TestRayFlagsDeterministic(t *testing.T) {
	for name, o := range map[string]CameraRenderOptions{
		"plain":       {},
		"transparent": {TransparentBounces: 3, TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 2000}},
	} {
		o.Width, o.Height, o.Samples, o.AdaptiveError, o.Workers = 24, 18, 48, 0.1, 1
		one := renderPaths(t, flaggedScene(t), cornerCamera(), o)
		o.Workers = 5
		many := renderPaths(t, flaggedScene(t), cornerCamera(), o)
		assertImagesBitIdentical(t, one, many)
		if !slices.Equal(one.Alpha, many.Alpha) || !slices.Equal(one.SamplePlan.Counts, many.SamplePlan.Counts) {
			t.Fatalf("%s: alpha or sample counts depend on the workers", name)
		}
		o.AdaptiveError, o.SamplePlan = 0, one.SamplePlan
		replay := renderPaths(t, flaggedScene(t), cornerCamera(), o)
		assertImagesBitIdentical(t, one, replay)
		if !slices.Equal(one.Alpha, replay.Alpha) {
			t.Fatalf("%s: a replayed sample plan changes the alpha", name)
		}
	}
}

// TestAdaptiveSamplingWatchesAlpha renders a black catcher lit by an area light: its color never varies, so only its alpha can keep the penumbra sampling.
func TestAdaptiveSamplingWatchesAlpha(t *testing.T) {
	scene := flag(t, catcherScene(t, false), "ground", scenemodel.RayFlags{ShadowCatcher: true})
	scene.Lights = []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: -3, Z: 3}, Direction: math3d.Vec3{X: 1, Z: -1}.Norm(), Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 20}}
	img := renderPaths(t, scene, wideCamera(), CameraRenderOptions{Width: 48, Height: 24, Samples: 128, Bounces: 1, AdaptiveError: 0.05})
	partial, early := 0, 0
	for i, a := range img.Alpha {
		if img.Pix[i] == (math3d.Vec3{}) && a > 0.3 && a < 0.7 {
			partial++
			if img.SamplePlan.Counts[i] <= 24 {
				early++
			}
		}
	}
	if partial < 10 || early*4 > partial {
		t.Errorf("%d of %d penumbra pixels stopped at the first check", early, partial)
	}
}

// TestHiddenFromEverythingIsAbsent hides an emissive glass box and an opaque card from every ray, which must leave the image as if they were not there under each option that traces rays of its own.
func TestHiddenFromEverythingIsAbsent(t *testing.T) {
	all := scenemodel.RayFlags{Hidden: scenemodel.RayPaths | scenemodel.RayShadow}
	for name, o := range map[string]CameraRenderOptions{
		"default":     {},
		"direct":      {DirectOnly: true},
		"transparent": {TransparentBounces: 2},
		"shadows":     {TransmissiveShadows: true},
		"limits":      {DiffuseBounces: 1, GlossyBounces: 1, TransmissiveShadows: true},
		"caustics":    {Caustics: &CausticsOptions{Photons: 4000}},
		"random walk": {RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}},
	} {
		o.Width, o.Height, o.Samples = 24, 18, 8
		scene := func() *Scene {
			s := alphaCornerScene()
			s.Meshes[0].Material.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.5, 0.3}, Radius: 0.05}
			return s
		}
		with := scene()
		with.Meshes = append(with.Meshes,
			StaticMesh{Object: "ghost", Mesh: closedBoxMesh(0.2, 0.2, 0.2), World: math3d.Translate(math3d.Vec3{X: 0.1, Y: 0.5, Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, Emissive: math3d.Vec3One().Scale(5)}, rays: all},
			StaticMesh{Object: "card", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{X: 0.2, Y: 0.6, Z: 1.2}), Material: Material{DoubleSided: true}, rays: all},
			StaticMesh{Object: "film", Mesh: cameraQuad(0.9), World: math3d.Translate(math3d.Vec3{X: 0.2, Y: 0.6, Z: 1.4}), Material: Material{AlphaMode: render3d.AlphaBlend, Alpha: 0.5, DoubleSided: true}, rays: all},
		)
		assertImagesClose(t, name, renderPaths(t, with, cornerCamera(), o), renderPaths(t, scene(), cornerCamera(), o), 2e-3)
	}
}

// rayFlagTracer is pathTracer for a scene with ray flags.
func rayFlagTracer(t *testing.T, scene *Scene) *rayTracer {
	t.Helper()
	rt := pathTracer(scene)
	for _, tris := range [][]bvhTriangle{rt.tris, rt.bvh.leafTris} {
		for i := range tris {
			tris[i].setRays(scene.Meshes[tris[i].matIdx].rays)
		}
	}
	rt.bvh.shadowFlagged = true
	rt.emissives, rt.totalEmissiveFlux = buildEmissiveTable(rt.tris, rt.materials, true)
	var err error
	if rt.vis, err = rt.newVisibility(scene); err != nil {
		t.Fatal(err)
	}
	return rt
}

// TestHiddenEmittersUnbiased lights a lone floor with an emissive panel that some rays do not see, a card in front of part of it. Light sampling weighted against the floor's own directions must agree with light sampling alone, for a surface with overlapping lobes and for one that is normal-mapped, and the light of a panel hidden from glossy rays and of one hidden from diffuse rays must add up to that of one both see.
func TestHiddenEmittersUnbiased(t *testing.T) {
	plastic := Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.3}, Roughness: 0.4, Clearcoat: 0.5, ClearcoatRoughness: 0.3}
	mapped := plastic
	mapped.NormalTexture, mapped.NormalScale = halvesImage(color.NRGBA{R: 200, G: 128, B: 220, A: 255}, color.NRGBA{R: 200, G: 128, B: 220, A: 255}), 1
	soft := plastic
	soft.Subsurface = render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 0.6, 0.4}, Radius: 0.2}
	for name, mat := range map[string]Material{"plastic": plastic, "normal-mapped": mapped, "subsurface": soft} {
		measure := func(hidden, card scenemodel.RayKinds) (float64, float64) {
			scene := &Scene{Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), Material: mat},
				{Object: "panel", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 0.6, Z: 1.5}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One().Scale(2)}, rays: scenemodel.RayFlags{Hidden: hidden}},
				{Object: "card", Mesh: cameraQuad(0.2), World: math3d.Translate(math3d.Vec3{X: 0.5, Z: 1}), Material: Material{DoubleSided: true}, rays: scenemodel.RayFlags{Hidden: card}},
			}}
			scene.Meshes[0].Mesh.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
			rt := rayFlagTracer(t, scene)
			eye := Ray{Origin: math3d.Vec3{X: -0.3, Z: 0.5}, Dir: math3d.Vec3{X: 0.3, Z: -1}.Norm()}
			mean := func(limits [bounceKinds]int, seed uint64) (float64, float64) {
				rt.paths = &lightPaths{limits: limits, limited: true, sampledEmitters: true}
				var q *rayQuery
				if rt.vis != nil {
					q = rt.viewQuery(nil, nil, 0)
				}
				var sum, squares float64
				const n = 12000
				for i := range n {
					rng := newTexelRNG(seed, uint64(i), 0, 0)
					q.restart()
					l := float64(luminance(rt.cameraRadiance(eye, 1, false, &rng, q, q)))
					sum += l
					squares += l * l
				}
				return sum / n, max(squares/n-sum*sum/n/n, 0) / n
			}
			want, variance := mean([bounceKinds]int{}, 1)
			for _, limits := range [][bounceKinds]int{{1, 1, 1}, {1, 0, 1}} {
				got, v := mean(limits, 2)
				if !(math.Abs(got-want) <= 4*math.Sqrt(v+variance)+1e-5) {
					t.Errorf("%s: panel hidden from %05b and card from %05b, limits %v: %.4f, light sampling alone %.4f", name, hidden, card, limits, got, want)
				}
			}
			return want, variance
		}
		// apart reports whether two measurements differ by more than four standard errors.
		apart := func(a, va, b, vb float64) bool { return math.Abs(a-b) > 4*math.Sqrt(va+vb)+1e-5 }
		whole, noise := measure(0, 0)
		matte, matteNoise := measure(scenemodel.RayGlossy, 0)
		shiny, shinyNoise := measure(scenemodel.RayDiffuse, 0)
		t.Logf("%s: %.4f in all, %.4f diffuse and %.4f glossy", name, whole, matte, shiny)
		if !(matte > 0.02*whole && shiny > 0.02*whole) || apart(matte+shiny, matteNoise+shinyNoise, whole, noise) {
			t.Errorf("%s: %.4f by diffuse rays and %.4f by glossy ones do not add up to %.4f", name, matte, shiny, whole)
		}
		if got, v := measure(scenemodel.RayShadow, 0); apart(got, v, whole, noise) {
			t.Errorf("%s: a panel that casts no shadow gives %.4f, want %.4f", name, got, whole)
		}
		if got, _ := measure(scenemodel.RayDiffuse|scenemodel.RayGlossy, 0); got != 0 {
			t.Errorf("%s: a panel neither lobe sees gives %.4f", name, got)
		}
		// A card that only blocks light, and one that light passes.
		if got, v := measure(scenemodel.RayShadow, scenemodel.RayPaths); apart(got, v, whole, noise) {
			t.Errorf("%s: behind a shadow-only card the panel gives %.4f, want %.4f", name, got, whole)
		}
		if got, _ := measure(scenemodel.RayShadow|scenemodel.RayGlossy, scenemodel.RayShadow); !(got > matte*1.005) {
			t.Errorf("%s: a card without a shadow leaves %.4f, want more than %.4f", name, got, matte)
		}
	}
}

// TestDirectOnlySkyHonorsRayFlags roofs a floor over: a roof hidden from the floor's rays must let the sky through, with DirectOnly as on a path that goes on.
func TestDirectOnlySkyHonorsRayFlags(t *testing.T) {
	render := func(hidden scenemodel.RayKinds, o CameraRenderOptions) float64 {
		o.Width, o.Height, o.Samples = 8, 4, 64
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite},
				{Object: "roof", Mesh: cameraQuad(40), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{DoubleSided: true}, rays: scenemodel.RayFlags{Hidden: hidden}},
			},
			Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}
		return meanLuminance(renderPaths(t, scene, wideCamera(), o))
	}
	reflected := scenemodel.RayCamera | scenemodel.RayDiffuse | scenemodel.RayGlossy
	for name, o := range map[string]CameraRenderOptions{"direct": {DirectOnly: true}, "one bounce": {Bounces: 1}, "transparent": {DirectOnly: true, TransparentBounces: 1}} {
		if open, shut := render(reflected, o), render(scenemodel.RayCamera|scenemodel.RayShadow, o); !(open >= 0.7) || !(shut <= 0.05) {
			t.Errorf("%s: %.3f under a roof the floor's rays do not see and %.3f under one they do", name, open, shut)
		}
	}
}

// TestCausticsReachShadowlessReceivers focuses a caustic on a floor that casts no shadow, which photons pass through but must still light.
func TestCausticsReachShadowlessReceivers(t *testing.T) {
	scene := func(f scenemodel.RayFlags) *Scene {
		return &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(3), Material: matteWhite, rays: f},
				{Object: "ball", Mesh: unitSphere(t), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayCamera}},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 1}},
		}
	}
	o := CameraRenderOptions{Width: 16, Height: 8, Samples: 4, Bounces: 1, Caustics: &CausticsOptions{Photons: 20000}}
	want := renderPaths(t, scene(scenemodel.RayFlags{}), wideCamera(), o)
	got := renderPaths(t, scene(scenemodel.RayFlags{Hidden: scenemodel.RayShadow}), wideCamera(), o)
	if mid := want.At(8, 4).X; !(mid >= 0.5) {
		t.Fatalf("the caustic is only %v bright", mid)
	}
	assertImagesClose(t, "floor without a shadow", got, want, 1e-3)
}

// TestRayFlagsOnGPU compares flagged renders on the GPU, which holds no masks and leaves the rays that need them to the host, with the CPU's.
func TestRayFlagsOnGPU(t *testing.T) {
	hw := openTestGPU(t)
	o := CameraRenderOptions{Width: 16, Height: 12, Samples: 8, Bounces: 2}
	want := renderPaths(t, flaggedScene(t), cornerCamera(), o)
	for name, set := range map[string]func(*CameraRenderOptions){
		"traversal": func(*CameraRenderOptions) {},
		"shadows":   func(o *CameraRenderOptions) { o.HardwareShadows = true },
		"shading":   func(o *CameraRenderOptions) { o.HardwareShadows, o.HardwareShading = true, true },
	} {
		h := o
		h.Hardware = hw
		set(&h)
		got := renderPaths(t, flaggedScene(t), cornerCamera(), h)
		off := 0
		for i := range want.Pix {
			// Half-precision shading and the shader's own rounding at triangle edges change single samples.
			if got.Pix[i].Sub(want.Pix[i]).Len() > 0.02 || math.Abs(float64(got.Alpha[i]-want.Alpha[i])) > 0.02 {
				off++
			}
		}
		if off > len(want.Pix)/50 {
			t.Errorf("%s: %d of %d pixels differ from the CPU's", name, off, len(want.Pix))
		}
	}
}

func TestDrawableRaysMapsCastShadow(t *testing.T) {
	for _, tc := range []struct {
		mode render3d.ShadowMode
		want scenemodel.RayKinds
	}{{render3d.ShadowOn, 0}, {render3d.ShadowDoubleSided, 0}, {render3d.ShadowOff, scenemodel.RayShadow}, {render3d.ShadowOnly, scenemodel.RayPaths}} {
		d := &scenemodel.Drawable{Shadow: tc.mode, Rays: scenemodel.RayFlags{Hidden: scenemodel.RayGlossy, Holdout: true}}
		if got := drawableRays(d); got != (scenemodel.RayFlags{Hidden: tc.want | scenemodel.RayGlossy, Holdout: true}) {
			t.Errorf("mode %v gives %+v", tc.mode, got)
		}
	}
}

// TestShadowCatcherIgnoresLampsOwnBody lights a catcher with nothing but a closed, double-sided emissive ball: its far side is hidden by the ball itself, not by another object, so the ground must stay transparent.
func TestShadowCatcherIgnoresLampsOwnBody(t *testing.T) {
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "ground", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3One().Scale(0.6), Roughness: 0.6}, rays: scenemodel.RayFlags{ShadowCatcher: true}},
		{Object: "lamp", Mesh: unitSphere(t), World: math3d.Translate(math3d.Vec3{X: -3.5, Z: 2}).Mul(math3d.Scale(math3d.Vec3One().Scale(0.7))), Material: Material{Roughness: 1, IOR: 1, Emissive: math3d.Vec3One().Scale(4), DoubleSided: true}},
	}}
	for name, o := range map[string]CameraRenderOptions{"direct": {DirectOnly: true}, "bounced": {Bounces: 2}, "transparent": {Bounces: 1, TransparentBounces: 2}} {
		o.Width, o.Height, o.Samples = 16, 8, 32
		for i, a := range renderPaths(t, scene, wideCamera(), o).Alpha {
			if !(a <= 0.02) {
				t.Fatalf("%s: pixel %d has alpha %v under a lone lamp, want 0", name, i, a)
			}
		}
	}
}

// TestHoldoutPanoramaCircle renders a holdout through a fisheye, whose image is a circle, and checks that the film's alpha leaves the pixels outside the circle transparent as the panorama alone does. The pixels it checks lie wholly on the holdout ball, grown to a few pixels across, and on the ground inside its edge, so no sample of theirs can land elsewhere.
func TestHoldoutPanoramaCircle(t *testing.T) {
	const size = 32
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, 1, 1, 0.1, 100)
	o := CameraRenderOptions{Width: size, Height: size, Samples: 8, DirectOnly: true, Panorama: CameraPanorama{Kind: PanoramaFisheyeEquidistant}}
	scene := flag(t, catcherScene(t, false), "ball", scenemodel.RayFlags{Holdout: true})
	ball := slices.IndexFunc(scene.Meshes, func(m StaticMesh) bool { return m.Object == "ball" })
	// A radius of 1 spans 14 degrees around the ball's direction, about five pixels across; the primitive's 0.5 scaled by catcherScene's 0.7 spans under two, which no pixel lies wholly within.
	scene.Meshes[ball].World = math3d.Translate(math3d.Vec3{X: -1, Z: 1}).Mul(math3d.Scale(math3d.Vec3One().Scale(2)))
	img := renderPaths(t, scene, cam, o)
	if img.Alpha == nil {
		t.Fatal("no alpha")
	}
	for name, c := range map[string]struct {
		x, y int
		want float32
	}{"corner": {0, 0, 0}, "ball": {13, 15, 0}, "ground": {20, 15, 1}} {
		if got := img.Alpha[c.y*size+c.x]; got != c.want {
			t.Errorf("%s alpha %v, want %v", name, got, c.want)
		}
	}
	if c := img.Pix[0]; c != (math3d.Vec3{}) {
		t.Errorf("corner outside the circle is %v", c)
	}
}
