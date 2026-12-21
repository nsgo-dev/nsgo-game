# Agent Note: Deterministic sprite frame processing

Status: implemented

## Problem

Frames from a renderer, a video model or a capture carry a keyed background, a loop seam that jumps and a subject that drifts a few pixels inside the canvas. `game pack` and `pkg/tooling/atlaspack` pack finished images and `animclip.FromFrames` builds a flipbook, but nothing between raw frames and a usable sheet removed a key colour, chose a loop or anchored drifting frames, so every project did it by hand in an image editor. Issue #1941, part of #1923.

## Decision

`pkg/tooling/spriteframes` owns the processing as pure functions over `[]*image.NRGBA` that return new images and never touch package state, the clock or randomness, so the same input gives byte-identical output:

- **`ChromaKey`** keys each pixel on its own by RGB Euclidean distance: at or below `Tolerance` it becomes transparent, inside the following `Softness` it keeps a linear share of its alpha. Because no flood fill from the border is involved, key-coloured holes enclosed by the subject are cleared with the background, which is what the issue's "clear enclosed holes" asks for. `Despill` (0 to 1) runs after the alpha is known and only on edge pixels, so a green item in the middle of a green-keyed sprite keeps its colour; how it treats those pixels, and how far into the subject they reach, is in [ChromaKey edge unmixing](../bug-fix/2026-12-21-spriteframes-chromakey-edge-unmix.md).
- **`LoopSeam`** compares alpha-weighted luminance thumbnails at most 96 pixels on a side and picks the pair `start < end` with the smallest difference, `MinFrames <= end-start <= MaxFrames`, returning `frames[start:end]`. Playing that run in a loop jumps from `end-1` to `start` as smoothly as the source moved from `end-1` to `end`; dropping `end` removes a final frame that duplicates the first. Ties keep the longer loop, then the earlier start.
- **`Anchor`** crops each frame to its own non-transparent bounding box and places it at the same point (bottom-center or center) of a cell as large as the largest box. The command writes that point as each atlas frame's pivot, `(0.5, 1)` or `(0.5, 0.5)`, so `sprite.NewSprite` places every frame by its feet or center.
- **`ResizeNearest`** scales with nearest-neighbor sampling for pixel-art grids.

`game sprite frames` reads a PNG directory in name order or an animated GIF, composites GIF frames onto the logical screen with their disposal (a GIF stores most frames as changed sub-rectangles), runs key, scale, seam and anchor in that order, packs untrimmed cells through `atlaspack.PackImages` and writes the clip through `animclip.FromFrames` and `resource.Encode`. The verb `frames` leaves room for other sprite steps under the same command; flags may come before or after it.

## Alternatives considered

- **Rotating the sequence to put the smallest adjacent difference at the loop boundary** (the first version of this PR): a looping clip plays every adjacent transition plus the wrap-around one whatever the rotation, so rotating changes nothing a player sees. Choosing a sub-run whose end matches its start is what actually smooths the seam.
- **Filling one-pixel transparent holes back in** (also the first version): it re-opaques pixels the key removed, the opposite of the issue's acceptance, and turned enclosed key-coloured gaps into solid colour.
- **Cropping all frames to their shared bounding box** keeps the subject's motion inside the canvas, but that motion is exactly the drift that makes a sprite jitter; per-frame boxes aligned on one anchor remove it. The cost is that a pose whose bounding box widens on one side (an arm thrust forward) shifts the body by half that amount, which a pixel artist fixes with a pivot override in the editor.
- **`game pack -frames`**: it would mix raw-frame cleanup into a command that packs finished images from a directory scan, and leave GIF input and clip output as special cases of the packer.
- **Decoding video**: needs platform codecs or a cgo dependency; exporting PNG frames first keeps the tool pure Go and deterministic.

## Consequences

- The output loads with `sprite.LoadAtlas` and plays with `animclip`, and a second run writes the same bytes, so the files can be committed and reviewed.
- Not included: the `-pixel-grid` default from a project's `brief.yaml`, and running these functions on candidates in the editor's `animation` generator kind (#1748); both can call the package as it is.

## Verification

`pkg/tooling/spriteframes` tests key a synthetic green-screen frame (no key pixel left visible, the enclosed hole cleared, no visible pixel greener than its red and blue after despill, a soft edge kept), plant a best seam pair and a duplicate end frame in grey sequences, check `MinFrames`/`MaxFrames` and size mismatches, keep a drifting subject on a constant bottom-center and a centered one in the middle, and scale with hard edges. `internal/gamecli` runs the command on a PNG directory and on a GIF of changed sub-rectangles, loads the atlas with `sprite.LoadAtlas` and the clip with `resource.ParseAs`, checks the pivot and that only subject pixels remain, and compares two runs byte for byte.
