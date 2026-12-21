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
	if got := sw.Particles[p].PrevPos.X; math.Abs(float64(got)-7.0/8) > 1e-6 {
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
		if d := sw.Particles[held].Pos.Dist(anchor); d > maxDist+1e-5 {
			t.Fatalf("step %d: held particle %v from its anchor, past max distance %v", i, d, maxDist)
		}
		if y := sw.Particles[backed].Pos.Y; y < -backstop-1e-5 {
			t.Fatalf("step %d: backed particle at y=%v, behind its backstop at %v", i, y, -backstop)
		}
	}
	if y := sw.Particles[free].Pos.Y; y > -1 {
		t.Fatalf("free particle at y=%v after 2 s, want it to have fallen", y)
	}
	if d := sw.Particles[held].Pos.Dist(sw.Anchors[heldA].Anchor); d < maxDist*0.99 {
		t.Fatalf("held particle %v from its anchor, want it hanging at the max distance %v", d, maxDist)
	}
	if y := sw.Particles[backed].Pos.Y; math.Abs(float64(y+backstop)) > 1e-4 {
		t.Fatalf("backed particle at y=%v, want it resting on its backstop at %v", y, -backstop)
	}
}
