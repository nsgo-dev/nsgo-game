### Added

- `anim3d`, `resource`: anim graph transitions take an `exitTime` (`Transition.ExitTime`) that leaves a state once it has played that fraction of its clip or blend cycle, combined with `when` for combo windows, and `StateMachine.NormalizedTime` reports the value it is compared with (#4167).
