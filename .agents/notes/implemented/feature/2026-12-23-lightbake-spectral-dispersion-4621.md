# Agent Note: Spectral dispersion in the camera path tracer

Status: implemented

## Problem

`RenderCamera` refracts every color by one `Material.IOR`, so prisms, gems and thick glass trace without color fringes or rainbow caustics (#4621).

## Decision

- **`Material.Dispersion` is a number, 20 / Abbe number**, the field and meaning #4088 adds to `scenemodel.Material`, and the index per wavelength is the Cauchy fit `KHR_materials_dispersion` defines. An IOR below 1 is refused with it, since the fit starts at air's.
- **A path keeps RGB until a dispersive material refracts it**, then draws one wavelength, takes its color, and bends by that wavelength's index in every dispersive material it meets later. The way out of a solid draws it before the Fresnel term, because the wavelength decides whether the reflection is total. Caustic photons do the same. Nothing is drawn elsewhere, so the random stream and bits of other materials stay as they were.
- **Colors come from the CIE 1931 color matching functions in linear sRGB, negative channels cut off and each channel scaled to add up to 1.** White therefore stays white exactly in expectation. Drawing a wavelength by the mean of its channels bounds its color to 3.
- **Reflection off the outside uses `IOR` for every wavelength.** Reflected and refracted shares then add up to what arrives whether or not a wavelength is drawn, direct light stays free of color noise, and `HardwareShading` keeps working, since it only shades reflection.
- **Straight `TransmissiveShadows` rays ignore dispersion.** They do not bend, so there is nothing to split.
- **The hooks in `scatter` and `traceCausticPhoton` are calls around or in place of existing ones.** Branches written inside those two functions made the arm64 compiler fuse other products, which moved the last bits of every `DirectOnly` and caustic render without dispersion.
- **Every other option works with it**: the GPU modes only trace rays for the same path code, and adaptive sampling, sample plans and random-walk subsurface need no change.

## Alternatives considered

- **Three indices, one per RGB channel**: less noise, but a prism shows three separate stripes instead of a spectrum.
- **Keep the negative channels**: exact chromaticity inside the gamut, but radiance and photon flux go negative, which the clamps and cutoffs of both would turn into a color cast.
- **Several wavelengths per path with MIS (hero wavelength)**: less color noise, but smooth glass sends each wavelength along a direction of its own, where the others have no density and the method falls back to one.

## Consequences

- `RenderCamera` reads `KHR_materials_dispersion` from `scenemodel.Material` via `partMaterial`, for transmissive parts only: nothing else refracts, and a non-zero value on an opaque material would send its bake off the RayQuery path for no visible change.
- Light through dispersive glass carries color noise that needs more samples or photons.
- The photon map stores RGB flux, so a caustic seen through dispersive glass combines two independent wavelengths, one from the light's side and one from the camera's.
- The indirect clamp applies per channel after the wavelength's color, so it cuts very bright light a little sooner on such paths.

## Verification

`dispersion_internal_test.go` covers the index against the Abbe number's definition, the spectrum against an independent fit of the color matching functions, a prism's caustic and the view through one against Snell's law, white furnaces, `DirectOnly`, shadow rays, the bits with dispersion off, worker counts, plan replay, the GPU modes and refusals. `TestPartMaterialDispersion` and `TestRenderCameraGLTFDispersion` cover the plumbing from `scenemodel.Material` and glTF.
