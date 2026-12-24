package lightbake

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"

	"github.com/nsgo-dev/nsgo/gpu"
)

type filterCase struct {
	filter PixelFilter
	// width is the option, support the filter's full extent in pixels.
	width, support float64
	density        func(x float64) float64
}

// filterCases states each filter in pixels, as Cycles defines it, independently of the sampler's normalized form.
func filterCases() []filterCase {
	blackmanHarris := func(support float64) func(float64) float64 {
		return func(x float64) float64 {
			v := 2 * math.Pi * (x/support + 0.5)
			return 0.35875 - 0.48829*math.Cos(v) + 0.14128*math.Cos(2*v) - 0.01168*math.Cos(3*v)
		}
	}
	gaussian := func(sigma float64) func(float64) float64 {
		return func(x float64) float64 { return math.Exp(-x * x / (2 * sigma * sigma)) }
	}
	box := func(float64) float64 { return 1 }
	return []filterCase{
		{PixelFilterBox, 0, 1, box},
		{PixelFilterBox, 2.5, 2.5, box},
		{PixelFilterGaussian, 0, 4.5, gaussian(0.375)},
		{PixelFilterGaussian, 3, 9, gaussian(0.75)},
		{PixelFilterBlackmanHarris, 0, 3, blackmanHarris(3)},
		{PixelFilterBlackmanHarris, 1, 2, blackmanHarris(2)},
	}
}

func (c filterCase) String() string { return fmt.Sprintf("%v %v", c.filter, c.width) }

// cdf returns the filter's normalized integral, interpolated between fine midpoint sums.
func (c filterCase) cdf() func(x float64) float64 {
	const n = 8192
	sums := make([]float64, n+1)
	for i := range n {
		sums[i+1] = sums[i] + c.density(((float64(i)+0.5)/n-0.5)*c.support)
	}
	return func(x float64) float64 {
		t := (x/c.support + 0.5) * n
		if t <= 0 {
			return 0
		}
		if t >= n {
			return 1
		}
		i := int(t)
		return (sums[i] + (t-float64(i))*(sums[i+1]-sums[i])) / sums[n]
	}
}

func TestPixelFilterSamplerInvertsCDF(t *testing.T) {
	for _, c := range filterCases() {
		f := newPixelFilterSampler(c.filter, c.width)
		if c.filter == PixelFilterBox && c.width == 0 {
			if f != nil {
				t.Error("the default box must keep the direct jitter")
			}
			continue
		}
		cdf := c.cdf()
		previous := float32(math.Inf(-1))
		const n = 1 << 14
		for i := range n {
			u := float32(i) / n
			x := f.offset(u)
			if !(x >= previous) || !(math.Abs(float64(x)) <= c.support/2*(1+1e-6)) {
				t.Fatalf("%v: offset(%v) = %v after %v, want a monotonic offset within the support", c, u, x, previous)
			}
			previous = x
			if got := cdf(float64(x)); !(math.Abs(got-float64(u)) <= 2e-5) {
				t.Fatalf("%v: cdf(offset(%v)) = %v", c, u, got)
			}
			if mirror := f.offset(1 - u); i > 0 && mirror != -x {
				t.Fatalf("%v: offset(%v) = %v, but offset(%v) = %v", c, u, x, 1-u, mirror)
			}
		}
	}
}

// stripScene is a white emitter covering the half plane right of an edge through the origin, or a strip of the given width, tilted by angle.
func stripScene(angle, width float32) *Scene {
	world := math3d.RotateZ(angle)
	if width > 0 {
		world = world.Mul(math3d.Scale(math3d.Vec3{X: width / 20, Y: 1, Z: 1}))
	} else {
		world = world.Mul(math3d.Translate(math3d.Vec3{X: 10}))
	}
	return &Scene{Meshes: []StaticMesh{{Object: "strip", Mesh: cameraQuad(10), World: world, Material: Material{Roughness: 1, Emissive: math3d.Vec3One()}}}}
}

