### Added

- `pkg/online/liveops`: `NewMiniProgramAdDriver` wires `MiniGameAdHost` to NSGo's `miniprogram` ad APIs (WeChat and Douyin rewarded video, interstitial and banner ads), translating `miniprogram.HostError` no-fill code 1004 to `ErrAdNoFill` and unsupported APIs to `ErrAdUnavailable` (#1739).
- `pkg/online/liveops`: `ads.yaml` (`ads.v1.json`) now supports per-platform `units` maps (`wechat`, `douyin`, etc.) resolved from `AdsOptions.Platform`, `MiniGameAdHost.Platform` or `miniprogram.Current().Platform`, and banner geometry (`banner: {left, top, width}` as `AdBannerFrame`) passed through `AdBannerFrameHost` / `MiniGameBannerDriver` and overridable at runtime with `Ads.ShowBannerAt` (#1739).
