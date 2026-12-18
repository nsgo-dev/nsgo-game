---
title: The league2d template
description: A score chaser with accounts and online leaderboards.
group: Starter Templates
order: 187
---

`league2d` is Score League, a portrait arcade score-chaser with online leaderboards: a 60-second round, a local best, and two boards, all time and this week, with the top ten and the player's own rank. Players are guests whose accounts are created on their first round, the game plays offline, and the same binary runs the server. Create a project from it with:

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template league2d mygame
```

or with NSGo's own command, `nsgo init -template github.com/nsgo-dev/nsgo-game/template/league2d -module example.com/mygame mygame`. [Templates](templates.md) lists the others.

## Running it

Start the server, then the game:

```sh
go tool nsgo dev -- -serve :8443
go tool nsgo dev
```

A marker sweeps along a track; tap or click the track, press Space or Enter, or a controller's south button while it is in the zone. Each hit in a row adds to the combo, speeds the marker up and narrows the zone; a miss breaks the combo. The first press starts the clock.

The game reaches `http://127.0.0.1:8443` unless `-server` names another server; on the web, the page's `server` parameter does. The [leaderboard client](leaderboard-selfhost.md) refuses plain HTTP except to a loopback address, so a server on another host must be behind HTTPS. In a browser `-serve` is refused, since a page cannot listen for connections.

## What it holds

- **Round.** `round.go` holds the rules without a window: a seeded `random.Stream` places each zone, `Press` scores a hit or a miss, and `Step` sweeps the marker and runs the clock. `data/round.yaml` holds the length and the curves of speed, zone width and points; `parseRoundConfig` refuses an unknown field, a second document and an out-of-range value.
- **Game.** `game.go` runs a round on a fixed-step `gameloop.Loop`, draws the track, zone, marker, clock and combo on a canvas, and keeps the best and the scores the server has not taken yet in `save.Store`. When a round ends it saves the best first, then syncs with the server off the UI goroutine.
- **Client.** `league.go` signs in with a [`liveops.Account`](liveops.md) set to `AutoGuest`, so the first sync creates a guest account and the platform's keychain keeps its session, under a key of each server's own so a link naming another server never sends it there. It posts to each board the best pending score made since the board's current period began, so last week's offline best goes on the all-time board and this week's best on the weekly one, then reads each board's top ten and the player's rank. A player with no score on a board gets no own row (`client.ErrNotRanked`).
- **Offline.** Without a server the round still plays and the best still saves; the boards show a Retry button, and the pending scores go up on the next sync that reaches the server, at the latest on the next start.
- **Results.** `ui.go` shows the score, the best on this device, and both boards side by side, each with its top ten and, when the player ranks below them, their own row.
- **Server.** `server.go` builds a [backend](backend.md) that mounts the [account service](accounts.md) under `/accounts/` and the [self-hosted leaderboard](leaderboard-selfhost.md) under `/leaderboard/`. It keeps its signing key, created on first start with mode 0600, its accounts in SQLite and its scores in files under `.game/server`, or the directory `-data` names. `server/accounts.yaml` configures the account service and `server/leaderboard.yaml` the `global` all-time board and the `weekly` board. Both are built only for targets other than the web; `serve_js.go` refuses `-serve` there.

## Validation

The template's headless tests cover the round's rules, its determinism from a seed with `random.CheckSteps`, the YAML and both server configurations, which must be canonical. The rest start the real server on a loopback port: rounds played by touch, keyboard and controller posting to both boards, the player's own rank shown below a top ten of eleven accounts and no own row without a score, an offline round keeping its best and posting it on the next start, a best from an earlier week staying off the weekly board, and a server restart keeping sessions and ranks. A screenshot test takes a round in play and its results under `go tool nsgo test -target`, with standings the test makes up, as a browser cannot run the server. CI runs the tests and builds the generated project for Linux desktop and WebAssembly.

## Before a public launch

The boards trust the client: anyone with a guest's token can post any score. Check scores on a server you control and mark the boards `validation: signed`, so they accept only scores with that server's proof. Put the server behind a reverse proxy that terminates HTTPS, replace `allowedOrigins` in both files under `server/` with the origin the web build is served from, and back up the data directory.

## What it does not hold yet

There are no friends' boards, seasons, rewards, display names or account upgrades from a guest, and no playtest baselines for the template yet.
