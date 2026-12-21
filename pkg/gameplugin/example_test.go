package gameplugin_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type exampleHealth struct {
	HP int `json:"hp"`
}

func ExampleInstall() {
	var ran []string
	healthPlugin := gameplugin.Plugin{
		Name:   "health",
		Module: "example.com/healthkit",
		API:    gameplugin.APIVersion,
		Components: []sceneformat.ComponentType{{
			Name: "health",
			Fields: []sceneformat.Field{
				{Name: "hp", Kind: sceneformat.FieldInt, Default: 10},
			},
			Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
				entities.Set(w, e, exampleHealth{HP: fields["hp"].(int)})
				return nil
			},
		}},
		Systems: []gameplugin.System{
			{
				Name:  "health.regen",
				Stage: gameplugin.StageUpdate,
				Fn: func(*entities.World, time.Duration) {
					ran = append(ran, "health.regen")
				},
			},
		},
		Codecs: func(w *entities.World) error {
			return entities.RegisterCodec[exampleHealth](w, "health")
		},
	}

	inputPlugin := gameplugin.Plugin{
		Name: "controls",
		API:  gameplugin.APIVersion,
		Systems: []gameplugin.System{
			{
				Name:  "controls.poll",
				Stage: gameplugin.StageInput,
				Fn: func(*entities.World, time.Duration) {
					ran = append(ran, "controls.poll")
				},
			},
		},
	}

	host := &gameplugin.Host{
		Components: sceneformat.NewComponentRegistry(),
		Scheduler:  entities.NewScheduler(),
	}
	if err := gameplugin.Install(host, healthPlugin, inputPlugin); err != nil {
		panic(err)
	}

	world := entities.NewWorld()
	if err := host.OnWorld(world); err != nil {
		panic(err)
	}
	if err := host.Scheduler.Step(world, time.Second/60); err != nil {
		panic(err)
	}

	for _, p := range host.Plugins() {
		fmt.Println("plugin:", p.Name)
	}
	fmt.Println("components:", host.Components.Names())
	fmt.Println("ran:", ran)
	// Output:
	// plugin: health
	// plugin: controls
	// components: [health]
	// ran: [controls.poll health.regen]
}

func ExampleInstall_modding() {
	inventoryPlugin := gameplugin.Plugin{
		Name: "inventory",
		API:  gameplugin.APIVersion,
		ModCapabilities: []modding.HostCapability{
			{Name: "inventory.read", Doc: "Read player inventory counts."},
		},
		ModModules: []modding.ModModule{{
			Name:       "example/inventory",
			Capability: "inventory.read",
			Funcs: map[string]any{
				"countItem": func(item string) int { return len(item) },
			},
		}},
		ModEvents: []modding.EventSpec{{
			Name: "inventory.changed",
			Payload: []modding.FieldSpec{
				{Name: "item", Type: "string"},
				{Name: "count", Type: "number"},
			},
		}},
		ModPrefabs: []modding.PrefabSpec{{Name: "loot_chest"}},
		ModState:   []modding.StateKeySpec{{Key: "inventory.gold", Type: "number", Writable: true}},
	}

	surface := modding.DefaultSurface("Example RPG", "0.1.0")
	host := &gameplugin.Host{ModSurface: &surface}
	if err := gameplugin.Install(host, inventoryPlugin); err != nil {
		panic(err)
	}
	if err := surface.Validate(); err != nil {
		panic(err)
	}

	fmt.Println("capabilities:", len(surface.HostCapabilities))
	fmt.Println("modules:", surface.HostModules[0].Name)
	fmt.Println("events:", surface.Events[0].Name)
	fmt.Println("prefabs:", surface.Prefabs[0].Name)
	fmt.Println("state:", surface.State[0].Key)
	// Output:
	// capabilities: 1
	// modules: example/inventory
	// events: inventory.changed
	// prefabs: loot_chest
	// state: inventory.gold
}
