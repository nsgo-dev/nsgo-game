### Added

- `pkg/cutscene`, `pkg/anim3d`: `ik` tracks accept a `limits` list of hinge (`axis`, `min`, `max`) and swing cone (`max`) rotation limits enforced by constrained CCD refinement through the shared `anim3d.ClampJointLimit` (#3260).
