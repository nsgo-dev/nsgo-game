# Agent Note: NSGo v0.7.0: one update manifest per editor release, and button fills without Button.Color

Status: implemented

## Problem

NSGo v0.7.0 replaces Sparkle and WinSparkle with an updater of its own and removes `ui.Button.Color`. Each affects code the upgrade cannot just recompile.

- **Updates.** A direct build now writes `nsgo-update.yaml`, one signed manifest of the release's packages, which v0.7.0 apps read at `releases/latest/download/nsgo-update.yaml`, beside the `appcast-<target>.xml` feeds that copies built with v0.6 still read. `release.yml` builds the editor on three runners (macOS, Linux, Windows), so it gets three manifests of the same name, each listing only its own targets; uploading any one of them leaves the other systems without updates, and the release job refuses duplicate asset names. NSGo also no longer pins Sparkle and WinSparkle downloads, so the `nsgo-downloads` prefetch of them fails.
- **Button fills.** The editor and launcher draw about 160 `ui.Button`s on fills from their own palettes through `Color`, which v0.7.0 removed in favour of `ButtonVariant` and theme accent roles (nsgo#4045). A theme applies to the whole app, and the editor's fills (raised surfaces, selection, removal) are not accent roles.

## Decision

- **Update manifests.** The editor's Collect step uploads its runner's `nsgo-update.yaml` as `nsgo-update.<runner>.yaml` without its checksum and requires it in release and upload modes. The release job, after verifying checksums, merges the three with `go tool nsgo sign updates -o nsgo-update.yaml nsgo-update.*.yaml` under `NSGO_UPDATES_KEY`, deletes the parts and writes `nsgo-update.yaml.sha256`; the merge needs every package beside the manifest, which the assembled assets directory is. The runners' identical long-notes files (`nsgo-update-notes-*`) are kept once. Legacy appcasts stay on (`updates.legacy_appcasts` defaults to true), so the existing appcast check stays. `internal/pkgscan` treats `.yaml` as a loose text file.
- **Prefetch.** `prefetch.sh` pins only the AppImage runtimes; the editor's macOS and Windows runners skip the prefetch.
- **Static fills.** A button whose `Color` returned a fixed value takes it as `Style.Background` on the ghost variant, whose face is transparent at rest, so its hover and press shades draw over the fill as v0.6's darkened shades did. Buttons on another variant whose fill `Color` replaced become ghost buttons, since a primary or secondary face would cover the background.
- **Fills that follow state.** `Style` is not reactive, so `filledButton` (`pkg/editor/button_fill.go`) puts the button in a view whose `StyleFunc` paints the fill, moving the button's own layout (flex, width, margin, corners) to that view and dimming the fill while the button is disabled. Popover triggers drop the fill: their open state already shows the ghost face's expanded shade.
- **Examples.** Observatory's on/off controls become `ui.ToggleButton`, the component made for that look.

## Alternatives considered

- **Upload only one runner's manifest**: no merge step, but two systems would see no update in it.
- **Build all editor targets into one releases directory**: `nsgo build` joins targets already in a release's directory into its manifest, but the targets build on three runners, and moving the packages between them before signing adds an artifact round trip for each runner instead of one merge.
- **A package-local `ui.Button` replacement with a `Fill` field**: one call shape for every site, but it re-creates the field NSGo removed and drifts from `ui.Button`'s look; static fills need nothing beyond `Style`.
- **Moving every editor button to a variant**: the idiomatic end state, but it changes the editor's look throughout, which belongs in a design change of its own.

## Consequences

- **Benefits**: v0.7.0 editors find every system's package in one signed manifest, v0.6 editors keep updating through the appcasts, and buttons keep their fills.
- **Costs and known limits**: the merge runs only in the release job, so pull requests (check mode) never exercise it; the first tagged release after this change is its first run. Ghost hover shades come from the theme's `Hover` color, not a darkened fill, so hover contrast on dark fills differs slightly from v0.6. Turn `legacy_appcasts` off once released editors are on v0.7.0. A `ui.Dialog` that mounts open and closes within the same update keeps its modal, on v0.6.0 as on v0.7.0; under v0.7.0 an appearance change rebuilds the editor's workspace at once, so `TestFocusSpecLightCaptureGuardsUnmountTypingAndScrub` now closes the Command Palette in an update of its own. v0.7.0's `WaitUntil` runs a frame-hungry game loop through its whole virtual budget at once, before a server on another goroutine answers, so the coop2d and versus2d templates' online tests step frames in real time (`waitApp`, `waitGame`).
