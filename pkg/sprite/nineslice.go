package sprite

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// Insets are the margins kept unscaled around the edges of a nine-slice frame, in the frame's points.
type Insets struct {
	Left, Top, Right, Bottom float32
}

// StretchMode controls how NineSlice fills an edge strip or center span along one axis.
type StretchMode uint8

const (
	// StretchModeStretch stretches the source span once to fill the destination span.
	StretchModeStretch StretchMode = iota
	// StretchModeTile repeats the source span at its natural size, cropping the trailing tile to fit.
	StretchModeTile
	// StretchModeTileFit repeats the source span an integer number of times (max(1, round(dest / src))),
	// stretching each repeated tile evenly so the destination span fills without mid-tile clipping.
	StretchModeTileFit
)

// String returns "stretch", "tile", or "tile_fit".
func (m StretchMode) String() string {
	switch m {
	case StretchModeTile:
		return "tile"
	case StretchModeTileFit:
		return "tile_fit"
	default:
		return "stretch"
	}
}

// maxNineSliceTotalTiles bounds the tiles one cell emits so a degenerate source span cannot hang or exhaust memory; at 256×256 it still covers a 16-point tile across a 4K panel.
const (
	maxNineSliceTilesPerAxis = 4096
	maxNineSliceTotalTiles   = 1 << 16
)

// NineSlice draws a frame into any rectangle while keeping its four corners unscaled and filling its edges and center according to HorizontalStretch and VerticalStretch.
//
// For backward compatibility with zero-value struct literals, Alpha == 0 draws at full opacity unless explicitly set with SetAlpha(0), and the zero Tint draws untinted.
type NineSlice struct {
	// Image is the packed image that holds Frame.
	Image core.ImageSource
	// Frame is the part of Image to slice.
	Frame Frame
	// Insets are the margins on each side of Frame that stay unscaled.
	Insets Insets
	// TileCenter repeats the center region at its natural size instead of stretching it when HorizontalStretch or VerticalStretch is StretchModeStretch.
	TileCenter bool
	// HorizontalStretch controls how horizontal edges (top/bottom) and the center fill horizontally.
	HorizontalStretch StretchMode
	// VerticalStretch controls how vertical edges (left/right) and the center fill vertically.
	VerticalStretch StretchMode
	// HideCenter omits the center cell (row 1, col 1) when true, drawing only the border corners and edges.
	HideCenter bool
	// Alpha is the nine-slice's opacity in [0, 1]. A zero value draws at full opacity for backward compatibility unless set explicitly with SetAlpha(0); negative or non-finite values draw nothing.
	Alpha float32
	// Tint multiplies each pixel's sRGB and alpha channels before compositing, matching Sprite.Tint. Zero and opaque white leave pixels unchanged; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Blend is how the nine-slice composites with existing pixels, matching Sprite.Blend; zero is CompositeSourceOver.
	Blend core.CompositeOp

	alphaSet bool
}

// SetAlpha sets the nine-slice's opacity explicitly and returns n, allowing SetAlpha(0) to hide the nine-slice instead of falling back to the backward-compatible default of 1.
func (n *NineSlice) SetAlpha(alpha float32) *NineSlice {
	if n == nil {
		return nil
	}
	n.Alpha = alpha
	n.alphaSet = true
	return n
}

// EffectiveAlpha returns the resolved opacity in [0, 1], treating an unset zero Alpha as 1 and negative or non-finite values as 0.
func (n *NineSlice) EffectiveAlpha() float32 {
	if n == nil || !finite(n.Alpha) {
		return 0
	}
	if n.alphaSet {
		if n.Alpha <= 0 {
			return 0
		}
		if n.Alpha >= 1 {
			return 1
		}
		return n.Alpha
	}
	if n.Alpha == 0 || n.Alpha >= 1 {
		return 1
	}
	if n.Alpha < 0 {
		return 0
	}
	return n.Alpha
}

