# Agent Note: A mini program preset defaults to its WeChat or Douyin destination

Status: implemented

## Problem

After [the AppID and preview fix](2026-11-30-miniprogram-appid-and-preview.md), the WeChat and Douyin rows of Review uploads (AppID from `nsgo.yaml`, "preview not available yet") were reachable only through `SetReleaseUploadDestination`, which no control on the Build and Release screen calls. `buildUploadItems` picked each row's destination with `DefaultPublishDestinationForPlatform(p.Platform)`. That function maps the targets `miniprogram_wechat` and `miniprogram_douyin`, but a preset's `Platform` is the platform name `miniprogram` (`project.Preset`, its schema enum), which fell through to the `default` branch and became itch.io with the target names as the track. A mini program build therefore offered an itch.io upload that `nsgo publish itch` cannot perform, and the tests only reached the mini program rows by calling `SetReleaseUploadDestination` first, so they never saw the default.

The same review left the version check loose: the preflight accepted any non-empty version without spaces or a leading dash, while #1931 requires `major.minor.patch`.

## Decision

- `defaultPublishDestinationForPreset(platform, resolvedTargets)` picks a row's default. For platform `miniprogram` it returns the destination of the first target among the preset's resolved targets (`expandPublishTargets`, which keeps the preset's order and expands a bare `miniprogram` in NSGo's order) that `DefaultPublishDestinationForPlatform` maps to WeChat or Douyin. A preset that lists no targets builds every mini program, WeChat first, so it defaults to WeChat. Every other preset keeps `DefaultPublishDestinationForPlatform(platform)`, so web and desktop presets stay on itch.io.
- `ValidateMiniProgramPreflight` requires the version to be three dot-separated runs of ASCII digits (`isMajorMinorPatch`), which also rules out the leading dash and whitespace the old check guarded against.
- The 200-character description check is not added: `ReleaseUploadRequest` carries no description and `nsgo publish miniprogram` has no flag for one yet (nsgo-dev/nsgo#2723), so there is nothing to check until that command defines where the description comes from.

## Alternatives considered

- **Map the bare `miniprogram` platform in `DefaultPublishDestinationForPlatform`**: one line, but the function sees only the platform, so a preset that lists only `miniprogram_douyin` would still default to WeChat and upload the Douyin package to the wrong vendor.
- **Pick from the preset's `Name` or features**: names and feature tags are free text with no mini program meaning; the targets are what NSGo builds, so they decide which vendor's package exists.
- **A destination picker in the Review uploads row**: lets a person correct the default, but it is a new control with its own design, and a correct default is still needed for the common single-vendor preset.

## Consequences

- A WeChat or Douyin mini program row shows its AppID or the missing `nsgo.yaml` key and the preview line as soon as Review uploads opens, and a mini program package is no longer offered to itch.io.
- A preset that builds both WeChat and Douyin gets one row, pointed at whichever the preset lists first; the other vendor is reached only through `SetReleaseUploadDestination`, because rows are keyed by platform.
- A preset whose targets are only `miniprogram_qq` or `miniprogram_alipay` still falls back to itch.io: #1931 leaves QQ and Alipay out of scope, and the manual-only row the editor has today is labelled for SteamPipe.
- A project whose `appVersion` is not `major.minor.patch` (for example `1.0.0-beta`) now fails the mini program preflight before the tool runs, naming the expected form.
- [Mini game targets and nsgo publish miniprogram in the editor](../feature/2026-12-04-minigame-targets-3078.md) later replaces the preview-unavailable line with a real preview and adds the upload description; the AppID source and default destination here still hold.

## Verification

`TestMiniProgramPresetDefaultsToItsDestination` opens Review uploads by pressing the Build and Release screen's button, without `SetReleaseUploadDestination`, for presets listing `miniprogram_wechat`, `miniprogram_douyin`, `miniprogram_qq` before `miniprogram_douyin`, and no targets, and finds the WeChat or Douyin row with its AppID and the preview-unavailable line while the web preset stays on itch.io; it fails on all four cases with the old mapping. `TestValidateMiniProgramPreflight` refuses two-part, four-part, prerelease, `v`-prefixed and empty-part versions.
