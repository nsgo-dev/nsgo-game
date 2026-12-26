# Agent Note: Root module zip exclusions

Status: implemented

## Problem

Website and design assets lived below the root module and were therefore included in every root module zip downloaded by Go clients.

The documentation screenshots under `docs/screenshots` grew the same way: by 2026-12-02 they were about 4 MB of PNGs in the zip, main stood about 0.5 MB below the 35,000,000-byte budget, and the screen fragments PR (#2845), whose two editor screenshots add about 0.6 MB, failed `TestRootModuleZipFitsBudget`. Each feature with before and after screenshots would have had to raise the budget again.

## Decision

`website`, `design` and `docs/screenshots` declare nested Go modules. The module boundary excludes their files from the root module's zip while preserving them in the repository, so the relative links from `docs/en` and `docs/zh` keep working on GitHub and the tests that regenerate screenshots still write them in place. `docs/screenshots` joined on 2026-12-02; the zip dropped to about 30.5 MB, and `benchmarks/module-zip-budget.json` was rebaselined to 32,000,000 bytes (about 5% over it) with the file limit unchanged.

## Alternatives considered

Moving the directories out of the repository would break the website and design workflows. A zip post-processing step cannot affect the module proxy's canonical zip. For the screenshots, raising the byte budget again would have kept 4 MB of images in every download and left the next screenshot PR to raise it once more; moving them out of `docs` would break the docs' relative links and the screenshot tests' output paths.

## Consequences

Root module downloads omit the website, design and documentation screenshot trees; the docs in a downloaded module link to screenshots it does not carry, which only a reader of the module cache sees. Tools that intentionally work inside those directories must address their nested module explicitly. A repocheck test keeps the root module zip within a recorded size budget, so a tree that loses its boundary, or the module growing past what a download should carry, fails the suite ([Module zip size budget](../testing/2026-12-01-module-zip-budget.md)).

Files a package needs at run time cannot sit behind a stub module the way these trees do; the editor's template covers are in the root module, compressed to fit its budget ([NSGo Launcher in its own repository](2026-12-27-launcher-in-its-own-repository.md)).

The documentation pages under `docs/public` joined the nested modules on 2026-12-24, when the budget was split into a non-Go limit and loose total ceilings ([Module zip budget split by what it protects](2026-12-24-module-zip-non-go-budget.md)).
