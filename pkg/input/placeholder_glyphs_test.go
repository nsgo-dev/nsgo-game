package input_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// glyphDeviceKinds maps each glyph-set device family name to its DeviceKind.
func glyphDeviceKinds() map[string]input.DeviceKind {
	kinds := make(map[string]input.DeviceKind)
	for d := input.DeviceTouch; d <= input.DeviceGamepadSteamDeck; d++ {
		kinds[d.String()] = d
	}
	return kinds
}

// bindingInputs returns one binding of every non-keyboard input a device can press; keyboard bindings carry arbitrary key names and codes, so any keyboard token is reachable.
func bindingInputs(device input.DeviceKind) []input.Input {
	switch {
	case device == input.DeviceTouch:
		return []input.Input{input.TouchRegion(core.Bounds{Size: core.Size{Width: 80, Height: 80}})}
	case device == input.DeviceMouse:
		var ins []input.Input
		for b := core.MouseButtonLeft; b <= core.MouseButtonForward; b++ {
			ins = append(ins, input.MouseButton(b))
		}
		return ins
	case device.IsGamepad():
		var ins []input.Input
		for b := range gamepad.Button(gamepad.ButtonCount) {
			ins = append(ins, input.GamepadButton(b))
		}
		return ins
	default:
		return nil
	}
}

func TestPlaceholderGlyphTokensAreBindingTokens(t *testing.T) {
	set, _, err := placeholder.PromptGlyphs()
	if err != nil {
		t.Fatal(err)
	}
	kinds := glyphDeviceKinds()
	for device, tokens := range set.Devices {
		kind, ok := kinds[device]
		if !ok {
			t.Errorf("device %q is not a DeviceKind name", device)
			continue
		}
		if kind == input.DeviceKeyboard {
			continue
		}
		produced := make(map[string]bool)
		for _, in := range bindingInputs(kind) {
			produced[input.PromptToken(in)] = true
		}
		for token := range tokens {
			if !produced[token] {
				t.Errorf("%s token %q is not one a binding produces", device, token)
			}
		}
	}
}

func TestPlaceholderGlyphsResolveEveryBinding(t *testing.T) {
	set, atlas, err := placeholder.PromptGlyphs()
	if err != nil {
		t.Fatal(err)
	}
	table := input.NewPromptTable()
	table.SetGlyphSet(set)
	for _, device := range []input.DeviceKind{
		input.DeviceTouch, input.DeviceMouse,
		input.DeviceGamepadXbox, input.DeviceGamepadPlayStation, input.DeviceGamepadNintendo, input.DeviceGamepadGeneric, input.DeviceGamepadSteamDeck,
	} {
		tracker := input.NewDeviceTracker(nil, device)
		for _, in := range bindingInputs(device) {
			actions := input.NewActions()
			actions.Bind("probe", in)
			got := table.PromptForBindings("probe", actions, tracker)
			if got.Label == "probe" {
				t.Errorf("%s %q: no prompt in the placeholder glyph set", device, input.PromptToken(in))
				continue
			}
			if _, ok := atlas.Frames[got.Icon]; !ok {
				t.Errorf("%s %q: icon %q has no atlas frame", device, input.PromptToken(in), got.Icon)
			}
		}
	}
}

func TestDefaultPromptTableIconsInPlaceholderAtlas(t *testing.T) {
	_, atlas, err := placeholder.PromptGlyphs()
	if err != nil {
		t.Fatal(err)
	}
	for _, icon := range input.DefaultPromptIcons() {
		if _, ok := atlas.Frames[icon]; !ok {
			t.Errorf("DefaultPromptTable icon %q has no frame in the placeholder atlas", icon)
		}
	}
}
