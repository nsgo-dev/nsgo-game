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
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// smoothUVSphere builds a centered sphere mesh of radius r with exact analytical vertex normals.
func smoothUVSphere(r float32, segU, segV int) render3d.Mesh {
	var positions []math3d.Vec3
	var normals []math3d.Vec3
	var uvs []math3d.Vec2
	for iv := range segV + 1 {
		v := float64(iv) / float64(segV)
		theta := v * math.Pi
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		for iu := range segU + 1 {
			u := float64(iu) / float64(segU)
			phi := u * 2 * math.Pi
			nx := float32(sinT * math.Cos(phi))
			ny := float32(cosT)
			nz := float32(sinT * math.Sin(phi))
			n := math3d.Vec3{X: nx, Y: ny, Z: nz}
			positions = append(positions, n.Scale(r))
			normals = append(normals, n)
			uvs = append(uvs, math3d.Vec2{X: float32(u), Y: float32(v)})
		}
	}
	var indices []uint32
	stride := uint32(segU + 1)
	for iv := range segV {
		for iu := range segU {
			a := uint32(iv)*stride + uint32(iu)
			b := a + 1
			c := a + stride
			d := c + 1
			if iv > 0 {
				indices = append(indices, a, b, c)
			}
			if iv < segV-1 {
				indices = append(indices, b, d, c)
			}
		}
	}
	return render3d.Mesh{Positions: positions, Normals: normals, UVs: uvs, Indices: indices}
}

// concaveMirrorMesh builds a concave spherical cap of radius curvR opening toward +Y (or rotated)
// with inward-pointing smooth normals, centered so its apex lies at (0, 0, 0) and opening faces +Y.
func concaveMirrorMesh(curvR, maxTheta float32, segU, segV int) render3d.Mesh {
	var positions []math3d.Vec3
	var normals []math3d.Vec3
	var uvs []math3d.Vec2
	for iv := range segV + 1 {
		v := float64(iv) / float64(segV)
		theta := v * float64(maxTheta)
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		for iu := range segU + 1 {
			u := float64(iu) / float64(segU)
			phi := u * 2 * math.Pi
			x := float32(sinT * math.Cos(phi))
			z := float32(sinT * math.Sin(phi))
			y := float32(1 - cosT)
			// Inward normal points toward center of curvature (0, curvR, 0).
			n := math3d.Vec3{X: -x, Y: float32(cosT), Z: -z}.Norm()
			positions = append(positions, math3d.Vec3{X: curvR * x, Y: curvR * y, Z: curvR * z})
			normals = append(normals, n)
			uvs = append(uvs, math3d.Vec2{X: float32(u), Y: float32(v)})
		}
	}
	var indices []uint32
	stride := uint32(segU + 1)
	for iv := range segV {
		for iu := range segU {
			a := uint32(iv)*stride + uint32(iu)
			b := a + 1
			c := a + stride
			d := c + 1
			// Winding so cross(e1, e2) aligns with inward normal (+Y at apex).
			if iv > 0 {
				indices = append(indices, a, b, c)
			}
			indices = append(indices, b, d, c)
		}
	}
	return render3d.Mesh{Positions: positions, Normals: normals, UVs: uvs, Indices: indices}
}

func unitBoxMesh(t *testing.T) render3d.Mesh {
	t.Helper()
	m, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// topDownFloorCamera returns an orthographic camera looking straight down at (0, 0, 0) covering [-size/2, size/2]^2.
func topDownFloorCamera(y, size float32) *scene3d.Camera {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: y}, size, 1, 0.1, y+10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	return cam
}

func TestTransmissiveShadowsGlassPane(t *testing.T) {
	box := unitBoxMesh(t)
	floorMesh := cameraQuad(10)
	floorWorld := math3d.RotateX(-math.Pi / 2)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	glassTint := math3d.Vec3{X: 0.25, Y: 0.85, Z: 0.45}
	glassMat := Material{BaseColor: glassTint, Roughness: 0, Transmission: 1, IOR: 1.5}
	paneWorld := math3d.Translate(math3d.Vec3{Y: 1.2}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 0.04, Z: 2}))

	// Look straight down at the center of the floor under the pane.
	cam := topDownFloorCamera(0.8, 0.2)
	renderCenter := func(scene *Scene, transShadows bool) math3d.Vec3 {
		t.Helper()
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width:               4,
			Height:              4,
			Samples:             4,
			DirectOnly:          true,
			Seed:                1,
			Workers:             1,
			TransmissiveShadows: transShadows,
		})
		if err != nil {
			t.Fatal(err)
		}
		var sum math3d.Vec3
		for _, c := range img.Pix {
			sum = sum.Add(c)
		}
		return sum.Scale(1 / float32(len(img.Pix)))
	}

	// Normal incidence Fresnel at IOR 1.5: F = ((1.5-1)/(1.5+1))^2 = 0.04, (1-F)^2 = 0.9216.
	wantFactorNormal := (1 - fresnelDielectric(1, 1.5)) * (1 - fresnelDielectric(1, 1.5))

	for _, tc := range []struct {
		name  string
		light StaticLight
	}{
		{
			name:  "point light",
			light: StaticLight{Kind: LightPoint, Position: math3d.Vec3{Y: 4}, Color: math3d.Vec3One(), Intensity: 40},
		},
		{
			name: "spot light",
			light: StaticLight{
				Kind:           LightSpot,
				Position:       math3d.Vec3{Y: 4},
				Direction:      math3d.Vec3{Y: -1},
				Color:          math3d.Vec3One(),
				Intensity:      40,
				InnerConeAngle: math3d.DegToRad(20),
				OuterConeAngle: math3d.DegToRad(35),
			},
		},
		{
			name:  "directional light",
			light: StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bare := &Scene{
				Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
				Lights: []StaticLight{tc.light},
			}
			withPane := &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
					{Object: "pane", Mesh: box, World: paneWorld, Material: glassMat},
				},
				Lights: []StaticLight{tc.light},
			}

			unshadowed := renderCenter(bare, false)
			if !(unshadowed.Y > 0.1) {
				t.Fatalf("unshadowed floor = %v, want lit", unshadowed)
			}
			opaque := renderCenter(withPane, false)
			if opaque != (math3d.Vec3{}) {
				t.Fatalf("TransmissiveShadows=false gave %v, want opaque black shadow", opaque)
			}
			tinted := renderCenter(withPane, true)
			ratio := math3d.Vec3{
				X: tinted.X / unshadowed.X,
				Y: tinted.Y / unshadowed.Y,
				Z: tinted.Z / unshadowed.Z,
			}
			want := glassTint.Scale(wantFactorNormal)
			t.Logf("ratio = %v, want %v (factor=%.4f)", ratio, want, wantFactorNormal)
			if !(relErr(ratio.X, want.X) <= 0.015) || !(relErr(ratio.Y, want.Y) <= 0.015) || !(relErr(ratio.Z, want.Z) <= 0.015) {
				t.Errorf("tinted shadow ratio = %v, want %v within 1.5%%", ratio, want)
			}
		})
	}

	t.Run("oblique incidence", func(t *testing.T) {
		// 50-degree angle of incidence on horizontal pane: Fresnel reflectance increases.
		angle := float64(math3d.DegToRad(50))
		dir := math3d.Vec3{X: float32(math.Sin(angle)), Y: -float32(math.Cos(angle))}.Norm()
		light := StaticLight{Kind: LightDirectional, Direction: dir, Color: math3d.Vec3One(), Intensity: 4}
		bare := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
			Lights: []StaticLight{light},
		}
		// Wide pane so the oblique shadow covers the origin.
		widePane := math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.Scale(math3d.Vec3{X: 8, Y: 0.04, Z: 8}))
		withPane := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "pane", Mesh: box, World: widePane, Material: glassMat},
			},
			Lights: []StaticLight{light},
		}
		unshadowed := renderCenter(bare, false)
		tinted := renderCenter(withPane, true)
		f := fresnelDielectric(float32(math.Cos(angle)), 1.5)
		want := glassTint.Scale((1 - f) * (1 - f))
		ratio := math3d.Vec3{X: tinted.X / unshadowed.X, Y: tinted.Y / unshadowed.Y, Z: tinted.Z / unshadowed.Z}
		if !(relErr(ratio.X, want.X) <= 0.02) || !(relErr(ratio.Y, want.Y) <= 0.02) || !(relErr(ratio.Z, want.Z) <= 0.02) {
			t.Errorf("oblique shadow ratio = %v, want %v within 2%%", ratio, want)
		}
	})

	t.Run("volume absorption", func(t *testing.T) {
		const thickness = float32(0.5)
		attenCol := math3d.Vec3{X: 0.5, Y: 0.25, Z: 0.8}
		volMat := Material{
			BaseColor:           math3d.Vec3One(),
			Roughness:           0,
			Transmission:        1,
			IOR:                 1.5,
			AttenuationDistance: thickness,
			AttenuationColor:    attenCol,
		}
		slabWorld := math3d.Translate(math3d.Vec3{Y: 1.5}).Mul(math3d.Scale(math3d.Vec3{X: 4, Y: thickness, Z: 4}))
		light := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}
		bare := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
			Lights: []StaticLight{light},
		}
		withSlab := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "slab", Mesh: box, World: slabWorld, Material: volMat},
			},
			Lights: []StaticLight{light},
		}
		unshadowed := renderCenter(bare, false)
		tinted := renderCenter(withSlab, true)
		want := attenCol.Scale(wantFactorNormal)
		ratio := math3d.Vec3{X: tinted.X / unshadowed.X, Y: tinted.Y / unshadowed.Y, Z: tinted.Z / unshadowed.Z}
		if !(relErr(ratio.X, want.X) <= 0.02) || !(relErr(ratio.Y, want.Y) <= 0.02) || !(relErr(ratio.Z, want.Z) <= 0.02) {
			t.Errorf("volume absorption ratio = %v, want %v within 2%%", ratio, want)
		}
	})

	t.Run("transmission texture", func(t *testing.T) {
		// Left half opaque (R=0), right half transmissive (R=255).
		tex := image.NewNRGBA(image.Rect(0, 0, 2, 1))
		tex.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
		tex.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		texMat := Material{
			BaseColor:           math3d.Vec3{X: 0.4, Y: 0.9, Z: 0.9},
			Roughness:           0,
			Transmission:        1,
			IOR:                 1.5,
			TransmissionTexture: tex,
			Samplers: TextureSamplers{
				Transmission: &render3d.SamplerOptions{MagFilter: 0}, // nearest
			},
		}
		quadWorld := math3d.Translate(math3d.Vec3{Y: 1.2}).Mul(math3d.RotateX(-math.Pi / 2))
		light := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "pane", Mesh: cameraQuad(2), World: quadWorld, Material: texMat},
			},
			Lights: []StaticLight{light},
		}
		wideCam := topDownFloorCamera(0.8, 3)
		img, err := renderSceneCamera(scene, wideCam, CameraRenderOptions{
			Width:               32,
			Height:              8,
			Samples:             2,
			DirectOnly:          true,
			Seed:                1,
			TransmissiveShadows: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		left := img.At(6, 4)
		right := img.At(25, 4)
		if left != (math3d.Vec3{}) {
			t.Errorf("opaque half cast %v, want black shadow", left)
		}
		if !(right.Y > 0.5 && right.Y > right.X*1.5) {
			t.Errorf("transmissive half cast %v, want cyan-tinted lit shadow", right)
		}
	})

	t.Run("coincident coplanar glass cap", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}},
		}
		for i := range 40 {
			scene.Meshes = append(scene.Meshes, StaticMesh{
				Object:   "pane",
				Mesh:     cameraQuad(2),
				World:    math3d.Translate(math3d.Vec3{Y: 1.0 + float32(i)*1e-5}).Mul(math3d.RotateX(-math.Pi / 2)),
				Material: glassMat,
			})
		}
		got := renderCenter(scene, true)
		if !isFiniteVec3(got) {
			t.Fatalf("coplanar glass stack produced non-finite radiance %v", got)
		}
	})
}

