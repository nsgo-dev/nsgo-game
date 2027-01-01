package lightbake

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// doorGapScene is a closed room in two halves joined by a narrow gap. The only lamp is in the half the camera of doorGapCamera is not in, so all light it sees came through the gap and bounced at least once.
func doorGapScene() *Scene {
	wall := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.75, Z: 0.7}, Roughness: 0.9, DoubleSided: true}
	return &Scene{
		Meshes: []StaticMesh{
			{Object: "room", Mesh: closedBoxMesh(3, 1.5, 2), Material: wall},
			{Object: "partition", Mesh: closedBoxMesh(0.05, 1.5, 1.85), World: math3d.Translate(math3d.Vec3{Z: -0.15}), Material: wall},
		},
		Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: -2, Y: 1.4}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 0.5, Height: 0.5, Color: math3d.Vec3One(), Intensity: 40}},
	}
}

func doorGapCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.7, Y: 0.4, Z: 1.7}, math3d.DegToRad(65), 4.0/3.0, 0.05, 50)
	cam.LookAt(math3d.Vec3{X: 0.6, Y: -0.4, Z: -1.2}, math3d.Vec3Up())
	return cam
}

// meanSquaredError averages the squared differences of a and b over pixels and channels.
func meanSquaredError(a, b *CameraImage) float64 {
	var sum float64
	for i, c := range a.Pix {
		d := c.Sub(b.Pix[i])
		sum += float64(d.LenSq())
	}
	return sum / float64(3*len(a.Pix))
}

// TestPathGuidingFindsDoorGap renders a room lit only through a narrow gap. Guiding must reach a lower error against a reference traced without it than an unguided render that takes longer, and the same mean.
func TestPathGuidingFindsDoorGap(t *testing.T) {
	o := CameraRenderOptions{Width: 64, Height: 48, Bounces: 6}
	render := func(samples int, seed uint64, g *PathGuidingOptions) (*CameraImage, time.Duration) {
		o := o
		o.Samples, o.Seed, o.PathGuiding = samples, seed, g
		start := time.Now()
		img := renderPaths(t, doorGapScene(), doorGapCamera(), o)
		return img, time.Since(start)
	}
	reference, _ := render(2000, 100, nil)
	const samples, training, factor = 256, 64, 1.25
	guided, guidedTime := render(samples, 1, &PathGuidingOptions{TrainingSamples: training})
	// A guided sample takes about 1.13 times the processor time of an unguided one here, so this render is given more time than the guided one, and the comparison does not depend on the clock.
	plain, plainTime := render(factor*(samples+training), 1, nil)
	guidedError, plainError := meanSquaredError(guided, reference), meanSquaredError(plain, reference)
	t.Logf("guided: mean squared error %.3g in %v; unguided: %.3g in %v", guidedError, guidedTime, plainError, plainTime)
	if !(guidedError < 0.8*plainError) {
		t.Errorf("guided mean squared error is %.3g, unguided with %v times the samples %.3g", guidedError, factor, plainError)
	}
	var sum, squares float64
	for i, c := range guided.Pix {
		d := float64(luminance(c) - luminance(reference.Pix[i]))
		sum += d
		squares += d * d
	}
	n := float64(len(guided.Pix))
	mean := sum / n
	stderr := math.Sqrt((squares/n - mean*mean) / n)
	if want := meanLuminance(reference); !(math.Abs(mean) <= 4*stderr) || !(stderr <= 0.01*want) {
		t.Errorf("guided mean differs from %.5f by %.5f, standard error %.5f", want, mean, stderr)
	}
}

// TestPathGuidingCostsLittleInTheOpen renders an open, directly lit scene, where guiding has little to find: it may take only a small multiple of the time. The two kinds of render take turns, and more of them run while the limit is passed, so that other work on the machine must slow every guided render down to fail it.
func TestPathGuidingCostsLittleInTheOpen(t *testing.T) {
	o := CameraRenderOptions{Width: 64, Height: 48, Samples: 32}
	render := func(g *PathGuidingOptions) time.Duration {
		o.PathGuiding = g
		start := time.Now()
		renderPaths(t, cornerScene(), cornerCamera(), o)
		return time.Since(start)
	}
	plain, guided := time.Duration(math.MaxInt64), time.Duration(math.MaxInt64)
	for round := range 20 {
		plain, guided = min(plain, render(nil)), min(guided, render(&PathGuidingOptions{}))
		if round >= 2 && guided <= 3*plain {
			break
		}
	}
	t.Logf("guided %v, unguided %v", guided, plain)
	if guided > 3*plain {
		t.Errorf("guiding takes %v in an open scene, %v without it", guided, plain)
	}
}

