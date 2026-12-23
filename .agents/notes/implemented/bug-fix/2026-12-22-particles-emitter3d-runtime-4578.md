# Agent Note: Keep 3D fading trail styles, draw sub-emitters with their own material, keep gravity world-space, and keep runtime callbacks on reload

Status: implemented

## Problem

An audit of the 3D particle runtime found that `Emitter3D` and the scene renderer did not do what their docs promise (#4578):

- A `particleTrail3D` stored only points and took its style from the emitter at draw time. After `DetachTrail3D` or a `ReloadConfig` without a trail, `AppendTrailVertices` drew the fading trails as the default white 0.2-wide ribbon and `Step` aged them with the 500 ms default lifetime. `hasTrails` also counted `particleTrails` slots that nothing shortened, so a once-trailed emitter stepped on the serial general path forever.
- `Renderer.prepareParticles` and `prepareExternalParticles` uploaded a whole sub-emitter hierarchy into one buffer and drew it with the parent's blend, flipbook layout and sort decision, so an additive flipbook child under an alpha parent was alpha-blended without UVs, and an alpha child under an additive parent was never sorted.
- `Step` added `Gravity` to the stored velocity unrotated, which for `SpaceLocal` is in the emitter's rotated frame, while attractor and turbulence acceleration were turned into that frame. The GPU simulator and the 2D `Emitter` did the same.
- `ReloadConfig` replaced `Shape`, `Colliders` and `Attractors` outright, dropping runtime callbacks a definition cannot carry, and `EffectPlayer` reloads on every `Play` and parameter change.
- Docs drifted: `VectorFieldFn` runs on several goroutines above 32768 particles without saying so, `Event` named `Effect.OnEvent` and 3D emitters, `sourcedocs` gave `Emitter3DConfig.MaxParticles` the `FallbackMaxParticles` comment because it matched any later mention of a field name, and `particles.md` placed point and mesh shapes in the `Direction` frame.

## Decision

- **Trail styles (`pkg/particles/emitter3d.go`, `trail3d.go`)**: `particleTrail3D.style` points to an immutable `Trail3DConfig` snapshot. `currentTrailStyle` keeps one snapshot per emitter in `trailStyle` and replaces it only when `Trail3DConfig.equal` reports a change, so a step allocates nothing while the style holds. `fadeTrail3D` stamps the snapshot on every trail that moves to `fadingTrails` (particle death, kill collision, `DetachTrail3D`, `ReloadConfig` without a trail), and fading trails age and draw with their own style. `fadeLiveTrails3D` moves all live trails and sets `particleTrails` to nil, so `hasTrails` is just `Trail != nil` and the next step takes the fast or parallel kernels. A `Trail` set to nil directly is handled the same way at the start of the next step, under the last snapshot.
- **Per-emitter draws (`pkg/scenemodel/renderer_particles.go`)**: `Emitter3D` gains `SortOwnByDepth`, `AppendOwnInstances` and `AppendOwnFlipbookInstances`; `SortByDepth` now calls `SortOwnByDepth` after its children and its doc says the order holds within one emitter. `appendParticleTreeDraws` walks the hierarchy depth first and gives each emitter with live particles its own instance buffer (`particleNodeGPU`, indexed by walk order), sort, pipeline and draw. The draws share the root's camera depth, so the stable back-to-front sort keeps a hierarchy together in parent-then-child order. Stats count one transparent draw per non-empty emitter, and the capture pipeline key gains `.flipbook` for the flipbook layout.
- **World-space gravity**: `Step`, `GPUEmitter3D.writeParams` and the 2D `Emitter.update` turn `Gravity` (or `GravityX`, `GravityY`) by the inverse of `Rotation` for `SpaceLocal`, as they already did for attractors and turbulence. The field docs say the acceleration is world-space.
- **Runtime callbacks**: `Emitter3DConfig.keepRuntimeCallbacks` runs in `ReloadConfig` on the private clone. A collider keeps `SDFFunc`, `HeightField` and `Raycast`, and an attractor `VectorFieldFn`, when the incoming entry at the same index has the same `Kind` and no callback of its own; a mesh `Shape` keeps its `MeshSurface3D` when the incoming shape is a mesh with the same mesh path and no surface, and only the mesh data is swapped so the incoming `EmitFrom`, `Offset`, `Rotation` and `Scale` apply. Sub-emitter rules recurse by index.
- **Docs**: `VectorFieldFn` and `particles.md` state the concurrency contract; `Event`, `Event.Emitter` and `EffectEmitter.Events` name `EffectPlayer.OnEvent` and 2D emitters only; `Emitter3DConfig.MaxParticles` and `Gravity` get comments. `sourcedocs.namesField` matches a field only in the list of names (optionally led by "and" or "or") that opens the comment or follows ". ", "; ", ": " or ", ", which keeps "X and Y are the top left, and Width and Height its size" and drops "FallbackMaxParticles, when positive, replaces MaxParticles". `docs.json` is regenerated; the narrower rule also drops over a hundred inherited descriptions elsewhere that only mentioned a field, such as `Slider.Min` taking the `ValueText` comment or `Material.BumpScale` taking `BumpMap`'s.

## Alternatives considered

- **Clone the trail style into every fading trail**: simpler, but allocates per dying particle; one shared snapshot replaced only on change costs a slice comparison per step.
- **Iterate `Children()` in the renderer and call the existing hierarchy methods**: those methods pack and sort the whole subtree, so a child with grandchildren would be drawn twice; own-only methods are the smallest API that lets a caller draw one emitter.
- **Per-particle depth sorting across parent and children**: would need one buffer, which cannot hold two blend modes or two instance layouts; per-emitter draws match how one material per draw works elsewhere in the renderer.
- **Rotate gravity only on the CPU**: the GPU simulator mirrors `Emitter3D.step` operation for operation, and its comparison test would diverge for rotated local emitters.
- **Keep runtime callbacks regardless of kind or mesh path**: a definition that changes a collider's kind or names another mesh would then run a stale callback against the wrong shape.

## Consequences

- A sub-emitter hierarchy costs one draw call per non-empty emitter in scenes, and `TransparentDraws` counts them.
- `SpaceLocal` effects whose authors compensated for the old rotated gravity now fall the other way when rotated; the fix matches the field docs.
- A definition reload cannot remove a runtime callback; clearing one takes setting the field to nil after `ReloadConfig` or an entry of another kind.
- Tests: `emitter3d_runtime_test.go` covers both trail-removal paths, style changes, CPU and GPU local gravity, 2D local gravity, reload callback keeping, `EffectPlayer` `Play` and parameter changes, and a 40000-particle `VectorFieldFn` run; `emitter3d_trail_internal_test.go` checks the trail slots are dropped and the step matches a never-trailed emitter byte for byte; `renderer_particles_subemitters_test.go` checks one draw per emitter with its own blend and flipbook in scenes and `SetParticles3D`, and the alpha child's back-to-front order; `sourcedocs` covers the clause rule.
