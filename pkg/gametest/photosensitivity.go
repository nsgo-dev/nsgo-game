package gametest

import (
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// EnvFlashRecording is the environment variable set by `game check flashes`
	// to the absolute path of a `.replay.yaml` input recording when delegating
	// replay photosensitivity checks to project tests.
	EnvFlashRecording = "NSGO_FLASH_RECORDING"
	// EnvFlashFPS is the optional environment variable set by `game check flashes`
	// to the target frame rate in Hz when delegating to project tests.
	EnvFlashFPS = "NSGO_FLASH_FPS"

	photosensitivityMaxGrid = 64
	flashAreaThreshold      = 0.20
	generalFlashLumDelta    = 0.10
	generalFlashDarkMax     = 0.80
	saturatedRedRatio       = 0.80
	redFlashDelta           = 20.0 / 320.0 // WCAG 2.3.1 saturated-red transition threshold
	stripeContrastDelta     = 0.50
	stripeAreaThreshold     = 0.20
)

var (
	srgbToLinearLUTOnce sync.Once
	srgbToLinearLUT     [256]float64
)

func ensureSRGBToLinearLUT() {
	srgbToLinearLUTOnce.Do(func() {
		for i := range srgbToLinearLUT {
			srgbToLinearLUT[i] = linear(float64(i) / 255.0)
		}
	})
}

// PhotosensitivityOptions controls frame analysis. FrameRate defaults to 60 when zero.
type PhotosensitivityOptions struct{ FrameRate float64 }

// PhotosensitivityFailure describes a detected flash, saturated-red flash, or high-contrast pattern.
type PhotosensitivityFailure struct {
	// Kind is "flash" for more than three general luminance flashes in one second,
	// "red_flash" for more than three saturated-red flashes in one second,
	// or "pattern" for a high-contrast stripe pattern.
	Kind string
	// FirstFrame is the index of the first frame of the failing range.
	FirstFrame int
	// LastFrame is the index of the last frame of the failing range.
	LastFrame int
	// Summary describes the failure for a test log.
	Summary string
}

// String formats f for test logs and CLI diagnostics.
func (f PhotosensitivityFailure) String() string {
	if f.FirstFrame == f.LastFrame {
		return fmt.Sprintf("%s (frame %d): %s", f.Kind, f.FirstFrame, f.Summary)
	}
	return fmt.Sprintf("%s (frames %d-%d): %s", f.Kind, f.FirstFrame, f.LastFrame, f.Summary)
}

// PhotosensitivityReport contains failures found in a sequence of rendered frames.
type PhotosensitivityReport struct {
	// Failures lists the first general flash failure, the first red-flash failure (if any),
	// and every frame with a high-contrast stripe pattern.
	Failures []PhotosensitivityFailure
}

// OK reports whether no photosensitivity failures were detected.
func (r PhotosensitivityReport) OK() bool { return len(r.Failures) == 0 }

type photoCell struct {
	started   bool
	extLum    float64
	dirLum    int8
	lumTrans  []int
	extRed    float64
	extSatRed bool
	dirRed    int8
	redTrans  []int
}

// Photosensitivity analyzes a stream of rendered frames incrementally for
// photosensitive general luminance flashes, saturated-red flashes, and
// high-contrast stripe patterns (WCAG 2.3.1 / XAG 118).
//
// Use NewPhotosensitivity to feed frames from a test loop (via Add, AddDrawing,
// or AssertGoldenAt) without retaining all frames in memory, then call Report
// or Assert.
type Photosensitivity struct {
	window     int
	frameCount int
	gridW      int
	gridH      int
	cells      []photoCell
	lumFlashed bool
	redFlashed bool
	failures   []PhotosensitivityFailure
}

// NewPhotosensitivity returns a streaming analyzer configured by opts.
// FrameRate defaults to 60 when <= 0.
func NewPhotosensitivity(opts PhotosensitivityOptions) *Photosensitivity {
	fps := opts.FrameRate
	if !(fps > 0) || math.IsInf(fps, 0) {
		fps = 60
	}
	return &Photosensitivity{
		window: max(1, int(math.Round(fps))),
	}
}

// FrameCount returns the number of frames added so far.
func (p *Photosensitivity) FrameCount() int { return p.frameCount }

