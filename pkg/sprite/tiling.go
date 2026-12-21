package sprite

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// maxTilingTotal bounds the tiles one Draw emits so a degenerate TileScale cannot hang or exhaust memory; at 256×256 it still covers a 16-point tile across a 4K box.
const (
	maxTilingPerAxis = 4096
	maxTilingTotal   = 1 << 16
)

// TilingSprite repeats a standalone image or a packed/trimmed atlas frame across a bounded
// [0, Width] × [0, Height] region with independent tile scroll offset, tile scale, and tile rotation,
// placed in the drawing with standard TRS, alpha, tint, blend, and mask semantics matching Sprite.
//
// Its zero value draws nothing (ScaleX, ScaleY, TileScaleX, TileScaleY, and Alpha are 0).
// Use NewTilingSprite to initialize a tiling sprite with unit scales and full opacity.
type TilingSprite struct {
	// Image is the standalone image or packed atlas image supplying the repeated texture.
	Image core.ImageSource
	// Frame optionally selects a packed (and possibly trimmed) sub-rectangle of Image.
	// When Frame.W == 0 && Frame.H == 0, the entire Image is tiled using its Size or Pixels bounds.
	// A Rotated frame tiles upright; a Mesh frame tiles its whole rectangle.
	Frame Frame
	// Width and Height are the bounded local dimensions of the tiled region in points.
	Width, Height float32
	// X and Y are where the sprite's origin sits in the drawing.
	X, Y float32
	// OriginX and OriginY are the pivot inside [0, Width] × [0, Height] that sits at (X, Y) and about which Rotation and Scale apply.
	OriginX, OriginY float32
	// Rotation turns the bounded sprite about its origin, in radians, clockwise on screen.
	Rotation float32
	// ScaleX and ScaleY scale the bounded sprite about its origin; negative values mirror it, 0 draws nothing.
	ScaleX, ScaleY float32
	// TileOffsetX and TileOffsetY shift the repeating tile pattern in local points.
	TileOffsetX, TileOffsetY float32
	// TileScaleX and TileScaleY scale each repeated tile inside the bounded region; values <= 0 draw nothing.
	TileScaleX, TileScaleY float32
	// TileRotation turns the repeating tile pattern clockwise inside the bounded region, in radians.
	TileRotation float32
	// Alpha is the sprite's opacity in [0, 1]; <= 0 draws nothing.
	Alpha float32
	// Tint multiplies each pixel's sRGB and alpha channels before compositing, matching Sprite.Tint.
	Tint core.Color
	// Blend is how the sprite mixes with existing pixels, matching Sprite.Blend; zero is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips the sprite to a shape in drawing coordinates before drawing it.
	Mask *Mask
	// Z is the draw order for callers sorting tiling sprites alongside Sprite values.
	Z int
}

// NewTilingSprite returns a TilingSprite of img (and optional atlas frame f) filling width × height
// at unit sprite scale, unit tile scale, and full opacity.
func NewTilingSprite(img core.ImageSource, f Frame, width, height float32) TilingSprite {
	return TilingSprite{
		Image:      img,
		Frame:      f,
		Width:      width,
		Height:     height,
		ScaleX:     1,
		ScaleY:     1,
		TileScaleX: 1,
		TileScaleY: 1,
		Alpha:      1,
	}
}

// Pos returns the sprite's position (X, Y) in the drawing.
func (t TilingSprite) Pos() math2d.Vec2 { return math2d.Vec2{X: t.X, Y: t.Y} }

// Origin returns the sprite's origin (OriginX, OriginY) inside [0, Width] × [0, Height].
func (t TilingSprite) Origin() math2d.Vec2 { return math2d.Vec2{X: t.OriginX, Y: t.OriginY} }

// Scale returns the sprite's scale (ScaleX, ScaleY).
func (t TilingSprite) Scale() math2d.Vec2 { return math2d.Vec2{X: t.ScaleX, Y: t.ScaleY} }

