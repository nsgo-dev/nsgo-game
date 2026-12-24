package lightbake

import (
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

// fogBox returns a white fog box of the given size around the origin.
func fogBox(x, y, z, density float32) render3d.FogVolume {
	return render3d.FogVolume{Transform: math3d.Scale(math3d.Vec3{X: x, Y: y, Z: z}), Density: density, Color: [3]float32{1, 1, 1}}
}

// smokeGrid returns an uneven density grid with empty voxels, hot along one side.
func smokeGrid() *render3d.FogVolumeDensityGrid {
	g := &render3d.FogVolumeDensityGrid{NX: 6, NY: 5, NZ: 4}
	for i := range 6 * 5 * 4 {
		g.Density = append(g.Density, max(float32(i*37%11)/8-0.3, 0))
		g.Temperature = append(g.Temperature, float32(i%6)/5)
	}
	return g
}

func renderVolumes(t *testing.T, scene *Scene, cam *scene3d.Camera, o CameraRenderOptions) *CameraImage {
	t.Helper()
	if o.Volumes == nil {
		o.Volumes = &VolumeOptions{}
	}
	img, err := renderSceneCamera(scene, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestVolumeTracking checks drawn collisions and transmittances against the optical depth integrated numerically, for every way extinction can vary and for rays in both directions along it.
func TestVolumeTracking(t *testing.T) {
	falloff := fogBox(2, 1, 2, 3)
	falloff.HeightFalloff = 2
	steep := fogBox(2, 1, 2, 50)
	steep.HeightFalloff = 200
	faded := fogBox(2, 2, 2, 1.5)
	faded.Shape, faded.EdgeFade, faded.HeightFalloff = render3d.FogEllipsoid, 0.6, 0.5
	turned := fogBox(1, 2, 1, 1)
	turned.Shape, turned.Transform = render3d.FogCylinder, math3d.RotateX(0.7).Mul(turned.Transform)
	smoke := fogBox(3, 2, 2, 1.8)
	smoke.DensityVolume = &render3d.FogVolumeDensity{Grid: smokeGrid()}
	const n = 40000
	for _, c := range []struct {
		name string
		v    render3d.FogVolume
	}{{"even", fogBox(2, 2, 2, 0.8)}, {"falloff", falloff}, {"steep falloff", steep}, {"faded", faded}, {"turned", turned}, {"smoke", smoke}} {
		set, err := newMediaSet([]render3d.FogVolume{c.v}, VolumeOptions{Bounces: 1})
		if err != nil {
			t.Fatal(err)
		}
		m := &set.media[0]
		for i, dir := range []math3d.Vec3{{Y: -1}, {Y: 1}, {X: 1}, math3d.Vec3{X: 0.3, Y: -0.5, Z: 0.2}.Norm()} {
			r := Ray{Origin: dir.Scale(-3).Add(math3d.Vec3{X: 0.05, Y: 0.1, Z: 0.05}), Dir: dir}
			span, ok := m.span(r, 100)
			if !ok {
				t.Fatalf("%s: ray %d misses", c.name, i)
			}
			for _, part := range []float32{0.3, 1} {
				tMax := span.t0 + (span.t1-span.t0)*part
				const steps = 20000
				var depth float64
				for k := range steps {
					depth += float64(m.vol.Extinction(span.at(span.t0 + (tMax-span.t0)*(float32(k)+0.5)/steps)))
				}
				want := math.Exp(-depth * float64(tMax-span.t0) / steps)
				rng := newTexelRNG(1, uint64(i), 2, 3)
				var passed, passing float64
				for range n {
					if at, hit := m.collide(r, 100, &rng); !hit || at > tMax {
						passed++
					}
					passing += float64(m.transmittance(r, tMax, &rng))
				}
				// Five standard errors of a yes-or-no draw, which varies the most.
				tol := 5*math.Sqrt(want*(1-want)/n) + 1e-3
				if !(math.Abs(passed/n-want) <= tol) || !(math.Abs(passing/n-want) <= tol) {
					t.Errorf("%s: ray %d passes %.2f of the volume with probability %.4f and transmittance %.4f, want %.4f", c.name, i, part, passed/n, passing/n, want)
				}
			}
		}
	}
}

// TestVolumeDimsBackground checks the transmittance exp(-density * length) of a box before a constant background.
func TestVolumeDimsBackground(t *testing.T) {
	box := fogBox(4, 4, 1.5, 0.9)
	box.Color = [3]float32{}
	sky := math3d.Vec3{X: 0.2, Y: 0.6, Z: 3}
	scene := &Scene{Sky: Sky{Enabled: true, SolidColor: sky}, volumes: []render3d.FogVolume{box}}
	img := renderVolumes(t, scene, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 64})
	want := sky.Scale(float32(math.Exp(-0.9 * 1.5)))
	if got := meanPix(img); !(relErr(got.X, want.X) <= 0.02) || !(relErr(got.Z, want.Z) <= 0.02) {
		t.Errorf("background through fog is %v, want %v", got, want)
	}
}

// TestVolumeWhiteFurnace checks that fog that absorbs nothing disappears under uniform light, however often light scatters in it, and that a white surface inside stays white.
func TestVolumeWhiteFurnace(t *testing.T) {
	white := Sky{Enabled: true, SolidColor: math3d.Vec3One()}
	inside := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.01, 100)
	for _, g := range []float32{0, 0.7} {
		fog := fogBox(8, 8, 8, 1)
		fog.Shape, fog.Anisotropy = render3d.FogEllipsoid, g
		scene := &Scene{Sky: white, volumes: []render3d.FogVolume{fog}}
		o := CameraRenderOptions{Width: 16, Height: 16, Samples: 4, Volumes: &VolumeOptions{Bounces: MaxVolumeBounces}}
		for i, p := range renderVolumes(t, scene, inside, o).Pix {
			if !(absVec(p.Sub(math3d.Vec3One())) <= 1e-3) {
				t.Fatalf("g %v: pixel %d is %v under uniform light, want 1", g, i, p)
			}
		}
		o.Volumes = &VolumeOptions{Bounces: 1}
		if p := meanPix(renderVolumes(t, scene, inside, o)); !(p.X <= 0.7) {
			t.Errorf("g %v: one bounce already gives %v", g, p)
		}
	}
	ball := &Scene{Sky: white, Meshes: []StaticMesh{{Mesh: unitSphere(t), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1}}}}
	o := CameraRenderOptions{Width: 24, Height: 24, Samples: 32, Bounces: MaxCameraBounces, Volumes: &VolumeOptions{Bounces: MaxVolumeBounces}}
	bare := meanPix(renderVolumes(t, ball, frontCamera(), o)).Y
	ball.volumes = []render3d.FogVolume{fogBox(4, 4, 4, 0.7)}
	if fogged := meanPix(renderVolumes(t, ball, frontCamera(), o)).Y; !(relErr(fogged, bare) <= 0.02) {
		t.Errorf("a white ball under uniform light is %v in fog, %v without", fogged, bare)
	}
}

