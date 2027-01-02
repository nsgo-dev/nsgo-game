# Contributing

Contributions are welcome: bug fixes, new packages, examples and documentation.

## Repository layout

```
game/
├─ go.mod / go.work  Go module github.com/nsgo-dev/nsgo-game (library packages live under pkg/)
├─ apps/             standalone applications and service daemons: editor/, accountsd/, analyticsd/, cloudsaved/, economyd/, leaderboardd/
├─ cmd/              CLI binaries shipped to users: game, nsgo-game; a front end over one library is a game subcommand instead
├─ internal/         helpers imported from two or more subtrees, the CLI implementation (gamecli/), repo-only libraries the tools module imports (apiref/), repocheck/ (repo-wide checks) and sizeprobe/ (the CI size fixture); a helper one subtree uses lives in that subtree's internal/
├─ pkg/              every other library package (github.com/nsgo-dev/nsgo-game/pkg/<name>)
│  ├─ online/        service and netcode packages (accounts, cloudsave, gameserver, leaderboard, liveops, netplay, ...)
│  ├─ tooling/       build and dev-time tooling whose real code a release build does not link (release-tag stubs allowed)
│  └─ editor/        the scene editor: one package with public theme/, keychain/, editorcmd/ and editormcp/, and internal/<feature>/ for isolated features
├─ examples/         playable sample games, one Go module each, including dedicatedserver and observatory
├─ template/         Go modules publishing the game new templates: starter from template/template/, the others from template/<name>/template/
├─ docs/
│  ├─ en/            site documentation in English
│  ├─ zh/            the same pages in Simplified Chinese
│  └─ design/editor/ the editor's design artboards (Spec.dc.html and the per-panel .dc.html files) that pkg/editor implements
├─ .github/changelog.d/ changelog fragments, folded into CHANGELOG.md at release
└─ tools/            one Go module of contributor tooling (changelog/, agenteval/, gameschema/, gameapi/, startupcheck/, pixelfxref/) and benchmark/size budgets (benchmarks/)
```

The root `go.work` links the root module, starter templates, examples and the tools module together. The `nsgo` CLI is declared as a `tool` dependency in the root `go.mod`, so run `go tool nsgo ...` directly from the repository root (just as CI does).

## Development setup

- **Go 1.27 or later** (see `go.mod` for the version used in CI).
- **Xcode** on macOS if you want to vet the iOS targets locally.

### Running Go checks and tests

From the repository root:

```sh
# Format Go source files
gofmt -w .

# Run the headless test suite
go tool nsgo test ./...

# Run tests under the race detector (flags after -- are forwarded to go test)
go tool nsgo test ./... -- -race

# Build and vet all non-iOS targets (macOS, Windows, Linux, Android, Web)
go tool nsgo check -target macos,windows,linux,android,web

# Build and vet iOS targets (macOS with Xcode only)
go tool nsgo check -target ios,ios_simulator

# Vulnerability scan (root and tools modules)
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
(cd tools && go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...)

# Static analysis with staticcheck (uses root staticcheck.conf) and nilness
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
(cd tools && go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...)
go run golang.org/x/tools/go/analysis/passes/nilness/cmd/nilness@v0.53.0 ./...
(cd tools && go run golang.org/x/tools/go/analysis/passes/nilness/cmd/nilness@v0.53.0 ./...)
```

CI runs `gofmt -l`, `go tool nsgo test ./...` on Linux and Windows, `go tool nsgo check` for `macos`, `windows`, `linux`, `android` and `web` on Linux and for `ios,ios_simulator` on macOS, and pinned `govulncheck`, `staticcheck` (with the root `staticcheck.conf`), and `nilness` over both the root and `tools` modules on Linux, on every pull request and push to `main` (`ci.yml`). Each night `nightly.yml` runs that workflow with every example, and adds the whole suite on macOS, sharded `go tool nsgo test ... -- -race` on Linux, fuzzing, benchmarks, size and startup budgets, and the simulator, emulator and Chromium smoke runs (`vulncheck.yml` also runs `govulncheck` on a weekly schedule).

### Published docs