// Add analyzes frame as the next frame in the sequence.
func (p *Photosensitivity) Add(frame image.Image) {
	i := p.frameCount
	p.frameCount++
	if frame == nil {
		return
	}
	b := frame.Bounds()
	if b.Empty() {
		return
	}

	if len(p.cells) == 0 {
		p.gridW = min(b.Dx(), photosensitivityMaxGrid)
		p.gridH = min(b.Dy(), photosensitivityMaxGrid)
		p.cells = make([]photoCell, p.gridW*p.gridH)
	}

	p.updateCells(frame, b, i)

	if stripes(frame) {
		p.failures = append(p.failures, PhotosensitivityFailure{
			Kind:       "pattern",
			FirstFrame: i,
			LastFrame:  i,
			Summary:    "high-contrast stripe pattern covers at least 20% of the frame",
		})
	}
}

// AddDrawing rasterizes d with RenderOps, records the resulting frame for
// photosensitivity analysis, and returns the rendered image.
func (p *Photosensitivity) AddDrawing(width, height int, d *core.Drawing, opts ...RenderOptions) *image.RGBA {
	img := RenderOps(width, height, d, opts...)
	p.Add(img)
	return img
}

// AssertGoldenAt records got for photosensitivity analysis and compares it
// against goldenPath via AssertGoldenAt.
func (p *Photosensitivity) AssertGoldenAt(t testing.TB, goldenPath string, got image.Image) {
	t.Helper()
	p.Add(got)
	AssertGoldenAt(t, goldenPath, got)
}

// Report returns the failures collected so far.
func (p *Photosensitivity) Report() PhotosensitivityReport {
	if len(p.failures) == 0 {
		return PhotosensitivityReport{}
	}
	out := make([]PhotosensitivityFailure, len(p.failures))
	copy(out, p.failures)
	return PhotosensitivityReport{Failures: out}
}

// Assert fails t if any photosensitivity failures were recorded.
func (p *Photosensitivity) Assert(t testing.TB) {
	t.Helper()
	r := p.Report()
	if r.OK() {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "photosensitivity check failed (%d failure(s) across %d frames):", len(r.Failures), p.frameCount)
	for _, f := range r.Failures {
		b.WriteString("\n  - ")
		b.WriteString(f.String())
	}
	t.Fatal(b.String())
}

// AnalyzePhotosensitivity checks rendered frames for repeated general flashes,
// repeated saturated-red flashes, and high-contrast stripe patterns.
//
// A general flash is a pair of opposing changes in relative luminance of at
// least 0.1 where the darker state is below 0.8 (sRGB decoded to linear light).
// A saturated-red flash is a pair of opposing transitions involving saturated
// red (R/(R+G+B) >= 0.8) whose red-excess change |max(0, R-G-B)_1 - max(0, R-G-B)_2|
// is at least 20/320. More than three flashes of either kind within one second
// across at least 20% of the frame area fail, and only the first failing second
// of each kind is reported. A frame whose horizontally or vertically adjacent
// pixels differ in relative luminance by at least 0.5 across 20% of the frame
// fails as a pattern.
func AnalyzePhotosensitivity(frames []image.Image, opts PhotosensitivityOptions) PhotosensitivityReport {
	if len(frames) == 0 {
		return PhotosensitivityReport{}
	}
	p := NewPhotosensitivity(opts)
	for _, frame := range frames {
		p.Add(frame)
	}
	return p.Report()
}

// AssertPhotosensitivity analyzes frames and fails t if any flash, red-flash,
// or stripe-pattern failure is detected.
func AssertPhotosensitivity(t testing.TB, frames []image.Image, opts PhotosensitivityOptions) {
	t.Helper()
	p := NewPhotosensitivity(opts)
	for _, frame := range frames {
		p.Add(frame)
	}
	p.Assert(t)
}

