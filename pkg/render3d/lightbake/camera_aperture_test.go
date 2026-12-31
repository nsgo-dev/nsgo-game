package lightbake

import (
	"math"
	"math/cmplx"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	bokehSize   = 48
	bokehRadius = 14.0
	// bokehBlur is the radius in pixels of the highlight itself, which softens the bokeh's edge.
	bokehBlur = 2.0
)

// renderBokeh renders a small emissive sphere far behind the focal plane, or halfway in front of it, whose round bokeh has a radius of bokehRadius pixels.
func renderBokeh(t *testing.T, aperture CameraAperture, foreground bool) *CameraImage {
	t.Helper()
	const fov, near = 0.1, 0.1
	focus, depth := 1.0, 100.0
	if foreground {
		focus, depth = 10, 5
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, fov, 1, near, 1000)
	fwd := cam.Forward()
	d := render3d.DepthOfFieldConfigFromCamera(cam, float32(focus), 1, 1)
	d.LensBlur = float32(bokehRadius / bokehSize * depth / math.Abs(depth-focus))
	sphere, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	// The primitive has a diameter of 1.
	size := float32(2 * bokehBlur * 2 * depth * math.Tan(fov/2) / bokehSize)
	scene := &Scene{Meshes: []StaticMesh{{
		Object:   "highlight",
		Mesh:     sphere,
		World:    math3d.Translate(fwd.Scale(float32(depth))).Mul(math3d.Scale(math3d.Vec3{X: size, Y: size, Z: size})),
		Material: Material{Emissive: math3d.Vec3One()},
	}}}
	img, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: bokehSize, Height: bokehSize, Samples: 1024, DirectOnly: true, Sampler: CameraSamplerSobol, DepthOfField: &d, Aperture: aperture})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// bokehAt returns the center of pixel i relative to the middle of the image, with y up.
func bokehAt(i int) (x, y float64) {
	return float64(i%bokehSize) + 0.5 - bokehSize/2, bokehSize/2 - float64(i/bokehSize) - 0.5
}

// bokehMask returns the pixels the bokeh covers, those at least half as bright as its middle.
func bokehMask(img *CameraImage) (mask []bool, area int) {
	var middle float32
	const r = 4
	for y := bokehSize/2 - r; y < bokehSize/2+r; y++ {
		for x := bokehSize/2 - r; x < bokehSize/2+r; x++ {
			middle += img.At(x, y).X / (4 * r * r)
		}
	}
	mask = make([]bool, len(img.Pix))
	for i, c := range img.Pix {
		if c.X > middle/2 {
			mask[i] = true
			area++
		}
	}
	return mask, area
}

// bokehHarmonic returns the radiance-weighted mean of (x + iy)^k over the bokeh in units of bokehRadius. Such a mean is unchanged by a round blur, so the highlight's own size does not enter it, and it is zero for a round bokeh.
func bokehHarmonic(img *CameraImage, k float64) complex128 {
	var sum complex128
	var total float64
	for i, c := range img.Pix {
		x, y := bokehAt(i)
		sum += complex(float64(c.X), 0) * cmplx.Pow(complex(x/bokehRadius, y/bokehRadius), complex(k, 0))
		total += float64(c.X)
	}
	return sum / complex(total, 0)
}

// inPolygon reports whether (x, y) lies in the regular polygon with the area of the unit disk that has the middle of a side at angle rotation.
func inPolygon(x, y float64, sides int, rotation float64) bool {
	n := float64(sides)
	apothem := math.Sqrt(math.Pi / (n * math.Tan(math.Pi/n)))
	for i := range sides {
		s, c := math.Sincos(rotation + 2*math.Pi*float64(i)/n)
		if x*c+y*s > apothem*(1+1e-6) {
			return false
		}
	}
	return true
}

// polygonHarmonic integrates what bokehHarmonic measures over inPolygon's polygon.
func polygonHarmonic(sides int, rotation, k float64) complex128 {
	const steps = 600
	var sum complex128
	count := 0
	for i := range steps * steps {
		x, y := 4*(float64(i%steps)+0.5)/steps-2, 4*(float64(i/steps)+0.5)/steps-2
		if inPolygon(x, y, sides, rotation) {
			sum += cmplx.Pow(complex(x, y), complex(k, 0))
			count++
		}
	}
	return sum / complex(float64(count), 0)
}

