package physics3d_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// aeroFlag builds a 1.5 m x 1 m vertical flag in the XY plane, pinned along its left edge, so air along +X streams past it edge-on.
func aeroFlag(surface *physics3d.AeroSurface, accelWind physics3d.Vec3) (*physics3d.SoftWorld, physics3d.ClothGrid) {
	sw := physics3d.NewSoftWorld()
	sw.Wind = accelWind
	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin:         physics3d.Vec3{Y: 2},
		AxisU:          physics3d.Vec3{X: 1},
		AxisV:          physics3d.Vec3{Y: -1},
		Width:          1.5,
		Height:         1,
		Cols:           12,
		Rows:           8,
		TotalMass:      0.3,
		BendCompliance: 5,
	})
	for row := 0; row <= grid.Rows; row++ {
		sw.PinParticle(grid.Index(0, row))
	}
	if surface != nil {
		surface.Triangles = grid.Triangles()
		sw.AeroSurfaces = append(sw.AeroSurfaces, *surface)
	}
	return sw, grid
}

// meanSpeed steps sw for the given duration at 60 Hz and returns the particles' mean speed over the final second.
func meanSpeed(sw *physics3d.SoftWorld, d time.Duration) float64 {
	const dt = time.Second / 60
	steps := int(d / dt)
	var sum float64
	var n int
	for s := range steps {
		sw.Step(dt)
		if s >= steps-60 {
			for _, p := range sw.Particles {
				sum += float64(p.Vel.Len())
				n++
			}
		}
	}
	return sum / float64(n)
}

func TestAeroSurfaceFlagKeepsMovingWhereConstantWindSettles(t *testing.T) {
	constant, _ := aeroFlag(nil, physics3d.Vec3{X: 8})
	settled := meanSpeed(constant, 10*time.Second)

	flutter := func(seed uint64) *physics3d.SoftWorld {
		sw, _ := aeroFlag(&physics3d.AeroSurface{
			Wind:                physics3d.Vec3{X: 8},
			Drag:                1,
			Lift:                0.6,
			Turbulence:          2,
			TurbulenceFrequency: 1.5,
			Seed:                seed,
		}, physics3d.Vec3{})
		return sw
	}
	a := flutter(7)
	moving := meanSpeed(a, 10*time.Second)
	t.Logf("mean speed over 9-10 s: constant acceleration %.4f m/s, aerodynamic %.4f m/s", settled, moving)
	if settled > 0.02 {
		t.Fatalf("constant-acceleration flag mean speed %.4f m/s after 10 s, want it settled", settled)
	}
	if moving < 0.2 {
		t.Fatalf("aerodynamic flag mean speed %.4f m/s after 10 s, want it still moving", moving)
	}
	for i, p := range a.Particles {
		if !isFiniteVec3(p.Pos) || !isFiniteVec3(p.Vel) {
			t.Fatalf("particle %d is not finite: %+v", i, p)
		}
	}

	b, c := flutter(7), flutter(8)
	again := flutter(7)
	for _, sw := range []*physics3d.SoftWorld{b, c, again} {
		meanSpeed(sw, 3*time.Second)
	}
	if !slices.Equal(b.Particles, again.Particles) {
		t.Fatal("two runs with the same seed diverged")
	}
	if slices.Equal(b.Particles, c.Particles) {
		t.Fatal("a different seed produced the same motion")
	}
}

