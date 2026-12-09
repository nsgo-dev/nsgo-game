package lightbake

import (
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
)

// rgbaTexture is a decoded image RenderCamera samples bilinearly with repeat wrapping: linear channels, or sRGB color channels converted to linear light, with straight (unpremultiplied) alpha.
type rgbaTexture struct {
	w, h int
	pix  []math3d.Vec4
}

// decodeRGBATexture decodes img into an rgbaTexture, converting red, green and blue from sRGB when srgb is set; it returns nil for a nil or empty image.
func decodeRGBATexture(img image.Image, srgb bool) *rgbaTexture {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	ensureSRGB8LUT()
	ch := func(v uint8) float32 {
		if srgb {
			return srgb8ToLinearLUT[v]
		}
		return float32(v) / 255
	}
	pix := make([]math3d.Vec4, w*h)
	for y := range h {
		for x := range w {
			var c color.NRGBA
			switch src := img.(type) {
			case *image.NRGBA:
				off := src.PixOffset(b.Min.X+x, b.Min.Y+y)
				c = color.NRGBA{R: src.Pix[off], G: src.Pix[off+1], B: src.Pix[off+2], A: src.Pix[off+3]}
			default:
				c = color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			}
			pix[y*w+x] = math3d.Vec4{X: ch(c.R), Y: ch(c.G), Z: ch(c.B), W: float32(c.A) / 255}
		}
	}
	return &rgbaTexture{w: w, h: h, pix: pix}
}

// sample returns the bilinear filtered texel at uv, wrapping in both directions, with texel centers at half-integer coordinates as GPU samplers place them.
func (t *rgbaTexture) sample(uv math3d.Vec2) math3d.Vec4 {
	fx := float64(uv.X)*float64(t.w) - 0.5
	fy := float64(uv.Y)*float64(t.h) - 0.5
	if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fy) || math.IsInf(fy, 0) {
		return t.pix[0]
	}
	x0f, y0f := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0f), float32(fy-y0f)
	wrap := func(i float64, n int) int {
		m := int(math.Mod(i, float64(n)))
		if m < 0 {
			m += n
		}
		return m
	}
	x0, y0 := wrap(x0f, t.w), wrap(y0f, t.h)
	x1, y1 := (x0+1)%t.w, (y0+1)%t.h
	c00, c10 := t.pix[y0*t.w+x0], t.pix[y0*t.w+x1]
	c01, c11 := t.pix[y1*t.w+x0], t.pix[y1*t.w+x1]
	lerp := func(a, b math3d.Vec4, s float32) math3d.Vec4 {
		return math3d.Vec4{X: a.X + (b.X-a.X)*s, Y: a.Y + (b.Y-a.Y)*s, Z: a.Z + (b.Z-a.Z)*s, W: a.W + (b.W-a.W)*s}
	}
	return lerp(lerp(c00, c10, tx), lerp(c01, c11, tx), ty)
}

// cameraMaps are a material's textures beyond the base color as RenderCamera samples them, and its alpha handling.
type cameraMaps struct {
	uv                                    render3d.UVTransform
	base, mr, normal, emissive, occl      *rgbaTexture
	normalScale, occlusionStrength        float32
	alphaMode                             render3d.AlphaMode
	alpha, alphaCutoff                    float32
	hasTextures, hasAlpha, flipsU, flipsV bool
}

// newCameraMaps decodes m's textures, sharing decoded images through cache, and reports nil when m has neither textures beyond the base color, a UV transform nor alpha, so such a material renders as it did before they were modeled.
func newCameraMaps(m *Material, cache map[cameraTexKey]*rgbaTexture) *cameraMaps {
	decode := func(img image.Image, srgb bool) *rgbaTexture {
		if img == nil {
			return nil
		}
		k := cameraTexKey{img: img, srgb: srgb}
		t, ok := cache[k]
		if !ok {
			t = decodeRGBATexture(img, srgb)
			cache[k] = t
		}
		return t
	}
	uv := m.UVTransform.Normalized()
	cm := &cameraMaps{
		uv:                uv,
		mr:                decode(m.MetallicRoughnessTexture, false),
		emissive:          decode(m.EmissiveTexture, true),
		alphaMode:         m.AlphaMode,
		alpha:             m.Alpha,
		alphaCutoff:       m.AlphaCutoff,
		normalScale:       m.NormalScale,
		occlusionStrength: math3d.Clamp(m.OcclusionStrength, 0, 1),
		flipsU:            uv.Scale[0] < 0,
		flipsV:            uv.Scale[1] < 0,
	}
	if m.NormalScale != 0 && isFinite32(m.NormalScale) {
		cm.normal = decode(m.NormalTexture, false)
	}
	if cm.occlusionStrength > 0 {
		cm.occl = decode(m.OcclusionTexture, false)
	}
	cm.hasAlpha = m.AlphaMode == render3d.AlphaMask || m.AlphaMode == render3d.AlphaBlend
	if cm.hasAlpha && m.BaseColorTexture != nil {
		cm.base = decode(m.BaseColorTexture, true)
	}
	cm.hasTextures = cm.mr != nil || cm.emissive != nil || cm.normal != nil || cm.occl != nil || uv != render3d.IdentityUVTransform()
	if !cm.hasTextures && !cm.hasAlpha {
		return nil
	}
	return cm
}

