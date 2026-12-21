package input_test

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

func touchAt(phase core.TouchPhase, id int, x, y core.Points) core.TouchEvent {
	return core.TouchEvent{Phase: phase, Touches: []core.Touch{{ID: id, Position: core.Point{X: x, Y: y}, Changed: true}}}
}

// Actions turns touches into named actions and axes, sampled once per fixed step: here the left and right halves of a phone screen steer, and BindAxis reads them as one axis.
func ExampleActions() {
	a := input.NewActions()
	a.Bind("left", input.TouchRegion(core.Bounds{Size: core.Size{Width: 200, Height: 400}}))
	a.Bind("right", input.TouchRegion(core.Bounds{Origin: core.Point{X: 200}, Size: core.Size{Width: 200, Height: 400}}))
	a.BindAxis("steer", "left", "right")

	a.OnTouch(touchAt(core.TouchStart, 1, 300, 200))
	a.Step()
	fmt.Println(a.Pressed("right"), a.JustPressed("right"), a.Axis("steer"))
	a.Step()
	fmt.Println(a.Pressed("right"), a.JustPressed("right"))
	a.OnTouch(touchAt(core.TouchEnd, 1, 300, 200))
	a.Step()
	fmt.Println(a.Pressed("right"), a.JustReleased("right"), a.Axis("steer"))
	// Output:
	// true true 1
	// true false
	// false true 0
}

// A GestureRecognizer reads taps, swipes and pinches from touches as the game steps, and can trigger actions bound to them.
func ExampleGestureRecognizer() {
	a := input.NewActions()
	g := input.NewGestureRecognizer(a)
	g.BindGesture("dash", input.GestureSwipeRight)

	g.OnTouch(touchAt(core.TouchStart, 1, 50, 100))
	g.Update(time.Second / 60)
	g.OnTouch(touchAt(core.TouchMove, 1, 200, 100))
	g.OnTouch(touchAt(core.TouchEnd, 1, 200, 100))
	g.Update(time.Second / 60)
	a.Step()
	for _, e := range g.Events() {
		fmt.Println(e.Kind)
	}
	fmt.Println("dash:", a.JustPressed("dash"))
	// Output:
	// swipe_right
	// dash: true
}

// A PromptTable picks the button label to show for an action on the device the player last used, which a DeviceTracker follows.
func ExamplePromptTable() {
	prompts := input.NewPromptTable()
	prompts.SetMany("jump", map[input.DeviceKind]input.Prompt{
		input.DeviceKeyboard:           {Label: "[Space]", Glyph: "Space"},
		input.DeviceGamepadXbox:        {Label: "[A]", Glyph: "A"},
		input.DeviceGamepadPlayStation: {Label: "[Cross]", Glyph: "Cross"},
		input.DeviceTouch:              {Label: "Tap Jump"},
	})

	var tracker input.DeviceTracker
	tracker.OnKey(core.KeyEvent{})
	fmt.Println(prompts.PromptFor("jump", &tracker).Label)
	tracker.OnGamepadActivity("DualSense Wireless Controller")
	fmt.Println(tracker.LastDevice(), prompts.PromptFor("jump", &tracker).Label)
	// Output:
	// [Space]
	// playstation [Cross]
}

// DetectGamepadKind recognizes a controller family from the name the platform reports.
func ExampleDetectGamepadKind() {
	for _, name := range []string{"Xbox Wireless Controller", "Pro Controller", "USB Gamepad"} {
		fmt.Println(input.DetectGamepadKind(name))
	}
	// Output:
	// xbox
	// nintendo
	// gamepad
}

