package lightbake

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"

	"github.com/nsgo-dev/nsgo/gpu"
)

// allDispersive returns scene with dispersion d on every material.
func allDispersive(scene *Scene, d float32) *Scene {
	for i := range scene.Meshes {
		scene.Meshes[i].Material.Dispersion = d
	}
	return scene
}

const (
	prismSlope  = math.Pi / 9 // half the 40 degree angle between the prism's two refracting faces
	prismScreen = 4.0         // x of the plane the refracted beam lands on
)

// prismMesh returns a prism along Z with its apex up, whose slanted faces meet at 2 prismSlope.
func prismMesh() render3d.Mesh {
	b := float32(2 * math.Tan(prismSlope))
	apex, left, right := math3d.Vec3{Y: 1}, math3d.Vec3{X: -b, Y: -1}, math3d.Vec3{X: b, Y: -1}
	var m render3d.Mesh
	face := func(points ...math3d.Vec3) {
		n := points[1].Sub(points[0]).Cross(points[2].Sub(points[0])).Norm()
		t := points[2].Sub(points[1]).Norm()
		first := uint32(len(m.Positions))
		for i, p := range points {
			m.Positions, m.Normals = append(m.Positions, p), append(m.Normals, n)
			m.Tangents = append(m.Tangents, math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: 1})
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(i & 1), Y: float32(i >> 1)})
			if i >= 2 {
				m.Indices = append(m.Indices, first, first+uint32(i)-1, first+uint32(i))
			}
		}
	}
	front, back := math3d.Vec3{Z: 1}, math3d.Vec3{Z: -1}
	side := func(a, b math3d.Vec3) { face(a.Add(back), a.Add(front), b.Add(front), b.Add(back)) }
	side(left, apex)
	side(apex, right)
	side(right, left)
	face(left.Add(front), right.Add(front), apex.Add(front))
	face(right.Add(back), left.Add(back), apex.Add(back))
	return m
}

// throughPrism follows a ray along +X at height 0 through a prism of index n by Snell's law, the entry face's normal turned by tilt, and returns the height at which it reaches prismScreen, the deviation in radians and the cosine to the exit face inside the prism.
func throughPrism(n, tilt float64) (y, deviation, inside float64) {
	r1 := math.Asin(math.Sin(prismSlope+tilt)/n) - tilt
	r2 := 2*prismSlope - r1
	out := math.Asin(n * math.Sin(r2))
	deviation = out - prismSlope
	// Inside, the ray descends at prismSlope - r1 from the entry face to the exit face, x = tan(prismSlope) (1 - y).
	tan, down := math.Tan(prismSlope), math.Tan(prismSlope-r1)
	x := (tan + tan*tan*down) / (1 - tan*down)
	yExit := -down * (x + tan)
	return yExit - math.Tan(deviation)*(prismScreen-x), deviation, math.Cos(r2)
}

// cauchy is the index of refraction KHR_materials_dispersion gives at nm nanometers.
func cauchy(ior, dispersion, nm float64) float64 {
	return ior + (ior-1)*dispersion/20*(523655/(nm*nm)-1.5168)
}

// whiteLine calls visit with each nanometer of white light: its linear RGB color, without the negative channels no display can show, over the sum of all. It reads the CIE 1931 color matching functions off Wyman, Sloan and Shirley's fits, independent of the table the tracer uses.
func whiteLine(visit func(nm float64, rgb [3]float64)) {
	lobe := func(x, height, center, left, right float64) float64 {
		k := right
		if x < center {
			k = left
		}
		return height * math.Exp(-0.5*(x-center)*(x-center)*k*k)
	}
	at := func(l float64) (c [3]float64) {
		x := lobe(l, 0.362, 442, 0.0624, 0.0374) + lobe(l, 1.056, 599.8, 0.0264, 0.0323) + lobe(l, -0.065, 501.1, 0.0490, 0.0382)
		y := lobe(l, 0.821, 568.8, 0.0213, 0.0247) + lobe(l, 0.286, 530.9, 0.0613, 0.0322)
		z := lobe(l, 1.217, 437, 0.0845, 0.0278) + lobe(l, 0.681, 459, 0.0385, 0.0725)
		return [3]float64{
			max(3.2404542*x-1.5371385*y-0.4985314*z, 0),
			max(-0.9692660*x+1.8760108*y+0.0415560*z, 0),
			max(0.0556434*x-0.2040259*y+1.0572252*z, 0),
		}
	}
	var total [3]float64
	for l := 380.5; l < 720; l++ {
		for i, c := range at(l) {
			total[i] += c
		}
	}
	for l := 380.5; l < 720; l++ {
		c := at(l)
		for i := range c {
			c[i] /= total[i]
		}
		visit(l, c)
	}
}

