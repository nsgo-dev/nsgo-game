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

// shapeFloor returns a 40 m floor at z = 0 facing +Z made of mat and lit by lights.
func shapeFloor(mat Material, lights ...StaticLight) *Scene {
	return &Scene{Meshes: []StaticMesh{{Object: "floor", Mesh: cameraQuad(20), World: math3d.Mat4Identity(), Material: mat}}, Lights: lights}
}

// stripCamera looks straight down from height z at a strip of floor centered on (x, 0), width wide and height high.
func stripCamera(x, z, width, height float32) *scene3d.Camera {
	return scene3d.NewOrthographicCamera(math3d.Vec3{X: x, Z: z}, height, width/height, z/100, 2*z)
}

func renderShape(t *testing.T, scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(scene, cam, opts)
	if err != nil {
		t.Fatal(err)
	}
	assertAllPixelsFiniteNonNegative(t, img)
	return img
}

// meanY returns the mean green radiance of img.
func meanY(img *CameraImage) float64 {
	var sum float64
	for _, c := range img.Pix {
		sum += float64(c.Y)
	}
	return sum / float64(len(img.Pix))
}

func pointAt(p math3d.Vec3, radius float32) StaticLight {
	return StaticLight{Kind: LightPoint, Position: p, Color: math3d.Vec3One(), Intensity: 4, Radius: radius}
}

// softLightScene is the corner scene lit by a point light and a cookie-projecting spot light with radii and by an area light with a narrowed spread.
func softLightScene() *Scene {
	s := cornerScene()
	cookie := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		cookie.SetNRGBA(i%2, i/2, color.NRGBA{R: uint8(80 + 50*i), G: 200, B: 120, A: 255})
	}
	s.Lights[0].Radius = 0.15
	s.Lights[1].Spread = math3d.DegToRad(70)
	s.Lights = append(s.Lights, StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: 0.5, Y: 2, Z: 2}, Direction: math3d.Vec3{X: -0.3, Y: -1, Z: -0.7}, InnerConeAngle: 0.2, OuterConeAngle: 0.7, Range: 6, Color: math3d.Vec3One(), Intensity: 7, Radius: 0.1, Projector: cookie})
	return s
}

// diskShare returns the share of a unit disk's area on the lit side of a straight edge at signed distance d from its center.
func diskShare(d float64) float64 {
	if d <= -1 {
		return 0
	}
	if d >= 1 {
		return 1
	}
	return 0.5 + (d*math.Sqrt(1-d*d)+math.Asin(d))/math.Pi
}

// TestSphereLightPenumbraMatchesGeometry is issue #4613's first acceptance item. A sphere light of radius r hangs height 2 above a floor, directly over the straight edge of a sheet at height h covering x < 0. The plane through floor point x and the edge passes the sphere's center at distance (2 - h) * x / sqrt(x^2 + h^2), so the penumbra ends where that equals r, at x = +-h * tan(asin(r / (2 - h))), and inside it the lit share is the part of the sphere's disk on the lit side of that plane.
func TestSphereLightPenumbraMatchesGeometry(t *testing.T) {
	const height, pixels, samples = 2.0, 80, 1024
	for _, c := range []struct{ radius, h float64 }{{0.1, 0.5}, {0.1, 1}, {0.2, 0.5}, {0.2, 1}, {0.3, 0.5}} {
		edge := c.h * math.Tan(math.Asin(c.radius/(height-c.h)))
		span := 3 * edge
		scene := shapeFloor(matteWhite, pointAt(math3d.Vec3{Z: height}, float32(c.radius)))
		cam := stripCamera(0, float32(c.h)/2, float32(span), float32(span)/pixels)
		opts := CameraRenderOptions{Width: pixels, Height: 1, Samples: samples, DirectOnly: true, Seed: 3}
		open := renderShape(t, scene, cam, opts)
		sheet := cameraQuad(20)
		for i := range sheet.Positions {
			sheet.Positions[i].X = min(sheet.Positions[i].X, 0)
			sheet.Positions[i].Z = float32(c.h)
		}
		mat := matteWhite
		mat.DoubleSided = true
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "sheet", Mesh: sheet, World: math3d.Mat4Identity(), Material: mat})
		shaded := renderShape(t, scene, cam, opts)

		x := func(i int) float64 { return (float64(i)+0.5)/pixels*span - span/2 }
		cross := func(level float64) float64 {
			for i := range pixels - 1 {
				a, b := float64(shaded.Pix[i].Y/open.Pix[i].Y), float64(shaded.Pix[i+1].Y/open.Pix[i+1].Y)
				if a < level && b >= level {
					return x(i) + (level-a)/(b-a)*span/pixels
				}
			}
			t.Fatalf("radius %v, sheet %v: floor never crosses a lit share of %v", c.radius, c.h, level)
			return 0
		}
		var worst, sum float64
		for i := range pixels {
			got := float64(shaded.Pix[i].Y / open.Pix[i].Y)
			want := diskShare((height - c.h) * x(i) / math.Hypot(x(i), c.h) / c.radius)
			worst, sum = max(worst, math.Abs(got-want)), sum+got-want
			// Half a pixel past the penumbra's dark end no part of the sphere shows.
			if !(x(i) >= -edge-span/pixels) && got != 0 {
				t.Errorf("radius %v, sheet %v: floor at %.4f, past the penumbra's dark end at %.4f, gets a share of %v", c.radius, c.h, x(i), -edge, got)
			}
		}
		// A share's standard error is at most 0.5 / sqrt(samples) = 0.016, and the reference render adds little to it.
		// Negated so a NaN, which max propagates, fails the check instead of passing it.
		if !(worst <= 0.07) || !(math.Abs(sum/pixels) <= 0.01) {
			t.Errorf("radius %v, sheet %v: lit share is off by up to %.3f and by %.4f on average", c.radius, c.h, worst, sum/pixels)
		}
		// The 10%-90% width: the disk's share is 0.9 at 0.687 radii from the center.
		wantWidth := 2 * c.h * math.Tan(math.Asin(0.687*c.radius/(height-c.h)))
		width := cross(0.9) - cross(0.1)
		t.Logf("radius %.1f, sheet %.1f: 10%%-90%% penumbra %.4f, geometry %.4f", c.radius, c.h, width, wantWidth)
		if !(math.Abs(width/wantWidth-1) <= 0.12) {
			t.Errorf("radius %v, sheet %v: 10%%-90%% penumbra %.4f, want %.4f", c.radius, c.h, width, wantWidth)
		}
	}
}

