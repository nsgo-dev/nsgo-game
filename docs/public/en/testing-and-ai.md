---
title: Testing & Coding Agents
description: Test the game without a window, find why a run differs and let agents play it.
group: Tools & Workflow
order: 116
---

A game runs without a window in a Go test. Start it, advance time and read what it drew:

```go
func TestMenuOpens(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(360, 640))
	app.Advance(time.Second / 60)
	app.Find("text:Play")
}
```

Run the tests and checks through NSGo's tool, not with plain `go test` or `go vet`:

```sh
go tool nsgo test ./...
go tool nsgo check
```

## Find out why a run differs

A fixed step and a seeded [`random.Stream`](determinism.md) make every run repeatable. Record a run with [replay](replay.md), write both states with [statedump](statedump.md) and compare them line by line.

## Work with a coding agent

Install the [Agent Skill](agent-skill.md) so the agent knows the commands and file formats, then connect it to the editor:

```sh
bunx skills add nsgo-dev/nsgo-game
go tool game mcp install
```

To let it see and drive the running game, add [mcp](mcp.md) to the game.

## Read next

| Guide | What it covers |
| --- | --- |
| [Testing games](testing.md) | Step the game, replay input and compare pictures in Go tests. |
| [gametest](gametest.md) | Drive a game in a test and compare its frames with golden images. |
| [Playtest](playtest.md) | Let bots play many seeds and check the results against your goals. |
| [replay](replay.md) | Record a run's input in a file and play it back step for step. |
| [Determinism](determinism.md) | Keep a game's runs the same on every machine, for replays and netplay. |
| [statedump](statedump.md) | Write a game's state as YAML and compare two runs. |
| [softraster](softraster.md) | Draw the game on the CPU for tests and tools. |
| [gamedebug](gamedebug.md) | Show colliders, graphs, a console and variables over the running game. |
| [mcp](mcp.md) | Let coding agents inspect, step and drive a running game. |
| [Agent Skill](agent-skill.md) | Teach a coding agent this engine's commands, formats and tools. |
