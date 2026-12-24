package lightbake

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// twoRoomThinWallScene constructs a bright lit room (x in [0.1, 4]) and a dark sealed room
// (x in [-4, -0.1]) separated by a thin closed wall box (x in [-0.1, +0.1]), plus a thick solid
// pillar at (2.5, 1.5, 0) (half-extents 0.8) for testing unrecoverable embedded probes.
func twoRoomThinWallScene() *Scene {
	wallMat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 1}
	darkMat := Material{BaseColor: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Roughness: 1, DoubleSided: true}
	return &Scene{
		Meshes: []StaticMesh{
			// Thin separating wall at x = [-0.1, +0.1], y = [0, 4], z = [-4, 4] (closed single-sided outward box).
			{
				Object:   "thin_wall",
				Mesh:     makeBoxMesh(0.1, 2.0, 4.0),
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 2.0, Z: 0}),
				Material: wallMat,
			},
			// Thick solid pillar inside the lit room at x = 2.5 (half-extent 0.8 -> probes at center cannot escape within 0.35).
			{
				Object:   "thick_pillar",
				Mesh:     makeBoxMesh(0.8, 2.0, 0.8),
				World:    math3d.Translate(math3d.Vec3{X: 2.5, Y: 2.0, Z: 0}),
				Material: wallMat,
			},
			// Floor across both rooms.
			{
				Object:   "floor",
				Mesh:     makeQuadMesh(4.5, 4.5),
				World:    math3d.Mat4Identity(),
				Material: wallMat,
			},
			// Dark room outer enclosure walls & ceiling so zero light wraps around the thin wall.
			{
				Object:   "dark_ceil",
				Mesh:     makeQuadMesh(4.5, 4.5),
				World:    math3d.Translate(math3d.Vec3{Y: 4.0}).Mul(math3d.RotateX(math.Pi)),
				Material: darkMat,
			},
			{
				Object:   "dark_back",
				Mesh:     makeQuadMesh(2.0, 4.5),
				World:    math3d.Translate(math3d.Vec3{X: -4.0, Y: 2.0, Z: 0}).Mul(math3d.RotateZ(-math.Pi / 2)),
				Material: darkMat,
			},
			{
				Object:   "dark_north",
				Mesh:     makeQuadMesh(4.5, 2.0),
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 2.0, Z: -4.0}).Mul(math3d.RotateX(math.Pi / 2)),
				Material: darkMat,
			},
			{
				Object:   "dark_south",
				Mesh:     makeQuadMesh(4.5, 2.0),
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 2.0, Z: 4.0}).Mul(math3d.RotateX(-math.Pi / 2)),
				Material: darkMat,
			},
		},
		Lights: []StaticLight{
			// Bright warm point light strictly inside the lit room (+X side).
			{
				Kind:      LightPoint,
				Position:  math3d.Vec3{X: 1.2, Y: 2.2, Z: 0},
				Color:     math3d.Vec3{X: 1.0, Y: 0.9, Z: 0.7},
				Intensity: 18.0,
			},
		},
		Sky: Sky{Enabled: false},
	}
}

