### Added

- `game/softraster`: a package that holds the deterministic CPU rasterizers behind `mcp.RenderRGBA`/`mcp.RenderPNG` (`softraster.Rasterize`, `softraster.RenderRGBA`) and `gametest.RenderOps` (`softraster.RenderOps`), so a production program renders 2D frames without linking the `testing` package or the MCP server; `mcp` and `gametest` call it and draw the same pixels as before (#3655).
- `game/sceneformat`: `SceneDoc.Has3D` reports whether a scene needs the 3D path, and `RenderBuilt` renders a built 2D scene fitted and centered over its background color, as store captures do (#3655).
