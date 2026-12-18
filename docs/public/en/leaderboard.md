---
title: leaderboard
description: Submit and show scores on Game Center, Play Games, Steam or your server.
group: Multiplayer & Online
order: 140
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
```

`leaderboard` submits scores to and shows the platform's own leaderboards: Game Center on iOS, iPadOS, tvOS and macOS, Play Games Services on Android, Steamworks `ISteamUserStats` on desktop when a shared [`steamworks.Client`](steamworks.md) is open, Epic Online Services on desktop when a shared [`eos.Platform`](epic.md) is open, friend rankings on WeChat and Douyin mini games through host user cloud storage and the open data context, and a [self-hosted leaderboard service](leaderboard-selfhost.md) through `WithSelfHost`. It lets a game name its boards once in a YAML file instead of passing platform IDs around its code.

## Declaring boards

A catalog maps each board's name in the game to its entry in every platform service it is registered with:

```yaml
version: 3
leaderboards:
  - name: high-score
    gameCenter: com.example.game.high_score
    playGames: CgkIxxxxxxxxxxEAIQAQ
    steam: global_high
    epic: high_score
    miniGame:
      key: best
      order: desc
  - name: fastest-run
    gameCenter: com.example.game.fastest_run
    steam:
      name: fastest_run
      sort: asc
      display: milliseconds
    epic:
      id: fastest_run_board
      stat: fastest_run_ms
    miniGame:
      key: fastest
      order: asc
```

| Field | Meaning |
| --- | --- |
| `version` | Schema version, `1`, `2`, `3` or `4` (older catalogs keep loading unchanged; `version: 2` adds `steam.sort`, `steam.display` and `steam.upload`; `version: 3` adds `epic`; `version: 4` adds `selfHost`) |
| `leaderboards` | The boards, in the order the game lists them |
| `name` | The game's own key for the board; unique, no control characters or surrounding whitespace |
| `gameCenter` | The leaderboard ID registered in App Store Connect; no two boards share one |
| `playGames` | The leaderboard ID the Google Play Console generated; no two boards share one |
| `steam` | Bare Steamworks leaderboard name (default `sort: desc`, `display: numeric`, `upload: keepBest`), or in `version: 2+` a mapping with `name` and optional `sort` (`desc` or `asc`), `display` (`numeric`, `seconds` or `milliseconds`) and `upload` (`keepBest` or `forceUpdate`); no two boards share a Steam name |
| `epic` | In `version: 3`, bare EOS leaderboard ID (when the backing EOS stat has the same name), or a mapping `{id, stat}` naming both the EOS leaderboard ID and the EOS stat ingested by `Submit`; no two boards share an Epic ID |
| `selfHost` | In `version: 4`, the board name on a [self-hosted leaderboard service](leaderboard-selfhost.md); no two boards share one |
| `miniGame` | Friend ranking config for WeChat and Douyin mini games: `key` (host user cloud storage key, unique across boards, at most 128 bytes) and optional `order` (`desc` or `asc`; omitted defaults to `desc`) |
| `newgrounds` | Positive integer Newgrounds.io scoreboard ID (encoded as a decimal string such as `"12345"`), unique across boards |

A board needs at least one platform entry (`gameCenter`, `playGames`, `steam`, `epic`, `selfHost`, `miniGame` or `newgrounds`). Game Center, Play Games, Steam, Epic and self-hosted IDs are at most 100 ASCII letters, digits, `.`, `_` or `-`. A catalog may declare at most 128 `miniGame` keys (`MaxMiniGameKeys`) of at most 128 bytes each (`MaxMiniGameKeyLength`), matching WeChat's user cloud storage limits.

`Parse` refuses unknown fields, duplicate keys, versions outside `1..4`, version 2 Steam fields in a `version: 1` file, `epic` fields in a `version: 1` or `2` file, `selfHost` fields in a file older than `version: 4`, and a second YAML document. `Catalog.Encode` writes the fields in schema order and leaves out absent entries, so a file `Encode` wrote parses and encodes back byte for byte.

## Submitting and showing

```go
//go:embed leaderboards.yaml
var leaderboardsYAML []byte

catalog, err := leaderboard.Parse(leaderboardsYAML)
boards, err := leaderboard.New(cx, catalog)

boards.SignIn(nil) // at launch; the platform may show its own sign-in

// When a run ends:
boards.Submit("high-score", int64(score), func(err error) {
	if err != nil {
		status.Set("Score not submitted")
	}
})

