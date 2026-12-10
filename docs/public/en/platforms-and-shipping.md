---
title: From Build to Release
description: Check the targets, make the download small and publish the game.
group: Build & Release
order: 152
---

Check the project, then build it for one target:

```sh
go tool game check
go tool nsgo check
go tool nsgo build -target web
```

| Target | `-target` | Needs |
| --- | --- | --- |
| macOS | `macos` | |
| Windows | `windows` | |
| Linux | `linux` | |
| Web | `web` | |
| Android | `android_arm64` | |
| iOS | `ios` | A Mac with Xcode |

[Platform support](platforms.md) says which features each target has.

## Publish a release

1. Give the game its icon, version and store details ([Building and Shipping](shipping.md)).
2. Split the assets so the first screen loads fast ([Small downloads](small-downloads.md)).
3. Build every package in one run:

   ```sh
   go tool game release
   ```

4. Upload to the store: [Steam](steam.md), [Epic](epic.md), the app stores and web portals ([Building and Shipping](shipping.md)), or [mainland China](shipping-china.md).

## Read next

| Guide | What it covers |
| --- | --- |
| [Platform support](platforms.md) | What works on each target, and what is tested there. |
| [Building and Shipping](shipping.md) | Icons, signing, notarization and packages for every store. |
| [Small downloads and fast starts](small-downloads.md) | Split assets into groups so the first screen loads fast. |
| [Package Size Budgets](package-size-budgets.md) | Check web, Android and iOS builds against a size budget with `game size`. |
| [Performance](performance.md) | How fast the engine's hot paths are, and how that is measured. |
| [quality](quality.md) | Choose graphics settings from the device and the measured frame time. |
| [GC and Frame Allocations](gc-and-allocations.md) | Keep the garbage collector out of your frame budget. |
| [mempool](mempool.md) | Reuse objects so a running game allocates nothing. |
| [sessionstats](sessionstats.md) | Measure frame times and memory over a play session. |
| [Shipping on Steam](steam.md) | Set up app and depot IDs, build depots, upload and pass review. |
| [steamworks](steamworks.md) | Call the Steamworks API from Go: overlay, lobbies, input and Workshop. |
| [steam](steam-stats.md) | Store Steam stats and achievements. |
| [eos](epic.md) | Use Epic Online Services for sign-in, lobbies and achievements. |
| [Releasing in Mainland China](shipping-china.md) | Plan licenses, privacy consent and stores for mainland China. |
