# Agent Note: Configurable physical sky atmosphere

Status: implemented

## Problem

`render3d.PhysicalSkyHDRCubemap` fixed every atmosphere quantity as a package constant (see [Physical sky bake at build time](2026-12-05-physical-sky-bake-3228.md)): a 6360 km planet, a 60 km atmosphere, an observer 1 m up, Earth's Rayleigh and Mie coefficients and scale heights, and Mie g = 0.76. A flight or space game could not show the sky darkening and the horizon dipping as the camera climbs, another planet's atmosphere could not be drawn, and haze could not be tuned. Tools such as Kiln's planet generator had nowhere in the scene format to put a planet's atmosphere (#4123).

## Decision

`PhysicalSky.Atmosphere` is a `*PhysicalSkyAtmosphere` whose nil value means `EarthAtmosphere()`: `PlanetRadius`, `AtmosphereHeight`, `ObserverAltitude`, `RayleighScattering` (RGB), `RayleighScaleHeight`, `MieScattering`, `MieScaleHeight`, `MieG` and `OzoneAbsorption` (RGB), all `float64` in meters and per meter. A scene's `kind: physical` sky carries the same fields in an `atmosphere` block of optional `float32` pointers; `scenemodel` starts from `EarthAtmosphere()` and replaces only the fields the scene sets. `sceneformat` refuses the block on other sky kinds and reports the failing field's path for non-positive lengths, negative or non-finite coefficients and `mieG` outside (-1, 1).

The integral is the same single-scattering model, generalized:

- View rays start where they enter the atmosphere, so an observer above `AtmosphereHeight` sees black space above the lit limb of the atmosphere, and rays that miss the atmosphere carry the unattenuated sun disk.
- View samples crowd where the segment's air is densest. They stay spaced by the square of their index from the segment's start, except on a segment that ends more than the thinner scale height below its start, such as a ray from orbit or a high altitude that ends on the ground, whose samples crowd at the far end instead. With start-crowded samples, a straight-down ray from 100 km on Earth undercounted the Mie optical depth about 3.5 times and the Mie in-scatter about 3 times; the 1 m Earth observer's ground rays drop at most 1 m and keep the old spacing.
- The horizon dips by `acos(R / (R + altitude))`. Once the dip exceeds 1 mrad, the sky-view table gets 64 extra rows between the planet's horizon and the horizontal, spaced by the square of their index from the horizon up, where the grazing rays make the limb glow. Below 1 mrad, as for any observer within about 3 m of an Earth-sized planet, the band is narrower than a texel of a 2048-pixel face and keeps being drawn as the horizontal row.
- Ozone is a tent layer peaking at 5/12 of `AtmosphereHeight` and reaching zero a quarter of it above and below (25 km and 15 km on Earth), adding absorption only to the transmittance. `EarthAtmosphere()` leaves it at zero, because the baked sky had none.
- The ground's sky light stays pi times one zenith radiance, now integrated from 1 m above the ground below the observer (half the atmosphere height if that is lower) instead of from the observer, so it is still the sky above the ground when the observer is in orbit. It is cut off at ground points whose sun is more than `acos(R / (R + H))` below their horizon, where the whole atmosphere above them is in the planet's shadow; without the cut, the night side of a planet seen from a day-side orbit glowed with the day side's sky light.
- Mie extinction stays `MieScattering / 0.9`.

## Byte-identical Earth default

A nil atmosphere and `EarthAtmosphere()` must bake the same bytes as the constants did, so scenes, goldens and lightmap hashes do not move. Each generalization is chosen to reduce to the old arithmetic exactly at the default: segments start at `max(near, 0)`, which is 0 inside the atmosphere; the eye point for the ground's sky light is the old observer; `21e-6 / 0.9` at run time rounds to the same double as the old constant expression; the ozone term is added only when ozone is non-zero; the band rows exist only above the 1 mrad dip; and the sky-light cut lies beyond the sun elevation at which the default zenith is already exactly zero. The expression shapes are kept so the compiler's fused multiply-adds on arm64 fall where they did. Before and after hashes of 46 bakes (suns from 60 degrees up to 30 degrees down, tilted and yawed rotations, faces up to 512) matched on both amd64 and arm64.

The scene format does not refuse an `observerAltitude` above `atmosphereHeight`, although #4123 proposed that validation: the issue's own acceptance scene (a 50 km observer over a 20 km atmosphere) and its request to draw the limb against space need it.

## Alternatives considered

- Value fields on `PhysicalSky` whose zero means Earth, as #4123's proposal listed them. It reads as the flattest API. Rejected because zero is a meaningful value for `MieG` (isotropic haze), `MieScattering` (no haze) and the ozone coefficients, so a zero default would make those unreachable.
- Parametrize the whole upper table from the planet's horizon at `-dip` to the zenith, as Hillaire's sky-view table does. It resolves the limb with one table. Rejected because it moves every default texel, which breaks the byte-identical acceptance; the extra band rows get the same resolution only where the horizon actually dips.
- A per-ground-point table of sky light by local sun angle. It would light the ground across the terminator smoothly. Rejected for now because it changes the default ground texels and adds a second table; the shadow cut fixes the visible night-side glow at no cost.

## Consequences

- Scenes and callers can draw high-altitude, orbital and alien skies, and haze can be tuned, with no change to existing physical skies.
- Seen from high up, the ground's sky light is the zenith above the point below the observer everywhere on the planet's lit side, so the ground's brightness changes in one step at the shadow cut instead of fading through twilight.
- A dipping horizon costs one more table of 4,096 integrals; above the atmosphere, the upper table's integrals return at once.
- The lightmap hash includes the atmosphere block only when it is present, so the hashes of existing scenes stay the same.
- Tests: `pkg/render3d/physical_sky_internal_test.go` checks the table against a generalized 512 by 128 sample reference integral for Earth, a 20 km observer with ozone, a thin red Mars-like atmosphere, an observer above the atmosphere and Earth from a 100 km orbit, clear and hazy, including rays that end on the ground, and checks the night-side sky-light cut; `physical_sky_test.go` checks that `EarthAtmosphere()` equals nil, holds a texel golden for the #4123 planet (a 1000 km planet, 20 km atmosphere, observer at 50 km: black zenith, a horizon 17.8 degrees down, a lit limb) and invalid atmospheres; `pkg/sceneformat` tests cover decoding, lossless round-trips, clones, field-path validation, merging and the lightmap hash; `pkg/scenemodel/physical_sky_test.go` builds the #4123 scene.