// Transform returns the 2D affine transform mapping local box coordinates [0, Width] × [0, Height]
// into drawing coordinates.
func (t TilingSprite) Transform() math2d.Affine {
	if t.Rotation == 0 {
		if t.OriginX == 0 && t.OriginY == 0 {
			return math2d.Affine{A: t.ScaleX, D: t.ScaleY, Tx: t.X, Ty: t.Y}
		}
		return math2d.Affine{
			A:  t.ScaleX,
			D:  t.ScaleY,
			Tx: t.ScaleX*(-t.OriginX) + t.X,
			Ty: t.ScaleY*(-t.OriginY) + t.Y,
		}
	}
	sn, cs := math.Sincos(float64(t.Rotation))
	a := float32(cs * float64(t.ScaleX))
	b := float32(sn * float64(t.ScaleX))
	c := float32(-sn * float64(t.ScaleY))
	d := float32(cs * float64(t.ScaleY))
	return math2d.Affine{
		A:  a,
		B:  b,
		C:  c,
		D:  d,
		Tx: a*(-t.OriginX) + c*(-t.OriginY) + t.X,
		Ty: b*(-t.OriginX) + d*(-t.OriginY) + t.Y,
	}
}

// Bounds returns the axis-aligned bounding rectangle of the sprite's [0, Width] × [0, Height] box
// in drawing coordinates, or the zero Rect when the sprite has non-positive size, zero scale, or non-finite transform values.
func (t TilingSprite) Bounds() math2d.Rect {
	if !(t.Width > 0) || !(t.Height > 0) || t.ScaleX == 0 || t.ScaleY == 0 {
		return math2d.Rect{}
	}
	if !finite(t.Width) || !finite(t.Height) || !finite(t.X) || !finite(t.Y) ||
		!finite(t.OriginX) || !finite(t.OriginY) || !finite(t.Rotation) ||
		!finite(t.ScaleX) || !finite(t.ScaleY) {
		return math2d.Rect{}
	}
	return t.Transform().TransformRect(math2d.Rect{W: t.Width, H: t.Height})
}

