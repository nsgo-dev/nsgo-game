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
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSobolPoints(t *testing.T) {
	// Points 1, 2, 4, 8 and 16 are the direction numbers, here the ones Burley 2020 lists; every other point is the exclusive or of those its index's bits select.
	want := [3][5]uint32{
		{0x80000000, 0x40000000, 0x20000000, 0x10000000, 0x08000000},
		{0x80000000, 0xc0000000, 0xa0000000, 0xf0000000, 0x88000000},
		{0x80000000, 0xc0000000, 0x60000000, 0x90000000, 0xe8000000},
	}
	for d := range 3 {
		for i := range uint32(32) {
			var x uint32
			for bit, v := range want[d] {
				if i>>bit&1 != 0 {
					x ^= v
				}
			}
			if got := sobol(i, d); got != x {
				t.Fatalf("dimension %d of point %d = %#x, want %#x", d, i, got, x)
			}
		}
		if a, b := sobol(0xdeadbeef, d), sobol(0xdead0000, d)^sobol(0xbeef, d); a != b {
			t.Fatalf("dimension %d is not linear: %#x, %#x", d, a, b)
		}
	}
}

// openedSets draws every number of a few sets of sample s of pixel (x, y) at the camera and the first two vertices, each set in a row of its own.
func openedSets(seed uint64, x, y, s int) [][3]float32 {
	rng := newCameraRNG(CameraSamplerSobol, seed, x, y, s)
	draw := func() [3]float32 { return [3]float32{rng.float32(), rng.float32(), rng.float32()} }
	var out [][3]float32
	for _, set := range []sampleSet{setPixel, setLens} {
		rng.open(set, 3)
		out = append(out, draw())
	}
	for range 2 {
		rng.nextVertex()
		for _, set := range []sampleSet{setBSDF, setFresnel, setGlossy, setEmissive, setLight, setLight + 1} {
			rng.open(set, 3)
			out = append(out, draw())
		}
	}
	return out
}

func TestSobolSamplerStratifiesPrefixes(t *testing.T) {
	const logN = 8
	for pixel := range 8 {
		var samples [1 << logN][][3]float32
		for s := range samples {
			samples[s] = openedSets(3, pixel, 5, s)
		}
		for set := range samples[0] {
			for k := range logN + 1 {
				n := 1 << k
				for d := range 3 {
					seen := make([]bool, n)
					for s := range n {
						cell := int(samples[s][set][d] * float32(n))
						if seen[cell] {
							t.Fatalf("pixel %d set %d dimension %d: two of the first %d samples share a 1/%d interval", pixel, set, d, n, n)
						}
						seen[cell] = true
					}
				}
				// The point after the choice follows a (0, 2)-sequence: one point in each cell of every grid of n cells.
				for split := range k + 1 {
					nx, ny := 1<<split, n>>split
					seen := make([]bool, n)
					for s := range n {
						p := samples[s][set]
						cell := int(p[1]*float32(nx))*ny + int(p[2]*float32(ny))
						if seen[cell] {
							t.Fatalf("pixel %d set %d: two of the first %d samples share a cell of the %dx%d grid", pixel, set, n, nx, ny)
						}
						seen[cell] = true
					}
				}
			}
		}
	}
}

func TestSobolSamplerShufflesSets(t *testing.T) {
	// Without its own order of the sequence's points, one set's number would decide another's, and the product of two decisions, such as a light's point after a bounce, would be sampled along a few lines only. Of the 256 cells two independent numbers share, 256 samples reach about 162, while two numbers in the same order reach 16.
	const samples, grid, pixels = 256, 16, 8
	var drawn [pixels][samples][][3]float32
	for pixel := range drawn {
		for s := range samples {
			drawn[pixel][s] = openedSets(3, pixel, 5, s)
		}
	}
	sets := len(drawn[0][0])
	least := samples
	for a := range 3 * sets {
		for b := range a / 3 * 3 {
			reached := 0
			for pixel := range drawn {
				var seen [grid * grid]bool
				for _, row := range drawn[pixel] {
					cell := int(row[a/3][a%3]*grid)*grid + int(row[b/3][b%3]*grid)
					if !seen[cell] {
						seen[cell] = true
						reached++
					}
				}
			}
			least = min(least, reached/pixels)
			if reached < 120*pixels {
				t.Errorf("numbers %d and %d of a sample reach %d of %d cells on average", a, b, reached/pixels, grid*grid)
			}
		}
	}
	t.Logf("every pair of numbers reaches at least %d cells on average", least)
}