// TestSphereLightKeepsIrradiance is issue #4613's second acceptance item: a radius leaves the light an unoccluded floor receives from a point or spot light unchanged, range window, cone and cookie included. With radiance Intensity / (pi * radius^2) this is exact at any distance where the whole sphere is above the floor, so it holds up close too.
func TestSphereLightKeepsIrradiance(t *testing.T) {
	cookie := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	cookie.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 128, B: 255, A: 255})
	spot := StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: 0.5, Z: 1.5}, Direction: math3d.Vec3{X: -0.2, Z: -1}, InnerConeAngle: 0.1, OuterConeAngle: 0.8, Range: 4, Color: math3d.Vec3One(), Intensity: 4}
	projector := spot
	projector.Projector = cookie
	ranged := pointAt(math3d.Vec3{X: 0.5, Z: 1.5}, 0)
	ranged.Range = 3
	for name, light := range map[string]StaticLight{"point": pointAt(math3d.Vec3{X: 0.5, Z: 1.5}, 0), "range": ranged, "spot": spot, "cookie": projector} {
		opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 256, DirectOnly: true}
		cam := stripCamera(0, 0.5, 1, 1)
		want := meanY(renderShape(t, shapeFloor(matteWhite, light), cam, opts))
		if !(want > 0) {
			t.Fatalf("%s: floor is black without a radius", name)
		}
		// The largest radius is most of the way to the floor, less than two radii off.
		for _, radius := range []float32{1e-9, 0.01, 0.3, 0.9} {
			light.Radius = radius
			got := meanY(renderShape(t, shapeFloor(matteWhite, light), cam, opts))
			if !(math.Abs(got/want-1) <= 0.01) {
				t.Errorf("%s: radius %v gives radiance %.5f, want %.5f within 1%%", name, radius, got, want)
			}
		}
	}
}

// TestSphereLightAroundSurface checks a floor point inside the sphere, which sees the sphere's radiance in every direction above it: irradiance pi * Intensity / (pi * radius^2).
func TestSphereLightAroundSurface(t *testing.T) {
	const radius = 0.5
	light := pointAt(math3d.Vec3{Z: 0.1}, radius)
	want := float64(light.Intensity) / (radius * radius) / math.Pi
	for _, opts := range []CameraRenderOptions{
		{Width: 8, Height: 8, Samples: 1024, DirectOnly: true},
		{Width: 8, Height: 8, Samples: 1024, Bounces: 1},
	} {
		got := meanY(renderShape(t, shapeFloor(matteWhite, light), stripCamera(0, 0.05, 0.1, 0.1), opts))
		if !(math.Abs(got/want-1) <= 0.02) {
			t.Errorf("DirectOnly %v: radiance inside the sphere %.4f, want %.4f", opts.DirectOnly, got, want)
		}
	}
}

// TestShapedLightSamplingStrategiesAgree renders planes of several materials with light sampling alone (DirectOnly) and with light and BSDF sampling combined by multiple importance sampling (one bounce, which adds nothing else over an empty scene). Both estimate the same integral only when each strategy uses the other's true density.
func TestShapedLightSamplingStrategiesAgree(t *testing.T) {
	area := func(shape render3d.AreaShape, w, h float32, spread float64) StaticLight {
		return StaticLight{Kind: LightArea, Position: math3d.Vec3{X: -0.3, Z: 1.2}, Direction: math3d.Vec3{X: 0.2, Z: -1}, Right: math3d.Vec3{X: 1}, Width: w, Height: h, Shape: shape, Color: math3d.Vec3One(), Intensity: 4, Range: 6, Spread: float32(spread * math.Pi / 180)}
	}
	spot := StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: -0.3, Z: 1.2}, Direction: math3d.Vec3{X: 0.2, Z: -1}, InnerConeAngle: 0.2, OuterConeAngle: 0.6, Color: math3d.Vec3One(), Intensity: 4, Radius: 0.5}
	for name, light := range map[string]StaticLight{
		"sphere":        pointAt(math3d.Vec3{X: -0.3, Z: 1.2}, 0.6),
		"small sphere":  pointAt(math3d.Vec3{X: -0.3, Z: 1.2}, 0.05),
		"spot sphere":   spot,
		"wide rect":     area(render3d.AreaShapeRect, 2, 1.5, 100),
		"boxed rect":    area(render3d.AreaShapeRect, 2, 1.5, 40),
		"boxed disk":    area(render3d.AreaShapeDisk, 2, 1.5, 50),
		"unboxed disk":  area(render3d.AreaShapeDisk, 0.6, 0.6, 70),
		"narrow spread": area(render3d.AreaShapeRect, 2, 2, 12),
	} {
		for matName, mat := range map[string]Material{
			"matte":  matteWhite,
			"metal":  {BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.35},
			"coated": {BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.3},
		} {
			cam := stripCamera(0, 0.4, 0.1, 0.1)
			opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, DirectOnly: true}
			direct := meanY(renderShape(t, shapeFloor(mat, light), cam, opts))
			opts.DirectOnly, opts.Bounces = false, 1
			both := meanY(renderShape(t, shapeFloor(mat, light), cam, opts))
			t.Logf("%s on %s: light sampling %.5f, combined %.5f", name, matName, direct, both)
			if !(direct > 0) || !(math.Abs(both/direct-1) <= 0.025) {
				t.Errorf("%s on %s: light sampling gives %.5f, light and BSDF sampling %.5f", name, matName, direct, both)
			}
		}
	}
}

