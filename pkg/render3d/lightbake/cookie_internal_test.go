package lightbake

import (
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// halfWhiteBlackCookie creates an sRGB RGBA8 cookie whose left half (u < 0.5) is black and right half (u >= 0.5) is white.
func halfWhiteBlackCookie(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{A: 255}
			if x >= w/2 {
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// stainedGlassCookie creates an sRGB RGBA8 cookie whose left half is warm red and right half is cool blue.
func stainedGlassCookie(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetNRGBA(x, y, color.NRGBA{R: 230, G: 40, B: 25, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 25, G: 90, B: 240, A: 255})
			}
		}
	}
	return img
}

// nonComparableImage wraps a slice by value so reflect.TypeOf(img).Comparable() is false.
type nonComparableImage struct {
	pix []color.NRGBA
	w   int
	h   int
}

func (n nonComparableImage) ColorModel() color.Model { return color.NRGBAModel }
func (n nonComparableImage) Bounds() image.Rectangle { return image.Rect(0, 0, n.w, n.h) }
func (n nonComparableImage) At(x, y int) color.Color { return n.pix[y*n.w+x] }

// wrappedImage embeds image.Image so reflect.TypeOf(wrappedImage{}).Comparable() is true
// even when its dynamic field holds a non-comparable image value (like nonComparableImage).
type wrappedImage struct {
	image.Image
}

func TestSpotCookieMatchesRender3DEvaluateSpotCookie(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Build a gradient + colored cookie and also a non-zero-origin sub-image.
	grad := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	for y := range 6 {
		for x := range 8 {
			grad.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 32),
				G: uint8(y * 45),
				B: uint8((7 - x) * 30),
				A: 255,
			})
		}
	}
	sub := grad.SubImage(image.Rect(2, 1, 7, 5))

	// Premultiplied *image.RGBA with opaque, semi-transparent (alpha < 255), and zero-alpha pixels.
	rgbaAlpha := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			switch (x + y) % 4 {
			case 0:
				rgbaAlpha.SetRGBA(x, y, color.RGBA{R: 255, G: 128, B: 64, A: 255})
			case 1:
				// Semi-transparent premultiplied pixel (alpha < 255).
				rgbaAlpha.SetRGBA(x, y, color.RGBA{R: 100, G: 40, B: 20, A: 128})
			case 2:
				// Nearly transparent premultiplied pixel.
				rgbaAlpha.SetRGBA(x, y, color.RGBA{R: 16, G: 32, B: 48, A: 64})
			default:
				// Zero-alpha pixel.
				rgbaAlpha.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}

	cookies := []struct {
		name string
		img  image.Image
	}{
		{"half_bw", halfWhiteBlackCookie(16, 16)},
		{"stained_glass", stainedGlassCookie(16, 16)},
		{"gradient", grad},
		{"subimage", sub},
		{"rgba_alpha", rgbaAlpha},
	}

	configs := []struct {
		name  string
		pos   math3d.Vec3
		dir   math3d.Vec3
		up    math3d.Vec3
		outer float32
		rng   float32
	}{
		{"forward_default_up", math3d.Vec3{X: 0, Y: 1, Z: 3}, math3d.Vec3{Z: -1}, math3d.Vec3{}, math3d.DegToRad(35), 10},
		{"forward_roll_90", math3d.Vec3{X: 0, Y: 1, Z: 3}, math3d.Vec3{Z: -1}, math3d.Vec3{X: 1}, math3d.DegToRad(35), 10},
		{"forward_roll_180", math3d.Vec3{X: 0, Y: 1, Z: 3}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: -1}, math3d.DegToRad(35), 10},
		{"down_neg_z_up", math3d.Vec3{X: 0, Y: 4, Z: 0}, math3d.Vec3{Y: -1}, math3d.Vec3{Z: -1}, math3d.DegToRad(40), 0},
		{"down_pos_x_up", math3d.Vec3{X: 0, Y: 4, Z: 0}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.DegToRad(40), 0},
		{"tilted_rolled", math3d.Vec3{X: -1.5, Y: 3.2, Z: 2.1}, math3d.Vec3{X: 0.4, Y: -0.8, Z: -0.5}, math3d.Vec3{X: 0.3, Y: 0.7, Z: -0.6}, math3d.DegToRad(28), 15},
	}

	for _, ck := range cookies {
		gpuTex, err := render3d.UploadTexture(nil, dev, ck.img, render3d.TextureUpload{SRGB: true, Projector: true})
		if err != nil {
			t.Fatalf("UploadTexture(%s): %v", ck.name, err)
		}
		t.Cleanup(func() { _ = gpuTex.Close() })

		for _, cfg := range configs {
			t.Run(ck.name+"/"+cfg.name, func(t *testing.T) {
				sl := StaticLight{
					Kind:           LightSpot,
					Position:       cfg.pos,
					Direction:      cfg.dir,
					Up:             cfg.up,
					Color:          math3d.Vec3One(),
					Intensity:      10,
					Range:          cfg.rng,
					OuterConeAngle: cfg.outer,
					Projector:      ck.img,
				}
				built := buildSpotCookies([]StaticLight{sl})
				if len(built) != 1 || built[0] == nil {
					t.Fatalf("buildSpotCookies did not build evaluator")
				}
				rSpot := render3d.SpotLight{
					Position:       cfg.pos,
					Direction:      cfg.dir,
					Up:             cfg.up,
					OuterConeAngle: cfg.outer,
					Range:          cfg.rng,
					Projector:      gpuTex,
				}

				// Sample across a 3D grid around the light including behind, outside frustum, and inside cone.
				for ix := -4; ix <= 4; ix++ {
					for iy := -4; iy <= 4; iy++ {
						for iz := -4; iz <= 4; iz++ {
							p := cfg.pos.Add(math3d.Vec3{
								X: float32(ix) * 0.75,
								Y: float32(iy) * 0.75,
								Z: float32(iz) * 0.75,
							})
							got := built[0].eval(p)
							want := render3d.EvaluateSpotCookie(rSpot, p)
							if got != want {
								t.Fatalf("worldPos=%v: got %v, want %v (exact match)", p, got, want)
							}
						}
					}
				}
			})
		}
	}
}

