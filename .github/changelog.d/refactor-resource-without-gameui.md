### Added

- `gameui/gamewidget`: every `gameui` type and function except `GuardQuit`, `QuitConfirmation` and `TitleBarDragRegion`, in a package that imports neither NSGo's `desktop` nor its `ui` package (#3670).

### Changed

- `resource` and `animclip` import `gameui/gamewidget` instead of `gameui`, so a program that uses `resource`, `animclip`, `sceneformat` or `scenemodel`, such as a headless scene renderer, no longer links NSGo's `desktop` and `ui` packages; a test checks this with `go list -deps` on every target (#3670).
- `gameui`: its types are now aliases of the `gameui/gamewidget` types of the same name, and its functions call them, so code that uses `gameui` compiles unchanged and `gameui.Theme` and `gamewidget.Theme` are one type. Reflection reports the new package: `%T` prints `gamewidget.Theme` and `reflect.Type.PkgPath` returns `github.com/nsgo-dev/game/pkg/gameui/gamewidget`. The API report lists every signature that names a moved type as changed, in `gameui`, `resource`, `animclip`, `editor`, `editor/editorcmd`, `mcp/mcpui`, `rhythm` and `tooling/assetcheck`; none of them changes for source code (#3670).
