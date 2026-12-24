package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func sampleNearestHDRCubemap(cm *render3d.HDRCubemap, dir math3d.Vec3) [3]float32 {
	d := dir.Norm()
	bestDot := float32(-2)
	var best [3]float32
	invSize := 1.0 / float64(cm.Size)
	for face := range gpu.CubeFace(6) {
		pix := cm.Faces[face]
		for py := range cm.Size {
			v := float32((float64(py) + 0.5) * invSize)
			for px := range cm.Size {
				u := float32((float64(px) + 0.5) * invSize)
				td := render3d.CubeFaceDirection(face, u, v)
				if dot := td.Dot(d); dot > bestDot {
					bestDot = dot
					best = pix[py*cm.Size+px]
				}
			}
		}
	}
	return best
}

func assertRGBNear(t *testing.T, label string, got, want [3]float32, tol float32) {
	t.Helper()
	for ch := range 3 {
		if diff := float32(math.Abs(float64(got[ch] - want[ch]))); !(diff <= tol) {
			t.Errorf("%s channel %d = %v, want %v (diff %v > %v)", label, ch, got[ch], want[ch], diff, tol)
		}
	}
}

func TestProceduralSkyHDRCubemapGradientAndCurve(t *testing.T) {
	top := [3]float32{0.05, 0.25, 0.85}
	horizon := [3]float32{0.80, 0.70, 0.60}
	ground := [3]float32{0.10, 0.08, 0.06}

	const faceSize = 33
	cm, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:     top,
		Horizon: horizon,
		Ground:  ground,
	}, faceSize)
	if err != nil {
		t.Fatalf("ProceduralSkyHDRCubemap: %v", err)
	}
	if err := cm.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	mid := faceSize / 2
	// Center of +Y is zenith, center of -Y is nadir, center of +X/-X/+Z/-Z is horizon.
	assertRGBNear(t, "zenith", cm.Faces[gpu.CubeFacePosY][mid*faceSize+mid], top, 1e-4)
	assertRGBNear(t, "nadir", cm.Faces[gpu.CubeFaceNegY][mid*faceSize+mid], ground, 1e-4)
	for _, face := range []gpu.CubeFace{gpu.CubeFacePosX, gpu.CubeFaceNegX, gpu.CubeFacePosZ, gpu.CubeFaceNegZ} {
		assertRGBNear(t, "horizon", cm.Faces[face][mid*faceSize+mid], horizon, 1e-4)
	}

	// Zero curve matches explicit DefaultProceduralSkyCurve.
	cmExplicit, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:     top,
		Horizon: horizon,
		Ground:  ground,
		Curve:   render3d.DefaultProceduralSkyCurve,
	}, faceSize)
	if err != nil {
		t.Fatalf("ProceduralSkyHDRCubemap explicit default curve: %v", err)
	}
	for face := range 6 {
		for i := range cm.Faces[face] {
			if cm.Faces[face][i] != cmExplicit.Faces[face][i] {
				t.Fatalf("zero curve differs from DefaultProceduralSkyCurve on face %d texel %d: %v vs %v", face, i, cm.Faces[face][i], cmExplicit.Faces[face][i])
			}
		}
	}

	// Curve monotonicity at a fixed upper elevation (d.Y = 0.25):
	// weight is clamp(1 - pow(1 - d.Y, 1/Curve), 0, 1), so a smaller Curve sharpens the horizon band (pulls toward Top) and a larger Curve widens it (pulls toward Horizon).
	sampleDir := math3d.Vec3{X: 0, Y: 0.25, Z: float32(math.Sqrt(1 - 0.25*0.25))}
	cmSharp, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{Top: top, Horizon: horizon, Ground: ground, Curve: 0.1}, faceSize)
	if err != nil {
		t.Fatalf("sharp curve: %v", err)
	}
	cmMid, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{Top: top, Horizon: horizon, Ground: ground, Curve: 0.4}, faceSize)
	if err != nil {
		t.Fatalf("mid curve: %v", err)
	}
	cmWide, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{Top: top, Horizon: horizon, Ground: ground, Curve: 1.2}, faceSize)
	if err != nil {
		t.Fatalf("wide curve: %v", err)
	}
	colSharp := sampleNearestHDRCubemap(cmSharp, sampleDir)
	colMid := sampleNearestHDRCubemap(cmMid, sampleDir)
	colWide := sampleNearestHDRCubemap(cmWide, sampleDir)
	// Blue channel is highest in Top (0.85) and lower in Horizon (0.60); red channel is lower in Top (0.05) and higher in Horizon (0.80).
	if !(colSharp[2] > colMid[2] && colMid[2] > colWide[2]) {
		t.Errorf("expected blue channel at fixed elevation to move monotonically with Curve (sharp > mid > wide): sharp=%v mid=%v wide=%v", colSharp, colMid, colWide)
	}
	if !(colSharp[0] < colMid[0] && colMid[0] < colWide[0]) {
		t.Errorf("expected red channel at fixed elevation to move monotonically with Curve (sharp < mid < wide): sharp=%v mid=%v wide=%v", colSharp, colMid, colWide)
	}
}

