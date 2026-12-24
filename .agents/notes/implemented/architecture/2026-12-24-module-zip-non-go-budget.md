# Agent Note: Module zip budget split by what it protects

Status: implemented

## Problem

`TestRootModuleZipFitsBudget` compared the root module zip against one total byte count and one file count ([Module zip size budget](../testing/2026-12-01-module-zip-budget.md)). The budget exists to keep non-source bloat (screenshots, art, design and website files, documentation) out of every Go download ([Root module zip exclusions](2026-11-29-module-zip-exclusions.md)), but a single total cannot tell that apart from Go source. Between 2026-12-21 and 2026-12-24 the zip grew by 9.65 MB, nearly all of it about 1,160 new `.go` files, and PR #5006 raised the limit to 53,800,000 bytes with about 5% headroom, which ordinary development would use up within about a day. Each raise was a routine chore that recorded nothing about bloat, and a real non-source addition hidden inside one would have passed unnoticed.

The bilingual pages under `docs/public/en` and `docs/public/zh` were also still in the zip: about 4.06 MB compressed in 418 files, the largest non-Go tree after the admin console's embedded WebAssembly. No package reads them at run time.

## Decision

`tools/benchmarks/module-zip-budget.json` holds two kinds of limit, and the test checks both:

- **`max_non_go_bytes`, tight (about 10% headroom)**: the sum of the compressed sizes of every zip entry whose name does not end in `.go`, with `go.mod`, `go.sum` and `LICENSE` counted too. Compressed sizes are what a download pays for. When it fails, the message lists the ten largest non-Go entries, so the file that grew or arrived is named in the failure.
- **`max_zip_bytes` and `max_files`, deliberately loose (about twice the measured size)**: sanity ceilings on the whole zip that catch a runaway, such as a huge generated Go file or a tree losing its `go.mod`, without tripping on ordinary source growth. The non-Go limit, not these, carries the bloat alarm.

`docs/public` declares a nested module (`github.com/nsgo-dev/nsgo-game/docs/public`), like `docs/design`, `docs/screenshots` and `.agents`. `docs/public/schemas` keeps its own module inside it; Go stops at the nearest `go.mod`, so the two boundaries nest without conflict. The test's list of trees that must stay out of the zip includes `docs/public`.

## Why the move is safe

- No `//go:embed` can reach `docs/public`: the tree holds no Go files, and an embed pattern cannot climb out of its package directory with `..`, so no package of the root module embeds a page.
- Tests and tools that read the pages (`internal/repocheck`, the light-lane readers in `docs_readers_test.go`, `internal/formattest`, `internal/apiref`, `tools/gameschema`, `tools/apidiffcheck`) open them from the working tree by relative path, which a module boundary does not change.
- The run-time readers handle a missing tree: `game launcher` reads `docs/public` only when it exists in the current directory, and `apiref` treats a missing `stability.md` as no statuses.
- `internal/ciscope` classifies `docs/` paths as documentation before it looks for modules, so CI scoping of a page change is unchanged.

## Alternatives considered

1. **Keep raising one total**: one line per raise and no new module. Rejected because Go source growth forces a raise every day or two, each raise records nothing about bloat, and the number never says which kind of file used the headroom.
2. **A per-file size cap**: fails on any single entry above a threshold, and names it. Rejected because the bloat this budget has caught arrived as many small files (about 4 MB of screenshots, 4 MB of documentation pages), which no reasonable per-file cap stops, while the legitimately large embedded files (the admin console's 5.8 MB `app.wasm.gz`, `schemadocs/docs.json`) would each need an exemption list of their own.

## Consequences

- Measured on 2026-12-24 on top of main 6d27e41ee: before, 51,402,185 bytes in 10,001 files with 16,518,062 compressed non-Go bytes; after the move, 47,249,264 bytes in 9,583 files with 12,458,217 non-Go bytes. The limits first shipped as 61,400,000 bytes and 12,450 files (about 30% headroom) and 13,700,000 non-Go bytes.
- Go source changes no longer touch the budget until the zip nears the loose ceilings, while any non-source addition of about 1.2 MB fails with the offending files named.
- At the rate of late December 2026 (about 3.2 MB and 390 files a day) 30% headroom would have tripped the total ceilings in about four days, bringing back the routine raises the split was meant to end. They were raised the same day to about twice the size measured on top of main 547d1e20e (47,304,477 bytes in 9,596 files, 12,479,570 non-Go): 94,600,000 bytes and 19,200 files, which lasts about two weeks of that growth. Reaching them means Go source has doubled or something ran away; either way it is worth a look, and raising them again is a deliberate choice rather than a chore.
- A downloaded root module no longer carries the documentation pages; `README.md` links into `docs/public`, which resolve on GitHub but not in the module cache, as the screenshot links already did.
