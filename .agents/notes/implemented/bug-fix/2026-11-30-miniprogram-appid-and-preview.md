# Agent Note: Mini program AppID from nsgo.yaml and no invented preview URL

Status: implemented

## Problem

[Mini-program publishing destinations](../feature/2026-11-28-miniprogram-publish-destinations.md) (#1979, part of #1931) had two defects. The upload preflight used `ReleaseUploadItem.CredentialAccount` as the AppID. That field is the keychain entry's display label: it is held only in the editor's memory, so it is gone after a restart, and without an account it falls back to the literal "stored in system keychain", whose spaces fail the AppID check, so every such upload failed. And `MiniProgramPreviewURL` / `EncodeMiniProgramPreviewQR` encoded `https://mini-preview.nsgo.dev/<provider>/<appid>?version=…`, a host that serves nothing, while #1931 asks for the QR image the vendor's developer tool returns.

## Decision

- The AppID is project data, not a credential. It lives in `nsgo.yaml` under `miniprogram.appid.<platform>` (`wechat`, `douyin`), the key NSGo already reads to write the developer tool's `project.config.json` when it builds a `miniprogram_*` target, so the build and the upload use the same AppID. `releaseplan.NSGoSettings.MiniProgramAppID` parses it; `ReleaseUploadItem.AppID` and `ReleaseUploadRequest.AppID` carry it; the preflight and `NSGO_MINIPROGRAM_APP_ID` use it and never `CredentialAccount`.
- `ValidateMiniProgramAppID` requires the provider's prefix (`wx` for WeChat, `tt` for Douyin) followed by ASCII letters and digits, at most 32 bytes. Both vendors issue 18-character IDs, but the check does not pin the length or a hex alphabet (WeChat's own documentation example `wxd678efh567hg6787` is not hex); the vendor tool rejects a wrong but well-formed ID.
- `SetMiniProgramAppID` validates and writes the AppID with `project.SetNSGoMiniProgramAppID`, which edits the YAML node tree like `SyncNSGo` so every other key and comment survives. For a mini program destination, `StorePublishCredential` treats a non-empty account as the AppID and saves it before the keychain write, so an invalid AppID saves nothing. The upload key stays only in the system keychain.
- There is no phone preview yet. The editor's tool integration is `nsgo publish`, which has no mini game command (nsgo-dev/nsgo#2723), so nothing can produce the vendor's QR image. The preview functions are removed, and each mini program row in Review uploads says the preview is not available and why. The editor never encodes a preview URL of its own.

## Alternatives considered

- **Persist the account label in editor settings and keep using it as the AppID**: fixes the restart, but leaves a second copy of an ID NSGo already reads from `nsgo.yaml` for the build, and the two can disagree, producing a package for one app uploaded under another.
- **A new `game.yaml` field**: game.yaml owns fields it syncs into nsgo.yaml, but the AppID is NSGo's own setting and the editor has nothing to add to it; a second owner would need sync and conflict rules for no gain.
- **Drive the vendor CLIs directly from the editor** (WeChat devtools `cli preview --qr-format image`, Douyin's tool): #1931 places vendor tool driving in `nsgo publish` (Go only, no Node `miniprogram-ci`), and doing it in the editor would duplicate the IPv4-first, timeout and key-redaction work #2723 specifies.
- **Keep the local QR with a clearer label**: a QR that resolves to nothing is worse than no QR, because a person scanning it learns nothing about why the preview failed.

## Consequences

- The AppID survives restarts and is reviewable in `nsgo.yaml`; a credential saved without an account no longer breaks the upload. Saving the AppID from the key form writes a project file, which the form's "never written to project files" line does not cover; the account placeholder for WeChat and Douyin says the AppID goes to `nsgo.yaml`.
- `MiniProgramPreviewURL` and `EncodeMiniProgramPreviewQR` are removed from the experimental `editor` package. The preview returns as the vendor's QR image through the uploader seam in [mini game phone preview, upload IP check and rejected-key mark](../feature/2026-12-03-minigame-preview-ip-check-key.md), which also adds the description check.
- Still open from the same review: the source-IP allowlist inputs are never set, and the 200-character description check is not implemented. The itch.io default of a `miniprogram` preset and the `major.minor.patch` check are fixed in [a mini program preset defaults to its WeChat or Douyin destination](2026-11-30-miniprogram-preset-default-destination.md).
- [Mini game targets and nsgo publish miniprogram in the editor](../feature/2026-12-04-minigame-targets-3078.md) later replaces the preview-unavailable line with a real preview and adds the upload description; the AppID source and default destination here still hold.

## Verification

`TestMiniProgramAppIDComesFromNSGoYAMLNotTheKeychainLabel` uploads with a credential saved without an account and checks the request's AppID, then opens a new editor on the same project and finds the AppID again. `TestMiniProgramAppIDSavedToNSGoYAMLKeyToKeychain` covers the missing-AppID row and preflight error, the preview-unavailable row, refusal of the keychain label as an AppID without saving the key, and the nsgo.yaml write with comments kept and no key bytes. `TestSetNSGoMiniProgramAppIDKeepsTheRest` and `TestReadNSGoSettingsMiniProgramAppID` cover the file edit and parse.
