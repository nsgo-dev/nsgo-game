package lightbake_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

// Floor extents of the pole scene: x in [sunFloorX0, sunFloorX1], z in [-sunFloorHalfZ, sunFloorHalfZ].
const (
	sunFloorX0, sunFloorX1, sunFloorHalfZ = -1, 5, 2
	sunWallHalfZ                          = 0.5
)

// bakeSunPole bakes, direct only, a floor at y = 0 with a 1 m wide, 4 m tall wall standing on it at x = 0 across z in [-0.5, 0.5], lit by a sun travelling along (1, -1, 0) with angular diameter angle in radians, so the wall's shadow runs along +X and the sun ray from the wall to the floor point at x = d is d * sqrt(2) long. It returns the floor's baked irradiance at a world (x, z).
func bakeSunPole(t *testing.T, angle float32, seed uint64) (func(x, z float32) float32, *lightbake.LowLevelBakeResult) {
	t.Helper()
	floor := render3d.Mesh{
		Positions: []math3d.Vec3{{X: sunFloorX0, Z: sunFloorHalfZ}, {X: sunFloorX1, Z: sunFloorHalfZ}, {X: sunFloorX1, Z: -sunFloorHalfZ}, {X: sunFloorX0, Z: -sunFloorHalfZ}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	// UV2 maps x and z linearly onto the floor's square chart.
	for _, p := range floor.Positions {
		floor.UV2s = append(floor.UV2s, math3d.Vec2{X: (p.X - sunFloorX0) / (sunFloorX1 - sunFloorX0), Y: (p.Z + sunFloorHalfZ) / (2 * sunFloorHalfZ)})
	}
	wall := render3d.Mesh{
		Positions: []math3d.Vec3{{Z: -sunWallHalfZ}, {Z: sunWallHalfZ}, {Y: 4, Z: sunWallHalfZ}, {Y: 4, Z: -sunWallHalfZ}},
		Normals:   []math3d.Vec3{{X: -1}, {X: -1}, {X: -1}, {X: -1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	mat := lightbake.Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1, DoubleSided: true}
	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{
			{Object: "floor", Mesh: floor, HasUV2: true, World: math3d.Mat4Identity(), Material: mat},
			{Object: "wall", Mesh: wall, World: math3d.Mat4Identity(), Material: mat},
		},
		Lights: []lightbake.StaticLight{{Kind: lightbake.LightDirectional, Direction: math3d.Vec3{X: 1, Y: -1}, Color: math3d.Vec3One(), Intensity: 3, Angle: angle}},
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 256
	opts.TexelsPerUnit = 36
	opts.Samples = 256
	opts.DirectOnly = true
	opts.Denoise = lightbake.DenoiseNone
	opts.Seed = seed
	res, err := lightbake.Bake(scene, opts)
	if err != nil {
		t.Fatal(err)
	}
	obj := res.Objects[0]
	atlas := res.Atlases[obj.AtlasIndex]
	return func(x, z float32) float32 {
		u := (x-sunFloorX0)/(sunFloorX1-sunFloorX0)*obj.Scale[0] + obj.Offset[0]
		v := (z+sunFloorHalfZ)/(2*sunFloorHalfZ)*obj.Scale[1] + obj.Offset[1]
		px, py := int(u*float32(atlas.Width)), int(v*float32(atlas.Height))
		if !atlas.Valid[py*atlas.Width+px] {
			t.Fatalf("floor (%v, %v) maps to uncovered texel (%d, %d)", x, z, px, py)
		}
		return atlas.Irradiance[py*atlas.Width+px].Y
	}, res
}

// penumbraWidth measures, across the shadow's +Z edge at x = d, the distance between the points where the floor's shadowed fraction crosses 0.9 and 0.1.
func penumbraWidth(at func(x, z float32) float32, d float32) float32 {
	lit := at(d, sunFloorHalfZ-0.05)
	const step = 0.005
	inner, outer := float32(-1), float32(-1)
	for z := float32(0); z < sunFloorHalfZ-0.05; z += step {
		shadow := 1 - at(d, z)/lit
		if inner < 0 && shadow < 0.9 {
			inner = z
		}
		if shadow < 0.1 {
			outer = z
			break
		}
	}
	if inner < 0 || outer < 0 {
		return float32(math.NaN())
	}
	return outer - inner
}

// TestBakeSunAnglePenumbraGrowsWithDistance is issue #4040's acceptance: a sun with an angular diameter bakes a pole's shadow with a penumbra about distance * tan(angle) wide, sharp near the pole's base and soft far from it, while angle 0 keeps it texel-sharp.
func TestBakeSunAnglePenumbraGrowsWithDistance(t *testing.T) {
	const texel = float32(sunFloorX1-sunFloorX0) / 6 / 36 // upper bound on the floor's texel size in world units
	sharp, _ := bakeSunPole(t, 0, 1)
	angle := math3d.DegToRad(8)
	soft, _ := bakeSunPole(t, angle, 1)
	for _, d := range []float32{0.5, 1.5, 3} {
		// The ray from the wall's edge to the floor is d * sqrt(2) long; across it the sun's cone spans that times 2 * tan(angle / 2), and the 10%-90% part of a disk's edge is roughly two thirds of that.
		full := d * float32(math.Sqrt2) * 2 * float32(math.Tan(float64(angle)/2))
		ws, wsoft := penumbraWidth(sharp, d), penumbraWidth(soft, d)
		t.Logf("d %.1f: angle 0 penumbra %.3f, angle 8 penumbra %.3f, cone width %.3f", d, ws, wsoft, full)
		if !(ws <= 2*texel) {
			t.Errorf("d %.1f: angle 0 penumbra %.3f wider than two texels (%.3f)", d, ws, 2*texel)
		}
		if !(wsoft >= 0.4*full && wsoft <= 1.2*full+texel) {
			t.Errorf("d %.1f: angle 8 penumbra %.3f, want between 0.4 and 1.2 times the cone width %.3f", d, wsoft, full)
		}
	}
	if near, far := penumbraWidth(soft, 0.5), penumbraWidth(soft, 3); !(far > 3*near) {
		t.Errorf("penumbra at 3 m (%.3f) is not more than three times the one at 0.5 m (%.3f)", far, near)
	}
	// Fully lit floor keeps the sun's irradiance: the cone's directions all sit within 4 degrees of the axis.
	if s, f := sharp(-0.5, 0), soft(-0.5, 0); !(math.Abs(float64(f/s-1)) <= 0.01) {
		t.Errorf("lit floor irradiance with angle %.4f, without %.4f: want within 1%%", f, s)
	}
}

// TestBakeSunAngleDeterministic checks that a soft sun bakes the same atlas twice with one seed.
func TestBakeSunAngleDeterministic(t *testing.T) {
	_, a := bakeSunPole(t, math3d.DegToRad(8), 7)
	_, b := bakeSunPole(t, math3d.DegToRad(8), 7)
	for i := range a.Atlases {
		if !slices.Equal(a.Atlases[i].Irradiance, b.Atlases[i].Irradiance) {
			t.Fatalf("atlas %d differs between two bakes with the same seed", i)
		}
	}
}
