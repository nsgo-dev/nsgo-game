package render3d

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	smaaResourceOwner = "smaa"

	// SMAAAreaLUTWidth and SMAAAreaLUTHeight are the dimensions of the precomputed
	// Jimenez SMAA Area LUT (160x560 RG8Unorm: left 80px orthogonal, right 80px diagonal).
	SMAAAreaLUTWidth  = 160
	SMAAAreaLUTHeight = 560

	// SMAASearchLUTWidth and SMAASearchLUTHeight are the dimensions of the precomputed
	// Jimenez SMAA Search LUT (66x33 R8Unorm: left 33px for Left/Up, right 33px for Right/Down).
	SMAASearchLUTWidth  = 66
	SMAASearchLUTHeight = 33

	smaaAreaOrthoTileSize = 16
	smaaAreaDiagTileSize  = 20
	smaaAreaSubsamples    = 7

	smaaUniformSize    = 48 // 3 * vec4<f32>
	smaaRingDefaultCap = 16
	smaaMaxUnframedRet = 32
	smaaMaxCachedBGs   = 8
)

// SMAAQuality selects the quality preset for [SMAAPass] (#4284).
type SMAAQuality uint8

const (
	// SMAAQualityDefault resolves to SMAAQualityHigh.
	SMAAQualityDefault SMAAQuality = iota
	// SMAAQualityLow uses threshold 0.15, 4 orthogonal search steps, no diagonal search.
	SMAAQualityLow
	// SMAAQualityMedium uses threshold 0.10, 8 orthogonal search steps, no diagonal search.
	SMAAQualityMedium
	// SMAAQualityHigh uses threshold 0.10, 16 orthogonal search steps, 8 diagonal steps, 25% corner rounding.
	SMAAQualityHigh
	// SMAAQualityUltra uses threshold 0.05, 32 orthogonal search steps, 16 diagonal steps, 25% corner rounding.
	SMAAQualityUltra
)

// String returns the canonical lowercase identifier for q ("low", "medium", "high", "ultra", or "unknown").
func (q SMAAQuality) String() string {
	switch q {
	case SMAAQualityLow:
		return "low"
	case SMAAQualityMedium:
		return "medium"
	case SMAAQualityDefault, SMAAQualityHigh:
		return "high"
	case SMAAQualityUltra:
		return "ultra"
	default:
		return "unknown"
	}
}

// SMAAEdgeMode selects the edge detection metric used in SMAA Pass 1.
type SMAAEdgeMode uint8

const (
	// SMAAEdgeLuma detects edges from Rec. 709 luminance differences (default).
	SMAAEdgeLuma SMAAEdgeMode = iota
	// SMAAEdgeColor detects edges from maximum per-channel RGB differences, catching isoluminant color boundaries.
	SMAAEdgeColor
)

// String returns the canonical lowercase name of m ("luma", "color", or "unknown").
func (m SMAAEdgeMode) String() string {
	switch m {
	case SMAAEdgeLuma:
		return "luma"
	case SMAAEdgeColor:
		return "color"
	default:
		return "unknown"
	}
}

// SMAAConfig configures [SMAAPass] edge detection, pattern search, and corner preservation.
type SMAAConfig struct {
	// Quality selects the SMAA preset (zero defaults to SMAAQualityHigh).
	Quality SMAAQuality
	// EdgeMode selects luminance (default) or max-RGB color edge detection.
	EdgeMode SMAAEdgeMode
	// Threshold overrides the edge detection threshold in (0, 0.5]; 0 uses the preset default.
	Threshold float32
	// MaxSearchSteps overrides the orthogonal pattern search limit in [1, 64]; 0 uses the preset default.
	MaxSearchSteps int
	// MaxSearchStepsDiag overrides the diagonal pattern search limit in [0, 32]; 0 uses the preset default unless DisableDiag is true.
	MaxSearchStepsDiag int
	// CornerRounding controls sharp corner preservation in [0, 100]; 0 uses the preset default unless DisableCornerDetection is true.
	CornerRounding int
	// LocalContrastAdaptationFactor suppresses weak false edges adjacent to stronger edges (>= 1; 0 defaults to 2.0).
	LocalContrastAdaptationFactor float32
	// DisableDiag disables diagonal edge pattern detection even for High/Ultra presets.
	DisableDiag bool
	// DisableCornerDetection disables sharp corner preservation attenuation.
	DisableCornerDetection bool
}

// DefaultSMAAConfig returns the balanced SMAA 1x High preset configuration.
func DefaultSMAAConfig() SMAAConfig {
	return SMAAConfig{
		Quality:                       SMAAQualityHigh,
		EdgeMode:                      SMAAEdgeLuma,
		Threshold:                     0.10,
		MaxSearchSteps:                16,
		MaxSearchStepsDiag:            8,
		CornerRounding:                25,
		LocalContrastAdaptationFactor: 2.0,
	}
}

// Validate checks every field of c and returns an error wrapping [ErrInvalidPostProcess] on invalid values.
func (c SMAAConfig) Validate() error {
	switch c.Quality {
	case SMAAQualityDefault, SMAAQualityLow, SMAAQualityMedium, SMAAQualityHigh, SMAAQualityUltra:
	default:
		return fmt.Errorf("%w: invalid SMAA Quality %d", ErrInvalidPostProcess, c.Quality)
	}
	if c.EdgeMode != SMAAEdgeLuma && c.EdgeMode != SMAAEdgeColor {
		return fmt.Errorf("%w: invalid SMAA EdgeMode %d", ErrInvalidPostProcess, c.EdgeMode)
	}
	if !finite(c.Threshold) || c.Threshold < 0 || c.Threshold > 0.5 {
		return fmt.Errorf("%w: smaa Threshold %v must be finite and in [0, 0.5]", ErrInvalidPostProcess, c.Threshold)
	}
	if c.MaxSearchSteps < 0 || c.MaxSearchSteps > 64 {
		return fmt.Errorf("%w: smaa MaxSearchSteps %d must be in [0, 64]", ErrInvalidPostProcess, c.MaxSearchSteps)
	}
	if c.MaxSearchStepsDiag < 0 || c.MaxSearchStepsDiag > 32 {
		return fmt.Errorf("%w: smaa MaxSearchStepsDiag %d must be in [0, 32]", ErrInvalidPostProcess, c.MaxSearchStepsDiag)
	}
	if c.CornerRounding < 0 || c.CornerRounding > 100 {
		return fmt.Errorf("%w: smaa CornerRounding %d must be in [0, 100]", ErrInvalidPostProcess, c.CornerRounding)
	}
	if !finite(c.LocalContrastAdaptationFactor) || (c.LocalContrastAdaptationFactor != 0 && c.LocalContrastAdaptationFactor < 1) {
		return fmt.Errorf("%w: smaa LocalContrastAdaptationFactor %v must be 0 or >= 1", ErrInvalidPostProcess, c.LocalContrastAdaptationFactor)
	}
	return nil
}

