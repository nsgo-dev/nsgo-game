# Agent Note: Carry triplanar material settings into scene rendering

Status: implemented

## Problem

Material files already expose `uv.triplanar`, but scene-model material conversion discarded the setting, so scenes built through `scenemodel` could not request triplanar texture projection.

## Decision

Add a `Triplanar` flag to `scenemodel.Material` and copy `resource.Material.UV.Triplanar` during `MaterialFromFile`. The renderer receives the flag with the rest of the per-material state, while UV scale and offset continue to be handled independently.

## Alternatives considered

- Keep the setting in the resource layer and inspect it from the renderer. This would couple rendering to resource parsing and bypass the material cache's value semantics.
- Encode triplanar projection in `UVTransform`. This conflates a boolean sampling mode with numeric UV parameters and cannot represent the mode unambiguously.

## Consequences

Scene materials preserve the authored triplanar choice across loading and sharing. Existing materials remain unchanged because the flag defaults to false; the conversion test now covers both the default and enabled cases.

## Verification

`go tool nsgo check`, `go tool nsgo test`, and `bun run verify-notes` pass.
