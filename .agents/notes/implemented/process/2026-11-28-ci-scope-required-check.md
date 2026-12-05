# Agent Note: CI scope and aggregate required check

Status: implemented

## Problem

Every pull request started every heavy lane, including one that edits only prose in `docs/en` and `docs/zh` (#1950). Filtering a workflow by path is not an answer: a required check whose workflow never starts stays pending and blocks the merge, and without an aggregate job each lane would have to be listed in branch protection by name.

## Decision

- `internal/ciscope` classifies a pull request once, in the Check workflow's `scope` job, and writes `full`, `mobile`, `mobile_smoke`, `web_smoke` and `docs` to `GITHUB_OUTPUT` (`mobile_smoke` gates the iOS simulator and Android emulator smoke jobs in `examples.yml`, and `web_smoke` its Chromium smoke job; see [CI mobile smoke tests on iOS simulator and Android emulator](../testing/2026-12-02-mobile-smoke-tests-ci.md) and [CI web smoke test of the examples in Chromium](../testing/2026-12-04-web-smoke-tests-ci.md)). It diffs `git merge-base <base> HEAD` against `HEAD` with renames split into the deleted and the added path, so moving a file out of a code tree counts as a code change.
- Classification is a table in Go. Paths under `.github/`, `.agents/skills/`, `benchmarks/`, `cmd/`, `examples/`, `internal/`, `library/`, `pkg/`, `skills/`, `template/`, `tools/` and `website/` are full, Markdown included, because template READMEs and agent skills are embedded into binaries and checked by tests, and the asset library's pack READMEs are part of the packs' digests and inventories. `CHANGELOG.md`, `docs/en/formats.md` and `docs/zh/formats.md` (`fullDocs`) are full too, because tests across the module read them. `docs/`, `design/`, `changelog.d/`, `.agents/notes/` and Markdown elsewhere are documentation. Any other path is full, and so is an empty diff.
- A documentation change is promoted to full when its copy-paste contract changed against the merge base's copy of the file: a line inside a fenced `sh`, `bash`, `shell` or `console` block, or a line naming `go tool game`, `go tool nsgo`, `game new` or `go run`.
- A push, a manual run, a missing base and any git error are full. The classifier never fails the run on its own account.
- The `check` and `apple` jobs keep running, so their names always report, and skip setting up Go and every Go step when the scope is not full, and `apple` its checkout too. The Depot runner label check always runs. The `apple` job has since moved into `quality.yml`'s `ios-size-budget` and `check` became a per-target matrix beside a `generated` job ([iOS vet on the IPA budget Mac](2026-12-04-ios-vet-with-ipa-budget-and-parallel-lanes.md)).
- `Required CI` runs after its dependencies settle and is skipped when the workflow run itself is cancelled. Its `if: ${{ always() && !cancelled() }}` guard prevents a superseded run from publishing a misleading failed required check. It needs `secrets`, `scope`, `check` and `apple`, and fails unless every one of them succeeded.

The workflow layout above is superseded in part by [CI one job per system](2026-12-06-ci-one-job-per-system.md): pull requests and pushes run `.github/workflows/ci.yml`, one job per system, and the heavy checks run in `.github/workflows/nightly.yml`; what this note decides about the classification still holds there.

## Alternatives considered

- **Workflow-level `paths` filters**: they save the runner start-up too, but a skipped required workflow never reports and blocks the merge.
- **Classifying in shell or regular expressions inside each workflow**: the rules would be spread across files and untested; a Go table has table tests and a test against a real repository.
- **Per-package test selection**: it needs a dependency graph and is out of scope for #1950.

## Consequences

- A prose-only pull request finishes the Check workflow in the time it takes to classify, and `Required CI` is the one Check workflow status to require.
- This first slice scopes only the Check workflow. `test.yml`, `quality.yml` and `examples.yml` still run in full on every pull request; scoping them needs a light lane that still runs `internal/repocheck` and the docs parity checks, and a way for `Required CI` to cover lanes in other workflows, which `needs:` cannot reach.
- Adding a code tree at the repository root needs no change: unknown paths are full. Adding a documentation tree that should be light needs an entry in `lightPrefixes`.

## Second slice: every workflow scoped (#1950)

### Problem

The Test, Quality and Examples workflows still ran in full on every pull request, including one that only edits prose, and no aggregate check covered their lanes.

### Decision

- The three workflows each grow the same `scope` job as Check (the same `internal/ciscope` run), so the classification is computed three more times but ruled by one table in Go. Duplicating the job is cheaper than a cross-workflow output plumbing, and each workflow stays self-contained.
- Every job keeps its name and gains `needs: scope`; every step, the checkout and the toolchain setup included, is guarded with `if: needs.scope.outputs.full == 'true'`, so a job always reports and never disappears from the check list, and in the light lane it does nothing but start. The exceptions are the classifier itself, the jobs that list the template and example matrices (a sparse checkout), and the Linux entry of the Test workflow's `test` job, which checks out and sets up Go for the light lane.
- The Test workflow's light lane, on Linux when the change is not full, runs `go tool nsgo test ./internal/repocheck` (the README, catalogs, formats, skills and docs-parity checks) with `GAME_CHECK_ISSUE_LINKS=1`, so the online issue-link check runs as it does in the full lane; every other test that reads a light documentation file, by name (`go tool nsgo test <package> -- -run '^(...)$'`); and `git diff --check HEAD^1 HEAD`. The checkout of a pull request is its merge commit, and `fetch-depth: 2` brings its first parent, the base branch, so the diff is exactly the pull request's change without fetching the base by SHA. The changelog and notes checks stay in their own workflows, which run unconditionally.
- Each workflow ends in its own aggregate job (`Required CI`, `Test Required CI`, `Quality Required CI`, `Examples Required CI`), each with `if: ${{ always() && !cancelled() }}`. A completed run walks its `needs` with `jq` and fails unless every lane succeeded. A cancelled run leaves the aggregate cancelled, so a superseded run cannot replace a newer run's required status with a failure. The four are the checks meant to be required; the branch protection rule for `main` is a repository setting an admin configures, and nothing in the repository sets or verifies it.

### Alternatives considered

- **Merging the three workflows into check.yml** so one `needs:` reaches every lane: one workflow of a thousand lines loses the per-topic concurrency groups, review history and failure isolation, and deleting shared workflow files touches everything at once; four names in branch protection is the smaller cost, set once.
- **One required job polling the other workflows' runs through the API**: it needs a token with read access and races a run that has not finished; `if: always()` plus per-workflow aggregates is stateless.

### Consequences

- The Examples workflow no longer follows this slice: it selects the example modules a change can affect, skips the jobs of the others, and its aggregate accepts skipped lanes; see [Examples workflow runs only the affected examples](2026-12-04-examples-affected-selection.md).
- A prose-only pull request still starts about 70 jobs (every lane and matrix entry of the four workflows, so that every check name reports); each spends its runner start-up and nothing more, except the four classifiers, the two matrix lists, the Check workflow's privacy scan and runner-label check, and the one Linux light lane. Runner start-up is the cost of keeping the names; only workflow-level path filters would save it, and they were rejected above.
- A lane skipped by the classifier still counts as a failure in its workflow's required job if the classifier allowed it wrongly — the classifier is the only gate.
- The `mobile` output of the classifier remains reserved: no job reads it yet, and a size-budget job that should also run on mobile-only changes can read `needs.scope.outputs.mobile` later.

## Third slice: what the light lane must still run

### Problem

The light lane ran only `internal/repocheck`, but other tests read documentation too: `internal/gamecli`'s `TestReference` compares `docs/en/cli-reference.md` with the command definitions byte for byte, `pkg/editor/editormcp` and `pkg/editor` compare tables in `mcp.md` and `editor.md` with the code, `pkg/loot` parses the YAML examples in `loot.md`, every format package loads its entry on `formats.md`, and `tools/changelog` parses `CHANGELOG.md`. A documentation-only pull request that broke one of them passed and turned `main` red. The light lane also left out the online issue-link check, and `git diff --check "$base"...HEAD` needs a merge base the shallow checkout lacks.

### Decision

- A documentation file that tests read across the module is full: `CHANGELOG.md` and the two format reference pages (`fullDocs` in `internal/ciscope`, which `TestFormatReferencePagesAreFull` keeps in step with `formattest.DocPages`), and `library/`, whose pack READMEs the library and clip inventory tests check.
- A page that only a handful of tests read stays light, and the light lane runs those tests by name. `TestDocsReadersRunInTheLightLane` in `internal/repocheck` walks every `_test.go` file outside `internal/repocheck`, finds each string literal naming a light documentation path (a documentation tree, or root Markdown reached with `../`), and requires its file to be listed in `docsReaders`, with the tests that read it, or in `docsNonReaders`, with why. It fails unless `test.yml` carries the exact `go tool nsgo test` line for each reader package. `TestAgentEvalContextDocsExist` checks the pages the agent evaluation tasks stage, which the `tools/agenteval` tests need and the light lane does not run.

### Alternatives considered

- **Every `docs/` change is full**: simplest and safe, but it gives up the saving for the common case, a prose edit to a page no test reads.
- **Running every package whose tests mention `docs/`**: `pkg/editor`'s tests take most of the full run; running the listed tests by name keeps the light lane to seconds.
- **Listing the readers by hand without a guard**: the next test that reads a page would be skipped silently, which is how the first version missed four of them.

### Consequences

- A new test that reads a light documentation file fails `TestDocsReadersRunInTheLightLane` until it is listed, so the light lane grows with the tests instead of drifting from them.
- The guard sees only string literals in test files; a test that builds a documentation path at run time from non-literal parts, or reads one through a helper outside its test files, is invisible to it. `internal/formattest` is that case, which is why its pages are full rather than listed.
