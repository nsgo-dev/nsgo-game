# Agent Note: glTF meshes keep their own names

Status: implemented

## Problem

glTF names nodes and meshes separately, but a `Drawable` knew only its node, so `ExportGLB` named every mesh after the node and a round trip lost the mesh's name (#5118).

## Decision

`Drawable.MeshName` holds the name. `Build` copies it from the glTF mesh of the drawable's first part, which carries it since the part's mesh key drops the document for models loaded by path. `ExportGLB` falls back to the node name, as before, when it is empty.

The name is part of the key under which drawables share an exported mesh, at level 0 only: a coarser level's name is derived, and splitting shared level meshes over it would only grow the file.

## Alternatives considered

### Reading the name from `Built.Models` at export

It needs no new field, but a drawable built in code has no model, which is the case the issue asks for.

## Consequences

- Exporting a loaded model now writes the source's mesh names where it wrote node names.
- An envelope-skinned object made of several drawables, and an HLOD proxy, have no single source mesh and keep the fallback.
