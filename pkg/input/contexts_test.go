package input_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

func enterKey() core.KeyEvent { return core.KeyEvent{Key: "enter", Code: "Enter"} }

func TestContextConsumesInputOfLowerLayers(t *testing.T) {
	var a input.Actions
	a.Bind("interact", input.Key("enter"))
	a.Bind("jump", input.Key("space"))
	a.PushContext(input.InputContext{Name: "walk", Priority: 1, Bindings: map[string][]input.Input{"crouch": {input.Key("enter")}}})
	a.PushContext(input.InputContext{Name: "menu", Priority: 10, Bindings: map[string][]input.Input{"confirm": {input.Key("enter")}}})

	a.OnKeyDown(enterKey())
	a.Step()
	if !a.Pressed("confirm") || a.Pressed("crouch") || a.Pressed("interact") {
		t.Fatalf("menu pushed: confirm=%v crouch=%v interact=%v, want only confirm", a.Pressed("confirm"), a.Pressed("crouch"), a.Pressed("interact"))
	}
	a.OnKeyDown(core.KeyEvent{Key: "space", Code: "Space"})
	a.Step()
	if !a.Pressed("jump") {
		t.Fatal("jump is bound to an input no context claims, want it pressed")
	}

	if !a.PopContext("menu") {
		t.Fatal("PopContext(menu) = false")
	}
	a.Step()
	if a.Pressed("confirm") || !a.Pressed("crouch") || a.Pressed("interact") {
		t.Fatalf("menu popped: confirm=%v crouch=%v interact=%v, want only crouch", a.Pressed("confirm"), a.Pressed("crouch"), a.Pressed("interact"))
	}

	if !a.SetContextEnabled("walk", false) {
		t.Fatal("SetContextEnabled(walk) = false")
	}
	a.Step()
	if a.Pressed("crouch") || !a.Pressed("interact") {
		t.Fatalf("walk disabled: crouch=%v interact=%v, want only interact", a.Pressed("crouch"), a.Pressed("interact"))
	}
	if got := a.Contexts(); len(got) != 0 {
		t.Fatalf("Contexts() = %v, want none enabled", got)
	}
	if a.PopContext("menu") || a.SetContextEnabled("menu", true) {
		t.Fatal("PopContext and SetContextEnabled of a context not pushed report true")
	}
}

func TestContextPrecedenceOrder(t *testing.T) {
	var a input.Actions
	a.PushContext(input.InputContext{Name: "low", Priority: 0, Bindings: map[string][]input.Input{"a": {input.Key("x")}}})
	a.PushContext(input.InputContext{Name: "high", Priority: 5, Bindings: map[string][]input.Input{"b": {input.Key("x")}}})
	a.PushContext(input.InputContext{Name: "later", Priority: 0, Bindings: map[string][]input.Input{"c": {input.Key("x")}}})
	if got, want := a.Contexts(), []string{"high", "later", "low"}; !slices.Equal(got, want) {
		t.Fatalf("Contexts() = %v, want %v", got, want)
	}
	a.OnKeyDown(core.KeyEvent{Key: "x", Code: "KeyX"})
	a.Step()
	if !a.Pressed("b") || a.Pressed("a") || a.Pressed("c") {
		t.Fatalf("a=%v b=%v c=%v, want only b", a.Pressed("a"), a.Pressed("b"), a.Pressed("c"))
	}
	a.PopContext("high")
	a.Step()
	if !a.Pressed("c") || a.Pressed("a") {
		t.Fatalf("a=%v c=%v, want the later of two equal priorities to win", a.Pressed("a"), a.Pressed("c"))
	}
	// Pushing a context again under the same name replaces it and moves it ahead of its equals.
	a.PushContext(input.InputContext{Name: "low", Bindings: map[string][]input.Input{"a": {input.Key("x")}}})
	a.Step()
	if !a.Pressed("a") || a.Pressed("c") {
		t.Fatalf("a=%v c=%v, want the re-pushed context to win", a.Pressed("a"), a.Pressed("c"))
	}
	if got, want := a.Contexts(), []string{"low", "later"}; !slices.Equal(got, want) {
		t.Fatalf("Contexts() = %v, want %v", got, want)
	}
}

func TestContextActionsAppearInActionNames(t *testing.T) {
	var a input.Actions
	a.Bind("jump", input.Key("space"))
	a.PushContext(input.InputContext{Name: "menu", Bindings: map[string][]input.Input{"confirm": {input.Key("enter")}}})
	if got, want := a.ActionNames(), []string{"confirm", "jump"}; !slices.Equal(got, want) {
		t.Fatalf("ActionNames() = %v, want %v", got, want)
	}
	if got := a.Bindings("confirm"); got != nil {
		t.Fatalf("Bindings(confirm) = %v, want only Bind's bindings", got)
	}
}

func TestVectorNormalizesDiagonals(t *testing.T) {
	var a input.Actions
	a.Bind("left", input.Key("a"))
	a.Bind("right", input.Key("d"))
	a.Bind("up", input.Key("w"))
	a.Bind("down", input.Key("s"))
	a.BindAxis("move_x", "left", "right")
	a.BindAxis("move_y", "up", "down")
	a.BindVector("move", input.VectorBinding{X: "move_x", Y: "move_y"})
	a.BindVector("move_raw", input.VectorBinding{X: "move_x", Y: "move_y", Raw: true})

	a.OnKeyDown(core.KeyEvent{Key: "d", Code: "KeyD"})
	a.OnKeyDown(core.KeyEvent{Key: "s", Code: "KeyS"})
	a.Step()
	v := a.Vector("move")
	if !(math.Abs(float64(v.X)-math.Sqrt2/2) <= 1e-6) || !(math.Abs(float64(v.Y)-math.Sqrt2/2) <= 1e-6) {
		t.Fatalf("Vector(move) = %+v, want a unit diagonal", v)
	}
	if raw := a.Vector("move_raw"); raw.X != 1 || raw.Y != 1 {
		t.Fatalf("Vector(move_raw) = %+v, want {1 1}", raw)
	}

	// A vector shorter than 1, such as a partly tilted stick, is returned as read.
	a.SetAxis("stick_x", 0.3)
	a.SetAxis("stick_y", -0.4)
	a.BindVector("stick", input.VectorBinding{X: "stick_x", Y: "stick_y"})
	a.Step()
	if s := a.Vector("stick"); !(math.Abs(float64(s.X)-0.3) <= 1e-6) || !(math.Abs(float64(s.Y)+0.4) <= 1e-6) {
		t.Fatalf("Vector(stick) = %+v, want {0.3 -0.4}", s)
	}

	if b, ok := a.VectorBinding("move"); !ok || b.X != "move_x" || b.Y != "move_y" || b.Raw {
		t.Fatalf("VectorBinding(move) = %+v, %v", b, ok)
	}
	a.BindVector("move", input.VectorBinding{})
	if _, ok := a.VectorBinding("move"); ok {
		t.Fatal("BindVector with empty axes left move bound")
	}
	if v := a.Vector("move"); v.X != 0 || v.Y != 0 {
		t.Fatalf("Vector(unbound) = %+v, want zero", v)
	}
}
