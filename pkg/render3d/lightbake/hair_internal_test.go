package lightbake

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func mustHairModel(t *testing.T, o HairOptions) *hairModel {
	t.Helper()
	m, err := o.model()
	if err != nil {
		t.Fatal(err)
	}
	return &m
}

// integrateHair integrates f over the sphere of directions around a fiber.
func integrateHair(n int, f func(sinI, phi float64) float64) float64 {
	var sum float64
	for i := range n {
		sinI := -1 + 2*(float64(i)+0.5)/float64(n)
		for j := range n {
			sum += f(sinI, 2*math.Pi*(float64(j)+0.5)/float64(n))
		}
	}
	return sum * 4 * math.Pi / float64(n*n)
}

// TestHairBSDFWhiteFurnace checks the far-field energy of a fiber: without absorption everything that meets it at any offset and inclination leaves again, for every roughness, tilt and index of refraction, the sampling density always integrates to one, and pigment takes light away.
func TestHairBSDFWhiteFurnace(t *testing.T) {
	tilt := float32(0.15)
	for _, o := range []HairOptions{{}, {Roughness: 0.1, AzimuthalRoughness: 0.1}, {Roughness: 0.7, AzimuthalRoughness: 0.9, IOR: 1.3, CuticleTilt: &tilt}, {Roughness: 1, AzimuthalRoughness: 1, IOR: 3}} {
		m := mustHairModel(t, o)
		for _, sinO := range []float64{-0.95, 0, 0.3, 0.8} {
			for _, h := range []float64{-1, -0.6, 0, 0.35, 0.99} {
				white := newHairBSDF(m, [3]float64{}, sinO, h)
				energy := integrateHair(240, func(s, p float64) float64 { f, _ := white.eval(s, p); return float64(f.Y) })
				density := integrateHair(240, func(s, p float64) float64 { _, pdf := white.eval(s, p); return float64(pdf) })
				if !(math.Abs(energy-1) <= 3e-3) || !(math.Abs(density-1) <= 3e-3) {
					t.Errorf("%+v sinO %v h %v: white fiber scatters %v of the light, density integrates to %v, want 1", o, sinO, h, energy, density)
				}
			}
		}
		dark := newHairBSDF(m, [3]float64{0.1, 0.5, 2}, 0.2, 0.3)
		r := integrateHair(240, func(s, p float64) float64 { f, _ := dark.eval(s, p); return float64(f.X) })
		g := integrateHair(240, func(s, p float64) float64 { f, _ := dark.eval(s, p); return float64(f.Y) })
		b := integrateHair(240, func(s, p float64) float64 { f, _ := dark.eval(s, p); return float64(f.Z) })
		if !(r < 1 && r > g+0.05 && g > b+0.05 && b > 0) {
			t.Errorf("%+v: fiber absorbing (0.1, 0.5, 2) scatters (%v, %v, %v)", o, r, g, b)
		}
	}
}

// TestHairBSDFSampling checks that directions are drawn with the density eval reports: moments of the samples match integrals over it, and the mean weight is the energy.
func TestHairBSDFSampling(t *testing.T) {
	const n = 200000
	for _, o := range []HairOptions{{}, {Roughness: 0.15, AzimuthalRoughness: 0.2}, {Roughness: 0.8, AzimuthalRoughness: 1}} {
		m := mustHairModel(t, o)
		for _, c := range [][2]float64{{0, 0}, {0.6, -0.5}, {-0.85, 0.9}} {
			b := newHairBSDF(m, [3]float64{0.05, 0.4, 1.5}, c[0], c[1])
			moments := []func(s, p float64) float64{
				func(s, p float64) float64 { return s },
				func(s, p float64) float64 { return s * s },
				func(s, p float64) float64 { return math.Sqrt(1-s*s) * math.Cos(p) },
				func(s, p float64) float64 { return math.Sin(p) },
				func(s, p float64) float64 { return math.Cos(2 * p) },
			}
			rng := newTexelRNG(3, 1, 2, 3)
			sum, sum2 := make([]float64, len(moments)+1), make([]float64, len(moments)+1)
			for range n {
				s, p := b.sample(rng.float32(), rng.float32(), rng.float32(), rng.float32())
				f, pdf := b.eval(s, p)
				if !(pdf > 0) || !(s >= -1) || !(s <= 1) {
					t.Fatalf("%+v %v: sampled sin %v phi %v with density %v", o, c, s, p, pdf)
				}
				for i := range sum {
					x := float64(f.Z) / float64(pdf)
					if i < len(moments) {
						x = moments[i](s, p)
					}
					sum[i] += x
					sum2[i] += x * x
				}
			}
			for i := range sum {
				want := integrateHair(300, func(s, p float64) float64 {
					f, pdf := b.eval(s, p)
					if i == len(moments) {
						return float64(f.Z)
					}
					return float64(pdf) * moments[i](s, p)
				})
				mean := sum[i] / n
				sigma := math.Sqrt(max(sum2[i]/n-mean*mean, 0) / n)
				if !(math.Abs(mean-want) <= 5*sigma+2e-3) {
					t.Errorf("%+v %v moment %d: samples give %v, the density %v (sigma %v)", o, c, i, mean, want, sigma)
				}
			}
		}
	}
}