// TestVolumeGlow checks the radiance deep inside a glowing medium, the sum of what it emits and scatters on, and that overlapping media glow and absorb by their shares.
func TestVolumeGlow(t *testing.T) {
	deep := fogBox(40, 40, 40, 1)
	deep.Color, deep.Emission = [3]float32{0.5, 0.2, 0}, [3]float32{0.3, 0.4, 0.5}
	inside := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.01, 100)
	got := meanPix(renderVolumes(t, &Scene{volumes: []render3d.FogVolume{deep}}, inside, CameraRenderOptions{Width: 32, Height: 32, Samples: 32, Volumes: &VolumeOptions{Bounces: 64}}))
	if !(relErr(got.X, 0.6) <= 0.02) || !(relErr(got.Y, 0.5) <= 0.02) || !(relErr(got.Z, 0.5) <= 0.02) {
		t.Errorf("deep inside glowing fog it is %v, want emission / (1 - albedo) = {0.6 0.5 0.5}", got)
	}
	red, blue := fogBox(4, 4, 1, 0.5), fogBox(4, 4, 1, 1.5)
	red.Color, red.Emission = [3]float32{}, [3]float32{1, 0, 0}
	blue.Color, blue.Emission = [3]float32{}, [3]float32{0, 0, 1}
	got = meanPix(renderVolumes(t, &Scene{volumes: []render3d.FogVolume{red, blue}}, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 64}))
	opacity := float32(1 - math.Exp(-2))
	if !(relErr(got.X, opacity/4) <= 0.03) || !(relErr(got.Z, opacity*3/4) <= 0.02) {
		t.Errorf("overlapping fogs glow %v, want red %v and blue %v", got, opacity/4, opacity*3/4)
	}
}

