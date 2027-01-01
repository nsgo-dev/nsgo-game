package lightbake

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// cubeSky is a sky from a cubemap of face size size whose texel centers radiate what f returns for their direction.
func cubeSky(size int, f func(dir math3d.Vec3) float32) Sky {
	cm, err := render3d.NewHDRCubemap(size)
	if err != nil {
		panic(err)
	}
	for face := range 6 {
		for i := range cm.Faces[face] {
			dir := cubeDirection(face, (float64(i%size)+0.5)/float64(size), (float64(i/size)+0.5)/float64(size))
			l := f(dir)
			cm.Faces[face][i] = [3]float32{l, l, 0.8 * l}
		}
	}
	return Sky{Enabled: true, Cubemap: cm}
}

// sunSky is an even sky of radiance 0.2 with one texel of radiance sun on a 32-texel face, 0.004 sr of the hemisphere in front of cameraQuad, about 30 degrees off its normal.
func sunSky(sun float32) Sky {
	s := cubeSky(32, func(math3d.Vec3) float32 { return 0.2 })
	face, u, v, _ := cubemapFace(math3d.Vec3{X: 0.4, Y: 0.4, Z: 1})
	s.Cubemap.Faces[face][int(v*32)*32+int(u*32)] = [3]float32{sun, sun, sun}
	return s
}

// softSunSky is a dim sky with a wide bright spot that stays below the clamp on light gathered after a diffuse bounce, so renders with and without environment sampling must agree.
func softSunSky() Sky {
	toward := math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}.Norm()
	return cubeSky(16, func(dir math3d.Vec3) float32 {
		return 0.3 + 8*float32(math.Exp(30*float64(dir.Dot(toward)-1)))
	})
}

// skyIrradiance integrates the sky's light times the cosine to n over the hemisphere around n, on a grid finer than its texels.
func skyIrradiance(s *Sky, n math3d.Vec3) float64 {
	const size = 128
	var sum float64
	for face := range 6 {
		for y := range size {
			for x := range size {
				a, b := 2*(float64(x)+0.5)/size-1, 2*(float64(y)+0.5)/size-1
				d2 := 1 + a*a + b*b
				dir := cubeDirection(face, (float64(x)+0.5)/size, (float64(y)+0.5)/size)
				sum += float64(s.eval(dir).Y) * max(float64(dir.Dot(n)), 0) * 4 / (size * size) / (d2 * math.Sqrt(d2))
			}
		}
	}
	return sum
}

// greenStats returns the mean of img's green channel, the variance of its pixels and the standard error of the mean, for an image whose pixels all have the same expectation.
func greenStats(img *CameraImage) (mean, variance, stderr float64) {
	n := float64(len(img.Pix))
	for _, c := range img.Pix {
		mean += float64(c.Y) / n
	}
	for _, c := range img.Pix {
		d := float64(c.Y) - mean
		variance += d * d / (n - 1)
	}
	return mean, variance, math.Sqrt(variance / n)
}

func quadScene(mat Material, sky Sky, more ...StaticMesh) *Scene {
	return &Scene{Meshes: append([]StaticMesh{{Object: "quad", Mesh: cameraQuad(20), World: math3d.Mat4Identity(), Material: mat}}, more...), Sky: sky}
}

var grey = Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 1, IOR: 1}

func TestSkyDistribution(t *testing.T) {
	rotation := math3d.RotateX(0.7)
	gradient := Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 1, Y: 2, Z: 5}, Horizon: math3d.Vec3{X: 1, Y: 1, Z: 1}, Ground: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, GradientRotation: &rotation}
	for name, sky := range map[string]Sky{"sun": sunSky(5000), "soft sun": softSunSky(), "rotated gradient": gradient} {
		d := newSkyDistribution(&sky)
		if d == nil {
			t.Fatalf("%s: no distribution", name)
		}
		// The density is constant times the texel's own solid angle, so one point per texel integrates it, here over the quarters of each face.
		quarter := func(face, x, y int) int { return 4*face + 2*(2*y/d.size) + 2*x/d.size }
		var want, got [24]float64
		var total float64
		for face := range 6 {
			for y := range d.size {
				for x := range d.size {
					a, b := 2*(float64(x)+0.5)/float64(d.size)-1, 2*(float64(y)+0.5)/float64(d.size)-1
					d2 := 1 + a*a + b*b
					omega := 4 / float64(d.size*d.size) / (d2 * math.Sqrt(d2))
					p := float64(d.pdf(cubeDirection(face, (float64(x)+0.5)/float64(d.size), (float64(y)+0.5)/float64(d.size)))) * omega
					want[quarter(face, x, y)] += p
					total += p
				}
			}
		}
		if !(math.Abs(total-1) <= 1e-4) {
			t.Errorf("%s: density integrates to %v", name, total)
		}
		rng := newTexelRNG(3, 0, 0, 0)
		const n = 40000
		for range n {
			dir := d.sample(rng.float64(), rng.float64())
			if !(d.pdf(dir) > 0) {
				t.Fatalf("%s: sampled direction %v has no density", name, dir)
			}
			face, u, v, _ := cubemapFace(dir)
			got[quarter(face, min(int(u*float32(d.size)), d.size-1), min(int(v*float32(d.size)), d.size-1))] += 1.0 / n
		}
		for i := range want {
			if !(math.Abs(got[i]-want[i]) <= 5*math.Sqrt(want[i]*(1-min(want[i], 1))/n)+1e-3) {
				t.Errorf("%s: %.4f of the samples fall in quarter %d, want %.4f", name, got[i], i, want[i])
			}
		}
	}
	dark := float32(0)
	even := Sky{Enabled: true, SolidColor: math3d.Vec3One()}
	unlit := sunSky(100)
	unlit.Lighting = &dark
	for name, sky := range map[string]Sky{"off": {}, "solid": even, "even cubemap": cubeSky(8, func(math3d.Vec3) float32 { return 0.37 }), "lights nothing": unlit} {
		if newSkyDistribution(&sky) != nil {
			t.Errorf("%s sky has a distribution", name)
		}
	}
}

