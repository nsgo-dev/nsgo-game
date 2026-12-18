package sceneformat_test

import (
	"bytes"
	"fmt"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const room = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: cave
layers:
  - name: props
    objects:
      - id: chest
        x: 120
        "y": 64
        sprite:
          atlas: props
          frame: chest
      - id: door
        x: 200
        "y": 64
        sprite:
          atlas: props
          frame: door
`

// Parse reads a scene file and refuses unknown fields; Encode writes it back in a fixed form, so loading and saving a scene leaves it unchanged.
func ExampleParse() {
	doc, err := sceneformat.Parse([]byte(room))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.Name, len(doc.Layers[0].Objects))
	out, err := sceneformat.Encode(doc)
	fmt.Println(err, bytes.Equal(out, []byte(room)))

	_, err = sceneformat.Parse([]byte("version: 1\nname: cave\ncolour: red\n"))
	fmt.Println(err != nil)
	// Output:
	// cave 2
	// <nil> true
	// true
}

// Build turns a parsed scene into sprites ready to draw, resolving each sprite's atlas through an AssetResolver such as an AtlasMap.
func ExampleBuild() {
	doc, _ := sceneformat.Parse([]byte(room))
	props, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:props.png"}, []byte(`{"frames": {
		"chest": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}},
		"door": {"frame": {"x": 16, "y": 0, "w": 16, "h": 32}, "sourceSize": {"w": 16, "h": 32}}
	}, "meta": {"scale": "1"}}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"props": props})
	if err != nil {
		fmt.Println(err)
		return
	}
	door := built.Object("door")
	fmt.Println(door.Layer, door.Sprite.X, door.Sprite.Y, door.Sprite.Frame.H)
	// Output:
	// props 200 64 32
}

// A scene file connects a button's pressed event to a door's open handler; the game registers what the components do once, and Connect wires every connection the file declares.
func ExampleConnect() {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "button",
		Events: []sceneformat.Event{{Name: "pressed", Doc: "The player pressed the button."}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Handlers: []sceneformat.Handler{{
			Name:   "open",
			Params: []sceneformat.Field{{Name: "speed", Kind: sceneformat.FieldFloat, Default: 1.0}},
			Func: func(c sceneformat.Call) {
				fmt.Printf("%s opens %s at speed %v\n", c.Source.ID, c.Target.ID, c.Args["speed"])
			},
		}},
	})

	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: props
    objects:
      - {id: button, components: {button: {}}}
      - {id: door, components: {door: {}}}
connections:
  - {from: button, event: pressed, to: door, handler: open, args: {speed: 2}}
`), sceneformat.ParseOptions{File: "hall.scene.yaml", Components: reg})
	if err != nil {
		fmt.Println(err)
		return
	}
	signals, err := sceneformat.Connect(doc, reg, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The game's input code emits the event when the player presses the button.
	fmt.Println(signals.Emit("button", "pressed", nil))

	_, err = sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: props
    objects:
      - {id: button, components: {button: {}}}
      - {id: door, components: {door: {}}}
connections:
  - {from: button, event: pressed, to: door, handler: opne}
`), sceneformat.ParseOptions{File: "hall.scene.yaml", Components: reg})
	fmt.Println(err)
	// Output:
	// button opens door at speed 2
	// <nil>
	// hall.scene.yaml:8:55: sceneformat: connection 0 ("button" pressed -> "door" opne): no registered component of object "door" declares handler "opne" (it has: door.open)
}

// SpawnConnected spawns a scene's objects as entities and connects them; events enqueued during an update step run when the step flushes them, in order, and the handlers see the entities at both ends.
func ExampleSpawnConnected() {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "button",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(c sceneformat.Call) {
				fmt.Printf("%s opens %s (entity %v), press %v\n", c.Source.ID, c.Target.ID, c.TargetEntity.Index(), c.Payload)
			},
		}},
	})
	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: props
    objects:
      - {id: button, components: {button: {}}}
      - {id: door, components: {door: {}}}
