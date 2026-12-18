package main

import (
	_ "embed"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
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

//go:embed data/weapons.yaml
var weaponsTableYAML []byte

// Health tracks remaining hit points readable over MCP.
type Health struct {
	HP  float64 `json:"hp"`
	Max float64 `json:"max"`
}

func main() {
	nsgo.Run(Root)
}

// Root boots the arena combat simulation using weapon stats from data/weapons.yaml.
func Root(cx *core.Scope) core.Node {
	if _, err := sceneformat.Parse(arenaSceneYAML); err != nil {
		panic(err)
	}
	tableDoc, err := datatable.ParseDocument("data/weapons.yaml", weaponsTableYAML)
	if err != nil {
		panic(err)
	}

	swordDamage := 0.0
	for _, row := range tableDoc.Rows() {
		idVal, ok := row.Get("id")
		if !ok || idVal.Text != "sword" {
			continue
		}
		if dmgVal, ok := row.Get("damage"); ok {
			if parsed, err := strconv.ParseFloat(dmgVal.Text, 64); err == nil {
				swordDamage = parsed
			}
		}
	}

	cam := &tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180}
	sc := scene.NewScene(cam)
	sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 0))

	world := entities.NewWorld()
	world.Attach(cx)
	if err := entities.RegisterCodec[Health](world, "health"); err != nil {
		panic(err)
	}

	boss := world.Spawn()
	entities.Set(world, boss, Health{HP: 100, Max: 100})

	names := map[entities.Entity]string{boss: "boss"}
	layers := map[entities.Entity]string{boss: "actors"}

	step := 0
	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(time.Duration) {
			step++
			if step%10 != 0 {
				return
			}
			if h, ok := entities.Get[Health](world, boss); ok && h.HP > 0 {
				h.HP -= swordDamage
				if h.HP < 0 {
					h.HP = 0
				}
			}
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
