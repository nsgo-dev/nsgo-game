# Agent Note: Store capture plans

Status: implemented

## Problem

Store screenshots and covers were captured ad hoc: nothing recorded which scene, input recording and frame made each image or which sizes each store needs, so the set could not be rebuilt after an art pass, a wrongly sized or missing image was found only when a store refused it, and nothing warned before publishing when listing media were missing or placeholders or when `game.yaml` still had a template default title (#1933).

## Decision

`pkg/tooling/storecapture` owns the plan format (`store/capture.yaml`: `version: 1`, unknown fields refused, a single YAML document, and a decode/encode round trip that keeps the bytes), deterministic rendering (`Render`), validation (`Check`, `ValidateCover`), and the shared runner (`Run`).

Each shot names a scene, an optional `.replay.yaml` recording, at most one of a fixed-step `frame` or `time`, an `output` name and its `sizes`, each a named preset (`app_store_iphone` 1290x2796, `app_store_ipad` 2064x2752, `google_play` 1920x1080, `google_play_feature` 1024x500, `itch_cover` 630x500, `minigame_share` 1280x720) or an explicit width and height, never both. A shot's image at a size is `<output>-<width>x<height>.png` under the media directory (`store/media` by default), so every file name is derived from the plan and two images writing the same file are refused. Scene, recording and output paths are slash-separated and must stay inside the project or the media directory.

`storecapture.Render(ctx, plan, out, opts...)` builds each shot's `.scene.yaml` via `sceneformat.Build` (with an in-memory `ImageResolver` over the project root so on-disk PNGs/JPEGs rasterize cleanly), loads any optional `.replay.yaml` into `replay.NewPlayer`, advances a paused `game.Loop` through `gamedebug.StartMovie` (choosing `stepsPerFrame = gcd(rate, targetSteps)` so multi-step shots advance exact fixed updates without rasterizing intermediate frames), rasterizes every target size via `mcp.RenderPNG`, and refuses any PNG whose dimensions or aspect ratio do not match the requested target before writing to disk. `ValidateCover` enforces the 960x540 minimum and <= 5% deviation from 16:9 for covers.

`storecapture.Run` is the single shared code path called by both `go tool game capture` (supporting `-plan`, `-shot`, `-out`, and `-check` for check-only verification) and the editor's Build and Release screen **Capture store media** action (`Editor.CaptureStoreMedia` and `RunBuildReadinessAction(..., "store_media")`).

`internal/releaseplan.CheckStoreReadiness` provides shared store readiness warnings for both `go tool game release` and the editor's Build and Release screen (`BuildReleaseSnapshot.StoreWarnings` and `EvaluateReadiness`): it warns when `game.yaml`'s title is still a template default (unless `origin.keep` includes `name`), when `store/capture.yaml` or `store/<locale>/listing.yaml` media are missing or fail size checks, when listing media under `store/media` do not match the plan, or when an image is still a template placeholder (matched by filename, embedded `pkg/placeholder` digest, or PNG `tEXt` placeholder marker).

## Alternatives considered

- Rendering synthetic gradient placeholders from shot metadata (an earlier prototype) was rejected because it wrote fake images under real store paths that could be uploaded by mistake; real rendering runs the actual scene and optional replay through `gamedebug.RecordMovie` and `mcp.RenderPNG`.
- Having `EvaluateReadiness` always append a `store_media` warning even for minimal projects with no `store/` directory would break existing per-platform iOS readiness tests that assert the exact 6 iOS checklist items; instead, `EvaluateReadiness` appends `store_title` whenever a template default title is set and `store_media` whenever `store/capture.yaml` or `store/listing.yaml` is present with issues, while `CheckStoreReadiness` (used by `game release` and `BuildReleaseSnapshot.StoreWarnings`) always warns when store media are missing altogether.
- Checking solid-color images as template placeholders was rejected because minimal scenes or test fixtures can legitimately be uniform; placeholder detection checks explicit placeholder filenames, embedded `pkg/placeholder` PNG SHA-256 digests, and PNG `tEXt` placeholder chunks.

## Consequences

- Benefits: store screenshots and covers are reproducible, diffable build outputs rendered from scenes and recordings through one shared CLI/editor code path; size/aspect-ratio mismatches fail at capture time; missing/placeholder listing media and template default titles surface before publishing in both `game release` and the Build and Release screen; `skills/nsgo-game/references/store-release.md` guides agents to draft listing and review copy strictly from `game.yaml`, input bindings, and `changelog.d`.
- Costs: default software rasterization (`sceneformat.RenderBuilt` over `softraster.RenderRGBA`, the rasterizer behind `mcp.RenderPNG`) renders 2D scenes and in-memory images headlessly across all platforms, while custom game code or 3D GPU views that are not represented purely in `.scene.yaml` supply `WithCapture` / `WithStepFunc` hooks.