func TestPixelFilterEdgeProfile(t *testing.T) {
	const size, samples, angle = 16, 2048, 0.3
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 100)
	inv, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera inverse")
	}
	corner, opposite := inv.TransformPoint(math3d.Vec3{X: -1, Y: 1}), inv.TransformPoint(math3d.Vec3{X: 1, Y: -1})
	pixel := float64(opposite.X-corner.X) / size
	nx, ny := math.Cos(angle), math.Sin(angle)
	// predict convolves the step with a filter: integrate over y the filter's mass on the lit side along x.
	predict := func(c filterCase) []float64 {
		cdf := c.cdf()
		out := make([]float64, size*size)
		for i := range out {
			px := float64(corner.X)/pixel + float64(i%size) + 0.5
			py := float64(corner.Y)/pixel - float64(i/size) - 0.5
			const steps = 256
			var sum, norm float64
			for s := range steps {
				y := ((float64(s)+0.5)/steps - 0.5) * c.support
				w := c.density(y)
				norm += w
				sum += w * cdf(px+(py+y)*ny/nx)
			}
			out[i] = sum / norm
		}
		return out
	}
	// chi2 is the mean squared deviation in units of the binomial variance, about 1 when the image follows the prediction.
	chi2 := func(img *CameraImage, want []float64) float64 {
		var sum, n float64
		for i, p := range want {
			if p > 0.02 && p < 0.98 {
				d := float64(img.Pix[i].X) - p
				sum += d * d * samples / (p * (1 - p))
				n++
			}
		}
		return sum / n
	}
	cases := filterCases()
	predictions := make([][]float64, len(cases))
	for i, c := range cases {
		predictions[i] = predict(c)
	}
	for i, c := range cases {
		img, err := renderSceneCamera(stripScene(angle, 0), cam, CameraRenderOptions{Width: size, Height: size, Samples: samples, DirectOnly: true, Filter: c.filter, FilterWidth: c.width})
		if err != nil {
			t.Fatal(err)
		}
		for j, p := range predictions[i] {
			if d := math.Abs(float64(img.Pix[j].X) - p); !(d <= 5*math.Sqrt(p*(1-p)/samples)+8.0/samples) {
				t.Errorf("%v: pixel (%d, %d) = %v, want %v", c, j%size, j/size, img.Pix[j].X, p)
			}
		}
		for j, other := range cases {
			got := chi2(img, predictions[j])
			if j == i && !(got <= 1.7) {
				t.Errorf("%v: chi-square per pixel %v against its own profile", c, got)
			}
			if j != i && !(got >= 2.5) {
				t.Errorf("%v: chi-square per pixel %v against the profile of %v, too close to tell them apart", c, got, other)
			}
		}
	}
}

func TestPixelFilterThinLineAliasing(t *testing.T) {
	const width, height, samples, slope = 12, 32, 2048, 0.125
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, float32(width)/height, 0.1, 100)
	// The line is 0.3 pixels wide and crosses four pixel columns over the image height.
	scene := stripScene(float32(math.Atan(slope)), 0.3*2.0/height)
	// The image's centroid along a row should follow the line. Aliasing holds it back and lets it jump between pixel centers, the staircase of a jagged line; its deviation from the line, in pixels, measures that.
	staircase := func(filter PixelFilter) float64 {
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: width, Height: height, Samples: samples, DirectOnly: true, Filter: filter})
		if err != nil {
			t.Fatal(err)
		}
		var square float64
		for y := range height {
			var sum, moment float64
			for x := range width {
				v := float64(img.At(x, y).X)
				sum += v
				moment += v * (float64(x) + 0.5 - width/2)
			}
			d := moment/sum - (float64(y)+0.5-height/2)*slope
			square += d * d / height
		}
		return math.Sqrt(square)
	}
	// Convolving the line with each filter and sampling at pixel centers predicts 0.20 and 0.034 pixels before noise.
	box, bh := staircase(PixelFilterBox), staircase(PixelFilterBlackmanHarris)
	t.Logf("staircase: box %.3f pixels, blackman-harris %.3f", box, bh)
	if !(box > 0.15 && bh < box/3) {
		t.Fatalf("staircase: box %v pixels, blackman-harris %v, want less than a third", box, bh)
	}
}

func TestPixelFilterKeepsUnitWeight(t *testing.T) {
	scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Mesh: cameraQuad(100), Material: Material{Emissive: math3d.Vec3One()}}}}
	for _, c := range filterCases() {
		img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 4, Height: 4, Samples: 16, AdaptiveError: 0.1, Filter: c.filter, FilterWidth: c.width})
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range img.Pix {
			if p != math3d.Vec3One() {
				t.Fatalf("%v: pixel %d of a uniform emitter = %v", c, i, p)
			}
		}
	}
}

