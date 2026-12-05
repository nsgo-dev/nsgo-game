# Agent Note: Import OBJ and STL scene models through glTF

Status: implemented

## Problem

Scene model loading only accepted glTF containers, forcing headless projects to convert OBJ and STL assets before they could be checked or rendered (#3275).

## Decision

`gltf.LoadModelFS` accepts `.gltf`, `.glb`, `.obj`, and `.stl`. OBJ and STL inputs are parsed with established pure-Go parsers (`github.com/udhos/gwob` v1.1.0, MIT; `github.com/hschendel/stl` v1.0.5, MIT) and converted to glTF JSON with an embedded buffer, which `gltf.Load` validates. The scenemodel assets, `game check` (scene models and component model fields), sceneformat physics, the editor's physics resolver and navmesh baking all load models through it, so they keep the existing glTF document contract.

The conversion works around gaps in gwob rather than replacing it:

- gwob drops a malformed face or vertex line and only logs it, so the importer passes a logger and turns the first `readLines:`/`scanLines:` message into the load error (it carries the line). Statements gwob does not know (`l`, `vp`, unreadable `s` values) stay ignored, so real Blender and Maya exports load.
- gwob packs every vertex into one float array whose stride depends on whether any vertex had `vt` or `vn`, so a file mixing layouts has no fixed stride. The importer scans face tokens first and rejects mixed layouts with the line number instead of misreading the array.
- gwob starts a new group at every `o`, `g`, `usemtl` and `s` change. Groups of one name merge into one mesh with one primitive per material, and empty groups (Maya's `g default`) are dropped, so `modelNode`/`modelMesh` select a whole object.
- gwob shares a vertex between faces that name the same `v`/`vt` pair, so without `vn` every triangle gets its own vertices before flat normals are assigned.
- gwob's MTL reader cannot tell an absent `Kd` from black, ignores `Tr` and keeps `Ke` as raw text, so the importer reads the five MTL statements it converts (`newmtl`, `Kd`, `d`/`Tr`, `Ke`, `map_Kd`) itself and ignores the rest.
- The stl package reads any binary file whose length does not match its header's triangle count as ASCII, so the importer reports that mismatch with the byte offset first.

## Alternatives considered

Keeping conversion outside the runtime avoids dependencies but leaves headless scene loading unable to consume common model assets. Adding separate mesh representations would duplicate every downstream renderer and collision path. Writing a full OBJ parser would avoid the gwob workarounds, but the gaps are narrow and observable, and the face, index and relative-index handling is what the library does well.

## Consequences

Scenes can load common mesh exchange formats without a Blender conversion step. `TestOBJRendersLikeGLTF` pins that an OBJ with MTL color and texture renders pixel-identically to the same quad as glTF, and fuzz tests cover both importer entry points. FBX, PLY, smoothing groups, per-vertex colors, `map_Kd` options and a `game assets` model target with OBJ/STL inputs are left for later work.
