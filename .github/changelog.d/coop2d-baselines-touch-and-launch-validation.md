### Added

- `template/coop2d`: added `playtest.yaml` and `playtest_test.go` declaring the `coop-runner` reference bot, `brief.yaml`-linked revive and clear-time goals, and the reference, degraded and idle baselines (#1959).
- `template/coop2d`: added on-screen touch movement via `controls.touch.yaml` and `input.TouchControls`, covered by canonical YAML and headless touch tests (#1959).
- `template/coop2d`: added end-to-end launch-link (`?room=`) join validation driving `Root` via `core.Environment.PageURL`, covering invite-link precedence over a saved session and a negative check that fails when a client ignores `?room=` (#1959).
