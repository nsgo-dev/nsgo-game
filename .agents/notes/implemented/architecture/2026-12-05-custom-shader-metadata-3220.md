# Agent Note: Keep custom shader material metadata on scenemodel.Material

Status: implemented

## Problem

A material file can name a custom `.wgsl` or `.kage` shader in `shader` and give it typed uniform values in `params` (`resource.Material.Shader` and `resource.Material.Params`). `scenemodel.MaterialFromFile` dropped both, so a built part carried no trace of its shader and neither `Renderer` nor a game's own renderer could draw it through `render3d.CustomMaterial` (#3220).

## Decision

`scenemodel.Material` gains `Shader string` and `ShaderParams *resource.ShaderParams`. `MaterialFromFile` sets both only when the material file sets `shader`, with `ShaderParams` pointing at a copy of the file's `Params` struct; a material without a shader leaves both zero, so every existing material is unchanged.

`Renderer` does not draw shader materials yet. Binding them to `render3d.CustomMaterial`, compiling the shader and uploading the uniforms and textures is the rest of #3220, and it builds on these two fields.

## Alternatives considered

### Store ShaderParams by value

`resource.ShaderParams` holds maps, so a value field would make `scenemodel.Material` incomparable. Tests and callers compare materials with `==`, and that would stop compiling. A pointer keeps the struct comparable; two materials built from separate loads of the same file then compare unequal, which is acceptable because material sharing uses `MaterialID`, not `==`.

### Deep-copy the parameter maps

The maps are shared with the loaded `resource.Material`, as the texture paths and colors already are. Nothing in `scenemodel` mutates them, so copying them on every build would cost allocations without protecting any reader; a renderer that needs to change uniform values at run time keeps its own copy.

### Bind to render3d.CustomMaterial in the same change

That needs shader compilation, a uniform layout derived from the params and texture loading in `Renderer`, which is a larger change across the renderer. Carrying the metadata first lets that work land separately and lets a game's own renderer use the fields now.

## Consequences

A part's `Material` now says when its surface comes from a custom shader. Until `Renderer` binds it, such a part draws with the built-in surface fields, which a shader material leaves at their defaults. `docs/en/resources.md` and `docs/zh/resources.md` still say that `scenemodel` does not bind shader materials to `render3d.CustomMaterial`, which remains true.
