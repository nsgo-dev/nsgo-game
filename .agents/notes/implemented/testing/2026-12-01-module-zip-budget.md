# Agent Note: Module zip size budget

Status: implemented

## Problem

Every `go get` of `github.com/nsgo-dev/game` downloads and unpacks the root module zip, so a directory a game never compiles costs every user and every CI cache. The website and design trees already stay out of the zip through nested `go.mod` files ([Root module zip exclusions](../architecture/2026-11-29-module-zip-exclusions.md)), but a test only checked that those two files exist: another large non-Go tree added inside the module, or the existing trees growing, changed the download without failing anything.

## Decision

`internal/repocheck/module_layout_test.go`'s `TestRootModuleZipFitsBudget` builds the module zip the proxy serves for the current tree with `golang.org/x/mod/zip`, asserts no `website/` or `design/` file is in it, and compares the measured byte size and file count against `benchmarks/module-zip-budget.json`. A change that grows past either limit fails the repocheck suite and raises the budget in the same change, so the growth is a recorded decision instead of a silent regression.

The budget holds `max_zip_bytes` and `max_files`. Its baseline was measured on 2026-12-02 at 31,265,479 bytes in 7,143 files after the scene3d terrain rendering changes, and the checked-in limits retain headroom for current tooling.

## Alternatives considered

- **Keep only the nested-module existence test**: it catches a missing `go.mod` on the two known trees, but nothing fails when a different tree enters the module or when the module doubles in size, which is what issue #1560 asked the guard to catch.
- **A CI step that downloads the published module and records its size**: it measures the last release rather than the tree under review, so a regression is caught only after it ships, and the check depends on the network and the proxy.
- **Rebaseline an exact byte count on every release**: the number would be stale within days of normal development, and updating it would become a routine chore that no one reviews as a decision.

## Consequences

- A pull request that adds enough files or bytes to the root module fails `go tool nsgo test ./internal/repocheck` and must update `benchmarks/module-zip-budget.json`; a tree that stops declaring its own `go.mod` also fails, and the message names the file that entered the zip.
- The check adds about 1.3 seconds to the repocheck suite, which also runs in the light lane for documentation-only changes.
- The measurement follows the Go tool's own module zip rules, which omit `.git`, nested modules and symbolic links, so a developer's other worktrees under `.claude/worktrees` (each with a root `go.mod`) do not count toward the budget.
- Since 2026-12-24 the single total is split: a tight limit on the zip's compressed non-Go bytes and loose ceilings on its total bytes and files ([Module zip budget split by what it protects](../architecture/2026-12-24-module-zip-non-go-budget.md)).