func TestSpotCookieEdgeCases(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cookie := halfWhiteBlackCookie(8, 8)

	t.Run("directional and area projector ignored", func(t *testing.T) {
		lights := []StaticLight{
			{Kind: LightArea, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 5, Width: 1, Height: 1, Projector: cookie},
			{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 5, Projector: cookie},
		}
		if got := buildSpotCookies(lights); got != nil {
			t.Fatalf("expected nil spotCookies for directional and area lights, got %v", got)
		}
	})

	t.Run("point projector builds a cubemap evaluator", func(t *testing.T) {
		lights := []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3One(), Intensity: 5, Projector: cookie},
		}
		got := buildSpotCookies(lights)
		if len(got) != 1 || got[0] == nil || !got[0].point {
			t.Fatalf("expected one point cookie evaluator, got %v", got)
		}
		// A square image is not a cubemap layout, so it keeps no pixels and passes light through unchanged, as render3d.EvaluatePointCookie does.
		if v := got[0].eval(math3d.Vec3{}); v != math3d.Vec3One() {
			t.Errorf("non-cubemap point projector = %v, want (1,1,1)", v)
		}
	})

	t.Run("typed nil image treated as no projector", func(t *testing.T) {
		var nilNRGBA *image.NRGBA
		lights := []StaticLight{
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Projector: nilNRGBA},
		}
		if got := buildSpotCookies(lights); got != nil {
			t.Fatalf("expected nil spotCookies for typed-nil Projector, got %v", got)
		}
	})

	t.Run("empty image returns 1 inside frustum and 0 outside or behind", func(t *testing.T) {
		empty := image.NewNRGBA(image.Rect(0, 0, 0, 0))
		lights := []StaticLight{
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: math3d.DegToRad(30), Projector: empty},
		}
		cookies := buildSpotCookies(lights)
		if len(cookies) != 1 || cookies[0] == nil {
			t.Fatalf("expected non-nil spotCookie entry for non-nil empty image")
		}
		if got := cookies[0].eval(math3d.Vec3{Y: 0}); got != math3d.Vec3One() {
			t.Errorf("inside frustum with empty image = %v, want (1,1,1)", got)
		}
		if got := cookies[0].eval(math3d.Vec3{Y: 5}); got != (math3d.Vec3{}) {
			t.Errorf("behind light with empty image = %v, want (0,0,0)", got)
		}
		if got := cookies[0].eval(math3d.Vec3{X: 10, Y: 0}); got != (math3d.Vec3{}) {
			t.Errorf("outside frustum with empty image = %v, want (0,0,0)", got)
		}
	})

	t.Run("non-comparable image.Image value does not panic", func(t *testing.T) {
		nc := nonComparableImage{
			w: 2, h: 1,
			pix: []color.NRGBA{{R: 0, G: 0, B: 0, A: 255}, {R: 255, G: 255, B: 255, A: 255}},
		}
		lights := []StaticLight{
			{Kind: LightSpot, Position: math3d.Vec3{Z: 3}, Direction: math3d.Vec3{Z: -1}, Up: math3d.Vec3Up(), OuterConeAngle: math3d.DegToRad(40), Projector: nc},
			{Kind: LightSpot, Position: math3d.Vec3{Z: 3}, Direction: math3d.Vec3{Z: -1}, Up: math3d.Vec3Up(), OuterConeAngle: math3d.DegToRad(40), Projector: wrappedImage{nc}},
		}
		cookies := buildSpotCookies(lights)
		if len(cookies) != 2 || cookies[0] == nil || cookies[1] == nil {
			t.Fatalf("expected cookies for nonComparableImage and wrappedImage")
		}
		// Spot at Z=3 facing -Z with Up=+Y has right = dir x up = +X.
		for idx, ck := range cookies {
			left := ck.eval(math3d.Vec3{X: -1.5, Y: 0, Z: 0})
			right := ck.eval(math3d.Vec3{X: 1.5, Y: 0, Z: 0})
			if !(left.X <= 0.01) || !(right.X >= 0.99) {
				t.Errorf("cookie[%d] left=%v right=%v, want left~0 right~1", idx, left, right)
			}
		}
	})

	t.Run("multiple spot lights sharing one projector reuse decoded pixels", func(t *testing.T) {
		shared := halfWhiteBlackCookie(16, 16)
		lights := []StaticLight{
			{Kind: LightSpot, Position: math3d.Vec3{Z: 3}, Direction: math3d.Vec3{Z: -1}, Up: math3d.Vec3Up(), OuterConeAngle: math3d.DegToRad(40), Projector: shared},
			{Kind: LightSpot, Position: math3d.Vec3{Z: 3}, Direction: math3d.Vec3{Z: -1}, Up: math3d.Vec3{Y: -1}, OuterConeAngle: math3d.DegToRad(40), Projector: shared},
		}
		cookies := buildSpotCookies(lights)
		if len(cookies) != 2 || cookies[0] == nil || cookies[1] == nil {
			t.Fatalf("expected two spotCookie evaluators")
		}
		if len(cookies[0].pixels) == 0 || &cookies[0].pixels[0] != &cookies[1].pixels[0] {
			t.Fatalf("expected shared projector to reuse cached pixel slice")
		}
		// Opposite Up vectors invert which half (+X vs -X) is lit.
		if !(cookies[0].eval(math3d.Vec3{X: 1, Z: 0}).X >= 0.99) || !(cookies[0].eval(math3d.Vec3{X: -1, Z: 0}).X <= 0.01) {
			t.Errorf("spot 0 cookie mismatch")
		}
		if !(cookies[1].eval(math3d.Vec3{X: -1, Z: 0}).X >= 0.99) || !(cookies[1].eval(math3d.Vec3{X: 1, Z: 0}).X <= 0.01) {
			t.Errorf("spot 1 cookie mismatch")
		}
	})

	t.Run("non-finite inputs and degenerate cone angles never produce NaN or panic", func(t *testing.T) {
		badLights := []StaticLight{
			{Kind: LightSpot, Position: math3d.Vec3{X: nan, Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: nan}, OuterConeAngle: 0.5, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Up: math3d.Vec3{X: nan, Y: inf}, OuterConeAngle: 0.5, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: nan, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: -0.5, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Range: nan, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Range: inf, Intensity: 10, Color: math3d.Vec3One(), Projector: cookie},
			{Kind: LightSpot, Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, OuterConeAngle: 0.5, Intensity: nan, Color: math3d.Vec3One(), Projector: cookie},
		}
		cookies := buildSpotCookies(badLights)
		for i, c := range cookies {
			for _, p := range []math3d.Vec3{{}, {Y: 0}, {Y: 5}, {X: nan}} {
				v := c.eval(p)
				if !isFiniteVec3(v) {
					t.Fatalf("light %d eval(%v) = %v, want finite", i, p, v)
				}
			}
		}

		// Also run full RenderCamera, Bake, and BakeLightProbeGrid on badLights to ensure no NaNs propagate.
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(4), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}},
			Lights: badLights,
		}
		img, err := renderSceneCamera(scene, topDownFloorCamera(2, 2), CameraRenderOptions{Width: 8, Height: 8, Samples: 2, DirectOnly: true})
		if err != nil {
			t.Fatalf("renderSceneCamera: %v", err)
		}
		for i, c := range img.Pix {
			if !isFiniteVec3(c) {
				t.Fatalf("camera pixel %d non-finite: %v", i, c)
			}
		}
		opts := DefaultOptions()
		opts.Resolution = 16
		opts.Samples = 4
		opts.DirectOnly = true
		opts.Denoise = DenoiseNone
		baked, err := Bake(scene, opts)
		if err != nil {
			t.Fatalf("Bake: %v", err)
		}
		for i, c := range baked.Atlases[0].Irradiance {
			if !isFiniteVec3(c) {
				t.Fatalf("lightmap texel %d non-finite: %v", i, c)
			}
		}
		grid, err := BakeLightProbeGrid(baked.BVH, scene, math3d.AABB{Min: math3d.Vec3{X: -1, Y: 0.2, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1.2, Z: 1}}, [3]int{2, 1, 2}, opts)
		if err != nil {
			t.Fatalf("BakeLightProbeGrid: %v", err)
		}
		for pi, sh := range grid.Probes {
			for ci, coeff := range sh.Coeff {
				for ch, v := range coeff {
					if !isFinite32(v) {
						t.Fatalf("probe %d coeff %d ch %d non-finite: %v", pi, ci, ch, v)
					}
				}
			}
		}
	})
}

