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
	"github.com/nsgo-dev/nsgo/gpu"
)

var matteWhite = Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1}

func renderPaths(t *testing.T, scene *Scene, cam *scene3d.Camera, o CameraRenderOptions) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(scene, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func meanLuminance(img *CameraImage) float64 {
	var sum float64
	for _, c := range img.Pix {
		sum += float64(luminance(c))
	}
	return sum / float64(len(img.Pix))
}

func maxLuminance(img *CameraImage) float32 {
	var m float32
	for _, c := range img.Pix {
		m = max(m, luminance(c))
	}
	return m
}

// allLightPaths sets every light-path option to a value that changes cornerScene's render.
func allLightPaths(o CameraRenderOptions) CameraRenderOptions {
	o.Bounces, o.DiffuseBounces, o.GlossyBounces, o.TransmissionBounces, o.TransparentBounces = 6, 1, 2, 4, 2
	o.ClampDirect, o.ClampIndirect, o.FilterGlossy, o.DisableRefractiveCaustics = 4, 1, 1, true
	return o
}

// alphaCornerScene is cornerScene seen through a masked and a half-transparent card.
func alphaCornerScene() *Scene {
	s := cornerScene()
	s.Meshes = append(s.Meshes,
		StaticMesh{Object: "cutout", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 1.6}), Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1, DoubleSided: true}},
		StaticMesh{Object: "veil", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 1.8}), Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaBlend, Alpha: 0.5, DoubleSided: true}},
	)
	return s
}

func TestLightPathOptionsValidation(t *testing.T) {
	inf := float32(math.Inf(1))
	base := CameraRenderOptions{Width: 1, Height: 1}
	for name, tc := range map[string]struct {
		set func(*CameraRenderOptions)
		err string
	}{
		"diffuse above default Bounces": {func(o *CameraRenderOptions) { o.DiffuseBounces = 4 }, "diffuse bounces 4 exceed Bounces 3"},
		"transmission above Bounces":    {func(o *CameraRenderOptions) { o.Bounces, o.TransmissionBounces = 8, 9 }, "transmission bounces 9 exceed Bounces 8"},
		"negative glossy":               {func(o *CameraRenderOptions) { o.GlossyBounces = -1 }, "glossy bounces -1"},
		"limit with DirectOnly":         {func(o *CameraRenderOptions) { o.DirectOnly, o.GlossyBounces = true, 1 }, "DirectOnly"},
		"negative transparent":          {func(o *CameraRenderOptions) { o.TransparentBounces = -1 }, "transparent bounces -1"},
		"too many transparent":          {func(o *CameraRenderOptions) { o.TransparentBounces = MaxCameraTransparentBounces + 1 }, "transparent bounces 1025"},
		"negative direct clamp":         {func(o *CameraRenderOptions) { o.ClampDirect = -1 }, "clamps"},
		"NaN indirect clamp":            {func(o *CameraRenderOptions) { o.ClampIndirect = float32(math.NaN()) }, "clamps"},
		"negative filter":               {func(o *CameraRenderOptions) { o.FilterGlossy = -1 }, "glossy filter"},
		"infinite filter":               {func(o *CameraRenderOptions) { o.FilterGlossy = inf }, "glossy filter"},
		"valid": {func(o *CameraRenderOptions) {
			*o = allLightPaths(*o)
			o.ClampDirect, o.ClampIndirect = inf, inf
		}, ""},
	} {
		o := base
		tc.set(&o)
		_, err := o.normalized()
		if tc.err == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.err)
		}
	}
}

// TestLightPathDefaults checks that naming the defaults changes no bit of a render, and that an alpha limit no path reaches does not either.
func TestLightPathDefaults(t *testing.T) {
	zero := CameraRenderOptions{Width: 32, Height: 24, Samples: 4}
	explicit := zero
	explicit.Bounces, explicit.DiffuseBounces, explicit.GlossyBounces, explicit.TransmissionBounces = 3, 3, 3, 3
	want := renderPaths(t, alphaCornerScene(), cornerCamera(), zero)
	assertImagesBitIdentical(t, want, renderPaths(t, alphaCornerScene(), cornerCamera(), explicit))
	explicit.TransparentBounces = MaxCameraTransparentBounces
	assertImagesBitIdentical(t, want, renderPaths(t, alphaCornerScene(), cornerCamera(), explicit))
	n, err := explicit.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if p := (&rayTracer{}).newLightPaths(&n); p != nil {
		t.Fatalf("explicit defaults enable light-path settings %+v", p)
	}
}