connections:
  - {from: button, event: pressed, to: door, handler: open}
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		fmt.Println(err)
		return
	}
	world := entities.NewWorld()
	spawned, signals, err := sceneformat.SpawnConnected(doc, world, reg, nil)
	if err != nil {
		fmt.Println(err)
		return
	}

	// During the step, the game's input code enqueues the presses instead of running the handlers at once.
	_ = signals.EnqueueEntity(spawned["button"], "pressed", 1)
	_ = signals.EnqueueEntity(spawned["button"], "pressed", 2)
	fmt.Println("pending:", signals.Pending())
	// At the end of the step, such as at the end of gameloop.Loop's Update, the queue runs.
	fmt.Println(signals.Flush())
	// Output:
	// pending: 2
	// button opens door (entity 1), press 1
	// button opens door (entity 1), press 2
	// <nil>
}

// SpawnEntitiesWith validates a scene's components against a registry, resolves defaults, and runs each registered ComponentType.Spawn factory to attach typed ECS components to the spawned entities.
func ExampleSpawnEntitiesWith() {
	type Health struct {
		HP, Max int
	}
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "health",
		Fields: []sceneformat.Field{
			{Name: "hp", Kind: sceneformat.FieldInt, Default: 10},
			{Name: "max", Kind: sceneformat.FieldInt, Default: 10},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			entities.Set(w, e, Health{HP: fields["hp"].(int), Max: fields["max"].(int)})
			return nil
		},
	})
	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: actors
    objects:
      - id: hero
        components:
          health:
            hp: 7
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		fmt.Println(err)
		return
	}
	world := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntitiesWith(doc, world, sceneformat.SpawnOptions{Components: reg})
	if err != nil {
		fmt.Println(err)
		return
	}
	h, _ := entities.Get[Health](world, spawned["hero"])
	fmt.Println(h.HP, h.Max)
	// Output:
	// 7 10
}

// A layered tilemap places the tiles of a YAML tileset in named tile layers. FSAssets reads the tileset from the project's files, and Build makes the layer a tilemap.Tilemap that answers collision queries.
func ExampleFSAssets() {
	project := fstest.MapFS{
		"tilesets/cave.tileset.yaml": {Data: []byte("version: 1\ntileWidth: 16\ntileHeight: 16\nimage: tiles/cave.png\ncolumns: 2\ntileCount: 2\ntiles:\n  - id: 0\n    solid: true\n")},
		"level.scene.yaml": {Data: []byte(`version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 3
      height: 1
      tilesetFile: tilesets/cave.tileset.yaml
      tileLayers:
        - name: floor
          rows:
            - 0 1h 0
`)},
	}
	assets := sceneformat.FSAssets{FS: project}
	doc, err := assets.Scene("level.scene.yaml")
	if err != nil {
		fmt.Println(err)
		return
	}
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		fmt.Println(err)
		return
	}
	m := built.Layer("ground").Map
	fmt.Println(m.Layers[0].Name, m.FlagsAt(0, 0) == tilemap.TileSolid, m.FlagsAt(1, 0))
	hit, _ := m.Raycast(core.Point{X: 24, Y: 8}, core.Point{X: 60, Y: 8}, tilemap.TileSolid)
	fmt.Println(hit.Col, hit.Point)
	// Output:
	// floor true 0
	// 2 {32 8}
}

// Merge combines two component registries in an all-or-nothing step, refusing any colliding component name.
func ExampleComponentRegistry_Merge() {
	game := sceneformat.NewComponentRegistry()
	game.MustRegister(sceneformat.ComponentType{
		Name:   "health",
		Fields: []sceneformat.Field{{Name: "hp", Kind: sceneformat.FieldInt, Default: 10}},
	})
	plugin := sceneformat.NewComponentRegistry()
	plugin.MustRegister(sceneformat.ComponentType{
		Name:   "hitbox",
		Fields: []sceneformat.Field{{Name: "bounds", Kind: sceneformat.FieldRect}},
	})

	fmt.Println(game.Merge(plugin))
	fmt.Println(game.Names())
	// Output:
	// <nil>
	// [health hitbox]
}

