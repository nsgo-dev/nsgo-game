package cutscene

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestSimulationBackwardSeekUsesSnapshotCache(t *testing.T) {
	const raw = `version: 2
kind: timeline
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 2.5s
`
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	w := physics3d.NewWorld()
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.1, Z: 5}}),
		physics3d.Vec3{},
	))
	crateDef := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{Y: 4},
		2,
	)
	crateDef.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, 0.4)
	crateDef.Restitution = 0.3
	crate := w.AddBody(crateDef)
	crateNode := scene3d.NewNode("crate")

	tl, err := NewTimelinePlayer(c, TimelineTarget{
		Scene3D: &Scene3DTarget{
			Node: func(id string) *scene3d.Node {
				if id == "crate" {
					return crateNode
				}
				return nil
			},
			Physics:       w,
			PhysicsBodies: map[string]*physics3d.Body{"crate": crate},
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// First seek to 2.9s (clip-local 2.4s = 144 steps) populates snapshots at 30, 60, 90, 120.
	tl.Seek(2900 * time.Millisecond)
	if tl.sim.stepCount != 144 {
		t.Fatalf("after first Seek(2.9s): stepCount = %d, want 144", tl.sim.stepCount)
	}

	// Backward seek to 2.8s (clip-local 2.3s = 138 steps) must restore snapshot at step 120
	// and perform only 18 World.Step calls (<= simSnapshotInterval), not 138 from step 0.
	beforeBack := tl.sim.stepCount
	tl.Seek(2800 * time.Millisecond)
	backSteps := tl.sim.stepCount - beforeBack
	if backSteps == 0 || backSteps > simSnapshotInterval {
		t.Fatalf("Seek(2.9s) -> Seek(2.8s) performed %d World.Step calls, want in [1, %d]", backSteps, simSnapshotInterval)
	}
	if backSteps != 18 {
		t.Fatalf("Seek(2.9s) -> Seek(2.8s) performed %d World.Step calls, want 18 (120 -> 138)", backSteps)
	}

	// Re-seeking to the same timestamp performs 0 steps.
	beforeSame := tl.sim.stepCount
	tl.Seek(2800 * time.Millisecond)
	if got := tl.sim.stepCount - beforeSame; got != 0 {
		t.Fatalf("repeated Seek(2.8s) performed %d World.Step calls, want 0", got)
	}

	// Seeking to 0.5s (step 0) then jumping forward to 2.9s (step 144) also reuses cached snapshot at 120 (24 steps).
	tl.Seek(500 * time.Millisecond)
	beforeJump := tl.sim.stepCount
	tl.Seek(2900 * time.Millisecond)
	if jumpSteps := tl.sim.stepCount - beforeJump; jumpSteps != 24 {
		t.Fatalf("Seek(0.5s) -> Seek(2.9s) performed %d World.Step calls, want 24 (120 -> 144)", jumpSteps)
	}
}
