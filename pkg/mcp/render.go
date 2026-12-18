//go:build !release

package mcp

import (
	"bytes"
	"fmt"
	"image"
	"image/png"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

// RenderPNG plays a recorded core.Drawing into a width by height pixel image over background and encodes it as PNG, with the software rasterizer game_screenshot uses when it draws a frame itself, so tools outside a running game, such as the editor's viewport_image, get the same picture on every platform and headless. Images and atlas sprites resolve against the drawing's own buffers, as the DrawOp.ImageIndex and DrawOp.SpriteStart indexes require. Zero background leaves the image transparent. It refuses a size that is not positive, exceeds 8192 pixels on a side or 4096 × 4096 pixels in all.
func RenderPNG(d *core.Drawing, width, height int, background core.Color) (RenderedPNG, error) {
	if err := checkScreenshotDims(width, height); err != nil {
		return RenderedPNG{}, err
	}
	if width <= 0 || height <= 0 {
		return RenderedPNG{}, fmt.Errorf("mcp: render size %dx%d must be positive", width, height)
	}
	img, skipped := softraster.Rasterize(d, width, height, background)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return RenderedPNG{}, fmt.Errorf("mcp: encode png: %w", err)
	}
	return RenderedPNG{PNG: buf.Bytes(), Width: width, Height: height, SkippedOps: skipped.Ops, SkippedImages: skipped.Images}, nil
}

// RenderRGBA plays a recorded core.Drawing into a width by height RGBA pixel image over background using the same software rasterizer as RenderPNG, softraster.Rasterize. A program that needs only the rasterizer can call softraster.RenderRGBA without linking the MCP server.
func RenderRGBA(d *core.Drawing, width, height int, background core.Color) (*image.RGBA, error) {
	if err := checkScreenshotDims(width, height); err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("mcp: render size %dx%d must be positive", width, height)
	}
	img, _ := softraster.Rasterize(d, width, height, background)
	return img, nil
}