// guidingCases adds to passCases the camera, light and material options that bear on where paths go and how their emitters are weighed.
func guidingCases(t *testing.T) []passCase {
	t.Helper()
	cases := passCases(t)
	base := cases[0]
	add := func(name string, set func(*Scene, *CameraRenderOptions)) {
		c := passCase{name, cornerScene(), base.cam, base.opts}
		set(c.scene, &c.opts)
		cases = append(cases, c)
	}
	add("sobol", func(_ *Scene, o *CameraRenderOptions) { o.Sampler, o.Samples = CameraSamplerSobol, 8 })
	add("shaped lights", func(s *Scene, _ *CameraRenderOptions) { s.Lights[0].Radius, s.Lights[1].Spread = 0.2, 1.5 })
	add("linked lights", func(s *Scene, _ *CameraRenderOptions) {
		s.Meshes[1].Layer, s.Lights[0].LightMask, s.Lights[1].LightMask = 2, 1, 2
	})
	add("dispersion", func(s *Scene, _ *CameraRenderOptions) { s.Meshes[4].Material.Dispersion = 2 })
	add("light tree", func(s *Scene, _ *CameraRenderOptions) {
		for i := range lightTreeThreshold {
			l := s.Lights[1]
			l.Position.X, l.Intensity = float32(i)*0.4-1.2, 1
			s.Lights = append(s.Lights, l)
		}
	})
	add("fisheye", func(_ *Scene, o *CameraRenderOptions) { o.Panorama.Kind = PanoramaFisheyeEquidistant })
	return cases
}

// TestPathGuidingUnbiased compares the mean of guided and unguided renders of scenes that cover the lobes, lights and path settings, without the clamps, which cut a noisier estimate more.
func TestPathGuidingUnbiased(t *testing.T) {
	inf := float32(math.Inf(1))
	cases := guidingCases(t)
	// Sampled directions find a light past the meshes its shadow mask leaves out, weighed like any other.
	masked := passCase{"shadow mask", cornerScene(), cases[0].cam, cases[0].opts}
	masked.scene.Meshes[3].Layer, masked.scene.Lights[1].ShadowMask = 4, 1
	haired := passCase{"hair", hairRoom(), cases[0].cam, cases[0].opts}
	haired.opts.Hair = &HairOptions{}
	// Paths scatter in volumes between the surfaces the guide learns at.
	fogged := passCase{"volumes", fogRoom(cornerScene()), cases[0].cam, cases[0].opts}
	fogged.opts.Volumes = &VolumeOptions{}
	for _, c := range append(cases, masked, haired, fogged) {
		if c.opts.DirectOnly || c.opts.AdaptiveError > 0 || c.name == "lens" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			o := c.opts
			o.Samples, o.ClampDirect, o.ClampIndirect = 24, inf, inf
			const runs = 6
			measure := func(first uint64, g *PathGuidingOptions) (mean, variance [4]float64) {
				o := o
				o.PathGuiding = g
				var sum, squares [4]float64
				for run := range uint64(runs) {
					o.Seed = first + run
					img := renderPaths(t, c.scene, c.cam, o)
					var m [4]float64
					for i, p := range img.Pix {
						m[0] += float64(p.X)
						m[1] += float64(p.Y)
						m[2] += float64(p.Z)
						if img.Alpha != nil {
							m[3] += float64(img.Alpha[i])
						}
					}
					for k := range m {
						m[k] /= float64(len(img.Pix))
						sum[k] += m[k]
						squares[k] += m[k] * m[k]
					}
				}
				for k := range sum {
					mean[k] = sum[k] / runs
					variance[k] = max(squares[k]/runs-mean[k]*mean[k], 0) / (runs - 1)
				}
				return mean, variance
			}
			want, v := measure(1, nil)
			got, w := measure(100, &PathGuidingOptions{Probability: 0.8, TrainingSamples: 7, always: true})
			for k := range want {
				if !(math.Abs(got[k]-want[k]) <= 5*math.Sqrt(v[k]+w[k])+0.003*want[k]) {
					t.Errorf("channel %d: guided mean %.5f, unguided %.5f, standard error %.5f", k, got[k], want[k], math.Sqrt(v[k]+w[k]))
				}
			}
		})
	}
}