// TestEnvironmentSamplingEvenSky is the issue's first acceptance item: a diffuse plane under an even sky reflects its albedo times the sky's radiance, and a sky light sampling cannot improve renders bit for bit as without the option.
func TestEnvironmentSamplingEvenSky(t *testing.T) {
	const radiance = 0.8
	solid := Sky{Enabled: true, SolidColor: math3d.Vec3{X: radiance, Y: radiance, Z: radiance}}
	for name, sky := range map[string]Sky{"solid": solid, "cubemap": cubeSky(8, func(math3d.Vec3) float32 { return radiance })} {
		opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 16}
		off := renderShape(t, quadScene(grey, sky), frontCamera(), opts)
		opts.EnvironmentSampling = true
		on := renderShape(t, quadScene(grey, sky), frontCamera(), opts)
		if !slices.Equal(off.Pix, on.Pix) {
			t.Errorf("%s: environment sampling changes a render under an even sky", name)
		}
		if mean, _, _ := greenStats(on); !(math.Abs(mean-0.7*radiance) <= 0.01*radiance) {
			t.Errorf("%s: plane radiance %v, want %v", name, mean, 0.7*radiance)
		}
	}
	// A portal in front of the plane keeps light sampling at work under the same sky.
	scene := quadScene(grey, solid)
	scene.Lights = []StaticLight{portalLight(1, 1)}
	mean, _, se := greenStats(renderShape(t, scene, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 32, EnvironmentSampling: true}))
	if !(math.Abs(mean-0.7*radiance) <= 5*se) {
		t.Errorf("plane radiance with a portal %v, want %v within %v", mean, 0.7*radiance, 5*se)
	}
}

// TestEnvironmentSamplingSun is the issue's second acceptance item: under a small bright sun the variance at equal samples, relative to the squared mean, drops by a large factor and the mean matches the reference, an integral over the sky and, for a sun below the bounce clamp, the previous sampler at many samples.
func TestEnvironmentSamplingSun(t *testing.T) {
	for _, direct := range []bool{false, true} {
		for _, sun := range []float32{15, 5000} {
			scene := quadScene(grey, sunSky(sun))
			opts := CameraRenderOptions{Width: 32, Height: 32, Samples: 16, DirectOnly: direct, Bounces: 1}
			offMean, offVar, _ := greenStats(renderShape(t, scene, frontCamera(), opts))
			opts.EnvironmentSampling = true
			mean, onVar, se := greenStats(renderShape(t, scene, frontCamera(), opts))
			want := 0.7 * skyIrradiance(&scene.Sky, math3d.Vec3{Z: 1}) / math.Pi
			t.Logf("DirectOnly %v, sun %v: mean %.5f +- %.5f, want %.5f; variance %.3g, without %.3g", direct, sun, mean, se, want, onVar, offVar)
			// The reference integral samples each texel at 16 points, good to a few parts in 10^4.
			if !(math.Abs(mean-want) <= 5*se+1e-3*want) {
				t.Errorf("DirectOnly %v, sun %v: mean %v, want %v", direct, sun, mean, want)
			}
			// The previous sampler clamps the brighter sun, which takes most of its light away along with the noise, so the variances only compare against their own means.
			if on, off := onVar/(mean*mean), offVar/(offMean*offMean); !(off > 100*on) {
				t.Errorf("DirectOnly %v, sun %v: relative variance %v, without environment sampling %v, want at least 100 times less", direct, sun, on, off)
			}
			if sun == 15 {
				opts.EnvironmentSampling, opts.Samples = false, 512
				ref, _, refSE := greenStats(renderShape(t, scene, frontCamera(), opts))
				if !(math.Abs(mean-ref) <= 5*math.Hypot(se, refSE)) {
					t.Errorf("DirectOnly %v: mean %v, without environment sampling at 512 samples %v +- %v", direct, mean, ref, refSE)
				}
			}
		}
	}
}

// environmentMaterials has a material for every way a surface is shaded and sampled.
func environmentMaterials() map[string]Material {
	base := math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.3}
	flat := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, c)
		return img
	}
	tilted, dim := flat(color.NRGBA{R: 190, G: 110, B: 225, A: 255}), flat(color.NRGBA{R: 100, A: 255})
	return map[string]Material{
		"plastic":        {BaseColor: base, Roughness: 0.4},
		"metal":          {BaseColor: base, Metallic: 1, Roughness: 0.3},
		"coat":           {BaseColor: base, Roughness: 0.8, Clearcoat: 1, ClearcoatRoughness: 0.2},
		"sheen":          {BaseColor: base, Roughness: 0.8, Sheen: render3d.SheenFeature{Color: [3]float32{0.8, 0.8, 0.8}, Roughness: 0.5}},
		"thin":           {BaseColor: base, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.8, 0.5}}},
		"glass":          {BaseColor: base, Roughness: 0.3, Transmission: 0.6, DoubleSided: true},
		"occluded":       {BaseColor: base, Roughness: 0.4, OcclusionTexture: dim, OcclusionStrength: 1},
		"mapped plastic": {BaseColor: base, Roughness: 0.4, NormalTexture: tilted, NormalScale: 1, OcclusionTexture: dim, OcclusionStrength: 1},
		"mapped metal":   {BaseColor: base, Metallic: 1, Roughness: 0.4, NormalTexture: tilted, NormalScale: 1},
		"mapped sheen":   {BaseColor: base, Roughness: 0.6, NormalTexture: tilted, NormalScale: 1, Sheen: render3d.SheenFeature{Color: [3]float32{0.8, 0.8, 0.8}, Roughness: 0.5}},
	}
}