func (p *Photosensitivity) updateCells(img image.Image, b image.Rectangle, frameIdx int) {
	w, h := b.Dx(), b.Dy()
	gw, gh := p.gridW, p.gridH
	totalCells := len(p.cells)
	cut := frameIdx - p.window

	ensureSRGBToLinearLUT()
	rgbaImg, isRGBA := img.(*image.RGBA)
	nrgbaImg, isNRGBA := img.(*image.NRGBA)

	lumFailing := 0
	lumMaxFlashes := 0
	lumEarliest := frameIdx

	redFailing := 0
	redMaxFlashes := 0
	redEarliest := frameIdx

	for cy := range gh {
		y0 := b.Min.Y + cy*h/gh
		y1 := b.Min.Y + (cy+1)*h/gh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for cx := range gw {
			x0 := b.Min.X + cx*w/gw
			x1 := b.Min.X + (cx+1)*w/gw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sumLum, sumR, sumG, sumB float64
			count := float64((x1 - x0) * (y1 - y0))
			switch {
			case isRGBA:
				for y := y0; y < y1; y++ {
					off := (y-rgbaImg.Rect.Min.Y)*rgbaImg.Stride + (x0-rgbaImg.Rect.Min.X)*4
					for x := x0; x < x1; x++ {
						r8 := rgbaImg.Pix[off]
						g8 := rgbaImg.Pix[off+1]
						b8 := rgbaImg.Pix[off+2]
						off += 4
						sumLum += 0.2126*srgbToLinearLUT[r8] + 0.7152*srgbToLinearLUT[g8] + 0.0722*srgbToLinearLUT[b8]
						sumR += float64(r8)
						sumG += float64(g8)
						sumB += float64(b8)
					}
				}
				inv := 1.0 / (count * 255.0)
				sumLum /= count
				sumR *= inv
				sumG *= inv
				sumB *= inv
			case isNRGBA:
				for y := y0; y < y1; y++ {
					off := (y-nrgbaImg.Rect.Min.Y)*nrgbaImg.Stride + (x0-nrgbaImg.Rect.Min.X)*4
					for x := x0; x < x1; x++ {
						r8 := uint32(nrgbaImg.Pix[off])
						g8 := uint32(nrgbaImg.Pix[off+1])
						b8 := uint32(nrgbaImg.Pix[off+2])
						a8 := uint32(nrgbaImg.Pix[off+3])
						off += 4
						if a8 != 255 {
							r8 = (r8*a8 + 127) / 255
							g8 = (g8*a8 + 127) / 255
							b8 = (b8*a8 + 127) / 255
						}
						sumLum += 0.2126*srgbToLinearLUT[r8] + 0.7152*srgbToLinearLUT[g8] + 0.0722*srgbToLinearLUT[b8]
						sumR += float64(r8)
						sumG += float64(g8)
						sumB += float64(b8)
					}
				}
				inv := 1.0 / (count * 255.0)
				sumLum /= count
				sumR *= inv
				sumG *= inv
				sumB *= inv
			default:
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						r16, g16, b16, _ := img.At(x, y).RGBA()
						rf := float64(r16) / 65535.0
						gf := float64(g16) / 65535.0
						bf := float64(b16) / 65535.0
						sumLum += luminance(rf, gf, bf)
						sumR += rf
						sumG += gf
						sumB += bf
					}
				}
				inv := 1.0 / count
				sumLum *= inv
				sumR *= inv
				sumG *= inv
				sumB *= inv
			}

			satRed := false
			if rgbSum := sumR + sumG + sumB; rgbSum > 0 && sumR/rgbSum >= saturatedRedRatio {
				satRed = true
			}
			redExcess := max(0, sumR-sumG-sumB)

			c := &p.cells[cy*gw+cx]
			if !c.started {
				c.extLum = sumLum
				c.extRed = redExcess
				c.extSatRed = satRed
				c.started = true
				continue
			}

			if !p.lumFlashed {
				switch {
				case c.dirLum != 0 && (sumLum-c.extLum)*float64(c.dirLum) > 0:
					c.extLum = sumLum
				case math.Abs(sumLum-c.extLum) >= generalFlashLumDelta && math.Min(sumLum, c.extLum) < generalFlashDarkMax:
					c.lumTrans = append(c.lumTrans, frameIdx)
					if sumLum > c.extLum {
						c.dirLum = 1
					} else {
						c.dirLum = -1
					}
					c.extLum = sumLum
				}
				first := 0
				for first < len(c.lumTrans) && c.lumTrans[first] <= cut {
					first++
				}
				if first > 0 {
					c.lumTrans = append(c.lumTrans[:0], c.lumTrans[first:]...)
				}
				if flashes := len(c.lumTrans) / 2; flashes > 3 {
					lumFailing++
					if flashes > lumMaxFlashes {
						lumMaxFlashes = flashes
					}
					if start := max(0, c.lumTrans[0]-1); start < lumEarliest {
						lumEarliest = start
					}
				}
			}

			if !p.redFlashed {
				switch {
				case c.dirRed != 0 && (redExcess-c.extRed)*float64(c.dirRed) > 0:
					c.extRed = redExcess
					c.extSatRed = c.extSatRed || satRed
				case (satRed || c.extSatRed) && math.Abs(redExcess-c.extRed) >= redFlashDelta:
					c.redTrans = append(c.redTrans, frameIdx)
					if redExcess > c.extRed {
						c.dirRed = 1
					} else {
						c.dirRed = -1
					}
					c.extRed = redExcess
					c.extSatRed = satRed
				}
				first := 0
				for first < len(c.redTrans) && c.redTrans[first] <= cut {
					first++
				}
				if first > 0 {
					c.redTrans = append(c.redTrans[:0], c.redTrans[first:]...)
				}
				if flashes := len(c.redTrans) / 2; flashes > 3 {
					redFailing++
					if flashes > redMaxFlashes {
						redMaxFlashes = flashes
					}
					if start := max(0, c.redTrans[0]-1); start < redEarliest {
						redEarliest = start
					}
				}
			}
		}
	}

	if !p.lumFlashed && float64(lumFailing)/float64(totalCells) >= flashAreaThreshold {
		p.lumFlashed = true
		pct := int(math.Round(100 * float64(lumFailing) / float64(totalCells)))
		p.failures = append(p.failures, PhotosensitivityFailure{
			Kind:       "flash",
			FirstFrame: lumEarliest,
			LastFrame:  frameIdx,
			Summary:    fmt.Sprintf("%d flashes in one second across %d%% of the frame", lumMaxFlashes, pct),
		})
	}
	if !p.redFlashed && float64(redFailing)/float64(totalCells) >= flashAreaThreshold {
		p.redFlashed = true
		pct := int(math.Round(100 * float64(redFailing) / float64(totalCells)))
		p.failures = append(p.failures, PhotosensitivityFailure{
			Kind:       "red_flash",
			FirstFrame: redEarliest,
			LastFrame:  frameIdx,
			Summary:    fmt.Sprintf("%d saturated-red flashes in one second across %d%% of the frame", redMaxFlashes, pct),
		})
	}
}

