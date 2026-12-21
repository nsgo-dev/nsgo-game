package modstd_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modstd"
)

// AttachOptions adds the standard modules a game binds, and the dotted capabilities mods request in mod.yaml to import them, to a Manager's options; modules left nil in Bindings stay out, and a capability already declared is not repeated.
func ExampleAttachOptions() {
	world := entities.NewWorld()
	guard := ai.NewBlackboard()

	opts := modding.ManagerOptions{
		GameVersion:  "1.0.0",
		Capabilities: []modding.HostCapability{{Name: modstd.CapECSRead, Doc: "Query live entities."}},
	}
	modstd.AttachOptions(&opts, modstd.Bindings{
		ECS: &modstd.ECSBindings{World: world},
		AI:  &modstd.AIBindings{Blackboards: map[string]*ai.Blackboard{"guard": guard}},
	})
	for _, c := range opts.Capabilities {
		fmt.Println("capability", c.Name)
	}
	for _, m := range opts.Modules {
		fmt.Println("module", m.Name)
	}
	// Output:
	// capability ecs.read
	// capability ecs.write
	// capability ai.blackboard
	// module game/ecs
	// module game/ai
}

// FormatEntity turns an entity into the handle string mods see, which keeps its index and generation exact past JavaScript's float64 range, and ParseEntity turns a handle a mod passes back into the entity, refusing a malformed one.
func ExampleFormatEntity() {
	world := entities.NewWorld()
	e := world.Spawn()

	ref := modstd.FormatEntity(e)
	back, err := modstd.ParseEntity(ref)
	fmt.Println(ref, back == e, err)

	_, err = modstd.ParseEntity("entity:7")
	fmt.Println(err)
	// Output:
	// entity:0:1 true <nil>
	// modstd: invalid entity handle "entity:7" (want "entity:<index>:<generation>")
}