type cameraTexKey struct {
	img  image.Image
	srgb bool
}

// texUV returns uv0 after the material's UV transform.
func (cm *cameraMaps) texUV(uv0 math3d.Vec2) math3d.Vec2 {
	return math3d.Vec2{X: uv0.X*cm.uv.Scale[0] + cm.uv.Offset[0], Y: uv0.Y*cm.uv.Scale[1] + cm.uv.Offset[1]}
}

// opacity returns the base color alpha at uv0 (already transformed by texUV).
func (cm *cameraMaps) opacity(uv math3d.Vec2) float32 {
	a := cm.alpha
	if cm.base != nil {
		a *= cm.base.sample(uv).W
	}
	return a
}

// passes reports whether a ray crosses a surface of this material at uv0 without hitting it: below the cutoff for a masked material, or with probability 1 - alpha, decided by hash, for a blended one.
func (cm *cameraMaps) passes(uv0 math3d.Vec2, hash float32) bool {
	a := cm.opacity(cm.texUV(uv0))
	if cm.alphaMode == render3d.AlphaMask {
		return a < cm.alphaCutoff
	}
	return hash >= a
}

// alphaTester decides for the BVH whether a ray passes through an alpha-masked or blended triangle at a hit.
type alphaTester struct {
	maps []*cameraMaps // per material; nil entries are opaque
}

// passes reports whether ray goes through triangle t at barycentrics (u, v).
func (at *alphaTester) passes(t *bvhTriangle, ray Ray, u, v float32) bool {
	cm := at.maps[t.matIdx]
	w := 1 - u - v
	uv0 := math3d.Vec2{X: t.uv0.X*w + t.uv1.X*u + t.uv2.X*v, Y: t.uv0.Y*w + t.uv1.Y*u + t.uv2.Y*v}
	return cm.passes(uv0, rayTriangleHash(ray, t.origIdx))
}

// rayTriangleHash returns a uniform number in [0, 1) that depends only on ray and the triangle index, so stochastic transparency draws nothing from the path's random sequence and is the same for any worker count, while each triangle along a ray gets an independent draw.
func rayTriangleHash(ray Ray, tri int) float32 {
	h := splitMix64(uint64(math.Float32bits(ray.Origin.X)) | uint64(math.Float32bits(ray.Origin.Y))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(ray.Origin.Z)) ^ uint64(math.Float32bits(ray.Dir.X))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(ray.Dir.Y)) ^ uint64(math.Float32bits(ray.Dir.Z))<<32)
	h = splitMix64(h ^ uint64(tri))
	return float32(h>>40) / (1 << 24)
}

// worldTangents returns the world-space tangents of corners tri of m, which must have a tangent per position, with the handedness the rasterizer gives them: W negated when world mirrors and per flipped UV axis, xyz negated when U flips.
func worldTangents(m *render3d.Mesh, world math3d.Mat4, flipU, flipV bool, tri [3]uint32) [3]math3d.Vec4 {
	sign := float32(1)
	if world.Mat3().Det() < 0 {
		sign = -sign
	}
	uSign := float32(1)
	if flipU {
		uSign = -1
		sign = -sign
	}
	if flipV {
		sign = -sign
	}
	var out [3]math3d.Vec4
	for k, i := range tri {
		t := m.Tangents[i]
		d := world.TransformDir(math3d.Vec3{X: t.X * uSign, Y: t.Y * uSign, Z: t.Z * uSign})
		out[k] = math3d.Vec4{X: d.X, Y: d.Y, Z: d.Z, W: t.W * sign}
	}
	return out
}