func TestProceduralSkyHDRCubemapSunDiskAndRotation(t *testing.T) {
	base := render3d.ProceduralSky{
		Top:              [3]float32{0.05, 0.15, 0.50},
		Horizon:          [3]float32{0.50, 0.55, 0.65},
		Ground:           [3]float32{0.10, 0.10, 0.10},
		Curve:            0.15,
		SunDir:           math3d.Vec3{X: 0, Y: -0.5, Z: 0.8660254}.Norm(), // sun disk sits toward (0, +0.5, -0.866)
		SunColor:         [3]float32{6.0, 5.0, 4.0},                       // linear HDR radiance > 1
		SunAngularRadius: math3d.DegToRad(3.0),
	}
	const faceSize = 64
	cm, err := render3d.ProceduralSkyHDRCubemap(base, faceSize)
	if err != nil {
		t.Fatalf("ProceduralSkyHDRCubemap with sun: %v", err)
	}
	sunTo := base.SunDir.Norm().Neg()
	sunTexel := sampleNearestHDRCubemap(cm, sunTo)
	neighborDir := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math3d.DegToRad(8.0)).RotateVec3(sunTo)
	neighborTexel := sampleNearestHDRCubemap(cm, neighborDir)
	if !(sunTexel[0] > 4.0) || !(sunTexel[0] > neighborTexel[0]+3.0) {
		t.Errorf("expected HDR sun disk at -SunDir (%v) much brighter than neighbour (%v)", sunTexel, neighborTexel)
	}

	// Zero SunAngularRadius draws no disk.
	noRadius := base
	noRadius.SunAngularRadius = 0
	cmNoRadius, err := render3d.ProceduralSkyHDRCubemap(noRadius, faceSize)
	if err != nil {
		t.Fatalf("no radius: %v", err)
	}
	assertRGBNear(t, "no-radius at sun dir matches neighbour", sampleNearestHDRCubemap(cmNoRadius, sunTo), neighborTexel, 0.02)

	// Zero SunColor draws no disk (even with zero SunDir).
	noColor := base
	noColor.SunColor = [3]float32{}
	noColor.SunDir = math3d.Vec3{}
	cmNoColor, err := render3d.ProceduralSkyHDRCubemap(noColor, faceSize)
	if err != nil {
		t.Fatalf("no color: %v", err)
	}
	assertRGBNear(t, "no-color at sun dir matches neighbour", sampleNearestHDRCubemap(cmNoColor, sunTo), neighborTexel, 0.02)

	// Y rotation turns the sun disk and leaves the vertical gradient unchanged.
	const yaw = float32(math.Pi / 2)
	rotSky := base
	rotSky.Rotation = math3d.Vec3{Y: yaw}
	cmRot, err := render3d.ProceduralSkyHDRCubemap(rotSky, faceSize)
	if err != nil {
		t.Fatalf("rotated sky: %v", err)
	}
	rotatedSunTo := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, yaw).RotateVec3(sunTo)
	rotSunTexel := sampleNearestHDRCubemap(cmRot, rotatedSunTo)
	oldPosTexel := sampleNearestHDRCubemap(cmRot, sunTo)
	if !(rotSunTexel[0] > 4.0) {
		t.Errorf("rotated sun disk not found at rotated direction %v: got %v", rotatedSunTo, rotSunTexel)
	}
	if !(oldPosTexel[0] <= 1.5) {
		t.Errorf("unrotated sun direction still bright after Y rotation: got %v", oldPosTexel)
	}
	// Check vertical gradient away from the sun (opposite hemisphere +Z) is unchanged by Y rotation.
	for _, elev := range []float32{-0.7, -0.2, 0.0, 0.2, 0.7} {
		dir := math3d.Vec3{X: 0, Y: elev, Z: float32(math.Sqrt(float64(1 - elev*elev)))}
		want := sampleNearestHDRCubemap(cmNoRadius, dir)
		got := sampleNearestHDRCubemap(cmRot, dir)
		assertRGBNear(t, "vertical gradient under Y rotation", got, want, 1e-4)
	}
}

