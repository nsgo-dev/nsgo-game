### Added

- CI & examples: a nightly `web-smoke` job in `.github/workflows/nightly.yml` plays the web bundles of Cave Run and Star Catcher (`examples/tutorial/ch09-ship`) in Playwright's headless Chromium with `tools/startupcheck/smoke-web.mjs`, failing on a blank or frozen game view, a page or console error, or a Go panic, and uploads its captures (#3123).