// TestHairBSDFLobeShift checks that the cuticle tilt parts the highlights: the reflection off the surface leaves twice the tilt toward the root from the mirror direction and the one off the fiber's far side four times it toward the tip, and without tilt both leave in the mirror direction.
func TestHairBSDFLobeShift(t *testing.T) {
	peak := func(b *hairBSDF, p int) float64 {
		only := *b
		for q := range only.ap {
			if q != p {
				only.ap[q] = [3]float64{}
			}
		}
		best, at := 0.0, 0.0
		for i := -8000; i <= 8000; i++ {
			theta := float64(i) / 8000 * 1.5
			if f, _ := only.eval(math.Sin(theta), b.exitAngle(p)); float64(f.Y) > best {
				best, at = float64(f.Y), theta
			}
		}
		return at
	}
	for _, tilt := range []float32{0, 0.05, 0.1} {
		m := mustHairModel(t, HairOptions{Roughness: 0.2, CuticleTilt: &tilt})
		const thetaO = 0.25
		b := newHairBSDF(m, [3]float64{}, math.Sin(thetaO), 0.4)
		if got, want := peak(&b, 0), -thetaO-2*float64(tilt); !(math.Abs(got-want) <= 0.01) {
			t.Errorf("tilt %v: primary highlight at %v, want %v", tilt, got, want)
		}
		if got, want := peak(&b, 2), -thetaO+4*float64(tilt); !(math.Abs(got-want) <= 0.03) {
			t.Errorf("tilt %v: secondary highlight at %v, want %v", tilt, got, want)
		}
	}
}

func TestLogBesselI0(t *testing.T) {
	// Reference values of ln I0.
	for _, c := range [][2]float64{{0, 0}, {1, 0.2359143585}, {10, 7.942971940}, {20, 17.58961}, {100, 96.77984787}} {
		if got := logBesselI0(c[0]); !(math.Abs(got-c[1]) <= 2e-4) {
			t.Errorf("ln I0(%v) = %v, want %v", c[0], got, c[1])
		}
	}
	if d := logBesselI0(20.0000001) - logBesselI0(20); !(math.Abs(d) <= 1e-6) {
		t.Errorf("ln I0 jumps by %v at 20", d)
	}
}

// curvePieceDistance is the signed distance from q to the piece's surface, near it.
func curvePieceDistance(p *curvePiece, q vec3d) float64 {
	a, b := toVec3d(p.p0), toVec3d(p.p1)
	at := func(u float64) float64 {
		return q.sub(a.add(b.sub(a).scale(u))).length() - (float64(p.r0) + (float64(p.r1)-float64(p.r0))*u)
	}
	lo, hi := 0.0, 1.0
	for range 80 {
		m1, m2 := lo+(hi-lo)/3, hi-(hi-lo)/3
		if at(m1) < at(m2) {
			hi = m2
		} else {
			lo = m1
		}
	}
	return at((lo + hi) / 2)
}

// TestCurvePieceIntersection checks round pieces against their signed distance field, thin and thick, tapering to a point and nested, from rays far away, inside, and along the axis.
func TestCurvePieceIntersection(t *testing.T) {
	rng := newTexelRNG(11, 0, 0, 0)
	u := func() float64 { return 2*float64(rng.float32()) - 1 }
	hits, misses, inside := 0, 0, 0
	for i := range 6000 {
		p := curvePiece{p0: vec3d{u(), u(), u()}.vec3(), p1: vec3d{u(), u(), u()}.vec3(), r0: rng.float32() * 0.3, r1: rng.float32() * 0.3}
		switch i % 4 {
		case 0:
			p.r1 = 0
		case 1:
			p.r0, p.r1 = p.r0*0.01, p.r1*0.01
		case 2:
			p.r0 = 1.5 // one end swallows the other
		}
		a, b := toVec3d(p.p0), toVec3d(p.p1)
		k := float64(rng.float32())
		target := a.add(b.sub(a).scale(k)).add(vec3d{u(), u(), u()}.scale(1.5 * max(float64(p.r0), float64(p.r1))))
		o := vec3d{u() * 10, u() * 10, u() * 10}
		if i%7 == 0 {
			o = a.add(b.sub(a).scale(k))
		}
		d := target.sub(o)
		if i%11 == 0 {
			d = b.sub(a)
			o = a.sub(d.scale(3))
		}
		if d.length() < 1e-6 {
			continue
		}
		d = d.scale(1 / d.length())
		// Not negated: a NaN distance is not inside, so it goes on to the sphere tracing checks below.
		if curvePieceDistance(&p, o) < 0 {
			inside++
			if dist, ok := p.intersectRound(o, d); ok && !(dist <= 1e-9) {
				t.Fatalf("case %d: a ray from inside hits at %v", i, dist)
			}
			continue
		}
		// Sphere tracing finds the entry the field implies.
		s, reached := 0.0, false
		for range 4000 {
			dist := curvePieceDistance(&p, o.add(d.scale(s)))
			if dist < 1e-9 {
				reached = true
				break
			}
			if s += dist; s > 60 {
				break
			}
		}
		got, ok := p.intersectRound(o, d)
		if ok && math.IsNaN(got) {
			t.Fatalf("case %d: hit distance is NaN for %+v", i, p)
		}
		if ok && got > 0 {
			if e := curvePieceDistance(&p, o.add(d.scale(got))); !(math.Abs(e) <= 1e-7) {
				t.Fatalf("case %d: hit is %v from the surface of %+v", i, e, p)
			}
			if !(got >= s-1e-6) || (reached && !(got <= s+1e-3)) {
				t.Fatalf("case %d: hit at %v, the distance field says %v", i, got, s)
			}
			hits++
		} else {
			if reached {
				t.Fatalf("case %d: missed %+v, which the distance field meets at %v", i, p, s)
			}
			misses++
		}
	}
	if hits < 1000 || misses < 500 || inside < 200 {
		t.Fatalf("%d hits, %d misses, %d from inside; the test is too one-sided", hits, misses, inside)
	}
}

