# Agent Note: main light and ambient in custom shaders

Status: implemented

## Problem

A custom WGSL material could ask for the finished PBR lighting but not for its inputs, so cel and other non-PBR shading had to receive the sun through its own uniforms and got no shadows (#5052).

## Decision

1. **The include exposes functions, not the light buffers**: `scene_has_main_light`, `scene_main_light_dir`, `scene_main_light_color`, `scene_main_light_visibility` and `scene_ambient`. The buffers' layout can change without breaking a game's shader.
2. **The main light is the key light of the built-in cel shading**, so a custom cel material and a built-in one agree on which light that is, render layer masks included.
3. **Without scene lighting there is no main light and the ambient is white**, so a shader that multiplies its base color by the ambient shows the plain color instead of black.

## Alternatives considered

- **Documenting the light buffers for direct use**: every later change to their layout would break games.
- **Passing the sun as material uniforms from Go**: what games had to do before; it carries no shadows and goes stale when the light moves.

## Consequences

- **Benefits**: a custom cel shader gets the scene's direction, color and shadows with no code in Go.
- **Costs**: only one directional light is exposed; point and spot lights are still reached through the PBR function only.
- **Verification**: `pkg/scenemodel/custom_scene_test.go` and `custom_scene_internal_test.go`.
