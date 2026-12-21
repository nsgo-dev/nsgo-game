# Agent Note: Keep the Asset Drawer's controls mounted while thumbnails finish

Status: implemented

## Problem

Thumbnails finish on `thumbcache` workers and post `notify` to the UI goroutine (see [editor-asset-drawer-thumbs](../feature/2026-12-21-editor-asset-drawer-thumbs.md)). `assetDrawerRailKey` included `thumbReadyRev`, so every finished thumbnail changed the key that `newAssetSnapMemo`, the inspector key and the preview key compare, and each `core.Dynamic` reading them (the left rail's folders and SHOW ONLY filters, the card grid, the footer and the whole inspector) built its views again. A rebuilt view is a new view: a press whose down and up straddle a finished thumbnail lands on a view that no longer exists and is lost. `nsgotest` settles what the workers posted between the events of one press, so `TestAssetDrawerUnusedAndMissingMatchRefsExactly` and `TestAssetDrawerFoldersKindsFiltersEmptyStatesAndPreviews` failed in about a third of runs on a different press each time (a filter, a folder, Ask the agent), and a user clicking while a project's thumbnails stream in loses the same clicks.

## Decision

- `assetDrawerRailKey` versions the catalog's structure only and leaves `thumbReadyRev` out, so the rail, grid, footer and inspector rebuild for what they list, not for pictures arriving.
- `newAssetThumbRevMemo` follows `thumbReadyRev`. Each card holds a `newAssetDrawerItemMemo` that looks its asset up in the patched catalog (`Editor.assetDrawerItem`, a binary search over the path-sorted `cachedAll`) and changes only when `sameAssetDrawerThumb` sees a different picture, dimensions, meta or clip count. The card's canvas (`assetThumbnailCanvas` now takes a function), its meta text (`ContentFunc`), its label (`LabelFunc`) and its drag payload (`Data`) read that memo, so a card redraws in place.
- The inspector's content follows the selected asset through `selMemo`, which compares the structural key and the selected item's thumbnail fields: it rebuilds once when the selected asset's own thumbnail finishes, which may bring its slice clips and dimensions, and never for other assets.
- `TestAssetDrawerThumbnailsKeepControlsMounted` records the view IDs of a folder row, a filter row, two cards and the preview box, lets the real thumbnails finish, reports one more finishing as the service does, and requires the same IDs plus the updated card label and inspector dimensions. It fails on every run against the old key.

## Alternatives considered

- **Wait for thumbnails in the flaky tests (`WaitAssetThumbnails` before each press)**: makes the tests pass, as `TestAssetDrawerDragAndFrameTicksAvoidRemountAndDiskIO` already does, but leaves the dropped clicks in the editor.
- **Keep `thumbReadyRev` in the key and compare snapshots by content**: the grid would still rebuild once per visible thumbnail while a project opens, which is exactly when users click cards, so per-card memos are needed anyway.
- **Rebuild the inspector only through its preview canvas**: the selected asset's thumbnail can add slice clips from its import sidecar, which change the controls, so the panel rebuilds for that one event.

## Consequences

- Presses on the drawer's rail, grid, footer and inspector no longer depend on whether a thumbnail finished mid-press; the two tests pass 30 of 30 runs each (13 of 40 runs failed before).
- A finished thumbnail recomputes one small memo per mounted card (a binary search) instead of rebuilding the grid.
- The same remount pattern remains for live previews: a finished live frame bumps `previewRev`, which rebuilds `previewControls` and the preview box with its play button, so presses there can still be lost while a model, material or particle preview renders.