// TestDispersionCauchyIndex checks the index against the definition of the Abbe number, 20 / Dispersion = (n_d - 1) / (n_F - n_C), and its limits.
func TestDispersionCauchyIndex(t *testing.T) {
	for _, tc := range [][2]float32{{1.5, 0.3}, {2.42, 0.36}, {1.62, 0.55}, {1.3, 4}} {
		m := Material{IOR: tc[0], Dispersion: tc[1]}
		if n := m.iorAt(587.6); !(relErr(n, tc[0]) <= 1e-3) {
			t.Errorf("%v: index %v at the d line, want the IOR", tc, n)
		}
		if abbe := (tc[0] - 1) / (m.iorAt(486.1) - m.iorAt(656.3)); !(relErr(abbe, 20/tc[1]) <= 2e-3) {
			t.Errorf("%v: Abbe number %v, want %v", tc, abbe, 20/tc[1])
		}
	}
	strong := Material{Dispersion: 100}
	if n := strong.iorAt(700); n != 1 {
		t.Errorf("index %v at 700 nm, want it kept at air's 1", n)
	}
	strong.Dispersion = math.MaxFloat32
	if n := strong.iorAt(400); !isFinite32(n) || !(n >= 1) {
		t.Errorf("index %v under the largest dispersion, want it finite", n)
	}
}

// TestDispersionSpectrumIsWhite checks that the colors of the drawn wavelengths average to white, stay bounded, and lie where the color matching functions put them.
func TestDispersionSpectrumIsWhite(t *testing.T) {
	const draws = 1 << 18
	var sum, centroid, want [3]float64
	last := wavelength(0)
	for i := range draws {
		w, c := spectrum().sample((float32(i) + 0.5) / draws)
		if !(w >= last && w >= spectrumStart && w <= wavelength(spectrumStart+spectrumBins)) || !(min(c.X, c.Y, c.Z) >= 0) || !(maxChannel(c) <= 3.0001) {
			t.Fatalf("draw %d: %v nm of color %v after %v nm", i, w, c, last)
		}
		last = w
		for j, v := range [3]float32{c.X, c.Y, c.Z} {
			sum[j] += float64(v) / draws
			centroid[j] += float64(v) * float64(w) / draws
		}
	}
	whiteLine(func(nm float64, rgb [3]float64) {
		for j := range want {
			want[j] += nm * rgb[j]
		}
	})
	for j := range sum {
		if !(math.Abs(sum[j]-1) <= 1e-4) || !(math.Abs(centroid[j]-want[j]) <= 2) {
			t.Errorf("channel %d adds up to %v around %v nm, want 1 around %v", j, sum[j], centroid[j], want[j])
		}
	}
	for _, u := range []float32{0, 1 - 1.0/(1<<24)} {
		if w, c := spectrum().sample(u); !(w >= spectrumStart && w <= wavelength(spectrumStart+spectrumBins)) || !isFiniteVec3(c) || c == (math3d.Vec3{}) {
			t.Errorf("draw %v gives %v nm of color %v", u, w, c)
		}
	}
}