func TestSobolSamplerNumbersAreUniformAndIndependent(t *testing.T) {
	// A single sample index over many pixels must look like independent uniform numbers, or a pixel's average would be biased whatever its sample count.
	const size = 128
	for _, s := range []int{0, 1, 7, 100} {
		var rows [][]float64
		for y := range size {
			for x := range size {
				var row []float64
				for _, set := range openedSets(1, x, y, s) {
					for _, u := range set {
						if !(u >= 0) || !(u < 1) {
							t.Fatalf("number %v outside [0, 1)", u)
						}
						// Unit variance and zero mean when u is uniform.
						row = append(row, (float64(u)-0.5)*math.Sqrt(12))
					}
				}
				rows = append(rows, row)
			}
		}
		n := float64(len(rows))
		// About a thousand statistics per sample index stay within 5 standard deviations.
		limit := 5 / math.Sqrt(n)
		for i := range rows[0] {
			var mean float64
			for _, r := range rows {
				mean += r[i] / n
			}
			if !(math.Abs(mean) <= limit) {
				t.Errorf("sample %d number %d: mean off by %v", s, i, mean)
			}
			for j := range i + 1 {
				var c, want float64
				for _, r := range rows {
					c += r[i] * r[j] / n
				}
				if i == j {
					want = 1
				}
				if !(math.Abs(c-want) <= limit) {
					t.Errorf("sample %d numbers %d and %d: correlation %v, want %v", s, i, j, c, want)
				}
			}
		}
	}
}

func TestCameraSamplersShareTheRandomStream(t *testing.T) {
	stream := func() texelRNG { return newTexelRNG(7, 2, 3, 4) }
	next := func(r *texelRNG) []float32 {
		out := make([]float32, 6)
		for i := range out {
			out[i] = r.float32()
		}
		return out
	}
	r := stream()
	want := next(&r)

	// The independent sampler draws the original stream however the path opens sets.
	r = newCameraRNG(CameraSamplerIndependent, 7, 2, 3, 4)
	var got []float32
	for range want {
		r.nextVertex()
		r.open(setBSDF, 3)
		got = append(got, r.float32())
	}
	if !slices.Equal(got, want) {
		t.Errorf("independent sampler drew %v, want the stream %v", got, want)
	}

	// The Sobol sampler returns to that stream when a set runs out, when the next vertex abandons one, and beyond sobolVertices.
	r = newCameraRNG(CameraSamplerSobol, 7, 2, 3, 4)
	if got := next(&r); !slices.Equal(got[2:], want[2:]) || got[0] == want[0] || got[1] == want[1] {
		t.Errorf("the pixel set and four more numbers are %v, want two new ones before the rest of the stream %v", got, want)
	}
	r = newCameraRNG(CameraSamplerSobol, 7, 2, 3, 4)
	r.nextVertex()
	if got := next(&r); !slices.Equal(got, want) {
		t.Errorf("an abandoned set left %v, want the stream %v", got, want)
	}
	for v := 2; v <= sobolVertices+1; v++ {
		r.nextVertex()
		r.open(setLight, 2)
		if inTable := r.sobol.masks != 0; inTable != (v <= sobolVertices) {
			t.Fatalf("vertex %d: Sobol set open = %v", v, inTable)
		}
	}
}