// TestTransparentBounces looks at a lit corner through 20 cutout cards. They cost no Bounces, so the picture is the one without them, whatever the diffuse path length; TransparentBounces alone decides how many a path passes.
func TestTransparentBounces(t *testing.T) {
	cards := func(n int) *Scene {
		s := cornerScene()
		// One triangle each, so no ray slips through a seam uncounted.
		leaf := cameraQuad(20)
		leaf.Indices = leaf.Indices[:3]
		for i := range n {
			s.Meshes = append(s.Meshes, StaticMesh{Object: "leaf", Mesh: leaf, World: math3d.Translate(math3d.Vec3{X: -10, Y: 10, Z: 2.1 + 0.02*float32(i)}),
				Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1, DoubleSided: true}})
		}
		return s
	}
	for _, bounces := range []int{1, 3} {
		o := CameraRenderOptions{Width: 24, Height: 18, Samples: 4, Bounces: bounces}
		clear := renderPaths(t, cards(0), cornerCamera(), o)
		for _, limit := range []int{0, 200} {
			o.TransparentBounces = limit
			assertImagesBitIdentical(t, clear, renderPaths(t, cards(20), cornerCamera(), o))
		}
		o.TransparentBounces = 19
		if m := maxLuminance(renderPaths(t, cards(20), cornerCamera(), o)); m != 0 {
			t.Errorf("Bounces %d: 19 pass-throughs show light %v behind 20 cards", bounces, m)
		}
		o.TransparentBounces = 20
		if m, want := meanLuminance(renderPaths(t, cards(20), cornerCamera(), o)), meanLuminance(clear); !(m >= 0.5*want) {
			t.Errorf("Bounces %d: 20 pass-throughs show mean %v behind 20 cards, want most of %v", bounces, m, want)
		}
	}
}

// TestTransparentBouncesLimitShadowRays checks that the light a surface receives through cards counts against the same limit.
func TestTransparentBouncesLimitShadowRays(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "wall", Mesh: cameraQuad(5), Material: matteWhite}},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 3}},
	}
	for i := range 3 {
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "leaf", Mesh: cameraQuad(5), World: math3d.Translate(math3d.Vec3{Z: 6 + float32(i)}),
			Material: Material{AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1, DoubleSided: true}})
	}
	o := CameraRenderOptions{Width: 4, Height: 4, Samples: 2}
	for limit, lit := range map[int]bool{0: true, 2: false, 3: true} {
		for _, transmissive := range []bool{false, true} {
			o.TransparentBounces, o.TransmissiveShadows = limit, transmissive
			if m := maxLuminance(renderPaths(t, scene, frontCamera(), o)); (m > 0.1) != lit {
				t.Errorf("limit %d, transmissive shadows %t: luminance %v, want lit %t", limit, transmissive, m, lit)
			}
		}
	}
}

// TestTransparentBouncesEmitterRays checks a scene whose shadow rays see other surfaces than the camera's do, where the emitters a path ray reaches are gathered along a second ray: the cards on that one segment count once, so a limit equal to them changes nothing.
func TestTransparentBouncesEmitterRays(t *testing.T) {
	leaf := cameraQuad(20)
	leaf.Indices = leaf.Indices[:3]
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite},
		{Object: "lamp", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: 2}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One()}},
		{Object: "no shadow", Mesh: cameraQuad(0.1), World: math3d.Translate(math3d.Vec3{X: 50}), Material: Material{shadow: render3d.ShadowOff}},
	}}
	for i := range 3 {
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "leaf", Mesh: leaf, World: math3d.Translate(math3d.Vec3{X: -10, Y: 10, Z: 1 + 0.1*float32(i)}),
			Material: Material{BaseColor: math3d.Vec3One(), AlphaMode: render3d.AlphaMask, AlphaCutoff: 0.5, Alpha: 0.1, DoubleSided: true}})
	}
	o := CameraRenderOptions{Width: 8, Height: 8, Samples: 16, Bounces: 1}
	want := renderPaths(t, scene, floorCamera(), o)
	if !(meanLuminance(want) > 0.1) {
		t.Fatalf("the lamp lights the floor by %v only", meanLuminance(want))
	}
	o.TransparentBounces = 3
	assertImagesBitIdentical(t, want, renderPaths(t, scene, floorCamera(), o))
	o.TransparentBounces = 2
	if m := maxLuminance(renderPaths(t, scene, floorCamera(), o)); m != 0 {
		t.Errorf("2 pass-throughs let luminance %v through 3 cards", m)
	}
}