func TestCausticsGlassSphereFocalDistanceAndFlux(t *testing.T) {
	const (
		R   = float32(0.5)
		ior = float32(1.5)
		so  = float32(6.0) // point light distance above sphere center
	)
	// Ball lens effective focal length f = n*R / (2*(n-1)) = 1.5 * R = 0.75.
	// Finite-distance paraxial focal distance s_i = s_o * f / (s_o - f) = 6 * 0.75 / 5.25 = 0.8571.
	efl := ior * R / (2 * (ior - 1))
	paraxialSi := so * efl / (so - efl)

	sphere := smoothUVSphere(R, 48, 32)
	floorMesh := cameraQuad(12)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	glassMat := Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: ior}

	t.Run("focal distance peak", func(t *testing.T) {
		// Scan floor plane distance d below sphere center from 0.56 to 1.44 and find peak central caustic irradiance.
		var bestD float32
		var bestLuma float32
		var farLuma float32
		for _, d := range []float32{0.56, 0.64, 0.72, 0.78, 0.85, 0.95, 1.10, 1.30, 1.50} {
			scene := &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: floorMesh, World: math3d.Translate(math3d.Vec3{Y: -d}).Mul(math3d.RotateX(-math.Pi / 2)), Material: floorMat},
					{Object: "glass", Mesh: sphere, World: math3d.Mat4Identity(), Material: glassMat},
				},
				Lights: []StaticLight{
					{Kind: LightPoint, Position: math3d.Vec3{Y: so}, Color: math3d.Vec3One(), Intensity: 100},
				},
			}
			// Tiny orthographic patch right on the optical axis at the floor.
			cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: -d + 0.05}, 0.06, 1, 0.001, 2)
			cam.LookAt(math3d.Vec3{Y: -d}, math3d.Vec3{Z: -1})
			img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
				Width:      4,
				Height:     4,
				Samples:    2,
				DirectOnly: true,
				Seed:       7,
				Workers:    2,
				Caustics:   &CausticsOptions{Photons: 120_000, GatherRadius: 0.035, MaxBounces: 8},
			})
			if err != nil {
				t.Fatal(err)
			}
			var luma float32
			for _, c := range img.Pix {
				luma += luminance(c)
			}
			luma /= float32(len(img.Pix))
			t.Logf("floor dist d=%.2f (efl=%.2f, s_i=%.3f): center caustic luma=%.4f", d, efl, paraxialSi, luma)
			if math.IsNaN(float64(luma)) || luma > bestLuma {
				bestLuma = luma
				bestD = d
			}
			if d == 1.50 {
				farLuma = luma
			}
		}
		// Unshadowed floor radiance at d = paraxialSi from point light at height so + d:
		// E = I / (so + d)^2, L ~ E / pi.
		unshadowedLuma := float32(100.0) / ((so + paraxialSi) * (so + paraxialSi)) * invPi
		t.Logf("peak at d=%.2f (luma=%.4f vs unshadowed=%.4f, far=%.4f)", bestD, bestLuma, unshadowedLuma, farLuma)
		if !(bestLuma > 3*unshadowedLuma) {
			t.Errorf("caustic peak luma %.4f is not strongly focused above unshadowed floor %.4f", bestLuma, unshadowedLuma)
		}
		if !(bestLuma > 2*farLuma) {
			t.Errorf("caustic peak luma %.4f does not clearly exceed out-of-focus floor %.4f", bestLuma, farLuma)
		}
		// Due to spherical aberration of a full-aperture n=1.5 ball lens, the circle of least confusion
		// sits just inside paraxial s_i (between ~0.72*s_i and 1.15*s_i, bracketing efl=0.75 and s_i=0.857).
		if !(bestD >= 0.70*paraxialSi) || !(bestD <= 1.15*paraxialSi) {
			t.Errorf("caustic peak distance %.3f outside tolerance [%.3f, %.3f] around ball lens focus %.3f (EFL=%.3f)",
				bestD, 0.70*paraxialSi, 1.15*paraxialSi, paraxialSi, efl)
		}
	})

	t.Run("total floor received flux conservation", func(t *testing.T) {
		const (
			sphereY   = float32(1.25)
			lightY    = float32(4.25) // d_L = 3.0 above sphere center
			dL        = lightY - sphereY
			intensity = float32(100)
			viewSize  = float32(8.0) // [-4, 4]^2 catches essentially all refracted light
			res       = 80
		)
		cam := topDownFloorCamera(0.5, viewSize)
		// Camera sits below sphere at y=0.3 looking straight down at the floor y=0 so the sphere never occludes camera rays to the floor.
		integrateFloor := func(scene *Scene, opts CameraRenderOptions) float64 {
			t.Helper()
			img, err := renderSceneCamera(scene, cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			pixelArea := float64(viewSize/float32(res)) * float64(viewSize/float32(res))
			var total float64
			for _, c := range img.Pix {
				total += float64(luminance(c)) * pixelArea
			}
			return total
		}

		light := StaticLight{Kind: LightPoint, Position: math3d.Vec3{Y: lightY}, Color: math3d.Vec3One(), Intensity: intensity}
		baseOpts := CameraRenderOptions{Width: res, Height: res, Samples: 8, DirectOnly: true, Seed: 11, Workers: 2}

		bareScene := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: math3d.RotateX(-math.Pi / 2), Material: floorMat}},
			Lights: []StaticLight{light},
		}
		opaqueScene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: math3d.RotateX(-math.Pi / 2), Material: floorMat},
				{Object: "opaque", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: sphereY}), Material: Material{BaseColor: math3d.Vec3Zero(), Roughness: 1}},
			},
			Lights: []StaticLight{light},
		}
		glassScene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: math3d.RotateX(-math.Pi / 2), Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: sphereY}), Material: glassMat},
			},
			Lights: []StaticLight{light},
		}

		bareFlux := integrateFloor(bareScene, baseOpts)
		opaqueFlux := integrateFloor(opaqueScene, baseOpts)
		shadowedDelta := bareFlux - opaqueFlux

		// Analytical reference: integrate the exact fraction of intercepted sphere flux that reaches the
		// floor inside [-viewSize/2, viewSize/2]^2 from a lossless n=1.5 dielectric sphere:
		//   1. Transmitted through the sphere (entry + exit): (1 - F)^2 (plus tiny multi-bounce term).
		//   2. Externally reflected off the steep sides of the sphere when the reflected ray travels
		//      downward (polar angle 2*theta_i - a > pi/2) and hits inside the floor viewport.
		const steps = 2000
		alphaMax := math.Asin(float64(R / dL))
		var totalOmega, downwardOmega float64
		for i := range steps {
			a := (float64(i) + 0.5) / steps * alphaMax
			da := alphaMax / steps
			dOmega := 2 * math.Pi * math.Sin(a) * da
			sinThetaI := float64(dL/R) * math.Sin(a)
			if sinThetaI >= 1 {
				continue
			}
			thetaI := math.Asin(sinThetaI)
			thetaT := math.Asin(sinThetaI / float64(ior))
			cosThetaI := float32(math.Cos(thetaI))
			f := float64(fresnelDielectric(cosThetaI, ior))
			var downFrac float64
			// Direct transmission through entry + exit interfaces: check whether the refracted ray lands inside the floor viewport.
			phiIn := thetaI - a
			phiOut := phiIn + math.Pi - 2*thetaT
			phiExit := 2*(thetaI-thetaT) - a
			if dy := math.Cos(phiExit); dy > 1e-6 {
				xOut := float64(R) * math.Sin(phiOut)
				yOut := float64(sphereY) + float64(R)*math.Cos(phiOut)
				rFloor := math.Abs(xOut - yOut*(math.Sin(phiExit)/dy))
				if rFloor < float64(viewSize)*0.5 {
					downFrac += (1 - f) * (1 - f)
				}
			}
			// External Fresnel reflection leaves at polar angle phiRef = 2*thetaI - a from +Y.
			if phiRef := 2*thetaI - a; phiRef > math.Pi/2 {
				hitR := float64(R) * math.Sin(phiIn)
				hitY := float64(sphereY) + float64(R)*math.Cos(phiIn)
				dy := -math.Cos(phiRef) // > 0 downward
				dr := math.Sin(phiRef)
				if dy > 1e-6 && hitR+hitY*(dr/dy) < float64(viewSize)*0.5 {
					downFrac += f
				}
			}
			totalOmega += dOmega
			downwardOmega += dOmega * downFrac
		}
		avgDownward := downwardOmega / totalOmega
		// Expected floor radiance-area integral: unshadowed floor + avgDownward * intercepted shadow flux.
		refFlux := opaqueFlux + avgDownward*shadowedDelta

		causticOpts := baseOpts
		causticOpts.Caustics = &CausticsOptions{Photons: 120_000, GatherRadius: 0.08, MaxBounces: 8}
		glassCausticFlux := integrateFloor(glassScene, causticOpts)

		bothOpts := causticOpts
		bothOpts.TransmissiveShadows = true
		bothFlux := integrateFloor(glassScene, bothOpts)

		t.Logf("floor flux: bare=%.4f opaque=%.4f ref=%.4f (avgDown=%.4f) caustic=%.4f both=%.4f (gotDelta=%.4f wantDelta=%.4f)",
			bareFlux, opaqueFlux, refFlux, avgDownward, glassCausticFlux, bothFlux, glassCausticFlux-opaqueFlux, avgDownward*shadowedDelta)

		if errFrac := math.Abs(glassCausticFlux-refFlux) / refFlux; !(errFrac <= 0.02) {
			t.Errorf("caustic floor flux %.4f differs from physical reference %.4f by %.2f%% (want <= 2%%)",
				glassCausticFlux, refFlux, errFrac*100)
		}
		gotDelta := glassCausticFlux - opaqueFlux
		wantDelta := avgDownward * shadowedDelta
		if errFrac := math.Abs(gotDelta-wantDelta) / wantDelta; !(errFrac <= 0.05) {
			t.Errorf("caustic floor delta %.4f differs from analytical %.4f by %.2f%% (want <= 5%%)",
				gotDelta, wantDelta, errFrac*100)
		}
		// Combining TransmissiveShadows + Caustics must NOT double-count punctual light energy!
		if errFrac := math.Abs(bothFlux-glassCausticFlux) / glassCausticFlux; !(errFrac <= 0.01) {
			t.Errorf("TransmissiveShadows+Caustics flux %.4f differs from Caustics-only %.4f (double-counting?)",
				bothFlux, glassCausticFlux)
		}
	})
}

