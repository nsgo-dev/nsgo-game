### Changed

- The game layer, the tools module, every project template and the sample games build against NSGo main at d702e1b (v0.7.1-nightly.20261223.0.20261224015915-d702e1b3e833), so a project on this game layer needs NSGo at or after that commit (#5046). The templates require the game commit that does so; the release step repins them to the released game version.
- `game/scene`: with `HostOptions.CanvasElementsHidden` each scene canvas, and in every case the transition overlay, is hidden from assistive technology by NSGo's `Canvas.ElementsHidden` on the canvas itself rather than by a wrapping view, so the host mounts one native view fewer per hidden canvas (#5046).
- `game/project`: `ValidDevTarget` accepts exactly the targets NSGo's `targets.DevNames` lists, so it follows `nsgo dev` when NSGo adds a target (#5046).
