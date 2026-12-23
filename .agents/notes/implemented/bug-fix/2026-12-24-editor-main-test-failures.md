# Agent Note: Repair the editor test failures that merged into main together

Status: implemented

## Problem

`go tool nsgo test ./pkg/editor` failed about twenty tests on `main` because several pull requests merged while CI runs on `main` were cancelled, and each broke the package in its own way:

- `fa7b09d24` (particle effect params) made `particlesFields` and the 3D particles section read the effect path through a `rev`-reading closure while the Inspector builds its sections. That read happens inside the `core.Dynamic` in `renderInspectorView`, so every revision rebuilt the whole Inspector, which dropped open connection forms, pick modes, select popups, inline validation errors and uncommitted number-box text.
- `cf86cf91e` and `4d57cc7d7` (sub-levels) hid an unloaded sub-level by setting its data layer to `unloaded`, but `0df93c4e1` had already switched the 3D viewport build to `BuildOptions.IgnoreDataLayers`, which builds every object whatever its layer state, so unloaded sub-levels stayed in the 3D viewport.
- `a844b2e61` added the 3D Scatter tool group to the 3D bottom pill, which then no longer fit a 1120 pt window.
- `6d6ec2e41` made `softraster` round-rect corners scale with the drawing scale, which changed the 2x viewport overlay golden.
- `77d43d70a` refused CPU-only fields in a top-level `gpu` 3D emitter, which the 3D VFX editor round-trip fixture set.
- Smaller misses: locale keys added out of the canonical `l10n.EncodeYAML` order, a `pkt/s` format and a `dialogue.yarn` fallback title that the UI-literal lint flags, Chinese shortcut labels that kept `Path2D` / `Path3D`, and a `core.RGBA` call outside the theme.

## Decision

- **A section the Inspector builds must not read `rev` (or any signal) while it builds.** What decides which controls a section builds belongs in `inspectorSchemaKey`, which the Inspector's `core.Dynamic` reads, so the Inspector rebuilds only when that structure changes. The particles sections read the effect path directly from the resolved object, and `inspectorSchemaKey` carries the 2D (`|PE:`) and 3D (`|P3:`) effect paths. Closures that controls call later may still read `rev`.
- The 3D viewport keeps `IgnoreDataLayers` while every sub-level is loaded. While the author has unloaded a sub-level, `build3D` builds a copy whose data layers are all active and not editor-only, except the unloaded sub-levels, and builds it without `IgnoreDataLayers`, so `scenemodel` prunes those objects after resolving them and connections into them stay valid.
- The 3D bottom pill measures its own width while the Focus button shows its text and keycap, and the Focus button turns icon-only while the viewport is narrower than that. The button's accessible label and tooltip keep the shortcut.
- The 2x overlay golden is regenerated: the diff is only the rounded corners `6d6ec2e41` made smoother on purpose.
- The 3D VFX round-trip fixture keeps its CPU-only fields on a CPU top-level emitter and moves the `gpu` simulation fields to its nested sub-emitter, which may set them because nested definitions always run on the CPU, so the test still checks that `simulation`, `fallbackMaxParticles` and `maxParticles` survive a save.

## Alternatives considered

### Wrap the effect parameter rows in their own `core.Dynamic`

`particlesFields` returns plain rows and has no scope to create a memo with, and a `Dynamic` that reads `rev` rebuilds on every revision anyway. The schema key is how the Inspector already rebuilds on structural changes (light kind, camera projection, Path3D point count).

### Drop the unloaded sub-levels' objects from the resolved document before building

Connections and object references into the unloaded sub-level would then fail validation in `sceneformat.BuildNodes3D`; letting `scenemodel` prune unloaded layers after validation is what a game build does.

### Make the Focus button icon-only at every width, or move the Scatter tools

Icon-only at every width changes the desktop layout for a problem only narrow windows have, and the Scatter brush paints on any mesh, so it does not belong only to the Terrain panel.

## Consequences

- Any new Inspector section that changes which controls it builds from object data must add that data to `inspectorSchemaKey` instead of reading `rev` at build time; the connections, field-drawer, inspector-group and number-box tests fail if a section starts rebuilding the Inspector on every revision again.
- Changing the effect of a selected particles object rebuilds the whole Inspector once, as other structural changes do.
- The 3D viewport's data-layer handling has two paths, chosen by whether any sub-level is unloaded.
