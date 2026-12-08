// Package gametest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gametest provides deterministic software rendering of nsgo Canvas
// draw operations, golden PNG comparison, and visual diff generation for tests.
package gametest

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/nsgo/core"
)

var updateGolden = flag.Bool("update-golden", false, "update golden PNG test fixtures")

// DefaultGoldenDir is the relative directory used by AssertGolden and AssertOpsGolden.
const DefaultGoldenDir = "testdata/golden"

// RenderOptions configures optional inputs for RenderOps.
type RenderOptions struct {
	// Background fills the output image before replaying ops.
	// The zero value leaves the canvas transparent.
	Background color.RGBA
	// Images resolves core.ImageSource.URI values referenced by DrawImage ops
	// when neither Pixels nor Data is set on the ImageSource.
	Images map[string]image.Image
	// ColorVision, when set to a non-normal mode (such as a11y.VisionProtanopia,
	// a11y.VisionDeuteranopia, or a11y.VisionTritanopia), passes the rasterized
	// frame through the color-vision filter so tests can render goldens under
	// deficiency simulation or daltonization correction.
	ColorVision a11y.ColorVision
	// ColorVisionSeverity sets the filter strength in [0, 1]. When zero and
	// ColorVision is active, it defaults to 1.0 (full deficiency).
	ColorVisionSeverity float64
	// ColorVisionCorrect applies daltonization correction instead of simulation
	// when ColorVision is active.
	ColorVisionCorrect bool
}

// RenderOps deterministically rasterizes the operations a core.Drawing records into an RGBA image of size width by height pixels. It supports source-over and additive CompositeLighter blending, and bitmap FillText and StrokeText with recorded alignment and baseline offsets. Other composite modes currently follow source-over.
//
// Supported operations include Save, Restore, Translate, Scale, Rotate, Transform, SetTransform, SetAlpha, SetFillColor, SetStrokeColor, SetLineWidth, Clear, Rect + Fill/Stroke (including FillRect and StrokeRect), polygon paths (MoveTo, LineTo, ClosePath + Fill/Stroke), DrawImage / DrawImageIn / DrawImageFrom, DrawAtlas, and DrawVertices. Images and atlas sprites resolve against the drawing's own buffers, as the DrawOp.ImageIndex and DrawOp.SpriteStart indexes require.
func RenderOps(width, height int, d *core.Drawing, opts ...RenderOptions) *image.RGBA {
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	var opt RenderOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	dst := renderOps(width, height, d, opt, 1, 0)
	if opt.ColorVision != a11y.VisionNormal {
		sev := opt.ColorVisionSeverity
		if sev == 0 {
			sev = 1.0
		}
		dst = ApplyColorVision(dst, opt.ColorVision, sev, opt.ColorVisionCorrect)
	}
	return dst
}

