# Agent Note: CI runs on GitHub-hosted runners

Status: implemented

## Problem

Every CI job ran on Depot's runners (`depot-ubuntu-24.04`, `depot-ubuntu-24.04-4`, `depot-macos-15`, `depot-windows-2025-4`), declared to actionlint in `.github/actionlint.yaml`, and `check.yml` failed any workflow that used a GitHub-hosted label. The organization no longer uses Depot, so jobs on those labels would wait for runners that never come.

## Decision

- Every workflow runs on GitHub-hosted runners: `ubuntu-24.04` for both Linux sizes (a public repository's standard Linux runner has four vCPUs, as `depot-ubuntu-24.04-4` had), `macos-15` and `windows-2025`. The Linux and macOS jobs have since moved to Blacksmith ([Linux and macOS on Blacksmith](2027-01-01-linux-and-macos-on-blacksmith.md)).
- `.github/actionlint.yaml` is removed, as GitHub's labels need no declaration, and so is the `check.yml` step that rejected GitHub-hosted labels, with the `AGENTS.md` rule it enforced.
- `rerun-lost-runner-jobs.yml` stays and matches any annotation saying a runner "lost communication with the server", which GitHub writes for GitHub-hosted runners as well as self-hosted ones. [CI one job per system](2026-12-06-ci-one-job-per-system.md) has since removed it, as its reruns joined the queue of the shared job pool.
- The Windows tests that clear `GOCACHEPROG` keep doing so; with no external cache configured it changes nothing ([phone bridge cache](../testing/2026-11-30-windows-phone-bridge-build-cache.md), [agent-eval cache](../testing/2026-11-30-agenteval-windows-test-cache.md)).
- Jobs that run macOS only on `main` and manual runs keep those conditions: a public repository gets few concurrent macOS runners on GitHub too.

Notes that named Depot's labels as facts now name the GitHub labels; reasoning that weighed the Depot-only rule, such as the Android emulator's runner in [mobile smoke tests](../testing/2026-12-02-mobile-smoke-tests-ci.md) and the processor pinning in [benchmark baseline CPU](../bug-fix/2026-12-01-bench-baseline-cpu.md), records what held when it was written.

## Alternatives considered

- **Invert the label lint to reject `depot-` labels**: keeps a check against a provider the organization no longer has; a stray label fails visibly as a job that never starts.
- **Remove the lost-runner rerun workflow with Depot**: GitHub-hosted runners also lose communication, and the rerun stays limited to runs whose only failures are lost runners.

## Consequences

- CI no longer depends on Depot's account or its runner pools; macOS and Windows minutes come from GitHub's free allowance for public repositories.
- GitHub-hosted runners start from a fresh image each job and have no external Go cache, so cold Go builds rely on the Go caches `.github/workflows/cache.yml` saves ([Go caches built by a cache workflow](2026-12-14-go-caches-built-by-cache-workflow.md)).
- Templates for user projects keep their configurable `RUNNER_*` labels; their comment no longer names a provider.
