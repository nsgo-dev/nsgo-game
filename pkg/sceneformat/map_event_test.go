package sceneformat_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

func makeChestAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"chest_closed": {Name: "chest_closed"},
			"chest_open":   {Name: "chest_open"},
			"hero":         {Name: "hero"},
		},
	}
}

type testActionInput struct {
	pressed     map[string]bool
	justPressed map[string]bool
}

func (i *testActionInput) Pressed(name string) bool     { return i.pressed[name] }
func (i *testActionInput) JustPressed(name string) bool { return i.justPressed[name] }
func (i *testActionInput) JustReleased(string) bool     { return false }
func (i *testActionInput) Axis(string) float64          { return 0 }

func TestMapEventComponentSchemaAndTriggers(t *testing.T) {
	sceneYAML := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: player
        x: 16
        y: 32
        groups: [player]
        sprite:
          atlas: town
          frame: hero
        components:
          tile_movement:
            version: 1
            tileSize: 16
            speed: 8
            axis: move
      - id: intro
        x: 0
        y: 0
        components:
          map_event:
            version: 1
            pages:
              - when:
                  switches:
                    intro_done: false
                trigger: autorun
                commands:
                  - say: {text: intro.welcome}
                  - wait: {seconds: 0.1}
                  - set: {name: intro_done, value: true}
              - when:
                  switches:
                    intro_done: true
                trigger: action
      - id: chest
        x: 16
        y: 16
        sprite:
          atlas: town
          frame: chest_closed
        components:
          map_event:
            version: 1
            pages:
              - when:
                  self:
                    opened: false
                trigger: action
                sprite: chest_closed
                commands:
                  - say: {text: chest.found_potion}
                  - give: {item: potion, count: 1}
                  - self: {name: opened, value: true}
              - when:
                  self:
                    opened: true
                trigger: action
                sprite: chest_open
      - id: exit_tile
        x: 48
        y: 32
        components:
          map_event:
            version: 1
            pages:
              - trigger: touch
                commands:
                  - transfer: {map: field, at: [1, 6], facing: right}
      - id: clock
        x: 0
        y: 0
        components:
          map_event:
            version: 1
            pages:
              - when:
                  switches:
                    stop_clock: false
                trigger: parallel
                commands:
                  - wait: {seconds: 0.05}
                  - set: {name: ticks, expr: "ticks + 1"}
              - when:
                  switches:
                    stop_clock: true
                trigger: action
`)

	reg := sceneformat.MapEventComponentRegistry()
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(sceneYAML, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	varsDoc, err := flow.ParseVars([]byte(`version: 1
vars:
  - name: intro_done
    kind: bool
  - name: stop_clock
    kind: bool
  - name: ticks
    kind: int
`))
	if err != nil {
		t.Fatal(err)
	}
	vars, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}

	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"town": makeChestAtlas()})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Vars = vars
	var said []string
	var items []string
	var transfers []string
	built.EventCallbacks = sceneformat.MapEventCallbacks{
		OnSay: func(id string, c flow.SayCommand) bool {
			said = append(said, id+":"+c.Text)
			return true
		},
		OnGive: func(id string, c flow.ItemCommand) error {
			items = append(items, c.Item)
			return nil
		},
		OnTransfer: func(id string, c flow.TransferCommand) error {
			transfers = append(transfers, c.Map)
			return nil
		},
	}
	inp := &testActionInput{pressed: map[string]bool{}, justPressed: map[string]bool{}}
	built.Input = inp

	// Step 1: autorun starts and blocks player movement; parallel ticks once.
	inp.pressed["move_right"] = true
	built.Step(50 * time.Millisecond)
	if !built.IsMapEventBlocking() {
		t.Fatal("expected autorun to block during wait")
	}
	if built.Object("player").Doc.X != 16 {
		t.Fatalf("player moved while autorun blocked: X=%v", built.Object("player").Doc.X)
	}

	// Step 2: autorun finishes, unblocks, parallel increments ticks.
	inp.pressed["move_right"] = false
	built.Step(60 * time.Millisecond)
	if built.IsMapEventBlocking() {
		t.Fatal("expected autorun to finish")
	}
	if done, _ := vars.Bool("intro_done"); !done {
		t.Fatal("expected intro_done = true")
	}
	if ticks, _ := vars.Int("ticks"); ticks < 1 {
		t.Fatalf("expected parallel ticks >= 1, got %d", ticks)
	}

	// Step 3: face up (toward chest at 16,16 from 16,32) and press action.
	inp.pressed["move_up"] = true
	built.Step(16 * time.Millisecond) // player faces up and starts stepping toward (16,16)
	inp.pressed["move_up"] = false
	inp.justPressed["action"] = true
	built.Step(16 * time.Millisecond)
	inp.justPressed["action"] = false
	// On next step chest already finished -> sprite switches to chest_open!
	built.Step(16 * time.Millisecond)
	if got := built.Object("chest").Doc.Sprite.Frame; got != "chest_open" {
		t.Fatalf("chest sprite frame = %q, want chest_open", got)
	}
	if !slices.Equal(items, []string{"potion"}) {
		t.Fatalf("items = %v, want [potion]", items)
	}

	// Press action on opened chest again: page 1 has no give command -> potion still only given once!
	inp.justPressed["action"] = true
	built.Step(16 * time.Millisecond)
	inp.justPressed["action"] = false
	if len(items) != 1 {
		t.Fatalf("opened chest gave again: %v", items)
	}

	// Step 4: touch trigger on exit_tile at (48, 32) — edge-triggered on enter.
	built.Object("player").Doc.X = 48
	built.Object("player").Doc.Y = 32
	built.Object("player").Sync()
	built.Step(16 * time.Millisecond)
	if !slices.Equal(transfers, []string{"field"}) {
		t.Fatalf("transfers = %v, want [field]", transfers)
	}
	// Standing still on exit_tile does NOT re-trigger.
	built.Step(16 * time.Millisecond)
	if len(transfers) != 1 {
		t.Fatalf("touch re-triggered while standing: %v", transfers)
	}
	// Leaving and re-entering triggers again.
	built.Object("player").Doc.X = 16
	built.Object("player").Doc.Y = 32
	built.Object("player").Sync()
	built.Step(16 * time.Millisecond)
	built.Object("player").Doc.X = 48
	built.Object("player").Doc.Y = 32
	built.Object("player").Sync()
	built.Step(16 * time.Millisecond)
	if len(transfers) != 2 {
		t.Fatalf("expected re-trigger after re-enter, got %v", transfers)
	}

	_ = vars.SetBool("stop_clock", true)
	built.Step(16 * time.Millisecond)
	_ = said
}

func TestMapEventMoveRouteWithTileMovementAndSnapshot(t *testing.T) {
	sceneYAML := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: npc
        x: 0
        y: 0
        components:
          tile_movement:
            version: 1
            tileSize: 16
            speed: 4
            axis: npc_axis
          map_event:
            version: 1
            pages:
              - trigger: action
                commands:
                  - move:
                      route: [right, right, down]
                      wait: true
                  - self: {name: arrived, value: true}
`)
	reg := sceneformat.MapEventComponentRegistry()
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(sceneYAML, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	vars, _ := flow.NewVars(nil)
	built.Vars = vars

	sigs, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	built.Signals = sigs
	var arrivals int
	_, _ = sigs.Listen("npc", "tile_movement.arrived", func(sceneformat.Call) { arrivals++ }, sceneformat.ListenOptions{})

	if err := built.TriggerMapEvent("npc"); err != nil {
		t.Fatalf("TriggerMapEvent: %v", err)
	}

	// Step halfway through the 3-cell route (speed=4 tiles/sec -> 250ms per cell, 750ms total).
	for range 20 {
		built.Step(20 * time.Millisecond) // 400ms total
	}
	st, ok := built.MapEventState("npc")
	if !ok || !st.Running || st.Waiting != flow.WaitMove {
		t.Fatalf("mid-move state = %+v, ok=%v", st, ok)
	}

	// Snapshot mid-move route + tile_movement, serialize to YAML & JSON, restore into a fresh scene!
	snap := built.Snapshot()
	varSnap := vars.Snapshot()
	rawYAML, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var snap2 sceneformat.ControllerSnapshot
	if err := yaml.Unmarshal(rawYAML, &snap2); err != nil {
		t.Fatal(err)
	}
	rawJSON, err := json.Marshal(snap2)
	if err != nil {
		t.Fatal(err)
	}
	var snap3 sceneformat.ControllerSnapshot
	if err := json.Unmarshal(rawJSON, &snap3); err != nil {
		t.Fatal(err)
	}

	built2, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	vars2, _ := flow.NewVars(nil)
	_ = vars2.Restore(varSnap)
	built2.Vars = vars2
	if err := built2.Restore(snap3); err != nil {
		t.Fatalf("Restore mid-move: %v", err)
	}

	for range 30 {
		built2.Step(20 * time.Millisecond)
		if st2, _ := built2.MapEventState("npc"); !st2.Running {
			break
		}
	}
	st2, _ := built2.MapEventState("npc")
	if st2.Running {
		t.Fatalf("restored move route did not complete: %+v", st2)
	}
	npc := built2.Object("npc").Doc
	if npc.X != 32 || npc.Y != 16 {
		t.Fatalf("npc final pos = (%v, %v), want (32, 16)", npc.X, npc.Y)
	}
	if !vars2.Self("npc").Bool("arrived") {
		t.Fatal("expected self.arrived = true after move route finished")
	}
	if arrivals == 0 {
		t.Fatal("expected tile_movement.arrived signals during route")
	}
}