// agree checks that scene renders to the same mean with environment sampling as without, within the noise of the two renders, whose pixels must all have the same expectation.
func agree(t *testing.T, name string, scene *Scene, opts CameraRenderOptions) {
	t.Helper()
	opts.Width, opts.Height, opts.Samples = 48, 48, 24
	off, offVar, offSE := greenStats(renderShape(t, scene, frontCamera(), opts))
	opts.EnvironmentSampling = true
	on, onVar, onSE := greenStats(renderShape(t, scene, frontCamera(), opts))
	t.Logf("%s: %.4f +- %.4f with, %.4f +- %.4f without, variance ratio %.2g", name, on, onSE, off, offSE, offVar/onVar)
	if !(on > 0) || !(math.Abs(on-off) <= 4.5*math.Hypot(onSE, offSE)) {
		t.Errorf("%s: mean %v with environment sampling, %v without, more than noise %v apart", name, on, off, math.Hypot(onSE, offSE))
	}
}

// TestEnvironmentSamplingKeepsTheMean checks that light sampling and sampled directions share the sky's light without losing or repeating any of it, for each kind of surface, both ways of tracing and what may stand between the surface and the sky.
func TestEnvironmentSamplingKeepsTheMean(t *testing.T) {
	quad := cameraQuad(20)
	quad.Tangents = []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}}
	modes := map[string]CameraRenderOptions{"path": {Bounces: 1}, "direct": {DirectOnly: true}}
	for mode, opts := range modes {
		for name, mat := range environmentMaterials() {
			scene := quadScene(mat, softSunSky())
			scene.Meshes[0].Mesh = quad
			agree(t, mode+"/"+name, scene, opts)
		}
	}
	// A square at z = 40, behind the camera, covers about a third of the plane's sky, almost alike for every pixel.
	cover := func(m Material) StaticMesh {
		m.DoubleSided = true
		return StaticMesh{Object: "cover", Mesh: cameraQuad(30), World: math3d.Translate(math3d.Vec3{Z: 40}), Material: m}
	}
	half := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	covers := map[string]Material{
		"multiply":    {BaseColor: half, Alpha: 1, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendMultiply, Unlit: true},
		"blended":     {BaseColor: half, Alpha: 0.5, AlphaMode: render3d.AlphaBlend},
		"glass":       {BaseColor: math3d.Vec3One(), Roughness: 0.1, Transmission: 1, IOR: 1.2},
		"no shadow":   {BaseColor: half, shadow: render3d.ShadowOff},
		"shadow only": {BaseColor: half, shadow: render3d.ShadowOnly},
	}
	for mode, opts := range modes {
		for name, mat := range covers {
			if opts.DirectOnly = mode == "direct"; !opts.DirectOnly {
				opts.Bounces = 3
			}
			opts.TransmissiveShadows = name == "glass"
			agree(t, mode+"/under "+name, quadScene(grey, softSunSky(), cover(mat)), opts)
		}
	}
	slab := StaticMesh{Object: "slab", Mesh: closedBoxMesh(20, 20, 0.5), World: math3d.Mat4Identity(), Material: Material{BaseColor: half, Roughness: 0.5, Subsurface: render3d.SubsurfaceFeature{Amount: 0.6, Radius: 0.05, Color: [3]float32{1, 1, 1}}}}
	for mode, opts := range modes {
		opts.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
		agree(t, mode+"/random walk", &Scene{Meshes: []StaticMesh{slab}, Sky: softSunSky()}, opts)
	}
}

// TestEnvironmentSamplingSeesWhatItsRaysSee checks objects hidden from some kinds of rays, and alpha surfaces beyond the pass-through limit, between a surface with several lobes and the sky: light sampling must find the sky for just the lobes whose sampled rays reach it.
func TestEnvironmentSamplingSeesWhatItsRaysSee(t *testing.T) {
	plastic := Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Roughness: 0.4}
	cover := func(z float32, f scenemodel.RayFlags, m Material) StaticMesh {
		m.DoubleSided = true
		return StaticMesh{Object: "cover", Mesh: cameraQuad(30), World: math3d.Translate(math3d.Vec3{Z: z}), Material: m, rays: f}
	}
	black := Material{Roughness: 1, IOR: 1}
	veil := Material{Alpha: 0.5, AlphaMode: render3d.AlphaBlend, Roughness: 1, IOR: 1}
	for mode, opts := range map[string]CameraRenderOptions{"path": {Bounces: 1}, "direct": {DirectOnly: true}} {
		for name, kinds := range map[string]scenemodel.RayKinds{"diffuse": scenemodel.RayDiffuse, "glossy": scenemodel.RayGlossy, "shadow": scenemodel.RayShadow, "paths": scenemodel.RayPaths} {
			agree(t, mode+"/hidden from "+name, quadScene(plastic, softSunSky(), cover(40, scenemodel.RayFlags{Hidden: kinds}, black)), opts)
		}
		opts.TransparentBounces = 1
		agree(t, mode+"/two veils", quadScene(plastic, softSunSky(), cover(40, scenemodel.RayFlags{}, veil), cover(41, scenemodel.RayFlags{}, veil)), opts)
		agree(t, mode+"/two veils, one unseen by glossy rays", quadScene(plastic, softSunSky(), cover(40, scenemodel.RayFlags{Hidden: scenemodel.RayGlossy}, veil), cover(41, scenemodel.RayFlags{}, veil)), opts)
	}
}

// TestEnvironmentSamplingObeysBounceLimits looks at a plastic floor by way of a mirror. When that takes the only glossy bounce, the floor's highlight of the sky is dark and light sampling must not bring it back; with path guiding, light sampling must be weighted against the guided directions too.
func TestEnvironmentSamplingObeysBounceLimits(t *testing.T) {
	mirror := StaticMesh{Object: "mirror", Mesh: cameraQuad(3), World: math3d.RotateY(math3d.DegToRad(70)), Material: Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.05}}
	scene := quadScene(Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Roughness: 0.4}, softSunSky(), mirror)
	scene.Meshes[0].World = math3d.Translate(math3d.Vec3{Z: -6})
	agree(t, "no limit", scene, CameraRenderOptions{Bounces: 3})
	agree(t, "guided", scene, CameraRenderOptions{Bounces: 3, PathGuiding: &PathGuidingOptions{}})
	agree(t, "one glossy bounce", scene, CameraRenderOptions{Bounces: 3, GlossyBounces: 1})
}

