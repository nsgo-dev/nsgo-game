# Agent Note: Import OBJ and STL scene models through glTF

Status: implemented

## Problem

Scene model loading only accepted glTF containers, forcing headless projects to convert OBJ and STL assets before they could be checked or rendered.

## Decision

The model resolver accepts `.gltf`, `.glb`, `.obj`, and `.stl`. OBJ and STL inputs are parsed with the established pure-Go parsers and converted to an in-memory glTF document. The downstream scenemodel, asset checker, physics, and navmesh paths keep the existing glTF document contract. OBJ groups become named nodes, flat normals are generated when absent, and STL facets always derive normals from winding.

## Alternatives considered

Keeping conversion outside the runtime avoids dependencies but leaves headless scene loading unable to consume common model assets. Adding separate mesh representations would duplicate every downstream renderer and collision path.

## Consequences

Scenes can load common mesh exchange formats without a Blender conversion step. The importer adds two pure-Go parser dependencies and deliberately leaves FBX, PLY, smoothing groups, and model-target packaging for later work.
