### Added

- `game release`, export presets and the editor build NSGo's WeChat and Douyin mini game targets (`minigame_wechat`, `minigame_douyin`) as the experimental `minigame` platform, and a preset's `delivery.subpackages` reaches NSGo as `nsgo.yaml`'s `minigame.subpackages` during the build, so NSGo lays the subpackages out before it checks the 4 MB main package (#3078).
- The editor's Review uploads has WeChat and Douyin mini game destinations, runs `nsgo publish miniprogram -check` before uploading a mini game or mini program, takes an upload description (`-desc`), and can preview instead of upload, showing the QR code `nsgo publish miniprogram -preview` writes (#3078).

### Changed

- Mini program and mini game uploads upload the release directory `nsgo build` writes under `releases/`, which the preset's `delivery` now lays out too, and no longer require an upload key: without one, `nsgo publish` uses the vendor tool logged in on this machine (#3078).