// TestDispersionPrismSpectrum shines a narrow white spot light through a prism onto a diffuse screen. The caustic photons spread into a spectrum whose colors and whose red and blue ends land where Snell's law sends them with the Cauchy index, and without dispersion they stay together.
func TestDispersionPrismSpectrum(t *testing.T) {
	const ior, dispersion = 1.52, 4.0
	const rows, height, center = 160, 2.4, -1.7
	render := func(d float32) *CameraImage {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "prism", Mesh: prismMesh(), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: ior, Dispersion: d}},
				{Object: "screen", Mesh: cameraQuad(5), World: math3d.Translate(math3d.Vec3{X: prismScreen}).Mul(math3d.RotateY(-math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
			},
			Lights: []StaticLight{{Kind: LightSpot, Position: math3d.Vec3{X: -1.5}, Direction: math3d.Vec3{X: 1}, Color: math3d.Vec3One(), Intensity: 1e7, OuterConeAngle: 0.006}},
		}
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 3, Y: center}, height, 0.05, 0.1, 10)
		cam.LookAt(math3d.Vec3{X: prismScreen, Y: center}, math3d.Vec3Up())
		return renderProbes(t, scene, cam, CameraRenderOptions{Width: 8, Height: rows, Samples: 4, Bounces: 1, Caustics: &CausticsOptions{Photons: 60000, GatherRadius: 0.02}})
	}
	// profile returns each channel's share of light per row, its mean height, and the heights below which 2% and 98% of all light lies.
	profile := func(img *CameraImage) (mean [3]float64, low, high float64) {
		var row [rows][3]float64
		var total [3]float64
		for i, c := range img.Pix {
			for j, v := range [3]float32{c.X, c.Y, c.Z} {
				row[i/img.Width][j] += float64(v)
				total[j] += float64(v)
			}
		}
		if !(min(total[0], total[1], total[2]) > 0) {
			t.Fatalf("the screen receives %v", total)
		}
		if lo, hi := min(total[0], total[1], total[2]), max(total[0], total[1], total[2]); !(hi <= 1.06*lo) {
			t.Errorf("the spectrum adds up to %v, want white", total)
		}
		low, high = math.NaN(), math.NaN()
		sum := 0.0
		for i := rows - 1; i >= 0; i-- {
			y := center + height/2 - (float64(i)+0.5)*height/rows
			for j := range mean {
				share := row[i][j] / total[j]
				mean[j] += y * share
				sum += share / 3
			}
			if math.IsNaN(low) && sum >= 0.02 {
				low = y
			}
			if math.IsNaN(high) && sum >= 0.98 {
				high = y
			}
		}
		return mean, low, high
	}

	mean, low, high := profile(render(dispersion))
	var want [3]float64
	var blue, red, sum float64
	whiteLine(func(nm float64, rgb [3]float64) {
		y, _, _ := throughPrism(cauchy(ior, dispersion, nm), 0)
		for j := range want {
			want[j] += y * rgb[j]
		}
		sum += (rgb[0] + rgb[1] + rgb[2]) / 3
		if blue == 0 && sum >= 0.02 {
			blue = nm
		}
		if red == 0 && sum >= 0.98 {
			red = nm
		}
	})
	for j := range want {
		if !(math.Abs(mean[j]-want[j]) <= 0.02) {
			t.Errorf("channel %d lands around %v, want %v", j, mean[j], want[j])
		}
	}
	if !(mean[0]-mean[1] > 0.1 && mean[1]-mean[2] > 0.1) {
		t.Errorf("red, green and blue land around %v, want them apart", mean)
	}
	for name, end := range map[string]struct{ nm, y float64 }{"blue": {blue, low}, "red": {red, high}} {
		y, deviation, _ := throughPrism(cauchy(ior, dispersion, end.nm), 0)
		// The distance from the exit face turns the height into an angle.
		reach := math.Cos(deviation) * math.Cos(deviation) / (prismScreen - math.Tan(prismSlope))
		if off := math.Abs(end.y-y) * reach * 180 / math.Pi; !(off <= 0.6) {
			t.Errorf("the %s end, %v nm, lands at %v, want %v for a deviation of %.1f degrees (%.2f degrees off)", name, end.nm, end.y, y, deviation*180/math.Pi, off)
		}
	}
	_, deviationBlue, _ := throughPrism(cauchy(ior, dispersion, blue), 0)
	_, deviationRed, _ := throughPrism(cauchy(ior, dispersion, red), 0)
	if spread := (deviationBlue - deviationRed) * 180 / math.Pi; !(spread >= 8) {
		t.Fatalf("the ends lie only %v degrees apart, too close to tell", spread)
	}

	mean, low, high = profile(render(0))
	if y, _, _ := throughPrism(ior, 0); !(max(math.Abs(mean[0]-y), math.Abs(mean[2]-y)) <= 0.01) || !(high-low <= 0.15) {
		t.Errorf("without dispersion the beam lands around %v from %v to %v, want it together at %v", mean, low, high, y)
	}
}

