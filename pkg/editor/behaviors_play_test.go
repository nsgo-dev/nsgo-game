package editor

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPlayInEditorStepsMotionBehaviorsAndInspectorListsSchemas(t *testing.T) {
	// Load the showcase fixture containing all ten motion behaviors and play it in-editor with no Go callbacks.
	raw, err := os.ReadFile(filepath.Join("..", "sceneformat", "testdata", "behaviors.scene.yaml"))
	if err != nil {
		t.Fatalf("ReadFile behaviors.scene.yaml: %v", err)
	}
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ed, err := New(doc, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, name := range sceneformat.BehaviorComponentNames() {
		ct, ok := ed.lookupComponentType(name)
		if !ok || ct.Name != name {
			t.Fatalf("lookupComponentType(%q) = %v, want registered schema", name, ok)
		}
	}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if err := ed.PlayIn(cx); err != nil {
			t.Fatalf("PlayIn: %v", err)
		}
		return core.View{}
	})

	dt := time.Second / 60
	for range 120 {
		ed.runPlayStep(dt, nil)
	}

	if ed.playScene.Object("saw").Doc.Rotation == 0 {
		t.Error("saw did not rotate during Play-in-Editor")
	}
	if !(math.Abs(float64(ed.playScene.Object("coin").Doc.Y-60)) >= 0.1) {
		t.Error("coin did not oscillate with sine during Play-in-Editor")
	}
	if ed.playScene.Object("toast") != nil {
		t.Error("toast should have been freed by fade(destroy: true) during Play-in-Editor")
	}

	// Stop restores the exact pre-play scene snapshot.
	if err := ed.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if ed.Built.Object("toast") == nil {
		t.Error("Stop did not restore freed toast object")
	}
	if ed.Built.Object("saw").Doc.Rotation != 0 {
		t.Errorf("Stop did not restore saw rotation: got %v", ed.Built.Object("saw").Doc.Rotation)
	}
}

func TestPlayInEditorStepsControllerBehaviorsAndInspectorListsSchemas(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "sceneformat", "testdata", "controllers.scene.yaml"))
	if err != nil {
		t.Fatalf("ReadFile controllers.scene.yaml: %v", err)
	}
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ed, err := New(doc, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, name := range sceneformat.InputBehaviorComponentNames() {
		ct, ok := ed.lookupComponentType(name)
		if !ok || ct.Name != name {
			t.Fatalf("lookupComponentType(%q) = %v, want registered schema", name, ok)
		}
	}

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if err := ed.PlayIn(cx); err != nil {
			t.Fatalf("PlayIn: %v", err)
		}
		return core.View{}
	})

	dt := time.Second / 60
	// Drive hero & explorer via SimulateControl and let sentry's line_of_sight.seen trigger scout's path_agent.moveTo.
	for i := range 60 {
		ed.playScene.SimulateControl("hero", sceneformat.PlatformComponentName, "right")
		if i == 5 {
			ed.playScene.SimulateControl("hero", sceneformat.PlatformComponentName, "jump")
		}
		ed.playScene.SimulateControl("explorer", sceneformat.EightDirectionComponentName, "right")
		ed.runPlayStep(dt, nil)
	}

	if !(ed.playScene.Object("hero").Doc.X > 48) {
		t.Errorf("hero did not move right in Play-in-Editor: X=%v", ed.playScene.Object("hero").Doc.X)
	}
	if !(ed.playScene.Object("explorer").Doc.X > 80) {
		t.Errorf("explorer did not move right in Play-in-Editor: X=%v", ed.playScene.Object("explorer").Doc.X)
	}
	if !ed.playScene.HasTarget("sentry") {
		t.Error("sentry turret/line_of_sight did not acquire enemy_1 in Play-in-Editor")
	}
	if !(ed.playScene.Object("scout").Doc.X > 40) {
		t.Errorf("scout path_agent did not walk toward line_of_sight.seen target in Play-in-Editor: X=%v", ed.playScene.Object("scout").Doc.X)
	}

	// Stop restores the exact pre-play scene snapshot.
	if err := ed.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if ed.Built.Object("hero").Doc.X != 48 {
		t.Errorf("Stop did not restore hero X: got %v, want 48", ed.Built.Object("hero").Doc.X)
	}
	if ed.Built.Object("scout").Doc.X != 40 {
		t.Errorf("Stop did not restore scout X: got %v, want 40", ed.Built.Object("scout").Doc.X)
	}

	// Verify PlayInputSource with named 2D vectors (input.Actions.BindVector) drives eight_direction via playRollingRecorder.
	// Use non-prefix underlying action/axis names ("vec_*") so movement proves Vector("move") forwarding works.
	acts := input.NewActions()
	acts.Bind("vec_left", input.Key("a"))
	acts.Bind("vec_right", input.Key("d"))
	acts.Bind("vec_up", input.Key("w"))
	acts.Bind("vec_down", input.Key("s"))
	acts.BindAxis("vec_x", "vec_left", "vec_right")
	acts.BindAxis("vec_y", "vec_up", "vec_down")
	acts.BindVector("move", input.VectorBinding{X: "vec_x", Y: "vec_y"})
	ed.PlayInputSource = acts
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if err := ed.PlayIn(cx); err != nil {
			t.Fatalf("PlayIn with PlayInputSource: %v", err)
		}
		return core.View{}
	})
	acts.OnKeyDown(core.KeyEvent{Key: "d"})
	for range 15 {
		ed.runPlayStep(dt, nil)
	}
	if !(ed.playScene.Object("explorer").Doc.X > 80) {
		t.Errorf("explorer did not move via PlayInputSource BindVector in Play-in-Editor: X=%v", ed.playScene.Object("explorer").Doc.X)
	}
	if err := ed.Stop(); err != nil {
		t.Fatalf("Stop 2: %v", err)
	}
}
