package particles

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	_ "golang.org/x/image/webp"
)

const (
	defaultImageMaskAlphaThreshold = float32(0.5)
	maxImageMaskDimension          = 4096
	maxImageMaskPixels             = 4096 * 4096
	maxImageMaskBytes              = 32 << 20
	maxImageMaskPoints             = 262144
	maxShapePoints                 = 262144
)

// ImageMask returns a 2D emission shape baked from all pixels of img whose normalized alpha is at least alphaThreshold (0 defaults to 0.5).
// Baked pixel positions are centered around (0, 0) in local coordinates.
func ImageMask(img image.Image, alphaThreshold float32) Shape {
	return buildImageMaskShape("", img, alphaThreshold, false)
}

// ImageMaskOutline returns a 2D emission shape baked from the boundary pixels of img (opaque pixels with alpha >= alphaThreshold that lie on the image edge or have at least one 4-connected transparent neighbor).
// A zero alphaThreshold defaults to 0.5.
func ImageMaskOutline(img image.Image, alphaThreshold float32) Shape {
	return buildImageMaskShape("", img, alphaThreshold, true)
}

// ImageShape returns a 2D image emission shape carrying a serializable asset path, alpha threshold, and outline flag alongside optional baked points from img (when non-nil).
func ImageShape(path string, alphaThreshold float32, outline bool, img image.Image) Shape {
	return buildImageMaskShape(path, img, alphaThreshold, outline)
}

// ImageMaskFromFS reads and decodes a PNG, JPEG or WebP image from fsys at path and bakes its opaque (or outline) pixels into a deterministic 2D emission Shape.
func ImageMaskFromFS(fsys fs.FS, path string, alphaThreshold float32, outline bool) (Shape, error) {
	if fsys == nil {
		return Shape{}, loaderr.Errorf("shape.path", "pass a non-nil fs.FS", "particles: nil fs.FS")
	}
	if !validRelativeAssetPath(path) {
		return Shape{}, loaderr.Errorf("shape.path", "write a slash-separated relative path without . or .. elements", "particles: invalid image mask path %q", path)
	}
	if isBadFloat(alphaThreshold) || alphaThreshold < 0 || alphaThreshold > 1 {
		return Shape{}, loaderr.Errorf("shape.alphaThreshold", "set alphaThreshold to a finite number in [0, 1]", "particles: image mask alphaThreshold must be in [0, 1]")
	}
	data, err := decodeImageMaskFS(fsys, path, alphaThreshold, outline)
	if err != nil {
		return Shape{}, loaderr.Errorf("shape.path", "ensure the image exists as a valid PNG, JPEG or WebP within size limits", "%w", err)
	}
	return Shape{kind: shapeImage, image: data}, nil
}

func buildImageMaskShape(path string, img image.Image, alphaThreshold float32, outline bool) Shape {
	thresh := alphaThreshold
	if isBadFloat(thresh) || thresh < 0 {
		thresh = 0
	} else if thresh > 1 {
		thresh = 1
	}
	data := &shape2DImageData{
		path:           path,
		alphaThreshold: thresh,
		outline:        outline,
	}
	if img != nil {
		pts, outlinePts, w, h, subsampled, outlineSubsampled := bakeImageMask(img, thresh, outline)
		data.width = w
		data.height = h
		data.subsampled = subsampled
		data.outlineSubsampled = outlineSubsampled
		data.points = pts
		data.outlinePoints = outlinePts
	}
	return Shape{kind: shapeImage, image: data}
}

func validRelativeAssetPath(p string) bool {
	if p == "" || p == "." || strings.Contains(p, "\\") {
		return false
	}
	return fs.ValidPath(p)
}

func effectiveAlphaThreshold(alphaThreshold float32) float32 {
	if isBadFloat(alphaThreshold) || alphaThreshold <= 0 {
		return defaultImageMaskAlphaThreshold
	}
	if alphaThreshold > 1 {
		return 1
	}
	return alphaThreshold
}