// TestGuidedVertexUnbiased estimates the light a lone surface scatters from surroundings of varied brightness, with and without a guide that has learned something else entirely. The surfaces cover the lobes a guided direction can count as; the estimate, and the share of it that counts as diffuse, must not change.
func TestGuidedVertexUnbiased(t *testing.T) {
	v := math3d.Vec3{X: 0.5, Y: 0.1, Z: 0.8}.Norm()
	up := math3d.Vec3{Z: 1}
	bright := func(l math3d.Vec3) float32 { return 1 + l.X + 0.5*l.Y*l.Z + 0.4*l.Z }
	plastic := Material{BaseColor: math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}, Roughness: 0.6, Clearcoat: 0.6, ClearcoatRoughness: 0.55, IOR: 1.5}
	pane, soft, matte, film := plastic, plastic, plastic, plastic
	film.Specular = MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 3, Y: 1, Z: 1}}
	film.Iridescence = MaterialIridescence{Factor: 1, IOR: 2.2, ThicknessMaximum: 200}
	pane.Transmission = 0.5
	soft.Subsurface.Amount, soft.Subsurface.Color, soft.Subsurface.Radius = 0.7, [3]float32{1, 1, 1}, 0.4
	soft.curvature = 1
	thin := soft
	thin.Subsurface.Radius = 0
	matte.Sheen.Color, matte.Sheen.Roughness = [3]float32{0.4, 0.4, 0.4}, 0.5
	field := newGuideField(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3One()}, 0.9)
	rng := newTexelRNG(3, 0, 0, 0)
	var records []guideRecord
	for range 4000 {
		d := sampleCosineHemisphere(math3d.Vec3{X: -0.6, Z: 0.3}.Norm(), rng.float32(), rng.float32())
		x, y := squareOf(d)
		records = append(records, guideRecord{x: x, y: y, e: 1})
	}
	for range 3 {
		field.learn([][]guideRecord{records}, 1)
		field.endPass(math.Inf(1), false)
	}
	for _, c := range []struct {
		name   string
		mat    Material
		mapped bool
	}{{"plastic", plastic, false}, {"transmissive", pane, false}, {"subsurface", soft, false}, {"thin subsurface", thin, false}, {"sheen", matte, false}, {"normal-mapped", plastic, true}, {"film", film, false}, {"normal-mapped transmissive", pane, true}, {"normal-mapped film", film, true}} {
		n := up
		s := newSurface(&c.mat, c.mat.BaseColor, n.Dot(v))
		var ms *microsurface
		if c.mapped {
			m, ok := newMicrosurface(&c.mat, c.mat.BaseColor, up, up, math3d.Vec3{X: -0.35, Y: 0.2, Z: 0.9}.Norm(), v)
			if !ok {
				t.Fatal("no microsurface")
			}
			ms = &m
		}
		estimate := func(g *pathGuide) (all, diffuse, noise float64) {
			rng := newTexelRNG(9, 1, 2, 3)
			const count = 300000
			var squares float64
			for range count {
				var next Ray
				var w math3d.Vec3
				var pdf float32
				var matte, ok bool
				if g != nil {
					g.arrive(math3d.Vec3{}, &s, ms, false)
				}
				switch {
				case g != nil && g.follows(math3d.Vec3One(), &rng):
					next, w, pdf, matte, ok = g.sample(math3d.Vec3{}, n, up, v, &s, ms, 1, &rng)
				case ms != nil:
					next, w, pdf, matte, ok = ms.sample(math3d.Vec3{}, up, c.mat.IOR, 1, &rng)
				default:
					u, u1, u2 := rng.float32(), rng.float32(), rng.float32()
					if u >= s.pTrans {
						next, w, pdf, matte, ok = s.scatterSub(math3d.Vec3{}, n, up, v, 1, u-s.pTrans, u1, u2)
						break
					}
					h := sampleGGXVisibleNormal(n, v, s.alpha, u1, u2)
					var l math3d.Vec3
					if l, ok = refractDir(v, h, 1/c.mat.IOR); ok && l.Z < 0 {
						next, w = Ray{Dir: l}, s.transmissionWeight(v, h).Scale(smithG1(-l.Z, s.alpha)/s.pTrans)
					} else {
						ok = false
					}
				}
				if !ok {
					continue
				}
				if g != nil {
					w, _ = g.leaves(next.Dir, n, pdf, w, math3d.Vec3{})
				}
				e := float64(w.X * bright(next.Dir))
				all += e / count
				squares += e * e / count
				if matte {
					diffuse += e / count
				}
			}
			return all, diffuse, math.Sqrt(max(squares-all*all, 0) / count)
		}
		want, wantDiffuse, a := estimate(nil)
		got, gotDiffuse, b := estimate(newPathGuide(field, false))
		if limit := 5 * math.Hypot(a, b); !(want > 0) || !(math.Abs(got-want) <= limit) || !(math.Abs(gotDiffuse-wantDiffuse) <= limit) {
			t.Errorf("%s: guided %.4f with %.4f diffuse, unguided %.4f with %.4f, limit %.4f", c.name, got, gotDiffuse, want, wantDiffuse, limit)
		}
	}
}