// TestVolumeSteepFalloff checks that light drawn to stop at once does so at the start of the ray, also down a falloff too steep for a float.
func TestVolumeSteepFalloff(t *testing.T) {
	fog := fogBox(2, 1, 2, 1)
	fog.HeightFalloff = 2000
	set, err := newMediaSet([]render3d.FogVolume{fog}, VolumeOptions{Bounces: 1})
	if err != nil {
		t.Fatal(err)
	}
	m := &set.media[0]
	span, ok := m.span(Ray{Origin: math3d.Vec3{Y: 2}, Dir: math3d.Vec3{Y: -1}}, 100)
	if !ok {
		t.Fatal("the ray misses")
	}
	for _, target := range []float64{0, 1e-300, 1e-7} {
		if depth, reach := m.closedDepth(&span, target); !(depth > target) || !(reach >= 0 && reach <= 1) {
			t.Errorf("a depth of %v of %v is reached at %v, want it within 0..1", target, depth, reach)
		}
	}
}

// TestVolumeInTintedGlass checks that glass absorbs the light of fog inside it over the way from each particle.
func TestVolumeInTintedGlass(t *testing.T) {
	box, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	const sigma, length = 0.8, 1.5
	fog := fogBox(4, 4, length-0.002, sigma)
	fog.Color, fog.Emission = [3]float32{}, [3]float32{1, 1, 1}
	scene := &Scene{
		Meshes:  []StaticMesh{{Mesh: box, World: math3d.Scale(math3d.Vec3{X: 5, Y: 5, Z: length}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1, AttenuationDistance: 1, AttenuationColor: math3d.Vec3{X: 0.25, Y: 1, Z: 1}}}},
		volumes: []render3d.FogVolume{fog},
	}
	got := meanPix(renderVolumes(t, scene, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 64, Bounces: 3}))
	absorb := math.Log(4)
	want := float32(sigma / (sigma + absorb) * (1 - math.Exp(-(sigma+absorb)*length)) / (1 - math.Exp(-sigma*length)))
	if !(got.Y > 0.1) || !(relErr(got.X/got.Y, want) <= 0.02) {
		t.Errorf("glass passes %v of the light of fog of radiance %v inside it, want %v", got.X/got.Y, got.Y, want)
	}
}

// TestVolumeFireRadiance checks the light of an evenly burning box, alone and dimmed by its own smoke.
func TestVolumeFireRadiance(t *testing.T) {
	grid := &render3d.FogVolumeDensityGrid{NX: 4, NY: 4, NZ: 4, Density: slices.Repeat([]float32{1}, 64), Temperature: slices.Repeat([]float32{1}, 64)}
	for _, density := range []float64{0, 0.9} {
		v := fogBox(4, 4, 1.5, float32(density))
		v.Color = [3]float32{}
		v.DensityVolume = &render3d.FogVolumeDensity{Grid: grid, Fire: &render3d.FogVolumeFire{Ignition: 0.5, Intensity: 2, EmissionRamp: [][3]float32{{1, 0.5, 0.1}, {1, 0.5, 0.1}}}}
		got := meanPix(renderVolumes(t, &Scene{volumes: []render3d.FogVolume{v}}, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 32}))
		want := float32(2 * 1.5)
		if density > 0 {
			want = float32(2 * (1 - math.Exp(-density*1.5)) / density)
		}
		if !(relErr(got.X, want) <= 0.02) || !(relErr(got.Y, want/2) <= 0.02) {
			t.Errorf("density %v: fire of depth 1.5 shines %v, want %v in red", density, got, want)
		}
	}
}