func TestRenderCameraSpotCookieCPUAndGPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	hw, hwErr := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if hwErr == nil {
		t.Cleanup(hw.Close)
	}

	bwImg := halfWhiteBlackCookie(32, 32)
	rgbImg := stainedGlassCookie(32, 32)

	bwGPU, err := render3d.UploadTexture(nil, dev, bwImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bwGPU.Close() })
	rgbGPU, err := render3d.UploadTexture(nil, dev, rgbImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rgbGPU.Close() })

	// Plane on Z = 0 facing +Z, camera at Z = 4 looking at origin.
	plane := StaticMesh{
		Object:   "wall",
		Mesh:     cameraQuad(6),
		World:    math3d.Mat4Identity(),
		Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1},
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 4, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	t.Run("half black half white and roll 90 and 180", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			up   math3d.Vec3
			// Sample pixel coordinates (x, y) in a 32x32 image covering [-2, 2]^2 (x left->right, y top->bottom).
			litX, litY   int
			darkX, darkY int
			litWorld     math3d.Vec3
		}{
			// Default Up=+Y: dir=(0,0,-1), right=dir x up = +X. Left half (x<0) is u<0.5 (black), right half (x>0) is u>0.5 (white).
			{"unrolled", math3d.Vec3Up(), 24, 16, 8, 16, math3d.Vec3{X: 1, Y: 0, Z: 0}},
			// Roll +90 deg: Up = (-1, 0, 0) -> right = (0,0,-1) x (-1,0,0) = (0, +1, 0) -> top half (y>0, pixel y<16) is white, bottom half is black!
			{"roll_90", math3d.Vec3{X: -1}, 16, 8, 16, 24, math3d.Vec3{X: 0, Y: 1, Z: 0}},
			// Roll 180 deg: Up = (0, -1, 0) -> right = -X -> left half (x<0, pixel x<16) is white, right half is black!
			{"roll_180", math3d.Vec3{Y: -1}, 8, 16, 24, 16, math3d.Vec3{X: -1, Y: 0, Z: 0}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				light := StaticLight{
					Kind:           LightSpot,
					Position:       math3d.Vec3{Z: 3},
					Direction:      math3d.Vec3{Z: -1},
					Up:             tc.up,
					Color:          math3d.Vec3One(),
					Intensity:      20,
					InnerConeAngle: math3d.DegToRad(30),
					OuterConeAngle: math3d.DegToRad(45),
					Projector:      bwImg,
				}
				scene := &Scene{Meshes: []StaticMesh{plane}, Lights: []StaticLight{light}}
				baseOpts := CameraRenderOptions{Width: 32, Height: 32, Samples: 4, DirectOnly: true, Seed: 1, Workers: 2}
				cpuImg, err := renderSceneCamera(scene, cam, baseOpts)
				if err != nil {
					t.Fatal(err)
				}

				darkPix := cpuImg.At(tc.darkX, tc.darkY)
				litPix := cpuImg.At(tc.litX, tc.litY)
				if darkPix != (math3d.Vec3{}) {
					t.Errorf("dark half pixel = %v, want (0,0,0)", darkPix)
				}
				// Verify lit half matches analytical Lambertian PBR * EvaluateSpotCookie.
				rSpot := render3d.SpotLight{
					Position:       light.Position,
					Direction:      light.Direction,
					Up:             light.Up,
					Color:          light.Color,
					Intensity:      light.Intensity,
					InnerConeAngle: light.InnerConeAngle,
					OuterConeAngle: light.OuterConeAngle,
					Projector:      bwGPU,
				}
				cookieRef := render3d.EvaluateSpotCookie(rSpot, tc.litWorld)
				if !(cookieRef.X >= 0.99) {
					t.Fatalf("sanity: EvaluateSpotCookie at %v = %v, want ~1", tc.litWorld, cookieRef)
				}
				toLight := light.Position.Sub(tc.litWorld)
				dist := toLight.Len()
				toLight = toLight.Scale(1 / dist)
				atten := render3d.PointLightAttenuation(dist*dist, 0) * spotConeAttenuation(&light, light.Direction, toLight)
				pbr := render3d.EvaluatePBR(math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, toLight, render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Roughness: 1})
				wantLit := mulVec3(pbr, light.Color.Scale(light.Intensity*atten*toLight.Z))
				wantLit = mulVec3(wantLit, cookieRef)
				if diff := litPix.Sub(wantLit).Len(); !(diff <= 0.04*wantLit.Len()) {
					t.Errorf("lit pixel = %v, want %v (diff %.4f)", litPix, wantLit, diff)
				}

				// Verify GPU paths (Hardware, HardwareShadows, HardwareShading) match CPU!
				if hwErr == nil && hw.Device().Features().StorageBuffers {
					for _, gpuMode := range []struct {
						name    string
						shadows bool
						shading bool
					}{
						{"Hardware", false, false},
						{"HardwareShadows", true, false},
						{"HardwareShading", true, true},
					} {
						if gpuMode.shading && !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
							continue
						}
						gOpts := baseOpts
						gOpts.Hardware = hw
						gOpts.HardwareShadows = gpuMode.shadows
						gOpts.HardwareShading = gpuMode.shading
						gImg, err := renderSceneCamera(scene, cam, gOpts)
						if err != nil {
							t.Fatalf("%s: %v", gpuMode.name, err)
						}
						if gImg.At(tc.darkX, tc.darkY) != (math3d.Vec3{}) {
							t.Errorf("%s dark pixel = %v, want 0", gpuMode.name, gImg.At(tc.darkX, tc.darkY))
						}
						var total, delta float32
						for i, c := range cpuImg.Pix {
							total += c.Len()
							delta += c.Sub(gImg.Pix[i]).Len()
						}
						if !(total > 0 && delta < 0.005*total) {
							t.Errorf("%s vs CPU radiance diff %v / %v", gpuMode.name, delta, total)
						}
						if gpuMode.shading && gImg.HardwareLightSamples == 0 {
							t.Errorf("HardwareShading reported 0 HardwareLightSamples; expected GPU lighting batching on lit pixels")
						}
					}
				}
			})
		}
	})

	t.Run("stained glass RGB cookie and straight down roll", func(t *testing.T) {
		// Floor at Y = 0 facing +Y, spot light straight down from Y = 3 with Up = (0, 0, -1) (rotX = -pi/2).
		// Direction = (0, -1, 0), Up = (0, 0, -1) -> right = dir x up = (+1, 0, 0).
		// Left (-X) gets red (u < 0.5), right (+X) gets blue (u > 0.5).
		floor := StaticMesh{
			Object:   "floor",
			Mesh:     cameraQuad(6),
			World:    math3d.RotateX(-math.Pi / 2),
			Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1},
		}
		light := StaticLight{
			Kind:           LightSpot,
			Position:       math3d.Vec3{Y: 3},
			Direction:      math3d.Vec3{Y: -1},
			Up:             math3d.Vec3{Z: -1},
			Color:          math3d.Vec3One(),
			Intensity:      25,
			InnerConeAngle: math3d.DegToRad(30),
			OuterConeAngle: math3d.DegToRad(45),
			Projector:      rgbImg,
		}
		scene := &Scene{Meshes: []StaticMesh{floor}, Lights: []StaticLight{light}}
		downCam := topDownFloorCamera(2, 4)
		opts := CameraRenderOptions{Width: 32, Height: 32, Samples: 4, DirectOnly: true, Seed: 2, Workers: 2}
		img, err := renderSceneCamera(scene, downCam, opts)
		if err != nil {
			t.Fatal(err)
		}
		leftPix := img.At(8, 16)   // world X ~ -1
		rightPix := img.At(24, 16) // world X ~ +1
		rSpot := render3d.SpotLight{
			Position:       light.Position,
			Direction:      light.Direction,
			Up:             light.Up,
			OuterConeAngle: light.OuterConeAngle,
			Projector:      rgbGPU,
		}
		wantLeftCookie := render3d.EvaluateSpotCookie(rSpot, math3d.Vec3{X: -1, Y: 0, Z: 0})
		wantRightCookie := render3d.EvaluateSpotCookie(rSpot, math3d.Vec3{X: 1, Y: 0, Z: 0})

		// Compare color channel ratios against EvaluateSpotCookie.
		if !(leftPix.X > leftPix.Z*5 && rightPix.Z > rightPix.X*5) {
			t.Fatalf("expected red on left (%v) and blue on right (%v)", leftPix, rightPix)
		}
		if gotRatio, wantRatio := leftPix.Y/leftPix.X, wantLeftCookie.Y/wantLeftCookie.X; !(math.Abs(float64(gotRatio-wantRatio)) <= 0.01) {
			t.Errorf("left G/R ratio = %.4f, want %.4f", gotRatio, wantRatio)
		}
		if gotRatio, wantRatio := rightPix.Y/rightPix.Z, wantRightCookie.Y/wantRightCookie.Z; !(math.Abs(float64(gotRatio-wantRatio)) <= 0.01) {
			t.Errorf("right G/B ratio = %.4f, want %.4f", gotRatio, wantRatio)
		}

		if hwErr == nil && hw.Device().Features().StorageBuffers && hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
			gOpts := opts
			gOpts.Hardware = hw
			gOpts.HardwareShadows = true
			gOpts.HardwareShading = true
			gImg, err := renderSceneCamera(scene, downCam, gOpts)
			if err != nil {
				t.Fatalf("HardwareShading stained glass: %v", err)
			}
			var total, delta float32
			for i, c := range img.Pix {
				total += c.Len()
				delta += c.Sub(gImg.Pix[i]).Len()
			}
			if !(total > 0 && delta < 0.005*total) {
				t.Errorf("HardwareShading stained glass diff %v / %v", delta, total)
			}
		}
	})
}