// TestStrandPieces checks that a straight strand stays one piece per segment, that a bent one follows its Catmull-Rom curve through every point without gaps, and that one subdivision keeps the polyline.
func TestStrandPieces(t *testing.T) {
	straight := []math3d.Vec3{{}, {Y: 1}, {Y: 2}, {Y: 3}}
	if got := appendStrandPieces(nil, straight, 0.02, 0.01, 8, 1, 0); len(got) != 3 || got[0].r0 != 0.02 || got[2].r1 != 0.01 || got[2].u1 != 1 {
		t.Errorf("straight strand: %+v", got)
	}
	bent := []math3d.Vec3{{}, {Y: 1}, {X: 0.6, Y: 1.6}, {X: 1.4, Y: 1.2}}
	if got := appendStrandPieces(nil, bent, 0.02, 0.01, 1, 1, 0); len(got) != 3 {
		t.Errorf("undivided strand has %d pieces, want 3", len(got))
	}
	got := appendStrandPieces(nil, bent, 0.02, 0.01, 8, 1, 0)
	if len(got) <= 6 {
		t.Fatalf("bent strand has only %d pieces", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].p0 != got[i-1].p1 || !(absVec(got[i].t0.Sub(got[i-1].t1)) <= 1e-5) || !(absDiff32(got[i].u0, got[i-1].u1) <= 1e-6) || !(absDiff32(got[i].r0, got[i-1].r1) <= 1e-6) {
			t.Errorf("pieces %d and %d do not join: %+v, %+v", i-1, i, got[i-1], got[i])
		}
		if turn := got[i].p1.Sub(got[i].p0).Norm().Dot(got[i-1].p1.Sub(got[i-1].p0).Norm()); !(turn >= 0.9) {
			t.Errorf("piece %d turns by a cosine of %v", i, turn)
		}
	}
	for _, p := range bent[1:3] {
		if !slices.ContainsFunc(got, func(c curvePiece) bool { return c.p1 == p }) {
			t.Errorf("the curve misses the strand's point %v", p)
		}
	}
	// A fold and repeated points must not break anything.
	for _, p := range appendStrandPieces(nil, []math3d.Vec3{{}, {}, {Y: 1}, {}, {}}, 0.1, 0.1, 4, 1, 0) {
		if l := p.t0.Len(); !(l > 0.99 && l < 1.01) || !isFiniteVec3(p.p1) {
			t.Errorf("folded strand has piece %+v", p)
		}
	}
}

// fiberScene is one straight fiber of radius 0.3 along Y through the origin, taller than frontCamera's view.
func fiberScene(color math3d.Vec3) *Scene {
	return &Scene{furs: []strandCurves{{
		strands: render3d.StrandSet{Points: []math3d.Vec3{{Y: -40}, {Y: 40}}, Normals: []math3d.Vec3{{Z: 1}}, Segments: 1, RootWidth: 0.6, TipWidth: 0.6},
		world:   math3d.Mat4Identity(), root: color, tip: color,
	}}}
}

