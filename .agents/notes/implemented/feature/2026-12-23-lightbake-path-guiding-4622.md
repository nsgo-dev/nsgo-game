# Agent Note: Path guiding in RenderCamera

Status: implemented

## Problem

`RenderCamera` found light only by BSDF and light sampling (#4622). A room lit through a door gap stayed noisy at any practical sample count, because few of its bounces happen to go through the gap.

## Decision

`CameraRenderOptions.PathGuiding` learns the incoming light in an SD-tree (Müller et al. 2017) and draws part of the bounces from it. `pkg/render3d/lightbake/guiding.go` holds the feature, and `cameraRadiance` calls it through a few hooks that a nil guide skips.

- **Training is separate from the image**: passes of doubling length run first and are discarded, so adaptive sampling, sample plans, passes and alpha see independent samples drawn from one frozen distribution, and the mean needs no weighting between passes.
- **Same mean by construction**: the direction comes from a one-sample mixture of guide and lobes. The mixture density divides the throughput and enters the light-sampling weights on both sides. The lobes always keep a share, so a wrong guide costs noise, not correctness.
- **Lobe of a guided direction**: it is drawn in proportion to the density with which each lobe would have produced the direction. Bounce limits, ray visibility, caustic toggles and passes then keep their unguided expectation. Clamps do not: they cut single contributions, whose size depends on the density. The glossy filter reads the lobes' density, not the mixture's, for the same reason.
- **Dim paths**: a favored direction leaves a small throughput however much light it brings, so the cutoff for dim paths reads the throughput the lobes alone would have left. Read as it is, it ended the paths toward small bright spots and darkened the image.
- **Each region decides how far to follow the guide**: training estimates the variance for several fractions of `Probability` from records traced before the region learned them, and the region keeps the best, possibly none. A fixed probability made scenes with few training paths noisier than no guiding.
- **Few records are the normal case**: a room behind a gap gives a region only a handful of bright records. Quadrants are therefore divided only with enough effectively bright records, weights are drawn toward the average of their node, and records are kept across passes instead of discarded as in the paper.
- **Determinism**: tracing reads a frozen field. Each tile stores its records, and every worker adds up some regions in tile order, so sums do not depend on `Workers`. Training samples have random streams of their own.
- **What is guided**: diffuse, sheen, wrapped subsurface and glossy lobes from a GGX alpha of 0.25. Sharp lobes and refraction are not, nor the exit of a random walk, which lies elsewhere than the vertex that was looked up.
- **Other options**: with `Hardware` or `GPUDevice` the training runs on the CPU and the image's rays on the GPU, in every shading mode, since directions and light weights are computed on the host. Shadow catchers are lit twice with the same random numbers and stay unguided. Hair traced as fibers scatters unguided too, and paths go on being guided at the surfaces they reach after it. `DirectOnly` is an error, because it traces nothing to learn from.

## Alternatives considered

- **Mixtures of von Mises-Fisher lobes, as in Open PGL**: they handle parallax better but need an iterative fit per region, and the quadtree reaches the goal with less code.
- **Weighting directions by root mean square light (Rath et al. 2020)**: it was noisier in the door gap scene at every sample count tried, since second moments need more records.
- **Adding training samples to the image**: it saves some time, but the passes differ in noise, and adaptive sampling and sample plans would have to count samples of two kinds.
- **Atomic sums in fixed point**: they are independent of order as well, but need a scale that fits every scene's radiance.

## Consequences

- **Benefits**: lower noise at equal time where light arrives through a small part of the directions, once training has traced enough paths. In the test's door gap room, averaged over six seeds, variance times processor time fell 2.1 times at 64x48 with 256 image and 64 training samples per pixel, and 2.4 times with four times as many.
- **Costs**: training adds a quarter of the samples by default, and guided bounces evaluate two densities. An open, directly lit scene took 1.3 times the processor time with the defaults. Small, short renders gain little: 1.07 times in the same room at 24x18.
- **Testing**: `guiding_test.go` compares error and mean against an unguided reference, means over scenes for each feature and lobe, light weights while the guide learns, workers, passes, plan replay, clamps, validation and the GPU. Tests of correctness set the unexported `always`, so that regions follow the guide even where it does not pay.