// TestClampUnlitEffect looks at a label in a mirror: it scatters once on its way to the camera, so ClampIndirect leaves it alone.
func TestClampUnlitEffect(t *testing.T) {
	scene := &Scene{Meshes: []StaticMesh{
		{Object: "mirror", Mesh: cameraQuad(1), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1}},
		{Object: "label", Mesh: cameraQuad(4), World: math3d.Translate(math3d.Vec3{Z: 1}).Mul(math3d.RotateX(math.Pi)), Material: Material{BaseColor: math3d.Vec3One(), Alpha: 1, Unlit: true, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendAdd}},
	}}
	o := CameraRenderOptions{Width: 4, Height: 4, Samples: 4}
	want := renderPaths(t, scene, floorCamera(), o)
	if !(meanLuminance(want) > 0.5) {
		t.Fatalf("the mirror shows the label at %v only", meanLuminance(want))
	}
	o.ClampIndirect = 0.01
	assertImagesBitIdentical(t, want, renderPaths(t, scene, floorCamera(), o))
}

// TestTransmissionBounces looks through ten closed panes of glass, 20 refractions, with one diffuse and one glossy bounce.
func TestTransmissionBounces(t *testing.T) {
	scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Mesh: cameraQuad(20), Material: Material{Emissive: math3d.Vec3One()}}}}
	for i := range 10 {
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "pane", Mesh: closedBoxMesh(10, 10, 0.05), World: math3d.Translate(math3d.Vec3{Z: 0.5 + 0.3*float32(i)}),
			Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}})
	}
	mean := func(o CameraRenderOptions) float64 {
		o.Width, o.Height, o.Samples = 8, 8, 64
		return meanLuminance(renderPaths(t, scene, frontCamera(), o))
	}
	if m := mean(CameraRenderOptions{}); m != 0 {
		t.Errorf("3 bounces see %v through ten panes, want 0", m)
	}
	if m := mean(CameraRenderOptions{Bounces: 24, TransmissionBounces: 19}); m != 0 {
		t.Errorf("19 transmission bounces see %v through ten panes, want 0", m)
	}
	// Each pane passes (1 - 0.04)^2 of the light straight on.
	want := math.Pow(0.96, 20)
	if m := mean(CameraRenderOptions{Bounces: 24, DiffuseBounces: 1, GlossyBounces: 1, TransmissionBounces: 24}); !(math.Abs(m-want) <= 0.08) {
		t.Errorf("24 transmission bounces see %v through ten panes, want about %v", m, want)
	}
}

// TestDiffuseBounces compares a closed matte room lit by a lamp under a raised Bounces with DiffuseBounces 1 against Bounces 1.
func TestDiffuseBounces(t *testing.T) {
	room := closedBoxMesh(2, 2, 2)
	for i := range room.Normals {
		room.Normals[i] = room.Normals[i].Scale(-1)
	}
	for i := 0; i < len(room.Indices); i += 3 {
		room.Indices[i], room.Indices[i+1] = room.Indices[i+1], room.Indices[i]
	}
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "room", Mesh: room, Material: Material{BaseColor: math3d.Vec3One().Scale(0.8), Roughness: 1, IOR: 1}}},
		Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{Y: 1.9}, Direction: math3d.Vec3{Y: -1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 4}},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.5}, math3d.DegToRad(60), 1, 0.01, 50)
	mean := func(o CameraRenderOptions) float64 {
		o.Width, o.Height, o.Samples = 24, 24, 64
		return meanLuminance(renderPaths(t, scene, cam, o))
	}
	one, long := mean(CameraRenderOptions{Bounces: 1}), mean(CameraRenderOptions{Bounces: 8})
	limited := mean(CameraRenderOptions{Bounces: 8, DiffuseBounces: 1, GlossyBounces: 1})
	t.Logf("Bounces 1 %.4f, Bounces 8 %.4f, limited %.4f", one, long, limited)
	// The rough specular lobe that is left, Schlick's rise at grazing angles, adds its own bounce.
	if !(long > 1.5*one) || !(math.Abs(limited/one-1) <= 0.08) {
		t.Errorf("DiffuseBounces 1 gives %v, want Bounces 1's %v and well under Bounces 8's %v", limited, one, long)
	}
}