// TestAreaSpreadNarrowsFootprint is issue #4613's third acceptance item: under a small area light 2 m up, a 60 degree spread lights the floor out to 30 degrees off the axis exactly as the full spread does and nothing beyond, and the point on the axis keeps its irradiance.
func TestAreaSpreadNarrowsFootprint(t *testing.T) {
	const height, size, pixels = 2.0, 0.1, 100
	for _, shape := range []render3d.AreaShape{render3d.AreaShapeRect, render3d.AreaShapeDisk} {
		render := func(spread float32) *CameraImage {
			light := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: height}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: size, Height: size, Shape: shape, Color: math3d.Vec3One(), Intensity: 4, Spread: spread}
			return renderShape(t, shapeFloor(matteWhite, light), stripCamera(0, 1, 6, 0.06), CameraRenderOptions{Width: pixels, Height: 1, Samples: 256, DirectOnly: true})
		}
		full := render(0)
		lit := pixels
		for _, spread := range []float64{100, 60, 20} {
			narrow := render(float32(spread * math.Pi / 180))
			edge := height * math.Tan(spread*math.Pi/360)
			count := 0
			for i := range pixels {
				x := math.Abs((float64(i)+0.5)/pixels*6 - 3)
				got, want := float64(narrow.Pix[i].Y), float64(full.Pix[i].Y)
				if got > 0 {
					count++
				}
				if math.IsNaN(got) || math.IsNaN(want) {
					t.Errorf("%v, spread %v: floor at %.2f has radiance %v, the full spread's %v", shape, spread, x, got, want)
					continue
				}
				switch {
				case x < edge-size-0.06 && math.Abs(got/want-1) > 0.02:
					t.Errorf("%v, spread %v: floor at %.2f, inside the cone's edge at %.2f, has radiance %.4f, want the full spread's %.4f", shape, spread, x, edge, got, want)
				case x > edge+size+0.06 && got != 0:
					t.Errorf("%v, spread %v: floor at %.2f, outside the cone's edge at %.2f, has radiance %.4f", shape, spread, x, edge, got)
				}
			}
			if count >= lit {
				t.Errorf("%v, spread %v: lights %d pixels, the wider spread %d", shape, spread, count, lit)
			}
			lit = count
		}
	}
}

// TestAreaSpreadLargeLight checks the light a floor point gets from a light larger than the part its cone lets the point see: the radiance Intensity / area over a cone of half-angle a gives irradiance pi * sin(a)^2 * radiance.
func TestAreaSpreadLargeLight(t *testing.T) {
	const intensity, spread = 4.0, 40.0
	for _, shape := range []render3d.AreaShape{render3d.AreaShapeRect, render3d.AreaShapeDisk} {
		light := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: 1}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 2, Shape: shape, Color: math3d.Vec3One(), Intensity: intensity, Spread: spread * math.Pi / 180}
		sin := math.Sin(spread / 2 * math.Pi / 180)
		want := intensity / float64(shape.Area(2, 2)) * sin * sin
		got := meanY(renderShape(t, shapeFloor(matteWhite, light), stripCamera(0, 0.5, 0.2, 0.2), CameraRenderOptions{Width: 8, Height: 8, Samples: 1024, DirectOnly: true}))
		if !(math.Abs(got/want-1) <= 0.01) {
			t.Errorf("%v: radiance %.5f under a %v degree spread, want %.5f", shape, got, spread, want)
		}
	}
}

// TestDefaultLightShapesAreByteIdentical is the committed half of issue #4613's last acceptance item: a zero radius and an explicit full spread, and either field on a light it does not apply to, change no bit of a render or bake.
func TestDefaultLightShapesAreByteIdentical(t *testing.T) {
	plain := func() *Scene {
		s := softLightScene()
		for i := range s.Lights {
			s.Lights[i].Radius, s.Lights[i].Spread = 0, 0
		}
		s.Lights = append(s.Lights, StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Y: -1, Z: -0.3}, Angle: 0.1, Color: math3d.Vec3One(), Intensity: 1})
		return s
	}
	explicit := func() *Scene {
		s := plain()
		for i := range s.Lights {
			switch s.Lights[i].Kind {
			case LightArea:
				s.Lights[i].Spread, s.Lights[i].Radius = math.Pi, 0.5
			case LightDirectional:
				s.Lights[i].Spread, s.Lights[i].Radius = 1, 0.5
			default:
				s.Lights[i].Spread = 1
			}
		}
		return s
	}
	for name, set := range map[string]func(*CameraRenderOptions){
		"default": func(*CameraRenderOptions) {},
		"direct":  func(o *CameraRenderOptions) { o.DirectOnly = true },
		"caustics": func(o *CameraRenderOptions) {
			o.TransmissiveShadows, o.Caustics = true, &CausticsOptions{Photons: 2000}
		},
	} {
		opts := CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Seed: 5}
		set(&opts)
		a, b := renderShape(t, plain(), cornerCamera(), opts), renderShape(t, explicit(), cornerCamera(), opts)
		if !slices.Equal(a.Pix, b.Pix) {
			t.Errorf("%s: explicit default light shapes change the render", name)
		}
		if c := renderShape(t, softLightScene(), cornerCamera(), opts); slices.Equal(a.Pix, c.Pix) {
			t.Errorf("%s: a radius and a narrowed spread change nothing", name)
		}
	}
	bake := func(s *Scene) []AtlasData {
		opts := DefaultOptions()
		opts.Resolution, opts.TexelsPerUnit, opts.Samples, opts.Directional = 64, 4, 4, true
		res, err := Bake(s, opts)
		if err != nil {
			t.Fatal(err)
		}
		return res.Atlases
	}
	a, b := bake(plain()), bake(explicit())
	for i := range a {
		if !slices.Equal(a[i].Irradiance, b[i].Irradiance) || !slices.Equal(a[i].Direction, b[i].Direction) {
			t.Errorf("explicit default light shapes change baked atlas %d", i)
		}
	}
}

