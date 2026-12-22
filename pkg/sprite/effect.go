package sprite

import (
	"bytes"
	"image"
	"math"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/internal/flashcolor"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// maxOutlineThickness bounds the per-sprite outline radius in source pixels
	// so extreme values cannot allocate unbounded pixel buffers.
	maxOutlineThickness = 64
	// effectPoolKeepFloor is the minimum number of scratch slots retained on a
	// Batch before idle tail slots are released.
	effectPoolKeepFloor = 4
)

// nextEffectVersion issues process-unique ImageSource.Version values whenever
// a sprite effect buffer is written, preventing pixel-cache collisions across
// frames or temporary Batch literals.
var nextEffectVersion atomic.Uint64

// ReducedFlashStrength caps a sprite Flash's Strength when Effect.ReduceFlashes
// or Batch.ReduceFlashes reports true, turning harsh strobes and solid-color
// silhouettes into a low-contrast tint.
const ReducedFlashStrength float32 = 0.2

// Flash blends a sprite's non-transparent RGB toward Color by Strength in
// [0, 1] while preserving each pixel's alpha. Strength <= 0 (or NaN) disables
// the flash; Strength >= 1 draws a solid-color silhouette.
type Flash struct {
	// Color is the target flash or silhouette color. Its RGB channels set the
	// color; the zero Color is black.
	Color core.Color
	// Strength is the blend amount in [0, 1].
	Strength float32
}

// Silhouette returns a full-strength Flash that draws the sprite's alpha shape
// in solid color c.
func Silhouette(c core.Color) Flash {
	return Flash{Color: c, Strength: 1}
}

func (f Flash) active() bool {
	return f.Strength > 0 && !math.IsNaN(float64(f.Strength))
}

func (f Flash) strength() float64 {
	if !f.active() {
		return 0
	}
	if f.Strength >= 1 || math.IsInf(float64(f.Strength), 1) {
		return 1
	}
	return float64(f.Strength)
}

// Outline draws a solid-color border around a sprite's opaque pixels without
// clipping at the frame edge or sampling adjacent frames in the atlas.
type Outline struct {
	// Color is the outline color. Its alpha sets the outline opacity; a Color
	// with alpha 0 draws no outline.
	Color core.Color
	// Thickness is the border width in source pixels, clamped to [0, 64].
	// Values <= 0 or NaN disable the outline; values in (0, 1) draw a 1-pixel
	// border with opacity scaled by Thickness so outlines can animate smoothly.
	Thickness float32
	// AlphaThreshold is the minimum pixel alpha in (0, 1] treated as inside
	// the sprite silhouette. Zero (or NaN) treats any non-transparent pixel
	// (alpha >= 1/255) as inside.
	AlphaThreshold float32
}

func (o Outline) active() bool {
	if !(o.Thickness > 0) || math.IsNaN(float64(o.Thickness)) {
		return false
	}
	_, _, _, a := o.Color.Components()
	return a > 0
}

func (o Outline) thickness() float64 {
	if !o.active() {
		return 0
	}
	t := float64(o.Thickness)
	if math.IsInf(t, 1) || t > maxOutlineThickness {
		return maxOutlineThickness
	}
	return t
}

func (o Outline) padding() int {
	t := o.thickness()
	if t <= 0 {
		return 0
	}
	return max(1, int(math.Ceil(t)))
}

func (o Outline) thresholdByte() uint8 {
	if !(o.AlphaThreshold > 0) || math.IsNaN(float64(o.AlphaThreshold)) {
		return 1
	}
	v := float64(o.AlphaThreshold)
	if v >= 1 || math.IsInf(v, 1) {
		return 255
	}
	b := int(math.Ceil(v * 255))
	return uint8(min(max(b, 1), 255))
}

// Dissolve progressively erodes a sprite's pixels as Threshold advances from 0
// (intact) to 1 (fully dissolved), optionally coloring a glowing band along
// the dissolve front.
type Dissolve struct {
	// Threshold is the dissolve progress in [0, 1]. Values <= 0 or NaN leave
	// the sprite intact; values >= 1 dissolve every pixel to transparent.
	Threshold float32
	// EdgeWidth is the width of the glowing edge above Threshold, in [0, 1].
	// Surviving pixels whose noise lies in [Threshold, Threshold+EdgeWidth)
	// are blended toward EdgeColor.
	EdgeWidth float32
	// EdgeColor is the dissolve front color when EdgeWidth > 0. Its alpha sets
	// the blend strength over surviving edge pixels.
	EdgeColor core.Color
	// Seed selects the deterministic built-in noise pattern when Noise is nil.
	Seed uint32
	// Scale controls the spatial cell size of the built-in noise in source
	// pixels. Values <= 1 (or NaN) sample per-pixel hash noise; larger values
	// interpolate smooth value-noise cells.
	Scale float32
	// Noise is an optional grayscale noise image sampled in [0, 1] across the
	// frame. When nil, deterministic value noise seeded by Seed is used.
	Noise image.Image
}

func (d Dissolve) active() bool {
	return d.Threshold > 0 && !math.IsNaN(float64(d.Threshold))
}

func (d Dissolve) fullyDissolved() bool {
	return d.Threshold >= 1 && !math.IsNaN(float64(d.Threshold))
}

func (d Dissolve) threshold() float64 {
	if !d.active() {
		return 0
	}
	if d.Threshold >= 1 || math.IsInf(float64(d.Threshold), 1) {
		return 1
	}
	return float64(d.Threshold)
}

func (d Dissolve) edgeWidth() float64 {
	if !(d.EdgeWidth > 0) || math.IsNaN(float64(d.EdgeWidth)) {
		return 0
	}
	if d.EdgeWidth >= 1 || math.IsInf(float64(d.EdgeWidth), 1) {
		return 1
	}
	return float64(d.EdgeWidth)
}

func (d Dissolve) scale() float64 {
	if !(d.Scale > 1) || math.IsNaN(float64(d.Scale)) || math.IsInf(float64(d.Scale), 0) {
		return 1
	}
	return float64(d.Scale)
}

// PaletteEntry maps one straight sRGB source color to a replacement color in a
// PaletteSwap.
type PaletteEntry struct {
	// From is the straight sRGB source color to match.
	From core.Color
	// To is the replacement color. Its alpha scales the matched pixel's alpha,
	// so an opaque core.RGB preserves the original pixel's opacity.
	To core.Color
}

// PaletteSwap remaps sprite colors using an ordered table of PaletteEntry
// replacements.
type PaletteSwap struct {
	// Entries are checked in order; the first match wins.
	Entries []PaletteEntry
	// Tolerance is the maximum per-channel 8-bit RGB difference allowed for a
	// match. Zero requires an exact 8-bit match.
	Tolerance uint8
}

func (p PaletteSwap) active() bool { return len(p.Entries) > 0 }

