# Agent Note: Sound YAML captions, mixer caption hook, dialogue bridges, and visual sound indicator

Status: implemented

## Problem

[Captioned positional sounds and cutscene dialogue](2026-11-28-captioned-sound-dialogue.md) added `sound.Effect.SetCaption`, `a11y.CaptionEmitter`, and `cutscene.CaptionBridge`, leaving four parts of #1774 open: authoring captions in `*.sound.yaml` and on `sound.Effect`/`sound.Cue` types, a mixer-wide hook that preserves 3D front/behind and bearing metadata, dialogue caption bridges for `vn.Presenter` and `dialogue.Runner`, and a directional on-screen `SoundIndicatorView` scaled by loudness and honoring `ReduceMotion` and `HighContrast`.

## Decision

- **YAML sound caption schema (`pkg/resource`)**: `resource.Sound` gains an optional `caption` block (`SoundCaption`: `key`, `kind`, `minInterval`). `key` must be non-empty (an `l10n` key with literal fallback), `kind` is restricted to `sfx | important | music | chatter` (defaulting to `sfx`), and `minInterval` is a non-negative Go duration (`time.Duration`, e.g., `250ms`). Unknown fields continue to be refused via `yaml.Decoder.KnownFields(true)`, and `SoundCaption.SoundCaption()` converts directly to `sound.Caption`.
- **Stable mixer hook (`pkg/sound`) and binder (`pkg/a11y`)**: `pkg/sound` is stable and cannot import experimental `pkg/a11y` (and would create a cycle via `a11y -> input -> sound`). Instead, `pkg/sound` defines `Caption`, `CaptionKind`, `CaptionEvent`, `Effect.Caption`, `CueOptions.Caption`, `Cue.Caption`/`SetCaption`, `PlayOptions.Caption`, `Spatial3D.Front`, and `Mixer.SetCaptionHandler(func(CaptionEvent))`. Every playback of a captioned sound emits pre-mono stereo `Pan`, 3D `Front` (`dot(dir, forward)`), screen-space bearing `Angle` (`atan2(y, x)` in 2D and `atan2(-front, right)` in 3D, so `0` is right, `+pi/2` down/behind, `pi` left, `-pi/2` up/ahead), and audible `Loudness`. `a11y.BindSoundCaptions` installs the handler on a `CaptionEmitter` that resolves `Key` through `l10n.Localizer`/`Catalog`, enforces per-sound `MinInterval` on `CaptionTrack`'s deterministic logical clock, and populates `Caption`'s spatial fields.
- **3D front/behind caption formatting (`pkg/a11y`)**: `FormatCaptionParts` keeps 2D stereo captions unchanged (`[<] ` / ` [>]`) and adds `[^] ` (ahead) and ` [v]` (behind) when `Caption.Has3D` is true and `|Front| >= 0.25`.
- **Dialogue bridges across stability boundaries**: `pkg/vn` is experimental and mirrors `cutscene.CaptionBridge` with `vn.CaptionBridge`, tracking an internal `Presenter.lineSeq` counter, using the cast member's display name, stripping rich-text markup with `text.ParseRich(...).PlainText()`, and supporting an optional `VoicedOnly` filter. `pkg/dialogue` is stable and cannot import experimental `pkg/a11y`, so `a11y.DialogueCaptionBridge` lives in `pkg/a11y` and accepts `dialogue.Step` / `dialogue.Line` values returned by `dialogue.Runner`.
- **Visual sound indicator (`pkg/a11y`)**: `SoundIndicatorView` wraps a full-bleed `PointerEventsNone` `core.Canvas` calling `DrawSoundIndicators`. It renders rounded edge arcs with contrast backing and outward chevrons for directional `CaptionImportant` entries (and `CaptionSFX` when `IncludeSFX` is true), scaling thickness and sweep by `Loudness`, switching to `PaletteFor(VisionHighContrast)` with thicker opaque backing and >= 7:1 contrast under `HighContrast`, and disabling trigger pulse and age fade under `ReduceMotion`. `CaptionTrack` maintains a separate `indicatorRev` signal so smooth fade updates redraw only `SoundIndicatorView` without rebuilding `CaptionsView`'s native text tree every tick.

## Alternatives considered

- **Putting `DialogueCaptionBridge` inside `pkg/dialogue`**: rejected because `pkg/dialogue` is a stable package and `TestStabilityTable` forbids stable packages from importing experimental `pkg/a11y`.
- **Adding `a11y.CaptionTrack` directly to `sound.Mixer`**: rejected for both the `a11y -> input -> sound` import cycle and the stability-tier boundary between stable `pkg/sound` and experimental `pkg/a11y`.
- **Rebuilding `CaptionsView` on every `CaptionTrack.Update` tick so `SoundIndicatorView` can animate**: rejected because `CaptionsView` mounts native text views that should only reconcile on caption add/expire/dismiss/clear; a dedicated `indicatorRev` signal isolates per-tick canvas redraws to `SoundIndicatorView`.
- **Using `core.Drawing.EllipseArc` for elliptical screen-edge arcs**: rejected because `pkg/gametest`'s software rasterizer renders `DrawArc` directly but does not rasterize `EllipseArc`; a circular radial ring via `DrawArc` renders identically on all native platforms and in deterministic `gametest` screenshots.

## Consequences

- Authors can attach captions once in `*.sound.yaml` or on `sound.Effect`/`sound.Cue` and wire `a11y.BindSoundCaptions` once per mixer without duplicating pan calculations at every play site; existing `sound.Effect.SetCaption` callers keep working unchanged.
- `examples/caverun` exercises `BindSoundCaptions`, `CaptionsView`, and `SoundIndicatorView` end-to-end, and deterministic normal and high-contrast/reduce-motion screenshots live under `docs/screenshots/sound-indicator/`.
- Future runtime sound-resource loaders can pass `resource.Sound.Caption.SoundCaption()` directly into `Effect.Caption` or `CueOptions.Caption`.

Related: [Engine-played sounds take the caption from their sound resource](../bug-fix/2026-12-21-sound-resource-caption-engine-plays-4152.md)
