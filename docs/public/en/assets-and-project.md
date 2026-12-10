---
title: Assets & the Project File
description: Describe the game in `game.yaml`, load its files and fix the ones that fail.
group: Core Concepts
order: 24
---

`game.yaml` at the project's root holds the game's settings. It is plain text, so you, the editor and a coding agent can all change it:

```yaml
version: 2
name: Cave Run
id: dev.nsgo.game.examples.caverun
appVersion: 0.1.0
window:
  width: 960
  height: 540
display:
  width: 320
  height: 180
  mode: fit
```

Check the project after changing it:

```sh
go tool game check
```

## Load the game's files

Put images, sounds and maps in `resources/` and load them in groups, so a level downloads only what it needs:

```go
mgr := assets.NewManager(cx)
level1 := mgr.Group("level1").
	AddAtlas("hero", "asset:hero.json", core.Src("asset:hero.png")).
	AddSound("jump", audio.Source{URI: "asset:sounds/jump.wav"}).
	AddImage("bg", core.Src("asset:bg.png"))
```

## Use files from other tools

These load as their tools export them, with nothing to convert:

| Tool | Files | Guide |
| --- | --- | --- |
| Tiled, LDtk | Maps and tilesets | [tilemap](tilemap.md) |
| Aseprite, TexturePacker | Sprite sheets | [sprite](sprite.md) |
| Blender and other glTF tools | `.gltf` and `.glb` models | [3D Models from Blender](3d-models-blender.md) |
| Yarn Spinner | `.yarn` dialogue | [dialogue](dialogue.md) |

Move or rename a file with `go tool game mv`, which updates every reference to it.

## Read next

| Guide | What it covers |
| --- | --- |
| [Project File](project.md) | Every section of `game.yaml`, the project file, and how it stays in step with `nsgo.yaml`. |
| [assets](assets.md) | Load images, sounds and models in groups with progress, and stream them when needed. |
| [resource](resources.md) | Share materials, curves, gradients, themes and other settings as YAML resource files. |
| [File loading errors](errors.md) | Read the one error type every loader returns: the file, line, field and fix. |
