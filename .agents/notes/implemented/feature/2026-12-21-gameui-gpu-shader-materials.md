# Agent Note: GPU shader materials and HUD shader presets in gameui

Status: implemented

## Problem

`pkg/gameui/gamewidget` previously rendered every HUD widget and `StyleBox` with flat vector paths and static images (`StyleBoxFlat`, `StyleBoxImage`, `StyleBoxLine`), never invoking NSGo's canvas shader pipeline (`Drawing.DrawShader` and `Drawing.SetShader`/`Drawing.ClearShader` with `core.ShaderProgram.Paint` and `core.AnimatedNode` uniforms). Game HUD effects such as holographic card sheen, animated neon borders, dissolve transitions, chromatic damage glitches, and radial cooldown glows could not be authored on widgets, `StyleBox`, or `*.screen.yaml` screens.

## Decision

### `UIMaterial` and `StyleBoxShader` (`pkg/gameui/gamewidget/material.go`, `theme_styles.go`)

- `UIMaterial` wraps a compiled `*core.ShaderProgram` (or prebuilt `core.ShaderPaint` / lazy `UIMaterialPreset`), typed `core.Uniforms` (including `core.AnimatedNode` frame-clock values), auxiliary `[]core.ImageSource` textures, `UIMaterialMode` (`UIMaterialAuto`, `UIMaterialFill`, `UIMaterialShade`), per-corner `ClipRadius`, outward `Padding`, `FallbackColor`, and `Disabled`.
- `StyleBoxKind` adds `StyleBoxShader`, and `StyleBox` adds `Material *UIMaterial`. `StyleBox.Draw` delegates to `drawWithState(d, bounds, state, theme)` so themed widget draws forward `WidgetState` and `Theme.DisableShaders`.
- `UIMaterial.drawFill` emits `Drawing.DrawShader` over bounds expanded by `Padding` with optional rounded-rect `ClipPath`, wrapped in `Save`/`Restore`. `UIMaterial.drawShaded` wraps sprite and nine-slice draw callbacks in `Save` → `SetShader` → draw → `ClearShader` → `Restore` so subsequent sibling draws are never shaded accidentally.
- Before calling `ShaderProgram.Paint`, `buildPaint` filters uniforms through `ShaderProgram.UniformLanes` so undeclared keys or mismatched lane counts never panic, and automatically injects contextual defaults (`BaseColor`, `Progress`, `CornerRadius`, `Bounds`, `Hover`, `Pressed`, `Focused`, `Disabled`, `UseImage`, `HasNoiseTex`) that explicit user uniforms override.
- `Panel`, `Button`, `ProgressBar`, `ImageProgress`, `Image`, `ColorRect`, `VBox`, `HBox`, and `ScreenCanvas` accept `Material *UIMaterial` and expose it through `WidgetMaterial(w)` and `BuiltScreen.Material(id)`.
- When shaders are disabled (`UIMaterial.Disabled`, `Theme.DisableShaders`) or unavailable (under `nsgo_noshader`, where `core.LoadShaderIR` returns `errors.ErrUnsupported` or an unresolved custom shader has a nil `Program`), widgets and `StyleBoxShader` skip shader ops and fall back cleanly to their nine-slice/image, flat fill/border, or `FallbackColor` path.

### Built-in Kage UI shader presets (`pkg/gameui/gamewidget/material_presets.go`)

- Five Kage presets ship precompiled from `shaders/*.kage` and load once on first use via `PresetShader(preset)`: `SheenSweep` (`sheen_sweep`), `NeonGlowBorder` (`neon_glow_border`), `Dissolve` (`dissolve`), `ChromaticGlitch` (`chromatic_glitch`), and `RadialCooldownGlow` (`radial_cooldown_glow`).
- Each preset checks `UseImage > 0.5` so the same Kage program works in both `DrawShader` mode (procedural fill from `BaseColor` and `pos / rectSize()`) and `SetShader` mode (shading `image0At(dst.xy)` with `dst.xy / image0Size()`). `Dissolve` samples `image0` in `DrawShader` mode and `image1` in `SetShader` mode when `HasNoiseTex > 0.5` so callers always bind auxiliary noise textures at `Images[0]`.

### Strict `*.screen.yaml` `material` schema (`pkg/gameui/gamewidget/screen_material.go`, `screen_format.go`, `screen_build.go`)

- `ScreenNodeDoc` and `ScreenNodeOverride` gain `Material *ScreenMaterialDoc` (available in both screen schema versions 1 and 2, restricted to `container`, `vbox`, `hbox`, `button`, `progress_bar`, `image_progress`, `image`, and `color_rect`).
- `ScreenMaterialDoc` enforces mutually exclusive `preset` or `shader`, rejects unknown YAML fields via `KnownFields(true)`, validates `mode`, `clipRadius`, `padding`, `fallbackColor`, and `textures` (max 3 in `auto`/`shade`, max 4 in `fill`), and strictly validates every preset uniform against the preset's allowlist, Go/YAML value type (`float` vs CSS `color` string vs `bool`), and numeric bounds.
- `ScreenBuildOptions.Shaders` resolves custom `shader` names into `*core.ShaderProgram` values during `BuildScreen`, verifying uniform names and lane counts against `ShaderProgram.UniformLanes`. When `Shaders` is nil (as in headless layout checks), custom-shader nodes build cleanly with a nil `Program` and use their flat/image fallback.

## Alternatives considered

- **Wrapping widget drawing in `Root.drawWidget` with `SetShader` only**: Applying `SetShader` around `w.draw` in `Root.drawWidget` would avoid per-widget hooks, but `SetShader` only shades image/atlas/vertex ops and ignores vector `FillPath`/`StrokePath` calls used by `Panel`, `Button`, `ProgressBar`, and `ColorRect`. Emitting `DrawShader` for procedural fills/borders and `SetShader`/`ClearShader` around nine-slices and images handles both paths accurately while keeping button text and focus rings unshaded.
- **Separate Kage shader variants per mode (`DrawShader` vs `SetShader`)**: Maintaining 10 separate Kage sources (two per preset) would avoid the `UseImage` branch, at the cost of duplicating preset math and doubling shader compile pipelines. A single uniform branch per preset keeps shader maintenance and compilation footprint small and works cleanly with NSGo's blank-texture binding for unused image slots.
- **Untyped YAML uniforms without preset allowlists**: Accepting arbitrary `map[string]any` uniforms for presets would simplify `screen_format.go`, but typos and type mismatches (such as passing a string for `width` or an integer for `clockwise`) would silently do nothing or fail only at draw time. Checking preset uniforms against `presetUniformSpec` in `ValidateScreen` surfaces exact field-path `*loaderr.Error` diagnostics at load time.

## Consequences

- **Benefits**: HUD widgets, `StyleBoxShader`, and `*.screen.yaml` screens gain GPU-accelerated shader fills and sprite shading with `core.AnimatedNode` frame-clock animation, strict schema validation, lossless YAML round-trips, and clean fallback on targets without canvas shader support.
- **Costs**: `ScreenDoc` schemas (`screen.v1.json`, `screen.v2.json`) and `pkg/gameui/forward.go` grow to cover `ScreenMaterialDoc`, `UIMaterial`, and the preset API. `ProgressBar` and `ImageProgress` check `Preset == PresetRadialCooldownGlow` to apply radial cooldown fills over the full widget bounds rather than clipping to a linear bar width.
