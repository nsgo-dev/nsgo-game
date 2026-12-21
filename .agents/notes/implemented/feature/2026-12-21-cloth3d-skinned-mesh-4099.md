# Agent Note: cloth3d simulates a skinned mesh through per-vertex anchors

Status: implemented

## Problem

The scene `cloth3d` component built only a rectangular grid pinned at named corners or edges ([scene cloth3d](2026-12-06-scene-cloth3d-xpbd-3268.md)). Garments such as skirts and capes are simulated on a proxy mesh shaped like the garment, with a per-vertex max distance from the skinned position and a backstop against the body, as Unreal Chaos Cloth and Unity Cloth do. A scene could not run such a proxy, and `physics3d.SoftWorld` had no constraint that follows an animated target (#4099).

## Decision

1. **`physics3d.AnchorConstraint`**: `SoftWorld.Anchors`, `AddAnchor` and `SnapAnchors` tie a particle to an anchor pose (position and outward normal) the caller sets before each `Step`. `Step` moves every anchor linearly from the pose the previous `Step` ended at to the new one across its substeps, exactly reaching it at the last one. A pinned particle with an anchor is kinematic and moves with it; a free one is projected in front of the backstop plane and then inside the max-distance sphere after the other constraints in every iteration, and once more after the iterations, so the limits are hard at the end of each step even where collisions pushed the particle.
2. **`cloth3d.mesh` and per-vertex attributes (`pkg/sceneformat`)**: `mesh` names a drawing node by object ID or `<objectID>/<glTF node name>` (`Built.Node`). `maxDistanceAttribute` and `backstopAttribute` select a vertex attribute with `ParseCloth3DVertexAttribute`: `COLOR_0.<r|g|b|a>` or an underscore attribute with an optional `.x` to `.w` component, scaled to meters by `maxDistanceScale` and `backstopScale`. Grid fields are refused with `mesh`, and the attribute fields without it, in both `validateCloth3DMap` (with file, line and column) and `ResolveCloth3D`.
3. **Taking over the drawable (`pkg/scenemodel`)**: `finalizeCloths` resolves `mesh` after every object is built, so the model may come after the cloth3d object. The node's drawable must draw one part from a glTF-skinned or rigid mesh. Its part is replaced by an unshared mesh (`meshKey.cloth`) that keeps material, UVs and vertex colors, drops tangents, morph targets and LODs, and the drawable stops being skinned. `Cloth.Node` and `Cloth.Drawable` are that node and drawable; the cloth3d object draws nothing.
4. **Welding and constraints**: mesh vertices at bit-identical rest positions share a particle (`Cloth.Particles` maps every mesh vertex to its particle), so UV and normal seams do not tear. Edges get distance constraints and manifold edges dihedral bending, in triangle order. Welded vertices take the smallest attribute value; a max distance of 0 pins the particle.
5. **Posing anchors**: each welded vertex keeps its rest position, rest normal and the first vertex's skin influences. `SimulateTo` reads the pose once per call that steps (`render3d.SkinVertex` with `Skin.JointMatrices(_, nil)`, or the node's world matrix for a rigid mesh) and spreads it linearly from the previous stepping call's pose over the steps taken. A rewind copies the rest snapshot, reseats mesh particles on the current pose and snaps the anchors.
6. **Drawing**: `clothMesh.sync` writes particles into the node's current space and recomputes normals over welded vertices. `Renderer` now also rewrites the colored vertex buffer of a cloth part drawn with vertex colors, and weights the outline normals as at upload.

## Alternatives considered

1. **Drawing the cloth on the cloth3d object's own node and hiding the source node**: keeps the grid layout where the component's object draws. Hiding a node hides its children too, and the cloth object would need its own transform and material bookkeeping, so the cloth takes over the source drawable in place instead.
2. **Moving pinned particles from `scenemodel` between steps**: needs no `physics3d` change, but a pinned vertex would jump at the first substep and the max distance would only be enforced after the step, letting the hem stretch through its neighbors. Rejected for a solver constraint interpolated over substeps.
3. **A sphere backstop like Chaos Cloth**: smoother away from the vertex, but needs a second per-vertex radius. A plane behind the skinned position covers the body-penetration case with one value, and the max-distance sphere already bounds sideways motion.
4. **Reading constraints from a sidecar file**: keeps glTF untouched, but asset tools already paint the mask into COLOR_0 or an underscore attribute, which the model loader keeps on `Mesh.Custom`.

## Consequences

- **Benefits**: a scene can attach cloth to a skinned character in YAML, with waist vertices following the joints exactly, the rest swinging within painted limits, and the same pose sequence giving bit-identical particles. Grid cloths keep their behavior, and scenes without anchors pay no extra work in `Step`.
- **Costs**: a mesh cloth's result depends on the pose history, not only on `t`; it lags the skeleton by up to one step when a frame takes no step; it draws without its normal map; envelope-skinned objects and multi-primitive nodes are refused; collisions against the animated body itself rely on the backstop, as dynamic and kinematic bodies are still not cloth colliders.
- **Verification**: `pkg/physics3d/xpbd_anchor_test.go` (substep interpolation, snapping, max distance and backstop limits), `pkg/sceneformat/cloth3d_test.go` (selector parsing, resolution, field conflicts and loaderr locations), and `pkg/scenemodel/cloth3d_mesh_test.go` (the walking skirt acceptance scenario with determinism and reset, COLOR_0 masks, rigid sources, build errors, and in-place redraw through one `Renderer`).
