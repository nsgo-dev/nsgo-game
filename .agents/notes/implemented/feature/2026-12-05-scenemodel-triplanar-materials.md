# Agent Note: Carry triplanar material settings into scenemodel materials

Status: implemented

## Problem

Material files already expose `uv.triplanar`, but `scenemodel.MaterialFromFile` discarded the setting, so nothing downstream of `scenemodel.Build` could see whether a material asked for triplanar projection. Issue #3201 asks for `scenemodel.Renderer` to draw it with box projection; this change is only the first step of that issue, the plumbing.

## Decision

Add a `Triplanar` flag to `scenemodel.Material` and copy `resource.Material.UV.Triplanar` into it in `MaterialFromFile`. `Renderer` does not read the flag yet: `drawUniform`, the lit and unlit WGSL fragments and their fallback variants, and the render3d PBR lightmap material all still sample at mesh UVs. The docs (`scenemodel.md` and `resources.md`, en and zh), the field comment and the changelog fragment all say the flag is not drawn yet, so nobody is told a no-op works. The rest of #3201 (object-space varyings, a triplanar branch in the shaders, golden renders, and the `resources.md` description of the projection) remains open.

## Alternatives considered

- Keep the setting in the resource layer and inspect it from the renderer. This would couple rendering to resource parsing and bypass the material cache's value semantics.
- Encode triplanar projection in `UVTransform`. This conflates a boolean sampling mode with numeric UV parameters and cannot represent the mode unambiguously.
- Document the flag as drawn now. Rejected: the renderer ignores it, so a scene with `uv.triplanar: true` renders exactly as before, and saying otherwise hides the gap #3201 exists to close.

## Consequences

Scene materials preserve the authored triplanar choice, and the shader work in #3201 can read it from `Material` without touching the resource layer. Existing materials are unchanged because the flag defaults to false. `localMaterial` is resolved in `sceneformat`, which already merges `UV.Triplanar`; `scenemodel` converts every material file through `MaterialFromFile`, so the conversion test covers both the default and enabled cases.

## Verification

`go tool nsgo check`, `go tool nsgo test ./pkg/scenemodel/...`, `go run ./tools/changelog check`, and `bun run verify-notes` pass.
