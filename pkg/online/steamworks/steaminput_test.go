package steamworks

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// openBridge binds testInputMap into a fresh input.Actions and opens a bridge over drv.
func openBridge(t *testing.T, drv *FakeDriver) (*InputBridge, *input.Actions) {
	t.Helper()
	r := newTestRoot(t)
	steam := openFake(t, r.root, drv)
	f := &project.File{Input: testInputMap()}
	actions := input.NewActions()
	f.BindInput(actions)
	m, err := InputActionsFor(f.Input)
	if err != nil {
		t.Fatal(err)
	}
	b, err := steam.OpenInput(actions, m)
	if err != nil {
		t.Fatalf("OpenInput: %v", err)
	}
	t.Cleanup(b.Close)
	return b, actions
}

// TestInputBridgeReadsActionsOverAFakeDriver drives digital and analog actions through Steam Input and checks what the input.Actions reads, which set is active as contexts change, and that everything is let go when the controller disconnects.
func TestInputBridgeReadsActionsOverAFakeDriver(t *testing.T) {
	drv := NewFakeDriver()
	b, actions := openBridge(t, drv)
	if !drv.SteamInputInitialized() {
		t.Fatal("OpenInput did not initialize Steam Input")
	}

	b.Poll()
	actions.Step()
	if b.Active() || actions.Pressed("jump") {
		t.Fatal("bridge active without a controller")
	}

	const pad = 7
	drv.ConnectController(pad, SteamInputSteamDeck)
	drv.SetDigitalAction(pad, "jump", true)
	drv.SetAnalogAction(pad, "lookX", 0.5, 0)
	drv.SetAnalogAction(pad, "lookY", 0, 0.25)
	drv.SetAnalogAction(pad, "move", 0.6, 0.8)
	b.Poll()
	actions.Step()
	if !b.Active() || b.ControllerType().DeviceKind() != input.DeviceGamepadSteamDeck {
		t.Fatalf("Active = %v, type = %v; want active with Deck controls", b.Active(), b.ControllerType())
	}
	if !actions.JustPressed("jump") {
		t.Fatal("jump not just pressed through Steam Input")
	}
	if got := actions.Axis("lookX"); got != 0.5 {
		t.Fatalf("lookX = %v, want 0.5", got)
	}
	// Steam's y is positive up; game.yaml's lookY reads positive down and is inverted.
	if got := actions.Axis("lookY"); got != 0.25 {
		t.Fatalf("lookY = %v, want 0.25", got)
	}
	if got := actions.Vector("move"); !(math.Abs(float64(got.X)-0.6) <= 1e-6) || !(math.Abs(float64(got.Y)+0.8) <= 1e-6) {
		t.Fatalf("move = %v, want (0.6, -0.8)", got)
	}
	// game.yaml's contexts start enabled, so the highest one, menu, selects the set; a context without a set of its own is passed over.
	if got := drv.ActiveActionSet(pad); got != "menu" || b.ActionSet() != "menu" {
		t.Fatalf("active set = %q (bridge %q), want menu", got, b.ActionSet())
	}
	actions.PushContext(input.InputContext{Name: "cutscene", Priority: 100})
	b.Poll()
	if got := drv.ActiveActionSet(pad); got != "menu" {
		t.Fatalf("active set under a context without a set = %q, want menu", got)
	}
	actions.SetContextEnabled("menu", false)
	b.Poll()
	if got := drv.ActiveActionSet(pad); got != "driving" {
		t.Fatalf("active set = %q, want driving", got)
	}
	actions.SetContextEnabled("driving", false)
	b.Poll()
	if got := drv.ActiveActionSet(pad); got != DefaultInputActionSet {
		t.Fatalf("active set with no context = %q, want default", got)
	}

	drv.SetDigitalAction(pad, "jump", false)
	b.Poll()
	actions.Step()
	if actions.Pressed("jump") || !actions.JustReleased("jump") {
		t.Fatal("jump still pressed after Steam let it go")
	}

	drv.SetDigitalAction(pad, "brake", true)
	b.Poll()
	actions.Step()
	drv.DisconnectController(pad)
	b.Poll()
	actions.Step()
	if b.Active() || actions.Pressed("brake") || actions.Axis("lookX") != 0 || actions.Vector("move") != (math2d.Vec2{}) {
		t.Fatalf("after disconnect: active %v, brake %v, lookX %v, move %v; want all released", b.Active(), actions.Pressed("brake"), actions.Axis("lookX"), actions.Vector("move"))
	}
}

// TestInputBridgeTakesTheStrongestControllerAndAnyPress checks that with two controllers a digital action is pressed by either and an analog action reads the controller pushing it furthest.
func TestInputBridgeTakesTheStrongestControllerAndAnyPress(t *testing.T) {
	drv := NewFakeDriver()
	b, actions := openBridge(t, drv)
	drv.ConnectController(1, SteamInputXboxOne)
	drv.ConnectController(2, SteamInputPS5)
	drv.SetDigitalAction(2, "fire", true)
	drv.SetAnalogAction(1, "lookX", 0.2, 0)
	drv.SetAnalogAction(2, "lookX", -0.75, 0)
	b.Poll()
	actions.Step()
	if !actions.Pressed("fire") {
		t.Fatal("fire held on the second controller not pressed")
	}
	if got := actions.Axis("lookX"); got != -0.75 {
		t.Fatalf("lookX = %v, want -0.75", got)
	}
	if got := b.ControllerType().DeviceKind(); got != input.DeviceGamepadXbox {
		t.Fatalf("first controller kind = %v, want xbox", got)
	}
}

