package render3d

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// MinCookieTileSize is the smallest projector cookie atlas tile dimension (in texels).
	MinCookieTileSize uint32 = 16
	// DefaultCookieTileSize is the default projector cookie atlas tile dimension (in texels) when CookieTileSize is zero.
	DefaultCookieTileSize uint32 = 256
	// MaxCookieTileSize is the largest projector cookie atlas tile dimension (in texels).
	MaxCookieTileSize uint32 = 1024

	// MaxPointCookieSlots is the maximum number of distinct point light cubemap projector textures active in one cookie atlas update.
	MaxPointCookieSlots = 8
	// DefaultIESCookieFaceSize is the default per-face edge length (in texels) when baking an LM-63 .ies profile into a point light cubemap cookie.
	DefaultIESCookieFaceSize = 128

	// cookieAtlasCols and cookieAtlasRows lay out MaxSpotLights (8) spot tiles in a 4x2 grid.
	cookieAtlasCols uint32 = 4
	cookieAtlasRows uint32 = 2
	// maxPointCookieFaceSize caps each point cubemap cookie face in the shared 2D atlas so 6*faceSize and 2*tileSize+MaxPointCookieSlots*faceSize stay within 4096x4096 even at MaxCookieTileSize (1024).
	maxPointCookieFaceSize uint32 = 256
	// maxIESDataBytes bounds raw .ies photometric files decoded by ParseIES.
	maxIESDataBytes = 4 << 20
	// maxIESAngles bounds vertical and horizontal angle table sizes in ParseIES.
	maxIESAngles = 4096
	// maxIESCandelaValues bounds total nVert*nHoriz candela entries in ParseIES to prevent OOM on adversarial inputs.
	maxIESCandelaValues = 1 << 20
)

func validCookieTileSize(size uint32) bool {
	return size == 0 || (size >= MinCookieTileSize && size <= MaxCookieTileSize && size&(size-1) == 0)
}

func resolveCookieTileSize(size uint32) uint32 {
	if size == 0 {
		return DefaultCookieTileSize
	}
	return size
}

// SpotCookieViewProj returns the perspective view-projection matrix used to project a 2D cookie texture across light's cone with a square field of view of 2 * OuterConeAngle (clamped to [MaxSpotShadowConeAngle] so a 90-degree cone stays finite). When light.Up is finite and not collinear with light.Direction, it orients the projector's up axis (and Direction x Up its right axis) so rolling the light rotates its cookie; otherwise it falls back to (0, 1, 0), or (0, 0, 1) when |unitDir.Y| > 0.99, matching [SpotShadowViewProj].
func SpotCookieViewProj(light SpotLight) math3d.Mat4 {
	return spotCookieViewProjParams(light.Position, spotCookieUnitDir(light.Direction), light.Up, light.OuterConeAngle, light.Range)
}

func clusterSpotCookieViewProj(l ClusterLight) math3d.Mat4 {
	outer := float32(math.Acos(float64(math3d.Clamp(l.OuterConeCos, -1, 1))))
	return spotCookieViewProjParams(l.Position, spotCookieUnitDir(l.Direction), l.Up, outer, l.Range)
}

// spotCookieUnitDir normalizes dir in float64 (preventing float32 length-squared overflow on huge vectors) and falls back to (0, -1, 0) when dir is non-finite or degenerate.
func spotCookieUnitDir(dir math3d.Vec3) math3d.Vec3 {
	if finite3(dir) {
		dx, dy, dz := float64(dir.X), float64(dir.Y), float64(dir.Z)
		if lenSq := dx*dx + dy*dy + dz*dz; lenSq > minLightDirLenSq {
			invLen := 1.0 / math.Sqrt(lenSq)
			return math3d.Vec3{
				X: float32(dx * invLen),
				Y: float32(dy * invLen),
				Z: float32(dz * invLen),
			}
		}
	}
	return math3d.Vec3{Y: -1}
}

// spotCookieUp resolves a well-conditioned up vector for math3d.LookAt along unitDir. A finite, non-zero upHint not nearly collinear with unitDir is normalized and Gram-Schmidt projected in float64 so LookAt's right axis (unitDir x up) never degenerates; otherwise it falls back to the legacy +Y / +Z choice used by SpotShadowViewProj.
func spotCookieUp(unitDir, upHint math3d.Vec3) math3d.Vec3 {
	if finite3(upHint) {
		ux, uy, uz := float64(upHint.X), float64(upHint.Y), float64(upHint.Z)
		if lenSq := ux*ux + uy*uy + uz*uz; lenSq > minLightDirLenSq {
			invLen := 1.0 / math.Sqrt(lenSq)
			ux *= invLen
			uy *= invLen
			uz *= invLen
			dx, dy, dz := float64(unitDir.X), float64(unitDir.Y), float64(unitDir.Z)
			dot := ux*dx + uy*dy + uz*dz
			px := ux - dx*dot
			py := uy - dy*dot
			pz := uz - dz*dot
			if perpLenSq := px*px + py*py + pz*pz; perpLenSq > minLightDirLenSq {
				invPerp := 1.0 / math.Sqrt(perpLenSq)
				perp := math3d.Vec3{
					X: float32(px * invPerp),
					Y: float32(py * invPerp),
					Z: float32(pz * invPerp),
				}
				if r := unitDir.Cross(perp); finite3(r) && r.LenSq() > minLightDirLenSq {
					return perp
				}
			}
		}
	}
	if localShadowAbs(unitDir.Y) > 0.99 {
		return math3d.Vec3{Z: 1}
	}
	return math3d.Vec3Up()
}

func spotCookieViewProjParams(pos, unitDir, upHint math3d.Vec3, outerAngle, lightRange float32) math3d.Mat4 {
	up := spotCookieUp(unitDir, upHint)
	outer := outerAngle
	if !finite(outer) || outer < 1e-3 {
		outer = 1e-3
	} else if outer > MaxSpotShadowConeAngle {
		outer = MaxSpotShadowConeAngle
	}
	near := DefaultLocalShadowNear
	far := lightRange
	if !finite(far) || far <= near {
		far = DefaultLocalShadowFar
	}
	view := math3d.LookAt(pos, pos.Add(unitDir), up)
	return math3d.Perspective(2*outer, 1.0, near, far).Mul(view)
}

// EvaluateSpotCookie returns the linear RGB cookie factor light projects onto worldPos, matching sample_spot_cookie in [LightWGSL]. When light.Projector is nil it returns (1, 1, 1). Points behind the light or outside the projected [0, 1] UV square return (0, 0, 0).
func EvaluateSpotCookie(light SpotLight, worldPos math3d.Vec3) math3d.Vec3 {
	if light.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return sampleCookieProjected(light.Projector, SpotCookieViewProj(light), worldPos)
}

func evaluateClusterSpotCookie(l ClusterLight, worldPos math3d.Vec3) math3d.Vec3 {
	if l.Kind != ClusterLightSpot || l.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return sampleCookieProjected(l.Projector, clusterSpotCookieViewProj(l), worldPos)
}

func sampleCookieProjected(tex *GPUTexture, vp math3d.Mat4, worldPos math3d.Vec3) math3d.Vec3 {
	clip := vp.MulVec4(worldPos.Vec4(1))
	if !finite(clip.W) || !(clip.W > 1e-6) {
		return math3d.Vec3{}
	}
	invW := 1.0 / clip.W
	u := clip.X*invW*0.5 + 0.5
	v := 0.5 - clip.Y*invW*0.5
	if !(u >= 0 && u <= 1 && v >= 0 && v <= 1) {
		return math3d.Vec3{}
	}
	return tex.sampleLinearRGB(u, v)
}

// hasCookiePixels reports whether t keeps the base-level CPU copy the cookie atlas and [EvaluateSpotCookie] sample, which [TextureUpload].Projector requests.
func (t *GPUTexture) hasCookiePixels() bool {
	return t != nil && len(t.cpuPixels) > 0
}

