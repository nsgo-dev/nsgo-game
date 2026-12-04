### Added

- `game release`, export presets and the editor build NSGo's WeChat and Douyin mini game targets (`minigame_wechat`, `minigame_douyin`) as the experimental `minigame` platform, and a preset's `delivery.subpackages` reaches NSGo as `nsgo.yaml`'s `minigame.subpackages` during the build, so NSGo lays the subpackages out before it checks the 4 MB main package (#3078).
- The editor's Review uploads has WeChat and Douyin mini game destinations, and its mini game and mini program rows send the upload description as `-desc`, preview on a phone through `nsgo publish miniprogram -preview` and check the upload IP through `-check`, which the mini program rows passed as flags `nsgo publish` does not have (#3078).

### Changed

- Mini program and mini game uploads upload the release directory `nsgo build` writes under `releases/`, which the preset's `delivery` now lays out too, and no longer require an upload key: without one, `nsgo publish` uses the vendor tool logged in on this machine (#3078).

### Fixed

- A mod's panel, and an editor script plugin's, can call the game and editor API from its JSX as it renders, and `modding.Manager.BindNode` gives a host that mounts a mod's node itself the same (#3078).