// TestInputBridgeAppliesVectorInversion checks that a stick vector's invertX and invertY from game.yaml negate Steam's reading, as they negate the game's own stick reading.
func TestInputBridgeAppliesVectorInversion(t *testing.T) {
	drv := NewFakeDriver()
	r := newTestRoot(t)
	steam := openFake(t, r.root, drv)
	f := &project.File{Input: &project.Input{Vectors: []project.Vector{
		{Name: "aim", Stick: "right", InvertY: true},
		{Name: "pan", Stick: "left", InvertX: true},
	}}}
	actions := input.NewActions()
	f.BindInput(actions)
	m, err := InputActionsFor(f.Input)
	if err != nil {
		t.Fatal(err)
	}
	b, err := steam.OpenInput(actions, m)
	if err != nil {
		t.Fatalf("OpenInput: %v", err)
	}
	t.Cleanup(b.Close)

	drv.ConnectController(1, SteamInputSteamDeck)
	drv.SetAnalogAction(1, "aim", 0.6, 0.8)
	drv.SetAnalogAction(1, "pan", 0.6, 0.8)
	b.Poll()
	actions.Step()
	// Steam's y is positive up and the game's positive down, so an unflipped (0.6, 0.8) reads (0.6, -0.8).
	if got := actions.Vector("aim"); !(math.Abs(float64(got.X)-0.6) <= 1e-6) || !(math.Abs(float64(got.Y)-0.8) <= 1e-6) {
		t.Fatalf("aim = %v, want (0.6, 0.8) with invertY", got)
	}
	if got := actions.Vector("pan"); !(math.Abs(float64(got.X)+0.6) <= 1e-6) || !(math.Abs(float64(got.Y)+0.8) <= 1e-6) {
		t.Fatalf("pan = %v, want (-0.6, -0.8) with invertX", got)
	}
}

func TestInputBridgeOriginsAndBindingPanel(t *testing.T) {
	drv := NewFakeDriver()
	drv.OriginNames = map[int32]string{3: "A Button", 4: "B Button", 40: "Left Stick"}
	drv.OriginGlyphs = map[int32]string{3: "/steam/glyphs/a.png"}
	drv.SetActionOrigins("jump", 3, 4)
	drv.SetActionOrigins("move", 40)
	b, _ := openBridge(t, drv)
	if got := b.Origins("jump", GlyphMedium); got != nil {
		t.Fatalf("Origins without a controller = %+v, want nil", got)
	}
	if b.ShowBindingPanel() {
		t.Fatal("ShowBindingPanel succeeded without a controller")
	}

	drv.ConnectController(9, SteamInputSteamDeck)
	b.Poll()
	want := []ActionOrigin{{ID: 3, Name: "A Button", Glyph: "/steam/glyphs/a.png"}, {ID: 4, Name: "B Button"}}
	if got := b.Origins("jump", GlyphMedium); !slices.Equal(got, want) {
		t.Fatalf("Origins(jump) = %+v, want %+v", got, want)
	}
	if got := b.Origins("move", GlyphSmall); !slices.Equal(got, []ActionOrigin{{ID: 40, Name: "Left Stick"}}) {
		t.Fatalf("Origins(move) = %+v", got)
	}
	if got := b.Origins("unknown", GlyphSmall); got != nil {
		t.Fatalf("Origins(unknown) = %+v, want nil", got)
	}
	if !b.ShowBindingPanel() || !slices.Equal(drv.BindingPanels(), []uint64{9}) {
		t.Fatalf("binding panels = %v, want [9]", drv.BindingPanels())
	}
}

func TestInputBridgeClose(t *testing.T) {
	drv := NewFakeDriver()
	b, actions := openBridge(t, drv)
	drv.ConnectController(1, SteamInputSteamDeck)
	drv.SetDigitalAction(1, "jump", true)
	b.Poll()
	actions.Step()
	b.Close()
	actions.Step()
	if drv.SteamInputInitialized() || actions.Pressed("jump") || b.Active() {
		t.Fatal("Close left Steam Input initialized or jump pressed")
	}
	b.Poll()
	b.Close()
}

func TestOpenInputWithoutSteamInput(t *testing.T) {
	off := NewFakeDriver()
	off.SteamInputUnavailable = true
	r := newTestRoot(t)
	steam := openFake(t, r.root, off)
	if _, err := steam.OpenInput(input.NewActions(), InputActions{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("OpenInput with Steam Input unavailable = %v, want ErrUnavailable", err)
	}
}

func TestSteamInputTypeDeviceKind(t *testing.T) {
	for typ, want := range map[SteamInputType]input.DeviceKind{
		SteamInputSteamDeck:       input.DeviceGamepadSteamDeck,
		SteamInputPS4:             input.DeviceGamepadPlayStation,
		SteamInputSwitchPro:       input.DeviceGamepadNintendo,
		SteamInputXbox360:         input.DeviceGamepadXbox,
		SteamInputSteamController: input.DeviceGamepadGeneric,
		SteamInputUnknown:         input.DeviceGamepadGeneric,
	} {
		if got := typ.DeviceKind(); got != want {
			t.Errorf("%d.DeviceKind() = %v, want %v", typ, got, want)
		}
	}
}