// pooledZ returns how many standard errors the images' total difference is from zero, estimating the error from the per-pixel differences, which are independent.
func pooledZ(a, b *CameraImage) float64 {
	var sum, square float64
	for i := range a.Pix {
		d := a.Pix[i].Sub(b.Pix[i])
		x := float64(d.X + d.Y + d.Z)
		sum += x
		square += x * x
	}
	if square == 0 {
		return 0
	}
	return sum / math.Sqrt(square)
}

func TestSobolSamplerLowersError(t *testing.T) {
	sky, err := render3d.GradientSkyHDRCubemap([3]float32{0.3, 0.5, 0.9}, [3]float32{0.8, 0.8, 0.8}, [3]float32{0.2, 0.2, 0.2}, 16)
	if err != nil {
		t.Fatal(err)
	}
	const glow = 0.35
	// A warm glow above the floor, ten times as bright as the sky around it.
	toGlow := math3d.Vec3{X: 0.5, Y: 0.4, Z: 0.7}.Norm()
	for face := range gpu.CubeFace(6) {
		for y := range sky.Size {
			for x := range sky.Size {
				angle := math.Acos(min(1, float64(render3d.CubeFaceDirection(face, (float32(x)+0.5)/float32(sky.Size), (float32(y)+0.5)/float32(sky.Size)).Dot(toGlow))))
				k := float32(math.Exp(-angle * angle / (2 * glow * glow)))
				c := sky.At(face, x, y)
				sky.Set(face, x, y, [3]float32{c[0] + 8*k, c[1] + 7*k, c[2] + 5*k})
			}
		}
	}
	scene := &Scene{
		Meshes: []StaticMesh{{Object: "floor", Mesh: cameraQuad(2), Material: Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.6, Z: 0.5}, Roughness: 1}}},
		Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: 0.5, Y: 0.3, Z: 1}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 0.8, Height: 0.5, Color: math3d.Vec3One(), Intensity: 3}},
		Sky:    Sky{Enabled: true, Cubemap: sky},
	}
	render := func(sampler CameraSampler, samples int, seed uint64) *CameraImage {
		img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 8, Height: 8, Samples: samples, Seed: seed, Sampler: sampler})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	reference := render(CameraSamplerIndependent, 1<<13, 99)
	mse := func(img *CameraImage) float64 {
		var sum float64
		for i, c := range img.Pix {
			sum += float64(c.Sub(reference.Pix[i]).LenSq()) / float64(3*len(img.Pix))
		}
		return sum
	}
	for _, samples := range []int{16, 64, 256} {
		independent, sobol := render(CameraSamplerIndependent, samples, 1), render(CameraSamplerSobol, samples, 1)
		a, b := mse(independent), mse(sobol)
		t.Logf("%d spp: mean squared error independent %.3g, sobol %.3g (%.1f times lower)", samples, a, b, a/b)
		if !(b < a/2) {
			t.Errorf("%d spp: mean squared error %v with Sobol, %v with independent numbers, want less than half", samples, b, a)
		}
		mean, want := avgImageRadiance(sobol), avgImageRadiance(reference)
		// 64 pixels average the per-pixel error down eightfold.
		tolerance := 5 * math.Sqrt(a/float64(len(sobol.Pix)))
		if d := float64(mean.Sub(want).Len()) / math.Sqrt(3); !(d <= tolerance) {
			t.Errorf("%d spp: mean %v, want %v within %v", samples, mean, want, tolerance)
		}
	}
}

// tiltedNormals is a two-by-two normal map whose texels tilt 60 degrees toward each side.
func tiltedNormals() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 238, G: 128, B: 191, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{R: 17, G: 128, B: 191, A: 255})
	img.SetNRGBA(0, 1, color.NRGBA{R: 128, G: 238, B: 191, A: 255})
	img.SetNRGBA(1, 1, color.NRGBA{R: 128, G: 17, B: 191, A: 255})
	return img
}