func TestAeroSurfaceReplaysFromRestoredElapsed(t *testing.T) {
	sw, _ := aeroFlag(&physics3d.AeroSurface{Wind: physics3d.Vec3{X: 5}, Drag: 1, Lift: 0.4, Turbulence: 3, TurbulenceFrequency: 2, TurbulenceScale: 0.5, Seed: 42}, physics3d.Vec3{})
	const dt = time.Second / 60
	for range 30 {
		sw.Step(dt)
	}
	snap := slices.Clone(sw.Particles)
	elapsed := sw.Elapsed
	if elapsed != 30*dt {
		t.Fatalf("Elapsed = %v, want %v", elapsed, 30*dt)
	}
	for range 45 {
		sw.Step(dt)
	}
	want := slices.Clone(sw.Particles)

	copy(sw.Particles, snap)
	sw.Elapsed = elapsed
	for range 45 {
		sw.Step(dt)
	}
	if !slices.Equal(sw.Particles, want) {
		t.Fatal("replaying from restored particles and Elapsed diverged")
	}

	// The gust depends on time, so replaying with a stale clock must not match.
	copy(sw.Particles, snap)
	sw.Elapsed = 0
	for range 45 {
		sw.Step(dt)
	}
	if slices.Equal(sw.Particles, want) {
		t.Fatal("turbulence ignored Elapsed")
	}
}

// aeroTriangleImpulse returns the momentum a free triangle with the given unit normal gains in one step of air along +Z.
func aeroTriangleImpulse(t *testing.T, normal physics3d.Vec3, s physics3d.AeroSurface) physics3d.Vec3 {
	t.Helper()
	sw := physics3d.NewSoftWorld()
	sw.Gravity = physics3d.Vec3{}
	sw.Damping = 0
	// Two in-plane axes for a 0.5 m right triangle.
	u := physics3d.Vec3{Y: 1}
	if math.Abs(float64(normal.Y)) > 0.9 {
		u = physics3d.Vec3{X: 1}
	}
	u = u.Sub(normal.Scale(u.Dot(normal))).Norm()
	v := normal.Cross(u)
	for _, p := range []physics3d.Vec3{{}, u.Scale(0.5), v.Scale(0.5)} {
		sw.AddParticle(physics3d.Particle{Pos: p, InvMass: 10})
	}
	s.Triangles = [][3]int{{0, 1, 2}}
	sw.AeroSurfaces = []physics3d.AeroSurface{s}
	sw.Step(time.Second / 60)
	var mom physics3d.Vec3
	for _, p := range sw.Particles {
		mom = mom.Add(p.Vel.Scale(1 / p.InvMass))
	}
	return mom
}

func TestAeroSurfaceEdgeOnGetsLessForceThanFacing(t *testing.T) {
	s := physics3d.AeroSurface{Wind: physics3d.Vec3{Z: 6}, Drag: 1.2}
	facing := aeroTriangleImpulse(t, physics3d.Vec3{Z: 1}, s)
	edgeOn := aeroTriangleImpulse(t, physics3d.Vec3{X: 1}, s)
	tilted := aeroTriangleImpulse(t, physics3d.Vec3{X: 1, Z: 1}.Norm(), s)
	t.Logf("momentum after one step: facing %+v, tilted %+v, edge-on %+v", facing, tilted, edgeOn)
	// ½·ρ·Cd·A·|v|² over 1/60 s for A = 0.125 m², |v| = 6, less the few percent the triangle loses as it speeds up with the air.
	want := 0.5 * physics3d.AirDensity * 1.2 * 0.125 * 36 / 60
	if math.Abs(float64(facing.Z)-want) > 0.05*want {
		t.Fatalf("facing triangle momentum Z = %v, want about %v", facing.Z, want)
	}
	if edgeOn.Len() > 1e-6 {
		t.Fatalf("edge-on triangle momentum = %+v, want none", edgeOn)
	}
	if !(tilted.Len() > edgeOn.Len() && tilted.Len() < facing.Len()) {
		t.Fatalf("tilted momentum %v not between edge-on %v and facing %v", tilted.Len(), edgeOn.Len(), facing.Len())
	}
	// Drag pushes along the normal; lift adds a component across the flow on a tilted plate.
	if tilted.X <= 0 || tilted.Z <= 0 {
		t.Fatalf("tilted drag %+v, want along the downwind normal", tilted)
	}
	lifted := aeroTriangleImpulse(t, physics3d.Vec3{X: 1, Z: 1}.Norm(), physics3d.AeroSurface{Wind: physics3d.Vec3{Z: 6}, Lift: 1})
	if lifted.X <= 0 || math.Abs(float64(lifted.Z)) > 0.02*float64(lifted.X) {
		t.Fatalf("lift on a 45° plate = %+v, want purely across the flow (+X)", lifted)
	}

	// Without drag or lift, Wind is a plain acceleration that ignores orientation.
	accelFacing := aeroTriangleImpulse(t, physics3d.Vec3{Z: 1}, physics3d.AeroSurface{Wind: physics3d.Vec3{Z: 6}})
	accelEdge := aeroTriangleImpulse(t, physics3d.Vec3{X: 1}, physics3d.AeroSurface{Wind: physics3d.Vec3{Z: 6}})
	if accelFacing != accelEdge || math.Abs(float64(accelFacing.Z)-0.3*6.0/60) > 1e-5 {
		t.Fatalf("acceleration wind momentum facing %+v edge-on %+v, want both 0.3 kg × 6 m/s² × 1/60 s along Z", accelFacing, accelEdge)
	}
}

