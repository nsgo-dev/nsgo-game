# Agent Note: Shader material file contract

Status: implemented

## Problem

Custom shader materials were available only through low-level Go and hot-reload definitions. Scene resource materials had no shader path or typed parameter representation, so a scene could not carry a custom WGSL/Kage material while preserving strict YAML validation.

## Decision

`resource.Material` accepts a project-relative `.wgsl` or `.kage` `shader` and a `ShaderParams` block with deterministic typed maps for float, vec2/3/4, CSS color and texture values. Shader materials reject built-in PBR fields and validate texture paths and color syntax. The resource schema remains version 1 because the fields are optional and existing material meanings are unchanged.

## Alternatives considered

- Reusing `hotreload.MaterialDef` would couple resource files to a separate schema with no `type` header and make scene resource parsing inconsistent.
- A single `map[string]any` parameter map would make unknown value types and YAML coercions ambiguous, weakening strict validation.

## Consequences

Scene resources can now carry shader identity and typed values; `scenemodel` now binds and draws them through `render3d.CustomMaterial` (see `../feature/2026-12-06-scenemodel-custom-shader-materials-3220.md`). Include expansion and global shader uniforms remain follow-up work.
