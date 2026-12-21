package gametest

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y/flash"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// EnvFlashRecording is the environment variable set by `game check flashes` to the absolute path of a `.replay.yaml` input recording when delegating replay photosensitivity checks to project tests.
	EnvFlashRecording = "NSGO_FLASH_RECORDING"
	// EnvFlashFPS is the optional environment variable set by `game check flashes` to the target frame rate in Hz when delegating to project tests.
	EnvFlashFPS = "NSGO_FLASH_FPS"
)

// PhotosensitivityOptions controls frame analysis; see flash.Options. FrameRate defaults to 60 when zero, negative or not finite, and the other fields default as flash.Options documents: 25% of the whole frame, WCAG 2.2's red flash definition and the pattern test.
type PhotosensitivityOptions = flash.Options

// PhotosensitivityFailure describes one failing window: a run of seconds with too many general or saturated-red flashes, a run of frames with a regular stripe pattern, or a frame or option the analyzer could not use.
type PhotosensitivityFailure struct {
	// Kind is "flash" for more than three general luminance flashes in one second, "red_flash" for more than three saturated-red flashes in one second, "pattern" for a regular stripe pattern, or "error" for a frame or option that could not be analyzed.
	Kind string
	// FirstFrame is the index of the first frame of the failing range.
	FirstFrame int
	// LastFrame is the index of the last frame of the failing range.
	LastFrame int
	// Flashes is the most flashes any part of the frame made in one second of the range; patterns and errors have none.
	Flashes float64
	// Area is the largest share of the frame, or of the 10 degree field under flash.ViewingDesktop, the flashes or patterns covered.
	Area float64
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
	// Failures lists every failing window: general flashes first, then saturated-red flashes and patterns, each in frame order, then frames or options that could not be analyzed.
	Failures []PhotosensitivityFailure
	// Analysis is the shared analyzer's full report, with frame indices counted from the first analyzed frame.
	Analysis flash.Report
}

// OK reports whether no photosensitivity failures were detected.
func (r PhotosensitivityReport) OK() bool { return len(r.Failures) == 0 }

// Photosensitivity analyzes a stream of rendered frames incrementally for photosensitive general luminance flashes, saturated-red flashes, and regular stripe patterns with the shared analyzer in pkg/a11y/flash (WCAG 2.3.1 / ITU-R BT.1702 / XAG 118).
//
// Use NewPhotosensitivity to feed frames from a test loop (via Add, AddDrawing, or AssertGoldenAt) without retaining all frames in memory, then call Report or Assert.
type Photosensitivity struct {
	a          *flash.Analyzer
	frameCount int
	// lead counts the nil or empty frames before the first analyzed one, which shifts the analyzer's frame indices.
	lead int
	last image.Image
	errs []PhotosensitivityFailure
}

// NewPhotosensitivity returns a streaming analyzer configured by opts. FrameRate defaults to 60 when <= 0 or not finite; any other invalid option is reported as an "error" failure.
func NewPhotosensitivity(opts PhotosensitivityOptions) *Photosensitivity {
	if !(opts.FrameRate > 0) || math.IsInf(opts.FrameRate, 0) {
		opts.FrameRate = 0
	}
	p := &Photosensitivity{}
	a, err := flash.New(opts)
	if err != nil {
		p.errs = append(p.errs, PhotosensitivityFailure{Kind: "error", Summary: err.Error()})
		return p
	}
	p.a = a
	return p
}

// FrameCount returns the number of frames added so far.
func (p *Photosensitivity) FrameCount() int { return p.frameCount }

// Add analyzes frame as the next frame in the sequence. A nil or empty frame stands for the previous frame staying on screen; one whose size differs from the first frame's is reported as an "error" failure.
func (p *Photosensitivity) Add(frame image.Image) {
	i := p.frameCount
	p.frameCount++
	if p.a == nil {
		return
	}
	if frame == nil || frame.Bounds().Empty() {
		if p.last == nil {
			p.lead++
			return
		}
		frame = p.last
	}
	if b, first := frame.Bounds(), p.last; first != nil && b.Size() != first.Bounds().Size() {
		p.errs = append(p.errs, PhotosensitivityFailure{Kind: "error", FirstFrame: i, LastFrame: i, Summary: fmt.Sprintf("frame is %dx%d, the first frame is %dx%d", b.Dx(), b.Dy(), first.Bounds().Dx(), first.Bounds().Dy())})
		// keep the analyzer's frames aligned with the caller's by repeating the frame on screen
		frame = p.last
	}
	if err := p.a.Add(frame); err != nil {
		p.errs = append(p.errs, PhotosensitivityFailure{Kind: "error", FirstFrame: i, LastFrame: i, Summary: err.Error()})
		return
	}
	p.last = frame
}

// AddDrawing rasterizes d with RenderOps, records the resulting frame for photosensitivity analysis, and returns the rendered image.
func (p *Photosensitivity) AddDrawing(width, height int, d *core.Drawing, opts ...RenderOptions) *image.RGBA {
	img := RenderOps(width, height, d, opts...)
	p.Add(img)
	return img
}

// AssertGoldenAt records got for photosensitivity analysis and compares it against goldenPath via AssertGoldenAt.
func (p *Photosensitivity) AssertGoldenAt(t testing.TB, goldenPath string, got image.Image) {
	t.Helper()
	p.Add(got)
	AssertGoldenAt(t, goldenPath, got)
}

// Report returns the failures collected so far.
func (p *Photosensitivity) Report() PhotosensitivityReport {
	var r PhotosensitivityReport
	if p.a != nil {
		r.Analysis = p.a.Report()
		for _, w := range r.Analysis.Windows {
			r.Failures = append(r.Failures, PhotosensitivityFailure{
				Kind:       string(w.Kind),
				FirstFrame: w.FirstFrame + p.lead,
				LastFrame:  w.LastFrame + p.lead,
				Flashes:    w.Flashes,
				Area:       w.Area,
				Summary:    w.Description(),
			})
		}
	}
	r.Failures = append(r.Failures, p.errs...)
	return r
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

// AnalyzePhotosensitivity checks rendered frames for repeated general flashes, repeated saturated-red flashes, and regular stripe patterns with the shared analyzer in pkg/a11y/flash, and reports every failing window.
//
// A general flash is a pair of opposing changes in relative luminance of at least 0.1 where the darker state is below 0.8 (sRGB decoded to linear light). A saturated-red flash is, under WCAG 2.2, a pair of opposing transitions to or from a saturated red (R/(R+G+B) >= 0.8) that each move more than 0.2 in CIE 1976 u'v' chromaticity; set Red to flash.RedWCAG20 for WCAG 2.0's red-excess test. More than three flashes of either kind within one second across more than the area limit (25% of the frame by default, or of a 10 degree field under flash.ViewingDesktop) fail. A frame with more than five regular light-dark stripe pairs at a flash's contrast over more than the area limit fails as a pattern, unless the stripes drift smoothly in one direction.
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

// AssertPhotosensitivity analyzes frames and fails t if any flash, red-flash, or stripe-pattern failure is detected.
func AssertPhotosensitivity(t testing.TB, frames []image.Image, opts PhotosensitivityOptions) {
	t.Helper()
	p := NewPhotosensitivity(opts)
	for _, frame := range frames {
		p.Add(frame)
	}
	p.Assert(t)
}