// luminance returns the relative luminance of an sRGB color whose channels are in [0, 1].
func luminance(r, g, b float64) float64 {
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func linear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func pixelLuminance(img image.Image, x, y int) float64 {
	ensureSRGBToLinearLUT()
	switch im := img.(type) {
	case *image.RGBA:
		off := (y-im.Rect.Min.Y)*im.Stride + (x-im.Rect.Min.X)*4
		return 0.2126*srgbToLinearLUT[im.Pix[off]] + 0.7152*srgbToLinearLUT[im.Pix[off+1]] + 0.0722*srgbToLinearLUT[im.Pix[off+2]]
	case *image.NRGBA:
		off := (y-im.Rect.Min.Y)*im.Stride + (x-im.Rect.Min.X)*4
		r8 := uint32(im.Pix[off])
		g8 := uint32(im.Pix[off+1])
		b8 := uint32(im.Pix[off+2])
		a8 := uint32(im.Pix[off+3])
		if a8 != 255 {
			r8 = (r8*a8 + 127) / 255
			g8 = (g8*a8 + 127) / 255
			b8 = (b8*a8 + 127) / 255
		}
		return 0.2126*srgbToLinearLUT[r8] + 0.7152*srgbToLinearLUT[g8] + 0.0722*srgbToLinearLUT[b8]
	default:
		r, g, b, _ := img.At(x, y).RGBA()
		return luminance(float64(r)/65535, float64(g)/65535, float64(b)/65535)
	}
}

func stripes(img image.Image) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 4 || h < 4 {
		return false
	}
	var horizEdges, vertEdges int
	prevRow := make([]float64, w)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		var prevX float64
		for i := range w {
			lum := pixelLuminance(img, b.Min.X+i, y)
			if i > 0 && math.Abs(lum-prevX) >= stripeContrastDelta {
				horizEdges++
			}
			if y > b.Min.Y && math.Abs(lum-prevRow[i]) >= stripeContrastDelta {
				vertEdges++
			}
			prevX = lum
			prevRow[i] = lum
		}
	}
	horizRatio := float64(horizEdges) / float64((w-1)*h)
	vertRatio := float64(vertEdges) / float64(w*(h-1))
	return horizRatio >= stripeAreaThreshold || vertRatio >= stripeAreaThreshold
}