// From a button:
if err := boards.Show("high-score"); err != nil { ... }
```

- `SignIn` signs the local player in and keeps the result in a signal: `Player` and `SignedIn` update views that read them.
- `Submit` sends a score for the signed-in player (`SubmitWithDetails` also attaches up to 64 `int32` detail values on Steam). On Game Center and Play Games the platform keeps each player's best by the board's own sort order; on Steam (`ProviderSteam`), `Service` finds or creates the board using the catalog's `sort` and `display` settings and uploads with `keepBest` (the default) or `forceUpdate`; on mini games (`ProviderMiniGame`), `Service` writes through host user cloud storage (`setUserCloudStorage`) only when the new score improves on the player's previous best for the board's `order` (caching the best locally in `cx.Storage()` across restarts), so a game can submit every finished run.
- `Show` opens the platform's leaderboard UI (on `ProviderSteam`, it opens the Steam Overlay `"stats"` dialog). On mini games, `Show` presents the open data context friend ranking over the full game view; `ShowIn(name, bounds)` places it in a specific `core.Bounds` rectangle, and `Hide()` removes it.
- `Scores` loads ranked rows for a game that draws its own board. `Query` chooses `Global` or `Friends`, `AroundPlayer` (centers the range around the signed-in player on `ProviderSteam`), `AllTime`, `Week` or `Today`, and a limit (25 by default, at most 100). On `ProviderMiniGame`, `Scores` (including `Friends`) always answers `ErrUnsupported` because friend cloud storage is isolated inside the open data context and never returned to the game.

Every callback runs on the engine goroutine after the call that started it has returned, so it can set signals directly.

## Mini games (WeChat and Douyin)

Inside a mini program host (`cx.Env().CanSignInMiniProgram()`), `ProviderFor(cx.Env())` selects `ProviderMiniGame` even when the device OS is iOS or Android, so a WeChat or Douyin mini game never reports Game Center or Play Games.

- On `js/wasm` builds, `New` automatically bridges `nsgoMP.api`, `wx` or `tt` when `setUserCloudStorage` is present. `Submit` encodes each score in WeChat's `{"wxgame":{"score":...,"update_time":...}}` format (`EncodeMiniGameScore` / `DecodeMiniGameScore`) within the 1 KiB KV pair limit (`MaxMiniGameValueBytes`), and `Show` / `ShowIn` / `Hide` forward layout and key messages to `getOpenDataContext().postMessage` (or NSGo's open data context bridge when present).
- Because a mini program's friend data cannot be read from the main game scope, use `Show` / `ShowIn` and `Hide` to display the host's open data context ranking rather than `Scores`.
- `SignIn` asks the host for a login (`cx.SignInMiniProgram`) and, on success, signs in a `Player` with `Authenticated` set and an empty `ID` and `DisplayName`: the host's login code is a short-lived credential for the game's server, not a player identity. A game that needs the player's identity calls `cx.SignInMiniProgram` itself and exchanges the code on its server. `Submit` does not need `SignIn` here.
- Until NSGo composites the open data context itself (nsgo-dev/nsgo#2672), the game ships the open data context script: it receives `{type: "nsgo.leaderboard.show", key, order, x, y, width, height}` and `{type: "nsgo.leaderboard.hide"}` messages and draws the ranking from `getFriendCloudStorage`. The `setUserCloudStorage` and `getOpenDataContext` APIs exist only in mini games; in a mini program, which is what NSGo builds today, no host is found, `Available` is false, and every call reports `ErrUnsupported`.

## Platforms without a game service

`ProviderFor(env)` and `Service.Provider()` name the service the game runs against (`ProviderGameCenter`, `ProviderPlayGames`, `ProviderMiniGame`, `ProviderSteam` or `ProviderNone`). When `env.Simulated()` is true without a mini program host (such as a web build run with `--nsgo-os ios`), `ProviderFor(env)` returns `ProviderNone` instead of Game Center, Play Games or Steam. `Available` reports whether that service can be used here, and `Supports(name)` whether a board can be submitted to and shown; both read the environment reactively, so a view can hide its leaderboard button with them.

| Error | When |
| --- | --- |
| `ErrUnknownLeaderboard` | The name is not in the catalog. Reported on every platform, so a misspelt name shows up on a desktop too |
| `ErrUnsupported` | No game service here (Windows and Linux without an open Steamworks client, the web, watchOS, simulated OS builds without a mini-game host), or `Scores` on `ProviderMiniGame` |
| `ErrNoPlatformID` | The board has no ID or `miniGame` entry for this platform's service |
| `ErrUnauthenticated` | Nobody is signed in; `SignedIn` turns false |
| `ErrCancelled` | The player dismissed the sign-in |
| `ErrUnavailable` | The service could not be reached or is not enabled |

`Submit`, `Show`, `ShowIn` and `Scores` check `ErrUnknownLeaderboard`, `ErrUnsupported` and `ErrNoPlatformID` before reaching the platform.

A game that needs one board across platforms, or a board on platforms without a game service, runs the [self-hosted leaderboard service](leaderboard-selfhost.md) instead.

## Testing

nsgotest gives every test app its own fake game service:

```go
app := nsgotest.Start(t, root, nsgotest.Environment(core.Environment{CanUseGameServices: true, OS: core.OSIOS}))
app.SetGameServicesPlayer(leaderboard.Player{ID: "p1", DisplayName: "Ada"})
boards.SignIn(nil)
app.Settle()

