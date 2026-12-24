package physics3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// TestAnchorPinnedParticleFollowsAcrossSubsteps checks that a pinned particle with an anchor ends each Step on the anchor and starts its last substep seven eighths of the way there, so a moving anchor is spread over the substeps instead of jumping at the first one.
func TestAnchorPinnedParticleFollowsAcrossSubsteps(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	sw.Substeps = 8
	p := sw.AddParticle(physics3d.Particle{InvMass: 1, Pinned: true})
	a := sw.AddAnchor(p, physics3d.Vec3{}, physics3d.Vec3{Y: 1}, 0)
	sw.Step(time.Second / 60)
	if got := sw.Particles[p].Pos; got != (physics3d.Vec3{}) {
		t.Fatalf("pinned particle moved to %+v with a still anchor", got)
	}
	sw.Anchors[a].Anchor = physics3d.Vec3{X: 1}
	sw.Step(time.Second / 60)
	if got := sw.Particles[p].Pos; got != (physics3d.Vec3{X: 1}) {
		t.Fatalf("pinned particle at %+v after its anchor moved to x=1, want on the anchor", got)
	}
	if got := sw.Particles[p].PrevPos.X; !(math.Abs(float64(got)-7.0/8) <= 1e-6) {
		t.Fatalf("last substep started at x=%v, want 7/8 of the way to the anchor", got)
	}

	sw.Anchors[a].Anchor = physics3d.Vec3{X: 5}
	sw.SnapAnchors()
	sw.Step(time.Second / 60)
	if got := sw.Particles[p].PrevPos.X; got != 5 {
		t.Fatalf("after SnapAnchors the last substep started at x=%v, want the snapped anchor 5", got)
	}
}

// TestAnchorMaxDistanceAndBackstop drops free particles under gravity: one without an anchor falls freely, one is held within its max distance of a moving anchor, and one is held in front of a backstop plane below its anchor.
func TestAnchorMaxDistanceAndBackstop(t *testing.T) {
	const (
		maxDist  = float32(0.25)
		backstop = float32(0.1)
	)
	sw := physics3d.NewSoftWorld()
	free := sw.AddParticle(physics3d.Particle{InvMass: 1})
	held := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 3}, InvMass: 1})
	backed := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 6}, InvMass: 1})
	heldA := sw.AddAnchor(held, physics3d.Vec3{X: 3}, physics3d.Vec3{Y: 1}, maxDist)
	backedA := sw.AddAnchor(backed, physics3d.Vec3{X: 6}, physics3d.Vec3{Y: 1}, -1)
	sw.Anchors[backedA].Backstop = true
	sw.Anchors[backedA].BackstopDistance = backstop

	for i := range 120 {
		// The held particle's anchor walks along +Z while gravity pulls the particle down.
		sw.Anchors[heldA].Anchor = physics3d.Vec3{X: 3, Z: float32(i+1) * 0.01}
		sw.Step(time.Second / 60)
		anchor := sw.Anchors[heldA].Anchor
		if d := sw.Particles[held].Pos.Dist(anchor); !(d <= maxDist+1e-5) {
			t.Fatalf("step %d: held particle %v from its anchor, past max distance %v", i, d, maxDist)
		}
		if y := sw.Particles[backed].Pos.Y; !(y >= -backstop-1e-5) {
			t.Fatalf("step %d: backed particle at y=%v, behind its backstop at %v", i, y, -backstop)
		}
	}
	if y := sw.Particles[free].Pos.Y; !(y <= -1) {
		t.Fatalf("free particle at y=%v after 2 s, want it to have fallen", y)
	}
	if d := sw.Particles[held].Pos.Dist(sw.Anchors[heldA].Anchor); !(d >= maxDist*0.99) {
		t.Fatalf("held particle %v from its anchor, want it hanging at the max distance %v", d, maxDist)
	}
	if y := sw.Particles[backed].Pos.Y; !(math.Abs(float64(y+backstop)) <= 1e-4) {
		t.Fatalf("backed particle at y=%v, want it resting on its backstop at %v", y, -backstop)
	}
}

// TestAnchorsWorkersMatchSequential checks that a cloth hanging from moving anchors, its top row pinned to them and the rest held by max distances and backstops, reaches bit-identical particles with one and with several graph-colored workers, and that the anchor limits hold in both.
func TestAnchorsWorkersMatchSequential(t *testing.T) {
	const cols, rows = 10, 10
	run := func(workers int) *physics3d.SoftWorld {
		sw := physics3d.NewSoftWorld()
		sw.Workers = workers
		grid := sw.AddCloth(physics3d.ClothConfig{
			Origin:            physics3d.Vec3{X: -0.5, Y: 1, Z: -0.5},
			Width:             1,
			Height:            1,
			Cols:              cols,
			Rows:              rows,
			TotalMass:         0.5,
			StretchCompliance: 1e-6,
			BendCompliance:    1,
		})
		var rest []physics3d.Vec3
		for row := 0; row <= rows; row++ {
			for col := 0; col <= cols; col++ {
				i := grid.Index(col, row)
				if row == 0 {
					sw.PinParticle(i)
				}
				a := sw.AddAnchor(i, sw.Particles[i].Pos, physics3d.Vec3{Y: 1}, 0.02*float32(row))
				sw.Anchors[a].Backstop = true
				sw.Anchors[a].BackstopDistance = 0.01
				rest = append(rest, sw.Particles[i].Pos)
			}
		}
		for s := range 60 {
			shift := physics3d.Vec3{X: 0.01 * float32(s+1), Y: 0.05 * float32(math.Sin(float64(s)/6))}
			for k := range sw.Anchors {
				sw.Anchors[k].Anchor = rest[k].Add(shift)
			}
			sw.Step(time.Second / 60)
			for k, a := range sw.Anchors {
				p := sw.Particles[a.Particle].Pos
				if d := p.Dist(a.Anchor); !(d <= a.MaxDistance+1e-5) {
					t.Fatalf("workers %d step %d: anchor %d particle %v from its anchor, past max distance %v", workers, s, k, d, a.MaxDistance)
				}
				if back := p.Y - a.Anchor.Y; !(back >= -a.BackstopDistance-1e-5) {
					t.Fatalf("workers %d step %d: anchor %d particle %v behind its anchor, past backstop %v", workers, s, k, -back, a.BackstopDistance)
				}
			}
		}
		return sw
	}
	if a, b := run(1).Checksum(), run(4).Checksum(); a != b {
		t.Fatalf("Checksum with 1 worker = %#x, with 4 workers = %#x, want identical", a, b)
	}
}

// TestAnchorShiftOrigin checks that a floating-origin rebase moves anchors with the particles, so a pinned particle stays on its still anchor through the shift instead of sweeping back across the delta.
func TestAnchorShiftOrigin(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	sw.Substeps = 4
	p := sw.AddParticle(physics3d.Particle{InvMass: 1, Pinned: true})
	sw.AddAnchor(p, physics3d.Vec3{X: 1}, physics3d.Vec3{Y: 1}, 0)
	sw.SnapAnchors()
	sw.Step(time.Second / 60)
	sw.ShiftOrigin(physics3d.Vec3{X: 10})
	sw.Step(time.Second / 60)
	if got := sw.Particles[p]; got.Pos != (physics3d.Vec3{X: 11}) || got.PrevPos != (physics3d.Vec3{X: 11}) {
		t.Fatalf("after ShiftOrigin(x+10) pinned particle Pos %+v PrevPos %+v, want both at the shifted anchor x=11", got.Pos, got.PrevPos)
	}
}
