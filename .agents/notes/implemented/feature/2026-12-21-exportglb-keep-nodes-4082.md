# Agent Note: Let ExportGLB keep nodes it would prune

Status: implemented

## Problem

`ExportGLB` writes only nodes that draw, skin joints, camera, light and animated nodes, and their ancestors (`prepareRequiredNodes` in `pkg/scenemodel/export_glb.go`). A coarser skeleton LOD whose skin drops finger, face or twist joints therefore loses those nodes, so its file no longer shares LOD0's hierarchy, and empty socket or attachment nodes a game looks up by name disappear. Tools worked around it by exporting a padded skin and cutting it back in the written buffers (#4082).

## Decision

- **`ExportOptions.KeepNodes func(*scene3d.Node) bool`**: called once per node under the export roots that `IncludeHidden` lets through, in document order. A node it returns true for joins `requiredNodes`, so the existing ancestor marking and root extension export it with its name, transform and parents, and `visitFlattened` writes it as a root with its world transform. A predicate rather than a set of nodes or names lets callers match by name, `UserData` or position in the tree without building a set first.
- **`ExportOptions.KeepSkeleton bool`**: keeps every included node under the nearest common ancestor of each exported skin's joints. `Skin` stores no glTF `skeleton` property, and glTF defines the skeleton root as the closest common root of the joints, so the export computes it. When that ancestor is a `Built.Layers` node, the parent of an export root, or above either (envelope skins whose joints are sibling objects, or a `Built` holding only drawables), walking it would keep a whole layer or nodes outside `Built`, so each joint's subtree is kept instead.
- **Nodes that draw are never marked**: they are exported anyway, and marking a glTF-skinned or envelope-skinned node as required would change where its mesh goes (`gltfSkinOnRoot`, the identity-root rule in `visitHierarchical`). Joints are skipped as already required.
- **Hidden nodes follow `IncludeHidden`** for both options, as cameras, lights and animation channels do. Joints stay exported regardless of visibility as before.

## Alternatives considered

- **Keeping kept nodes outside `requiredNodes` in a new map**: every check that reads `requiredNodes` (`subtreeNeeded`, `gltfSkinOnRoot`, flattening) would need the new map too, and the result would be the same once drawing nodes are excluded.
- **Taking the topmost skeleton node from the source glTF**: `Skin` does not keep the glTF skin's `skeleton` index, the property is optional, and envelope skins have none. The common ancestor is the spec's own definition and works for both.

## Consequences

- **Benefits**: per-LOD character files share one hierarchy without post-processing, and sockets survive export.
- **Costs and known limits**: a skeleton LOD that drops joints above the remaining joints' common ancestor (such as the root bone) shrinks the skeleton root, so those joints are not kept; skeleton LODs normally drop leaf joints. Without layers in `Built`, the common ancestor can be any node, and everything under it is kept.
- **Verification**: `pkg/scenemodel/export_glb_keep_test.go` checks kept sockets' names, parents and transforms (hierarchical, flattened and with `IncludeHidden`), the predicate's call set, byte-identical output for a predicate that keeps nothing or only drawing nodes, a subset skin (envelope and glTF-sourced) writing the full skeleton while listing only its joints with the glTF skinned mesh still on its identity root, and the fallback for a layer or an ancestor of the export roots.