func (t *TilingSprite) resolveSource() (srcX, srcY, srcW, srcH, offX, offY, cellW, cellH float32, ok bool) {
	if t.Image.Empty() {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	f := t.Frame
	if !finite(f.X) || !finite(f.Y) || !finite(f.W) || !finite(f.H) ||
		!finite(f.OffsetX) || !finite(f.OffsetY) || !finite(f.Width) || !finite(f.Height) {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	if f.W == 0 && f.H == 0 {
		if f.Width != 0 || f.Height != 0 {
			// A trimmed sub-frame whose pixel region is empty (e.g. SubRect wholly inside transparent margin).
			return 0, 0, 0, 0, 0, 0, 0, 0, false
		}
		imgW, imgH, ok := meshTextureSize(t.Image)
		if !ok {
			return 0, 0, 0, 0, 0, 0, 0, 0, false
		}
		return 0, 0, imgW, imgH, 0, 0, imgW, imgH, true
	}
	if !(f.W > 0) || !(f.H > 0) {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	cw, ch := f.Width, f.Height
	if cw == 0 && ch == 0 {
		cw, ch = f.W, f.H
	}
	if !(cw > 0) || !(ch > 0) {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	return f.X, f.Y, f.W, f.H, f.OffsetX, f.OffsetY, cw, ch, true
}

// packedFrame returns the frame the sprite tiles, or nil when it tiles the whole image.
func (t *TilingSprite) packedFrame() *Frame {
	if t.Frame.W == 0 && t.Frame.H == 0 {
		return nil
	}
	return &t.Frame
}

func (t *TilingSprite) hidden() bool {
	if t == nil || !(t.Width > 0) || !(t.Height > 0) || !(t.Alpha > 0) ||
		t.ScaleX == 0 || t.ScaleY == 0 || !(t.TileScaleX > 0) || !(t.TileScaleY > 0) {
		return true
	}
	if !finite(t.Width) || !finite(t.Height) || !finite(t.X) || !finite(t.Y) ||
		!finite(t.OriginX) || !finite(t.OriginY) || !finite(t.Rotation) ||
		!finite(t.ScaleX) || !finite(t.ScaleY) ||
		!finite(t.TileOffsetX) || !finite(t.TileOffsetY) ||
		!finite(t.TileScaleX) || !finite(t.TileScaleY) || !finite(t.TileRotation) ||
		!finite(t.Alpha) {
		return true
	}
	tinted := t.Tint != 0 && t.Tint != untinted
	if tinted && t.Tint&0xff == 0 {
		return true
	}
	if t.Mask != nil && t.Mask.state() == maskEmpty {
		return true
	}
	return false
}

// Draw draws the bounded repeating sprite into d and restores d's state.
//
// Packed and trimmed atlas frames are drawn using exact sub-rectangles clipped to [0, Width] × [0, Height]
// so neighboring frames in the atlas never bleed into the tiled region, including under TileScale and TileRotation.
func (t *TilingSprite) Draw(d *core.Drawing) {
	if d == nil || t.hidden() {
		return
	}
	srcX, srcY, srcW, srcH, offX, offY, cellW, cellH, ok := t.resolveSource()
	if !ok {
		return
	}

	tinted := t.Tint != 0 && t.Tint != untinted
	masked := t.Mask != nil && t.Mask.state() == maskActive
	blended := t.Blend != core.CompositeSourceOver
	faded := t.Alpha < 1
	m := t.Transform()
	identity := m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1 && m.Tx == 0 && m.Ty == 0
	transformedTiles := t.TileRotation != 0 || t.Frame.FlipX || t.Frame.FlipY

	if masked && t.Mask.needsOffscreen() {
		outerSaved := blended || faded
		if outerSaved {
			d.Save()
			if blended {
				d.SetComposite(t.Blend)
			}
			if faded {
				d.SetAlpha(t.Alpha)
			}
		}
		t.Mask.drawOffscreen(d, func(md *core.Drawing) {
			innerSaved := !identity || transformedTiles
			if innerSaved {
				md.Save()
			}
			if !identity {
				md.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
			}
			if !transformedTiles {
				t.drawAxisAligned(md, tinted, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH)
			} else {
				t.drawTransformedTiles(md, tinted, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH)
			}
			if innerSaved {
				md.Restore()
			}
		})
		if outerSaved {
			d.Restore()
		}
		return
	}

	saved := masked || blended || faded || !identity || transformedTiles
	if saved {
		d.Save()
	}
	if masked {
		t.Mask.clip(d)
	}
	if blended {
		d.SetComposite(t.Blend)
	}
	if faded {
		d.SetAlpha(t.Alpha)
	}
	if !identity {
		d.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
	}

	if !transformedTiles {
		t.drawAxisAligned(d, tinted, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH)
	} else {
		t.drawTransformedTiles(d, tinted, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH)
	}

	if saved {
		d.Restore()
	}
}

func modPos64(v, period float64) float64 {
	r := math.Mod(v, period)
	if r < 0 {
		r += period
	}
	if r >= period {
		r = 0
	}
	return r
}

func clampTileRange(loF, hiF float64) (lo, hi int, ok bool) {
	if math.IsNaN(loF) || math.IsInf(loF, 0) || math.IsNaN(hiF) || math.IsInf(hiF, 0) {
		return 0, 0, false
	}
	if hiF < loF {
		return 0, -1, true
	}
	span := hiF - loF + 1
	if span > maxTilingPerAxis {
		hiF = loF + maxTilingPerAxis - 1
	}
	const maxIdx = 1 << 28
	if loF < -maxIdx || hiF > maxIdx {
		return 0, 0, false
	}
	return int(loF), int(hiF), true
}

func clampTileGrid(minCol, maxCol, minRow, maxRow int) (int, int, int, int) {
	cols := maxCol - minCol + 1
	rows := maxRow - minRow + 1
	if cols <= 0 || rows <= 0 {
		return minCol, maxCol, minRow, maxRow
	}
	if cols*rows <= maxTilingTotal {
		return minCol, maxCol, minRow, maxRow
	}
	const max2DAxis = 256 // 256 * 256 == maxTilingTotal
	if cols > max2DAxis && rows > max2DAxis {
		c := minCol + cols/2
		minCol = c - max2DAxis/2
		maxCol = minCol + max2DAxis - 1
		r := minRow + rows/2
		minRow = r - max2DAxis/2
		maxRow = minRow + max2DAxis - 1
		return minCol, maxCol, minRow, maxRow
	}
	if cols > max2DAxis {
		maxCols := max(1, maxTilingTotal/rows)
		c := minCol + cols/2
		minCol = c - maxCols/2
		maxCol = minCol + maxCols - 1
		return minCol, maxCol, minRow, maxRow
	}
	maxRows := max(1, maxTilingTotal/cols)
	r := minRow + rows/2
	minRow = r - maxRows/2
	maxRow = minRow + maxRows - 1
	return minCol, maxCol, minRow, maxRow
}

func (t *TilingSprite) drawAxisAligned(d *core.Drawing, tinted bool, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH float32) {
	tsx, tsy := float64(t.TileScaleX), float64(t.TileScaleY)
	periodX := float64(cellW) * tsx
	periodY := float64(cellH) * tsy
	if !(periodX > 0) || !(periodY > 0) || math.IsInf(periodX, 0) || math.IsInf(periodY, 0) {
		return
	}

	ox := modPos64(float64(t.TileOffsetX), periodX)
	oy := modPos64(float64(t.TileOffsetY), periodY)
	boxW, boxH := float64(t.Width), float64(t.Height)

	minCol, maxCol, okX := clampTileRange(math.Floor(-ox/periodX), math.Ceil((boxW-ox)/periodX)-1)
	minRow, maxRow, okY := clampTileRange(math.Floor(-oy/periodY), math.Ceil((boxH-oy)/periodY)-1)
	if !okX || !okY || maxCol < minCol || maxRow < minRow {
		return
	}
	minCol, maxCol, minRow, maxRow = clampTileGrid(minCol, maxCol, minRow, maxRow)

	srcX64, srcY64 := float64(srcX), float64(srcY)
	srcW64, srcH64 := float64(srcW), float64(srcH)
	offXScaled := float64(offX) * tsx
	offYScaled := float64(offY) * tsy
	pixW := srcW64 * tsx
	pixH := srcH64 * tsy

	for row := minRow; row <= maxRow; row++ {
		py0 := oy + float64(row)*periodY + offYScaled
		py1 := py0 + pixH
		cy0 := math.Max(0, py0)
		cy1 := math.Min(boxH, py1)
		if !(cy1 > cy0) {
			continue
		}
		csy := srcY64 + (cy0-py0)/tsy
		csh := (cy1 - cy0) / tsy
		if csy < srcY64 {
			csy = srcY64
		}
		if csy+csh > srcY64+srcH64 {
			csh = srcY64 + srcH64 - csy
		}
		sy32 := float32(csy)
		if sy32 < srcY {
			sy32 = srcY
		}
		sh32 := float32(csh)
		if maxH := srcY + srcH - sy32; sh32 > maxH {
			sh32 = maxH
		}
		dy32 := float32(cy0)
		dh32 := float32(cy1 - cy0)
		if !(sh32 > 0) || !(dh32 > 0) {
			continue
		}
		for col := minCol; col <= maxCol; col++ {
			px0 := ox + float64(col)*periodX + offXScaled
			px1 := px0 + pixW
			cx0 := math.Max(0, px0)
			cx1 := math.Min(boxW, px1)
			if !(cx1 > cx0) {
				continue
			}
			csx := srcX64 + (cx0-px0)/tsx
			csw := (cx1 - cx0) / tsx
			if csx < srcX64 {
				csx = srcX64
			}
			if csx+csw > srcX64+srcW64 {
				csw = srcX64 + srcW64 - csx
			}
			sx32 := float32(csx)
			if sx32 < srcX {
				sx32 = srcX
			}
			sw32 := float32(csw)
			if maxW := srcX + srcW - sx32; sw32 > maxW {
				sw32 = maxW
			}
			dx32 := float32(cx0)
			dw32 := float32(cx1 - cx0)
			if !(sw32 > 0) || !(dw32 > 0) {
				continue
			}
			drawNineSliceImage(
				d, t.Image, t.packedFrame(), t.Tint, tinted,
				sx32, sy32, sw32, sh32,
				dx32, dy32, dw32, dh32,
			)
		}
	}
}

func (t *TilingSprite) drawTransformedTiles(d *core.Drawing, tinted bool, srcX, srcY, srcW, srcH, offX, offY, cellW, cellH float32) {
	tsx, tsy := float64(t.TileScaleX), float64(t.TileScaleY)
	cw, ch := float64(cellW), float64(cellH)
	if !(cw*tsx > 0) || !(ch*tsy > 0) || math.IsInf(cw*tsx, 0) || math.IsInf(ch*tsy, 0) {
		return
	}

	sn, cs := math.Sincos(float64(t.TileRotation))

	// Wrap TileOffset into one tile period along tile-space axes so huge offsets stay numerically exact.
	uOff := (float64(t.TileOffsetX)*cs + float64(t.TileOffsetY)*sn) / tsx
	vOff := (-float64(t.TileOffsetX)*sn + float64(t.TileOffsetY)*cs) / tsy
	if math.IsNaN(uOff) || math.IsInf(uOff, 0) || math.IsNaN(vOff) || math.IsInf(vOff, 0) {
		return
	}
	uOff = modPos64(uOff, cw)
	vOff = modPos64(vOff, ch)
	wx := uOff*tsx*cs - vOff*tsy*sn
	wy := uOff*tsx*sn + vOff*tsy*cs

	// Map the four corners of [0, Width] × [0, Height] into tile-space (u, v) to bound visible tiles.
	corners := [4][2]float64{
		{0, 0},
		{float64(t.Width), 0},
		{float64(t.Width), float64(t.Height)},
		{0, float64(t.Height)},
	}
	uMin, vMin := math.Inf(1), math.Inf(1)
	uMax, vMax := math.Inf(-1), math.Inf(-1)
	for _, c := range corners {
		dx := c[0] - wx
		dy := c[1] - wy
		u := (dx*cs + dy*sn) / tsx
		v := (-dx*sn + dy*cs) / tsy
		if u < uMin {
			uMin = u
		}
		if u > uMax {
			uMax = u
		}
		if v < vMin {
			vMin = v
		}
		if v > vMax {
			vMax = v
		}
	}

	minCol, maxCol, okX := clampTileRange(math.Floor(uMin/cw), math.Ceil(uMax/cw)-1)
	minRow, maxRow, okY := clampTileRange(math.Floor(vMin/ch), math.Ceil(vMax/ch)-1)
	if !okX || !okY || maxCol < minCol || maxRow < minRow {
		return
	}
	minCol, maxCol, minRow, maxRow = clampTileGrid(minCol, maxCol, minRow, maxRow)

	// Clip strictly to the bounded local box [0, Width] × [0, Height] before rotating into tile space.
	d.BeginPath()
	d.Rect(0, 0, t.Width, t.Height)
	d.Clip().BeginPath()

	if wx != 0 || wy != 0 {
		d.Translate(float32(wx), float32(wy))
	}
	if t.TileRotation != 0 {
		d.Rotate(t.TileRotation)
	}
	if t.TileScaleX != 1 || t.TileScaleY != 1 {
		d.Scale(t.TileScaleX, t.TileScaleY)
	}

	flipX, flipY := t.Frame.FlipX, t.Frame.FlipY
	frame := t.packedFrame()
	for row := minRow; row <= maxRow; row++ {
		cellY := float32(row) * cellH
		for col := minCol; col <= maxCol; col++ {
			cellX := float32(col) * cellW
			if !flipX && !flipY {
				drawNineSliceImage(d, t.Image, frame, t.Tint, tinted, srcX, srcY, srcW, srcH, cellX+offX, cellY+offY, srcW, srcH)
				continue
			}
			var fx, tx float32 = 1, cellX
			if flipX {
				fx, tx = -1, cellX+cellW
			}
			var fy, ty float32 = 1, cellY
			if flipY {
				fy, ty = -1, cellY+cellH
			}
			d.Save()
			d.Transform(fx, 0, 0, fy, tx, ty)
			drawNineSliceImage(d, t.Image, frame, t.Tint, tinted, srcX, srcY, srcW, srcH, offX, offY, srcW, srcH)
			d.Restore()
		}
	}
}