func TestCausticsSpotCookie(t *testing.T) {
	box := unitBoxMesh(t)
	floorMesh := cameraQuad(10)
	floorWorld := math3d.RotateX(-math.Pi / 2)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	glassMat := Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: 1.5}
	// Thin glass pane hovering over the floor so refracted spot photons pass straight down to the floor.
	paneWorld := math3d.Translate(math3d.Vec3{Y: 0.8}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: 0.05, Z: 4}))

	// Camera sits beneath the glass pane (y = 0.4) looking straight down at the floor (y = 0) across [-1.5, 1.5]^2.
	cam := topDownFloorCamera(0.4, 3.0)
	opts := CameraRenderOptions{
		Width:      24,
		Height:     8,
		Samples:    2,
		DirectOnly: true,
		Seed:       9,
		Workers:    2,
		Caustics:   &CausticsOptions{Photons: 60_000, GatherRadius: 0.12, MaxBounces: 6},
	}

	avgRegion := func(img *CameraImage, x0, x1 int) math3d.Vec3 {
		var sum math3d.Vec3
		n := 0
		for y := 2; y < img.Height-2; y++ {
			for x := x0; x < x1; x++ {
				sum = sum.Add(img.At(x, y))
				n++
			}
		}
		return sum.Scale(1 / float32(n))
	}

	t.Run("half black half white cookie gates caustics", func(t *testing.T) {
		// Spot straight down with Up = (0, 0, -1): right = +X -> left (-X) is dark, right (+X) is white.
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "pane", Mesh: box, World: paneWorld, Material: glassMat},
			},
			Lights: []StaticLight{{
				Kind:           LightSpot,
				Position:       math3d.Vec3{Y: 4},
				Direction:      math3d.Vec3{Y: -1},
				Up:             math3d.Vec3{Z: -1},
				Color:          math3d.Vec3One(),
				Intensity:      80,
				InnerConeAngle: math3d.DegToRad(25),
				OuterConeAngle: math3d.DegToRad(40),
				Projector:      halfWhiteBlackCookie(32, 32),
			}},
		}
		img, err := renderSceneCamera(scene, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		darkSide := avgRegion(img, 2, 8)  // X < -0.5
		litSide := avgRegion(img, 16, 22) // X > +0.5
		t.Logf("bw caustic: darkSide=%v litSide=%v", darkSide, litSide)
		if !(luminance(darkSide) <= 1e-4) {
			t.Errorf("dark half received caustic %v, want ~0", darkSide)
		}
		if !(luminance(litSide) >= 0.5) {
			t.Errorf("lit half received caustic %v, want bright caustic > 0.5", litSide)
		}
	})

	t.Run("stained glass cookie tints caustics", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "pane", Mesh: box, World: paneWorld, Material: glassMat},
			},
			Lights: []StaticLight{{
				Kind:           LightSpot,
				Position:       math3d.Vec3{Y: 4},
				Direction:      math3d.Vec3{Y: -1},
				Up:             math3d.Vec3{Z: -1},
				Color:          math3d.Vec3One(),
				Intensity:      80,
				InnerConeAngle: math3d.DegToRad(25),
				OuterConeAngle: math3d.DegToRad(40),
				Projector:      stainedGlassCookie(32, 32),
			}},
		}
		img, err := renderSceneCamera(scene, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		leftSide := avgRegion(img, 2, 8)
		rightSide := avgRegion(img, 16, 22)
		t.Logf("stained caustic: left=%v right=%v", leftSide, rightSide)
		if !(leftSide.X > 0.4 && leftSide.X > leftSide.Z*5) {
			t.Errorf("left caustic = %v, want strong red tint", leftSide)
		}
		if !(rightSide.Z > 0.4 && rightSide.Z > rightSide.X*5) {
			t.Errorf("right caustic = %v, want strong blue tint", rightSide)
		}
	})
}

