package lightbake

import (
	"fmt"
	"image"
	"math"
	"reflect"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var (
	cookieSRGBOnce sync.Once
	cookieSRGBLUT  [256]float64
)

func ensureCookieSRGBLUT() {
	cookieSRGBOnce.Do(func() {
		for i := range 256 {
			s := float64(i) / 255.0
			if s <= 0.04045 {
				cookieSRGBLUT[i] = s / 12.92
			} else {
				cookieSRGBLUT[i] = math.Pow((s+0.055)/1.055, 2.4)
			}
		}
	})
}

// spotCookie precomputes a light's projector cookie so CPU and hybrid-GPU evaluation match render3d identically. For a spot light it holds the cookie projection matrix and straight-alpha RGBA8 pixels, matching [render3d.EvaluateSpotCookie]. For a point light (point set) it holds the light position, the inverse of its rotation and the cubemap cookie repacked as a canonical 6x1 strip (+X, -X, +Y, -Y, +Z, -Z), matching [render3d.EvaluatePointCookie].
type spotCookie struct {
	vp     math3d.Mat4
	w, h   int
	pixels []byte

	point  bool
	pos    math3d.Vec3
	invRot math3d.Quat
}

// isNilImage reports whether img is nil or a typed nil pointer implementing image.Image.
func isNilImage(img image.Image) bool {
	if img == nil {
		return true
	}
	v := reflect.ValueOf(img)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return v.IsNil()
	default:
		return false
	}
}

