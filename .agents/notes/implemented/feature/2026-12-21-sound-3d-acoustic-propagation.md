# Agent Note: 3D acoustic propagation with occlusion, portals, and early reflections

Status: implemented

## Problem

3D audio in `pkg/sound` (`pkg/sound/positional3d.go` and `pkg/sound/zone.go`) computed only free-field line-of-sight attenuation, directional cones, flat rear gain, and single-zone reverb sends—hearing footsteps or gunfire at full brightness through solid walls, with no doorway diffraction, no wet-preserving same-room obstruction, and no early-reflection tap bank. Although `pkg/physics3d` already exposed `RaycastLayer` over bodies, triangle meshes, heightfields, and voxels, neither `pkg/sound` nor `pkg/sceneformat`'s `SoundScene3D` queried it, and `resource.SoundSpatial` / `sceneformat.SoundZoneDoc` / `sceneformat.ObjectDoc` carried no occlusion, acoustic material, or portal schema fields.

## Decision

Add a strictly additive, pure-Go 3D acoustic propagation layer across `pkg/sound`, `pkg/resource`, `pkg/scene3d`, and `pkg/sceneformat` built on top of [real-time pull-PCM software output](2026-12-21-sound-realtime-software-output.md) and [HRTF binaural spatialization](2026-12-21-sound-hrtf-binaural.md):

1. **Engine-agnostic `AcousticOccluder` and experimental `physics3d` adapter (`pkg/sound/acoustics.go`, `pkg/sound/acoustics3d/occluder.go`)**:
   - `AcousticOccluder` defines a single method `TraceOcclusion(from, to Vec3) OcclusionHit` returning `Hit`, `HitFraction`, `Distance`, `Point`, `Normal`, `WallCount`, `Thickness`, and `AcousticMaterial{Transmission, Absorption, LowPassHz}` (with canonical presets `Concrete`, `Brick`, `Wood`, `Glass`, `Metal`, `Drywall`, `Fabric`, `Foliage`, `Air`, and `AcousticMaterialByName`).
   - `acoustics3d.NewPhysics3DOccluder(world, layerMask, materialLookup)` lives in the experimental subpackage `pkg/sound/acoustics3d` (mirroring `pkg/ai/perception3d` and `pkg/physics3d/physics3dgltf`) so Stable `pkg/sound` never imports Experimental `pkg/physics3d` (`TestStabilityTable`) while keeping `pkg/physics3d` read-only. It skips `Body.IsTrigger` volumes, deduplicates struck colliders, casts a reverse exit ray only on hit to measure cumulative solid wall thickness, and normalizes multi-wall heterogeneous materials.

2. **Time-smoothed per-voice occlusion, wet-preserving obstruction, multi-ray soft edges, and budgeting (`AcousticEngine`, `Playback3D`, `Mixer`)**:
   - `AcousticEngine` traces 1 to 9 rays (`SampleRays`, `SourceRadius`) on a disk perpendicular to the listener-to-source axis so crossing a pillar or doorframe edge glides continuously instead of snapping binary.
   - `Mixer.StepAcoustics(dt)` enforces `UpdateInterval` cadence and per-step `RaycastBudget` across live `Playback3D` voices in deterministic sequence order with round-robin cursor rotation.
   - Same-room or partial multi-ray hits classify as **obstruction** (attenuating direct gain and low-pass `CutoffHz` while keeping `WetSendGain = 1.0`, routed through a lock-free pre-occlusion auxiliary send tap on `rtVoiceSlot` so reverb energy stays preserved); cross-room or full-blocking hits classify as **occlusion** (attenuating both direct and wet paths).
   - Per-voice exponential smoothing (`DefaultAcousticSmoothTime = 60ms`, log-frequency smoothing for `CutoffHz`, and source-relative apparent position offset smoothing so moving unobstructed voices never lag) combined with primed-aware 2 ms per-sample stereo gain/pan ramping in `SoftwareVoice` prevents zipper clicks while preserving instant `SetPaused(true)` silence.

