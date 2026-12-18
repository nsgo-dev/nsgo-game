package input_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestHapticsPresetsAndPause(t *testing.T) {
	var events []struct{ low, high float32 }
	h := input.NewHaptics(nil)
	h.GamepadRumble = func(low, high float32, _ time.Duration) {
		events = append(events, struct{ low, high float32 }{low, high})
	}
	h.PlayPreset(input.PresetHeavyHit)
	if !h.Rumbling() || len(events) != 1 || events[0].low != 0.9 {
		t.Fatalf("heavy hit = rumbling %v events %+v", h.Rumbling(), events)
	}
	h.SetPaused(true)
	if !h.Paused() || h.Rumbling() || len(events) != 2 || events[1].low != 0 {
		t.Fatalf("pause = paused %v rumbling %v events %+v", h.Paused(), h.Rumbling(), events)
	}
	h.PlayPreset(input.PresetHit)
	if h.Rumbling() {
		t.Fatal("paused haptics started a preset")
	}
	h.SetPaused(false)
	h.PlayPreset(input.PresetExplosion)
	if !h.Rumbling() {
		t.Fatal("unpaused haptics did not start explosion")
	}
}

func TestHapticsPresetRespectsVibrationScale(t *testing.T) {
	var low, high float32
	h := input.NewHaptics(nil)
	h.GamepadRumble = func(l, hi float32, _ time.Duration) { low, high = l, hi }
	h.SetVibrationScale(0.5)
	h.PlayPreset(input.PresetHit)
	if low != 0.225 || high != 0.15 {
		t.Fatalf("scaled hit = (%v, %v), want (0.225, 0.15)", low, high)
	}
}

func TestRumblePresetSteps(t *testing.T) {
	presets := []struct {
		preset    input.RumblePreset
		wantSteps int
	}{
		{input.PresetHit, 1},
		{input.PresetHeavyHit, 1},
		{input.PresetExplosion, 3},
		{input.PresetEngine, 1},
	}
	for _, tc := range presets {
		steps := tc.preset.Steps()
		if len(steps) != tc.wantSteps {
			t.Fatalf("%s Steps() len = %d, want %d", tc.preset, len(steps), tc.wantSteps)
		}
		orig := steps[0]
		steps[0].LowFreq = 0
		if fresh := tc.preset.Steps(); fresh[0] != orig {
			t.Fatalf("%s Steps() shared mutable backing slice: got %+v, want %+v", tc.preset, fresh[0], orig)
		}
	}
	if got := input.RumblePreset("unknown").Steps(); got != nil {
		t.Fatalf("unknown preset Steps() = %+v, want nil", got)
	}
}

