# Agent Note: game release shares its preset resource filter and caps size parser with outside tools

Status: implemented

## Problem

Tools that predict a mini game release's package layout ahead of `game release` (Kiln's `kiln assetgraph -platform wechat|douyin`) already reuse the exported `toolingassets.MeasureDir`, `LayoutWithOptions` and `MiniGameSubpackages`, but two rules sat behind unexported names (#4170). The preset's include/exclude filter over measured resources was `filterMeasuredResources` in `internal/releaseplan`, which no other module can import, and the byte-size parser behind `delivery.caps` was the unexported `parseByteSize` in `pkg/project`, reachable only through `AssetCaps.UnmarshalYAML`. Kiln re-implemented the filter on top of `project.MatchAssetFilter` and parsed sizes by building a YAML node, so a budget check could disagree with the release it predicts.

## Decision

- `toolingassets.FilterResources(groups, loose, preset project.Preset, pruned []string)` in `pkg/tooling/assets/layout.go` is the filter. It keeps a file when `resources/` + `File.Path` passes `project.MatchAssetFilter(preset.Include, preset.Exclude, …)` and is not in `pruned`, drops groups left empty, keeps group order and never modifies its inputs. `internal/releaseplan.planDeliveriesForPresets` calls it in place of the removed `filterMeasuredResources`, so there is one implementation.
- It takes the whole `project.Preset` rather than include and exclude slices, so a caller cannot swap the two `[]string` arguments, and the same value it already passes to `LayoutWithOptions` (`preset.Delivery`) feeds the filter. `pruned` stays a separate argument because it comes from the release options (`-prune-unused`, `-keep`), not from the preset; it is the plan's `PrunedAssets`.
- It lives in `pkg/tooling/assets` next to `MeasureDir`, whose output it filters, because `internal/releaseplan` cannot be imported from another module and that package already depends on `pkg/project`.
- `project.ParseByteSize(string) (int64, error)` parses one caps value written as text. It trims surrounding whitespace, wraps the text in an untagged scalar `yaml.Node` and hands it to `decodeCapBytes`, the function `AssetCaps.UnmarshalYAML` calls for `caps.main` and `caps.total`; it then refuses negative results, which the YAML path refuses later in `validateAssetDelivery`. `decodeCapBytes` switches on `Node.ShortTag()` instead of `Node.Tag`, which resolves an untagged plain scalar exactly as the YAML parser does and returns the same tag as before for every parsed node. The unit grammar itself moves to `parseUnitByteSize`.
- So `ParseByteSize` accepts exactly what caps accept, including YAML integer spellings (`0x10`, `1_000`, `+5`) and an empty value or null, which yield 0 and leave a cap unset as they do in `game.yaml`.

## Alternatives considered

- **`toolingassets.MeasureOptions{Include, Exclude}` honoured by `MeasureDir`**, the issue's second option: it would fold filtering into measuring, but the release measures `resources/` once and filters per preset, so it would still need the standalone filter, and pruned assets would need a third option. A function over `MeasureDir`'s output serves both callers with one pass.
- **`FilterResources(groups, loose, include, exclude, pruned []string)`**, the old internal signature: it is the smallest change, but three adjacent `[]string` parameters on a public API invite swapped arguments that still compile.
- **Exporting the old `parseByteSize` unchanged**: it handles only the unit-string form, while caps also accept YAML integers in hex, octal, binary, underscore and `+` spellings, null and empty; the acceptance asks for exactly what caps accept. Narrowing caps to the string grammar instead would refuse files that load today.

## Consequences

- Kiln and other tools can drop their copy of the filter and their YAML-node size parsing; a change to either rule in `game release` reaches them through the same function.
- `FilterResources` is part of the experimental `pkg/tooling/assets` API and `ParseByteSize` of `pkg/project`, so their signatures now carry compatibility weight.
- `ParseByteSize("")` returns 0 rather than an error, mirroring caps; a CLI that wants a required size must check for empty input itself.
- `TestFilterResourcesMatchesTheMiniGameReleasePlan` (`internal/releaseplan`) predicts a `minigame_wechat` preset's report with `MeasureDir`, `FilterResources` and `LayoutWithOptions` under include, exclude and `-prune-unused`, and requires it to equal the release plan's delivery report. `TestParseByteSizeAcceptsWhatDeliveryCapsAccept` (`pkg/project`) writes each of 31 values as `caps.main` and `caps.total` in `game.yaml` and requires `ParseByteSize` to agree on acceptance and value.
