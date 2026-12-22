# Agent Note: Owen-scrambled Sobol sampling in RenderCamera

Status: implemented

## Problem

`RenderCamera` drew every number from an independent random stream per sample, so a pixel's samples clump and leave gaps and the error falls only as the inverse square root of the sample count. Cycles samples with Owen-scrambled Sobol points, which converge faster over the first bounces at the modest sample counts games and tools render with (#4628).

## Decision

- **Padded sets, not one long sequence** (`camera_sampler.go`): each decision at a path vertex (the pixel, the lens, an area light or sun disk, the emissive triangle, the BSDF lobe and direction) opens a set of up to three numbers. A set is its own copy of a three-dimensional Sobol sequence, Owen-scrambled and index-shuffled by a hash of the seed, pixel, vertex and set as in Burley 2020. There is no light-choice set because `directLight` samples every light, and none for Russian roulette because camera paths have none. Motion blur's time would be one more set at vertex 0.
- **A lobe or triangle choice takes the third dimension**, leaving the best spread pair to the point it is drawn with.
- **Every surface visited is a new vertex**, effect layers and subsurface exits included. A multiply blend scales what lies behind it by a sampled light estimate, so sharing numbers between the two would bias their product.
- **The stream fills in the rest**: vertices beyond 16, subsurface walks and microsurface walks, whose length varies, keep the original per-sample stream.
- **Sets replace stream outputs through an exclusive-or mask** queued in the random number generator. The stream advances the same either way, so the sampler cannot shift later numbers.
- **`texelRNG.float32` must stay branch-free and cheap enough to inline.** A branch or a call there changes which products the Go compiler fuses in its callers on arm64, and so the bits of default renders. Three 21-bit masks in one word fit the inlining budget; four 32-bit masks did not.
- **Independent stays the default**, so existing renders keep their bytes.
- **Every option combination is supported**: the GPU lanes run the same path code, sample indices are used in order so adaptive renders and sample plans take prefixes of the sequence, and the index shuffle keeps power-of-two prefixes stratified. Caustic photons belong to no pixel and keep their own stream.

## Alternatives considered

- **One high-dimensional Sobol sequence over the whole path**: stratifies across decisions too. Rejected because its higher dimension pairs are poorly spread at low sample counts, and paths of varying length would shift dimensions.
- **Blue-noise dithering across pixels, as newer Cycles does**: spreads the error over the screen rather than lowering it. Not part of this change; it would replace the hashed pixel key.
- **An interface or a second generator type**: needs no mask. Rejected because every sampling function shared with the bakes would change, and with it their compiled arithmetic.

## Consequences

- On a diffuse floor under an area light and an HDRI with a broad glow, the mean squared error is about ten times lower at 16 samples and eighteen times at 256. A small bright feature gains little until enough samples find it.
- The adaptive stopping rule assumes independent samples, so with Sobol it overestimates the error and stops later than it needs to.
- `camera_sampler_test.go` checks the points, the stratification of every power-of-two prefix, uniformity and independence of the sets, that each set has its own order of the points, the error at 16, 64 and 256 samples, agreement of the two samplers on every kind of path, adaptive prefixes, determinism and GPU parity.