// TestDispersionSeenThroughPrism looks through the prism at a white panel that ends at the height one wavelength reaches, so each channel shows the share of its light that is bent further, on a plain and on a normal-mapped entry face.
func TestDispersionSeenThroughPrism(t *testing.T) {
	const ior, dispersion = 1.52, 4.0
	tilted := math3d.Vec3{X: 131.0/255*2 - 1, Y: 128.0/255*2 - 1, Z: 1}.Norm()
	for name, tc := range map[string]struct {
		normal image.Image
		tilt   float64
	}{
		"flat": {},
		// The tangent points up the entry face, so the map leans its normal toward the apex.
		"normal-mapped": {constantImage(color.NRGBA{R: 131, G: 128, B: 255, A: 255}), math.Atan2(float64(tilted.X), float64(tilted.Z))},
	} {
		for _, split := range []float64{470, 530, 600} {
			edge, _, _ := throughPrism(cauchy(ior, dispersion, split), tc.tilt)
			scene := &Scene{Meshes: []StaticMesh{
				{Object: "prism", Mesh: prismMesh(), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: ior, Dispersion: dispersion, NormalTexture: tc.normal, NormalScale: 1}},
				{Object: "panel", Mesh: cameraQuad(5), World: math3d.Translate(math3d.Vec3{X: prismScreen, Y: float32(edge) - 5}).Mul(math3d.RotateY(-math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), Unlit: true}},
			}}
			cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: -3}, 0.001, 1, 0.1, 20)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
			got := renderProbes(t, scene, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 15, Bounces: 2, Seed: 4}).Pix[0]
			var want [3]float64
			whiteLine(func(nm float64, rgb [3]float64) {
				if nm > split {
					return
				}
				n := cauchy(ior, dispersion, nm)
				_, _, inside := throughPrism(n, tc.tilt)
				through := (1 - schlickScalar(dielectricF0(ior), float32(math.Cos(prismSlope+tc.tilt)))) * (1 - fresnelDielectric(float32(inside), float32(1/n)))
				for j := range want {
					want[j] += rgb[j] * float64(through)
				}
			})
			for j, v := range [3]float32{got.X, got.Y, got.Z} {
				if !(math.Abs(float64(v)-want[j]) <= 0.035) {
					t.Errorf("%s: beyond %v nm the panel shows %v, want %v", name, split, got, want)
					break
				}
			}
		}
	}
}

// tangentSphere is smoothUVSphere with the tangents a normal map needs, along the parallels.
func tangentSphere(r float32, segU, segV int) render3d.Mesh {
	mesh := smoothUVSphere(r, segU, segV)
	mesh.Tangents = make([]math3d.Vec4, len(mesh.Positions))
	for i, n := range mesh.Normals {
		side := math3d.Vec3{X: -n.Z, Z: n.X}
		if side.LenSq() < 1e-6 {
			side = math3d.Vec3{X: 1}
		}
		side = side.Norm()
		mesh.Tangents[i] = math3d.Vec4{X: side.X, Y: side.Y, Z: side.Z, W: 1}
	}
	return mesh
}

// TestDispersionWhiteFurnace looks at dispersive glass balls in a uniform white sky, smooth, rough, normal-mapped and absorbing nothing: they stay as bright as without dispersion and take no color.
func TestDispersionWhiteFurnace(t *testing.T) {
	tilt := constantImage(color.NRGBA{R: 160, G: 128, B: 240, A: 255})
	for name, m := range map[string]Material{
		"smooth":        {IOR: 1.5},
		"diamond":       {IOR: 2.42},
		"rough":         {IOR: 1.5, Roughness: 0.4},
		"normal-mapped": {IOR: 1.5, Roughness: 0.1, NormalTexture: tilt, NormalScale: 1},
		"half diffuse":  {IOR: 1.5, Roughness: 0.2, Transmission: 0.5},
	} {
		mean := func(d float32) (c math3d.Vec3) {
			m := m
			m.BaseColor, m.Dispersion = math3d.Vec3One(), d
			if m.Transmission == 0 {
				m.Transmission = 1
			}
			img := renderProbes(t, &Scene{
				Meshes: []StaticMesh{{Object: "ball", Mesh: tangentSphere(0.5, 32, 24), World: math3d.Mat4Identity(), Material: m}},
				Sky:    whiteSky(),
			}, scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 0.8, 1, 0.1, 10), CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 24, Seed: 3})
			for _, p := range img.Pix {
				c = c.Add(p.Scale(1.0 / 256))
			}
			return c
		}
		// 65536 draws of a wavelength color whose standard deviation is about 1 leave an error of 0.004 per channel.
		plain, split := mean(0), mean(1)
		if d := max(split.X, split.Y, split.Z) - min(split.X, split.Y, split.Z); !(d <= 0.02) || !(maxDifference(plain, split) <= 0.02) {
			t.Errorf("%s: %v with dispersion and %v without, want the same white", name, split, plain)
		}
	}
}