func renderHair(t *testing.T, scene *Scene, o CameraRenderOptions) *CameraImage {
	t.Helper()
	if o.Hair == nil {
		o.Hair = &HairOptions{}
	}
	img, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func meanPix(img *CameraImage) math3d.Vec3 {
	var sum math3d.Vec3
	for _, p := range img.Pix {
		sum = sum.Add(p)
	}
	return sum.Scale(1 / float32(len(img.Pix)))
}

// TestFiberWhiteFurnace renders a fiber that absorbs nothing under an even white sky, where it must be invisible: each shape, straight, and as a clump of bent strands that scatter light between them.
func TestFiberWhiteFurnace(t *testing.T) {
	white := Sky{Enabled: true, SolidColor: math3d.Vec3One()}
	for _, shape := range []HairShape{HairRound, HairRibbon} {
		scene := fiberScene(math3d.Vec3One())
		scene.Sky = white
		for _, o := range []CameraRenderOptions{{Bounces: 1}, {DirectOnly: true}} {
			o.Width, o.Height, o.Samples, o.Hair = 24, 4, 16, &HairOptions{Shape: shape}
			for i, p := range renderHair(t, scene, o).Pix {
				if !(absVec(p.Sub(math3d.Vec3One())) <= 1e-3) {
					t.Fatalf("shape %d, DirectOnly %v: pixel %d is %v, want 1", shape, o.DirectOnly, i, p)
				}
			}
		}
		clump := render3d.StrandSet{Segments: 3, RootWidth: 0.1, TipWidth: 0.02}
		for i := range 60 {
			a := float32(i) * 2.4
			r := 0.03 * float32(i%17)
			s, c := math.Sincos(float64(a))
			x, z := float32(c), float32(s)
			clump.Points = append(clump.Points, math3d.Vec3{X: r * x, Y: -0.8, Z: r * z}, math3d.Vec3{X: 1.2 * r * x, Y: -0.3, Z: r * z}, math3d.Vec3{X: 1.6 * r * z, Y: 0.2, Z: r * x}, math3d.Vec3{X: 0.4 + r*x, Y: 0.5, Z: r * z})
			clump.Normals = append(clump.Normals, math3d.Vec3{Y: 1})
		}
		scene = &Scene{Sky: white, furs: []strandCurves{{strands: clump, world: math3d.Mat4Identity(), root: math3d.Vec3One(), tip: math3d.Vec3One()}}}
		img := renderHair(t, scene, CameraRenderOptions{Width: 24, Height: 24, Samples: 16, Bounces: 64, Hair: &HairOptions{Shape: shape}})
		if m := meanPix(img); !(absVec(m.Sub(math3d.Vec3One())) <= 0.01) {
			t.Errorf("shape %d: a clump of white strands averages %v, want 1", shape, m)
		}
	}
}

func absVec(v math3d.Vec3) float32 { return max(abs32(v.X), abs32(v.Y), abs32(v.Z)) }

// TestFiberBacklitTransmission lights a fiber from behind: the light comes through it (TT), as much as the far-field integral of the BSDF across its width says, far more than its front reflects from a light beside the camera, and pigment tints and then blocks it.
func TestFiberBacklitTransmission(t *testing.T) {
	render := func(dir math3d.Vec3, color math3d.Vec3, o HairOptions) float32 {
		scene := fiberScene(color)
		scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: dir, Color: math3d.Vec3One(), Intensity: 1}}
		img := renderHair(t, scene, CameraRenderOptions{Width: 64, Height: 4, Samples: 64, Bounces: 1, Hair: &o})
		return meanPix(img).Y
	}
	white := math3d.Vec3One()
	toCamera, fromCamera := math3d.Vec3{Z: 1}, math3d.Vec3{Z: -1}
	// Each lobe's share of the light, averaged over the width: with the camera and the light in the plane across the fiber, TT leaves toward the light behind and R and TRT do not.
	m := mustHairModel(t, HairOptions{})
	farField := func(phi float64, lobes ...int) float64 {
		var sum float64
		for i := range 2000 {
			b := newHairBSDF(m, [3]float64{}, 0, -1+(float64(i)+0.5)/1000)
			for p := range b.ap {
				if len(lobes) > 0 && !slices.Contains(lobes, p) {
					b.ap[p] = [3]float64{}
				}
			}
			f, _ := b.eval(0, phi)
			sum += float64(f.Y) / 2000
		}
		return sum
	}
	// The share of the picture the fiber covers.
	sky := fiberScene(math3d.Vec3{})
	sky.Lights = nil
	sky.Sky = Sky{Enabled: true, SolidColor: white}
	zero := float32(0)
	sky.Sky.Lighting = &zero
	cover := 1 - meanPix(renderHair(t, sky, CameraRenderOptions{Width: 64, Height: 4, Samples: 64})).Y
	back, front := render(toCamera, white, HairOptions{}), render(fromCamera, white, HairOptions{})
	if want := float32(farField(math.Pi)) * cover; !(absDiff32(back, want) <= 0.03*want) {
		t.Errorf("back-lit fiber sends %v to the camera, the far field says %v", back, want)
	}
	if want := float32(farField(0)) * cover; !(absDiff32(front, want) <= 0.03*want) {
		t.Errorf("front-lit fiber sends %v to the camera, the far field says %v", front, want)
	}
	if tt, all := farField(math.Pi, 1), farField(math.Pi); !(tt >= 0.8*all) {
		t.Errorf("transmission is only %v of the %v that reach the camera from behind", tt, all)
	}
	if !(back >= 3*front) {
		t.Errorf("back-lit fiber sends %v, front-lit %v; want the transmission to be much brighter", back, front)
	}
	brown, black := render(toCamera, white, HairOptions{Melanin: 1.3}), render(toCamera, white, HairOptions{Melanin: 100})
	if !(back > 1.5*brown && brown > 3*black) {
		t.Errorf("back-lit fiber sends %v white, %v brown, %v black", back, brown, black)
	}
}

// TestFiberLightSamplingMatchesBSDFSampling lights a fiber by lights with an extent, by light sampling alone and by both techniques weighted against each other, which must agree, for fibers shadow rays see differently too.
func TestFiberLightSamplingMatchesBSDFSampling(t *testing.T) {
	area := []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: 0.5, Y: 0.5, Z: -1.5}, Direction: math3d.Vec3{X: -0.3, Y: -0.3, Z: 1}, Right: math3d.Vec3{X: 1}, Width: 1.2, Height: 0.8, Color: math3d.Vec3One(), Intensity: 3}}
	lamp := []StaticMesh{{Object: "lamp", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{X: 0.8, Z: 1.4}).Mul(math3d.RotateY(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 3, Y: 3, Z: 3}}}}
	// Lights the tracer samples by their shape: a point light with a Radius, a glowing sphere that sampled rays also hit, and an area light whose Spread narrows it.
	sphere := []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: 0.6, Y: 0.4, Z: 1.2}, Radius: 0.5, Color: math3d.Vec3One(), Intensity: 3}}
	narrowed := []StaticLight{area[0]}
	narrowed[0].Spread = 0.8
	// More local lights than lightTreeThreshold, which the light tree picks one of per vertex.
	var many []StaticLight
	for i := range lightTreeThreshold + 4 {
		l := area[0]
		l.Position.X += 0.3 * float32(i-6)
		l.Width, l.Height, l.Intensity = 0.4, 0.4, 2
		many = append(many, l)
	}
	for _, c := range []struct {
		name   string
		meshes []StaticMesh
		lights []StaticLight
		shadow render3d.ShadowMode
	}{{"area", nil, area, render3d.ShadowOn}, {"emissive", lamp, nil, render3d.ShadowOn}, {"unshadowed area", nil, area, render3d.ShadowOff}, {"unshadowed emissive", lamp, nil, render3d.ShadowOff}, {"sphere", nil, sphere, render3d.ShadowOn}, {"narrowed area", nil, narrowed, render3d.ShadowOn}, {"light tree", nil, many, render3d.ShadowOn}} {
		for _, rough := range []float32{0.2, 0.6} {
			// The spread of independent renders gives the noise the comparison has to allow for.
			const runs = 8
			var mean, variance [2]float64
			for i, direct := range []bool{true, false} {
				var sum, sum2 float64
				for seed := range uint64(runs) {
					scene := fiberScene(math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8})
					scene.Meshes, scene.Lights = c.meshes, c.lights
					scene.furs[0].shadow = c.shadow
					v := float64(meanPix(renderHair(t, scene, CameraRenderOptions{Width: 24, Height: 4, Samples: 256, Bounces: 1, Seed: seed + 1, DirectOnly: direct, Hair: &HairOptions{Roughness: rough, AzimuthalRoughness: rough}})).Y)
					sum += v
					sum2 += v * v
				}
				mean[i] = sum / runs
				variance[i] = max(sum2/runs-mean[i]*mean[i], 0) / (runs - 1)
			}
			noise := math.Sqrt(variance[0] + variance[1])
			t.Logf("%s, roughness %v: light sampling %.5f, with BSDF sampling %.5f, noise %.5f", c.name, rough, mean[0], mean[1], noise)
			if d := math.Abs(mean[0] - mean[1]); !(mean[0] > 0) || !(noise <= 0.03*mean[0]) || !(d <= 4*noise+0.002*mean[0]) {
				t.Errorf("%s, roughness %v: light sampling gives %v, with BSDF sampling %v, noise %v", c.name, rough, mean[0], mean[1], noise)
			}
		}
	}
}