func (c SMAAConfig) normalized() SMAAConfig {
	if c.Quality == SMAAQualityDefault {
		c.Quality = SMAAQualityHigh
	}
	var (
		defThresh     float32 = 0.10
		defSteps      int     = 16
		defDiagSteps  int     = 8
		defCornerRnd  int     = 25
	)
	switch c.Quality {
	case SMAAQualityLow:
		defThresh, defSteps, defDiagSteps, defCornerRnd = 0.15, 4, 0, 0
	case SMAAQualityMedium:
		defThresh, defSteps, defDiagSteps, defCornerRnd = 0.10, 8, 0, 0
	case SMAAQualityHigh:
		defThresh, defSteps, defDiagSteps, defCornerRnd = 0.10, 16, 8, 25
	case SMAAQualityUltra:
		defThresh, defSteps, defDiagSteps, defCornerRnd = 0.05, 32, 16, 25
	}
	if c.Threshold == 0 {
		c.Threshold = defThresh
	}
	if c.MaxSearchSteps == 0 {
		c.MaxSearchSteps = defSteps
	}
	if c.DisableDiag {
		c.MaxSearchStepsDiag = 0
	} else if c.MaxSearchStepsDiag == 0 {
		c.MaxSearchStepsDiag = defDiagSteps
	}
	if c.DisableCornerDetection {
		c.CornerRounding = 0
	} else if c.CornerRounding == 0 {
		c.CornerRounding = defCornerRnd
	}
	if c.LocalContrastAdaptationFactor == 0 {
		c.LocalContrastAdaptationFactor = 2.0
	}
	return c
}

// ============================================================================
// Pure-Go Deterministic SMAA Area & Search LUT Generators (Jimenez 2012)
// ============================================================================

var (
	smaaLUTOnce      sync.Once
	smaaAreaLUTData  []byte
	smaaSearchLUTDat []byte
)

func getSMAALUTBytes() (areaRG8, searchR8 []byte) {
	smaaLUTOnce.Do(func() {
		smaaAreaLUTData = GenerateSMAAAreaLUT()
		smaaSearchLUTDat = GenerateSMAASearchLUT()
	})
	return smaaAreaLUTData, smaaSearchLUTDat
}

// smaaSegmentArea integrates the signed area of the straight segment from (x0, y0)
// to (x1, y1) over the unit pixel interval [px, px+1], returning (belowArea, aboveArea)
// where aboveArea is the positive-y integral and belowArea is the negative-y integral.
func smaaSegmentArea(x0, y0, x1, y1, px float64) (below, above float64) {
	if x1 <= x0 {
		return 0, 0
	}
	a := math.Max(px, x0)
	b := math.Min(px+1.0, x1)
	if b <= a {
		return 0, 0
	}
	slope := (y1 - y0) / (x1 - x0)
	ya := y0 + slope*(a-x0)
	yb := y0 + slope*(b-x0)
	if (ya >= 0 && yb >= 0) || (ya <= 0 && yb <= 0) {
		trap := 0.5 * (ya + yb) * (b - a)
		if trap > 0 {
			return 0, trap
		}
		return -trap, 0
	}
	xz := a + (b-a)*(-ya)/(yb-ya)
	t1 := 0.5 * ya * (xz - a)
	t2 := 0.5 * yb * (b - xz)
	if t1 > 0 {
		above += t1
	} else {
		below += -t1
	}
	if t2 > 0 {
		above += t2
	} else {
		below += -t2
	}
	return below, above
}

// smaaOrthoArea computes the analytical pixel coverage (r=below, g=above) for
// orthogonal crossing-edge pattern (e1, e2) in {0, 1, 2, 3, 4} at distances (left, right)
// with subpixel offset off.
func smaaOrthoArea(e1, e2 int, left, right, off float64) (r, g float64) {
	d := left + right + 1.0
	mid := d * 0.5
	px := left

	// Crossing pattern encoding from bilinear fetch:
	//   0 = none, 1 = UP/LEFT (+0.5), 3 = DOWN/RIGHT (-0.5), 4 = BOTH (sharp T-junction/corner)
	// Index 2 is unused directly; interpolate gently as neutral 0.
	addHalf := func(yLeft, yRight float64, from, to float64) {
		b, a := smaaSegmentArea(from, yLeft+off, to, yRight+off, px)
		r += b
		g += a
	}

	switch e1*5 + e2 {
	case 0*5 + 1, 4*5 + 1: // right UP
		addHalf(0, 0.5, mid, d)
	case 0*5 + 3, 4*5 + 3: // right DOWN
		addHalf(0, -0.5, mid, d)
	case 1*5 + 0, 1*5 + 4: // left UP
		addHalf(0.5, 0, 0, mid)
	case 3*5 + 0, 3*5 + 4: // left DOWN
		addHalf(-0.5, 0, 0, mid)
	case 1*5 + 1: // U-shape UP
		addHalf(0.5, 0, 0, mid)
		addHalf(0, 0.5, mid, d)
	case 3*5 + 3: // U-shape DOWN
		addHalf(-0.5, 0, 0, mid)
		addHalf(0, -0.5, mid, d)
	case 1*5 + 3: // Z-shape UP -> DOWN
		addHalf(0.5, -0.5, 0, d)
	case 3*5 + 1: // Z-shape DOWN -> UP
		addHalf(-0.5, 0.5, 0, d)
	default:
		return 0, 0
	}
	return r, g
}

// smaaDiagArea computes analytical coverage for diagonal edge patterns (e1, e2) in {0..3}
// at diagonal search distances (left, right). End codes: 0 = abrupt stop, 1 = vertical end,
// 2 = horizontal end, 3 = diagonal continues past max_diag or viewport boundary.
func smaaDiagArea(e1, e2 int, left, right, off float64) (r, g float64) {
	d := left + right + 1.0
	if d <= 0 {
		return 0, 0
	}
	px := left
	contR := math.Max(0, math.Min(0.5, 0.25-off*0.5))
	contG := math.Max(0, math.Min(0.5, 0.25+off*0.5))
	switch e1*4 + e2 {
	case 3*4 + 3: // continuing 45-degree diagonal on both ends
		return contR, contG
	case 3*4 + 0: // continuing left, stopped abruptly on right
		scale := (right + 0.5) / d
		return contR * scale, contG * scale
	case 0*4 + 3: // stopped abruptly on left, continuing right
		scale := (left + 0.5) / d
		return contR * scale, contG * scale
	case 3*4 + 1: // continuing left, vertical bend on right
		b, a := smaaSegmentArea(0, 0.0+off, d, 0.5+off, px)
		t := (right + 0.5) / d
		return contR*t + b*(1-t), contG*t + a*(1-t)
	case 3*4 + 2: // continuing left, horizontal bend on right
		b, a := smaaSegmentArea(0, 0.0+off, d, -0.5+off, px)
		t := (right + 0.5) / d
		return contR*t + b*(1-t), contG*t + a*(1-t)
	case 1*4 + 3: // vertical bend on left, continuing right
		b, a := smaaSegmentArea(0, 0.5+off, d, 0.0+off, px)
		t := (left + 0.5) / d
		return contR*t + b*(1-t), contG*t + a*(1-t)
	case 2*4 + 3: // horizontal bend on left, continuing right
		b, a := smaaSegmentArea(0, -0.5+off, d, 0.0+off, px)
		t := (left + 0.5) / d
		return contR*t + b*(1-t), contG*t + a*(1-t)
	case 0*4 + 1, 0*4 + 2:
		return smaaSegmentArea(0, 0.0+off, d, 0.5+off, px)
	case 1*4 + 0, 2*4 + 0:
		return smaaSegmentArea(0, 0.5+off, d, 0.0+off, px)
	case 1*4 + 1, 2*4 + 2:
		return smaaSegmentArea(0, 0.5+off, d, 0.5+off, px)
	case 1*4 + 2:
		return smaaSegmentArea(0, 0.5+off, d, -0.5+off, px)
	case 2*4 + 1:
		return smaaSegmentArea(0, -0.5+off, d, 0.5+off, px)
	default:
		return 0, 0
	}
}

