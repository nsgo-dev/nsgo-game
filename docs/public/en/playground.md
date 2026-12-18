---
title: Playground
description: Run the examples in a browser and edit their YAML data files.
group: Getting Started
order: 15
---

The [playground](https://nsgo.games/playground/) runs the examples in your browser. Press **Run** to load a game; nothing is downloaded before then.

You can edit an example's YAML files on the page, press **Apply & Run** to try the change, and copy a link that carries it. A mistake is shown with its line and how to fix it, while the last good run keeps playing. On a phone, **Play fullscreen** turns on the touch controls.

Use **Share link** to send an edited example. It copies the playground URL with the YAML changes in its `#` fragment. To check what a recipient sees, open the link in a separate browser profile, confirm the edited values, and press **Run**. The running game's `?overlay=…` address refers to data kept in the original browser session.

## Edit Go code on your machine

Changing Go code needs a Go compiler and NSGo's dev server. With Go 1.27 or later, clone the repository and start an example with the dev server for the web target:

```sh
git clone https://github.com/nsgo-dev/nsgo-game.git
cd game/examples/caverun
go tool nsgo dev -target web
```

It opens the game in your browser, Chrome and Safari alike, and rebuilds and reloads it each time you save a file of the example or of the root module (`pkg/`), which the examples use through the checkout's `go.work`. A failed build shows its errors over the game until the next save builds. Without `-target web` the example runs as a native app, which reloads in the same way.

## Let a page change your game's files

A page that hosts your web build can replace its YAML files before the game reads them:

1. The page puts `{ version: 1, example: "<id>", files: { ... } }` in `window.__nsgoPlaygroundOverlays[token]` (read from `window.parent` for iframes and `window.opener` for opener-linked tabs), or in `sessionStorage` or `localStorage` under `nsgo-playground-overlay:<token>` (`localStorage` carries the overlay into `rel="noopener"` tabs), and opens the build from the same origin with `?overlay=<token>`. A link can also pass edits without browser storage through a `#edit=v1.<payload>` fragment containing raw-deflated, base64url-encoded `{ "v": 1, "f": { ... } }` JSON.
2. The game calls `assets.WebOverlay("<id>")`, reads its files with `assets.ReadOverlayFile` and passes the overlay to its asset manager with `assets.WithOverlay`.
3. The game reports the result with `assets.ReportWebOverlay`, which posts `{ type: "nsgo:playground-status", version: 1, example, token, applied, error }` to the page.
