# Agent Note: Ray visibility, holdouts and shadow catchers in RenderCamera

Status: implemented

## Problem

Every drawable took part in every ray of `RenderCamera` (#4624). A bounce card had to stay out of frame, an object could not leave a mirror, and a render could not be composited over a photograph. `castShadow` worked only on fur.

## Decision

Scene format 4 gains `rayVisibility`, `holdout` and `shadowCatcher` on objects and overrides. `scenemodel.RayFlags` carries them on every record that draws, and `pkg/render3d/lightbake/visibility.go` applies them. `rayTracer.vis` is nil when no object sets a flag, and the tracer then runs the code it ran before.

- **Ray kinds** are those of the per-type bounce limits (`scatterKind`), plus camera and shadow. Passing through alpha or a blended effect surface keeps the kind, as in Cycles. A kind for participating media waits for #4611; each kind is an optional field, so it can be added without a new version.
- **`castShadow`** maps onto the mask: `off` hides a drawable from shadow rays and `only` from all others. Fur keeps its own flags.
- **Emitters stay unbiased**: light sampling and BSDF sampling estimate one integral, so both must agree on what they see. The target is an emitter that the lobe's kind of ray sees, unoccluded for shadow rays. `seenEmitters` gathers those along a sampled ray, including emitters that cast no shadow and that a nearest-hit query would miss, and `seenLobes` scales light sampling by the share of the sampling density of the lobes that see the emitter. The price is that an object hidden from glossy rays alone still darkens a lamp behind it in a mirror.
- **`DirectOnly`** tests its environment sample against what the sampled kind of ray sees, as a path that goes on would.
- **Alpha** exists only with a holdout or a catcher. The sky then is transparent too, since an image with a hole is made to be composited. Color is premultiplied, which `image.RGBA` expects.
- **Shadow catcher**: the first hit is shaded twice with copies of one random stream, in the whole scene and in a copy of the BVH where only catchers block or reflect light and every emitter still shines, less what its own object hides of it (`ownBody`), or a closed double-sided lamp would darken the whole ground. Unshadowed samples therefore cancel exactly, and the pixel's alpha is one minus the ratio of the two sums. The catcher's own emission is left out, because it would dilute the shadow.
- **GPU**: the tree has no room for masks, so rays of a kind some triangle is hidden from run on the host; other rays, shadow rays and batched lighting stay on the GPU. A catcher is lit on the host both times, or half-precision shading would show as a faint shadow.
- **Adaptive sampling** also tracks coverage and the two sums of a catcher, whose color is always black. Sample plans replay unchanged.
- **Caustics**: photons see what shadow rays see. They pass through a receiver without a shadow, so they leave a deposit on it on the way.

## Alternatives considered

- **Testing masks inside `BVH.intersect` and in the shader**: one traversal for all, but it touches the hot loop, the GPU triangle layout and the bits of default renders.
- **Letting glossy rays decide which lamps a mirror shows**: no dark silhouette, but light sampling would need a shadow ray per lobe, and `shadow` would no longer say what blocks a lamp's light.
- **Averaging the ratio per sample**: a ratio of noisy samples is biased; the ratio of the pixel sums converges.
- **An option for a transparent sky**: one more setting for a choice the flags already imply.

## Consequences

- **Benefits**: hidden bounce cards, objects removed from reflections, and renders ready for compositing, from the scene file.
- **Costs**: `castShadow` `off` and `only` now change renders of scenes that set them. A catcher pixel costs about two paths. Light the other objects add to a catcher is dropped. Labels, sprites and other blended surfaces cannot catch shadows and are not drawn when asked to.
- **Testing**: `visibility_test.go` and `visibility_scene_test.go` cover the bounce card, the mirror, a catcher's alpha against two ordinary renders, holdouts beside an unchanged image, light sampling against BSDF sampling for hidden emitters, an object hidden from every ray against its absence, explicit defaults, `Workers`, adaptive sampling, plan replay and the GPU.