// perturbNormal returns the shading normal n bent by the normal map at uv (already transformed by texUV) with the interpolated world tangent tan, as the rasterizer's normal-mapped shader does: the tangent made orthogonal to the unflipped normal, the bitangent cross(n, t) times tan.W, and for a back face hit of a double-sided surface (flipped) all three negated. It returns n unchanged when the tangent is degenerate.
func (cm *cameraMaps) perturbNormal(n math3d.Vec3, flipped bool, tan math3d.Vec4, uv math3d.Vec2) math3d.Vec3 {
	n0 := n
	if flipped {
		n0 = n.Scale(-1)
	}
	t := math3d.Vec3{X: tan.X, Y: tan.Y, Z: tan.Z}
	t = t.Sub(n0.Scale(n0.Dot(t)))
	if t.LenSq() <= 1e-12 {
		return n
	}
	t = t.Norm()
	b := n0.Cross(t)
	if tan.W < 0 {
		b = b.Scale(-1)
	}
	if flipped {
		t, b = t.Scale(-1), b.Scale(-1)
	}
	s := cm.normal.sample(uv)
	x := (s.X*2 - 1) * cm.normalScale
	y := (s.Y*2 - 1) * cm.normalScale
	z := s.Z*2 - 1
	p := t.Scale(x).Add(b.Scale(y)).Add(n.Scale(z))
	if p.LenSq() <= 1e-12 {
		return n
	}
	return p.Norm()
}

// mapsFor returns material matIdx's camera maps, or nil when it has none or the tracer is baking.
func (rt *rayTracer) mapsFor(matIdx int) *cameraMaps {
	if matIdx < len(rt.maps) {
		return rt.maps[matIdx]
	}
	return nil
}

// emission returns material matIdx's emitted radiance at uv0: Emissive times its emissive texture.
func (rt *rayTracer) emission(matIdx int, uv0 math3d.Vec2) math3d.Vec3 {
	e := rt.materials[matIdx].Emissive
	if cm := rt.mapsFor(matIdx); cm != nil && cm.emissive != nil {
		c := cm.emissive.sample(cm.texUV(uv0))
		e = math3d.Vec3{X: e.X * c.X, Y: e.Y * c.Y, Z: e.Z * c.Z}
	}
	return e
}

// shadingPoint is what a camera path vertex reads from its material's textures.
type shadingPoint struct {
	n                   math3d.Vec3 // shading normal, normal map applied
	base                math3d.Vec3
	metallic, roughness float32
	occlusion           float32
}

// shade returns the textured shading inputs of hit, whose interpolated normal facing the viewer is n, on the triangle tri the ray r reached.
func (rt *rayTracer) shade(hit *Hit, tri *bvhTriangle, r Ray, n math3d.Vec3) shadingPoint {
	mat := &rt.materials[hit.MatIdx]
	sp := shadingPoint{n: n, metallic: mat.Metallic, roughness: mat.Roughness, occlusion: 1}
	cm := rt.mapsFor(hit.MatIdx)
	if cm == nil || !cm.hasTextures {
		sp.base = rt.baseColor(hit.MatIdx, hit.UV0)
		return sp
	}
	uv := cm.texUV(hit.UV0)
	sp.base = rt.baseColor(hit.MatIdx, uv)
	if cm.mr != nil {
		s := cm.mr.sample(uv)
		sp.roughness *= s.Y
		sp.metallic *= s.Z
	}
	if cm.occl != nil {
		sp.occlusion = 1 + cm.occlusionStrength*(cm.occl.sample(uv).X-1)
	}
	if cm.normal != nil && hit.TriIdx < len(rt.tangents) {
		ts := &rt.tangents[hit.TriIdx]
		w := 1 - hit.U - hit.V
		tan := math3d.Vec4{
			X: ts[0].X*w + ts[1].X*hit.U + ts[2].X*hit.V,
			Y: ts[0].Y*w + ts[1].Y*hit.U + ts[2].Y*hit.V,
			Z: ts[0].Z*w + ts[1].Z*hit.U + ts[2].Z*hit.V,
			W: ts[0].W,
		}
		flipped := tri.doubleSided && tri.faceNormal.Dot(r.Dir) > 0
		if p := cm.perturbNormal(hit.Normal, flipped, tan, uv); p.Dot(r.Dir) < 0 {
			sp.n = p
		}
	}
	return sp
}