func TestHapticsLocalMultiplayerGamepadRumbleAndPhoneFallback(t *testing.T) {
	var (
		h      *input.Haptics
		played []core.Haptic
	)
	players := input.NewPlayers(3)
	players.AssignGamepad(0, 1)
	players.AssignGamepad(1, 2)
	players.AssignPointer(2)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		h = input.NewHaptics(cx)
		h.PulseInterval = 50 * time.Millisecond
		h.OnHaptic = func(k core.Haptic) { played = append(played, k) }
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Gamepads: true}))

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0x045e, 0x02ea, true)
	app.ConnectGamepad(2, "DualSense Wireless Controller")
	app.SetGamepadInfo(2, gamepad.FamilyPlayStation, 0x054c, 0x0ce6, true)

	p0, p1, p2 := players.Player(0), players.Player(1), players.Player(2)
	if id, ok := h.For(p0).GamepadID(); !ok || id != 1 {
		t.Fatalf("P0 GamepadID = (%d, %v), want (1, true)", id, ok)
	}
	if id, ok := h.For(p1).GamepadID(); !ok || id != 2 {
		t.Fatalf("P1 GamepadID = (%d, %v), want (2, true)", id, ok)
	}
	if id, ok := h.For(p2).GamepadID(); ok {
		t.Fatalf("P2 GamepadID = (%d, %v), want (0, false)", id, ok)
	}
	p0First := h.For(p0)
	p0Second := h.For(p0)
	if p0First != p0Second {
		t.Fatal("Haptics.For did not return cached instance for same player")
	}

	// Player 0 hits -> only pad 1 rumbles, no phone haptic.
	app.Post(func() {
		h.For(p0).PlayPreset(input.PresetHit)
	})
	app.Settle()

	wantAfterP0 := []gamepad.RumbleEvent{
		{ID: 1, LowFreq: 0.45, HighFreq: 0.3, Duration: 45 * time.Millisecond},
	}
	if got := app.GamepadRumbles(); !slices.Equal(got, wantAfterP0) {
		t.Fatalf("after P0 PresetHit, GamepadRumbles = %+v, want %+v", got, wantAfterP0)
	}
	if len(played) != 0 {
		t.Fatalf("pad player P0 emitted phone haptics: %v", played)
	}
	if !h.Rumbling() || !h.For(p0).Rumbling() || h.For(p1).Rumbling() {
		t.Fatalf("rumbling state = (root=%v, p0=%v, p1=%v), want (true, true, false)", h.Rumbling(), h.For(p0).Rumbling(), h.For(p1).Rumbling())
	}

	// Player 1 heavy hit -> only pad 2 rumbles, pad 1 untouched, no phone haptic.
	app.Post(func() {
		h.For(p1).PlayPreset(input.PresetHeavyHit)
	})
	app.Settle()

	wantAfterP1 := []gamepad.RumbleEvent{
		{ID: 1, LowFreq: 0.45, HighFreq: 0.3, Duration: 45 * time.Millisecond},
		{ID: 2, LowFreq: 0.9, HighFreq: 0.65, Duration: 90 * time.Millisecond},
	}
	if got := app.GamepadRumbles(); !slices.Equal(got, wantAfterP1) {
		t.Fatalf("after P1 PresetHeavyHit, GamepadRumbles = %+v, want %+v", got, wantAfterP1)
	}
	if len(played) != 0 {
		t.Fatalf("pad player P1 emitted phone haptics: %v", played)
	}

	// Player 2 (no pad) heavy hit -> triggers PlayHaptic, no gamepad rumble event.
	app.Post(func() {
		h.For(p2).PlayPreset(input.PresetHeavyHit)
	})
	app.Settle()

	if got := app.GamepadRumbles(); len(got) != 2 {
		t.Fatalf("padless player P2 emitted gamepad rumble: %+v", got)
	}
	if !slices.Equal(played, []core.Haptic{core.HapticHeavy}) {
		t.Fatalf("padless player P2 haptics = %v, want [HapticHeavy]", played)
	}

	// Update 50ms: P0 (45ms) finishes and stops pad 1; P1 (90ms) stays active without phone pulses; P2 pulses again at 50ms.
	app.Post(func() {
		h.Update(50 * time.Millisecond)
	})
	app.Settle()

	if h.For(p0).Rumbling() || !h.For(p1).Rumbling() || !h.For(p2).Rumbling() {
		t.Fatalf("after 50ms: rumbling = (p0=%v, p1=%v, p2=%v), want (false, true, true)",
			h.For(p0).Rumbling(), h.For(p1).Rumbling(), h.For(p2).Rumbling())
	}
	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("pad 1 did not stop after duration: (%+v, %v)", last, ok)
	}
	if last, ok := app.LastGamepadRumble(2); !ok || last.Stopped {
		t.Fatalf("pad 2 stopped early: (%+v, %v)", last, ok)
	}
	if !slices.Equal(played, []core.Haptic{core.HapticHeavy, core.HapticHeavy}) {
		t.Fatalf("after 50ms, phone haptics = %v, want 2 HapticHeavy pulses", played)
	}

	// SetPaused(true) stops P1's gamepad rumble and P2's phone pattern immediately, and suppresses new feedback.
	app.Post(func() {
		h.SetPaused(true)
	})
	app.Settle()

	if h.Rumbling() || h.For(p1).Rumbling() || h.For(p2).Rumbling() {
		t.Fatalf("SetPaused(true) left patterns running: root=%v p1=%v p2=%v", h.Rumbling(), h.For(p1).Rumbling(), h.For(p2).Rumbling())
	}
	if last, ok := app.LastGamepadRumble(2); !ok || !last.Stopped {
		t.Fatalf("SetPaused(true) did not stop pad 2: (%+v, %v)", last, ok)
	}
	rumblesBefore := len(app.GamepadRumbles())
	hapticsBefore := len(played)
	app.Post(func() {
		h.For(p0).PlayPreset(input.PresetHit)
		h.For(p1).Rumble(1, 1, time.Second)
		h.For(p2).PlayPreset(input.PresetHeavyHit)
		h.For(p2).Heavy()
		h.Update(50 * time.Millisecond)
	})
	app.Settle()
	if len(app.GamepadRumbles()) != rumblesBefore || len(played) != hapticsBefore {
		t.Fatalf("paused haptics emitted feedback: rumbles=%d->%d haptics=%d->%d",
			rumblesBefore, len(app.GamepadRumbles()), hapticsBefore, len(played))
	}

	// Unpausing allows feedback again.
	app.Post(func() {
		h.SetPaused(false)
		h.For(p1).PlayPreset(input.PresetHit)
	})
	app.Settle()
	if last, ok := app.LastGamepadRumble(2); !ok || last.Stopped || last.LowFreq != 0.45 {
		t.Fatalf("after unpause, pad 2 last rumble = (%+v, %v), want active PresetHit", last, ok)
	}
}