// TestPathGuidingWeighsLights lights a lone floor with an area light and an emissive panel: light sampling and guided directions must share their light so that it adds up to what light sampling alone gives, whatever the guide learned.
func TestPathGuidingWeighsLights(t *testing.T) {
	bump := Material{BaseColor: math3d.Vec3One().Scale(0.7), Roughness: 0.6}
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: bump},
			{Object: "panel", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{X: 0.6, Z: 1.5}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One().Scale(2)}},
		},
		Lights: []StaticLight{{Kind: LightArea, Position: math3d.Vec3{X: -1, Z: 1.2}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 0.8, Color: math3d.Vec3One(), Intensity: 3}},
	}
	rt := pathTracer(scene)
	eye := Ray{Origin: math3d.Vec3{X: -0.3, Z: 0.5}, Dir: math3d.Vec3{X: 0.3, Z: -1}.Norm()}
	want, v := meanPathLuminance(rt, eye, 1, 40000)
	rt.guide = newPathGuide(newGuideField(rt.bvh.nodes[0].bounds, 0.8), true)
	rt.guide.field.always = true
	for pass := range uint64(4) {
		got, w := meanPathLuminance(rt, eye, 2+pass, 40000)
		if !(math.Abs(got-want) <= 5*math.Sqrt(v+w)) {
			t.Errorf("after %d passes: %.4f, want %.4f", pass, got, want)
		}
		if len(rt.guide.records) == 0 {
			t.Fatal("no records")
		}
		rt.guide.field.learn([][]guideRecord{rt.guide.records}, 3)
		rt.guide.field.endPass(20000, false)
		rt.guide.records = rt.guide.records[:0]
	}
}