// TestEnvironmentSamplingPasses checks that the passes and light groups still add up to the image, and that each holds the light it does without environment sampling.
func TestEnvironmentSamplingPasses(t *testing.T) {
	groups := CameraLightGroups{{Name: "sky", Environment: true}}
	mats := environmentMaterials()
	for mode, opts := range map[string]CameraRenderOptions{"path": {Bounces: 1}, "direct": {DirectOnly: true}} {
		for _, name := range []string{"plastic", "mapped plastic", "thin"} {
			scene := quadScene(mats[name], softSunSky())
			scene.Meshes[0].Mesh.Tangents = []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}}
			opts.Width, opts.Height, opts.Samples, opts.Passes, opts.LightGroups = 48, 48, 24, PassLight, &groups
			opts.EnvironmentSampling = false
			off := renderShape(t, scene, frontCamera(), opts)
			opts.EnvironmentSampling = true
			on := renderShape(t, scene, frontCamera(), opts)
			for i, c := range on.Pix {
				p := on.Passes
				var sum math3d.Vec3
				for _, l := range []*CameraLobePass{&p.Diffuse, &p.Glossy, &p.Transmission} {
					sum = sum.Add(mulVec3(l.Direct[i].Add(l.Indirect[i]), l.Color[i]))
				}
				sum = sum.Add(p.Emission[i]).Add(p.Environment[i])
				if tol := 1e-4 * (1 + c.Len()); !(sum.Sub(c).Len() <= tol) || !(p.LightGroups[0][i].Sub(c).Len() <= tol) {
					t.Fatalf("%s/%s: pixel %d is %v, its passes add up to %v and its sky group is %v", mode, name, i, c, sum, p.LightGroups[0][i])
				}
			}
			for lobe, pair := range map[string][2]CameraLobePass{"diffuse": {on.Passes.Diffuse, off.Passes.Diffuse}, "glossy": {on.Passes.Glossy, off.Passes.Glossy}} {
				a, _, aSE := greenStats(&CameraImage{Pix: pair[0].Direct})
				b, _, bSE := greenStats(&CameraImage{Pix: pair[1].Direct})
				if !(a > 0) || !(math.Abs(a-b) <= 4.5*math.Hypot(aSE, bSE)+1e-4) {
					t.Errorf("%s/%s: %s pass %v with environment sampling, %v without, errors %v and %v", mode, name, lobe, a, b, aSE, bSE)
				}
			}
		}
	}
}

// TestEnvironmentSamplingInterreflection compares a whole scene of bouncing light, spheres and a glass ball with and without environment sampling, block by block over several seeds, with the default light paths and with limited ones, whose exhausted lobes see no sky.
func TestEnvironmentSamplingInterreflection(t *testing.T) {
	for name, opts := range map[string]CameraRenderOptions{
		"default":     {},
		"glossy 1":    {GlossyBounces: 1},
		"diffuse 1":   {DiffuseBounces: 1, FilterGlossy: 1},
		"no caustics": {DisableReflectiveCaustics: true, DisableRefractiveCaustics: true},
		"sobol":       {Sampler: CameraSamplerSobol},
		"guided":      {PathGuiding: &PathGuidingOptions{}},
	} {
		t.Run(name, func(t *testing.T) { compareInterreflection(t, opts) })
	}
}

func compareInterreflection(t *testing.T, opts CameraRenderOptions) {
	const w, h, seeds, block = 32, 24, 12, 8
	render := func(on bool) (mean, se []float64) {
		sum, sq := make([]float64, w/block*h/block), make([]float64, w/block*h/block)
		for seed := range seeds {
			scene := cornerScene()
			scene.Sky = softSunSky()
			opts.Width, opts.Height, opts.Samples, opts.Seed, opts.EnvironmentSampling = w, h, 24, uint64(seed+1), on
			img := renderShape(t, scene, cornerCamera(), opts)
			for b := range sum {
				var m float64
				for i := range block * block {
					m += float64(img.At(b%(w/block)*block+i%block, b/(w/block)*block+i/block).Y) / (block * block)
				}
				sum[b], sq[b] = sum[b]+m/seeds, sq[b]+m*m/seeds
			}
		}
		for b := range sum {
			se = append(se, math.Sqrt(max(sq[b]-sum[b]*sum[b], 0)/(seeds-1)))
		}
		return sum, se
	}
	on, onSE := render(true)
	off, offSE := render(false)
	for b := range on {
		// Twelve seeds estimate the error itself to about a fifth, so allow a little more than for a known one.
		if d := math.Abs(on[b] - off[b]); !(d <= 6*math.Hypot(onSE[b], offSE[b])+1e-4) {
			t.Errorf("block %d: %v with environment sampling, %v without, errors %v and %v", b, on[b], off[b], onSE[b], offSE[b])
		}
	}
}

// portalLight is a portal of the given size centered one unit in front of cameraQuad, open toward it.
func portalLight(width, height float32) StaticLight {
	return StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{Z: 1}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: width, Height: height, Color: math3d.Vec3One()}
}

// windowScene is a plane under a black ceiling with a square window of side 0.4 one unit above its center, and a portal over the window when portal is set.
func windowScene(sky Sky, portal bool) *Scene {
	black := Material{Roughness: 1, IOR: 1, DoubleSided: true}
	scene := quadScene(grey, sky)
	for i := range 4 {
		// Four squares of half-size 50 pinwheel around the window, each with a corner at one of the window's.
		turn := math3d.RotateZ(float32(i) * math.Pi / 2)
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "ceiling", Mesh: cameraQuad(50), World: turn.Mul(math3d.Translate(math3d.Vec3{X: 50.2, Y: 49.8, Z: 1})), Material: black})
	}
	if portal {
		scene.Lights = []StaticLight{portalLight(0.4, 0.4)}
	}
	return scene
}