func TestHapticsPlayerMethodAndLoopOnPause(t *testing.T) {
	players := input.NewPlayers(2)
	players.AssignGamepad(0, 1)
	players.AssignGamepad(1, 2)

	// Calling Player.Haptics() before WatchGamepads must still bind once WatchGamepads runs.
	p0Haptics := players.Player(0).Haptics()

	var loop *gameloop.Loop
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		players.WatchGamepads(cx)
		loop = &gameloop.Loop{
			Rate:    60,
			OnPause: players.SetPaused,
		}
		loop.Run(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Gamepads: true}))

	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)
	app.ConnectGamepad(2, "Pad 2")
	app.SetGamepadInfo(2, gamepad.FamilyXbox, 0, 0, true)

	// Multi-step PresetExplosion on player 0: burst (100ms) -> pause (70ms) -> tail (140ms).
	app.Post(func() {
		p0Haptics.PlayPreset(input.PresetExplosion)
	})
	app.Settle()

	if last, ok := app.LastGamepadRumble(1); !ok || last.Stopped || last.LowFreq != 1 || last.HighFreq != 0.8 || last.Duration != 100*time.Millisecond {
		t.Fatalf("explosion step 0 = (%+v, %v)", last, ok)
	}
	if _, ok := app.LastGamepadRumble(2); ok {
		t.Fatalf("pad 2 received unexpected rumble: %+v", app.GamepadRumbles())
	}

	// Advance into the silent pause step -> motors stop.
	app.Post(func() {
		players.Haptics().Update(100 * time.Millisecond)
	})
	app.Settle()
	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("explosion silent pause did not stop pad 1: (%+v, %v)", last, ok)
	}

	// Advance into the fade-out tail step -> pad 1 rumbles weaker.
	app.Post(func() {
		players.Haptics().Update(70 * time.Millisecond)
	})
	app.Settle()
	if last, ok := app.LastGamepadRumble(1); !ok || last.Stopped || last.LowFreq != 0.45 || last.HighFreq != 0.3 || last.Duration != 140*time.Millisecond {
		t.Fatalf("explosion step 2 = (%+v, %v)", last, ok)
	}

	// Pausing the game loop calls players.SetPaused(true), stopping player 0's pad immediately.
	app.Post(func() {
		loop.SetPaused(true)
	})
	app.Settle()
	if !players.Haptics().Paused() || !p0Haptics.Paused() || players.Haptics().Rumbling() {
		t.Fatalf("loop pause state: paused=%v p0Paused=%v rumbling=%v", players.Haptics().Paused(), p0Haptics.Paused(), players.Haptics().Rumbling())
	}
	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("loop pause did not stop pad 1: (%+v, %v)", last, ok)
	}
}