// combedBall is a ball of the given radius covered in strands that follow its meridians from the pole at +Y down, as combed hair does a head, over a black core.
func combedBall(root math3d.Vec3) *Scene {
	set := render3d.StrandSet{Segments: 3, RootWidth: 0.02, TipWidth: 0.01}
	const strands = 6000
	for i := range strands {
		// A Fibonacci lattice of roots.
		y := 1 - 2*(float64(i)+0.5)/strands
		phi := float64(i) * math.Pi * (3 - math.Sqrt(5))
		theta := math.Acos(y)
		s, c := math.Sincos(phi)
		for k := range 4 {
			st, ct := math.Sincos(min(theta+0.06*float64(k), math.Pi-0.01))
			r := 0.78 + 0.01*float64(k)
			set.Points = append(set.Points, vec3d{r * st * c, r * ct, r * st * s}.vec3())
		}
		st, ct := math.Sincos(theta)
		set.Normals = append(set.Normals, vec3d{st * c, ct, st * s}.vec3())
	}
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		panic(err)
	}
	return &Scene{
		Meshes: []StaticMesh{{Object: "core", Mesh: ball, World: math3d.Scale(math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}), Material: Material{Roughness: 1, IOR: 1}}},
		furs:   []strandCurves{{strands: set, world: math3d.Mat4Identity(), root: root, tip: root}},
	}
}

// TestFurBallHighlightShift lights a ball of combed red hair from the camera. Green light only reflects off the strands' surface, while red also comes back from their far side, so green shows the primary highlight and red less green the secondary: the cuticle tilt moves the first toward the tips, below the middle, and the second toward the roots, above it, and leaves them together without tilt.
func TestFurBallHighlightShift(t *testing.T) {
	const size = 48
	centers := func(tilt float32) (primary, secondary float32) {
		scene := combedBall(math3d.Vec3{X: 0.9, Y: 1e-5, Z: 1e-5})
		scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 3}}
		img := renderHair(t, scene, CameraRenderOptions{Width: size, Height: size, Samples: 32, DirectOnly: true, Hair: &HairOptions{Roughness: 0.2, CuticleTilt: &tilt}})
		var sum, at [2]float32
		for y := range size {
			for x := size/2 - 8; x < size/2+8; x++ {
				p := img.At(x, y)
				up := 1 - 2*(float32(y)+0.5)/size
				for i, v := range [2]float32{p.Y, p.X - p.Y} {
					sum[i] += v
					at[i] += v * up
				}
			}
		}
		return at[0] / sum[0], at[1] / sum[1]
	}
	p0, s0 := centers(0)
	p, s := centers(0.1)
	t.Logf("highlight heights: %.3f and %.3f without tilt, %.3f and %.3f with", p0, s0, p, s)
	if !(absDiff32(p0, s0) <= 0.03) {
		t.Errorf("without tilt the highlights sit at %v and %v, want them together", p0, s0)
	}
	if !(p < p0-0.03) || !(s > s0+0.04) {
		t.Errorf("tilt moves the primary highlight from %v to %v and the secondary from %v to %v, want down and up", p0, p, s0, s)
	}
}