func TestCausticsSpotDirectionalAndReflective(t *testing.T) {
	sphere := smoothUVSphere(0.5, 36, 24)
	floorMesh := cameraQuad(10)
	floorWorld := math3d.RotateX(-math.Pi / 2)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	glassMat := Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: 1.5}

	centerLuma := func(t *testing.T, scene *Scene, camY float32, opts CameraRenderOptions) math3d.Vec3 {
		t.Helper()
		cam := topDownFloorCamera(camY, 0.25)
		img, err := renderSceneCamera(scene, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		var sum math3d.Vec3
		for _, c := range img.Pix {
			sum = sum.Add(c)
		}
		return sum.Scale(1 / float32(len(img.Pix)))
	}

	t.Run("spot light respects cone falloff", func(t *testing.T) {
		opts := CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 3, Workers: 2,
			Caustics: &CausticsOptions{Photons: 60_000, GatherRadius: 0.05},
		}
		mkScene := func(dir math3d.Vec3) *Scene {
			return &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
					{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.8}), Material: glassMat},
				},
				Lights: []StaticLight{{
					Kind:           LightSpot,
					Position:       math3d.Vec3{Y: 4},
					Direction:      dir.Norm(),
					Color:          math3d.Vec3One(),
					Intensity:      80,
					InnerConeAngle: math3d.DegToRad(15),
					OuterConeAngle: math3d.DegToRad(25),
				}},
			}
		}
		inside := centerLuma(t, mkScene(math3d.Vec3{Y: -1}), 0.2, opts)
		// Aim spotlight 60 degrees away from the sphere (far outside the 25-degree outer cone).
		outside := centerLuma(t, mkScene(math3d.Vec3{X: 0.866, Y: -0.5}), 0.2, opts)
		// Aim spotlight 20 degrees away so the sphere lies in the cone penumbra.
		penumbra := centerLuma(t, mkScene(math3d.Vec3{X: float32(math.Sin(float64(math3d.DegToRad(20)))), Y: -float32(math.Cos(float64(math3d.DegToRad(20))))}), 0.2, opts)
		t.Logf("spot caustic: inside=%v penumbra=%v outside=%v", inside, penumbra, outside)
		if !(luminance(inside) > 2.0) {
			t.Errorf("spot caustic inside cone = %v, want bright caustic", inside)
		}
		if outside != (math3d.Vec3{}) {
			t.Errorf("spot caustic outside outer cone = %v, want zero", outside)
		}
		if !(luminance(penumbra) > 0.05 && luminance(penumbra) < luminance(inside)*0.85) {
			t.Errorf("spot caustic in penumbra = %v, want dimmer than inside %v", penumbra, inside)
		}
	})

	t.Run("directional light and upstream occluder", func(t *testing.T) {
		opts := CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 5, Workers: 2,
			Caustics: &CausticsOptions{Photons: 60_000, GatherRadius: 0.05},
		}
		// Sphere center at y=0.75 (exact EFL=1.5*0.5 above floor y=0).
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: glassMat},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 3,
			}},
		}
		lit := centerLuma(t, scene, 0.2, opts)
		unshadowedRef := float32(3.0) * invPi
		if !(luminance(lit) > 3*unshadowedRef) {
			t.Errorf("directional caustic at EFL = %v, want focused > 3x unshadowed %.3f", lit, unshadowedRef)
		}

		// Soft sun (Angle > 0) also produces a focused caustic.
		softScene := *scene
		softScene.Lights = []StaticLight{{
			Kind:      LightDirectional,
			Direction: math3d.Vec3{Y: -1},
			Color:     math3d.Vec3One(),
			Intensity: 3,
			Angle:     math3d.DegToRad(2),
		}}
		softLit := centerLuma(t, &softScene, 0.2, opts)
		if !(luminance(softLit) > 2*unshadowedRef) {
			t.Errorf("soft directional caustic = %v, want focused > 2x unshadowed %.3f", softLit, unshadowedRef)
		}

		// Place an opaque roof above the glass sphere: upstream occluder must block the directional caustic!
		blockedScene := &Scene{
			Meshes: append(slices.Clone(scene.Meshes), StaticMesh{
				Object:   "roof",
				Mesh:     cameraQuad(3),
				World:    math3d.Translate(math3d.Vec3{Y: 3}).Mul(math3d.RotateX(-math.Pi / 2)),
				Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: true},
			}),
			Lights: scene.Lights,
		}
		blocked := centerLuma(t, blockedScene, 0.2, opts)
		if blocked != (math3d.Vec3{}) {
			t.Errorf("blocked directional caustic = %v, want zero", blocked)
		}
	})

	t.Run("reflective caustic from concave gold mirror", func(t *testing.T) {
		// Concave spherical mirror of radius R_c = 2.0 (focal length f = R_c / 2 = 1.0) positioned at y = 2.0
		// facing downward (-Y), reflecting a point light at y = 0.0 (Wait: place mirror at y=0 facing +Y,
		// or place mirror at y=2 facing -Y? Simpler: concave mirror at y=0 facing +Y, directional light from
		// above at +Y, and a small white diffuse screen facing -Y at the focal plane y = 1.0!).
		// Better yet: concave mirror tilted on the side at (-1.5, 1.0, 0) facing (+1, -0.5, 0),
		// reflecting a directional light onto a floor patch shaded from direct light by an opaque baffle!
		mirror := concaveMirrorMesh(2.0, math3d.DegToRad(35), 48, 24)
		goldMat := Material{BaseColor: math3d.Vec3{X: 1, Y: 0.78, Z: 0.32}, Metallic: 1, Roughness: 0}
		// Place concave mirror centered at y = 0 facing +Y; directional light shines straight down (-Y)
		// onto the mirror, focusing reflected rays upward onto a small downward-facing diffuse target at y = 1.0
		// (focal distance R_c/2 = 1.0)! The target's underside faces -Y so it receives ZERO direct light from the
		// downward directional light — 100% of its illumination MUST come from the reflective caustic!
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "mirror", Mesh: mirror, World: math3d.Mat4Identity(), Material: goldMat},
				{Object: "target", Mesh: cameraQuad(0.35), World: math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.RotateX(math.Pi / 2)), Material: floorMat},
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 4,
			}},
		}
		// Camera below the target looking straight UP at the target's underside (y = 1.0).
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 0.5}, 0.25, 1, 0.05, 2)
		cam.LookAt(math3d.Vec3{Y: 1.0}, math3d.Vec3{Z: -1})
		noCaustic, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 2,
		})
		if err != nil {
			t.Fatal(err)
		}
		withCaustic, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 2, Workers: 2,
			Caustics: &CausticsOptions{Photons: 60_000, GatherRadius: 0.06, MaxBounces: 4},
		})
		if err != nil {
			t.Fatal(err)
		}
		var avgNo, avgYes math3d.Vec3
		for i := range noCaustic.Pix {
			avgNo = avgNo.Add(noCaustic.Pix[i])
			avgYes = avgYes.Add(withCaustic.Pix[i])
		}
		avgNo = avgNo.Scale(1 / float32(len(noCaustic.Pix)))
		avgYes = avgYes.Scale(1 / float32(len(withCaustic.Pix)))
		t.Logf("reflective gold caustic: off=%v on=%v", avgNo, avgYes)
		if avgNo != (math3d.Vec3{}) {
			t.Fatalf("underside target without caustics = %v, want dark", avgNo)
		}
		if !(avgYes.X > 1.0 && avgYes.X > avgYes.Z*2.0) {
			t.Errorf("reflective gold caustic = %v, want bright golden caustic (R > 1.0 and R > 2*B)", avgYes)
		}
	})
}

