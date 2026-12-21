# Agent Note: Pure-Go BVH motion-capture loader for anim3d

Status: implemented

## Problem

`pkg/anim3d` could only construct skeletal rigs and animation clips from glTF 2.0 documents or hand-built Go structs. Open motion-capture libraries (CMU Mocap, Mixamo, Bandai Namco, SFU, Rokoko, OptiTrack) distribute animations in `.bvh` (Biovision Hierarchy), forcing authors to convert captures through Blender into glTF before `anim3d.Retarget` could drive glTF/VRM characters (#4303).

## Decision

- `pkg/anim3d/bvh.go` exposes `LoadBVH(r io.Reader) (*Rig, *Clip, error)`, `LoadBVHWithOptions`, `LoadBVHFS`, `LoadBVHFSWithOptions`, `BVHOptions{Scale, ClipName}`, and sentinel `ErrBVH`. Every parse, validation, and I/O failure returns a `*loaderr.Error` wrapping `ErrBVH` with 1-based line numbers (and file path on `LoadBVHFS*`).
- BVH skeletons map directly onto `anim3d.Rig` (via `NewRigFromBones`) rather than introducing a separate `Skeleton` type, so loaded captures feed directly into `Retarget`, `RetargetWithReport`, `ModifierStack`, `SpringBones`, `StateMachine`, `LayerStack`, and `Library`. `Rig.BoneNames()` returns joint names in index order for `GuessBoneMap`.
- `End Site` blocks are parsed and strictly validated (`{ OFFSET x y z }`) but omitted from `Rig` and `Clip.Tracks` so unnamed tip markers do not pollute joint counts or produce empty tracks. Joints with `CHANNELS 0` stay in `Rig` and in `Clip.rest` (preserving bone offsets during `Clip.Sample`) while being omitted from `Clip.Tracks`, matching `ClipFromGLTF`.
- Rotation channels compose in float64 in the exact intrinsic Euler order declared on `CHANNELS` (`q = q * q_axis(deg * pi / 180)`), then normalize to `math3d.Quat` with shortest-arc hemisphere continuity (`prev.Dot(q) < 0 => q = -q`) across consecutive keyframes. Position channels add to the joint's `OFFSET` (matching Three.js `BVHLoader` and standard BVH semantics), scaled by `BVHOptions.Scale` (default `1`).
- `Clip.Duration` is `(Frames - 1) * FrameTime` for `Frames >= 2` and `0` for `Frames <= 1`, matching `ClipFromGLTF` and preventing a flat trailing hold frame during playback or retargeting.
- Parser bounds (`maxBVHBytes = 64 MiB`, `maxBVHDepth = 128`, `maxBVHJoints = 4096`, `maxBVHFrames = 1_000_000`) and remaining-byte-bounded keyframe slice preallocation prevent stack exhaustion and allocation-bomb DoS from small adversarial files claiming huge `Frames` counts.
- `boneRoleAliases` in `pkg/anim3d/bonemap.go` gains trailing BVH naming aliases (`lowerback`/`abdomen`/`waist`, `upperback`/`thorax`/`torso`, `humerus`, `radius`, `wrist`, `femur`/`hip` for side-prefixed upper legs, `tibia`, `ankle`) after existing aliases, preserving all existing `GuessBoneMap` matches.

## Alternatives considered

- **Introduce a new `anim3d.Skeleton` type instead of returning `*Rig`**: a dedicated type could carry `End Site` tip offsets and original BVH channel metadata, but every existing consumer in `pkg/anim3d` (`Retarget`, `ModifierStack`, `SpringBones`) operates on `*Rig`. Introducing a parallel skeleton type would require adapters or duplicate APIs with no runtime benefit.
- **Include `End Site` entries as unnamed bones in `Rig`**: keeping `End Site` nodes would preserve leaf tip bone lengths for visual stick-figure rendering, but `anim3d.Retarget` aims only between mapped profile roles (`retarget.go`) and unnamed duplicate nodes would inflate `JointCount` and `Pose.Joints` for all skeletal consumers. If stick-figure tip visualization is ever needed, an opt-in `BVHOptions` flag can expose them without breaking the default joint layout.
- **Replace `OFFSET` with root position channels instead of adding `OFFSET + channelPos`**: some exporters (e.g. certain Poser exports) place non-zero `OFFSET` on `ROOT` while still writing absolute root coordinates in `Xposition`/`Yposition`/`Zposition`. Replacing `OFFSET` would break 6-channel non-root joints (collapsing them onto their parent when channel deltas are zero) and partial position channels, whereas `OFFSET + channelPos` matches Three.js `BVHLoader` and standard CMU/Mixamo BVH files (whose roots use `OFFSET 0 0 0` or rest-relative deltas).
- **Preallocate keyframe slices directly to `Frames`**: allocating `make([]QuatKeyframe, frames)` from the `Frames:` header avoids slice growth for valid files, but allows a 100-byte input declaring `Frames: 999999` to allocate tens of megabytes before hitting EOF, failing `fuzztest.CheckAlloc`. Bounding initial capacity by `remainingBytes / (2 * totalChannels)` preserves zero-reallocation parsing for real files while keeping memory strictly proportional to input size.

## Consequences

- **Benefits**: BVH mocap files load directly in pure Go with zero new dependencies and retarget end-to-end onto glTF humanoid rigs via `GuessBoneMap` and `Retarget`; all six Euler orders, arbitrary/partial channels, hemisphere continuity, and adversarial inputs are covered by unit tests and `FuzzLoadBVH`.
- **Costs and known limits**: `End Site` offsets are discarded after validation (revisit with a `BVHOptions` flag if a debug skeleton renderer needs tip segments). BVH files authored with non-zero `ROOT` `OFFSET` plus absolute (non-relative) root position channels will double-apply `ROOT` `OFFSET`; files with standard `OFFSET 0 0 0` or rest-relative channels work directly. Multi-actor files with duplicate joint names across roots rely on `Rig`'s first-name-wins lookup in `BoneIndex`, while `Clip` tracks address every joint unambiguously by index.

## Verification

- `pkg/anim3d/bvh_test.go`: `TestLoadBVHEulerOrdersAndExactTransforms` (all 6 Euler orders verified against float64 `R_a * R_b * R_c` matrix multiplication), `TestLoadBVHPlaybackAndHemisphereContinuity` (>360° sweep via `StateMachine`), `TestLoadBVHSyntaxFeaturesAndOptions` (BOM, CRLF, comments, spaced names, inline braces, multi-root, 0-channel joint, `Scale`), `TestLoadBVHZeroAndSingleFrame`, `TestLoadBVHFS`, `TestLoadBVHRetargetToHumanoidGLTF` (cm-scaled BVH retargeted onto a 1.25x A-pose glTF `NewRig` skeleton), `TestGuessBoneMapBVHAliases`, `TestLoadBVHMalformedInputs` (40+ error cases), and `FuzzLoadBVH` (with `fuzztest.CheckAlloc`).
- Verified with `gofmt`, `go tool nsgo check ./pkg/anim3d/...`, `go tool nsgo test ./pkg/anim3d/... -- -race`, `GOOS=js GOARCH=wasm go build ./pkg/anim3d/...`, `staticcheck`, `gameschema -check`, `changelog check`, `internal/repocheck`, and the agent note verification scripts.
