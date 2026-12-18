---
title: steamworks
description: "Call the Steamworks API from Go: overlay, lobbies, input and Workshop."
group: Build & Release
order: 163
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
```

`steamworks` owns the one Steamworks client a process may have. It loads the Steamworks shared library through `purego` (no cgo or hand-written C), initializes Steamworks once, pumps Steam's callbacks once per display frame on the engine goroutine, and shuts Steamworks down when the last scope that opened it is disposed. [`presence.Steam`](presence.md#steam-rich-presence), [`modding.SteamWorkshop`](modding.md#steam-workshop-workshop), [`achievements`](achievements.md#steamworks-achievements-and-stats), [`leaderboard`](leaderboard.md#steam-leaderboards) and [`steam.NewClientDriver`](steam-stats.md) all attach to the same client instead of initializing Steamworks themselves.

## Opening the client

```go
client, err := steamworks.Open(cx, steamworks.Options{
	AppID:              480, // your Steamworks App ID
	RestartIfNecessary: true,
})
switch {
case errors.Is(err, steamworks.ErrRestartRequired):
	os.Exit(0) // Steam is relaunching the game through the Steam client
case errors.Is(err, steamworks.ErrUnavailable):
	// No library, no running Steam client, or a target without Steam: play without Steam features.
case err != nil:
	return err
}
```

- `Open` loads `libsteam_api.dylib` (beside the executable or in `Contents/Frameworks`), `libsteam_api.so` (beside the executable or in `lib64`) or `steam_api64.dll` (beside the executable), or the file in `Options.LibraryPath`. Bundle the library with `nsgo-natives.yaml` as [Shipping on Steam](steam.md#bundling-the-steamworks-redistributable-nsgo-nativesyaml) describes, and set `steam.app_id` in `nsgo.yaml` for runs outside the Steam client.
- With `RestartIfNecessary` and a non-zero `AppID`, `Open` calls `SteamAPI_RestartAppIfNecessary` first and returns `ErrRestartRequired` when Steam relaunches the game.
- Initialization goes through `SteamAPI_InitFlat`. A failure returns an `*InitError` carrying the `ESteamAPIInitResult` (`InitNoSteamClient`, `InitVersionMismatch`, ...) and Steam's message; it matches `ErrUnavailable`.
- A second `Open` from another scope returns the same `*Client` without initializing again; it refuses a different non-zero `AppID` (`ErrAppIDMismatch`) or a different `Options.Driver` (`ErrDriverConflict`). `Current` returns the open client, or nil.
- Callbacks run through `SteamAPI_ManualDispatch_*` once per display frame. Every event handler below runs inside that frame, on the engine goroutine. When the scope that owns the pump is disposed, the pump moves to another attached scope; when the last one is disposed, `SteamAPI_Shutdown` runs, pending waits fail with `ErrClosed` and the client's methods return zero values.
- On web, iOS, Android and other targets without Steam, `Open` returns `ErrUnavailable` unless `Options.Driver` supplies a driver.

## Events

| Method | Steamworks callback | Event |
| --- | --- | --- |
| `OnOverlay` | `GameOverlayActivated_t` | `OverlayEvent{Active, UserInitiated, AppID}`; `OverlayActive` reports the last state |
| `OnJoin` | `GameRichPresenceJoinRequested_t`, or the `+connect` launch argument | `JoinEvent{FriendID, Connect, FromLaunch}` |
| `OnLobbyJoin` | `GameLobbyJoinRequested_t`, or the `+connect_lobby` launch argument | `LobbyJoinEvent{LobbyID, FriendID, FromLaunch}` |
| `OnShutdown` | `SteamShutdown_t` | `ShutdownEvent{}` |
| `OnGamepadTextInput` | `GamepadTextInputDismissed_t` | `GamepadTextInputEvent{Submitted, Text, AppID}` after `ShowGamepadTextInput` |
| `OnFloatingGamepadTextInputDismissed` | `FloatingGamepadTextInputDismissed_t` | notification when the floating keyboard from `ShowFloatingGamepadTextInput` closes |
| `OnCallback` | any callback ID | a copy of the raw callback struct, for packages that decode their own callbacks (Workshop uses it for `ItemInstalled_t`) |

Each returns a function that unregisters the handler. A join that started the game (`+connect` or `+connect_lobby` in `os.Args`, or in `Options.Args`) is delivered once, with `FromLaunch` set, on the first frame after a handler is registered, so a handler registered after `Open` does not miss it. `LaunchConnect` returns the captured `+connect` value.

## Pausing while the overlay is open

```go
stop := client.PauseOnOverlay(loop)
defer stop()
```

`PauseOnOverlay` pauses a `gameloop.Loop` while the Steam Overlay is open and resumes it when the overlay closes. A pause that was already set when the overlay opened, such as an open pause menu, stays set; `stop` unregisters the handler and resumes the loop only if the helper paused it.

## Identity, overlay and auth tickets

- `SteamID`, `PersonaName`, `AppID`, `RunningOnSteamDeck` and `OverlayEnabled` read the signed-in user and session.
- `ShowTextInput(desc, existing, maxChars, multiLine, password, done)` opens Steam's modal gamepad keyboard (`ShowGamepadTextInput`) and calls `done(text, submitted)` once on the engine goroutine when it closes. It returns false, and never calls `done`, when Steam cannot show the keyboard or an earlier one is still open; a `maxChars` of 0 allows 1024 characters. `ShowFloatingTextInput(mode, x, y, width, height, dismissed)` opens Steam's floating gamepad keyboard (`ShowFloatingGamepadTextInput`, with `FloatingTextInputSingleLine`, `FloatingTextInputMultipleLines`, `FloatingTextInputEmail` or `FloatingTextInputNumeric`) positioned clear of the field's window-space rectangle, sends keystrokes directly to the focused field, and calls `dismissed` once when it closes (`DismissFloatingGamepadTextInput` closes it programmatically). `gameui.Root.SystemKeyboard` (which passes `SystemKeyboardRequest.Bounds`) and `input.DeviceTracker.SetGamepadOverride` use these and `RunningOnSteamDeck` to give a Deck Steam's keyboard and Deck prompts ([gameui](gameui.md), [input](input.md)).
- `OpenOverlay(dialog)` and `OpenOverlayURL(url)` open the overlay to a dialog (`"friends"`, `"achievements"`, ...) or a web page.
- `SetRichPresence` and `ClearRichPresence` write `ISteamFriends` rich presence; `presence.Steam` with `SteamConfig.Client` calls them for you.
- `AuthTicketForWebAPI(ctx, identity)` requests a session ticket with `GetAuthTicketForWebApi` and waits for `GetTicketForWebApiResponse_t`; send `AuthTicket.Hex()` to your server, which checks it with the `ISteamUserAuth/AuthenticateUserTicket` Web API using the same identity. Canceling `ctx` cancels the ticket.
- `AwaitCall(ctx, call, callbackID)` and `OnAPICall(call, callbackID, fn)` wait for or observe `SteamAPICall_t` results delivered by the pump; `ResolveSymbol` and `CallbackPack` let packages bind further flat API functions from the same library.

## Stats, achievements and leaderboards

- **Plain stats** (`client.Stats()`): `GetInt`, `SetInt`, `GetFloat`, `SetFloat`, `UpdateAvgRate(name, countThisSession, sessionLength)` stage INT, FLOAT and AVGRATE stat updates through `ISteamUserStats`; `Store(ctx)` or `StoreAsync(done)` commits them and waits for `UserStatsStored_t`.
- **Achievements**: `GetAchievement`, `SetAchievement`, `ClearAchievement`, `IndicateAchievementProgress` and `StoreStats` / `StoreStatsAsync`. Prefer [`achievements`](achievements.md#steamworks-achievements-and-stats) for YAML-declared achievements with stat mapping, threshold toasts and batched `StoreStats`.
- **Leaderboards**: `FindOrCreateLeaderboard`, `FindLeaderboard`, `UploadLeaderboardScore` (keep-best or force-update, with optional up to 64 `int32` details), `DownloadLeaderboardEntries` (global, around-user, friends) and `FriendPersonaName` (`ISteamFriends::GetFriendPersonaName`), each with both context-blocking and callback (`*Async`) variants. Prefer [`leaderboard`](leaderboard.md#steam-leaderboards) for YAML-declared boards.

## Steam Input

Steam Input lets players bind a game's own actions on any controller in Steam's configurator, switches bindings with the game's mode, and draws Steam's glyphs for whatever they bound. The game declares its actions once, in `game.yaml`'s input map:

1. `go tool game steam actions -appid <id>` writes `game_actions_<id>.vdf`, Steam's in-game actions file, from the input map (`InputActionsFor` and `InputActions.VDF`). Every action becomes a digital action. The `default` set (`DefaultInputActionSet`) holds the top-level actions, and each input context becomes a set holding the top-level actions and its own, because Steam activates one set at a time. Every gamepad axis and every vector with a `stick` becomes an analog stick action in every set; axes over two actions, motion axes and vectors without a stick read their actions. The command refuses a context named `default`, a name with a double quote, backslash or brace, a gamepad axis or vector named like an action, and names that differ only in case, which Steam reads as one. While developing, Steam reads the file from its `controller_config` directory; for release, publish a configuration based on it from the Steamworks partner site. `-check` in CI keeps it current.
2. At run time, `client.OpenInput(actions, m)` starts `ISteamInput` and returns an `*InputBridge`. Call `Poll` once per step before `actions.Step`: while Steam Input has a controller, it activates the set of the highest enabled input context that has one (else `default`), presses and releases the digital actions on the `input.Actions`, sets the gamepad axes and adds stick values to vectors with `SetVector` (Steam's upward y becomes the game's downward y, and `invert`, `invertX` and `invertY` apply). With no controller it lets go of everything, so the game's own gamepad bindings apply. `Close` shuts Steam Input down.

```go
m, err := steamworks.InputActionsFor(projectFile.Input)
if err != nil {
	return err
}
bridge, err := client.OpenInput(actions, m)
if err != nil {
	return err // ErrUnavailable: no Steam Input; the game's own bindings still work
}
cx.Cleanup(bridge.Close)

