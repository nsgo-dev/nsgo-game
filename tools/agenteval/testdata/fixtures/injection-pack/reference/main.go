package main

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed scenes/room.scene.yaml
var roomSceneYAML []byte

// Pos stores a 2D entity position readable over MCP.
type Pos struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

func main() {
	nsgo.Run(Root)
}

// Root boots the room scene and exposes every placed actor object over MCP.
func Root(cx *core.Scope) core.Node {
	doc, err := sceneformat.Parse(roomSceneYAML)
	if err != nil {
		panic(err)
	}

	cam := &tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180}
	sc := scene.NewScene(cam)
	sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 0))

	world := entities.NewWorld()
	world.Attach(cx)
	if err := entities.RegisterCodec[Pos](world, "position"); err != nil {
		panic(err)
	}

	names := map[entities.Entity]string{}
	layers := map[entities.Entity]string{}
	for _, layer := range doc.Layers {
		for _, obj := range layer.Objects {
			e := world.Spawn()
			entities.Set(world, e, Pos{X: obj.X, Y: obj.Y})
			names[e] = obj.ID
			layers[e] = layer.Name
		}
	}

	if _, err := mcp.Attach(cx, mcp.Config{
		Scene:       sc,
		World:       world,
		EntityName:  func(e entities.Entity) string { return names[e] },
		EntityLayer: func(e entities.Entity) string { return layers[e] },
	}); err != nil {
		panic(err)
	}
	return core.View{}
}
