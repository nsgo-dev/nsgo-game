# Playground

The [playground](https://nsgo.games/playground/) runs this repository's examples in the browser, built for NSGo's web target, beside their YAML data files and Go source. You can edit an example's YAML data files directly in the page, press **Run** to reload the game with your changes, and share a link that carries your edits—without compiling Go or sending anything to a server. Editing Go code still uses the local `go tool nsgo dev -target web` workflow described below.

## In the browser

Each example has a page of its own, such as `/playground/caverun/`, so its address is the link to share. The page shows:

- **The game**, which loads when you press **Run**: its WebAssembly is about 15–25 MB, so nothing is downloaded before then. Its reload contract is deterministic: the first **Run** uses run 1, and each **Apply & Run** or **Restart** increments the run key so the iframe is recreated cleanly. Click the game to give it the keyboard, or use **Open in a new tab** to run the build (including your active YAML edits) in its own tab.
- **Editable YAML files and read-only Go source**, one tab per file: editable YAML data files first (`vars.yaml`, `game.yaml`, `controls.touch.yaml`), followed by the example's main package without tests and `nsgo.yaml`. Each file links to its copy on GitHub.

### Editing YAML data files

Every playground example stores its gameplay tuning values in a version-1 `vars.yaml` (`https://nsgo.games/schemas/vars.v1.json`) alongside `game.yaml` (`game.v2.json`) and, where present, `controls.touch.yaml` (`touchlayout.v1.json`):

- **Live validation**: Pressing **Run** (or **Apply & Run**, or `Cmd/Ctrl+Enter` in the editor) validates every editable YAML file against its published JSON Schema and `vars.yaml` semantic rules before restarting the frame.
- **Inline `file:line` errors**: If a file has a YAML syntax error, duplicate key, unknown field, wrong version, type mismatch, or out-of-range default, an inline banner shows the file, line, column, problem, and fix in `loaderr` format—and **leaves the last good run active** in the stage until the error is fixed.
- **Reset**: **Reset** restores all editable YAML tabs to the example's defaults.

### Shareable links

Pressing **Share link** (or **Run** with modified files) compresses only the changed editable YAML files with raw deflate (`deflate-raw`), encodes them as base64url inside the URL fragment (`#file=vars.yaml&edit=v1.<payload>`), and updates the address bar without creating a history entry or contacting a server. Opening that link on a fresh load restores the edited files automatically. Plain file fragments such as `#game.go` continue to select a read-only tab. Oversized or malformed fragments fail gracefully with a notice and fall back to the default files.

### On a phone

On touch screens (`pointer: coarse`), the stage shows **Play fullscreen** and a touch hint instead of the keyboard hint:

- **Fullscreen and overlay**: Pressing **Play fullscreen** requests native element fullscreen on the stage (Android Chrome and other supporting browsers) and locks the screen orientation to the example's preferred orientation when allowed. Where element fullscreen is unavailable, such as iPhone Safari, the stage opens as a fixed full-viewport (`100dvh`) overlay with an **Exit** button.
- **No accidental scrolling**: While mobile play mode is active, page scroll is locked (`overflow: hidden` and `overscroll-behavior: none`) and the stage sets `touch-action: none` so thumb drags on virtual controls or the board neither scroll the page nor cancel the touch.
- **Orientation prompt**: Each playground entry declares its preferred orientation (`landscape`, `portrait`, or `any`) in `apps/website/src/content/playground.ts`. When the screen does not match and orientation lock is unavailable, a prompt asks you to rotate your phone (with an option to continue anyway).

## Overlay contract

The site is static, hosted on GitHub Pages, so it compiles no Go code in the browser. Instead, the page passes edited YAML files into each prebuilt same-origin iframe (`/play/<id>/`) through a versioned overlay contract before the Go WebAssembly reads its configuration:

1. Before mounting `<iframe src="/play/<id>/?overlay=<token>">`, the playground page registers `{ version: 1, example: "<id>", files: { ... } }` on the same-origin parent registry (`window.__nsgoPlaygroundOverlays[token]`) and mirrors it to `sessionStorage` under `nsgo-playground-overlay:<token>` (so **Open in a new tab** receives the same edits).
2. On startup, the example calls `assets.WebOverlay("<id>")` (`pkg/assets`), which synchronously reads the overlay for the validated `?overlay=<token>` parameter (enforcing safe relative paths and file-size bounds), overrides `vars.yaml`, `game.yaml`, and `controls.touch.yaml` via `assets.ReadOverlayFile`, and passes the overlay to `assets.WithOverlay` on `assets.Manager` so resource files check the overlay first.
3. After loading, the example reports `{ type: "nsgo:playground-status", version: 1, example, token, applied, error }` back to the parent page via `assets.ReportWebOverlay` (`window.__nsgoPlaygroundStatus` and same-origin `postMessage`). Any Go-side `*loaderr.Error` is surfaced inline while the build falls back to embedded defaults.

## Edit Go code on your machine

Changing Go code needs a Go compiler and NSGo's dev server. With Go 1.27 or later, clone the repository and start an example with the dev server for the web target:

```sh
git clone https://github.com/nsgo-dev/game.git
cd game/examples/caverun
go tool nsgo dev -target web
```

It opens the game in your browser, Chrome and Safari alike, and rebuilds and reloads it each time you save a file of the example or of the root module (`pkg/`), which the examples use through the checkout's `go.work`. A failed build shows its errors over the game until the next save builds. Without `-target web` the example runs as a native app, which reloads in the same way.

## How the builds are made

`bun run --cwd apps/website playground`, from the repository's root, builds each example with `go tool nsgo build -target web` into the example's `dist/playground/`, then copies the site it writes into `apps/website/public/play/<id>/`, which Git ignores. The website serves that directory at `/play/<id>/` and each example's page shows it in a frame. `bun run --cwd apps/website playground caverun` builds one example.

The website's workflow sets up Go and runs it before building the site, on every push to `main` and every pull request that touches the site, the examples, `pkg/`, `cmd/`, or root `.go` files. In CI a missing build fails the site's build, so a deploy never publishes a page with no game; a local `bun run --cwd apps/website build` without the builds warns, and the example's page shows the command that makes its build.

## Add an example

1. Put the example under `examples/<id>/` with an `nsgo.yaml`, a `game.yaml`, an editable `vars.yaml`, a main package that reads its YAML through `assets.WebOverlay("<id>")` and builds for the web target, and an entry for it in `go.work`.
2. Add `<id>` to `PLAYGROUND_IDS` and its preferred phone `orientation` to `PLAYGROUND_ENTRIES` in `apps/website/src/content/playground.ts`.
3. Give it an entry in `apps/website/src/content/showcase.ts`, whose title and description the playground shows, in English and Chinese.
