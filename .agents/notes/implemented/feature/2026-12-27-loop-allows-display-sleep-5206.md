# Agent Note: A loop can leave the display's sleep alone

Status: implemented

## Problem

A running `gameloop.Loop` holds the display awake. An app with a living scene behind its controls kept the display on for as long as its window was open, and with it the scene drawing (#5206).

## Decision

`Loop.AllowDisplaySleep` makes the loop take no hold at all. The default stays, since a game played with a controller or by watching must not go dark.

## Alternatives considered

- Release the hold after a time without input. The loop does not see all input, and a cutscene or an idle game has none.
- A longer list of rules in the app, such as `Paused` with its own stepping. The app would run a second loop beside this one.

## Consequences

Once the display sleeps, the window goes to the background, and the loop and any `gpu.View` stop by the rules they already have.