// samplerScenes returns scenes that together reach every place a camera path draws numbers.
func samplerScenes() map[string]*Scene {
	mapped := cornerScene()
	for i, m := range []Material{{Metallic: 0.5, Roughness: 0.3}, {Roughness: 0.4, Transmission: 0.3, IOR: 1.4}} {
		m.BaseColor = mapped.Meshes[i].Material.BaseColor
		m.NormalTexture = tiltedNormals()
		mapped.Meshes[i].Material = m
	}
	mapped.Lights = append(mapped.Lights, StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Y: -1, Z: -1}, Angle: 0.3, Color: math3d.Vec3One(), Intensity: 1})
	skin := cornerScene()
	skin.Meshes[3].Material = Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4}, Roughness: 0.5, Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.1}}
	effects := cornerScene()
	for i, blend := range []scenemodel.MaterialBlend{scenemodel.MaterialBlendMultiply, scenemodel.MaterialBlendAdd, scenemodel.MaterialBlendScreen, scenemodel.MaterialBlendMultiply} {
		effects.Meshes = append(effects.Meshes, StaticMesh{Object: "effect", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 0.2 * float32(i), Y: 0.6, Z: 1.2 + 0.1*float32(i)}), Material: Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.7, Z: 0.9}, Alpha: 0.5, Roughness: 0.6, DoubleSided: true, Blend: blend}})
	}
	return map[string]*Scene{"corner": cornerScene(), "normal maps": mapped, "subsurface": skin, "effects": effects}
}

func TestSobolSamplerAgreesOnEveryPath(t *testing.T) {
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	base := CameraRenderOptions{Width: 24, Height: 18, Samples: 64, Bounces: 3, Seed: 2}
	direct := base
	direct.DirectOnly, direct.RandomWalkSubsurface = true, &RandomWalkSubsurfaceOptions{}
	full := base
	full.DepthOfField, full.TransmissiveShadows, full.Filter = &dof, true, PixelFilterBlackmanHarris
	full.Caustics, full.RandomWalkSubsurface = &CausticsOptions{Photons: 4000}, &RandomWalkSubsurfaceOptions{}
	for name, scene := range samplerScenes() {
		for kind, o := range map[string]CameraRenderOptions{"plain": base, "direct": direct, "every option": full} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				var images [2]*CameraImage
				for i, sampler := range []CameraSampler{CameraSamplerIndependent, CameraSamplerSobol} {
					o.Sampler = sampler
					img, err := renderSceneCamera(scene, cornerCamera(), o)
					if err != nil {
						t.Fatal(err)
					}
					images[i] = img
				}
				z := pooledZ(images[0], images[1])
				t.Logf("images differ by %.2f standard errors", z)
				if !(math.Abs(z) <= 4) {
					t.Errorf("means %v and %v differ by %v standard errors", avgImageRadiance(images[0]), avgImageRadiance(images[1]), z)
				}
			})
		}
	}
}

