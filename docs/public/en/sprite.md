---
title: sprite
description: Atlases, frames, animations and batches, from a packed image or Aseprite and TexturePacker exports.
group: 2D Games
order: 37
---

`game/sprite` loads packed sprite atlases, plays frame animations on a fixed step, and draws Z-ordered sprite batches into an NSGo `core.Canvas`.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/sprite"
```

## Atlases from TexturePacker and Aseprite

An `Atlas` pairs one packed image (`Image`) with its named frames (`Frames`) and optional named animations (`Animations`).

`LoadAtlas(img, data)` reads the JSON exported by:

- **TexturePacker**: "JSON (Hash)" and "JSON (Array)"
- **free-tex-packer** and other tools that write the JSON hash Pixi.js reads: a frame's `anchor` counts as its `pivot` when it has none
- **Aseprite**: `json-hash` and `json-array` (with frame tags enabled to populate `Animations`)

Put the packed PNG in `resources/` so NSGo packages it as `"asset:..."`, and embed the JSON with `//go:embed`:

```go
//go:embed resources/hero.json
var heroJSON []byte

atlas, err := sprite.LoadAtlas(core.Src("asset:hero.png"), heroJSON)
if err != nil {
	return err
}
```

### Export settings and scale

- **Rotation**: a frame TexturePacker rotated (`"rotated": true`, stored a quarter turn clockwise) loads with `Frame.Rotated` set, and sprites, nine-slices, tiling sprites, `Frame.SubRect` parts and effects turn it back as they draw it, so it looks the same as the frame packed upright. `EffectShader` refuses rotated and mesh frames; draw those through a `Batch`. Particle emitters, `vn` portraits and pixel-perfect hit testing handle both kinds; `render3d.Sprite3D` refuses them.
- **Polygon packing**: the `vertices`, `verticesUV` and `triangles` that TexturePacker's Polygon algorithm writes load as `Frame.Mesh`. A sprite with a mesh frame draws only the mesh's triangles, never the slivers of neighbouring frames that share its rectangle in a polygon-packed sheet. Collision `Shapes`, `Points`, the pivot and hit testing stay in untrimmed frame points.
- **Keep frame names unique**: duplicate frame names return an error.
- **High-DPI sheets (`meta.scale`)**: all frame rectangles, offsets and source sizes are divided by `meta.scale` (defaults to `1`). A 2× sheet exported with `"scale": "2"` produces coordinates in 1× points, matching NSGo's point coordinates.

### Hand-written atlases

For simple tile sheets, prototypes or tests, build an `Atlas` literal directly without JSON:

```go
sheet := &sprite.Atlas{
	Image: core.Src("asset:sheet.png"),
	Frames: map[string]sprite.Frame{
		"hero": {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"coin": {Name: "coin", X: 16, Y: 0, W: 8, H: 10, OffsetX: 4, OffsetY: 3, Width: 16, Height: 16},
	},
}
```

## Trimmed frames

Packers often trim transparent borders around each frame to pack more pictures into one image. `Frame` keeps both the trimmed rectangle in the atlas and its untrimmed box:

`Frame` also carries optional baked 2D collision polygons (`Shapes`) and named image points (`Points`), both in untrimmed frame points from the top left:

```go
type Frame struct {
	Name             string
	X, Y, W, H       float32               // trimmed rectangle in the atlas image, in points
	OffsetX, OffsetY float32               // position of the trimmed rectangle inside the untrimmed box
	Width, Height    float32               // untrimmed frame size (W, H when untrimmed)
	PivotX, PivotY   float32               // pivot in untrimmed frame points from the top left
	Shapes           [][]math2d.Vec2       // convex collision polygons, wound CW in Y-down space
	Points           map[string]math2d.Vec2 // named image points (muzzle, hand, feet, ...)
	FlipX, FlipY     bool                  // draw the stored picture mirrored (see Mirrored frames)
}
```

`Sprite` always aligns `OriginX`, `OriginY`, `FlipX`, `FlipY`, rotation and scaling to the untrimmed box (`Width`, `Height`). Trimming never shifts a character's feet, named points, or collision polygons as animations change from frame to frame.

Use `Frame.SubRect(x, y, w, h)` to crop a sub-rectangle in untrimmed frame coordinates (`[0, Width] × [0, Height]`). It clamps the rectangle to the untrimmed bounds, intersects with the trimmed pixel rectangle, and adjusts `X`, `Y`, `W`, `H`, `OffsetX`, `OffsetY`, `Width`, and `Height` while preserving `Name`, `FlipX`, and `FlipY`. Non-finite, non-positive, or out-of-bounds sub-rectangles return an empty frame.

## Collision polygons and named image points

Configure `image.collision`, `image.points`, and `image.cellPoints` in an image's `.import.yaml` sidecar (see [assets](assets.md#image-collision-and-named-points)) so `go tool game assets` and `go tool game pack` trace alpha silhouettes with marching squares, simplify each convex part to at most `maxVertices` (default `8`), split concave outlines into convex polygons, and bake `shapes` and `points` directly into the packed atlas JSON. The runtime never traces images.

`LoadAtlas` reads the following, and refuses a frame shape that is concave, crosses itself, has no area or has more than `MaxShapeVertices` (8) vertices, naming the frame and the shape's index; `CheckShape` runs the same test, and `go tool game check` reports such an atlas:

- Packed `frames.<name>.shapes` and `frames.<name>.points`, dividing every coordinate by `meta.scale`.
- Aseprite `meta.slices` entries whose keys carry a `pivot`, mapping each slice's `bounds + pivot` into `Frame.Points[slice.name]` across the key's frame span (and into `Atlas.Animations`).

Use `Sprite.PointWorld(name)` and `Sprite.ShapesWorld()` to read them in world (drawing) coordinates with `FlipX`, `FlipY`, `OriginX`/`OriginY`, `ScaleX`/`ScaleY`, `SkewX`/`SkewY`, `Rotation`, and `(X, Y)` applied:

```go
if muzzle, ok := hero.PointWorld("muzzle"); ok {
	spawnBullet(muzzle.X, muzzle.Y, hero.FlipX)
}
```

When a sprite is mirrored (`FlipX`, `FlipY`, or negative scale), `ShapesWorld()` reverses polygon vertex order so every polygon retains clockwise winding in Y-down space. In scene files, set `collider2d` (or `trigger2d`) `shape: sprite` so 2D physics takes the current frame's `Shapes` and automatically follows frame changes, flips, scale, and rotation on `PhysicsScene.Step` (or `PhysicsScene.SyncSpriteColliders`). A `dynamic` `body2d` collides on all of the frame's shapes as one `physics.CompoundShape` with a child per shape, so a concave sprite keeps its notches, and a shape physics cannot use, including one the sprite's scale flattens, fails `BuildPhysics` with the frame and the shape's index.

