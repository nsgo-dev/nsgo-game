# Agent Note: Authored swing plane axis for `swingTwist` joints

Status: implemented

## Problem

A `joint3d` with `kind: swingTwist` authored only the twist axis, and `NewSwingTwistJoint` derived `PlaneAxisA` from it with `orthonormalBasis`, so the helper, not the author, decided which direction `swingMin1`/`swingMax1` and `swingMin2`/`swingMax2` limit (#4089). A ragdoll exporter that fits a large forward and a small sideways range per bone had to give each range to whichever derived axis lay closest, which could be tens of degrees off and moved when the twist axis changed slightly.

## Decision

- **Fields**: `planeX`/`planeY`/`planeZ` are optional `FieldFloat` entries of `joint3d`, inside schema version 1, because omitting them keeps every existing scene's meaning. A non-zero vector selects the authored plane axis; omitted components read as 0, and all three at 0 (omitted or written) keep the derived axis.
- **Space**: the plane axis is in the joint object's local space, the same space as `axisX/Y/Z`, not body A's: both go through the joint object's world rotation and then into body A's local space, so rotating the joint object rotates the whole swing frame and the two axes can never disagree about their frame. When `bodyA` is empty the joint object is body A and the two spaces coincide.
- **Orthogonalisation**: `swingPlaneAxis` removes the twist component in float64 before the transform. `resolveJoint3DComponent` rejects a non-zero plane axis whose length is at most 1e-6 or whose perpendicular part is under `minSwingPlaneSin` (1e-3) of its length, as a `*ComponentError` on `planeX`, rather than letting `SwingTwistJoint.initReference` fall back to the derived axis silently.
- **Construction**: with a plane axis, `buildJoint3DFromBodies` builds the `SwingTwistJoint` literal with `TwistAxisA` and `PlaneAxisA` set and calls `TwistAngle` once, which runs `initReference` and aligns `TwistAxisB`/`PlaneAxisB` to the poses at build time exactly as `NewSwingTwistJoint` does. Without one it still calls `NewSwingTwistJoint`, so those scenes build the same joint as before.
- **Other kinds**: a non-zero plane axis is refused on every kind but `swingTwist`. A `sixDof` joint's angular frame is already the joint object's rotation (`LocalFrameA = rotA⁻¹ · jointRot`), so a plane axis there would be a second way to say the same thing.

## Alternatives considered

- **Plane axis in body A's local space, as the issue sketched**: matches `SwingTwistJoint.PlaneAxisA` with no transform, but `axisX/Y/Z` is in the joint object's space, so a joint object placed on a third object would need its twist and plane axes written in two different frames.
- **Presence selects the plane axis, as `axisX/Y/Z` does**: an explicit zero vector would be an error, but `Editor.AddComponent` writes every registered field at its default, so every joint3d added in the editor would carry `planeX/Y/Z: 0` and fail to build, on a `hinge` with no inspector way to delete the keys.
- **Set `PlaneAxisA` after `NewSwingTwistJoint`**: one line, but the constructor already aligned `PlaneAxisB` to the derived axis, so the joint would start with a non-zero swing.
- **A new `physics3d` constructor taking the plane axis**: a cleaner call, but a new exported API for one caller when the struct literal plus the documented lazy reference setup already expresses it.
- **Ignore the fields on other kinds, as other kind-specific fields are**: consistent with `swingMin1` on a hinge, but an author reaching for a `sixDof` plane axis would see no effect and no reason.

## Consequences

- **Benefits**: an exporter can put each swing range on the anatomical axis it was fitted for, and it stays there when the twist axis moves slightly.
- **Costs**: `joint3d` has three more fields in the schema and inspector; a plane axis within about 0.06 degrees of the twist axis is an error instead of a derived fallback.

## Verification

- `go tool nsgo test ./pkg/sceneformat -- -run 'Joint3D'`: an authored plane axis (1, 0.5, 1) becomes (1, 0, 1)/sqrt2 and rotating body B around it moves only `swing1`, around twist x plane only `swing2`; after 120 steps a 0.6 rad rotation around the plane axis is pulled back to the ±0.2 `swing1` limit, around twist x plane stays at 0.6 inside ±1, and without the fields the same rotation stays as derived `swing2`; a rotated joint object and body A carry the plane axis into body A's space; too-short, twist-parallel and `sixDof` plane axes are refused; `planeX/Y/Z: 0` on `swingTwist` and `hinge` builds as if omitted; a scene without the fields builds the frame `NewSwingTwistJoint` builds.

See [scene-physics-joint3d](2026-12-06-scene-physics-joint3d.md) for the component's overall field contract.
