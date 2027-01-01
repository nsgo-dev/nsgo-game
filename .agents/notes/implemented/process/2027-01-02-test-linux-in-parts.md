# Agent Note: Test (Linux) in parts

Status: implemented

## Problem

[CI one job per system](2026-12-06-ci-one-job-per-system.md) put every test on Linux in one job, because the organization had twenty concurrent jobs for every repository. The Linux jobs run [on Blacksmith](2027-01-01-linux-and-macos-on-blacksmith.md) now, which starts them in seconds and does not cap them. One job still took 22 to 26 minutes with a warm build cache, longer than any other check of most pull requests: 13 to 16 for the root module's tests, 4 to 5 for the tools module's, 3 for the templates, and a minute and a half for the rest, one after another.

Most of the root module's time is a few packages whose tests run one at a time. Alone on 8 vCPUs, `pkg/render3d/lightbake` took 6.8 minutes, `internal/gamecli` 6.5, `pkg/scenemodel` 3.7 and `pkg/editor` 3.3; the first two kept a fifth of the machine busy.

## Decision

- **Three jobs start together after `Classify change scope`** and run what the one job ran, with the same commands:
  - `Test (Linux, 3D rendering)`: `pkg/render3d` and the packages under it, and `pkg/scenemodel`.
  - `Test (Linux, other packages)`: every other package of the root module. The list is what `go list ./...` prints without the first part's, so a new package needs no entry.
  - `Test (Linux, tools and templates)`: the tools module, the Postgres stores, the TypeScript wire codecs, the WebAssembly tests, the input recordings and the templates.
- **`Test (Linux)` stands for the three.** It fails unless all of them passed, checks the agent notes, and on a documentation-only change, which skips the three, runs the light lane as before. Its name stays, so a rule that requires it later needs no list of parts.
- **The templates are tested four at a time.** Each mostly waits on commands that use one processor. Each writes a log of its own, printed in order afterwards, and a template passes only when its script reached its last line.

## Alternatives considered

- **Reuse test results between runs through Go's test cache**: an unchanged package would cost nothing. Rejected because the cache compares the modification times of the files a test read, which a checkout sets anew, and with the times fixed a second machine still did not find the results; and because Go does not see what a test's child processes read, so `internal/gamecli`, which builds projects against this checkout, could pass on a stale result.
- **A 16 vCPU machine for one job**: no change to the layout. Rejected because the longest packages leave 8 vCPUs mostly idle.
- **More parts**: the longest package, `pkg/render3d/lightbake`, sets the floor at about 6 minutes, so a third part for the packages would save well under a minute.

## Consequences

- The Linux tests finished 7.5 minutes after the push instead of 23 to 27 in a trial run (53154358284, 2027-01-01) that also ran the cases of the slowest tests side by side ([#5329](https://github.com/nsgo-dev/nsgo-game/pull/5329)): 6.7 minutes for the 3D packages, 6.2 for the others and 5.5 for the tools and templates, 18 in all on three machines rather than 22 to 26 on one. The two packages' jobs together ran the 18,711 tests the one job ran.
- A failing part is a named check, with its own log.
- Three jobs pay for checkout, Go, Bun and the apt packages, under half a minute each.
- When `pkg/editor` or `pkg/render3d/lightbake` grows past the others, split it by test name, as `release.yml` does for `pkg/editor` on Windows.