func renderOps(width, height int, d *core.Drawing, opt RenderOptions, initScale float64, offscreenDepth int) *image.RGBA {
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	if d == nil {
		d = &core.Drawing{}
	}

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	if opt.Background != (color.RGBA{}) {
		for y := 0; y < height; y++ {
			row := dst.Pix[y*dst.Stride:]
			for x := 0; x < width; x++ {
				off := x * 4
				row[off] = opt.Background.R
				row[off+1] = opt.Background.G
				row[off+2] = opt.Background.B
				row[off+3] = opt.Background.A
			}
		}
	}

	type state struct {
		m           affine
		alpha       float64
		fillColor   core.Color
		strokeColor core.Color
		lineWidth   float64
		dash        []float64
		composite   core.CompositeOp
		shadowColor core.Color
		shadowDX    float64
		shadowDY    float64
		shadowBlur  float64
	}
	type pathRect struct {
		x, y, w, h float64
		m          affine
	}
	type offscreenKey struct {
		id  uint64
		ver uint64
	}

	cur := state{
		m:           affine{a: initScale, d: initScale},
		alpha:       1,
		fillColor:   core.RGB(0x000000),
		strokeColor: core.RGB(0x000000),
		lineWidth:   1,
		composite:   core.CompositeSourceOver,
	}
	var stack []state
	var rects []pathRect
	var subs []pathSub
	var curSub []pathPt
	decoded := make(map[string]image.Image)
	offscreens := make(map[offscreenKey]image.Image)

	resolveImage := func(src *core.ImageSource) image.Image {
		if src == nil {
			return nil
		}
		if src.Offscreen != nil {
			const maxOffscreenDepth = 8
			if offscreenDepth >= maxOffscreenDepth || src.Offscreen.Drawing == nil {
				return nil
			}
			key := offscreenKey{id: src.Offscreen.ID, ver: src.Offscreen.Version}
			if img, ok := offscreens[key]; ok {
				return img
			}
			pw, ph := src.Offscreen.PixelSize()
			if pw <= 0 || ph <= 0 {
				return nil
			}
			scale := float64(src.Offscreen.EffectiveScale())
			img := renderOps(pw, ph, src.Offscreen.Drawing, RenderOptions{Images: opt.Images}, scale, offscreenDepth+1)
			offscreens[key] = img
			return img
		}
		if src.Pixels != nil {
			return src.Pixels
		}
		if len(src.Data) > 0 {
			key := string(src.Data)
			if img, ok := decoded[key]; ok {
				return img
			}
			img, _, err := image.Decode(bytes.NewReader(src.Data))
			if err != nil {
				return nil
			}
			decoded[key] = img
			return img
		}
		if src.URI != "" && opt.Images != nil {
			return opt.Images[src.URI]
		}
		return nil
	}

	for i := range d.Ops {
		op := d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			saved := cur
			if len(cur.dash) > 0 {
				saved.dash = slices.Clone(cur.dash)
			}
			stack = append(stack, saved)
		case core.DrawRestore:
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
		case core.DrawTranslate:
			cur.m = cur.m.mul(affine{a: 1, d: 1, e: float64(op.X), f: float64(op.Y)})
		case core.DrawScale:
			cur.m = cur.m.mul(affine{a: float64(op.X), d: float64(op.Y)})
		case core.DrawRotate:
			sin, cos := math.Sincos(float64(op.A))
			cur.m = cur.m.mul(affine{a: cos, b: sin, c: -sin, d: cos})
		case core.DrawTransform:
			cur.m = cur.m.mul(affine{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			})
		case core.DrawSetTransform:
			cur.m = affine{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			}
		case core.DrawAlpha:
			cur.alpha = clamp01(float64(op.A))
		case core.DrawFillColor:
			cur.fillColor = op.Color
		case core.DrawStrokeColor:
			cur.strokeColor = op.Color
		case core.DrawLineWidth:
			if op.W > 0 {
				cur.lineWidth = float64(op.W)
			}
		case core.DrawLineDash:
			cur.dash = nil
			if op.Dash != nil && len(*op.Dash) > 0 {
				d := make([]float64, 0, len(*op.Dash))
				for _, v := range *op.Dash {
					if v > 0 {
						d = append(d, float64(v))
					}
				}
				if len(d) > 0 {
					if len(d)%2 == 1 {
						d = append(d, d...)
					}
					cur.dash = d
				}
			}
		case core.DrawComposite:
			cur.composite = op.Composite
		case core.DrawShadow:
			cur.shadowColor = op.Color
			cur.shadowDX = float64(op.X)
			cur.shadowDY = float64(op.Y)
			if r := float64(op.R); r > 0 && !math.IsInf(r, 0) {
				cur.shadowBlur = min(r, 64)
			} else {
				cur.shadowBlur = 0
			}
		case core.DrawBeginPath:
			rects = rects[:0]
			subs = subs[:0]
			curSub = nil
		case core.DrawRect:
			rects = append(rects, pathRect{
				x: float64(op.X), y: float64(op.Y),
				w: float64(op.W), h: float64(op.H),
				m: cur.m,
			})
		case core.DrawRoundRect:
			if sub, ok := buildRoundRectSub(cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H), float64(op.R)); ok {
				subs = append(subs, sub)
			}
		case core.DrawArc:
			if pts := buildArcPoints(cur.m, float64(op.X), float64(op.Y), float64(op.R), float64(op.R), float64(op.A0), float64(op.A1), op.CCW); len(pts) > 0 {
				curSub = append(curSub, pts...)
			}
		case core.DrawEllipse:
			rx, ry := float64(op.R), float64(op.RY)
			if ry == 0 {
				ry = rx
			}
			if pts := buildArcPoints(cur.m, float64(op.X), float64(op.Y), rx, ry, 0, 2*math.Pi, false); len(pts) > 0 {
				subs = append(subs, pathSub{pts: pts, closed: true})
			}
		case core.DrawMoveTo:
			if len(curSub) > 0 {
				subs = append(subs, pathSub{pts: curSub})
			}
			px, py := cur.m.apply(float64(op.X), float64(op.Y))
			curSub = []pathPt{{x: px, y: py}}
		case core.DrawLineTo:
			px, py := cur.m.apply(float64(op.X), float64(op.Y))
			curSub = append(curSub, pathPt{x: px, y: py})
		case core.DrawClosePath:
			if len(curSub) > 0 {
				subs = append(subs, pathSub{pts: curSub, closed: true})
				curSub = nil
			}
		case core.DrawFill:
			if cur.shadowColor != 0 && cur.shadowColor != core.Transparent {
				shR, shG, shB, shA := premulFromColor(cur.shadowColor, cur.alpha)
				if shA > 0 {
					shShift := affine{a: 1, d: 1, e: cur.shadowDX, f: cur.shadowDY}
					for _, r := range rects {
						fillTransformedRect(dst, shShift.mul(r.m), r.x, r.y, r.w, r.h, shR, shG, shB, shA, cur.composite)
					}
				}
			}
			sr, sg, sb, sa := premulFromColor(cur.fillColor, cur.alpha)
			if sa <= 0 {
				continue
			}
			for _, r := range rects {
				fillTransformedRect(dst, r.m, r.x, r.y, r.w, r.h, sr, sg, sb, sa, cur.composite)
			}
			if len(subs) > 0 || len(curSub) >= 3 {
				all := subs
				if len(curSub) >= 3 {
					all = append(slices.Clone(subs), pathSub{pts: curSub, closed: true})
				}
				fillPolygons(dst, all, op.EvenOdd, sr, sg, sb, sa, cur.composite)
			}
		case core.DrawStroke:
			sr, sg, sb, sa := premulFromColor(cur.strokeColor, cur.alpha)
			if sa <= 0 || cur.lineWidth <= 0 {
				continue
			}
			scale := cur.m.scale()
			lw := cur.lineWidth * scale
			scaledDash := scaleDashPattern(cur.dash, scale)
			for _, r := range rects {
				if len(scaledDash) > 0 {
					x, y, w, h := normalizeRect(r.x, r.y, r.w, r.h)
					p0x, p0y := r.m.apply(x, y)
					p1x, p1y := r.m.apply(x+w, y)
					p2x, p2y := r.m.apply(x+w, y+h)
					p3x, p3y := r.m.apply(x, y+h)
					rSub := []pathSub{{
						pts:    []pathPt{{p0x, p0y}, {p1x, p1y}, {p2x, p2y}, {p3x, p3y}},
						closed: true,
					}}
					strokePolygonsDashed(dst, rSub, lw, scaledDash, sr, sg, sb, sa, cur.composite)
				} else {
					strokeTransformedRect(dst, r.m, r.x, r.y, r.w, r.h, cur.lineWidth, sr, sg, sb, sa, cur.composite)
				}
			}
			if len(subs) > 0 || len(curSub) >= 2 {
				all := subs
				if len(curSub) >= 2 {
					all = append(slices.Clone(subs), pathSub{pts: curSub})
				}
				if len(scaledDash) > 0 {
					strokePolygonsDashed(dst, all, lw, scaledDash, sr, sg, sb, sa, cur.composite)
				} else {
					strokePolygons(dst, all, lw, sr, sg, sb, sa, cur.composite)
				}
			}
		case core.DrawFillText, core.DrawStrokeText:
			if op.Text == "" {
				continue
			}
			textColor := cur.fillColor
			strokeRadius := 0
			if op.Kind == core.DrawStrokeText {
				textColor = cur.strokeColor
				if r := math.Round(cur.lineWidth * cur.m.scale() / 2); r > 1 && !math.IsInf(r, 0) {
					strokeRadius = min(int(r), 64)
				} else {
					strokeRadius = 1
				}
			}
			px, py := cur.m.apply(float64(op.X+op.X1), float64(op.Y+op.Y1))
			scale := max(1, int(math.Round(cur.m.scale())))
			tx, ty := int(math.Round(px)), int(math.Round(py))-7*scale
			if cur.shadowColor != 0 && cur.shadowColor != core.Transparent {
				shR, shG, shB, shA := premulFromColor(cur.shadowColor, cur.alpha)
				if shA > 0 {
					sx := tx + int(math.Round(cur.shadowDX))
					sy := ty + int(math.Round(cur.shadowDY))
					drawBitmapTextStyled(dst, sx, sy, op.Text, shR, shG, shB, shA, scale, strokeRadius, cur.shadowBlur, cur.composite)
				}
			}
			sr, sg, sb, sa := premulFromColor(textColor, cur.alpha)
			if sa <= 0 {
				continue
			}
			drawBitmapTextStyled(dst, tx, ty, op.Text, sr, sg, sb, sa, scale, strokeRadius, 0, cur.composite)
		case core.DrawClear:
			clearTransformedRect(dst, cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H))
		case core.DrawImage:
			if cur.alpha <= 0 {
				continue
			}
			src := d.Image(&op)
			img := resolveImage(src)
			if img == nil {
				continue
			}
			b := img.Bounds()
			if b.Empty() {
				continue
			}
			sx, sy, sw, sh := float64(op.X1), float64(op.Y1), float64(op.X2), float64(op.Y2)
			dx, dy, dw, dh := float64(op.X), float64(op.Y), float64(op.W), float64(op.H)
			if src != nil && src.Offscreen != nil {
				scale := float64(src.Offscreen.EffectiveScale())
				if sw == 0 && sh == 0 {
					sw, sh = float64(b.Dx()), float64(b.Dy())
					if dw == 0 && dh == 0 {
						dw, dh = float64(src.Offscreen.Size.Width), float64(src.Offscreen.Size.Height)
					}
				} else {
					if dw == 0 && dh == 0 {
						dw, dh = sw, sh
					}
					sx, sy, sw, sh = sx*scale, sy*scale, sw*scale, sh*scale
				}
			} else {
				if sw == 0 && sh == 0 {
					sw, sh = float64(b.Dx()), float64(b.Dy())
				}
				if dw == 0 && dh == 0 {
					dw, dh = sw, sh
				}
			}
			drawTransformedImage(dst, cur.m, img, sx, sy, sw, sh, dx, dy, dw, dh, cur.alpha, op.Tinted, op.Color, cur.composite)
		case core.DrawAtlas:
			if cur.alpha <= 0 {
				continue
			}
			src := d.Image(&op)
			if src == nil {
				continue
			}
			img := resolveImage(src)
			if img == nil || img.Bounds().Empty() {
				continue
			}
			srcScale := 1.0
			if src.Offscreen != nil {
				srcScale = float64(src.Offscreen.EffectiveScale())
			}
			for _, s := range d.AtlasSprites(&op) {
				alpha := cur.alpha * float64(s.Alpha)
				if alpha <= 0 {
					continue
				}
				t := s.Transform
				m := cur.m.mul(affine{
					a: float64(t.SCos), b: float64(t.SSin),
					c: -float64(t.SSin), d: float64(t.SCos),
					e: float64(t.TX), f: float64(t.TY),
				})
				sw, sh := float64(s.Rect.Size.Width), float64(s.Rect.Size.Height)
				drawTransformedImage(dst, m, img, float64(s.Rect.Origin.X)*srcScale, float64(s.Rect.Origin.Y)*srcScale, sw*srcScale, sh*srcScale, 0, 0, sw, sh, alpha, false, 0, cur.composite)
			}
		case core.DrawVertices:
			vertices := d.MeshVertices(&op)
			if cur.alpha <= 0 || len(vertices) < 3 {
				continue
			}
			src := d.Image(&op)
			if src == nil {
				continue
			}
			img := resolveImage(src)
			if img == nil || img.Bounds().Empty() {
				continue
			}
			b := img.Bounds()
			ptsW, ptsH := float64(b.Dx()), float64(b.Dy())
			if src.Offscreen != nil {
				if src.Offscreen.Size.Width > 0 && src.Offscreen.Size.Height > 0 {
					ptsW = float64(src.Offscreen.Size.Width)
					ptsH = float64(src.Offscreen.Size.Height)
				}
			} else if src.Size.Width > 0 && src.Size.Height > 0 {
				ptsW = float64(src.Size.Width)
				ptsH = float64(src.Size.Height)
			}
			if !(ptsW > 0) || !(ptsH > 0) || math.IsInf(ptsW, 0) || math.IsInf(ptsH, 0) {
				continue
			}
			drawVerticesMesh(dst, cur.m, img, ptsW, ptsH, vertices, cur.alpha, op.Sampling == core.ImageSamplingNearest, cur.composite)
		}
	}

	return dst
}

