package gametest

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// EnvParityDiffDir names the directory where AssertBackendParity writes
	// side-by-side composite PNGs and JSON reports when a backend parity check
	// fails (or when ParityOptions.WriteArtifactsOnPass is set).
	EnvParityDiffDir = "NSGO_PARITY_DIFF_DIR"

	// EnvRequireHardwareGPU, when set to "1", "true", or "yes", makes
	// RequireHardwareBackend return true so hardware parity tests fail loudly
	// instead of skipping when a host hardware GPU device cannot be initialized.
	EnvRequireHardwareGPU = "NSGO_REQUIRE_HARDWARE_GPU"

	// DefaultMinNonDominantRatio is the default minimum share of pixels that must
	// differ from the frame's dominant color bucket for a render to be considered
	// non-blank.
	DefaultMinNonDominantRatio = 0.02
)

// ParityMetrics holds per-channel, perceptual, and blank-frame statistics
// comparing an actual rendered image against a reference image.
type ParityMetrics struct {
	// Width and Height are the reference image dimensions in pixels.
	Width  int
	Height int
	// ActualWidth and ActualHeight are the actual image dimensions in pixels.
	ActualWidth  int
	ActualHeight int
	// SizeMismatch reports whether either image is nil/empty or their dimensions differ.
	SizeMismatch bool
	// RMSE is the root-mean-square error across compared channels on the [0, 255] scale.
	RMSE float64
	// PSNR is the peak signal-to-noise ratio in decibels (math.Inf(1) when RMSE is 0).
	PSNR float64
	// SSIM is the mean windowed structural similarity index over luminance in [-1, 1]
	// (1.0 for identical images).
	SSIM float64
	// MaxChannelDiff is the largest absolute 8-bit difference across compared channels.
	MaxChannelDiff uint8
	// ChannelThreshold is the per-channel threshold used to count ExceedingPixels.
	ChannelThreshold uint8
	// ExceedingPixels is the number of pixels where at least one compared channel
	// differs by more than ChannelThreshold.
	ExceedingPixels int
	// ExceedingRatio is ExceedingPixels divided by total reference pixels.
	ExceedingRatio float64
	// NonDominantRatio is the fraction of actual image pixels whose L1 RGB distance
	// from the dominant 5-bit color bucket exceeds 24.
	NonDominantRatio float64
	// RefNonDominantRatio is NonDominantRatio computed on the reference image.
	RefNonDominantRatio float64
	// Blank reports whether the actual image appears uniform or blank.
	Blank bool
	// RefBlank reports whether the reference image appears uniform or blank.
	RefBlank bool
}

// ParityTolerance specifies acceptance bounds for cross-backend visual parity checks.
// Zero values leave the corresponding metric unchecked unless RequireExact is true,
// except blank-frame rejection which is enabled by default unless AllowBlank is set.
type ParityTolerance struct {
	// MaxRMSE is the maximum allowed RMSE on the [0, 255] scale when > 0.
	MaxRMSE float64
	// MinSSIM is the minimum allowed windowed luminance SSIM in [0, 1] when > 0.
	MinSSIM float64
	// ChannelThreshold is the per-channel 8-bit delta above which a pixel counts
	// toward ExceedingRatio.
	ChannelThreshold uint8
	// MaxChannelDiff is the maximum allowed single-channel 8-bit delta when > 0.
	MaxChannelDiff uint8
	// MaxExceedingRatio is the maximum allowed fraction of pixels exceeding
	// ChannelThreshold when > 0.
	MaxExceedingRatio float64
	// MinNonDominantRatio overrides DefaultMinNonDominantRatio for blank-frame detection
	// when > 0.
	MinNonDominantRatio float64
	// AllowBlank disables blank/uniform-frame rejection when true.
	AllowBlank bool
	// RequireExact demands RMSE == 0 and MaxChannelDiff == 0.
	RequireExact bool
	// CompareAlpha includes the alpha channel in RMSE, MaxChannelDiff, and
	// ExceedingPixels. By default only RGB channels are compared because opaque
	// GPU swapchains may differ in alpha precision or presentation semantics.
	CompareAlpha bool
}