// Effect describes per-sprite visual effects applied to one Sprite's pixels
// before compositing onto a drawing, leaving neighboring sprites and anything
// drawn under the sprite unchanged.
//
// Its zero value applies no effect, so a Sprite with a nil or inactive Effect
// remains on Batch's DrawAtlas fast path. Multiple stages may be combined on
// one Effect; they run in deterministic order:
//
//  1. PaletteSwap (matches and remaps source atlas colors)
//  2. Sprite.Tint (multiplies base sprite color when Tint is also set)
//  3. Dissolve    (discards pixels below threshold and tints the dissolve edge)
//  4. Flash       (blends RGB toward a solid color or silhouette, preserving alpha)
//  5. Outline     (draws a solid border around opaque pixels with padding)
//  6. Custom      (optional per-pixel hook over premultiplied RGBA)
//
// Parameters may change every frame. Batch reuses per-slot RGBA pixel buffers
// across frames so changing parameters does not leak memory.
type Effect struct {
	// Flash blends sprite RGB toward a solid color (or silhouette at Strength 1).
	Flash Flash
	// Outline draws a solid-color alpha border around opaque sprite pixels.
	Outline Outline
	// Dissolve erodes sprite pixels against deterministic or custom noise.
	Dissolve Dissolve
	// PaletteSwap remaps source colors per sprite.
	PaletteSwap PaletteSwap
	// ReduceFlashes, when set, is asked whenever Flash is evaluated (by Apply,
	// Batch.Draw, or Uniforms). While it reports true, Flash.Strength is capped
	// at ReducedFlashStrength (0.2) and saturated-red flash colors are
	// desaturated to the gray of the same relative luminance. Pass an
	// a11y.Assist's ReduceFlashes. When nil, Batch.Draw falls back to
	// Batch.ReduceFlashes.
	ReduceFlashes func() bool
	// Custom, if set, runs last on each pixel of the sprite's frame buffer.
	// x and y are source-pixel coordinates relative to the unpadded frame's
	// top-left (outside [0, w) x [0, h) inside Outline padding); w and h are
	// the unpadded frame dimensions in source pixels. r, g, b, a are
	// premultiplied channels in [0, 1]; the returned premultiplied channels
	// are clamped to valid premultiplied [0, 1] values.
	Custom func(x, y, w, h int, r, g, b, a float32) (nr, ng, nb, na float32)
}

// Active reports whether e applies any visible effect. A nil or zero Effect
// returns false.
func (e *Effect) Active() bool {
	if e == nil {
		return false
	}
	return e.Flash.active() || e.Outline.active() || e.Dissolve.active() || e.PaletteSwap.active() || e.Custom != nil
}

// OutlinePadding returns the border padding in source pixels added on each side
// of the sprite when Outline is active, or 0 otherwise.
func (e *Effect) OutlinePadding() int {
	if e == nil {
		return 0
	}
	return e.Outline.padding()
}

func effectiveFlash(fx *Effect, reduce bool) (active bool, c core.Color, strength float64) {
	if fx == nil || !fx.Flash.active() {
		return false, 0, 0
	}
	c = fx.Flash.Color
	strength = fx.Flash.strength()
	if reduce {
		strength = min(strength, float64(ReducedFlashStrength))
		c = flashcolor.DesaturateRed(c)
	}
	return strength > 0, c, strength
}

// Apply renders frame of src through e into a new premultiplied *image.RGBA,
// returning the image and the outline padding in source pixels added on each
// side. It returns (nil, 0) if src is nil or frame has non-positive dimensions.
// The image holds the frame's trimmed picture upright: a Rotated frame turned
// back, and a Mesh frame's pixels outside its triangles left transparent.
func (e *Effect) Apply(src image.Image, frame Frame) (out *image.RGBA, pad int) {
	if src == nil || frame.W <= 0 || frame.H <= 0 {
		return nil, 0
	}
	rgba := imageToPremulRGBA(src)
	if rgba == nil {
		return nil, 0
	}
	sx0, sy0, srcW, srcH, ok := framePixelRect(&frame, 1, 1)
	if !ok {
		return nil, 0
	}
	if frame.Rotated || frame.Mesh != nil {
		rgba = uprightPixels(nil, rgba, &frame, 1, 1, srcW, srcH)
		sx0, sy0 = 0, 0
	}
	fx := e
	if fx == nil {
		fx = &Effect{}
	}
	pad = fx.Outline.padding()
	dst := image.NewRGBA(image.Rect(0, 0, srcW+2*pad, srcH+2*pad))
	var scratch effectScratch
	applyEffectInto(dst, &scratch, rgba, sx0, sy0, srcW, srcH, pad, 0, fx, fx.ReduceFlashes != nil && fx.ReduceFlashes(), nil)
	return dst, pad
}

// framePixelRect returns where the frame's trimmed picture is in an image of pxPerPtX by pxPerPtY pixels per point, at sx0, sy0 from its top left, and its upright size in pixels; ok is false when the picture has no pixels. A Rotated frame's part of the image is srcH pixels wide and srcW high.
func framePixelRect(f *Frame, pxPerPtX, pxPerPtY float64) (sx0, sy0, srcW, srcH int, ok bool) {
	sx0 = int(math.Round(float64(f.X) * pxPerPtX))
	sy0 = int(math.Round(float64(f.Y) * pxPerPtY))
	if f.Rotated {
		srcW = int(math.Round(float64(f.W) * pxPerPtY))
		srcH = int(math.Round(float64(f.H) * pxPerPtX))
	} else {
		srcW = int(math.Round(float64(f.W) * pxPerPtX))
		srcH = int(math.Round(float64(f.H) * pxPerPtY))
	}
	return sx0, sy0, srcW, srcH, srcW > 0 && srcH > 0
}

// uprightPixels writes the trimmed picture of a Rotated or Mesh frame f, w by h pixels, upright into dst, reusing its storage when it is large enough, and returns it. A rotated frame's part of src is turned back a quarter turn; a mesh frame keeps only the pixels its triangles cover, the rest of its rectangle, which may hold neighbouring frames, staying transparent. Pixels outside src are transparent.
func uprightPixels(dst, src *image.RGBA, f *Frame, pxPerPtX, pxPerPtY float64, w, h int) *image.RGBA {
	rect := image.Rect(0, 0, w, h)
	if dst == nil || cap(dst.Pix) < w*h*4 {
		dst = image.NewRGBA(rect)
	} else {
		dst.Pix, dst.Stride, dst.Rect = dst.Pix[:w*h*4], w*4, rect
		clear(dst.Pix)
	}
	sb := src.Rect
	copyPixel := func(x, y, sx, sy int) {
		if sx < 0 || sy < 0 || sx >= sb.Dx() || sy >= sb.Dy() {
			return
		}
		so := src.PixOffset(sb.Min.X+sx, sb.Min.Y+sy)
		copy(dst.Pix[y*dst.Stride+x*4:y*dst.Stride+x*4+4], src.Pix[so:so+4])
	}
	if f.Mesh == nil {
		// The picture's pixel x, y is stored at column h-1-y, row x of the part, which starts at sx0, sy0.
		sx0 := int(math.Round(float64(f.X) * pxPerPtX))
		sy0 := int(math.Round(float64(f.Y) * pxPerPtY))
		for y := range h {
			for x := range w {
				copyPixel(x, y, sx0+h-1-y, sy0+x)
			}
		}
		return dst
	}
	// Each pixel centre a triangle covers samples the image where the triangle's UV put it.
	mesh := f.Mesh
	n := min(len(mesh.Vertices), len(mesh.UV))
	for _, t := range mesh.Triangles {
		if uint(t[0]) >= uint(n) || uint(t[1]) >= uint(n) || uint(t[2]) >= uint(n) {
			continue
		}
		var px, py, u, v [3]float64
		for k, i := range t {
			px[k] = (float64(mesh.Vertices[i].X) - float64(f.OffsetX)) * pxPerPtX
			py[k] = (float64(mesh.Vertices[i].Y) - float64(f.OffsetY)) * pxPerPtY
			u[k] = float64(mesh.UV[i].X) * pxPerPtX
			v[k] = float64(mesh.UV[i].Y) * pxPerPtY
		}
		area := (px[1]-px[0])*(py[2]-py[0]) - (px[2]-px[0])*(py[1]-py[0])
		if area == 0 || math.IsNaN(area) || math.IsInf(area, 0) {
			continue
		}
		x0 := max(0, int(math.Floor(min(px[0], px[1], px[2]))))
		x1 := min(w, int(math.Ceil(max(px[0], px[1], px[2]))))
		y0 := max(0, int(math.Floor(min(py[0], py[1], py[2]))))
		y1 := min(h, int(math.Ceil(max(py[0], py[1], py[2]))))
		for y := y0; y < y1; y++ {
			cy := float64(y) + 0.5
			for x := x0; x < x1; x++ {
				cx := float64(x) + 0.5
				// Barycentric weights of the pixel centre; all three share the triangle's sign inside it.
				w0 := ((px[1]-cx)*(py[2]-cy) - (px[2]-cx)*(py[1]-cy)) / area
				w1 := ((px[2]-cx)*(py[0]-cy) - (px[0]-cx)*(py[2]-cy)) / area
				w2 := 1 - w0 - w1
				const eps = -1e-9
				if w0 < eps || w1 < eps || w2 < eps {
					continue
				}
				su := w0*u[0] + w1*u[1] + w2*u[2]
				sv := w0*v[0] + w1*v[1] + w2*v[2]
				copyPixel(x, y, int(math.Floor(su)), int(math.Floor(sv)))
			}
		}
	}
	return dst
}

