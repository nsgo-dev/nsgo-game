package tactical3d_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/tactical3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

// Query selects high-ground balcony cover over ground-floor cover at the same XZ coordinates using 3D elevation, dot product, and 3D line of sight.
func ExampleQuery() {
	covers := []tactical3d.CoverPoint{
		{ID: 1, Pos: math3d.Vec3{X: 0, Y: 0, Z: 0}, Facing: math3d.Vec3{Z: 1}, Height: ai.CoverFull},
		{ID: 2, Pos: math3d.Vec3{X: 0, Y: 4, Z: 0}, Facing: math3d.Vec3{Z: 1}, Height: ai.CoverFull},
	}
	res := tactical3d.NewPointReservations(ai.ReservationConfig{MinSeparation: 1.5})
	budget := ai.NewQueryBudget(8, 4)

	q := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.CoverPointGenerator{Points: covers}},
		&tactical3d.ElevationTest{RelativeTo: ai.OriginTarget, Filter: ai.AtLeast(2.0), Weight: 2.0},
		&tactical3d.DotTest{Mode: tactical3d.DotCoverToTarget, HorizontalOnly: true, Filter: ai.AtLeast(0.5), Weight: 1.0},
		&tactical3d.LOSTest{
			LOS:       func(from, to math3d.Vec3) bool { return from.Y < 2.0 },
			WantClear: false,
			Weight:    2.0,
		},
	)

	best, ok := q.RunAndReserve(tactical3d.Context{
		QuerierID:    1,
		QuerierPos:   math3d.Vec3{X: -2, Y: 4, Z: 0},
		TargetPos:    math3d.Vec3{X: 0, Y: 0, Z: 10},
		Reservations: res,
		Budget:       budget,
	}, 2*time.Second)

	fmt.Println(ok, best.CoverID, int(best.Pos.Y))
	// Output:
	// true 2 4
}

// NavInfluenceMap propagates threat along connected floor polygons without leaking vertically to a disconnected upper floor.
func ExampleNavInfluenceMap() {
	mesh := pathfind3d.BuildNavMesh([][]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 4}, {X: 0, Y: 0, Z: 4}},
		{{X: 4, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 0}, {X: 8, Y: 0, Z: 4}, {X: 4, Y: 0, Z: 4}},
		{{X: 0, Y: 4, Z: 0}, {X: 4, Y: 4, Z: 0}, {X: 4, Y: 4, Z: 4}, {X: 0, Y: 4, Z: 4}},
	}, -1)

	threat := tactical3d.NewNavInfluenceMap(mesh)
	threat.AddSource(tactical3d.InfluenceSource{
		Pos:      math3d.Vec3{X: 2, Y: 0, Z: 2},
		Strength: 10,
	})
	threat.Update()
	threat.Spread(tactical3d.SpreadOptions{Decay: 0.2, Iterations: 2})

	sameFloor, _ := threat.Sample(math3d.Vec3{X: 6, Y: 0, Z: 2})
	upperFloor, _ := threat.Sample(math3d.Vec3{X: 2, Y: 4, Z: 2})
	fmt.Println(sameFloor > 0, upperFloor == 0)
	// Output:
	// true true
}