// Draw draws the nine-slice into d across the rectangle x, y, width, height, skipping any slice whose source or target dimension is zero. It slices a Rotated frame upright and a Mesh frame's whole rectangle.
//
// When width is smaller than Left+Right or height is smaller than Top+Bottom, the margins shrink proportionally to fit and the middle spans are omitted.
func (n *NineSlice) Draw(d *core.Drawing, x, y, width, height float32) {
	if n == nil || d == nil || n.Image.Empty() {
		return
	}
	f := n.Frame
	if !finite(x) || !finite(y) || !finite(width) || !finite(height) ||
		!finite(f.X) || !finite(f.Y) || !finite(f.W) || !finite(f.H) ||
		!finite(n.Insets.Left) || !finite(n.Insets.Top) || !finite(n.Insets.Right) || !finite(n.Insets.Bottom) {
		return
	}
	if !(f.W > 0) || !(f.H > 0) || !(width > 0) || !(height > 0) {
		return
	}
	alpha := n.EffectiveAlpha()
	if !(alpha > 0) {
		return
	}
	tinted := n.Tint != 0 && n.Tint != untinted
	if tinted && n.Tint&0xff == 0 {
		return
	}
	blended := n.Blend != core.CompositeSourceOver
	faded := alpha < 1
	saved := faded || blended

	sl, sr, scw := splitSpan(n.Insets.Left, n.Insets.Right, f.W)
	st, sb, sch := splitSpan(n.Insets.Top, n.Insets.Bottom, f.H)

	dl, dr, dcw := splitSpan(sl, sr, width)
	dt, db, dch := splitSpan(st, sb, height)

	sx := [3]float32{f.X, f.X + sl, f.X + f.W - sr}
	sw := [3]float32{sl, scw, sr}
	dx := [3]float32{x, x + dl, x + width - dr}
	dw := [3]float32{dl, dcw, dr}

	sy := [3]float32{f.Y, f.Y + st, f.Y + f.H - sb}
	sh := [3]float32{st, sch, sb}
	dy := [3]float32{y, y + dt, y + height - db}
	dh := [3]float32{dt, dch, db}

	if saved {
		d.Save()
		if blended {
			d.SetComposite(n.Blend)
		}
		if faded {
			d.SetAlpha(alpha)
		}
	}

	for row := range 3 {
		if !(sh[row] > 0) || !(dh[row] > 0) {
			continue
		}
		for col := range 3 {
			if !(sw[col] > 0) || !(dw[col] > 0) {
				continue
			}
			if row == 1 && col == 1 && n.HideCenter {
				continue
			}
			hMode, vMode := StretchModeStretch, StretchModeStretch
			if col == 1 {
				hMode = n.HorizontalStretch
			}
			if row == 1 {
				vMode = n.VerticalStretch
			}
			if row == 1 && col == 1 && n.TileCenter {
				if hMode == StretchModeStretch {
					hMode = StretchModeTile
				}
				if vMode == StretchModeStretch {
					vMode = StretchModeTile
				}
			}
			drawNineSliceCell(d, n.Image, &f, n.Tint, tinted, sx[col], sy[row], sw[col], sh[row], dx[col], dy[row], dw[col], dh[row], hMode, vMode)
		}
	}

	if saved {
		d.Restore()
	}
}

// drawNineSliceImage draws the part sx, sy, sw, sh of a picture into the rectangle dx, dy, dw, dh, multiplied by tint when tinted. The part is given where it would be in img were f stored upright at f.X, f.Y; a Rotated f's part is stored turned a quarter turn clockwise and draws turned back. f is nil for an image that is not an atlas frame.
func drawNineSliceImage(d *core.Drawing, img core.ImageSource, f *Frame, tint core.Color, tinted bool, sx, sy, sw, sh, dx, dy, dw, dh float32) {
	if f != nil && f.Rotated {
		lx, ly := sx-f.X, sy-f.Y
		// The stored part is sh wide and sw high, its top right corner the upright part's top left.
		d.Save().Transform(0, -dh/sh, dw/sw, 0, dx, dy+dh)
		drawNineSliceImage(d, img, nil, tint, tinted, f.X+f.H-ly-sh, f.Y+lx, sh, sw, 0, 0, sh, sw)
		d.Restore()
		return
	}
	if tinted {
		d.DrawTintedImageFrom(img, tint, sx, sy, sw, sh, dx, dy, dw, dh)
	} else {
		d.DrawImageFrom(img, sx, sy, sw, sh, dx, dy, dw, dh)
	}
}