// TestFurBallSelfShadowAndGlow checks what sets fibers apart from ribbons on a ball: strands shadow each other, and with the light behind the ball its rim glows with the light passing through them, nearly as brightly as when lit from the front, and only while the strands let light through.
func TestFurBallSelfShadowAndGlow(t *testing.T) {
	const size = 48
	render := func(dir math3d.Vec3, shadow render3d.ShadowMode, o HairOptions) (all, rim float32) {
		scene := combedBall(math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7})
		scene.furs[0].shadow = shadow
		scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: dir, Color: math3d.Vec3One(), Intensity: 3}}
		img := renderHair(t, scene, CameraRenderOptions{Width: size, Height: size, Samples: 32, Bounces: 3, Hair: &o})
		for y := range size {
			for x := range size {
				dx, dy := 2*(float32(x)+0.5)/size-1, 2*(float32(y)+0.5)/size-1
				v := img.At(x, y).Y
				all += v
				if dx*dx+dy*dy > 0.75*0.75 {
					rim += v
				}
			}
		}
		return all, rim
	}
	side := math3d.Vec3{X: -1}
	shadowed, _ := render(side, render3d.ShadowOn, HairOptions{})
	open, _ := render(side, render3d.ShadowOff, HairOptions{})
	if !(shadowed < 0.9*open) {
		t.Errorf("side-lit fur reflects %v with its own shadows and %v without", shadowed, open)
	}
	_, back := render(math3d.Vec3{Z: 1}, render3d.ShadowOn, HairOptions{})
	_, front := render(math3d.Vec3{Z: -1}, render3d.ShadowOn, HairOptions{})
	_, black := render(math3d.Vec3{Z: 1}, render3d.ShadowOn, HairOptions{Melanin: 100})
	t.Logf("rim: %.2f back-lit, %.2f front-lit, %.2f back-lit black", back, front, black)
	if !(back > 0.3*front && back > 10*black) {
		t.Errorf("rim sends %v back-lit, %v front-lit and %v back-lit with black strands; want a glow", back, front, black)
	}
}

// hairRoom is cornerScene with a clump of fur in it.
func hairRoom() *Scene {
	scene := cornerScene()
	ball := combedBall(math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.2})
	f := ball.furs[0]
	f.strands.Points, f.strands.Normals = f.strands.Points[:4*1500], f.strands.Normals[:1500]
	f.world = math3d.Translate(math3d.Vec3{X: 0.6, Y: 0.3, Z: 0.9}).Mul(math3d.Scale(math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}))
	scene.furs = []strandCurves{f}
	return scene
}

