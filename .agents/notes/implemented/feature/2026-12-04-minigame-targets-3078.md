# Agent Note: Mini game targets, NSGo-laid-out subpackages and nsgo publish miniprogram in the editor

Status: implemented

## Problem

NSGo added the targets `minigame_wechat` and `minigame_douyin` (nsgo-dev/nsgo#2671) and the command `nsgo publish miniprogram` with `-desc`, `-preview` and `-check` (nsgo-dev/nsgo#2723). The game layer knew neither (#3078). `project.Platforms` and the target lists had no `minigame`, so a preset could not name the targets. Asset delivery split subpackages by moving files after `nsgo build` (`ApplyLayout`), but NSGo checks WeChat's and Douyin's 4 MB main package limit during the build, so a mini game whose resources only fit once split failed in `nsgo build` before the game layer moved anything. The editor's mini program rows said the preview was not available, required an upload key that `nsgo publish` treats as optional, sent no description, and pointed at a package directory that is not what `nsgo publish` uploads.

## Decision

- `minigame` is an export platform (`project.Platforms`, the `Preset.Platform` schema enum, mod manifests' `platforms`, `game release -target` and the editor's export targets) whose targets are `minigame_wechat` and `minigame_douyin`. It is experimental (`releaseplan.Experimental`, linking nsgo-dev/nsgo#2671): `game release` warns once and `-strict` refuses it.
- On mini game targets NSGo lays subpackages out, not the game layer (`assets.NSGoLaysOutSubpackages`). `releaseplan.PreparePresetBuild` writes the preset's planned subpackages into `nsgo.yaml`'s `minigame.subpackages` for the length of `nsgo build` and restores the file afterwards, through the same rewrite-and-restore path that already handles `include` / `exclude`. Each entry is the delivery's subpackage name with its groups' top-level folders under `resources/` (`assets.MiniGameSubpackages`), sorted by name with `preload` left unset. Names NSGo refuses (its character set, 64 characters, `nsgo-app`, case-insensitive duplicates) fail at plan time. One `nsgo build` run shares one `nsgo.yaml`, so mini game deliveries in one build must agree (`MiniGameSubpackagesFor`). A preset without a delivery leaves `nsgo.yaml` untouched, so a hand-written `minigame.subpackages` still works.
- `ApplyLayout` skips its move step on NSGo-laid-out targets and still removes `remote` groups and measures the packages, so `caps` see NSGo's layout. It runs on the package and on the `releases/<kind>/<platform>` copy `nsgo build` makes (`releaseplan.ReleaseTreeDir`), and a preset naming only `minigame` or `miniprogram` is laid out once per target it builds.
- Mini programs keep the post-build move: NSGo has no `miniprogram.subpackages` key.
- The editor has `PublishDestWeChatGame` (`wechat_minigame`) and `PublishDestDouyinGame` (`douyin_minigame`). A mini row's artifact is the release directory, its AppID comes from `minigame.appid.<platform>` falling back to `miniprogram.appid.<platform>` as `nsgo build` does, and `SetMiniProgramAppID` writes the key the row reads. The upload key is optional for all four mini destinations. A confirmed upload first runs `nsgo publish miniprogram -check` and only uploads when that passes. The upload passes `-desc` from the dialog's description field, validated as NSGo validates it (200 characters, one line). The row's preview switch runs `-preview <release dir>-preview.png` instead of the upload, reads the `file://` line `nsgo publish` prints, shows that image, and records no release. An upload's publish record hashes the release directory as the sorted list of its files' paths and SHA-256 digests (`artifactSHA256`).

## Alternatives considered

- **Keep moving subpackages after `nsgo build`**: no change to `nsgo.yaml`, and one code path for mini programs and mini games. NSGo checks the 4 MB main package during the build, so a game that only fits once split never reaches the move; the post-build move also would not declare the subpackages in NSGo's runtime map, so the game could not load them.
- **Ask the author to keep `minigame.subpackages` in `nsgo.yaml` by hand**: no temporary rewrite. It duplicates `game.yaml`'s delivery in a second file that drifts from it, and a project with several presets would need different lists per build.
- **Pass the subpackages to `nsgo build` through a flag or a generated config file**: avoids rewriting the author's file. `nsgo build` has no config-override flag at the pinned version, and the rewrite-and-restore path already exists for `include` / `exclude`.
- **Map `preload` from the delivery**: `project.AssetDelivery` has no preload concept and the runtime loads a subpackage the first time a file in it is read, so a `preload` field would be a new format decision with no caller; it is left unset.
- **Run `-check` only when the person asks for it**: one tool run fewer per upload. A failed allowlist or a logged-out tool would then show up as an upload failure with the build already sent; the check costs seconds and names the fix.

## Consequences

- A mini game whose resources fit only when split builds, and NSGo's own size check and runtime map see the same subpackages `caps` measure.
- `nsgo.yaml` is rewritten during `game release` and the editor's export. A crash between the rewrite and the restore leaves `minigame.subpackages` in the file; the next release overwrites it with the same list.
- `remote` groups are still removed after the build, so they count toward NSGo's main package check during it; a mini game that needs remote groups to fit must keep them out of `resources/` itself.
- Every uploaded mini game or mini program costs one extra `nsgo publish miniprogram -check` run.
- `nsgo publish miniprogram` at the pinned NSGo reads `miniprogram.appid` for mini game targets; the editor passes `NSGO_MINIPROGRAM_APP_ID` from `minigame.appid`, so the right AppID reaches the tool either way.
- This replaces the "preview not available" decision of [the AppID and preview fix](../bug-fix/2026-11-30-miniprogram-appid-and-preview.md) and the missing description of [the mini program preset default](../bug-fix/2026-11-30-miniprogram-preset-default-destination.md); their AppID and default-destination decisions still hold.

## Testing

`pkg/project/nsgo_minigame_test.go` round-trips `minigame.subpackages` and `minigame.appid` with comments kept. `pkg/tooling/assets/minigame_test.go` covers which targets NSGo lays out, the group-to-folder mapping, refused names, and that `ApplyLayout` leaves NSGo's layout and `game.json` alone while still removing remote groups. `internal/releaseplan/minigame_test.go` covers the rewrite-and-restore, disagreeing deliveries, and the release-copy layout. `internal/gamecli/release_minigame_test.go` reads `nsgo.yaml` while the stubbed `nsgo build` runs. `pkg/editor/minigame_publish_test.go` and `minigame_publish_internal_test.go` cover the destinations, the keyless check-then-upload, a failed check stopping the upload, the preview QR image, the arguments and environment, and the uploader against a stand-in `nsgo` on `PATH`. No real WeChat or Douyin upload or preview was run.