// TestPortalLowersNoise checks light through a window with and without a portal over it: the same mean, and far less noise for an even sky, which light sampling cannot find a way into otherwise.
func TestPortalLowersNoise(t *testing.T) {
	even := Sky{Enabled: true, SolidColor: math3d.Vec3{X: 5, Y: 5, Z: 5}}
	// A narrow view of the plane's center, where the light through the window is even.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.9}, 0.02, 1, 0.1, 100)
	for name, sky := range map[string]Sky{"even": even, "soft sun": softSunSky()} {
		for _, direct := range []bool{false, true} {
			opts := CameraRenderOptions{Width: 48, Height: 48, Samples: 32, DirectOnly: direct, EnvironmentSampling: true}
			off, offVar, offSE := greenStats(renderShape(t, windowScene(sky, false), cam, opts))
			on, onVar, onSE := greenStats(renderShape(t, windowScene(sky, true), cam, opts))
			t.Logf("%s, DirectOnly %v: %.5f +- %.5f with a portal, %.5f +- %.5f without, variance ratio %.3g", name, direct, on, onSE, off, offSE, offVar/onVar)
			if !(on > 0) || !(math.Abs(on-off) <= 4.5*math.Hypot(onSE, offSE)) {
				t.Errorf("%s, DirectOnly %v: a portal changes the mean from %v to %v", name, direct, off, on)
			}
			if name == "even" && !(offVar > 10*onVar) {
				t.Errorf("DirectOnly %v: variance %v with a portal, %v without, want at least 10 times less", direct, onVar, offVar)
			}
		}
	}
}

// TestPortalMovesWithShutter checks a window that slides past while the shutter is open: the portal over it goes along, so it still lowers the noise without changing the mean, and every worker moves its own.
func TestPortalMovesWithShutter(t *testing.T) {
	even := Sky{Enabled: true, SolidColor: math3d.Vec3{X: 5, Y: 5, Z: 5}}
	view := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0.9}, 0.02, 1, 0.1, 100)
	sliding := func(portal bool) (*Scene, *scene3d.Camera) {
		return shuttered(t, 3, func(f float32) (*Scene, *scene3d.Camera) {
			s := windowScene(even, portal)
			slide := math3d.Vec3{X: 1.2 * f}
			for i := range s.Meshes[1:] {
				s.Meshes[1+i].World = math3d.Translate(slide).Mul(s.Meshes[1+i].World)
			}
			for i := range s.Lights {
				s.Lights[i].Position = s.Lights[i].Position.Add(slide)
			}
			return s, view
		})
	}
	opts := CameraRenderOptions{Width: 48, Height: 48, Samples: 32, Workers: 8, EnvironmentSampling: true}
	scene, cam := sliding(false)
	off, offVar, offSE := greenStats(renderShape(t, scene, cam, opts))
	scene, cam = sliding(true)
	many := renderShape(t, scene, cam, opts)
	on, onVar, onSE := greenStats(many)
	t.Logf("%.5f +- %.5f with a portal, %.5f +- %.5f without, variance ratio %.3g", on, onSE, off, offSE, offVar/onVar)
	if !(on > 0) || !(math.Abs(on-off) <= 4.5*math.Hypot(onSE, offSE)) {
		t.Errorf("a sliding portal changes the mean from %v to %v", off, on)
	}
	if !(offVar > 5*onVar) {
		t.Errorf("variance %v with a sliding portal, %v without, want at least 5 times less", onVar, offVar)
	}
	opts.Workers = 1
	if one := renderShape(t, scene, cam, opts); !slices.Equal(one.Pix, many.Pix) {
		t.Error("Workers = 1 and Workers = 8 differ")
	}
}

// TestEnvironmentSamplingWithShutter checks that a scene in which everything moves, a portal included, blurs to the average of its still frames. The sun's rare bright reflections make two seeds a poor measure of the noise, so it compares the image's mean over many.
func TestEnvironmentSamplingWithShutter(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s, cam := movingCorner(f)
		s.Sky = softSunSky()
		s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{X: 1 - f, Y: 1.5, Z: 1}, Direction: math3d.Vec3{X: f - 1, Y: -1, Z: -1}, Width: 2, Height: 2 - f})
		return s, cam
	}
	scene, cam := shuttered(t, 9, pose)
	const seeds, frames = 16, 16
	opts := CameraRenderOptions{Width: 32, Height: 24, Bounces: 3, EnvironmentSampling: true}
	var blur, still [seeds]float64
	for i := range seeds {
		opts.Seed, opts.Samples = uint64(i+1), 64
		blur[i] = meanY(renderShape(t, scene, cam, opts))
		for k := range frames {
			s, c := pose((float32(k) + 0.5) / frames)
			opts.Seed, opts.Samples = uint64(1000*(i+1)+k), 64/frames
			still[i] += meanY(renderShape(t, s, c, opts)) / frames
		}
	}
	stats := func(v [seeds]float64) (mean, stderr float64) {
		for _, x := range v {
			mean += x / seeds
		}
		for _, x := range v {
			stderr += (x - mean) * (x - mean) / (seeds * (seeds - 1))
		}
		return mean, math.Sqrt(stderr)
	}
	a, aSE := stats(blur)
	b, bSE := stats(still)
	t.Logf("%.5f +- %.5f blurred, %.5f +- %.5f from still frames", a, aSE, b, bSE)
	if !(math.Abs(a-b) <= 5*math.Hypot(aSE, bSE)) {
		t.Errorf("the blur averages %v, its still frames %v, more than noise %v apart", a, b, math.Hypot(aSE, bSE))
	}
}

