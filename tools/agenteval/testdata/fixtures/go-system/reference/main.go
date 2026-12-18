package main

import (
	_ "embed"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed scenes/arena.scene.yaml
var arenaSceneYAML []byte

func main() {
	nsgo.Run(Root)
}

// Root boots the ECS regeneration arena and attaches MCP inspection and loop controls.
func Root(cx *core.Scope) core.Node {
	if _, err := sceneformat.Parse(arenaSceneYAML); err != nil {
		panic(err)
	}

	cam := &tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180}
	sc := scene.NewScene(cam)
	sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 0))

	world := entities.NewWorld()
	world.Attach(cx)
	if err := entities.RegisterCodec[Health](world, "health"); err != nil {
		panic(err)
	}
	if err := entities.RegisterCodec[Regen](world, "regen"); err != nil {
		panic(err)
	}

	hero := world.Spawn()
	entities.Set(world, hero, Health{Current: 40, Max: 100})
	entities.Set(world, hero, Regen{Rate: 20, Max: 80})

	names := map[entities.Entity]string{hero: "hero"}
	layers := map[entities.Entity]string{hero: "actors"}

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			StepRegen(world, dt.Seconds())
		},
		Draw: func(float64) {},
	}
	loop.Run(cx)

	if _, err := mcp.Attach(cx, mcp.Config{
		Scene:       sc,
		World:       world,
		EntityName:  func(e entities.Entity) string { return names[e] },
		EntityLayer: func(e entities.Entity) string { return layers[e] },
		Loop:        loop,
	}); err != nil {
		panic(err)
	}
	return core.View{}
}