// DiffImage compares got and want pixel by pixel and returns a visual diff
// image along with the count of mismatched pixels.
//
// Matching pixels are rendered as a dimmed grayscale context; mismatched pixels
// (including pixels outside either image's bounds when dimensions differ) are
// highlighted in solid magenta (#ff00ff).
func DiffImage(got, want image.Image) (diff *image.RGBA, mismatchedPixels int) {
	var gw, gh, ww, wh int
	var gb, wb image.Rectangle
	if got != nil {
		gb = got.Bounds()
		gw, gh = gb.Dx(), gb.Dy()
	}
	if want != nil {
		wb = want.Bounds()
		ww, wh = wb.Dx(), wb.Dy()
	}

	w := max(gw, ww)
	h := max(gh, wh)
	diff = image.NewRGBA(image.Rect(0, 0, w, h))

	magenta := color.RGBA{R: 255, G: 0, B: 255, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			inGot := x < gw && y < gh
			inWant := x < ww && y < wh
			if !inGot || !inWant {
				mismatchedPixels++
				diff.SetRGBA(x, y, magenta)
				continue
			}
			gr, gg, gbVal, ga := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()
			wr, wg, wbVal, wa := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			if gr != wr || gg != wg || gbVal != wbVal || ga != wa {
				mismatchedPixels++
				diff.SetRGBA(x, y, magenta)
				continue
			}
			// Dimmed grayscale context for unchanged pixels.
			lum := (299*(gr>>8) + 587*(gg>>8) + 114*(gbVal>>8)) / 1000
			dim := uint8(lum / 3)
			alpha := uint8(ga >> 8)
			diff.SetRGBA(x, y, color.RGBA{R: dim, G: dim, B: dim, A: alpha})
		}
	}
	return diff, mismatchedPixels
}

