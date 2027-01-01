# Agent Note: Check and examples (Linux) split in three

Status: implemented

## Problem

[CI one job per system](2026-12-06-ci-one-job-per-system.md) put every Linux check but the tests in one job, because the organization had twenty concurrent jobs for every repository. Since [the Linux jobs moved to Blacksmith](2027-01-01-linux-and-macos-on-blacksmith.md), which does not cap them and starts them in seconds, the job only made independent checks wait for each other.

Its time depends on how much of the module a change reaches. `GOCACHEPROG` serves every package some run has compiled before, so a change that reaches few packages took 4 to 7 minutes. A change to a package most others import took 12 to 17, half of it vetting the editor and everything else again for five targets with every processor busy.

## Decision

`ci.yml`'s `check` job is three, started together after `Classify change scope`:

- `Vet (Linux)` (`vet`, 16 vCPUs) vets every target but iOS with one `go tool nsgo check -target a,b,...`, with the machine's own build cache for all of them.
- `Check (Linux)` (`check`, 8 vCPUs) checks formatting and the generated files, runs staticcheck, nilness and govulncheck, and compares the exported API.
- `Examples (Linux)` (`examples`, 8 vCPUs) tests and checks the selected examples and builds the releases, the mod kit and the web builds made from them. It is skipped when the change selects no example.

Every command and target is the same as before. Nothing in the repository's settings requires a check by name, so there is no job that stands for the three.

Measured side by side in one run (2027-01-01), each job with a constant of its own added to `pkg/math3d`, which most packages import, so that none found what it compiles in the cache, and every example selected:

| Job | Minutes |
|---|---|
| Check and examples (Linux) | 16.4 |
| Vet (Linux) | 4.3 |
| Check (Linux) | 4.8 |
| Examples (Linux) | 7.0 |

## Alternatives considered

- **Keep one job and run its steps side by side** — one checkout and one machine. Rejected because the vet, which is half of the time, already keeps all 8 processors busy, so the other steps would only slow it down.
- **One job per vet target** — each target takes 1.5 minutes on 8 vCPUs. Rejected because five machines would save about two minutes of a job that is no longer the longest of the three.
- **Vet with 8 vCPUs** — half the price a minute. Rejected because the vet took 7.6 to 8.0 minutes, twice as long, which costs the same.
- **Keep a build cache per target, removed after it** — it bounded the disk when one shared cache ran GitHub's runner out of inodes ([iOS vet and parallel lanes](2026-12-04-ios-vet-with-ipa-budget-and-parallel-lanes.md)). Rejected because it has no effect while `GOCACHEPROG` is set, and the machine has 49 million inodes, 3% of them used after the vet.
- **Run the examples four at a time** — saved 0.6 of 4.7 minutes, as the time goes to compiling the packages they share. Rejected because it needs a log file per example to keep the output readable.

## Consequences

- A change that reaches most of the module has its Linux checks in 7 minutes instead of 16. `Test (Linux)` and, on `main`, `Test (Windows)` take longer, so they still decide when a run ends.
- Three jobs pay for checkout, Go and its cache, under half a minute each. In the run above the three used about a quarter more vCPU minutes than the one.
- Without `GOCACHEPROG` every target compiles from empty into one cache; the vet job prints the free space and inodes after it.