func smaaQuantizeU8(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return byte(math.Floor(v*255.0 + 0.5))
}

// GenerateSMAAAreaLUT deterministically computes the 160x560 RG8Unorm SMAA Area
// lookup texture (2 bytes per texel: R=below/right blend weight, G=above/left blend weight).
func GenerateSMAAAreaLUT() []byte {
	out := make([]byte, SMAAAreaLUTWidth*SMAAAreaLUTHeight*2)
	subsampleOffsets := [smaaAreaSubsamples]float64{0.0, 0.25, -0.25, 0.125, -0.125, 0.375, -0.375}

	for block, off := range subsampleOffsets {
		baseY := block * 80
		// Left half (x in [0..79]): 5x5 orthogonal tiles of 16x16 using sqrt(d) indexing.
		for e2 := range 5 {
			for e1 := range 5 {
				tileX := e1 * smaaAreaOrthoTileSize
				tileY := baseY + e2*smaaAreaOrthoTileSize
				for y := range smaaAreaOrthoTileSize {
					right := float64(y * y)
					for x := range smaaAreaOrthoTileSize {
						left := float64(x * x)
						r, g := smaaOrthoArea(e1, e2, left, right, off)
						idx := ((tileY+y)*SMAAAreaLUTWidth + (tileX + x)) * 2
						out[idx+0] = smaaQuantizeU8(r)
						out[idx+1] = smaaQuantizeU8(g)
					}
				}
			}
		}

		// Right half (x in [80..159]): 4x4 diagonal tiles of 20x20 using linear d indexing.
		for e2 := range 4 {
			for e1 := range 4 {
				tileX := 80 + e1*smaaAreaDiagTileSize
				tileY := baseY + e2*smaaAreaDiagTileSize
				for y := range smaaAreaDiagTileSize {
					right := float64(y)
					for x := range smaaAreaDiagTileSize {
						left := float64(x)
						r, g := smaaDiagArea(e1, e2, left, right, off)
						idx := ((tileY+y)*SMAAAreaLUTWidth + (tileX + x)) * 2
						out[idx+0] = smaaQuantizeU8(r)
						out[idx+1] = smaaQuantizeU8(g)
					}
				}
			}
		}
	}
	return out
}

// GenerateSMAASearchLUT deterministically computes the 66x33 R8Unorm SMAA Search
// lookup texture decoding 4-bit bilinear edge samples (weights 1,3,7,21 / 32) into
// final end-of-search pixel counts (0 -> 0, 1 -> 128, 2 -> 255).
func GenerateSMAASearchLUT() []byte {
	out := make([]byte, SMAASearchLUTWidth*SMAASearchLUTHeight)
	weights := [4]int{1, 3, 7, 21} // (b_far_other, b_near_other, b_far_main, b_near_main)

	encodeDelta := func(delta int) byte {
		switch delta {
		case 1:
			return 128
		case 2:
			return 255
		default:
			return 0
		}
	}

	for crossBits := range 16 {
		cx := 0
		for b := range 4 {
			if (crossBits>>b)&1 != 0 {
				cx += weights[b]
			}
		}
		cFarOther := (crossBits >> 0) & 1
		cNearOther := (crossBits >> 1) & 1
		cFarMain := (crossBits >> 2) & 1
		cNearMain := (crossBits >> 3) & 1

		for mainBits := range 16 {
			my := 0
			for b := range 4 {
				if (mainBits>>b)&1 != 0 {
					my += weights[b]
				}
			}
			mFarMain := (mainBits >> 2) & 1
			mNearMain := (mainBits >> 3) & 1

			// Left / Up half (x in [0..32]): near is current stop pixel, far is 1 pixel further.
			// Crossing edge at near (cNearMain || cNearOther) sits on the left/top border of near:
			// near pixel itself is still active (delta=1), but search does not cross into far.
			var dLeft int
			if mNearMain == 0 {
				dLeft = 0
			} else if mFarMain == 0 || cNearMain != 0 || cNearOther != 0 {
				dLeft = 1
			} else {
				dLeft = 2
			}
			out[my*SMAASearchLUTWidth+cx] = encodeDelta(dLeft)

			// Right / Down half (x in [33..65]): crossing edge at near (cNearMain || cNearOther)
			// sits on the left/top border of near (BEFORE near), so delta = 0.
			// Crossing edge at far (cFarMain || cFarOther) sits between near and far, so delta = 1.
			var dRight int
			if mNearMain == 0 || cNearMain != 0 || cNearOther != 0 {
				dRight = 0
			} else if mFarMain == 0 || cFarMain != 0 || cFarOther != 0 {
				dRight = 1
			} else {
				dRight = 2
			}
			out[my*SMAASearchLUTWidth+(33+cx)] = encodeDelta(dRight)
		}
	}
	return out
}

// ============================================================================
// SMAA 3-Pass Portable WGSL Shaders
// ============================================================================

const smaaEdgeWGSL = postFullscreenVertexWGSL + `
struct SMAAUniform {
	metrics: vec4<f32>, // x=1/w, y=1/h, z=w, w=h
	params0: vec4<f32>, // x=threshold, y=local_contrast_adapt, z=edge_mode (0=luma,1=color), w=0
	params1: vec4<f32>, // x=max_steps, y=max_diag_steps, z=corner_rounding_factor, w=srgb_to_linear
}

@group(0) @binding(0) var<uniform> u: SMAAUniform;
@group(0) @binding(1) var color_tex: texture_2d<f32>;
@group(0) @binding(2) var color_samp: sampler;

fn smaa_luma(rgb: vec3<f32>) -> f32 {
	return dot(rgb, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn smaa_diff(a: vec3<f32>, b: vec3<f32>, color_mode: bool) -> f32 {
	if (color_mode) {
		let d = abs(a - b);
		return max(d.r, max(d.g, d.b));
	}
	return abs(smaa_luma(a) - smaa_luma(b));
}

@fragment
fn fs_smaa_edges(in: PostVertexOut) -> @location(0) vec4<f32> {
	let inv = u.metrics.xy;
	let thresh = u.params0.x;
	let adapt = u.params0.y;
	let color_mode = u.params0.z > 0.5;
	let uv = in.uv;

	let c = textureSampleLevel(color_tex, color_samp, uv, 0.0).rgb;
	let cL = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(-inv.x, 0.0), 0.0).rgb;
	let cT = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(0.0, -inv.y), 0.0).rgb;

	let dL = smaa_diff(c, cL, color_mode);
	let dT = smaa_diff(c, cT, color_mode);

	var edgeL: f32 = select(0.0, 1.0, dL >= thresh);
	var edgeT: f32 = select(0.0, 1.0, dT >= thresh);
	if (edgeL + edgeT == 0.0) {
		return vec4<f32>(0.0, 0.0, 0.0, 1.0);
	}

	let cR = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(inv.x, 0.0), 0.0).rgb;
	let cB = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(0.0, inv.y), 0.0).rgb;
	let cLL = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(-2.0 * inv.x, 0.0), 0.0).rgb;
	let cTT = textureSampleLevel(color_tex, color_samp, uv + vec2<f32>(0.0, -2.0 * inv.y), 0.0).rgb;

	let dR = smaa_diff(c, cR, color_mode);
	let dB = smaa_diff(c, cB, color_mode);
	let dLL = smaa_diff(cL, cLL, color_mode);
	let dTT = smaa_diff(cT, cTT, color_mode);

	let max_d = max(max(dL, dT), max(dR, dB));
	let final_d = max(max_d, max(dLL, dTT));

	if (edgeL > 0.5 && dL * adapt < final_d) {
		edgeL = 0.0;
	}
	if (edgeT > 0.5 && dT * adapt < final_d) {
		edgeT = 0.0;
	}
	return vec4<f32>(edgeL, edgeT, 0.0, 1.0);
}
`

