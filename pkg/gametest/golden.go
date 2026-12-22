// Package gametest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gametest provides deterministic software rendering of nsgo Canvas
// draw operations, golden PNG comparison, and visual diff generation for tests.
package gametest

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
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

// RenderOps deterministically rasterizes the operations a core.Drawing records into an RGBA image of size width by height pixels with softraster.RenderOps, then applies ColorVision. A program outside tests can call softraster.RenderOps without linking the testing package. It supports source-over and additive CompositeLighter blending, and bitmap FillText and StrokeText with recorded alignment and baseline offsets. Other composite modes currently follow source-over.
//
// Supported operations include Save, Restore, Translate, Scale, Rotate, Transform, SetTransform, SetAlpha, SetFillColor, SetStrokeColor, SetLineWidth, Clear, Rect + Fill/Stroke (including FillRect and StrokeRect), polygon paths (MoveTo, LineTo, ClosePath + Fill/Stroke), DrawImage / DrawImageIn / DrawImageFrom, DrawAtlas, and DrawVertices. Images and atlas sprites resolve against the drawing's own buffers, as the DrawOp.ImageIndex and DrawOp.SpriteStart indexes require.
//
// Ops shaded by a program (Drawing.SetShader) draw as softraster.RenderOps draws them: sprite's ColorMatrix and Effect paints as its CPU fallback (-tags nsgo_noshader) draws them, and any other shaded image unshaded and DrawShader not at all, as a platform without canvas shading draws them. AssertOpsGolden fails on the latter; softraster.RenderOpsReport counts them.
func RenderOps(width, height int, d *core.Drawing, opts ...RenderOptions) *image.RGBA {
	img, _ := renderOps(width, height, d, opts...)
	return img
}

func renderOps(width, height int, d *core.Drawing, opts ...RenderOptions) (*image.RGBA, softraster.Report) {
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{}), softraster.Report{}
	}
	var opt RenderOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	dst, rep := softraster.RenderOpsReport(width, height, d, softraster.Options{Background: opt.Background, Images: opt.Images})
	if opt.ColorVision != a11y.VisionNormal {
		sev := opt.ColorVisionSeverity
		if sev == 0 {
			sev = 1.0
		}
		dst = ApplyColorVision(dst, opt.ColorVision, sev, opt.ColorVisionCorrect)
	}
	return dst, rep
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

// AssertOpsGolden rasterizes d with RenderOps and asserts the resulting image matches testdata/golden/<name>.png. It also fails when d has an op shaded by a program RenderOps cannot draw on the CPU (softraster.Report.Unshaded), since the golden would hold a picture no GPU platform shows; sprite's ColorMatrix and Effect paints draw, and under -tags nsgo_noshader sprite records no shaded ops at all.
func AssertOpsGolden(t testing.TB, name string, width, height int, d *core.Drawing, opts ...RenderOptions) {
	t.Helper()
	img, rep := renderOps(width, height, d, opts...)
	if len(rep.Unshaded) > 0 {
		t.Errorf("golden %s: RenderOps drew ops shaded by programs it has no CPU reference for without them (%v); draw them unshaded on purpose with RenderOps and AssertGolden, or record the drawing under -tags nsgo_noshader", name, rep.Unshaded)
	}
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

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
