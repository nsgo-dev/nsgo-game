# Architecture and Best Practices

NSGo Game is a **scene-first, plain-text engine**. Author worlds, levels, lighting, materials, cutscenes, and HUD layouts as YAML files that both people (in `go tool game editor`) and coding agents can inspect and edit, and keep Go focused on gameplay rules, simulation, networking, and dynamic entity behavior.

## 1. Scene-first: do not hand-build worlds in raw `render3d` or `gpu`

The single most common mistake coding agents make in 3D games is bypassing `sceneformat` / `scenemodel` and writing thousands of lines of custom `pkg/render3d` + `nsgo/gpu` code to assemble floors, buildings, lights, sky, and cameras.

Why that breaks the workflow:

- **`go tool game editor .` opens to a blank `Untitled Scene`** because there is no `.scene.yaml` or `autoload.mainScene` to load.
- **Visual iteration slows down** — moving a building, tuning lighting, or tweaking a material requires editing Go and recompiling instead of editing YAML or dragging in the editor.
- **You re-implement solved infrastructure** — `scenemodel` already handles glTF model instancing, material overrides, PBR/toon shading, shadows, sky/IBL, lightmaps, reflection probes, fog volumes, HDR tone mapping (`PostTarget`), particles, and smoke domains.

### The hybrid rule for large or dynamic games (MMORPG, open-world, networked action)

Dynamic gameplay does **not** mean abandoning `.scene.yaml`:

- **Static & authored layer (`*.scene.yaml`)**: terrain, architecture, props, vegetation, lights, sky/environment, reflection/light probes, baked lightmaps, cameras, spawn markers, trigger zones, and cutscene staging.
- **Dynamic runtime layer (Go on top of `scenemodel`)**: players, networked actors, enemies, swappable equipment/wardrobe, projectiles, combat VFX, and procedural overlays attached to the same `scene3d.Scene` via `built.Node(id)`, `scene3d` sockets, `anim3d`, `particles`, and `scenemodel.Renderer.Add` / `Remove`.
- **When raw `render3d` / `gpu` is appropriate**: custom shader passes or specialized visual effects that `scenemodel` does not express, composed alongside `scenemodel.Renderer` rather than replacing the scene graph.

## 2. Choose the right layer (decision table)

| Need | Preferred packages & files | Avoid |
| --- | --- | --- |
| Project scaffold | `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -template <closest>` (`game new -list`) | Hand-writing `go.mod`, `game.yaml`, and `nsgo.yaml` from scratch |
| 3D levels, lighting, sky, props | `*.scene.yaml` + `pkg/sceneformat` + `pkg/scenemodel` (`Build`, `NewPostTarget`, `NewRenderer`) | Hand-building static geometry and lights in raw `pkg/render3d` + `nsgo/gpu` |
| 3D dynamic actors & equipment | `scenemodel.Renderer.Add`/`Remove`, `pkg/scene3d` sockets, `pkg/anim3d`, `pkg/gltf` | Separate ad-hoc render loop that ignores the scene's lights/environment |
| 3D terrain, CSG & foliage | `terrain`, `csg`, `gridMap` in `*.scene.yaml` + `pkg/world3d` | Hardcoded vertex arrays in Go |
| 2D levels & tilemaps | `*.scene.yaml` + Tiled `.tmj`/LDtk `.ldtk` + `pkg/sceneformat` + `pkg/scene` + `pkg/tilemap` + `pkg/sprite` | Hardcoding level coordinates in Go slices |
| Materials & textures | `*.material.yaml` + `pkg/resource` + `pkg/proctex` | Duplicating material structs inline in Go |
| Cutscenes & camera choreography | `*.cutscene.yaml` + `pkg/cutscene` + `pkg/camera` | Hand-rolled frame counters for camera pans |
| HUD & menus | Native NSGo views (`core`/`ui`) or `*.screen.yaml` + `pkg/gameui` | Mixing game-world rendering and menu layout in one `Draw` callback |
| Gameplay rules & tuning | `pkg/gameloop`, `pkg/entities`, `pkg/flow`, `pkg/physics`/`physics3d`, versioned YAML data tables (`*.table.yaml`) | Burying balance numbers and level scripts inside rendering code |

## 3. Canonical 3D pattern (`game.yaml` + `*.scene.yaml` + `scenemodel`)

### Wire `autoload.mainScene` and `export` in `game.yaml`

Always register the starting scene in `game.yaml` so `go tool game editor .` opens straight into the playable scene, and declare `export:` in `game.yaml` so `nsgo.yaml` stays in sync:

```yaml
version: 2
name: My 3D Game
id: dev.example.my3dgame
appVersion: 0.1.0
window:
  width: 1280
  height: 720
  appearance: dark
autoload:
  mainScene: town
  scenes:
    - name: town
      path: scenes/town.scene.yaml
export:
  output: dist
  presets:
    - platform: macos
      targets: [macos_arm64]
    - platform: windows
      targets: [windows_x64]
    - platform: linux
      targets: [linux_x64, linux_arm64]
    - platform: web
```

After editing `game.yaml`, run `go tool game project sync` and `go tool game check` (or `go tool game project check`) so `nsgo.yaml` never disagrees with `game.yaml`.

### Load and render the 3D scene with `scenemodel`

See `examples/showcase3d` for a complete working reference:

```go
data, err := fs.ReadFile(fsys, "scenes/town.scene.yaml")
if err != nil {
	return err
}
doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: "scenes/town.scene.yaml"})
if err != nil {
	return err
}

world := scene3d.NewScene()
built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
if err != nil {
	return err
}

// Look up authored scene nodes for gameplay animation or runtime attachments:
heroNode := built.Node("hero")

// On the GPU view setup (*core.Scope, *gpu.Device):
post, err := scenemodel.NewPostTarget(cx, dev, built, scenemodel.PostTargetOptions{
	Label:       "game.post",
	Width:       width,
	Height:      height,
	SampleCount: 4,
	DepthFormat: gpu.FormatDepth32Float,
	Retained:    true,
})
renderer, err := scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
	Label:        "game.scene",
	ColorFormat:  post.ColorFormat(),
	DepthFormat:  post.DepthFormat(),
	SampleCount:  post.SampleCount(),
	LinearOutput: true,
	Retained:     true,
})
```

Dynamic actors, equipment, and VFX can attach to `built.Node(id)` or `world.Root()` and share the exact same camera, shadows, fog, bloom, and AgX tone mapping configured in `scenes/town.scene.yaml`.

## 4. `game.yaml` owns `nsgo.yaml`

`game.yaml` is the single source of truth for fields mirrored in `nsgo.yaml`:

- `name`, `id`, `version` (`appVersion` in `game.yaml`), `appearance` (`window.appearance`), `build.output` (`export.output`), and `build.targets` (derived from `export.presets`).
- **Never edit those mirrored fields only in `nsgo.yaml`.** Edit `game.yaml` and run `go tool game project sync`.
- Keep NSGo-only fields (`game: true`, `icon`, `launch_screen`, `dev`, `build.open`, `miniprogram`, `minigame`) in `nsgo.yaml`; `project sync` preserves them and all comments.
- Run `go tool game check` before finishing any task — it validates scenes, references, autoloads, and `nsgo.yaml` agreement in one pass.

## 5. Simulation, determinism, and testing

- **Separate simulation from GPU/UI**: keep the fixed-step simulation (`gameloop.Loop`, `entities.World`, `physics`/`physics3d`, `random.Streams`) independent of `*gpu.Device` so headless `go tool nsgo test ./...` runs fast and deterministically on every OS.
- **Seed all randomness**: use `pkg/random` (`random.NewStreams(seed)`), never `math/rand` global state or `time.Now()` inside simulation steps.
- **Wire MCP early**: attach `pkg/mcp` (and `pkg/mcp/mcp3d` for 3D games) on the root `*core.Scope` so both `go tool nsgo dev -automation` and `nsgotest` can inspect entities, step deterministically, and capture verified screenshots.

## 6. Common agent anti-patterns

| Anti-pattern | What breaks | Do this instead |
| --- | --- | --- |
| Building a 3D world purely in Go (`render3d` / `gpu`) with no `.scene.yaml` | Editor opens a blank black `Untitled Scene`; designers and agents cannot edit levels visually | Author worlds in `*.scene.yaml`, wire `autoload.mainScene`, load via `scenemodel.Build`, and layer dynamic entities on top |
| Setting `build.output` / `build.targets` in `nsgo.yaml` without `export:` in `game.yaml` | `project.Check` and Editor Problems panel immediately report `nsgo.yaml disagrees with game.yaml` | Declare `export:` in `game.yaml` and run `go tool game project sync` |
| Starting from a blank folder instead of a starter template | Missing `go.mod` tool directives, missing `game.yaml` / `nsgo.yaml` sync, missing test harness | Run `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` and scaffold from the closest template (`action3d`, `fps3d`, `racing3d`, `platformer2d`, `rpg2d`, etc.) |
| Putting level layouts or item/skill tables in Go structs | Hard to diff, impossible to edit in the Editor's scene/data-table panels | Store levels in `*.scene.yaml`, prefabs in `*.prefab.yaml`, and structured data in `*.table.yaml` |
| Skipping `go tool game check` and `go tool nsgo test` | Broken asset references, invalid YAML fields, or mismatched configs slip through | Run `go tool game check`, `go tool nsgo check`, and `go tool nsgo test ./...` before declaring done |