func TestBakeTetrahedralProbesThinWallVirtualOffsetAndRayQuery(t *testing.T) {
	beforeRes := render3d.ResourceSummary()

	scene := twoRoomThinWallScene()
	positions := []math3d.Vec3{
		// Lit room probes near wall (x > 0.1)
		{X: 0.35, Y: 0.5, Z: -2.0},
		{X: 0.35, Y: 0.5, Z: 2.0},
		{X: 0.35, Y: 3.0, Z: 0.0},
		{X: 1.5, Y: 1.5, Z: -2.5},
		{X: 1.5, Y: 1.5, Z: 2.5},
		{X: 3.6, Y: 1.5, Z: 0.0},
		// Dark room probes near wall (x < -0.1)
		{X: -0.35, Y: 0.5, Z: -2.0},
		{X: -0.35, Y: 0.5, Z: 2.0},
		{X: -0.35, Y: 3.0, Z: 0.0},
		{X: -2.5, Y: 1.5, Z: -2.0},
		{X: -2.5, Y: 1.5, Z: 2.0},
		{X: -3.2, Y: 1.5, Z: 0.0},
		// Probe #12: slightly embedded inside the thin wall at x = +0.05 -> should escape via VirtualOffset within 0.35!
		{X: 0.05, Y: 1.5, Z: 0.0},
		// Probe #13: deeply embedded inside thick_pillar at (2.5, 1.5, 0) -> cannot escape within 0.35 -> Invalid, Validity == 0!
		{X: 2.5, Y: 1.5, Z: 0.0},
	}

	baseOpts := TetraProbeBakeOptions{
		Options: Options{
			ProbeSamples: 48,
			Bounces:      2,
			Seed:         11,
			Workers:      2,
		},
		MaxVirtualOffset:  0.35,
		BackfaceThreshold: 0.25,
		ValidityRays:      64,
		WallNormalRadius:  0.8,
	}

	cpuVol, err := BakeTetrahedralProbes(nil, scene, positions, baseOpts)
	if err != nil {
		t.Fatalf("CPU BakeTetrahedralProbes: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	gpuOpts := baseOpts
	gpuOpts.Options.GPUDevice = sr.Device()
	gpuOpts.Options.GPUWaiter = sr
	gpuVol, err := BakeTetrahedralProbes(nil, scene, positions, gpuOpts)
	if err != nil {
		t.Fatalf("GPU RayQuery BakeTetrahedralProbes: %v", err)
	}

	for _, tc := range []struct {
		name string
		vol  *render3d.TetrahedralProbeVolume
	}{
		{"CPU", cpuVol},
		{"GPU_RayQuery", gpuVol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vol := tc.vol
			if err := vol.Validate(); err != nil {
				t.Fatalf("vol.Validate(): %v", err)
			}
			if len(vol.Probes) != len(positions) || len(vol.Tetrahedra) == 0 {
				t.Fatalf("unexpected probe/tet counts: probes=%d tets=%d", len(vol.Probes), len(vol.Tetrahedra))
			}

			// Probe #12 (x=+0.05 inside thin wall) must have been relocated out of the wall via VirtualOffset.
			pEscape := vol.Probes[12]
			if !(pEscape.VirtualOffset.Len() >= 0.04) || !(pEscape.VirtualOffset.Len() <= baseOpts.MaxVirtualOffset+1e-4) {
				t.Fatalf("shallow embedded probe VirtualOffset = %v (len %v), want escape in (0.04, %v]", pEscape.VirtualOffset, pEscape.VirtualOffset.Len(), baseOpts.MaxVirtualOffset)
			}
			if pEscape.Invalid || !(pEscape.Validity >= 0.5) {
				t.Fatalf("shallow embedded probe should recover validity after virtual offset: invalid=%v validity=%v bf=%v", pEscape.Invalid, pEscape.Validity, pEscape.BackfaceFraction)
			}

			// Probe #13 (center of thick pillar) cannot escape within 0.35 -> must be marked Invalid with Validity == 0.
			pBuried := vol.Probes[13]
			if !pBuried.Invalid || pBuried.Validity != 0 || !(pBuried.BackfaceFraction >= baseOpts.BackfaceThreshold) {
				t.Fatalf("deeply embedded probe must be Invalid with Validity=0: invalid=%v validity=%v bf=%v", pBuried.Invalid, pBuried.Validity, pBuried.BackfaceFraction)
			}

			// Dark room close to the thin wall must NOT receive light leaking from the bright lit room,
			// whether the receiver normal faces away from the wall (-X) or TOWARD the wall (+X)!
			darkIrr := vol.SampleIrradiance(math3d.Vec3{X: -0.25, Y: 1.5, Z: 0}, math3d.Vec3{X: -1})
			if !(darkIrr[0] <= 0.02) || !(darkIrr[1] <= 0.02) || !(darkIrr[2] <= 0.02) {
				t.Fatalf("light leaked across thin separating wall into dark room (normal -X): got %v, want < 0.02", darkIrr)
			}
			darkTowardWall := vol.SampleIrradiance(math3d.Vec3{X: -0.25, Y: 1.5, Z: 0}, math3d.Vec3{X: 1})
			if !(darkTowardWall[0] <= 0.02) || !(darkTowardWall[1] <= 0.02) || !(darkTowardWall[2] <= 0.02) {
				t.Fatalf("light leaked across thin separating wall onto dark-room face pointing toward wall (+X): got %v, want < 0.02", darkTowardWall)
			}

			// Lit room close to the thin wall must be brightly lit!
			litIrr := vol.SampleIrradiance(math3d.Vec3{X: 0.45, Y: 1.5, Z: 0}, math3d.Vec3{X: 1})
			if !(litIrr[0] >= 0.5) {
				t.Fatalf("lit room near wall too dark: got %v, want R >= 0.5", litIrr)
			}

			// Deterministic YAML round-trip check.
			raw1, err := vol.SaveYAML()
			if err != nil {
				t.Fatalf("SaveYAML: %v", err)
			}
			reloaded, err := render3d.LoadTetrahedralProbeVolumeYAML(raw1)
			if err != nil {
				t.Fatalf("LoadTetrahedralProbeVolumeYAML: %v", err)
			}
			raw2, err := reloaded.SaveYAML()
			if err != nil {
				t.Fatalf("second SaveYAML: %v", err)
			}
			if !bytes.Equal(raw1, raw2) {
				t.Fatal("baked TetrahedralProbeVolume YAML round-trip was not byte-identical")
			}
		})
	}

	// Verify GPU RayQuery and CPU tetrahedral probe SH agree statistically across valid probes.
	var totalCPU, totalDiff float64
	dirs := []math3d.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}
	for i := range cpuVol.Probes {
		if cpuVol.Probes[i].Invalid || gpuVol.Probes[i].Invalid {
			continue
		}
		for _, d := range dirs {
			c := cpuVol.Probes[i].SH.Evaluate(d)
			g := gpuVol.Probes[i].SH.Evaluate(d)
			for ch := range 3 {
				totalCPU += math.Abs(float64(c[ch]))
				totalDiff += math.Abs(float64(c[ch] - g[ch]))
			}
		}
	}
	if !(totalCPU > 0) || !(totalDiff <= 0.15*totalCPU) {
		t.Fatalf("GPU RayQuery vs CPU tetrahedral probes diverged: diff=%v over total=%v (%.2f%%)", totalDiff, totalCPU, 100*totalDiff/max(totalCPU, 1e-6))
	}

	afterRes := render3d.ResourceSummary()
	if afterRes != beforeRes {
		t.Fatalf("render3d.Resources() leaked: before=%+v after=%+v", beforeRes, afterRes)
	}
}