func TestMapEventSourceFileAndInvalidRefused(t *testing.T) {
	sceneYAML := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: sign
        components:
          map_event:
            version: 1
            source: events/sign.event.yaml
`)
	reg := sceneformat.MapEventComponentRegistry()
	doc, err := sceneformat.ParseWith(sceneYAML, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"events/sign.event.yaml": {Data: []byte("version: 1\npages:\n  - trigger: action\n    commands:\n      - say: {text: sign.town}\n")},
	}
	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build with source: %v", err)
	}
	var said string
	built.EventCallbacks = sceneformat.MapEventCallbacks{
		OnSay: func(_ string, c flow.SayCommand) bool {
			said = c.Text
			return true
		},
	}
	if err := built.TriggerMapEvent("sign"); err != nil {
		t.Fatal(err)
	}
	built.Step(16 * time.Millisecond)
	if said != "sign.town" {
		t.Fatalf("said = %q, want sign.town", said)
	}

	// Unknown command inside inline map_event component refused at ParseWith.
	badScene := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: bad
        components:
          map_event:
            version: 1
            pages:
              - trigger: action
                commands:
                  - unknown_cmd: {}
`)
	if _, err := sceneformat.ParseWith(badScene, sceneformat.ParseOptions{Components: reg}); err == nil {
		t.Fatal("expected unknown command inside map_event component to be refused")
	}
}

