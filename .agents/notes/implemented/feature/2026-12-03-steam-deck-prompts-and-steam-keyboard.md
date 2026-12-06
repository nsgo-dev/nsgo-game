# Agent Note: Steam Deck prompts and Steam's keyboard through the game layer

Status: implemented

## Problem

On a Steam Deck, Steam Input hands the game a virtual Xbox pad, so the name-based detection from [the Deck input kind](2026-11-28-steam-deck-input-kind.md) reports Xbox and prompts show Xbox glyphs. A focused `gameui` text field opened only the in-game `OnScreenKeyboard`, while Valve's Deck Verified review expects the game to bring up Steam's keyboard. `steamworks.Client` already wrapped `ShowGamepadTextInput` and its dismissal callback, but nothing connected it, or `RunningOnSteamDeck`, to `input` and `gameui`, and `pkg/online` is a group that `input` and `gameui` never import ([repository layout](../architecture/2026-11-27-repository-layout-2.md)).

## Decision

- `input.DeviceTracker.SetGamepadOverride(kind)` makes every gamepad the tracker records count as `kind`. `OnGamepadActivity` now goes through `OnGamepad`, and `OnGamepad` is the one place the override applies, so the settings menu, `Layers`, touch controls and any caller that reports pads all see it. Setting it switches a current gamepad device at once; a non-gamepad kind clears it. The game calls it with `DeviceGamepadSteamDeck` when `steamworks.Client.RunningOnSteamDeck` is true.
- `gameui.Root.SystemKeyboard` is a function field of type `gameui.SystemKeyboard(req SystemKeyboardRequest, done func(text string, submitted bool)) bool`. `SystemKeyboardRequest` also carries `Bounds` (`Root.FieldWindowBounds(target)`), so floating keyboards can stay clear of the focused field. When gamepad text entry starts (the same `shouldOpenOnScreenKeyboard` gate), `Root.Activate` asks it first and opens `OnScreenKeyboard` only when it is nil or returns false. The result goes through `applyUserEdit`, so the field's filter, length limit, undo history and `OnChange` apply as they do for typed text; `OnScreenKeyboard.SubmitOnDone` decides whether a submitted result also fires `OnSubmit`. One request is outstanding per `Root`: a second confirm while it waits opens nothing, and a stale or second `done` is ignored.
- `steamworks.Client.ShowTextInput(desc, existing, maxChars, multiLine, password, done)` opens Steam's modal gamepad keyboard and calls `done` once from the frame pump. It refuses while an earlier request is open, because Steam's dismissal callback carries no request ID; a `maxChars` of 0 becomes 1024, because Steam requires a limit. For Valve's floating keyboard, `FloatingTextInputDriver` (implemented optionally by `desktopDriver` and `FakeDriver`) backs `Client.ShowFloatingGamepadTextInput`, `DismissFloatingGamepadTextInput`, `OnFloatingGamepadTextInputDismissed` (`CallbackFloatingGamepadTextInputDismissed = 738`), and `Client.ShowFloatingTextInput`, which delivers one dismissal callback while ordinary key events type into the focused field (`done("", false)` clears `SystemKeyboardOpen` without overwriting typed text). The game wires either keyboard with a short closure, which the docs, `TestSimulatedDeckTextFieldOpensSteamKeyboard`, and `TestSimulatedDeckFloatingKeyboardAndDefaultWindow` show.

## Alternatives considered

- **Detect the Deck inside `input` from the `SteamDeck=1` environment variable.** It needs no Steamworks, but it is undocumented Steam behavior, cannot be simulated through `steamworks.FakeDriver`, and would change prompts by device without the game asking. The override keeps the decision with the game.
- **`gameui` calls `steamworks` directly.** It removes the wiring closure, but it makes a UI package import `pkg/online` and link Steamworks into every game with a text field.
- **Steam's floating keyboard only (`ShowFloatingGamepadTextInput`).** It is Valve's newer Deck keyboard and types into the focused field through ordinary key events, so both modal (`ShowTextInput`) and floating (`ShowFloatingTextInput`) keyboards are exposed, keeping modal `ShowTextInput` available where direct key delivery under gamescope has not yet been verified on hardware.

## Consequences

- A Deck shows Deck prompts and Steam's keyboard with two calls in the game's setup, and off a Deck nothing changes: the override stays unset and `ShowTextInput` fails outside Big Picture, so `OnScreenKeyboard` opens as before.
- The override applies to every gamepad, so an external PlayStation pad plugged into a Deck also shows Deck prompts, unless the game sets it from `steamworks.InputBridge.ControllerType`, which reads `ISteamInput::GetInputTypeForHandle` ([Steam Input actions](2026-12-04-steam-input-actions.md)).
- Not verified on a Deck: Steam's modal and floating keyboards were exercised only through `FakeDriver`.
- Companion parts of #1765: Steam Input's actions file, action sets and origins are in [Steam Input actions](2026-12-04-steam-input-actions.md), and the 1280x800 full-screen default on a Deck is in [window fullscreen policy](2026-11-30-window-fullscreen.md).
