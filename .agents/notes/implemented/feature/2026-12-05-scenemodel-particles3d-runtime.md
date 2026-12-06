# Agent Note: scenemodel CPU particles3d runtime, rendering, and tooling

Status: implemented

## Problem

Scene format accepted `particles3d` object records, but `scenemodel.Build` ignored them, `scenemodel.Renderer` drew no particles, `assetcheck` did not validate referenced `*.particles3d.yaml` files, and `refs` / `game mv` skipped `particles3d.file`. Offline and real-time callers could validate a scene with `particles3d` yet got silent empty renders and broken file moves.

## Decision

`scenemodel` loads each referenced definition through `Particles3DResolver` (implemented by `Assets` and the editor's `scene3DAssets`) using the versioned YAML loader. `Built.Emitters3D` stores one `*Emitter3D` per object in document order, with `Built.Emitter3D(id)` for by-ID lookup, holding the object ID, node, autostart/running state, optional resolved `*Texture` (from the object's `material` when the object has no geometry, or from a `quad` draw pass's `material`), and CPU `*particles.Emitter3D`.

`Build` and `BuildObject` initialize each emitter's transform after parenting; `StepParticles` samples each node's world transform before stepping (`Step` when running, `Advance` when stopped); `SeekParticles` resets all emitters, restores `Running` to `Autostart`, syncs transforms, and replays fixed steps up to `t` so offline poses are independent of prior playback. The file's `seed` passes through unchanged (including `0`, which `Emitter3D` seeds deterministically via PCG). `StartEmitter` and `StopEmitter` toggle only emission state so live particles expire naturally.

`Renderer` owns per-handle `particles.GPUParticles3D` buffers (created in `registerBuilt` and released in `releaseHandle`, supporting both the base `Built` and dynamic `Renderer.Add`/`Remove`) plus cached `particles.NewParticlePipeline` pipelines keyed by `(blend, textured, flipbook)`. During `Prepare` / `PrepareScene`, each visible, enabled emitter matching `Renderer.LayerMask()` refreshes its node transform (so `space: local` tracks post-step node moves), calls `SortByDepth` from the camera when `Blend != BlendAdditive`, uploads packed billboard or flipbook instances, and adds live particle, draw-call, triangle, and vertex counts to `RenderStats`. The prepared emitter draws are then ordered by emitter depth so separate alpha or premultiplied emitters submit far-to-near even when document order is near-to-far. `DrawTransparent` (and `Draw`, `RecordScene`, `CaptureFrame`, and `recordSceneWithFogVolumes`) draws the prepared emitters after alpha-blended meshes and foliage with depth testing enabled (`CompareLessEqual`) and `DepthWrite: false`. Untextured non-flipbook particles use `ParticleWGSL` (solid quad) rather than `ParticleSoftCircleWGSL` because `ParticleSoftCircleWGSL` masks only alpha and not RGB, which would produce bright corners under `BlendPremultiplied`. Flipbook emitters without an explicit material texture bind the renderer's white texture so the 56-byte flipbook pipeline works consistently. Mesh draw passes (`kind: mesh`) and `trail` ribbons are skipped by `Renderer` for now and documented as follow-up.

In tooling, `pkg/tooling/assetcheck` treats `*.particles3d.yaml`/`.yml` as non-resource YAML, parses referenced files (in objects and overrides) via `particles.UnmarshalConfig3DYAML`, and reports missing or invalid files at the referencing scene's `particles3d.file` field. `pkg/tooling/refs` scans and rewrites `particles3d.file` under `FieldParticles3D` across scene objects, top-level overrides, instance overrides, and prefabs.

## Alternatives considered

- Put file loading directly in `scenemodel.Build` by requiring `*Assets`. Rejected because existing custom model resolvers would lose the resolver abstraction used by grid maps and materials.
- Add particle state to `scene3d.Node` attachments only. Rejected because callers need document-order iteration and deterministic seek controls across all emitters.
- Keep `Renderer` particles limited to the base `Built` (like `Decals`) instead of per-handle `handleEntry`. Rejected because per-handle registration reuses `registerBuilt`/`releaseHandle` lifecycle and lets dynamically spawned prefabs (`Renderer.Add`/`Remove`) render 3D particles cleanly.
- Use `ParticleSoftCircleWGSL` for untextured particles. Rejected because `ParticleSoftCircleWGSL` modulates only alpha and leaves RGB unattenuated outside the circle, causing glowing quad corners with `BlendPremultiplied`.

## Consequences

Build failures identify `particles3d.file` through the existing object field error path (or `material` when an object-level material fails). The node's world rotation composes with the file's `rotation` (zero meaning identity) into `Emitter3D.Rotation`, while `direction` and `up` stay in the file's frame and `position` stays rotated/scaled relative to the node. World-space particles keep their previous positions when the owning node or its parent moves, while local-space packing follows the updated node transform. Both display (`RGBA8Unorm`) and HDR (`LinearOutput` / `PostTarget`) targets and MSAA 4 work with `Renderer` particle drawing, while mesh draw passes and trails remain follow-up work.

Tests cover construction, overrides, document order, autostart and stop expiration, world-space and local-space particles under moving parents, config `position` offsets, node rotation in both spaces, zero seed, seeking from autostart, packed-instance determinism (build-vs-build and seek-vs-step), blend modes (`alpha` depth-sorted per emitter and across emitters, `additive`, `premultiplied`), depth occlusion without depth writes, flipbook animation frames, visibility and layer masks, `RenderStats`, MSAA 4, HDR, `RenderImage`, dynamic `Add`/`Remove`, a software-GPU golden render (`pkg/scenemodel/testdata/golden/particles3d_campfire.png`), `assetcheck`, and `refs`/`PlanMove`.
