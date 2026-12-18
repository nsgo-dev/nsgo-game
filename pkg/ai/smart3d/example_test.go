package smart3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/ai/smart3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func ExampleSmartObjects() {
	reg := smart3d.New()
	reg.Register(smart3d.Object{
		ID:   "forge",
		Pos:  math3d.Vec3{X: 4, Y: 0, Z: 2},
		Tags: []string{"activity.work"},
		Slots: []smart3d.Slot{
			{ID: "anvil", Offset: math3d.Vec3{Z: 1}, Behavior: "smith"},
		},
	})
	found := reg.FindInRadius(math3d.Vec3{X: 3, Y: 0, Z: 2}, 5, smart3d.Query{Tags: []string{"activity.work"}})
	claim, ok := reg.Claim("npc1", found[0].ObjectID, found[0].SlotID)
	fmt.Println(ok, claim.ObjectID, claim.SlotID, claim.Agent)
	// Output:
	// true forge anvil npc1
}
