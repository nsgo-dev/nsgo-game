### Added

- `animclip`: runtime `StateMachine` and `SimulateStateMachine` playback for `blend1d` and `blend2d` (`discrete` with hysteresis/phase sync and `blend` with linear/barycentric numeric and color blending), `nested` sub-machines with `StatesResolver` cycle detection and exit propagation (`NewStateMachineWithOptions`), transition `priority`, `switch: sync`, and `xfade` crossfades, and multi-layer `layers` composition (`replace`/`additive` with property and target filters) (#4352).

### Fixed

- `animclip`: `switch: atEnd` transitions wait for the active clip or loop cycle to finish instead of firing immediately when `when` and `onEnd` are omitted (#4352).