// pathTracer builds the tracer renderSceneCamera would for scene.
func pathTracer(scene *Scene) *rayTracer {
	rt := &rayTracer{lights: scene.Lights, sky: &scene.Sky}
	sm := newSurfaceMaps(len(scene.Meshes))
	for i := range scene.Meshes {
		m := &scene.Meshes[i]
		rt.materials = append(rt.materials, m.Material)
		world := m.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		ma := sm.addMesh(i, m, world)
		rt.hasTransmissive = rt.hasTransmissive || m.Material.Transmission > 0
		forEachWorldTriangle(m.Mesh, world, false, func(_ int, idx [3]uint32, tri bvhTriangle) {
			tri.matIdx, tri.origIdx = i, len(rt.tris)
			tri.doubleSided = m.Material.DoubleSided || m.Material.Transmission > 0
			sm.addTri(&ma, len(rt.tris), idx)
			rt.tris = append(rt.tris, tri)
		})
	}
	rt.emissives, rt.totalEmissiveFlux = buildEmissiveTable(rt.tris, rt.materials, true)
	rt.bvh = buildBVH(rt.tris)
	sm.attach(rt.bvh)
	rt.maps, rt.triData = rt.bvh.maps, rt.bvh.triData
	return rt
}

// TestExhaustedLobesKeepDirectLight lights a lone floor, which has no interreflection, with an area light and an emissive panel. Whichever lobes have run out of bounces, the floor must stay as bright as when light sampling alone lights it: the share multiple importance sampling left to an exhausted lobe's directions is not lost.
func TestExhaustedLobesKeepDirectLight(t *testing.T) {
	plastic := Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.4, Z: 0.3}, Roughness: 0.4, Clearcoat: 0.5, ClearcoatRoughness: 0.3}
	mapped := plastic
	mapped.NormalTexture, mapped.NormalScale = halvesImage(color.NRGBA{R: 200, G: 128, B: 220, A: 255}, color.NRGBA{R: 200, G: 128, B: 220, A: 255}), 1
	pane := StaticMesh{Object: "pane", Mesh: closedBoxMesh(8, 8, 0.05), World: math3d.Translate(math3d.Vec3{Z: 0.7}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}}
	for name, tc := range map[string]struct {
		mat    Material
		glass  bool
		limits [][bounceKinds]int
	}{
		"plastic":       {plastic, false, [][bounceKinds]int{{0, 4, 4}, {4, 0, 4}}},
		"normal-mapped": {mapped, false, [][bounceKinds]int{{0, 4, 4}, {4, 0, 4}}},
		// Only the matte lobe reaches the glass here, since a path that goes on through it is not weighted against transmissive shadow rays.
		"behind glass": {matteWhite, true, [][bounceKinds]int{{0, 4, 4}}},
	} {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), Material: tc.mat},
				{Object: "panel", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 1.2, Z: 1.5}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 2, Y: 2, Z: 2}}},
			},
			Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: -1.2, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 4}},
		}
		scene.Meshes[0].Mesh.Tangents = slices.Repeat([]math3d.Vec4{{X: 1, W: 1}}, 4)
		if tc.glass {
			scene.Meshes = append(scene.Meshes, pane)
		}
		rt := pathTracer(scene)
		rt.transmissiveShadows = tc.glass
		eye := Ray{Origin: math3d.Vec3{X: 0.3, Z: 0.5}, Dir: math3d.Vec3{X: -0.3, Z: -1}.Norm()}
		mean := func(limits [bounceKinds]int, seed uint64) float64 {
			rt.paths = &lightPaths{limits: limits, limited: true, sampledEmitters: true}
			var sum float64
			const n = 60000
			for i := range n {
				rng := newTexelRNG(seed, uint64(i), 0, 0)
				sum += float64(luminance(rt.cameraRadiance(eye, 4, false, &rng, nil, nil)))
			}
			return sum / n
		}
		want := mean([bounceKinds]int{}, 1)
		for _, limits := range tc.limits {
			got := mean(limits, 2)
			t.Logf("%s %v: %.4f, light sampling alone %.4f", name, limits, got, want)
			if !(want > 0.1) || !(math.Abs(got/want-1) <= 0.02) {
				t.Errorf("%s: limits %v give %v, want %v", name, limits, got, want)
			}
		}
	}
}