func TestSobolSamplerAdaptive(t *testing.T) {
	scene := cornerScene()
	o := CameraRenderOptions{Width: 16, Height: 12, Samples: 256, Bounces: 2, Seed: 4, AdaptiveError: 0.02, Sampler: CameraSamplerSobol}
	render := func(o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	adaptive := render(o)
	counts := adaptive.SamplePlan.Counts
	if slices.Min(counts) >= 256 || slices.Max(counts) <= slices.Min(counts) {
		t.Fatalf("sample counts %d..%d, want early stops", slices.Min(counts), slices.Max(counts))
	}
	// An early stop keeps the samples a shorter fixed render takes: indices 0 to count-1, in order.
	least := slices.Min(counts)
	short := o
	short.AdaptiveError, short.Samples = 0, int(least)
	fixed := render(short)
	for i, n := range counts {
		if n == least && fixed.Pix[i] != adaptive.Pix[i] {
			t.Fatalf("pixel %d stopped after %d samples at %v, a %d-sample render gives %v", i, n, adaptive.Pix[i], least, fixed.Pix[i])
		}
	}
	reference := o
	reference.AdaptiveError, reference.Samples, reference.Sampler, reference.Seed = 0, 1024, CameraSamplerIndependent, 5
	want := render(reference)
	if z := pooledZ(adaptive, want); !(math.Abs(z) <= 4) {
		t.Errorf("adaptive mean %v is %v standard errors from %v", avgImageRadiance(adaptive), z, avgImageRadiance(want))
	}
}

func TestCameraSamplerDefaultsAndDeterminism(t *testing.T) {
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	base := CameraRenderOptions{Width: 12, Height: 9, Samples: 24, Bounces: 2, Seed: 5, Workers: 1}
	everything := base
	everything.AdaptiveError = 0.05
	everything.DepthOfField = &dof
	everything.TransmissiveShadows = true
	everything.Caustics = &CausticsOptions{Photons: 4000}
	everything.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
	for name, scene := range samplerScenes() {
		for kind, o := range map[string]CameraRenderOptions{"plain": base, "every CPU option": everything} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				render := func(o CameraRenderOptions) *CameraImage {
					t.Helper()
					img, err := renderSceneCamera(scene, cornerCamera(), o)
					if err != nil {
						t.Fatal(err)
					}
					return img
				}
				zero := render(o)
				o.Sampler = CameraSamplerIndependent
				assertImagesBitIdentical(t, zero, render(o))
				o.Sampler = CameraSamplerSobol
				a := render(o)
				if slices.Equal(a.Pix, zero.Pix) {
					t.Fatal("the sampler had no effect")
				}
				assertImagesBitIdentical(t, a, render(o))
				o.Workers = 7
				b := render(o)
				assertImagesBitIdentical(t, a, b)
				if o.AdaptiveError > 0 {
					if !slices.Equal(a.SamplePlan.Counts, b.SamplePlan.Counts) {
						t.Fatal("worker-dependent sample plan")
					}
					replay := o
					replay.AdaptiveError, replay.SamplePlan = 0, a.SamplePlan
					assertImagesBitIdentical(t, a, render(replay))
				}
				o.Seed++
				if slices.Equal(a.Pix, render(o).Pix) {
					t.Fatal("the seed had no effect")
				}
			})
		}
	}
}

func TestCameraSamplerValidation(t *testing.T) {
	_, err := renderSceneCamera(&Scene{}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Sampler: CameraSamplerSobol + 1})
	if err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") {
		t.Errorf("unknown sampler: err = %v, want a lightbake error", err)
	}
	for s, want := range map[CameraSampler]string{CameraSamplerIndependent: "independent", CameraSamplerSobol: "sobol", 9: "CameraSampler(9)"} {
		if got := s.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestSobolSamplerGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	for name, scene := range samplerScenes() {
		o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 2, Sampler: CameraSamplerSobol}
		cpu, err := renderSceneCamera(scene, cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		o.Hardware = hw
		for mode := range 4 {
			// The last mode traces through the native ray query where the adapter has one and as mode 0 does elsewhere. Recording a pass keeps the shading, and so the CPU's samples, on the CPU: TestRayQueryCameraOptions holds the camera shader's sampler to it.
			o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = mode == 1 || mode == 2, mode == 2, mode == 3
			o.Passes = 0
			if mode == 3 {
				o.Passes = PassDepth
			}
			img, err := renderSceneCamera(scene, cornerCamera(), o)
			if err != nil {
				t.Fatal(err)
			}
			var total, delta float32
			for i, c := range cpu.Pix {
				total += c.Len()
				delta += c.Sub(img.Pix[i]).Len()
			}
			t.Logf("%s, GPU mode %d: difference %.5f of the radiance", name, mode, delta/total)
			if !(total > 0 && delta < 0.005*total) {
				t.Errorf("%s, GPU mode %d: radiance difference %v over %v", name, mode, delta, total)
			}
		}
	}
}