// GoldenTolerance controls the accepted differences for AssertGoldenTolerant. Channel is the maximum per-channel 8-bit difference that still matches. MaxPixels allows that many pixels beyond Channel. MaxRatio allows a fraction of the compared image to differ. The larger pixel limit is used when both MaxPixels and MaxRatio are set. A size difference between the frame and the golden is never tolerated.
type GoldenTolerance struct {
	Channel   uint8
	MaxPixels int
	MaxRatio  float64
}

// DiffImageTolerant compares got and want with a per-channel tolerance and marks only pixels beyond that tolerance in the returned visual diff. Pixels covered by only one of the two images count as mismatches.
func DiffImageTolerant(got, want image.Image, channel uint8) (diff *image.RGBA, mismatchedPixels int) {
	var gw, gh, ww, wh int
	var gb, wb image.Rectangle
	if got != nil {
		gb = got.Bounds()
		gw, gh = gb.Dx(), gb.Dy()
	}
	if want != nil {
		wb = want.Bounds()
		ww, wh = wb.Dx(), wb.Dy()
	}
	w := max(gw, ww)
	h := max(gh, wh)
	diff = image.NewRGBA(image.Rect(0, 0, w, h))
	magenta := color.RGBA{R: 255, G: 0, B: 255, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			inGot := x < gw && y < gh
			inWant := x < ww && y < wh
			if !inGot || !inWant {
				mismatchedPixels++
				diff.SetRGBA(x, y, magenta)
				continue
			}
			gr, gg, gbVal, ga := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()
			wr, wg, wbVal, wa := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			valuesGot := [4]uint8{uint8(gr >> 8), uint8(gg >> 8), uint8(gbVal >> 8), uint8(ga >> 8)}
			valuesWant := [4]uint8{uint8(wr >> 8), uint8(wg >> 8), uint8(wbVal >> 8), uint8(wa >> 8)}
			mismatch := false
			for i := range valuesGot {
				delta := int(valuesGot[i]) - int(valuesWant[i])
				if delta > int(channel) || delta < -int(channel) {
					mismatch = true
					break
				}
			}
			if mismatch {
				mismatchedPixels++
				diff.SetRGBA(x, y, magenta)
				continue
			}
			lum := (299*(gr>>8) + 587*(gg>>8) + 114*(gbVal>>8)) / 1000
			dim := uint8(lum / 3)
			diff.SetRGBA(x, y, color.RGBA{R: dim, G: dim, B: dim, A: uint8(ga >> 8)})
		}
	}
	return diff, mismatchedPixels
}

// ShouldUpdateGolden reports whether golden updates are enabled via the
// -update-golden flag or the UPDATE_GOLDEN environment variable.
func ShouldUpdateGolden() bool {
	if *updateGolden {
		return true
	}
	v := strings.TrimSpace(strings.ToLower(os.Getenv("UPDATE_GOLDEN")))
	return v == "1" || v == "true" || v == "yes"
}

// GoldenPath returns the standard golden PNG file path under dir for name.
func GoldenPath(dir, name string) string {
	if dir == "" {
		dir = DefaultGoldenDir
	}
	if !strings.HasSuffix(name, ".png") {
		name += ".png"
	}
	return filepath.Join(dir, filepath.FromSlash(name))
}

// WritePNG encodes img as a PNG file at path, creating parent directories as needed.
func WritePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// ReadPNG opens and decodes a PNG image from path.
func ReadPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

// roundTripPNG encodes img with PNG's pixel conversion and decodes it back so
// comparisons happen in the color space stored on disk (for example,
// premultiplied *image.RGBA pixels with partial alpha match a freshly written
// non-premultiplied PNG). Empty images are returned unchanged so DiffImage can
// report the dimension mismatch.
func roundTripPNG(img image.Image) (image.Image, error) {
	if img.Bounds().Empty() {
		return img, nil
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return png.Decode(&buf)
}

// goldenFailurePaths returns the paths where AssertGoldenAt writes the actual
// (<name>.got.png) and visual diff (<name>.diff.png) images on mismatch.
//
// When GOLDEN_DIFF_DIR is set, artifacts are placed under that directory
// (preserving subdirectories below DefaultGoldenDir when applicable). Otherwise
// they are written beside goldenPath so they outlive the test.
func goldenFailurePaths(goldenPath string) (gotPath, diffPath string) {
	base := strings.TrimSuffix(filepath.Base(goldenPath), ".png")
	outDir := filepath.Dir(goldenPath)
	if envDir := strings.TrimSpace(os.Getenv("GOLDEN_DIFF_DIR")); envDir != "" {
		outDir = envDir
		if !filepath.IsAbs(goldenPath) {
			clean := filepath.Clean(goldenPath)
			if rel, err := filepath.Rel(DefaultGoldenDir, filepath.Dir(clean)); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				outDir = filepath.Join(envDir, rel)
			}
		}
	}
	return filepath.Join(outDir, base+".got.png"), filepath.Join(outDir, base+".diff.png")
}