func TestHapticsStrengthScalingHardwareAndPhoneHaptics(t *testing.T) {
	var (
		hPad   *input.Haptics
		hPhone *input.Haptics
		played []core.Haptic
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		hPad = input.NewHaptics(cx)
		hPad.SelectGamepad(1)
		hPhone = input.NewHaptics(cx)
		hPhone.OnHaptic = func(k core.Haptic) { played = append(played, k) }
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Gamepads: true}))

	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)

	// Strength 0.5 halves controller motor values and steps phone impact haptics down a level.
	app.Post(func() {
		hPad.SetVibrationScale(0.5)
		hPad.Rumble(0.8, 0.4, 200*time.Millisecond)

		hPhone.SetVibrationScale(0.5)
		hPhone.Heavy()
		hPhone.Rigid()
		hPhone.Medium()
		hPhone.Light()
		hPhone.Selection()
		hPhone.Success()

		hPhone.SetVibrationScale(0.25)
		hPhone.Heavy()
		hPhone.Rigid()
	})
	app.Settle()

	if last, ok := app.LastGamepadRumble(1); !ok || last.Stopped || last.LowFreq != 0.4 || last.HighFreq != 0.2 || last.Duration != 200*time.Millisecond {
		t.Fatalf("scaled pad rumble = (%+v, %v), want low=0.4 high=0.2 dur=200ms", last, ok)
	}
	wantHaptics := []core.Haptic{
		core.HapticMedium,
		core.HapticMedium,
		core.HapticLight,
		core.HapticLight,
		core.HapticSelection,
		core.HapticSuccess,
		core.HapticLight,
		core.HapticSoft,
	}
	if !slices.Equal(played, wantHaptics) {
		t.Fatalf("scaled phone haptics = %v, want %v", played, wantHaptics)
	}

	// Strength 0 stops running rumble immediately and sends nothing afterwards.
	app.Post(func() {
		hPad.SetVibrationScale(0)
		hPhone.SetVibrationScale(0)
	})
	app.Settle()

	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("SetVibrationScale(0) did not stop pad 1: (%+v, %v)", last, ok)
	}
	rumblesBefore := len(app.GamepadRumbles())
	hapticsBefore := len(played)
	app.Post(func() {
		hPad.Rumble(1, 1, 200*time.Millisecond)
		hPad.PlayPreset(input.PresetExplosion)
		hPhone.Heavy()
		hPhone.Selection()
		hPhone.PlayPreset(input.PresetHit)
	})
	app.Settle()

	if len(app.GamepadRumbles()) != rumblesBefore || len(played) != hapticsBefore {
		t.Fatalf("scale 0 emitted feedback: rumbles=%d->%d haptics=%d->%d",
			rumblesBefore, len(app.GamepadRumbles()), hapticsBefore, len(played))
	}
}