// TestDispersionDirectOnlySky refracts the sky through an open pane with DirectOnly, which samples the environment in code of its own, with and without a random subsurface walk or a normal map, and compares it with a path of one bounce, which sees the same light.
func TestDispersionDirectOnlySky(t *testing.T) {
	tangents := make([]math3d.Vec4, 4)
	for i := range tangents {
		tangents[i] = math3d.Vec4{X: 1, W: 1}
	}
	mesh := cameraQuad(4)
	mesh.Tangents = tangents
	for name, m := range map[string]Material{
		"plain":         {Transmission: 1},
		"normal-mapped": {Transmission: 1, NormalTexture: constantImage(color.NRGBA{R: 128, G: 150, B: 240, A: 255}), NormalScale: 1},
		"random walk":   {Transmission: 0.9, Subsurface: render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}, Radius: 0.1}},
	} {
		m.BaseColor, m.IOR = math3d.Vec3One(), 1.5
		// The view meets the pane aslant from above, and the sky below darkens with the angle.
		view := math3d.Vec3{Y: 0.9, Z: 0.436}.Norm()
		cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.01, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		render := func(d float32, o CameraRenderOptions) (c math3d.Vec3) {
			m := m
			m.Dispersion = d
			o.Width, o.Height, o.Samples, o.Seed, o.RandomWalkSubsurface = 4, 4, 1<<12, 6, &RandomWalkSubsurfaceOptions{}
			img := renderProbes(t, &Scene{
				Meshes: []StaticMesh{{Object: "pane", Mesh: mesh, World: math3d.Mat4Identity(), Material: m}},
				Sky:    Sky{Enabled: true, Gradient: true, Ground: math3d.Vec3{X: 4, Y: 4, Z: 4}},
			}, cam, o)
			for _, p := range img.Pix {
				c = c.Add(p.Scale(1.0 / 16))
			}
			return c
		}
		direct, path := render(8, CameraRenderOptions{DirectOnly: true}), render(8, CameraRenderOptions{Bounces: 1})
		if d := maxDifference(direct, path); !(d <= 0.05*maxChannel(path)) {
			t.Errorf("%s: DirectOnly sees %v, a bounce %v", name, direct, path)
		}
		// Red bends least and so sees further down, where the sky is brighter.
		if !(direct.X > 1.04*direct.Z) {
			t.Errorf("%s: DirectOnly sees %v, want more red than blue", name, direct)
		}
		if plain := render(0, CameraRenderOptions{DirectOnly: true}); plain.X != plain.Z {
			t.Errorf("%s: DirectOnly sees %v without dispersion, want gray", name, plain)
		}
	}
}