type effectScratch struct {
	alpha []uint8
	vert  []uint8
	edtV  []int
	edtFV []int
	edtZ  []int
}

// effectNoiseCache caches the premultiplied RGBA conversion of a Dissolve.Noise
// image across frames so animated GPU dissolve does not reallocate each frame.
type effectNoiseCache struct {
	kind    uint8
	ptr     any
	bounds  image.Rectangle
	rgba    *image.RGBA
	version uint64
}

func (c *effectNoiseCache) resolve(img image.Image) (core.ImageSource, bool) {
	if img == nil {
		return core.ImageSource{}, false
	}
	b := img.Bounds()
	if b.Empty() {
		return core.ImageSource{}, false
	}
	var kind uint8
	var ptr any
	comparable := true
	switch n := img.(type) {
	case *image.RGBA:
		kind, ptr = 1, n
	case *image.NRGBA:
		kind, ptr = 2, n
	case *image.Gray:
		kind, ptr = 3, n
	case *image.Alpha:
		kind, ptr = 4, n
	case *image.Paletted:
		kind, ptr = 5, n
	default:
		comparable = false
	}
	if comparable && c != nil && c.rgba != nil && c.kind == kind && c.ptr == ptr && c.bounds == b {
		return core.ImageSource{
			Pixels:  c.rgba,
			Version: c.version,
			Size:    core.Size{Width: core.Points(c.rgba.Rect.Dx()), Height: core.Points(c.rgba.Rect.Dy())},
		}, true
	}
	rgba := imageToPremulRGBA(img)
	if rgba == nil {
		return core.ImageSource{}, false
	}
	ver := nextEffectVersion.Add(1)
	if comparable && c != nil {
		c.kind = kind
		c.ptr = ptr
		c.bounds = b
		c.rgba = rgba
		c.version = ver
	}
	return core.ImageSource{
		Pixels:  rgba,
		Version: ver,
		Size:    core.Size{Width: core.Points(rgba.Rect.Dx()), Height: core.Points(rgba.Rect.Dy())},
	}, true
}

// effectSlot holds reusable per-sprite pixel scratch storage inside a Batch so
// changing effect parameters every frame performs zero steady-state allocations.
type effectSlot struct {
	pixels  *image.RGBA
	scratch effectScratch
	// upright holds a Rotated or Mesh frame's picture turned upright for the effect to read.
	upright *image.RGBA
	// verts holds a Mesh frame's triangles when the sprite draws without its effect's pixels.
	verts   []core.CanvasVertex
	entries []PaletteEntry
	version uint64
	key     effectCacheKey
	valid   bool
}

type effectCacheKey struct {
	src            *image.RGBA
	srcVersion     uint64
	sx0, sy0       int
	srcW, srcH     int
	rotated        bool
	mesh           *FrameMesh
	meshOffX       float32
	meshOffY       float32
	tint           core.Color
	flashColor     core.Color
	flashStrength  uint32
	outlineColor   core.Color
	outlineThick   uint32
	outlineThresh  uint8
	dissolveThresh uint32
	dissolveEdgeW  uint32
	dissolveEdgeC  core.Color
	dissolveSeed   uint32
	dissolveScale  uint32
	noiseKind      uint8
	noisePtr       any
	noiseBounds    image.Rectangle
	swapTolerance  uint8
	swapCount      int
	hasCM          bool
	cm             [20]uint32
}

func normF32Bits(v float64) uint32 {
	f := float32(v)
	if f == 0 {
		f = 0
	}
	return math.Float32bits(f)
}

func makeEffectCacheKey(src *image.RGBA, srcVersion uint64, sx0, sy0, srcW, srcH int, tint core.Color, fx *Effect, reduceFlashes bool, cm *ColorMatrix) (effectCacheKey, bool) {
	if fx != nil && fx.Custom != nil {
		return effectCacheKey{}, false
	}
	var noiseKind uint8
	var noisePtr any
	var noiseBounds image.Rectangle
	if fx != nil && fx.Dissolve.Noise != nil {
		noiseBounds = fx.Dissolve.Noise.Bounds()
		switch n := fx.Dissolve.Noise.(type) {
		case *image.RGBA:
			noiseKind, noisePtr = 1, n
		case *image.NRGBA:
			noiseKind, noisePtr = 2, n
		case *image.Gray:
			noiseKind, noisePtr = 3, n
		case *image.Alpha:
			noiseKind, noisePtr = 4, n
		case *image.Paletted:
			noiseKind, noisePtr = 5, n
		default:
			// Custom image.Image implementations may not be comparable.
			return effectCacheKey{}, false
		}
	}
	if tint == untinted {
		tint = 0
	}
	key := effectCacheKey{
		src:         src,
		srcVersion:  srcVersion,
		sx0:         sx0,
		sy0:         sy0,
		srcW:        srcW,
		srcH:        srcH,
		tint:        tint,
		noiseKind:   noiseKind,
		noisePtr:    noisePtr,
		noiseBounds: noiseBounds,
	}
	if fx != nil {
		_, flashColor, flashStrength := effectiveFlash(fx, reduceFlashes)
		key.flashColor = flashColor
		key.flashStrength = normF32Bits(flashStrength)
		key.outlineColor = fx.Outline.Color
		key.outlineThick = normF32Bits(fx.Outline.thickness())
		key.outlineThresh = fx.Outline.thresholdByte()
		key.dissolveThresh = normF32Bits(fx.Dissolve.threshold())
		key.dissolveEdgeW = normF32Bits(fx.Dissolve.edgeWidth())
		key.dissolveEdgeC = fx.Dissolve.EdgeColor
		key.dissolveSeed = fx.Dissolve.Seed
		key.dissolveScale = normF32Bits(fx.Dissolve.scale())
		key.swapTolerance = fx.PaletteSwap.Tolerance
		key.swapCount = len(fx.PaletteSwap.Entries)
	}
	if cm != nil {
		key.hasCM = true
		scm := sanitizeColorMatrix(*cm)
		for i := range scm {
			key.cm[i] = math.Float32bits(scm[i])
		}
	}
	return key, true
}