func TestBokehTakesTheShapeOfTheBlades(t *testing.T) {
	round := renderBokeh(t, CameraAperture{}, false)
	roundMask, roundArea := bokehMask(round)
	if want := math.Pi * bokehRadius * bokehRadius; !(math.Abs(float64(roundArea)-want) <= 0.04*want) {
		t.Fatalf("round bokeh covers %d pixels, want about %.0f", roundArea, want)
	}
	if h := cmplx.Abs(bokehHarmonic(round, 6)); !(h <= 0.015) {
		t.Errorf("round bokeh has a sixfold harmonic of %v", h)
	}
	var roundTotal float64
	for _, c := range round.Pix {
		roundTotal += float64(c.X)
	}
	for _, rotation := range []float64{0, 0.2, math.Pi / 6, -0.3} {
		img := renderBokeh(t, CameraAperture{Blades: 6, BladeRotation: rotation}, false)
		mask, area := bokehMask(img)
		if !(math.Abs(float64(area-roundArea)) <= 0.03*float64(roundArea)) {
			t.Errorf("rotation %v: hexagon covers %d pixels, the round bokeh %d", rotation, area, roundArea)
		}
		var total float64
		misses, roundMisses := 0, 0
		for i, c := range img.Pix {
			total += float64(c.X)
			x, y := bokehAt(i)
			want := inPolygon(x/bokehRadius, y/bokehRadius, 6, rotation)
			if mask[i] != want {
				misses++
			}
			if roundMask[i] != want {
				roundMisses++
			}
		}
		if !(math.Abs(total-roundTotal) <= 0.03*roundTotal) {
			t.Errorf("rotation %v: hexagon carries %v of radiance, the round bokeh %v", rotation, total, roundTotal)
		}
		if 2*misses > roundMisses {
			t.Errorf("rotation %v: bokeh differs from the hexagon in %d pixels, a circle in %d", rotation, misses, roundMisses)
		}
		got, want := bokehHarmonic(img, 6), polygonHarmonic(6, rotation, 6)
		t.Logf("rotation %v: area %d of %d, %d mismatches (circle %d), harmonic %.4f, want %.4f", rotation, area, roundArea, misses, roundMisses, got, want)
		if !(cmplx.Abs(want) >= 0.05) || !(cmplx.Abs(got-want) <= 0.015) {
			t.Errorf("rotation %v: sixfold harmonic %v, want %v", rotation, got, want)
		}
	}
}

// Odd blades tell the bokeh behind the focal plane from the upside-down one in front of it.
func TestBokehOrientation(t *testing.T) {
	for _, foreground := range []bool{false, true} {
		rotation := 0.25
		img := renderBokeh(t, CameraAperture{Blades: 3, BladeRotation: rotation}, foreground)
		if foreground {
			rotation += math.Pi
		}
		got, want := bokehHarmonic(img, 3), polygonHarmonic(3, rotation, 3)
		t.Logf("foreground %v: harmonic %.4f, want %.4f", foreground, got, want)
		if !(cmplx.Abs(want) >= 0.2) || !(cmplx.Abs(got-want) <= 0.03) {
			t.Errorf("foreground %v: threefold harmonic %v, want %v", foreground, got, want)
		}
	}
}

