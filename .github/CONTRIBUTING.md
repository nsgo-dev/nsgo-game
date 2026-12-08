# Contributing

Contributions are welcome: bug fixes, new packages, examples, documentation, and website improvements.

## Repository layout

```
game/
├─ go.mod / go.work  Go module github.com/nsgo-dev/game (library packages live under pkg/)
├─ cmd/              binaries shipped to users: game, nsgo-game, editor, and the service daemons accountsd, cloudsaved, leaderboardd; a front end over one library is a game subcommand instead
├─ internal/         helpers imported from two or more subtrees, the CLI implementation (gamecli/), repo-only libraries the tools module imports (apiref/), repocheck/ (repo-wide checks) and sizeprobe/ (the CI size fixture); a helper one subtree uses lives in that subtree's internal/
├─ pkg/              every other library package (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/        service and netcode packages (accounts, cloudsave, gameserver, leaderboard, liveops, netplay, ...)
│  ├─ tooling/       build and dev-time tooling whose real code a release build does not link (release-tag stubs allowed)
│  └─ editor/        the scene editor: one package with public theme/, keychain/, editorcmd/ and editormcp/, and internal/<feature>/ for isolated features
├─ examples/         playable sample games, one Go module each, including dedicatedserver and observatory
├─ template/         Go modules publishing the game new templates: starter from template/template/, the others from template/<name>/template/
├─ docs/
│  ├─ en/            site documentation in English
│  ├─ zh/            the same pages in Simplified Chinese
│  └─ design/editor/ the editor's design artboards (Spec.dc.html and the per-panel .dc.html files) that pkg/editor implements
├─ website/          the site at https://nsgo.games
├─ changelog.d/      changelog fragments, folded into CHANGELOG.md at release
└─ tools/            one Go module of contributor tooling: changelog/ checks and folds the fragments, agenteval/ is the agent evaluation suite (its README is the contributor guide), gameschema/ writes and checks the published JSON Schemas, gameapi/ generates the API reference; pixelfxref/ is a Node script that renders the pixelfx reference images
```

The root `go.work` links the root module, starter templates, examples and the tools module together. The `nsgo` CLI is declared as a `tool` dependency in the root `go.mod`, so run `go tool nsgo ...` directly from the repository root (just as CI does).

## Development setup

- **Go 1.27 or later** (see `go.mod` for the version used in CI).
- **Bun 1.4.4** if you are working on `website/` or `docs/`.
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

CI runs `gofmt -l`, `go tool nsgo test ./...` on Linux and Windows, `go tool nsgo check` for `macos`, `windows`, `linux`, `android` and `web` one after another on Linux and for `ios,ios_simulator` on macOS, and pinned `govulncheck`, `staticcheck` (with the root `staticcheck.conf`), and `nilness` over both the root and `tools` modules on Linux, on every pull request and push to `main` (`ci.yml`). Each night `nightly.yml` runs that workflow with every example, and adds the whole suite on macOS, sharded `go tool nsgo test ... -- -race` on Linux, fuzzing, benchmarks, size and startup budgets, and the simulator, emulator and Chromium smoke runs (`vulncheck.yml` also runs `govulncheck` on a weekly schedule).

### Running the website

From `website/` (or pass `--cwd website` from the repository root):

```sh
bun install --cwd website --frozen-lockfile
bun run --cwd website dev        # local dev server
bun run --cwd website typecheck  # TypeScript check
bun run --cwd website test       # the build plugins' and the copy's tests
bun run --cwd website build      # Vite build, prerender, tsc --noEmit and the API reference's anchor check
```

