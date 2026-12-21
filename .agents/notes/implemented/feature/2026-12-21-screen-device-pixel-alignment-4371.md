# Agent Note: Viewport IntegerScale and PixelSnap in device pixels

Status: implemented

## Problem

`screen.Viewport` floored `IntegerScale` and rounded `PixelSnap` offsets in points and never looked at the pixel ratio, so at a ratio of 1.25, 1.5 or 2.625 an integer point scale was a fractional number of device pixels and a whole-point offset fell between device pixels, and nearest-sampled pixel art shimmered or showed uneven rows (#4371).

## Decision

- **Field**: `Viewport.PixelRatio float32` holds device pixels per point. Zero, a negative value, NaN or infinity (`pixelRatio()` returns 0) keeps the point-based layout bit for bit, so existing callers and the `game.yaml` `Display` block, which does not carry it, are unchanged.
- **IntegerScale**: with a ratio `r`, the scale is `floor(min(winW/virW, winH/virH)*r*(1+1e-6)) / r`, the largest at which `scale*r` is a whole number of device pixels and the canvas fits. The scale may be under one point (at 2, half a point is one device pixel). When not even one device pixel per virtual pixel fits, it falls back to fractional ModeFit, as the point path does below 1x. The relative tolerance keeps a ratio float32 holds slightly low (0.9 is 0.89999998, so 10 points per virtual pixel would floor to 8 device pixels instead of 9) from losing a device pixel on an exact fit; an absolute 1e-9 is far below float32 rounding and does not; the rectangle is already clamped to the window.
- **PixelSnap**: `snapOffset` rounds the offsets of ModeFit, ModeFill and IntegerScale to `round(o*r)/r` with a ratio and to whole points without; bars are computed from the snapped offsets as before. `Snap` and `SnapPoint` keep rounding to whole virtual pixels, which then land on whole device pixels.
- **Modes**: IntegerScale still takes precedence over `Mode`, so every mode, ModeStretch included, lays out as an integer-scaled ModeFit. The issue's "ModeStretch stays unaffected by IntegerScale" does not describe the v0.7.0 code, and following it would change results with `PixelRatio` 0, which the acceptance forbids, so the docs state the existing precedence instead.
- **Sync**: the game sets the field from `cx.Env().PixelRatio()` inside `core.Canvas.Draw`, where reading the signal subscribes the canvas to ratio changes; a canvas with `ResolutionScale` sets the ratio times that scale.

## Alternatives considered

- **Read `Env.PixelRatio` inside the package (a `LayoutForEnv`)**: no field to keep in sync, but `Layout` is a pure function of its inputs that tests and `ViewToGame` share, and the ratio a canvas draws at also depends on its `ResolutionScale`, which the environment does not know.
- **Make ModeStretch ignore IntegerScale, as the issue's last bullet suggests**: matches the issue's wording, but changes layouts with `PixelRatio` 0 and is a separate behaviour change for the owner.

## Consequences

- **Benefits**: pixel-art games get whole device pixels per virtual pixel and device-aligned offsets on scaled laptop and phone displays with one assignment per draw.
- **Costs and known limits**: the scale at a fractional ratio is smaller in points than before (2.4 instead of 3 at 1.25 in a 1000x600 window), so more of the window becomes bars. `project.File.Viewport` and `gamewidget` do not set the ratio; a game using them sets it on the returned `Viewport`. Offsets are aligned in the `core.Canvas`'s own coordinates, so the canvas lands on device pixels only while its own origin does; NSGo layout snaps frames to device pixels, but a transform or animation that moves or scales the canvas can take it off the grid, and the package doc and `screen.md` state that precondition rather than promising the canvas always starts on a device pixel. The `Display` block in `game.yaml` gets no field, since the ratio is a property of the screen, not the project.

## Verification

- `go tool nsgo test ./pkg/screen -- -run 'DevicePixels|IntegerScale|Layout|Example'`: `TestIntegerScaleAndPixelSnapAlignToDevicePixels` checks, over eleven windows, ratios 1, 1.25, 1.5, 2 and 2.625 and every mode with and without IntegerScale, that origins times the ratio are whole, that with IntegerScale the scale times the ratio is a whole number >= 1, fits and is the largest that fits, plus the fallback, a sub-point scale, a ratio float32 holds low (0.9) and invalid ratios matching the point layout. With `pixelRatio()` forced to 0 it fails 203 times. The existing table and pixel-art tests pass unchanged.