func TestBokehRatio(t *testing.T) {
	for _, a := range []CameraAperture{{Ratio: 2}, {Blades: 6, BladeRotation: 0.4, Ratio: 2}, {Ratio: 1}, {Ratio: 0.8}} {
		img := renderBokeh(t, a, false)
		var mx, my, total float64
		for i, c := range img.Pix {
			x, y := bokehAt(i)
			w := float64(c.X)
			mx, my, total = mx+w*x*x, my+w*y*y, total+w
		}
		// The bokeh's variance along an axis adds to that of the highlight's disk and of the pixel's box.
		const soft = bokehBlur*bokehBlur/4 + 1.0/12
		w, h := math.Sqrt(mx/total-soft), math.Sqrt(my/total-soft)
		_, area := bokehMask(img)
		t.Logf("%+v: standard deviations %.3f by %.3f pixels, area %d", a, w, h, area)
		if got := h / w; !(math.Abs(got-a.Ratio) <= 0.03*a.Ratio) {
			t.Errorf("%+v: bokeh is %v times as tall as wide", a, got)
		}
		if a.Blades == 0 && !(math.Abs(h-bokehRadius/2) <= 0.03*bokehRadius/2) {
			t.Errorf("%+v: bokeh height changed: standard deviation %v, want %v", a, h, bokehRadius/2)
		}
		if a.Blades == 0 && a.Ratio == 2 {
			mask, _ := bokehMask(img)
			wide, tall := 0, 0
			for i := range bokehSize {
				if mask[bokehSize/2*bokehSize+i] {
					wide++
				}
				if mask[i*bokehSize+bokehSize/2] {
					tall++
				}
			}
			if !(math.Abs(float64(tall)-2*bokehRadius) <= 2) || !(math.Abs(float64(wide)-bokehRadius) <= 2) {
				t.Errorf("bokeh is %d pixels tall and %d wide, want %v by %v", tall, wide, 2*bokehRadius, bokehRadius)
			}
		}
	}
}

// Scaled by the square root of a uniform number, uniform points of the rim must cover the polygon evenly.
func TestLensPolygonIsUniform(t *testing.T) {
	const n = 1 << 16
	for _, blades := range []int{3, 4, 5, 6, 9} {
		const rotation = 0.7
		p := newLensPolygon(blades, rotation)
		// Cells of equal area: the triangle fan's sectors, each cut into four rings and two halves.
		cells := make([]int, blades*8)
		for i := range n {
			u, v := float64(sobol(uint32(i), 0))/(1<<32), float64(sobol(uint32(i), 1))/(1<<32)
			y, x := p.rim(v)
			r := math.Sqrt(u)
			x, y = r*x, r*y
			if !inPolygon(x, y, blades, rotation) {
				t.Fatalf("%d blades: (%v, %v) is outside", blades, x, y)
			}
			angle := math.Mod(math.Atan2(y, x)-rotation+math.Pi/float64(blades)+4*math.Pi, 2*math.Pi)
			side := min(int(angle/(2*math.Pi)*float64(blades)), blades-1)
			s, c := math.Sincos(rotation + 2*math.Pi*float64(side)/float64(blades))
			depth, across := (x*c+y*s)/p.apothem, y*c-x*s
			cell := 8*side + 2*min(int(4*depth*depth), 3)
			if across > 0 {
				cell++
			}
			cells[cell]++
		}
		for i, got := range cells {
			if want := float64(n) / float64(len(cells)); !(math.Abs(float64(got)-want) <= 0.02*want) {
				t.Errorf("%d blades: cell %d holds %d points, want about %.0f", blades, i, got, want)
			}
		}
	}
	// With many blades the polygon becomes the disk, point for point.
	p := newLensPolygon(math.MaxInt32, 0)
	for i := range 64 {
		v := float64(i) / 64
		y, x := p.rim(v)
		if s, c := math.Sincos(2 * math.Pi * v); !(math.Hypot(x-c, y-s) <= 1e-6) {
			t.Fatalf("rim(%v) = (%v, %v), want (%v, %v)", v, x, y, c, s)
		}
	}
}