// TestPortalFlushWithSurface checks a plane whose portal lies in its own plane or just beneath, as a window's does in the wall around it: the surface is not in front of the portal although its rays, moved off it, start there, and the sky must still count once.
func TestPortalFlushWithSurface(t *testing.T) {
	scene := quadScene(grey, softSunSky())
	want := 0.7 * skyIrradiance(&scene.Sky, math3d.Vec3{Z: 1}) / math.Pi
	for _, z := range []float32{0, -0.5 * maxRayBias} {
		portal := portalLight(1, 1)
		portal.Position.Z, portal.Direction = z, math3d.Vec3{Z: 1}
		scene.Lights = []StaticLight{portal}
		for _, direct := range []bool{false, true} {
			mean, _, se := greenStats(renderShape(t, scene, frontCamera(), CameraRenderOptions{Width: 32, Height: 32, Samples: 16, Bounces: 1, DirectOnly: direct, EnvironmentSampling: true}))
			if !(math.Abs(mean-want) <= 5*se+1e-3*want) {
				t.Errorf("portal at %v, DirectOnly %v: mean %v, want %v within %v", z, direct, mean, want, 5*se)
			}
		}
	}
}

// TestPortalDensity checks the density of portal sampling against the solid angle its samples cover, for overlapping and turned portals of both shapes, alone and mixed with a sky's distribution.
func TestPortalDensity(t *testing.T) {
	disk := portalLight(1.5, 0.8)
	disk.Shape, disk.Position, disk.Direction = render3d.AreaShapeDisk, math3d.Vec3{X: 0.5, Z: 1.2}, math3d.Vec3{X: -0.4, Z: -1}
	behind := portalLight(1, 1)
	behind.Position.Z = -1
	sky := softSunSky()
	rt := &rayTracer{bvh: buildBVH(nil), sky: &sky, lights: []StaticLight{portalLight(1, 1), disk, behind}}
	mixed := newEnvironmentSampler(rt)
	if len(mixed.portals) != 3 || mixed.bright == nil {
		t.Fatalf("sampler has %d portals and distribution %v", len(mixed.portals), mixed.bright)
	}
	alone := *mixed
	alone.bright = nil
	for name, e := range map[string]*environmentSampler{"alone": &alone, "mixed": mixed} {
		var pos math3d.Vec3
		// The solid angle through the portals, by uniform directions.
		const n = 200000
		rng := newTexelRNG(9, 0, 0, 0)
		var covered, inv, sq float64
		for range n {
			z, phi := 2*rng.float64()-1, 2*math.Pi*rng.float64()
			r := math.Sqrt(1 - z*z)
			if e.pdf(pos, math3d.Vec3{X: float32(r * math.Cos(phi)), Y: float32(r * math.Sin(phi)), Z: float32(z)}) > 0 {
				covered += 4 * math.Pi / n
			}
			if _, pdf, ok := e.sample(pos, &rng); ok {
				inv += 1 / float64(pdf) / n
				sq += 1 / float64(pdf) / float64(pdf) / n
			}
		}
		tol := 5 * math.Hypot(math.Sqrt(covered*(4*math.Pi-covered)/n), math.Sqrt(max(sq-inv*inv, 0)/n))
		if !(math.Abs(covered-inv) <= tol) {
			t.Errorf("%s: samples cover %.4f sr, the portals %.4f, more than %.4f apart", name, inv, covered, tol)
		}
	}
	// Behind every portal the whole sky is searched.
	if dir := (math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}).Norm(); mixed.pdf(math3d.Vec3{Z: 5}, dir) != mixed.bright.pdf(dir) {
		t.Error("a point behind every portal does not use the sky's own distribution")
	}
}

func TestPortalValidation(t *testing.T) {
	bright := portalLight(1, 1)
	bright.Intensity = 1
	tube := portalLight(1, 1)
	tube.Shape = render3d.AreaShapeTube
	for want, l := range map[string]StaticLight{
		"only an area light": {Kind: LightPoint, Portal: true},
		"must be 0":          bright,
		"rectangle or an":    tube,
	} {
		_, err := renderSceneCamera(&Scene{Lights: []StaticLight{l}}, frontCamera(), CameraRenderOptions{Width: 2, Height: 2})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want one containing %q", err, want)
		}
	}
}

// TestScenePortal checks that a scene's portal reaches the tracer as a light of no intensity, whatever its document says, and lights nothing by itself.
func TestScenePortal(t *testing.T) {
	build := func(portal string) *scenemodel.Built {
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n" +
			"      - {id: a, mesh: box}\n" +
			"      - {id: window, posZ: 2, light: {kind: area, size: [2, 1], intensity: 9" + portal + "}}\n"))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	built := build(", portal: true")
	scene, err := cameraScene(built, frontCamera(), newCameraCaches())
	if err != nil {
		t.Fatal(err)
	}
	if l := scene.Lights[0]; !l.Portal || l.Intensity != 0 || l.Width != 2 || l.Height != 1 {
		t.Errorf("portal reached the tracer as %+v", l)
	}
	img, err := RenderCamera(built, frontCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 4})
	if err != nil {
		t.Fatal(err)
	}
	if m := meanY(img); m != 0 {
		t.Errorf("a portal without a sky lights the render to %v", m)
	}
	lit, err := RenderCamera(build(""), frontCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: 4})
	if err != nil {
		t.Fatal(err)
	}
	if meanY(lit) == 0 {
		t.Error("the same light without portal does not light the render")
	}
}

// agreeOverSeeds is agree for images whose pixels differ: it compares the mean image brightness of renders with different seeds, and returns the standard errors without and with environment sampling.
func agreeOverSeeds(t *testing.T, opts CameraRenderOptions, render func(CameraRenderOptions) *CameraImage) [2]float64 {
	t.Helper()
	const seeds = 16
	opts.Width, opts.Height, opts.Samples = 32, 32, 16
	var mean, stderr [2]float64
	for k := range mean {
		opts.EnvironmentSampling = k == 1
		var means [seeds]float64
		for seed := range means {
			opts.Seed = uint64(1 + seed + k*seeds)
			means[seed] = float64(meanPix(render(opts)).Y)
			mean[k] += means[seed] / seeds
		}
		for _, m := range means {
			stderr[k] += (m - mean[k]) * (m - mean[k]) / (seeds * (seeds - 1))
		}
		stderr[k] = math.Sqrt(stderr[k])
	}
	t.Logf("%.5f +- %.5f with, %.5f +- %.5f without", mean[1], stderr[1], mean[0], stderr[0])
	if !(math.Abs(mean[1]-mean[0]) <= 5*math.Hypot(stderr[0], stderr[1])) {
		t.Errorf("mean %v with environment sampling, %v without, more than noise %v apart", mean[1], mean[0], math.Hypot(stderr[0], stderr[1]))
	}
	return stderr
}

