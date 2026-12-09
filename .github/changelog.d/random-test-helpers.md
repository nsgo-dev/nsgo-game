### Added

- `random/randomtest`: `AssertDeterministic` and `AssertDeterministicSteps`, the test helpers that fail a test when independent runs of a simulation diverge, in a package of their own (#3666).

### Deprecated

- `random`: `AssertDeterministic` and `AssertDeterministicSteps`; use `randomtest.AssertDeterministic` and `randomtest.AssertDeterministicSteps`. The next minor release removes them, so that `random` and every package that imports it, such as `sceneformat`, stop linking package `testing`, and adds a test that `go list -deps` of `random` and `sceneformat` holds no `testing`. `CompareRuns`, `CheckSteps`, `CheckStepsRuns` and `Mismatch` stay in `random` (#3666).