// TestVolumeSingleScattering checks light a sun behind or before a slab scatters once toward the camera, for forward and backward phase functions.
func TestVolumeSingleScattering(t *testing.T) {
	const sigma, length, intensity = 0.8, 1.25, 5.0
	for _, c := range []struct {
		dir  math3d.Vec3
		cos  float64
		path float64
	}{
		{math3d.Vec3{Z: -1}, -1, (1 - math.Exp(-2*sigma*length)) / 2},
		{math3d.Vec3{Z: 1}, 1, sigma * length * math.Exp(-sigma*length)},
	} {
		for _, g := range []float64{-0.5, 0, 0.5} {
			fog := fogBox(4, 4, length, sigma)
			fog.Anisotropy, fog.Color = float32(g), [3]float32{0.5, 1, 1}
			scene := &Scene{volumes: []render3d.FogVolume{fog}, Lights: []StaticLight{{Kind: LightDirectional, Direction: c.dir, Color: math3d.Vec3One(), Intensity: intensity}}}
			phase := (1 - g*g) / math.Pow(1+g*g-2*g*c.cos, 1.5) / (4 * math.Pi)
			want := float32(intensity * phase * c.path)
			for _, direct := range []bool{false, true} {
				got := meanPix(renderVolumes(t, scene, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 64, DirectOnly: direct, Volumes: &VolumeOptions{Bounces: 1}}))
				if !(relErr(got.Y, want) <= 0.02) || !(relErr(got.X, want/2) <= 0.02) {
					t.Errorf("sun along %v, g %v, direct %v: fog scatters %v, want %v", c.dir, g, direct, got, want)
				}
			}
		}
	}
}

// TestVolumeLightSamplingMatchesPhaseSampling checks lights with an extent: sampling them alone, as DirectOnly does, and weighting that against the directions the phase function draws must agree, also when shadow flags make the tracer gather emitters separately.
func TestVolumeLightSamplingMatchesPhaseSampling(t *testing.T) {
	// Both shine from behind the fog, where the forward phase function is about as likely to draw a direction as the light is: the area light unseen by the camera, the panel out of its view. The panel is far enough from the fog that no sample of it reaches maxSampleClamp, which bounds light sampling on its own only.
	area := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: -1.2}, Direction: math3d.Vec3{Z: 1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 2, Color: math3d.Vec3One(), Intensity: 4}
	panel := StaticMesh{Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Y: 4.1, Z: -2}), Material: Material{Emissive: math3d.Vec3{X: 2, Y: 2, Z: 2}}}
	flagged := StaticMesh{Mesh: cameraQuad(0.1), World: math3d.Translate(math3d.Vec3{X: 50}), Material: Material{shadow: render3d.ShadowOff}}
	// A glowing sphere, which phase-sampled rays also hit, and more local lights than lightTreeThreshold, of which the light tree picks one per particle and weighs the ones phase-sampled rays reach by the particle's own context.
	sphere := StaticLight{Kind: LightPoint, Position: math3d.Vec3{Y: 0.4, Z: -1.6}, Radius: 0.5, Color: math3d.Vec3One(), Intensity: 4}
	var many []StaticLight
	for i := range lightTreeThreshold + 4 {
		l := area
		l.Position.X += 0.3 * float32(i-6)
		l.Width, l.Height, l.Intensity = 0.6, 0.6, 2
		many = append(many, l)
	}
	for _, c := range []struct {
		name  string
		scene Scene
	}{
		{"area light", Scene{Lights: []StaticLight{area}}},
		{"emissive surface", Scene{Meshes: []StaticMesh{panel}}},
		{"both, flagged", Scene{Lights: []StaticLight{area}, Meshes: []StaticMesh{panel, flagged}}},
		{"sphere light", Scene{Lights: []StaticLight{sphere}}},
		{"light tree", Scene{Lights: many}},
	} {
		fog := fogBox(4, 4, 1, 1)
		fog.Anisotropy, fog.EdgeFade = 0.6, 0.3
		c.scene.volumes = []render3d.FogVolume{fog}
		o := CameraRenderOptions{Width: 32, Height: 32, Samples: 256, Bounces: 1, Volumes: &VolumeOptions{Bounces: 1}}
		both := meanPix(renderVolumes(t, &c.scene, frontCamera(), o)).Y
		o.DirectOnly = true
		lights := meanPix(renderVolumes(t, &c.scene, frontCamera(), o)).Y
		t.Logf("%s: %v with multiple importance sampling, %v from sampling lights alone", c.name, both, lights)
		if !(lights > 0.01) || !(relErr(both, lights) <= 0.03) {
			t.Errorf("%s: %v with multiple importance sampling, %v from sampling lights alone", c.name, both, lights)
		}
	}
}

