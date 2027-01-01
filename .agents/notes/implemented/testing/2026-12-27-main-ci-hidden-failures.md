# Agent Note: CI reports the failures main was hiding

Status: implemented

## Problem

Main's CI had been red or cancelled for days, and part of what was broken did not show. The examples steps of the Linux and macOS jobs ran each example in `( set -e; ...; go tool nsgo test ./...; go tool nsgo check ... ) || failed=1`. Bash ignores `set -e` in a subshell whose status `||` tests, so only the last command's status counted and an example whose tests failed passed. Three of Cave Run's settings tests had been failing that way since `screen.CanFullScreen` began to read NSGo's `Env.CanFullScreen`, which their fake environments did not set.

The macOS job was cancelled at 30 minutes in three runs. All the time goes to `go tool nsgo check -target ios,ios_simulator`: 24 seconds when the cache holds every package, 17 to over 28 minutes when a change reaches a widely used one. `go vet` compiles a package's three variants at once, and one compile of `pkg/editor` peaks at 3.65 GB, on a runner with 7 GB.

On Windows, 21 to 23 tests of filters and shaders failed on every full run, with the same values each time: NSGo drew a shaded offscreen image plain there (nsgo-dev/nsgo#5759). A pull request's Windows job tests only the packages the change affects, so most runs did not show it. Separately, three `pkg/modding` tests expected a script of 50,000 loop turns to take measurable time, and it often measured 0 there.

The Windows job also ran out of disk space, failing whichever tests wrote next. GitHub's runners keep Go's caches and work directory on C:, which has far less free space than the checkout's D:. Measured on four cores from empty caches, building every package's tests takes 7 GB of build cache and a second 7 GB in `go test`'s work directory, since the compiled archives stay there until the run ends. The changed packages' tests then grow the cache to 19.5 GB, 6 GB of it by `TestFloatChecksFailOnNaN`, which compiles the examples and templates, and the work directory back to 6. The restored cache, about 7 GB unpacked, adds to that after a dependency's upgrade, which makes it useless.

Two tests of script reloading gave scripts the default 10 ms of wall-clock time a call. A process that waits longer than that for a processor in the middle of a call loses the call, and the host faults the script. This is most likely right after a compile, when the process has used up its share: under load, a step failed as often after 3 ms of plain computation as after a failed reload, and never with a 500 ms limit.

Test (Linux) ran out of its 90 minutes. Its commands' tests compiled the same packages four times at once from an empty cache, `internal/gamecli` alone took 28 to over 40 minutes against a 40-minute `-timeout`, and `tools/gameschema` 7 to 10 against the default 10. Check and examples (Linux) ran out of its 120 minutes on three pushes to main and one pull request in two days, and used 117 of them on another: vetting the targets took 59 to 98, the examples up to 29 and staticcheck, nilness and govulncheck up to 16.

## Decision

- The commands of such a subshell are joined with `&&`. `internal/repocheck`'s `TestWorkflowSubshellsReportFailures` fails on a workflow subshell that turns `set -e` on and is followed by `||`.
- Cave Run's fake desktop and browser environments set `CanFullScreen`, as NSGo does for a real window. The game was right.
- The macOS job may take 60 minutes, as `cache.yml`'s macOS job may, and prints the swap in use after the iOS vet.
- Every module requires NSGo main at b3e4bb2, which shades offscreen images on Windows (nsgo-dev/nsgo#6579). The tests were right and are unchanged.
- The modding tests' scripts run long enough to measure on Windows, with the step budget of the interrupted one raised to 50 ms to keep its sibling well inside it. The two reload tests give a call 500 ms, as the other script host tests do, and log what faults a script.
- On Windows, `setup-go` puts the build cache and Go's work directory in `RUNNER_TEMP`, on the checkout's drive, and Test (Windows) prints each drive's free space before and after its tests.
- Test (Linux) builds the commands before its tests and may take 150 minutes, `internal/gamecli` 60 and the tools module's packages 20.
- Check and examples (Linux) may take 180 minutes for every event; the slowest run of each step adds up to about 155. It is now [three jobs](../process/2027-01-02-check-and-examples-split.md) with limits of their own.

## Alternatives considered

### Split the macOS job

The organization shares five macOS jobs, so a second one would wait longer in the queue than it saves, and it would still need the one step that takes the time.

### Limit how many packages the iOS vet compiles at once

`nsgo check -jobs` does not limit the compiles of a single target, and `go vet -p=1` took 96 seconds where the default took 70 on a machine with enough memory. It is the next thing to try if the printed swap shows that memory is the cause.

### Link fewer test binaries at once on Windows

The linked binaries never took more than 1.1 GB. The archives in the build cache and the work directory fill the disk, so it would not help.

### Split Test (Linux)

`pkg/scenemodel` starts last and runs mostly alone for the final 10 to 17 minutes, so a job of its own, or an earlier start, would save about that. The limit is the smaller change.

### Give Check and examples (Linux) a warm Go cache

GitHub's Linux runners restore none, and the vet would not use it: each target gets an empty build cache, removed after it, because one cache for all of them ran the filesystem out of inodes.

## Consequences

- The Windows cache saved from C: no longer restores. Jobs build without one until `cache.yml` next runs on main.
- An example's failing tests fail its job.
- Why the macOS vet is slow stays open. Local measurements suggest memory, but the first run that printed it had 116 MB of swap in use after a 21-minute vet. That was read after the peak.
- Windows' tests of filters and shaders over offscreen images pass, and games draw them there.