// CompareGolden compares got against the PNG stored at goldenPath.
//
// When update is true, got is written to goldenPath and CompareGolden returns
// (nil, 0, nil). When update is false, CompareGolden decodes goldenPath,
// round-trips got through PNG encoding and decoding so comparison runs in the
// space stored on disk, and returns DiffImage(gotPNG, want).
func CompareGolden(got image.Image, goldenPath string, update bool) (*image.RGBA, int, error) {
	if got == nil {
		return nil, 0, errors.New("gametest: got image is nil")
	}
	if update {
		if err := WritePNG(goldenPath, got); err != nil {
			return nil, 0, fmt.Errorf("gametest: write golden %s: %w", goldenPath, err)
		}
		return nil, 0, nil
	}
	want, err := ReadPNG(goldenPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, fmt.Errorf("gametest: golden %s not found (re-run with -update-golden or UPDATE_GOLDEN=1 to create it)", goldenPath)
		}
		return nil, 0, fmt.Errorf("gametest: read golden %s: %w", goldenPath, err)
	}
	gotPNG, err := roundTripPNG(got)
	if err != nil {
		return nil, 0, fmt.Errorf("gametest: encode got image for %s: %w", goldenPath, err)
	}
	diff, mismatched := DiffImage(gotPNG, want)
	return diff, mismatched, nil
}

// AssertGolden compares got against testdata/golden/<name>.png and fails t on
// mismatch, writing <name>.got.png and <name>.diff.png beside the golden (or
// under GOLDEN_DIFF_DIR when set) so they outlive the test for inspection.
func AssertGolden(t testing.TB, name string, got image.Image) {
	t.Helper()
	AssertGoldenAt(t, GoldenPath(DefaultGoldenDir, name), got)
}

// AssertGoldenAt compares got against goldenPath and fails t on mismatch,
// writing <name>.got.png and <name>.diff.png beside goldenPath (or under
// GOLDEN_DIFF_DIR when set) so they remain on disk after the test ends. On a
// passing or updating run, any stale failure images at those paths are removed.
func AssertGoldenAt(t testing.TB, goldenPath string, got image.Image) {
	t.Helper()
	diff, mismatched, err := CompareGolden(got, goldenPath, ShouldUpdateGolden())
	if err != nil {
		t.Fatal(err)
	}
	gotPath, diffPath := goldenFailurePaths(goldenPath)
	if mismatched == 0 {
		_ = os.Remove(gotPath)
		_ = os.Remove(diffPath)
		return
	}
	var writeErrs []string
	if err := WritePNG(gotPath, got); err != nil {
		writeErrs = append(writeErrs, fmt.Sprintf("write %s: %v", gotPath, err))
	}
	if err := WritePNG(diffPath, diff); err != nil {
		writeErrs = append(writeErrs, fmt.Sprintf("write %s: %v", diffPath, err))
	}
	if len(writeErrs) > 0 {
		t.Fatalf("golden mismatch for %s: %d mismatched pixel(s) (got=%s diff=%s; artifact write error: %s; re-run with -update-golden or UPDATE_GOLDEN=1 if intentional)",
			goldenPath, mismatched, gotPath, diffPath, strings.Join(writeErrs, "; "))
	}
	t.Fatalf("golden mismatch for %s: %d mismatched pixel(s) (got=%s diff=%s; re-run with -update-golden or UPDATE_GOLDEN=1 if intentional)",
		goldenPath, mismatched, gotPath, diffPath)
}

// AssertGoldenTolerant compares got against goldenPath using tol. A frame whose size differs from the golden's always fails, whatever the tolerance. Otherwise pixels beyond tol.Channel are accepted up to the larger of MaxPixels and MaxRatio of the image. On failure, the actual and diff PNGs are written beside the golden or under GOLDEN_DIFF_DIR, matching AssertGoldenAt; on a passing or updating run, stale failure images are removed.
func AssertGoldenTolerant(t testing.TB, goldenPath string, got image.Image, tol GoldenTolerance) {
	t.Helper()
	if got == nil {
		t.Fatal("gametest: got image is nil")
	}
	gotPath, diffPath := goldenFailurePaths(goldenPath)
	if ShouldUpdateGolden() {
		if err := WritePNG(goldenPath, got); err != nil {
			t.Fatalf("gametest: write golden %s: %v", goldenPath, err)
		}
		_ = os.Remove(gotPath)
		_ = os.Remove(diffPath)
		return
	}
	want, err := ReadPNG(goldenPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("gametest: golden %s not found (re-run with -update-golden or UPDATE_GOLDEN=1 to create it)", goldenPath)
		}
		t.Fatalf("gametest: read golden %s: %v", goldenPath, err)
	}
	gotPNG, err := roundTripPNG(got)
	if err != nil {
		t.Fatalf("gametest: encode got image for %s: %v", goldenPath, err)
	}
	diff, mismatched := DiffImageTolerant(gotPNG, want, tol.Channel)
	gotSize, wantSize := gotPNG.Bounds().Size(), want.Bounds().Size()
	sizeMismatch := !gotSize.Eq(wantSize)
	pixels := gotSize.X * gotSize.Y
	allowed := tol.MaxPixels
	if tol.MaxRatio > 0 {
		ratioPixels := int(math.Floor(float64(pixels) * tol.MaxRatio))
		if ratioPixels > allowed {
			allowed = ratioPixels
		}
	}
	if !sizeMismatch && mismatched <= allowed {
		_ = os.Remove(gotPath)
		_ = os.Remove(diffPath)
		return
	}
	var writeErrs []string
	if err := WritePNG(gotPath, got); err != nil {
		writeErrs = append(writeErrs, fmt.Sprintf("write %s: %v", gotPath, err))
	}
	if err := WritePNG(diffPath, diff); err != nil {
		writeErrs = append(writeErrs, fmt.Sprintf("write %s: %v", diffPath, err))
	}
	writeNote := ""
	if len(writeErrs) > 0 {
		writeNote = "; artifact write error: " + strings.Join(writeErrs, "; ")
	}
	if sizeMismatch {
		t.Fatalf("golden size mismatch for %s: got %dx%d, want %dx%d (got=%s diff=%s%s; re-run with -update-golden or UPDATE_GOLDEN=1 if intentional)",
			goldenPath, gotSize.X, gotSize.Y, wantSize.X, wantSize.Y, gotPath, diffPath, writeNote)
	}
	t.Fatalf("golden mismatch for %s: %d pixel(s) differ beyond channel tolerance %d (limit %d) (got=%s diff=%s%s; re-run with -update-golden or UPDATE_GOLDEN=1 if intentional)",
		goldenPath, mismatched, tol.Channel, allowed, gotPath, diffPath, writeNote)
}