// TestVolumeShadowsSky checks the sky's light on a surface at the bottom of a black slab, the exponential integral over the slant through it, with the sky gathered directly and by a bounce.
func TestVolumeShadowsSky(t *testing.T) {
	const depth = 0.6
	fog := fogBox(400, 400, 1, depth)
	fog.Color = [3]float32{}
	scene := &Scene{
		Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		Meshes: []StaticMesh{{Mesh: cameraQuad(300), World: math3d.Translate(math3d.Vec3{Z: -0.5}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1}}},
	}
	var slant float64
	const steps = 10000
	for k := range steps {
		cos := (float64(k) + 0.5) / steps
		slant += 2 * cos * math.Exp(-depth/cos) / steps
	}
	want := float32(slant * math.Exp(-depth))
	for _, direct := range []bool{true, false} {
		o := CameraRenderOptions{Width: 32, Height: 32, Samples: 64, Bounces: 1, DirectOnly: direct}
		scene.volumes = nil
		clear := meanPix(renderVolumes(t, scene, frontCamera(), o)).Y
		scene.volumes = []render3d.FogVolume{fog}
		if got := meanPix(renderVolumes(t, scene, frontCamera(), o)).Y / clear; !(relErr(got, want) <= 0.03) {
			t.Errorf("direct %v: fog leaves %v of the sky's light, want %v", direct, got, want)
		}
	}
}

