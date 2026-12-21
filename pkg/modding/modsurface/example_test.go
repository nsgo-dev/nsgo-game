package modsurface_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/modding/modsurface"
)

func ExampleValidHostCapability() {
	fmt.Println(modsurface.ValidHostCapability("inventory.read"))
	fmt.Println(modsurface.ValidHostCapability("invalid"))
	// Output:
	// true
	// false
}

func ExampleValidateEventSpec() {
	ev := modsurface.EventSpec{
		Name: "quest.completed",
		Payload: []modsurface.FieldSpec{
			{Name: "questId", Type: "string"},
			{Name: "xp", Type: "number"},
		},
	}
	fmt.Println(modsurface.ValidateEventSpec(ev))
	// Output:
	// <nil>
}