// TestPathGuidingKeepsWalks renders a block that scatters light both in a random walk under its surface, which is never guided, and off its rough surface, which is: the walks must make up for the paths that follow the guide instead.
func TestPathGuidingKeepsWalks(t *testing.T) {
	scene := &Scene{Sky: cornerScene().Sky, Meshes: []StaticMesh{{Object: "block", Mesh: closedBoxMesh(1, 1, 1), Material: Material{BaseColor: math3d.Vec3One().Scale(0.8), Roughness: 0.9, Subsurface: render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}, Radius: 0.1}}}}}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.2, Y: 0.1, Z: 2}, math3d.DegToRad(50), 4.0/3.0, 0.05, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	o := CameraRenderOptions{Width: 32, Height: 24, Samples: 64, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
	want := renderPaths(t, scene, cam, o)
	o.Seed, o.PathGuiding = 2, &PathGuidingOptions{Probability: 0.8, TrainingSamples: 7, always: true}
	got := renderPaths(t, scene, cam, o)
	var sum, squares float64
	for i, c := range got.Pix {
		d := float64(luminance(c) - luminance(want.Pix[i]))
		sum += d
		squares += d * d
	}
	n := float64(len(got.Pix))
	mean := sum / n
	stderr := math.Sqrt((squares/n - mean*mean) / n)
	if all := meanLuminance(want); !(math.Abs(mean) <= 5*stderr) || !(stderr < 0.01*all) {
		t.Errorf("guided mean differs from %.4f by %.4f, standard error %.4f", all, mean, stderr)
	}
}

// TestPathGuidingKeepsDimPaths lights a dark floor only by way of a tiny, brightly lit patch. A guided direction toward the patch has a high density and leaves the path a small throughput, which must not end it as the throughput of a path that lost its light would.
func TestPathGuidingKeepsDimPaths(t *testing.T) {
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: cameraQuad(4), Material: Material{BaseColor: math3d.Vec3One().Scale(0.004), Roughness: 0.9, IOR: 1}},
			{Object: "patch", Mesh: cameraQuad(0.05), World: math3d.Translate(math3d.Vec3{X: 0.2, Y: 0.1, Z: 1}).Mul(math3d.RotateX(math.Pi)), Material: Material{BaseColor: math3d.Vec3One().Scale(0.8), Roughness: 0.9}},
		},
		Lights: []StaticLight{{Kind: LightSpot, Position: math3d.Vec3{X: 0.2, Y: 0.1, Z: 0.5}, Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3One(), Intensity: 5, InnerConeAngle: 0.2, OuterConeAngle: 0.3}},
	}
	rt := pathTracer(scene)
	eye := Ray{Origin: math3d.Vec3{X: -0.3, Z: 0.5}, Dir: math3d.Vec3{X: 0.3, Z: -1}.Norm()}
	want, v := meanPathLuminance(rt, eye, 1, 1000000)
	rt.guide = newPathGuide(newGuideField(rt.bvh.nodes[0].bounds, 0.5), true)
	rt.guide.field.always = true
	for pass := range uint64(4) {
		meanPathLuminance(rt, eye, 2+pass, 40000)
		rt.guide.field.learn([][]guideRecord{rt.guide.records}, 1)
		rt.guide.field.endPass(math.Inf(1), false)
		rt.guide.records = rt.guide.records[:0]
	}
	rt.guide.learning = false
	got, w := meanPathLuminance(rt, eye, 9, 100000)
	t.Logf("guided %.4g with variance %.3g, unguided %.4g with %.3g", got, w, want, v)
	if !(want > 0) || !(math.Abs(got-want) <= 5*math.Sqrt(v+w)) {
		t.Errorf("guided mean is %.4g, want %.4g, standard error %.2g", got, want, math.Sqrt(v+w))
	}
	if !(4*w <= v) {
		t.Errorf("a tenth of the paths leave a variance of %.3g with guiding, %.3g without", w, v)
	}
}

// meanPathLuminance traces count paths of one bounce along eye and returns the mean of their luminance and the variance of that mean.
func meanPathLuminance(rt *rayTracer, eye Ray, seed uint64, count int) (mean, variance float64) {
	var sum, squares float64
	for i := range count {
		rng := newTexelRNG(seed, uint64(i), 0, 0)
		c := rt.cameraRadiance(eye, 1, false, &rng, nil, nil)
		if rt.guide != nil {
			rt.guide.finish(c)
		}
		l := float64(luminance(c))
		sum += l
		squares += l * l
	}
	n := float64(count)
	return sum / n, max(squares/n-sum*sum/n/n, 0) / n
}