func TestTransmissiveShadowsAndCausticsDeterminism(t *testing.T) {
	box := unitBoxMesh(t)
	sphere := smoothUVSphere(0.45, 24, 16)
	floorMesh := cameraQuad(6)
	scene := &Scene{
		Meshes: []StaticMesh{
			{Object: "floor", Mesh: floorMesh, World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85}, Roughness: 1}},
			{Object: "glass_ball", Mesh: sphere, World: math3d.Translate(math3d.Vec3{X: -0.6, Y: 0.7}), Material: Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.98, Z: 1}, Roughness: 0, Transmission: 1, IOR: 1.5}},
			{Object: "glass_pane", Mesh: box, World: math3d.Translate(math3d.Vec3{X: 0.8, Y: 0.9}).Mul(math3d.Scale(math3d.Vec3{X: 0.9, Y: 0.05, Z: 0.9})), Material: Material{BaseColor: math3d.Vec3{X: 0.3, Y: 0.8, Z: 0.4}, Roughness: 0.6, Transmission: 1, IOR: 1.5}},
			{Object: "mirror", Mesh: box, World: math3d.Translate(math3d.Vec3{Z: -1.2, Y: 0.6}).Mul(math3d.Scale(math3d.Vec3{X: 1.5, Y: 1.0, Z: 0.05})), Material: Material{BaseColor: math3d.Vec3{X: 0.95, Y: 0.8, Z: 0.5}, Metallic: 1, Roughness: 0}},
		},
		Lights: []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -0.5, Y: 3.5, Z: 0.4}, Color: math3d.Vec3One(), Intensity: 35},
			{Kind: LightSpot, Position: math3d.Vec3{X: 0.8, Y: 3.5, Z: 0.5}, Direction: math3d.Vec3{Y: -1, Z: -0.1}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.9, Z: 0.8}, Intensity: 25, InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(40)},
			{Kind: LightDirectional, Direction: math3d.Vec3{X: 0.1, Y: -1, Z: -0.2}.Norm(), Color: math3d.Vec3{X: 0.8, Y: 0.9, Z: 1}, Intensity: 1.5},
		},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 3.8}, math3d.DegToRad(45), 4.0/3.0, 0.1, 30)
	cam.LookAt(math3d.Vec3{Y: 0.3}, math3d.Vec3Up())

	for _, tc := range []struct {
		name string
		opts CameraRenderOptions
	}{
		{
			name: "transmissive shadows",
			opts: CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Bounces: 2, Seed: 42, TransmissiveShadows: true},
		},
		{
			name: "caustics",
			opts: CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Bounces: 2, Seed: 42, Caustics: &CausticsOptions{Photons: 16_000}},
		},
		{
			name: "transmissive shadows and caustics",
			opts: CameraRenderOptions{Width: 32, Height: 24, Samples: 4, Bounces: 2, Seed: 42, TransmissiveShadows: true, Caustics: &CausticsOptions{Photons: 16_000}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o1 := tc.opts
			o1.Workers = 1
			img1, err := renderSceneCamera(scene, cam, o1)
			if err != nil {
				t.Fatal(err)
			}
			img1Again, err := renderSceneCamera(scene, cam, o1)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(img1.Pix, img1Again.Pix) {
				t.Fatal("repeated runs with identical Seed and Workers=1 differ")
			}

			o4 := tc.opts
			o4.Workers = 4
			img4, err := renderSceneCamera(scene, cam, o4)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(img1.Pix, img4.Pix) {
				t.Fatal("Workers=1 and Workers=4 output is not byte-identical")
			}

			oSeed := tc.opts
			oSeed.Workers = 2
			oSeed.Seed = 99
			imgSeed, err := renderSceneCamera(scene, cam, oSeed)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Equal(img1.Pix, imgSeed.Pix) {
				t.Fatal("different Seed produced identical output")
			}
		})
	}
}