// TestHairDeterminism checks that hair renders the same whatever Workers is and on every run, alone and with every other option, that a sample plan replays, and that the seed only changes the noise.
func TestHairDeterminism(t *testing.T) {
	base := CameraRenderOptions{Width: 32, Height: 24, Samples: 8, Bounces: 3, Hair: &HairOptions{}}
	render := func(o CameraRenderOptions, workers int) *CameraImage {
		t.Helper()
		o.Workers = workers
		img, err := renderSceneCamera(hairRoom(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	for name, change := range map[string]func(o *CameraRenderOptions){
		"plain":    func(o *CameraRenderOptions) {},
		"ribbon":   func(o *CameraRenderOptions) { o.Hair = &HairOptions{Shape: HairRibbon} },
		"direct":   func(o *CameraRenderOptions) { o.DirectOnly = true },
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
			one := render(o, 1)
			if !slices.Equal(one.Pix, render(o, 1).Pix) || !slices.Equal(one.Pix, render(o, 7).Pix) {
				t.Error("renders with the same seed differ")
			}
			for i, p := range one.Pix {
				if !isFiniteVec3(p) || !(p.X >= 0) {
					t.Fatalf("pixel %d is %v", i, p)
				}
			}
			if o.AdaptiveError > 0 {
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

// TestHairDefaults checks that the documented defaults are what the zero value uses, and that hair mode changes nothing without fur.
func TestHairDefaults(t *testing.T) {
	tilt := DefaultHairCuticleTilt
	explicit := HairOptions{Shape: HairRound, Subdivisions: DefaultHairSubdivisions, Roughness: DefaultHairRoughness, AzimuthalRoughness: DefaultHairRoughness, IOR: DefaultHairIOR, CuticleTilt: &tilt}
	if a, b := *mustHairModel(t, HairOptions{}), *mustHairModel(t, explicit); a != b {
		t.Errorf("zero options %+v, explicit defaults %+v", a, b)
	}
	o := CameraRenderOptions{Width: 24, Height: 16, Samples: 4}
	var pix [2][]math3d.Vec3
	for i, h := range []*HairOptions{nil, {Shape: HairRibbon, Melanin: 1}} {
		o.Hair = h
		img, err := renderSceneCamera(cornerScene(), cornerCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		pix[i] = img.Pix
	}
	if !slices.Equal(pix[0], pix[1]) {
		t.Error("hair options change a scene without fur")
	}
}

func TestHairValidation(t *testing.T) {
	nan, big := float32(math.NaN()), float32(1)
	for _, c := range []struct {
		field string
		o     HairOptions
	}{
		{"shape", HairOptions{Shape: 2}},
		{"Subdivisions", HairOptions{Subdivisions: -1}},
		{"Subdivisions", HairOptions{Subdivisions: MaxHairSubdivisions + 1}},
		{"Melanin", HairOptions{Melanin: -1}},
		{"Melanin", HairOptions{Melanin: nan}},
		{"Pheomelanin", HairOptions{Pheomelanin: float32(math.Inf(1))}},
		{"Roughness", HairOptions{Roughness: 0.001}},
		{"Roughness", HairOptions{Roughness: 1.1}},
		{"AzimuthalRoughness", HairOptions{AzimuthalRoughness: nan}},
		{"IOR", HairOptions{IOR: 0.9}},
		{"CuticleTilt", HairOptions{CuticleTilt: &nan}},
		{"CuticleTilt", HairOptions{CuticleTilt: &big}},
	} {
		// Options are checked whether or not the scene has fur.
		_, err := renderSceneCamera(&Scene{}, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1, Hair: &c.o})
		if err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%+v: error %v, want one about %s", c.o, err, c.field)
		}
	}
}

// TestHairWithPassesIsAnError checks that a render that traces fibers refuses the passes, which do not record them, and that the ribbons still render with them.
func TestHairWithPassesIsAnError(t *testing.T) {
	for _, o := range []CameraRenderOptions{{Passes: PassData}, {LightGroups: &CameraLightGroups{{Name: "sky", Environment: true}}}} {
		o.Width, o.Height, o.Samples = 4, 4, 1
		o.Hair = &HairOptions{}
		if _, err := renderSceneCamera(fiberScene(math3d.Vec3One()), frontCamera(), o); err == nil || !strings.Contains(err.Error(), "Hair") {
			t.Errorf("Passes %v, LightGroups %v: error %v, want one about Hair", o.Passes, o.LightGroups, err)
		}
		if _, err := renderSceneCamera(&Scene{}, frontCamera(), o); err != nil {
			t.Errorf("Passes %v, LightGroups %v without fur: %v", o.Passes, o.LightGroups, err)
		}
	}
}

// TestFiberSeenWithRayFlags checks that fibers stay in view, and keep their lighting, when some object hides itself from camera rays, which then find what they see by testing each triangle's flags.
func TestFiberSeenWithRayFlags(t *testing.T) {
	render := func(flagged bool) math3d.Vec3 {
		scene := fiberScene(math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2})
		scene.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3One()}
		if flagged {
			// Far from anything the camera or the fiber sees.
			scene.Meshes = []StaticMesh{{Object: "hidden", Mesh: cameraQuad(0.1), World: math3d.Translate(math3d.Vec3{X: 500, Z: -50}), Material: Material{BaseColor: math3d.Vec3One()}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayCamera | scenemodel.RayGlossy}}}
		}
		return meanPix(renderHair(t, scene, CameraRenderOptions{Width: 24, Height: 4, Samples: 16, Bounces: 2}))
	}
	plain, flagged := render(false), render(true)
	if !(plain.Y <= 0.99) || !(absVec(flagged.Sub(plain)) <= 0.02) {
		t.Errorf("fiber averages %v alone and %v beside an object hidden from camera rays; want the same, below the white sky", plain, flagged)
	}
}

// TestFiberRayFlags checks that fibers honor their fur's ray flags as ribbons do: hidden from camera rays they leave the sky in view, hidden from shadow rays they cast the shadow of fur whose castShadow is off, and as a holdout they cut themselves out of the image.
func TestFiberRayFlags(t *testing.T) {
	backdrop := StaticMesh{Object: "backdrop", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: -1}), Material: Material{BaseColor: math3d.Vec3One()}}
	render := func(f scenemodel.RayFlags, shadow render3d.ShadowMode, scene *Scene) *CameraImage {
		scene.furs[0].rays, scene.furs[0].shadow = f, shadow
		return renderHair(t, scene, CameraRenderOptions{Width: 32, Height: 4, Samples: 16})
	}
	sky := fiberScene(math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2})
	sky.Sky = Sky{Enabled: true, SolidColor: math3d.Vec3One()}
	bare := renderHair(t, &Scene{Sky: sky.Sky}, CameraRenderOptions{Width: 32, Height: 4, Samples: 16})
	for i, p := range render(scenemodel.RayFlags{Hidden: scenemodel.RayCamera}, render3d.ShadowOn, sky).Pix {
		if p != bare.Pix[i] {
			t.Fatalf("pixel %d is %v behind a fiber hidden from camera rays, want the sky's %v", i, p, bare.Pix[i])
		}
	}
	lit := func() *Scene {
		scene := fiberScene(math3d.Vec3One())
		scene.Meshes = []StaticMesh{backdrop}
		scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 1}}
		return scene
	}
	cast := meanPix(render(scenemodel.RayFlags{}, render3d.ShadowOn, lit())).Y
	off := meanPix(render(scenemodel.RayFlags{}, render3d.ShadowOff, lit())).Y
	hidden := meanPix(render(scenemodel.RayFlags{Hidden: scenemodel.RayShadow}, render3d.ShadowOn, lit())).Y
	if !(off > cast+0.02) || !(absDiff32(hidden, off) <= 0.01) {
		t.Errorf("the backdrop averages %v behind a fiber hidden from shadow rays, %v with castShadow off and %v with it on; want the first two the same and brighter", hidden, off, cast)
	}
	holdout := render(scenemodel.RayFlags{Holdout: true}, render3d.ShadowOn, lit())
	if holdout.Alpha == nil {
		t.Fatal("a holdout fiber gives the image no alpha")
	}
	for y := range 4 {
		if a, p := holdout.Alpha[y*32+16], holdout.At(16, y); a != 0 || p != (math3d.Vec3{}) {
			t.Errorf("row %d: the holdout fiber's pixel has alpha %v and color %v, want both 0", y, a, p)
		}
		if a := holdout.Alpha[y*32]; a != 1 {
			t.Errorf("row %d: the backdrop beside the holdout fiber has alpha %v, want 1", y, a)
		}
	}
}

