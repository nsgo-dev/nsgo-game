# Agent Note: Physical depth of field with fStop and focusObject

Status: implemented

## Problem

A scene camera's `dof` was only a practical ramp: blur grew linearly over `focusRange` around `focusDistance` up to `maxBlur` output pixels. Blender and other DCC cameras describe depth of field as an f-stop and a focus distance or focus object, so a shot authored that way could not be reproduced: the same f/2.8 needed a different `maxBlur` per resolution and focal length, and a camera tracking a moving subject had to keyframe `focusDistance` by hand (#4042).

## Decision

`DOFDoc` gains `fStop` and `focusObject`. `fStop` excludes `focusRange` and `maxBlur` and is refused on orthographic cameras; `focusObject` excludes `focusDistance` and must name an object of the scene, and `Resolve` prefixes it when the camera comes from an instanced scene.

`render3d.DepthOfFieldConfig` gains `LensBlur`, the thin-lens blur radius of a subject at infinity as a fraction of the frame height. When it is positive, `fs_dof_coc` computes the normalized CoC as `(d - focus) / d` and the bokeh radius at CoC 1 is `LensBlur * height`, so the radius in pixels is `LensBlur * |d - focus| / d` of the height, capped at `LensBlur` in front of the focus nearer than half the focus distance. The cap keeps the 18-tap gather's spread bounded where the physical radius grows without limit near the camera, and putting it at `LensBlur` maps the background onto the whole CoC range the gather's two rings are tuned for: a cap of twice `LensBlur` left the background below CoC 0.5, so its outer ring never fired and a surface up to about 1.7 times the focus distance rendered sharp. `lightbake`'s sampled aperture is calibrated so a subject at infinity blurs by the same radius, which its ray geometry already follows as `1/d`.

`scenemodel.Camera.DepthOfField` computes `LensBlur = f / (4 N (s - f) tan(fovY/2))` with `f` in millimetres (`focalLength`, or the focal length of a 24 mm tall frame for an `fov` camera), `N` the f-number and `s` the focus distance in millimetres taking scene units as metres. `Build` resolves `focusObject` to `Camera.FocusNode`, and each call reads its depth along the view direction, clamped to the near plane, so a timeline that poses the subject keeps it in focus. `NewImageRenderer` decides whether to set up the depth-of-field path (Depth32Float, no MSAA) from the authored `maxBlur` or `fStop` rather than the build pose, because an `fStop` camera whose `focusObject` starts inside the focal length has no depth of field for that pose only. Without the new fields the config, the uniforms and the shader result are unchanged.

## Alternatives considered

- **Map fStop onto focusRange and maxBlur**: a linear ramp cannot follow the `1/d` thin-lens curve; it either overblurs near the focus or underblurs the background, and `maxBlur` in pixels still needed the output height, which `DepthOfField(cam, pixelScale)` does not receive.
- **Pass the output height to `DepthOfField`**: breaks every caller's signature, including Kiln's; a fraction of the frame height lets the post stack and `lightbake` apply their own target height, which already includes supersampling.
- **Leave maxBlur as the cap in lens mode**: the cap would again need pixels and couple two models the issue says replace each other.

## Consequences

- **Benefits**: Blender-style f-stop shots render at any resolution and focal length, and a tracked subject stays sharp without keyframed focus.
- **Costs**: a thin-lens foreground closer than half the focus distance is capped at the background's blur; the editor's dof controls still edit only the practical fields.
- **Testing**: `TestRenderImageFStopBlurScalesWithApertureAndResolution` requires the blur spread to double for f/1 against f/2 and for 128x72 against 64x36; `TestRenderImageFStopMatchesEquivalentPracticalBlur` renders a background at twice the focus distance (CoC 0.5) and requires it to match the practical ramp with the same radius; `TestRenderSceneCameraFocusObjectKeepsMovingObjectSharp` moves a card across frames and holds its blur under a sixth of a fixed-focus render at f/0.5; `TestRenderSceneCameraFocusObjectStartingInsideFocalLength` renders a later frame after a pose without depth of field; `TestLensBlurCalibratesThinLens` checks `lightbake`'s aperture; `camera_dof_test.go` covers parsing, exclusions, unknown objects and instanced prefixes. Existing depth-of-field tests and goldens hold the practical path byte for byte.
