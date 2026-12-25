# Agent Note: Visibility pointer tracks on an ancestor reach its descendants' moved geometry

Status: implemented

## Problem

#5122 copied a `GLBPointerTarget` visibility track onto the nodes outside the target's glTF subtree that draw the target's own geometry. `geometryNodesOutside` only looked at the target's exported index, but the exporter also moves the geometry of nodes under the target out of that subtree: a glTF-skinned descendant `gltfSkinOnRoot` writes as a scene root, a split skinned descendant's mesh root (`meshNodeOf`), an envelope skin's `_mesh` root, and those meshes' LOD roots (`skinnedMeshLODs`). A visibility track on a character's root therefore hid the skeleton but not the mesh (#5125). Static `NodeVisibility` handles this because `decorateNode` uses the effective visibility for root nodes.

## Decision

- `geometryNodesOutside(n)` walks n's source subtree and, for each exported node, collects its exported node, split mesh root, that mesh's LOD roots and its LOD siblings, keeping those that are not in the glTF subtree of n's exported node. Order is source pre-order, so the target's own nodes come first in the order #5122 wrote them; a set drops repeats.
- With `NodeVisibility`, it skips a descendant hidden or disabled (and its subtree), and returns nothing when an ancestor of the target is, mirroring `decorateNode`: those roots are written `visible: false`, and a copied track would show them. The target's own flag is ignored, since its track replaces it.
- Copies no longer join the duplicate-pointer check. When a copy writes the same pointer as another copy or as an explicit track, `combineVisibilityPointers` writes one track at the first one's place, keyed at the union of their times, with value 1 only while every track's STEP value is non-zero. Each must be STEP with one value per key; otherwise the export fails. Explicit duplicates still fail as before.
- `TestExportGLBVisibilityPointerOnAncestorHidesMovedGeometry` covers RiggedSimple's object and `Z_UP` above a moved or split Cylinder, a group and a grandparent above the #3722 envelope leg, the skinned LOD model alone and split, rigid LOD siblings under the target, and both `NodeVisibility` skips. It checks the copied nodes, that every mesh node named after a source descendant is covered, and that the written pointers fed back as strings export the same bytes. `TestExportGLBVisibilityPointersOnNodeAndAncestorsCombine` checks the combined Cylinder track in three track orders and the error for a LINEAR track.

## Alternatives considered

- **Copy only onto nodes without a track of their own**: avoids combining, but a blinking part would ignore its character's hide.
- **Error on any overlap**: an export that worked before (a root track plus a part's own track) would start failing.
- **Move moved or split mesh roots under the ancestor**: changes the skinned layout of #3722 and #3733 that viewers and re-import rely on.

## Consequences

- A visibility Target track on an ancestor of moved skinned geometry writes one more pointer channel, sampler and output accessor per extra node.
- An export with a visibility track on a node and on its ancestor writes a combined track on the moved mesh root with values 0 and 1, and fails if one of those tracks is not STEP.
- With `NodeVisibility`, a visibility Target track under a statically hidden ancestor no longer writes a copy onto its mesh root, which #5122 did and which showed the mesh.
- Exports without visibility Target tracks are byte-identical.