func (b *Batch) nextEffectSlot(idx *int) *effectSlot {
	i := *idx
	*idx = i + 1
	if i < len(b.fxPool) {
		return &b.fxPool[i]
	}
	b.fxPool = append(b.fxPool, effectSlot{})
	return &b.fxPool[i]
}

func (b *Batch) trimEffectPool(used int) {
	keep := max(effectPoolKeepFloor, used*2)
	if len(b.fxPool) > keep {
		clear(b.fxPool[keep:])
		b.fxPool = b.fxPool[:keep]
	}
}

// resolveAtlasPixels returns premultiplied RGBA pixels for atlas when available
// in memory (Image.Pixels or Image.Data decoded lazily via image.Decode). For
// URI-only atlases with neither Pixels nor Data it returns ok == false.
func resolveAtlasPixels(atlas *Atlas) (src *image.RGBA, version uint64, ok bool) {
	if atlas == nil {
		return nil, 0, false
	}
	img := atlas.Image
	if img.Pixels != nil {
		if img.Pixels.Rect.Empty() {
			return nil, 0, false
		}
		return img.Pixels, img.Version, true
	}
	if len(img.Data) == 0 {
		return nil, 0, false
	}
	if atlas.decoded != nil &&
		len(atlas.decodedSrc) == len(img.Data) &&
		&atlas.decodedSrc[0] == &img.Data[0] &&
		atlas.decodedVer == img.Version {
		return atlas.decoded, img.Version, true
	}
	decoded, _, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		return nil, 0, false
	}
	rgba := imageToPremulRGBA(decoded)
	if rgba == nil {
		return nil, 0, false
	}
	atlas.decoded = rgba
	atlas.decodedSrc = img.Data
	atlas.decodedVer = img.Version
	return rgba, img.Version, true
}

// imageToPremulRGBA returns img as a premultiplied *image.RGBA, avoiding a
// copy when img is already one.
func imageToPremulRGBA(img image.Image) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dRow := (y - b.Min.Y) * dst.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			r16, g16, b16, a16 := img.At(x, y).RGBA()
			off := dRow + (x-b.Min.X)*4
			dst.Pix[off+0] = uint8(r16 >> 8)
			dst.Pix[off+1] = uint8(g16 >> 8)
			dst.Pix[off+2] = uint8(b16 >> 8)
			dst.Pix[off+3] = uint8(a16 >> 8)
		}
	}
	return dst
}

func atlasPixelScale(img core.ImageSource, src *image.RGBA) (pxPerPtX, pxPerPtY float64) {
	if img.Size.Width > 0 && img.Size.Height > 0 && src != nil && !src.Rect.Empty() {
		return float64(src.Rect.Dx()) / float64(img.Size.Width), float64(src.Rect.Dy()) / float64(img.Size.Height)
	}
	return 1, 1
}

// drawEffect renders s with its active Effect (and optional composed ColorMatrix)
// into d. When GPU shaders are available and the effect uses only GPU-supported
// stages (Custom == nil and len(PaletteSwap.Entries) <= MaxShaderPaletteEntries),
// it executes via EffectProgram and Drawing.SetShader (working on URI-only atlases
// too). Otherwise it falls back to the reused CPU effectSlot pixel path, as does
// a Rotated or Mesh frame, which the shader would read sideways or with its
// neighbours: the CPU path reads it upright.
func (s *Sprite) drawEffect(d *core.Drawing, atlas *Atlas, img core.ImageSource, slot *effectSlot, noiseSlot *effectNoiseCache, batchReduceFlashes bool, cm *ColorMatrix) {
	if s.hidden() {
		return
	}
	if prog, ok := canRunEffectOnGPU(s.Effect, atlas); ok && !s.Frame.Rotated && s.Frame.Mesh == nil {
		s.drawEffectGPU(d, atlas, img, prog, batchReduceFlashes, cm, noiseSlot)
		return
	}
	s.drawEffectCPU(d, atlas, slot, batchReduceFlashes, cm)
}

func (s *Sprite) drawEffectCPU(d *core.Drawing, atlas *Atlas, slot *effectSlot, batchReduceFlashes bool, cm *ColorMatrix) {
	fx := s.Effect
	reduceFlashes := batchReduceFlashes
	if fx != nil && fx.ReduceFlashes != nil {
		reduceFlashes = fx.ReduceFlashes()
	}
	src, srcVer, ok := resolveAtlasPixels(atlas)
	if !ok {
		if fx != nil {
			s.drawEffectFallback(d, atlas.Image, reduceFlashes, &slot.verts)
		} else {
			s.drawVisible(d, atlas.Image, &slot.verts)
		}
		return
	}

	f := s.Frame
	pxPerPtX, pxPerPtY := atlasPixelScale(atlas.Image, src)
	sx0, sy0, srcW, srcH, ok := framePixelRect(&f, pxPerPtX, pxPerPtY)
	if !ok {
		return
	}

	pad := 0
	var swapEntries []PaletteEntry
	if fx != nil {
		pad = fx.Outline.padding()
		swapEntries = fx.PaletteSwap.Entries
	}
	outW, outH := srcW+2*pad, srcH+2*pad

	var tint core.Color
	if s.tinted() {
		tint = s.Tint
	}
	key, cacheable := makeEffectCacheKey(src, srcVer, sx0, sy0, srcW, srcH, tint, fx, reduceFlashes, cm)
	key.rotated, key.mesh = f.Rotated, f.Mesh
	if f.Mesh != nil {
		key.meshOffX, key.meshOffY = f.OffsetX, f.OffsetY
	}
	hit := cacheable && slot.valid && slot.key == key && slices.Equal(slot.entries, swapEntries) &&
		slot.pixels != nil && slot.pixels.Rect.Dx() == outW && slot.pixels.Rect.Dy() == outH
	if !hit {
		wantRect := image.Rect(0, 0, outW, outH)
		needBytes := outW * outH * 4
		if slot.pixels == nil || cap(slot.pixels.Pix) < needBytes {
			slot.pixels = image.NewRGBA(wantRect)
		} else if slot.pixels.Rect != wantRect {
			slot.pixels.Pix = slot.pixels.Pix[:needBytes]
			slot.pixels.Stride = outW * 4
			slot.pixels.Rect = wantRect
		}
		effFX := fx
		if effFX == nil {
			effFX = &Effect{}
		}
		pic, px0, py0 := src, sx0, sy0
		if f.Rotated || f.Mesh != nil {
			slot.upright = uprightPixels(slot.upright, src, &f, pxPerPtX, pxPerPtY, srcW, srcH)
			pic, px0, py0 = slot.upright, 0, 0
		}
		applyEffectInto(slot.pixels, &slot.scratch, pic, px0, py0, srcW, srcH, pad, tint, effFX, reduceFlashes, cm)
		slot.version = nextEffectVersion.Add(1)
		slot.key = key
		slot.entries = append(slot.entries[:0], swapEntries...)
		slot.valid = cacheable
	}

	padPtX := float32(float64(pad) / pxPerPtX)
	padPtY := float32(float64(pad) / pxPerPtY)
	outPtW := f.W + 2*padPtX
	outPtH := f.H + 2*padPtY
	outSrc := core.ImageSource{
		Pixels:  slot.pixels,
		Version: slot.version,
		Size:    core.Size{Width: core.Points(outPtW), Height: core.Points(outPtH)},
	}

	masked := s.Mask != nil && s.Mask.state() == maskActive
	m := s.Transform()
	plain := m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0
	blended := s.Blend != core.CompositeSourceOver
	lx, ly, lw, lh := f.OffsetX-padPtX, f.OffsetY-padPtY, outPtW, outPtH

	if masked && s.Mask.needsOffscreen() {
		outerSaved := blended || s.Alpha < 1
		if outerSaved {
			d.Save()
			if blended {
				d.SetComposite(s.Blend)
			}
			if s.Alpha < 1 {
				d.SetAlpha(s.Alpha)
			}
		}
		s.Mask.drawOffscreen(d, func(md *core.Drawing) {
			if plain {
				md.DrawImageIn(outSrc, m.Tx+m.A*lx, m.Ty+m.D*ly, m.A*lw, m.D*lh)
			} else {
				md.Save()
				md.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
				md.DrawImageIn(outSrc, lx, ly, lw, lh)
				md.Restore()
			}
		})
		if outerSaved {
			d.Restore()
		}
		return
	}

	saved := !plain || s.Alpha < 1 || blended || masked

	if saved {
		d.Save()
	}
	if masked {
		s.Mask.clip(d)
	}
	if blended {
		d.SetComposite(s.Blend)
	}
	if s.Alpha < 1 {
		d.SetAlpha(s.Alpha)
	}
	if plain {
		d.DrawImageIn(outSrc, m.Tx+m.A*lx, m.Ty+m.D*ly, m.A*lw, m.D*lh)
	} else {
		d.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		d.DrawImageIn(outSrc, lx, ly, lw, lh)
	}
	if saved {
		d.Restore()
	}
}