// TestFiberLightAndShadowMasks checks that a light's LightMask and ShadowMask match a fur traced as fibers by its layer: a light that leaves the fur's layer out does not light the fiber, and a shadow mask that leaves it out lets the light past the fiber onto the backdrop, while one that holds it keeps the shadow.
func TestFiberLightAndShadowMasks(t *testing.T) {
	const furLayer = 1 << 1
	backdrop := StaticMesh{Object: "backdrop", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: -1}), Material: Material{BaseColor: math3d.Vec3One()}}
	render := func(lightMask, shadowMask uint32, meshes []StaticMesh, bounces int) *CameraImage {
		scene := fiberScene(math3d.Vec3One())
		scene.furs[0].layer = furLayer
		scene.Meshes = meshes
		scene.Lights = []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -1, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 1, LightMask: lightMask, ShadowMask: shadowMask}}
		return renderHair(t, scene, CameraRenderOptions{Width: 32, Height: 4, Samples: 16, Bounces: bounces})
	}
	if lit := meanPix(render(0, 0, nil, 0)).Y; !(lit > 1e-3) {
		t.Fatalf("an unmasked light gives the fiber %v", lit)
	}
	if m := meanPix(render(1, 0, nil, 0)).Y; m != 0 {
		t.Errorf("a light that leaves the fur's layer out gives the fiber %v, want 0", m)
	}
	// The slanted light throws the fiber's shadow onto the backdrop beside it, where the camera sees it.
	all, past := meanPix(render(0, 0, []StaticMesh{backdrop}, 0)).Y, meanPix(render(0, 1, []StaticMesh{backdrop}, 0)).Y
	if !(past > all+0.02) {
		t.Errorf("a shadow mask that leaves the fur out averages %v, one with every caster %v; want the backdrop lit past the fiber", past, all)
	}
	if kept := meanPix(render(0, 1|furLayer, []StaticMesh{backdrop}, 0)).Y; !(absDiff32(kept, all) <= 0.01) {
		t.Errorf("a shadow mask that holds the fur's layer averages %v, one with every caster %v; want the same shadow", kept, all)
	}
}

// TestHairThroughGlass checks that a strand behind a pane gets the light the pane lets through, with and without caustics, which hair does not gather, and that hair stops shadow rays on their way through glass.
func TestHairThroughGlass(t *testing.T) {
	pane := StaticMesh{Object: "pane", Mesh: cameraQuad(3), World: math3d.Translate(math3d.Vec3{Z: -2}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, DoubleSided: true}}
	sun := []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 1}}
	o := CameraRenderOptions{Width: 32, Height: 4, Samples: 32, DirectOnly: true}
	mean := func(meshes []StaticMesh, o CameraRenderOptions) float32 {
		scene := fiberScene(math3d.Vec3One())
		scene.Meshes, scene.Lights = meshes, sun
		return meanPix(renderHair(t, scene, o)).Y
	}
	open := mean(nil, o)
	if blocked := mean([]StaticMesh{pane}, o); blocked != 0 {
		t.Errorf("an opaque shadow leaves %v of %v", blocked, open)
	}
	o.TransmissiveShadows = true
	through := mean([]StaticMesh{pane}, o)
	if !(through >= 0.85*open) || !(through <= 0.99*open) {
		t.Errorf("a glass pane leaves %v of %v, want its transmittance of about 0.96", through, open)
	}
	o.Caustics = &CausticsOptions{Photons: 1000}
	if got := mean([]StaticMesh{pane}, o); got != through {
		t.Errorf("with caustics the strand gets %v, without %v", got, through)
	}

	rt := &rayTracer{materials: []Material{pane.Material}, hasTransmissive: true, transmissiveShadows: true}
	forEachWorldTriangle(pane.Mesh, pane.World, false, func(_ int, _ [3]uint32, tri bvhTriangle) {
		tri.doubleSided, tri.origIdx = true, len(rt.tris)
		rt.tris = append(rt.tris, tri)
	})
	rt.bvh = buildBVH(rt.tris)
	rt.bvh.curves = buildCurves(fiberScene(math3d.Vec3One()).furs, *mustHairModel(t, HairOptions{}))
	for x, want := range map[float32]bool{0: false, 0.25: false, 0.35: true} {
		if _, lit := rt.shadowVisibility(nil, Ray{Origin: math3d.Vec3{X: x, Z: 3}, Dir: math3d.Vec3{Z: -1}}, shadowTMin, 100, true, -1, nil); lit != want {
			t.Errorf("shadow ray at x %v through strand and pane lit: %v, want %v", x, lit, want)
		}
	}
}

// TestHairRendersOnCPU checks that a scene of fibers falls back to the CPU with every GPU option set and renders the same, and that the same scene without fur still uses the GPU.
func TestHairRendersOnCPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	o := CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Hair: &HairOptions{}}
	cpu, err := renderSceneCamera(hairRoom(), cornerCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	o.Hardware, o.GPUDevice, o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = hw, hw.Device(), true, true, true
	img, err := renderSceneCamera(hairRoom(), cornerCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if img.HardwareReadbacks != 0 || !slices.Equal(img.Pix, cpu.Pix) {
		t.Errorf("hair with the GPU options makes %d readbacks, same picture: %v", img.HardwareReadbacks, slices.Equal(img.Pix, cpu.Pix))
	}
	o.GPUDevice, o.HardwareRayQuery = nil, false
	bare, err := renderSceneCamera(cornerScene(), cornerCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if bare.HardwareReadbacks == 0 {
		t.Error("a scene without fur no longer uses the GPU in hair mode")
	}
}

func BenchmarkHairBSDF(b *testing.B) {
	o := HairOptions{}
	m, err := o.model()
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		h := newHairBSDF(&m, [3]float64{0.1, 0.2, 0.3}, 0.3, 0.4)
		h.eval(0.1, 2)
	}
}
