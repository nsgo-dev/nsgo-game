package render3d

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidLUT is wrapped by errors returned when a color lookup table (.cube text file or 2D horizontal strip image) is malformed, out of bounds, or has invalid dimensions.
var ErrInvalidLUT = errors.New("render3d: invalid LUT")

const (
	// MinLUTSize is the minimum 3D LUT cube edge dimension supported by [ParseCubeLUT], [IdentityLUT], and 2D strip LUT textures.
	MinLUTSize = 2
	// MaxLUTSize is the maximum 3D LUT cube edge dimension accepted by [ParseCubeLUT] and [IdentityLUT]; 65 covers the common 65-point exports of grading tools such as DaVinci Resolve.
	MaxLUTSize = 65
	// MaxLUTStripSize is the maximum edge dimension of a 2D strip LUT texture: a 64-point strip is 4096 texels wide, the 2D texture width every WebGL 2 and OpenGL ES 3.0 device in practice supports, while a 65-point strip (4225 texels) is not. [CubeLUT.StripImage] resamples larger cubes down to this size.
	MaxLUTStripSize = 64

	// maxCubeLUTEntries is the maximum 3D LUT entry count (MaxLUTSize^3).
	maxCubeLUTEntries = MaxLUTSize * MaxLUTSize * MaxLUTSize

	// maxCubeLUTBytes bounds [LoadCubeLUT] and [ParseCubeLUT] input size so adversarial files cannot exhaust memory (a 65^3 .cube with 48 bytes per line is ~13.2 MiB; 24 MiB leaves generous room for comments and formatting).
	maxCubeLUTBytes = 24 << 20
)

// ColorAdjust configures post-tone-map brightness, contrast, saturation and an optional 2D-strip color lookup table (LUT) applied in [ToneMapPass] and [ApplyToneMap] after the tone-mapping operator (#1389).
//
// The zero value leaves colors unchanged. When Enabled is false, any zero Brightness, Contrast or Saturation field defaults to 1.0 (neutral), and a non-nil LUT with LUTStrength 0 defaults to 1.0 so callers can write ColorAdjust{Brightness: 1.2} or ColorAdjust{LUT: tex} without filling every field. Set Enabled to true (or start from [DefaultColorAdjust]) to pass an explicit 0 such as Saturation: 0 for grayscale or Brightness: 0 for black. Negative, NaN and infinite Brightness, Contrast or Saturation values are treated as 1.0; LUTStrength is clamped to [0, 1].
type ColorAdjust struct {
	// Enabled forces explicit zero values (such as Saturation: 0 for monochrome or LUTStrength: 0 to mute a bound LUT) to be honored verbatim instead of falling back to neutral defaults.
	Enabled bool
	// Brightness multiplies display-space RGB (1.0 = neutral, > 1 brighter, < 1 darker).
	Brightness float32
	// Contrast scales display-space RGB around mid-gray 0.5 (1.0 = neutral).
	Contrast float32
	// Saturation blends display-space RGB between Rec.709 luminance and the color (1.0 = neutral, 0.0 = grayscale, > 1.0 more vivid).
	Saturation float32
	// LUT is an optional 2D horizontal strip lookup table (width = N*N, height = N) uploaded with [UploadLUTImage] or [UploadCubeLUT]. Nil disables LUT color grading.
	LUT *GPUTexture
	// LUTStrength blends between the adjusted color (0) and the LUT output (1) in [0, 1].
	LUTStrength float32
}

// DefaultColorAdjust returns a neutral [ColorAdjust] with Enabled set to true, Brightness, Contrast, Saturation, and LUTStrength set to 1.0, and no LUT.
func DefaultColorAdjust() ColorAdjust {
	return ColorAdjust{
		Enabled:     true,
		Brightness:  1.0,
		Contrast:    1.0,
		Saturation:  1.0,
		LUTStrength: 1.0,
	}
}

// Normalized returns a copy of a with invalid or defaulted fields canonicalized identically for CPU and GPU evaluation.
func (a ColorAdjust) Normalized() ColorAdjust {
	normChannel := func(v float32) float32 {
		if !finite(v) || v < 0 {
			return 1.0
		}
		if !a.Enabled && v == 0 {
			return 1.0
		}
		return v
	}
	a.Brightness = normChannel(a.Brightness)
	a.Contrast = normChannel(a.Contrast)
	a.Saturation = normChannel(a.Saturation)

	if a.LUT == nil || !a.LUT.Valid() {
		a.LUT = nil
		a.LUTStrength = 0
	} else {
		if _, err := ValidateLUTStripDimensions(int(a.LUT.Width()), int(a.LUT.Height())); err != nil {
			a.LUT = nil
			a.LUTStrength = 0
		} else if !finite(a.LUTStrength) || a.LUTStrength < 0 {
			a.LUTStrength = 0
		} else if !a.Enabled && a.LUTStrength == 0 {
			a.LUTStrength = 1.0
		} else if a.LUTStrength > 1 {
			a.LUTStrength = 1.0
		}
	}
	return a
}

