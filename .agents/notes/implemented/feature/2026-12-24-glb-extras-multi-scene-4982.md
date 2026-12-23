# Agent Note: ExportGLB extras on materials, meshes, cameras, lights, skins and animations, and several scenes

Status: implemented

## Problem

`ExportGLB` wrote free-form extras only on nodes (`ExportOptions.NodeExtras`, [node visibility and extras](2026-12-21-gltf-node-visibility-extras-4146.md)) and exactly one scene named "Scene". Engine pipelines tag materials and meshes through glTF extras, DCC exporters such as Blender's write custom properties to every object, and a DCC file with several scenes becomes several glTF scenes. Headless Kiln's `.blend` import exported each scene separately and joined the GLBs, renumbering every reference, and wrote non-node extras by rewriting the exported JSON and matching objects by name (nsgo-dev/nsgo-game#4982).

## Decision

- **Sources**: `Material.Extras`, `Camera.Extras` and `Light.Extras` (a `string` holding JSON, because those types were comparable and apidiff reports losing that as incompatible), `Drawable.MeshExtras` and `Skin.Extras` (`json.RawMessage`, as those types were never comparable). Build leaves them empty, as it leaves `Material.Name`; code that builds or converts a scene sets them.
- **Opt-in**: `ExportOptions.ResourceExtras` writes those five, next to `NodeExtras`, so a later Build that fills them from a glTF model cannot change existing exports. Cameras and lights are written only with `Cameras` and `Lights`, as before. `GLBAnimation.Extras` is written whenever set, because the clip is already caller data passed for this export, like its `Events`.
- **Generated keys win**: a material's `depthLayer`, a mesh's `targetNames` and an animation's `nsgo_events` are set over the caller's object (`exportExtras`), since `Material.DepthLayer`, the morph target names and `Events` are what Build and `anim3d` read back; a non-object then is an error. Without generated keys the caller's JSON is written as is (compacted by `encoding/json`). With no caller extras the old structs are marshalled unchanged, so bytes stay identical.
- **Sharing**: a mesh's extras join its sharing key, so drawables with different `MeshExtras` no longer share a mesh (only with the option); materials stay keyed by `MaterialID` and skins by `*Skin`, carrying the first one's extras. Only LOD level 0 meshes carry them, as only level 0 nodes carry node extras.
- **Scenes**: `ExportOptions.Scenes []GLBScene{Name, Nodes, Extras}` plus `DefaultScene`. The union of the scenes' nodes replaces the default export roots, so everything is one export pass: one geometry, mesh and material cache, one buffer. `recordRootSource` maps each glTF root node to the export root it came from, and `exportScenes` lists, per scene, the roots from its nodes plus the roots from nowhere in particular (required nodes `prepareRequiredNodes` promoted to roots, animation camera nodes, physics helper roots), in export order. A node listed by several scenes is written once and listed by each, which glTF 2.0 allows. Nil, repeated and nested scene nodes, a `DefaultScene` out of range or without `Scenes`, and `Scenes` with EncodeGLB's layer tree are errors.
- `gltf.Light` gained `Extras`, which `loadLights` reads, so light extras round-trip. `json.RawMessage` matches every other `Extras` in `pkg/gltf`, so `gltf.Light` is no longer comparable (recorded under `### Changed`), and two tests that compared it with `!=` use `reflect.DeepEqual`.

## Alternatives considered

- **`ExportGLB` over `[]*Built`**: matches building each DCC scene on its own, but `MeshID` and `MaterialID` are only unique within one Built, so every cache key would need the Built, and shared assets would be duplicated unless the caller built them into one Built anyway.
- **Extend `NodeExtras` to every object**: one option, but its name and contract are about nodes, and callers that set it today would start writing new data once Build fills the new fields.
- **Write the new fields without an option**: simpler for code-built scenes, but the issue asks for the opt-in pattern, and Build filling them later would change every existing export.
- **Put extra roots in no scene, or in the default scene only**: keeps scenes minimal, but a skin whose joints sit outside the scene's nodes would draw without them in viewers that show one scene.
- **`json.RawMessage` on `Material`, `Camera` and `Light`**: consistent with the other fields, but breaks the comparability of types callers may compare with `==`, an incompatible API change.

## Consequences

- **Benefits**: Kiln can export a multi-scene `.blend` in one call with every object's custom properties, without post-processing the JSON.
- **Costs and known limits**: Build does not fill the new fields from a glTF model, so glTF to scene to glTF keeps only node extras; `GLBCameraNode` cameras carry no extras; extras roots appear in every scene; merged extras are re-encoded with sorted keys.

## Verification

`pkg/scenemodel/export_glb_extras_scenes_test.go`: `TestExportGLBResourceExtrasRoundTrip` exports a skinned body, a crate with a depth layer, a light, a camera and a clip with events and reads every extras back through `gltf.Load` (with `depthLayer` and `nsgo_events` merged and `DepthLayer()` and `ClipFromGLTF` still reading them), and requires the bytes without the option and animation extras to equal those of the same scene without extras. `TestExportGLBMeshExtrasKeepTargetNamesAndSplitSharing` covers `targetNames` and mesh sharing, `TestExportGLBResourceExtrasErrors` and `TestExportGLBScenesErrors` the errors. `TestExportGLBTwoScenes` writes two scenes sharing the box mesh and a sky node, checks names, extras, default index, roots with `Cameras` and `Flatten`, the same accessors and buffer as a one-scene export, and pins `two_scenes.glb`, which the Khronos glTF-Validator 2.0.0-dev.3.10 reports with zero errors and warnings. Every existing golden GLB is unchanged.