func TestPixelFilterDefaultKeepsUniformJitterStream(t *testing.T) {
	const size, samples, seed = 8, 64, 9
	// The emitter's edge runs along the image diagonal, so sample (u, v) of a diagonal pixel is lit exactly when u > v, and every other pixel lies entirely on one side.
	img, err := renderSceneCamera(stripScene(math.Pi/4, 0), frontCamera(), CameraRenderOptions{Width: size, Height: size, Samples: samples, DirectOnly: true, Seed: seed})
	if err != nil {
		t.Fatal(err)
	}
	for y := range size {
		for x := range size {
			var want float32
			if x > y {
				want = 1
			}
			if x == y {
				for s := range samples {
					rng := newTexelRNG(seed, uint64(x), uint64(y), uint64(s))
					u := rng.float32()
					v := rng.float32()
					if u > v {
						want += 1.0 / samples
					}
				}
			}
			if got := img.At(x, y).X; got != want {
				t.Errorf("pixel (%d, %d) = %v, want %v from the first two draws of each sample", x, y, got, want)
			}
		}
	}
}

func TestPixelFilterDefaultsAndDeterminism(t *testing.T) {
	scene := cornerScene()
	scene.Meshes[3].Material = Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4}, Roughness: 0.5, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.4, 0.2}, Radius: 0.1}}
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	render := func(t *testing.T, o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	base := CameraRenderOptions{Width: 20, Height: 15, Samples: 24, Bounces: 2, Seed: 5, Workers: 1}
	everything := base
	everything.AdaptiveError = 0.05
	everything.DepthOfField = &dof
	everything.TransmissiveShadows = true
	everything.Caustics = &CausticsOptions{}
	everything.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
	for name, o := range map[string]CameraRenderOptions{"plain": base, "every CPU option": everything} {
		t.Run(name, func(t *testing.T) {
			zero := render(t, o)
			explicit := o
			explicit.Filter, explicit.FilterWidth = PixelFilterBox, 1
			assertImagesBitIdentical(t, zero, render(t, explicit))
			seen := []*CameraImage{zero}
			for _, c := range filterCases()[1:] {
				o := o
				o.Filter, o.FilterWidth = c.filter, c.width
				a := render(t, o)
				assertImagesBitIdentical(t, a, render(t, o))
				o.Workers = 7
				b := render(t, o)
				assertImagesBitIdentical(t, a, b)
				if !(o.AdaptiveError <= 0) {
					if !slices.Equal(a.SamplePlan.Counts, b.SamplePlan.Counts) {
						t.Fatalf("%v: worker-dependent sample plan", c)
					}
					o.AdaptiveError, o.SamplePlan = 0, a.SamplePlan
					assertImagesBitIdentical(t, a, render(t, o))
				}
				for _, other := range seen {
					if slices.Equal(a.Pix, other.Pix) {
						t.Fatalf("%v: the filter had no effect", c)
					}
				}
				seen = append(seen, a)
			}
		})
	}
	wide := base
	wide.Filter = PixelFilterBlackmanHarris
	explicit := wide
	explicit.FilterWidth = 1.5
	assertImagesBitIdentical(t, render(t, wide), render(t, explicit))
}

func TestPixelFilterValidation(t *testing.T) {
	for _, o := range []CameraRenderOptions{
		{Filter: PixelFilterBlackmanHarris + 1},
		{FilterWidth: -1},
		{FilterWidth: MinCameraFilterWidth / 2},
		{FilterWidth: MaxCameraFilterWidth * 1.01},
		{FilterWidth: math.NaN()},
		{FilterWidth: math.Inf(1)},
	} {
		o.Width, o.Height = 1, 1
		if _, err := renderSceneCamera(&Scene{}, frontCamera(), o); err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") {
			t.Errorf("filter %v width %v: err = %v, want a lightbake error", o.Filter, o.FilterWidth, err)
		}
	}
	for _, w := range []float64{MinCameraFilterWidth, MaxCameraFilterWidth} {
		for f := PixelFilterBox; f <= PixelFilterBlackmanHarris; f++ {
			if _, err := renderSceneCamera(&Scene{}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1, Filter: f, FilterWidth: w}); err != nil {
				t.Errorf("%v width %v: %v", f, w, err)
			}
		}
	}
}

func TestPixelFilterGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	scene := cornerScene()
	o := CameraRenderOptions{Width: 41, Height: 27, Samples: 4, Bounces: 2, Filter: PixelFilterBlackmanHarris}
	cpu, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	o.Hardware = hw
	for _, mode := range []struct {
		name             string
		shadows, shading bool
	}{{"traversal", false, false}, {"shadows", true, false}, {"shading", true, true}} {
		o.HardwareShadows, o.HardwareShading = mode.shadows, mode.shading
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total += c.Len()
			delta += c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.005*total) {
			t.Fatalf("%s: radiance difference %v over %v", mode.name, delta, total)
		}
	}
}