// TestShapedLightsAreDeterministic checks renders with shaped lights for one worker against many, combined with adaptive sampling and a replay of its sample plan, transmissive shadows, caustics and random-walk subsurface.
func TestShapedLightsAreDeterministic(t *testing.T) {
	scene := func() *Scene {
		s := softLightScene()
		s.Meshes[1].Material.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Radius: 0.3, Color: [3]float32{1, 0.5, 0.3}}
		return s
	}
	opts := CameraRenderOptions{Width: 40, Height: 30, Samples: 32, Bounces: 3, Seed: 7, Workers: 1, AdaptiveError: 0.3, TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 5000}, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
	one := renderShape(t, scene(), cornerCamera(), opts)
	opts.Workers = 8
	many := renderShape(t, scene(), cornerCamera(), opts)
	if !slices.Equal(one.Pix, many.Pix) || !slices.Equal(one.SamplePlan.Counts, many.SamplePlan.Counts) {
		t.Error("Workers = 1 and Workers = 8 differ")
	}
	opts.AdaptiveError, opts.SamplePlan = 0, one.SamplePlan
	if replay := renderShape(t, scene(), cornerCamera(), opts); !slices.Equal(one.Pix, replay.Pix) {
		t.Error("replaying the adaptive render's sample plan gives a different image")
	}
}

// glassPane returns a closed slab of smooth clear glass from z = 0.5 to z = 0.6.
func glassPane(t *testing.T) StaticMesh {
	return StaticMesh{Object: "pane", Mesh: unitCube(t), World: math3d.Translate(math3d.Vec3{Z: 0.55}).Mul(math3d.Scale(math3d.Vec3{X: 20, Y: 20, Z: 0.1})), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}}
}

func unitCube(t *testing.T) render3d.Mesh {
	t.Helper()
	m, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestSphereLightThroughGlass checks that light reaching a floor through a glass pane counts once, about (1 - F)^2 of what the open floor gets, whichever estimator carries it: shadow rays with TransmissiveShadows, and otherwise, with or without Caustics, paths that refract through the pane and reach the sphere.
func TestSphereLightThroughGlass(t *testing.T) {
	light := pointAt(math3d.Vec3{Z: 2}, 0.5)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	// Dark, so that light bouncing between the floor and the pane adds next to nothing.
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	open := meanY(renderShape(t, shapeFloor(floor, light), cam, CameraRenderOptions{Width: 8, Height: 8, Samples: 256, DirectOnly: true}))
	want := open * 0.96 * 0.96
	// Refraction in the 0.1 m pane brings the sphere 0.1 * (1 - 1 / 1.5) m nearer, which straight shadow rays ignore.
	refracted := want * math.Pow(2/(2-0.1*(1-1/1.5)), 2)
	for _, c := range []struct {
		name            string
		opts            CameraRenderOptions
		want, tolerance float64
	}{
		{"transmissive shadows", CameraRenderOptions{TransmissiveShadows: true, Samples: 256}, want, 0.02},
		{"transmissive shadows and caustics", CameraRenderOptions{TransmissiveShadows: true, Samples: 256, Caustics: &CausticsOptions{Photons: 2000}}, want, 0.02},
		{"traced", CameraRenderOptions{Samples: 1024}, refracted, 0.03},
		{"caustics", CameraRenderOptions{Samples: 1024, Caustics: &CausticsOptions{Photons: 2000}}, refracted, 0.03},
	} {
		scene := shapeFloor(floor, light)
		scene.Meshes = append(scene.Meshes, glassPane(t))
		c.opts.Width, c.opts.Height, c.opts.Bounces = 16, 16, 3
		got := meanY(renderShape(t, scene, cam, c.opts))
		t.Logf("%s: %.5f, want %.5f", c.name, got, c.want)
		if !(math.Abs(got/c.want-1) <= c.tolerance) {
			t.Errorf("%s: floor radiance %.5f, want %.5f", c.name, got, c.want)
		}
	}
}

// TestSphereLightShowsInReflectionsOnly checks that a mirror shows the sphere at its radiance, Intensity / (pi * radius^2), while a camera ray passes through it as it does an area light.
func TestSphereLightShowsInReflectionsOnly(t *testing.T) {
	light := pointAt(math3d.Vec3{Z: 1}, 0.25)
	mirror := Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.02}
	opts := CameraRenderOptions{Width: 4, Height: 4, Samples: 64, Bounces: 1}
	want := float64(light.Intensity) / (math.Pi * 0.25 * 0.25)
	// The camera sits beyond the sphere, so its rays cross the sphere on the way to the mirror.
	if got := meanY(renderShape(t, shapeFloor(mirror, light), stripCamera(0, 4, 0.02, 0.02), opts)); !(math.Abs(got/want-1) <= 0.03) {
		t.Errorf("mirror under the sphere shows %.3f, want its radiance %.3f", got, want)
	}
	if got := meanY(renderShape(t, &Scene{Lights: []StaticLight{light}}, stripCamera(0, 4, 0.02, 0.02), opts)); got != 0 {
		t.Errorf("a camera ray sees the sphere: radiance %v", got)
	}
}

// TestBakeShapedLights checks that lightmaps sample the same emitters as RenderCamera: a radius keeps an open floor's irradiance and a narrowed spread darkens the floor outside its cone only.
func TestBakeShapedLights(t *testing.T) {
	bake := func(light StaticLight) *LowLevelBakeResult {
		quad := cameraQuad(2)
		quad.UV2s = quad.UVs
		scene := &Scene{Meshes: []StaticMesh{{Object: "floor", Mesh: quad, World: math3d.Mat4Identity(), Material: matteWhite, HasUV2: true}}, Lights: []StaticLight{light}}
		opts := DefaultOptions()
		opts.Resolution, opts.TexelsPerUnit, opts.Samples, opts.DirectOnly, opts.Denoise, opts.Dilation = 48, 10, 256, true, DenoiseNone, 0
		res, err := Bake(scene, opts)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	mean := func(r *LowLevelBakeResult) float64 {
		var sum float64
		for _, c := range r.Atlases[0].Irradiance {
			sum += float64(c.Y)
		}
		return sum / float64(r.Stats.CoveredTexels)
	}
	hard, soft := mean(bake(pointAt(math3d.Vec3{Z: 1}, 0))), mean(bake(pointAt(math3d.Vec3{Z: 1}, 0.4)))
	if !(hard > 0) || !(math.Abs(soft/hard-1) <= 0.01) {
		t.Errorf("mean irradiance with a radius %.5f, without %.5f", soft, hard)
	}
	area := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: 1}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 0.1, Height: 0.1, Color: math3d.Vec3One(), Intensity: 4}
	full := bake(area)
	area.Spread = math3d.DegToRad(60)
	narrow := bake(area)
	brightest := func(r *LowLevelBakeResult) float64 {
		var m float64
		for _, c := range r.Atlases[0].Irradiance {
			m = max(m, float64(c.Y))
		}
		return m
	}
	lit := func(r *LowLevelBakeResult) (n int) {
		for _, c := range r.Atlases[0].Irradiance {
			if c.Y > 0 {
				n++
			}
		}
		return n
	}
	if a, b := brightest(full), brightest(narrow); !(math.Abs(b/a-1) <= 0.02) {
		t.Errorf("spread changes the irradiance under the light from %.4f to %.4f", a, b)
	}
	// The cone's 0.577 m circle covers 6.5% of the 4 m floor, the light's own size widens it slightly.
	if a, b := lit(full), lit(narrow); a != full.Stats.CoveredTexels || b == 0 || !(float64(b) <= 0.1*float64(a)) {
		t.Errorf("full spread lights %d of %d texels, a 60 degree one %d", a, full.Stats.CoveredTexels, b)
	}
}

