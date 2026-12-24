package pathfind3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"testing"
	"time"
)

func TestNavAgentGroupStepWithVelocitiesUsesStableOrder(t *testing.T) {
	mesh := BuildNavMesh([][]math3d.Vec3{{{X: 0, Z: 0}, {X: 20, Z: 0}, {X: 20, Z: 20}, {X: 0, Z: 20}}}, math3d.DegToRad(45))
	g := NewNavAgentGroup(NavAgentGroupConfig{})
	a := g.Add(mesh, math3d.Vec3{X: 2, Y: 0, Z: 2}, NavAgentConfig{MaxSpeed: 10, MaxAcceleration: 100, Radius: .5})
	b := g.Add(mesh, math3d.Vec3{X: 4, Y: 0, Z: 2}, NavAgentConfig{MaxSpeed: 10, MaxAcceleration: 100, Radius: .5})
	a.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 2})
	b.SetTarget(math3d.Vec3{X: 18, Y: 0, Z: 2})
	g.StepWithVelocities([]math3d.Vec3{{X: 1}, {X: -1}}, time.Second)
	if !(a.Pos().X > 2) || !(b.Pos().X < 4) {
		t.Fatalf("positions a=%v b=%v", a.Pos(), b.Pos())
	}
}
