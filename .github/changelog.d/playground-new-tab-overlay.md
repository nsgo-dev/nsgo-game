### Fixed

- `pkg/assets`: `WebOverlay` now reads `window.opener.__nsgoPlaygroundOverlays`, `localStorage`, and compressed `#edit=v1.<payload>` URL fragments so Playground YAML edits survive opening a web build in a new tab with `rel="noopener"` or in a fresh browser profile (#3955).