// TestSceneLightShapes checks that a scene's radius and spread reach the tracer in world units and radians, and that 180 degrees is exactly the full spread.
func TestSceneLightShapes(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n" +
		"      - {id: a, scaleX: 3, light: {kind: point, radius: 0.25}}\n" +
		"      - {id: b, light: {kind: spot, radius: 0.5}}\n" +
		"      - {id: c, light: {kind: area, size: [1, 1], spread: 90}}\n" +
		"      - {id: d, light: {kind: area, size: [1, 1], spread: 180}}\n" +
		"      - {id: e, light: {kind: area, size: [1, 1]}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := cameraScene(built, frontCamera(), newCameraCaches())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ radius, spread float32 }{{0.25, 0}, {0.5, 0}, {0, math.Pi / 2}, {0, 0}, {0, 0}}
	if len(scene.Lights) != len(want) {
		t.Fatalf("scene has %d lights, want %d", len(scene.Lights), len(want))
	}
	for i, w := range want {
		if l := scene.Lights[i]; l.Radius != w.radius || !(math.Abs(float64(l.Spread-w.spread)) <= 1e-6) {
			t.Errorf("light %d has radius %v and spread %v, want %v and %v", i, l.Radius, l.Spread, w.radius, w.spread)
		}
	}
}

func TestLightShapeValidation(t *testing.T) {
	nan := float32(math.NaN())
	for _, c := range []struct {
		light StaticLight
		want  string
	}{
		{StaticLight{Kind: LightPoint, Radius: -1}, "radius"},
		{StaticLight{Kind: LightSpot, Radius: nan}, "radius"},
		{StaticLight{Kind: LightPoint, Radius: float32(math.Inf(1))}, "radius"},
		{StaticLight{Kind: LightArea, Spread: -0.1}, "spread"},
		{StaticLight{Kind: LightArea, Spread: 3.2}, "spread"},
		{StaticLight{Kind: LightArea, Spread: nan}, "spread"},
	} {
		scene := shapeFloor(matteWhite, pointAt(math3d.Vec3{Z: 1}, 0), c.light)
		_, camErr := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 2, Height: 2, Samples: 1})
		_, bakeErr := Bake(scene, DefaultOptions())
		_, probeErr := BakeLightProbeGrid(nil, scene, math3d.AABB{Max: math3d.Vec3One()}, [3]int{2, 2, 2}, DefaultOptions())
		_, tetraErr := BakeTetrahedralProbes(nil, scene, nil, TetraProbeBakeOptions{})
		for name, err := range map[string]error{"RenderCamera": camErr, "Bake": bakeErr, "BakeLightProbeGrid": probeErr, "BakeTetrahedralProbes": tetraErr} {
			if err == nil || !strings.Contains(err.Error(), "light 1 "+c.want) {
				t.Errorf("%s with %s %v, %v: error %v, want one naming light 1 and its %s", name, c.want, c.light.Radius, c.light.Spread, err, c.want)
			}
		}
	}
}

// TestCameraGPUShapedLights compares shaped lights rendered with GPU traversal, shadows and shading against the CPU, on a plain and a normal-mapped surface.
func TestCameraGPUShapedLights(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers || !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
		t.Skip("adapter lacks storage buffers or half-float targets")
	}
	normal := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	normal.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 132, B: 200, A: 255})
	tangent := math3d.Vec4{X: 1, W: 1}
	for _, mapped := range []bool{false, true} {
		mat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.1}, Metallic: 0.5, Roughness: 0.4}
		if mapped {
			mat.NormalTexture, mat.NormalScale = normal, 1
		}
		scene := shapeFloor(mat, pointAt(math3d.Vec3{X: -0.5, Z: 2}, 0.3), pointAt(math3d.Vec3{X: 0.5, Y: 0.5, Z: 2}, 0),
			StaticLight{Kind: LightArea, Position: math3d.Vec3{Y: -0.4, Z: 1.5}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 0.8, Height: 0.8, Color: math3d.Vec3One(), Intensity: 4, Spread: 0.8})
		scene.Meshes[0].Mesh.Tangents = []math3d.Vec4{tangent, tangent, tangent, tangent}
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "shade", Mesh: cameraQuad(0.3), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: true}})
		opts := CameraRenderOptions{Width: 31, Height: 19, Samples: 4, Bounces: 2}
		cpu := renderShape(t, scene, frontCamera(), opts)
		opts.Hardware = hw
		for _, set := range []func(){func() {}, func() { opts.HardwareShadows = true }, func() { opts.HardwareShading = true }} {
			set()
			img := renderShape(t, scene, frontCamera(), opts)
			if opts.HardwareShading && img.HardwareLightSamples == 0 {
				t.Error("GPU shading batched no light samples")
			}
			for i, c := range cpu.Pix {
				if d := c.Sub(img.Pix[i]).Len(); !(d <= 0.002*c.Len()+0.0001) {
					t.Fatalf("normal map %v, GPU shadows %v, GPU shading %v: pixel %d is %v, on the CPU %v", mapped, opts.HardwareShadows, opts.HardwareShading, i, img.Pix[i], c)
				}
			}
		}
	}
}