func TestClampLuminance(t *testing.T) {
	c := clampLuminance(math3d.Vec3{X: 40, Y: 20, Z: 10}, 2)
	if !(relErr(luminance(c), 2) <= 1e-5) || !(relErr(c.X, 4*c.Z) <= 1e-5) {
		t.Errorf("clamped to %v (luminance %v), want luminance 2 and the same hue", c, luminance(c))
	}
	dim := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if got := clampLuminance(dim, 2); got != dim {
		t.Errorf("dim light changed to %v", got)
	}
	inf := float32(math.Inf(1))
	if got := clampLuminance(math3d.Vec3{X: inf, Y: 1}, 2); !isFiniteVec3(got) || !(luminance(got) <= 2.001) {
		t.Errorf("infinite light clamps to %v", got)
	}
	// A term left at 0 keeps the default limit after a diffuse bounce, and infinity removes it.
	bright := math3d.Vec3{X: 50, Y: 50, Z: 50}
	p := &lightPaths{clampDirect: inf}
	if got := p.clamp(bright, false, true); got != bright {
		t.Errorf("ClampDirect +Inf leaves %v", got)
	}
	if got := p.clamp(bright, true, true); got.X != maxIndirectClamp {
		t.Errorf("default indirect clamp leaves %v", got)
	}
	if got := p.clamp(bright, true, false); got != bright {
		t.Errorf("default before a diffuse bounce leaves %v", got)
	}
}

// fireflyScene is a floor beside a polished gold ball under a tiny bright lamp: the few diffuse directions that find the lamp in the ball are fireflies.
func fireflyScene(t *testing.T) *Scene {
	return &Scene{Meshes: []StaticMesh{
		{Object: "floor", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3One().Scale(0.8), Roughness: 1, IOR: 1}},
		{Object: "ball", Mesh: unitSphere(t), World: math3d.Translate(math3d.Vec3{X: 1.7, Z: 1}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2})), Material: Material{BaseColor: math3d.Vec3{X: 1, Y: 0.8, Z: 0.4}, Metallic: 1, Roughness: 0.2}},
		{Object: "lamp", Mesh: cameraQuad(0.04), World: math3d.Translate(math3d.Vec3{X: -1, Z: 3}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One().Scale(600)}},
	}}
}

func floorCamera() *scene3d.Camera {
	return scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.5}, 1, 1, 0.1, 100)
}

func TestClampIndirectRemovesFireflies(t *testing.T) {
	scene, cam := fireflyScene(t), floorCamera()
	o := CameraRenderOptions{Width: 32, Height: 32, Samples: 16, Bounces: 2}
	direct := o
	direct.DirectOnly = true
	lit := renderPaths(t, scene, cam, direct)
	// excess is the most any pixel gains over its direct light.
	excess := func(img *CameraImage) float32 {
		var m float32
		for i, c := range img.Pix {
			m = max(m, luminance(c)-luminance(lit.Pix[i]))
		}
		return m
	}
	plain := renderPaths(t, scene, cam, o)
	o.ClampIndirect = 0.05
	clamped := renderPaths(t, scene, cam, o)
	t.Logf("largest excess over direct light: %.4f, clamped %.4f; means %.4f and %.4f, direct %.4f", excess(plain), excess(clamped), meanLuminance(plain), meanLuminance(clamped), meanLuminance(lit))
	if !(excess(plain) > 0.3) || !(excess(clamped) < 0.25*excess(plain)) {
		t.Errorf("ClampIndirect leaves an excess of %v out of %v", excess(clamped), excess(plain))
	}
	if d := meanLuminance(clamped)/meanLuminance(lit) - 1; !(d >= -0.03) {
		t.Errorf("ClampIndirect changed the direct light by %.1f%%", 100*d)
	}
	// Direct light alone does not answer to ClampIndirect at all.
	direct.ClampIndirect = 1e-4
	assertImagesBitIdentical(t, lit, renderPaths(t, scene, cam, direct))
}

func TestClampDirect(t *testing.T) {
	// The sun lights the wall, and the wall alone lights the floor.
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(1), Material: matteWhite},
			{Object: "wall", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{X: 1.5}).Mul(math3d.RotateY(-math.Pi / 2)), Material: matteWhite},
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1}, Color: math3d.Vec3One(), Intensity: 20}},
	}
	o := CameraRenderOptions{Width: 8, Height: 8, Samples: 16, Bounces: 1}
	want := renderPaths(t, scene, floorCamera(), o)
	if !(meanLuminance(want) > 0.1) {
		t.Fatalf("the wall lights the floor by %v only", meanLuminance(want))
	}
	o.ClampDirect = 0.01
	assertImagesBitIdentical(t, want, renderPaths(t, scene, floorCamera(), o))

	scene.Meshes = scene.Meshes[:1]
	scene.Lights[0].Direction = math3d.Vec3{Z: -1}
	o.ClampDirect = 0.5
	for i, c := range renderPaths(t, scene, floorCamera(), o).Pix {
		if !(relErr(luminance(c), 0.5) <= 1e-4) {
			t.Fatalf("sunlit pixel %d has luminance %v, want ClampDirect's 0.5", i, luminance(c))
		}
	}
}

