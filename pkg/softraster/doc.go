// Package softraster is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package softraster plays a recorded core.Drawing into an image.RGBA on the CPU, deterministically and without a window or GPU, so a command line or a test renders 2D frames the same way on every platform. It depends only on the standard library and github.com/nsgo-dev/nsgo/core, never on testing or the MCP server.
//
// It holds the two rasterizers NSGo Game uses, which support different operations and so draw some drawings differently:
//
//   - [Rasterize] and [RenderRGBA] draw MCP screenshots (mcp.RenderRGBA and mcp.RenderPNG) and store captures. They honor Clip and report the operations they skip.
//   - [RenderOps] draws test goldens (gametest.RenderOps). It adds round rectangles, ellipses, bitmap text, gradients, vertices, offscreen drawings, line dashes, shadows, every composite mode, and the ops shaded by programs that have a CPU version (sprite's color matrices and effects); [RenderOpsReport] counts the shaded ops it cannot draw.
package softraster