// TestShapedLightsThroughEffectSurfaces checks that surfaces which blend into what lies behind them without changing it, one of them through the middle of the sphere, change nothing: a sampled ray is weighed from the point it left, not from where it last crossed one, and counts a sphere once.
func TestShapedLightsThroughEffectSurfaces(t *testing.T) {
	area := StaticLight{Kind: LightArea, Position: math3d.Vec3{Z: 1.4}, Direction: math3d.Vec3{Z: -1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 2, Color: math3d.Vec3One(), Intensity: 4, Range: 2, Spread: 1}
	sphere := pointAt(math3d.Vec3{Z: 1.2}, 0.6)
	sphere.Range = 2
	invisible := Material{AlphaMode: render3d.AlphaBlend, Blend: scenemodel.MaterialBlendAdd, Unlit: true, DoubleSided: true}
	for name, light := range map[string]StaticLight{"sphere": sphere, "area": area} {
		scene := shapeFloor(Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.4}, light)
		opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 1}
		cam := stripCamera(0, 0.4, 0.1, 0.1)
		want := meanY(renderShape(t, scene, cam, opts))
		for _, z := range []float32{0.5, 1.2} {
			scene.Meshes = append(scene.Meshes, StaticMesh{Object: "effect", Mesh: cameraQuad(20), World: math3d.Translate(math3d.Vec3{Z: z}), Material: invisible})
		}
		if got := meanY(renderShape(t, scene, cam, opts)); !(want > 0) || !(math.Abs(got/want-1) <= 0.005) {
			t.Errorf("%s: radiance %.5f behind invisible effect surfaces, want %.5f", name, got, want)
		}
	}
}

// glassEmitters returns, by name, scenes of a dark floor under each kind of emitter that both light sampling and sampled rays find.
func glassEmitters(floor Material) map[string]*Scene {
	scenes := map[string]*Scene{}
	for _, name := range []string{"sphere", "area", "disk", "narrow"} {
		scenes[name] = shapeFloor(floor, linkLights()[name])
	}
	lamp := shapeFloor(floor)
	lamp.Meshes = append(lamp.Meshes, StaticMesh{Object: "lamp", Mesh: cameraQuad(0.8), World: math3d.Translate(math3d.Vec3{Z: 2}).Mul(math3d.RotateX(math.Pi)), Material: Material{Emissive: math3d.Vec3One()}})
	scenes["emissive"] = lamp
	return scenes
}

// TestEmittersThroughGlassCountOnce is issue #5020: with TransmissiveShadows shadow rays carry an emitter's light through a pane, about (1 - F)^2 of what the open floor gets, and the paths that refract through the pane to the emitter must not add it again, whichever light-path limits hold and whether the scene has light links.
func TestEmittersThroughGlassCountOnce(t *testing.T) {
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	matte := matteWhite
	matte.BaseColor = matte.BaseColor.Scale(0.1)
	shiny := glossy()
	shiny.BaseColor = shiny.BaseColor.Scale(0.1)
	for matName, floor := range map[string]Material{"matte": matte, "glossy": shiny} {
		for name, scene := range glassEmitters(floor) {
			open := meanY(renderShape(t, scene, cam, CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 1}))
			scene.Meshes = append(scene.Meshes, glassPane(t))
			for optName, opts := range map[string]CameraRenderOptions{
				"default":        {Bounces: 3},
				"limited":        {Bounces: 3, DiffuseBounces: 1, GlossyBounces: 1},
				"no refractions": {Bounces: 3, TransmissionBounces: 1},
				"linked":         {Bounces: 3},
			} {
				opts.Width, opts.Height, opts.Samples, opts.TransmissiveShadows = 16, 16, 256, true
				s := *scene
				if optName == "linked" {
					// A faint light whose mask leaves the pane out gives the scene links without lighting it.
					s.Meshes = slices.Clone(s.Meshes)
					s.Meshes[len(s.Meshes)-1].Layer = 2
					faint := pointAt(math3d.Vec3{Z: 2}, 0)
					faint.Intensity, faint.LightMask = 1e-6, 1
					s.Lights = append(slices.Clone(s.Lights), faint)
				}
				got, want := meanY(renderShape(t, &s, cam, opts)), open*0.96*0.96
				if !(math.Abs(got/want-1) <= 0.04) {
					t.Errorf("%s over a %s floor, %s: radiance %.5f through glass, want %.5f", name, matName, optName, got, want)
				}
			}
		}
	}
}

// TestEmittersBehindGlassInSmoothReflections checks that a smooth floor, whose few bright light samples are clamped, still reflects the emitters behind a pane: the directions it samples have to find them.
func TestEmittersBehindGlassInSmoothReflections(t *testing.T) {
	cam := stripCamera(0, 0.1, 0.1, 0.1)
	for _, rough := range []float32{0.05, 0.1, 0.2} {
		for name, scene := range glassEmitters(Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: rough}) {
			opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 1}
			open := meanY(renderShape(t, scene, cam, opts))
			scene.Meshes = append(scene.Meshes, glassPane(t))
			opts.TransmissiveShadows = true
			if got, want := meanY(renderShape(t, scene, cam, opts)), open*0.96*0.96; !(math.Abs(got/want-1) <= 0.04) {
				t.Errorf("%s, roughness %v: radiance %.5f through glass, want %.5f", name, rough, got, want)
			}
		}
	}
}