// TestVolumeFilmBehindFog puts fog between the camera and a shadow catcher or a holdout. What the fog scatters covers the image and what it lets through reaches the surface, so where the catcher is lit, or the holdout is, the alpha is what the fog scatters, and where the ball shades the catcher, which gets no light at all, it stays 1 however much light the fog in front scatters: the catcher's two renders start at its surface.
func TestVolumeFilmBehindFog(t *testing.T) {
	const density, depth = 0.5, 1.5
	fog := fogBox(8, 8, depth, density)
	fog.Transform = math3d.Translate(math3d.Vec3{Z: 3.25}).Mul(fog.Transform)
	const w, h = 16, 8
	render := func(f scenemodel.RayFlags, volumes ...render3d.FogVolume) *CameraImage {
		scene := flag(t, catcherScene(t, false), "ground", f)
		// A ball of radius 0.7, whose shadow spans whole pixels beside it.
		scene.Meshes[slices.IndexFunc(scene.Meshes, func(m StaticMesh) bool { return m.Object == "ball" })].World = math3d.Translate(math3d.Vec3{X: -1, Z: 1}).Mul(math3d.Scale(math3d.Vec3One().Scale(1.4)))
		scene.volumes = volumes
		return renderVolumes(t, scene, wideCamera(), CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true})
	}
	scattered := 1 - float32(math.Exp(-density*depth))
	catcher := scenemodel.RayFlags{ShadowCatcher: true}
	bare, foggy := render(catcher), render(catcher, fog)
	var lit, sum float32
	shaded := 0
	for i, a := range bare.Alpha {
		if math.IsNaN(float64(a)) {
			t.Fatalf("pixel %d: alpha is NaN without fog", i)
		}
		switch {
		case a > 0.99:
			// The ball, left of x = -0.3, or its shadow.
			if !(foggy.Alpha[i] >= 0.97) {
				t.Errorf("pixel %d: alpha %v behind fog where the catcher gets no light, want 1", i, foggy.Alpha[i])
			}
			if i%w >= 7 {
				shaded++
			}
		case a < 0.01:
			lit++
			sum += foggy.Alpha[i]
		}
	}
	if shaded < 4 || !(lit >= 20) {
		t.Fatalf("%d pixels of the ball's shadow and %v of lit catcher", shaded, lit)
	}
	if got := sum / lit; !(absDiff32(got, scattered) <= 0.04) {
		t.Errorf("lit catcher behind fog has alpha %v on average, want the %v the fog scatters", got, scattered)
	}
	hole := render(scenemodel.RayFlags{Holdout: true}, fog)
	sum = 0
	for y := range h {
		for x := 3 * w / 4; x < w; x++ {
			sum += hole.Alpha[y*w+x]
		}
	}
	if got := sum / float32(h*w/4); !(absDiff32(got, scattered) <= 0.04) {
		t.Errorf("holdout behind fog has alpha %v on average, want the %v the fog scatters", got, scattered)
	}
}