func TestHapticsSelectGamepadClearAndOverride(t *testing.T) {
	var (
		h         *input.Haptics
		played    []core.Haptic
		overrides []struct{ low, high float32 }
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		h = input.NewHaptics(cx)
		h.OnHaptic = func(k core.Haptic) { played = append(played, k) }
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Gamepads: true}))

	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)
	app.ConnectGamepad(2, "Pad 2")
	app.SetGamepadInfo(2, gamepad.FamilyXbox, 0, 0, true)

	app.Post(func() {
		h.SelectGamepad(1)
		h.Rumble(0.6, 0.4, 200*time.Millisecond)
		// Switching target stops pad 1 first.
		h.SelectGamepad(2)
		h.Rumble(0.5, 0.5, 200*time.Millisecond)
		// Clearing target stops pad 2 and falls back to phone haptics.
		h.ClearGamepad()
		h.PlayPreset(input.PresetHit)
	})
	app.Settle()

	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("switching away from pad 1 did not stop it: (%+v, %v)", last, ok)
	}
	if last, ok := app.LastGamepadRumble(2); !ok || !last.Stopped {
		t.Fatalf("ClearGamepad did not stop pad 2: (%+v, %v)", last, ok)
	}
	if !slices.Equal(played, []core.Haptic{core.HapticMedium}) {
		t.Fatalf("after ClearGamepad, phone haptics = %v, want [HapticMedium]", played)
	}

	// Setting GamepadRumble overrides gamepad.Rumble even when a pad is selected.
	rumblesBefore := len(app.GamepadRumbles())
	app.Post(func() {
		h.SelectGamepad(1)
		h.GamepadRumble = func(low, high float32, _ time.Duration) {
			overrides = append(overrides, struct{ low, high float32 }{low, high})
		}
		h.Rumble(0.7, 0.3, 100*time.Millisecond)
		h.StopRumble()
	})
	app.Settle()

	if len(app.GamepadRumbles()) != rumblesBefore {
		t.Fatalf("GamepadRumble override still called hardware gamepad.Rumble: %+v", app.GamepadRumbles())
	}
	if len(overrides) != 2 || overrides[0].low != 0.7 || overrides[1].low != 0 {
		t.Fatalf("GamepadRumble override calls = %+v", overrides)
	}
}

func TestHapticsDisconnectFallbackRoutesToPhone(t *testing.T) {
	players := input.NewPlayers(1)
	players.AssignGamepad(0, 1)
	players.SetDisconnectPolicy(input.DisconnectPolicy{
		FallbackToKeyboardTouch: true,
	})

	var played []core.Haptic
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		players.WatchGamepads(cx)
		players.Haptics().OnHaptic = func(k core.Haptic) { played = append(played, k) }
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Gamepads: true}))

	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)
	app.Post(func() {
		players.Step()
		players.Player(0).Haptics().PlayPreset(input.PresetHit)
	})
	app.Settle()
	if len(app.GamepadRumbles()) != 1 || len(played) != 0 {
		t.Fatalf("connected pad: rumbles=%+v played=%v", app.GamepadRumbles(), played)
	}

	// Disconnect triggers fallback -> phone haptics take over.
	app.DisconnectGamepad(1)
	app.Post(func() {
		players.Step()
		players.Player(0).Haptics().PlayPreset(input.PresetHeavyHit)
	})
	app.Settle()
	if !players.Player(0).FallbackActive() {
		t.Fatal("expected player 0 to enter fallback after disconnect")
	}
	if _, ok := players.Player(0).Haptics().GamepadID(); ok {
		t.Fatal("player in fallback still reported GamepadID")
	}
	if !slices.Equal(played, []core.Haptic{core.HapticHeavy}) {
		t.Fatalf("fallback phone haptics = %v, want [HapticHeavy]", played)
	}

	// Reconnect exits fallback -> hardware gamepad rumble resumes.
	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)
	app.Post(func() {
		players.Step()
		players.Player(0).Haptics().PlayPreset(input.PresetHit)
	})
	app.Settle()
	if last, ok := app.LastGamepadRumble(1); !ok || last.Stopped || last.LowFreq != 0.45 {
		t.Fatalf("after reconnect, last rumble = (%+v, %v), want active PresetHit", last, ok)
	}
	if len(played) != 1 {
		t.Fatalf("reconnected pad emitted extra phone haptics: %v", played)
	}
}

