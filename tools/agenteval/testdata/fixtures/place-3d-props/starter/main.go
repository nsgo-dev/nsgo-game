package main

import (
	"embed"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed scenes/courtyard.scene.yaml levels/courtyard.gridmap.yaml models/courtyard_tiles.gltf
var contentFS embed.FS

// Transform3D stores a 3D prop position readable over MCP.
type Transform3D struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

func main() {
	nsgo.Run(Root)
}

// Root boots the 3D courtyard world, builds scene3d prop nodes from scenes/courtyard.scene.yaml, and attaches MCP inspection.
func Root(cx *core.Scope) core.Node {
	sceneBytes, err := contentFS.ReadFile("scenes/courtyard.scene.yaml")
	if err != nil {
		panic(err)
	}
	doc, err := sceneformat.Parse(sceneBytes)
	if err != nil {
		panic(err)
	}
	gm, _, err := world3d.LoadGridMapFS(contentFS, "levels/courtyard.gridmap.yaml")
	if err != nil {
		panic(err)
	}
	if gm.Count() == 0 {
		panic("courtyard gridmap has no tiles")
	}

	sc3d := scene3d.NewScene()
	cam := &tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180}
	sc := scene.NewScene(cam)
	sc.AddLayer(scene.NewLayer("world", scene.SpaceWorld, 0))

	world := entities.NewWorld()
	world.Attach(cx)
	if err := entities.RegisterCodec[Transform3D](world, "transform3d"); err != nil {
		panic(err)
	}

	names := map[entities.Entity]string{}
	layers := map[entities.Entity]string{}
	tags := map[entities.Entity][]string{}

	for _, layer := range doc.Layers {
		for _, obj := range layer.Objects {
			if obj.Prefab != "prop" {
				continue
			}
			node := scene3d.NewNode(obj.ID)
			node.Local.Pos = math3d.Vec3{X: obj.X, Y: obj.Y, Z: obj.PosZ}
			if err := sc3d.Root().AddChild(node); err != nil {
				panic(err)
			}
			e := world.Spawn()
			entities.Set(world, e, Transform3D{X: obj.X, Y: obj.Y, Z: obj.PosZ})
			names[e] = obj.ID
			layers[e] = layer.Name
			tags[e] = []string{"prop"}
		}
	}

	if _, err := mcp.Attach(cx, mcp.Config{
		Scene:       sc,
		World:       world,
		EntityName:  func(e entities.Entity) string { return names[e] },
		EntityLayer: func(e entities.Entity) string { return layers[e] },
		EntityTags:  func(e entities.Entity) []string { return tags[e] },
	}); err != nil {
		panic(err)
	}
	return core.View{}
}
