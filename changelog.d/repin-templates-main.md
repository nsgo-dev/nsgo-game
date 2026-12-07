### Fixed

- `template`: repin every project template's `go.mod.tmpl` and embedded copy to `v0.4.0-rc.3.0.20261207000203-a605bce9bf56` so standalone template builds resolve `gameui.CreditsOverlay` and current main APIs, and dismiss the first-launch prompt in `action3d`, `fps3d`, and `racing3d` `TestGalleryCover` before stepping at `8×4`.
- `ci`: strip `\r` from `jq -r` output in `.github/workflows/ci.yml` for Windows example loops, give `Test (Linux)` 90 minutes for all 27 templates, index `examples/scriptplugin`, add missing `CREDITS.md` entries, and document `game placement` and `game export` in `skills/nsgo-game/references/cli-and-formats.md`.