func TestCameraApertureDefaultsAndDeterminism(t *testing.T) {
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	base := CameraRenderOptions{Width: 12, Height: 9, Samples: 24, Bounces: 2, Seed: 5, Workers: 1, DepthOfField: &dof}
	everything := base
	everything.AdaptiveError = 0.05
	everything.TransmissiveShadows = true
	everything.Caustics = &CausticsOptions{Photons: 4000}
	everything.RandomWalkSubsurface = &RandomWalkSubsurfaceOptions{}
	everything.Sampler = CameraSamplerSobol
	for name, scene := range samplerScenes() {
		for kind, o := range map[string]CameraRenderOptions{"depth of field": base, "every CPU option": everything} {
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
				o.Aperture = CameraAperture{Ratio: 1, BladeRotation: 0.5}
				assertImagesBitIdentical(t, zero, render(o))
				o.Aperture = CameraAperture{Blades: 5, BladeRotation: 0.5, Ratio: 1.5}
				a := render(o)
				if slices.Equal(a.Pix, zero.Pix) {
					t.Fatal("the aperture had no effect")
				}
				o.Workers = 7
				b := render(o)
				assertImagesBitIdentical(t, a, b)
				if o.AdaptiveError > 0 {
					if !slices.Equal(a.SamplePlan.Counts, b.SamplePlan.Counts) {
						t.Fatal("worker-dependent sample plan")
					}
					o.AdaptiveError, o.SamplePlan = 0, a.SamplePlan
					assertImagesBitIdentical(t, a, render(o))
				}
			})
		}
	}
	pinhole := CameraRenderOptions{Width: 12, Height: 9, Samples: 4}
	explicit := pinhole
	explicit.Aperture.Ratio = 1
	var images [2]*CameraImage
	for i, o := range []CameraRenderOptions{pinhole, explicit} {
		img, err := renderSceneCamera(cornerScene(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		images[i] = img
	}
	assertImagesBitIdentical(t, images[0], images[1])
}

func TestCameraApertureValidation(t *testing.T) {
	dof := render3d.DepthOfFieldConfigFromCamera(frontCamera(), 4, 1, 5)
	render := func(d *render3d.DepthOfFieldConfig, a CameraAperture) error {
		_, err := renderSceneCamera(&Scene{}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1, DepthOfField: d, Aperture: a})
		return err
	}
	for _, a := range []CameraAperture{{}, {Blades: 3}, {Blades: math.MaxInt}, {Blades: 6, BladeRotation: -1e9}, {Ratio: MinApertureRatio}, {Ratio: MaxApertureRatio}} {
		if err := render(&dof, a); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	bad := []CameraAperture{{Blades: -1}, {Blades: 1}, {Blades: 2}, {BladeRotation: math.NaN()}, {BladeRotation: math.Inf(1)}, {Ratio: -1}, {Ratio: math.NaN()}, {Ratio: math.Inf(1)}, {Ratio: MinApertureRatio / 2}, {Ratio: MaxApertureRatio * 2}}
	for _, a := range bad {
		if err := render(&dof, a); err == nil || !strings.HasPrefix(err.Error(), "lightbake: aperture") {
			t.Errorf("%+v: err = %v, want a lightbake aperture error", a, err)
		}
	}
	for _, a := range []CameraAperture{{Blades: 6}, {Ratio: 2}} {
		if err := render(nil, a); err == nil || !strings.Contains(err.Error(), "needs DepthOfField") {
			t.Errorf("%+v without depth of field: err = %v", a, err)
		}
	}
}

func TestCameraApertureGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	dof := render3d.DepthOfFieldConfigFromCamera(cornerCamera(), 3, 0.5, 6)
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 2, DepthOfField: &dof, Aperture: CameraAperture{Blades: 5, BladeRotation: 0.3, Ratio: 2}}
	render := func(o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(cornerScene(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	difference := func(a, b *CameraImage) float32 {
		var total, delta float32
		for i, c := range a.Pix {
			total += c.Len()
			delta += c.Sub(b.Pix[i]).Len()
		}
		return delta / total
	}
	cpu := render(o)
	round := o
	round.Aperture = CameraAperture{}
	if d := difference(cpu, render(round)); !(d > 0.02) {
		t.Fatalf("the aperture changes only %v of the radiance", d)
	}
	o.Hardware = hw
	for mode := range 4 {
		// The last mode traces through the native ray query where the adapter has one and as mode 0 does elsewhere. Recording a pass keeps the shading, and so the CPU's samples, on the CPU: TestRayQueryCameraOptions holds the camera shader's aperture to it.
		o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = mode == 1 || mode == 2, mode == 2, mode == 3
		o.Passes = 0
		if mode == 3 {
			o.Passes = PassDepth
		}
		d := difference(cpu, render(o))
		t.Logf("GPU mode %d: difference %.5f of the radiance", mode, d)
		if !(d < 0.005) {
			t.Errorf("GPU mode %d: differs from the CPU by %v of the radiance", mode, d)
		}
	}
}