// JSONSchema returns a draft-07 JSON Schema for a scene object's components map in ascending component name order.
func ExampleComponentRegistry_JSONSchema() {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "hitbox",
		Fields: []sceneformat.Field{{Name: "bounds", Kind: sceneformat.FieldRect}},
	})
	s := reg.JSONSchema()
	fmt.Println(s.Validate(map[string]any{
		"hitbox": map[string]any{"bounds": map[string]any{"x": 0, "y": 0, "width": 16, "height": 16}},
	}))
	fmt.Println(s.Validate(map[string]any{
		"hitbox": map[string]any{"bounds": "not-a-rect"},
	}) != nil)
	// Output:
	// <nil>
	// true
}

// A level scene's built-in timer spawns an enemy scene file into the running BuiltScene at runtime via Instantiate, wires its internal connections and ECS components, and frees it with Free when it dies.
func ExampleBuiltScene_Instantiate() {
	type HP struct{ Value int }

	world := entities.NewWorld()
	reg := sceneformat.NewComponentRegistry()
	_ = sceneformat.RegisterTimerComponent(reg)

	var built *sceneformat.BuiltScene
	var sig *sceneformat.Signals
	var enemyDoc *sceneformat.SceneDoc
	var spawnedIDs []string

	reg.MustRegister(sceneformat.ComponentType{
		Name: "spawner",
		Handlers: []sceneformat.Handler{{
			Name: "spawn",
			Func: func(c sceneformat.Call) {
				inst, err := built.Instantiate(enemyDoc, nil, sceneformat.InstanceOptions{
					Layer:      "actors",
					X:          float32(len(spawnedIDs)+1) * 32,
					Y:          64,
					Source:     "prefabs/goblin.scene.yaml",
					World:      world,
					Signals:    sig,
					Components: reg,
				})
				if err != nil {
					fmt.Println("spawn error:", err)
					return
				}
				spawnedIDs = append(spawnedIDs, inst.Prefix)
				fmt.Println("spawned", inst.Prefix)
			},
		}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "enemy",
		Fields: []sceneformat.Field{{Name: "hp", Kind: sceneformat.FieldInt, Default: 2}},
		Events: []sceneformat.Event{{Name: "hit"}, {Name: "died"}},
		Handlers: []sceneformat.Handler{{
			Name: "hurt",
			Func: func(c sceneformat.Call) {
				hp, ok := entities.Get[HP](world, c.TargetEntity)
				if !ok {
					return
				}
				hp.Value--
				entities.Set(world, c.TargetEntity, hp)
				if hp.Value <= 0 {
					_ = c.Signals.Emit(c.Target.ID, "enemy.died", nil)
				}
			},
		}},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			entities.Set(w, e, HP{Value: fields["hp"].(int)})
			return nil
		},
	})

	levelDoc, _ := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: actors
    objects:
      - id: wave_spawner
        components:
          timer: {seconds: 1, autostart: true}
          spawner: {}
      - {id: dummy, components: {enemy: {hp: 1}}}
connections:
  - {from: wave_spawner, event: timer.timeout, to: wave_spawner, handler: spawner.spawn}
`), sceneformat.ParseOptions{Components: reg})

	enemyDoc, _ = sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: p
    objects:
      - id: body
        components:
          enemy: {hp: 2}
connections:
  - {from: body, event: enemy.hit, to: body, handler: enemy.hurt}
`), sceneformat.ParseOptions{Components: reg})

	built, _ = sceneformat.Build(levelDoc, nil)
	_, sig, _ = sceneformat.SpawnConnected(built.Doc, world, reg, built)
	built.Signals = sig

	// Free each enemy root as soon as its body emits enemy.died.
	stop, _ := sig.Listen("", "enemy.died", func(c sceneformat.Call) {
		if body := built.Object(c.Source.ID); body != nil && body.Parent != nil {
			rootID := body.Parent.ID
			built.Free(rootID)
			fmt.Println("freed", rootID)
		}
	}, sceneformat.ListenOptions{})
	defer stop()

	// Step the timer once to spawn goblin#1, hit it twice so it dies and frees itself.
	_ = sig.Update(time.Second)
	_ = sig.Flush()
	_ = sig.Emit("goblin#1/body", "enemy.hit", nil)
	_ = sig.Emit("goblin#1/body", "enemy.hit", nil)
	fmt.Println("alive:", built.Object("goblin#1") != nil)
	// Output:
	// spawned goblin#1
	// freed goblin#1
	// alive: false
}