const smaaWeightsWGSL = postFullscreenVertexWGSL + `
struct SMAAUniform {
	metrics: vec4<f32>, // x=1/w, y=1/h, z=w, w=h
	params0: vec4<f32>, // x=threshold, y=local_contrast_adapt, z=edge_mode, w=0
	params1: vec4<f32>, // x=max_steps, y=max_diag_steps, z=corner_rounding_factor, w=srgb_to_linear
}

@group(0) @binding(0) var<uniform> u: SMAAUniform;
@group(0) @binding(1) var edges_tex: texture_2d<f32>;
@group(0) @binding(2) var area_tex: texture_2d<f32>;
@group(0) @binding(3) var search_tex: texture_2d<f32>;
@group(0) @binding(4) var linear_samp: sampler;

fn smaa_search_length(e_cross: f32, e_main: f32, half_offset: i32) -> f32 {
	let ix = clamp(i32(round(32.0 * clamp(e_cross, 0.0, 1.0))), 0, 32) + half_offset;
	let iy = clamp(i32(round(32.0 * clamp(e_main, 0.0, 1.0))), 0, 32);
	let v = textureLoad(search_tex, vec2<i32>(ix, iy), 0).r;
	return round(v * 2.0);
}

fn smaa_area(dist: vec2<f32>, e1: f32, e2: f32) -> vec2<f32> {
	let sd = sqrt(max(dist, vec2<f32>(0.0, 0.0)));
	let c1 = clamp(round(4.0 * clamp(e1, 0.0, 1.0)), 0.0, 4.0);
	let c2 = clamp(round(4.0 * clamp(e2, 0.0, 1.0)), 0.0, 4.0);
	let tc_px = vec2<f32>(c1 * 16.0 + min(sd.x, 15.0), c2 * 16.0 + min(sd.y, 15.0));
	let uv = (tc_px + vec2<f32>(0.5, 0.5)) * vec2<f32>(1.0 / 160.0, 1.0 / 560.0);
	return textureSampleLevel(area_tex, linear_samp, uv, 0.0).rg;
}

fn smaa_area_diag(dist: vec2<f32>, e1: f32, e2: f32) -> vec2<f32> {
	let c1 = clamp(round(e1), 0.0, 3.0);
	let c2 = clamp(round(e2), 0.0, 3.0);
	let tc_px = vec2<f32>(80.0 + c1 * 20.0 + min(max(dist.x, 0.0), 19.0), c2 * 20.0 + min(max(dist.y, 0.0), 19.0));
	let uv = (tc_px + vec2<f32>(0.5, 0.5)) * vec2<f32>(1.0 / 160.0, 1.0 / 560.0);
	return textureSampleLevel(area_tex, linear_samp, uv, 0.0).rg;
}

fn smaa_search_x_left(uv: vec2<f32>, max_steps: i32) -> f32 {
	let inv = u.metrics.xy;
	var tc = uv + vec2<f32>(-0.25 * inv.x, -0.125 * inv.y);
	var steps: f32 = 0.0;
	var e = vec2<f32>(0.0, 0.0);
	var stopped = false;
	for (var i: i32 = 0; i < 64; i = i + 1) {
		if (i >= max_steps || tc.x < 0.0) {
			break;
		}
		e = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).rg;
		if (e.g <= 0.8281 || e.r > 0.001) {
			stopped = true;
			break;
		}
		steps = steps + 2.0;
		tc.x = tc.x - 2.0 * inv.x;
	}
	var delta: f32 = 0.0;
	if (stopped) {
		delta = smaa_search_length(e.r, e.g, 0);
	}
	return max(steps + delta - 1.0, 0.0);
}

fn smaa_search_x_right(uv: vec2<f32>, max_steps: i32) -> f32 {
	let inv = u.metrics.xy;
	var tc = uv + vec2<f32>(1.25 * inv.x, -0.125 * inv.y);
	var steps: f32 = 0.0;
	var e = vec2<f32>(0.0, 0.0);
	var stopped = false;
	for (var i: i32 = 0; i < 64; i = i + 1) {
		if (i >= max_steps || tc.x > 1.0) {
			break;
		}
		e = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).rg;
		if (e.g <= 0.8281 || e.r > 0.001) {
			stopped = true;
			break;
		}
		steps = steps + 2.0;
		tc.x = tc.x + 2.0 * inv.x;
	}
	var delta: f32 = 0.0;
	if (stopped) {
		delta = smaa_search_length(e.r, e.g, 33);
	}
	return max(steps + delta, 0.0);
}

fn smaa_search_y_up(uv: vec2<f32>, max_steps: i32) -> f32 {
	let inv = u.metrics.xy;
	var tc = uv + vec2<f32>(-0.125 * inv.x, -0.25 * inv.y);
	var steps: f32 = 0.0;
	var e = vec2<f32>(0.0, 0.0);
	var stopped = false;
	for (var i: i32 = 0; i < 64; i = i + 1) {
		if (i >= max_steps || tc.y < 0.0) {
			break;
		}
		e = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).rg;
		if (e.r <= 0.8281 || e.g > 0.001) {
			stopped = true;
			break;
		}
		steps = steps + 2.0;
		tc.y = tc.y - 2.0 * inv.y;
	}
	var delta: f32 = 0.0;
	if (stopped) {
		delta = smaa_search_length(e.g, e.r, 0);
	}
	return max(steps + delta - 1.0, 0.0);
}

fn smaa_search_y_down(uv: vec2<f32>, max_steps: i32) -> f32 {
	let inv = u.metrics.xy;
	var tc = uv + vec2<f32>(-0.125 * inv.x, 1.25 * inv.y);
	var steps: f32 = 0.0;
	var e = vec2<f32>(0.0, 0.0);
	var stopped = false;
	for (var i: i32 = 0; i < 64; i = i + 1) {
		if (i >= max_steps || tc.y > 1.0) {
			break;
		}
		e = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).rg;
		if (e.r <= 0.8281 || e.g > 0.001) {
			stopped = true;
			break;
		}
		steps = steps + 2.0;
		tc.y = tc.y + 2.0 * inv.y;
	}
	var delta: f32 = 0.0;
	if (stopped) {
		delta = smaa_search_length(e.g, e.r, 33);
	}
	return max(steps + delta, 0.0);
}

fn smaa_search_diag1(uv: vec2<f32>, dir: vec2<f32>, max_diag: i32) -> vec2<f32> {
	let inv = u.metrics.xy;
	var tc = uv;
	var steps: f32 = 0.0;
	var end_edge: f32 = 3.0;
	for (var i: i32 = 0; i < 32; i = i + 1) {
		if (i >= max_diag) {
			break;
		}
		tc = tc + dir * inv;
		if (tc.x < 0.0 || tc.x > 1.0 || tc.y < 0.0 || tc.y > 1.0) {
			break;
		}
		let e = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).rg;
		if (e.r + e.g < 1.5) {
			end_edge = select(0.0, 1.0, e.r > 0.5) + select(0.0, 2.0, e.g > 0.5);
			break;
		}
		steps = steps + 1.0;
	}
	return vec2<f32>(steps, end_edge);
}

fn smaa_search_diag2(uv: vec2<f32>, dir: vec2<f32>, max_diag: i32) -> vec2<f32> {
	let inv = u.metrics.xy;
	var tc = uv;
	var steps: f32 = 0.0;
	var end_edge: f32 = 3.0;
	for (var i: i32 = 0; i < 32; i = i + 1) {
		if (i >= max_diag) {
			break;
		}
		tc = tc + dir * inv;
		if (tc.x < 0.0 || tc.x > 1.0 || tc.y < 0.0 || tc.y > 1.0) {
			break;
		}
		let eg = textureSampleLevel(edges_tex, linear_samp, tc, 0.0).g;
		var er: f32 = 0.0;
		if (tc.x + inv.x <= 1.0) {
			er = textureSampleLevel(edges_tex, linear_samp, tc + vec2<f32>(inv.x, 0.0), 0.0).r;
		}
		if (er + eg < 1.5) {
			end_edge = select(0.0, 1.0, er > 0.5) + select(0.0, 2.0, eg > 0.5);
			break;
		}
		steps = steps + 1.0;
	}
	return vec2<f32>(steps, end_edge);
}

@fragment
fn fs_smaa_weights(in: PostVertexOut) -> @location(0) vec4<f32> {
	let inv = u.metrics.xy;
	let max_steps = clamp(i32(u.params1.x + 0.5), 1, 64);
	let max_diag = clamp(i32(u.params1.y + 0.5), 0, 32);
	let corner_factor = clamp(u.params1.z, 0.0, 1.0);
	let uv = in.uv;

	let e = textureSampleLevel(edges_tex, linear_samp, uv, 0.0).rg;
	var weights = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var diag_used = false;

	// Horizontal TOP edge (edges.g > 0): computes weights.rg (r = blend up, g = bottom neighbor blends down).
	if (e.g > 0.5) {
		if (max_diag > 0) {
			var is_checker = false;
			if (uv.x - inv.x >= 0.0 && uv.x + inv.x <= 1.0) {
				let gl = textureSampleLevel(edges_tex, linear_samp, uv + vec2<f32>(-inv.x, 0.0), 0.0).g;
				let gr = textureSampleLevel(edges_tex, linear_samp, uv + vec2<f32>(inv.x, 0.0), 0.0).g;
				if (gl > 0.5 && gr > 0.5) {
					is_checker = true;
				}
			}
			if (!is_checker && uv.y - inv.y >= 0.0 && uv.y + inv.y <= 1.0) {
				let ru = textureSampleLevel(edges_tex, linear_samp, uv + vec2<f32>(0.0, -inv.y), 0.0).r;
				let rd = textureSampleLevel(edges_tex, linear_samp, uv + vec2<f32>(0.0, inv.y), 0.0).r;
				if (ru > 0.5 && rd > 0.5) {
					is_checker = true;
				}
			}
			var dw = vec2<f32>(0.0, 0.0);
			if (!is_checker && e.r > 0.5) {
				let d1 = smaa_search_diag1(uv, vec2<f32>(-1.0, 1.0), max_diag);
				let d2 = smaa_search_diag1(uv, vec2<f32>(1.0, -1.0), max_diag);
				if (d1.x + d2.x > 2.0) {
					dw = smaa_area_diag(vec2<f32>(d1.x, d2.x), d1.y, d2.y);
				}
			}
			if (!is_checker && dw.x + dw.y <= 0.001 && uv.x + inv.x <= 1.0) {
				let er_right = textureSampleLevel(edges_tex, linear_samp, uv + vec2<f32>(inv.x, 0.0), 0.0).r;
				if (er_right > 0.5) {
					let d1 = smaa_search_diag2(uv, vec2<f32>(-1.0, -1.0), max_diag);
					let d2 = smaa_search_diag2(uv, vec2<f32>(1.0, 1.0), max_diag);
					if (d1.x + d2.x > 2.0) {
						dw = smaa_area_diag(vec2<f32>(d1.x, d2.x), d1.y, d2.y);
					}
				}
			}
			if (dw.x + dw.y > 0.001) {
				weights.x = dw.x;
				weights.y = dw.y;
				diag_used = true;
			}
		}
		if (!diag_used) {
			let d_left = smaa_search_x_left(uv, max_steps);
			let d_right = smaa_search_x_right(uv, max_steps);

			let uv_e1 = vec2<f32>(uv.x - d_left * inv.x, uv.y - 0.25 * inv.y);
			let uv_e2 = vec2<f32>(uv.x + (d_right + 1.0) * inv.x, uv.y - 0.25 * inv.y);
			let e1 = textureSampleLevel(edges_tex, linear_samp, uv_e1, 0.0).r;
			let e2 = textureSampleLevel(edges_tex, linear_samp, uv_e2, 0.0).r;

			var w = smaa_area(vec2<f32>(d_left, d_right), e1, e2);

			// Sharp corner preservation for horizontal edges (Jimenez crossing-edge continuation check).
			if (corner_factor < 0.999) {
				var corner_dn = false;
				var corner_up = false;
				if (d_left <= d_right) {
					let xl = uv.x - d_left * inv.x;
					if (xl >= 0.0) {
						if (uv.y + inv.y <= 1.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(xl, uv.y + inv.y), 0.0).r > 0.5) {
							corner_dn = true;
						}
						if (uv.y - 2.0 * inv.y >= 0.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(xl, uv.y - 2.0 * inv.y), 0.0).r > 0.5) {
							corner_up = true;
						}
					}
				}
				if (d_right <= d_left) {
					let xr = uv.x + (d_right + 1.0) * inv.x;
					if (xr <= 1.0) {
						if (uv.y + inv.y <= 1.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(xr, uv.y + inv.y), 0.0).r > 0.5) {
							corner_dn = true;
						}
						if (uv.y - 2.0 * inv.y >= 0.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(xr, uv.y - 2.0 * inv.y), 0.0).r > 0.5) {
							corner_up = true;
						}
					}
				}
				if (corner_dn) {
					w.x = w.x * corner_factor;
				}
				if (corner_up) {
					w.y = w.y * corner_factor;
				}
			}
			weights.x = w.x;
			weights.y = w.y;
		}
	}

	// Vertical LEFT edge (edges.r > 0): computes weights.ba (b = blend left, a = left neighbor blends right).
	if (e.r > 0.5 && !diag_used) {
		let d_up = smaa_search_y_up(uv, max_steps);
		let d_down = smaa_search_y_down(uv, max_steps);

		let uv_e1 = vec2<f32>(uv.x - 0.25 * inv.x, uv.y - d_up * inv.y);
		let uv_e2 = vec2<f32>(uv.x - 0.25 * inv.x, uv.y + (d_down + 1.0) * inv.y);
		let e1 = textureSampleLevel(edges_tex, linear_samp, uv_e1, 0.0).g;
		let e2 = textureSampleLevel(edges_tex, linear_samp, uv_e2, 0.0).g;

		var w = smaa_area(vec2<f32>(d_up, d_down), e1, e2);

		// Sharp corner preservation for vertical edges (Jimenez crossing-edge continuation check).
		if (corner_factor < 0.999) {
			var corner_rt = false;
			var corner_lt = false;
			if (d_up <= d_down) {
				let yt = uv.y - d_up * inv.y;
				if (yt >= 0.0) {
					if (uv.x + inv.x <= 1.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(uv.x + inv.x, yt), 0.0).g > 0.5) {
						corner_rt = true;
					}
					if (uv.x - 2.0 * inv.x >= 0.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(uv.x - 2.0 * inv.x, yt), 0.0).g > 0.5) {
						corner_lt = true;
					}
				}
			}
			if (d_down <= d_up) {
				let yb = uv.y + (d_down + 1.0) * inv.y;
				if (yb <= 1.0) {
					if (uv.x + inv.x <= 1.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(uv.x + inv.x, yb), 0.0).g > 0.5) {
						corner_rt = true;
					}
					if (uv.x - 2.0 * inv.x >= 0.0 && textureSampleLevel(edges_tex, linear_samp, vec2<f32>(uv.x - 2.0 * inv.x, yb), 0.0).g > 0.5) {
						corner_lt = true;
					}
				}
			}
			if (corner_rt) {
				w.x = w.x * corner_factor;
			}
			if (corner_lt) {
				w.y = w.y * corner_factor;
			}
		}
		weights.z = w.x;
		weights.w = w.y;
	}

	return weights;
}
`

