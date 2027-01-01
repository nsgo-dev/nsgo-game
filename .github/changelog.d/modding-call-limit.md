### Changed

- `pkg/modding`: `ManagerOptions.StepBudget` and `ScriptHostOptions.StepBudget` no longer cut a call off below `DefaultCallLimit` (100 ms), which `DefaultModLimits.Call` now is, and `DefaultModLimits.CallTotal` is 1 s (#5317).
- `pkg/modding`: on native targets, the time a mod's or gameplay script's timers and event handlers take between two steps counts toward its step budget (#5317).

### Fixed

- `pkg/modding`: a busy computer that holds the game up for 10 ms in the middle of a mod's or gameplay script's call no longer disables it (#5317).
- `pkg/modding`: a mod or gameplay script whose timers never return is disabled also when the end of `Limits.CallTotal` cuts them off, and a gameplay script after the first timer that `Limits.Call` cuts off (#5317).