// ParityOptions configures AssertBackendParity.
type ParityOptions struct {
	// API identifies the GPU backend that produced the actual frame. It selects
	// DefaultBackendParityTolerance(API) when Tolerance is nil and is recorded in
	// failure messages and diff reports.
	API gpu.GraphicsAPI
	// Tolerance overrides DefaultBackendParityTolerance(API) when non-nil.
	Tolerance *ParityTolerance
	// OutputDir overrides NSGO_PARITY_DIFF_DIR / GOLDEN_DIFF_DIR for written
	// diff artifacts. When all are unset, AssertBackendParity writes failure
	// artifacts into t.TempDir() so local runs never dirty the repository.
	OutputDir string
	// WriteArtifactsOnPass writes the composite PNG and JSON report even when the
	// parity check succeeds.
	WriteArtifactsOnPass bool
}

// ParityReport is the JSON-serializable summary written beside composite diff PNGs.
type ParityReport struct {
	Name       string              `json:"name"`
	API        gpu.GraphicsAPI     `json:"api"`
	Pass       bool                `json:"pass"`
	Violations []string            `json:"violations,omitempty"`
	Metrics    ParityMetricsReport `json:"metrics"`
	Tolerance  ParityTolerance     `json:"tolerance"`
}

// ParityMetricsReport is the JSON-serializable form of ParityMetrics included
// in ParityReport, encoding infinite or NaN PSNR values as strings ("inf",
// "-inf", or "nan") so JSON serialization always succeeds.
type ParityMetricsReport struct {
	Width               int     `json:"width"`
	Height              int     `json:"height"`
	ActualWidth         int     `json:"actual_width"`
	ActualHeight        int     `json:"actual_height"`
	SizeMismatch        bool    `json:"size_mismatch"`
	RMSE                float64 `json:"rmse"`
	PSNRDB              string  `json:"psnr_db"`
	SSIM                float64 `json:"ssim"`
	MaxChannelDiff      uint8   `json:"max_channel_diff"`
	ChannelThreshold    uint8   `json:"channel_threshold"`
	ExceedingPixels     int     `json:"exceeding_pixels"`
	ExceedingRatio      float64 `json:"exceeding_ratio"`
	NonDominantRatio    float64 `json:"non_dominant_ratio"`
	RefNonDominantRatio float64 `json:"ref_non_dominant_ratio"`
	Blank               bool    `json:"blank"`
	RefBlank            bool    `json:"ref_blank"`
}