const smaaBlendWGSL = postFullscreenVertexWGSL + `
struct SMAAUniform {
	metrics: vec4<f32>, // x=1/w, y=1/h, z=w, w=h
	params0: vec4<f32>,
	params1: vec4<f32>, // w=srgb_to_linear (0 or 1)
}

@group(0) @binding(0) var<uniform> u: SMAAUniform;
@group(0) @binding(1) var color_tex: texture_2d<f32>;
@group(0) @binding(2) var weights_tex: texture_2d<f32>;
@group(0) @binding(3) var linear_samp: sampler;

fn smaa_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_smaa_blend(in: PostVertexOut) -> @location(0) vec4<f32> {
	let inv = u.metrics.xy;
	let uv = in.uv;
	let center = textureSampleLevel(color_tex, linear_samp, uv, 0.0);

	// Fetch the 4 blending weights affecting this pixel:
	//   w_top    = weights(x, y).r     (blend upward with y-1)
	//   w_bottom = weights(x, y+1).g   (blend downward with y+1)
	//   w_left   = weights(x, y).b     (blend leftward with x-1)
	//   w_right  = weights(x+1, y).a   (blend rightward with x+1)
	let wc = textureSampleLevel(weights_tex, linear_samp, uv, 0.0);
	var w_right: f32 = 0.0;
	if (uv.x + inv.x <= 1.0) {
		w_right = textureSampleLevel(weights_tex, linear_samp, uv + vec2<f32>(inv.x, 0.0), 0.0).a;
	}
	var w_bottom: f32 = 0.0;
	if (uv.y + inv.y <= 1.0) {
		w_bottom = textureSampleLevel(weights_tex, linear_samp, uv + vec2<f32>(0.0, inv.y), 0.0).g;
	}
	let w_top = wc.r;
	let w_left = wc.b;

	var out_rgb = center.rgb;
	let sum_all = w_right + w_bottom + w_top + w_left;
	if (sum_all >= 1e-5) {
		let horiz = max(w_left, w_right) > max(w_top, w_bottom);
		var off1: vec2<f32>;
		var off2: vec2<f32>;
		var bw: vec2<f32>;
		if (horiz) {
			off1 = vec2<f32>(w_right * inv.x, 0.0);
			off2 = vec2<f32>(-w_left * inv.x, 0.0);
			bw = vec2<f32>(w_right, w_left);
		} else {
			off1 = vec2<f32>(0.0, w_bottom * inv.y);
			off2 = vec2<f32>(0.0, -w_top * inv.y);
			bw = vec2<f32>(w_bottom, w_top);
		}
		let wsum = max(bw.x + bw.y, 1e-5);
		bw = bw / wsum;
		let c1 = textureSampleLevel(color_tex, linear_samp, clamp(uv + off1, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0)), 0.0).rgb;
		let c2 = textureSampleLevel(color_tex, linear_samp, clamp(uv + off2, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0)), 0.0).rgb;
		out_rgb = c1 * bw.x + c2 * bw.y;
	}

	if (u.params1.w > 0.5) {
		let lin = vec3<f32>(
			smaa_srgb_to_linear(out_rgb.r),
			smaa_srgb_to_linear(out_rgb.g),
			smaa_srgb_to_linear(out_rgb.b),
		);
		return vec4<f32>(lin, center.a);
	}
	return vec4<f32>(out_rgb, center.a);
}
`

