# Agent Note: Pixel reconstruction filters in RenderCamera

Status: implemented

## Problem

`RenderCamera` averages primary rays jittered uniformly inside their own pixel, a one-pixel box filter (see [lightbake-camera-path-trace](2026-12-05-lightbake-camera-path-trace-3244.md)). A box aliases thin geometry and high-contrast edges, most visibly in small sprite and icon renders, and it makes comparisons with Cycles, whose default is a 1.5-pixel Blackman-Harris filter, differ by the filter alone (#4627).

## Decision

- **The filter is sampled, not splatted** (`camera_filter.go`): `CameraRenderOptions.Filter` and `FilterWidth` offset each primary ray from its pixel center with a density proportional to the separable filter. Every sample keeps unit weight and belongs to one pixel, so the adaptive variance estimate, sample plans, tiles and `Workers` independence need no change.
- **Widths mean what they mean in Cycles**: the support is one width for the box, three for the Gaussian (standard deviation a quarter of the width) and two for Blackman-Harris. Zero selects 1 for the box and 1.5 for the others.
- **The CDF is tabulated and inverted by search**: 512 cells over half the support, mirrored. Each cell carries its exact share of the filter.
- **The default takes the original path**: a one-pixel box has no sampler, and `renderPixel` keeps its original `x + u` arithmetic. The other filters consume the same two random numbers, so lens and path sampling draw the same stream whichever filter is chosen.
- **Every option combination is supported**: the filter only moves the primary ray, in `renderPixel`, which the CPU tiles and the GPU lanes share. Caustic photons do not depend on the camera ray. A sample plan does not record its filter, so its documentation asks the caller to keep it.

## Alternatives considered

- **Splat every sample into all pixels under the filter**: reuses samples between pixels and lowers noise. Rejected because pixels stop being independent: the per-pixel stopping rule loses its variance estimate, and parallel tiles need an ordered merge to stay deterministic.
- **Jitter uniformly over the support and weight by the filter**: needs no table. Rejected because unequal weights raise the variance and change the estimator the adaptive rule and sample plans assume.
- **Tabulate the inverse CDF at even quantiles, as Cycles does**: a lookup without a search. Rejected because the last entry spreads its probability evenly over the filter's whole tail, which adds about 1% to the variance of the Gaussian; the search costs nothing next to a traced path.

## Consequences

- Thin lines and edges alias less with the wider filters, at the cost of slightly softer images; callers opt in, and `game render` and the editor keep the box.
- `camera_filter_test.go` checks edges against the convolution of a step with each filter, compares aliasing of a sub-pixel line at equal samples, pins the default jitter to the seed's first two draws, and covers explicit defaults, determinism with every CPU option, validation and GPU parity.
