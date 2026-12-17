# Agent Note: Mask-shaped fluid3d sources and replace-mode emission

Status: implemented

## Problem

`pkg/fluid3d` sources were spheres or boxes that added density at `Rate` per second, so a source shaped like a mesh needed the caller to write into the grids between steps, and a plume's strength depended on the step size. Kiln's `kiln smokesim` did both by hand to get Blender-style flow objects (#4036). The original solver design is in [smoke and fire domains](2026-12-06-smoke-fire-domains.md).

## Decision

`SourceMask` takes `Source.Mask`, one weight per cell in the domain's cell order, and ignores `DomainToSource`; voxelising a mesh or plane stays with the caller, who knows the mesh format and resolution trade-offs. Weights clamp to `[0, 1]` with NaN as 0, and a mask of the wrong length disables the source, matching how `injectSources` already skips invalid sources instead of failing a step.

`Source.Mode` selects `EmitAdd` (the zero value, the previous behavior) or `EmitReplace`. Replace raises a cell's density to `Density * weight` and temperature to `Temperature * weight` and never lowers a higher value, which is Blender's absolute-density flow: overlapping sources and smoke drifting back into the emitter keep the stronger value. Replace applies once at injection, so buoyancy and projection see the emitter, and again after scalar advection and decay, because those would otherwise lower the cells by a step-size-dependent amount before the caller reads them; the second pass only raises density and temperature and runs only when a replace source is present. Velocity injection is the same in both modes. Replace uses a new `Density` field rather than reusing `Rate`, because a rate (per second) and a level are different units.

Existing sources take the unchanged code path, so the committed 48-step golden hash still holds.

## Alternatives considered

- **A signed distance field per cell instead of weights**: it would let the solver compute partial coverage itself, but it needs the cell size convention fixed in the API; a weight is the narrower contract, and the field's doc gives the one-line conversion (`0.5 - d/cellSize`).
- **Replace only at injection**: simpler, but in any domain with decay or flow the values read after `Step` are `Density/(1+Dissipation*dt)` less whatever advection carries out, so the strength would still depend on the step size.
- **Replace that overwrites even higher values**: simpler, but two overlapping sources would then depend on their order in the slice, and a hot plume re-entering a cooler emitter would be cut down.
- **Rejecting invalid masks with an error**: `Step` has no error return and adding one would break every caller; skipping matches the existing guards for non-finite matrices and rates.

## Consequences

- **Benefits**: any mesh or plane can emit through the public API, and replace-mode emitters hold a steady strength at any `StepRate` or `Substeps`.
- **Costs**: `Source` now holds a slice, so it is no longer comparable with `==`; a mask source scans every cell each substep instead of a bounding box.
- **Testing**: `pkg/fluid3d/source_test.go` checks that a mask source changes exactly its weighted cells (including clamping, NaN and a wrong-length mask), that a replace source holds density and temperature exactly at step rates 12, 24 and 120 while add mode does not, and still does at step rates 12 and 120 with dissipation, cooling, buoyancy, vorticity and source velocity, that replace never lowers a higher cell, and that an unknown mode emits nothing; `TestDomainDeterminism48Steps` holds existing configs bit-identical.