// TestEnvironmentSamplingHair checks strands traced as fibers, which take light from every side: alone, before a floor for each way fur casts shadows, under bounce limits, and behind an object only some of their rays see.
func TestEnvironmentSamplingHair(t *testing.T) {
	fur := func(shadow render3d.ShadowMode, more ...StaticMesh) *Scene {
		s := fiberScene(math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.3})
		s.Sky, s.furs[0].shadow = softSunSky(), shadow
		if more != nil {
			s.Meshes = append([]StaticMesh{{Object: "floor", Mesh: cameraQuad(20), World: math3d.Translate(math3d.Vec3{Z: -1}), Material: grey}}, more...)
		}
		return s
	}
	cover := StaticMesh{Object: "cover", Mesh: cameraQuad(30), World: math3d.Translate(math3d.Vec3{Z: 40}), Material: Material{Roughness: 1, IOR: 1, DoubleSided: true}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayGlossy}}
	far := cover
	far.World = math3d.Translate(math3d.Vec3{Z: -40})
	hidden := func(kinds scenemodel.RayKinds) *Scene {
		s := fur(render3d.ShadowOn, far)
		s.furs[0].rays.Hidden = kinds
		return s
	}
	for name, c := range map[string]struct {
		scene *Scene
		opts  CameraRenderOptions
	}{
		"fiber":              {fur(render3d.ShadowOn), CameraRenderOptions{Bounces: 1}},
		"direct":             {fur(render3d.ShadowOn), CameraRenderOptions{DirectOnly: true}},
		"floor":              {fur(render3d.ShadowOn, far), CameraRenderOptions{Bounces: 2}},
		"no shadow":          {fur(render3d.ShadowOff, far), CameraRenderOptions{Bounces: 2}},
		"shadow only":        {fur(render3d.ShadowOnly, far), CameraRenderOptions{Bounces: 2}},
		"unseen by diffuse":  {hidden(scenemodel.RayDiffuse), CameraRenderOptions{Bounces: 2}},
		"unseen by shadow":   {hidden(scenemodel.RayShadow), CameraRenderOptions{Bounces: 2}},
		"limits":             {fur(render3d.ShadowOn, far), CameraRenderOptions{Bounces: 4, GlossyBounces: 1, TransmissionBounces: 1}},
		"unseen by glossy":   {fur(render3d.ShadowOn, cover), CameraRenderOptions{Bounces: 1}},
		"unseen, DirectOnly": {fur(render3d.ShadowOn, cover), CameraRenderOptions{DirectOnly: true}},
	} {
		t.Run(name, func(t *testing.T) {
			stderr := agreeOverSeeds(t, c.opts, func(o CameraRenderOptions) *CameraImage { return renderHair(t, c.scene, o) })
			if name == "fiber" && !(stderr[1] <= 0.5*stderr[0]) {
				t.Errorf("noise %v with environment sampling, %v without, want less than half", stderr[1], stderr[0])
			}
		})
	}
}

// TestEnvironmentSamplingVolumes checks particles in fog, which sample the sky themselves, and the light a floor in the fog gets from the sky, which the fog dims along the shadow ray.
func TestEnvironmentSamplingVolumes(t *testing.T) {
	fog := fogBox(6, 6, 4, 0.4)
	fog.Anisotropy = 0.6
	floor := quadScene(grey, softSunSky())
	floor.volumes = []render3d.FogVolume{fog}
	for name, c := range map[string]struct {
		scene *Scene
		opts  CameraRenderOptions
	}{
		"fog":        {&Scene{Sky: softSunSky(), volumes: floor.volumes}, CameraRenderOptions{}},
		"floor":      {floor, CameraRenderOptions{Bounces: 2}},
		"DirectOnly": {floor, CameraRenderOptions{DirectOnly: true}},
		"glass":      {quadScene(Material{BaseColor: math3d.Vec3One(), Transmission: 0.9, Roughness: 0.2}, softSunSky()), CameraRenderOptions{Bounces: 3, TransmissiveShadows: true}},
	} {
		c.scene.volumes = floor.volumes
		t.Run(name, func(t *testing.T) {
			stderr := agreeOverSeeds(t, c.opts, func(o CameraRenderOptions) *CameraImage { return renderVolumes(t, c.scene, frontCamera(), o) })
			if name == "fog" && !(stderr[1] <= 0.7*stderr[0]) {
				t.Errorf("noise %v with environment sampling, %v without, want less than 0.7 times as much", stderr[1], stderr[0])
			}
		})
	}
}

// TestEnvironmentSamplingWeighsGuidedDirections lights a lone floor with the sky: once path guiding has learned where the sky is bright, its directions and light sampling must still share the light so that it adds up to what sampled directions alone give.
func TestEnvironmentSamplingWeighsGuidedDirections(t *testing.T) {
	scene := quadScene(Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.6}, softSunSky())
	rt := pathTracer(scene)
	eye := Ray{Origin: math3d.Vec3{Z: 1}, Dir: math3d.Vec3{X: 0.3, Z: -1}.Norm()}
	want, v := meanPathLuminance(rt, eye, 1, 200000)
	rt.environment = newEnvironmentSampler(rt)
	rt.guide = newPathGuide(newGuideField(math3d.AABB{Min: math3d.Vec3{X: -20, Y: -20, Z: -1}, Max: math3d.Vec3{X: 20, Y: 20, Z: 1}}, 0.8), true)
	rt.guide.field.always = true
	for pass := range uint64(4) {
		got, w := meanPathLuminance(rt, eye, 2+pass, 40000)
		if !(math.Abs(got-want) <= 5*math.Sqrt(v+w)) {
			t.Errorf("after %d passes: %.4f, want %.4f, standard error %.4f", pass, got, want, math.Sqrt(v+w))
		}
		rt.guide.field.learn([][]guideRecord{rt.guide.records}, 3)
		rt.guide.field.endPass(20000, false)
		rt.guide.records = rt.guide.records[:0]
	}
}

