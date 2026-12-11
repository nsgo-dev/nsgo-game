# Agent Note: nilness runs as go vet's tool so the Check job's runner survives it

Status: implemented

## Problem

`Check and examples (Linux)` lost its runner in the staticcheck, nilness and govulncheck step on main and on pull requests ("The hosted runner lost communication with the server"), after about 50 minutes of vetting, so every later step of the job, the API comparison and the examples, never ran. The step ran `go run .../nilness ./...` over the root module. Run on its own, nilness loads the syntax and types of every package in the pattern and of all their dependencies at once and keeps them until the end: on blackmac the root module peaked at 18.8 GB of memory footprint (12.9 GB resident), more than the 16 GB of an `ubuntu-24.04` runner. staticcheck over the same packages peaked at 7.5 GB and passes.

## Decision

The step installs the pinned nilness into `$RUNNER_TEMP/bin` and runs it as `go vet -vettool=$RUNNER_TEMP/bin/nilness ./...` in the root and tools modules. The nilness command is built with `singlechecker`, which also speaks go vet's per-package protocol: go vet runs it once per package with that package's syntax and its dependencies' export data, so memory is bounded by the largest package, 1.07 GB on blackmac with `-p 4`, and the build cache from the vet step is reused. It reports the same diagnostics and fails the step on any of them. staticcheck and govulncheck still run with `go run`.

## Alternatives considered

- Splitting `./...` into batches for the standalone command: each batch still loads its whole dependency graph with syntax, so the peak only shrinks with small batches that reload shared dependencies many times.
- `GOMEMLIMIT` or a lower `GOGC`: the memory is live, every package held for the whole run, so the collector cannot return it.
- A larger runner: costs more for every run, and the standalone command's memory keeps growing with the module.

## Consequences

- The step no longer takes down the runner; the steps after it run again on pull requests.
- nilness now reads `go vet`'s view of the packages, the host's build tags and test files included, the same package set the standalone command loaded.
- Testing: on blackmac `go vet -p 4 -vettool=nilness ./...` over the root module finished in 82 seconds with no findings at 1.07 GB peak resident memory, and reported `nil dereference in load` for a package that dereferences a pointer it has just compared with nil.