func TestAeroSurfaceDragCapKeepsVeryLightClothStable(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	grid := sw.AddCloth(physics3d.ClothConfig{Width: 2, Height: 2, Cols: 6, Rows: 6, TotalMass: 0.001, PinTopLeft: true, PinTopRight: true})
	sw.AeroSurfaces = []physics3d.AeroSurface{{Triangles: grid.Triangles(), Wind: physics3d.Vec3{Y: 80}, Drag: 20, Lift: 20, Turbulence: 40}}
	for range 120 {
		sw.Step(time.Second / 60)
	}
	for i, p := range sw.Particles {
		if !isFiniteVec3(p.Pos) || p.Vel.Len() > 200 {
			t.Fatalf("particle %d blew up: %+v", i, p)
		}
	}
}

func TestParticleDampingAddsToWorldDamping(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	sw.Gravity = physics3d.Vec3{}
	sw.AddParticle(physics3d.Particle{InvMass: 1, Vel: physics3d.Vec3{X: 1}})
	sw.AddParticle(physics3d.Particle{InvMass: 1, Vel: physics3d.Vec3{X: 1}, Damping: 3})
	sw.AddParticle(physics3d.Particle{InvMass: 1, Vel: physics3d.Vec3{X: 1}, Damping: -sw.Damping})
	for range 60 {
		sw.Step(time.Second / 60)
	}
	world, heavy, none := sw.Particles[0].Vel.X, sw.Particles[1].Vel.X, sw.Particles[2].Vel.X
	t.Logf("speed after 1 s: world damping %v, +3/s %v, cancelled %v", world, heavy, none)
	if !(heavy < 0.1 && world > 0.97 && world < 1 && none == 1) {
		t.Fatalf("speeds after 1 s = %v (world), %v (+3/s), %v (cancelled)", world, heavy, none)
	}
}

func TestClothGridTrianglesMatchContactTriangles(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	grid := sw.AddCloth(physics3d.ClothConfig{Cols: 3, Rows: 2, MeshSelfContact: true})
	if got := grid.Triangles(); !slices.Equal(got, sw.ContactTriangles) || len(got) != 12 {
		t.Fatalf("Triangles() = %v, want the %d contact triangles %v", got, len(sw.ContactTriangles), sw.ContactTriangles)
	}
	if (physics3d.ClothGrid{}).Triangles() != nil {
		t.Fatal("empty grid returned triangles")
	}
}

func isFiniteVec3(v physics3d.Vec3) bool {
	for _, c := range []float32{v.X, v.Y, v.Z} {
		if math.IsNaN(float64(c)) || math.IsInf(float64(c), 0) {
			return false
		}
	}
	return true
}