func TestPathGuidingValidation(t *testing.T) {
	nan := float32(math.NaN())
	for _, c := range []struct {
		g    PathGuidingOptions
		o    CameraRenderOptions
		want string
	}{
		{PathGuidingOptions{Probability: -0.1}, CameraRenderOptions{}, "probability"},
		{PathGuidingOptions{Probability: 0.96}, CameraRenderOptions{}, "probability"},
		{PathGuidingOptions{Probability: nan}, CameraRenderOptions{}, "probability"},
		{PathGuidingOptions{TrainingSamples: -1}, CameraRenderOptions{}, "training samples"},
		{PathGuidingOptions{TrainingSamples: MaxCameraSamples + 1}, CameraRenderOptions{}, "training samples"},
		{PathGuidingOptions{}, CameraRenderOptions{DirectOnly: true}, "DirectOnly"},
	} {
		c.o.Width, c.o.Height, c.o.PathGuiding = 4, 4, &c.g
		if _, err := renderSceneCamera(cornerScene(), cornerCamera(), c.o); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: error %v, want one about %s", c.g, err, c.want)
		}
	}
	zero := PathGuidingOptions{}
	o := CameraRenderOptions{Width: 4, Height: 4, Samples: 2, PathGuiding: &zero}
	n, err := o.normalized()
	if err != nil || *n.PathGuiding != (PathGuidingOptions{Probability: 0.5, TrainingSamples: 1}) || zero != (PathGuidingOptions{}) {
		t.Fatalf("normalized to %+v, caller's options now %+v, error %v", n.PathGuiding, zero, err)
	}
	// There is nothing to learn from in an empty scene.
	img := renderPaths(t, &Scene{Sky: cornerScene().Sky}, cornerCamera(), o)
	o.PathGuiding = nil
	assertImagesBitIdentical(t, renderPaths(t, &Scene{Sky: cornerScene().Sky}, cornerCamera(), o), img)
}

func TestPathGuidingDefaults(t *testing.T) {
	o := CameraRenderOptions{Width: 48, Height: 36, Samples: 128, PathGuiding: &PathGuidingOptions{}}
	zero := renderPaths(t, doorGapScene(), doorGapCamera(), o)
	o.PathGuiding = &PathGuidingOptions{Probability: 0.5, TrainingSamples: 32}
	assertImagesBitIdentical(t, zero, renderPaths(t, doorGapScene(), doorGapCamera(), o))
	o.PathGuiding = nil
	off := renderPaths(t, doorGapScene(), doorGapCamera(), o)
	if slices.Equal(off.Pix, zero.Pix) {
		t.Fatal("guiding changes nothing")
	}
	explicit := o
	explicit.Bounces, explicit.Seed, explicit.Workers = 3, 1, 2
	assertImagesBitIdentical(t, off, renderPaths(t, doorGapScene(), doorGapCamera(), explicit))
}

// TestPathGuidingWithOtherOptions renders every case with guiding: the image must not depend on the workers, the run or the passes, the passes must add up to it, and a sample plan must replay an adaptive render.
func TestPathGuidingWithOtherOptions(t *testing.T) {
	for _, c := range guidingCases(t) {
		if c.opts.DirectOnly {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			c.opts.PathGuiding = &PathGuidingOptions{TrainingSamples: 7, always: true}
			c.opts.Workers = 1
			plain := renderPaths(t, c.scene, c.cam, c.opts)
			o := allPasses(c)
			img := renderPaths(t, c.scene, c.cam, o)
			assertImagesBitIdentical(t, plain, img)
			if !slices.Equal(plain.Alpha, img.Alpha) {
				t.Fatal("passes change the alpha")
			}
			assertPassesAddUp(t, img)
			for _, workers := range []int{1, 5} {
				o.Workers = workers
				if again := renderPaths(t, c.scene, c.cam, o); !reflect.DeepEqual(img, again) {
					t.Fatalf("a second render with %d workers differs", workers)
				}
			}
			if o.AdaptiveError > 0 {
				o.AdaptiveError, o.SamplePlan = 0, img.SamplePlan
				if replay := renderPaths(t, c.scene, c.cam, o); !reflect.DeepEqual(img, replay) {
					t.Fatal("a replayed sample plan gives another image")
				}
			}
		})
	}
}

