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
- gwob's MTL reader cannot tell an absent `Kd` from black, ignores `Tr` and keeps `Ke` as raw text, so the importer reads the MTL statements it converts (`newmtl`, `Kd`, `d`/`Tr`, `Ke`, the PBR extension's `Pr`/`Pm`, `map_Kd`, `map_Bump`/`bump`/`norm` with `-bm`, and `map_Pr`/`map_Pm`) itself and ignores the rest (#3767).
- glTF keeps roughness and metallic in the green and blue channels of one image, while MTL names two greyscale maps, so the importer decodes `map_Pr` and `map_Pm` and writes one packed PNG, white in a channel whose map is absent so the factor alone applies. Both maps must have the same size; resampling one to the other would invent texels the author never painted.
- The stl package reads any binary file whose length does not match its header's triangle count as ASCII, so the importer reports that mismatch with the byte offset first.

## Alternatives considered

Keeping conversion outside the runtime avoids dependencies but leaves headless scene loading unable to consume common model assets. Adding separate mesh representations would duplicate every downstream renderer and collision path. Writing a full OBJ parser would avoid the gwob workarounds, but the gaps are narrow and observable, and the face, index and relative-index handling is what the library does well.

## Consequences

Scenes can load common mesh exchange formats without a Blender conversion step. `TestOBJRendersLikeGLTF` pins that an OBJ with MTL color and texture renders pixel-identically to the same quad as glTF, `TestOBJPBRMaterialRendersLikeBlenderGLB` that a metallic, normal-mapped cube Blender exported as OBJ and as `.glb` (fixtures in `pkg/scenemodel/testdata/blender_steel`) renders alike, and fuzz tests cover both importer entry points. PLY import/export, OBJ/STL exporters, smoothing groups, `-s`/`-o` map options, `map_Ke`/`map_d`, `Ns`/`Ks`, and WebP maps were later added in [PLY loader, OBJ/STL/PLY exporters, and OBJ/MTL import upgrades in pkg/gltf](2026-12-21-gltf-ply-obj-stl-exporters.md), and pure-Go binary/ASCII FBX import was added in [Pure-Go binary and ASCII FBX loader in pkg/gltf](2026-12-21-gltf-fbx-loader-4314.md); per-vertex OBJ colors and a `game assets` model target with OBJ/STL/PLY/FBX inputs remain for later work.