// sampleLinearRGB samples t's base-level CPU pixels with bilinear clamp-to-edge filtering in linear light, matching GPU sampling of FormatRGBA8UnormSRGB (or linear formats).
func (t *GPUTexture) sampleLinearRGB(u, v float32) math3d.Vec3 {
	if t == nil || len(t.cpuPixels) == 0 || t.width == 0 || t.height == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	bpp := pixelBytesPerPixel(t.format)
	if bpp == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	w, h := int(t.width), int(t.height)
	if len(t.cpuPixels) < w*h*bpp {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}

	fx := float64(clamp01(u))*float64(w) - 0.5
	fy := float64(clamp01(v))*float64(h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1

	x0 = min(max(x0, 0), w-1)
	x1 = min(max(x1, 0), w-1)
	y0 = min(max(y0, 0), h-1)
	y1 = min(max(y1, 0), h-1)

	srgb := t.format.IsSRGB()
	if srgb && bpp == 4 {
		ensureSRGBLUTs()
	}
	read := func(x, y int) [3]float64 {
		off := (y*w + x) * bpp
		if srgb && bpp == 4 {
			return [3]float64{
				srgbToLinearLUT[t.cpuPixels[off+0]],
				srgbToLinearLUT[t.cpuPixels[off+1]],
				srgbToLinearLUT[t.cpuPixels[off+2]],
			}
		}
		switch bpp {
		case 4:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				float64(t.cpuPixels[off+2]) / 255.0,
			}
		case 2:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				0,
			}
		default:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				0,
				0,
			}
		}
	}

	c00 := read(x0, y0)
	c10 := read(x1, y0)
	c01 := read(x0, y1)
	c11 := read(x1, y1)
	var out [3]float32
	for ch := range 3 {
		top := c00[ch]*(1-tx) + c10[ch]*tx
		bot := c01[ch]*(1-tx) + c11[ch]*tx
		out[ch] = float32(top*(1-ty) + bot*ty)
	}
	return math3d.Vec3{X: out[0], Y: out[1], Z: out[2]}
}

type pointCookieLayout uint8

const (
	pointCookieLayoutInvalid pointCookieLayout = iota
	pointCookieLayoutStripH                    // 6x1: +X, -X, +Y, -Y, +Z, -Z left to right
	pointCookieLayoutStripV                    // 1x6: +X, -X, +Y, -Y, +Z, -Z top to bottom
	pointCookieLayoutCrossH                    // 4x3 horizontal cross
	pointCookieLayoutCrossV                    // 3x4 vertical cross (-Z rotated 180 deg)
)

type pointCookieFaceCell struct {
	col    int
	row    int
	rot180 bool
}

func detectPointCookieLayout(w, h int) (layout pointCookieLayout, faceSize int, ok bool) {
	if w <= 0 || h <= 0 {
		return pointCookieLayoutInvalid, 0, false
	}
	switch {
	case w == 6*h:
		return pointCookieLayoutStripH, h, true
	case h == 6*w:
		return pointCookieLayoutStripV, w, true
	case w%4 == 0 && h%3 == 0 && w/4 == h/3:
		return pointCookieLayoutCrossH, w / 4, true
	case w%3 == 0 && h%4 == 0 && w/3 == h/4:
		return pointCookieLayoutCrossV, w / 3, true
	default:
		return pointCookieLayoutInvalid, 0, false
	}
}

func pointCookieFacePlacement(layout pointCookieLayout, face gpu.CubeFace) pointCookieFaceCell {
	f := int(face)
	if f < 0 || f >= 6 {
		f = 0
	}
	switch layout {
	case pointCookieLayoutStripH:
		return pointCookieFaceCell{col: f, row: 0}
	case pointCookieLayoutStripV:
		return pointCookieFaceCell{col: 0, row: f}
	case pointCookieLayoutCrossH:
		switch gpu.CubeFace(f) {
		case gpu.CubeFacePosX:
			return pointCookieFaceCell{col: 2, row: 1}
		case gpu.CubeFaceNegX:
			return pointCookieFaceCell{col: 0, row: 1}
		case gpu.CubeFacePosY:
			return pointCookieFaceCell{col: 1, row: 0}
		case gpu.CubeFaceNegY:
			return pointCookieFaceCell{col: 1, row: 2}
		case gpu.CubeFacePosZ:
			return pointCookieFaceCell{col: 1, row: 1}
		case gpu.CubeFaceNegZ:
			return pointCookieFaceCell{col: 3, row: 1}
		}
	case pointCookieLayoutCrossV:
		switch gpu.CubeFace(f) {
		case gpu.CubeFacePosX:
			return pointCookieFaceCell{col: 2, row: 1}
		case gpu.CubeFaceNegX:
			return pointCookieFaceCell{col: 0, row: 1}
		case gpu.CubeFacePosY:
			return pointCookieFaceCell{col: 1, row: 0}
		case gpu.CubeFaceNegY:
			return pointCookieFaceCell{col: 1, row: 2}
		case gpu.CubeFacePosZ:
			return pointCookieFaceCell{col: 1, row: 1}
		case gpu.CubeFaceNegZ:
			return pointCookieFaceCell{col: 1, row: 3, rot180: true}
		}
	}
	return pointCookieFaceCell{}
}

// ValidatePointCookieDimensions checks whether a 2D image of size width x height matches one of the single-image cubemap layouts accepted for point light projector cookies: 6x1 horizontal strip, 1x6 vertical strip, 4x3 horizontal cross, or 3x4 vertical cross. Errors wrap [ErrInvalidLight].
func ValidatePointCookieDimensions(width, height int) error {
	if _, _, ok := detectPointCookieLayout(width, height); !ok {
		return fmt.Errorf("%w: point light projector texture dimensions %dx%d must be a 6x1 or 1x6 strip, or a 4x3 or 3x4 cubemap cross", ErrInvalidLight, width, height)
	}
	return nil
}

func validatePointRotation(rot math3d.Quat) error {
	if rot == (math3d.Quat{}) {
		return nil
	}
	if !finite(rot.X) || !finite(rot.Y) || !finite(rot.Z) || !finite(rot.W) {
		return fmt.Errorf("%w: point light rotation must be finite", ErrInvalidLight)
	}
	lsq := float64(rot.X)*float64(rot.X) + float64(rot.Y)*float64(rot.Y) + float64(rot.Z)*float64(rot.Z) + float64(rot.W)*float64(rot.W)
	if !math.IsInf(lsq, 0) && lsq > minLightDirLenSq {
		return nil
	}
	return fmt.Errorf("%w: point light rotation must be zero (identity) or have non-zero length", ErrInvalidLight)
}

// pointCookieInvRot returns the unit inverse (conjugate) of rot in float64 precision, falling back to identity when rot is zero, non-finite, or degenerate.
func pointCookieInvRot(rot math3d.Quat) math3d.Quat {
	if !finite(rot.X) || !finite(rot.Y) || !finite(rot.Z) || !finite(rot.W) {
		return math3d.QuatIdentity()
	}
	lsq := float64(rot.X)*float64(rot.X) + float64(rot.Y)*float64(rot.Y) + float64(rot.Z)*float64(rot.Z) + float64(rot.W)*float64(rot.W)
	if math.IsNaN(lsq) || math.IsInf(lsq, 0) || lsq <= minLightDirLenSq {
		return math3d.QuatIdentity()
	}
	invLen := 1.0 / math.Sqrt(lsq)
	return math3d.Quat{
		X: float32(-float64(rot.X) * invLen),
		Y: float32(-float64(rot.Y) * invLen),
		Z: float32(-float64(rot.Z) * invLen),
		W: float32(float64(rot.W) * invLen),
	}
}

// CubemapFromPointCookieImage decodes a single-image cubemap cookie (6x1 horizontal strip, 1x6 vertical strip, 4x3 horizontal cross, or 3x4 vertical cross) into a 6-face [Cubemap] in canonical (+X, -X, +Y, -Y, +Z, -Z) order.
func CubemapFromPointCookieImage(img image.Image, srgb bool) (*Cubemap, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil point cookie image", ErrInvalidCubemap)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	layout, faceSize, ok := detectPointCookieLayout(w, h)
	if !ok {
		return nil, fmt.Errorf("%w: point cookie dimensions %dx%d must be a 6x1 or 1x6 strip, or a 4x3 or 3x4 cubemap cross", ErrInvalidCubemap, w, h)
	}
	src := imageToRGBA(img)
	cm := &Cubemap{SRGB: srgb}
	for f := range gpu.CubeFace(6) {
		cell := pointCookieFacePlacement(layout, f)
		dst := image.NewRGBA(image.Rect(0, 0, faceSize, faceSize))
		ox := cell.col * faceSize
		oy := cell.row * faceSize
		for py := range faceSize {
			sy := oy + py
			if cell.rot180 {
				sy = oy + (faceSize - 1 - py)
			}
			for px := range faceSize {
				sx := ox + px
				if cell.rot180 {
					sx = ox + (faceSize - 1 - px)
				}
				so := src.PixOffset(sx, sy)
				do := dst.PixOffset(px, py)
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
			}
		}
		cm.Faces[f] = dst
	}
	return cm, nil
}