// TestVolumeDimsCaustics checks that caustic photons lose what the volumes between the sun and where they land absorb.
func TestVolumeDimsCaustics(t *testing.T) {
	box, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	fog := fogBox(20, 4, 20, 0.5)
	fog.Color, fog.Transform = [3]float32{}, math3d.Translate(math3d.Vec3{Y: 2}).Mul(fog.Transform)
	scene := &Scene{
		Meshes: []StaticMesh{
			{Mesh: cameraQuad(5), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
			{Mesh: box, World: math3d.Translate(math3d.Vec3{Y: 1}).Mul(math3d.Scale(math3d.Vec3{X: 1, Y: 0.2, Z: 1})), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}},
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
	}
	// The camera looks at the floor from below the glass, inside the fog.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1, Y: 0.5}, math3d.DegToRad(10), 1, 0.01, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	o := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, DirectOnly: true, Caustics: &CausticsOptions{Photons: 40000, GatherRadius: 0.1}}
	clear := meanPix(renderVolumes(t, scene, cam, o)).Y
	scene.volumes = []render3d.FogVolume{fog}
	got := meanPix(renderVolumes(t, scene, cam, o)).Y / clear
	want := float32(math.Exp(-0.5 * (4 + math.Sqrt(1.25))))
	if !(clear > 0.1) || !(relErr(got, want) <= 0.04) {
		t.Errorf("fog leaves %v of a caustic of radiance %v, want %v", got, clear, want)
	}
}

// fogRoom puts one volume of every kind into scene.
func fogRoom(scene *Scene) *Scene {
	haze := fogBox(4, 2.5, 4, 0.2)
	haze.HeightFalloff, haze.Anisotropy, haze.Transform = 1, 0.4, math3d.Translate(math3d.Vec3{Y: 1.2}).Mul(haze.Transform)
	puff := fogBox(0.8, 0.8, 0.8, 4)
	puff.Shape, puff.EdgeFade, puff.Color, puff.Emission = render3d.FogEllipsoid, 0.5, [3]float32{0.9, 0.6, 0.4}, [3]float32{0, 0.05, 0.1}
	puff.Transform = math3d.Translate(math3d.Vec3{X: -0.2, Y: 0.8}).Mul(puff.Transform)
	fire := fogBox(0.6, 1, 0.6, 3)
	fire.Transform = math3d.Translate(math3d.Vec3{X: 0.6, Y: 0.5, Z: -0.4}).Mul(fire.Transform)
	fire.DensityVolume = &render3d.FogVolumeDensity{Grid: smokeGrid(), Fire: &render3d.FogVolumeFire{Ignition: 0.4, EmissionRamp: [][3]float32{{0, 0, 0}, {4, 2, 0.5}}}}
	scene.volumes = []render3d.FogVolume{haze, puff, fire}
	return scene
}

// TestVolumeDeterminism checks that volumes render the same whatever Workers is and on every run, alone and with every other option, that a sample plan replays, and that the seed changes the noise.
func TestVolumeDeterminism(t *testing.T) {
	base := CameraRenderOptions{Width: 32, Height: 24, Samples: 8, Bounces: 3, Volumes: &VolumeOptions{}}
	for name, change := range map[string]func(o *CameraRenderOptions){
		"plain":    func(o *CameraRenderOptions) {},
		"direct":   func(o *CameraRenderOptions) { o.DirectOnly = true },
		"hair":     func(o *CameraRenderOptions) { o.Hair = &HairOptions{} },
		"adaptive": func(o *CameraRenderOptions) { o.AdaptiveError, o.Samples = 0.3, 32 },
		"glass": func(o *CameraRenderOptions) {
			o.TransmissiveShadows, o.Caustics = true, &CausticsOptions{Photons: 5000}
		},
		"skin":   func(o *CameraRenderOptions) { o.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{} },
		"guided": func(o *CameraRenderOptions) { o.PathGuiding = &PathGuidingOptions{always: true} },
		"lens": func(o *CameraRenderOptions) {
			dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
			o.DepthOfField, o.Filter = &dof, PixelFilterGaussian
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := base
			change(&o)
			scene := cornerScene()
			if o.Hair != nil {
				scene = hairRoom()
				scene.furs[0].shadow = render3d.ShadowOff
			}
			if o.RandomWalkSubsurface != nil {
				scene.Meshes[3].Material = Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.4}, Roughness: 0.5, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 1, 1}, Radius: 0.1}}
			}
			bare := renderVolumes(t, scene, cornerCamera(), o)
			fogRoom(scene)
			render := func(o CameraRenderOptions, workers int) *CameraImage {
				o.Workers = workers
				return renderVolumes(t, scene, cornerCamera(), o)
			}
			one := render(o, 1)
			if slices.Equal(one.Pix, bare.Pix) {
				t.Error("volumes change nothing")
			}
			if !slices.Equal(one.Pix, render(o, 1).Pix) || !slices.Equal(one.Pix, render(o, 7).Pix) {
				t.Error("renders with the same seed differ")
			}
			for i, p := range one.Pix {
				if !isFiniteVec3(p) || !(p.X >= 0) {
					t.Fatalf("pixel %d is %v", i, p)
				}
			}
			if !(o.AdaptiveError <= 0) {
				o.AdaptiveError, o.SamplePlan = 0, one.SamplePlan
				if !slices.Equal(one.Pix, render(o, 3).Pix) {
					t.Error("replaying the sample plan changes the render")
				}
			}
			o.Seed = 9
			if slices.Equal(one.Pix, render(o, 1).Pix) {
				t.Error("another seed gives the same noise")
			}
		})
	}
}

// TestVolumeDefaults checks that the zero options are the documented defaults, that a scene without volumes renders the same with the option on, and one with volumes the same as without them when it is off.
func TestVolumeDefaults(t *testing.T) {
	render := func(scene *Scene, v *VolumeOptions) []math3d.Vec3 {
		t.Helper()
		img, err := renderSceneCamera(scene, cornerCamera(), CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Volumes: v})
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	if !slices.Equal(render(fogRoom(cornerScene()), &VolumeOptions{}), render(fogRoom(cornerScene()), &VolumeOptions{Bounces: DefaultVolumeBounces})) {
		t.Error("zero options differ from the explicit defaults")
	}
	bare := render(cornerScene(), nil)
	if !slices.Equal(bare, render(cornerScene(), &VolumeOptions{})) {
		t.Error("volume options change a scene without volumes")
	}
	if !slices.Equal(bare, render(fogRoom(cornerScene()), nil)) {
		t.Error("volumes change a render that does not ask for them")
	}
	clear := cornerScene()
	clear.volumes = []render3d.FogVolume{fogBox(1, 1, 1, 0)}
	if !slices.Equal(bare, render(clear, &VolumeOptions{})) {
		t.Error("a volume without density changes the render")
	}
}