3. **Shortest-path `AcousticPortal` routing (`pkg/sound/acoustics.go`)**:
   - `AcousticPortal` connects `ZoneA` and `ZoneB` via an oriented rectangular aperture with `Openness` in `[0, 1]` and `ClosedMaterial`.
   - When a source is occluded or in a different `Zone` (`ZoneRouter.ZoneAt3D`), `AcousticEngine` runs deterministic Dijkstra over open portals (`Openness > 0`), tightens aperture crossing points with two string-pulling passes, applies bend-angle diffraction attenuation and low-pass rolloff, and blends apparent 3D direction (`ApparentPosition`, stereo `Pan`, and HRTF `AzimuthDeg`/`ElevationDeg`) and transmission monotonically with `Openness`. Closing a portal (`Openness = 0`) smoothly restores full wall occlusion.

4. **Lock-free zero-allocation early-reflection tap bank (`pkg/sound/early_reflections.go`)**:
   - `EarlyReflectionBank` maintains a pre-allocated power-of-2 mono delay ring (1..100 ms) and up to `MaxEarlyReflectionTaps` (8) panned, one-pole low-pass-filtered taps updated via `atomic.Pointer` with 5 ms click-free crossfading and zero audio-thread heap allocations (`testing.AllocsPerRun == 0`).
   - `ComputeShoeboxEarlyReflections`, `ComputeZoneEarlyReflections`, and `ComputeRayEarlyReflections` derive 4–8 taps from `BoxZone`/`SphereZone` dimensions or nearby occluder rays consistent with wall distance (`2*d/c`) and surface absorption. `EarlyReflections(wet, taps...)` exposes the same bank as a built-in `BusEffect` and `StatefulBusEffect` (`"earlyReflections"` reserved in `pkg/sound/registry.go`), and `rtEngine` taps non-send-target buses into a pre-allocated `EarlyReflectionBank` driven by `Mixer.StepAcoustics` / `Mixer.SetEarlyReflections`.

5. **Deterministic schema-validated YAML support (`pkg/resource/sound.go`, `pkg/sceneformat/format.go`, `pkg/sceneformat/sound.go`)**:
   - `resource.SoundSpatial` adds optional `occlusion` (`disabled`, `sourceRadius`, `sampleRays`).
   - `sceneformat.SoundEmitterDoc` and `components.sound` add `disableOcclusion` and `sourceRadius`; `SoundZoneDoc` adds `absorption` and `earlyReflections`; `ObjectDoc` and `ObjectOverride` add `soundPortal` (`SoundPortalDoc` with pointer `openness` so explicit `openness: 0` round-trips distinctly from omitted `1`) and `acousticMaterial` (`AcousticMaterialDoc`).
   - `SoundScene3D` extracts `Portals` (attached under `scene3d.AttachmentSoundPortal`) and `Materials`, exposes `EnablePhysicsAcoustics(world, layerMask, cfg)` and `SetPortalOpenness(id, openness)`, and updates live emitters, zones, portals, and acoustics inside `SoundScene3D.Update`.

## Real-time audio invariants

- `EarlyReflectionBank.Process`, `EarlyReflectionBank.ProcessWetAdd`, `SoftwareVoice.Process`, and `rtEngine.render` **must** remain lock-free and allocate zero heap memory (`testing.AllocsPerRun == 0`) while live acoustic parameters and reflection taps update concurrently from the engine goroutine.
- `SoftwareVoice.process` **must** silence immediately when `gain == 0` so `Mixer.SetPaused(true)` leaves zero residual audio on the first paused block, while linearly smoothing live positive gain/pan updates to eliminate zipper clicks.
- All public acoustic inputs (`Vec3`, `AcousticMaterial`, `AcousticPortal`, `EarlyReflectionTap`, `dt`) **must** sanitize `NaN` and `Inf` so non-finite values never reach DSP state or panic.

## Alternatives considered