// TestDispersionDirectOnlyPasses checks that DirectOnly files the sky a dispersive pane refracts under the transmission pass, as it does without dispersion: the pass is decided by the number scatter draws after the wavelength, not by the wavelength's own.
func TestDispersionDirectOnlyPasses(t *testing.T) {
	view := math3d.Vec3{Y: 0.9, Z: 0.436}.Norm()
	cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.01, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	render := func(d float32) (glossy, transmission float64) {
		img := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "pane", Mesh: cameraQuad(4), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, Dispersion: d}}},
			Sky:    Sky{Enabled: true, Gradient: true, Ground: math3d.Vec3{X: 4, Y: 4, Z: 4}},
		}, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 1 << 10, Seed: 6, DirectOnly: true, Passes: PassLight})
		for i := range img.Pix {
			glossy += float64(luminance(lobeLight(&img.Passes.Glossy, i))) / 16
			transmission += float64(luminance(lobeLight(&img.Passes.Transmission, i))) / 16
		}
		return glossy, transmission
	}
	plainGlossy, plainTransmission := render(0)
	glossy, transmission := render(8)
	if !(plainTransmission > 5*plainGlossy) {
		t.Fatalf("without dispersion: glossy %v, transmission %v, want mostly transmission", plainGlossy, plainTransmission)
	}
	if !(math.Abs(glossy-plainGlossy) <= 0.2*plainGlossy+0.01*plainTransmission) {
		t.Errorf("dispersive glossy pass %v, want about %v as without dispersion (transmission %v, %v)", glossy, plainGlossy, transmission, plainTransmission)
	}
}

// TestDispersionOffRendersSameBits checks that dispersion 0, and any dispersion where nothing refracts or the index is air's, render the bits of materials that never mention it, with every option and through the GPU lighting pass.
func TestDispersionOffRendersSameBits(t *testing.T) {
	scene := func(d float32) *Scene {
		s := layeredCorner()
		for i := range s.Meshes {
			m := &s.Meshes[i].Material
			if m.Transmission > 0 {
				m.IOR = 1
			}
			m.Dispersion = d
		}
		return s
	}
	hw := openTestGPU(t)
	for name, o := range map[string]CameraRenderOptions{
		"every lobe": everyLobe(),
		"GPU":        {Width: 24, Height: 18, Samples: 2, Bounces: 1, Hardware: hw, HardwareShadows: true, HardwareShading: true},
	} {
		t.Run(name, func(t *testing.T) {
			assertImagesBitIdentical(t, renderProbes(t, layeredCorner(), cornerCamera(), o), renderProbes(t, allDispersive(layeredCorner(), 0), cornerCamera(), o))
			assertImagesBitIdentical(t, renderProbes(t, scene(0), cornerCamera(), o), renderProbes(t, scene(3), cornerCamera(), o))
		})
	}
}

// TestDispersionOffDrawsNoWavelength renders gray glass in a gray scene without dispersion, through every code path that refracts: any wavelength drawn there would color its light.
func TestDispersionOffDrawsNoWavelength(t *testing.T) {
	tilt := constantImage(color.NRGBA{R: 128, G: 150, B: 240, A: 255})
	scene := func(normal image.Image, sub render3d.SubsurfaceFeature) *Scene {
		return &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), World: math3d.Translate(math3d.Vec3{Y: -0.6}).Mul(math3d.RotateX(-math.Pi / 2)), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{Object: "ball", Mesh: tangentSphere(0.5, 16, 12), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 0.9, IOR: 1.5, Roughness: 0.1, NormalTexture: normal, NormalScale: 1, Subsurface: sub}},
			},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 3}, Color: math3d.Vec3One(), Intensity: 20}},
			Sky:    whiteSky(),
		}
	}
	wax := render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}, Radius: 0.1}
	for name, s := range map[string]*Scene{"plain": scene(nil, render3d.SubsurfaceFeature{}), "normal-mapped": scene(tilt, render3d.SubsurfaceFeature{}), "random walk": scene(nil, wax)} {
		for _, direct := range []bool{false, true} {
			o := everyLobe()
			o.DirectOnly = direct
			for i, c := range renderProbes(t, s, cornerCamera(), o).Pix {
				if hi := maxChannel(c); !(hi-min(c.X, c.Y, c.Z) <= 1e-4*hi) {
					t.Fatalf("%s, DirectOnly %v: pixel %d is %v, want gray", name, direct, i, c)
				}
			}
		}
	}
}

// TestDispersionShadowRaysStayStraight checks that the light a straight shadow ray carries through a dispersive pane is that of the pane's IOR.
func TestDispersionShadowRaysStayStraight(t *testing.T) {
	render := func(d float32) *CameraImage {
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 0.5}, 0.4, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
		return renderProbes(t, &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(4), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{Object: "pane", Mesh: closedBoxMesh(2, 0.1, 2), World: math3d.Translate(math3d.Vec3{Y: 1}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, Dispersion: d}},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 1}},
		}, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 4, DirectOnly: true, TransmissiveShadows: true})
	}
	plain := render(0)
	if !(plain.Pix[0].X > 0.1) {
		t.Fatalf("the floor below the pane shows %v, want it lit", plain.Pix[0])
	}
	assertImagesBitIdentical(t, plain, render(5))
}