boards.Submit("high-score", 4200, nil)
app.Settle()
app.GameServicesSubmittedScores()   // [{LeaderboardID: "com.example.game.high_score", Score: 4200, ...}]
app.GameServicesShownLeaderboards() // IDs passed to Show
```

Set `OS` to `core.OSAndroid` to test the `playGames` IDs, and use `SeedLeaderboardScores`, `SetGameServicesFriends` and `SetGameServicesError` for `Scores` and failure paths.

To test mini-game friend rankings in `nsgotest`, start the app with `core.Environment{OS: core.OSIOS, Simulated: true, MiniProgramSignIn: true}` and pass a `MiniGameHost` test double through `leaderboard.WithMiniGameHost(host)` to assert best-score writes, `Show` / `ShowIn` bounds, `Hide`, and `ErrUnsupported` on `Scores`.

## Example

[Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst) declares a `high-score` board in `leaderboards.yaml`, submits the score when a run ends, and shows a LEADERBOARD button on the game-over screen once the player is signed in, or a SIGN IN button that signs the player in and submits the run while signed out.

## Steam leaderboards

When a shared [`steamworks.Client`](steamworks.md) is open on desktop (Windows, Linux or macOS), `ProviderFor` selects `ProviderSteam` automatically (or pass `WithSteamClient(client)` to `New`):

- `SignIn` populates `Player` with the signed-in Steam user's 64-bit SteamID and persona name.
- `Submit` and `SubmitWithDetails` resolve and cache the board via `ISteamUserStats::FindOrCreateLeaderboard` using the catalog's `sort` (`desc`/`asc`) and `display` (`numeric`/`seconds`/`milliseconds`) and upload via `UploadLeaderboardScore` using `keepBest` (default) or `forceUpdate`.
- `Scores` downloads global (`Global`), centered around the signed-in player (`Query{AroundPlayer: true}`), or friends (`Friends`) ranges via `DownloadLeaderboardEntries` and fills each `Entry.DisplayName` with the player's Steam persona name (`ISteamFriends::GetFriendPersonaName`).
- In tests, open `steamworks.Open` with `steamworks.NewFakeDriver()`, seed scores with `SeedLeaderboardScore`, and advance frames to pump call results.

## Newgrounds.io scoreboards

Pass `leaderboard.WithNewgrounds(leaderboard.NewgroundsConfig{...})` to `leaderboard.New` to select `ProviderNewgrounds` for Newgrounds web games:

- Declare each board's positive integer scoreboard ID under `newgrounds:` in `leaderboards.yaml`.
- `SignIn` calls `App.checkSession` (on `js/wasm`, an empty `SessionID` is read automatically from `ngio_session_id` in the page query string) and populates `Player` with the Newgrounds user ID and display name.
- `Submit` calls `ScoreBoard.postScore` (with optional AES-128-CBC encryption when `EncryptionKey` is set).
- `Scores` calls `ScoreBoard.getScores`, mapping `AllTime`/`Week`/`Today` to `"A"`/`"W"`/`"D"` and `Friends` to `social: true`. `Show` returns `ErrUnsupported` because Newgrounds has no native overlay UI; render the rows returned by `Scores` directly.
- In unit tests, pass a custom `HTTPClient` in `NewgroundsConfig` to test `SignIn`, `Submit`, `Scores` and expired-session handling (`ErrUnauthenticated`) without network I/O.

## Epic leaderboards

When a shared [`eos.Platform`](epic.md) is open on desktop (Windows, Linux or macOS) without an open Steamworks client, `ProviderFor` selects `ProviderEpic` automatically (or pass `WithEOSPlatform(platform)` to `New`):

- `SignIn` logs the local player into EOS (when not already signed in) and populates `Player` with the EOS `ProductUserID` and display name.
- `Submit` ingests the score through EOS Stats using `epic.stat` (or `epic.id` when `stat` is omitted), backing the leaderboard configured in the Epic Developer Portal.
- `Scores` queries global ranks (`Global`) or friends ranks (`Friends`) up to `Limit` (default 25, max 100) and maps each row to `Entry`.
- EOS has no standalone native leaderboard overlay dialog, so `Show` and `ShowIn` return `ErrUnsupported` while `Hide` returns `nil`.
- In tests, open `eos.Open` with `eos.WithDriver(eos.NewFakeDriver())`, seed rankings with `SeedLeaderboard` and `SeedLeaderboardDefinition`, and advance frames to pump callbacks.

## Self-hosted leaderboards

Add a `selfHost` board name to a `version: 4` catalog board and pass a [`leaderboard/selfhost/client`](leaderboard-selfhost.md#game-client) client through `leaderboard.WithSelfHost(c)` to select `ProviderSelfHost`. `SignIn` verifies the token against the service, `Submit` posts scores, and `Scores` loads the board's global rankings for its current period. A self-hosted board's time window (all-time, daily or weekly) is fixed by the server's board configuration, so `Scores` with `Time: Week` or `Today` returns `ErrUnsupported`, as do `Show` / `ShowIn` and `Friends` queries (games draw their own board and call `client.Friends` directly with friend account IDs). On `js/wasm` `selfhost/client` uses its `fetch` transport and keeps `net/http` out of client calls.