type failOnReadAssets struct{}

func (failOnReadAssets) Atlas(string) (*sprite.Atlas, error) { return nil, errors.New("no atlas") }
func (failOnReadAssets) ReadFile(p string) ([]byte, error) {
	return nil, errors.New("unexpected ReadFile for " + p)
}

func TestMapEventSourcePathConfinement(t *testing.T) {
	reg := sceneformat.MapEventComponentRegistry()
	for _, badSource := range []string{"../escape.event.yaml", "/etc/passwd", "events//bad.yaml"} {
		sceneYAML := []byte("version: 1\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        components:\n          map_event:\n            version: 1\n            source: " + badSource + "\n")
		doc, err := sceneformat.ParseWith(sceneYAML, sceneformat.ParseOptions{Components: reg})
		if err != nil {
			t.Fatalf("ParseWith(%q): %v", badSource, err)
		}
		_, err = sceneformat.Build(doc, failOnReadAssets{})
		var ce *sceneformat.ComponentError
		if !errors.As(err, &ce) || ce.Field != "source" {
			t.Fatalf("Build(%q) err = %v, want *ComponentError on source", badSource, err)
		}
	}
}

func TestMapEventNonBlockingMoveAndMultiAutorun(t *testing.T) {
	sceneYAML := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: npc
        x: 0
        y: 0
        components:
          tile_movement:
            version: 1
            tileSize: 16
            speed: 4
            axis: npc_axis
          map_event:
            version: 1
            pages:
              - trigger: action
                commands:
                  - move: {route: [right], wait: false}
      - id: auto_a
        components:
          map_event:
            version: 1
            pages:
              - trigger: autorun
                commands:
                  - wait: {seconds: 0.05}
                  - self: {name: done, value: true}
              - when: {self: {done: true}}
                trigger: action
      - id: auto_b
        components:
          map_event:
            version: 1
            pages:
              - trigger: autorun
                commands:
                  - wait: {seconds: 0.15}
                  - self: {name: done, value: true}
              - when: {self: {done: true}}
                trigger: action
`)
	reg := sceneformat.MapEventComponentRegistry()
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(sceneYAML, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	built.Vars, _ = flow.NewVars(nil)

	// Non-blocking move (`wait: false`) must finish moving even though runner page ends immediately.
	if err := built.TriggerMapEvent("npc"); err != nil {
		t.Fatal(err)
	}
	// Also trigger both autorun events concurrently; blocking must hold until auto_b finishes.
	if err := built.TriggerMapEvent("auto_a"); err != nil {
		t.Fatal(err)
	}
	if err := built.TriggerMapEvent("auto_b"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		built.Step(20 * time.Millisecond)
	}
	if !built.IsMapEventBlocking() {
		t.Fatal("expected IsMapEventBlocking = true after auto_a finished while auto_b is still running")
	}
	for range 11 {
		built.Step(20 * time.Millisecond)
	}
	if npc := built.Object("npc").Doc; npc.X != 16 || npc.Y != 0 {
		t.Fatalf("non-blocking move pos = (%v, %v), want (16, 0)", npc.X, npc.Y)
	}
	if built.IsMapEventBlocking() {
		t.Fatal("expected IsMapEventBlocking = false after both autoruns finished")
	}
}