// PointCookieStripFromCubemap packs the 6 base faces of cm (+X, -X, +Y, -Y, +Z, -Z) into a 6x1 horizontal strip *image.RGBA suitable for uploading as a point light projector cookie.
func PointCookieStripFromCubemap(cm *Cubemap) (*image.RGBA, error) {
	if err := cm.Validate(); err != nil {
		return nil, err
	}
	size := cm.Size()
	strip := image.NewRGBA(image.Rect(0, 0, size*6, size))
	for f := range 6 {
		src := cm.Faces[f]
		sb := src.Bounds()
		ox := f * size
		for py := range size {
			so := src.PixOffset(sb.Min.X, sb.Min.Y+py)
			do := strip.PixOffset(ox, py)
			copy(strip.Pix[do:do+size*4], src.Pix[so:so+size*4])
		}
	}
	return strip, nil
}

// PointCookieStripFromImages validates six square face images (+X, -X, +Y, -Y, +Z, -Z) and packs them into a 6x1 horizontal strip *image.RGBA suitable for uploading as a point light projector cookie.
func PointCookieStripFromImages(faces [6]image.Image) (*image.RGBA, error) {
	cm, err := CubemapFromImages(faces, true)
	if err != nil {
		return nil, err
	}
	return PointCookieStripFromCubemap(cm)
}

// UploadPointCookieCubemap packs cm's six base faces into a 6x1 cubemap cookie strip and uploads it to dev with [TextureUpload.Projector] enabled for use on [PointLight.Projector] or [ClusterLight.Projector]. Sets opts.SRGB = true when cm.SRGB is true.
func UploadPointCookieCubemap(cx *core.Scope, dev *gpu.Device, cm *Cubemap, opts TextureUpload) (*GPUTexture, error) {
	strip, err := PointCookieStripFromCubemap(cm)
	if err != nil {
		return nil, err
	}
	opts.Projector = true
	if cm.SRGB {
		opts.SRGB = true
	}
	return UploadTexture(cx, dev, strip, opts)
}

// UploadPointCookieFaces packs six square face images (+X, -X, +Y, -Y, +Z, -Z) into a 6x1 cubemap cookie strip and uploads it to dev with [TextureUpload.Projector] enabled for use on [PointLight.Projector] or [ClusterLight.Projector]. Set opts.SRGB = true when faces carry sRGB-encoded pixels (matching [UploadTexture]).
func UploadPointCookieFaces(cx *core.Scope, dev *gpu.Device, faces [6]image.Image, opts TextureUpload) (*GPUTexture, error) {
	strip, err := PointCookieStripFromImages(faces)
	if err != nil {
		return nil, err
	}
	opts.Projector = true
	return UploadTexture(cx, dev, strip, opts)
}

// IESProfile holds a parsed ANSI/IESNA LM-63 Type C photometric candela distribution for baking into a point light cubemap cookie.
type IESProfile struct {
	PhotometricType int
	VertAngles      []float64 // vertical angles in degrees in [0, 180] (0 = nadir -Y, 180 = zenith +Y)
	HorizAngles     []float64 // horizontal azimuth angles in degrees in [0, 360]
	Candela         []float64 // row-major [h * len(VertAngles) + v], scaled by multiplier * ballastFactor
	MaxCandela      float64
}

// ParseIES parses an ANSI/IESNA LM-63 (.ies) Type C photometric profile (LM-63-1986 through LM-63-2019, photometric type 1, TILT=NONE or TILT=INCLUDE). Errors wrap [ErrInvalidLight].
func ParseIES(data []byte) (*IESProfile, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty IES profile", ErrInvalidLight)
	}
	if len(data) > maxIESDataBytes {
		return nil, fmt.Errorf("%w: IES profile size %d exceeds limit %d", ErrInvalidLight, len(data), maxIESDataBytes)
	}
	// Strip optional UTF-8 BOM.
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	tiltIdx := -1
	tiltVal := ""
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(strings.ToUpper(line), "TILT=") {
			tiltIdx = i
			tiltVal = strings.ToUpper(strings.TrimSpace(line[len("TILT="):]))
			break
		}
	}
	if tiltIdx < 0 {
		return nil, fmt.Errorf("%w: IES profile missing TILT= directive", ErrInvalidLight)
	}

	// Tokenize remaining numeric data after TILT=.
	var tokens []string
	for _, raw := range lines[tiltIdx+1:] {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.FieldsFunc(line, func(r rune) bool {
			return r == ' ' || r == '\t' || r == ','
		})
		tokens = append(tokens, fields...)
	}

	pos := 0
	nextFloat := func(name string) (float64, error) {
		if pos >= len(tokens) {
			return 0, fmt.Errorf("%w: IES profile truncated reading %s", ErrInvalidLight, name)
		}
		v, err := strconv.ParseFloat(tokens[pos], 64)
		pos++
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("%w: IES profile invalid %s", ErrInvalidLight, name)
		}
		return v, nil
	}
	nextInt := func(name string) (int, error) {
		v, err := nextFloat(name)
		if err != nil {
			return 0, err
		}
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("%w: IES profile %s must be an integer", ErrInvalidLight, name)
		}
		return int(v), nil
	}

	if tiltVal == "INCLUDE" {
		if _, err := nextInt("tilt geometry"); err != nil {
			return nil, err
		}
		nTilt, err := nextInt("tilt pair count")
		if err != nil {
			return nil, err
		}
		if nTilt < 0 || nTilt > maxIESAngles {
			return nil, fmt.Errorf("%w: IES tilt pair count %d out of range", ErrInvalidLight, nTilt)
		}
		for range nTilt * 2 {
			if _, err := nextFloat("tilt table"); err != nil {
				return nil, err
			}
		}
	} else if tiltVal != "NONE" {
		return nil, fmt.Errorf("%w: unsupported IES TILT=%s (want NONE or INCLUDE)", ErrInvalidLight, tiltVal)
	}

	if _, err := nextInt("number of lamps"); err != nil {
		return nil, err
	}
	if _, err := nextFloat("lumens per lamp"); err != nil {
		return nil, err
	}
	multiplier, err := nextFloat("candela multiplier")
	if err != nil {
		return nil, err
	}
	if multiplier < 0 {
		return nil, fmt.Errorf("%w: IES candela multiplier %v must be non-negative", ErrInvalidLight, multiplier)
	}
	nVert, err := nextInt("number of vertical angles")
	if err != nil {
		return nil, err
	}
	nHoriz, err := nextInt("number of horizontal angles")
	if err != nil {
		return nil, err
	}
	if nVert < 1 || nVert > maxIESAngles || nHoriz < 1 || nHoriz > maxIESAngles {
		return nil, fmt.Errorf("%w: IES angle counts (%d vertical, %d horizontal) must be in [1, %d]", ErrInvalidLight, nVert, nHoriz, maxIESAngles)
	}
	candelaCount := uint64(nVert) * uint64(nHoriz)
	if candelaCount > maxIESCandelaValues {
		return nil, fmt.Errorf("%w: IES candela table size %dx%d (%d) exceeds limit %d", ErrInvalidLight, nVert, nHoriz, candelaCount, maxIESCandelaValues)
	}
	photoType, err := nextInt("photometric type")
	if err != nil {
		return nil, err
	}
	if photoType != 1 {
		return nil, fmt.Errorf("%w: IES photometric type %d is unsupported (only Type C photometric type 1 is supported)", ErrInvalidLight, photoType)
	}
	// unitsType, width, length, height
	if _, err := nextInt("units type"); err != nil {
		return nil, err
	}
	for _, field := range []string{"width", "length", "height"} {
		if _, err := nextFloat(field); err != nil {
			return nil, err
		}
	}
	ballastFactor, err := nextFloat("ballast factor")
	if err != nil {
		return nil, err
	}
	if ballastFactor < 0 {
		return nil, fmt.Errorf("%w: IES ballast factor %v must be non-negative", ErrInvalidLight, ballastFactor)
	}
	// futureUse (or ballast-lamp photometric factor) and inputWatts
	if _, err := nextFloat("future use"); err != nil {
		return nil, err
	}
	if _, err := nextFloat("input watts"); err != nil {
		return nil, err
	}

	needTokens := uint64(nVert) + uint64(nHoriz) + candelaCount
	if uint64(len(tokens)-pos) < needTokens {
		return nil, fmt.Errorf("%w: IES profile truncated (need %d angle/candela tokens, have %d)", ErrInvalidLight, needTokens, len(tokens)-pos)
	}

	scale := multiplier * ballastFactor
	if math.IsNaN(scale) || math.IsInf(scale, 0) {
		return nil, fmt.Errorf("%w: IES scale factor (multiplier * ballastFactor) overflowed", ErrInvalidLight)
	}

	vert := make([]float64, nVert)
	for i := range nVert {
		v, err := nextFloat("vertical angle")
		if err != nil {
			return nil, err
		}
		if v < 0 || v > 180 {
			return nil, fmt.Errorf("%w: IES Type C vertical angle %v out of [0, 180]", ErrInvalidLight, v)
		}
		if i > 0 && v < vert[i-1] {
			return nil, fmt.Errorf("%w: IES vertical angles must be non-decreasing", ErrInvalidLight)
		}
		vert[i] = v
	}
	horiz := make([]float64, nHoriz)
	for i := range nHoriz {
		h, err := nextFloat("horizontal angle")
		if err != nil {
			return nil, err
		}
		if h < 0 || h > 360 {
			return nil, fmt.Errorf("%w: IES Type C horizontal angle %v out of [0, 360]", ErrInvalidLight, h)
		}
		if i > 0 && h < horiz[i-1] {
			return nil, fmt.Errorf("%w: IES horizontal angles must be non-decreasing", ErrInvalidLight)
		}
		horiz[i] = h
	}

	candela := make([]float64, candelaCount)
	maxCd := 0.0
	for i := range candela {
		v, err := nextFloat("candela value")
		if err != nil {
			return nil, err
		}
		if v < 0 {
			return nil, fmt.Errorf("%w: IES candela value %v must be non-negative", ErrInvalidLight, v)
		}
		cd := v * scale
		if math.IsNaN(cd) || math.IsInf(cd, 0) {
			return nil, fmt.Errorf("%w: IES scaled candela value overflowed", ErrInvalidLight)
		}
		candela[i] = cd
		if cd > maxCd {
			maxCd = cd
		}
	}

	return &IESProfile{
		PhotometricType: photoType,
		VertAngles:      vert,
		HorizAngles:     horiz,
		Candela:         candela,
		MaxCandela:      maxCd,
	}, nil
}