// drawEffectFallback draws a sprite whose atlas has no CPU-readable pixels
// (URI-only). Full dissolve skips drawing; Flash degrades to a per-draw
// multiply tint (DrawTintedImageFrom) so dark silhouettes remain exact and
// neighbors are never affected. A Mesh frame builds its triangles in verts.
func (s *Sprite) drawEffectFallback(d *core.Drawing, img core.ImageSource, reduceFlashes bool, verts *[]core.CanvasVertex) {
	fx := s.Effect
	if fx.Dissolve.fullyDissolved() && fx.Custom == nil {
		return
	}
	hasFlash, flashColor, k := effectiveFlash(fx, reduceFlashes)
	if !hasFlash {
		s.draw(d, img, verts)
		return
	}
	fr, fg, fb, _ := flashColor.Components()
	// Lerp opaque white (identity tint) toward Flash.Color by Strength.
	tr := 1 + (fr-1)*k
	tg := 1 + (fg-1)*k
	tb := 1 + (fb-1)*k
	ta := 1.0
	if s.tinted() {
		sr, sg, sb, sa := s.Tint.Components()
		tr *= sr
		tg *= sg
		tb *= sb
		ta *= sa
	}
	r8 := uint32(toByte8(tr))
	g8 := uint32(toByte8(tg))
	b8 := uint32(toByte8(tb))
	a8 := uint32(toByte8(ta))
	effTint := core.Color(r8<<24 | g8<<16 | b8<<8 | a8)

	cp := *s
	cp.Effect = nil
	cp.Tint = effTint
	cp.draw(d, img, verts)
}

type unpackedPaletteEntry struct {
	fromR, fromG, fromB int
	fromRGB             uint32
	toR, toG, toB, toA  uint8
}

type dissolveNoiseKind uint8

const (
	dissolveNoiseHash dissolveNoiseKind = iota
	dissolveNoiseValue
	dissolveNoiseRGBA
	dissolveNoiseNRGBA
	dissolveNoiseGray
	dissolveNoiseAlpha
	dissolveNoiseGeneric
)