// A VirtualPad draws on-screen controls and turns touches on them into axes and button presses.
func ExampleVirtualPad() {
	pad := input.NewVirtualPad()
	pad.AddStick(&input.VirtualStick{Center: core.Point{X: 100, Y: 300}, Radius: 50, Name: "move"})
	pad.AddButton(&input.VirtualButton{Center: core.Point{X: 700, Y: 300}, Radius: 40, Action: "jump"})

	pad.OnTouch(touchAt(core.TouchStart, 1, 100, 300))
	pad.OnTouch(touchAt(core.TouchMove, 1, 125, 300))
	pad.OnTouch(touchAt(core.TouchStart, 2, 700, 300))
	fmt.Println(pad.Axis("move_x"), pad.Pressed("jump"))
	// Output:
	// 0.5 true
}

// A MotionInput turns device tilt and rotation into axes in [-1, 1], sampled once per game step. Calibrate takes the way the player holds the device as neutral. In a game, Start (or WatchMotion) feeds it the device's sensors; here OnMotion feeds it samples directly, as a test or a replay does.
func ExampleMotionInput() {
	const g = 9.80665 // m/s² in one g
	m := input.NewMotionInput(input.MotionOptions{})
	hold := core.SensorVector{X: 0, Y: 0.5 * g, Z: 0.85 * g}

	// The first tilt sample after Calibrate becomes the neutral hold.
	m.Calibrate()
	m.OnMotion(core.MotionSample{Sensor: core.SensorDeviceMotion, Gravity: hold})
	m.Step()
	fmt.Printf("calibrated: %v tiltX %.2f\n", m.Calibrated(), m.Axis(input.TiltX))

	// Tilting right by half a g and turning at a quarter turn per second.
	hold.X = 0.5 * g
	m.OnMotion(core.MotionSample{Sensor: core.SensorDeviceMotion, Gravity: hold, RotationRate: core.SensorVector{Z: math.Pi / 2}})
	m.Step()
	fmt.Printf("tiltX %.2f gyroZ %.2f\n", m.Axis(input.TiltX), m.Axis(input.GyroZ))
	// Output:
	// calibrated: true tiltX 0.00
	// tiltX 0.50 gyroZ 0.50
}

// Players routes separate game controllers (and optional shared keyboard key sets) to independent per-player Actions sampled once per step.
func ExamplePlayers() {
	players := input.NewPlayers(2)
	for _, p := range players.All() {
		p.Actions().Bind("jump", input.GamepadButton(gamepad.ButtonSouth))
		p.Actions().BindGamepadAxis("move", gamepad.AxisLeftX, input.GamepadAxisOptions{DeadZone: -1})
	}
	players.AssignGamepad(0, 1)
	players.AssignGamepad(1, 2)

	pad1 := gamepad.Pad{ID: 1, Axes: [gamepad.AxisCount]float32{-0.5, 0, 0, 0}}
	pad1.Buttons[gamepad.ButtonSouth] = 1
	pad2 := gamepad.Pad{ID: 2, Axes: [gamepad.AxisCount]float32{0.75, 0, 0, 0}}

	players.OnGamepads([]gamepad.Pad{pad1, pad2})
	players.Step()
	fmt.Printf("p0: jump=%v move=%.2f\n", players.Player(0).JustPressed("jump"), players.Player(0).Axis("move"))
	fmt.Printf("p1: jump=%v move=%.2f\n", players.Player(1).JustPressed("jump"), players.Player(1).Axis("move"))
	// Output:
	// p0: jump=true move=-0.50
	// p1: jump=false move=0.75
}

// ParseRumblePattern reads a pattern a designer wrote beside its sound into the steps Haptics.PlayPattern plays.
func ExampleParseRumblePattern() {
	steps, err := input.ParseRumblePattern([]byte(`version: 1
steps:
  - {low: 1, high: 0.8, ms: 100}
  - {ms: 70}
  - {low: 0.45, high: 0.3, ms: 140}
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	h := input.NewHaptics(nil)
	h.GamepadRumble = func(low, high float32, d time.Duration) { fmt.Println(low, high, d) }
	h.PlayPattern(steps...)
	for h.Rumbling() {
		h.Update(10 * time.Millisecond)
	}
	// Output:
	// 1 0.8 100ms
	// 0 0 0s
	// 0.45 0.3 140ms
	// 0 0 0s
}
