---
title: Sprites, Maps & Effects
description: Draw sprites, animate them, build maps from tiles and add light and effects.
group: 2D Games
order: 36
---

Load an atlas, place sprites from it and draw them all in one batch:

```go
atlas, err := sprite.LoadAtlas(core.Src("asset:hero.png"), heroJSON)
if err != nil {
	return err
}
hero := sprite.NewSprite(atlas.Frames["hero_idle_0"])
batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&hero}}
```

Call `batch.Draw(d)` inside the canvas's `Draw`. No art yet? Start with the free pack in [placeholder](placeholder.md).

## Follow the player across a map

Draw a level in Tiled or LDtk, load it, and let a camera follow the player:

```go
cam := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}

// In Update:
cam.Follow(playerPos, 8, dt)
cam.Update(dt)
```

## Add motion, light and effects

Start with [tween](tween.md) for a simple movement and [animclip](animclip.md) for a keyframed one. Add [lights2d](lights2d.md), [particles](particles.md) and [postfx](postfx.md) when the game already plays well; each is a package of its own that costs nothing until you import it.

## Read next

| Guide | What it covers |
| --- | --- |
| [sprite](sprite.md) | Atlases, frames, animations and batches, from a packed image or Aseprite and TexturePacker exports. |
| [tween](tween.md) | Ease numbers, points and colors over time, in sequence or in groups. |
| [animclip](animclip.md) | Keyframe any property of a scene object, and switch clips with a state machine. |
| [skeletal](skeletal.md) | Pose, skin, animate and crossfade 2D bone rigs. |
| [tilemap](tilemap.md) | Load Tiled and LDtk maps, follow the player with a camera and query tiles. |
| [tileshape](tileshape.md) | Turn the collision shapes drawn on tiles into physics and light blockers. |
| [lights2d](lights2d.md) | Light a 2D scene with point, spot and directional lights, shadows and normal maps. |
| [particles](particles.md) | Emit deterministic 2D and 3D particles from YAML. |
| [pixelfx](pixelfx.md) | Generate pixel-art explosions, fire, water and impacts, or export them as sheets. |
| [postfx](postfx.md) | Chain bloom, vignette, CRT and other shader effects over the game view. |
| [math2d](math2d.md) | Vectors, transforms, rectangles and curves for 2D games. |