// Evaluate returns the normalized linear photometric intensity in [0, 1] for unit (or non-zero) light-local direction localDir, where -Y is nadir (vertical angle 0 deg), +Y is zenith (vertical angle 180 deg), and azimuth phi = atan2(z, x) in [0, 360) deg.
func (p *IESProfile) Evaluate(localDir math3d.Vec3) float32 {
	if p == nil || len(p.VertAngles) == 0 || len(p.HorizAngles) == 0 ||
		math.IsNaN(p.MaxCandela) || math.IsInf(p.MaxCandela, 0) || p.MaxCandela <= 0 {
		return 0
	}
	nV := len(p.VertAngles)
	nH := len(p.HorizAngles)
	if uint64(len(p.Candela)) < uint64(nV)*uint64(nH) {
		return 0
	}
	dx, dy, dz := float64(localDir.X), float64(localDir.Y), float64(localDir.Z)
	lsq := dx*dx + dy*dy + dz*dz
	if math.IsNaN(lsq) || math.IsInf(lsq, 0) || lsq <= minLightDirLenSq {
		return 0
	}
	invLen := 1.0 / math.Sqrt(lsq)
	dx *= invLen
	dy *= invLen
	dz *= invLen

	cosTheta := clamp64(-dy, -1, 1)
	theta := math.Acos(cosTheta) * (180.0 / math.Pi)

	vFirst := p.VertAngles[0]
	vLast := p.VertAngles[nV-1]
	if theta < vFirst || theta > vLast {
		return 0
	}

	// Find vertical bracket.
	v0, v1 := 0, 0
	vt := 0.0
	if nV > 1 {
		lo, hi := 0, nV-1
		for lo+1 < hi {
			mid := (lo + hi) >> 1
			if p.VertAngles[mid] <= theta {
				lo = mid
			} else {
				hi = mid
			}
		}
		v0, v1 = lo, hi
		span := p.VertAngles[v1] - p.VertAngles[v0]
		if span > 1e-12 {
			vt = clamp64((theta-p.VertAngles[v0])/span, 0, 1)
		}
	}

	// Horizontal symmetry folding per LM-63 Type C convention (axial, 0..90 quadrant, 0..180 bilateral, 90..270 bilateral, and full 0..360).
	h0, h1 := 0, 0
	ht := 0.0
	if nH > 1 {
		phi := math.Atan2(dz, dx) * (180.0 / math.Pi)
		if phi < 0 {
			phi += 360.0
		}
		hMin := p.HorizAngles[0]
		hMax := p.HorizAngles[nH-1]
		switch {
		case hMin >= 90.0-1e-6 && hMax <= 270.0+1e-6:
			if phi < 90.0 {
				phi = 180.0 - phi
			} else if phi > 270.0 {
				phi = 540.0 - phi
			}
		case hMax <= 90.0+1e-6:
			if phi > 180.0 {
				phi = 360.0 - phi
			}
			if phi > 90.0 {
				phi = 180.0 - phi
			}
		case hMax <= 180.0+1e-6:
			if phi > 180.0 {
				phi = 360.0 - phi
			}
		}
		if phi <= hMin {
			h0, h1, ht = 0, 0, 0
		} else if phi >= hMax {
			if hMin < 90.0-1e-6 && hMax < 360.0-1e-6 && hMax > 180.0+1e-6 {
				// Full-circle table whose last angle is < 360 wraps smoothly back to HorizAngles[0]+360.
				h0 = nH - 1
				h1 = 0
				span := (hMin + 360.0) - hMax
				if span > 1e-12 {
					ht = clamp64((phi-hMax)/span, 0, 1)
				}
			} else {
				h0, h1, ht = nH-1, nH-1, 0
			}
		} else {
			lo, hi := 0, nH-1
			for lo+1 < hi {
				mid := (lo + hi) >> 1
				if p.HorizAngles[mid] <= phi {
					lo = mid
				} else {
					hi = mid
				}
			}
			h0, h1 = lo, hi
			span := p.HorizAngles[h1] - p.HorizAngles[h0]
			if span > 1e-12 {
				ht = clamp64((phi-p.HorizAngles[h0])/span, 0, 1)
			}
		}
	}

	c00 := p.Candela[h0*nV+v0]
	c01 := p.Candela[h0*nV+v1]
	c10 := p.Candela[h1*nV+v0]
	c11 := p.Candela[h1*nV+v1]
	c0 := c00*(1-vt) + c01*vt
	c1 := c10*(1-vt) + c11*vt
	val := (c0*(1-ht) + c1*ht) / p.MaxCandela
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	return float32(clamp64(val, 0, 1))
}

// ToCubemap bakes p into an sRGB 6-face [Cubemap] of resolution faceSize x faceSize per face (defaulting zero faceSize to [DefaultIESCookieFaceSize]).
func (p *IESProfile) ToCubemap(faceSize int) (*Cubemap, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil IES profile", ErrInvalidLight)
	}
	if faceSize <= 0 {
		faceSize = DefaultIESCookieFaceSize
	}
	if faceSize > int(MaxCookieTileSize) {
		return nil, fmt.Errorf("%w: IES cubemap faceSize %d exceeds %d", ErrInvalidLight, faceSize, MaxCookieTileSize)
	}
	cm := &Cubemap{SRGB: true}
	invDenom := 0.0
	if faceSize > 1 {
		invDenom = 1.0 / float64(faceSize-1)
	}
	for face := range gpu.CubeFace(6) {
		dst := image.NewRGBA(image.Rect(0, 0, faceSize, faceSize))
		for py := range faceSize {
			v := float32(0.5)
			if faceSize > 1 {
				v = float32(float64(py) * invDenom)
			}
			for px := range faceSize {
				u := float32(0.5)
				if faceSize > 1 {
					u = float32(float64(px) * invDenom)
				}
				d := CubeFaceDirection(face, u, v)
				lin := float64(p.Evaluate(d))
				b := linearToSRGBByte(lin)
				off := dst.PixOffset(px, py)
				dst.Pix[off+0] = b
				dst.Pix[off+1] = b
				dst.Pix[off+2] = b
				dst.Pix[off+3] = 255
			}
		}
		cm.Faces[face] = dst
	}
	return cm, nil
}

// ToCubemapStrip bakes p into a 6x1 sRGB horizontal cubemap strip *image.RGBA suitable for uploading as a point light projector cookie.
func (p *IESProfile) ToCubemapStrip(faceSize int) (*image.RGBA, error) {
	cm, err := p.ToCubemap(faceSize)
	if err != nil {
		return nil, err
	}
	return PointCookieStripFromCubemap(cm)
}

// UploadPointCookieIES parses an ANSI/IESNA LM-63 .ies photometric profile, bakes it into a 6x1 sRGB cubemap strip of edge faceSize (0 uses [DefaultIESCookieFaceSize]), and uploads it to dev with [TextureUpload.Projector] enabled.
func UploadPointCookieIES(cx *core.Scope, dev *gpu.Device, data []byte, faceSize int, opts TextureUpload) (*GPUTexture, error) {
	prof, err := ParseIES(data)
	if err != nil {
		return nil, err
	}
	strip, err := prof.ToCubemapStrip(faceSize)
	if err != nil {
		return nil, err
	}
	opts.SRGB = true
	opts.Projector = true
	return UploadTexture(cx, dev, strip, opts)
}