// ============================================================================
// SMAAPass
// ============================================================================

// SMAAPassOptions configures [NewSMAAPass].
type SMAAPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	TargetFormat gpu.TextureFormat // destination format; defaults to dev.SurfaceFormat() or FormatRGBA8Unorm
	Retained     bool
	Config       SMAAConfig
}

type smaaPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type smaaBGKey struct {
	tex0     *gpu.Texture
	ep0      uint32
	tex1     *gpu.Texture
	ep1      uint32
	buf      *gpu.Buffer
	bufEp    uint32
	areaEp   uint32
	searchEp uint32
	kind     uint8
}

type smaaBGEntry struct {
	key   smaaBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type smaaRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
}

// SMAAPass executes 3-pass Subpixel Morphological Anti-Aliasing (SMAA 1x):
//  1. Luma/color edge detection with local contrast adaptation
//  2. Blending weight calculation via precomputed pure-Go Area and Search LUT textures
//  3. Neighborhood blending preserving alpha and handling hardware sRGB targets without double-gamma
//
// SMAAPass implements [PostPass] so it plugs directly into [PostComposer] and can
// also be applied standalone via [SMAAPass.Apply].
type SMAAPass struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	name         string
	width        uint32
	height       uint32
	targetFormat gpu.TextureFormat
	retained     bool
	enabled      bool
	cfg          SMAAConfig

	vb         *gpu.Buffer
	linearSamp *gpu.Sampler
	areaTex    *gpu.Texture
	searchTex  *gpu.Texture

	edgeLayout   *gpu.BindGroupLayout
	weightLayout *gpu.BindGroupLayout
	blendLayout  *gpu.BindGroupLayout
	edgePipe     *gpu.Pipeline
	weightPipe   *gpu.Pipeline
	blendMod     *gpu.ShaderModule
	blendPipes   []smaaPipeEntry

	ringScope   *core.Scope
	ringBuf     *gpu.Buffer
	ringTrackID uint64
	ringAlign   uint64
	ringCap      int
	ringCursor   int
	frameStarted bool

	targetScope *core.Scope
	edgesRT     *gpu.RenderTarget
	weightsRT   *gpu.RenderTarget
	targetTrack trackedResourceSet

	bgCache  []smaaBGEntry
	retired  []smaaRetired
	baseTrk  trackedResourceSet
	colorAtt [1]gpu.ColorAttachment
	closed   bool
}

