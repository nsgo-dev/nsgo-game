# Agent Note: Denoiser Guides from the Camera Path Tracer

Status: implemented

## Problem

A denoiser that divides a picture by its surfaces' colors needs those colors with the picture's own antialiasing, lens blur and motion blur, and needs to know how noisy each pixel is. headless-kiln rasterized its guides with one sample at the pixel's center, so its denoiser put the staircase of every textured edge into the result: in a furnished room with a patterned carpet and wallpaper the denoised picture was further from the converged one than the noisy one was (21.8 % against 17.5 % of the mean, nsgo-dev/headless-kiln#3598). The light and data passes hold part of this, but any of them sends the render to the CPU, and they describe the mirror rather than what it shows.

## Decision

- **One pass, `PassDenoise`**, filled by the CPU tracer (`denoise_guides.go`, reported to by `passPixel`) and by the whole-path camera shader (`CAM_GUIDES`), which keeps four more vectors per pixel in its film.
- **The guide surface** is the first one of a path that is not smooth (GGX alpha up to 0.05 with under 5 % of diffuse light) or the last one the path may reach. The tint of the smooth ones before it multiplies its colors.
- **Light is split there** into what the diffuse, sheen and subsurface lobes scatter and all the rest. Two parts are enough to keep highlights from being filtered as textures are, and cost one accumulator.
- **Variance is of the pixel's mean** and comes from the sum of squared luminances, so it needs no second buffer and works with adaptive sampling.

## Alternatives considered

- **Let the device record the existing passes**: the lobe passes need the first surface's split for every lobe, direct and indirect, and eight more vectors per pixel; a denoiser wants fewer and different ones.
- **Two half buffers instead of the squared sum**: they double the picture's memory and estimate the variance of the mean from one difference.

## Consequences

- `Pix` does not change with the pass, on either device; the tests hold that for every path the tracer knows, and hold the device's guides to the CPU's.
- The pass costs the device about 13 % of the render: 2.2 s on top of 17.4 s for 640 samples per pixel of a studio scene at 960x540.