// environmentVariants adds environment sampling to every option linking is tested with, plus random walks under DirectOnly.
func environmentVariants() map[string]CameraRenderOptions {
	v := linkVariants()
	v["sobol"] = CameraRenderOptions{Sampler: CameraSamplerSobol}
	v["limits"] = CameraRenderOptions{DiffuseBounces: 1, GlossyBounces: 2, TransparentBounces: 1, ClampIndirect: 3, DisableReflectiveCaustics: true}
	v["volumes"] = CameraRenderOptions{Volumes: &VolumeOptions{}}
	v["guided"] = CameraRenderOptions{PathGuiding: &PathGuidingOptions{}}
	v["hair"] = CameraRenderOptions{Hair: &HairOptions{}}
	v["direct walk"] = CameraRenderOptions{DirectOnly: true, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
	for name, o := range v {
		o.EnvironmentSampling = true
		v[name] = o
	}
	return v
}

func environmentScene() *Scene {
	s := linkScene()
	s.Sky = sunSky(3000)
	s.furs = hairRoom().furs
	fogRoom(s)
	s.Lights = append(s.Lights, StaticLight{Kind: LightArea, Portal: true, Position: math3d.Vec3{X: 1, Y: 1.5, Z: 1}, Direction: math3d.Vec3{X: -1, Y: -1, Z: -1}, Width: 2, Height: 2})
	return s
}

// TestEnvironmentSamplingIsDeterministic is the issue's third acceptance item, for every option: the bytes depend on Seed and not on Workers or the run, adaptive sampling and the replay of its plan included.
func TestEnvironmentSamplingIsDeterministic(t *testing.T) {
	for name, opts := range environmentVariants() {
		opts.Width, opts.Height, opts.Samples, opts.Seed, opts.AdaptiveError = 32, 24, 32, 7, 0.3
		opts.Workers = 1
		one := renderShape(t, environmentScene(), cornerCamera(), opts)
		opts.Workers = 8
		if many := renderShape(t, environmentScene(), cornerCamera(), opts); !slices.Equal(one.Pix, many.Pix) || !slices.Equal(one.SamplePlan.Counts, many.SamplePlan.Counts) {
			t.Errorf("%s: Workers = 1 and Workers = 8 differ", name)
		}
		opts.AdaptiveError, opts.SamplePlan = 0, one.SamplePlan
		if replay := renderShape(t, environmentScene(), cornerCamera(), opts); !slices.Equal(one.Pix, replay.Pix) {
			t.Errorf("%s: replaying the sample plan gives a different image", name)
		}
		opts.Seed = 8
		if other := renderShape(t, environmentScene(), cornerCamera(), opts); slices.Equal(one.Pix, other.Pix) {
			t.Errorf("%s: a different seed gives the same image", name)
		}
	}
}

// TestEnvironmentSamplingDefaultsAreByteIdentical checks that the documented defaults, written out, render as the zero options do, and that the option does something when set.
func TestEnvironmentSamplingDefaultsAreByteIdentical(t *testing.T) {
	for name, on := range environmentVariants() {
		on.Width, on.Height = 24, 18
		zero := on
		zero.EnvironmentSampling = false
		explicit := zero
		explicit.Samples, explicit.Seed, explicit.Filter, explicit.FilterWidth = 64, 1, PixelFilterBox, 1
		if !explicit.DirectOnly {
			explicit.Bounces = 3
		}
		a := renderShape(t, environmentScene(), cornerCamera(), zero)
		if b := renderShape(t, environmentScene(), cornerCamera(), explicit); !slices.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: explicit defaults change the render", name)
		}
		if b := renderShape(t, environmentScene(), cornerCamera(), on); slices.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: environment sampling changes nothing", name)
		}
	}
}

// TestEnvironmentSamplingGPU compares renders that trace paths, shadows and direct light on a GPU, or paths with ray queries, with the CPU's.
func TestEnvironmentSamplingGPU(t *testing.T) {
	scene := gpuLinkScene(false)
	scene.Sky = sunSky(3000)
	scene.Lights = append(scene.Lights, portalLight(1.5, 1.5))
	scene.Meshes = append(scene.Meshes, StaticMesh{Object: "tint", Mesh: cameraQuad(0.3), World: math3d.Translate(math3d.Vec3{X: 0.5, Z: 0.4}), Material: Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.9, Z: 0.5}, Alpha: 1, AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendMultiply, Unlit: true}})
	opts := CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Bounces: 2, Seed: 9, EnvironmentSampling: true}
	cpu := renderShape(t, scene, frontCamera(), opts)
	compare := func(name string, opts CameraRenderOptions) {
		t.Helper()
		img := renderShape(t, scene, frontCamera(), opts)
		if img.HardwareReadbacks == 0 {
			t.Errorf("%s: no ray was traced on the device", name)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total, delta = total+c.Len(), delta+c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.01*total) {
			t.Errorf("%s: differs from the CPU by %v over %v", name, delta, total)
		}
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	query := opts
	query.GPUDevice, query.GPUWaiter = sr.Device(), sr
	compare("ray query", query)
	// A plain scene is one the device could trace whole paths of, with random numbers of its own, if it recorded no pass.
	query.Passes = PassDepth
	linked, linkedCPU := scene, cpu
	scene = quadScene(Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.8}, sunSky(3000))
	cpu = renderShape(t, scene, frontCamera(), opts)
	compare("ray query, plain scene", query)
	scene, cpu = linked, linkedCPU
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers || !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
		t.Skip("adapter lacks storage buffers or half-float targets")
	}
	opts.Hardware = hw
	compare("paths", opts)
	opts.HardwareShadows = true
	compare("shadows", opts)
	opts.HardwareShading = true
	compare("shading", opts)
}