// TestSampledRaysFindLightBehindGlass checks that a ray weighs what it meets behind clear glass as it does without the glass, but for the glass's transmittance, whether or not light sampling could have drawn it.
func TestSampledRaysFindLightBehindGlass(t *testing.T) {
	for name, scene := range glassEmitters(matteWhite) {
		sum := func(pdf float32) float32 {
			rt := pathTracer(scene)
			rt.paths, rt.transmissiveShadows = &lightPaths{sampledEmitters: true}, true
			r := Ray{Origin: math3d.Vec3{X: 0.1, Y: 0.05, Z: 0.01}, Dir: math3d.Vec3{Z: 1}}
			area, emitted := rt.exhaustedEmitters(r, pdf, nil, &linkPath{}, nil, nil)
			return luminance(area.Add(emitted))
		}
		sampled, unsampled := sum(0.3), sum(0)
		scene.Meshes = append(scene.Meshes, glassPane(t))
		for _, c := range [][2]float32{{sum(0.3), sampled}, {sum(0), unsampled}} {
			if want := c[1] * 0.96 * 0.96; !(want > 0) || !(math.Abs(float64(c[0]/want)-1) <= 0.01) {
				t.Errorf("%s: %v behind glass, want %v", name, c[0], want)
			}
		}
	}
}

// TestEmittersThroughVolumeCountOnce checks that light a volume dims is still weighed against sampled rays: a glossy floor under a thin fog gets the same light from light sampling alone as combined with them.
func TestEmittersThroughVolumeCountOnce(t *testing.T) {
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	for name, scene := range glassEmitters(glossy()) {
		fog := fogBox(20, 20, 1, 0.5)
		fog.Transform = math3d.Translate(math3d.Vec3{Z: 1}).Mul(fog.Transform)
		fog.Color = [3]float32{}
		scene.volumes = []render3d.FogVolume{fog}
		opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 1024, DirectOnly: true, Volumes: &VolumeOptions{}}
		want := meanY(renderShape(t, scene, cam, opts))
		opts.DirectOnly, opts.Bounces = false, 1
		got := meanY(renderShape(t, scene, cam, opts))
		t.Logf("%s: light sampling %.5f, combined %.5f", name, want, got)
		if !(want > 0) || !(math.Abs(got/want-1) <= 0.04) {
			t.Errorf("%s: radiance %.5f through a volume, light sampling alone gives %.5f", name, got, want)
		}
	}
}

// TestSphereLightThroughInvisibleGlass checks that glass with an IOR of 1, whose shadow rays lose nothing, leaves a floor's light unchanged with TransmissiveShadows, although no path adds the sphere behind it.
func TestSphereLightThroughInvisibleGlass(t *testing.T) {
	scene := shapeFloor(matteWhite, pointAt(math3d.Vec3{Z: 2}, 1.2))
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 3, TransmissiveShadows: true}
	want := meanY(renderShape(t, scene, cam, opts))
	pane := glassPane(t)
	pane.Material.IOR = 1
	scene.Meshes = append(scene.Meshes, pane)
	if got := meanY(renderShape(t, scene, cam, opts)); !(math.Abs(got/want-1) <= 0.02) {
		t.Errorf("floor radiance %.5f through invisible glass, want %.5f", got, want)
	}
}

// TestSphereLightReflectedInsideGlass checks that light a pane reflects off its far face, which no shadow ray carries, still counts with TransmissiveShadows: the floor sees the sphere only by reflection in the pane, so nothing lies behind glass and the option must change nothing.
func TestSphereLightReflectedInsideGlass(t *testing.T) {
	pane := glassPane(t)
	pane.Material.IOR = 3
	wall := StaticMesh{Object: "wall", Mesh: cameraQuad(20), World: math3d.Translate(math3d.Vec3{X: 0.5, Z: -19.7}).Mul(math3d.RotateY(math.Pi / 2)), Material: Material{Roughness: 1, IOR: 1, DoubleSided: true}}
	scene := shapeFloor(matteWhite, pointAt(math3d.Vec3{X: 1, Z: 0.05}, 0.4))
	scene.Meshes = append(scene.Meshes, pane, wall)
	cam := stripCamera(0, 0.25, 0.1, 0.1)
	opts := CameraRenderOptions{Width: 32, Height: 32, Samples: 256, Bounces: 4}
	want := meanY(renderShape(t, scene, cam, opts))
	opts.TransmissiveShadows = true
	if got := meanY(renderShape(t, scene, cam, opts)); !(want > 0) || !(math.Abs(got/want-1) <= 0.03) {
		t.Errorf("reflected radiance %.5f with TransmissiveShadows, want %.5f", got, want)
	}
}

// TestSphereLightOnRandomWalkSubsurface checks that a radius keeps the light a random-walk subsurface sphere scatters.
func TestSphereLightOnRandomWalkSubsurface(t *testing.T) {
	ball, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatal(err)
	}
	render := func(radius float32, direct bool) float64 {
		scene := &Scene{Meshes: []StaticMesh{{Object: "ball", Mesh: ball, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1.4, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Radius: 0.1, Color: [3]float32{1, 1, 1}}}}}, Lights: []StaticLight{pointAt(math3d.Vec3{X: 1, Z: 3}, radius)}}
		return meanY(renderShape(t, scene, stripCamera(0, 2, 0.6, 0.6), CameraRenderOptions{Width: 16, Height: 16, Samples: 128, Bounces: 1, DirectOnly: direct, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}))
	}
	for _, direct := range []bool{false, true} {
		hard, soft := render(0, direct), render(0.5, direct)
		t.Logf("DirectOnly %v: %.5f without a radius, %.5f with", direct, hard, soft)
		if !(hard > 0) || !(math.Abs(soft/hard-1) <= 0.03) {
			t.Errorf("DirectOnly %v: radiance %.5f with a radius, %.5f without", direct, soft, hard)
		}
	}
}

// TestShapedLightsWithRayFlags checks that an object that casts no shadow, out of every ray's way, leaves the light of a sphere light on a glossy floor as it is: the rays that floor sends still find the sphere.
func TestShapedLightsWithRayFlags(t *testing.T) {
	render := func(flags scenemodel.RayFlags) float64 {
		scene := shapeFloor(Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.1}, pointAt(math3d.Vec3{Z: 1.5}, 0.4))
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: "far", Mesh: cameraQuad(1), World: math3d.Translate(math3d.Vec3{Z: -50}), Material: matteWhite, rays: flags})
		return meanY(renderShape(t, scene, stripCamera(0, 2, 0.6, 0.6), CameraRenderOptions{Width: 24, Height: 24, Samples: 128, Bounces: 2}))
	}
	want, got := render(scenemodel.RayFlags{}), render(scenemodel.RayFlags{Hidden: scenemodel.RayShadow})
	if !(want > 0) || !(math.Abs(got/want-1) <= 0.02) {
		t.Errorf("radiance %.5f with an object that casts no shadow in the scene, want %.5f", got, want)
	}
}