func TestCausticsEdgeCasesAndValidation(t *testing.T) {
	t.Run("validation rejects invalid caustic options", func(t *testing.T) {
		bad := map[string]*CausticsOptions{
			"negative photons":     {Photons: -1},
			"too many photons":     {Photons: MaxCausticPhotons + 1},
			"negative radius":      {GatherRadius: -0.01},
			"nan radius":           {GatherRadius: float32(math.NaN())},
			"inf radius":           {GatherRadius: float32(math.Inf(1))},
			"negative max bounces": {MaxBounces: -1},
			"too many max bounces": {MaxBounces: MaxCausticBounces + 1},
		}
		for name, co := range bad {
			opts := CameraRenderOptions{Width: 4, Height: 4, Caustics: co}
			if _, err := opts.normalized(); err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") {
				t.Errorf("%s: err = %v, want lightbake error", name, err)
			}
		}
		valid, err := (CausticsOptions{}).normalized()
		if err != nil || valid.Photons != DefaultCausticPhotons || valid.MaxBounces != DefaultCausticBounces {
			t.Fatalf("default normalized = %+v (err %v)", valid, err)
		}
	})

	t.Run("zero glass scene has zero behavior change", func(t *testing.T) {
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(5), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.9}},
				{Object: "box", Mesh: unitBoxMesh(t), World: math3d.Translate(math3d.Vec3{Y: 0.5}), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.2, Z: 0.2}, Roughness: 0.8}},
			},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 3, Z: 1}, Color: math3d.Vec3One(), Intensity: 20}},
		}
		cam := topDownFloorCamera(5, 4)
		baseOpts := CameraRenderOptions{Width: 16, Height: 16, Samples: 4, Bounces: 2, Seed: 7, Workers: 2}
		ref, err := renderSceneCamera(scene, cam, baseOpts)
		if err != nil {
			t.Fatal(err)
		}
		withBoth := baseOpts
		withBoth.TransmissiveShadows = true
		withBoth.Caustics = &CausticsOptions{Photons: 10_000}
		got, err := renderSceneCamera(scene, cam, withBoth)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ref.Pix, got.Pix) {
			t.Fatal("zero-glass scene changed when TransmissiveShadows and Caustics were enabled")
		}
	})

	t.Run("high IOR TIR and non-finite material or light fields", func(t *testing.T) {
		nan32 := float32(math.NaN())
		inf32 := float32(math.Inf(1))
		sphere := smoothUVSphere(0.5, 24, 16)
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(6), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				// Diamond-like high IOR produces heavy total internal reflection; MaxBounces caps it cleanly.
				{Object: "diamond", Mesh: sphere, World: math3d.Translate(math3d.Vec3{X: -0.7, Y: 0.6}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: 2.42}},
				// Degenerate IOR / attenuation values must sanitize cleanly.
				{Object: "bad_ior", Mesh: sphere, World: math3d.Translate(math3d.Vec3{X: 0.7, Y: 0.6}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: nan32, AttenuationDistance: nan32, AttenuationColor: math3d.Vec3{X: nan32, Y: -1, Z: inf32}}},
				{Object: "zero_ior", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Z: 0.8, Y: 0.6}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: -2}},
			},
			Lights: []StaticLight{
				{Kind: LightPoint, Position: math3d.Vec3{Y: 3.5}, Color: math3d.Vec3One(), Intensity: 40},
				{Kind: LightPoint, Position: math3d.Vec3{X: nan32, Y: 3}, Color: math3d.Vec3One(), Intensity: 10},
				{Kind: LightPoint, Position: math3d.Vec3{Y: 3}, Color: math3d.Vec3{X: nan32, Y: inf32, Z: 1}, Intensity: nan32},
				{Kind: LightSpot, Position: math3d.Vec3{Y: 3}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 10, OuterConeAngle: 0},
				{Kind: LightDirectional, Direction: math3d.Vec3{}, Color: math3d.Vec3One(), Intensity: inf32},
			},
		}
		cam := topDownFloorCamera(4, 4)
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width:               16,
			Height:              16,
			Samples:             2,
			Bounces:             2,
			Seed:                13,
			Workers:             4,
			TransmissiveShadows: true,
			Caustics:            &CausticsOptions{Photons: 8000, MaxBounces: 4},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range img.Pix {
			if !isFiniteVec3(c) || !(c.X >= 0) || !(c.Y >= 0) || !(c.Z >= 0) {
				t.Fatalf("pixel %d = %v, want finite non-negative radiance", i, c)
			}
		}
	})
}