// EvaluatePointCookie returns the linear RGB cookie factor light projects onto worldPos, matching sample_point_cookie in [LightWGSL]. When light.Projector is nil or worldPos coincides with light.Position it returns (1, 1, 1).
func EvaluatePointCookie(light PointLight, worldPos math3d.Vec3) math3d.Vec3 {
	if light.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return samplePointCookieWorld(light.Projector, light.Position, light.Rotation, worldPos)
}

func evaluateClusterPointCookie(l ClusterLight, worldPos math3d.Vec3) math3d.Vec3 {
	if l.Kind != ClusterLightPoint || l.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return samplePointCookieWorld(l.Projector, l.Position, l.Rotation, worldPos)
}

func samplePointCookieWorld(tex *GPUTexture, lightPos math3d.Vec3, rot math3d.Quat, worldPos math3d.Vec3) math3d.Vec3 {
	if tex == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	fromLight := worldPos.Sub(lightPos)
	distSq := fromLight.LenSq()
	if !finite(distSq) || distSq <= minLightDirLenSq {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	worldDir := fromLight.Scale(float32(1.0 / math.Sqrt(float64(distSq))))
	localDir := pointCookieInvRot(rot).RotateVec3(worldDir)
	face, u, v := CubeDirectionToFaceUV(localDir)
	return tex.sampleCubeFaceLinearRGB(face, u, v)
}

// sampleCubeFaceLinearRGB bilinearly samples face of t's single-image cubemap layout strictly inside that face's pixel bounds (clamping to face edges so neighboring faces never bleed across seams), returning linear RGB.
func (t *GPUTexture) sampleCubeFaceLinearRGB(face gpu.CubeFace, u, v float32) math3d.Vec3 {
	if t == nil || len(t.cpuPixels) == 0 || t.width == 0 || t.height == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	layout, faceSize, ok := detectPointCookieLayout(int(t.width), int(t.height))
	if !ok {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	bpp := pixelBytesPerPixel(t.format)
	if bpp == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	w, h := int(t.width), int(t.height)
	if len(t.cpuPixels) < w*h*bpp {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}

	cu := clamp01(u)
	cv := clamp01(v)
	cell := pointCookieFacePlacement(layout, face)
	if cell.rot180 {
		cu = 1 - cu
		cv = 1 - cv
	}

	fx := float64(cu)*float64(faceSize) - 0.5
	fy := float64(cv)*float64(faceSize) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1

	x0 = min(max(x0, 0), faceSize-1)
	x1 = min(max(x1, 0), faceSize-1)
	y0 = min(max(y0, 0), faceSize-1)
	y1 = min(max(y1, 0), faceSize-1)

	ox := cell.col * faceSize
	oy := cell.row * faceSize

	srgb := t.format.IsSRGB()
	if srgb && bpp == 4 {
		ensureSRGBLUTs()
	}
	read := func(x, y int) [3]float64 {
		off := ((oy+y)*w + (ox + x)) * bpp
		if srgb && bpp == 4 {
			return [3]float64{
				srgbToLinearLUT[t.cpuPixels[off+0]],
				srgbToLinearLUT[t.cpuPixels[off+1]],
				srgbToLinearLUT[t.cpuPixels[off+2]],
			}
		}
		switch bpp {
		case 4:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				float64(t.cpuPixels[off+2]) / 255.0,
			}
		case 2:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				0,
			}
		default:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				0,
				0,
			}
		}
	}

	c00 := read(x0, y0)
	c10 := read(x1, y0)
	c01 := read(x0, y1)
	c11 := read(x1, y1)
	var out [3]float32
	for ch := range 3 {
		top := c00[ch]*(1-tx) + c10[ch]*tx
		bot := c01[ch]*(1-tx) + c11[ch]*tx
		out[ch] = float32(top*(1-ty) + bot*ty)
	}
	return math3d.Vec3{X: out[0], Y: out[1], Z: out[2]}
}

type cookieSlot struct {
	src *GPUTexture
	gen uint64
}

type retiredCookieTex struct {
	tex     *gpu.Texture
	scope   *core.Scope
	tracked trackedResourceSet
}

type retiredCookieGroup struct {
	group *gpu.BindGroup
	scope *core.Scope
}

func flushRetiredCookieGroups(retired *[]retiredCookieGroup) error {
	var err error
	for _, r := range *retired {
		if r.group != nil {
			err = errors.Join(err, r.group.Close())
		}
		if r.scope != nil {
			r.scope.Dispose()
		}
	}
	*retired = (*retired)[:0]
	return err
}

// spotCookieAtlas packs up to MaxSpotLights distinct spot projector textures (in a 4x2 top grid) and up to MaxPointCookieSlots distinct point cubemap projector textures (in 6x1 horizontal strips below the spot grid, allocated lazily on the first point projector) into one shared sRGB RGBA8 atlas texture, caching packed tiles across frames so steady-state updates perform zero texture uploads and zero heap allocations.
type spotCookieAtlas struct {
	cx             *core.Scope
	texScope       *core.Scope
	label          string
	tileSize       uint32
	atlasW         uint32
	atlasH         uint32
	enableMips     bool
	mipLevels      uint32
	retained       bool
	tex            *gpu.Texture
	sampler        *gpu.Sampler
	fullAllocated  bool
	cubeAllocated  bool
	epoch          uint64
	uploads        uint64
	slots          [MaxSpotLights]cookieSlot
	pointSlots     [MaxPointCookieSlots]cookieSlot
	tileScratch    []byte
	mipScratchA    []byte
	mipScratchB    []byte
	pointScratch   []byte
	faceSrcScratch []byte
	faceDstScratch []byte
	tracked        trackedResourceSet
	retired        []retiredCookieTex
}

func tileMipLevels(tileSize uint32) uint32 {
	levels := uint32(1)
	for s := tileSize; s > 1; s >>= 1 {
		levels++
	}
	return levels
}

func (a *spotCookieAtlas) cubeFaceSize() uint32 {
	if a.tileSize > maxPointCookieFaceSize {
		return maxPointCookieFaceSize
	}
	return a.tileSize
}

func newSpotCookieAtlas(cx *core.Scope, dev *gpu.Device, tileSize uint32, preallocateSpot, preallocateCube, enableMips, retained bool, label string) (*spotCookieAtlas, error) {
	if !validCookieTileSize(tileSize) {
		return nil, fmt.Errorf("%w: cookie tile size %d must be 0 or a power of two in [%d, %d]", ErrInvalidLight, tileSize, MinCookieTileSize, MaxCookieTileSize)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	tileSize = resolveCookieTileSize(tileSize)
	if label == "" {
		label = "render3d.spot_cookies"
	}
	var (
		samp *gpu.Sampler
		err  error
	)
	runInScope(cx, func() {
		samp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
			Label:         label + ".sampler",
			MinFilter:     gpu.FilterLinear,
			MagFilter:     gpu.FilterLinear,
			MipmapFilter:  gpu.FilterLinear,
			AddressU:      gpu.AddressClampToEdge,
			AddressV:      gpu.AddressClampToEdge,
			AddressW:      gpu.AddressClampToEdge,
			MinLOD:        0,
			MaxLOD:        32,
			MaxAnisotropy: 1,
			Retained:      retained,
		})
	})
	if err != nil {
		return nil, err
	}
	a := &spotCookieAtlas{
		cx:         cx,
		label:      label,
		tileSize:   tileSize,
		enableMips: enableMips,
		mipLevels:  1,
		retained:   retained,
		sampler:    samp,
		epoch:      1,
	}
	if preallocateSpot || preallocateCube {
		if err := a.allocateFull(dev, preallocateCube); err != nil {
			_ = samp.Close()
			return nil, err
		}
	} else {
		texScope := ownedChildScope(cx)
		var tex *gpu.Texture
		runInScope(texScope, func() {
			tex, err = dev.CreateTexture(texScope, gpu.TextureDesc{
				Label:     label + ".dummy",
				Dimension: gpu.Dim2D,
				Width:     1,
				Height:    1,
				MipLevels: 1,
				Format:    gpu.FormatRGBA8UnormSRGB,
				Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
				Retained:  retained,
			})
		})
		if err != nil {
			if texScope != nil {
				texScope.Dispose()
			}
			_ = samp.Close()
			return nil, err
		}
		dev.WriteTextureMip(tex, 0, 0, []byte{255, 255, 255, 255}, 4)
		a.tex = tex
		a.texScope = texScope
		a.atlasW = 1
		a.atlasH = 1
		a.tracked.add(texScope, GPUResource{
			Label:  label + ".dummy",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatRGBA8UnormSRGB.String(),
			Owner:  "lighting",
		})
	}
	return a, nil
}

