# Agent Note: Keep the Asset Drawer's controls mounted while thumbnails and live previews finish

Status: implemented

## Problem

Thumbnails finish on `thumbcache` workers and live previews on the live preview worker, and both post `notify` to the UI goroutine (see [editor-asset-drawer-thumbs](../feature/2026-12-21-editor-asset-drawer-thumbs.md)). `assetDrawerRailKey` included `thumbReadyRev`, so every finished thumbnail changed the key that `newAssetSnapMemo`, the inspector key and the preview key compare, and each `core.Dynamic` reading them (the left rail's folders and SHOW ONLY filters, the card grid, the footer and the whole inspector) built its views again. A finished live frame also bumped `previewRev`, rebuilding the preview's play button and its turntable, orbit and particle scrub controls. A rebuilt view is a new view: a press whose down and up straddle a finished thumbnail or frame lands on a view that no longer exists and is lost. `nsgotest` settles what the workers posted between the events of one press, so `TestAssetDrawerUnusedAndMissingMatchRefsExactly` and `TestAssetDrawerFoldersKindsFiltersEmptyStatesAndPreviews` failed 13 of 40 runs on a different press each time (a filter, a folder, Ask the agent), `TestAssetDrawerKindTabsLivePreviewsAnd3DDrop` lost a particle scrub press, and a user clicking while a project's thumbnails stream in or a preview renders loses the same clicks.

Separately, `thumbcache.Service.workerLoop` and `livePreviewWorkerLoop` marked a job idle before reporting it, so `Wait`, `WaitAssetThumbnails` and `WaitAssetLivePreview` could return before the finished result had been posted, and a test's `Settle` right after them could miss it.

## Decision

- `assetDrawerRailKey` versions the catalog's structure only and leaves `thumbReadyRev` out, so the rail, grid, footer and inspector rebuild for what they list, not for pictures arriving.
- `newAssetThumbRevMemo` follows `thumbReadyRev`. Each card holds a `newAssetDrawerItemMemo` that looks its asset up in the patched catalog (`Editor.assetDrawerItem`, a binary search over the path-sorted `cachedAll`) and changes only when `sameAssetDrawerThumb` sees a different picture, dimensions, meta or clip count. The card's canvas (`assetThumbnailCanvas` takes a function), its meta text (`ContentFunc`), its label (`LabelFunc`) and its drag payload (`Data`) read that memo, so a card redraws in place.
- The inspector's content follows the selected asset through `selMemo`, which compares the structural key and the selected item's thumbnail fields: it rebuilds once when the selected asset's own thumbnail finishes, which may bring its slice clips and dimensions, and never for other assets.
- A finished live frame bumps only `readyRev`. The preview box splits into an image layer keyed by the full preview key and an overlay (missing and font marks, dimensions, play button) keyed, like `previewControls`, by `previewControlsKeyMemo`, the preview key without `livePreviewRev`.
- Both workers report a finished job (`OnReady`, or the live frame's `readyRev` and post) before they drop it from flight, so the waits return only once the result has been posted. `thumbcache.Config.OnReady` therefore must not call `Wait`.
- `TestAssetDrawerThumbnailsKeepControlsMounted` records the view IDs of a folder row, a filter row, two cards and the preview box, lets the real thumbnails finish, reports one more as the service does, and requires the same IDs plus the updated card label and inspector dimensions; it then reports a live frame and requires the same play button. It fails on every run against the old keys.

## Alternatives considered

- **Wait for thumbnails in the flaky tests (`WaitAssetThumbnails` before each press)**: makes the tests pass, as `TestAssetDrawerDragAndFrameTicksAvoidRemountAndDiskIO` already does, but leaves the dropped clicks in the editor, and the wait itself returned early.
- **Keep `thumbReadyRev` in the key and compare snapshots by content**: the grid would still rebuild once per visible thumbnail while a project opens, which is exactly when users click cards, so per-card memos are needed anyway.
- **Rebuild the inspector only through its preview canvas**: the selected asset's thumbnail can add slice clips from its import sidecar, which change the controls, so the panel rebuilds for that one event.

## Consequences

- Presses on the drawer's rail, grid, footer and inspector no longer depend on whether a thumbnail or live frame finished mid-press.
- A finished thumbnail recomputes one small memo per mounted card (a binary search) instead of rebuilding the grid; a finished live frame rebuilds only the preview's canvas.
- Clip and particle playback still bump `previewRev` on every tick and rebuild `previewControls`, so a press on those controls during playback can still be lost.