func applyEffectInto(dst *image.RGBA, scratch *effectScratch, src *image.RGBA, sx0, sy0, srcW, srcH, pad int, tint core.Color, fx *Effect, reduceFlashes bool, cm *ColorMatrix) {
	outW, outH := srcW+2*pad, srcH+2*pad
	clear(dst.Pix)

	srcBounds := src.Bounds()
	// Clip (x, y) in [0, srcW) x [0, srcH) against srcBounds once outside the pixel loop.
	xStart := max(0, -sx0)
	xEnd := min(srcW, srcBounds.Dx()-sx0)
	yStart := max(0, -sy0)
	yEnd := min(srcH, srcBounds.Dy()-sy0)

	hasSwap := fx.PaletteSwap.active()
	swapTol := int(fx.PaletteSwap.Tolerance)
	var swapStack [16]unpackedPaletteEntry
	var swaps []unpackedPaletteEntry
	if hasSwap {
		entries := fx.PaletteSwap.Entries
		if len(entries) <= len(swapStack) {
			swaps = swapStack[:len(entries)]
		} else {
			swaps = make([]unpackedPaletteEntry, len(entries))
		}
		for i, entry := range entries {
			er := uint32(entry.From >> 24 & 0xff)
			eg := uint32(entry.From >> 16 & 0xff)
			eb := uint32(entry.From >> 8 & 0xff)
			swaps[i] = unpackedPaletteEntry{
				fromR:   int(er),
				fromG:   int(eg),
				fromB:   int(eb),
				fromRGB: er<<16 | eg<<8 | eb,
				toR:     uint8(entry.To >> 24 & 0xff),
				toG:     uint8(entry.To >> 16 & 0xff),
				toB:     uint8(entry.To >> 8 & 0xff),
				toA:     uint8(entry.To & 0xff),
			}
		}
	}

	hasTint := tint != 0 && tint != untinted
	var tintR, tintG, tintB, tintA float64
	if hasTint {
		tintR, tintG, tintB, tintA = tint.Components()
	}

	hasDissolve := fx.Dissolve.active()
	dissolveFull := hasDissolve && fx.Dissolve.fullyDissolved()
	dissolveThresh := fx.Dissolve.threshold()
	dissolveEdgeW := fx.Dissolve.edgeWidth()
	dissolveEdgeR, dissolveEdgeG, dissolveEdgeB, dissolveEdgeA := fx.Dissolve.EdgeColor.Components()
	hasDissolveEdge := dissolveEdgeW > 0 && dissolveEdgeA > 0
	dissolveEdgeLimit := dissolveThresh + dissolveEdgeW
	dissolveScale := fx.Dissolve.scale()
	dissolveSeed := fx.Dissolve.Seed
	dissolveNoise := fx.Dissolve.Noise
	var noiseBounds image.Rectangle
	var noiseKind dissolveNoiseKind
	var noiseRGBA *image.RGBA
	var noiseNRGBA *image.NRGBA
	var noiseGray *image.Gray
	var noiseAlpha *image.Alpha
	if hasDissolve && !dissolveFull {
		if dissolveNoise != nil {
			noiseBounds = dissolveNoise.Bounds()
		}
		if dissolveNoise != nil && !noiseBounds.Empty() {
			switch img := dissolveNoise.(type) {
			case *image.RGBA:
				noiseKind, noiseRGBA = dissolveNoiseRGBA, img
			case *image.NRGBA:
				noiseKind, noiseNRGBA = dissolveNoiseNRGBA, img
			case *image.Gray:
				noiseKind, noiseGray = dissolveNoiseGray, img
			case *image.Alpha:
				noiseKind, noiseAlpha = dissolveNoiseAlpha, img
			default:
				noiseKind = dissolveNoiseGeneric
			}
		} else if dissolveScale <= 1 {
			noiseKind = dissolveNoiseHash
		} else {
			noiseKind = dissolveNoiseValue
		}
	}

	hasFlash, flashColor, flashK := effectiveFlash(fx, reduceFlashes)
	flashR, flashG, flashB, _ := flashColor.Components()

	if !dissolveFull && xStart < xEnd && yStart < yEnd {
		srcPix := src.Pix
		dstPix := dst.Pix
		srcStride := src.Stride
		dstStride := dst.Stride

		switch {
		case !hasSwap && !hasTint && !hasDissolve && !hasFlash:
			// Copy-only fast path (e.g. Outline-only or Custom-only): skip float64 conversions.
			sRow := src.PixOffset(srcBounds.Min.X+sx0+xStart, srcBounds.Min.Y+sy0+yStart)
			dRow := (yStart+pad)*dstStride + (xStart+pad)*4
			rowBytes := (xEnd - xStart) * 4
			for y := yStart; y < yEnd; y++ {
				for i := 0; i < rowBytes; i += 4 {
					pa := srcPix[sRow+i+3]
					if pa == 0 {
						continue
					}
					dstPix[dRow+i+0] = srcPix[sRow+i+0]
					dstPix[dRow+i+1] = srcPix[sRow+i+1]
					dstPix[dRow+i+2] = srcPix[sRow+i+2]
					dstPix[dRow+i+3] = pa
				}
				sRow += srcStride
				dRow += dstStride
			}

		case !hasSwap && !hasTint && !hasDissolve && hasFlash:
			// Flash-only fast path: operate directly in [0, 255] space without /255 and *255 per channel.
			oneMinusK := 1 - flashK
			fRk := flashR * flashK
			fGk := flashG * flashK
			fBk := flashB * flashK
			sRow := src.PixOffset(srcBounds.Min.X+sx0+xStart, srcBounds.Min.Y+sy0+yStart)
			dRow := (yStart+pad)*dstStride + (xStart+pad)*4
			rowBytes := (xEnd - xStart) * 4
			for y := yStart; y < yEnd; y++ {
				for i := 0; i < rowBytes; i += 4 {
					pa := srcPix[sRow+i+3]
					if pa == 0 {
						continue
					}
					af := float64(pa)
					dstPix[dRow+i+0] = uint8(math.Round(float64(srcPix[sRow+i+0])*oneMinusK + af*fRk))
					dstPix[dRow+i+1] = uint8(math.Round(float64(srcPix[sRow+i+1])*oneMinusK + af*fGk))
					dstPix[dRow+i+2] = uint8(math.Round(float64(srcPix[sRow+i+2])*oneMinusK + af*fBk))
					dstPix[dRow+i+3] = pa
				}
				sRow += srcStride
				dRow += dstStride
			}

		default:
			invSrcW := 1.0 / float64(srcW)
			invSrcH := 1.0 / float64(srcH)
			nbDx := float64(noiseBounds.Dx())
			nbDy := float64(noiseBounds.Dy())
			invScale := 1.0 / dissolveScale
			tintRA := tintR * tintA
			tintGA := tintG * tintA
			tintBA := tintB * tintA
			sRowBase := src.PixOffset(srcBounds.Min.X+sx0, srcBounds.Min.Y+sy0+yStart)

			for y := yStart; y < yEnd; y++ {
				sRow := sRowBase
				sRowBase += srcStride
				dRow := (y + pad) * dstStride

				var ny, y0 int
				var uy float64
				if hasDissolve {
					switch noiseKind {
					case dissolveNoiseValue:
						gy := float64(y) * invScale
						y0 = int(math.Floor(gy))
						fy := gy - float64(y0)
						uy = fy * fy * (3 - 2*fy)
					case dissolveNoiseRGBA, dissolveNoiseNRGBA, dissolveNoiseGray, dissolveNoiseAlpha, dissolveNoiseGeneric:
						v := (float64(y) + 0.5) * invSrcH
						ny = noiseBounds.Min.Y + int(math.Floor(v*nbDy))
						ny = min(max(ny, noiseBounds.Min.Y), noiseBounds.Max.Y-1)
					}
				}

				for x := xStart; x < xEnd; x++ {
					si := sRow + x*4
					pa := srcPix[si+3]
					if pa == 0 {
						continue
					}
					pr := srcPix[si+0]
					pg := srcPix[si+1]
					pb := srcPix[si+2]

					// Stage 1: PaletteSwap (in straight 8-bit sRGB).
					if hasSwap {
						sr, sg, sb := unpremul8(pr, pg, pb, pa)
						if swapTol == 0 {
							rgb := uint32(sr)<<16 | uint32(sg)<<8 | uint32(sb)
							for i := range swaps {
								if swaps[i].fromRGB == rgb {
									pa = uint8((uint16(pa)*uint16(swaps[i].toA) + 127) / 255)
									pr, pg, pb = premul8(swaps[i].toR, swaps[i].toG, swaps[i].toB, pa)
									break
								}
							}
						} else {
							isr, isg, isb := int(sr), int(sg), int(sb)
							for i := range swaps {
								if absInt(isr-swaps[i].fromR) <= swapTol && absInt(isg-swaps[i].fromG) <= swapTol && absInt(isb-swaps[i].fromB) <= swapTol {
									pa = uint8((uint16(pa)*uint16(swaps[i].toA) + 127) / 255)
									pr, pg, pb = premul8(swaps[i].toR, swaps[i].toG, swaps[i].toB, pa)
									break
								}
							}
						}
						if pa == 0 {
							continue
						}
					}

					r := float64(pr) / 255
					g := float64(pg) / 255
					b := float64(pb) / 255
					a := float64(pa) / 255

					// Stage 2: Sprite.Tint (multiply premultiplied channels).
					if hasTint {
						r *= tintRA
						g *= tintGA
						b *= tintBA
						a *= tintA
						if a <= 0 {
							continue
						}
					}

					// Stage 3: Dissolve.
					if hasDissolve {
						var n float64
						switch noiseKind {
						case dissolveNoiseHash:
							n = dissolveHash(x, y, dissolveSeed)
						case dissolveNoiseValue:
							gx := float64(x) * invScale
							x0 := int(math.Floor(gx))
							fx0 := gx - float64(x0)
							ux := fx0 * fx0 * (3 - 2*fx0)
							n00 := dissolveHash(x0, y0, dissolveSeed)
							n10 := dissolveHash(x0+1, y0, dissolveSeed)
							n01 := dissolveHash(x0, y0+1, dissolveSeed)
							n11 := dissolveHash(x0+1, y0+1, dissolveSeed)
							top := n00 + (n10-n00)*ux
							bot := n01 + (n11-n01)*ux
							n = top + (bot-top)*uy
						case dissolveNoiseRGBA:
							nx := min(max(noiseBounds.Min.X+int(math.Floor((float64(x)+0.5)*invSrcW*nbDx)), noiseBounds.Min.X), noiseBounds.Max.X-1)
							ni := noiseRGBA.PixOffset(nx, ny)
							r16 := uint32(noiseRGBA.Pix[ni+0]) * 0x101
							g16 := uint32(noiseRGBA.Pix[ni+1]) * 0x101
							b16 := uint32(noiseRGBA.Pix[ni+2]) * 0x101
							n = (0.2126*float64(r16) + 0.7152*float64(g16) + 0.0722*float64(b16)) / 65535.0
						case dissolveNoiseNRGBA:
							nx := min(max(noiseBounds.Min.X+int(math.Floor((float64(x)+0.5)*invSrcW*nbDx)), noiseBounds.Min.X), noiseBounds.Max.X-1)
							ni := noiseNRGBA.PixOffset(nx, ny)
							na := uint32(noiseNRGBA.Pix[ni+3])
							if na == 255 {
								r16 := uint32(noiseNRGBA.Pix[ni+0]) * 0x101
								g16 := uint32(noiseNRGBA.Pix[ni+1]) * 0x101
								b16 := uint32(noiseNRGBA.Pix[ni+2]) * 0x101
								n = (0.2126*float64(r16) + 0.7152*float64(g16) + 0.0722*float64(b16)) / 65535.0
							} else if na != 0 {
								r16 := (uint32(noiseNRGBA.Pix[ni+0]) * 0x101 * na) / 0xff
								g16 := (uint32(noiseNRGBA.Pix[ni+1]) * 0x101 * na) / 0xff
								b16 := (uint32(noiseNRGBA.Pix[ni+2]) * 0x101 * na) / 0xff
								n = (0.2126*float64(r16) + 0.7152*float64(g16) + 0.0722*float64(b16)) / 65535.0
							}
						case dissolveNoiseGray:
							nx := min(max(noiseBounds.Min.X+int(math.Floor((float64(x)+0.5)*invSrcW*nbDx)), noiseBounds.Min.X), noiseBounds.Max.X-1)
							y16 := float64(uint32(noiseGray.Pix[noiseGray.PixOffset(nx, ny)]) * 0x101)
							n = (0.2126*y16 + 0.7152*y16 + 0.0722*y16) / 65535.0
						case dissolveNoiseAlpha:
							nx := min(max(noiseBounds.Min.X+int(math.Floor((float64(x)+0.5)*invSrcW*nbDx)), noiseBounds.Min.X), noiseBounds.Max.X-1)
							a16 := float64(uint32(noiseAlpha.Pix[noiseAlpha.PixOffset(nx, ny)]) * 0x101)
							n = (0.2126*a16 + 0.7152*a16 + 0.0722*a16) / 65535.0
						default:
							nx := min(max(noiseBounds.Min.X+int(math.Floor((float64(x)+0.5)*invSrcW*nbDx)), noiseBounds.Min.X), noiseBounds.Max.X-1)
							r16, g16, b16, _ := dissolveNoise.At(nx, ny).RGBA()
							n = (0.2126*float64(r16) + 0.7152*float64(g16) + 0.0722*float64(b16)) / 65535.0
						}
						if n < dissolveThresh {
							continue
						}
						if hasDissolveEdge && n < dissolveEdgeLimit {
							r += (dissolveEdgeR*a - r) * dissolveEdgeA
							g += (dissolveEdgeG*a - g) * dissolveEdgeA
							b += (dissolveEdgeB*a - b) * dissolveEdgeA
						}
					}

					// Stage 4: Solid-color Flash / Silhouette.
					if hasFlash {
						r += (flashR*a - r) * flashK
						g += (flashG*a - g) * flashK
						b += (flashB*a - b) * flashK
					}

					di := dRow + (x+pad)*4
					dstPix[di+0] = toByte8(r)
					dstPix[di+1] = toByte8(g)
					dstPix[di+2] = toByte8(b)
					dstPix[di+3] = toByte8(a)
				}
			}
		}
	}

	// Stage 5: Alpha Outline.
	if fx.Outline.active() {
		applyOutline(dst, scratch, outW, outH, fx.Outline)
	}

	// Stage 6: Custom per-pixel hook.
	if fx.Custom != nil {
		for oy := range outH {
			row := oy * dst.Stride
			for ox := range outW {
				i := row + ox*4
				r := float32(dst.Pix[i+0]) / 255
				g := float32(dst.Pix[i+1]) / 255
				b := float32(dst.Pix[i+2]) / 255
				a := float32(dst.Pix[i+3]) / 255
				nr, ng, nb, na := fx.Custom(ox-pad, oy-pad, srcW, srcH, r, g, b, a)
				ca := clampUnit(float64(na))
				dst.Pix[i+0] = toByte8(min(clampUnit(float64(nr)), ca))
				dst.Pix[i+1] = toByte8(min(clampUnit(float64(ng)), ca))
				dst.Pix[i+2] = toByte8(min(clampUnit(float64(nb)), ca))
				dst.Pix[i+3] = toByte8(ca)
			}
		}
	}

	// Stage 7: Optional ColorMatrix (unpremultiplied straight RGBA -> re-premultiplied).
	if cm != nil {
		applyColorMatrixRGBA(dst, *cm)
	}
}