// DefaultBackendParityTolerance returns the documented visual parity bounds for api
// when comparing a GPU backend against NSGo's software renderer reference.
//
// Tolerances account for legitimate hardware differences (subpixel rasterization
// tie-breaking, derivative quad approximations, texture filter precision, and
// half-float HDR accumulation) while catching broken shaders, Y-flips, sRGB
// conversion errors, missing shadows/passes, and blank renders.
func DefaultBackendParityTolerance(api gpu.GraphicsAPI) ParityTolerance {
	switch api {
	case gpu.APISoftware:
		return ParityTolerance{
			MaxRMSE:             0.5,
			MinSSIM:             0.999,
			ChannelThreshold:    1,
			MaxExceedingRatio:   0.001,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	case gpu.APIMetal:
		return ParityTolerance{
			MaxRMSE:             6.0,
			MinSSIM:             0.96,
			ChannelThreshold:    12,
			MaxExceedingRatio:   0.03,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	case gpu.APIDirect3D11:
		return ParityTolerance{
			MaxRMSE:             6.0,
			MinSSIM:             0.96,
			ChannelThreshold:    12,
			MaxExceedingRatio:   0.03,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	case gpu.APIOpenGL, gpu.APIOpenGLES:
		return ParityTolerance{
			MaxRMSE:             7.0,
			MinSSIM:             0.95,
			ChannelThreshold:    14,
			MaxExceedingRatio:   0.04,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	case gpu.APIWebGPU:
		return ParityTolerance{
			MaxRMSE:             6.0,
			MinSSIM:             0.96,
			ChannelThreshold:    12,
			MaxExceedingRatio:   0.03,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	case gpu.APIWebGL2:
		return ParityTolerance{
			MaxRMSE:             8.0,
			MinSSIM:             0.94,
			ChannelThreshold:    16,
			MaxExceedingRatio:   0.05,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	default:
		return ParityTolerance{
			MaxRMSE:             7.0,
			MinSSIM:             0.95,
			ChannelThreshold:    14,
			MaxExceedingRatio:   0.04,
			MinNonDominantRatio: DefaultMinNonDominantRatio,
		}
	}
}

// RequireHardwareBackend reports whether NSGO_REQUIRE_HARDWARE_GPU is enabled
// ("1", "true", or "yes"), instructing hardware GPU parity tests to fail loudly
// rather than skipping when a hardware device cannot be opened.
func RequireHardwareBackend() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(EnvRequireHardwareGPU)))
	return v == "1" || v == "true" || v == "yes"
}

// OpenHardwareRenderer creates a gpu.HardwareRenderer for width by height pixels
// with depthFormat and registers hr.Close with t.Cleanup. When hardware device
// creation fails, it fails t loudly if RequireHardwareBackend() is true and skips
// t otherwise.
//
// Callers in tests that do not mount an NSGo app must blank-import
// github.com/nsgo-dev/nsgo/gpu/headless in their test package.
func OpenHardwareRenderer(t testing.TB, width, height int, depthFormat gpu.TextureFormat) *gpu.HardwareRenderer {
	t.Helper()
	hr, err := gpu.NewHardwareRenderer(width, height, depthFormat)
	if err != nil {
		if RequireHardwareBackend() {
			t.Fatalf("hardware GPU required (%s=1) but gpu.NewHardwareRenderer(%d, %d, %v) failed: %v",
				EnvRequireHardwareGPU, width, height, depthFormat, err)
		}
		t.Skipf("no hardware GPU device (set %s=1 to require): %v", EnvRequireHardwareGPU, err)
	}
	t.Cleanup(hr.Close)
	return hr
}

// CompareImages computes per-channel RMSE, PSNR, windowed luminance SSIM,
// max channel diff, exceeding-pixel ratio, and blank-frame statistics between
// ref and actual using the channel threshold, alpha mode, and blank threshold
// from tol.
func CompareImages(ref, actual image.Image, tol ParityTolerance) ParityMetrics {
	minNonDom := tol.MinNonDominantRatio
	if minNonDom <= 0 {
		minNonDom = DefaultMinNonDominantRatio
	}
	m := ParityMetrics{
		ChannelThreshold: tol.ChannelThreshold,
	}
	var rb, ab image.Rectangle
	if ref != nil {
		rb = ref.Bounds()
		m.Width, m.Height = rb.Dx(), rb.Dy()
	}
	if actual != nil {
		ab = actual.Bounds()
		m.ActualWidth, m.ActualHeight = ab.Dx(), ab.Dy()
	}
	refRGBA := toRGBA(ref)
	actRGBA := toRGBA(actual)
	if refRGBA != nil {
		m.RefNonDominantRatio = nonDominantColorRatio(refRGBA)
		m.RefBlank = m.RefNonDominantRatio < minNonDom
	} else {
		m.RefBlank = true
	}
	if actRGBA != nil {
		m.NonDominantRatio = nonDominantColorRatio(actRGBA)
		m.Blank = m.NonDominantRatio < minNonDom
	} else {
		m.Blank = true
	}
	if refRGBA == nil || actRGBA == nil || m.Width <= 0 || m.Height <= 0 || m.Width != m.ActualWidth || m.Height != m.ActualHeight {
		m.SizeMismatch = true
		return m
	}

	channels := 3
	if tol.CompareAlpha {
		channels = 4
	}
	nPixels := m.Width * m.Height
	refLum := make([]float64, nPixels)
	actLum := make([]float64, nPixels)

	var sumSq float64
	var maxDiff uint8
	exceeding := 0
	thresh := int(tol.ChannelThreshold)

	for y := 0; y < m.Height; y++ {
		rRow := refRGBA.Pix[y*refRGBA.Stride : y*refRGBA.Stride+m.Width*4]
		aRow := actRGBA.Pix[y*actRGBA.Stride : y*actRGBA.Stride+m.Width*4]
		rowOff := y * m.Width
		for x := 0; x < m.Width; x++ {
			off := x * 4
			rr, rg, rbl, ra := rRow[off], rRow[off+1], rRow[off+2], rRow[off+3]
			ar, ag, abl, aa := aRow[off], aRow[off+1], aRow[off+2], aRow[off+3]

			refLum[rowOff+x] = 0.2126*float64(rr) + 0.7152*float64(rg) + 0.0722*float64(rbl)
			actLum[rowOff+x] = 0.2126*float64(ar) + 0.7152*float64(ag) + 0.0722*float64(abl)

			dr := absInt(int(ar) - int(rr))
			dg := absInt(int(ag) - int(rg))
			db := absInt(int(abl) - int(rbl))
			sumSq += float64(dr*dr + dg*dg + db*db)
			pxMax := max(dr, max(dg, db))
			if tol.CompareAlpha {
				da := absInt(int(aa) - int(ra))
				sumSq += float64(da * da)
				pxMax = max(pxMax, da)
			}
			if uint8(pxMax) > maxDiff {
				maxDiff = uint8(pxMax)
			}
			if pxMax > thresh {
				exceeding++
			}
		}
	}

	m.RMSE = math.Sqrt(sumSq / float64(nPixels*channels))
	if m.RMSE == 0 {
		m.PSNR = math.Inf(1)
	} else {
		m.PSNR = 20 * math.Log10(255.0/m.RMSE)
	}
	m.MaxChannelDiff = maxDiff
	m.ExceedingPixels = exceeding
	m.ExceedingRatio = float64(exceeding) / float64(nPixels)
	m.SSIM = windowedSSIM(refLum, actLum, m.Width, m.Height)
	return m
}

// CheckParity evaluates metrics against tol and returns a list of violation
// messages. An empty slice indicates that the frame passed every enabled check.
func CheckParity(metrics ParityMetrics, tol ParityTolerance) []string {
	var violations []string
	if metrics.SizeMismatch {
		violations = append(violations, fmt.Sprintf("image size mismatch: got %dx%d, want %dx%d",
			metrics.ActualWidth, metrics.ActualHeight, metrics.Width, metrics.Height))
		return violations
	}
	minNonDom := tol.MinNonDominantRatio
	if minNonDom <= 0 {
		minNonDom = DefaultMinNonDominantRatio
	}
	if !tol.AllowBlank {
		if metrics.RefBlank {
			violations = append(violations, fmt.Sprintf("reference frame appears blank or uniform (non-dominant ratio %.4f < %.4f)",
				metrics.RefNonDominantRatio, minNonDom))
		}
		if metrics.Blank {
			violations = append(violations, fmt.Sprintf("actual frame appears blank or uniform (non-dominant ratio %.4f < %.4f)",
				metrics.NonDominantRatio, minNonDom))
		}
	}
	if tol.RequireExact && (metrics.RMSE > 0 || metrics.MaxChannelDiff > 0) {
		violations = append(violations, fmt.Sprintf("exact parity required, got RMSE=%.4f maxChannelDiff=%d",
			metrics.RMSE, metrics.MaxChannelDiff))
	}
	if tol.MaxRMSE > 0 && metrics.RMSE > tol.MaxRMSE {
		violations = append(violations, fmt.Sprintf("RMSE %.4f exceeds limit %.4f", metrics.RMSE, tol.MaxRMSE))
	}
	if tol.MinSSIM > 0 && metrics.SSIM < tol.MinSSIM {
		violations = append(violations, fmt.Sprintf("SSIM %.4f below minimum %.4f", metrics.SSIM, tol.MinSSIM))
	}
	if tol.MaxChannelDiff > 0 && metrics.MaxChannelDiff > tol.MaxChannelDiff {
		violations = append(violations, fmt.Sprintf("max channel diff %d exceeds limit %d", metrics.MaxChannelDiff, tol.MaxChannelDiff))
	}
	if tol.MaxExceedingRatio > 0 && metrics.ExceedingRatio > tol.MaxExceedingRatio {
		violations = append(violations, fmt.Sprintf("%.2f%% pixels (%d) exceed channel threshold %d (limit %.2f%%)",
			metrics.ExceedingRatio*100, metrics.ExceedingPixels, tol.ChannelThreshold, tol.MaxExceedingRatio*100))
	}
	return violations
}

// CompositeParityDiff renders a side-by-side comparison PNG with three panels:
// reference on the left, actual in the middle, and a dimmed-grayscale + magenta
// (#ff00ff) diff highlight on the right, separated by 2-pixel dividers.
func CompositeParityDiff(ref, actual image.Image, channelThreshold uint8, compareAlpha bool) *image.RGBA {
	refRGBA := toRGBA(ref)
	actRGBA := toRGBA(actual)
	var rw, rh, aw, ah int
	if refRGBA != nil {
		rw, rh = refRGBA.Bounds().Dx(), refRGBA.Bounds().Dy()
	}
	if actRGBA != nil {
		aw, ah = actRGBA.Bounds().Dx(), actRGBA.Bounds().Dy()
	}
	panelW := max(rw, aw)
	panelH := max(rh, ah)
	if panelW <= 0 || panelH <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	const sep = 2
	out := image.NewRGBA(image.Rect(0, 0, panelW*3+sep*2, panelH))
	bg := color.RGBA{R: 0x20, G: 0x20, B: 0x20, A: 0xff}
	div := color.RGBA{R: 0x40, G: 0x40, B: 0x40, A: 0xff}
	magenta := color.RGBA{R: 0xff, G: 0x00, B: 0xff, A: 0xff}

	for y := 0; y < panelH; y++ {
		for x := 0; x < out.Bounds().Dx(); x++ {
			out.SetRGBA(x, y, bg)
		}
		for dx := 0; dx < sep; dx++ {
			out.SetRGBA(panelW+dx, y, div)
			out.SetRGBA(panelW*2+sep+dx, y, div)
		}
	}

	xRef := 0
	xAct := panelW + sep
	xDiff := panelW*2 + sep*2
	thresh := int(channelThreshold)

	for y := 0; y < panelH; y++ {
		for x := 0; x < panelW; x++ {
			inRef := refRGBA != nil && x < rw && y < rh
			inAct := actRGBA != nil && x < aw && y < ah
			var rc, ac color.RGBA
			if inRef {
				rc = refRGBA.RGBAAt(x, y)
				out.SetRGBA(xRef+x, y, rc)
			}
			if inAct {
				ac = actRGBA.RGBAAt(x, y)
				out.SetRGBA(xAct+x, y, ac)
			}
			if !inRef || !inAct {
				out.SetRGBA(xDiff+x, y, magenta)
				continue
			}
			dr := absInt(int(ac.R) - int(rc.R))
			dg := absInt(int(ac.G) - int(rc.G))
			db := absInt(int(ac.B) - int(rc.B))
			pxMax := max(dr, max(dg, db))
			if compareAlpha {
				pxMax = max(pxMax, absInt(int(ac.A)-int(rc.A)))
			}
			if pxMax > thresh {
				out.SetRGBA(xDiff+x, y, magenta)
				continue
			}
			lum := (299*int(rc.R) + 587*int(rc.G) + 114*int(rc.B)) / 1000
			dim := uint8(lum / 3)
			out.SetRGBA(xDiff+x, y, color.RGBA{R: dim, G: dim, B: dim, A: 0xff})
		}
	}
	return out
}

// WriteParityArtifacts writes the side-by-side composite PNG (<safeName>.parity.png)
// and JSON report (<safeName>.parity.json) into dir and returns both file paths.
func WriteParityArtifacts(dir, name string, api gpu.GraphicsAPI, ref, actual image.Image, metrics ParityMetrics, tol ParityTolerance, violations []string) (compositePath, reportPath string, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("gametest: create parity artifact dir %s: %w", dir, err)
	}
	base := sanitizeArtifactName(name)
	if api != "" {
		base += "_" + sanitizeArtifactName(string(api))
	}
	compositePath = filepath.Join(dir, base+".parity.png")
	reportPath = filepath.Join(dir, base+".parity.json")

	composite := CompositeParityDiff(ref, actual, tol.ChannelThreshold, tol.CompareAlpha)
	if err := WritePNG(compositePath, composite); err != nil {
		return compositePath, reportPath, fmt.Errorf("gametest: write composite diff %s: %w", compositePath, err)
	}

	psnrStr := formatPSNRValue(metrics.PSNR)
	safeTol := tol
	safeTol.MaxRMSE = sanitizeJSONFloat(safeTol.MaxRMSE)
	safeTol.MinSSIM = sanitizeJSONFloat(safeTol.MinSSIM)
	safeTol.MaxExceedingRatio = sanitizeJSONFloat(safeTol.MaxExceedingRatio)
	safeTol.MinNonDominantRatio = sanitizeJSONFloat(safeTol.MinNonDominantRatio)

	rep := ParityReport{
		Name:       name,
		API:        api,
		Pass:       len(violations) == 0,
		Violations: violations,
		Metrics: ParityMetricsReport{
			Width:               metrics.Width,
			Height:              metrics.Height,
			ActualWidth:         metrics.ActualWidth,
			ActualHeight:        metrics.ActualHeight,
			SizeMismatch:        metrics.SizeMismatch,
			RMSE:                sanitizeJSONFloat(metrics.RMSE),
			PSNRDB:              psnrStr,
			SSIM:                sanitizeJSONFloat(metrics.SSIM),
			MaxChannelDiff:      metrics.MaxChannelDiff,
			ChannelThreshold:    metrics.ChannelThreshold,
			ExceedingPixels:     metrics.ExceedingPixels,
			ExceedingRatio:      sanitizeJSONFloat(metrics.ExceedingRatio),
			NonDominantRatio:    sanitizeJSONFloat(metrics.NonDominantRatio),
			RefNonDominantRatio: sanitizeJSONFloat(metrics.RefNonDominantRatio),
			Blank:               metrics.Blank,
			RefBlank:            metrics.RefBlank,
		},
		Tolerance: safeTol,
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return compositePath, reportPath, fmt.Errorf("gametest: encode parity report: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(reportPath, data, 0o644); err != nil {
		return compositePath, reportPath, fmt.Errorf("gametest: write parity report %s: %w", reportPath, err)
	}
	return compositePath, reportPath, nil
}

// AssertBackendParity compares actual against ref using opts.Tolerance (or
// DefaultBackendParityTolerance(opts.API) when nil). On mismatch, it writes a
// side-by-side composite PNG (reference | actual | magenta diff) and a JSON
// report to opts.OutputDir, NSGO_PARITY_DIFF_DIR, GOLDEN_DIFF_DIR, or t.TempDir()
// (in that precedence order) and fails t with full metrics and artifact paths.
func AssertBackendParity(t testing.TB, name string, ref, actual image.Image, opts ParityOptions) ParityMetrics {
	t.Helper()
	tol := DefaultBackendParityTolerance(opts.API)
	if opts.Tolerance != nil {
		tol = *opts.Tolerance
	}
	metrics := CompareImages(ref, actual, tol)
	violations := CheckParity(metrics, tol)

	outDir := resolveParityOutDir(opts.OutputDir)
	if len(violations) == 0 {
		if opts.WriteArtifactsOnPass {
			if outDir == "" {
				outDir = t.TempDir()
			}
			if _, _, err := WriteParityArtifacts(outDir, name, opts.API, ref, actual, metrics, tol, nil); err != nil {
				t.Errorf("gametest: write passing parity artifacts for %s: %v", name, err)
			}
		}
		return metrics
	}

	if outDir == "" {
		outDir = t.TempDir()
	}
	compositePath, reportPath, writeErr := WriteParityArtifacts(outDir, name, opts.API, ref, actual, metrics, tol, violations)
	artifactNote := fmt.Sprintf("composite=%s report=%s", compositePath, reportPath)
	if writeErr != nil {
		artifactNote += fmt.Sprintf(" (artifact write error: %v)", writeErr)
	}
	t.Fatalf("backend visual parity failed for %s (%s): %s [RMSE=%.3f PSNR=%s SSIM=%.4f maxDiff=%d exceeding=%.2f%% nonDom=%.4f refNonDom=%.4f; %s]",
		name, opts.API, strings.Join(violations, "; "),
		metrics.RMSE, formatPSNR(metrics.PSNR), metrics.SSIM, metrics.MaxChannelDiff,
		metrics.ExceedingRatio*100, metrics.NonDominantRatio, metrics.RefNonDominantRatio, artifactNote)
	return metrics
}

func resolveParityOutDir(explicit string) string {
	if d := strings.TrimSpace(explicit); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv(EnvParityDiffDir)); d != "" {
		return d
	}
	return strings.TrimSpace(os.Getenv("GOLDEN_DIFF_DIR"))
}

func formatPSNRValue(v float64) string {
	switch {
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func formatPSNR(v float64) string {
	return formatPSNRValue(v) + " dB"
}

func sanitizeJSONFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func sanitizeArtifactName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "parity"
	}
	return out
}

// toRGBA returns a zero-origin 8-bit 4-channel view of img without premultiplying
// non-premultiplied *image.NRGBA buffers (such as decoded PNGs or raw GPU surface
// readbacks) so CompareAlpha=false compares raw RGB channels losslessly.
func toRGBA(img image.Image) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	w, h := b.Dx(), b.Dy()
	switch src := img.(type) {
	case *image.RGBA:
		if b.Min == (image.Point{}) {
			return src
		}
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			off := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(out.Pix[y*out.Stride:y*out.Stride+w*4], src.Pix[off:off+w*4])
		}
		return out
	case *image.NRGBA:
		if b.Min == (image.Point{}) {
			return &image.RGBA{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect}
		}
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			off := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(out.Pix[y*out.Stride:y*out.Stride+w*4], src.Pix[off:off+w*4])
		}
		return out
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			out.SetRGBA(x, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A})
		}
	}
	return out
}