// TestRayQueryShapedLightsMatchCPU checks that RenderCamera renders shaped lights through a RayQuery device that traces the rays while the CPU shades, which recording a pass takes. TestRayQueryCameraLights holds the shader that does both to the CPU, and TestRayQuerySoftLightsMatchCPU the bakes.
func TestRayQueryShapedLightsMatchCPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	area := StaticLight{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 1, Height: 1, Color: math3d.Vec3One(), Intensity: 6, Spread: 1}
	for name, light := range map[string]StaticLight{"sphere": pointAt(math3d.Vec3{X: -1, Y: 2}, 0.5), "area": area} {
		scene := testRayQueryBakeScene()
		scene.Lights = append(scene.Lights, light)
		cam := CameraRenderOptions{Width: 24, Height: 16, Samples: 4, Bounces: 2, Seed: 9, Passes: PassDepth}
		cpu := renderShape(t, scene, frontCamera(), cam)
		cam.GPUDevice, cam.GPUWaiter = sr.Device(), sr
		img := renderShape(t, scene, frontCamera(), cam)
		if img.HardwareReadbacks == 0 {
			t.Errorf("%s: RenderCamera did not use the RayQuery device", name)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total, delta = total+c.Len(), delta+c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.01*total) {
			t.Errorf("%s: RayQuery RenderCamera differs from the CPU by %v over %v", name, delta, total)
		}
	}
}

// TestLightGroupsHoldShadowMaskedLights lights a glossy floor under a sheet by two lights that leave the sheet out of their shadow masks, each in a group of its own. What sampled rays find on them past the sheet must land in the group of the light it came from, so each group equals a render of its light alone.
func TestLightGroupsHoldShadowMaskedLights(t *testing.T) {
	inf := float32(math.Inf(1))
	cam := stripCamera(0, 0.4, 0.1, 0.1)
	for _, name := range []string{"sphere", "area", "disk", "narrow"} {
		warm, cold := linkLights()[name], linkLights()["sphere"]
		warm.object, warm.ShadowMask, warm.Color = "warm", 1, math3d.Vec3{X: 1}
		cold.object, cold.ShadowMask, cold.Color = "cold", 1, math3d.Vec3{Z: 1}
		scene := shapeFloor(glossy(), warm, cold)
		scene.Meshes = append(scene.Meshes, sheet(20, 0.5, 2))
		img := renderShape(t, scene, cam, CameraRenderOptions{Width: 16, Height: 16, Samples: 32, Bounces: 1, ClampDirect: inf, ClampIndirect: inf, Passes: PassLight,
			LightGroups: &CameraLightGroups{{Name: "warm", Objects: []string{"warm"}}, {Name: "cold", Objects: []string{"cold"}}}})
		assertPassesAddUp(t, img)
		for i, c := range img.Pix {
			assertSum(t, name+" light's group", i, img.Passes.LightGroups[0][i], math3d.Vec3{X: c.X})
			assertSum(t, "sphere light's group", i, img.Passes.LightGroups[1][i], math3d.Vec3{Z: c.Z})
		}
	}
}

// TestLightGroupsHoldShapedLights lights a scene with no other source by a sphere light and an area light with a narrowed Spread, each in a group of its own: the light that sampled rays reach on them, not only their light sampling, must land in their groups, leaving nothing ungrouped.
func TestLightGroupsHoldShapedLights(t *testing.T) {
	inf := float32(math.Inf(1))
	scene := cornerScene()
	scene.Lights = []StaticLight{
		{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 1, Z: 1}, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.2}, Intensity: 4, Radius: 0.3, object: "warm"},
		{Kind: LightArea, Position: math3d.Vec3{X: -0.5, Y: 1.4, Z: 1.2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 0.6, Height: 0.6, Color: math3d.Vec3{X: 0.2, Y: 0.4, Z: 1}, Intensity: 3, Spread: math3d.DegToRad(80), object: "cold"},
	}
	scene.Sky.Gradient, scene.Sky.SolidColor = false, math3d.Vec3{}
	scene.Meshes[2].Material.Emissive = math3d.Vec3{}
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 8, Bounces: 3, ClampDirect: inf, ClampIndirect: inf, Passes: PassLight,
		LightGroups: &CameraLightGroups{{Name: "warm", Objects: []string{"warm"}}, {Name: "cold", Objects: []string{"cold"}}}}
	img := renderPaths(t, scene, cornerCamera(), o)
	assertPassesAddUp(t, img)
	var lit, stray float64
	for i, c := range img.Pix {
		lit += float64(luminance(c))
		stray += float64(luminance(img.Passes.Ungrouped[i]))
	}
	if !(lit > 1) || !(stray <= 1e-4*lit) {
		t.Fatalf("%v of the image's %v is ungrouped", stray, lit)
	}
}

// TestFibersBesideGlassWithTransmissiveShadows checks that sampled rays that meet a fiber end there: glass out of the way changes no light on fur or the wall behind it.
func TestFibersBesideGlassWithTransmissiveShadows(t *testing.T) {
	scene := fiberScene(math3d.Vec3One())
	scene.Meshes = append(scene.Meshes, StaticMesh{Object: "back", Mesh: cameraQuad(20), World: math3d.Translate(math3d.Vec3{Z: -1}), Material: matteWhite})
	scene.Lights = []StaticLight{linkLights()["area"]}
	opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 256, Bounces: 3, TransmissiveShadows: true}
	want := luminance(meanPix(renderHair(t, scene, opts)))
	scene.Meshes = append(scene.Meshes, StaticMesh{Object: "glass", Mesh: unitCube(t), World: math3d.Translate(math3d.Vec3{X: 30}), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5}})
	if got := luminance(meanPix(renderHair(t, scene, opts))); !(want > 0) || !(math.Abs(float64(got/want)-1) <= 0.02) {
		t.Errorf("radiance %v beside glass, want %v", got, want)
	}
}