func TestProceduralSkyHDRCubemapValidation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	valid := render3d.ProceduralSky{
		Top:     [3]float32{0.1, 0.2, 0.5},
		Horizon: [3]float32{0.6, 0.6, 0.7},
		Ground:  [3]float32{0.1, 0.1, 0.1},
	}

	cases := map[string]struct {
		sky      render3d.ProceduralSky
		faceSize int
	}{
		"zero faceSize":       {valid, 0},
		"negative faceSize":   {valid, -4},
		"negative top":        {func() render3d.ProceduralSky { s := valid; s.Top[0] = -0.1; return s }(), 8},
		"nan top":             {func() render3d.ProceduralSky { s := valid; s.Top[1] = nan; return s }(), 8},
		"inf horizon":         {func() render3d.ProceduralSky { s := valid; s.Horizon[2] = inf; return s }(), 8},
		"negative ground":     {func() render3d.ProceduralSky { s := valid; s.Ground[0] = -1; return s }(), 8},
		"negative sun color":  {func() render3d.ProceduralSky { s := valid; s.SunColor[0] = -0.5; return s }(), 8},
		"nan sun color":       {func() render3d.ProceduralSky { s := valid; s.SunColor[2] = nan; return s }(), 8},
		"negative curve":      {func() render3d.ProceduralSky { s := valid; s.Curve = -0.1; return s }(), 8},
		"nan curve":           {func() render3d.ProceduralSky { s := valid; s.Curve = nan; return s }(), 8},
		"inf curve":           {func() render3d.ProceduralSky { s := valid; s.Curve = inf; return s }(), 8},
		"nan rotation":        {func() render3d.ProceduralSky { s := valid; s.Rotation.Y = nan; return s }(), 8},
		"inf rotation":        {func() render3d.ProceduralSky { s := valid; s.Rotation.Z = inf; return s }(), 8},
		"negative sun radius": {func() render3d.ProceduralSky { s := valid; s.SunAngularRadius = -0.01; return s }(), 8},
		"sun radius above pi": {func() render3d.ProceduralSky { s := valid; s.SunAngularRadius = math.Pi + 0.1; return s }(), 8},
		"nan sun radius":      {func() render3d.ProceduralSky { s := valid; s.SunAngularRadius = nan; return s }(), 8},
		"nan sun dir":         {func() render3d.ProceduralSky { s := valid; s.SunDir.X = nan; return s }(), 8},
		"zero sun dir with sun": {func() render3d.ProceduralSky {
			s := valid
			s.SunColor = [3]float32{2, 2, 2}
			s.SunAngularRadius = 0.05
			return s
		}(), 8},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := render3d.ProceduralSkyHDRCubemap(tc.sky, tc.faceSize); !errors.Is(err, render3d.ErrInvalidCubemap) {
				t.Errorf("ProceduralSkyHDRCubemap(%s) = %v, want ErrInvalidCubemap", name, err)
			}
		})
	}
}