### Place `NewPhysics3DOccluder` directly inside Stable `pkg/sound`

Strongest argument: callers only import `pkg/sound` instead of `pkg/sound` plus `pkg/sound/acoustics3d`.

Rejected because `pkg/sound` is a Stable package while `pkg/physics3d` is Experimental, and the API stability policy (`TestStabilityTable`) forbids any Stable package from importing an Experimental package. Isolating the `physics3d` adapter in `pkg/sound/acoustics3d` matches `pkg/ai/perception3d` and keeps `pkg/sound` free of 3D physics dependencies.

### Full wave-equation or recursive multi-bounce raytraced reverb

Strongest argument: models arbitrary concave rooms and late reflections without `Zone` metadata.

Rejected because tracing hundreds of multi-bounce rays per frame breaks CPU budgets on mobile/WebAssembly targets and complicates determinism. Combining 1–9 direct/soft-edge rays, deterministic Dijkstra over `AcousticPortal` rectangles, and a 4–8 tap early-reflection delay bank paired with the existing `Reverb` bus achieves clear wall muffling, doorway panning, and 5–50 ms room cues in microseconds per frame.

### Smooth `Playback3D` apparent position directly in world space

Strongest argument: avoids storing a separate offset vector.

Rejected because smoothing world-space `ApparentPosition` directly causes fast-moving unobstructed sources to lag behind their visual transforms. Smoothing the offset `ApparentPosition - sourcePos` keeps direct unobstructed sources locked at zero lag while gliding smoothly toward and away from doorways as portals open and close.

## Consequences

- **Benefit**: 3D games gain physically grounded wall occlusion, wet-preserving same-room obstruction, doorway portal pan shifting, and 5–50 ms early reflections in pure Go with zero audio-thread allocations, strict YAML schema validation, and zero breaking changes to Stable `pkg/sound`.
- **Cost**: Each `rtEngine` pre-allocates one `EarlyReflectionBank` delay ring (~20–32 KB at 48 kHz) and scratch block even when early reflections are inactive, skipped by a single atomic load per render block.
- **Cost**: `Physics3DOccluder` casts one reverse ray per occluded segment to measure solid wall thickness; unobstructed paths still cast only one ray, and `UpdateInterval` / `RaycastBudget` bound total ray work in busy scenes.

## Verification

- `pkg/sound/acoustics_test.go` and `pkg/sound/acoustics3d/occluder_test.go`: verify `acoustics3d.Physics3DOccluder` wall count/thickness, trigger/layer filtering, and `NaN`/`Inf` safety; click-free smoothed wall occlusion and 4 kHz low-pass muffling on real-time software output; same-room obstruction preserving wet reverb send energy; multi-ray soft-edge sampling and round-robin `RaycastBudget`/`UpdateInterval` cadence; `AcousticPortal` closed/half-open/open/re-closed pan shifting, openness scaling, and multi-room shortest-path routing; shoebox and ray-driven 5–50 ms early reflections, impulse arrival timing, `testing.AllocsPerRun == 0`, and `-race` concurrent updates.
- `pkg/sound/example_test.go` and `pkg/sound/acoustics3d/example_test.go`: `ExampleAcousticEngine` and `ExampleNewPhysics3DOccluder` verify deterministic closed-wall, open-portal, and shoebox early-reflection output.
- `pkg/resource/sound_test.go` and `pkg/sceneformat/sound_test.go`: verify deterministic YAML round-trips, `Clone`/`Resolve`/`Merge`, validation error paths, `formattest.Run`, and end-to-end `SoundScene3D.EnablePhysicsAcoustics` runtime propagation.
- Verified with `gofmt -l`, `go tool nsgo test ./pkg/sound/... ./pkg/resource/... ./pkg/sceneformat/...` (and `-- -race` on `./pkg/sound/...`), `staticcheck`, `internal/repocheck`, `tools/gameschema -check`, `tools/changelog check`, and the DeepSeek agent note verification scripts.