func stretchAxisCount(src, dst float32, mode StretchMode) int {
	switch mode {
	case StretchModeTile:
		n := math.Ceil(float64(dst) / float64(src))
		if math.IsNaN(n) || math.IsInf(n, 0) || n <= 1 {
			return 1
		}
		if n > maxNineSliceTilesPerAxis {
			return maxNineSliceTilesPerAxis
		}
		return int(n)
	case StretchModeTileFit:
		n := math.Round(float64(dst) / float64(src))
		if math.IsNaN(n) || math.IsInf(n, 0) || n <= 1 {
			return 1
		}
		if n > maxNineSliceTilesPerAxis {
			return maxNineSliceTilesPerAxis
		}
		return int(n)
	default:
		return 1
	}
}

func capTileCounts(cols, rows int) (int, int) {
	if cols*rows <= maxNineSliceTotalTiles {
		return cols, rows
	}
	const max2DAxis = 256 // 256 * 256 == maxNineSliceTotalTiles
	if cols > max2DAxis && rows > max2DAxis {
		return max2DAxis, max2DAxis
	}
	if cols > max2DAxis {
		cols = max(1, maxNineSliceTotalTiles/rows)
	} else {
		rows = max(1, maxNineSliceTotalTiles/cols)
	}
	return cols, rows
}

func stretchStep(src, dst float32, mode StretchMode, index, count int) (srcLen, dstPos, dstLen float32, ok bool) {
	switch mode {
	case StretchModeTile:
		pos := float32(float64(index) * float64(src))
		if pos >= dst {
			return 0, 0, 0, false
		}
		rem := dst - pos
		span := min(src, rem)
		if !(span > 0) {
			return 0, 0, 0, false
		}
		return span, pos, span, true
	case StretchModeTileFit:
		p0 := float32(float64(dst) * float64(index) / float64(count))
		p1 := float32(float64(dst) * float64(index+1) / float64(count))
		span := p1 - p0
		if !(span > 0) {
			return 0, 0, 0, false
		}
		return src, p0, span, true
	default:
		return src, 0, dst, true
	}
}

func drawNineSliceCell(d *core.Drawing, img core.ImageSource, f *Frame, tint core.Color, tinted bool, sx, sy, sw, sh, dx, dy, dw, dh float32, hMode, vMode StretchMode) {
	if hMode == StretchModeStretch && vMode == StretchModeStretch {
		drawNineSliceImage(d, img, f, tint, tinted, sx, sy, sw, sh, dx, dy, dw, dh)
		return
	}
	cols := stretchAxisCount(sw, dw, hMode)
	rows := stretchAxisCount(sh, dh, vMode)
	cols, rows = capTileCounts(cols, rows)

	for r := range rows {
		srcH, offY, dstH, okY := stretchStep(sh, dh, vMode, r, rows)
		if !okY {
			break
		}
		for c := range cols {
			srcW, offX, dstW, okX := stretchStep(sw, dw, hMode, c, cols)
			if !okX {
				break
			}
			drawNineSliceImage(d, img, f, tint, tinted, sx, sy, srcW, srcH, dx+offX, dy+offY, dstW, dstH)
		}
	}
}

// splitSpan clamps margins a and b to non-negative values, scales them down proportionally if their sum exceeds total, and returns the left/top margin, right/bottom margin, and remaining middle span.
func splitSpan(a, b, total float32) (first, second, mid float32) {
	a64, b64, t64 := max(float64(a), 0), max(float64(b), 0), float64(total)
	sum := a64 + b64
	if sum >= t64 {
		if sum > t64 && sum > 0 {
			scale := t64 / sum
			return float32(a64 * scale), float32(b64 * scale), 0
		}
		return float32(a64), float32(b64), 0
	}
	return float32(a64), float32(b64), float32(t64 - sum)
}