// AssertOpsGolden rasterizes d with RenderOps and asserts the resulting image
// matches testdata/golden/<name>.png.
func AssertOpsGolden(t testing.TB, name string, width, height int, d *core.Drawing, opts ...RenderOptions) {
	t.Helper()
	img := RenderOps(width, height, d, opts...)
	AssertGolden(t, name, img)
}

type affine struct {
	a, b, c, d, e, f float64
}

func identityAffine() affine {
	return affine{a: 1, d: 1}
}

func (m affine) mul(n affine) affine {
	return affine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m affine) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func (m affine) invert() (affine, bool) {
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-12 {
		return affine{}, false
	}
	invDet := 1 / det
	return affine{
		a: m.d * invDet,
		b: -m.b * invDet,
		c: -m.c * invDet,
		d: m.a * invDet,
		e: (m.c*m.f - m.d*m.e) * invDet,
		f: (m.b*m.e - m.a*m.f) * invDet,
	}, true
}

func transformedBounds(m affine, x, y, w, h float64, maxW, maxH int) (minX, minY, maxX, maxY int, ok bool) {
	x0, y0 := m.apply(x, y)
	x1, y1 := m.apply(x+w, y)
	x2, y2 := m.apply(x, y+h)
	x3, y3 := m.apply(x+w, y+h)

	loX := min(min(x0, x1), min(x2, x3))
	hiX := max(max(x0, x1), max(x2, x3))
	loY := min(min(y0, y1), min(y2, y3))
	hiY := max(max(y0, y1), max(y2, y3))

	minX = max(0, int(math.Floor(loX)))
	minY = max(0, int(math.Floor(loY)))
	maxX = min(maxW, int(math.Ceil(hiX)))
	maxY = min(maxH, int(math.Ceil(hiY)))
	return minX, minY, maxX, maxY, minX < maxX && minY < maxY
}

func normalizeRect(x, y, w, h float64) (float64, float64, float64, float64) {
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	return x, y, w, h
}

func fillTransformedRect(dst *image.RGBA, m affine, x, y, w, h, sr, sg, sb, sa float64, composite core.CompositeOp) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if w <= 0 || h <= 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, x, y, w, h, b.Dx(), b.Dy())
	if !visible {
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx >= x && lx < x+w && ly >= y && ly < y+h {
				blend(dst, px, py, sr, sg, sb, sa, composite)
			}
		}
	}
}

func strokeTransformedRect(dst *image.RGBA, m affine, x, y, w, h, lineWidth, sr, sg, sb, sa float64, composite core.CompositeOp) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if (w <= 0 && h <= 0) || lineWidth <= 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	half := lineWidth / 2
	ox, oy, ow, oh := x-half, y-half, w+lineWidth, h+lineWidth
	ix0, iy0, ix1, iy1 := x+half, y+half, x+w-half, y+h-half
	hasHole := ix0 < ix1 && iy0 < iy1

	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, ox, oy, ow, oh, b.Dx(), b.Dy())
	if !visible {
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx < ox || lx >= ox+ow || ly < oy || ly >= oy+oh {
				continue
			}
			if hasHole && lx > ix0 && lx < ix1 && ly > iy0 && ly < iy1 {
				continue
			}
			blend(dst, px, py, sr, sg, sb, sa, composite)
		}
	}
}

func clearTransformedRect(dst *image.RGBA, m affine, x, y, w, h float64) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if w <= 0 || h <= 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, x, y, w, h, b.Dx(), b.Dy())
	if !visible {
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx >= x && lx < x+w && ly >= y && ly < y+h {
				off := dst.PixOffset(px, py)
				dst.Pix[off] = 0
				dst.Pix[off+1] = 0
				dst.Pix[off+2] = 0
				dst.Pix[off+3] = 0
			}
		}
	}
}

func drawTransformedImage(dst *image.RGBA, m affine, src image.Image, sx, sy, sw, sh, dx, dy, dw, dh, alpha float64, tinted bool, tint core.Color, composite core.CompositeOp) {
	if sw == 0 || sh == 0 || dw == 0 || dh == 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	db := dst.Bounds()
	nx, ny, nw, nh := normalizeRect(dx, dy, dw, dh)
	minX, minY, maxX, maxY, visible := transformedBounds(m, nx, ny, nw, nh, db.Dx(), db.Dy())
	if !visible {
		return
	}
	var tr, tg, tb, ta float64 = 1, 1, 1, 1
	if tinted && tint != core.RGB(0xffffff) {
		ta = float64(tint&0xff) / 255
		if ta <= 0 {
			return
		}
		tr = float64(tint>>24&0xff) / 255
		tg = float64(tint>>16&0xff) / 255
		tb = float64(tint>>8&0xff) / 255
	}
	sb := src.Bounds()
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx < nx || lx >= nx+nw || ly < ny || ly >= ny+nh {
				continue
			}
			u := (lx - dx) / dw
			v := (ly - dy) / dh
			ix := sb.Min.X + int(math.Floor(sx+u*sw))
			iy := sb.Min.Y + int(math.Floor(sy+v*sh))
			ix = min(max(ix, sb.Min.X), sb.Max.X-1)
			iy = min(max(iy, sb.Min.Y), sb.Max.Y-1)

			r16, g16, b16, a16 := src.At(ix, iy).RGBA()
			if a16 == 0 {
				continue
			}
			effA := alpha * ta
			sr := (float64(r16) / 65535) * tr * effA
			sg := (float64(g16) / 65535) * tg * effA
			sbVal := (float64(b16) / 65535) * tb * effA
			sa := (float64(a16) / 65535) * effA
			blend(dst, px, py, sr, sg, sbVal, sa, composite)
		}
	}
}