func (a *spotCookieAtlas) allocateFull(dev *gpu.Device, withCube bool) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if a.cx != nil && a.cx.Disposed() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	atlasW := cookieAtlasCols * a.tileSize
	atlasH := cookieAtlasRows * a.tileSize
	if withCube {
		faceSize := a.cubeFaceSize()
		if cubeW := 6 * faceSize; cubeW > atlasW {
			atlasW = cubeW
		}
		atlasH += MaxPointCookieSlots * faceSize
	}
	mipLevels := uint32(1)
	if a.enableMips {
		mipLevels = tileMipLevels(a.tileSize)
	}
	newScope := ownedChildScope(a.cx)
	var (
		tex *gpu.Texture
		err error
	)
	runInScope(newScope, func() {
		tex, err = dev.CreateTexture(newScope, gpu.TextureDesc{
			Label:     a.label + ".atlas",
			Dimension: gpu.Dim2D,
			Width:     atlasW,
			Height:    atlasH,
			MipLevels: mipLevels,
			Format:    gpu.FormatRGBA8UnormSRGB,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  a.retained,
		})
	})
	if err != nil {
		if newScope != nil {
			newScope.Dispose()
		}
		return err
	}
	// Defer closing the previous atlas texture until BeginFrame or close so
	// earlier passes in the same command encoder never reference a destroyed texture.
	if a.tex != nil {
		a.retired = append(a.retired, retiredCookieTex{
			tex:     a.tex,
			scope:   a.texScope,
			tracked: a.tracked,
		})
		a.tracked = trackedResourceSet{}
	}
	a.tex = tex
	a.texScope = newScope
	a.atlasW = atlasW
	a.atlasH = atlasH
	a.mipLevels = mipLevels
	a.fullAllocated = true
	a.cubeAllocated = withCube
	a.epoch++
	a.slots = [MaxSpotLights]cookieSlot{}
	a.pointSlots = [MaxPointCookieSlots]cookieSlot{}
	need := int(a.tileSize) * int(a.tileSize) * 4
	if cap(a.tileScratch) < need {
		a.tileScratch = make([]byte, need)
	} else {
		a.tileScratch = a.tileScratch[:need]
	}
	if withCube {
		faceSize := int(a.cubeFaceSize())
		pNeed := 6 * faceSize * faceSize * 4
		if cap(a.pointScratch) < pNeed {
			a.pointScratch = make([]byte, pNeed)
		} else {
			a.pointScratch = a.pointScratch[:pNeed]
		}
	}
	a.tracked.add(newScope, GPUResource{
		Label:  a.label + ".atlas",
		Kind:   GPUResourceTexture,
		Bytes:  cookieAtlasTotalBytes(atlasW, atlasH, a.mipLevels),
		Format: gpu.FormatRGBA8UnormSRGB.String(),
		Owner:  "lighting",
	})
	return nil
}

func (a *spotCookieAtlas) flushRetired() error {
	if a == nil || len(a.retired) == 0 {
		return nil
	}
	var err error
	for i := range a.retired {
		a.retired[i].tracked.release()
		if a.retired[i].tex != nil {
			err = errors.Join(err, a.retired[i].tex.Close())
		}
		if a.retired[i].scope != nil {
			a.retired[i].scope.Dispose()
		}
	}
	a.retired = a.retired[:0]
	return err
}

// pack ensures every distinct spot projector (up to MaxSpotLights) and point cubemap projector (up to MaxPointCookieSlots) across rigPoints, rigSpots, and localLights has cached tiles in a's atlas and returns the atlas UV rects for rigPoints and rigSpots. Exceeding either slot limit returns an error wrapping [ErrInvalidLight] rather than shading some lights without their cookie, which the CPU reference would still apply. Steady-state calls with unchanged textures perform zero GPU writes and zero allocations.
func (a *spotCookieAtlas) pack(dev *gpu.Device, rigPoints []PointLight, rigSpots []SpotLight, localLights []ClusterLight) (pointUVs [MaxPointLights]math3d.Vec4, spotUVs [MaxSpotLights]math3d.Vec4, upgraded bool, err error) {
	if a == nil {
		return pointUVs, spotUVs, false, nil
	}
	var wantSpot [MaxSpotLights]*GPUTexture
	wantSpotCount := 0
	spotOverflow := false
	addWantSpot := func(t *GPUTexture) {
		if t == nil {
			return
		}
		for i := range wantSpotCount {
			if wantSpot[i] == t {
				return
			}
		}
		if wantSpotCount >= MaxSpotLights {
			spotOverflow = true
			return
		}
		wantSpot[wantSpotCount] = t
		wantSpotCount++
	}

	var wantPoint [MaxPointCookieSlots]*GPUTexture
	wantPointCount := 0
	pointOverflow := false
	addWantPoint := func(t *GPUTexture) {
		if t == nil {
			return
		}
		for i := range wantPointCount {
			if wantPoint[i] == t {
				return
			}
		}
		if wantPointCount >= MaxPointCookieSlots {
			pointOverflow = true
			return
		}
		wantPoint[wantPointCount] = t
		wantPointCount++
	}

	nPt := min(len(rigPoints), MaxPointLights)
	for i := range nPt {
		addWantPoint(rigPoints[i].Projector)
	}
	nSpot := min(len(rigSpots), MaxSpotLights)
	for i := range nSpot {
		addWantSpot(rigSpots[i].Projector)
	}
	for i := range localLights {
		switch localLights[i].Kind {
		case ClusterLightSpot, ClusterLightArea:
			addWantSpot(localLights[i].Projector)
		case ClusterLightPoint:
			addWantPoint(localLights[i].Projector)
		}
	}
	if spotOverflow {
		return pointUVs, spotUVs, false, fmt.Errorf("%w: more than %d distinct spot light projector textures are active in one update, and the cookie atlas holds %d", ErrInvalidLight, MaxSpotLights, MaxSpotLights)
	}
	if pointOverflow {
		return pointUVs, spotUVs, false, fmt.Errorf("%w: more than %d distinct point light projector textures are active in one update, and the cookie atlas holds %d", ErrInvalidLight, MaxPointCookieSlots, MaxPointCookieSlots)
	}
	if wantSpotCount == 0 && wantPointCount == 0 {
		return pointUVs, spotUVs, false, nil
	}
	if dev == nil {
		return pointUVs, spotUVs, false, nil
	}
	if wantPointCount > 0 && !a.cubeAllocated {
		if err := a.allocateFull(dev, true); err != nil {
			return pointUVs, spotUVs, false, err
		}
		upgraded = true
	} else if !a.fullAllocated {
		if err := a.allocateFull(dev, false); err != nil {
			return pointUVs, spotUVs, false, err
		}
		upgraded = true
	}

	if wantSpotCount > 0 {
		var keep [MaxSpotLights]bool
		var matched [MaxSpotLights]bool
		for wi := range wantSpotCount {
			t := wantSpot[wi]
			for si := range MaxSpotLights {
				if a.slots[si].src == t {
					keep[si] = true
					matched[wi] = true
					if a.slots[si].gen != t.cpuGen {
						a.packTile(dev, si, t)
						a.slots[si].gen = t.cpuGen
					}
					break
				}
			}
		}
		for wi := range wantSpotCount {
			if matched[wi] {
				continue
			}
			t := wantSpot[wi]
			for si := range MaxSpotLights {
				if !keep[si] {
					keep[si] = true
					a.packTile(dev, si, t)
					a.slots[si] = cookieSlot{src: t, gen: t.cpuGen}
					break
				}
			}
		}
		for i := range nSpot {
			if rigSpots[i].Projector != nil {
				spotUVs[i] = a.uvRectFor(rigSpots[i].Projector)
			}
		}
	}

	if wantPointCount > 0 {
		var keep [MaxPointCookieSlots]bool
		var matched [MaxPointCookieSlots]bool
		for wi := range wantPointCount {
			t := wantPoint[wi]
			for si := range MaxPointCookieSlots {
				if a.pointSlots[si].src == t {
					keep[si] = true
					matched[wi] = true
					if a.pointSlots[si].gen != t.cpuGen {
						a.packPointCookie(dev, si, t)
						a.pointSlots[si].gen = t.cpuGen
					}
					break
				}
			}
		}
		for wi := range wantPointCount {
			if matched[wi] {
				continue
			}
			t := wantPoint[wi]
			for si := range MaxPointCookieSlots {
				if !keep[si] {
					keep[si] = true
					a.packPointCookie(dev, si, t)
					a.pointSlots[si] = cookieSlot{src: t, gen: t.cpuGen}
					break
				}
			}
		}
		for i := range nPt {
			if rigPoints[i].Projector != nil {
				pointUVs[i] = a.pointUVRectFor(rigPoints[i].Projector)
			}
		}
	}
	return pointUVs, spotUVs, upgraded, nil
}

