### Removed

- `random`: `AssertDeterministic` and `AssertDeterministicSteps`, deprecated in 0.5.0; use `randomtest.AssertDeterministic` and `randomtest.AssertDeterministicSteps`. `random` no longer imports `testing`, so neither it nor `sceneformat` links package `testing` into a game (#3666).