func TestCausticsRoughGlassEnergyConservation(t *testing.T) {
	const (
		R         = float32(0.5)
		sphereY   = float32(1.25)
		lightY    = float32(4.25)
		dL        = lightY - sphereY
		intensity = float32(100)
		photons   = 40_000
	)
	sphere := smoothUVSphere(R, 36, 24)
	floorMesh := cameraQuad(12)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	light := StaticLight{Kind: LightPoint, Position: math3d.Vec3{Y: lightY}, Color: math3d.Vec3One(), Intensity: intensity}

	// Exact incident power intercepted by the sphere from the point light.
	alphaMax := math.Asin(float64(R / dL))
	incidentPower := float64(intensity) * 2 * math.Pi * (1 - math.Cos(alphaMax))

	for _, rough := range []float32{0.2, 0.3, 0.4} {
		t.Run("roughness", func(t *testing.T) {
			glassMat := Material{BaseColor: math3d.Vec3One(), Roughness: rough, Transmission: 1, IOR: 1.5}
			scene := &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: floorMesh, World: math3d.RotateX(-math.Pi / 2), Material: floorMat},
					{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: sphereY}), Material: glassMat},
				},
				Lights: []StaticLight{light},
			}
			tris := make([]bvhTriangle, 0)
			mats := make([]Material, len(scene.Meshes))
			for i := range scene.Meshes {
				m := &scene.Meshes[i]
				mats[i] = m.Material
				forEachWorldTriangle(m.Mesh, m.World, false, func(_ int, _ [3]uint32, tri bvhTriangle) {
					tri.matIdx = i
					tri.doubleSided = m.Material.DoubleSided || (m.Material.Transmission > 0 && !m.Material.Unlit)
					tri.origIdx = len(tris)
					tris = append(tris, tri)
				})
			}
			rt := &rayTracer{bvh: buildBVH(tris), tris: tris, materials: mats, lights: scene.Lights}
			cm := rt.buildCausticMap(&CausticsOptions{Photons: photons, MaxBounces: 8}, 17, 2)
			if cm == nil || len(cm.photons) == 0 {
				t.Fatalf("rough=%.1f produced no caustic photons", rough)
			}
			// Initial single-photon flux bound: I * solidAngle / N.
			rBound := float64(R)*1.005 + 1e-4
			sinT := rBound / float64(dL)
			initFlux := float64(intensity) * 2 * math.Pi * (sinT * sinT / (1 + math.Sqrt(1-sinT*sinT))) / float64(photons)
			var totalFlux, maxFlux float64
			for _, p := range cm.photons {
				f := float64(luminance(p.flux))
				if !isFiniteVec3(p.flux) || !(f >= 0) {
					t.Fatalf("rough=%.1f deposited invalid flux %v", rough, p.flux)
				}
				totalFlux += f
				maxFlux = max(maxFlux, f)
			}
			ratio := totalFlux / incidentPower
			t.Logf("rough=%.1f: deposited=%d totalFlux=%.4f incident=%.4f ratio=%.4f maxPhoton/init=%.3f",
				rough, len(cm.photons), totalFlux, incidentPower, ratio, maxFlux/initFlux)
			if !(ratio <= 1.03) {
				t.Errorf("rough=%.1f created energy: deposited/incident = %.4f (want <= 1.03)", rough, ratio)
			}
			if !(ratio >= 0.45) {
				t.Errorf("rough=%.1f lost excessive energy: deposited/incident = %.4f (want >= 0.45)", rough, ratio)
			}
			if !(maxFlux <= initFlux*1.05) {
				t.Errorf("rough=%.1f firefly detected: max photon flux %.6f > 1.05 * initial %.6f", rough, maxFlux, initFlux)
			}
		})
	}
}

func TestCausticsExtremeRadiusAndIOR(t *testing.T) {
	t.Run("validation rejects extreme GatherRadius", func(t *testing.T) {
		for _, r := range []float32{1e-25, 1e-10, 1e-7, 1e16, 1e20} {
			opts := CameraRenderOptions{Width: 4, Height: 4, Caustics: &CausticsOptions{GatherRadius: r}}
			if _, err := opts.normalized(); err == nil || !strings.HasPrefix(err.Error(), "lightbake: ") {
				t.Errorf("GatherRadius=%g: err = %v, want lightbake validation error", r, err)
			}
		}
		for _, r := range []float32{0, 1e-6, 0.05, 1e15} {
			opts := CameraRenderOptions{Width: 4, Height: 4, Caustics: &CausticsOptions{GatherRadius: r}}
			if _, err := opts.normalized(); err != nil {
				t.Errorf("GatherRadius=%g: unexpected error %v", r, err)
			}
		}
	})

	t.Run("extreme IOR stays finite in fresnelDielectric, refractDir and RenderCamera", func(t *testing.T) {
		for _, eta := range []float32{1e-38, 1e-20, 1e-6, 1, 1.5, 1e6, 1e20, 1e38, float32(math.NaN()), float32(math.Inf(1)), -1} {
			for _, cosI := range []float32{0, 0.5, 1, float32(math.NaN())} {
				f := fresnelDielectric(cosI, eta)
				if !isFinite32(f) || !(f >= 0) || !(f <= 1) {
					t.Errorf("fresnelDielectric(%g, %g) = %v, want finite in [0, 1]", cosI, eta, f)
				}
			}
			v := math3d.Vec3{X: 0.5, Y: 0.8660254}.Norm()
			h := math3d.Vec3{Y: 1}
			if d, ok := refractDir(v, h, eta); ok && !isFiniteVec3(d) {
				t.Errorf("refractDir(eta=%g) returned non-finite %v", eta, d)
			}
		}
		sphere := smoothUVSphere(0.5, 20, 14)
		for _, ior := range []float32{1e-20, 1e20, 1e38} {
			scene := &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: cameraQuad(6), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
					{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.7}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: ior}},
				},
				Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 3}, Color: math3d.Vec3One(), Intensity: 30}},
			}
			img, err := renderSceneCamera(scene, topDownFloorCamera(3, 3), CameraRenderOptions{
				Width:               8,
				Height:              8,
				Samples:             2,
				Bounces:             2,
				Seed:                3,
				TransmissiveShadows: true,
				Caustics:            &CausticsOptions{Photons: 4000, MaxBounces: 4},
			})
			if err != nil {
				t.Fatalf("ior=%g: %v", ior, err)
			}
			for i, c := range img.Pix {
				if !isFiniteVec3(c) || !(c.X >= 0) || !(c.Y >= 0) || !(c.Z >= 0) {
					t.Fatalf("ior=%g pixel %d = %v, want finite non-negative", ior, i, c)
				}
			}
		}
	})
}