// TestRefractionPdf checks that refractionPdf integrates over the far hemisphere to the share of sampled microfacets that refract into it.
func TestRefractionPdf(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: 0.4, Z: 1}.Norm()
	for _, eta := range []float32{1.5, 1 / 1.5} {
		rng := newTexelRNG(1, 2, 3, 4)
		var sum, refracted float64
		const count = 400000
		for range count {
			l := sampleCosineHemisphere(math3d.Vec3{Z: -1}, rng.float32(), rng.float32())
			if pdf, _ := refractionPdf(n, v, l, 0.3, eta); l.Z < 0 && !math.IsInf(float64(pdf), 0) {
				sum += float64(pdf / (-l.Z * invPi))
			}
			h := sampleGGXVisibleNormal(n, v, 0.3, rng.float32(), rng.float32())
			if l, ok := refractDir(v, h, 1/eta); ok && l.Z < 0 {
				refracted++
			}
		}
		if got, want := sum/count, refracted/count; !(math.Abs(got/want-1) <= 0.02) {
			t.Errorf("eta %v: density integrates to %v, want %v", eta, got, want)
		}
	}
}

func TestFilterGlossy(t *testing.T) {
	ps := pathState{lightPaths: &lightPaths{limits: [bounceKinds]int{9, 9, 9}, filterGlossy: 1}, minPdf: float32(math.Inf(1))}
	mirror := &Material{Metallic: 1}
	ps.advance(glossyBounce, false, 5000)
	if ps.widen(mirror) != mirror {
		t.Error("a mirror bounce widened the next lobe")
	}
	ps.advance(diffuseBounce, false, 0.2)
	want := float32(math.Sqrt(0.5 * math.Sqrt(0.8)))
	if got := ps.widen(mirror); !(relErr(got.Roughness, want) <= 1e-5) || mirror.Roughness != 0 {
		t.Errorf("roughness after a diffuse bounce = %v, want %v on a copy", got.Roughness, want)
	}
	ps.advance(glossyBounce, true, 5000)
	if got := ps.widen(&Material{Roughness: 0.9}); got.Roughness != 0.9 || !(relErr(got.ClearcoatRoughness, want) <= 1e-5) {
		t.Errorf("a rough lobe became %v with coat %v", got.Roughness, got.ClearcoatRoughness)
	}

	// What the camera sees in a polished ball keeps its sharpness.
	ball := &Scene{
		Meshes: []StaticMesh{{Object: "ball", Mesh: unitSphere(t), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.1}}},
		Sky:    Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{Z: 1}, Horizon: math3d.Vec3One(), Ground: math3d.Vec3{X: 1}},
	}
	o := CameraRenderOptions{Width: 16, Height: 16, Samples: 4}
	plain := renderPaths(t, ball, frontCamera(), o)
	o.FilterGlossy = 1
	assertImagesBitIdentical(t, plain, renderPaths(t, ball, frontCamera(), o))

	// The lamp's reflection in the ball lights the floor with less noise.
	noise := func(filter float32) (variance, mean float64) {
		o := CameraRenderOptions{Width: 32, Height: 32, Samples: 16, Bounces: 2, FilterGlossy: filter, ClampIndirect: float32(math.Inf(1)), ClampDirect: float32(math.Inf(1))}
		a := renderPaths(t, fireflyScene(t), floorCamera(), o)
		o.Seed = 2
		b := renderPaths(t, fireflyScene(t), floorCamera(), o)
		for i := range a.Pix {
			d := float64(luminance(a.Pix[i]) - luminance(b.Pix[i]))
			variance += d * d / float64(2*len(a.Pix))
		}
		return variance, meanLuminance(a)
	}
	v0, m0 := noise(0)
	v1, m1 := noise(1)
	t.Logf("variance %.5f unfiltered, %.5f filtered; means %.4f and %.4f", v0, v1, m0, m1)
	if !(v1 < 0.5*v0) {
		t.Errorf("FilterGlossy leaves variance %v of %v", v1, v0)
	}
}

