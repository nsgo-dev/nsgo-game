---
title: Introduction
description: A pure-Go 2D and 3D game engine for NSGo apps, and the path through these guides.
group: Getting Started
order: 1
---

NSGo Game is a pure-Go 2D and 3D game engine for [NSGo](https://nsgo.dev) apps. The game draws into one view, and its menus and dialogs stay native NSGo views on top. One codebase builds for macOS, iOS, Windows, Linux, Android and the web.

```sh
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame
cd mygame
go tool nsgo dev
```

You need Go 1.27 or later. A new project brings the NSGo version it needs.

## What you can make

- **2D games**: sprites, tile maps, physics, lighting, particles and rules for many genres.
- **3D games**: glTF models, physically based lighting, animation, physics, terrain and voxels.
- **3D without a game**: scenes written as text, played on a timeline and drawn in a window or without one.

The loop, input, sound, assets and scenes are shared, so one game can mix 2D and 3D. Scenes, settings and game data are plain YAML files that you, the [editor](editor.md) and a coding agent can all edit.

## Where to start

Read in this order; each step needs only the ones before it.

1. **[Getting Started](getting-started.md)**: create a project, run it, and add a sprite, input and sound.
2. **[The tutorial](tutorial.md)**: build a whole game in nine short chapters. To start from something closer to your idea, pick a [template](templates.md) by [genre](genres.md).
3. **Core concepts**: the [loop and scenes](game-loop.md), [input and audio](input-and-audio.md), [assets and the project file](assets-and-project.md), then [saves, data, languages and accessibility](save-and-data.md).
4. **Your kind of game**: [2D drawing](sprites-and-tilemaps.md) and [movement and AI](physics-and-ai.md), or [3D scenes](3d-scenes.md) and [3D animation and physics](3d-animation-and-physics.md). Then [interface and gameplay](ui-and-gameplay.md).
5. **[The editor](editor.md)**, **[the command line](cli.md)** and **[testing](testing-and-ai.md)**.
6. **[Multiplayer and online services](multiplayer-and-online.md)** and **[modding](modding.md)**, when your game needs them.
7. **[Build and release](platforms-and-shipping.md)**: targets, download size, signing and stores.

Each of these pages shows the shortest way that works and ends with the full guides on its subject.

## Coming from another engine

These guides name what replaces each thing you know: [Godot](from-godot.md), [Unity](from-unity.md), [Unreal Engine](from-unreal.md), [Ebitengine](from-ebitengine.md), [GameMaker](from-gamemaker.md), [Construct](from-construct.md) and [RPG Maker](from-rpgmaker.md).

## Look something up

- [Packages](package-catalog.md): every package with its import path and guide.
- [File formats](formats.md) and [their schemas](schemas.md): every file a game reads or writes.
- [API stability](stability.md): what may change between releases.
- [Troubleshooting](troubleshooting.md): the errors newcomers meet most.

To add the engine to an NSGo app you already have, run `go get github.com/nsgo-dev/nsgo-game` and import only the packages you need; the rest is not linked.
