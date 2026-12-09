# Showcase 3D

**Showcase 3D** is a small town square at golden hour, built from CC0 art by Kenney with the NSGo Game 3D layer, and made to be recorded for the website and release videos.

![Lantern Square at golden hour](screenshots/day.jpg)
![Lantern Square at night](screenshots/night.jpg)

What it shows:

- **A scene file of real glTF models.** [`assets/square.scene.yaml`](assets/square.scene.yaml) places about 170 models from four Kenney kits (houses built from wall and roof pieces, a fountain, market stalls, lanterns, a windmill, a castle keep, forest and hills) and `scenemodel.Build` turns it into `scene3d` nodes.
- **Skinned, animated characters.** A knight you control and two villagers are skinned glTF characters; `anim3d.Player` plays and crossfades their `idle`, `walk` and `sprint` clips.
- **A physical sky with a time of day.** The sun crosses the sky; [`daylight.go`](daylight.go) moves the shadow-casting sun (or the moon at night), its color and intensity, the ambient and image light, and [`render.go`](render.go) bakes `render3d.PhysicalSkyHDRCubemap` again in the background as the clock moves and draws it through `render3d.SkyboxPipeline`. The distance fog takes the sky's color at the horizon.
- **Shadows, fog and bloom.** Cascaded sun shadows, linear distance fog and bloom from the scene's `environment`, rendered by `scenemodel.Renderer` into a linear HDR `scenemodel.PostTarget` and tone-mapped with AgX.
- **Lights at night.** Ten lanterns and a fire basket are point lights that come on at dusk.
- **GPU particles.** Fireflies over the grass at night and embers over the fire basket are [particle definitions](assets/fx) with `simulation: gpu`, simulated in compute shaders (`particles.NewSimulatedEmitter3D`, with a CPU fallback on devices without compute).
- **Keyboard, game controller and touch.** One set of `input.Actions` and the floating sticks of [`controls.touch.yaml`](controls.touch.yaml).
- **An attract mode** for recording.

## Controls

| Action | Keyboard and mouse | Game controller | Touch |
| --- | --- | --- | --- |
| Walk | `W` `A` `S` `D` or the arrow keys | Left stick | Left stick |
| Run | Hold `Shift` | Hold A (south) or click the left stick | |
| Turn and tilt the camera | Drag, or `I` `J` `K` `L` | Right stick | Right stick |
| Earlier or later in the day | Hold `Q` or `E` | Hold LB or RB | |
| Attract mode on or off | `V` | Start | |
| Show or hide the HUD | `H` | Select | |
| Back to the start | `R` | Y (north) | |

The hero walks around the houses, stalls, trees and lanterns: the props in the scene's `solid` layer block them at their footprint on the ground.

## Attract mode

The attract mode is a scripted 64-second take: the knight walks a fixed loop around the plaza, the camera sweeps across the square from the east to the west, and the clock runs from 16:54 through sunset to the lanterns at 19:42. Everything in it moves by the number of fixed 60 Hz steps since the take began, so two runs show the same frame at the same step; at the end the take starts over from the same state.

It starts after 90 seconds without input, or with `V` or Start, and any input ends it. For a recording, start the game in it with the HUD hidden:

```sh
SHOWCASE3D_ATTRACT=1 SHOWCASE3D_WINDOW=1920x1080 go tool nsgo dev
```

- `SHOWCASE3D_ATTRACT=1` starts in attract mode with the HUD hidden; input then leaves the take running (`V` or Start still ends it).
- `SHOWCASE3D_WINDOW=1920x1080` sizes the window in points. On a Retina display, `960x540` gives a 1920 by 1080 pixel window, which fits on any screen; a window larger than the screen is shrunk to fit.
- `SHOWCASE3D_ATTRACT_AT=40` starts the take 40 seconds in, for a screenshot of one moment.

The take runs on the game's fixed-step loop, so it plays at its intended speed as long as the machine draws the window at 60 frames a second; record with a screen recorder at 60 fps.

## Run and test

From `examples/showcase3d/`:

```sh
go tool nsgo dev
go tool nsgo test ./...
```

The tests check that the scene, particle, project and touch layout files are canonical, that the hero walks, runs and collides, that night lights the lanterns, and that the attract take is the same every time and starts over at its end.

## Credits

The models and color maps are by Kenney (CC0-1.0); [CREDITS.md](CREDITS.md) lists every file and its source.
