package main

import (
	_ "embed"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

//go:embed scenes/gap.scene.yaml
var gapSceneYAML []byte

//go:embed replays/stuck_jump.replay.yaml
var stuckJumpReplayYAML []byte

// Pos stores a 2D entity position readable over MCP.
type Pos struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

func main() {
	nsgo.Run(Root)
}

// Root boots the starter gap level with a buggy weak jump velocity so the recorded replay falls short.
func Root(cx *core.Scope) core.Node {
	doc, err := sceneformat.Parse(gapSceneYAML)
	if err != nil {
		panic(err)
	}
	rec, err := replay.Decode(stuckJumpReplayYAML)
	if err != nil {
		panic(err)
	}

	cam := &tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180}
	sc := scene.NewScene(cam)
	sc.AddLayer(scene.NewLayer("terrain", scene.SpaceWorld, 0))
	sc.AddLayer(scene.NewLayer("actors", scene.SpaceWorld, 10))

	world := entities.NewWorld()
	world.Attach(cx)
	if err := entities.RegisterCodec[Pos](world, "position"); err != nil {
		panic(err)
	}

	var (
		spawnX    float32 = 32
		spawnY    float32 = 128
		goalX     float32 = 200
		goalY     float32 = 128
		platforms []*physics.MovingPlatform
	)
	for _, layer := range doc.Layers {
		for _, obj := range layer.Objects {
			switch obj.ID {
			case "player_spawn":
				spawnX, spawnY = obj.X, obj.Y
			case "goal":
				goalX, goalY = obj.X, obj.Y
			default:
				if obj.Prefab == "platform" {
					w := propFloat(obj.Properties, "width", 64)
					h := propFloat(obj.Properties, "height", 16)
					platforms = append(platforms, &physics.MovingPlatform{
						Body: physics.NewBoxBody(obj.X, obj.Y, w, h),
					})
				}
			}
		}
	}

	player := world.Spawn()
	entities.Set(world, player, Pos{X: spawnX, Y: spawnY})
	goal := world.Spawn()
	entities.Set(world, goal, Pos{X: goalX, Y: goalY})

	names := map[entities.Entity]string{
		player: "player",
		goal:   "goal",
	}
	layers := map[entities.Entity]string{
		player: "actors",
		goal:   "actors",
	}

	// BUG: JumpSpeed is far too weak to clear the 48-point gap when replaying stuck_jump.
	jumpCfg := platformer.DefaultConfig()
	jumpCfg.JumpSpeed = 80

	newBodyCtrl := func() (*physics.CharacterBody, *platformer.Controller) {
		b := physics.NewCharacterBody(physics.NewBoxBody(spawnX, spawnY, 12, 16))
		c, err := platformer.NewController(b, jumpCfg)
		if err != nil {
			panic(err)
		}
		return b, c
	}
	body, ctrl := newBodyCtrl()

	actions := input.NewActions()
	actions.Bind("left", input.Key("ArrowLeft"))
	actions.Bind("right", input.Key("ArrowRight"))
	actions.Bind("jump", input.Key("Space"))
	actions.BindAxis("move", "left", "right")

	var rc *mcp.ReplayController
	stepSim := func(dt time.Duration) {
		rc.Step()
		in := platformer.Input{
			Move:        float32(rc.Axis("move")),
			JumpPressed: rc.JustPressed("jump"),
			JumpHeld:    rc.Pressed("jump"),
		}
		ctrl.Step(in, nil, nil, platforms, dt)
		b := body.Body.Shape.Bounds()
		if p, ok := entities.Get[Pos](world, player); ok {
			p.X = b.X
			p.Y = b.Y
		}
	}

	rc = mcp.NewReplayController(mcp.ReplayConfig{
		Source:   actions,
		Actions:  []string{"left", "right", "jump"},
		Axes:     []string{"move"},
		StepRate: 60,
		StepFunc: stepSim,
		ResetFunc: func(uint64) error {
			body, ctrl = newBodyCtrl()
			if p, ok := entities.Get[Pos](world, player); ok {
				p.X = spawnX
				p.Y = spawnY
			}
			return nil
		},
	})
	if err := rc.SaveRecording("stuck_jump", rec); err != nil {
		panic(err)
	}

	loop := &gameloop.Loop{
		Rate:   60,
		Update: stepSim,
		Draw:   func(float64) {},
	}
	loop.Run(cx)

	if _, err := mcp.Attach(cx, mcp.Config{
		Scene:       sc,
		World:       world,
		EntityName:  func(e entities.Entity) string { return names[e] },
		EntityLayer: func(e entities.Entity) string { return layers[e] },
		Actions:     actions,
		Replay:      rc,
		Loop:        loop,
	}); err != nil {
		panic(err)
	}
	return core.View{}
}

func propFloat(m map[string]any, key string, fallback float32) float32 {
	if m == nil {
		return fallback
	}
	switch v := m[key].(type) {
	case int:
		return float32(v)
	case float64:
		return float32(v)
	default:
		return fallback
	}
}