## Mirrored frames

A baker that renders one side of a symmetric character (east, north-east, south-east) and reuses those pixels for the other side writes the mirrored frames as copies of their sources' entries, with `"flipX": true` (or `"flipY": true`) added:

```json
"walk_W_0": {"frame": {"x": 0, "y": 0, "w": 10, "h": 20}, "pivot": {"x": 0.25, "y": 1}, "flipX": true}
```

Every other field of a flipped entry (`frame`, `spriteSourceSize`, `sourceSize`, `pivot`, `shapes`, `points`, and slice keys) describes the stored, unmirrored picture, so the two names share one rectangle. `LoadAtlas` sets `Frame.FlipX` and `Frame.FlipY`, and a sprite draws such a frame mirrored about its origin, as a negative scale would: the picture, pivot, origin, collision polygons and named points all move to the other side, so an animation that switches between flipped and unflipped frames keeps the character's feet in place. `Sprite.FlipX` and `Sprite.FlipY` mirror on top of the frame's flip, so setting one on a flipped frame draws the stored picture unmirrored.

## Animation

`Animation` advances through a slice of `AnimationFrame` values, each with its own `Duration`, driven by `Update(dt)` inside `gameloop.Loop.Update`:

```go
type Animation struct {
	Frames []AnimationFrame
	Loop   bool
	// ...
}

type AnimationFrame struct {
	Frame    Frame
	Duration time.Duration
}
```

`Animation` is a value that holds its playback state (current frame index, elapsed time, and completion flag). Copy it from `atlas.Animations` so every entity advances independently:

```go
walk := atlas.Animations["walk"]
attack := atlas.Animations["attack"]
```

Methods on `Animation`:

- `Update(dt)`: advances by `dt`, skipping past as many frames (or full loops) as `dt` covers.
- `Frame()`: returns the current `Frame` (zero `Frame` if `Frames` is empty).
- `Index()`: returns the current index in `Frames`.
- `Done()`: reports whether a non-looping animation has finished displaying its final frame for that frame's full duration.
- `Reset()`: rewinds back to frame 0 and clears `Done()`.

### Aseprite frame tags

When loading an Aseprite export, each entry in `meta.frameTags` becomes an entry in `atlas.Animations`:

- Frame durations come from each frame's `duration` in milliseconds (every frame used by a tag must have a positive duration).
- Supported tag directions: `"forward"` (default), `"reverse"`, `"pingpong"` and `"pingpong_reverse"`.
- A tag with no `repeat` (or `repeat: 0`) sets `Loop: true`. A tag with `repeat: N` expands `N` passes into a non-looping `Animation` (`Loop: false`). Ping-pong tags count each direction pass as one repeat and never show the turning frame twice in a row.

### Hand-written animations

For TexturePacker sheets (which carry no frame tags), assemble an `Animation` from `atlas.Frames`:

```go
spin := sprite.Animation{
	Loop: true,
	Frames: []sprite.AnimationFrame{
		{Frame: atlas.Frames["coin_0.png"], Duration: 100 * time.Millisecond},
		{Frame: atlas.Frames["coin_1.png"], Duration: 100 * time.Millisecond},
		{Frame: atlas.Frames["coin_2.png"], Duration: 100 * time.Millisecond},
	},
}
```

## Sprite placement and transforms

A `Sprite` places one `Frame` in a `core.Drawing`. Its zero value has `ScaleX == 0`, `ScaleY == 0` and `Alpha == 0`, so it draws nothing. Start with `sprite.NewSprite(frame)` to get full scale (`1, 1`) and full opacity (`1`):

```go
hero := sprite.NewSprite(walk.Frame())
hero.OriginX = hero.Frame.Width / 2
hero.OriginY = hero.Frame.Height // anchor at the character's feet
hero.X, hero.Y = 120, 200
```

Fields on `Sprite`:

| Field | Meaning |
| --- | --- |
| `Frame` | The `Frame` to draw; a zero frame (`W <= 0` or `H <= 0`) draws nothing. |
| `X`, `Y` | Where the sprite's origin sits in the drawing, in points. |
| `OriginX`, `OriginY` | Pivot point inside the untrimmed frame, from its top left. |
| `Rotation` | Clockwise rotation about the origin, in radians. |
| `ScaleX`, `ScaleY` | Scale about the origin; a negative value mirrors about the origin; `0` draws nothing. |
| `SkewX`, `SkewY` | Angular skew about the origin in radians (`SkewX` tilts `+Y` toward `+X`, `SkewY` tilts `+X` toward `+Y`, matching `math2d.TRSSkew`). |
| `FlipX`, `FlipY` | Mirrors the frame inside its untrimmed box before placement, keeping the origin in place, on top of the frame's own flip. |
| `Alpha` | Opacity in `[0, 1]`; `<= 0` draws nothing. Replaces the drawing's alpha for this sprite; to fade a group of sprites, set `Batch.Alpha`. |
| `Tint` | A `core.Color` that multiplies the frame's red, green, blue and alpha before the sprite is composited; the zero value and opaque white draw the frame unchanged, and any other tint with alpha `0` draws nothing. To fade a sprite out, lower `Alpha`: a tint that reaches transparent black is the zero value and draws the frame unchanged. |
| `Effect` | Optional `*Effect` applying per-sprite solid-color flash or silhouette, alpha outline, dissolve, palette swap, or a custom pixel hook to this sprite's pixels alone. Runs on the GPU via `Drawing.SetShader` when shaders are available (`Custom == nil` and `<= MaxShaderPaletteEntries`), falling back to CPU buffers otherwise. |
| `Shader` | Optional `core.ShaderPaint` shading this sprite via `Drawing.SetShader` (`image0` is the atlas, `image1..image3` are the paint's auxiliary images). Overrides `Effect`, `ColorMatrix`, and `Batch.Shader`. Consecutive sprites sharing the identical paint batch in one `DrawAtlas`. |
| `ColorMatrix` | Optional `*ColorMatrix` applying a 4×5 straight-alpha RGBA color transform (composed before `Batch.ColorMatrix`). Runs via `Drawing.SetShader` (`DrawAtlas`-batched across identical matrices) with automatic CPU fallback under `-tags nsgo_noshader`. |
| `Filters` | Optional `*FilterStack` rendering the sprite into a reusable padded `core.OffscreenCanvas` and running composable 2D filters (`DropShadowFilter`, `GlowFilter`, `BlurFilter`, `ColorMatrixFilter`, `ChainFilter`). |
| `Mask` | Optional `*Mask` clipping the sprite to a rectangle (`RectMask`), rounded rectangle (`RoundRectMask`), circle (`CircleMask`), ellipse (`EllipseMask`), polygon (`PolygonMask`), arbitrary `*core.Path` (`PathMask`), or soft alpha texture (`AlphaMask`, composited via `core.OffscreenCanvas` + `CompositeDestinationIn`). Set `Inverse: true` or call `InvertMask(m)` to punch a cutout hole instead (`EvenOdd` outer-rect punch for geometric masks, `CompositeDestinationOut` for alpha and inverted `NonZero` path masks). |
| `Z` | Draw order inside a `Batch`; higher `Z` draws on top of lower `Z`. |

`NewSprite` starts the origin at the frame's pivot. A scene object's sprite keeps the pivot of whichever frame it shows, so an animation whose frames carry different pivots stays planted; an object's `originX` or `originY` replaces the pivot, and `sprite.ignorePivot: true` keeps them even when both are 0.

A tinted sprite recolors only its own pixels: it draws with NSGo's `DrawTintedImageFrom`, which multiplies the image's channels by the tint before compositing with the default source-over mode, so transparent pixels leave what is under the sprite unchanged. `Tint` combines with `Alpha`, `Blend` and `Mask` in the same draw:

```go
hit := sprite.NewSprite(atlas.Frames["slime.png"])
hit.Tint = core.RGB(0xff6060) // flash red when damaged
ghost := hit
ghost.Tint = core.RGBA(0x80c0ff, 0.5) // a pale blue at half the sprite's opacity
```

On the web, a cross-origin atlas image must allow anonymous CORS requests for NSGo to tint its pixels. On HarmonyOS, NSGo tints atlases loaded from bytes or the app's resources, but tinting is not yet checked on a device there, and an atlas built from a pixel buffer or an offscreen image draws nothing there yet.

## Per-sprite effects

`Sprite.Tint` multiplies existing channels (so dark pixels stay dark under a white tint) and `game/postfx` runs fragment passes over the whole game view. For per-sprite hit flashes, silhouettes, outlines, dissolves and palette swaps that never touch neighboring sprites or the backdrop drawn beneath the sprite, set `Sprite.Effect`:

```go
fx := &sprite.Effect{
	Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 0.8}, // or sprite.Silhouette(core.RGB(0xffffff))
	Outline: sprite.Outline{Color: core.RGB(0xffdd00), Thickness: 1},
}
hero.Effect = fx

// Parameters can change every frame; clearing them returns the sprite to DrawAtlas.
fx.Flash.Strength = 0
```

Stages on `Effect` compose in a fixed order:

1. **`PaletteSwap`**: remaps straight 8-bit sRGB colors matching `Entries` (within `Tolerance`, first match wins) while scaling pixel alpha by `To`'s alpha.
2. **`Sprite.Tint`**: multiplies base sprite color when `Tint` is also set (so hit flashes and outlines are not darkened by the sprite's base tint).
3. **`Dissolve`**: discards pixels whose noise value is below `Threshold` (`[0, 1]`), optionally coloring surviving pixels in `[Threshold, Threshold+EdgeWidth)` with `EdgeColor`. Uses deterministic hash/value noise seeded by `Seed` and cell size `Scale`, or samples a custom grayscale `Noise` image.
4. **`Flash`**: lerps non-transparent RGB toward `Flash.Color` by `Strength` (`[0, 1]`) while preserving each pixel's alpha. `Silhouette(color)` is shorthand for `Strength: 1`. Set `Effect.ReduceFlashes` or `Batch.ReduceFlashes` (passing `assist.ReduceFlashes`) to cap flash strength at `ReducedFlashStrength` (`0.2`) and desaturate saturated-red flash colors (`R/(R+G+B) >= 0.8`) into a low-contrast tint when the player enables Reduce Flashes.
5. **`Outline`**: draws a rounded solid-color border of `Thickness` source pixels around pixels whose alpha is at least `AlphaThreshold` (default: any non-zero alpha). The sprite buffer expands by `ceil(Thickness)` transparent pixels on every side so tightly cropped frames are never clipped and adjacent frames in the atlas never bleed into the border.
6. **`Custom`**: optional per-pixel hook `func(x, y, w, h int, r, g, b, a float32) (nr, ng, nb, na float32)` over premultiplied RGBA after the built-in stages.

### GPU shader view (`EffectShader`)

When a sprite is rendered as its own GPU shader node (for example a boss or portrait animated on the platform's frame clock with `core.AnimatedNode` uniforms, or an `asset:` URI atlas on a GPU-backed target), `EffectProgram`, `Effect.Uniforms` and `EffectShader` run the same built-in stages (palette swap up to `MaxShaderPaletteEntries` = 8 entries, tint, dissolve, flash/silhouette and outline) in a Kage fragment shader (`core.Shader`):

```go
sh, err := sprite.EffectShader(atlas, hero)
if err != nil {
	return err
}
sh.Uniforms["FlashStrength"] = flashNode // animates on the frame clock with no commit per frame
```

`EffectProgram` compiles lazily on first call, so games that only use `Batch.Draw` do not link NSGo's shader compiler.

### Cost per sprite

- **Inactive `Effect`**: a `nil` or zero/inactive `*Effect` adds one nil/boolean check and stays on `Batch`'s `DrawAtlas` fast path with zero extra draw calls or pixel work.
- **Static active `Effect` in `Batch.Draw`**: each effected sprite occupies one reused scratch slot in `Batch`. When the atlas version, frame, tint and effect parameters are unchanged from the previous frame, `Batch.Draw` skips pixel recomputation and reuses the same `ImageSource.Version`, so NSGo skips copying and uploading the buffer (`~0.21 µs` per 32×32 sprite).
- **Changing parameters every frame in `Batch.Draw`**: `Batch` reuses each slot's `*image.RGBA` and alpha scratch slice in place (growing capacity only when dimensions increase and trimming idle tail slots back down), so mutating `Flash.Strength`, `Outline.Thickness`, `Dissolve.Threshold` or `PaletteSwap.Entries` every frame performs zero pixel-buffer allocations and bumps `ImageSource.Version` monotonically. Cost scales linearly with the frame's pixel area (`W × H`, plus `(W+2p) × (H+2p) × πr²` for `Outline` on non-opaque edge pixels). Reference `BenchmarkSpriteEffects` readings on Apple Silicon (`-cpu 1`):

| Effect (32×32 sprite, updated every frame) | CPU time / sprite | Heap allocs / frame |
| --- | ---: | ---: |
| `Flash` (16×16) | 0.84 µs | 1 (`96 B`, `DrawOp` image copy) |
| `Flash` (32×32) | 3.3 µs | 1 (`96 B`) |
| `Outline` (1 px, 32×32) | 6.2 µs | 1 (`96 B`) |
| `Outline` (2 px, 32×32) | 13.1 µs | 1 (`96 B`) |
| `Dissolve` + edge glow (32×32) | 7.1 µs | 1 (`96 B`) |
| Static `PaletteSwap` (32×32, cached hit) | 0.21 µs | 1 (`96 B`) |

- **GPU `EffectShader`**: one `core.Shader` surface per sprite view (no per-frame CPU pixel writes or uploads once the atlas texture is on the GPU; best suited to a small number of hero/boss/UI sprites rather than hundreds of batched entities).

### Per-target behavior and fallbacks

When GPU shaders are available, `Batch.Draw` executes `Sprite.Effect` (`Flash`, `Outline`, `Dissolve`, `PaletteSwap` up to `MaxShaderPaletteEntries` = 8 entries, composed with any `ColorMatrix`) directly on the GPU via `EffectProgram()` and `Drawing.SetShader` — working identically on pixel buffers, encoded `Data`, and URI-only (`core.Src("asset:...")`) atlases with zero per-frame CPU pixel buffer uploads.

Under `-tags nsgo_noshader`, when `Effect.Custom != nil`, when `len(PaletteSwap.Entries) > MaxShaderPaletteEntries`, or when `Outline.Thickness > 4` on an atlas with readable pixels (so thick outlines on thin sprites keep exact Euclidean distance), `Batch.Draw` automatically falls back to its reusable CPU `effectSlot` pixel buffer whenever the atlas exposes pixels (`Pixels` or `Data`). On URI-only atlases without GPU shaders, full dissolve skips drawing, `Flash` falls back to `DrawTintedImageFrom`, and other stages draw unmodified.

### Custom GPU shaders and color matrices

Attach a custom `core.ShaderPaint` (with optional `image1..image3` auxiliary textures and `core.AnimatedNode` uniforms) to `Sprite.Shader` or `Batch.Shader`, or a 4×5 straight-alpha `*sprite.ColorMatrix` (`IdentityColorMatrix`, `Grayscale`, `Brightness`, `Invert`, `HueRotate`, `Mul`, `Paint`, `ColorMatrixProgram`) to `Sprite.ColorMatrix` or `Batch.ColorMatrix`:

```go
gray := sprite.Grayscale()
batch.ColorMatrix = &gray // batches all eligible sprites in one shaded DrawAtlas
hero.Shader = customProg.Paint(core.Uniforms{"Time": clock}, noiseTex)
```

- **Precedence**: `Sprite.Shader` > `Sprite.Effect` (composed with `ColorMatrix`) > `Sprite.ColorMatrix` (composed before `Batch.ColorMatrix`) > `Batch.Shader` > `Batch.ColorMatrix`.
- **Batching and isolation**: consecutive `DrawAtlas`-eligible sprites sharing the identical effective `ShaderPaint` (including `Batch.Shader` or identical `ColorMatrix`) remain in one `DrawAtlas` call; shader state is always cleared and restored via `Save`/`ClearShader`/`Restore` so it never leaks to subsequent sprites or callers.
- **Premultiplied alpha and fallback**: `ColorMatrix` unpremultiplies before applying the 4×5 matrix and re-premultiplies afterward so transparent pixels stay transparent, and applies after `Sprite.Tint` on both GPU and CPU paths; under `-tags nsgo_noshader`, `ColorMatrix` falls back automatically to the CPU pixel path.

### Composable 2D filters (`FilterStack`)

Attach a `*sprite.FilterStack` (`NewFilterStack(...)`) to `Sprite.Filters`, `Batch.Filters`, or `scene.Layer.Filters` to capture the target into a reusable `core.OffscreenCanvas` (automatically padded by the sum of active filter reaches so shadows, outer glows, and blurs never clip) and run built-in filters in order:

- **`DropShadowFilter`**: offset (`OffsetX`, `OffsetY`), Gaussian `Blur`, `Color`, and `Alpha`; pads asymmetrically by offset + blur.
- **`GlowFilter`**: soft outer halo (`Inner: false`, padded by `ceil(Radius)`) or inward edge glow (`Inner: true`, zero outer padding) with `Radius`, `Color`, and `Intensity`.
- **`BlurFilter`**: multi-pass separable 1D Gaussian blur (`Radius`, `Passes`) using reusable offscreen canvases, padded by `ceil(Radius * Passes)`.
- **`ColorMatrixFilter`**: 4×5 `ColorMatrix` pass (zero padding).
- **`ChainFilter`**: wraps any `FilterChain` (such as `*postfx.Chain` via `NewChainFilter(chain, uniforms, textures)`) or multi-pass `FilterPipeline` (such as `*postfx.Pipeline` via `NewPipelineFilter`) with automatic padding from `MaxSampleOffset` plus optional `ExtraPadding`.

Offscreen slot IDs are reused across frames and resizes (bumping `Version` in place); distinct targets should normally own separate `FilterStack` / `BlurFilter` instances (nested reuse isolates per depth to prevent cyclic IDs). Call `Dispose()` when tearing down a stack; disposed `FilterPipeline` instances are skipped safely rather than dropping content. Under `-tags nsgo_noshader`, filters degrade gracefully without emitting shader ops.

## Batch and Z ordering

A `Batch` draws sprites from a single `Atlas` into a `*core.Drawing`:

```go
batch := &sprite.Batch{
	Atlas:   atlas,
	Sprites: []*sprite.Sprite{&shadow, &hero, &weapon},
}

// Inside core.Canvas.Draw:
batch.Draw(d)
```

- **Ordering**: `Draw` stably sorts sprites into an internal scratch slice by ascending `Z` (lowest `Z` drawn first, equal `Z` in the order `Sprites` lists them). `batch.Sprites` itself is never reordered.
- **Drawing state**: `Draw` leaves `d`'s transform, alpha, composite and clip exactly as it found them.
- **Draw calls**: consecutive sprites, in Z order, that are only moved, rotated and scaled evenly (`ScaleX == ScaleY`, or both flips together) with zero skew, the default `Blend` and no `Mask` of their own draw with one NSGo `DrawAtlas`. A skewed, mirrored, unevenly scaled, blended or masked sprite, and a run of only one sprite, draws with its own `DrawImageFrom`, wrapped in `Save`/`Restore` when it is skewed, turned, mirrored, faded, blended or masked.
- **Mesh frames**: consecutive sprites whose frames have a `Mesh`, with the default `Blend`, no `Mask` and no active `Effect` of their own, draw with one NSGo `DrawVertices` however they are moved, turned, scaled, mirrored or tinted; their opacity splits runs as it does for `DrawAtlas`.
- **Alpha in a run**: a run of sprites at full opacity keeps the drawing's alpha, as a single sprite does. A run of faded sprites draws between `Save` and `Restore` with the alpha set to `1` and each sprite's own `Alpha`, so `Alpha` still replaces the drawing's alpha. A change from opaque to faded sprites starts a new run.
- **Fading a batch**: `Drawing.SetAlpha` around `Draw` fades only the sprites at full opacity, since a faded sprite's `Alpha` replaces it. Set `Batch.Alpha` instead: `Draw` multiplies it into every sprite's `Alpha`, as a `game/scene` layer's `Opacity` does, without changing `Sprites`. `0`, like `1` and above, leaves each sprite's own `Alpha`; a negative or non-finite `Batch.Alpha` draws nothing.
- **Depth-sorted scene layers**: a `game/scene` layer sorted by Y (`SortY`) or by a custom key draws its sprites one at a time, so each is a run of one and still draws with its own `DrawImageFrom`. Only layers without per-sprite sorting, and batches drawn directly, get `DrawAtlas`.
- **Skipped sprites**: a sprite whose position, origin, rotation, scale or alpha is NaN or infinite draws nothing, as does a batch with no `Atlas`.

The picture is the same as one `DrawImageFrom` per sprite: the tests replay both recordings and compare every drawn rectangle, a fuzz test does so for random batches, and `gametest.RenderOps` renders both to identical pixels.

## Runtime dynamic atlas (`DynamicAtlas`)

Offline packers (`go tool game pack` and `go tool game assets`) cannot pack images that arrive at run time: icons from a mounted DLC pack, inventory and shop portraits loaded one by one, frames rendered by `pkg/pixelfx`, or player avatars fetched from a service. `DynamicAtlas` packs loose images under a size limit into shared `core.OffscreenImage` pages at run time so sprites drawn from them batch into `Drawing.DrawAtlas`:

```go
pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
	PageSize:    1024,
	MaxFrame:    256,
	Padding:     1,
	Extrude:     1,
	Memory:      mem, // optional *gamedebug.MemoryTracker (implements sprite.MemoryReporter)
	MemoryGroup: "icons",
})

frame, ok := pages.AddImage("potion", potionImg) // decoded image.Image
// or pages.Add("avatar", avatarSrc)             // core.ImageSource with Pixels, Data, Offscreen, or sized URI
if ok {
	icon := sprite.NewSprite(frame)
	batch := &sprite.Batch{Atlas: pages.Atlas(0), Sprites: []*sprite.Sprite{&icon}}
	_ = batch
}

pages.Remove("potion") // frees the rectangle for reuse and invalidates only its page
```

- **Packing and reuse**: each page uses a deterministic Best-Height-Fit shelf packer over fixed-size square pages (`PageSize`, default `1024`). `Remove(name)` returns the frame's rectangle to its shelf, coalesces adjacent free spans horizontally, merges adjacent empty shelves vertically, and resets a page completely once its last frame is removed. Given the same sequence of `Add` / `AddImage` / `Remove` calls, placement is identical across runs so golden tests stay stable.
- **Single-page invalidation**: each page is backed by its own `core.OffscreenImage`. Adding, replacing, or removing a frame invalidates only the page that changed (coalescing multiple mutations before the next draw), leaving other pages untouched. `Batch.Draw` refreshes `Atlas.Image` from the page's `OffscreenImage.Source()` automatically so batches do not need to re-fetch `Atlas(i)` after mutations.
- **Ordinary `*sprite.Atlas` pages**: `Atlas(i)` returns an ordinary `*Atlas` (or `nil` when `i` is out of range), so `Batch`, `Animation`, and `scene` objects work unchanged. `Frame(name)` and `PageOf(name)` look up frames across all pages, and `PageCount()` / `Len()` / `MemoryBytes()` inspect live usage.
- **Size limits and refusals**: images larger than `MaxFrame` (default `min(256, PageSize)`), frames whose extruded size exceeds `PageSize`, images with unknown dimensions (such as a URI-only `core.ImageSource` with zero `Size`), or additions past `MaxPages` are refused (`ok == false`) so callers can fall back to drawing them directly. Replacing an existing name updates in place when dimensions match and preserves the existing frame if validation fails.
- **Padding and extrusion**: `Padding` keeps transparent pixels between adjacent blocks; `Extrude` repeats each frame's outer edge and corner pixels outward to avoid filtering seams without shifting the returned `Frame` rectangle. `AddImage` and 1:1 `Pixels` sources snapshot pixels into premultiplied RGBA so later mutations to the caller's buffer do not affect the packed page.
- **Memory tracking and lifetime**: pass a `*gamedebug.MemoryTracker` (or any `sprite.MemoryReporter`) in `DynamicAtlasOptions.Memory` to record every allocated page under `gamedebug.AssetAtlas` (`MemoryGroup` defaults to `"dynamic_atlas"`). `Clear()` removes all frames and resets packers while keeping allocated pages reusable; `Release()` (also registered on `cx.Cleanup` automatically) drops every `OffscreenImage` and untracks every page.

### Recording cost before and after `DrawAtlas`

`BenchmarkBatchRecord` records a frame of 1,000 and 5,000 moving sprites, a fifth of them rotated and scaled, with one `DrawImageFrom` each (`per-sprite`) and with `DrawAtlas` (`atlas`). It times only recording on the CPU, not the platform's drawing. `sprites/60Hz` is 16.7 ms divided by the recording time per sprite, an upper bound that no frame reaches, not a measured sprite count at 60 frames per second:

```sh
go tool nsgo test ./pkg/sprite -- -run '^$' -bench BatchRecord -benchmem -cpu 1 -benchtime 2s
```

Readings from 2026-11-23 on a shared 24-core x86-64 Linux machine; the times move with the machine's load, the allocations do not:

| Sprites | Recording time per frame | Allocations per frame | Sprites recorded per 16.7 ms |
| ---: | ---: | ---: | ---: |
| 1,000 | 219 µs → 81 µs | 1,000 → 3 | 76,000 → 206,400 |
| 5,000 | 926 µs → 586 µs | 5,000 → 3 | 90,000 → 142,300 |

Recording is the smaller part of a frame: the platform still draws every sprite. The largest sprite count this repository's `Batch` holds at 60 frames per second on a device, before and after, has not been measured yet ([#28](https://github.com/nsgo-dev/nsgo-game/issues/28)).

NSGo's own [many-sprite comparison](https://github.com/nsgo-dev/nsgo/blob/main/docs/architecture/performance.md#canvas-atlas-batching) of `DrawAtlas` against one `DrawImageFrom` per sprite, with its own fixture of 32 × 32 crops rather than this `Batch`, measured frame rates at a fixed sprite count: 5,000 sprites rose from 29.3 to 39.9 frames per second on a Pixel 3 XL, from 55.5 to 60.0 in headless Chromium and from 6.6 to 7.8 on macOS, with 1,000 sprites already at 60 frames per second on Android and Chromium. On Linux it has no reliable reading yet: in a shared Ubuntu VM the isolated Cairo replay of 5,000 sprites fell from 20.86 to 15.81 ms, but the end-to-end rates, which moved with the host's load, were lower in the first atlas run (25.54 to 10.83 at 1,000 sprites and 10.37 to 1.98 at 5,000), and NSGo calls for a paired run on a dedicated machine.

## Deformable 2D meshes, polylines, and polygons

`sprite.Mesh2D`, `sprite.MeshPlane`, `sprite.MeshRope`, `sprite.Line`, and `sprite.Polygon` build 2D triangle meshes and draw each one in a single NSGo `Drawing.DrawVertices` call. `Line` and `Polygon` cache their triangulated `[]core.CanvasVertex` buffer and rebuild lazily only when points or styling change; `Mesh2D`, `MeshPlane`, and `MeshRope` reuse internal scratch buffers so mutating vertex or spine positions in place performs zero steady-state heap allocations per frame.

### Deformable 2D meshes (`Mesh2D`, `MeshPlane`, `MeshRope`)

- **`Mesh2D`**: indexed 2D triangle mesh (`Vertices []math2d.Vec2`, normalized `[0, 1]` `UVs []math2d.Vec2`, optional per-vertex `Colors []core.Color`, `Indices []uint16`, `Texture core.ImageSource`, `X`/`Y`/`OriginX`/`OriginY`/`Rotation`/`ScaleX`/`ScaleY`, `Alpha`, `Tint`, `Blend`, `Mask`, `Z`, plus `Bounds()` and `Contains(p)`). Start with `NewMesh2D(vertices, uvs, indices)` for unit scale and full opacity.
- **`MeshPlane`**: `NewMeshPlane(width, height, cols, rows)` creates a subdivided textured grid (`(cols+1)*(rows+1)` vertices, `cols*rows*2` triangles, uniform `[0, 1]` UVs) embedding `Mesh2D` for waving flags, water ripples, and squash/stretch deformation. Mutate vertices in place through `VertexAt(col, row)` or `Vertices`, and restore the undeformed grid with `ResetVertices()`.
- **`MeshRope`**: `NewMeshRope(points, width)` builds a spine-driven textured ribbon with smooth miter-clamped perpendicular normals (safe on coincident points and 180-degree foldbacks), optional per-point `Widths` and `Colors`, `LineTextureStretch` or arc-length `LineTextureTile` UV mapping, and continuous `TextureOffset` UV scrolling.

```go
flag := sprite.NewMeshPlane(96, 48, 8, 4)
flag.Texture = bannerTex
for c := 0; c <= flag.Cols; c++ {
	for r := 0; r <= flag.Rows; r++ {
		v := flag.VertexAt(c, r)
		v.Y += float32(math.Sin(phase+float64(c)*0.6)) * 3
	}
}
flag.Draw(d)
```

Captures rendered with `gametest.RenderOps`: [textured rope](../../screenshots/sprite-meshes/textured-rope.png), [textured terrain fill](../../screenshots/sprite-meshes/textured-terrain.png). macOS captures of the same features before and after the change: [rope before](../../screenshots/sprite-meshes/rope-before.png), [rope after](../../screenshots/sprite-meshes/rope-after.png), [terrain before](../../screenshots/sprite-meshes/terrain-before.png), [terrain after](../../screenshots/sprite-meshes/terrain-after.png).

### Textured polylines (`Line`)

`Line` turns a sequence of `math2d.Vec2` points into a thick ribbon with optional width modulation (`WidthCurve []CurveStop`), arc-length color gradients (`Gradient []ColorStop`), textures (`LineTextureNone`, `LineTextureTile`, `LineTextureStretch`) with continuous `TextureOffset` scrolling, dashed strokes (`Dash []float32`, `DashOffset float32`), 1-point outer edge feathering (`Antialiased bool`), corner joints (`LineJointSharp` with `MiterLimit` bevel fallback, `LineJointBevel`, `LineJointRound`), open-line caps (`LineCapNone`, `LineCapBox`, `LineCapRound`), closed loops (`Closed: true`), `Blend` (`core.CompositeOp`), `Mask` (`*Mask`), and `Contains(p)` hit testing.

```go
rope := &sprite.Line{
	Points:      []math2d.Vec2{{X: 20, Y: 80}, {X: 120, Y: 130}, {X: 220, Y: 80}},
	Width:       16,
	Texture:     ropeTex,
	TextureMode: sprite.LineTextureTile,
	Joint:       sprite.LineJointRound,
	BeginCap:    sprite.LineCapRound,
	EndCap:      sprite.LineCapRound,
}
rope.Draw(d)
```

- **Tiling and scrolling across platforms**: `LineTextureTile` subdivides segments at every texture tile boundary (keeping every vertex's `TexCoord` inside `[0, texW] × [0, texH]`), and also subdivides at `WidthCurve` and `Gradient` stop positions so even a two-point line renders multi-stop curves and gradients smoothly on every target. `TextureOffset` shifts U coordinates along arc length in local points for both tiled and stretched modes.
- **Dashes and anti-aliased edges**: `Dash` and `DashOffset` split open and closed polylines along cumulative arc length (interpolating `WidthCurve`, `Gradient`, and UVs at exact cut points and capping each dash, with a safe dash-count fallback for tiny patterns). `Antialiased: true` appends a 1-point alpha-0 outer feather strip around edges, joints, and caps in the same `DrawVertices` call without inflating `Bounds()` or `Contains(p)`.
- **Untextured lines**: when `TextureMode == LineTextureNone` or `Texture` is empty, `Line` draws through an internal 1×1 white texture so `Color` and `Gradient` interpolate cleanly through `DrawVertices`.

### Textured polygons (`Polygon`)

`Polygon` triangulates arbitrary convex, concave, self-touching, and multi-hole (`Holes [][]math2d.Vec2`) outlines using bounded ear clipping and draws them with a solid `Color`, per-vertex `VertexColors`, or a `Texture`, with optional `Blend` (`core.CompositeOp`), `Mask` (`*Mask`), and `Contains(p)` hit testing:

```go
terrain := &sprite.Polygon{
	Points: []math2d.Vec2{
		{X: 0, Y: 48}, {X: 64, Y: 24}, {X: 128, Y: 44},
		{X: 128, Y: 120}, {X: 0, Y: 120},
	},
	Texture:      stoneTex,
	TextureScale: 1,
}
terrain.Draw(d)
```

- **Cutout holes**: set `Holes` to one or more inner contours to carve arbitrary openings out of solid, vertex-colored, or tiled-textured polygons without covering hole interiors; degenerate or external holes are skipped safely.
- **UV mapping and tiling**: set `UV` (in texture points) for explicit per-vertex coordinates, or leave `UV` nil to derive coordinates from `Points` transformed by `TextureOffset`, `TextureRotation` (clockwise radians), and `TextureScale` (`2` draws the texture twice as large; `0` defaults to `1`). Triangles whose UVs cross texture boundaries are clipped per tile cell in `float64` with canonicalized edge endpoints so repeating terrain textures tile seamlessly and watertightly on every NSGo backend.
- **Inverted fills**: set `Invert: true` (and optional `InvertBorder`, defaulting to `100`) to fill the region outside `Points` up to its expanded bounding box, leaving the polygon interior as a cutout hole.

### Scene components (`line2d` and `polygon2d`)

In `*.scene.yaml` files, attach the built-in `line2d` and `polygon2d` components (`version: 1`) to any object. Both store their vertices in a `points` (`FieldPointList`, compact `[[x, y], ...]` flow YAML) field, so the 2D editor exposes draggable vertex handles, edge-midpoint insertion handles, right-click vertex removal, and undo/redo automatically, and both accept an optional `blend` mode (alongside `ObjectDoc.Material.Blend`). `polygon2d` also accepts `holes` (`FieldPointRings`, one `[[x, y], ...]` ring per cutout hole), and `line2d` accepts `dash` (`FieldFloatList`), `dashOffset`, `textureOffset`, and `antialiased`.

```yaml
- id: rope
  x: 40
  y: 80
  components:
    line2d:
      version: 1
      points: [[0, 0], [80, 24], [160, 0]]
      width: 14
      texture: textures/rope.png
      textureMode: tile
      joint: round
      beginCap: round
      endCap: round
```

`sceneformat.Build` resolves `texture` through `ImageResolver` (or as a URI), constructs `BuiltObject.Line` and `BuiltObject.Polygon`, interleaves them in exact layer Z order inside `BuiltScene.Draw` under the object's composed `World` transform, `WorldAlpha` and `WorldModulate` and its layer's opacity and tint (through `Line.Tint` and `Polygon.Tint`, which tint without rebuilding the mesh), and reports texture paths as `image` dependencies in `sceneformat.Dependencies`. An explicit `#00000000` color or gradient stop stays transparent, and a list longer than a mesh draws (`sprite.MaxMeshPoints` entries, `sprite.MaxLineStops` stops) fails component validation and `Build` with a `*ComponentError` naming the field.

## Tiling sprites and nine-slice panels

### Bounded tiling sprites (`TilingSprite`)

`sprite.TilingSprite` repeats either a standalone `core.ImageSource` (when `Frame.W == 0 && Frame.H == 0`) or a packed/trimmed atlas `Frame` inside a bounded `[0, Width] × [0, Height]` local box with independent scroll offset (`TileOffsetX`, `TileOffsetY`), tile scale (`TileScaleX`, `TileScaleY`), tile rotation (`TileRotation`), outer TRS (`X`, `Y`, `OriginX`, `OriginY`, `Rotation`, `ScaleX`, `ScaleY`), `Alpha`, `Tint`, `Blend`, and `Mask`.

```go
water := sprite.NewTilingSprite(atlas.Image, atlas.Frames["water"], 160, 32)
water.TileOffsetX = 12
water.TileScaleX = 1.5
water.Draw(d)
```

Axis-aligned tiling clamps every drawn destination tile and crops its source sub-rectangle algebraically inside the frame, and rotated or flipped tiling clips strictly to `[0, Width] × [0, Height]` while drawing exact frame sub-rectangles, so neighboring atlas frames never bleed into the tiled area. Huge offsets wrap modulo the tile period, non-finite or non-positive sizes/scales draw nothing, and extreme tile counts are bounded safely.

### Nine-slice panels (`NineSlice`)

`sprite.NineSlice` keeps the four corners unscaled (shrinking margins proportionally when the destination is smaller than `Left+Right` or `Top+Bottom`) and fills the horizontal edges, vertical edges, and center independently via `HorizontalStretch` and `VerticalStretch`:

- `StretchModeStretch` (default): stretches each span once across the destination.
- `StretchModeTile`: repeats at natural size, cropping the trailing tile to fit.
- `StretchModeTileFit`: repeats `max(1, round(dest / src))` whole tiles stretched evenly so the span fills with no mid-tile clipping.

`TileCenter: true` remains backward compatible (tiling the center cell when axis modes are `StretchModeStretch`). Set `HideCenter: true` to draw only the border corners and edges, and set `Alpha` (or `SetAlpha(0)` to hide explicitly), `Tint`, and `Blend` to match `Sprite`.

### Scene components (`tiling_sprite` and `nineslice`)

In `*.scene.yaml` files, attach the built-in `tiling_sprite` or `nineslice` component (`version: 1`) to any 2D object, referencing either a standalone `image` or a packed `atlas` and `frame`. For `nineslice`, supply insets inline (`left`, `top`, `right`, `bottom`) or by naming an entry in `Atlas.Slices` via `slice`:

```yaml
- id: water
  x: 16
  y: 120
  z: 1
  components:
    tiling_sprite:
      version: 1
      atlas: world
      frame: water
      width: 240
      height: 32
      tileScaleX: 1.5
- id: panel
  x: 24
  y: 24
  z: 2
  components:
    nineslice:
      version: 1
      atlas: ui
      frame: frame
      slice: panel
      width: 160
      height: 80
      horizontalStretch: tile_fit
      verticalStretch: tile
```

Register both with `sceneformat.RegisterSpriteComponents(reg)` (or `sceneformat.SpriteComponentRegistry()`). `sceneformat.Build` populates `BuiltObject.TilingSprite` and `BuiltObject.NineSlice` (with `NineSliceWidth`/`NineSliceHeight`), interleaves them in exact layer Z order in `BuiltLayer`, syncs transforms and modulate on `BuiltObject.Sync`, and reports `image` and `atlas` references in `sceneformat.Dependencies`.

## Retained 2D vector graphics (`Graphics` and `GraphicsContext`)

`sprite.GraphicsContext` retains a resolution-independent command list of 2D vector paths, fills, and strokes that can be shared across multiple transformed `sprite.Graphics` instances without copying path geometry.

```go
badge := sprite.NewGraphicsContext()
badge.RoundRect(-30, -20, 60, 40, 10).
	Hole().
	Circle(0, 0, 8).
	FillStyle(sprite.GraphicsFill{
		Gradient: core.CanvasLinear(-30, -20, 30, 20,
			core.GradientStop{Offset: 0, Color: core.RGB(0x4488ff)},
			core.GradientStop{Offset: 1, Color: core.RGB(0x113388)},
		),
	}).
	StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xffffff),
		Width: 2,
		Cap:   core.CapRound,
		Join:  core.JoinRound,
		Dash:  []float32{6, 3},
	})

left := sprite.NewGraphicsWithContext(badge)
left.X, left.Y = 60, 80
right := sprite.NewGraphicsWithContext(badge)
right.X, right.Y = 160, 80
right.Rotation = 0.25
left.Draw(d)
right.Draw(d)
```

- **Fluent primitives, curves, and holes**: `Rect`, `RoundRect`, `RoundRectCorners`, `Circle`, `Ellipse`, `RegularPoly`, `Star`, `Polygon`, `MoveTo`, `LineTo`, `QuadTo`, `CubicTo`, `Arc`, `ArcTo`, `Close`, `Hole` (marks upcoming subpaths as opposite-winding holes before `Fill`), and `Cut` (carves the pending path out of the preceding committed `Fill`).
- **SVG `d` path syntax**: `SVGPath(d)` and `ValidateSVGPath(d)` parse SVG 1.1 / SVG 2 path data (`M/m`, `L/l`, `H/h`, `V/v`, `C/c`, `S/s`, `Q/q`, `T/t`, `A/a`, `Z/z`), including implicit repeats, compact number syntax, compact arc flags, smooth curve reflections, and endpoint-to-center elliptical arc conversion; parsing is atomic and rejects malformed syntax without mutating the context.
- **Fills, strokes, bounds, and picking**: `Fill`, `FillWithRule`, `FillStyle` (solid color or linear/radial `core.CanvasGradient`, `core.NonZero` / `core.EvenOdd`), `Stroke`, and `StrokeStyle` (width, color/gradient, `core.LineCap`, `core.LineJoin`, `MiterLimit`, `Dash`, `DashOffset`). `Bounds()` returns the transformed axis-aligned bounds including curves and stroke widths, and `Contains(p)` hit-tests fills, holes, strokes, dashes, caps, joins, transforms, and `Mask`.
- **Scene authoring (`graphics2d`)**: in `*.scene.yaml`, attach `graphics2d` to any object (`ObjectDoc.Graphics2D`, also overridable in `ObjectOverride.Graphics2D`) with declarative `shapes` (`rect`, `round_rect`, `circle`, `ellipse`, `regular_poly`, `star`, `polygon`, `svg_path`), `subpaths`, `holes`, `fill`, `stroke`, `alpha`, `tint`, and `blend`. `sceneformat.Build` populates `BuiltObject.Graphics`, renders in exact `BuiltLayer` Z order through `BuiltScene.Draw` and `RenderBuilt`, and uses `Graphics.Contains` in `BuiltScene.HitTest` / `HitTestAll`.

## Testing with nsgotest

Because `Batch.Draw` records ordinary `core.DrawOp` operations on a `core.Canvas`, you can inspect what a batch drew headlessly with `nsgotest`:

```go
app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
	return core.Canvas{
		TestID: "stage",
		Style:  core.Style{Width: core.Pt(320), Height: core.Pt(240)},
		Draw: func(d *core.Drawing, _ core.Size) {
			batch.Draw(d)
		},
	}
})
ops := app.Find("stage").Ops
if len(ops) == 0 {
	t.Fatal("expected sprite draw operations")
}
```

A batch records its sprites in `DrawAtlas` operations as well as `DrawImageFrom` ones, so check what it drew with `gametest.ImageDraws(ops)` rather than by counting `DrawImage` operations. It returns each drawn rectangle of an image, with its source rectangle, its corners on the canvas, its alpha, composite, tint, sampling and clip, however it was recorded. `gametest.AssertSameImages(t, got, want)` compares two recordings that way, images only (fills, strokes and texts are checked separately), such as a batch against hand-written `DrawImageFrom` calls, and `gametest.RenderOps` renders `DrawAtlas` too.

### Optional draw counters

`Batch.Stats` accepts an optional `*sprite.DrawCounter` (also aliased as `gamedebug.DrawCounter`) for development diagnostics. The same counter can also be attached to `tilemap.Tilemap.Stats`, `particles.Emitter.Stats`, `scene.Scene.Stats`, and [`gamedebug.Options.DrawCounter`](gamedebug.md#draw-statistics) so the debug overlay and MCP `game_perf_readout` display live draw calls and batch breaks automatically without game-side counting code.

It records `DrawAtlas` submissions (`AtlasCalls`, `AtlasSprites`), `DrawVertices` runs of mesh-frame sprites (`MeshCalls`, `MeshSprites`), standalone draws (`SingleCalls`), whole-layer draws such as cached tilemap layers or image layers (`LayerCalls`), and break reasons (`Reasons`, keyed by the `Break*` constants: `tint`, `blend`, `mask`, `effect`, `filter`, `mirror`, `skew`, `unevenScale`, `alphaChange`, `shaderChange`, `lone`, and `imageChange`). `DrawCalls()`, `Sprites()`, and `Batches()` return totals, and `Atlas(n)`, `Mesh(n)`, `Single(reason)`, `Layer()`, and `Break(reason)` let custom draw paths contribute to the same counter. `Draw` only adds to the counts, so call `Reset()` once per frame before drawing; steady-state counting performs zero allocations per frame, leaves rendering unchanged when nil, and compiles to no-ops under `-tags release`.