func TestHapticsSaveLoadJSONAndLegacyBool(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} })

	h := input.NewHaptics(nil)
	h.SetEnabled(true)
	h.SetVibrationScale(0.3)

	if err := h.Save(app.Storage(), "haptics"); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	firstRaw, ok := app.Storage().GetItem("haptics")
	if !ok {
		t.Fatal("Save did not write key")
	}

	restored := input.NewHaptics(nil)
	loaded, err := restored.Load(app.Storage(), "haptics")
	if err != nil || !loaded {
		t.Fatalf("Load = (%v, %v), want (true, nil)", loaded, err)
	}
	if !restored.Enabled || restored.VibrationScale() != float32(0.3) {
		t.Fatalf("restored = (Enabled=%v, Scale=%v), want (true, 0.3)", restored.Enabled, restored.VibrationScale())
	}

	// Round-trip save is byte-identical.
	if err := restored.Save(app.Storage(), "haptics.rt"); err != nil {
		t.Fatalf("round-trip Save failed: %v", err)
	}
	secondRaw, _ := app.Storage().GetItem("haptics.rt")
	if firstRaw != secondRaw {
		t.Fatalf("non-deterministic Save round-trip: %q != %q", firstRaw, secondRaw)
	}

	// Disabled + scale 0 round-trips cleanly.
	h.SetEnabled(false)
	h.SetVibrationScale(0)
	if err := h.Save(app.Storage(), "haptics.off"); err != nil {
		t.Fatalf("Save off failed: %v", err)
	}
	off := input.NewHaptics(nil)
	if ok, err := off.Load(app.Storage(), "haptics.off"); err != nil || !ok || off.Enabled || off.VibrationScale() != 0 {
		t.Fatalf("Load off = (%v, %v) Enabled=%v Scale=%v", ok, err, off.Enabled, off.VibrationScale())
	}

	// Legacy boolean values remain loadable.
	legacyApp := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} },
		nsgotest.Storage(map[string]string{"legacy": "false"}))
	legacy := input.NewHaptics(nil)
	legacy.SetVibrationScale(0.75)
	if ok, err := legacy.Load(legacyApp.Storage(), "legacy"); err != nil || !ok || legacy.Enabled || legacy.VibrationScale() != 0.75 {
		t.Fatalf("legacy Load = (%v, %v) Enabled=%v Scale=%v", ok, err, legacy.Enabled, legacy.VibrationScale())
	}

	// Invalid JSON objects return *loaderr.Error and leave h untouched.
	badCases := []struct {
		name   string
		raw    string
		field  string
		indent bool
	}{
		{"unknown_field", `{"version":1,"enabled":true,"scale":0.5,"extra":1}`, "extra", true},
		{"bad_version", `{"version":2,"enabled":true,"scale":0.5}`, "version", true},
		{"missing_enabled", `{"version":1,"scale":0.5}`, "", true},
		{"scale_out_of_range", `{"version":1,"enabled":true,"scale":1.5}`, "scale", true},
		{"scale_negative", `{"version":1,"enabled":true,"scale":-0.1}`, "scale", true},
		{"trailing_token", `{"version":1,"enabled":true,"scale":0.5} {}`, "", false},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.raw)
			if tc.indent {
				data = loaderrtest.Indent(tc.raw)
			}
			badApp := nsgotest.Start(t, func(cx *core.Scope) core.Node { return core.View{} },
				nsgotest.Storage(map[string]string{"haptics": string(data)}))
			target := input.NewHaptics(nil)
			target.SetEnabled(true)
			target.SetVibrationScale(0.6)
			ok, err := target.Load(badApp.Storage(), "haptics")
			if err == nil || ok {
				t.Fatalf("Load(%s) = (%v, %v), want (false, error)", tc.name, ok, err)
			}
			if !target.Enabled || target.VibrationScale() != 0.6 {
				t.Fatalf("failed Load mutated target: Enabled=%v Scale=%v", target.Enabled, target.VibrationScale())
			}
			if tc.field != "" {
				loaderrtest.ExpectField(t, err, "haptics", data, tc.field)
			} else {
				loaderrtest.Expect(t, err, "haptics", 1)
			}
		})
	}
}

