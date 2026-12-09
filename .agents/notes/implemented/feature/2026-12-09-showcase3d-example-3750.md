# Agent Note: Showcase 3D example with real art and an attract mode

Status: implemented

## Problem

The website and release videos needed a 3D scene that looks like a game rather than a test scene (#3750). Lantern 3D draws one hand-made glTF diorama, and none of the examples showed skinned characters, a time of day, shadows, fog and GPU particles together in real art, or could replay the same camera move for a recording.

## Decision

`examples/showcase3d` is its own module: a town square built from Kenney's CC0 kits (Mini Characters, Fantasy Town Kit, Graveyard Kit, Castle Kit), 1.7 MB in 46 files, each listed in `CREDITS.md` with its source and license. Only the GLBs and color maps the scene uses are copied in.

- The level is `assets/square.scene.yaml`, kept in `sceneformat.Encode`'s canonical form by `TestSceneIsCanonical`, built with `scenemodel.Build`. Layers carry meaning the code reads: `solid` props block the hero at their ground footprint (the XZ box of their vertices below 0.6 m), `lamps` are the point lights that come on at night.
- The time of day changes data the renderer already reads every frame instead of building the scene again: the sun node's rotation, the sun light's `Doc.Color` and `Doc.Intensity`, `Built.Environment.Ambient`, `IBLIntensity` and `Fog`. `daylight.go` holds the curve (sun path, blackbody color from 2300 K at the horizon to 5600 K, moon light at night).
- The sky is drawn by the example, not by `scenemodel`: `render.go` bakes `render3d.PhysicalSkyHDRCubemap` at 96 px a face on a goroutine whenever the clock has moved 0.04 h, fills everything below 0.04 elevation with the horizon color (the bake's ground is black at dusk), adds a moon glow at night, uploads it and draws it with `render3d.SkyboxPipeline` before `Renderer.Draw`. The fog color is the average of the baked horizon, so distant hills fade into the sky behind them. The sun color passed to the bake is 18, because the bake's radiance at 3 is too dim under AgX at exposure 1.1; sun and moon disks are off because at 96 px they draw as squares.
- `scenemodel.Renderer` re-uploads the fog uniform in `Prepare` when `Built.Environment.Fog` differs from what it last uploaded (`TestRendererFollowsFogChanges`). Before, the fog was written once at setup, which made a time of day impossible without a new renderer.
- Fireflies and embers are particle definitions with `simulation: gpu`, run through `particles.NewSimulatedEmitter3D`, which falls back to the CPU without compute.
- The attract mode is a function of the step count, not of wall time: `attract.go` places the hero on a closed Catmull-Rom loop, sets the hour and the camera from the step's progress through a 64 s take (`attractSteps` = 64 × 60), and restarts from `town.reset` at the end. Counting steps avoids the float drift that left a duration-based take at 63.99999 s and never wrapped. `SHOWCASE3D_ATTRACT`, `SHOWCASE3D_ATTRACT_AT` and `SHOWCASE3D_WINDOW` start a recording without touching the keyboard.

## Alternatives considered

- **`kind: physical` in the scene file, built by `scenemodel`** — no code in the example, and the scene file alone would describe the look. Rejected because `Build` bakes the physical sky once and nothing re-bakes it; a time of day would need a new `Built` and `Renderer` for every sky change, which reloads every model.
- **A gradient sky interpolated per hour** — cheap and exact to control. Rejected because the brief asks for a physical sky, and the gradient has no sun glow near the horizon, which is what the golden-hour shots are for.
- **Quaternius characters** — they come with many more animation clips. Rejected because Kenney's Mini Characters match the town kits' color-map style, and their idle, walk and sprint clips are enough here.
- **A recorded input file to drive attract mode** — reuses the input recording format. Rejected because a recording replays inputs through collision and crossfades, so a change to the scene or the walking speed shifts the whole take; a scripted path keeps the camera move fixed.

## Consequences

- **Benefits**: the take is the same at every step on every run (`TestAttractIsDeterministic`, `TestAttractTake`), so screenshots and videos can be redone after a change; the example shows that lights, ambient, IBL and fog can be driven live.
- **Costs and known limits**: the real-time loop drops steps when frames are slow, so a recording is smooth only on a machine that holds 60 fps at the recording size. A sky bake costs about 40 ms on an M-series CPU, which is why it runs on a goroutine and only every 0.04 h. When `scenemodel` can re-bake a physical sky on its own, the example's sky pass should go and the scene should use `kind: physical`.

## Verification

`go tool nsgo test ./examples/showcase3d/... ./pkg/scenemodel/...` covers the canonical files, the hero's movement and collision, the lanterns at night, the sun path, the attract take, and the fog re-upload. `SHOWCASE3D_ATTRACT=1 SHOWCASE3D_ATTRACT_AT=40 go tool nsgo dev` in `examples/showcase3d` shows the night shot of `screenshots/night.jpg`.