// TestDispersionRendersAreDeterministic checks dispersive glass with every option for any worker count and from run to run, and adaptive sampling with its plan replayed.
func TestDispersionRendersAreDeterministic(t *testing.T) {
	o := everyLobe()
	scene := func() *Scene { return allDispersive(layeredCorner(), 3) }
	o.Workers = 1
	one := renderProbes(t, scene(), cornerCamera(), o)
	assertAllPixelsFiniteNonNegative(t, one)
	assertImagesBitIdentical(t, one, renderProbes(t, scene(), cornerCamera(), o))
	o.Workers = 8
	assertImagesBitIdentical(t, one, renderProbes(t, scene(), cornerCamera(), o))
	if d := imageDifference(t, renderProbes(t, layeredCorner(), cornerCamera(), o), one); !(d >= 0.01) {
		t.Errorf("dispersion changed the render by only %v", d)
	}

	o.Samples, o.AdaptiveError = 32, 0.1
	adaptive := renderProbes(t, scene(), cornerCamera(), o)
	o.AdaptiveError, o.SamplePlan = 0, adaptive.SamplePlan
	assertImagesBitIdentical(t, adaptive, renderProbes(t, scene(), cornerCamera(), o))
}

// TestCameraGPUDispersion checks that every GPU mode renders dispersive glass as the CPU does. The lighting pass keeps running, since the light a surface reflects depends on its IOR alone.
func TestCameraGPUDispersion(t *testing.T) {
	scene := func(d float32) *Scene { return allDispersive(layeredCorner(), d) }
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 3}
	cpu := renderProbes(t, scene(3), cornerCamera(), o)
	t.Run("ray query", func(t *testing.T) {
		plain := renderProbes(t, scene(0), cornerCamera(), o)
		sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
		defer sr.Close()
		o := o
		o.GPUDevice, o.GPUWaiter = sr.Device(), sr
		// The two traversals already differ this much without dispersion at so few samples, so that sets the tolerance.
		tolerance := 1.5 * imageDifference(t, plain, renderProbes(t, scene(0), cornerCamera(), o))
		img := renderProbes(t, scene(3), cornerCamera(), o)
		if d := imageDifference(t, cpu, img); img.HardwareReadbacks == 0 || !(d <= tolerance) {
			t.Errorf("%d readbacks, difference %v, want at most %v", img.HardwareReadbacks, d, tolerance)
		}
	})
	hw := openTestGPU(t)
	for name, mode := range map[string][2]bool{"traversal": {false, false}, "shadows": {true, false}, "shading": {true, true}} {
		o := o
		o.Hardware, o.HardwareShadows, o.HardwareShading = hw, mode[0], mode[1]
		img := renderProbes(t, scene(3), cornerCamera(), o)
		if d := imageDifference(t, cpu, img); img.HardwareReadbacks == 0 || (img.HardwareLightSamples > 0) != mode[1] || !(d <= 0.01) {
			t.Errorf("%s: %d readbacks, %d GPU light samples, difference %v", name, img.HardwareReadbacks, img.HardwareLightSamples, d)
		}
	}
}

func TestRenderCameraRefusesInvalidDispersion(t *testing.T) {
	for name, tc := range map[string]struct {
		m    Material
		want string
	}{
		"negative":        {Material{Dispersion: -0.1}, "dispersion"},
		"NaN":             {Material{Dispersion: float32(math.NaN())}, "dispersion"},
		"infinite":        {Material{Dispersion: float32(math.Inf(1))}, "dispersion"},
		"IOR below air's": {Material{Dispersion: 1, IOR: 0.9}, "IOR of at least 1"},
	} {
		scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: tc.m}}}
		if _, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1}); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `"ball"`) {
			t.Errorf("%s: error %v, want one about %q naming the object", name, err, tc.want)
		}
	}
}