func (a *spotCookieAtlas) packTile(dev *gpu.Device, slot int, src *GPUTexture) {
	ts := int(a.tileSize)
	need := ts * ts * 4
	if cap(a.tileScratch) < need {
		a.tileScratch = make([]byte, need)
	} else {
		a.tileScratch = a.tileScratch[:need]
	}
	resampleCookieToTile(a.tileScratch, ts, src)

	col := uint32(slot) % cookieAtlasCols
	row := uint32(slot) / cookieAtlasCols
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: a.tex,
		OriginX: col * a.tileSize,
		OriginY: row * a.tileSize,
		Width:   a.tileSize,
		Height:  a.tileSize,
	}, a.tileScratch, gpu.DataLayout{
		BytesPerRow:  a.tileSize * 4,
		RowsPerImage: a.tileSize,
	})
	if a.mipLevels > 1 {
		srcBuf := a.tileScratch
		srcDim := ts
		halfNeed := (ts / 2) * (ts / 2) * 4
		if cap(a.mipScratchA) < halfNeed {
			a.mipScratchA = make([]byte, halfNeed)
		}
		if cap(a.mipScratchB) < halfNeed {
			a.mipScratchB = make([]byte, halfNeed)
		}
		for mip := uint32(1); mip < a.mipLevels; mip++ {
			dstDim := max(srcDim>>1, 1)
			var dstBuf []byte
			if mip&1 == 1 {
				dstBuf = a.mipScratchA[:dstDim*dstDim*4]
			} else {
				dstBuf = a.mipScratchB[:dstDim*dstDim*4]
			}
			downsamplePixelsBoxInto(dstBuf, srcBuf, srcDim, srcDim, dstDim, dstDim, 4, true)
			mipU := uint32(dstDim)
			dev.WriteTextureRegion(gpu.TextureWrite{
				Texture:  a.tex,
				MipLevel: mip,
				OriginX:  col * mipU,
				OriginY:  row * mipU,
				Width:    mipU,
				Height:   mipU,
			}, dstBuf, gpu.DataLayout{
				BytesPerRow:  mipU * 4,
				RowsPerImage: mipU,
			})
			srcBuf = dstBuf
			srcDim = dstDim
		}
	}
	a.uploads++
}

// sampleLinearRGBMip samples t with trilinear box-downsampled mip filtering at lod >= 0,
// matching GPU textureSampleLevel of a mipmapped cookie atlas tile.
func (t *GPUTexture) sampleLinearRGBMip(u, v, lod float32) math3d.Vec3 {
	if t == nil || len(t.cpuPixels) == 0 || t.width == 0 || t.height == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	if !finite(lod) || lod <= 0 {
		return t.sampleLinearRGB(u, v)
	}
	maxDim := max(int(t.width), int(t.height))
	maxMip := 0
	for d := maxDim; d > 1; d >>= 1 {
		maxMip++
	}
	if maxMip == 0 {
		return t.sampleLinearRGB(u, v)
	}
	clLod := clampRange(lod, 0, float32(maxMip))
	m0 := int(math.Floor(float64(clLod)))
	m1 := min(m0+1, maxMip)
	frac := clLod - float32(m0)

	sampleMip := func(mip int) math3d.Vec3 {
		if mip <= 0 {
			return t.sampleLinearRGB(u, v)
		}
		mw := max(int(t.width)>>mip, 1)
		mh := max(int(t.height)>>mip, 1)
		// Box-filter source pixels over the texel footprint of the 2x2 bilinear neighborhood at mip.
		fx := float64(clamp01(u))*float64(mw) - 0.5
		fy := float64(clamp01(v))*float64(mh) - 0.5
		x0 := int(math.Floor(fx))
		y0 := int(math.Floor(fy))
		tx := float32(fx - float64(x0))
		ty := float32(fy - float64(y0))
		x1 := min(max(x0+1, 0), mw-1)
		y1 := min(max(y0+1, 0), mh-1)
		x0 = min(max(x0, 0), mw-1)
		y0 = min(max(y0, 0), mh-1)

		readMipTexel := func(mx, my int) math3d.Vec3 {
			sx0 := mx * int(t.width) / mw
			sx1 := max((mx+1)*int(t.width)/mw, sx0+1)
			sy0 := my * int(t.height) / mh
			sy1 := max((my+1)*int(t.height)/mh, sy0+1)
			sx1 = min(sx1, int(t.width))
			sy1 = min(sy1, int(t.height))
			var sum math3d.Vec3
			var count float32
			for sy := sy0; sy < sy1; sy++ {
				sv := (float32(sy) + 0.5) / float32(t.height)
				for sx := sx0; sx < sx1; sx++ {
					su := (float32(sx) + 0.5) / float32(t.width)
					c := t.sampleLinearRGB(su, sv)
					sum = sum.Add(c)
					count++
				}
			}
			if count <= 0 {
				return math3d.Vec3{X: 1, Y: 1, Z: 1}
			}
			return sum.Scale(1.0 / count)
		}
		c00 := readMipTexel(x0, y0)
		c10 := readMipTexel(x1, y0)
		c01 := readMipTexel(x0, y1)
		c11 := readMipTexel(x1, y1)
		top := c00.Scale(1 - tx).Add(c10.Scale(tx))
		bot := c01.Scale(1 - tx).Add(c11.Scale(tx))
		return top.Scale(1 - ty).Add(bot.Scale(ty))
	}

	c0 := sampleMip(m0)
	if m1 == m0 || frac <= 1e-4 {
		return c0
	}
	c1 := sampleMip(m1)
	return c0.Scale(1 - frac).Add(c1.Scale(frac))
}

func (a *spotCookieAtlas) packPointCookie(dev *gpu.Device, slot int, src *GPUTexture) {
	faceSize := a.cubeFaceSize()
	fs := int(faceSize)
	stripW := 6 * fs
	need := stripW * fs * 4
	if cap(a.pointScratch) < need {
		a.pointScratch = make([]byte, need)
	} else {
		a.pointScratch = a.pointScratch[:need]
	}
	a.resamplePointCookieToStrip(a.pointScratch, fs, src)

	originY := cookieAtlasRows*a.tileSize + uint32(slot)*faceSize
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: a.tex,
		OriginX: 0,
		OriginY: originY,
		Width:   uint32(stripW),
		Height:  faceSize,
	}, a.pointScratch, gpu.DataLayout{
		BytesPerRow:  uint32(stripW) * 4,
		RowsPerImage: faceSize,
	})
	a.uploads++
}