[nsgo-website](https://github.com/nsgo-dev/nsgo-website) publishes `docs/public/`. Every page has front matter with a `title`, a `description`, its sidebar `group` and its `order`, and no `#` heading, as the site draws the title. Add a page to both languages, link it from the page that opens its group, and link the other way too. `docs/public/schemas/` holds the JSON Schemas served at `https://nsgo.games/schemas/`; write them with `go run ./tools/gameschema`, never by hand.

## Coding conventions

- **Standard library first.** Add no third-party Go dependencies where the standard library suffices. Packages should depend only on Go's standard library and NSGo's public API (`core`, `audio`, `gamepad`, etc.), so an app that does not import `game` links none of it.
- **No hand-written C or `cgo`.** Keep all packages pure Go. Platform bindings belong in [nsgo-dev/nsgo](https://github.com/nsgo-dev/nsgo), not here.
- **Deterministic tests.** Drive tests through `gameloop.Loop` and `nsgotest.Main(m)` (`nsgotest.Start`, `app.Advance`, `app.FastForward`). Do not rely on `time.Sleep` or wall-clock timing.
- **Runnable examples.** Every library package (not commands, which are `package main`, or internal packages) keeps an `example_test.go` with `Example` functions that end in an `// Output:` comment, so `go tool nsgo test` runs and checks them; an example that needs an outside service or a running test leaves out `// Output:` and is only compiled. Cover the main use of each exported type, keep the output deterministic (fixed seeds, manual clocks, sorted results, floats rounded with negative zero printed as 0), avoid printing lines indented by four or more spaces, and update the examples with the API they show.
- **Concise doc comments.** Document every exported package, type, function, and method directly—state its contract and edge cases without repeating the signature.
- **A status for every package.** A new package starts experimental: add its row to the table in both `docs/public/en/stability.md` and `docs/public/zh/stability.md`, and start its package doc comment with `Package <name> is experimental: ... https://nsgo.games/docs/stability/.` (or `Command <name> is experimental:` for `cmd/`), which `TestStabilityTable` in `internal/repocheck` checks. Deprecate and remove parts of a stable package as the [API stability policy](../docs/public/en/stability.md#deprecation) describes.
- **API compatibility in CI.** The pinned `apidiff` job compares explicit base and head export artifacts. Stable incompatible changes fail unless every affected identifier (or a removed forwarding package) carried a `Deprecated:` paragraph in the last release tag. Experimental incompatible changes, and removed or moved packages, require a bullet under `### Changed` or `### Removed` in a `.github/changelog.d` fragment that names the package in backticks, and add the `breaking` label to the pull request. Record reviewed package moves in `internal/repocheck/api-moves.yaml`.
- **A catalog entry for every package.** A new flat package under `pkg/` gets a name in `README.md`'s package table and a row in both `docs/public/en/package-catalog.md` and `docs/public/zh/package-catalog.md` (a package under `pkg/online` too), and takes no standard library package's name; `internal/repocheck/catalog_test.go` checks all of it. It gets no pull request label: `.github/labeler.yml` applies only `dependencies`, and the title's scope names the package.
- **Conforming YAML formats.** A package that reads a YAML format runs `formattest.Run` from `internal/formattest` on testdata in the format's canonical form, which checks that it refuses unknown fields and unsupported versions, saves deterministically and round-trips each file unchanged ([Checking formats in CI](../docs/public/en/schemas.md#checking-formats-in-ci)); `TestFormatPackagesRunConformance` in `internal/repocheck` fails a package that decodes YAML without it, unless the package reads no format of its own and its `notFormats` list says why. Each call names the format's entry on [File Formats](../docs/public/en/formats.md) in `Doc`, and the checks load and save that entry's YAML examples too; a new format adds its entry to `docs/public/en/formats.md` and `docs/public/zh/formats.md`, and a format that is not YAML also adds its entry to `codeFormats` in `internal/repocheck/formats_test.go`, with a reader that loads the entry's examples.
- **Bilingual docs.** When changing documentation, update both `docs/public/en/` and `docs/public/zh/`. In Chinese copy, omit trailing `。` on headings, titles, and labels, keep `。` on body sentences, and keep package, type, and code names in English.

## Pull requests

The CI workflow (`.github/workflows/ci.yml`) runs `Test (Linux)`, `Vet (Linux)`, `Check (Linux)`, `Examples (Linux)`, `Test (Windows)` and `Test (macOS)` side by side, after a `Classify change scope` job that classifies the change with `internal/ciscope`, a pull request against its base. On `main` it runs every job, at most every six hours (`main.yml` starts it). `Test (Linux)` passes when its three parts do, which run side by side: `Test (Linux, 3D rendering)` and `Test (Linux, other packages)` for the root module's tests, and `Test (Linux, tools and templates)` for the rest. `Test (Windows)` does likewise for `Test (Windows, 3D rendering)`, `Test (Windows, other packages)` and `Test (Windows, tools and examples)`; a pull request has one `Test (Windows, changed packages)` in place of the first two. Code, workflows, dependencies, templates, examples, commands, tools, benchmarks, skills, the asset library (`library/`) and any path it does not know run every job, and so do `CHANGELOG.md` and the format reference pages (`docs/public/en/formats.md`, `docs/public/zh/formats.md`) and the JSON Schemas (`docs/public/schemas/`), which tests across the module read. A change that touches only other files under `docs/`, `.github/changelog.d/`, `.agents/notes/` or Markdown outside those code trees runs only `Test (Linux)`, in its light lane, unless it edits a fenced `sh`, `bash`, `shell` or `console` block or a line naming `go tool game`, `go tool nsgo`, `game new` or `go run`, which runs every job. The light lane runs `internal/repocheck` (the privacy scan included) with the online issue-link check, every other test that reads a page under `docs/` (`TestDocsReadersRunInTheLightLane` in `internal/repocheck` fails when a test that reads one is missing from that list), the agent notes' checks, and `git diff --check` over the pull request. The scope job also selects the example modules the change can affect (`go run ./internal/ciscope -examples`), which the Linux, Windows and macOS jobs test and check: an example runs when a file under `examples/<name>/` changes, or when a package its steps load changes, which `go list -deps -test` finds for every platform CI targets, with and without the `release` tag, counting a non-Go file as an input of the nearest package directory above it; `go.mod`, `go.sum`, `go.work`, `ci.yml` itself, `internal/ciscope`, `.github/` outside `.github/workflows/` and any path it cannot place run every example, and documentation, `CHANGELOG.md` included, runs none, and `Examples (Linux)` is skipped when none is selected. On a pull request `Test (Windows)` tests only the packages `internal/ciscope -windows` selects, those whose tests load a changed Windows-facing file, and of those it runs the tests of only the packages holding a changed file and builds the others' tests; the repository variable `NSGO_PR_FULL_DESKTOP_TESTS=true` runs every selected package's tests again. Runs on `main`, manual runs and the nightly run test every package. A new commit cancels the pull request's older CI run. Besides CI, a pull request runs the Changelog check and the Go analysis of CodeQL when it changes Go code or module files; the workflows' CodeQL analysis and the admin console's browser smoke run once a change reaches `main`. The `Nightly` workflow (`.github/workflows/nightly.yml`, also runnable by hand on any branch) runs every example and the checks too slow for each pull request: the race detector, the macOS suite, fuzzing, benchmarks and size and startup budgets against the commit `main` was at a day before, the iOS simulator, Android emulator and Chromium smoke runs, NetArena's load test and Cave Run's Steam depots. No check is required by branch protection.

1. **Keep PRs focused.** One issue or cohesive change per pull request. Before starting a large feature, open an issue to align on the API.
2. **Verify locally before opening.** Ensure `gofmt -l` outputs nothing, `go tool nsgo test ./...` passes, and `go tool nsgo check` passes for your targets.
3. **Link the issue.** Include `Fixes #<number>` (or `Refs #<number>` for partial work) in the pull request description.
4. **Add a changelog fragment.** A change to the root Go module (`apps/`, `cmd/`, `internal/`, `pkg/`), `examples/` or `template/` adds a file to `.github/changelog.d/` instead of editing `CHANGELOG.md`, as [.github/changelog.d/README.md](changelog.d/README.md) describes. An internal change takes the `skip-changelog` label instead.
5. **Show visual changes.** Attach screenshots or a short recording for example or rendering changes.

## Releasing

See [Releasing](../docs/public/en/releasing.md) ([中文](../docs/public/zh/releasing.md)) for the full release checklist: bumping version references with `go run ./tools/changelog bump X.Y.Z`, folding fragments with `go run ./tools/changelog release X.Y.Z`, verifying the release state, and tagging `vX.Y.Z`.

## Engine-level issues

Bugs or missing primitives in NSGo itself (such as display frame times, input primitives, audio backends, or the GPU view) belong in [nsgo-dev/nsgo](https://github.com/nsgo-dev/nsgo/issues).
## Secrets and private paths

The `Secrets and private path scan` check runs `TestNoPrivateFindings` in `internal/repocheck` over every file Git tracks. It fails on credential files (`.env`, private keys, `.p12`, `.DS_Store` and the like), on a personal home directory such as `/Users/<name>/`, `/home/<name>/` or `C:\Users\<name>\` (placeholders such as `you`, `user`, `me` and `example` pass), and on recognisable credentials: cloud and API keys, private key blocks, and long quoted values assigned to a secret, token or password. Run it locally with `go tool nsgo test ./internal/repocheck -- -run TestNoPrivateFindings`.

The editor packages get the same scan before they ship: both the workflow that builds them (`release.yml`'s editor matrix, after the packages are collected and before they are uploaded as artifacts) and the publish job unpack them again and run the same rules over their contents with `go run ./internal/pkgscan`. The unpacker refuses archives with absolute paths, `..` segments, links, control characters in names or entries over the size caps, so a crafted package cannot escape the scan directory. Formats the standard library cannot unpack (`.dmg`, `.exe` installers, `.AppImage`) are reported as skipped rather than failing the run.

When it fires on a real credential, rotate the credential first, then remove it; removing it from the tree does not remove it from history. A home path from your machine should become the repository root or a placeholder. Only a value that is synthetic by design, such as a documentation example or a generated test vector, belongs in `internal/repocheck/testdata/privacy-exemptions.yaml`: add an entry with the file's exact `path`, the exact `pattern` it may contain (leave it out only when the whole file is a fixture) and a `reason`, keeping the entries sorted by path and pattern. An entry exempts only that value in that file, so a second value beside it still fails, and an entry that no longer matches anything fails the check until it is removed.

## Documentation Go samples

`TestDocGoSamplesTypeCheck` in `internal/repocheck` extracts the fenced `go` blocks from every `docs/public/en` page, assembles each page into one package, and type-checks it with `go/types` against the current module and NSGo APIs; `TestDocGoSamplesZhMatchEn` verifies that each `docs/public/zh` page's Go blocks match its English page's after stripping comments (while allowing localized UI strings). Use `<!-- go: excerpt -->` immediately before intentionally incomplete pseudo-code Go snippets in both `docs/public/en` and `docs/public/zh`; an opted-out block that parses and type-checks cleanly fails the check so markers do not rot. Complete samples should remain unmarked.
