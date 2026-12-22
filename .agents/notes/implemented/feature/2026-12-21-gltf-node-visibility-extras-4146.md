# Agent Note: Round-trip hidden nodes and node extras through glTF

Status: implemented

## Problem

A model with parts that start hidden (dismemberment caps, damage states, alternate weapons) could not round-trip through NSGo Game. `pkg/gltf` ignored `KHR_node_visibility`, so a node marked `visible: false` loaded and drew. `ExportGLB` either skipped hidden subtrees or, with `IncludeHidden`, wrote them as ordinary visible nodes, and it wrote no node `extras`, so per-node metadata such as a gameplay role was lost. Kiln's `kiln dismember` post-processed every exported GLB to add both, and games still hid the caps by name in code after loading (#4146).

## Decision

- **Load**: `gltf.Load` reads `KHR_node_visibility` into `gltf.Node.Hidden` (a non-object extension or a non-boolean `visible` is a `loaderr` error) and accepts the extension in `extensionsRequired`. `gltf.Node.Extras` already held node extras.
- **Build**: `scenemodel.Build` sets `Visible = false` on the scene node it creates for a hidden glTF node, so the scene3d hierarchy hides the subtree and `SetVisible(true)` shows it at run time. A `modelNode` selection drawn on the object's own node keeps the object's `visible`, as it already keeps the object's transform. Each model node's extras are attached to its scene node as a `json.RawMessage` under `scenemodel.ExtrasAttachmentKey` (`"scenemodel.extras"`).
- **Export**: two opt-in `ExportOptions` fields.
  - `NodeVisibility` includes hidden (but enabled) subtrees and marks hidden glTF nodes with `KHR_node_visibility` `visible: false`, declared in `extensionsUsed`. A node under an exported parent is marked from its own `Visible`/`Enabled`, so a hidden child of a hidden parent stays hidden when the parent is shown after re-import. A node written as a scene root (every node with `Flatten`, a skinned mesh root, a child of a collapsed identity layer, an export root under a hidden scene ancestor) is marked from its effective state, because no exported parent carries its ancestors' visibility. Coarser LOD nodes share the marker of the node carrying level 0. With `IncludeHidden`, disabled nodes are written and marked hidden too. `KeepNodes` and `KeepSkeleton` walk the hidden nodes it lets through, as they walk the ones `IncludeHidden` does.
  - `NodeExtras` writes the `ExtrasAttachmentKey` attachment as the glTF node's `extras`. A node split in two writes them on the half that keeps its name (the mesh root of a glTF-sourced skin, the transform node of an envelope skin), so name lookups and re-import find them; LOD nodes carry none. An attachment that is not a `json.RawMessage` or not valid JSON is an error.
- With both options unset, the output is byte-identical to before, even when scene nodes carry extras attachments.

## Alternatives considered

- **One option for visibility and extras**: matches the issue's "new mode" wording and is one field for Kiln to set. The two are independent (a caller may want metadata without shipping hidden parts, or the reverse), and each mirrors an existing single-purpose option such as `Cameras` and `Lights`.
- **Write extras and visibility by default**: avoids an option, but glTF models that carry extras would export different bytes for every existing caller, and the documented promise is that unset options leave the output unchanged.
- **Mark only the topmost hidden node of each hidden subtree**: writes fewer markers, but loses a hidden child's own state, so showing its parent after re-import would also show the child.
- **A typed `Extras` field on `scene3d.Node`**: more discoverable than an attachment key, but `scene3d` knows nothing about glTF, and `scenemodel` already exposes `AttachmentKey`, `FurAttachmentKey` and `TerrainAttachmentKey` the same way.
- **An `extras` field on `ObjectDoc`**: lets YAML authors set node metadata, but adds a format field the issue does not need; code that builds or edits a scene sets the attachment, and `properties` already carries authored metadata.

Related: [SampleGLTFAnimation skipped tracks](2026-12-09-sample-gltf-animation-skipped-3765.md) records that visibility tracks are not written as `KHR_node_visibility` animation channels; this note covers only static visibility.

## Consequences

- **Benefits**: Kiln and other tools can export hidden caps and node roles directly, and games load them hidden with their metadata on the scene node.
- **Costs**: a `KHR_node_visibility` hidden node now also hides a camera on it at run time, which the extension says visibility should not affect; scene3d visibility hides everything under a node. The editor's model import preview still draws hidden nodes.
- **Testing**: `TestLoadNodeVisibility` and `TestLoadNodeVisibilityValidation` (`pkg/gltf/visibility_test.go`) cover parsing and errors; `pkg/scenemodel/export_glb_visibility_test.go` covers the export, load, build, show-at-run-time and re-export round trip, `modelNode` selections, `Flatten` and `IncludeHidden` markers, byte identity without the options, extras errors, and a split glTF-skinned node.