func TestVolumeValidation(t *testing.T) {
	for _, n := range []int{-1, MaxVolumeBounces + 1} {
		_, err := renderSceneCamera(&Scene{}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1, Volumes: &VolumeOptions{Bounces: n}})
		if err == nil || !strings.HasPrefix(err.Error(), "lightbake: volume bounces") {
			t.Errorf("%d bounces: error %v", n, err)
		}
	}
	_, err := renderSceneCamera(&Scene{volumes: []render3d.FogVolume{fogBox(1, 0, 1, 1)}}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1, Volumes: &VolumeOptions{}})
	if err == nil {
		t.Error("a flat volume is accepted")
	}
}

// TestVolumesRejectPasses checks that Passes and LightGroups, which do not record the light volumes scatter, are an error with volumes to trace and only then.
func TestVolumesRejectPasses(t *testing.T) {
	for _, o := range []CameraRenderOptions{{Passes: PassDiffuse}, {LightGroups: &CameraLightGroups{{Name: "lamp", Objects: []string{"lamp"}}}}} {
		o.Width, o.Height, o.Samples, o.Volumes = 4, 4, 1, &VolumeOptions{}
		if _, err := renderSceneCamera(fogRoom(cornerScene()), cornerCamera(), o); err == nil || !strings.Contains(err.Error(), "Volumes") {
			t.Errorf("passes %v, light groups %v with volumes: error %v", o.Passes, o.LightGroups != nil, err)
		}
		if _, err := renderSceneCamera(cornerScene(), cornerCamera(), o); err != nil {
			t.Errorf("passes %v, light groups %v without volumes: %v", o.Passes, o.LightGroups != nil, err)
		}
	}
}

// TestVolumeExtremeDensity checks that a density far past opaque neither stalls a render nor lets light through.
func TestVolumeExtremeDensity(t *testing.T) {
	smoke := fogBox(4, 4, 1, 1e30)
	smoke.Color = [3]float32{}
	smoke.DensityVolume = &render3d.FogVolumeDensity{Grid: smokeGrid()}
	scene := &Scene{Sky: Sky{Enabled: true, SolidColor: math3d.Vec3One()}, volumes: []render3d.FogVolume{smoke}}
	if got := meanPix(renderVolumes(t, scene, frontCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 4})); !(got.X <= 0.05) {
		t.Errorf("%v of the sky shows through opaque smoke", got.X)
	}
}

// TestVolumesRenderOnCPU checks that a scene with volumes falls back to the CPU with every GPU option set and renders the same.
func TestVolumesRenderOnCPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	o := CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Volumes: &VolumeOptions{}}
	cpu := renderVolumes(t, fogRoom(cornerScene()), cornerCamera(), o)
	o.Hardware, o.GPUDevice, o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = hw, hw.Device(), true, true, true
	img := renderVolumes(t, fogRoom(cornerScene()), cornerCamera(), o)
	if img.HardwareReadbacks != 0 || !slices.Equal(img.Pix, cpu.Pix) {
		t.Errorf("volumes with the GPU options make %d readbacks, same picture: %v", img.HardwareReadbacks, slices.Equal(img.Pix, cpu.Pix))
	}
	o.GPUDevice, o.HardwareRayQuery = nil, false
	if bare := renderVolumes(t, cornerScene(), cornerCamera(), o); bare.HardwareReadbacks == 0 {
		t.Error("a scene without volumes no longer uses the GPU when they are asked for")
	}
}
