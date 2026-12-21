### Added

- `pkg/modding`: add game-loop `DefaultModLimits`, per-step CPU budgets (`ManagerOptions.StepBudget`) with consecutive overrun strike auto-faulting (`ManagerOptions.StepOverrunLimit`, `ErrStepBudgetExceeded`), runtime telemetry (`ModInfo.JSTime`, `LastStepDuration`, `BudgetOverruns`), concurrency-safe `Manager.Interrupt`, and `SandboxCapabilities()` (#4428).

### Changed

- `pkg/modding`: wire `tsx.Sandbox.OnError` and `OnStop` with stopped-plugin dispatch guards for async timer/microtask/OOM fault isolation, and allow opaque-origin iframe sandboxing on `GOOS=js` by default before falling back to `ErrWebUnisolated` when unavailable (#4428).