// hasBCSAdjust reports whether brightness, contrast, or saturation differ from the neutral 1.0 identity.
func (a ColorAdjust) hasBCSAdjust() bool {
	return a.Brightness != 1.0 || a.Contrast != 1.0 || a.Saturation != 1.0
}

// isActive reports whether normalized a modifies any color via brightness, contrast, saturation, or LUT grading.
func (a ColorAdjust) isActive() bool {
	return a.hasBCSAdjust() || (a.LUT != nil && a.LUTStrength > 0)
}

// Apply evaluates brightness, contrast, and saturation on display-space RGB in [0, 1], matching [ToneMapWGSL]'s apply_color_adjust.
func (a ColorAdjust) Apply(displayRGB math3d.Vec3) math3d.Vec3 {
	n := a.Normalized()
	c := math3d.Vec3{
		X: clamp01(displayRGB.X),
		Y: clamp01(displayRGB.Y),
		Z: clamp01(displayRGB.Z),
	}
	if !n.hasBCSAdjust() {
		return c
	}
	c.X *= n.Brightness
	c.Y *= n.Brightness
	c.Z *= n.Brightness

	c.X = (c.X-0.5)*n.Contrast + 0.5
	c.Y = (c.Y-0.5)*n.Contrast + 0.5
	c.Z = (c.Z-0.5)*n.Contrast + 0.5

	luma := 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z
	c.X = luma + (c.X-luma)*n.Saturation
	c.Y = luma + (c.Y-luma)*n.Saturation
	c.Z = luma + (c.Z-luma)*n.Saturation

	return math3d.Vec3{
		X: clamp01(c.X),
		Y: clamp01(c.Y),
		Z: clamp01(c.Z),
	}
}

// CubeLUT holds a decoded 3D color lookup table (such as an Adobe .cube file) ready for CPU sampling ([CubeLUT.Sample]) or conversion into a 2D horizontal strip texture ([CubeLUT.StripImage], [UploadCubeLUT]).
//
// Entries are stored in Adobe .cube canonical order: red changes fastest, then green, then blue: index = b*Size*Size + g*Size + r.
type CubeLUT struct {
	Title     string
	Size      int
	DomainMin [3]float32
	DomainMax [3]float32
	Entries   [][3]float32
}

// IdentityLUT builds an exact Size^3 identity 3D lookup table with domain [0, 1]^3. Size must be in [[MinLUTSize], [MaxLUTSize]].
func IdentityLUT(size int) (*CubeLUT, error) {
	if size < MinLUTSize || size > MaxLUTSize {
		return nil, fmt.Errorf("%w: LUT size %d must be in [%d, %d]", ErrInvalidLUT, size, MinLUTSize, MaxLUTSize)
	}
	entries := make([][3]float32, size*size*size)
	inv := float32(1.0 / float64(size-1))
	idx := 0
	for b := range size {
		bf := float32(b) * inv
		for g := range size {
			gf := float32(g) * inv
			for r := range size {
				entries[idx] = [3]float32{float32(r) * inv, gf, bf}
				idx++
			}
		}
	}
	return &CubeLUT{
		Title:     "Identity",
		Size:      size,
		DomainMin: [3]float32{0, 0, 0},
		DomainMax: [3]float32{1, 1, 1},
		Entries:   entries,
	}, nil
}

// LoadCubeLUT reads and parses an Adobe .cube 3D LUT from r, enforcing an input byte ceiling so untrusted inputs cannot exhaust memory.
func LoadCubeLUT(r io.Reader) (*CubeLUT, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidLUT)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxCubeLUTBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read: %w", ErrInvalidLUT, err)
	}
	if len(data) > maxCubeLUTBytes {
		return nil, fmt.Errorf("%w: input exceeds %d-byte limit", ErrInvalidLUT, maxCubeLUTBytes)
	}
	return ParseCubeLUT(data)
}

