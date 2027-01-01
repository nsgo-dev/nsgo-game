# Agent Note: Cave Run WebAssembly size budget

Status: implemented

## Problem

The size workflow measured only a four-package probe, while the Cave Run web build was already produced by the examples workflow without a size limit. The probe budget note also described an older baseline, so its headroom did not reflect the current build. The checker’s gzip measurement is computed from the executable bytes, so it differs from the precompressed `.wasm.gz` file emitted by the web packager.

## Decision

Keep the probe gates and refresh all five checked-in CI budgets (`benchmarks/web-budget.json`, `benchmarks/caverun-web-budget.json`, `benchmarks/caverun-android-aab-budget.json`, `benchmarks/android-aab-budget.json`, and `benchmarks/ios-ipa-budget.json`) from fresh measurements with 5% headroom, replacing earlier estimates (such as Cave Run AAB's 15.3 MiB uncompressed estimate versus its actual 8.14 MiB archive). The Cave Run AAB budget was refreshed again on 2026-12-02 at 9,017,669 bytes for the archive and 7,768,865 bytes for compressed arm64-v8a native libraries after the scene3d terrain rendering changes. Add separate quality workflow jobs for Cave Run's WebAssembly binary and Android AAB checked with `game size`.

Add `-baseline` to `game size` (backed by `sizecheck.LoadWasmBaseline`, `sizecheck.CompareWasm`, `sizecheck.LoadMobileReport`, and `sizecheck.CompareMobileReport`) so a report can render byte and percentage deltas against a prior `game size -json` output. On pull requests, each size budget job in `.github/workflows/quality.yml` measures `github.event.pull_request.base.sha` in a detached temporary `git worktree` (best-effort, so a base build error never blocks a fix PR) and passes the resulting JSON report via `-baseline` into `$GITHUB_STEP_SUMMARY`. Document all budgets, `-baseline`, and the Depot runners in English and Chinese.

On 2027-01-01 five nightly budgets had been over for days, by 8% to 27%, because of features that were meant to land: NSGo 0.7 to 0.8 (core, the web backend, compiled shaders) and rich and vertical text, materials and widgets in the game packages. A gate that is always red stops nothing, so the Cave Run web, Tap2D web, iOS probe and web probe budgets (the 2D and the 3D) were set again from the nightly run on `51ab752df` with 5% headroom, and the Tap2D web startup budget, which the download dominates, with 10%. About 540 KB of each web build, before compression, is what NSGo links without using; nsgo-dev/nsgo#7649 takes it back, and the budgets go down with the NSGo that holds it. The nightly job also builds both WebAssembly probes with `GOEXPERIMENT=nojsonv2` now, as a release of `nsgo build` does, so the probes measure what ships. `game size` does not set it by itself: it also builds games, and one that imports `encoding/json/v2` would not compile.

The 3D probe had grown by 82% since 2026-12-21 and nobody saw it, because its step came after the 2D probe's in one job and did not run once that failed; it now runs either way. Part of the growth is the model importers every 3D game links, which #5324 is to take out.

## Alternatives considered

- Replace the probe gate with Cave Run only. The probe remains a fast signal for package-level changes, so removing it would lose a useful small build check.
- Measure the release ZIP as one archive. The existing WebAssembly checker reports raw and gzip sizes for the executable, which keeps the Cave Run gate comparable to the probe and avoids counting generated metadata twice.
- Compare against static baseline numbers stored in `benchmarks/*.json` instead of measuring the PR base commit. Static numbers avoid a second build in CI, but any intermediate commit that moves size without refreshing the budget file would appear in every later PR's delta rather than showing what the PR itself added.

## Consequences

- Benefits: CI enforces reviewed +5% budgets on both the probe and Cave Run across WebAssembly, Android AAB, and iOS IPA, and every PR job summary shows the exact byte and percentage delta introduced relative to its base commit. Developers can also compare local builds with `game size -baseline`.
- Costs: Pull request runs build each budgeted target twice (base worktree and head) on the warm Go build cache; push runs on `main` build once. A future change to assets or dependencies that exceeds the 5% headroom must update the budget through review after a fresh measurement.