func TestCausticToggles(t *testing.T) {
	t.Run("refractive", func(t *testing.T) {
		// A slab of glass covers the lamp, so light reaches the floor only by refraction.
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite},
				{Object: "slab", Mesh: closedBoxMesh(30, 30, 0.05), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}},
				{Object: "lamp", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: 2}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One()}},
			},
		}
		o := CameraRenderOptions{Width: 8, Height: 8, Samples: 32, Bounces: 5}
		if m := meanLuminance(renderPaths(t, scene, floorCamera(), o)); !(m > 0.2) {
			t.Fatalf("the floor under glass has luminance %v only", m)
		}
		o.DisableReflectiveCaustics = true
		if m := meanLuminance(renderPaths(t, scene, floorCamera(), o)); !(m > 0.2) {
			t.Errorf("DisableReflectiveCaustics leaves luminance %v under glass", m)
		}
		o.DisableReflectiveCaustics, o.DisableRefractiveCaustics = false, true
		if m := maxLuminance(renderPaths(t, scene, floorCamera(), o)); m != 0 {
			t.Errorf("DisableRefractiveCaustics leaves luminance %v under glass", m)
		}
		// The camera still sees the lamp through the slab.
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.5}, 1, 1, 0.1, 100)
		cam.LookAt(math3d.Vec3{Z: 2}, math3d.Vec3Up())
		if m := meanLuminance(renderPaths(t, scene, cam, o)); !(m > 0.7) {
			t.Errorf("the lamp seen through the slab has luminance %v", m)
		}
	})
	t.Run("reflective", func(t *testing.T) {
		// A gold wall turns a sun ray that misses the floor onto it; a second gold wall behind the camera is seen by no path.
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(1), Material: matteWhite},
				{Object: "mirror", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{X: 1.5}).Mul(math3d.RotateY(-math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.5}},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: 1}, Color: math3d.Vec3One(), Intensity: 20}},
		}
		o := CameraRenderOptions{Width: 8, Height: 8, Samples: 64, Bounces: 2}
		if m := meanLuminance(renderPaths(t, scene, floorCamera(), o)); !(m > 0.1) {
			t.Fatalf("the mirror lights the floor by %v only", m)
		}
		o.DisableRefractiveCaustics = true
		if m := meanLuminance(renderPaths(t, scene, floorCamera(), o)); !(m > 0.1) {
			t.Errorf("DisableRefractiveCaustics leaves luminance %v from the mirror", m)
		}
		o.DisableReflectiveCaustics = true
		if m := maxLuminance(renderPaths(t, scene, floorCamera(), o)); !(m <= 1e-3) {
			t.Errorf("DisableReflectiveCaustics leaves luminance %v from the mirror", m)
		}
	})
}

// TestEvalMatte checks a surface without its glossy lobes against the diffuse term pbrLobes splits off, and that sheen survives.
func TestEvalMatte(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: 0.5, Z: 1}.Norm()
	m := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.2}, Roughness: 0.05, Metallic: 0.2, Transmission: 0.3, Clearcoat: 0.6, ClearcoatRoughness: 0.1}
	s := newSurface(&m, m.BaseColor, n.Dot(v))
	glossy := s
	s.dropGlossy()
	if s.pSpec != 0 || s.pCoat != 0 || !(relErr(s.pDiffuse+s.pTrans, 1) <= 1e-5) {
		t.Fatalf("lobe probabilities %v %v %v %v", s.pDiffuse, s.pSpec, s.pCoat, s.pTrans)
	}
	for _, l := range []math3d.Vec3{{X: -0.5, Z: 1}, {X: 0.3, Y: 0.8, Z: 0.4}, {X: -0.9, Z: 0.1}} {
		l = l.Norm()
		want, _ := pbrLobes(n, v, l, &glossy.pbr)
		if got := s.evalReflect(n, v, l); !(got.Sub(want).Len() <= 1e-5) {
			t.Errorf("toward %v: %v, want %v", l, got, want)
		}
	}
	bare := s.evalReflect(n, v, n)
	s.pbr.Sheen = render3d.SheenFeature{Color: [3]float32{0, 0, 1}, Roughness: 0.5}
	if got := s.evalReflect(n, v, n); !(got.Z > bare.Z) || !(got.X <= bare.X) {
		t.Errorf("with blue sheen %v, without %v", got, bare)
	}
}

// TestLightPathsDeterministic checks that a render with every setting on does not depend on Workers and that a sample plan replays it.
func TestLightPathsDeterministic(t *testing.T) {
	o := allLightPaths(CameraRenderOptions{Width: 40, Height: 30, Samples: 32, Workers: 1, AdaptiveError: 0.1})
	one := renderPaths(t, alphaCornerScene(), cornerCamera(), o)
	o.Workers = 8
	eight := renderPaths(t, alphaCornerScene(), cornerCamera(), o)
	assertImagesBitIdentical(t, one, eight)
	if !slices.Equal(one.SamplePlan.Counts, eight.SamplePlan.Counts) {
		t.Error("adaptive sample counts depend on Workers")
	}
	o.AdaptiveError, o.SamplePlan = 0, one.SamplePlan
	assertImagesBitIdentical(t, one, renderPaths(t, alphaCornerScene(), cornerCamera(), o))
}

func TestLightPathsGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	all := allLightPaths(CameraRenderOptions{Width: 40, Height: 30, Samples: 4})
	noAlpha := all
	noAlpha.TransparentBounces = 0
	matte := noAlpha
	matte.DisableReflectiveCaustics = true
	for name, o := range map[string]CameraRenderOptions{"all": all, "unlimited alpha": noAlpha, "no reflective caustics": matte} {
		cpu := renderPaths(t, alphaCornerScene(), cornerCamera(), o)
		for _, mode := range [][2]bool{{false, false}, {true, false}, {true, true}} {
			o.Hardware, o.HardwareShadows, o.HardwareShading = hw, mode[0], mode[1]
			img := renderPaths(t, alphaCornerScene(), cornerCamera(), o)
			var total, delta float32
			for i, c := range cpu.Pix {
				total += c.Len()
				delta += c.Sub(img.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.01*total) {
				t.Errorf("%s, shadows %t, shading %t: radiance differs by %v of %v", name, mode[0], mode[1], delta, total)
			}
			if hostLit := name != "unlimited alpha"; mode[1] && hostLit != (img.HardwareLightSamples == 0) {
				t.Errorf("%s: %d light samples shaded on the GPU", name, img.HardwareLightSamples)
			}
		}
	}
}

// TestExhaustedEmittersSeeShapedLightsWithTransmissiveShadows aims an exhausted reflection straight at a sphere light and at an area light with a narrowed Spread in a scene with glass off to the side: the straight-through-glass gathering TransmissiveShadows switches to must collect them as emittersAlong does, both on a ray light sampling could have drawn and on one it could not (pdf 0).
func TestExhaustedEmittersSeeShapedLightsWithTransmissiveShadows(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite},
			{Object: "pane", Mesh: closedBoxMesh(0.5, 0.5, 0.05), World: math3d.Translate(math3d.Vec3{X: 3, Y: 3, Z: 0.7}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -1.2, Z: 1.5}, Color: math3d.Vec3One(), Intensity: 4, Radius: 0.3},
			{Kind: LightArea, Position: math3d.Vec3{X: 1.2, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Width: 1.5, Height: 1.5, Color: math3d.Vec3One(), Intensity: 4, Spread: math3d.DegToRad(100)},
		},
	}
	rt := pathTracer(scene)
	rt.paths = &lightPaths{sampledEmitters: true}
	origin := math3d.Vec3{Z: 0.01}
	for i, l := range scene.Lights {
		r := Ray{Origin: origin, Dir: l.Position.Sub(origin).Norm()}
		for _, pdf := range []float32{0.3, 0} {
			rt.transmissiveShadows = false
			want, _ := rt.exhaustedEmitters(r, pdf, nil, &linkPath{}, nil, nil)
			rt.transmissiveShadows = true
			got, _ := rt.exhaustedEmitters(r, pdf, nil, &linkPath{}, nil, nil)
			if !(luminance(want) > 0) || !(math.Abs(float64(luminance(got)/luminance(want))-1) <= 1e-4) {
				t.Errorf("light %d, pdf %v: with TransmissiveShadows %v, without %v", i, pdf, got, want)
			}
		}
	}
}

// TestSphereLightsAreSampledEmitters checks that a scene lit only by a sphere light still has exhausted rays collect emitters: directLight weighs the sphere against BSDF sampling as it does an area light.
func TestSphereLightsAreSampledEmitters(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "floor", Mesh: cameraQuad(4), Material: matteWhite}},
		Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Z: 1.5}, Color: math3d.Vec3One(), Intensity: 4, Radius: 0.3}},
	}
	rt := pathTracer(scene)
	if p := rt.newLightPaths(&CameraRenderOptions{Bounces: 4, DiffuseBounces: 1}); p == nil || !p.sampledEmitters {
		t.Fatalf("light paths %+v do not collect a sphere light on exhausted rays", p)
	}
	scene.Lights[0].Radius = 0
	if p := pathTracer(scene).newLightPaths(&CameraRenderOptions{Bounces: 4, DiffuseBounces: 1}); p == nil || p.sampledEmitters {
		t.Fatalf("light paths %+v collect emitters for a point light without a radius", p)
	}
}
