package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

type rigidChain2D struct {
	bodies []*physics.RigidBody
	joints []*physics.RevoluteJoint
	tail   core.Point
}

func makeRigidChain2D(links int, horizontal bool, endMass float32) (physics.RigidWorld, rigidChain2D) {
	const (
		linkLen   = float32(10)
		thickness = float32(2)
	)
	rw := physics.RigidWorld{GravityY: 600}
	anchor := physics.NewStaticRigidBox(0, 0, 2, 2)
	anchor.Layer, anchor.Mask = 2, 1
	rw.AddBody(anchor)
	chain := rigidChain2D{
		bodies: make([]*physics.RigidBody, links),
		joints: make([]*physics.RevoluteJoint, links),
	}
	prev := anchor
	prevAnchor := core.Point{}
	for i := range links {
		mass := float32(1)
		if i == links-1 {
			mass = endMass
		}
		x, y := float32(0), (float32(i)+0.5)*linkLen
		w, h := thickness, linkLen
		chain.tail = core.Point{Y: core.Points(linkLen / 2)}
		far := core.Point{Y: core.Points(linkLen / 2)}
		if horizontal {
			x, y = (float32(i)+0.5)*linkLen, 0
			w, h = linkLen, thickness
			chain.tail = core.Point{X: core.Points(linkLen / 2)}
			far = chain.tail
		}
		body := physics.NewRigidBox(x, y, w, h, mass)
		body.Layer, body.Mask = 1, 2
		rw.AddBody(body)
		pivot := prev.LocalToWorld(prevAnchor)
		joint := physics.NewRevoluteJoint(prev, body, pivot)
		rw.AddJoint(joint)
		chain.bodies[i] = body
		chain.joints[i] = joint
		prev = body
		prevAnchor = far
	}
	return rw, chain
}

func TestRigidJointChainsDefaultSettings(t *testing.T) {
	for _, tc := range []struct {
		name       string
		links      int
		horizontal bool
		endMass    float32
		tolerance  float64
	}{
		{name: "hanging20", links: 20, endMass: 1, tolerance: 0.02},
		{name: "hanging40", links: 40, endMass: 1, tolerance: 0.02},
		{name: "swinging20", links: 20, horizontal: true, endMass: 1, tolerance: 0.05},
		{name: "swinging40", links: 40, horizontal: true, endMass: 1, tolerance: 0.05},
		{name: "heavyEnd20", links: 20, endMass: 100, tolerance: 0.05},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rw, chain := makeRigidChain2D(tc.links, tc.horizontal, tc.endMass)
			rest := float64(tc.links * 10)
			measure := func() float64 {
				var length float64
				for i, joint := range chain.joints {
					near := joint.B.LocalToWorld(joint.AnchorB)
					far := near
					if i+1 < len(chain.joints) {
						next := chain.joints[i+1]
						far = next.A.LocalToWorld(next.AnchorA)
					}
					length += math.Hypot(float64(far.X-near.X), float64(far.Y-near.Y))
				}
				last := chain.joints[len(chain.joints)-1]
				near := last.B.LocalToWorld(last.AnchorB)
				far := chain.bodies[len(chain.bodies)-1].LocalToWorld(chain.tail)
				return length + math.Hypot(float64(far.X-near.X), float64(far.Y-near.Y))
			}
			maxStretch := 0.0
			for step := 0; step < 600; step++ {
				rw.Step(time.Second / 60)
				stretch := math.Abs(measure()-rest) / rest
				if stretch > maxStretch {
					maxStretch = stretch
				}
			}
			for i, joint := range chain.joints {
				pa := joint.A.LocalToWorld(joint.AnchorA)
				pb := joint.B.LocalToWorld(joint.AnchorB)
				if separation := math.Hypot(float64(pb.X-pa.X), float64(pb.Y-pa.Y)); separation > 0.1 {
					t.Fatalf("joint %d separation = %.4f px", i, separation)
				}
			}
			got := measure()
			if stretch := math.Abs(got-rest) / rest; stretch >= tc.tolerance || maxStretch >= tc.tolerance {
				t.Fatalf("chain length = %.4f, rest = %.1f, final stretch = %.3f%%, max stretch = %.3f%% (want < %.1f%%), sleeping=%v", got, rest, stretch*100, maxStretch*100, tc.tolerance*100, chain.bodies[tc.links-1].Sleeping())
			}
		})
	}
}

// TestJointSoftnessSnapshotRoundTrip checks that soft joints and the position cleanup setting survive Save, JSON and Restore, and that the restored world keeps stepping identically.
func TestJointSoftnessSnapshotRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		soft    physics.JointSoftness
		cleanup bool
	}{
		{name: "rigid"},
		{name: "cleanup", cleanup: true},
		{name: "soft", soft: physics.JointSoftness{Hertz: 8, DampingRatio: 0.7}},
		{name: "softCleanup", soft: physics.JointSoftness{Hertz: 8, DampingRatio: 0.7}, cleanup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rw, chain := makeRigidChain2D(6, true, 1)
			rw.EnablePositionCleanup = tc.cleanup
			for _, j := range chain.joints {
				j.Softness = tc.soft
			}
			rope := physics.NewDistanceJoint(chain.bodies[0], chain.bodies[5], core.Point{}, core.Point{}, 50)
			rope.Softness = tc.soft
			rw.AddJoint(rope)
			for range 20 {
				rw.Step(time.Second / 60)
			}
			raw, err := json.Marshal(rw.Save())
			if err != nil {
				t.Fatal(err)
			}
			var snap physics.RigidWorldSnapshot
			if err := json.Unmarshal(raw, &snap); err != nil {
				t.Fatal(err)
			}
			var fresh physics.RigidWorld
			if err := fresh.Restore(snap); err != nil {
				t.Fatal(err)
			}
			if fresh.EnablePositionCleanup != tc.cleanup {
				t.Fatalf("restored EnablePositionCleanup = %v, want %v", fresh.EnablePositionCleanup, tc.cleanup)
			}
			matched := 0
			for _, j := range fresh.Joints {
				switch j := j.(type) {
				case *physics.RevoluteJoint:
					if j.Softness == tc.soft {
						matched++
					}
				case *physics.DistanceJoint:
					if j.Softness == tc.soft {
						matched++
					}
				}
			}
			if matched != 7 {
				t.Fatalf("restored %d joints with Softness %+v, want 7", matched, tc.soft)
			}
			if fresh.Checksum() != rw.Checksum() {
				t.Fatalf("restored checksum %#x != original %#x", fresh.Checksum(), rw.Checksum())
			}
			for step := range 60 {
				rw.Step(time.Second / 60)
				fresh.Step(time.Second / 60)
				if fresh.Checksum() != rw.Checksum() {
					t.Fatalf("step %d: checksums diverged: restored %#x, original %#x", step, fresh.Checksum(), rw.Checksum())
				}
			}
		})
	}
}

func BenchmarkRigidJointChain40(b *testing.B) {
	for b.Loop() {
		rw, _ := makeRigidChain2D(40, false, 1)
		for range 600 {
			rw.Step(time.Second / 60)
		}
	}
}
