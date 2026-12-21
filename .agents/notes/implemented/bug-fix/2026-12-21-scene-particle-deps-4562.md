# Agent Note: Report 3D particle and effect files as their own scene dependency kinds

Status: implemented

## Problem

`sceneformat.Dependencies` is both the preload list `assets.Group.AddScene` loads before `sceneformat.Build` runs against `memSceneResolver` (which serves only what was preloaded) and the list hot reload matches to decide which scenes to rebuild (#4562). It reported `particles3d.file` as `"particles"`, so `pkg/assets` decoded the 3D emitter file with the strict 2D loader and failed the whole group on any real 3D file. It did not report `particles.effect` or the emitter files an effect names at all, so `Build` failed with `file "..." not preloaded` when it read the effect, and editing the effect or one of its emitter files never rebuilt the scene.

## Decision

- `pkg/sceneformat/deps.go` adds two kinds: `DependencyParticles3D = "particles3d"` for `particles3d.file` and for each `emitters3d[].file` of an effect, and `DependencyEffect = "effect"` for `particles.effect`. `DependencyParticles` keeps meaning a 2D emitter file only, so `particles.file` and each `emitters[].file` of an effect stay under it.
- When the resolver is a `FileResolver`, `collectObjectDeps` reads and parses each effect once per `Dependencies` call with `particles.UnmarshalEffectYAML`, as it already does for materials, and reports its file-backed emitters. A missing or malformed effect fails `Dependencies` with the effect's path. Without a `FileResolver` only the effect path itself is reported. Emitter paths in an effect are project-relative, as `EffectEmitter.File` documents, so they are reported unchanged.
- `pkg/assets` needs no new loader: both new kinds fall through to the raw-bytes path (`startSceneFileDep`, the default branch of `isDepLoaded`, and the default branch of the staged reload in `sceneReloadJob.fetch`), so `memSceneResolver.ReadFile` and `stagedSceneResolver.ReadFile` serve them to `Build`'s `getEffect` and `getParticles3D`. 2D emitter files named by an effect go through the existing `"particles"` loader and reach `Build` through `ParticlesResolver`.
- Reload matching works off the same list, so `Manager.Reload` of an effect, of either kind of emitter file it names, or of a `particles3d` file rebuilds every scene that uses it; an effect edit that names a new emitter file re-runs `Dependencies` on the edited bytes and fetches the new file before the rebuild.

## Alternatives considered

- **Keep `"particles"` for 3D files and sniff the file in `pkg/assets`**: no new kind for tools to learn, but `game deps` output and pack scripts would keep conflating two incompatible schemas, and every consumer would need its own sniffing.
- **Decode 3D and effect files during preload into typed caches, as 2D particles are**: errors would surface during preload instead of at build time, but `Build` reads both through `FileResolver.ReadFile` and has no typed resolver hook for them, so a typed cache would need new resolver interfaces in `sceneformat` for no change in what users see; `Build` already wraps parse errors with the file path.

## Consequences

- Scenes with `particles3d` objects or `particles.effect` objects load through asset groups without adding files by hand, and the 3D file is available from `Group.Bytes` for the scene model's 3D particle loader.
- `Dependencies` now opens every effect file through a `FileResolver`, so a scene naming a missing effect fails `Dependencies` (and `game deps`) where it previously listed nothing for it.
- Tools reading `Dependency.Kind` see two new values; `game deps` prints `particles3d` where it printed `particles` for 3D files.
- `pkg/sceneformat/deps_test.go` (`TestDependenciesParticles3DAndEffects`) and `pkg/assets/scene_particles_test.go` cover the kinds, a 3D file using keys the 2D schema refuses, an effect with inline, 2D-file and 3D-file emitters, and reloads of the effect, each emitter file and the `particles3d` file.