func decodeImageMaskFS(fsys fs.FS, path string, alphaThreshold float32, outline bool) (*shape2DImageData, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("particles: open image mask %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, maxImageMaskBytes+1))
	if err != nil {
		return nil, fmt.Errorf("particles: read image mask %q: %w", path, err)
	}
	if len(raw) > maxImageMaskBytes {
		return nil, fmt.Errorf("particles: image mask %q exceeds maximum file size of %d bytes", path, maxImageMaskBytes)
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("particles: decode image mask header %q: %w", path, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("particles: image mask %q has empty dimensions %dx%d", path, cfg.Width, cfg.Height)
	}
	if cfg.Width > maxImageMaskDimension || cfg.Height > maxImageMaskDimension || int64(cfg.Width)*int64(cfg.Height) > maxImageMaskPixels {
		return nil, fmt.Errorf("particles: image mask %q dimensions %dx%d exceed maximum %dx%d", path, cfg.Width, cfg.Height, maxImageMaskDimension, maxImageMaskDimension)
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("particles: decode image mask %q: %w", path, err)
	}
	pts, outlinePts, w, h, subsampled, outlineSubsampled := bakeImageMask(img, alphaThreshold, outline)
	return &shape2DImageData{
		path:              path,
		alphaThreshold:    alphaThreshold,
		outline:           outline,
		width:             w,
		height:            h,
		subsampled:        subsampled,
		outlineSubsampled: outlineSubsampled,
		points:            pts,
		outlinePoints:     outlinePts,
	}, nil
}

func computeOutlineMask(opaque []bool, w, h int) ([]bool, int) {
	match := make([]bool, w*h)
	matchCount := 0
	for py := range h {
		row := py * w
		for px := range w {
			if !opaque[row+px] {
				continue
			}
			if px == 0 || px == w-1 || py == 0 || py == h-1 ||
				!opaque[row+px-1] || !opaque[row+px+1] ||
				!opaque[(py-1)*w+px] || !opaque[(py+1)*w+px] {
				match[row+px] = true
				matchCount++
			}
		}
	}
	return match, matchCount
}

func collectMaskPoints(match []bool, matchCount, w, h int, halfW, halfH float32) ([]math2d.Vec2, bool) {
	if matchCount <= 0 {
		return nil, false
	}
	if matchCount <= maxImageMaskPoints {
		pts := make([]math2d.Vec2, 0, matchCount)
		for py := range h {
			row := py * w
			y := float32(py) + 0.5 - halfH
			for px := range w {
				if match[row+px] {
					pts = append(pts, math2d.Vec2{X: float32(px) + 0.5 - halfW, Y: y})
				}
			}
		}
		return pts, false
	}

	// Deterministic uniform stride subsampling in int64 so 32-bit/wasm builds cannot overflow.
	pts := make([]math2d.Vec2, 0, maxImageMaskPoints)
	nextKeep := int64(0)
	seen := int64(0)
	total := int64(matchCount)
	limit := int64(maxImageMaskPoints)
	for py := range h {
		row := py * w
		y := float32(py) + 0.5 - halfH
		for px := range w {
			if !match[row+px] {
				continue
			}
			if seen == (nextKeep*total)/limit {
				pts = append(pts, math2d.Vec2{X: float32(px) + 0.5 - halfW, Y: y})
				nextKeep++
				if nextKeep >= limit {
					return pts, true
				}
			}
			seen++
		}
	}
	return pts, true
}

func bakeImageMask(img image.Image, alphaThreshold float32, outline bool) (pts, outlinePts []math2d.Vec2, width, height int, subsampled, outlineSubsampled bool) {
	if img == nil {
		return nil, nil, 0, 0, false, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > maxImageMaskDimension || h > maxImageMaskDimension || int64(w)*int64(h) > maxImageMaskPixels {
		return nil, nil, 0, 0, false, false
	}

	thresh := effectiveAlphaThreshold(alphaThreshold)
	// Convert normalized threshold in (0, 1] to exact 16-bit alpha cutoff in [0, 65535].
	// For 8-bit images where RGBA() returns a8*257, float32(a)/65535 == float32(a8)/255.
	opaque := make([]bool, w*h)
	opaqueCount := 0
	for py := range h {
		row := py * w
		iy := b.Min.Y + py
		for px := range w {
			_, _, _, a := img.At(b.Min.X+px, iy).RGBA()
			if float32(a)/65535.0 >= thresh {
				opaque[row+px] = true
				opaqueCount++
			}
		}
	}
	if opaqueCount == 0 {
		return nil, nil, w, h, false, false
	}

	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5

	if outline {
		outlineMask, outlineCount := computeOutlineMask(opaque, w, h)
		pts, subsampled = collectMaskPoints(outlineMask, outlineCount, w, h, halfW, halfH)
		return pts, nil, w, h, subsampled, false
	}

	pts, subsampled = collectMaskPoints(opaque, opaqueCount, w, h, halfW, halfH)
	if subsampled {
		// Cache genuine outline pixels while the full opaque grid is still available so
		// Shape.Outline() never silently falls back to subsampled interior pixels.
		outlineMask, outlineCount := computeOutlineMask(opaque, w, h)
		outlinePts, outlineSubsampled = collectMaskPoints(outlineMask, outlineCount, w, h, halfW, halfH)
	}
	return pts, outlinePts, w, h, subsampled, outlineSubsampled
}

func filterOutlinePoints(pts []math2d.Vec2, w, h int) []math2d.Vec2 {
	if len(pts) == 0 || w <= 0 || h <= 0 || int64(w)*int64(h) > maxImageMaskPixels {
		return pts
	}
	halfW := float64(w) * 0.5
	halfH := float64(h) * 0.5
	grid := make([]bool, w*h)
	for _, p := range pts {
		px := int(math.Floor(float64(p.X) + halfW))
		py := int(math.Floor(float64(p.Y) + halfH))
		if px >= 0 && px < w && py >= 0 && py < h {
			grid[py*w+px] = true
		}
	}
	out := make([]math2d.Vec2, 0, len(pts))
	for _, p := range pts {
		px := int(math.Floor(float64(p.X) + halfW))
		py := int(math.Floor(float64(p.Y) + halfH))
		if px < 0 || px >= w || py < 0 || py >= h {
			continue
		}
		if px == 0 || px == w-1 || py == 0 || py == h-1 ||
			!grid[py*w+px-1] || !grid[py*w+px+1] ||
			!grid[(py-1)*w+px] || !grid[(py+1)*w+px] {
			out = append(out, p)
		}
	}
	return out
}

// ResolveImageMasks decodes and bakes any 2D image mask shapes in c (and its nested sub-emitters) using fsys.
// Errors are *loaderr.Error values naming the failing shape.path field.
func (c *Config) ResolveImageMasks(fsys fs.FS) error {
	if c == nil {
		return nil
	}
	return c.resolveImageMasks(fsys, 0, "")
}

func (c *Config) resolveImageMasks(fsys fs.FS, depth int, at string) error {
	if depth > maxSubEmitterDepth {
		return nil
	}
	if c.Shape.kind == shapeImage {
		pathField := loaderr.Join(at, "shape", "path")
		if c.Shape.image == nil {
			return loaderr.Errorf(pathField, "write a slash-separated relative path without . or .. elements", "particles: invalid image mask path")
		}
		alreadyBakedInMemory := len(c.Shape.image.points) > 0 || (c.Shape.image.path == "" && c.Shape.image.width > 0 && c.Shape.image.height > 0)
		if !alreadyBakedInMemory {
			if !validRelativeAssetPath(c.Shape.image.path) {
				return loaderr.Errorf(pathField, "write a slash-separated relative path without . or .. elements", "particles: invalid image mask path")
			}
			if fsys == nil {
				return loaderr.Errorf(pathField, "pass a non-nil fs.FS to resolve image mask", "particles: nil fs.FS")
			}
			baked, err := decodeImageMaskFS(fsys, c.Shape.image.path, c.Shape.image.alphaThreshold, c.Shape.image.outline)
			if err != nil {
				return loaderr.Errorf(pathField, "ensure the image exists as a valid PNG, JPEG or WebP within size limits", "%w", err)
			}
			c.Shape.image = baked
		}
	}
	for i := range c.SubEmitters {
		if err := c.SubEmitters[i].Config.resolveImageMasks(fsys, depth+1, loaderr.Join(at, "subEmitters", i, "config")); err != nil {
			return err
		}
	}
	return nil
}