func TestProceduralSkyHDRCubemapEdgeCasesAndDeterminism(t *testing.T) {
	top := [3]float32{0.05, 0.25, 0.85}
	horizon := [3]float32{0.80, 0.70, 0.60}
	ground := [3]float32{0.10, 0.08, 0.06}

	// Extreme positive curves (tiny subnormal and huge float32) stay finite and keep zenith/horizon/nadir exact.
	for _, curve := range []float32{math.SmallestNonzeroFloat32, 1e-6, 1e6, math.MaxFloat32} {
		const faceSize = 9
		cm, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
			Top:     top,
			Horizon: horizon,
			Ground:  ground,
			Curve:   curve,
		}, faceSize)
		if err != nil {
			t.Fatalf("Curve=%g: %v", curve, err)
		}
		if err := cm.Validate(); err != nil {
			t.Fatalf("Curve=%g Validate: %v", curve, err)
		}
		mid := faceSize / 2
		assertRGBNear(t, "zenith", cm.Faces[gpu.CubeFacePosY][mid*faceSize+mid], top, 1e-4)
		assertRGBNear(t, "horizon", cm.Faces[gpu.CubeFacePosX][mid*faceSize+mid], horizon, 1e-4)
		assertRGBNear(t, "nadir", cm.Faces[gpu.CubeFaceNegY][mid*faceSize+mid], ground, 1e-4)
	}

	// Huge SunDir must not overflow float32 LenSq during validation or normalization.
	hugeDirSky := render3d.ProceduralSky{
		Top:              top,
		Horizon:          horizon,
		Ground:           ground,
		SunDir:           math3d.Vec3{X: 0, Y: -1e30, Z: 1e30},
		SunColor:         [3]float32{5, 4, 3},
		SunAngularRadius: math3d.DegToRad(4),
	}
	cmHugeDir, err := render3d.ProceduralSkyHDRCubemap(hugeDirSky, 32)
	if err != nil {
		t.Fatalf("huge SunDir: %v", err)
	}
	sunTo := math3d.Vec3{Y: 1, Z: -1}.Norm()
	if got := sampleNearestHDRCubemap(cmHugeDir, sunTo); !(got[0] > 4.0) {
		t.Errorf("huge SunDir sun disk missing at %v: got %v", sunTo, got)
	}

	// Below-horizon sun draws no disk on the ground hemisphere.
	noSun, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:     top,
		Horizon: horizon,
		Ground:  ground,
	}, 32)
	if err != nil {
		t.Fatalf("no sun: %v", err)
	}
	belowSky, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:              top,
		Horizon:          horizon,
		Ground:           ground,
		SunDir:           math3d.Vec3{X: 0, Y: 0.5, Z: 0.8660254}.Norm(), // -SunDir has Y = -0.5 (below horizon)
		SunColor:         [3]float32{10, 10, 10},
		SunAngularRadius: math3d.DegToRad(3),
	}, 32)
	if err != nil {
		t.Fatalf("below-horizon sun: %v", err)
	}
	belowDir := math3d.Vec3{X: 0, Y: -0.5, Z: -0.8660254}.Norm()
	assertRGBNear(t, "below-horizon sun occluded by ground", sampleNearestHDRCubemap(belowSky, belowDir), sampleNearestHDRCubemap(noSun, belowDir), 1e-6)

	// Maximum SunAngularRadius (pi) lights the upper hemisphere without bleeding below the horizon.
	piSky, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:              top,
		Horizon:          horizon,
		Ground:           ground,
		SunDir:           math3d.Vec3{X: 0, Y: -1, Z: 0},
		SunColor:         [3]float32{4, 4, 4},
		SunAngularRadius: math.Pi,
	}, 32)
	if err != nil {
		t.Fatalf("pi sun radius: %v", err)
	}
	if got := sampleNearestHDRCubemap(piSky, math3d.Vec3{Y: 1}); !(got[0] > 3.0) {
		t.Errorf("pi sun radius did not light upper sky: %v", got)
	}
	assertRGBNear(t, "pi sun radius does not bleed below horizon", sampleNearestHDRCubemap(piSky, belowDir), sampleNearestHDRCubemap(noSun, belowDir), 1e-6)

	// Extreme finite HDR colors + SunColor saturate to finite float32 instead of producing +Inf.
	maxSky, err := render3d.ProceduralSkyHDRCubemap(render3d.ProceduralSky{
		Top:              [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
		Horizon:          [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
		Ground:           [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
		SunDir:           math3d.Vec3{Y: -1},
		SunColor:         [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32},
		SunAngularRadius: math3d.DegToRad(10),
	}, 8)
	if err != nil {
		t.Fatalf("max HDR color: %v", err)
	}
	if err := maxSky.Validate(); err != nil {
		t.Fatalf("max HDR color Validate: %v", err)
	}

	// Bit-for-bit determinism across repeated bakes.
	cmA, err := render3d.ProceduralSkyHDRCubemap(hugeDirSky, 16)
	if err != nil {
		t.Fatalf("determinism A: %v", err)
	}
	cmB, err := render3d.ProceduralSkyHDRCubemap(hugeDirSky, 16)
	if err != nil {
		t.Fatalf("determinism B: %v", err)
	}
	for face := range 6 {
		for i := range cmA.Faces[face] {
			if cmA.Faces[face][i] != cmB.Faces[face][i] {
				t.Fatalf("non-deterministic texel face %d idx %d: %v vs %v", face, i, cmA.Faces[face][i], cmB.Faces[face][i])
			}
		}
	}
}