// ParseCubeLUT parses an Adobe .cube text 3D LUT document. It supports TITLE, LUT_3D_SIZE, DOMAIN_MIN, DOMAIN_MAX, and '#' comments; it strictly rejects 1D LUTs, duplicate or unknown keywords, out-of-range sizes, non-finite values, invalid domains, malformed rows, and mismatched entry counts.
func ParseCubeLUT(data []byte) (*CubeLUT, error) {
	if len(data) > maxCubeLUTBytes {
		return nil, fmt.Errorf("%w: input exceeds %d-byte limit", ErrInvalidLUT, maxCubeLUTBytes)
	}
	// Strip optional UTF-8 BOM.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var (
		title       string
		size        int
		hasSize     bool
		hasDomMin   bool
		hasDomMax   bool
		domainMin   = [3]float32{0, 0, 0}
		domainMax   = [3]float32{1, 1, 1}
		entries     [][3]float32
		expectedLen int
		lineNum     int
	)

	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 4096), 64*1024)
	for scanner.Scan() {
		lineNum++
		line := stripCubeComment(scanner.Text())
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Check if line starts with a known keyword or an alphabetic header token.
		first := line[0]
		isKeyword := (first >= 'A' && first <= 'Z') || (first >= 'a' && first <= 'z') || first == '_'
		if isKeyword {
			if len(entries) > 0 {
				return nil, fmt.Errorf("%w: line %d: header keyword %q after LUT data", ErrInvalidLUT, lineNum, line)
			}
			fields := strings.Fields(line)
			switch fields[0] {
			case "TITLE":
				rest := strings.TrimSpace(line[len("TITLE"):])
				if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
					rest = rest[1 : len(rest)-1]
				}
				title = rest
			case "LUT_1D_SIZE":
				return nil, fmt.Errorf("%w: line %d: 1D .cube LUTs are not supported (expected LUT_3D_SIZE)", ErrInvalidLUT, lineNum)
			case "LUT_3D_SIZE":
				if hasSize {
					return nil, fmt.Errorf("%w: line %d: duplicate LUT_3D_SIZE", ErrInvalidLUT, lineNum)
				}
				if len(fields) != 2 {
					return nil, fmt.Errorf("%w: line %d: LUT_3D_SIZE expects 1 integer argument", ErrInvalidLUT, lineNum)
				}
				n64, err := strconv.ParseInt(fields[1], 10, 16)
				if err != nil || n64 < MinLUTSize || n64 > MaxLUTSize {
					return nil, fmt.Errorf("%w: line %d: LUT_3D_SIZE %q must be an integer in [%d, %d]", ErrInvalidLUT, lineNum, fields[1], MinLUTSize, MaxLUTSize)
				}
				n := int(n64)
				size = n
				hasSize = true
				expectedLen = n * n * n
				if expectedLen < 0 || expectedLen > maxCubeLUTEntries {
					return nil, fmt.Errorf("%w: line %d: LUT_3D_SIZE %d exceeds maximum", ErrInvalidLUT, lineNum, n)
				}
				entries = make([][3]float32, 0, expectedLen)
			case "DOMAIN_MIN":
				if hasDomMin {
					return nil, fmt.Errorf("%w: line %d: duplicate DOMAIN_MIN", ErrInvalidLUT, lineNum)
				}
				rgb, err := parseCubeTriple(fields[1:], lineNum, "DOMAIN_MIN")
				if err != nil {
					return nil, err
				}
				domainMin = rgb
				hasDomMin = true
			case "DOMAIN_MAX":
				if hasDomMax {
					return nil, fmt.Errorf("%w: line %d: duplicate DOMAIN_MAX", ErrInvalidLUT, lineNum)
				}
				rgb, err := parseCubeTriple(fields[1:], lineNum, "DOMAIN_MAX")
				if err != nil {
					return nil, err
				}
				domainMax = rgb
				hasDomMax = true
			default:
				return nil, fmt.Errorf("%w: line %d: unknown or unsupported keyword %q", ErrInvalidLUT, lineNum, fields[0])
			}
			continue
		}

		if !hasSize {
			return nil, fmt.Errorf("%w: line %d: LUT data before LUT_3D_SIZE", ErrInvalidLUT, lineNum)
		}
		if len(entries) >= expectedLen {
			return nil, fmt.Errorf("%w: line %d: too many entries (expected %d for LUT_3D_SIZE %d)", ErrInvalidLUT, lineNum, expectedLen, size)
		}
		fields := strings.Fields(line)
		rgb, err := parseCubeTriple(fields, lineNum, "entry")
		if err != nil {
			return nil, err
		}
		entries = append(entries, rgb)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: scan: %w", ErrInvalidLUT, err)
	}
	if !hasSize {
		return nil, fmt.Errorf("%w: missing LUT_3D_SIZE", ErrInvalidLUT)
	}
	for c := range 3 {
		if !(domainMin[c] < domainMax[c]) {
			return nil, fmt.Errorf("%w: DOMAIN_MIN[%d] (%v) must be < DOMAIN_MAX[%d] (%v)", ErrInvalidLUT, c, domainMin[c], c, domainMax[c])
		}
	}
	if len(entries) != expectedLen {
		return nil, fmt.Errorf("%w: got %d entries, want %d for LUT_3D_SIZE %d", ErrInvalidLUT, len(entries), expectedLen, size)
	}
	return &CubeLUT{
		Title:     title,
		Size:      size,
		DomainMin: domainMin,
		DomainMax: domainMax,
		Entries:   entries,
	}, nil
}

func stripCubeComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			inQuote = !inQuote
		case '#':
			if !inQuote {
				return line[:i]
			}
		}
	}
	return line
}

func parseCubeTriple(fields []string, lineNum int, label string) ([3]float32, error) {
	var out [3]float32
	if len(fields) != 3 {
		return out, fmt.Errorf("%w: line %d: %s expects 3 numbers, got %d", ErrInvalidLUT, lineNum, label, len(fields))
	}
	for i := range 3 {
		v, err := strconv.ParseFloat(fields[i], 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return out, fmt.Errorf("%w: line %d: invalid %s component %q", ErrInvalidLUT, lineNum, label, fields[i])
		}
		out[i] = float32(v)
	}
	return out, nil
}

// Validate checks that l has a valid Size, DomainMin < DomainMax, and Size^3 finite entries.
func (l *CubeLUT) Validate() error {
	if l == nil {
		return fmt.Errorf("%w: nil CubeLUT", ErrInvalidLUT)
	}
	if l.Size < MinLUTSize || l.Size > MaxLUTSize {
		return fmt.Errorf("%w: LUT size %d must be in [%d, %d]", ErrInvalidLUT, l.Size, MinLUTSize, MaxLUTSize)
	}
	want := l.Size * l.Size * l.Size
	if len(l.Entries) != want {
		return fmt.Errorf("%w: LUT has %d entries, want %d for size %d", ErrInvalidLUT, len(l.Entries), want, l.Size)
	}
	for c := range 3 {
		if !finite(l.DomainMin[c]) || !finite(l.DomainMax[c]) || !(l.DomainMin[c] < l.DomainMax[c]) {
			return fmt.Errorf("%w: invalid LUT domain channel %d: [%v, %v]", ErrInvalidLUT, c, l.DomainMin[c], l.DomainMax[c])
		}
	}
	for i, e := range l.Entries {
		if !finite(e[0]) || !finite(e[1]) || !finite(e[2]) {
			return fmt.Errorf("%w: non-finite entry at index %d", ErrInvalidLUT, i)
		}
	}
	return nil
}

// Sample evaluates l at display-space rgb in [0, 1] using trilinear interpolation, matching the GPU 2D strip sampler in [ToneMapWGSL].
func (l *CubeLUT) Sample(rgb math3d.Vec3) math3d.Vec3 {
	if l == nil || l.Size < MinLUTSize || l.Size > MaxLUTSize || len(l.Entries) != l.Size*l.Size*l.Size {
		return math3d.Vec3{X: clamp01(rgb.X), Y: clamp01(rgb.Y), Z: clamp01(rgb.Z)}
	}
	n := l.Size
	maxIdx := float64(n - 1)
	normAxis := func(v float32, c int) float64 {
		lo, hi := float64(l.DomainMin[c]), float64(l.DomainMax[c])
		if !finite(l.DomainMin[c]) || !finite(l.DomainMax[c]) || !(lo < hi) {
			lo, hi = 0, 1
		}
		t := (float64(v) - lo) / (hi - lo)
		if !(t > 0) {
			return 0
		}
		if t >= 1 {
			return 1
		}
		return t
	}
	rx := normAxis(rgb.X, 0) * maxIdx
	gy := normAxis(rgb.Y, 1) * maxIdx
	bz := normAxis(rgb.Z, 2) * maxIdx

	r0 := min(int(math.Floor(rx)), n-1)
	g0 := min(int(math.Floor(gy)), n-1)
	b0 := min(int(math.Floor(bz)), n-1)
	r1 := min(r0+1, n-1)
	g1 := min(g0+1, n-1)
	b1 := min(b0+1, n-1)

	fr := float32(rx - float64(r0))
	fg := float32(gy - float64(g0))
	fb := float32(bz - float64(b0))

	at := func(r, g, b int) math3d.Vec3 {
		e := l.Entries[b*n*n+g*n+r]
		return math3d.Vec3{X: e[0], Y: e[1], Z: e[2]}
	}
	lerp := func(a, b math3d.Vec3, t float32) math3d.Vec3 {
		return math3d.Vec3{
			X: a.X + (b.X-a.X)*t,
			Y: a.Y + (b.Y-a.Y)*t,
			Z: a.Z + (b.Z-a.Z)*t,
		}
	}

	c000 := at(r0, g0, b0)
	c100 := at(r1, g0, b0)
	c010 := at(r0, g1, b0)
	c110 := at(r1, g1, b0)
	c001 := at(r0, g0, b1)
	c101 := at(r1, g0, b1)
	c011 := at(r0, g1, b1)
	c111 := at(r1, g1, b1)

	c00 := lerp(c000, c100, fr)
	c10 := lerp(c010, c110, fr)
	c01 := lerp(c001, c101, fr)
	c11 := lerp(c011, c111, fr)

	c0 := lerp(c00, c10, fg)
	c1 := lerp(c01, c11, fg)
	out := lerp(c0, c1, fb)
	return math3d.Vec3{X: clamp01(out.X), Y: clamp01(out.Y), Z: clamp01(out.Z)}
}