type meshVert struct {
	x, y, u, v float64
	r, g, b, a float64
}

func drawVerticesMesh(dst *image.RGBA, m affine, src image.Image, ptsW, ptsH float64, vertices []core.CanvasVertex, alpha float64, nearest bool, composite core.CompositeOp) {
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if dw <= 0 || dh <= 0 || sw <= 0 || sh <= 0 || ptsW <= 0 || ptsH <= 0 {
		return
	}
	uScale := float64(sw) / ptsW
	vScale := float64(sh) / ptsH

	edgeFunc := func(ax, ay, bx, by, px, py float64) float64 {
		return float64(-(by-ay)*(px-ax)) + float64((bx-ax)*(py-ay))
	}
	edgeTie := func(ax, ay, bx, by float64) bool {
		dy := by - ay
		return dy < 0 || (dy == 0 && bx-ax > 0)
	}
	covers := func(val float64, tie bool) bool {
		return val > 0 || (val == 0 && tie)
	}

	sampleTex := func(u, v float64) (r, g, b, a float64) {
		if math.IsNaN(u) || math.IsInf(u, 0) {
			u = 0
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		u = min(max(u, 0), float64(sw-1))
		v = min(max(v, 0), float64(sh-1))
		if nearest {
			ix := sb.Min.X + int(math.Floor(u+0.5))
			iy := sb.Min.Y + int(math.Floor(v+0.5))
			ix = min(max(ix, sb.Min.X), sb.Max.X-1)
			iy = min(max(iy, sb.Min.Y), sb.Max.Y-1)
			r16, g16, b16, a16 := src.At(ix, iy).RGBA()
			return float64(r16) / 65535, float64(g16) / 65535, float64(b16) / 65535, float64(a16) / 65535
		}
		x0 := int(math.Floor(u))
		y0 := int(math.Floor(v))
		x1 := min(x0+1, sw-1)
		y1 := min(y0+1, sh-1)
		fx := u - float64(x0)
		fy := v - float64(y0)
		sampleAt := func(x, y int) (float64, float64, float64, float64) {
			r16, g16, b16, a16 := src.At(sb.Min.X+x, sb.Min.Y+y).RGBA()
			return float64(r16) / 65535, float64(g16) / 65535, float64(b16) / 65535, float64(a16) / 65535
		}
		r00, g00, b00, a00 := sampleAt(x0, y0)
		r10, g10, b10, a10 := sampleAt(x1, y0)
		r01, g01, b01, a01 := sampleAt(x0, y1)
		r11, g11, b11, a11 := sampleAt(x1, y1)
		lerp := func(p00, p10, p01, p11 float64) float64 {
			top := p00 + float64((p10-p00)*fx)
			bot := p01 + float64((p11-p01)*fx)
			return top + float64((bot-top)*fy)
		}
		return lerp(r00, r10, r01, r11), lerp(g00, g10, g01, g11), lerp(b00, b10, b01, b11), lerp(a00, a10, a01, a11)
	}

	for i := 0; i+2 < len(vertices); i += 3 {
		var tri [3]meshVert
		for j, cv := range vertices[i : i+3] {
			px, py := m.apply(float64(cv.Position.X), float64(cv.Position.Y))
			var cr, cg, cb, ca float64 = 1, 1, 1, 1
			if cv.Color != 0 {
				ca = float64(cv.Color&0xff) / 255
				cr = (float64(cv.Color>>24&0xff) / 255) * ca
				cg = (float64(cv.Color>>16&0xff) / 255) * ca
				cb = (float64(cv.Color>>8&0xff) / 255) * ca
			}
			tri[j] = meshVert{
				x: px, y: py,
				u: float64(float64(cv.TexCoord.X)*uScale) - 0.5,
				v: float64(float64(cv.TexCoord.Y)*vScale) - 0.5,
				r: cr, g: cg, b: cb, a: ca,
			}
		}
		a, b, c := tri[0], tri[1], tri[2]
		area := edgeFunc(a.x, a.y, b.x, b.y, c.x, c.y)
		if area == 0 || math.IsNaN(area) || math.IsInf(area, 0) {
			continue
		}
		if area < 0 {
			b, c = c, b
			area = -area
		}
		invArea := 1 / area
		loX := math.Max(0, math.Floor(min(a.x, b.x, c.x)))
		hiX := math.Min(float64(dw), math.Ceil(max(a.x, b.x, c.x)))
		loY := math.Max(0, math.Floor(min(a.y, b.y, c.y)))
		hiY := math.Min(float64(dh), math.Ceil(max(a.y, b.y, c.y)))
		if !(loX < hiX) || !(loY < hiY) {
			continue
		}
		minX, maxX := int(loX), int(hiX)
		minY, maxY := int(loY), int(hiY)
		t0 := edgeTie(b.x, b.y, c.x, c.y)
		t1 := edgeTie(c.x, c.y, a.x, a.y)
		t2 := edgeTie(a.x, a.y, b.x, b.y)
		for py := minY; py < maxY; py++ {
			fy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
				fx := float64(px) + 0.5
				w0 := edgeFunc(b.x, b.y, c.x, c.y, fx, fy)
				if !covers(w0, t0) {
					continue
				}
				w1 := edgeFunc(c.x, c.y, a.x, a.y, fx, fy)
				if !covers(w1, t1) {
					continue
				}
				w2 := edgeFunc(a.x, a.y, b.x, b.y, fx, fy)
				if !covers(w2, t2) {
					continue
				}
				l0, l1, l2 := w0*invArea, w1*invArea, w2*invArea
				tu := float64(l0*a.u) + float64(l1*b.u) + float64(l2*c.u)
				tv := float64(l0*a.v) + float64(l1*b.v) + float64(l2*c.v)
				tr, tg, tb, ta := sampleTex(tu, tv)
				vr := float64(l0*a.r) + float64(l1*b.r) + float64(l2*c.r)
				vg := float64(l0*a.g) + float64(l1*b.g) + float64(l2*c.g)
				vb := float64(l0*a.b) + float64(l1*b.b) + float64(l2*c.b)
				va := float64(l0*a.a) + float64(l1*b.a) + float64(l2*c.a)
				sa := ta * va * alpha
				if sa <= 0 {
					continue
				}
				sr := tr * vr * alpha
				sg := tg * vg * alpha
				sbVal := tb * vb * alpha
				blend(dst, px, py, sr, sg, sbVal, sa, composite)
			}
		}
	}
}