// buildSpotCookies prepares per-light cookie evaluators for spot and point lights with a non-nil
// Projector. It returns nil when no light projects a cookie so unprojected scenes incur zero
// allocations and zero extra floating-point operations.
func buildSpotCookies(lights []StaticLight) []*spotCookie {
	hasAny := false
	for i := range lights {
		if (lights[i].Kind == LightSpot || lights[i].Kind == LightPoint) && !isNilImage(lights[i].Projector) {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return nil
	}

	ensureCookieSRGBLUT()
	cookies := make([]*spotCookie, len(lights))
	pixCache := make(map[image.Image]render3d.PixelBuffer)
	stripCache := make(map[image.Image]render3d.PixelBuffer)

	for i := range lights {
		l := &lights[i]
		if isNilImage(l.Projector) {
			continue
		}
		if l.Kind == LightPoint {
			cookies[i] = buildPointCookie(l, stripCache)
			continue
		}
		if l.Kind != LightSpot {
			continue
		}
		vp := render3d.SpotCookieViewProj(render3d.SpotLight{
			Position:       l.Position,
			Direction:      l.Direction,
			Up:             l.Up,
			OuterConeAngle: l.OuterConeAngle,
			Range:          l.Range,
		})
		var buf render3d.PixelBuffer
		var err error
		comparable := reflect.ValueOf(l.Projector).Comparable()
		if comparable {
			var cached bool
			buf, cached = pixCache[l.Projector]
			if !cached {
				buf, err = render3d.PixelBufferFromImageRGBA8(l.Projector)
				if err == nil {
					pixCache[l.Projector] = buf
				}
			}
		} else {
			buf, err = render3d.PixelBufferFromImageRGBA8(l.Projector)
		}
		sc := &spotCookie{vp: vp}
		if err == nil && buf.Width > 0 && buf.Height > 0 && len(buf.Pixels) >= buf.Width*buf.Height*4 {
			sc.w = buf.Width
			sc.h = buf.Height
			sc.pixels = buf.Pixels
		}
		cookies[i] = sc
	}
	return cookies
}

// eval returns the linear RGB cookie factor projected onto worldPos, matching
// [render3d.EvaluateSpotCookie]: points behind the light or outside the [0, 1]^2 UV square
// return (0, 0, 0), and valid projected coordinates sample sRGB-decoded pixels bilinearly with
// clamp-to-edge addressing (or return (1, 1, 1) if the projector has no CPU pixels).
func (sc *spotCookie) eval(worldPos math3d.Vec3) math3d.Vec3 {
	if sc.point {
		return sc.evalPoint(worldPos)
	}
	clip := sc.vp.MulVec4(worldPos.Vec4(1))
	if !isFinite32(clip.W) || !(clip.W > 1e-6) {
		return math3d.Vec3{}
	}
	invW := 1.0 / clip.W
	u := clip.X*invW*0.5 + 0.5
	v := 0.5 - clip.Y*invW*0.5
	if !(u >= 0 && u <= 1 && v >= 0 && v <= 1) {
		return math3d.Vec3{}
	}
	return sc.sampleLinearRGB(u, v)
}

func (sc *spotCookie) sampleLinearRGB(u, v float32) math3d.Vec3 {
	if len(sc.pixels) == 0 || sc.w <= 0 || sc.h <= 0 || len(sc.pixels) < sc.w*sc.h*4 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	w, h := sc.w, sc.h
	fx := float64(math3d.Clamp(u, 0, 1))*float64(w) - 0.5
	fy := float64(math3d.Clamp(v, 0, 1))*float64(h) - 0.5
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

	read := func(x, y int) [3]float64 {
		off := (y*w + x) * 4
		return [3]float64{
			cookieSRGBLUT[sc.pixels[off+0]],
			cookieSRGBLUT[sc.pixels[off+1]],
			cookieSRGBLUT[sc.pixels[off+2]],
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

// buildPointCookie prepares l's cubemap cookie. A projector whose size is not a single-image cubemap layout keeps no pixels and evaluates to (1, 1, 1), as [render3d.EvaluatePointCookie] does.
func buildPointCookie(l *StaticLight, stripCache map[image.Image]render3d.PixelBuffer) *spotCookie {
	sc := &spotCookie{point: true, pos: l.Position, invRot: pointCookieInvRot(l.Rotation)}
	comparable := reflect.ValueOf(l.Projector).Comparable()
	buf, cached := render3d.PixelBuffer{}, false
	if comparable {
		buf, cached = stripCache[l.Projector]
	}
	if !cached {
		cm, err := render3d.CubemapFromPointCookieImage(l.Projector, true)
		if err != nil {
			return sc
		}
		strip, err := render3d.PointCookieStripFromCubemap(cm)
		if err != nil {
			return sc
		}
		buf, err = render3d.PixelBufferFromImage(strip)
		if err != nil {
			return sc
		}
		if comparable {
			stripCache[l.Projector] = buf
		}
	}
	if buf.Height > 0 && buf.Width == buf.Height*6 && len(buf.Pixels) >= buf.Width*buf.Height*4 {
		sc.w = buf.Width
		sc.h = buf.Height
		sc.pixels = buf.Pixels
	}
	return sc
}

// pointCookieInvRot returns the unit inverse of rot in float64 precision, or identity when rot is zero, non-finite or degenerate, matching render3d's point cookie orientation.
func pointCookieInvRot(rot math3d.Quat) math3d.Quat {
	lsq := float64(rot.X)*float64(rot.X) + float64(rot.Y)*float64(rot.Y) + float64(rot.Z)*float64(rot.Z) + float64(rot.W)*float64(rot.W)
	if math.IsNaN(lsq) || math.IsInf(lsq, 0) || lsq <= 1e-12 {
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

// evalPoint returns the linear RGB factor a point light's cubemap cookie projects onto worldPos, matching [render3d.EvaluatePointCookie]: (1, 1, 1) at the light's position or without CPU pixels, otherwise a bilinear sample clamped inside the face the light-local direction selects.
func (sc *spotCookie) evalPoint(worldPos math3d.Vec3) math3d.Vec3 {
	fromLight := worldPos.Sub(sc.pos)
	distSq := fromLight.LenSq()
	if !isFinite32(distSq) || distSq <= 1e-12 || len(sc.pixels) == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	worldDir := fromLight.Scale(float32(1.0 / math.Sqrt(float64(distSq))))
	face, u, v := render3d.CubeDirectionToFaceUV(sc.invRot.RotateVec3(worldDir))
	faceSize := sc.h
	fx := float64(math3d.Clamp(u, 0, 1))*float64(faceSize) - 0.5
	fy := float64(math3d.Clamp(v, 0, 1))*float64(faceSize) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := min(max(x0+1, 0), faceSize-1)
	y1 := min(max(y0+1, 0), faceSize-1)
	x0 = min(max(x0, 0), faceSize-1)
	y0 = min(max(y0, 0), faceSize-1)
	ox := int(face) * faceSize
	read := func(x, y int) [3]float64 {
		off := (y*sc.w + ox + x) * 4
		return [3]float64{
			cookieSRGBLUT[sc.pixels[off+0]],
			cookieSRGBLUT[sc.pixels[off+1]],
			cookieSRGBLUT[sc.pixels[off+2]],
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

func (rt *rayTracer) evalSpotCookie(lightIdx int, worldPos math3d.Vec3) (math3d.Vec3, bool) {
	if lightIdx < 0 || lightIdx >= len(rt.spotCookies) {
		return math3d.Vec3{}, false
	}
	sc := rt.spotCookies[lightIdx]
	if sc == nil {
		return math3d.Vec3{}, false
	}
	return sc.eval(worldPos), true
}

// decodeProjectorImage returns the base-level CPU image of a scenemodel light's projector
// texture, decoding a KTX2 container through cache when needed.
func decodeProjectorImage(t *scenemodel.Texture, cache map[*scenemodel.Texture]image.Image) (image.Image, error) {
	if t == nil {
		return nil, nil
	}
	if !isNilImage(t.Image) {
		return t.Image, nil
	}
	if t.KTX2 == nil || len(t.KTX2.Bytes) == 0 {
		return nil, nil
	}
	if cache != nil {
		if img, ok := cache[t]; ok {
			return img, nil
		}
	}
	dec, err := ktx2.DecodeRGBA(t.KTX2.Bytes, 0)
	if err != nil {
		return nil, fmt.Errorf("decode KTX2: %w", err)
	}
	if cache != nil {
		cache[t] = dec
	}
	return dec, nil
}
