# Agent Note: Visual 3D Particle VFX editor (`*.particles3d.yaml`)

Status: implemented

## Problem

`pkg/editor` previously edited only 2D particle emitter assets (`*.particles.yaml` / `*.emitter.yaml`, backed by `particles.Config`). Although 3D scenes loaded `particles.Emitter3DConfig` (`*.particles3d.yaml`) via `scenemodel`, the inspector exposed only a raw `File` path string and `Autostart` toggle, leaving authors with no live 3D visual preview, emitter shape gizmos, lifetime curve/gradient editors, or deterministic timeline scrubbing for 3D VFX authoring (issue #4404).

## Decision

1. **Dedicated docked panel (`PanelParticles3D`, `pkg/editor/particles3d.go`, `pkg/editor/particles3d_ui.go`)**:
   - Registers `PanelParticles3D` (`"particles3d"`) in `dock_layout.go` / `dock_ui.go` alongside `PanelParticles` (2D) without modifying `pkg/particles` or the strict `*.particles3d.yaml` schema.
   - Opens `*.particles3d.yaml` / `*.particles3d.yml` files from the file browser, command palette (`OpenProjectFile`), the `inspector-particles3d-edit-vfx` button on `ObjectDoc.Particles3D`, and the `OpenParticles3DFile` / `OpenParticles3DProjectFile` (with `verifyFileWithinProjectRoot` confinement) / `OpenParticles3DYAML` / `NewParticles3D` APIs.
   - Wires `Particles3DDirty()` into both `hasDirtyDocuments()` (`scenefile.go`) and `unsavedMemo` (`scenefile_ui.go`), skipping document re-encoding on 60 Hz preview playback ticks via `particles3DStepRev`, and saves through `Save` / `SaveAll` / `SaveParticles3D`.

2. **100% lossless `Emitter3DConfig` round-trip and CPU-safe live preview**:
   - Deep-clones `particles.Emitter3DConfig` through `particles.NewEmitter3D(cfg).Config()` so even unexported `Shape3D` internals (`points`, `mesh`, `hasThickness`, `thickness`, `arc`, `coneLength`) and nested `SDFGrid3D`, `HeightGrid3D`, `VectorField3D`, `Trail3DConfig`, `DrawPasses`, and recursive `SubEmitters` clone and undo/redo without field loss.
   - Validates and encodes strictly through `particles.MarshalConfig3DYAML` / `particles.UnmarshalConfig3DYAML` and surfaces live errors and warnings through `Particles3DDiagnostics`.
   - Runs live preview on a recursive CPU-safe copy (`previewSafeEmitter3DConfig`) that applies `FallbackMaxParticles` and caps live preview count at `particles.MaxParticlesLimit` across root and nested sub-emitters when editing `"gpu"` emitters, while keeping authored `Simulation`, `MaxParticles`, and deterministic theme-independent asset defaults untouched in `cfg`.

3. **Orbitable 3D canvas viewport, draggable shape handles, deterministic scrubber, and stable interactive mounts**:
   - Renders live `particles.Emitter3D` particles (including child sub-emitters and `BillboardStretched` velocity streaks) sorted back-to-front in a perspective software-projected `core.Canvas` with near-plane line clipping, optional XZ ground grid and world axes, right-handed emitter basis matching `pkg/particles`, wireframe emitter/collider/attractor gizmos, and screen-space projected draggable 3D shape handles (`Particles3DHandleRadius`, `Particles3DHandleConeAngle`, `Particles3DHandleConeLength`, `Particles3DHandleBoxX/Y/Z`).
   - Implements deterministic seeking (`SeekParticles3D`) by resetting the seeded PRNG and preview burst schedule at `t = 0` and stepping in fixed `1/60s` increments (with overflow-safe burst scheduling, minimum repeat intervals, and clamped step/seek bounds) so repeated seeks to the same timestamp with the same `Seed` reproduce bit-for-bit identical particles.
   - Models the burst timeline as undoable preview burst cues (`[]particles.Burst`) evaluated deterministically during playback and seeking alongside the serialized `RateCurve` / `RateCurveDuration`, keeping `*.particles3d.yaml` strictly schema-valid without modifying `pkg/particles`.
   - Isolates inspector sections, diagnostics, curve tabs, and `specInputField` local drafts behind monotonic `particles3DConfigRev` / `particles3DOpenGen` memos (never 60 Hz step ticks) using read-only target accessors and live `StyleFunc` Spec theme tokens, keeping all interactive canvases stably mounted, resyncing local drafts on Undo/Redo or file switch, coalescing drags (including click-and-drag curve stop insertion) into single `History` steps, and cancelling all drags cleanly via `CancelParticles3DInteractions`.

## Alternatives considered

- **Extend `pkg/particles.Emitter3DConfig` with a serialized `Bursts` field:** Strongest argument is persisting scheduled bursts directly inside `*.particles3d.yaml`. Rejected because `pkg/particles` and the `particles3d.v1.json` schema are shared runtime contracts outside this editor PR's scope; keeping bursts as deterministic preview cues alongside serialized `RateCurve` / `RateCurveDuration` delivers visual burst timing without breaking schema compatibility or touching `pkg/particles`.
- **Render the 3D VFX preview via `gpu.SoftwareRenderer` on a background worker thread like `thumbcache`:** Strongest argument is full GPU-shader parity for mesh/textured particles. Rejected because interactive 60 Hz playback, wireframe gizmos, and immediate-feedback draggable shape handles need synchronous zero-latency frame updates without asynchronous frame lag or software-GPU worker overhead; the perspective `core.Canvas` projection renders live particles, stretched streaks, wireframes, and handles cleanly across desktop and `GOOS=js GOARCH=wasm`.
- **Merge 3D particle editing into the existing 2D `PanelParticles` panel:** Strongest argument is sharing one panel slot. Rejected because 2D `particles.Config` and 3D `particles.Emitter3DConfig` have distinct YAML schemas, coordinate systems, shapes, forces, and preview viewports; a dedicated `PanelParticles3D` keeps both panels clean and allows opening 2D and 3D particle assets without clobbering each other.

## Consequences

- **Benefits:** Authors can visually inspect and tune 3D particle emitters with live orbitable 3D feedback, direct shape handle manipulation, curve/gradient and burst timeline editing, deterministic seeded scrubbing, and lossless round-trip YAML saves across every `Emitter3DConfig` feature.
- **Costs:** The 3D preview canvas uses billboard/circle approximations rather than textured GPU mesh shaders for `DrawPass3DMesh` / `Flipbook` textures (while still preserving and validating all mesh, flipbook, GPU simulation, and draw-pass fields in YAML); preview burst cues live in editor session state rather than in `*.particles3d.yaml` until `Emitter3DConfig` gains a runtime burst schema.