// TestPathGuidingKeepsClamps checks that guided light stays under the clamps.
func TestPathGuidingKeepsClamps(t *testing.T) {
	const limit = 0.01
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 4, Bounces: 3, ClampDirect: limit, ClampIndirect: limit, PathGuiding: &PathGuidingOptions{TrainingSamples: 7, always: true}}
	img := renderPaths(t, doorGapScene(), doorGapCamera(), o)
	// A path of three bounces adds at most light sampled at four surfaces and the emitters its three directions reach.
	if got := maxLuminance(img); !(got > 0) || !(got <= 7*limit*1.001) {
		t.Errorf("brightest pixel is %v with clamps of %v", got, limit)
	}
}

func TestPathGuidingOnGPU(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	for _, c := range passCases(t) {
		if !slices.Contains([]string{"corner", "mapped", "layered", "ray flags"}, c.name) {
			continue
		}
		c.opts.PathGuiding = &PathGuidingOptions{TrainingSamples: 7, always: true}
		cpu := renderPaths(t, c.scene, c.cam, c.opts)
		c.opts.Hardware = hw
		for _, mode := range [][2]bool{{false, false}, {true, false}, {true, true}} {
			c.opts.HardwareShadows, c.opts.HardwareShading = mode[0], mode[1]
			img := renderPaths(t, c.scene, c.cam, c.opts)
			if img.HardwareReadbacks == 0 && c.name != "ray flags" {
				t.Errorf("%s, shadows %t, shading %t: nothing traced on the GPU", c.name, mode[0], mode[1])
			}
			var total, delta float32
			for i, p := range cpu.Pix {
				total += p.Len()
				delta += p.Sub(img.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.02*total) {
				t.Errorf("%s, shadows %t, shading %t: radiance differs by %v of %v", c.name, mode[0], mode[1], delta, total)
			}
		}
	}
}

// TestGuideFieldLearns records a small bright spot in one half of a cube and checks that the regions split, that the spot's region points at it, that every density integrates to one and is the one sample draws with, and that the sums do not depend on the workers.
func TestGuideFieldLearns(t *testing.T) {
	spot := math3d.Vec3{X: 0.3, Y: -0.5, Z: 0.8}.Norm()
	bounds := math3d.AABB{Min: math3d.Vec3{X: -2, Y: 1, Z: 3}, Max: math3d.Vec3{X: 2, Y: 4, Z: 6}}
	train := func(workers int) *guideField {
		f := newGuideField(bounds, 0.5)
		rng := newTexelRNG(5, 0, 0, 0)
		for range 5 {
			batches := make([][]guideRecord, 3)
			for i := range 30000 {
				pos := bounds.Min.Add(mulVec3(bounds.Max.Sub(bounds.Min), math3d.Vec3{X: rng.float32(), Y: rng.float32(), Z: rng.float32()}))
				d := directionOf(rng.float32(), rng.float32())
				e := float32(0.01)
				if pos.X > 0 && d.Dot(spot) > 0.97 {
					e = 10
				}
				x, y := squareOf(d)
				batches[i%3] = append(batches[i%3], guideRecord{region: f.at(pos), x: x, y: y, e: e})
			}
			f.learn(batches, workers)
			f.endPass(4000, false)
		}
		return f
	}
	f := train(1)
	if !reflect.DeepEqual(f, train(7)) {
		t.Fatal("what is learned depends on the workers")
	}
	if len(f.regions) < 8 {
		t.Fatalf("%d regions", len(f.regions))
	}
	for i := range f.regions {
		for _, n := range f.regions[i].known {
			if !(min(n.sum[0], n.sum[1], n.sum[2], n.sum[3]) > 0) {
				t.Fatalf("region %d never tries some directions: %v", i, n.sum)
			}
		}
	}
	lit := f.regions[f.at(math3d.Vec3{X: 1, Y: 2, Z: 4})].known
	dark := f.regions[f.at(math3d.Vec3{X: -1, Y: 2, Z: 4})].known
	if a, b := lit.pdf(spot), dark.pdf(spot); !(a > 2.5 && b < 0.4) {
		t.Errorf("density toward the spot is %v where it shines and %v where it does not", a, b)
	}
	rng := newTexelRNG(6, 0, 0, 0)
	const count = 200000
	var integral, inSpot, spotShare float64
	for range count {
		d := directionOf(rng.float32(), rng.float32())
		p := float64(lit.pdf(d)) * 4 * math.Pi / count
		integral += p
		if d.Dot(spot) > 0.97 {
			spotShare += p
		}
		if s := lit.sample(&rng); s.Dot(spot) > 0.97 {
			inSpot += 1.0 / count
		} else if !(lit.pdf(s) > 0) || !(math.Abs(float64(s.Len())-1) <= 1e-5) {
			t.Fatalf("sampled %v with density %v", s, lit.pdf(s))
		}
	}
	if !(math.Abs(integral-1) <= 0.05) || !(math.Abs(inSpot-spotShare) <= 0.05) || !(inSpot >= 0.5) {
		t.Errorf("density integrates to %.3f, %.3f of it in the spot, where %.3f of the samples fall", integral, spotShare, inSpot)
	}
}

func TestGuidePasses(t *testing.T) {
	for n, want := range map[int][]int{1: {1}, 2: {2}, 3: {1, 2}, 6: {1, 5}, 7: {1, 2, 4}, 16: {1, 2, 4, 9}} {
		if got := guidePasses(n); !slices.Equal(got, want) {
			t.Errorf("%d samples are split into %v, want %v", n, got, want)
		}
	}
	for d := range 200 {
		rng := newTexelRNG(uint64(d), 0, 0, 0)
		want := directionOf(rng.float32(), rng.float32())
		if got := directionOf(squareOf(want)); !(got.Sub(want).Len() <= 1e-5) {
			t.Fatalf("%v maps back to %v", want, got)
		}
	}
	for _, d := range []math3d.Vec3{{Z: 1}, {Z: -1}, {X: 1}, {X: -1}, {Y: -1}, {X: 1, Y: -1e-30}} {
		if x, y := squareOf(d); !(x >= 0 && x < 1 && y >= 0 && y < 1) {
			t.Errorf("%v maps to (%v, %v), outside the unit square", d, x, y)
		}
	}
}

// BenchmarkPathGuiding measures renders with and without guiding of a scene it helps and one it does not.
func BenchmarkPathGuiding(b *testing.B) {
	for _, c := range []struct {
		name  string
		scene *Scene
		cam   *scene3d.Camera
	}{{"door gap", doorGapScene(), doorGapCamera()}, {"open", cornerScene(), cornerCamera()}} {
		for _, g := range []*PathGuidingOptions{nil, {}} {
			b.Run(fmt.Sprintf("%s/guided=%t", c.name, g != nil), func(b *testing.B) {
				for b.Loop() {
					if _, err := renderSceneCamera(c.scene, c.cam, CameraRenderOptions{Width: 64, Height: 48, Samples: 32, PathGuiding: g}); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// TestPathGuidingOnRayQuery traces the image's rays with a ray-query device, which must follow the guide like the CPU does.
func TestPathGuidingOnRayQuery(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	if !sr.Device().SupportsRayQuery() || !sr.Device().SupportsCompute() {
		t.Skip("software renderer lacks ray queries")
	}
	c := passCases(t)[0]
	c.opts.Width, c.opts.Height, c.opts.Samples = 12, 9, 2
	c.opts.PathGuiding = &PathGuidingOptions{TrainingSamples: 7, always: true}
	cpu := renderPaths(t, c.scene, c.cam, c.opts)
	c.opts.GPUDevice, c.opts.GPUWaiter = sr.Device(), sr
	img := renderPaths(t, c.scene, c.cam, c.opts)
	c.opts.PathGuiding = nil
	plain := renderPaths(t, c.scene, c.cam, c.opts)
	var total, delta, unguided float32
	for i, p := range cpu.Pix {
		total += p.Len()
		delta += p.Sub(img.Pix[i]).Len()
		unguided += p.Sub(plain.Pix[i]).Len()
	}
	if !(total > 0 && delta < 0.02*total && unguided > 5*delta) {
		t.Errorf("radiance differs from the CPU's by %v of %v, by %v without guiding", delta, total, unguided)
	}
}