// NewSMAAPass compiles the 3-pass SMAA shaders, uploads the deterministically
// precomputed Area (160x560 RG8Unorm) and Search (66x33 R8Unorm) LUT textures,
// and allocates resolution-dependent edge/weight render targets on dev scoped to cx.
func NewSMAAPass(cx *core.Scope, dev *gpu.Device, opts SMAAPassOptions) (*SMAAPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	targetFmt, err := postResolveOutputFormat(dev, opts.TargetFormat)
	if err != nil {
		return nil, err
	}

	edgeMod, err := compileCachedWGSL(smaaEdgeWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile SMAA edge shader: %w", err)
	}
	weightMod, err := compileCachedWGSL(smaaWeightsWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile SMAA weight shader: %w", err)
	}
	blendMod, err := compileCachedWGSL(smaaBlendWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile SMAA blend shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.smaa"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((smaaUniformSize + align - 1) / align) * align

	baseScope := ownedChildScope(cx)
	p := &SMAAPass{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		label:        label,
		name:         "smaa",
		width:        opts.Width,
		height:       opts.Height,
		targetFormat: targetFmt,
		retained:     opts.Retained,
		enabled:      true,
		cfg:          opts.Config.normalized(),
		blendMod:     blendMod,
		ringAlign:    align,
		ringCap:      smaaRingDefaultCap,
	}

	areaBytes, searchBytes := getSMAALUTBytes()

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: smaaResourceOwner})

		p.linearSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".linear",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.areaTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".area_lut",
			Dimension: gpu.Dim2D,
			Width:     SMAAAreaLUTWidth,
			Height:    SMAAAreaLUTHeight,
			MipLevels: 1,
			Format:    gpu.FormatRG8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{
			Label:  label + ".area_lut",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRG8Unorm.ByteSize(SMAAAreaLUTWidth, SMAAAreaLUTHeight),
			Format: gpu.FormatRG8Unorm.String(),
			Owner:  smaaResourceOwner,
		})
		dev.WriteTextureMip(p.areaTex, 0, 0, areaBytes, SMAAAreaLUTWidth*2)

		p.searchTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".search_lut",
			Dimension: gpu.Dim2D,
			Width:     SMAASearchLUTWidth,
			Height:    SMAASearchLUTHeight,
			MipLevels: 1,
			Format:    gpu.FormatR8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{
			Label:  label + ".search_lut",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatR8Unorm.ByteSize(SMAASearchLUTWidth, SMAASearchLUTHeight),
			Format: gpu.FormatR8Unorm.String(),
			Owner:  smaaResourceOwner,
		})
		dev.WriteTextureMip(p.searchTex, 0, 0, searchBytes, SMAASearchLUTWidth)

		p.edgeLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".edge.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.weightLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".weight.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.blendLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".blend.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.edgePipe, err = createPostPipelineRetained(baseScope, dev, label+".edge.pipe", edgeMod, "fs_smaa_edges", p.edgeLayout, gpu.FormatRGBA8Unorm, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".edge.pipe", smaaResourceOwner)
		p.weightPipe, err = createPostPipelineRetained(baseScope, dev, label+".weight.pipe", weightMod, "fs_smaa_weights", p.weightLayout, gpu.FormatRGBA8Unorm, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".weight.pipe", smaaResourceOwner)
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.blendPipelineFor(dev, targetFmt); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev, opts.Width, opts.Height, false); err != nil {
		_ = p.Close()
		return nil, err
	}
	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *SMAAPass) initRing(dev *gpu.Device) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	runInScope(p.baseScope, func() {
		p.ringTrackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: smaaResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	return nil
}

func (p *SMAAPass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: SMAA uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < smaaRingDefaultCap {
				newCap = smaaRingDefaultCap
			}
			newBytes := uint64(newCap) * p.ringAlign
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, err
			}
			p.retire(smaaRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(smaaRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = smaaBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: smaaResourceOwner,
			})
		}
	}
	off := uint32(uint64(p.ringCursor) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, nil
}