// applyColorMatrixRGBA transforms every premultiplied pixel of dst through m in place, rounding to 8 bits as the CPU effect path does.
func applyColorMatrixRGBA(dst *image.RGBA, m ColorMatrix) {
	scm := sanitizeColorMatrix(m)
	hasAlphaOffset := scm[19] != 0
	dstPix := dst.Pix
	w := dst.Rect.Dx()
	for y := dst.Rect.Min.Y; y < dst.Rect.Max.Y; y++ {
		row := dst.PixOffset(dst.Rect.Min.X, y)
		for ox := range w {
			i := row + ox*4
			pa := dstPix[i+3]
			if pa == 0 && !hasAlphaOffset {
				continue
			}
			nr, ng, nb, na := applyColorMatrixPremul(
				float64(dstPix[i+0])/255,
				float64(dstPix[i+1])/255,
				float64(dstPix[i+2])/255,
				float64(pa)/255,
				scm,
			)
			dstPix[i+0] = toByte8(nr)
			dstPix[i+1] = toByte8(ng)
			dstPix[i+2] = toByte8(nb)
			dstPix[i+3] = toByte8(na)
		}
	}
}

// hasOtherSeedInRadius reports whether any pixel (nx, ny) != (x, y) within squared distance rSqInt has mask >= thresh.
// Used only for translucent pixels whose own alpha is already >= thresh so isolated translucent dots match exact neighbor semantics.
func hasOtherSeedInRadius(mask []uint8, w, h, x, y, rCeil, rSqInt int, thresh uint8) bool {
	mRow := y * w
	if (x > 0 && mask[mRow+x-1] >= thresh) ||
		(x+1 < w && mask[mRow+x+1] >= thresh) ||
		(y > 0 && mask[mRow-w+x] >= thresh) ||
		(y+1 < h && mask[mRow+w+x] >= thresh) {
		return true
	}
	y0 := max(0, y-rCeil)
	y1 := min(h-1, y+rCeil)
	x0 := max(0, x-rCeil)
	x1 := min(w-1, x+rCeil)
	for ny := y0; ny <= y1; ny++ {
		dy := ny - y
		dy2 := dy * dy
		nRow := ny * w
		for nx := x0; nx <= x1; nx++ {
			if nx == x && ny == y {
				continue
			}
			dx := nx - x
			if dx*dx+dy2 <= rSqInt && mask[nRow+nx] >= thresh {
				return true
			}
		}
	}
	return false
}