The site is [TanStack Start](https://tanstack.com/start) and React, every page prerendered: `website/plugins/content.ts` and `plugins/site.ts` read the docs, the examples and the Go packages at build time, `src/pages/` holds the pages, `src/copy/` their words in ten languages and `src/styles.css` the look. `bun run --cwd website playground` builds the playground's examples for the web, which a build in CI requires.

## Coding conventions

- **Standard library first.** Add no third-party Go dependencies where the standard library suffices. Packages should depend only on Go's standard library and NSGo's public API (`core`, `audio`, `gamepad`, etc.), so an app that does not import `game` links none of it.
- **No hand-written C or `cgo`.** Keep all packages pure Go. Platform bindings belong in [nsgo-dev/nsgo](https://github.com/nsgo-dev/nsgo), not here.
- **Deterministic tests.** Drive tests through `gameloop.Loop` and `nsgotest.Main(m)` (`nsgotest.Start`, `app.Advance`, `app.FastForward`). Do not rely on `time.Sleep` or wall-clock timing.
- **Runnable examples.** Every library package (not commands, which are `package main`, or internal packages) keeps an `example_test.go` with `Example` functions that end in an `// Output:` comment, so `go tool nsgo test` runs and checks them; an example that needs an outside service or a running test leaves out `// Output:` and is only compiled. Cover the main use of each exported type, keep the output deterministic (fixed seeds, manual clocks, sorted results, floats rounded with negative zero printed as 0), avoid printing lines indented by four or more spaces, and update the examples with the API they show.
- **Concise doc comments.** Document every exported package, type, function, and method directly—state its contract and edge cases without repeating the signature.
- **A status for every package.** A new package starts experimental: add its row to the table in both `docs/en/stability.md` and `docs/zh/stability.md`, and start its package doc comment with `Package <name> is experimental: ... https://nsgo.games/docs/stability/.` (or `Command <name> is experimental:` for `cmd/`), which `TestStabilityTable` in `internal/repocheck` checks. Deprecate and remove parts of a stable package as the [API stability policy](../docs/en/stability.md#deprecation) describes.
- **API compatibility in CI.** The pinned `apidiff` job compares explicit base and head export artifacts. Stable incompatible changes fail unless every affected identifier (or a removed forwarding package) carried a `Deprecated:` paragraph in the last release tag. Experimental incompatible changes, and removed or moved packages, require a bullet under `### Changed` or `### Removed` in a `changelog.d` fragment that names the package in backticks, and add the `breaking` label to the pull request. Record reviewed package moves in `internal/repocheck/api-moves.yaml`.
- **A catalog entry for every package.** A new flat package under `pkg/` gets a name in `README.md`'s package table and a row in both `docs/en/index.md` and `docs/zh/index.md` (a package under `pkg/online` too), and takes no standard library package's name; `internal/repocheck/catalog_test.go` checks all of it. It gets no pull request label: `.github/labeler.yml` applies only `dependencies`, and the title's scope names the package.
- **Conforming YAML formats.** A package that reads a YAML format runs `formattest.Run` from `internal/formattest` on testdata in the format's canonical form, which checks that it refuses unknown fields and unsupported versions, saves deterministically and round-trips each file unchanged ([Checking formats in CI](../docs/en/schemas.md#checking-formats-in-ci)); `TestFormatPackagesRunConformance` in `internal/repocheck` fails a package that decodes YAML without it, unless the package reads no format of its own and its `notFormats` list says why. Each call names the format's entry on [File Formats](../docs/en/formats.md) in `Doc`, and the checks load and save that entry's YAML examples too; a new format adds its entry to `docs/en/formats.md` and `docs/zh/formats.md`, and a format that is not YAML also adds its entry to `codeFormats` in `internal/repocheck/formats_test.go`, with a reader that loads the entry's examples.
- **Bilingual docs and site copy.** When changing documentation or website UI text, update both `docs/en/` and `docs/zh/` (and both `en` and `zh` in `website/src/copy/`). In Chinese copy, omit trailing `。` on headings, titles, and labels, keep `。` on body sentences, and keep package, type, and code names in English.

## Pull requests

The CI workflow (`.github/workflows/ci.yml`) runs one job per system: `Test (Linux)`, `Check and examples (Linux)`, `Test (Windows)` and `Test (macOS)`, after a `Classify change scope` job that classifies the change with `internal/ciscope`, a pull request against its base and a push to `main` against the commit `main` was at before it. Code, workflows, dependencies, templates, examples, commands, tools, benchmarks, skills, the website, the asset library (`library/`) and any path it does not know run every job, and so do `CHANGELOG.md` and the format reference pages (`docs/en/formats.md`, `docs/zh/formats.md`), which tests across the module read. A change that touches only other files under `docs/`, `changelog.d/`, `.agents/notes/` or Markdown outside those code trees runs only `Test (Linux)`, in its light lane, unless it edits a fenced `sh`, `bash`, `shell` or `console` block or a line naming `go tool game`, `go tool nsgo`, `game new` or `go run`, which runs every job. The light lane runs `internal/repocheck` (the privacy scan included) with the online issue-link check, every other test that reads a page under `docs/` (`TestDocsReadersRunInTheLightLane` in `internal/repocheck` fails when a test that reads one is missing from that list), the agent notes' checks, and `git diff --check` over the pull request. The scope job also selects the example modules the change can affect (`go run ./internal/ciscope -examples`), which the Linux, Windows and macOS jobs test and check: an example runs when a file under `examples/<name>/` changes, or when a package its steps load changes, which `go list -deps -test` finds for every platform CI targets, with and without the `release` tag, counting a non-Go file as an input of the nearest package directory above it; `go.mod`, `go.sum`, `go.work`, `ci.yml` itself, `internal/ciscope`, `.github/` outside `.github/workflows/` and any path it cannot place run every example, and documentation, `CHANGELOG.md` included, runs none. A new commit cancels the pull request's older CI run. Besides CI, a pull request runs the Changelog check, the Go analysis of CodeQL when it changes Go code or module files, and the website's build when it changes `website/`, `docs/`, `tools/gameapi/` or the site's packages; the site's other inputs, the workflows' CodeQL analysis and the admin console's browser smoke run once a change reaches `main`. The `Nightly` workflow (`.github/workflows/nightly.yml`, also runnable by hand on any branch) runs every example and the checks too slow for each pull request: the race detector, the macOS suite, fuzzing, benchmarks and size and startup budgets against the commit `main` was at a day before, the iOS simulator, Android emulator and Chromium smoke runs, NetArena's load test and Cave Run's Steam depots. No check is required by branch protection.

1. **Keep PRs focused.** One issue or cohesive change per pull request. Before starting a large feature, open an issue to align on the API.
2. **Verify locally before opening.** Ensure `gofmt -l` outputs nothing, `go tool nsgo test ./...` passes, and `go tool nsgo check` passes for your targets. For `docs/` or `website/` changes, ensure `bun run --cwd website build` exits `0`.
3. **Link the issue.** Include `Fixes #<number>` (or `Refs #<number>` for partial work) in the pull request description.
4. **Add a changelog fragment.** A change to the root Go module (`*.go`, `cmd/`, `internal/`, `pkg/`), `examples/` or `template/` adds a file to `changelog.d/` instead of editing `CHANGELOG.md`, as [changelog.d/README.md](../changelog.d/README.md) describes. An internal change takes the `skip-changelog` label instead.
5. **Show visual changes.** Attach screenshots or a short recording for website, example, or rendering changes.

## Releasing

See [Releasing](../docs/en/releasing.md) ([中文](../docs/zh/releasing.md)) for the full release checklist: bumping version references with `go run ./tools/changelog bump X.Y.Z`, folding fragments with `go run ./tools/changelog release X.Y.Z`, verifying the release state, and tagging `vX.Y.Z`.

## Engine-level issues

Bugs or missing primitives in NSGo itself (such as display frame times, input primitives, audio backends, or the GPU view) belong in [nsgo-dev/nsgo](https://github.com/nsgo-dev/nsgo/issues).
## Secrets and private paths

The `Secrets and private path scan` check runs `TestNoPrivateFindings` in `internal/repocheck` over every file Git tracks. It fails on credential files (`.env`, private keys, `.p12`, `.DS_Store` and the like), on a personal home directory such as `/Users/<name>/`, `/home/<name>/` or `C:\Users\<name>\` (placeholders such as `you`, `user`, `me` and `example` pass), and on recognisable credentials: cloud and API keys, private key blocks, and long quoted values assigned to a secret, token or password. Run it locally with `go tool nsgo test ./internal/repocheck -- -run TestNoPrivateFindings`.

The editor packages get the same scan before they ship: both the workflow that builds them (`release.yml`'s editor matrix, after the packages are collected and before they are uploaded as artifacts) and the publish job unpack them again and run the same rules over their contents with `go run ./internal/pkgscan`. The unpacker refuses archives with absolute paths, `..` segments, links, control characters in names or entries over the size caps, so a crafted package cannot escape the scan directory. Formats the standard library cannot unpack (`.dmg`, `.exe` installers, `.AppImage`) are reported as skipped rather than failing the run.

When it fires on a real credential, rotate the credential first, then remove it; removing it from the tree does not remove it from history. A home path from your machine should become the repository root or a placeholder. Only a value that is synthetic by design, such as a documentation example or a generated test vector, belongs in `internal/repocheck/testdata/privacy-exemptions.yaml`: add an entry with the file's exact `path`, the exact `pattern` it may contain (leave it out only when the whole file is a fixture) and a `reason`, keeping the entries sorted by path and pattern. An entry exempts only that value in that file, so a second value beside it still fails, and an entry that no longer matches anything fails the check until it is removed.

## Documentation Go samples

`TestDocGoSamplesTypeCheck` in `internal/repocheck` extracts the fenced `go` blocks from every `docs/en` page, assembles each page into one package, and type-checks it with `go/types` against the current module and NSGo APIs; `TestDocGoSamplesZhMatchEn` verifies that each `docs/zh` page's Go blocks match its English page's after stripping comments (while allowing localized UI strings). Use `<!-- go: excerpt -->` immediately before intentionally incomplete pseudo-code Go snippets in both `docs/en` and `docs/zh`; an opted-out block that parses and type-checks cleanly fails the check so markers do not rot. Complete samples should remain unmarked.
