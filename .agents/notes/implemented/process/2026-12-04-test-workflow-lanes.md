# Agent Note: Test workflow lanes without duplicate or serial work

Status: implemented

## Problem

The Test workflow (`.github/workflows/test.yml`) held its runners longer than its coverage needed, and the macOS pool, where jobs queue longest, paid the most.

- The `template-ci` job ran `TestTemplateCIWorkflow` and `TestGeneratedProjectCIWorkflowRuns` in `internal/gamecli` on Linux, macOS and Windows. The `test` job already runs both tests on the same three OSes, with the same `REQUIRE_ACTIONLINT` values and the same pinned actionlint (v1.7.12). The macOS copy queued 27.9 minutes at p50 and 83.8 at p90 for about 2 minutes of work.
- The `test` job ran the tools module after the root suite in the same job. On macOS that step took 209 s at p50 of a 16.4-minute job, and it added about 3.3 minutes to the Linux job (15.1 minutes) and to Windows `packages 4/4` (10.9 minutes against about 3.5 for its package share).
- `race-linux` dealt the packages other than `pkg/editor` into two shards and ran `pkg/editor`'s D-L tests in one shard. These three shards took 13.3 to 13.9 minutes, the longest in the job.

## Decision

1. The `template-ci` job is gone, and `Test Required CI` no longer needs it. The two tests run in the `test` job on every OS, because nothing in that job passes `-short`, the only skip in `TestGeneratedProjectCIWorkflowRuns`. A comment above the Test step says it must not take `-short`. `docs/en/templates.md` and `docs/zh/templates.md` name the Test workflow's per-OS test jobs as the place these tests run.
2. The tools module runs off the root suite's critical path.
   - On Linux and Windows, a `tools` job (`Test the tools module (<os>)`, on `ubuntu-24.04` and `windows-2025`) runs `go tool nsgo test ./...` in `tools`, behind the same `full` gate as every other lane, and `Test Required CI` needs it. The Windows lane keeps the line-ending step the `test` job uses.
   - On macOS, the Test step starts the tools tests in the background, runs the root suite, waits for the tools tests, prints their log in a `tools module` group, and exits with `root || tools`, so either failure fails the step. The separate tools step is gone.
3. `race-linux` deals the other packages into three shards (`packages 1/3` to `3/3`) with `awk -v i="$SHARD_INDEX" -v n=3 'NR % n == i % n'`, the same deal the Windows package shards use. The editor D-L shard is split into `editor D-G` (`-run=^Test[D-G]`) and `editor H-L` (`-run=^Test[H-L]`). `editor rest` keeps `-skip=^Test([0-9]|[A-S])`, and every shard keeps `-race -timeout=25m`.

### Coverage

- The two template CI tests keep running on Linux, macOS and Windows, with actionlint required on Linux. The removed job differed only in `-v` and in its Go cache key.
- The tools module keeps running `go tool nsgo test ./...` on Linux, Windows and macOS with the same flags; only the job or the time slot changes, and its exit code still fails the run.
- Each package lands in exactly one race shard by the modulo deal. D-G and H-L partition D-L, and `editor rest` still catches a name outside every range.
- Push to `main` still runs every lane, since the `full` gate is true there.

The workflow layout above is superseded in part by [CI one job per system](2026-12-06-ci-one-job-per-system.md): pull requests and pushes run `.github/workflows/ci.yml`, one job per system, and the heavy checks run in `.github/workflows/nightly.yml`; what this note decides about the template CI tests, the tools module and the race shards still holds there.

## Alternatives considered

- **Keep `template-ci` and pass `-short` to the Test step** — it would keep the generated project's CI in a lane named for it, but it would add a macOS job per commit back and make the Test step's coverage depend on a flag. Running the tests once where they already ran is the same coverage for less runner time.
- **Run the tools module on macOS in its own job too** — symmetric with Linux and Windows, but every macOS job waits in the same scarce pool, so a second macOS job would queue again. Overlapping it with the root suite on the VM the Test job already holds costs no queue time.
- **Overlap the tools tests on Linux and Windows as well** — it would save the separate jobs' setup, but those pools do not queue, so a separate job takes the tools tests fully off the critical path without competing for the root suite's cores.

## Consequences

- **Benefits**: one macOS VM fewer per commit; the macOS Test job holds its VM about 3.5 minutes less; Linux Test is expected to drop from 15.1 to about 11.8 minutes, Windows `packages 4/4` from 10.9 to about 3.5, and the race shards from 13.3-13.9 to about 8-10 minutes.
- **Costs and known limits**: the macOS Test step runs two `go test` processes at once, so a timing-sensitive test there sees more load; if that produces a flake, macOS returns to running the tools tests after the root suite in the same step. The tools job adds two short jobs to the workflow. [Race detector CI job](2026-11-29-race-ci-job.md) records why `pkg/editor` is sharded by test name; [Template CI workflow and game new -ci](../feature/2026-12-01-template-ci-workflow-1535.md) still names the `template-ci` job, which this note replaces with the `test` job.

## Verification

- `actionlint .github/workflows/test.yml` passes.
- On a pull request with code changes, the macOS Test log has a `tools module` group, and the Linux, macOS and Windows Test logs show `TestGeneratedProjectCIWorkflowRuns` and `TestTemplateCIWorkflow/actionlint` passing.
