# Agent Note: CI reports the failures main was hiding

Status: implemented

## Problem

Main's CI had been red or cancelled for days, and part of what was broken did not show. The examples steps of the Linux and macOS jobs ran each example in `( set -e; ...; go tool nsgo test ./...; go tool nsgo check ... ) || failed=1`. Bash ignores `set -e` in a subshell whose status `||` tests, so only the last command's status counted and an example whose tests failed passed. Three of Cave Run's settings tests had been failing that way since `screen.CanFullScreen` began to read NSGo's `Env.CanFullScreen`, which their fake environments did not set.

The macOS job was cancelled at 30 minutes in three runs. All the time goes to `go tool nsgo check -target ios,ios_simulator`: 24 seconds when the cache holds every package, 17 to over 28 minutes when a change reaches a widely used one. `go vet` compiles a package's three variants at once, and one compile of `pkg/editor` peaks at 3.65 GB, on a runner with 7 GB.

On Windows, three `pkg/modding` tests expected a script of 50,000 loop turns to take measurable time, and it often measured 0 there.

## Decision

- The commands of such a subshell are joined with `&&`. `internal/repocheck`'s `TestWorkflowSubshellsReportFailures` fails on a workflow subshell that turns `set -e` on and is followed by `||`.
- Cave Run's fake desktop and browser environments set `CanFullScreen`, as NSGo does for a real window. The game was right.
- The macOS job may take 60 minutes, as `cache.yml`'s macOS job may, and prints the swap in use after the iOS vet.
- The modding tests' scripts run long enough to measure on Windows, with the step budget of the interrupted one raised to 50 ms to keep its sibling well inside it.

## Alternatives considered

### Split the macOS job

The organization shares five macOS jobs, so a second one would wait longer in the queue than it saves, and it would still need the one step that takes the time.

### Limit how many packages the iOS vet compiles at once

`nsgo check -jobs` does not limit the compiles of a single target, and `go vet -p=1` took 96 seconds where the default took 70 on a machine with enough memory. It is the next thing to try if the printed swap shows that memory is the cause.

## Consequences

- An example's failing tests fail its job.
- That memory causes the slow macOS vets is inferred from local measurements, not yet from the runner.
- Windows' shader tests, such as those in `pkg/postfx` and `pkg/sprite`, still fail: NSGo draws a shaded offscreen image plain there (nsgo-dev/nsgo#5759).
