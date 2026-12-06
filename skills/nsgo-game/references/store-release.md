# Store Capture and Listing Copy

Use this workflow when preparing store screenshots, covers, and listing/review text for a game before running `go tool game release` or `go tool nsgo publish`.

## 1. Render store screenshots and covers from `store/capture.yaml`

Author `store/capture.yaml` (`version: 1`, unknown fields refused) listing each shot's `scene`, optional `.replay.yaml` `recording`, fixed-step `frame` or `time`, `output`, and target `sizes` (`app_store_iphone`, `app_store_ipad`, `google_play`, `google_play_feature`, `itch_cover`, `minigame_share`, or explicit `width`/`height`). A shot without `scene` is drawn by the game's own Go code: `game capture` refuses it, and a test renders it with `capturetest.AssertGalleryCover`, as a project template's `gallery`-tagged `gallery_test.go` does for its `gallery` cover (`UPDATE_GOLDEN=1 go tool nsgo test . -- -tags gallery -run '^TestGalleryCover$'`).

```sh
go tool game capture                     # render every shot to store/media and verify sizes
go tool game capture -shot title         # re-render a single shot after an art pass
go tool game capture -check              # verify existing PNGs without re-rendering
```

- Every shot renders deterministically through fixed-step movie mode (`gamedebug.RecordMovie`) and fails if any output PNG does not match its target dimensions or aspect ratio.
- A shot fails when its `frame`, `time` or `frames.end` comes after its recording's last step, or after its `StepFunc` returns `storecapture.ErrRunEnded`. A shot named `gallery` is a template's gallery cover (exactly one size: 1280x720, or 720x1280 for portrait), and a shot named `preview` is its hover clip frame sequence (`frames: {start, end, fps}`, at most 864x486 landscape or 486x864 portrait); both fail on blank frames.
- Covers must be at least `960x540` and within 5% of `16:9` (`1280x720` via `minigame_share` or explicit size).
- Point `store/<locale>/listing.yaml` media paths at the rendered PNGs (for example `../media/title-1290x2796.png`), or run `go tool game capture -out store/<locale>/screenshots`.

## 2. Draft listing and review copy strictly from project facts

Never fill store metadata or review forms from a fixed boilerplate template. Read the project's actual files first and derive every sentence from real facts in the repository:

1. **Inspect primary sources in the project:**
   - `game.yaml`: real game title (`name`, `window.title`), reverse-DNS `id`, `appVersion`, `display`, `input.actions` / `input.axes`, `assets`, and `export.presets`.
   - `*.touch.yaml` (if present): touch controls actually shipped on mobile.
   - `brief.yaml`, `README.md`, and `*.scene.yaml`: actual setting, core loop, levels/modes, and mechanics implemented in code.
   - `changelog.d/*.md` (and `CHANGELOG.md`): actual user-visible changes added or fixed in this release.
   - `nsgo.yaml` and Go imports (`go.mod` / `*.go`): actual network, leaderboard, cloud-save, ad, IAP, or analytics usage.

2. **Draft each required copy artifact from those facts:**
   - **One-line intro / short description**: describe what the player actually does in this game (<= 80 characters for Google Play `short_description`, <= 30 characters for App Store `subtitle`).
   - **How to play / controls**: list only controls that actually exist in `game.yaml`'s `input` bindings and `*.touch.yaml` (keys, gamepad buttons, touch buttons, and mouse/pointer actions).
   - **Version notes / release notes**: summarize the concrete bullets from `changelog.d/*.md` for this version (<= 500 characters for Google Play `release_notes.md`, <= 4000 characters for App Store).
   - **Content and compliance self-check** (as WeChat mini-game, App Store, and Google Play reviews ask for): state truthfully whether the game includes payments/IAP, ads, user-generated content, multiplayer chat, account login, or third-party data collection based on the project's actual imports, `game.yaml`, and `nsgo.yaml`.

## 3. Verify release readiness before publishing

```sh
go tool game release -dry-run
go tool nsgo publish -store all -dry-run
```

Confirm there are no store readiness warnings:
- `game.yaml`'s title is no longer a template default (`Starter Game`, `Platformer Game`, etc.).
- Every destination's listing media exists, matches `store/capture.yaml`, and is not a template placeholder.
- Character limits, locale codes, URLs, and media files pass `nsgo publish -store all -dry-run`.