func TestSpotCookieZeroProjectorBitIdentical(t *testing.T) {
	// Verify that a spot light without a projector produces bit-for-bit identical results
	// regardless of Up (and buildSpotCookies returns nil so no extra work runs).
	floor := StaticMesh{
		Object:   "floor",
		Mesh:     cameraQuad(4),
		World:    math3d.RotateX(-math.Pi / 2),
		Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 0.7},
	}
	spotA := StaticLight{
		Kind:           LightSpot,
		Position:       math3d.Vec3{Y: 3},
		Direction:      math3d.Vec3{Y: -1},
		Color:          math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
		Intensity:      20,
		Range:          8,
		InnerConeAngle: math3d.DegToRad(15),
		OuterConeAngle: math3d.DegToRad(35),
	}
	spotB := spotA
	spotB.Up = math3d.Vec3{X: 1} // rolled Up must not affect unprojected spot lights

	if cookies := buildSpotCookies([]StaticLight{spotA, spotB}); cookies != nil {
		t.Fatalf("expected nil spotCookies when Projector is nil")
	}

	sceneA := &Scene{Meshes: []StaticMesh{floor}, Lights: []StaticLight{spotA}}
	sceneB := &Scene{Meshes: []StaticMesh{floor}, Lights: []StaticLight{spotB}}

	cam := topDownFloorCamera(2, 3)
	camOpts := CameraRenderOptions{Width: 16, Height: 16, Samples: 4, Bounces: 2, Seed: 7, Workers: 2}
	imgA, err := renderSceneCamera(sceneA, cam, camOpts)
	if err != nil {
		t.Fatal(err)
	}
	imgB, err := renderSceneCamera(sceneB, cam, camOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(imgA.Pix, imgB.Pix) {
		t.Fatal("RenderCamera differs for unprojected spot light")
	}

	bakeOpts := DefaultOptions()
	bakeOpts.Resolution = 32
	bakeOpts.Samples = 8
	bakeOpts.Bounces = 1
	bakeOpts.Denoise = DenoiseNone
	bakeOpts.Seed = 7
	bakeA, err := Bake(sceneA, bakeOpts)
	if err != nil {
		t.Fatal(err)
	}
	bakeB, err := Bake(sceneB, bakeOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(bakeA.Atlases[0].Irradiance, bakeB.Atlases[0].Irradiance) {
		t.Fatal("Bake lightmap differs for unprojected spot light")
	}

	bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: 0.5, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1.5, Z: 1}}
	probesA, err := BakeLightProbeGrid(bakeA.BVH, sceneA, bounds, [3]int{3, 1, 3}, bakeOpts)
	if err != nil {
		t.Fatal(err)
	}
	probesB, err := BakeLightProbeGrid(bakeB.BVH, sceneB, bounds, [3]int{3, 1, 3}, bakeOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(probesA.Probes, probesB.Probes) {
		t.Fatal("BakeLightProbeGrid differs for unprojected spot light")
	}
}