func (p *SMAAPass) allocTargets(dev *gpu.Device, w, h uint32, deferOld bool) error {
	nextScope := ownedChildScope(p.baseScope)
	var (
		edgesRT, weightsRT *gpu.RenderTarget
		nextTrack          trackedResourceSet
		err                error
	)
	runInScope(nextScope, func() {
		edgesRT, err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       p.label + ".edges",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		nextTrack.addRenderTarget(nextScope, p.label+".edges", smaaResourceOwner, w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
		weightsRT, err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       p.label + ".weights",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		nextTrack.addRenderTarget(nextScope, p.label+".weights", smaaResourceOwner, w, h, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	})
	if err != nil {
		nextTrack.release()
		_ = postCloseAll(weightsRT, edgesRT)
		disposeScope(nextScope)
		return err
	}

	if p.edgesRT != nil || p.weightsRT != nil {
		if deferOld {
			if p.edgesRT != nil {
				p.retire(smaaRetired{rt: p.edgesRT})
			}
			if p.weightsRT != nil {
				p.retire(smaaRetired{rt: p.weightsRT})
			}
			if p.targetScope != nil {
				p.retire(smaaRetired{scope: p.targetScope})
			}
			p.targetTrack.release()
		} else {
			p.targetTrack.release()
			_ = postCloseAll(p.weightsRT, p.edgesRT)
			disposeScope(p.targetScope)
		}
		for i := range p.bgCache {
			p.retire(smaaRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = smaaBGEntry{}
		}
		p.bgCache = p.bgCache[:0]
	}

	p.targetScope = nextScope
	p.edgesRT = edgesRT
	p.weightsRT = weightsRT
	p.targetTrack = nextTrack
	p.width = w
	p.height = h
	return nil
}

func (p *SMAAPass) blendPipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	for i := range p.blendPipes {
		if p.blendPipes[i].format == dstFmt && p.blendPipes[i].pipe.Valid() {
			return p.blendPipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".blend.pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.blendMod, "fs_smaa_blend", p.blendLayout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, smaaResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.blendPipes {
		if p.blendPipes[i].format == dstFmt {
			untrackGPUResource(p.blendPipes[i].trackID)
			if p.blendPipes[i].pipe != nil {
				_ = p.blendPipes[i].pipe.Close()
			}
			p.blendPipes[i] = smaaPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.blendPipes = append(p.blendPipes, smaaPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *SMAAPass) cachedBG(dev *gpu.Device, key smaaBGKey, label string, layout *gpu.BindGroupLayout, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, nil
			}
			staleIdx = i
			break
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   label,
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = smaaBGEntry{key: key, group: bg, scope: sc}
		p.retire(smaaRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= smaaMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = smaaBGEntry{key: key, group: bg, scope: sc}
		p.retire(smaaRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, smaaBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *SMAAPass) retire(r smaaRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > smaaMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeSMAARetired(&p.retired[i])
			p.retired[i] = smaaRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = smaaRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeSMAARetired(r *smaaRetired) error {
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *SMAAPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeSMAARetired(&p.retired[i]))
		p.retired[i] = smaaRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

// Name implements [PostPass].
func (p *SMAAPass) Name() string {
	if p == nil {
		return "smaa"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *SMAAPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *SMAAPass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *SMAAPass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// OutputColorSpace reports [PostColorSpaceInherit] for [PostComposer].
func (p *SMAAPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// BeginFrame resets the dynamic uniform ring cursor and drains deferred GPU retirements.
func (p *SMAAPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// Config returns the current normalized [SMAAConfig].
func (p *SMAAPass) Config() SMAAConfig {
	if p == nil {
		return DefaultSMAAConfig()
	}
	return p.cfg
}

// SetConfig validates and updates the SMAA parameters.
func (p *SMAAPass) SetConfig(cfg SMAAConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: smaa pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Width returns the configured target width in pixels.
func (p *SMAAPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the configured target height in pixels.
func (p *SMAAPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// EdgesTexture returns the Pass 1 edge-detection intermediate texture, or nil when closed.
func (p *SMAAPass) EdgesTexture() *gpu.Texture {
	if p == nil || p.closed || p.edgesRT == nil {
		return nil
	}
	return p.edgesRT.Color
}

// WeightsTexture returns the Pass 2 blending-weight intermediate texture, or nil when closed.
func (p *SMAAPass) WeightsTexture() *gpu.Texture {
	if p == nil || p.closed || p.weightsRT == nil {
		return nil
	}
	return p.weightsRT.Color
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *SMAAPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.ringBuf.Valid() &&
		p.areaTex.Valid() && p.searchTex.Valid() &&
		p.edgesRT.Valid() && p.weightsRT.Valid() &&
		p.edgePipe.Valid() && p.weightPipe.Valid()
}

// Resize transactionally reallocates intermediate edge and weight render targets for width x height.
func (p *SMAAPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: smaa pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if p.width == width && p.height == height && p.edgesRT.Valid() && p.weightsRT.Valid() {
		return nil
	}
	p.dev = dev
	return p.allocTargets(dev, width, height, true)
}

func (p *SMAAPass) drawDyn(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, off uint32) {
	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: p.colorAtt[:],
	})
	pass.SetPipeline(pipe)
	var offs [1]uint32
	offs[0] = off
	pass.SetBindGroup(0, bg, offs[:]...)
	pass.SetVertexBuffer(0, p.vb, 0)
	pass.Draw(3, 0)
	pass.End()
}

// Apply runs the 3-pass SMAA pipeline from srcColor into dstColor (nil writes to the swapchain in TargetFormat).
func (p *SMAAPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: smaa pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt := p.targetFormat
	if dstColor != nil {
		if !dstColor.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
		}
		dstFmt = dstColor.Desc().Format
	}
	return p.applyTo(dev, rec, srcColor, dstColor, dstFmt)
}

func (p *SMAAPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.smaa")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: smaa pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: smaa pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateColorTex("source color", srcColor, p.width, p.height, false); err != nil {
		return err
	}
	if dstColor != nil {
		if err := gtaoValidateColorTex("destination", dstColor, p.width, p.height, true); err != nil {
			return err
		}
		if dstColor == srcColor {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}

	blendPipe, err := p.blendPipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}
	ringBuf, dynOff, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}

	var edgeModeFlag, srgbToLinFlag float32
	if p.cfg.EdgeMode == SMAAEdgeColor {
		edgeModeFlag = 1
	}
	srcFmt := srcColor.Desc().Format
	if !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB() {
		srgbToLinFlag = 1
	}
	cornerFactor := float32(1.0) - float32(p.cfg.CornerRounding)/100.0

	var uData [smaaUniformSize]byte
	postPutFloat32(uData[:], 0, 1.0/float32(p.width))
	postPutFloat32(uData[:], 4, 1.0/float32(p.height))
	postPutFloat32(uData[:], 8, float32(p.width))
	postPutFloat32(uData[:], 12, float32(p.height))
	postPutFloat32(uData[:], 16, p.cfg.Threshold)
	postPutFloat32(uData[:], 20, p.cfg.LocalContrastAdaptationFactor)
	postPutFloat32(uData[:], 24, edgeModeFlag)
	postPutFloat32(uData[:], 32, float32(p.cfg.MaxSearchSteps))
	postPutFloat32(uData[:], 36, float32(p.cfg.MaxSearchStepsDiag))
	postPutFloat32(uData[:], 40, cornerFactor)
	postPutFloat32(uData[:], 44, srgbToLinFlag)
	dev.WriteBuffer(ringBuf, uint64(dynOff), uData[:])

	// Pass 1: Edge Detection -> edgesRT.
	edgeKey := smaaBGKey{tex0: srcColor, ep0: srcColor.Epoch(), buf: ringBuf, bufEp: ringBuf.Epoch(), kind: 1}
	edgeBG, err := p.cachedBG(dev, edgeKey, p.label+".edge.bg", p.edgeLayout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: ringBuf, Size: smaaUniformSize},
		{Binding: 1, Texture: srcColor},
		{Binding: 2, Sampler: p.linearSamp},
	})
	if err != nil {
		return err
	}
	p.drawDyn(rec, p.label+".edges", p.edgesRT.Color, p.edgePipe, edgeBG, dynOff)

	// Pass 2: Blending Weight Calculation -> weightsRT.
	weightKey := smaaBGKey{
		tex0: p.edgesRT.Color, ep0: p.edgesRT.Color.Epoch(),
		buf: ringBuf, bufEp: ringBuf.Epoch(),
		areaEp: p.areaTex.Epoch(), searchEp: p.searchTex.Epoch(),
		kind: 2,
	}
	weightBG, err := p.cachedBG(dev, weightKey, p.label+".weight.bg", p.weightLayout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: ringBuf, Size: smaaUniformSize},
		{Binding: 1, Texture: p.edgesRT.Color},
		{Binding: 2, Texture: p.areaTex},
		{Binding: 3, Texture: p.searchTex},
		{Binding: 4, Sampler: p.linearSamp},
	})
	if err != nil {
		return err
	}
	p.drawDyn(rec, p.label+".weights", p.weightsRT.Color, p.weightPipe, weightBG, dynOff)

	// Pass 3: Neighborhood Blending -> dstColor (or swapchain).
	blendKey := smaaBGKey{
		tex0: srcColor, ep0: srcColor.Epoch(),
		tex1: p.weightsRT.Color, ep1: p.weightsRT.Color.Epoch(),
		buf: ringBuf, bufEp: ringBuf.Epoch(), kind: 3,
	}
	blendBG, err := p.cachedBG(dev, blendKey, p.label+".blend.bg", p.blendLayout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: ringBuf, Size: smaaUniformSize},
		{Binding: 1, Texture: srcColor},
		{Binding: 2, Texture: p.weightsRT.Color},
		{Binding: 3, Sampler: p.linearSamp},
	})
	if err != nil {
		return err
	}
	p.drawDyn(rec, p.label+".blend", dstColor, blendPipe, blendBG, dynOff)
	return nil
}

// Execute implements [PostPass] so [SMAAPass] plugs directly into [PostComposer].
func (p *SMAAPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: smaa pass is not valid", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Width > 0 && ctx.Height > 0 && (ctx.Width != p.width || ctx.Height != p.height) {
		if err := p.Resize(ctx.Device, ctx.Width, ctx.Height); err != nil {
			return err
		}
	}
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = p.targetFormat
		}
	}
	return p.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.DstColor, dstFmt)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *SMAAPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = smaaBGEntry{}
	}
	p.bgCache = nil
	for i := range p.blendPipes {
		untrackGPUResource(p.blendPipes[i].trackID)
		if p.blendPipes[i].pipe != nil {
			err = errors.Join(err, p.blendPipes[i].pipe.Close())
		}
	}
	p.blendPipes = nil
	p.targetTrack.release()
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	err = errors.Join(err, postCloseAll(
		p.edgesRT, p.weightsRT,
		p.ringBuf,
		p.edgePipe, p.weightPipe,
		p.edgeLayout, p.weightLayout, p.blendLayout,
		p.areaTex, p.searchTex, p.linearSamp, p.vb,
	))
	p.edgesRT = nil
	p.weightsRT = nil
	p.ringBuf = nil
	p.edgePipe = nil
	p.weightPipe = nil
	p.edgeLayout = nil
	p.weightLayout = nil
	p.blendLayout = nil
	p.areaTex = nil
	p.searchTex = nil
	p.linearSamp = nil
	p.vb = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