// StripImage converts l into a 2D horizontal strip RGBA8 image of width N*N and height N (N slices of N×N laid out left-to-right by blue slice, x = b*N + r, y = g). Custom DomainMin/DomainMax ranges are resampled onto [0, 1]^3 so the GPU shader always indexes the strip uniformly over [0, 1]^3.
func (l *CubeLUT) StripImage() (*image.NRGBA, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	n := min(l.Size, MaxLUTStripSize)
	w := n * n
	img := image.NewNRGBA(image.Rect(0, 0, w, n))
	// Copy entries verbatim only when the strip has the cube's own grid over [0, 1]^3; otherwise resample with trilinear interpolation.
	unitDomain := n == l.Size && l.DomainMin == [3]float32{0, 0, 0} && l.DomainMax == [3]float32{1, 1, 1}
	inv := float32(1.0 / float64(n-1))

	quant := func(v float32) uint8 {
		c := clamp01(v)
		return uint8(math.Round(float64(c) * 255.0))
	}

	for b := range n {
		for g := range n {
			for r := range n {
				var out [3]float32
				if unitDomain {
					out = l.Entries[b*n*n+g*n+r]
				} else {
					v := l.Sample(math3d.Vec3{X: float32(r) * inv, Y: float32(g) * inv, Z: float32(b) * inv})
					out = [3]float32{v.X, v.Y, v.Z}
				}
				off := img.PixOffset(b*n+r, g)
				img.Pix[off+0] = quant(out[0])
				img.Pix[off+1] = quant(out[1])
				img.Pix[off+2] = quant(out[2])
				img.Pix[off+3] = 255
			}
		}
	}
	return img, nil
}

// ValidateLUTStripDimensions checks that a 2D horizontal LUT strip has valid dimensions: height N in [[MinLUTSize], [MaxLUTStripSize]] and width == N*N.
func ValidateLUTStripDimensions(width, height int) (int, error) {
	if height < MinLUTSize || height > MaxLUTStripSize {
		return 0, fmt.Errorf("%w: strip height %d must be in [%d, %d]", ErrInvalidLUT, height, MinLUTSize, MaxLUTStripSize)
	}
	if width != height*height {
		return 0, fmt.Errorf("%w: strip dimensions %dx%d must have width == height*height (%dx%d)", ErrInvalidLUT, width, height, height*height, height)
	}
	return height, nil
}

// UploadLUTImage validates that img is a 2D horizontal LUT strip (width = N*N, height = N) and uploads it as a linear RGBA8 [GPUTexture] (never sRGB, with no mipmaps) ready for [ColorAdjust].LUT.
func UploadLUTImage(cx *core.Scope, dev *gpu.Device, img image.Image, retained bool) (*GPUTexture, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil image", ErrInvalidLUT)
	}
	b := img.Bounds()
	if _, err := ValidateLUTStripDimensions(b.Dx(), b.Dy()); err != nil {
		return nil, err
	}
	return UploadTexture(cx, dev, img, TextureUpload{
		Label:    "render3d.lut",
		SRGB:     false,
		Mipmaps:  false,
		Retained: retained,
	})
}

// UploadCubeLUT converts lut into a 2D horizontal strip image and uploads it as a linear RGBA8 [GPUTexture] ready for [ColorAdjust].LUT.
func UploadCubeLUT(cx *core.Scope, dev *gpu.Device, lut *CubeLUT, retained bool) (*GPUTexture, error) {
	img, err := lut.StripImage()
	if err != nil {
		return nil, err
	}
	return UploadLUTImage(cx, dev, img, retained)
}