// pointCookieLayoutImage lays out six distinct gradient faces (+X, -X, +Y, -Y, +Z, -Z) in a single-image cubemap of the given layout, using render3d's own decoder to place each face.
func pointCookieLayoutImage(t *testing.T, faceSize int, layout string) image.Image {
	t.Helper()
	var faces [6]image.Image
	for f := range 6 {
		img := image.NewNRGBA(image.Rect(0, 0, faceSize, faceSize))
		for y := range faceSize {
			for x := range faceSize {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(40*f + 7*x), G: uint8(255 - 9*y), B: uint8(30 * ((x + y + f) % 8)), A: 255})
			}
		}
		faces[f] = img
	}
	strip, err := render3d.PointCookieStripFromImages(faces)
	if err != nil {
		t.Fatalf("PointCookieStripFromImages: %v", err)
	}
	if layout == "6x1" {
		return strip
	}
	cells := map[string][6][3]int{
		"1x6": {{0, 0, 0}, {0, 1, 0}, {0, 2, 0}, {0, 3, 0}, {0, 4, 0}, {0, 5, 0}},
		"4x3": {{2, 1, 0}, {0, 1, 0}, {1, 0, 0}, {1, 2, 0}, {1, 1, 0}, {3, 1, 0}},
		"3x4": {{2, 1, 0}, {0, 1, 0}, {1, 0, 0}, {1, 2, 0}, {1, 1, 0}, {1, 3, 1}},
	}[layout]
	grid := map[string][2]int{"1x6": {1, 6}, "4x3": {4, 3}, "3x4": {3, 4}}[layout]
	cols, rows := grid[0], grid[1]
	out := image.NewNRGBA(image.Rect(0, 0, cols*faceSize, rows*faceSize))
	for f, c := range cells {
		for y := range faceSize {
			for x := range faceSize {
				sx, sy := x, y
				if c[2] == 1 {
					sx, sy = faceSize-1-x, faceSize-1-y
				}
				out.Set(c[0]*faceSize+x, c[1]*faceSize+y, strip.At(f*faceSize+sx, sy))
			}
		}
	}
	cm, err := render3d.CubemapFromPointCookieImage(out, true)
	if err != nil {
		t.Fatalf("CubemapFromPointCookieImage(%s): %v", layout, err)
	}
	for f := range 6 {
		if got, want := cm.Faces[f].At(1, 2), faces[f].At(1, 2); color.NRGBAModel.Convert(got) != color.NRGBAModel.Convert(want) {
			t.Fatalf("%s layout face %d decodes to %v, want %v", layout, f, got, want)
		}
	}
	return out
}

