# League 2D template

Score League is a portrait arcade score-chaser with online leaderboards, built with [NSGo](https://github.com/nsgo-dev/nsgo) and [`github.com/nsgo-dev/nsgo-game`](https://github.com/nsgo-dev/nsgo-game). A marker sweeps along a track; press while it is in the green zone to score. Each hit in a row raises the combo, speeds the marker up and narrows the zone, and a miss breaks the combo. A round lasts 60 seconds, then the results show the score, the best on this device, and two boards, all time and this week, each with its top ten and the player's own rank when it is below them.

Players are guests: the first round that reaches the server creates an account, and the platform's keychain keeps its session, so there is no sign-in screen. Without a server the round still plays, the best still saves, and the boards offer to retry; the scores made offline go up on the next sync that reaches the server, at the latest on the next start.

## Controls

- Tap or click the track.
- Press Space or Enter.
- Press the south face button on a gamepad.
- Press Escape, P, or Start to pause; press O, Back, or the Settings button to open Settings.
- On the results, the same press, or **Play again**, starts the next round.

## Run it

The same binary is the game's server when started with `-serve`: it serves the account service under `/accounts/` and the self-hosted leaderboard under `/leaderboard/`, and keeps its signing key, accounts (SQLite) and scores (files) in `.game/server`, or the directory `-data` names. Run the server and the game:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
```

`-server https://scores.example.com` points the game at another server; on the web, the page's `server` parameter does. A server on another host must be reached over HTTPS: the leaderboard client refuses plain HTTP except to this machine.

## Files

- `round.go` holds the round's rules, deterministic from a seed and without a window; `data/round.yaml` holds its length and difficulty curve, read by `roundconfig.go`.
- `game.go` binds a round to a fixed-step `gameloop.Loop`, the canvas, `save.Store` and the server; `ui.go` draws the HUD and the results.
- `league.go` is the client: a `liveops.Account` with `AutoGuest`, whose tokens for the leaderboard's audience the `leaderboard/selfhost/client` sends.
- `server.go` and `serve.go` are the server, built for every target but the web (`serve_js.go` refuses there). `server/accounts.yaml` configures the account service and `server/leaderboard.yaml` the `global` all-time board and the `weekly` board.
- `strings/` holds the English and Chinese words.

## Before a public launch

The boards trust the client: anyone can post any score with a guest's token. Before a launch, check scores on a server you control and mark the boards `validation: signed`, so they accept only scores with that server's proof. Put the server behind a reverse proxy that terminates HTTPS, replace `allowedOrigins` in both files under `server/` with the HTTPS origin the web build is served from, and back up the data directory.

The game's settings live in `game.yaml`, its project file. Edit the name and identifier there before shipping it, then write them into `nsgo.yaml` and check the project:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game project sync
go run github.com/nsgo-dev/nsgo-game/cmd/game project check
```

Debug the game's Go code with [Delve](https://github.com/go-delve/delve) (`dlv` on `PATH`):

```sh
go tool nsgo dev -target native -debug
```

Attach from VS Code with the `Attach to game` configuration in `.vscode/launch.json`, replacing `40000` with the port in Delve's `API server listening at` line, or from GoLand with a **Go Remote** configuration at the same host and port.

Run the tests, which play rounds by touch, keyboard and controller against a server they start on a loopback port, with:

```sh
go tool nsgo test ./...
```