func TestHapticsPlayerTargetChangeMidPatternStopsOldOutput(t *testing.T) {
	var (
		h      *input.Haptics
		played []core.Haptic
	)
	players := input.NewPlayers(1)
	players.AssignGamepad(0, 1)
	players.SetDisconnectPolicy(input.DisconnectPolicy{
		FallbackToKeyboardTouch: true,
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		players.WatchGamepads(cx)
		h = input.NewHaptics(cx)
		h.PulseInterval = 50 * time.Millisecond
		h.OnHaptic = func(k core.Haptic) { played = append(played, k) }
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Gamepads: true}))

	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)

	// Standalone h.For(p0) (not registered via SetHaptics): unassigning mid-pattern stops pad 1 on Update.
	p0 := players.Player(0)
	app.Post(func() {
		players.Step()
		h.For(p0).Rumble(0.8, 0.8, time.Second)
		players.UnassignGamepad(0)
		h.Update(16 * time.Millisecond)
	})
	app.Settle()

	if last, ok := app.LastGamepadRumble(1); !ok || !last.Stopped {
		t.Fatalf("unassigning pad mid-pattern did not stop pad 1: (%+v, %v)", last, ok)
	}
	if h.For(p0).Rumbling() {
		t.Fatal("expected player haptics to stop rumbling after pad unassignment")
	}
	if len(played) != 0 {
		t.Fatalf("unexpected phone haptics while pad was active: %v", played)
	}

	// Reassign pad 1, disconnect into fallback, start a long phone rumble, then reconnect: phone rumble stops.
	app.Post(func() {
		players.AssignGamepad(0, 1)
		players.Step()
	})
	app.Settle()
	app.DisconnectGamepad(1)
	app.Post(func() {
		players.Step()
		players.Player(0).Haptics().Rumble(0.9, 0.9, time.Second)
	})
	app.Settle()
	if !players.Player(0).Haptics().Rumbling() {
		t.Fatal("expected fallback phone rumble to start")
	}
	app.ConnectGamepad(1, "Pad 1")
	app.SetGamepadInfo(1, gamepad.FamilyXbox, 0, 0, true)
	app.Post(func() {
		players.Step()
	})
	app.Settle()
	if players.Player(0).Haptics().Rumbling() {
		t.Fatal("reconnecting pad did not stop active fallback phone rumble")
	}
}

func TestHapticsNilSafety(t *testing.T) {
	var h *input.Haptics
	h.SetEnabled(false)
	h.SetPaused(true)
	h.SetVibrationScale(0.5)
	h.SelectGamepad(1)
	h.ClearGamepad()
	h.Play(core.HapticHeavy)
	h.Rumble(1, 1, time.Second)
	h.PlayPattern(input.RumbleStep{LowFreq: 1, Duration: time.Second})
	h.PlayPreset(input.PresetHit)
	h.StopRumble()
	h.Update(time.Second)
	if h.Paused() || h.Rumbling() || h.VibrationScale() != 0 || h.For(nil) != nil {
		t.Fatal("nil Haptics reported non-zero state")
	}
	if _, ok := h.GamepadID(); ok {
		t.Fatal("nil Haptics reported GamepadID")
	}
	var p *input.Player
	if p.Haptics() != nil {
		t.Fatal("nil Player returned non-nil Haptics")
	}
	var m *input.Players
	if m.Haptics() != nil {
		t.Fatal("nil Players returned non-nil Haptics")
	}
	m.SetHaptics(nil)
	root := input.NewHaptics(nil)
	if root.For(nil) != nil {
		t.Fatal("Haptics.For(nil) returned non-nil")
	}
}