func TestPointCookieMatchesRender3DEvaluatePointCookie(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	rotations := []struct {
		name string
		rot  math3d.Quat
	}{
		{"zero", math3d.Quat{}},
		{"rotY90", math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))},
		{"tilted", math3d.QuatFromAxisAngle(math3d.Vec3{X: 0.3, Y: 0.8, Z: -0.5}.Norm(), 1.1)},
	}
	pos := math3d.Vec3{X: 0.4, Y: 1.5, Z: -0.7}
	for _, layout := range []string{"6x1", "1x6", "4x3", "3x4"} {
		img := pointCookieLayoutImage(t, 8, layout)
		gpuTex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{SRGB: true, Projector: true})
		if err != nil {
			t.Fatalf("UploadTexture(%s): %v", layout, err)
		}
		t.Cleanup(func() { _ = gpuTex.Close() })
		for _, r := range rotations {
			t.Run(layout+"/"+r.name, func(t *testing.T) {
				built := buildSpotCookies([]StaticLight{{Kind: LightPoint, Position: pos, Color: math3d.Vec3One(), Intensity: 10, Projector: img, Rotation: r.rot}})
				if len(built) != 1 || built[0] == nil || !built[0].point {
					t.Fatalf("buildSpotCookies did not build a point evaluator")
				}
				pl := render3d.PointLight{Position: pos, Rotation: r.rot, Projector: gpuTex}
				for ix := -3; ix <= 3; ix++ {
					for iy := -3; iy <= 3; iy++ {
						for iz := -3; iz <= 3; iz++ {
							p := pos.Add(math3d.Vec3{X: float32(ix) * 0.61, Y: float32(iy) * 0.53, Z: float32(iz) * 0.47})
							got := built[0].eval(p)
							want := render3d.EvaluatePointCookie(pl, p)
							if d := got.Sub(want); !(math.Abs(float64(d.X)) <= 1e-5) || !(math.Abs(float64(d.Y)) <= 1e-5) || !(math.Abs(float64(d.Z)) <= 1e-5) {
								t.Fatalf("worldPos=%v: got %v, want %v", p, got, want)
							}
						}
					}
				}
			})
		}
	}
}
