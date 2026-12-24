package sceneformat_test

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

func allBuiltinRegistry(t *testing.T) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.PhysicsComponentRegistry()
	if err := sceneformat.RegisterNavRegion2DComponent(reg); err != nil {
		t.Fatalf("RegisterNavRegion2DComponent: %v", err)
	}
	if err := sceneformat.RegisterBehaviorComponents(reg); err != nil {
		t.Fatalf("RegisterBehaviorComponents: %v", err)
	}
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatalf("RegisterInputBehaviorComponents: %v", err)
	}
	return reg
}

func TestControllerComponentSchemasAndRegistry(t *testing.T) {
	reg := sceneformat.InputBehaviorComponentRegistry()
	want := []string{
		sceneformat.PlatformComponentName,
		sceneformat.EightDirectionComponentName,
		sceneformat.TileMovementComponentName,
		sceneformat.CarComponentName,
		sceneformat.DragDropComponentName,
		sceneformat.TurretComponentName,
		sceneformat.LineOfSightComponentName,
		sceneformat.PathAgentComponentName,
	}
	if got := sceneformat.InputBehaviorComponentNames(); !slices.Equal(got, want) {
		t.Fatalf("InputBehaviorComponentNames() = %v, want %v", got, want)
	}
	for _, name := range want {
		if !sceneformat.IsInputBehaviorComponent(name) {
			t.Errorf("IsInputBehaviorComponent(%q) = false, want true", name)
		}
		if _, ok := reg.Lookup(name); !ok {
			t.Errorf("InputBehaviorComponentRegistry missing %q", name)
		}
	}
	if sceneformat.IsInputBehaviorComponent("not_a_controller") {
		t.Error("IsInputBehaviorComponent(not_a_controller) = true, want false")
	}
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	comps := s.Definitions["Components"]
	if comps == nil {
		t.Fatal("SceneSchema(nil) missing Components definition")
	}
	for _, name := range want {
		if comps.Property(name) == nil {
			t.Errorf("SceneSchema(nil) missing controller component %q", name)
		}
	}
}