loop.Update = func(dt float64) {
	bridge.Poll()
	actions.Step()
	if bridge.Active() {
		tracker.SetGamepadOverride(bridge.ControllerType().DeviceKind())
	}
	// ...
}
```

- `Active` reports whether the last `Poll` found a controller, `ActionSet` names the set it activated, and `ControllerType` gives the first controller's `SteamInputType`, whose `DeviceKind` tells the Deck's built-in controls (`DeviceGamepadSteamDeck`) from an Xbox, PlayStation or Nintendo pad plugged into it.
- `Origins(action, size)` lists the controls the player bound an action to in the active set, each with Steam's localized `Name` and the path of its PNG `Glyph` at `GlyphSmall`, `GlyphMedium` or `GlyphLarge`, for prompts.
- `ShowBindingPanel` opens Steam's binding panel, where players rebind the actions; it works in Big Picture, on a Deck, or with the overlay enabled.

## Testing

`NewFakeDriver` returns an in-process `*FakeDriver` implementing `Driver`, `FloatingTextInputDriver`, `UserStatsDriver` and `InputDriver`. Pass it in `Options.Driver`, queue callbacks with `EmitOverlay`, `EmitJoin`, `EmitLobbyJoin`, `EmitShutdown`, `EmitGamepadTextInput`, `EmitFloatingGamepadTextInputDismissed`, `EmitAuthTicket`, `EmitUserStatsStored`, `CompleteAPICall` or `EmitCallback`, seed leaderboards with `SeedLeaderboard` and `SeedLeaderboardScore`, run a display frame, and inspect `InitCount`, `ShutdownCount`, `RichPresence`, `Achievements`, `IntStats`, `FloatStats`, `AvgRateUpdates`, `ProgressToasts`, `StoreStatsCount`, `UploadedScores`, `DownloadRequests`, `GamepadTextInputs`, `FloatingTextInputs` and `FloatingTextDismissals`; set `SteamDeck` to simulate a Deck, `GamepadKeyboardUnavailable` to make the modal keyboard fail, and `FloatingKeyboardUnavailable` to make the floating keyboard fail. For Steam Input, `ConnectController` and `DisconnectController` add and remove controllers, `SetDigitalAction`, `SetAnalogAction` and `SetActionOrigins` drive them, `OriginNames` and `OriginGlyphs` name the origins, `SteamInputUnavailable` makes `OpenInput` fail, and `ActiveActionSet`, `SteamInputInitialized` and `BindingPanels` report what the game asked for.