func TestCausticsRegressionScenarios(t *testing.T) {
	sphere := smoothUVSphere(0.5, 32, 20)
	floorMesh := cameraQuad(10)
	floorWorld := math3d.RotateX(-math.Pi / 2)
	floorMat := Material{BaseColor: math3d.Vec3One(), Roughness: 1}
	glassMat := Material{BaseColor: math3d.Vec3One(), Roughness: 0, Transmission: 1, IOR: 1.5}

	t.Run("distant small target no float32 cancellation", func(t *testing.T) {
		// dist/radius = 5000 / 0.5 = 10000: float32(cos(asin(1e-4))) cancels to 1.0, must stay accurate in float64.
		const dist = float32(5000)
		// Scale intensity by dist^2 so irradiance at the sphere is ~4 W/m^2.
		intensity := 4 * dist * dist
		for _, kind := range []LightKind{LightPoint, LightSpot} {
			light := StaticLight{
				Kind:           kind,
				Position:       math3d.Vec3{Y: 0.75 + dist},
				Direction:      math3d.Vec3{Y: -1},
				Color:          math3d.Vec3One(),
				Intensity:      intensity,
				InnerConeAngle: math3d.DegToRad(5),
				OuterConeAngle: math3d.DegToRad(10),
			}
			scene := &Scene{
				Meshes: []StaticMesh{
					{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
					{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: glassMat},
				},
				Lights: []StaticLight{light},
			}
			img, err := renderSceneCamera(scene, topDownFloorCamera(0.2, 0.2), CameraRenderOptions{
				Width: 4, Height: 4, Samples: 2, DirectOnly: true, Seed: 7,
				Caustics: &CausticsOptions{Photons: 30_000, GatherRadius: 0.05},
			})
			if err != nil {
				t.Fatal(err)
			}
			var luma float32
			for _, c := range img.Pix {
				luma += luminance(c)
			}
			luma /= float32(len(img.Pix))
			if !(luma > 3.0) {
				t.Errorf("kind=%d distant target caustic luma=%.4f, want > 3.0 (float32 cancellation?)", kind, luma)
			}
		}
	})

	t.Run("clearcoat on rough base casts reflective caustic", func(t *testing.T) {
		mirror := concaveMirrorMesh(2.0, math3d.DegToRad(35), 40, 20)
		// Base is rough dielectric (Roughness=0.9, Metallic=0) with smooth Clearcoat=1, ClearcoatRoughness=0.
		coatMat := Material{BaseColor: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Metallic: 0, Roughness: 0.9, Clearcoat: 1, ClearcoatRoughness: 0}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "mirror", Mesh: mirror, World: math3d.Mat4Identity(), Material: coatMat},
				{Object: "target", Mesh: cameraQuad(0.35), World: math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.RotateX(math.Pi / 2)), Material: floorMat},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 20}},
		}
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 0.5}, 0.25, 1, 0.05, 2)
		cam.LookAt(math3d.Vec3{Y: 1.0}, math3d.Vec3{Z: -1})
		img, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 2,
			Caustics: &CausticsOptions{Photons: 40_000, GatherRadius: 0.06, MaxBounces: 4},
		})
		if err != nil {
			t.Fatal(err)
		}
		var luma float32
		for _, c := range img.Pix {
			luma += luminance(c)
		}
		luma /= float32(len(img.Pix))
		if !(luma > 0.5) {
			t.Errorf("clearcoat-on-rough-base reflective caustic luma=%.4f, want > 0.5", luma)
		}
	})

	t.Run("soft directional light respects off-axis upstream occluder", func(t *testing.T) {
		// Wide soft sun cone (Angle = 40 deg) with an opaque canopy placed high and laterally offset.
		// Without Euclidean upstreamDistance, tilted rays can originate below the off-axis canopy and leak light.
		canopy := StaticMesh{
			Object:   "canopy",
			Mesh:     cameraQuad(20),
			World:    math3d.Translate(math3d.Vec3{X: 5, Y: 6}).Mul(math3d.RotateX(-math.Pi / 2)),
			Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, DoubleSided: true},
		}
		// Place a distant side wall at x = -12 so sceneBounds spans horizontally and pushes off-axis corners.
		farPillar := StaticMesh{
			Object:   "pillar",
			Mesh:     unitBoxMesh(t),
			World:    math3d.Translate(math3d.Vec3{X: -12, Y: 0.5}),
			Material: floorMat,
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: glassMat},
				canopy,
				farPillar,
			},
			Lights: []StaticLight{{
				Kind:      LightDirectional,
				Direction: math3d.Vec3{Y: -1},
				Color:     math3d.Vec3One(),
				Intensity: 4,
				Angle:     math3d.DegToRad(40),
			}},
		}
		img, err := renderSceneCamera(scene, topDownFloorCamera(0.2, 0.25), CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 5,
			Caustics: &CausticsOptions{Photons: 30_000, GatherRadius: 0.05},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range img.Pix {
			if c != (math3d.Vec3{}) {
				t.Fatalf("pixel %d = %v, want zero (blocked by upstream canopy under soft sun)", i, c)
			}
		}
	})

	t.Run("normal-mapped diffuse receiver gathers caustic without dropping or fireflies", func(t *testing.T) {
		// Create a strongly tilted tangent-space normal map (~65 deg tilt from geometric +Y normal).
		nmap := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		// Normal (0.90, 0.0, 0.436) encoded in [0,255]: R=242, G=128, B=183.
		nmap.SetNRGBA(0, 0, color.NRGBA{R: 242, G: 128, B: 183, A: 255})
		bumpFloor := cameraQuad(10)
		tan := math3d.Vec4{X: 1, W: 1}
		bumpFloor.Tangents = []math3d.Vec4{tan, tan, tan, tan}
		bumpMat := Material{
			BaseColor:     math3d.Vec3One(),
			Roughness:     0.9,
			NormalTexture: nmap,
			NormalScale:   1,
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: bumpFloor, World: floorWorld, Material: bumpMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: glassMat},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		img, err := renderSceneCamera(scene, topDownFloorCamera(0.2, 0.25), CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 9,
			Caustics: &CausticsOptions{Photons: 40_000, GatherRadius: 0.05},
		})
		if err != nil {
			t.Fatal(err)
		}
		var sum, maxC float32
		for _, c := range img.Pix {
			if !isFiniteVec3(c) {
				t.Fatalf("non-finite pixel %v on normal-mapped receiver", c)
			}
			l := luminance(c)
			sum += l
			maxC = max(maxC, l)
		}
		avg := sum / float32(len(img.Pix))
		if !(avg > 1.0 && maxC < 500) {
			t.Errorf("normal-mapped caustic receiver avg=%.4f max=%.4f, want bright non-firefly caustic", avg, maxC)
		}
	})

	t.Run("DoubleSided multi-pane shadow transmittance and huge BaseColor Inf guard", func(t *testing.T) {
		tint := math3d.Vec3{X: 0.5, Y: 0.8, Z: 0.6}
		thinMat := Material{BaseColor: tint, Roughness: 0, Transmission: 1, IOR: 1.5, DoubleSided: true}
		light := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}
		bare := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
			Lights: []StaticLight{light},
		}
		twoSheets := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				// Two single-sided quads marked DoubleSided=true facing opposite directions (simulating two thin panes sharing a material).
				{Object: "sheet1", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.RotateX(-math.Pi / 2)), Material: thinMat},
				{Object: "sheet2", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{Y: 1.5}).Mul(math3d.RotateX(math.Pi / 2)), Material: thinMat},
			},
			Lights: []StaticLight{light},
		}
		cam := topDownFloorCamera(0.6, 0.2)
		opts := CameraRenderOptions{Width: 4, Height: 4, Samples: 2, DirectOnly: true, Seed: 1, TransmissiveShadows: true}
		bImg, err := renderSceneCamera(bare, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		sImg, err := renderSceneCamera(twoSheets, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		oneMinusF := 1 - fresnelDielectric(1, 1.5)
		// Each DoubleSided thin sheet must apply tint * (1-F), so two sheets apply (tint * (1-F))^2.
		want := math3d.Vec3{
			X: tint.X * tint.X * oneMinusF * oneMinusF,
			Y: tint.Y * tint.Y * oneMinusF * oneMinusF,
			Z: tint.Z * tint.Z * oneMinusF * oneMinusF,
		}
		got := math3d.Vec3{
			X: sImg.Pix[0].X / bImg.Pix[0].X,
			Y: sImg.Pix[0].Y / bImg.Pix[0].Y,
			Z: sImg.Pix[0].Z / bImg.Pix[0].Z,
		}
		if !(relErr(got.X, want.X) <= 0.015) || !(relErr(got.Y, want.Y) <= 0.015) || !(relErr(got.Z, want.Z) <= 0.015) {
			t.Errorf("two DoubleSided panes ratio=%v, want %v", got, want)
		}

		// Overflowing BaseColor stacked across panes must never produce +Inf/NaN.
		hugeMat := Material{BaseColor: math3d.Vec3{X: 1e25, Y: 1e25, Z: 1e25}, Roughness: 0, Transmission: 1, IOR: 1.5, DoubleSided: true}
		hugeScene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "h1", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.RotateX(-math.Pi / 2)), Material: hugeMat},
				{Object: "h2", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{Y: 1.5}).Mul(math3d.RotateX(-math.Pi / 2)), Material: hugeMat},
			},
			Lights: []StaticLight{light},
		}
		hImg, err := renderSceneCamera(hugeScene, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range hImg.Pix {
			if !isFiniteVec3(c) {
				t.Fatalf("huge BaseColor pixel %d = %v, want finite", i, c)
			}
		}
	})

	t.Run("overlapping stacked glass targets conserve flux without double-counting", func(t *testing.T) {
		box := unitBoxMesh(t)
		light := StaticLight{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 4}
		// Two stacked flat glass boxes directly overlapping along the directional light.
		// Expected normal transmittance across 4 air-glass interfaces: (1 - F)^4 = 0.96^4 = 0.8493 (plus tiny internal bounce).
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "pane1", Mesh: box, World: math3d.Translate(math3d.Vec3{Y: 1.0}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 0.05, Z: 2})), Material: glassMat},
				{Object: "pane2", Mesh: box, World: math3d.Translate(math3d.Vec3{Y: 1.6}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 0.05, Z: 2})), Material: glassMat},
			},
			Lights: []StaticLight{light},
		}
		bare := &Scene{
			Meshes: []StaticMesh{{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat}},
			Lights: []StaticLight{light},
		}
		cam := topDownFloorCamera(0.5, 0.4)
		bareImg, err := renderSceneCamera(bare, cam, CameraRenderOptions{Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		stackImg, err := renderSceneCamera(scene, cam, CameraRenderOptions{
			Width: 6, Height: 6, Samples: 2, DirectOnly: true, Seed: 1, Workers: 2,
			Caustics: &CausticsOptions{Photons: 60_000, GatherRadius: 0.15, MaxBounces: 8},
		})
		if err != nil {
			t.Fatal(err)
		}
		var bareL, stackL float32
		for i := range bareImg.Pix {
			bareL += luminance(bareImg.Pix[i])
			stackL += luminance(stackImg.Pix[i])
		}
		ratio := stackL / bareL
		want := float32(math.Pow(float64(1-fresnelDielectric(1, 1.5)), 4))
		t.Logf("two stacked panes caustic ratio=%.4f want~%.4f", ratio, want)
		if !(math.Abs(float64(ratio-want)) <= 0.08) {
			t.Errorf("overlapping stacked glass panes ratio=%.4f differs from %.4f (double-counting?)", ratio, want)
		}
	})

	t.Run("point light inside glass sphere and finite Range attenuation", func(t *testing.T) {
		// Point light sitting INSIDE a glass sphere centered at (0, 1.0, 0) of radius 0.5.
		insideScene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 1.0}), Material: glassMat},
			},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 1.0}, Color: math3d.Vec3One(), Intensity: 20}},
		}
		img, err := renderSceneCamera(insideScene, topDownFloorCamera(0.3, 0.5), CameraRenderOptions{
			Width: 4, Height: 4, Samples: 2, DirectOnly: true, Seed: 3,
			Caustics: &CausticsOptions{Photons: 40_000, GatherRadius: 0.12},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !(luminance(img.Pix[0]) > 0.5) {
			t.Errorf("point light inside glass sphere gave floor radiance %v, want > 0.5", img.Pix[0])
		}

		// Finite Range below floor distance must cut off caustic cleanly.
		shortRange := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: glassMat},
			},
			Lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 3.0}, Color: math3d.Vec3One(), Intensity: 40, Range: 2.5}},
		}
		rImg, err := renderSceneCamera(shortRange, topDownFloorCamera(0.2, 0.25), CameraRenderOptions{
			Width: 4, Height: 4, Samples: 2, DirectOnly: true, Seed: 3,
			Caustics: &CausticsOptions{Photons: 20_000, GatherRadius: 0.05},
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range rImg.Pix {
			if c != (math3d.Vec3{}) {
				t.Fatalf("finite Range=2.5 (floor at dist 3.0) pixel %d = %v, want zero", i, c)
			}
		}
	})

	t.Run("textured MetallicRoughnessTexture glass still generates caustics", func(t *testing.T) {
		// glTF-style material with scalar Roughness=1.0 and MetallicRoughnessTexture green=0 (smooth).
		mrTex := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		mrTex.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
		texGlass := Material{
			BaseColor:                math3d.Vec3One(),
			Roughness:                1.0,
			Transmission:             1.0,
			IOR:                      1.5,
			MetallicRoughnessTexture: mrTex,
		}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: floorMesh, World: floorWorld, Material: floorMat},
				{Object: "glass", Mesh: sphere, World: math3d.Translate(math3d.Vec3{Y: 0.75}), Material: texGlass},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3}},
		}
		img, err := renderSceneCamera(scene, topDownFloorCamera(0.2, 0.2), CameraRenderOptions{
			Width: 4, Height: 4, Samples: 2, DirectOnly: true, Seed: 5,
			Caustics: &CausticsOptions{Photons: 40_000, GatherRadius: 0.05},
		})
		if err != nil {
			t.Fatal(err)
		}
		var sum float32
		for _, c := range img.Pix {
			sum += luminance(c)
		}
		avg := sum / float32(len(img.Pix))
		if !(avg > 3.0) {
			t.Errorf("textured smooth glass caustic avg = %.4f, want > 3.0", avg)
		}
	})

	t.Run("spotConeAttenuation edge cases and probe spot light cone", func(t *testing.T) {
		spotDir := math3d.Vec3{Y: -1}
		onAxis := math3d.Vec3{Y: 1}  // toLight pointing from floor straight up to light
		behind := math3d.Vec3{Y: -1} // surface is behind the spot light

		// InnerConeAngle >= OuterConeAngle clamps cleanly without NaN and returns 1 on-axis, 0 behind.
		equalCone := &StaticLight{Kind: LightSpot, InnerConeAngle: 0.5, OuterConeAngle: 0.4}
		if got := spotConeAttenuation(equalCone, spotDir, onAxis); got != 1 {
			t.Errorf("inner>=outer on-axis = %v, want 1", got)
		}
		if got := spotConeAttenuation(equalCone, spotDir, behind); got != 0 {
			t.Errorf("inner>=outer behind = %v, want 0", got)
		}
		// OuterConeAngle > pi/2 clamps to pi/2.
		wideCone := &StaticLight{Kind: LightSpot, InnerConeAngle: 0.2, OuterConeAngle: 2.5}
		if got := spotConeAttenuation(wideCone, spotDir, onAxis); got != 1 {
			t.Errorf("outer>pi/2 on-axis = %v, want 1", got)
		}
		if got := spotConeAttenuation(wideCone, spotDir, behind); got != 0 {
			t.Errorf("outer>pi/2 behind = %v, want 0", got)
		}
		// Zero/NaN outer cone returns 0.
		for _, bad := range []float32{0, -0.5, float32(math.NaN())} {
			if got := spotConeAttenuation(&StaticLight{Kind: LightSpot, OuterConeAngle: bad}, spotDir, onAxis); got != 0 {
				t.Errorf("outer=%v returned %v, want 0", bad, got)
			}
		}

		// Verify BakeLightProbeGrid respects spot cone attenuation (probes.go uses ConeScaleOffset).
		spot := StaticLight{
			Kind:           LightSpot,
			Position:       math3d.Vec3{Y: 2},
			Direction:      math3d.Vec3{Y: -1},
			Color:          math3d.Vec3One(),
			Intensity:      10,
			InnerConeAngle: math3d.DegToRad(15),
			OuterConeAngle: math3d.DegToRad(30),
		}
		probeScene := &Scene{Lights: []StaticLight{spot}}
		// Probe directly in front of the spot at (0, 0, 0) vs probe behind the spot at (0, 4, 0).
		inFront, err := BakeLightProbeGrid(nil, probeScene, math3d.AABB{Min: math3d.Vec3{}, Max: math3d.Vec3{}}, [3]int{1, 1, 1}, Options{ProbeSamples: 8})
		if err != nil {
			t.Fatal(err)
		}
		behindGrid, err := BakeLightProbeGrid(nil, probeScene, math3d.AABB{Min: math3d.Vec3{Y: 4}, Max: math3d.Vec3{Y: 4}}, [3]int{1, 1, 1}, Options{ProbeSamples: 8})
		if err != nil {
			t.Fatal(err)
		}
		frontE := inFront.Probes[0].Evaluate(math3d.Vec3{Y: 1})
		behindE := behindGrid.Probes[0].Evaluate(math3d.Vec3{Y: -1})
		if !(frontE[0] > 0.5) {
			t.Errorf("probe inside spot cone irradiance = %v, want > 0.5", frontE)
		}
		if !(behindE[0] <= 1e-5) || !(behindE[1] <= 1e-5) || !(behindE[2] <= 1e-5) {
			t.Errorf("probe behind spot light irradiance = %v, want 0", behindE)
		}
	})
}