func TestPlatformMatchesPlatformerControllerStepForStep(t *testing.T) {
	cfgRaw, err := os.ReadFile(filepath.Join("testdata", "player.platformer.yaml"))
	if err != nil {
		t.Fatalf("ReadFile player.platformer.yaml: %v", err)
	}
	cfg, err := platformer.ParseConfig(cfgRaw)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	// Build a scene with floor (y=120..136) and right wall (x=120..136, y=20..120),
	// and a player box 12x16 centered at (32, 112) => box top-left (26, 104).
	sceneYAML := `
version: 1
name: Platformer Parity
virtualWidth: 320
virtualHeight: 180
layers:
  - name: world
    objects:
      - id: floor
        x: 60
        "y": 128
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 120, height: 16}
      - id: right_wall
        x: 128
        "y": 70
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 16, height: 100}
      - id: player
        x: 32
        "y": 112
        components:
          body2d: {version: 1, kind: kinematic}
          collider2d: {version: 1, shape: box, width: 12, height: 16}
          platform: {version: 1, config: player.platformer.yaml, left: move_left, right: move_right, jump: jump}
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fsys := fstest.MapFS{
		"player.platformer.yaml": {Data: cfgRaw},
	}
	assets := sceneformat.FSAssets{FS: fsys}
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, assets)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	reg := allBuiltinRegistry(t)
	sigs, err := sceneformat.Connect(doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sigs

	var jumpedEvents []sceneformat.PlatformJumpedEvent
	var landedEvents []sceneformat.PlatformLandedEvent
	if _, err := sigs.Listen("player", "platform.jumped", func(c sceneformat.Call) {
		jumpedEvents = append(jumpedEvents, c.Payload.(sceneformat.PlatformJumpedEvent))
	}, sceneformat.ListenOptions{}); err != nil {
		t.Fatalf("Listen jumped: %v", err)
	}
	if _, err := sigs.Listen("player", "platform.landed", func(c sceneformat.Call) {
		landedEvents = append(landedEvents, c.Payload.(sceneformat.PlatformLandedEvent))
	}, sceneformat.ListenOptions{}); err != nil {
		t.Fatalf("Listen landed: %v", err)
	}

	// Build an identical standalone physics.World + platformer.Controller.
	refWorld := &physics.World{}
	refWorld.Add(&physics.Body{Tag: "floor", Shape: physics.BoxShape(physics.Box{X: 0, Y: 120, W: 120, H: 16})})
	refWorld.Add(&physics.Body{Tag: "right_wall", Shape: physics.BoxShape(physics.Box{X: 120, Y: 20, W: 16, H: 100})})
	refBody := &physics.Body{Tag: "player", Shape: physics.BoxShape(physics.Box{X: 26, Y: 104, W: 12, H: 16})}
	refWorld.Add(refBody)
	refCB := physics.NewCharacterBody(refBody)
	refCtl, err := platformer.NewController(refCB, cfg)
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}

	// Recorded input script covering: land -> run right -> short jump (variable jump cut) -> land ->
	// run to right wall -> jump against wall -> wall slide -> wall jump -> land.
	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Rate:       60,
		Actions:    []string{"move_left", "move_right", "jump"},
		TotalSteps: 180,
		Events: []replay.StepEvent{
			{Step: 2, Press: []int{1}},                      // move_right
			{Step: 10, Press: []int{2}},                     // jump press
			{Step: 15, Release: []int{2}},                   // release early -> jump cut
			{Step: 52, Press: []int{2}},                     // jump toward wall
			{Step: 68, Release: []int{2}},                   // fall/slide against wall
			{Step: 86, Press: []int{2}},                     // wall jump!
			{Step: 100, Release: []int{2}},                  // release jump
			{Step: 115, Release: []int{1}, Press: []int{0}}, // move_left
			{Step: 145, Release: []int{0}},                  // stop
		},
	}

	scenePlayer := replay.NewPlayer(rec)
	refPlayer := replay.NewPlayer(rec)
	built.Input = scenePlayer

	dt := time.Second / 60
	for step := range rec.TotalSteps {
		scenePlayer.Step()
		refPlayer.Step()

		ps.Step(dt)
		built.Step(dt)

		var move float32
		if refPlayer.Pressed("move_left") {
			move -= 1
		}
		if refPlayer.Pressed("move_right") {
			move += 1
		}
		refRes := refCtl.StepWorld(platformer.Input{
			Move:        move,
			JumpPressed: refPlayer.JustPressed("jump"),
			JumpHeld:    refPlayer.Pressed("jump"),
		}, refWorld, nil, nil, dt)

		gotBody := ps.Bodies2D["player"]
		gotSt, ok := built.PlatformState("player")
		if !ok {
			t.Fatalf("step %d: PlatformState missing", step)
		}
		refCX, refCY := refBody.Shape.Bounds().Center()
		gotObj := built.Object("player").Doc

		if gotObj.X != refCX || gotObj.Y != refCY {
			t.Fatalf("step %d: pos=(%v, %v), want (%v, %v)", step, gotObj.X, gotObj.Y, refCX, refCY)
		}
		if gotBody.VX != refBody.VX || gotBody.VY != refBody.VY {
			t.Fatalf("step %d: vel=(%v, %v), want (%v, %v)", step, gotBody.VX, gotBody.VY, refBody.VX, refBody.VY)
		}
		if gotSt.Grounded != refCB.Grounded || gotSt.IsOnFloor != built.IsOnFloor("player") {
			t.Fatalf("step %d: grounded=%v, want %v", step, gotSt.Grounded, refCB.Grounded)
		}
		if gotSt.LastJump != refRes.Jump || gotSt.JumpCut != refRes.JumpCut || gotSt.WallSliding != refRes.WallSliding || gotSt.InputLocked != refRes.InputLocked {
			t.Fatalf("step %d: state=%+v, want jump=%v cut=%v slide=%v lock=%v",
				step, gotSt, refRes.Jump, refRes.JumpCut, refRes.WallSliding, refRes.InputLocked)
		}
	}

	if len(jumpedEvents) < 2 {
		t.Errorf("expected at least 2 platform.jumped events, got %d", len(jumpedEvents))
	}
	if len(landedEvents) < 1 {
		t.Errorf("expected at least 1 platform.landed event, got %d", len(landedEvents))
	}
}

func TestAllControllersRecordedInputTwoStepRates(t *testing.T) {
	t.Run("platform_two_rates", func(t *testing.T) {
		run := func(rate int) (float32, int, int) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: Plat
layers:
  - name: world
    objects:
      - id: floor
        x: 160
        "y": 140
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 320, height: 16}
      - id: p
        x: 32
        "y": 124
        components:
          platform: {version: 1, left: left, right: right, jump: jump}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sceneformat.BuildPhysics(built, nil, nil); err != nil {
				t.Fatal(err)
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			jumps, lands := 0, 0
			if _, err := sigs.Listen("p", "platform.jumped", func(sceneformat.Call) { jumps++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("p", "platform.landed", func(sceneformat.Call) { lands++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			scale := rate / 60
			rec := &replay.Recording{
				Version:    replay.FormatVersion,
				Rate:       rate,
				Actions:    []string{"right", "jump"},
				TotalSteps: 90 * scale,
				Events: []replay.StepEvent{
					{Step: 2 * scale, Press: []int{0}},
					{Step: 10 * scale, Press: []int{1}},
					{Step: 20 * scale, Release: []int{1}},
					{Step: 60 * scale, Release: []int{0}},
				},
			}
			pl := replay.NewPlayer(rec)
			built.Input = pl
			dt := time.Second / time.Duration(rate)
			for range rec.TotalSteps {
				pl.Step()
				built.Step(dt)
			}
			return built.Object("p").Doc.X, jumps, lands
		}

		x60, j60, l60 := run(60)
		x120, j120, l120 := run(120)
		if j60 != 1 || j120 != 1 || l60 < 1 || l120 < 1 {
			t.Fatalf("events mismatch: 60Hz=(j=%d,l=%d) 120Hz=(j=%d,l=%d)", j60, l60, j120, l120)
		}
		if !(math.Abs(float64(x60-x120)) <= 6.0) {
			t.Fatalf("platform travel diverged across step rates: 60Hz=%v 120Hz=%v", x60, x120)
		}
	})

	t.Run("eight_direction_two_rates", func(t *testing.T) {
		run := func(rate int) (float32, float32, float32, bool) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: EightDir
layers:
  - name: world
    objects:
      - id: mover
        x: 50
        "y": 50
        components:
          eight_direction: {version: 1, maxSpeed: 120, acceleration: 600, deceleration: 1000, directions: 8, setAngle: true, axis: move}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			scale := rate / 60
			rec := &replay.Recording{
				Version:    replay.FormatVersion,
				Rate:       rate,
				Axes:       []string{"move_x", "move_y"},
				TotalSteps: 60 * scale,
				Events: []replay.StepEvent{
					{Step: 0, Axes: []replay.AxisChange{{Index: 0, Value: 1}, {Index: 1, Value: 1}}},
					{Step: 30 * scale, Axes: []replay.AxisChange{{Index: 0, Value: 0}, {Index: 1, Value: 0}}},
				},
			}
			pl := replay.NewPlayer(rec)
			built.Input = pl
			dt := time.Second / time.Duration(rate)
			for range rec.TotalSteps {
				pl.Step()
				built.Step(dt)
			}
			od := built.Object("mover").Doc
			return od.X, od.Y, od.Rotation, built.IsMoving("mover")
		}
		x60, y60, r60, m60 := run(60)
		x120, y120, r120, m120 := run(120)
		if m60 || m120 {
			t.Fatalf("expected mover at rest after deceleration: 60Hz=%v 120Hz=%v", m60, m120)
		}
		if !(x60 > 50) || !(y60 > 50) {
			t.Fatalf("expected diagonal travel, got (%v, %v)", x60, y60)
		}
		if !(math.Abs(float64(x60-y60)) <= 0.05) || !(math.Abs(float64(x60-x120)) <= 2.0) {
			t.Fatalf("eight_direction diverged: 60Hz=(%v,%v,rot=%v) 120Hz=(%v,%v,rot=%v)", x60, y60, r60, x120, y120, r120)
		}
		if !(math.Abs(float64(r60)-math.Pi/4) <= 0.05) {
			t.Fatalf("setAngle rotation = %v, want ~pi/4", r60)
		}
	})

	t.Run("tile_movement_blocked_by_solid_two_rates", func(t *testing.T) {
		tilesetYAML := `version: 1
name: ground
tileWidth: 16
tileHeight: 16
columns: 2
tileCount: 2
image: tiles.png
tiles:
  - id: 0
    solid: false
  - id: 1
    solid: true
`
		sceneYAML := `
version: 2
name: TileMove
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 5
      height: 3
      tilesetFile: ground.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - 0 0 0 1 0
            - 0 0 0 1 0
            - 0 0 0 1 0
    objects:
      - id: walker
        x: 8
        "y": 24
        components:
          tile_movement: {version: 1, tileSize: 16, speed: 8, axis: move, tilemapLayer: ground}
`
		run := func(rate int) (int, int, float32, int) {
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatal(err)
			}
			assets := sceneformat.FSAssets{FS: fstest.MapFS{
				"ground.tileset.yaml": {Data: []byte(tilesetYAML)},
			}}
			built, err := sceneformat.Build(doc, assets)
			if err != nil {
				t.Fatal(err)
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			arrivals := 0
			if _, err := sigs.Listen("walker", "tile_movement.arrived", func(sceneformat.Call) { arrivals++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			scale := rate / 60
			rec := &replay.Recording{
				Version:    replay.FormatVersion,
				Rate:       rate,
				Actions:    []string{"move_right"},
				TotalSteps: 60 * scale,
				Events: []replay.StepEvent{
					{Step: 0, Press: []int{0}},
				},
			}
			pl := replay.NewPlayer(rec)
			built.Input = pl
			dt := time.Second / time.Duration(rate)
			for range rec.TotalSteps {
				pl.Step()
				built.Step(dt)
			}
			st, _ := built.TileMovementState("walker")
			return st.Col, st.Row, built.Object("walker").Doc.X, arrivals
		}
		c60, r60, x60, a60 := run(60)
		c120, r120, x120, a120 := run(120)
		// Starts at col 0, col 3 is solid (tile GID 2 => tile id 1 => solid: true), so it steps to col 1, then col 2, then stops blocked!
		if c60 != 2 || c120 != 2 || r60 != 1 || r120 != 1 || a60 != 2 || a120 != 2 || x60 != 40 || x120 != 40 {
			t.Fatalf("tile_movement mismatch: 60Hz=(col=%d,row=%d,x=%v,arr=%d) 120Hz=(col=%d,row=%d,x=%v,arr=%d)",
				c60, r60, x60, a60, c120, r120, x120, a120)
		}
	})

	t.Run("car_drift_and_two_rates", func(t *testing.T) {
		run := func(rate int, drift float64) (float32, float32, float32) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: Car
layers:
  - name: world
    objects:
      - id: car
        x: 20
        "y": 20
        components:
          car: {version: 1, maxSpeed: 200, acceleration: 300, steerSpeed: 180, drift: 0.2, axis: drive}
`))
			if err != nil {
				t.Fatal(err)
			}
			doc.Layers[0].Objects[0].Components["car"].(map[string]any)["drift"] = drift
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			scale := rate / 60
			rec := &replay.Recording{
				Version:    replay.FormatVersion,
				Rate:       rate,
				Axes:       []string{"drive_x", "drive_y"},
				TotalSteps: 60 * scale,
				Events: []replay.StepEvent{
					// Accelerate forward (-Y) straight for 0.3s, then steer right (+X) while accelerating.
					{Step: 0, Axes: []replay.AxisChange{{Index: 1, Value: -1}}},
					{Step: 18 * scale, Axes: []replay.AxisChange{{Index: 0, Value: 1}}},
				},
			}
			pl := replay.NewPlayer(rec)
			built.Input = pl
			dt := time.Second / time.Duration(rate)
			for range rec.TotalSteps {
				pl.Step()
				built.Step(dt)
			}
			od := built.Object("car").Doc
			return od.X, od.Y, od.Rotation
		}
		x60, y60, r60 := run(60, 0.2)
		x120, y120, r120 := run(120, 0.2)
		if !(x60 > 20) || !(y60 > 20) || !(r60 > 0) {
			t.Fatalf("expected car to move forward and turn clockwise (+Y): got (%v, %v, rot=%v)", x60, y60, r60)
		}
		if !(math.Abs(float64(x60-x120)) <= 4.0) || !(math.Abs(float64(y60-y120)) <= 4.0) || !(math.Abs(float64(r60-r120)) <= 0.1) {
			t.Fatalf("car diverged across step rates: 60Hz=(%v,%v,%v) 120Hz=(%v,%v,%v)", x60, y60, r60, x120, y120, r120)
		}
		// High drift retains more outward slide than zero drift.
		xGrip, _, _ := run(60, 0.0)
		xSlide, _, _ := run(60, 0.9)
		if !(math.Abs(float64(xGrip-xSlide)) >= 2.0) {
			t.Fatalf("expected drift to measurably affect trajectory: gripX=%v slideX=%v", xGrip, xSlide)
		}
	})

	t.Run("drag_drop_axes_and_two_rates", func(t *testing.T) {
		run := func(rate int) (float32, float32, float32, float32, int) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: DragDrop
layers:
  - name: world
    objects:
      - id: both_card
        x: 40
        "y": 40
        components:
          drag_drop: {version: 1, axes: both}
      - id: x_slider
        x: 100
        "y": 40
        components:
          drag_drop: {version: 1, axes: x}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			drops := 0
			if _, err := sigs.Listen("both_card", "drag_drop.dropped", func(sceneformat.Call) { drops++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("x_slider", "drag_drop.dropped", func(sceneformat.Call) { drops++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			dt := time.Second / time.Duration(rate)
			// Grab both_card at (42, 42), drag to (82, 92), drop.
			built.SetPointer(42, 42, true)
			built.Step(dt)
			if st, _ := built.DragDropState("both_card"); !st.Dragging {
				t.Fatal("both_card was not picked")
			}
			built.SetPointer(82, 92, true)
			built.Step(dt)
			built.SetPointer(82, 92, false)
			built.Step(dt)

			// Grab x_slider at (100, 40), drag to (140, 120), drop (Y must stay 40).
			built.SetPointer(100, 40, true)
			built.Step(dt)
			built.SetPointer(140, 120, true)
			built.Step(dt)
			built.SetPointer(140, 120, false)
			built.Step(dt)

			b := built.Object("both_card").Doc
			s := built.Object("x_slider").Doc
			return b.X, b.Y, s.X, s.Y, drops
		}
		bx60, by60, sx60, sy60, d60 := run(60)
		bx120, by120, sx120, sy120, d120 := run(120)
		if bx60 != 80 || by60 != 90 || sx60 != 140 || sy60 != 40 || d60 != 2 {
			t.Fatalf("drag_drop 60Hz = both(%v,%v) slider(%v,%v) drops=%d", bx60, by60, sx60, sy60, d60)
		}
		if bx60 != bx120 || by60 != by120 || sx60 != sx120 || sy60 != sy120 || d60 != d120 {
			t.Fatalf("drag_drop mismatch across step rates")
		}
	})

	t.Run("turret_groups_and_two_rates", func(t *testing.T) {
		run := func(rate int) (int, string) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: Turret
layers:
  - name: world
    objects:
      - id: turret
        x: 50
        "y": 50
        components:
          turret: {version: 1, range: 160, rotateSpeed: 360, fireRate: 2, targets: [enemies]}
      - id: neutral
        groups: [allies]
        x: 70
        "y": 50
      - id: enemy_near
        groups: [enemies]
        x: 50
        "y": 110
      - id: enemy_far
        groups: [enemies]
        x: 180
        "y": 50
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			var shots []sceneformat.TurretShootEvent
			if _, err := sigs.Listen("turret", "turret.shoot", func(c sceneformat.Call) {
				shots = append(shots, c.Payload.(sceneformat.TurretShootEvent))
			}, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			dt := time.Second / time.Duration(rate)
			// 1.25 seconds: turret rotates 90° in 0.25s, fires immediately at 0.25s, then at 0.75s, then 1.25s => 3 shots.
			steps := rate + rate/4 + 1
			for range steps {
				built.Step(dt)
			}
			st, _ := built.TurretState("turret")
			return len(shots), st.TargetID
		}
		s60, t60 := run(60)
		s120, t120 := run(120)
		if t60 != "enemy_near" || t120 != "enemy_near" {
			t.Fatalf("turret target = %q / %q, want enemy_near", t60, t120)
		}
		if s60 < 2 || s60 != s120 {
			t.Fatalf("turret shots mismatch: 60Hz=%d 120Hz=%d", s60, s120)
		}
	})

	t.Run("line_of_sight_physics_occlusion_and_two_rates", func(t *testing.T) {
		run := func(rate int) (int, int) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: LOS
layers:
  - name: world
    objects:
      - id: guard
        x: 20
        "y": 50
        components:
          collider2d: {version: 1, shape: box, width: 12, height: 12}
          line_of_sight: {version: 1, range: 200, coneOfView: 90, obstacles: solids, targets: [players]}
      - id: wall
        x: 80
        "y": 50
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 16, height: 60}
      - id: spy
        groups: [players]
        x: 140
        "y": 50
        components:
          collider2d: {version: 1, shape: box, width: 12, height: 12}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sceneformat.BuildPhysics(built, nil, nil); err != nil {
				t.Fatal(err)
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			seenCount, lostCount := 0, 0
			if _, err := sigs.Listen("guard", "line_of_sight.seen", func(sceneformat.Call) { seenCount++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := sigs.Listen("guard", "line_of_sight.lost", func(sceneformat.Call) { lostCount++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			dt := time.Second / time.Duration(rate)
			// Initially wall blocks guard -> spy.
			built.Step(dt)
			if built.HasTarget("guard") {
				t.Fatal("guard saw spy through wall")
			}

			// Move wall out of the way -> spy becomes seen.
			built.Object("wall").Doc.Y = 200
			built.Object("wall").Sync()
			built.Physics.Step(dt)
			// Sync static wall body too by rebuilding or moving directly.
			if wb := built.Physics.Bodies2D["wall"]; wb != nil {
				wb.Translate(0, 150)
			}
			built.Step(dt)
			if !built.HasTarget("guard") {
				t.Fatal("guard did not see spy after wall moved")
			}

			// Rotate guard 180 degrees away -> spy leaves sight cone -> lost.
			built.Object("guard").Doc.Rotation = float32(math.Pi)
			built.Step(dt)
			if built.HasTarget("guard") {
				t.Fatal("guard still saw spy outside sight cone")
			}
			return seenCount, lostCount
		}
		s60, l60 := run(60)
		s120, l120 := run(120)
		if s60 != 1 || l60 != 1 || s120 != 1 || l120 != 1 {
			t.Fatalf("LOS events: 60Hz=(seen=%d,lost=%d) 120Hz=(seen=%d,lost=%d)", s60, l60, s120, l120)
		}
	})

	t.Run("path_agent_navmesh_and_two_rates", func(t *testing.T) {
		run := func(rate int) (float32, float32, int) {
			doc, err := sceneformat.Parse([]byte(`
version: 1
name: PathAgent
layers:
  - name: world
    objects:
      - id: floor_nav
        x: 0
        "y": 0
        components:
          navregion2d:
            version: 1
            agentRadius: 2
            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: agent
        x: 20
        "y": 60
        components:
          path_agent: {version: 1, maxSpeed: 80, rotateObject: true}
`))
			if err != nil {
				t.Fatal(err)
			}
			built, err := sceneformat.Build(doc, nil)
			if err != nil {
				t.Fatal(err)
			}
			if built.NavMesh2D == nil {
				t.Fatal("expected NavMesh2D from navregion2d")
			}
			sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
			if err != nil {
				t.Fatal(err)
			}
			built.Signals = sigs
			arrived := 0
			if _, err := sigs.Listen("agent", "path_agent.arrived", func(sceneformat.Call) { arrived++ }, sceneformat.ListenOptions{}); err != nil {
				t.Fatal(err)
			}

			if !built.PathAgentMoveTo("agent", 140, 60) {
				t.Fatal("PathAgentMoveTo returned false")
			}
			dt := time.Second / time.Duration(rate)
			for range 3 * rate {
				built.Step(dt)
			}
			od := built.Object("agent").Doc
			return od.X, od.Y, arrived
		}
		x60, y60, a60 := run(60)
		x120, y120, a120 := run(120)
		if a60 != 1 || a120 != 1 {
			t.Fatalf("path_agent arrived counts: 60Hz=%d 120Hz=%d, want 1", a60, a120)
		}
		if !(math.Abs(float64(x60-140)) <= 2) || !(math.Abs(float64(y60-60)) <= 2) ||
			!(math.Abs(float64(x120-140)) <= 2) || !(math.Abs(float64(y120-60)) <= 2) {
			t.Fatalf("path_agent did not reach (140,60): 60Hz=(%v,%v) 120Hz=(%v,%v)", x60, y60, x120, y120)
		}
	})
}

func TestControllerHandlersSimulateControlSetEnabledMoveTo(t *testing.T) {
	reg := allBuiltinRegistry(t)
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "trigger_src",
		Events: []sceneformat.Event{{Name: "fire"}, {Name: "disable"}},
	}); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse([]byte(`
version: 1
name: Handlers
layers:
  - name: world
    objects:
      - id: ctrl
        x: 0
        "y": 0
        components:
          trigger_src: {}
      - id: floor
        x: 100
        "y": 116
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 200, height: 16}
      - id: nav
        x: 0
        "y": 0
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [200, 0], [200, 120], [0, 120]]
      - id: jumper
        x: 40
        "y": 100
        components:
          platform: {version: 1, left: "", right: "", jump: ""}
      - id: walker
        x: 40
        "y": 40
        components:
          eight_direction: {version: 1, axis: ""}
      - id: agent
        x: 20
        "y": 20
        components:
          path_agent: {version: 1, maxSpeed: 80}
connections:
  - from: ctrl
    event: trigger_src.fire
    to: jumper
    handler: platform.simulateControl
    args: {action: jump}
  - from: ctrl
    event: trigger_src.fire
    to: walker
    handler: eight_direction.simulateControl
    args: {action: right}
  - from: ctrl
    event: trigger_src.fire
    to: agent
    handler: path_agent.moveTo
    args: {x: 100, "y": 20}
  - from: ctrl
    event: trigger_src.disable
    to: walker
    handler: eight_direction.setEnabled
    args: {enabled: false}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.BuildPhysics(built, nil, nil); err != nil {
		t.Fatal(err)
	}
	sigs, err := sceneformat.Connect(doc, reg, built)
	if err != nil {
		t.Fatal(err)
	}
	built.Signals = sigs

	dt := time.Second / 60
	// Let jumper settle on floor first.
	for range 5 {
		built.Step(dt)
	}
	if !built.IsOnFloor("jumper") {
		t.Fatal("expected jumper grounded on floor before simulateControl(jump)")
	}

	// Emit trigger_src.fire -> calls simulateControl on jumper & walker, moveTo on agent.
	if err := sigs.Emit("ctrl", "trigger_src.fire", nil); err != nil {
		t.Fatal(err)
	}
	built.Step(dt)

	pst, _ := built.PlatformState("jumper")
	if pst.LastJump != platformer.JumpGround {
		t.Fatalf("simulateControl(jump) did not trigger ground jump: %+v", pst)
	}
	if !(built.Object("walker").Doc.X > 40) {
		t.Fatalf("simulateControl(right) did not move walker: X=%v", built.Object("walker").Doc.X)
	}
	if !built.HasTarget("agent") {
		t.Fatal("path_agent.moveTo connection did not set target")
	}

	// Disable walker via setEnabled connection handler.
	if err := sigs.Emit("ctrl", "trigger_src.disable", nil); err != nil {
		t.Fatal(err)
	}
	xBefore := built.Object("walker").Doc.X
	built.SimulateControl("walker", sceneformat.EightDirectionComponentName, "right")
	built.Step(dt)
	if built.Object("walker").Doc.X != xBefore {
		t.Fatalf("disabled walker moved from %v to %v", xBefore, built.Object("walker").Doc.X)
	}
}

func TestControllerSnapshotRestoreYAMLAndJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "controllers.scene.yaml"))
	if err != nil {
		t.Fatalf("ReadFile controllers.scene.yaml: %v", err)
	}
	buildShowcase := func() (*sceneformat.BuiltScene, *input.Actions) {
		doc, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if _, err := sceneformat.BuildPhysics(built, nil, nil); err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		sigs, err := sceneformat.Connect(doc, allBuiltinRegistry(t), built)
		if err != nil {
			t.Fatalf("Connect: %v", err)
		}
		built.Signals = sigs
		acts := input.NewActions()
		acts.Bind("move_right", input.Key("d"))
		acts.Bind("jump", input.Key("space"))
		acts.BindAxis("move_x", "move_left", "move_right")
		acts.Bind("grid_right", input.Key("l"))
		acts.Bind("drive_up", input.Key("w"))
		acts.Bind("drive_right", input.Key("e"))
		built.Input = acts
		return built, acts
	}

	sceneA, actsA := buildShowcase()
	dt := time.Second / 60

	// Drive all controllers into rich mid-action states.
	actsA.OnKeyDown(core.KeyEvent{Key: "d"})
	actsA.OnKeyDown(core.KeyEvent{Key: "l"})
	actsA.OnKeyDown(core.KeyEvent{Key: "w"})
	actsA.OnKeyDown(core.KeyEvent{Key: "e"})
	sceneA.SetPointer(224, 64, true)
	for i := range 20 {
		if i == 8 {
			actsA.OnKeyDown(core.KeyEvent{Key: "space"})
		}
		if i == 12 {
			actsA.OnKeyUp(core.KeyEvent{Key: "space"})
		}
		if i == 5 {
			sceneA.SetPointer(236, 70, true)
		}
		actsA.Step()
		sceneA.Step(dt)
	}

	snap := sceneA.Snapshot()
	if snap.Version != sceneformat.ControllerSnapshotVersion {
		t.Fatalf("snap.Version = %d, want %d", snap.Version, sceneformat.ControllerSnapshotVersion)
	}
	if len(snap.Objects) != 7 {
		t.Fatalf("len(snap.Objects) = %d, want 7 controller objects", len(snap.Objects))
	}

	// YAML round-trip with KnownFields(true).
	yamlBytes, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var fromYAML sceneformat.ControllerSnapshot
	dec := yaml.NewDecoder(bytes.NewReader(yamlBytes))
	dec.KnownFields(true)
	if err := dec.Decode(&fromYAML); err != nil {
		t.Fatalf("yaml.Decode(KnownFields): %v\n%s", err, yamlBytes)
	}

	// JSON round-trip.
	jsonBytes, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON sceneformat.ControllerSnapshot
	if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// Restore into a fresh scene and step both forward identically.
	sceneB, actsB := buildShowcase()
	if err := sceneB.Restore(fromYAML); err != nil {
		t.Fatalf("Restore(fromYAML): %v", err)
	}

	// Continue driving both scenes with identical inputs for 40 steps.
	actsB.OnKeyDown(core.KeyEvent{Key: "d"})
	actsB.OnKeyDown(core.KeyEvent{Key: "l"})
	actsB.OnKeyDown(core.KeyEvent{Key: "w"})
	actsB.OnKeyDown(core.KeyEvent{Key: "e"})
	sceneA.SetPointer(244, 78, true)
	sceneB.SetPointer(244, 78, true)
	for i := range 40 {
		if i == 10 {
			sceneA.SetPointer(244, 78, false)
			sceneB.SetPointer(244, 78, false)
		}
		actsA.Step()
		actsB.Step()
		sceneA.Step(dt)
		sceneB.Step(dt)
	}

	for _, id := range []string{"hero", "explorer", "grid_walker", "racer", "card", "sentry", "scout"} {
		a := sceneA.Object(id).Doc
		b := sceneB.Object(id).Doc
		if !(math.Abs(float64(a.X-b.X)) <= 1e-3) || !(math.Abs(float64(a.Y-b.Y)) <= 1e-3) || !(math.Abs(float64(a.Rotation-b.Rotation)) <= 1e-3) {
			t.Fatalf("object %q diverged after Restore: A=(%v,%v,rot=%v) B=(%v,%v,rot=%v)",
				id, a.X, a.Y, a.Rotation, b.X, b.Y, b.Rotation)
		}
	}

	// Validate atomic error rejection on bad snapshots (no mutation!).
	heroBefore := sceneB.Object("hero").Doc.X
	badSnaps := []sceneformat.ControllerSnapshot{
		{Version: 99},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{{ID: ""}}},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{{ID: "unknown_id"}}},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{{ID: "hero", X: float32(math.NaN())}}},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{{ID: "hero", Car: &sceneformat.CarControllerSnapshot{Enabled: true}}}},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{
			{ID: "hero", X: 999},
			{ID: "sentry", Turret: &sceneformat.TurretControllerSnapshot{Enabled: true, Cooldown: -1}},
		}},
		{Version: 1, Objects: []sceneformat.ObjectControllerSnapshot{
			{ID: "grid_walker", TileMovement: &sceneformat.TileMovementControllerSnapshot{Enabled: true, Progress: 1.5}},
		}},
	}
	for i, bad := range badSnaps {
		if err := sceneB.Restore(bad); err == nil {
			t.Errorf("bad snapshot[%d] was accepted", i)
		}
		if sceneB.Object("hero").Doc.X != heroBefore {
			t.Fatalf("bad snapshot[%d] partially mutated hero.X from %v to %v", i, heroBefore, sceneB.Object("hero").Doc.X)
		}
	}
	// Also verify JSON-decoded snapshot restores cleanly.
	if err := sceneB.Restore(fromJSON); err != nil {
		t.Fatalf("Restore(fromJSON): %v", err)
	}
}

func TestControllerValidationKnownFieldsAndRoundTrip(t *testing.T) {
	// Lossless deterministic YAML round-trip of controllers.scene.yaml.
	raw, err := os.ReadFile(filepath.Join("testdata", "controllers.scene.yaml"))
	if err != nil {
		t.Fatalf("ReadFile controllers.scene.yaml: %v", err)
	}
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse controllers.scene.yaml: %v", err)
	}
	reg := allBuiltinRegistry(t)
	if err := sceneformat.ValidateComponents(doc, reg); err != nil {
		t.Fatalf("ValidateComponents: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("controllers.scene.yaml round-trip was not deterministic:\n%s\n---\n%s", enc1, enc2)
	}

	// BehaviorConfig KnownFields(true) and NaN/Inf validation.
	if _, err := sceneformat.ParseBehaviorConfig([]byte("version: 1\nkind: car\nunknownField: 42\n")); err == nil {
		t.Error("ParseBehaviorConfig accepted unknown field")
	}
	if err := (sceneformat.BehaviorConfig{Version: 1, Kind: "car", MaxSpeed: float32(math.NaN())}).Validate(); err == nil {
		t.Error("BehaviorConfig.Validate accepted NaN")
	}
	if err := (sceneformat.BehaviorConfig{Version: 1, Kind: "car", Range: float32(math.Inf(1))}).Validate(); err == nil {
		t.Error("BehaviorConfig.Validate accepted +Inf")
	}

	// Build rejects invalid controller fields (unknown field, bad version, directions=6, tileSize=0, bad axes, bad group, bad config path, NaN).
	badScenes := map[string]string{
		"unknown_field":    `{platform: {version: 1, bogus: true}}`,
		"bad_version":      `{car: {version: 2}}`,
		"bad_directions":   `{eight_direction: {version: 1, directions: 6}}`,
		"zero_tile_size":   `{tile_movement: {version: 1, tileSize: 0}}`,
		"bad_drag_axes":    `{drag_drop: {version: 1, axes: diagonal}}`,
		"bad_turret_group": `{turret: {version: 1, targets: ["123bad"]}}`,
		"missing_config":   `{platform: {version: 1, config: missing.platformer.yaml}}`,
		"neg_range":        `{line_of_sight: {version: 1, range: -10}}`,
		"bad_cone":         `{line_of_sight: {version: 1, coneOfView: 400}}`,
		"nan_speed":        `{path_agent: {version: 1, maxSpeed: .nan}}`,
	}
	for name, compYAML := range badScenes {
		t.Run(name, func(t *testing.T) {
			src := "version: 1\nname: Bad\nlayers:\n  - name: world\n    objects:\n      - id: o\n        components: " + compYAML + "\n"
			d, err := sceneformat.Parse([]byte(src))
			if err != nil {
				return // Parse itself rejected invalid YAML/NaN, which is also valid.
			}
			if _, err := sceneformat.Build(d, nil); err == nil {
				t.Fatalf("Build accepted invalid controller config %s: %s", name, compYAML)
			}
		})
	}
}

func TestControllerRuntimeInstantiateAndFree(t *testing.T) {
	baseDoc, err := sceneformat.Parse([]byte(`
version: 1
name: Base
layers:
  - name: world
    objects:
      - id: turret
        x: 0
        "y": 0
        components:
          turret: {version: 1, range: 200, rotateSpeed: 720, fireRate: 10, targets: [enemies]}
`))
	if err != nil {
		t.Fatal(err)
	}
	enemyPrefab, err := sceneformat.Parse([]byte(`
version: 1
name: EnemyPrefab
layers:
  - name: world
    objects:
      - id: foe
        groups: [enemies]
        x: 0
        "y": 0
        components:
          eight_direction: {version: 1, maxSpeed: 60, axis: ""}
`))
	if err != nil {
		t.Fatal(err)
	}

	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	dt := time.Second / 60
	built.Step(dt)
	if built.HasTarget("turret") {
		t.Fatal("turret should have no target before enemy is instanced")
	}

	inst, err := built.Instantiate(enemyPrefab, nil, sceneformat.InstanceOptions{
		Layer: "world",
		X:     80,
		Y:     0,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	foe := inst.Root.Find("foe")
	if foe == nil {
		t.Fatal("expected instanced child foe")
	}
	built.SimulateControl(foe.ID, sceneformat.EightDirectionComponentName, "right")
	built.Step(dt)
	if !built.HasTarget("turret") {
		t.Fatal("turret did not target instanced enemy in group enemies")
	}
	if !(foe.World.Tx > 80) {
		t.Fatalf("instanced enemy eight_direction did not step: World.Tx=%v", foe.World.Tx)
	}

	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false")
	}
	built.Step(dt)
	if built.HasTarget("turret") {
		t.Fatal("turret still targeted freed enemy")
	}
}

func TestControllerInstancedChildrenWorldCoordsAndEdgeCases(t *testing.T) {
	// 1. Instanced platform, drag_drop, and path_agent children operate in world coordinates without doubling parent translation.
	baseDoc, err := sceneformat.Parse([]byte(`
version: 1
name: InstancedWorld
layers:
  - name: world
    objects:
      - id: floor
        x: 160
        "y": 140
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 320, height: 16}
      - id: nav
        x: 0
        "y": 0
        components:
          navregion2d:
            version: 1
            agentRadius: 2
            points: [[0, 0], [300, 0], [300, 120], [0, 120]]
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	prefabDoc, err := sceneformat.Parse([]byte(`
version: 1
name: UnitPrefab
layers:
  - name: world
    objects:
      - id: jumper
        x: 0
        "y": 0
        components:
          collider2d: {version: 1, shape: box, width: 12, height: 16, offsetY: 2}
          trigger2d: {version: 1, shape: box, width: 8, height: 8, offsetY: -10}
          platform: {version: 1, left: "", right: "", jump: ""}
      - id: card
        x: 0
        "y": 0
        components:
          drag_drop: {version: 1, axes: both}
      - id: scout
        x: 0
        "y": 0
        components:
          path_agent: {version: 1, maxSpeed: 100, rotateObject: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{
		Layer: "world",
		X:     80,
		Y:     100,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	jumper := inst.Root.Find("jumper")
	card := inst.Root.Find("card")
	scout := inst.Root.Find("scout")
	if jumper == nil || card == nil || scout == nil {
		t.Fatal("missing instanced children")
	}

	dt := time.Second / 60
	// Step jumper onto floor; verify X stays at world 80 (no doubled parent offset) and trigger2d keeps its -10 offset.
	for range 30 {
		ps.Step(dt)
		built.Step(dt)
	}
	if !built.IsOnFloor(jumper.ID) {
		t.Fatalf("instanced platform jumper did not land on floor: world=(%v,%v)", jumper.World.Tx, jumper.World.Ty)
	}
	if !(math.Abs(float64(jumper.World.Tx-80)) <= 0.1) {
		t.Fatalf("instanced jumper X drifted to %v (want 80)", jumper.World.Tx)
	}
	tr := ps.Triggers2D[jumper.ID]
	if tr == nil {
		t.Fatal("missing jumper trigger2d")
	}
	trCX, trCY := tr.Shape.Bounds().Center()
	if !(math.Abs(float64(trCX-jumper.World.Tx)) <= 0.1) || !(math.Abs(float64(trCY-(jumper.World.Ty-10))) <= 0.1) {
		t.Fatalf("trigger2d center=(%v,%v), want (%v,%v)", trCX, trCY, jumper.World.Tx, jumper.World.Ty-10)
	}

	// Snapshot/Restore preserves instanced platformer world coordinates.
	snap := built.Snapshot()
	if err := built.Restore(snap); err != nil {
		t.Fatalf("Restore instanced snapshot: %v", err)
	}
	if err := built.Restore(sceneformat.ControllerSnapshot{
		Version: sceneformat.ControllerSnapshotVersion,
		Objects: []sceneformat.ObjectControllerSnapshot{{
			ID:        scout.ID,
			PathAgent: &sceneformat.PathAgentControllerSnapshot{Enabled: true, State: "bogus"},
		}},
	}); err == nil {
		t.Fatal("Restore accepted unknown path_agent state")
	}

	// Drag instanced card at world (80, 100), feed NaN pointer (must not corrupt), then DropDrag while held (must not re-pick!).
	built.SetPointer(80, 100, true)
	built.Step(dt)
	if st, _ := built.DragDropState(card.ID); !st.Dragging {
		t.Fatal("instanced card was not picked at world (80, 100)")
	}
	built.SetPointer(float32(math.NaN()), 120, true)
	built.Step(dt)
	if math.IsNaN(float64(card.World.Tx)) || math.IsNaN(float64(card.World.Ty)) {
		t.Fatal("NaN pointer corrupted card world position")
	}
	built.SetPointer(110, 105, true)
	built.Step(dt)
	if !(math.Abs(float64(card.World.Tx-110)) <= 0.1) || !(math.Abs(float64(card.World.Ty-105)) <= 0.1) {
		t.Fatalf("instanced card dragged to (%v,%v), want (110,105)", card.World.Tx, card.World.Ty)
	}
	// Programmatic DropDrag while pointer stays pressed must NOT re-pick on the next step.
	if !built.DropDrag(card.ID) {
		t.Fatal("DropDrag returned false")
	}
	built.Step(dt)
	if st, _ := built.DragDropState(card.ID); st.Dragging {
		t.Fatal("card was erroneously re-picked on next step after DropDrag")
	}

	// PathAgent child starts at world (80, 100) and walks to world (200, 100) without doubling parent offset.
	if !built.PathAgentMoveTo(scout.ID, 200, 100) {
		t.Fatal("PathAgentMoveTo failed on instanced child")
	}
	for range 120 {
		built.Step(dt)
	}
	if !(math.Abs(float64(scout.World.Tx-200)) <= 2) || !(math.Abs(float64(scout.World.Ty-100)) <= 2) {
		t.Fatalf("instanced path_agent world pos=(%v,%v), want ~(200,100)", scout.World.Tx, scout.World.Ty)
	}

	// 2. Named physics layer in line_of_sight excludes self & target bodies (no self-occlusion) and ignores unknown layer names.
	losDoc, err := sceneformat.Parse([]byte(`
version: 1
name: NamedLayerLOS
layers:
  - name: world
    objects:
      - id: guard
        x: 20
        "y": 50
        components:
          collider2d: {version: 1, shape: box, width: 12, height: 12, layer: walls}
          line_of_sight: {version: 1, range: 200, coneOfView: 90, obstacles: walls, targets: [players]}
      - id: spy
        groups: [players]
        x: 120
        "y": 50
        components:
          collider2d: {version: 1, shape: box, width: 12, height: 12, layer: walls}
      - id: ghost_guard
        x: 20
        "y": 80
        components:
          line_of_sight: {version: 1, range: 200, coneOfView: 90, obstacles: nonexistent_layer, targets: [players]}
      - id: wall
        x: 70
        "y": 80
        components:
          body2d: {version: 1, kind: static}
          collider2d: {version: 1, shape: box, width: 16, height: 40, layer: walls}
`))
	if err != nil {
		t.Fatal(err)
	}
	losBuilt, err := sceneformat.Build(losDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sceneformat.BuildPhysics(losBuilt, &sceneformat.PhysicsSettings{
		Layers: sceneformat.MustPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
			{Name: "default", Bit: 0},
			{Name: "walls", Bit: 1},
		}),
	}, nil); err != nil {
		t.Fatal(err)
	}
	losBuilt.Step(dt)
	if !losBuilt.HasTarget("guard") {
		t.Fatal("guard on named physics layer self-occluded its own/target collider")
	}
	if !losBuilt.HasTarget("ghost_guard") {
		t.Fatal("unknown named physics layer unexpectedly occluded sight")
	}
}