func applyOutline(dst *image.RGBA, scratch *effectScratch, w, h int, o Outline) {
	n := w * h
	if cap(scratch.alpha) < n {
		scratch.alpha = make([]uint8, n)
	}
	mask := scratch.alpha[:n]
	dstPix := dst.Pix
	dstStride := dst.Stride
	for y := range h {
		row := y * dstStride
		mRow := y * w
		for x := range w {
			mask[mRow+x] = dstPix[row+x*4+3]
		}
	}

	thick := o.thickness()
	radius := max(thick, 1.0)
	rCeil := int(math.Ceil(radius))
	rSqInt := int(math.Floor(radius*radius + 1e-6))

	thresh := o.thresholdByte()
	or, og, ob, oa := o.Color.Components()
	if thick < 1 {
		oa *= thick
	}
	opR, opG, opB, opA := or*oa, og*oa, ob*oa, oa
	opR8, opG8, opB8, opA8 := toByte8(opR), toByte8(opG), toByte8(opB), toByte8(opA)

	// Fast path for rSqInt == 1 (Thickness <= sqrt(2) - eps, including 1px outlines): 4 cardinal neighbors only.
	if rSqInt == 1 {
		for y := range h {
			mRow := y * w
			dRow := y * dstStride
			for x := range w {
				sa := mask[mRow+x]
				if sa == 255 {
					continue
				}
				hit := (x > 0 && mask[mRow+x-1] >= thresh) ||
					(x+1 < w && mask[mRow+x+1] >= thresh) ||
					(y > 0 && mask[mRow-w+x] >= thresh) ||
					(y+1 < h && mask[mRow+w+x] >= thresh)
				if !hit {
					continue
				}
				di := dRow + x*4
				if sa == 0 {
					dstPix[di+0] = opR8
					dstPix[di+1] = opG8
					dstPix[di+2] = opB8
					dstPix[di+3] = opA8
					continue
				}
				invA := 1 - float64(sa)/255
				sr := float64(dstPix[di+0]) / 255
				sg := float64(dstPix[di+1]) / 255
				sb := float64(dstPix[di+2]) / 255
				saF := float64(sa) / 255
				dstPix[di+0] = toByte8(sr + opR*invA)
				dstPix[di+1] = toByte8(sg + opG*invA)
				dstPix[di+2] = toByte8(sb + opB*invA)
				dstPix[di+3] = toByte8(saF + opA*invA)
			}
		}
		return
	}

	// Exact 2-pass 1D squared Euclidean Distance Transform in O(W*H).
	if cap(scratch.vert) < n {
		scratch.vert = make([]uint8, n)
	}
	vert := scratch.vert[:n]
	capDist := uint8(rCeil + 1)

	// Pass 1a: top-to-bottom vertical distance to nearest seed, capped at rCeil+1.
	for x := range w {
		if mask[x] >= thresh {
			vert[x] = 0
		} else {
			vert[x] = capDist
		}
	}
	for y := 1; y < h; y++ {
		mRow := y * w
		prevRow := mRow - w
		for x := range w {
			if mask[mRow+x] >= thresh {
				vert[mRow+x] = 0
			} else {
				v := vert[prevRow+x] + 1
				if v > capDist {
					v = capDist
				}
				vert[mRow+x] = v
			}
		}
	}
	// Pass 1b: bottom-to-top vertical distance refinement.
	for y := h - 2; y >= 0; y-- {
		mRow := y * w
		nextRow := mRow + w
		for x := range w {
			v := vert[nextRow+x] + 1
			if v < vert[mRow+x] {
				vert[mRow+x] = v
			}
		}
	}

	// Pass 2: exact 1D squared EDT along each row via Felzenszwalb-Huttenlocher parabola lower envelope.
	if cap(scratch.edtV) < w {
		scratch.edtV = make([]int, w)
	}
	if cap(scratch.edtFV) < w {
		scratch.edtFV = make([]int, w)
	}
	if cap(scratch.edtZ) < w+1 {
		scratch.edtZ = make([]int, w+1)
	}
	edtV := scratch.edtV[:w]
	edtFV := scratch.edtFV[:w]
	edtZ := scratch.edtZ[:w+1]

	for y := range h {
		mRow := y * w
		k := -1
		for q := range w {
			dv := int(vert[mRow+q])
			if dv > rCeil {
				continue
			}
			fq := dv * dv
			if k < 0 {
				k = 0
				edtV[0] = q
				edtFV[0] = fq
				edtZ[0] = math.MinInt
				continue
			}
			for {
				p := edtV[k]
				num := (fq + q*q) - (edtFV[k] + p*p)
				den := 2 * (q - p)
				var s int
				if num >= 0 {
					s = (num + den - 1) / den
				} else {
					s = num / den
				}
				if s > edtZ[k] {
					k++
					edtV[k] = q
					edtFV[k] = fq
					edtZ[k] = s
					break
				}
				k--
			}
		}
		if k < 0 {
			continue
		}
		edtZ[k+1] = math.MaxInt
		dRow := y * dstStride
		idx := 0
		for x := range w {
			for edtZ[idx+1] <= x {
				idx++
			}
			sa := mask[mRow+x]
			if sa == 255 {
				continue
			}
			dx := x - edtV[idx]
			if dx*dx+edtFV[idx] > rSqInt {
				continue
			}
			if sa >= thresh && !hasOtherSeedInRadius(mask, w, h, x, y, rCeil, rSqInt, thresh) {
				continue
			}
			di := dRow + x*4
			if sa == 0 {
				dstPix[di+0] = opR8
				dstPix[di+1] = opG8
				dstPix[di+2] = opB8
				dstPix[di+3] = opA8
				continue
			}
			// Composite translucent sprite pixel over the outline color.
			invA := 1 - float64(sa)/255
			sr := float64(dstPix[di+0]) / 255
			sg := float64(dstPix[di+1]) / 255
			sb := float64(dstPix[di+2]) / 255
			saF := float64(sa) / 255
			dstPix[di+0] = toByte8(sr + opR*invA)
			dstPix[di+1] = toByte8(sg + opG*invA)
			dstPix[di+2] = toByte8(sb + opB*invA)
			dstPix[di+3] = toByte8(saF + opA*invA)
		}
	}
}

// dissolveHash returns a deterministic value in [0, 1) for cell (x, y) and seed.
func dissolveHash(x, y int, seed uint32) float64 {
	h := uint32(x)*374761393 + uint32(y)*668265263 + seed*2246822519 + 3266489917
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h&0x00ffffff) / float64(0x01000000)
}

func unpremul8(pr, pg, pb, pa uint8) (sr, sg, sb uint8) {
	switch pa {
	case 0:
		return 0, 0, 0
	case 255:
		return pr, pg, pb
	default:
		a := uint32(pa)
		half := a / 2
		return uint8(min(255, (uint32(pr)*255+half)/a)),
			uint8(min(255, (uint32(pg)*255+half)/a)),
			uint8(min(255, (uint32(pb)*255+half)/a))
	}
}

func premul8(sr, sg, sb, pa uint8) (pr, pg, pb uint8) {
	switch pa {
	case 0:
		return 0, 0, 0
	case 255:
		return sr, sg, sb
	default:
		a := uint16(pa)
		return uint8((uint16(sr)*a + 127) / 255),
			uint8((uint16(sg)*a + 127) / 255),
			uint8((uint16(sb)*a + 127) / 255)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampUnit(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func toByte8(v float64) uint8 {
	return uint8(math.Round(clampUnit(v) * 255))
}