func TestBakeTetrahedralProbesVirtualOffsetNoFrontFaceWallCrossing(t *testing.T) {
	// Place a probe at x = -0.15 in front of a double-sided thin separating wall at x = 0,
	// with a single-sided backface baffle placed behind the wall at x = +0.18 so rays from (-0.15, 1.5, 0)
	// cannot relocate through the front-facing wall at x = 0 into the bright room (+X).
	wallMat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 1, DoubleSided: true}
	backfaceMat := Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Roughness: 1}
	scene := &Scene{
		Meshes: []StaticMesh{
			// Double-sided thin separating wall at x = 0.
			{
				Object:   "thin_wall",
				Mesh:     makeQuadMesh(2.0, 2.0),
				World:    math3d.Translate(math3d.Vec3{X: 0, Y: 1.5, Z: 0}).Mul(math3d.RotateZ(-math.Pi / 2)),
				Material: wallMat,
			},
			// Small single-sided baffle behind the probe in the dark room whose backface is seen from (-0.15, 1.5, 0).
			{
				Object:   "dark_baffle",
				Mesh:     makeQuadMesh(1.5, 1.5),
				World:    math3d.Translate(math3d.Vec3{X: -0.25, Y: 1.5, Z: 0}).Mul(math3d.RotateZ(math.Pi / 2)),
				Material: backfaceMat,
			},
		},
		Lights: []StaticLight{{
			Kind:      LightPoint,
			Position:  math3d.Vec3{X: 1.5, Y: 1.5, Z: 0},
			Color:     math3d.Vec3One(),
			Intensity: 20,
		}},
	}
	positions := []math3d.Vec3{
		{X: -0.15, Y: 1.5, Z: 0},
		{X: -2.0, Y: 0.5, Z: -1.5},
		{X: -2.0, Y: 0.5, Z: 1.5},
		{X: -2.0, Y: 2.5, Z: 0},
	}
	vol, err := BakeTetrahedralProbes(nil, scene, positions, TetraProbeBakeOptions{
		Options:          Options{ProbeSamples: 16, Bounces: 1, Seed: 7, Workers: 2},
		MaxVirtualOffset: 0.5,
		ValidityRays:     64,
		WallNormalRadius: 0.8,
	})
	if err != nil {
		t.Fatalf("BakeTetrahedralProbes: %v", err)
	}
	relocated := vol.Probes[0].Position.Add(vol.Probes[0].VirtualOffset)
	if !(relocated.X < 0) {
		t.Fatalf("virtual offset crossed front-facing thin wall at x=0 into bright room: start=%v offset=%v relocated=%v",
			vol.Probes[0].Position, vol.Probes[0].VirtualOffset, relocated)
	}
}