// nonDominantColorRatio quantizes RGB pixels into 5-bit buckets and returns the
// fraction of pixels whose L1 RGB distance from the most frequent bucket center
// exceeds 24, matching the non-blank heuristic used in web/mobile smoke tests.
func nonDominantColorRatio(img *image.RGBA) float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	total := w * h
	if total == 0 {
		return 0
	}
	counts := make(map[uint16]int, 64)
	var dominant uint16
	maxCount := 0
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			key := (uint16(row[off]>>3) << 10) | (uint16(row[off+1]>>3) << 5) | uint16(row[off+2]>>3)
			n := counts[key] + 1
			counts[key] = n
			if n > maxCount {
				maxCount = n
				dominant = key
			}
		}
	}
	domR := int((dominant>>10)&31)<<3 + 4
	domG := int((dominant>>5)&31)<<3 + 4
	domB := int(dominant&31)<<3 + 4
	differing := 0
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			if absInt(int(row[off])-domR)+absInt(int(row[off+1])-domG)+absInt(int(row[off+2])-domB) > 24 {
				differing++
			}
		}
	}
	return float64(differing) / float64(total)
}

// windowedSSIM computes the mean Wang et al. structural similarity index across
// sliding box windows (8x8 clamped to image dimensions) in O(W*H) using summed-area
// tables. Standard 8-bit dynamic range constants C1=(0.01*255)^2 and C2=(0.03*255)^2
// keep constant regions well-conditioned (identical constant frames return 1.0).
func windowedSSIM(a, b []float64, w, h int) float64 {
	if w <= 0 || h <= 0 || len(a) != w*h || len(b) != w*h {
		return 0
	}
	winW := min(8, w)
	winH := min(8, h)
	area := float64(winW * winH)

	stride := w + 1
	satSize := (w + 1) * (h + 1)
	sA := make([]float64, satSize)
	sB := make([]float64, satSize)
	sAA := make([]float64, satSize)
	sBB := make([]float64, satSize)
	sAB := make([]float64, satSize)

	for y := 0; y < h; y++ {
		var rA, rB, rAA, rBB, rAB float64
		srcRow := y * w
		prevRow := y * stride
		curRow := (y + 1) * stride
		for x := 0; x < w; x++ {
			va := a[srcRow+x]
			vb := b[srcRow+x]
			rA += va
			rB += vb
			rAA += va * va
			rBB += vb * vb
			rAB += va * vb
			idx := curRow + x + 1
			up := prevRow + x + 1
			sA[idx] = sA[up] + rA
			sB[idx] = sB[up] + rB
			sAA[idx] = sAA[up] + rAA
			sBB[idx] = sBB[up] + rBB
			sAB[idx] = sAB[up] + rAB
		}
	}

	boxSum := func(sat []float64, x0, y0, x1, y1 int) float64 {
		return sat[y1*stride+x1] - sat[y0*stride+x1] - sat[y1*stride+x0] + sat[y0*stride+x0]
	}

	const (
		c1 = (0.01 * 255.0) * (0.01 * 255.0)
		c2 = (0.03 * 255.0) * (0.03 * 255.0)
	)
	var sumSSIM float64
	windows := 0
	for y := 0; y <= h-winH; y++ {
		y1 := y + winH
		for x := 0; x <= w-winW; x++ {
			x1 := x + winW
			muA := boxSum(sA, x, y, x1, y1) / area
			muB := boxSum(sB, x, y, x1, y1) / area
			varA := max(0.0, boxSum(sAA, x, y, x1, y1)/area-muA*muA)
			varB := max(0.0, boxSum(sBB, x, y, x1, y1)/area-muB*muB)
			covAB := boxSum(sAB, x, y, x1, y1)/area - muA*muB

			num := (2*muA*muB + c1) * (2*covAB + c2)
			den := (muA*muA + muB*muB + c1) * (varA + varB + c2)
			sumSSIM += num / den
			windows++
		}
	}
	if windows == 0 {
		return 0
	}
	return sumSSIM / float64(windows)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