func premulFromColor(c core.Color, globalAlpha float64) (r, g, b, a float64) {
	if c == core.Transparent {
		return 0, 0, 0, 0
	}
	a = (float64(c&0xff) / 255) * globalAlpha
	r = (float64(c>>24&0xff) / 255) * a
	g = (float64(c>>16&0xff) / 255) * a
	b = (float64(c>>8&0xff) / 255) * a
	return r, g, b, a
}

func blend(dst *image.RGBA, x, y int, sr, sg, sb, sa float64, composite core.CompositeOp) {
	off := dst.PixOffset(x, y)
	if composite == core.CompositeLighter {
		off := dst.PixOffset(x, y)
		dst.Pix[off] = toByte(float64(dst.Pix[off])/255 + sr)
		dst.Pix[off+1] = toByte(float64(dst.Pix[off+1])/255 + sg)
		dst.Pix[off+2] = toByte(float64(dst.Pix[off+2])/255 + sb)
		dst.Pix[off+3] = toByte(float64(dst.Pix[off+3])/255 + sa)
		return
	}
	if sa >= 1 {
		dst.Pix[off] = toByte(sr)
		dst.Pix[off+1] = toByte(sg)
		dst.Pix[off+2] = toByte(sb)
		dst.Pix[off+3] = 255
		return
	}
	invA := 1 - sa
	dr := float64(dst.Pix[off]) / 255
	dg := float64(dst.Pix[off+1]) / 255
	db := float64(dst.Pix[off+2]) / 255
	da := float64(dst.Pix[off+3]) / 255

	dst.Pix[off] = toByte(sr + dr*invA)
	dst.Pix[off+1] = toByte(sg + dg*invA)
	dst.Pix[off+2] = toByte(sb + db*invA)
	dst.Pix[off+3] = toByte(sa + da*invA)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func toByte(v float64) uint8 {
	return uint8(math.Round(clamp01(v) * 255))
}

type pathPt struct {
	x, y float64
}

type pathSub struct {
	pts    []pathPt
	closed bool
}

type polyEdge struct {
	x0, y0, x1, y1 float64
}

type scanCrossing struct {
	x   float64
	dir int
}

// fillPolygons rasterizes all polygon subpaths together with scanline winding (nonzero or even-odd), blending each covered pixel once so adjacent tiles sharing an edge neither crack nor double-blend.
func fillPolygons(dst *image.RGBA, subs []pathSub, evenOdd bool, sr, sg, sb, sa float64, composite core.CompositeOp) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	var edges []polyEdge
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 3 {
			continue
		}
		for i := range n {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			if p0.y == p1.y {
				continue
			}
			edges = append(edges, polyEdge{x0: p0.x, y0: p0.y, x1: p1.x, y1: p1.y})
			if p0.y < minY {
				minY = p0.y
			}
			if p1.y < minY {
				minY = p1.y
			}
			if p0.y > maxY {
				maxY = p0.y
			}
			if p1.y > maxY {
				maxY = p1.y
			}
		}
	}
	if len(edges) == 0 {
		return
	}
	yStart := max(0, int(math.Floor(minY)))
	yEnd := min(h, int(math.Ceil(maxY)))
	var crossings []scanCrossing
	for py := yStart; py < yEnd; py++ {
		cy := float64(py) + 0.5
		crossings = crossings[:0]
		for _, e := range edges {
			if e.y0 <= cy && e.y1 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: 1})
			} else if e.y1 <= cy && e.y0 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: -1})
			}
		}
		if len(crossings) < 2 {
			continue
		}
		slices.SortFunc(crossings, func(a, b scanCrossing) int {
			return cmp.Compare(a.x, b.x)
		})
		winding := 0
		inside := false
		spanStart := 0.0
		for _, c := range crossings {
			winding += c.dir
			nowInside := winding != 0
			if evenOdd {
				nowInside = (winding & 1) != 0
			}
			if !inside && nowInside {
				spanStart = c.x
				inside = true
			} else if inside && !nowInside {
				px0 := max(0, int(math.Ceil(spanStart-0.5)))
				px1 := min(w, int(math.Ceil(c.x-0.5)))
				for px := px0; px < px1; px++ {
					blend(dst, px, py, sr, sg, sb, sa, composite)
				}
				inside = false
			}
		}
	}
}

func strokePolygons(dst *image.RGBA, subs []pathSub, lineWidth, sr, sg, sb, sa float64, composite core.CompositeOp) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || lineWidth <= 0 {
		return
	}
	half := lineWidth / 2
	halfSq := half * half
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 2 {
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		for i := range segCount {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			minX := max(0, int(math.Floor(min(p0.x, p1.x)-half)))
			maxX := min(w, int(math.Ceil(max(p0.x, p1.x)+half)))
			minY := max(0, int(math.Floor(min(p0.y, p1.y)-half)))
			maxY := min(h, int(math.Ceil(max(p0.y, p1.y)+half)))
			dx, dy := p1.x-p0.x, p1.y-p0.y
			lenSq := dx*dx + dy*dy
			for py := minY; py < maxY; py++ {
				cy := float64(py) + 0.5
				for px := minX; px < maxX; px++ {
					cx := float64(px) + 0.5
					t := 0.0
					if lenSq > 0 {
						t = clamp01(((cx-p0.x)*dx + (cy-p0.y)*dy) / lenSq)
					}
					qx, qy := p0.x+t*dx, p0.y+t*dy
					ddx, ddy := cx-qx, cy-qy
					if ddx*ddx+ddy*ddy <= halfSq {
						blend(dst, px, py, sr, sg, sb, sa, composite)
					}
				}
			}
		}
	}
}