func (a *spotCookieAtlas) resamplePointCookieToStrip(dst []byte, faceSize int, src *GPUTexture) {
	stripW := 6 * faceSize
	if src == nil || len(src.cpuPixels) == 0 || src.width == 0 || src.height == 0 {
		for i := range dst {
			dst[i] = 255
		}
		return
	}
	layout, srcFaceSize, ok := detectPointCookieLayout(int(src.width), int(src.height))
	if !ok {
		for i := range dst {
			dst[i] = 255
		}
		return
	}
	// Fast path: source is already a matching-resolution 6x1 sRGB RGBA8 strip.
	if layout == pointCookieLayoutStripH && srcFaceSize == faceSize && src.format == gpu.FormatRGBA8UnormSRGB && len(src.cpuPixels) >= stripW*faceSize*4 {
		copy(dst, src.cpuPixels[:stripW*faceSize*4])
		return
	}

	invDenom := float32(1)
	if faceSize > 1 {
		invDenom = 1.0 / float32(faceSize-1)
	}
	srcW := int(src.width)
	bpp := pixelBytesPerPixel(src.format)
	hasFullSrc := len(src.cpuPixels) >= srcW*int(src.height)*bpp
	exactSRGB := srcFaceSize == faceSize && src.format == gpu.FormatRGBA8UnormSRGB && hasFullSrc
	useBoxDownsample := srcFaceSize > faceSize && bpp == 4 && hasFullSrc
	if useBoxDownsample {
		srcNeed := srcFaceSize * srcFaceSize * 4
		if cap(a.faceSrcScratch) < srcNeed {
			a.faceSrcScratch = make([]byte, srcNeed)
		} else {
			a.faceSrcScratch = a.faceSrcScratch[:srcNeed]
		}
		dstNeed := faceSize * faceSize * 4
		if cap(a.faceDstScratch) < dstNeed {
			a.faceDstScratch = make([]byte, dstNeed)
		} else {
			a.faceDstScratch = a.faceDstScratch[:dstNeed]
		}
	}
	for f := range gpu.CubeFace(6) {
		dstFaceX := int(f) * faceSize
		if exactSRGB {
			cell := pointCookieFacePlacement(layout, f)
			ox := cell.col * srcFaceSize
			oy := cell.row * srcFaceSize
			for dy := range faceSize {
				sy := oy + dy
				if cell.rot180 {
					sy = oy + (srcFaceSize - 1 - dy)
				}
				dstRow := (dy*stripW + dstFaceX) * 4
				if !cell.rot180 {
					srcOff := (sy*srcW + ox) * 4
					copy(dst[dstRow:dstRow+faceSize*4], src.cpuPixels[srcOff:srcOff+faceSize*4])
				} else {
					for dx := range faceSize {
						sx := ox + (srcFaceSize - 1 - dx)
						srcOff := (sy*srcW + sx) * 4
						copy(dst[dstRow+dx*4:dstRow+dx*4+4], src.cpuPixels[srcOff:srcOff+4])
					}
				}
			}
			continue
		}
		if useBoxDownsample {
			cell := pointCookieFacePlacement(layout, f)
			ox := cell.col * srcFaceSize
			oy := cell.row * srcFaceSize
			for sy := range srcFaceSize {
				srcY := oy + sy
				if cell.rot180 {
					srcY = oy + (srcFaceSize - 1 - sy)
				}
				rowOff := sy * srcFaceSize * 4
				if !cell.rot180 {
					srcOff := (srcY*srcW + ox) * 4
					copy(a.faceSrcScratch[rowOff:rowOff+srcFaceSize*4], src.cpuPixels[srcOff:srcOff+srcFaceSize*4])
				} else {
					for sx := range srcFaceSize {
						srcX := ox + (srcFaceSize - 1 - sx)
						srcOff := (srcY*srcW + srcX) * 4
						copy(a.faceSrcScratch[rowOff+sx*4:rowOff+sx*4+4], src.cpuPixels[srcOff:srcOff+4])
					}
				}
			}
			isSRGB := src.format == gpu.FormatRGBA8UnormSRGB
			downsamplePixelsBoxInto(a.faceDstScratch, a.faceSrcScratch, srcFaceSize, srcFaceSize, faceSize, faceSize, 4, isSRGB)
			for dy := range faceSize {
				srcRow := dy * faceSize * 4
				dstRow := (dy*stripW + dstFaceX) * 4
				if isSRGB {
					copy(dst[dstRow:dstRow+faceSize*4], a.faceDstScratch[srcRow:srcRow+faceSize*4])
				} else {
					for dx := range faceSize {
						so := srcRow + dx*4
						do := dstRow + dx*4
						dst[do+0] = linearToSRGBByte(float64(a.faceDstScratch[so+0]) / 255.0)
						dst[do+1] = linearToSRGBByte(float64(a.faceDstScratch[so+1]) / 255.0)
						dst[do+2] = linearToSRGBByte(float64(a.faceDstScratch[so+2]) / 255.0)
						dst[do+3] = 255
					}
				}
			}
			continue
		}
		for dy := range faceSize {
			v := float32(dy) * invDenom
			dstRow := (dy*stripW + dstFaceX) * 4
			for dx := range faceSize {
				u := float32(dx) * invDenom
				c := src.sampleCubeFaceLinearRGB(f, u, v)
				off := dstRow + dx*4
				dst[off+0] = linearToSRGBByte(float64(c.X))
				dst[off+1] = linearToSRGBByte(float64(c.Y))
				dst[off+2] = linearToSRGBByte(float64(c.Z))
				dst[off+3] = 255
			}
		}
	}
}

func resampleCookieToTile(dst []byte, tileSize int, src *GPUTexture) {
	if src == nil || len(src.cpuPixels) == 0 || src.width == 0 || src.height == 0 {
		for i := range dst {
			dst[i] = 255
		}
		return
	}
	srcW, srcH := int(src.width), int(src.height)
	if srcW == tileSize && srcH == tileSize && src.format == gpu.FormatRGBA8UnormSRGB && len(src.cpuPixels) >= tileSize*tileSize*4 {
		copy(dst, src.cpuPixels[:tileSize*tileSize*4])
		return
	}
	if srcW > tileSize || srcH > tileSize {
		bpp := pixelBytesPerPixel(src.format)
		if bpp == 4 {
			if src.format == gpu.FormatRGBA8UnormSRGB {
				box := downsamplePixelsBox(src.cpuPixels, srcW, srcH, tileSize, tileSize, 4, true)
				copy(dst, box)
				return
			}
			// Convert linear RGBA8 via box downsample then sRGB-encode so the sRGB atlas decodes back to the linear values.
			box := downsamplePixelsBox(src.cpuPixels, srcW, srcH, tileSize, tileSize, 4, false)
			for i := 0; i < len(dst); i += 4 {
				dst[i+0] = linearToSRGBByte(float64(box[i+0]) / 255.0)
				dst[i+1] = linearToSRGBByte(float64(box[i+1]) / 255.0)
				dst[i+2] = linearToSRGBByte(float64(box[i+2]) / 255.0)
				dst[i+3] = 255
			}
			return
		}
	}
	invDenom := float32(1)
	if tileSize > 1 {
		invDenom = 1.0 / float32(tileSize-1)
	}
	for dy := range tileSize {
		v := float32(dy) * invDenom
		rowOff := dy * tileSize * 4
		for dx := range tileSize {
			u := float32(dx) * invDenom
			c := src.sampleLinearRGB(u, v)
			off := rowOff + dx*4
			dst[off+0] = linearToSRGBByte(float64(c.X))
			dst[off+1] = linearToSRGBByte(float64(c.Y))
			dst[off+2] = linearToSRGBByte(float64(c.Z))
			dst[off+3] = 255
		}
	}
}

func (a *spotCookieAtlas) uvRectFor(tex *GPUTexture) math3d.Vec4 {
	if a == nil || tex == nil || !a.fullAllocated || a.atlasW == 0 || a.atlasH == 0 {
		return math3d.Vec4{}
	}
	for si := range MaxSpotLights {
		if a.slots[si].src == tex {
			col := uint32(si) % cookieAtlasCols
			row := uint32(si) / cookieAtlasCols
			atlasW := float32(a.atlasW)
			atlasH := float32(a.atlasH)
			ox := float32(col * a.tileSize)
			oy := float32(row * a.tileSize)
			return math3d.Vec4{
				X: (ox + 0.5) / atlasW,
				Y: (oy + 0.5) / atlasH,
				Z: float32(a.tileSize-1) / atlasW,
				W: float32(a.tileSize-1) / atlasH,
			}
		}
	}
	return math3d.Vec4{}
}

func (a *spotCookieAtlas) pointUVRectFor(tex *GPUTexture) math3d.Vec4 {
	if a == nil || tex == nil || !a.cubeAllocated || a.atlasW == 0 || a.atlasH == 0 {
		return math3d.Vec4{}
	}
	faceSize := a.cubeFaceSize()
	atlasW := float32(a.atlasW)
	atlasH := float32(a.atlasH)
	for si := range MaxPointCookieSlots {
		if a.pointSlots[si].src == tex {
			oy := float32(cookieAtlasRows*a.tileSize + uint32(si)*faceSize)
			return math3d.Vec4{
				X: 0,
				Y: oy / atlasH,
				Z: float32(faceSize) / atlasW,
				W: float32(faceSize) / atlasH,
			}
		}
	}
	return math3d.Vec4{}
}

func (a *spotCookieAtlas) texture() *gpu.Texture {
	if a == nil {
		return nil
	}
	return a.tex
}

func (a *spotCookieAtlas) samplerHandle() *gpu.Sampler {
	if a == nil {
		return nil
	}
	return a.sampler
}

func (a *spotCookieAtlas) valid() bool {
	return a != nil && a.tex.Valid() && a.sampler.Valid()
}

func cookieAtlasTotalBytes(w, h, mipLevels uint32) uint64 {
	levels := max(mipLevels, 1)
	var total uint64
	for m := range levels {
		mw := max(w>>m, 1)
		mh := max(h>>m, 1)
		total += uint64(mw) * uint64(mh) * 4
	}
	return total
}

func (a *spotCookieAtlas) byteSize() uint64 {
	if a == nil || a.tex == nil {
		return 0
	}
	if !a.fullAllocated {
		return 4
	}
	return cookieAtlasTotalBytes(a.atlasW, a.atlasH, a.mipLevels)
}

func (a *spotCookieAtlas) close() error {
	if a == nil {
		return nil
	}
	a.tracked.release()
	a.slots = [MaxSpotLights]cookieSlot{}
	a.pointSlots = [MaxPointCookieSlots]cookieSlot{}
	err := a.flushRetired()
	if a.tex != nil {
		err = errors.Join(err, a.tex.Close())
		a.tex = nil
	}
	if a.texScope != nil {
		a.texScope.Dispose()
		a.texScope = nil
	}
	if a.sampler != nil {
		err = errors.Join(err, a.sampler.Close())
		a.sampler = nil
	}
	return err
}
