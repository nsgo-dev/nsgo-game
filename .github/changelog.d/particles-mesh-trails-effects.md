### Added

- `pkg/particles`: support multi-mesh draw pass variants (`meshPaths` with optional `meshWeights` and deterministic per-particle selection), LightRig-lit and unlit mesh particle pipelines, 3D `EffectPlayer.SetTransform3D`, 3D effect parameter bindings (`attractors`, `turbulence`, `colliders`, `trail`, `subEmitters`), and `vec2` parameter bindings (#4574).
- `pkg/scenemodel`, `pkg/sceneformat`, `pkg/cutscene`: render `kind: mesh` particle passes (lit by the scene's `LightRig` or unlit) and 3D `ribbon`/`tube` trails in `scenemodel.Renderer` and cutscene `control` clips, and support composite 3D effects (`particles3d.effect` + `params`) with `Built.Effects3D` (#4574).
- `pkg/cues`, `pkg/cues/cuefx`, `pkg/editor`: play effect files in `cuefx` through `EffectPlayer` with cue `params`, `delay`, `duration`, and `minQuality`, and add effect pickers and typed parameter controls (preserving `params` on atlas changes) to the editor inspector for 2D and 3D particle objects (#4574).
