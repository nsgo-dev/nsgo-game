package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidSurfaceMaps is wrapped by validation and lifecycle errors returned
// by [SurfaceMapRenderer] and surface-map helpers.
var ErrInvalidSurfaceMaps = errors.New("render3d: invalid surface maps")

const (
	// SurfaceMapUniformSize is the byte size of the 16-byte-aligned uniform block
	// consumed by [SurfaceMapWGSL] and [SurfaceMapRenderer] (640 bytes = 40 vec4s).
	SurfaceMapUniformSize = 640

	// SurfaceMapSlotCount is the number of per-slot UV transforms packed into
	// [SurfaceMapUniforms]: BaseColor, MetallicRoughness, Normal, Occlusion,
	// Emissive, Alpha, Bump, Displacement, Detail, and FlowMap.
	SurfaceMapSlotCount = 10

	// SurfaceMapMaterialGroup is the bind group index for the dynamic uniform
	// block and the five core glTF PBR texture/sampler pairs in [SurfaceMapRenderer].
	SurfaceMapMaterialGroup = 1

	// SurfaceMapExtraGroup is the bind group index for active extended surface
	// maps (AlphaMap, BumpMap, DisplacementMap, Detail, FlowMap, EnvMap) in
	// [SurfaceMapRenderer], bound only when at least one extended flag is active.
	SurfaceMapExtraGroup = 2

	surfaceMapResourceOwner      = "surface_maps"
	surfaceMapDefaultRingCap     = 32
	surfaceMapMaxUnframedRingCap = 1024
	surfaceMapMaxUnframedRetired = 8
	surfaceMapMaxWGSLBytes       = 65536
)

// Canonical slot indices inside [SurfaceMapUniforms].uv_rows (2 vec4s per slot).
const (
	surfaceSlotBaseColor         = 0
	surfaceSlotMetallicRoughness = 1
	surfaceSlotNormal            = 2
	surfaceSlotOcclusion         = 3
	surfaceSlotEmissive          = 4
	surfaceSlotAlpha             = 5
	surfaceSlotBump              = 6
	surfaceSlotDisplacement      = 7
	surfaceSlotDetail            = 8
	surfaceSlotFlowMap           = 9
)

// TransformUV applies t to uv in glTF 2.0 KHR_texture_transform order around
// [UVTransform.Center]: T(Offset) * T(Center) * R(Rotation) * S(Scale) * T(-Center).
// It is an explicit alias for [UVTransform.Apply].
func (t UVTransform) TransformUV(uv math3d.Vec2) math3d.Vec2 {
	return t.Apply(uv)
}

// Affine2x3 packs t.Normalized() into a 2x3 row-major affine matrix
// [m00, m01, m02, m10, m11, m12] matching glTF 2.0 KHR_texture_transform around
// Center:
//
//	u' = m00*u + m01*v + m02
//	v' = m10*u + m11*v + m12
//
// where R(Rotation) rotates counter-clockwise in top-left UV space (+U right, +V down).
func (t UVTransform) Affine2x3() [6]float32 {
	n := t.Normalized()
	sx, sy := n.Scale[0], n.Scale[1]
	cx, cy := n.Center.X, n.Center.Y
	ox, oy := n.Offset[0], n.Offset[1]
	s, c := math.Sincos(float64(n.Rotation))
	sf, cf := float32(s), float32(c)

	m00 := cf * sx
	m01 := sf * sy
	m02 := -m00*cx - m01*cy + cx + ox

	m10 := -sf * sx
	m11 := cf * sy
	m12 := -m10*cx - m11*cy + cy + oy
	return [6]float32{m00, m01, m02, m10, m11, m12}
}

// withoutCenter returns t normalized and with finite components, turning and scaling about the origin instead of Center while mapping every coordinate where t does.
func (t UVTransform) withoutCenter() UVTransform {
	t = t.Sanitized().Normalized()
	if t.Center != (math3d.Vec2{}) {
		a := t.Affine2x3()
		t.Offset, t.Center = [2]float32{a[2], a[5]}, math3d.Vec2{}
	}
	return t
}

// Matrix3 returns the column-major 3x3 homogeneous matrix equivalent to
// [UVTransform.Affine2x3], matching [gltf.TextureTransform.Matrix] when Center is zero.
func (t UVTransform) Matrix3() math3d.Mat3 {
	m := t.Affine2x3()
	return math3d.Mat3{
		m[0], m[3], 0,
		m[1], m[4], 0,
		m[2], m[5], 1,
	}
}

// IsIdentity reports whether t leaves all UV coordinates unchanged.
func (t UVTransform) IsIdentity() bool {
	n := t.Normalized()
	return n.Scale == [2]float32{1, 1} && n.Offset == [2]float32{0, 0} && n.Rotation == 0
}

// Sanitized returns a copy of t with any non-finite scale replaced by 1 and any
// non-finite offset, rotation, or center component replaced by 0.
func (t UVTransform) Sanitized() UVTransform {
	for i := range t.Scale {
		if !finite(t.Scale[i]) {
			t.Scale[i] = 1
		}
	}
	for i := range t.Offset {
		if !finite(t.Offset[i]) {
			t.Offset[i] = 0
		}
	}
	if !finite(t.Rotation) {
		t.Rotation = 0
	}
	if !finite(t.Center.X) {
		t.Center.X = 0
	}
	if !finite(t.Center.Y) {
		t.Center.Y = 0
	}
	return t
}

// UVTransformFromGLTF converts a glTF KHR_texture_transform into a [UVTransform].
// A nil transform returns the zero (identity) [UVTransform].
func UVTransformFromGLTF(t *gltf.TextureTransform) UVTransform {
	if t == nil {
		return UVTransform{}
	}
	return UVTransform{
		Scale:    t.Scale,
		Offset:   t.Offset,
		Rotation: t.Rotation,
	}.Sanitized()
}

// EnvMapRotationY returns a unit quaternion rotating an environment cubemap
// lookup direction around the world +Y axis by radians.
func EnvMapRotationY(radians float32) math3d.Quat {
	if !finite(radians) || radians == 0 {
		return math3d.QuatIdentity()
	}
	return math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, radians)
}

// TextureUV configures the UV channel (0 = TEXCOORD_0, 1 = TEXCOORD_1) and
// affine [UVTransform] for a single material texture slot. The zero value
// samples TEXCOORD_0 with the identity transform.
type TextureUV struct {
	Transform UVTransform
	UVSet     uint8
}

// Validate checks that UVSet is 0 or 1 and that Transform components are finite.
// Errors wrap [ErrInvalidMaterial].
func (u TextureUV) Validate() error {
	if u.UVSet > 1 {
		return fmt.Errorf("%w: UVSet %d out of supported range [0, 1]", ErrInvalidMaterial, u.UVSet)
	}
	if err := u.Transform.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMaterial, err)
	}
	return nil
}

// IsIdentity reports whether u selects TEXCOORD_0 with an identity transform.
func (u TextureUV) IsIdentity() bool {
	return u.UVSet == 0 && u.Transform.IsIdentity()
}

// Sanitized returns a copy of u with UVSet clamped to [0, 1] and Transform sanitized.
func (u TextureUV) Sanitized() TextureUV {
	if u.UVSet > 1 {
		u.UVSet = 1
	}
	u.Transform = u.Transform.Sanitized()
	return u
}

// Apply selects uv0 (UVSet == 0) or uv1 (UVSet == 1) and applies u.Transform.
func (u TextureUV) Apply(uv0, uv1 math3d.Vec2) math3d.Vec2 {
	uv := uv0
	if u.UVSet == 1 {
		uv = uv1
	}
	return u.Transform.Apply(uv)
}

// EncodeRows packs u into 32 little-endian bytes (two vec4<f32> rows):
//
//	row0 = [m00, m01, m02, float32(UVSet)]
//	row1 = [m10, m11, m12, mirror]
//
// mirror is 1 when the transform's U scale is negative, plus 2 when its V scale is, which the matrix alone does not tell from a half turn.
func (u TextureUV) EncodeRows(dst []byte) []byte {
	s := u.Sanitized()
	m := s.Transform.Affine2x3()
	putF32 := func(off int, v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	putF32(0, m[0])
	putF32(4, m[1])
	putF32(8, m[2])
	putF32(12, float32(s.UVSet))
	putF32(16, m[3])
	putF32(20, m[4])
	putF32(24, m[5])
	var mirror float32
	scale := s.Transform.Normalized().Scale
	if scale[0] < 0 {
		mirror++
	}
	if scale[1] < 0 {
		mirror += 2
	}
	putF32(28, mirror)
	return dst[:32]
}

// MaterialSlotUVs holds per-slot [TextureUV] settings (UV channel 0/1 and affine
// [UVTransform]) for every core and extended surface-map texture slot on [Material].
type MaterialSlotUVs struct {
	BaseColor         TextureUV
	MetallicRoughness TextureUV
	Normal            TextureUV
	Occlusion         TextureUV
	Emissive          TextureUV
	Alpha             TextureUV
	Bump              TextureUV
	Displacement      TextureUV
	Detail            TextureUV
	FlowMap           TextureUV
}

func (s MaterialSlotUVs) allSlots() [SurfaceMapSlotCount]TextureUV {
	return [SurfaceMapSlotCount]TextureUV{
		surfaceSlotBaseColor:         s.BaseColor,
		surfaceSlotMetallicRoughness: s.MetallicRoughness,
		surfaceSlotNormal:            s.Normal,
		surfaceSlotOcclusion:         s.Occlusion,
		surfaceSlotEmissive:          s.Emissive,
		surfaceSlotAlpha:             s.Alpha,
		surfaceSlotBump:              s.Bump,
		surfaceSlotDisplacement:      s.Displacement,
		surfaceSlotDetail:            s.Detail,
		surfaceSlotFlowMap:           s.FlowMap,
	}
}

// Validate checks every slot in s. Errors wrap [ErrInvalidMaterial].
func (s MaterialSlotUVs) Validate() error {
	names := [SurfaceMapSlotCount]string{
		"BaseColor", "MetallicRoughness", "Normal", "Occlusion", "Emissive",
		"Alpha", "Bump", "Displacement", "Detail", "FlowMap",
	}
	for i, slot := range s.allSlots() {
		if err := slot.Validate(); err != nil {
			return fmt.Errorf("%w: SlotUVs.%s: %v", ErrInvalidMaterial, names[i], err)
		}
	}
	return nil
}

// UsesUV2 reports whether any slot in s selects TEXCOORD_1 (UVSet == 1).
func (s MaterialSlotUVs) UsesUV2() bool {
	for _, slot := range s.allSlots() {
		if slot.UVSet == 1 {
			return true
		}
	}
	return false
}

// HasAnyTransformOrUV2 reports whether any slot in s specifies a non-identity
// UVTransform or selects TEXCOORD_1.
func (s MaterialSlotUVs) HasAnyTransformOrUV2() bool {
	for _, slot := range s.allSlots() {
		if !slot.IsIdentity() {
			return true
		}
	}
	return false
}

// Sanitized returns a copy of s with every slot sanitized.
func (s MaterialSlotUVs) Sanitized() MaterialSlotUVs {
	s.BaseColor = s.BaseColor.Sanitized()
	s.MetallicRoughness = s.MetallicRoughness.Sanitized()
	s.Normal = s.Normal.Sanitized()
	s.Occlusion = s.Occlusion.Sanitized()
	s.Emissive = s.Emissive.Sanitized()
	s.Alpha = s.Alpha.Sanitized()
	s.Bump = s.Bump.Sanitized()
	s.Displacement = s.Displacement.Sanitized()
	s.Detail = s.Detail.Sanitized()
	s.FlowMap = s.FlowMap.Sanitized()
	return s
}

func (m Material) validateSurfaceMaps() error {
	if err := m.SlotUVs.Validate(); err != nil {
		return err
	}
	if err := validFeatureHandles(m.AlphaMap, m.AlphaMapSampler, "alpha map"); err != nil {
		return err
	}
	if err := validFeatureHandles(m.BumpMap, m.BumpMapSampler, "bump map"); err != nil {
		return err
	}
	if !finite(m.BumpScale) {
		return fmt.Errorf("%w: BumpScale = %v must be finite", ErrInvalidMaterial, m.BumpScale)
	}
	if err := validFeatureHandles(m.DisplacementMap, m.DisplacementMapSampler, "displacement map"); err != nil {
		return err
	}
	if !finite(m.DisplacementScale) {
		return fmt.Errorf("%w: DisplacementScale = %v must be finite", ErrInvalidMaterial, m.DisplacementScale)
	}
	if !finite(m.DisplacementBias) {
		return fmt.Errorf("%w: DisplacementBias = %v must be finite", ErrInvalidMaterial, m.DisplacementBias)
	}
	if !finite(m.DetailNormalScale) {
		return fmt.Errorf("%w: DetailNormalScale = %v must be finite", ErrInvalidMaterial, m.DetailNormalScale)
	}
	if m.Features.Detail != nil && m.Features.Detail.UVSet > 1 {
		return fmt.Errorf("%w: Detail.UVSet %d out of supported range [0, 1]", ErrInvalidMaterial, m.Features.Detail.UVSet)
	}
	if m.EnvMap != nil && !m.EnvMap.Valid() {
		return fmt.Errorf("%w: EnvMap is not valid", ErrInvalidMaterial)
	}
	if !finite(m.EnvMapIntensity) || m.EnvMapIntensity < 0 {
		return fmt.Errorf("%w: EnvMapIntensity = %v must be finite and >= 0", ErrInvalidMaterial, m.EnvMapIntensity)
	}
	if !finite(m.EnvMapRotation.X) || !finite(m.EnvMapRotation.Y) || !finite(m.EnvMapRotation.Z) || !finite(m.EnvMapRotation.W) {
		return fmt.Errorf("%w: EnvMapRotation must be finite", ErrInvalidMaterial)
	}
	return nil
}

// EffectiveDetailUVSet returns the UV channel (0 or 1) used by Detail maps,
// preferring SlotUVs.Detail.UVSet when set and falling back to Features.Detail.UVSet.
func (m Material) EffectiveDetailUVSet() uint8 {
	if m.SlotUVs.Detail.UVSet != 0 {
		if m.SlotUVs.Detail.UVSet > 1 {
			return 1
		}
		return m.SlotUVs.Detail.UVSet
	}
	if m.Features.Detail != nil && m.Features.Detail.UVSet != 0 {
		if m.Features.Detail.UVSet > 1 {
			return 1
		}
		return m.Features.Detail.UVSet
	}
	return 0
}

// EffectiveDetailNormalScale returns DetailNormalScale, defaulting to 1.0 when zero.
func (m Material) EffectiveDetailNormalScale() float32 {
	if !finite(m.DetailNormalScale) || m.DetailNormalScale == 0 {
		return 1
	}
	return m.DetailNormalScale
}

// EffectiveEnvMapIntensity returns EnvMapIntensity, defaulting to 1.0 when zero and EnvMap != nil.
func (m Material) EffectiveEnvMapIntensity() float32 {
	if m.EnvMap == nil {
		return 0
	}
	if !finite(m.EnvMapIntensity) || m.EnvMapIntensity <= 0 {
		return 1
	}
	return m.EnvMapIntensity
}

// EffectiveEnvMapRotation returns the normalized [Material.EnvMapRotation] quaternion,
// defaulting to [math3d.QuatIdentity] when zero or degenerate.
func (m Material) EffectiveEnvMapRotation() math3d.Quat {
	return SanitizeEnvMapRotation(m.EnvMapRotation)
}

// SanitizeEnvMapRotation normalizes q, returning [math3d.QuatIdentity] when q is
// zero, non-finite, or degenerate.
func SanitizeEnvMapRotation(q math3d.Quat) math3d.Quat {
	if !finite(q.X) || !finite(q.Y) || !finite(q.Z) || !finite(q.W) {
		return math3d.QuatIdentity()
	}
	lenSq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if lenSq <= 1e-12 {
		return math3d.QuatIdentity()
	}
	return q.Norm()
}

// UsesSurfaceMaps reports whether m enables any per-slot UV transform/UV2 channel,
// AlphaMap, BumpMap, DisplacementMap, DetailFeature maps, AnisotropyFeature.FlowMap,
// or per-material EnvMap override.
func (m Material) UsesSurfaceMaps() bool {
	if m.SlotUVs.HasAnyTransformOrUV2() {
		return true
	}
	if m.AlphaMap != nil {
		return true
	}
	if m.BumpMap != nil && finite(m.BumpScale) && m.BumpScale != 0 {
		return true
	}
	if m.DisplacementMap != nil {
		return true
	}
	if m.Features.Detail != nil && (m.Features.Detail.Albedo != nil || m.Features.Detail.Normal != nil || m.Features.Detail.Mask != nil) {
		return true
	}
	if m.Features.Anisotropy != nil && m.Features.Anisotropy.FlowMap != nil {
		return true
	}
	if m.EnvMap != nil {
		return true
	}
	return false
}

// --- Pure-Go Reference Math Helpers (shared by CPU evaluator and tests) ---

// DisplaceVertex shifts localPos along normalized localNormal by
// heightSample*scale + bias. Zero or non-finite normals leave localPos unchanged.
func DisplaceVertex(localPos, localNormal math3d.Vec3, heightSample, scale, bias float32) math3d.Vec3 {
	if !finite(heightSample) || !finite(scale) || !finite(bias) {
		return localPos
	}
	len2 := localNormal.LenSq()
	if len2 <= 1e-12 || !finite(len2) {
		return localPos
	}
	n := localNormal.Scale(1 / float32(math.Sqrt(float64(len2))))
	return localPos.Add(n.Scale(heightSample*scale + bias))
}

// PerturbBumpNormal perturbs geomN using Morten Mikkelsen's unparametrized
// surface-gradient bump mapping from screen-space position derivatives (dp1, dp2)
// and height derivatives (dhdx, dhdy), scaled by bumpScale. Zero/degenerate
// derivatives safely return geomN without NaN.
func PerturbBumpNormal(geomN, dp1, dp2 math3d.Vec3, dhdx, dhdy, bumpScale float32) math3d.Vec3 {
	if !finite(bumpScale) || math.Abs(float64(bumpScale)) <= 1e-8 {
		return geomN
	}
	if !finite(dhdx) || !finite(dhdy) {
		return geomN
	}
	vR1 := dp2.Cross(geomN)
	vR2 := geomN.Cross(dp1)
	fDet := dp1.Dot(vR1)
	if !finite(fDet) || math.Abs(float64(fDet)) <= 1e-10 {
		return geomN
	}
	sign := float32(1)
	if fDet < 0 {
		sign = -1
	}
	absDet := fDet * sign
	surfGrad := vR1.Scale(dhdx).Add(vR2.Scale(dhdy)).Scale(sign)
	cand := geomN.Scale(absDet).Sub(surfGrad.Scale(bumpScale))
	len2 := cand.LenSq()
	if !finite(len2) || len2 <= 1e-12 {
		return geomN
	}
	return cand.Scale(1 / float32(math.Sqrt(float64(len2))))
}

func clampFiniteF32(v, lo, hi float32) float32 {
	if !finite(v) {
		return lo
	}
	return clampF32(v, lo, hi)
}

func safeNormVec3(v, fallback math3d.Vec3) math3d.Vec3 {
	if !finite(v.X) || !finite(v.Y) || !finite(v.Z) {
		return fallback
	}
	len2 := v.LenSq()
	if !finite(len2) || len2 <= 1e-12 {
		return fallback
	}
	return v.Scale(1 / float32(math.Sqrt(float64(len2))))
}

// BlendDetailAlbedo blends a linear detail albedo color onto base using mode
// and a [0, 1] mask factor.
func BlendDetailAlbedo(base, detail math3d.Vec3, mask float32, mode DetailBlendMode) math3d.Vec3 {
	m := clampFiniteF32(mask, 0, 1)
	if m <= 0 {
		return base
	}
	var blended math3d.Vec3
	switch mode {
	case DetailAdd:
		blended = base.Add(detail)
	case DetailOverlay:
		overlay := func(a, b float32) float32 {
			ac := clampFiniteF32(a, 0, 1)
			bc := clampFiniteF32(b, 0, 1)
			if ac < 0.5 {
				return 2 * ac * bc
			}
			return 1 - 2*(1-ac)*(1-bc)
		}
		blended = math3d.Vec3{
			X: overlay(base.X, detail.X),
			Y: overlay(base.Y, detail.Y),
			Z: overlay(base.Z, detail.Z),
		}
	default: // DetailMultiply
		blended = math3d.Vec3{
			X: base.X * detail.X,
			Y: base.Y * detail.Y,
			Z: base.Z * detail.Z,
		}
	}
	return mixVec3(base, blended, m)
}

// BlendDetailNormalRNM combines two unit tangent-space normals using Reoriented
// Normal Mapping (RNM), matching the GPU shader helper blend_rnm_normals.
func BlendDetailNormalRNM(baseTS, detailTS math3d.Vec3) math3d.Vec3 {
	t := math3d.Vec3{X: baseTS.X, Y: baseTS.Y, Z: baseTS.Z + 1}
	u := math3d.Vec3{X: -detailTS.X, Y: -detailTS.Y, Z: detailTS.Z}
	if t.Z <= 1e-5 {
		return baseTS
	}
	r := t.Scale(t.Dot(u)).Sub(u.Scale(t.Z))
	len2 := r.LenSq()
	if !finite(len2) || len2 <= 1e-12 {
		return baseTS
	}
	return r.Scale(1 / float32(math.Sqrt(float64(len2))))
}

// ApplyFlowMapTangent builds the effective tangent-plane anisotropy direction
// from unit normal n, base tangent baseT, scalar rotation (radians), and an
// optional RG-encoded flow map sample in [0, 1] -> [-1, 1].
func ApplyFlowMapTangent(n, baseT math3d.Vec3, scalarRot float32, flowRG [2]float32, hasFlow bool) math3d.Vec3 {
	t := AnisotropyTangent(n, baseT, scalarRot)
	if !hasFlow {
		return t
	}
	fx := flowRG[0]*2 - 1
	fy := flowRG[1]*2 - 1
	if !finite(fx) || !finite(fy) {
		return t
	}
	len2 := fx*fx + fy*fy
	if len2 <= 1e-6 {
		return t
	}
	invLen := 1 / float32(math.Sqrt(float64(len2)))
	fx *= invLen
	fy *= invLen
	b := n.Cross(t)
	rotT := t.Scale(fx).Add(b.Scale(fy))
	rLen2 := rotT.LenSq()
	if !finite(rLen2) || rLen2 <= 1e-12 {
		return t
	}
	return rotT.Scale(1 / float32(math.Sqrt(float64(rLen2))))
}

// --- CPU Reference Evaluator for Surface Maps ---

// SurfaceMaterialEvalInput extends [MaterialEvalInput] with per-slot UV
// coordinates and samples for AlphaMap, BumpMap, DisplacementMap, DetailFeature,
// AnisotropyFeature.FlowMap, and per-material EnvMap override.
type SurfaceMaterialEvalInput struct {
	MaterialEvalInput

	UV0 math3d.Vec2
	UV1 math3d.Vec2

	AlphaSample    float32
	HasAlphaSample bool

	// Screen-space derivatives for BumpMap evaluation matching GPU PerturbBumpNormal.
	DP1        math3d.Vec3
	DP2        math3d.Vec3
	BumpDHDX   float32
	BumpDHDY   float32
	HasBumpMap bool

	// Vertex displacement evaluation inputs.
	LocalPos              math3d.Vec3
	LocalNormal           math3d.Vec3
	DisplacementSample    float32
	HasDisplacementSample bool

	// DetailFeature samples. DetailMaskSample corresponds to DetailFeature.Mask,
	// which the GPU shader samples at untransformed TEXCOORD_0 (in.uv0).
	DetailAlbedoSample    [3]float32
	HasDetailAlbedoSample bool
	DetailNormalSample    [3]float32
	HasDetailNormalSample bool
	DetailMaskSample      float32
	HasDetailMaskSample   bool

	// AnisotropyFeature.FlowMap sample (RG in [0, 1]).
	FlowSample    [2]float32
	HasFlowSample bool

	// Per-material EnvMap evaluation: either provide EnvCubemap (sampled at
	// rotated reflection and normal directions) or explicit linear samples.
	EnvCubemap        *Cubemap
	EnvSpecularSample [3]float32
	EnvDiffuseSample  [3]float32
	HasEnvSample      bool

	// OutputLinear skips gamma encoding when true (matching LinearOutput or sRGB target).
	OutputLinear bool
	// TargetSRGB applies Reinhard tone mapping without gamma encoding (hardware encodes sRGB).
	TargetSRGB bool
}

// SurfaceMaterialEvalResult holds the pure-Go CPU reference output of
// [EvaluateSurfaceMaterial], matching [SurfaceMapRenderer] on the GPU.
type SurfaceMaterialEvalResult struct {
	MaterialEvalResult
	// SlotUVs contains the transformed UV coordinates for all 10 texture slots.
	SlotUVs [SurfaceMapSlotCount]math3d.Vec2
	// DisplacedLocalPos is LocalPos after vertex DisplacementMap displacement.
	DisplacedLocalPos math3d.Vec3
	// AnisotropyTangent is the final world-space anisotropy tangent after scalar
	// rotation and FlowMap rotation.
	AnisotropyTangent math3d.Vec3
	// OutputColor is the exact RGBA written to the render target (respecting
	// OutputLinear and TargetSRGB single-gamma rules).
	OutputColor math3d.Vec4
}

// EvaluateSurfaceMaterial evaluates the full surface-map PBR shader model on the
// CPU, matching [SurfaceMapWGSL] and [SurfaceMapRenderer] for CPU-vs-GPU parity tests.
func EvaluateSurfaceMaterial(in SurfaceMaterialEvalInput) SurfaceMaterialEvalResult {
	m := in.Material
	var out SurfaceMaterialEvalResult

	// 1. Evaluate all 10 per-slot transformed UVs.
	slots := m.SlotUVs.Sanitized().allSlots()
	if m.EffectiveDetailUVSet() == 1 && slots[surfaceSlotDetail].UVSet == 0 {
		slots[surfaceSlotDetail].UVSet = 1
	}
	for i, s := range slots {
		out.SlotUVs[i] = s.Apply(in.UV0, in.UV1)
	}

	// 2. Evaluate vertex displacement.
	out.DisplacedLocalPos = in.LocalPos
	if in.HasDisplacementSample || m.DisplacementMap != nil {
		h := in.DisplacementSample
		out.DisplacedLocalPos = DisplaceVertex(in.LocalPos, in.LocalNormal, h, m.DisplacementScale, m.DisplacementBias)
	}

	// 3. Base color, vertex color, Detail albedo, and AlphaMap.
	baseSample := [4]float32{1, 1, 1, 1}
	if in.HasBaseColorSample {
		baseSample = in.BaseColorSample
	}
	vertexColor := [4]float32{1, 1, 1, 1}
	if in.HasVertexColor {
		vertexColor = in.VertexColor
	}
	baseColor := math3d.Vec3{
		X: m.BaseColorFactor[0] * baseSample[0] * vertexColor[0],
		Y: m.BaseColorFactor[1] * baseSample[1] * vertexColor[1],
		Z: m.BaseColorFactor[2] * baseSample[2] * vertexColor[2],
	}
	baseAlpha := m.BaseColorFactor[3] * baseSample[3] * vertexColor[3]
	if in.HasAlphaSample {
		baseAlpha *= clampFiniteF32(in.AlphaSample, 0, 1)
	}
	baseAlpha = clampFiniteF32(baseAlpha, 0, 1)

	if m.AlphaMode == AlphaMask && baseAlpha < m.AlphaCutoff {
		out.Discarded = true
		return out
	}

	detailMask := float32(1)
	if in.HasDetailMaskSample {
		detailMask = clampFiniteF32(in.DetailMaskSample, 0, 1)
	}
	if in.HasDetailAlbedoSample {
		blend := DetailMultiply
		if m.Features.Detail != nil {
			blend = m.Features.Detail.Blend
		}
		detailCol := math3d.Vec3{X: in.DetailAlbedoSample[0], Y: in.DetailAlbedoSample[1], Z: in.DetailAlbedoSample[2]}
		baseColor = BlendDetailAlbedo(baseColor, detailCol, detailMask, blend)
	}

	// 4. Normal mapping + Detail normal RNM + BumpMap surface-gradient perturbation.
	rawGeomN := safeNormVec3(in.Normal, math3d.Vec3{Y: 1})
	tVec, bVec := resolveTangentBasis(rawGeomN, in.Tangent, in.Bitangent)
	geomN := rawGeomN
	if m.DoubleSided && !in.FrontFacing {
		geomN = geomN.Neg()
		tVec = tVec.Neg()
		bVec = bVec.Neg()
	}

	nTS := math3d.Vec3{Z: 1}
	hasTSNormal := false
	if in.HasNormalSample || m.NormalTexture != nil {
		normSample := [3]float32{0.5, 0.5, 1}
		if in.HasNormalSample {
			normSample = in.NormalSample
		}
		nx := (normSample[0]*2 - 1) * m.NormalScale
		ny := (normSample[1]*2 - 1) * m.NormalScale
		nz := normSample[2]*2 - 1
		cand := math3d.Vec3{X: nx, Y: ny, Z: nz}
		if cand.LenSq() > 1e-12 {
			nTS = cand.Norm()
			hasTSNormal = true
		}
	}
	if in.HasDetailNormalSample {
		dScale := m.EffectiveDetailNormalScale() * detailMask
		dnx := (in.DetailNormalSample[0]*2 - 1) * dScale
		dny := (in.DetailNormalSample[1]*2 - 1) * dScale
		dnz := max(in.DetailNormalSample[2]*2-1, float32(1e-4))
		cand := math3d.Vec3{X: dnx, Y: dny, Z: dnz}
		if cand.LenSq() > 1e-12 {
			dnTS := cand.Norm()
			nTS = BlendDetailNormalRNM(nTS, dnTS)
			hasTSNormal = true
		}
	}

	n := geomN
	if hasTSNormal {
		cand := tVec.Scale(nTS.X).Add(bVec.Scale(nTS.Y)).Add(geomN.Scale(nTS.Z))
		if cand.LenSq() > 1e-12 {
			n = cand.Norm()
		}
	}
	if in.HasBumpMap && finite(m.BumpScale) && m.BumpScale != 0 {
		n = PerturbBumpNormal(n, in.DP1, in.DP2, in.BumpDHDX, in.BumpDHDY, m.BumpScale)
	}

	// 5. Metallic, roughness, occlusion, emissive.
	metSample, roughSample := float32(1), float32(1)
	if in.HasMetallicRoughnessSample {
		metSample = in.MetallicSample
		roughSample = in.RoughnessSample
	}
	metallic := clampFiniteF32(m.MetallicFactor*metSample, 0, 1)
	roughness := clampFiniteF32(m.RoughnessFactor*roughSample, minPBRRoughness, 1)

	occSample := float32(1)
	if in.HasOcclusionSample {
		occSample = clampFiniteF32(in.OcclusionSample, 0, 1)
	}
	occStrength := clampFiniteF32(m.OcclusionStrength, 0, 1)
	occlusion := 1*(1-occStrength) + occSample*occStrength

	emissive := math3d.Vec3{X: m.EmissiveFactor[0], Y: m.EmissiveFactor[1], Z: m.EmissiveFactor[2]}
	if in.HasEmissiveSample {
		emissive = math3d.Vec3{
			X: emissive.X * in.EmissiveSample[0],
			Y: emissive.Y * in.EmissiveSample[1],
			Z: emissive.Z * in.EmissiveSample[2],
		}
	}

	// 6. Lighting + Anisotropy + FlowMap.
	light := in.Light
	if light == (MaterialLight{}) {
		light = DefaultMaterialLight()
	}
	lDir := safeNormVec3(light.Direction, DefaultMaterialLight().Direction)
	vDir := safeNormVec3(in.ViewDir, math3d.Vec3{Z: 1})

	var anisoStrength, anisoRotation float32
	if m.Features.Anisotropy != nil {
		anisoStrength = sanitizeAnisoStrength(m.Features.Anisotropy.Strength)
		anisoRotation = sanitizeAnisoRotation(m.Features.Anisotropy.Rotation)
	}
	anisoT := ApplyFlowMapTangent(n, tVec, anisoRotation, in.FlowSample, in.HasFlowSample)
	out.AnisotropyTangent = anisoT

	var direct math3d.Vec3
	if anisoStrength != 0 {
		direct = evalAnisoDirect(n, anisoT, vDir, lDir, light.Color, baseColor, metallic, roughness, anisoStrength)
	} else {
		direct = evalPBRDirectExt(n, vDir, lDir, light.Color, baseColor, metallic, roughness, dielectricF0, 0)
	}

	// 7. Ambient / Per-Material EnvMap override.
	var ambient math3d.Vec3
	if in.EnvCubemap != nil || in.HasEnvSample {
		envRot := m.EffectiveEnvMapRotation()
		envInt := m.EnvMapIntensity
		if !finite(envInt) || envInt <= 0 {
			envInt = 1
		}
		var envSpec, envDiff [3]float32
		if in.HasEnvSample {
			envSpec = in.EnvSpecularSample
			envDiff = in.EnvDiffuseSample
		} else {
			refl := vDir.Neg().Reflect(n)
			specDir := envRot.RotateVec3(refl)
			diffDir := envRot.RotateVec3(n)
			maxLOD := float32(len(in.EnvCubemap.Mips))
			envSpec = in.EnvCubemap.SampleLOD(specDir, roughness*maxLOD)
			envDiff = in.EnvCubemap.SampleLOD(diffDir, maxLOD)
		}
		ndv := max(n.Dot(vDir), float32(1e-4))
		f0 := mixVec3(math3d.Vec3{X: dielectricF0, Y: dielectricF0, Z: dielectricF0}, baseColor, metallic)
		fMax := math3d.Vec3{
			X: max(1-roughness, f0.X),
			Y: max(1-roughness, f0.Y),
			Z: max(1-roughness, f0.Z),
		}
		p5 := pow5F32(1 - ndv)
		fAmb := f0.Add(fMax.Sub(f0).Scale(p5))
		kD := math3d.Vec3{X: (1 - fAmb.X) * (1 - metallic), Y: (1 - fAmb.Y) * (1 - metallic), Z: (1 - fAmb.Z) * (1 - metallic)}
		brdf := EnvBRDFApprox([3]float32{f0.X, f0.Y, f0.Z}, roughness, ndv)
		ambDiff := math3d.Vec3{
			X: kD.X * baseColor.X * envDiff[0],
			Y: kD.Y * baseColor.Y * envDiff[1],
			Z: kD.Z * baseColor.Z * envDiff[2],
		}
		ambSpec := math3d.Vec3{
			X: envSpec[0] * brdf[0],
			Y: envSpec[1] * brdf[1],
			Z: envSpec[2] * brdf[2],
		}
		ambient = ambDiff.Add(ambSpec).Scale(envInt * occlusion)
	} else {
		ambient = evalPBRAmbientExt(n, vDir, light.SkyColor, light.GroundColor, baseColor, metallic, roughness, occlusion, dielectricF0, 0)
	}

	linearRGB := direct.Add(ambient).Add(emissive)
	srgbRGB := evalTonemapSRGB(linearRGB)

	outAlpha := float32(1)
	if m.AlphaMode == AlphaBlend {
		outAlpha = baseAlpha
	}
	var outRGB math3d.Vec3
	switch {
	case in.OutputLinear:
		outRGB = linearRGB
	case in.TargetSRGB:
		outRGB = math3d.Vec3{
			X: max(linearRGB.X, 0) / (max(linearRGB.X, 0) + 1),
			Y: max(linearRGB.Y, 0) / (max(linearRGB.Y, 0) + 1),
			Z: max(linearRGB.Z, 0) / (max(linearRGB.Z, 0) + 1),
		}
	default:
		outRGB = srgbRGB
	}

	out.Linear = math3d.Vec4{X: linearRGB.X, Y: linearRGB.Y, Z: linearRGB.Z, W: outAlpha}
	out.SRGB = math3d.Vec4{X: srgbRGB.X, Y: srgbRGB.Y, Z: srgbRGB.Z, W: outAlpha}
	out.OutputColor = math3d.Vec4{X: outRGB.X, Y: outRGB.Y, Z: outRGB.Z, W: outAlpha}
	out.Normal = n
	out.Metallic = metallic
	out.Roughness = roughness
	return out
}

func evalAnisoDirect(n, tVec, v, l, lightColor, baseColor math3d.Vec3, metallic, roughness, anisoStrength float32) math3d.Vec3 {
	ndl := n.Dot(l)
	ndvRaw := n.Dot(v)
	if ndl <= 0 || ndvRaw <= 0 {
		return math3d.Vec3{}
	}
	ndv := max(ndvRaw, float32(1e-4))
	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 <= 1e-8 {
		return math3d.Vec3{}
	}
	h := hRaw.Scale(1 / float32(math.Sqrt(float64(hLen2))))
	ndh := max(n.Dot(h), float32(0))
	vdh := max(v.Dot(h), float32(0))

	at, ab := anisotropyAlphas(roughness, anisoStrength)
	bVec := n.Cross(tVec)
	tdh := tVec.Dot(h)
	bdh := bVec.Dot(h)
	a2 := at * ab
	fx, fy, fz := ab*tdh, at*bdh, a2*ndh
	fDot := fx*fx + fy*fy + fz*fz
	w2 := a2 / max(fDot, float32(1e-12))
	const pi = float32(math.Pi)
	d := a2 * w2 * w2 / pi

	tdv := tVec.Dot(v)
	bdv := bVec.Dot(v)
	tdl := tVec.Dot(l)
	bdl := bVec.Dot(l)
	gv := ndl * float32(math.Sqrt(float64(at*tdv*at*tdv+ab*bdv*ab*bdv+ndv*ndv)))
	gl := ndv * float32(math.Sqrt(float64(at*tdl*at*tdl+ab*bdl*ab*bdl+ndl*ndl)))
	vis := 0.5 / max(gv+gl, float32(1e-6))

	f0 := mixVec3(math3d.Vec3{X: dielectricF0, Y: dielectricF0, Z: dielectricF0}, baseColor, metallic)
	p5 := pow5F32(1 - vdh)
	fTerm := math3d.Vec3{
		X: f0.X + (1-f0.X)*p5,
		Y: f0.Y + (1-f0.Y)*p5,
		Z: f0.Z + (1-f0.Z)*p5,
	}
	spec := fTerm.Scale(d * vis)
	diff := math3d.Vec3{
		X: (1 - fTerm.X) * (1 - metallic) * baseColor.X / pi,
		Y: (1 - fTerm.Y) * (1 - metallic) * baseColor.Y / pi,
		Z: (1 - fTerm.Z) * (1 - metallic) * baseColor.Z / pi,
	}
	brdf := diff.Add(spec)
	return math3d.Vec3{
		X: brdf.X * lightColor.X * ndl,
		Y: brdf.Y * lightColor.Y * ndl,
		Z: brdf.Z * lightColor.Z * ndl,
	}
}

// --- UV2 & Tangent Vertex Buffer Helpers ---

// UV2VertexLayout returns a single-attribute vertex buffer layout for secondary
// UV coordinates (TEXCOORD_1, float32x2, stride 8 bytes) bound at shader location.
func UV2VertexLayout(location uint32) gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   8,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x2, Offset: 0, Location: location},
		},
	}
}

// TangentVertexLayout returns a single-attribute vertex buffer layout for
// per-vertex tangents (TANGENT, float32x4, stride 16 bytes) bound at shader location.
func TangentVertexLayout(location uint32) gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   16,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x4, Offset: 0, Location: location},
		},
	}
}

// UploadUV2Buffer uploads secondary texture coordinates (TEXCOORD_1) into a GPU
// vertex buffer without mutating Mesh.UVs. If uv2s is empty, it returns an error
// wrapping [ErrInvalidMesh].
func UploadUV2Buffer(cx *core.Scope, dev *gpu.Device, uv2s []math3d.Vec2, opts MeshUpload) (*gpu.Buffer, error) {
	if len(uv2s) == 0 {
		return nil, fmt.Errorf("%w: empty UV2s slice", ErrInvalidMesh)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidSurfaceMaps)
	}
	data := make([]byte, 0, len(uv2s)*8)
	for _, uv := range uv2s {
		x, y := uv.X, uv.Y
		if !finite(x) {
			x = 0
		}
		if !finite(y) {
			y = 0
		}
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(x))
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(y))
	}
	label := opts.Label
	if label == "" {
		label = "render3d.mesh.uv2"
	}
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(cx, func() {
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label,
			Size:     uint64(len(data)),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     data,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	return buf, nil
}

// --- Lazy Variant Bitmask & WGSL Generation ---

// SurfaceMapFeatureFlags selects which optional surface-map bindings and shader
// stages are compiled into a [SurfaceMapWGSL] variant so unused maps incur zero
// texture slots and zero shader cost.
type SurfaceMapFeatureFlags uint32

const (
	// SurfaceMapFlagUV2 binds Mesh.UV2s (TEXCOORD_1) as an extra vertex buffer.
	SurfaceMapFlagUV2 SurfaceMapFeatureFlags = 1 << iota
	// SurfaceMapFlagAlphaMap binds a separate grayscale AlphaMap texture/sampler.
	SurfaceMapFlagAlphaMap
	// SurfaceMapFlagBumpMap binds a linear BumpMap height texture/sampler.
	SurfaceMapFlagBumpMap
	// SurfaceMapFlagDisplacement binds a vertex-stage DisplacementMap texture/sampler.
	SurfaceMapFlagDisplacement
	// SurfaceMapFlagDetail binds DetailAlbedo, DetailNormal, and DetailMask textures/samplers.
	SurfaceMapFlagDetail
	// SurfaceMapFlagFlowMap binds AnisotropyFeature.FlowMap and evaluates anisotropic GGX.
	SurfaceMapFlagFlowMap
	// SurfaceMapFlagEnvMap binds a per-material EnvMap cubemap overriding hemisphere ambient.
	SurfaceMapFlagEnvMap
	// SurfaceMapFlagVertexColors selects ColoredVertexLayout (COLOR_0) at vertex slot 0.
	SurfaceMapFlagVertexColors
	// SurfaceMapFlagTangents binds a per-vertex vec4 tangent buffer.
	SurfaceMapFlagTangents
	// SurfaceMapFlagAnisotropy evaluates anisotropic GGX even without a FlowMap.
	SurfaceMapFlagAnisotropy
)

// HasExtraGroup reports whether flags requires bind group 2 ([SurfaceMapExtraGroup]).
func (f SurfaceMapFeatureFlags) HasExtraGroup() bool {
	const extraMask = SurfaceMapFlagAlphaMap |
		SurfaceMapFlagBumpMap |
		SurfaceMapFlagDisplacement |
		SurfaceMapFlagDetail |
		SurfaceMapFlagFlowMap |
		SurfaceMapFlagEnvMap
	return f&extraMask != 0
}

// ExtraGroupKey masks f down to the bits that change [SurfaceMapExtraGroup]'s bind group layout.
func (f SurfaceMapFeatureFlags) ExtraGroupKey() SurfaceMapFeatureFlags {
	const extraMask = SurfaceMapFlagAlphaMap |
		SurfaceMapFlagBumpMap |
		SurfaceMapFlagDisplacement |
		SurfaceMapFlagDetail |
		SurfaceMapFlagFlowMap |
		SurfaceMapFlagEnvMap
	return f & extraMask
}

// SurfaceMapFlagsForMaterial computes the minimal [SurfaceMapFeatureFlags]
// needed to render m on a mesh with the given vertex attributes.
func SurfaceMapFlagsForMaterial(m Material, hasUV2, hasVertexColors, hasTangents bool) SurfaceMapFeatureFlags {
	var f SurfaceMapFeatureFlags
	if hasUV2 && (m.SlotUVs.UsesUV2() || m.EffectiveDetailUVSet() == 1) {
		f |= SurfaceMapFlagUV2
	}
	if m.AlphaMap != nil {
		f |= SurfaceMapFlagAlphaMap
	}
	if m.BumpMap != nil && finite(m.BumpScale) && m.BumpScale != 0 {
		f |= SurfaceMapFlagBumpMap
	}
	if m.DisplacementMap != nil {
		f |= SurfaceMapFlagDisplacement
	}
	if m.Features.Detail != nil && (m.Features.Detail.Albedo != nil || m.Features.Detail.Normal != nil || m.Features.Detail.Mask != nil) {
		f |= SurfaceMapFlagDetail
	}
	if m.Features.Anisotropy != nil {
		if m.Features.Anisotropy.FlowMap != nil {
			f |= SurfaceMapFlagFlowMap | SurfaceMapFlagAnisotropy
		} else if sanitizeAnisoStrength(m.Features.Anisotropy.Strength) != 0 {
			f |= SurfaceMapFlagAnisotropy
		}
	}
	if m.EnvMap != nil {
		f |= SurfaceMapFlagEnvMap
	}
	if hasVertexColors {
		f |= SurfaceMapFlagVertexColors
	}
	if hasTangents {
		f |= SurfaceMapFlagTangents
	}
	return f
}

// SurfaceMapWGSL generates a portable, seek-free WGSL shader module for flags.
// Unused features are omitted completely so every variant stays well below the
// 64 KiB WGSL budget and the 16-texture/16-sampler per-stage GPU limits.
func SurfaceMapWGSL(flags SurfaceMapFeatureFlags) string {
	var sb strings.Builder
	sb.Grow(12 * 1024)

	sb.WriteString(CameraWGSL)
	sb.WriteString(`
struct SurfaceMapUniforms {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color_factor: vec4<f32>,
	emissive_factor: vec4<f32>,   // rgb = emissive, w = normal_scale
	params: vec4<f32>,            // x = metallic, y = roughness, z = occlusion_strength, w = alpha_cutoff
	flags: vec4<f32>,             // x = alpha_mode, y = double_sided, z = has_normal_map, w = has_emissive_map
	surface_params: vec4<f32>,    // x = bump_scale, y = disp_scale, z = disp_bias, w = detail_normal_scale
	aniso_detail: vec4<f32>,      // x = aniso_strength, y = aniso_rotation, z = detail_blend, w = env_intensity
	env_rot_quat: vec4<f32>,      // xyzw = unit quaternion
	env_params: vec4<f32>,        // x = env_max_lod, y = output_mode (0=UNORM,1=SRGB,2=Linear), z = has_bump, w = has_env
	light_dir: vec4<f32>,         // xyz = normalized dir to light, w = has_detail_albedo
	light_color: vec4<f32>,       // rgb = light color, w = has_detail_normal
	sky_color: vec4<f32>,         // rgb = sky color, w = has_detail_mask
	ground_color: vec4<f32>,      // rgb = ground color, w = has_flow_map
	uv_rows: array<vec4<f32>, 20>,
}

@group(1) @binding(0) var<uniform> sm_mat: SurfaceMapUniforms;
@group(1) @binding(1) var base_color_tex: texture_2d<f32>;
@group(1) @binding(2) var base_color_samp: sampler;
@group(1) @binding(3) var metallic_roughness_tex: texture_2d<f32>;
@group(1) @binding(4) var metallic_roughness_samp: sampler;
@group(1) @binding(5) var normal_tex: texture_2d<f32>;
@group(1) @binding(6) var normal_samp: sampler;
@group(1) @binding(7) var occlusion_tex: texture_2d<f32>;
@group(1) @binding(8) var occlusion_samp: sampler;
@group(1) @binding(9) var emissive_tex: texture_2d<f32>;
@group(1) @binding(10) var emissive_samp: sampler;
`)

	// Bind group 2: only active optional feature maps, assigned deterministically.
	extraBind := 0
	if flags&SurfaceMapFlagAlphaMap != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var alpha_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var alpha_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&SurfaceMapFlagBumpMap != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var bump_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var bump_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&SurfaceMapFlagDisplacement != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var disp_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var disp_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&SurfaceMapFlagDetail != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_albedo_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_albedo_samp: sampler;\n", extraBind+1)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_normal_tex: texture_2d<f32>;\n", extraBind+2)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_normal_samp: sampler;\n", extraBind+3)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_mask_tex: texture_2d<f32>;\n", extraBind+4)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var detail_mask_samp: sampler;\n", extraBind+5)
		extraBind += 6
	}
	if flags&SurfaceMapFlagFlowMap != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var flow_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var flow_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&SurfaceMapFlagEnvMap != 0 {
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var env_cube: texture_cube<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(2) @binding(%d) var env_samp: sampler;\n", extraBind+1)
	}

	// Core guarded math & UV helpers.
	sb.WriteString(`
fn sm_safe_normalize(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return fallback;
}

fn sm_select_uv(uv0: vec2<f32>, uv1: vec2<f32>, row0: vec4<f32>, row1: vec4<f32>) -> vec2<f32> {
	var uv = uv0;
	if (row0.w > 0.5) {
		uv = uv1;
	}
	return vec2<f32>(
		row0.x * uv.x + row0.y * uv.y + row0.z,
		row1.x * uv.x + row1.y * uv.y + row1.z,
	);
}

fn sm_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn sm_fallback_tangent(geom_n: vec3<f32>) -> vec3<f32> {
	var up_ref = vec3<f32>(0.0, 1.0, 0.0);
	if (geom_n.y > 0.99) {
		up_ref = vec3<f32>(0.0, 0.0, -1.0);
	} else if (geom_n.y < -0.99) {
		up_ref = vec3<f32>(0.0, 0.0, 1.0);
	}
	return sm_safe_normalize(cross(up_ref, geom_n), vec3<f32>(1.0, 0.0, 0.0));
}

// A negative scale mirrors the map along U or V (TextureUV.EncodeRows).
fn sm_u_sign(mirror: f32) -> f32 {
	return select(1.0, -1.0, (mirror > 0.5 && mirror < 1.5) || mirror > 2.5);
}

fn sm_v_sign(mirror: f32) -> f32 {
	return select(1.0, -1.0, mirror > 1.5);
}

fn sm_cotangent_basis_t(geom_n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, duv1: vec2<f32>, duv2: vec2<f32>) -> vec3<f32> {
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let inv_det = 1.0 / det;
		let t_raw = (dp1 * duv2.y - dp2 * duv1.y) * inv_det;
		let t_ortho = t_raw - geom_n * dot(geom_n, t_raw);
		if (dot(t_ortho, t_ortho) > 1e-10) {
			return normalize(t_ortho);
		}
	}
	return sm_fallback_tangent(geom_n);
}

fn sm_cotangent_basis_b(geom_n: vec3<f32>, t_vec: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, duv1: vec2<f32>, duv2: vec2<f32>) -> vec3<f32> {
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let inv_det = 1.0 / det;
		let b_dv = (dp2 * duv1.x - dp1 * duv2.x) * inv_det;
		let b_raw = -b_dv;
		let b_ortho = b_raw - geom_n * dot(geom_n, b_raw);
		if (dot(b_ortho, b_ortho) > 1e-10) {
			return normalize(b_ortho);
		}
	}
	return cross(geom_n, t_vec);
}
`)

	if flags&SurfaceMapFlagDetail != 0 {
		sb.WriteString(`
fn sm_blend_rnm(base_n: vec3<f32>, detail_n: vec3<f32>) -> vec3<f32> {
	let t = base_n + vec3<f32>(0.0, 0.0, 1.0);
	let u = detail_n * vec3<f32>(-1.0, -1.0, 1.0);
	if (t.z <= 1e-5) {
		return base_n;
	}
	let r = t * dot(t, u) - u * t.z;
	return sm_safe_normalize(r, base_n);
}

fn sm_overlay_ch(a: f32, b: f32) -> f32 {
	let ac = clamp(a, 0.0, 1.0);
	let bc = clamp(b, 0.0, 1.0);
	if (ac < 0.5) {
		return 2.0 * ac * bc;
	}
	return 1.0 - 2.0 * (1.0 - ac) * (1.0 - bc);
}

fn sm_blend_detail_albedo(base_c: vec3<f32>, detail_c: vec3<f32>, mask: f32, mode: f32) -> vec3<f32> {
	let m = clamp(mask, 0.0, 1.0);
	if (m <= 0.0) {
		return base_c;
	}
	var blended = base_c * detail_c;
	if (mode > 0.5 && mode < 1.5) {
		blended = base_c + detail_c;
	} else if (mode >= 1.5) {
		blended = vec3<f32>(
			sm_overlay_ch(base_c.x, detail_c.x),
			sm_overlay_ch(base_c.y, detail_c.y),
			sm_overlay_ch(base_c.z, detail_c.z),
		);
	}
	return mix(base_c, blended, m);
}
`)
	}

	if flags&SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`
fn sm_perturb_bump(geom_n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, dhdx: f32, dhdy: f32, bump_scale: f32) -> vec3<f32> {
	if (abs(bump_scale) <= 1e-8) {
		return geom_n;
	}
	let v_r1 = cross(dp2, geom_n);
	let v_r2 = cross(geom_n, dp1);
	let f_det = dot(dp1, v_r1);
	if (abs(f_det) <= 1e-10) {
		return geom_n;
	}
	let d_sign = select(-1.0, 1.0, f_det >= 0.0);
	let surf_grad = d_sign * (dhdx * v_r1 + dhdy * v_r2);
	let cand = abs(f_det) * geom_n - surf_grad * bump_scale;
	return sm_safe_normalize(cand, geom_n);
}
`)
	}

	if flags&(SurfaceMapFlagAnisotropy|SurfaceMapFlagFlowMap) != 0 {
		sb.WriteString(`
fn sm_aniso_tangent(n: vec3<f32>, base_t: vec3<f32>, scalar_rot: f32, flow_rg: vec2<f32>, has_flow: f32) -> vec3<f32> {
	var t = base_t - n * dot(n, base_t);
	if (dot(t, t) > 1e-10) {
		t = normalize(t);
	} else {
		var ref_ax = vec3<f32>(1.0, 0.0, 0.0);
		if (abs(n.x) > 0.99) {
			ref_ax = vec3<f32>(0.0, 0.0, 1.0);
		}
		t = sm_safe_normalize(ref_ax - n * dot(n, ref_ax), vec3<f32>(1.0, 0.0, 0.0));
	}
	if (scalar_rot != 0.0) {
		let b0 = cross(n, t);
		t = sm_safe_normalize(t * cos(scalar_rot) + b0 * sin(scalar_rot), t);
	}
	if (has_flow > 0.5) {
		let fxy = flow_rg * 2.0 - vec2<f32>(1.0, 1.0);
		let fl2 = dot(fxy, fxy);
		if (fl2 > 1e-6) {
			let fd = fxy / sqrt(fl2);
			let b1 = cross(n, t);
			t = sm_safe_normalize(t * fd.x + b1 * fd.y, t);
		}
	}
	return t;
}

fn sm_pbr_direct_aniso(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	light_color: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	aniso_strength: f32,
) -> vec3<f32> {
	let ndl = dot(n, l);
	let ndv_raw = dot(n, v);
	if (ndl <= 0.0 || ndv_raw <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(ndv_raw, 1e-4);
	let h_raw = v + l;
	let hl2 = dot(h_raw, h_raw);
	if (hl2 <= 1e-8) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let h = h_raw / sqrt(hl2);
	let ndh = max(dot(n, h), 0.0);
	let vdh = max(dot(v, h), 0.0);
	let a = roughness * roughness;
	let s = clamp(aniso_strength, -1.0, 1.0);
	let k = abs(s);
	let aniso_a = mix(a, 1.0, k * k);
	var at = a;
	var ab = a;
	if (s >= 0.0) {
		at = aniso_a;
	} else {
		ab = aniso_a;
	}
	let b_vec = cross(n, t_vec);
	let tdh = dot(t_vec, h);
	let bdh = dot(b_vec, h);
	let a2 = at * ab;
	let f_vec = vec3<f32>(ab * tdh, at * bdh, a2 * ndh);
	let w2 = a2 / max(dot(f_vec, f_vec), 1e-12);
	let pi = 3.14159265359;
	let d_term = a2 * w2 * w2 / pi;

	let tdv = dot(t_vec, v);
	let bdv = dot(b_vec, v);
	let tdl = dot(t_vec, l);
	let bdl = dot(b_vec, l);
	let gv = ndl * length(vec3<f32>(at * tdv, ab * bdv, ndv));
	let gl = ndv * length(vec3<f32>(at * tdl, ab * bdl, ndl));
	let vis = 0.5 / max(gv + gl, 1e-6);

	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let f_term = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - vdh);
	let spec = f_term * (d_term * vis);
	let diff = (vec3<f32>(1.0, 1.0, 1.0) - f_term) * (1.0 - metallic) * base_color * (1.0 / pi);
	return (diff + spec) * light_color * ndl;
}
`)
	}

	if flags&SurfaceMapFlagEnvMap != 0 {
		sb.WriteString(`
fn sm_quat_rotate(q: vec4<f32>, v: vec3<f32>) -> vec3<f32> {
	let u = q.xyz;
	let t = cross(u, v) * 2.0;
	return v + t * q.w + cross(u, t);
}

fn sm_env_brdf_approx(f0: vec3<f32>, roughness: f32, n_dot_v: f32) -> vec3<f32> {
	let c0 = vec4<f32>(-1.0, -0.0275, -0.572, 0.022);
	let c1 = vec4<f32>(1.0, 0.0425, 1.04, -0.04);
	let r = roughness * c0 + c1;
	let a004 = min(r.x * r.x, exp2(-9.28 * n_dot_v)) * r.x + r.y;
	let ab = vec2<f32>(-1.04, 1.04) * a004 + r.zw;
	return f0 * ab.x + vec3<f32>(ab.y);
}
`)
	}

	sb.WriteString(`
fn sm_pbr_direct(
	n: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	light_color: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
) -> vec3<f32> {
	let ndl = max(dot(n, l), 0.0);
	if (ndl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(dot(n, v), 1e-4);
	let h = sm_safe_normalize(v + l, n);
	let ndh = max(dot(n, h), 0.0);
	let vdh = max(dot(v, h), 0.0);
	let alpha = roughness * roughness;
	let alpha2 = alpha * alpha;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let pi = 3.14159265359;
	let denom = ndh * ndh * (alpha2 - 1.0) + 1.0;
	let d_term = alpha2 / max(pi * denom * denom, 1e-7);
	let ggx_v = ndl * sqrt(ndv * ndv * (1.0 - alpha2) + alpha2);
	let ggx_l = ndv * sqrt(ndl * ndl * (1.0 - alpha2) + alpha2);
	let vis = 0.5 / max(ggx_v + ggx_l, 1e-5);
	let f_term = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - vdh);
	let spec = f_term * (d_term * vis);
	let diff = (vec3<f32>(1.0, 1.0, 1.0) - f_term) * (1.0 - metallic) * base_color * (1.0 / pi);
	return (diff + spec) * light_color * ndl;
}

fn sm_pbr_ambient(
	n: vec3<f32>,
	v: vec3<f32>,
	sky_color: vec3<f32>,
	ground_color: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	occlusion: f32,
) -> vec3<f32> {
	let ndv = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
	let f_amb = f0 + (f_max - f0) * sm_pow5(1.0 - ndv);
	let sky_t = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
	let amb_env = mix(ground_color, sky_color, sky_t);
	let amb_diff = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic) * base_color * amb_env;
	let refl = reflect(-v, n);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(ground_color, sky_color, mix(refl_t, 0.5, roughness * roughness));
	let amb_spec = refl_env * f_amb * (1.0 - 0.5 * roughness);
	return (amb_diff + amb_spec) * occlusion;
}

fn sm_output_color(linear_rgb: vec3<f32>, output_mode: f32) -> vec3<f32> {
	if (output_mode > 1.5) {
		return linear_rgb;
	}
	let c = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));
	let mapped = c / (c + vec3<f32>(1.0, 1.0, 1.0));
	if (output_mode > 0.5) {
		return mapped;
	}
	let cl = clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	return vec3<f32>(
		select(pow(max(cl.x, 1e-5), 1.0 / 2.2), 0.0, cl.x <= 0.0),
		select(pow(max(cl.y, 1e-5), 1.0 / 2.2), 0.0, cl.y <= 0.0),
		select(pow(max(cl.z, 1e-5), 1.0 / 2.2), 0.0, cl.z <= 0.0),
	);
}
`)

	// Vertex input & output structs with deterministic @location assignments.
	sb.WriteString("struct SMVertexIn {\n")
	sb.WriteString("\t@location(0) pos: vec3<f32>,\n")
	sb.WriteString("\t@location(1) normal: vec3<f32>,\n")
	sb.WriteString("\t@location(2) uv0: vec2<f32>,\n")
	nextLoc := 3
	if flags&SurfaceMapFlagVertexColors != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) color: vec4<f32>,\n", nextLoc)
		nextLoc++
	}
	if flags&SurfaceMapFlagUV2 != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) uv1: vec2<f32>,\n", nextLoc)
		nextLoc++
	}
	if flags&SurfaceMapFlagTangents != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) tangent: vec4<f32>,\n", nextLoc)
	}
	sb.WriteString("}\n\nstruct SMVertexOut {\n")
	sb.WriteString("\t@builtin(position) clip_pos: vec4<f32>,\n")
	sb.WriteString("\t@location(0) world_pos: vec3<f32>,\n")
	sb.WriteString("\t@location(1) world_normal: vec3<f32>,\n")
	sb.WriteString("\t@location(2) uv0: vec2<f32>,\n")
	outLoc := 3
	if flags&SurfaceMapFlagUV2 != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) uv1: vec2<f32>,\n", outLoc)
		outLoc++
	}
	if flags&SurfaceMapFlagVertexColors != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) color: vec4<f32>,\n", outLoc)
		outLoc++
	}
	if flags&SurfaceMapFlagTangents != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) world_tangent: vec4<f32>,\n", outLoc)
	}
	sb.WriteString("}\n\n@vertex\nfn vs_main(in: SMVertexIn) -> SMVertexOut {\n\tvar out: SMVertexOut;\n")
	sb.WriteString("\tvar local_pos = in.pos;\n")
	if flags&SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tlet v_uv1 = in.uv1;\n")
	} else {
		sb.WriteString("\tlet v_uv1 = in.uv0;\n")
	}
	if flags&SurfaceMapFlagDisplacement != 0 {
		sb.WriteString(`	let disp_uv = sm_select_uv(in.uv0, v_uv1, sm_mat.uv_rows[14], sm_mat.uv_rows[15]);
	let disp_h = textureSampleLevel(disp_tex, disp_samp, disp_uv, 0.0).r;
	let disp_n_l2 = dot(in.normal, in.normal);
	if (disp_n_l2 > 1e-12) {
		local_pos = local_pos + (in.normal / sqrt(disp_n_l2)) * (disp_h * sm_mat.surface_params.y + sm_mat.surface_params.z);
	}
`)
	}
	sb.WriteString("\tlet world = sm_mat.model * vec4<f32>(local_pos, 1.0);\n")
	sb.WriteString("\tout.clip_pos = camera.view_proj * world;\n")
	sb.WriteString("\tout.world_pos = world.xyz;\n")
	sb.WriteString("\tout.world_normal = (sm_mat.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;\n")
	sb.WriteString("\tout.uv0 = in.uv0;\n")
	if flags&SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tout.uv1 = in.uv1;\n")
	}
	if flags&SurfaceMapFlagVertexColors != 0 {
		sb.WriteString("\tout.color = in.color;\n")
	}
	if flags&SurfaceMapFlagTangents != 0 {
		sb.WriteString(`	let sm_m0 = sm_mat.model[0].xyz;
	let sm_m1 = sm_mat.model[1].xyz;
	let sm_m2 = sm_mat.model[2].xyz;
	let sm_det_sign = select(1.0, -1.0, dot(cross(sm_m0, sm_m1), sm_m2) < 0.0);
	out.world_tangent = vec4<f32>((sm_mat.model * vec4<f32>(in.tangent.xyz, 0.0)).xyz, in.tangent.w * sm_det_sign);
`)
	}
	sb.WriteString("\treturn out;\n}\n")

	// Fragment stage: all textureSample and dpdx/dpdy calls happen in uniform control flow before any discard.
	sb.WriteString(`
@fragment
fn fs_main(in: SMVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
`)
	if flags&SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tlet uv1 = in.uv1;\n")
	} else {
		sb.WriteString("\tlet uv1 = in.uv0;\n")
	}
	sb.WriteString(`	let bc_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[0], sm_mat.uv_rows[1]);
	let mr_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[2], sm_mat.uv_rows[3]);
	let norm_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[4], sm_mat.uv_rows[5]);
	let occ_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[6], sm_mat.uv_rows[7]);
	let emis_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[8], sm_mat.uv_rows[9]);

	let base_sample = textureSample(base_color_tex, base_color_samp, bc_uv);
	let mr_sample = textureSample(metallic_roughness_tex, metallic_roughness_samp, mr_uv);
	let norm_sample = textureSample(normal_tex, normal_samp, norm_uv);
	let occ_sample = textureSample(occlusion_tex, occlusion_samp, occ_uv);
	let emis_sample = textureSample(emissive_tex, emissive_samp, emis_uv);

	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	// The normal map's tangents follow its UV set before the transform.
	let norm_raw = select(in.uv0, uv1, sm_mat.uv_rows[4].w > 0.5);
	let duv1 = dpdx(norm_raw);
	let duv2 = dpdy(norm_raw);
`)
	if flags&SurfaceMapFlagAlphaMap != 0 {
		sb.WriteString(`	let alpha_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[10], sm_mat.uv_rows[11]);
	let alpha_map_val = textureSample(alpha_tex, alpha_samp, alpha_uv).r;
`)
	}
	if flags&SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`	let bump_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[12], sm_mat.uv_rows[13]);
	let bump_duv_x = dpdx(bump_uv);
	let bump_duv_y = dpdy(bump_uv);
	let bump_h0 = textureSample(bump_tex, bump_samp, bump_uv).r;
	let bump_hx = textureSample(bump_tex, bump_samp, bump_uv + bump_duv_x).r;
	let bump_hy = textureSample(bump_tex, bump_samp, bump_uv + bump_duv_y).r;
	let bump_dhdx = bump_hx - bump_h0;
	let bump_dhdy = bump_hy - bump_h0;
`)
	}
	if flags&SurfaceMapFlagDetail != 0 {
		sb.WriteString(`	let detail_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[16], sm_mat.uv_rows[17]);
	let detail_albedo_sample = textureSample(detail_albedo_tex, detail_albedo_samp, detail_uv).rgb;
	let detail_normal_sample = textureSample(detail_normal_tex, detail_normal_samp, detail_uv).xyz;
	let detail_mask_sample = textureSample(detail_mask_tex, detail_mask_samp, in.uv0).r;
	let d_duv1 = dpdx(detail_uv);
	let d_duv2 = dpdy(detail_uv);
`)
	}
	if flags&SurfaceMapFlagFlowMap != 0 {
		sb.WriteString(`	let flow_uv = sm_select_uv(in.uv0, uv1, sm_mat.uv_rows[18], sm_mat.uv_rows[19]);
	let flow_sample = textureSample(flow_tex, flow_samp, flow_uv).rg;
`)
	}

	if flags&SurfaceMapFlagVertexColors != 0 {
		sb.WriteString("\tvar base_color = sm_mat.base_color_factor * base_sample * max(in.color, vec4<f32>(0.0));\n")
	} else {
		sb.WriteString("\tvar base_color = sm_mat.base_color_factor * base_sample;\n")
	}
	if flags&SurfaceMapFlagAlphaMap != 0 {
		sb.WriteString("\tbase_color.a = clamp(base_color.a * alpha_map_val, 0.0, 1.0);\n")
	}
	sb.WriteString(`	if (sm_mat.flags.x > 0.5 && sm_mat.flags.x < 1.5 && base_color.a < sm_mat.params.w) {
		discard;
	}
`)

	if flags&SurfaceMapFlagDetail != 0 {
		sb.WriteString(`	var detail_mask = 1.0;
	if (sm_mat.sky_color.w > 0.5) {
		detail_mask = clamp(detail_mask_sample, 0.0, 1.0);
	}
	if (sm_mat.light_dir.w > 0.5) {
		base_color = vec4<f32>(sm_blend_detail_albedo(base_color.rgb, detail_albedo_sample, detail_mask, sm_mat.aniso_detail.z), base_color.a);
	}
`)
	}

	sb.WriteString(`	let raw_geom_n = sm_safe_normalize(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
	var geom_n = raw_geom_n;
	if (sm_mat.flags.y > 0.5 && !front_facing) {
		geom_n = -geom_n;
	}
`)
	if flags&SurfaceMapFlagTangents != 0 {
		sb.WriteString(`	var t_vec = sm_cotangent_basis_t(geom_n, dp1, dp2, duv1, duv2);
	var b_vec = sm_cotangent_basis_b(geom_n, t_vec, dp1, dp2, duv1, duv2);
	var norm_t = t_vec;
	var norm_b = b_vec;
	let vt = in.world_tangent.xyz - raw_geom_n * dot(raw_geom_n, in.world_tangent.xyz);
	if (dot(vt, vt) > 1e-10) {
		var t0 = normalize(vt);
		var b0 = cross(raw_geom_n, t0) * select(1.0, -1.0, in.world_tangent.w < 0.0);
		if (sm_mat.flags.y > 0.5 && !front_facing) {
			t0 = -t0;
			b0 = -b0;
		}
		t_vec = t0;
		b_vec = b0;
		if (sm_mat.uv_rows[4].w < 0.5) {
			norm_t = t0;
			norm_b = b0;
		}
	}
`)
	} else {
		sb.WriteString(`	var t_vec = sm_cotangent_basis_t(geom_n, dp1, dp2, duv1, duv2);
	var b_vec = sm_cotangent_basis_b(geom_n, t_vec, dp1, dp2, duv1, duv2);
	var norm_t = t_vec;
	var norm_b = b_vec;
`)
	}

	sb.WriteString(`	norm_t = norm_t * sm_u_sign(sm_mat.uv_rows[5].w);
	norm_b = norm_b * sm_v_sign(sm_mat.uv_rows[5].w);
	var n_ts = vec3<f32>(0.0, 0.0, 1.0);
	var has_ts_normal = false;
	if (sm_mat.flags.z > 0.5) {
		let nu = norm_sample.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		n_ts = sm_safe_normalize(vec3<f32>(nu.x * sm_mat.emissive_factor.w, nu.y * sm_mat.emissive_factor.w, nu.z), vec3<f32>(0.0, 0.0, 1.0));
		has_ts_normal = true;
	}
`)
	if flags&SurfaceMapFlagDetail != 0 {
		sb.WriteString(`	if (sm_mat.light_color.w > 0.5) {
		let du = detail_normal_sample * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		let d_scale = sm_mat.surface_params.w * detail_mask;
		let dn_ts = sm_safe_normalize(vec3<f32>(du.x * d_scale, du.y * d_scale, max(du.z, 1e-4)), vec3<f32>(0.0, 0.0, 1.0));
		if (!has_ts_normal) {
			let det_t = sm_cotangent_basis_t(geom_n, dp1, dp2, d_duv1, d_duv2);
			let det_b = sm_cotangent_basis_b(geom_n, det_t, dp1, dp2, d_duv1, d_duv2);
			norm_t = det_t;
			norm_b = det_b;
		}
		n_ts = sm_blend_rnm(n_ts, dn_ts);
		has_ts_normal = true;
	}
`)
	}
	sb.WriteString(`	var n = geom_n;
	if (has_ts_normal) {
		n = sm_safe_normalize(norm_t * n_ts.x + norm_b * n_ts.y + geom_n * n_ts.z, geom_n);
	}
`)
	if flags&SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`	if (sm_mat.env_params.z > 0.5) {
		n = sm_perturb_bump(n, dp1, dp2, bump_dhdx, bump_dhdy, sm_mat.surface_params.x);
	}
`)
	}

	sb.WriteString(`	let metallic = clamp(sm_mat.params.x * mr_sample.b, 0.0, 1.0);
	let roughness = clamp(sm_mat.params.y * mr_sample.g, 0.045, 1.0);
	let occlusion = mix(1.0, occ_sample.r, sm_mat.params.z);

	var emissive = sm_mat.emissive_factor.rgb;
	if (sm_mat.flags.w > 0.5) {
		emissive = emissive * emis_sample.rgb;
	}

	let v = sm_safe_normalize(camera.eye.xyz - in.world_pos * camera.eye.w, vec3<f32>(0.0, 0.0, 1.0));
	let l = sm_safe_normalize(sm_mat.light_dir.xyz, vec3<f32>(0.0, 1.0, 0.0));
`)

	if flags&(SurfaceMapFlagAnisotropy|SurfaceMapFlagFlowMap) != 0 {
		if flags&SurfaceMapFlagFlowMap != 0 {
			sb.WriteString("\tlet aniso_t = sm_aniso_tangent(n, t_vec, sm_mat.aniso_detail.y, flow_sample, sm_mat.ground_color.w);\n")
		} else {
			sb.WriteString("\tlet aniso_t = sm_aniso_tangent(n, t_vec, sm_mat.aniso_detail.y, vec2<f32>(1.0, 0.5), 0.0);\n")
		}
		sb.WriteString(`	var direct: vec3<f32>;
	if (abs(sm_mat.aniso_detail.x) > 0.0) {
		direct = sm_pbr_direct_aniso(n, aniso_t, v, l, sm_mat.light_color.rgb, base_color.rgb, metallic, roughness, sm_mat.aniso_detail.x);
	} else {
		direct = sm_pbr_direct(n, v, l, sm_mat.light_color.rgb, base_color.rgb, metallic, roughness);
	}
`)
	} else {
		sb.WriteString("\tlet direct = sm_pbr_direct(n, v, l, sm_mat.light_color.rgb, base_color.rgb, metallic, roughness);\n")
	}

	if flags&SurfaceMapFlagEnvMap != 0 {
		sb.WriteString(`	let ndv = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color.rgb, metallic);
	let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
	let f_amb = f0 + (f_max - f0) * sm_pow5(1.0 - ndv);
	let refl_dir = sm_quat_rotate(sm_mat.env_rot_quat, reflect(-v, n));
	let diff_dir = sm_quat_rotate(sm_mat.env_rot_quat, n);
	let env_spec = textureSampleLevel(env_cube, env_samp, refl_dir, roughness * sm_mat.env_params.x).rgb;
	let env_diff = textureSampleLevel(env_cube, env_samp, diff_dir, sm_mat.env_params.x).rgb;
	let env_brdf = sm_env_brdf_approx(f0, roughness, ndv);
	let amb_diff = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic) * base_color.rgb * env_diff;
	let amb_spec = env_spec * env_brdf;
	let ambient = (amb_diff + amb_spec) * (sm_mat.aniso_detail.w * occlusion);
`)
	} else {
		sb.WriteString("\tlet ambient = sm_pbr_ambient(n, v, sm_mat.sky_color.rgb, sm_mat.ground_color.rgb, base_color.rgb, metallic, roughness, occlusion);\n")
	}

	sb.WriteString(`	let linear_rgb = direct + ambient + emissive;
	let out_rgb = sm_output_color(linear_rgb, sm_mat.env_params.y);
	var out_alpha = 1.0;
	if (sm_mat.flags.x > 1.5) {
		out_alpha = base_color.a;
	}
	return vec4<f32>(out_rgb, out_alpha);
}
`)

	return sb.String()
}

// --- SurfaceMapRenderer (Opt-in GPU Pipeline with Dynamic Uniform Ring) ---

// SurfaceMapRendererOptions configures [NewSurfaceMapRenderer].
type SurfaceMapRendererOptions struct {
	Label               string
	ColorFormat         gpu.TextureFormat
	DepthFormat         gpu.TextureFormat
	SampleCount         int
	ReversedZ           bool
	LinearOutput        bool
	Retained            bool
	InitialRingCapacity int
}

// SurfaceMapDraw describes one draw recorded by [SurfaceMapRenderer.Draw].
type SurfaceMapDraw struct {
	// Mesh is the base geometry (used when ColoredMesh is nil).
	Mesh *GPUMesh
	// ColoredMesh is optional vertex-colored geometry (COLOR_0).
	ColoredMesh *GPUColoredMesh
	// UV2Buffer is an optional vertex buffer uploaded with [UploadUV2Buffer] for TEXCOORD_1.
	UV2Buffer *gpu.Buffer
	// TangentBuffer is an optional vec4 tangent vertex buffer, for the mesh's first UV set. A normal map on TEXCOORD_1, or without the buffer, takes its tangents from the screen-space derivatives of its UV set. In either case a transform's rotation does not turn them.
	TangentBuffer *gpu.Buffer
	// Model is the object-to-world transform (zero defaults to identity).
	Model math3d.Mat4
	// Material configures PBR scalars, textures, per-slot UV transforms/channels, and surface maps.
	Material Material
	// Light configures the directional key light and hemisphere ambient (zero defaults to [DefaultMaterialLight]).
	Light MaterialLight
	// Mirrored flips triangle front-face winding to CW for negative-determinant transforms.
	Mirrored bool
}

type surfaceMapPipeKey struct {
	flags       SurfaceMapFeatureFlags
	alphaMode   AlphaMode
	doubleSided bool
	mirrored    bool
}

type surfaceMapMatBGKey struct {
	ringGen uint64
	bcTex   *gpu.Texture
	bcSamp  *gpu.Sampler
	mrTex   *gpu.Texture
	mrSamp  *gpu.Sampler
	nTex    *gpu.Texture
	nSamp   *gpu.Sampler
	oTex    *gpu.Texture
	oSamp   *gpu.Sampler
	eTex    *gpu.Texture
	eSamp   *gpu.Sampler
}

type surfaceMapExtraBGKey struct {
	extraFlags SurfaceMapFeatureFlags
	alphaTex   *gpu.Texture
	alphaSamp  *gpu.Sampler
	bumpTex    *gpu.Texture
	bumpSamp   *gpu.Sampler
	dispTex    *gpu.Texture
	dispSamp   *gpu.Sampler
	dAlbTex    *gpu.Texture
	dAlbSamp   *gpu.Sampler
	dNormTex   *gpu.Texture
	dNormSamp  *gpu.Sampler
	dMaskTex   *gpu.Texture
	dMaskSamp  *gpu.Sampler
	flowTex    *gpu.Texture
	flowSamp   *gpu.Sampler
	envTex     *gpu.Texture
	envSamp    *gpu.Sampler
}

type surfaceMapRetired struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	bgs     []*gpu.BindGroup
	trackID uint64
}

// SurfaceMapRenderer is an opt-in GPU PBR renderer that supports per-slot UV
// transforms and UV channels (TEXCOORD_0 / TEXCOORD_1), AlphaMap, BumpMap,
// vertex DisplacementMap, DetailFeature, AnisotropyFeature.FlowMap, and
// per-material EnvMap override.
//
// Pipelines are compiled lazily per active [SurfaceMapFeatureFlags] bitmask so
// unused maps incur zero texture slots and zero shader cost. Per-draw uniforms
// use a bounded dynamic-offset ring buffer that grows safely without closing
// active resources mid-encoder; call [SurfaceMapRenderer.BeginFrame] once per
// submitted frame/encoder to reset the ring cursor and release retired buffers.
type SurfaceMapRenderer struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	defaults    *MaterialDefaults
	label       string
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	sampleCount int
	reversedZ   bool
	outputMode  float32
	retained    bool
	closed      bool

	align        uint64
	stride       uint64
	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringCap      int
	ringNext     int
	ringGen      uint64
	ringTrack    uint64
	frameStarted bool

	matLayout    *gpu.BindGroupLayout
	extraLayouts map[SurfaceMapFeatureFlags]*gpu.BindGroupLayout
	pipes        map[surfaceMapPipeKey]*gpu.Pipeline
	pipeTracks   map[surfaceMapPipeKey]uint64
	matBGs       map[surfaceMapMatBGKey]*gpu.BindGroup
	extraBGs     map[surfaceMapExtraBGKey]*gpu.BindGroup
	bgScope      *core.Scope
	retired      []surfaceMapRetired
	scratch      [SurfaceMapUniformSize]byte
}

// NewSurfaceMapRenderer creates a [SurfaceMapRenderer] owned by cx on dev.
func NewSurfaceMapRenderer(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, defaults *MaterialDefaults, opts SurfaceMapRendererOptions) (*SurfaceMapRenderer, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidSurfaceMaps)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidSurfaceMaps)
	}
	if !defaults.Valid() {
		return nil, fmt.Errorf("%w: invalid material defaults", ErrInvalidSurfaceMaps)
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	var outputMode float32
	switch {
	case opts.LinearOutput:
		outputMode = 2
	case colorFmt.IsSRGB():
		outputMode = 1
	default:
		outputMode = 0
	}

	label := opts.Label
	if label == "" {
		label = "render3d.surface_maps"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((uint64(SurfaceMapUniformSize) + align - 1) / align) * align

	initCap := opts.InitialRingCapacity
	if initCap <= 0 {
		initCap = surfaceMapDefaultRingCap
	}

	baseScope := ownedChildScope(cx)
	r := &SurfaceMapRenderer{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		camLayout:    camLayout,
		defaults:     defaults,
		label:        label,
		colorFormat:  colorFmt,
		depthFormat:  opts.DepthFormat,
		sampleCount:  ClampSampleCount(dev, opts.SampleCount),
		reversedZ:    opts.ReversedZ,
		outputMode:   outputMode,
		retained:     opts.Retained,
		align:        align,
		stride:       stride,
		extraLayouts: make(map[SurfaceMapFeatureFlags]*gpu.BindGroupLayout),
		pipes:        make(map[surfaceMapPipeKey]*gpu.Pipeline),
		pipeTracks:   make(map[surfaceMapPipeKey]uint64),
		matBGs:       make(map[surfaceMapMatBGKey]*gpu.BindGroup),
		extraBGs:     make(map[surfaceMapExtraBGKey]*gpu.BindGroup),
	}
	cleanup := func(err error) (*SurfaceMapRenderer, error) {
		_ = r.Close()
		return nil, err
	}

	var err error
	runInScope(baseScope, func() {
		r.matLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".mat.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 9, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 10, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		return cleanup(err)
	}

	r.bgScope = ownedChildScope(baseScope)
	if err := r.allocRing(initCap); err != nil {
		return cleanup(err)
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = r.Close()
			})
		})
	}
	return r, nil
}

func (r *SurfaceMapRenderer) allocRing(slots int) error {
	sc := ownedChildScope(r.baseScope)
	size := uint64(slots) * r.stride
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(sc, func() {
		buf, err = r.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    r.label + ".uniform.ring",
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err == nil {
			trackID = trackGPUResource(sc, GPUResource{
				Label: r.label + ".uniform.ring",
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: surfaceMapResourceOwner,
			})
		}
	})
	if err != nil {
		if sc != nil {
			sc.Dispose()
		}
		return err
	}

	// Retire previous ring and its bind groups until BeginFrame or Close.
	if r.ringBuf != nil {
		retiredBGs := make([]*gpu.BindGroup, 0, len(r.matBGs))
		for k, bg := range r.matBGs {
			retiredBGs = append(retiredBGs, bg)
			delete(r.matBGs, k)
		}
		r.retired = append(r.retired, surfaceMapRetired{
			scope:   r.ringScope,
			buf:     r.ringBuf,
			bgs:     retiredBGs,
			trackID: r.ringTrack,
		})
	}
	r.ringScope = sc
	r.ringBuf = buf
	r.ringCap = slots
	r.ringNext = 0
	r.ringGen++
	r.ringTrack = trackID
	return nil
}

func (r *SurfaceMapRenderer) releaseRetired() error {
	var err error
	for i := range r.retired {
		ret := &r.retired[i]
		untrackGPUResource(ret.trackID)
		for _, bg := range ret.bgs {
			if bg != nil {
				err = errors.Join(err, bg.Close())
			}
		}
		if ret.buf != nil {
			err = errors.Join(err, ret.buf.Close())
		}
		if ret.scope != nil {
			ret.scope.Dispose()
		}
		*ret = surfaceMapRetired{}
	}
	r.retired = r.retired[:0]
	return err
}

// BeginFrame resets the dynamic uniform ring cursor, prunes invalid cached bind
// groups, and releases any buffers or bind groups retired during earlier frames.
func (r *SurfaceMapRenderer) BeginFrame() {
	if !r.Valid() {
		return
	}
	r.frameStarted = true
	_ = r.releaseRetired()
	for k, bg := range r.matBGs {
		if bg == nil || !bg.Valid() {
			delete(r.matBGs, k)
		}
	}
	for k, bg := range r.extraBGs {
		if bg == nil || !bg.Valid() {
			delete(r.extraBGs, k)
		}
	}
	r.ringNext = 0
}

// SetDevice updates the active GPU device reference after a device-loss
// restoration (in OnReady) when r was created with Retained: true.
func (r *SurfaceMapRenderer) SetDevice(dev *gpu.Device) {
	if r == nil || r.closed || dev == nil {
		return
	}
	r.dev = dev
}

// Valid reports whether r is open on a live device.
func (r *SurfaceMapRenderer) Valid() bool {
	return r != nil && !r.closed && r.dev != nil && !r.dev.IsLost() &&
		r.matLayout != nil && r.matLayout.Valid() &&
		r.ringBuf != nil && r.ringBuf.Valid()
}

// CompiledPipelineCount returns the number of lazily compiled pipeline variants.
func (r *SurfaceMapRenderer) CompiledPipelineCount() int {
	if r == nil {
		return 0
	}
	return len(r.pipes)
}

// Close releases all GPU resources owned by r. Safe to call on nil or multiple times.
func (r *SurfaceMapRenderer) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true
	var err error
	err = errors.Join(err, r.releaseRetired())
	for k, bg := range r.matBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
		delete(r.matBGs, k)
	}
	for k, bg := range r.extraBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
		delete(r.extraBGs, k)
	}
	if r.bgScope != nil {
		r.bgScope.Dispose()
		r.bgScope = nil
	}
	untrackGPUResource(r.ringTrack)
	r.ringTrack = 0
	if r.ringBuf != nil {
		err = errors.Join(err, r.ringBuf.Close())
		r.ringBuf = nil
	}
	if r.ringScope != nil {
		r.ringScope.Dispose()
		r.ringScope = nil
	}
	for k, p := range r.pipes {
		if tid, ok := r.pipeTracks[k]; ok {
			untrackGPUResource(tid)
			delete(r.pipeTracks, k)
		}
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.pipes, k)
	}
	for k, tid := range r.pipeTracks {
		untrackGPUResource(tid)
		delete(r.pipeTracks, k)
	}
	for k, l := range r.extraLayouts {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
		delete(r.extraLayouts, k)
	}
	if r.matLayout != nil {
		err = errors.Join(err, r.matLayout.Close())
		r.matLayout = nil
	}
	if r.baseScope != nil {
		r.baseScope.Dispose()
		r.baseScope = nil
	}
	return err
}

func (r *SurfaceMapRenderer) extraLayoutFor(extraFlags SurfaceMapFeatureFlags) (*gpu.BindGroupLayout, error) {
	extraFlags = extraFlags.ExtraGroupKey()
	if extraFlags == 0 {
		return nil, nil
	}
	if l, ok := r.extraLayouts[extraFlags]; ok && l != nil && l.Valid() {
		return l, nil
	}
	var entries []gpu.BindGroupLayoutEntry
	bind := uint32(0)
	addPair := func(vis gpu.ShaderStageFlags) {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: bind, Visibility: vis, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: bind + 1, Visibility: vis, Type: gpu.BindingSampler},
		)
		bind += 2
	}
	if extraFlags&SurfaceMapFlagAlphaMap != 0 {
		addPair(gpu.StageFragment)
	}
	if extraFlags&SurfaceMapFlagBumpMap != 0 {
		addPair(gpu.StageFragment)
	}
	if extraFlags&SurfaceMapFlagDisplacement != 0 {
		addPair(gpu.StageVertex)
	}
	if extraFlags&SurfaceMapFlagDetail != 0 {
		addPair(gpu.StageFragment)
		addPair(gpu.StageFragment)
		addPair(gpu.StageFragment)
	}
	if extraFlags&SurfaceMapFlagFlowMap != 0 {
		addPair(gpu.StageFragment)
	}
	if extraFlags&SurfaceMapFlagEnvMap != 0 {
		addPair(gpu.StageFragment)
	}

	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	runInScope(r.baseScope, func() {
		layout, err = r.dev.CreateBindGroupLayoutDesc(r.baseScope, gpu.BindGroupLayoutDesc{
			Label:    fmt.Sprintf("%s.extra.layout.%x", r.label, uint32(extraFlags)),
			Entries:  entries,
			Retained: r.retained,
		})
	})
	if err != nil {
		return nil, err
	}
	r.extraLayouts[extraFlags] = layout
	return layout, nil
}

func (r *SurfaceMapRenderer) pipelineFor(key surfaceMapPipeKey) (*gpu.Pipeline, error) {
	if p, ok := r.pipes[key]; ok && p != nil && p.Valid() {
		return p, nil
	}
	src := SurfaceMapWGSL(key.flags)
	if len(src) >= surfaceMapMaxWGSLBytes {
		return nil, fmt.Errorf("%w: generated WGSL (%d bytes) exceeds %d-byte limit", ErrInvalidSurfaceMaps, len(src), surfaceMapMaxWGSLBytes)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}
	layouts := []*gpu.BindGroupLayout{CameraGroup: r.camLayout, SurfaceMapMaterialGroup: r.matLayout}
	if key.flags.HasExtraGroup() {
		el, err := r.extraLayoutFor(key.flags)
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, el)
	}

	vbs := make([]gpu.VertexBufferLayout, 0, 3)
	nextLoc := uint32(3)
	if key.flags&SurfaceMapFlagVertexColors != 0 {
		vbs = append(vbs, ColoredVertexLayout())
		nextLoc = 4
	} else {
		vbs = append(vbs, MeshVertexLayout())
	}
	if key.flags&SurfaceMapFlagUV2 != 0 {
		vbs = append(vbs, UV2VertexLayout(nextLoc))
		nextLoc++
	}
	if key.flags&SurfaceMapFlagTangents != 0 {
		vbs = append(vbs, TangentVertexLayout(nextLoc))
	}

	target := gpu.ColorTargetState{Format: r.colorFormat, WriteMask: gpu.ColorWriteAll}
	if key.alphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if key.doubleSided {
		cull = gpu.CullNone
	}
	front := gpu.FrontCCW
	if key.mirrored {
		front = gpu.FrontCW
	}
	pipeLabel := fmt.Sprintf("%s.pipe.%x.%s", r.label, uint32(key.flags), key.alphaMode.String())
	desc := gpu.PipelineDesc{
		Label:         pipeLabel,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: vbs,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: front, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   r.sampleCount,
		Retained:      r.retained,
	}
	if r.depthFormat != gpu.FormatUndefined {
		desc.DepthStencil = DepthStencilState(r.depthFormat, key.alphaMode != AlphaBlend, r.reversedZ)
	}

	var (
		pipe    *gpu.Pipeline
		trackID uint64
	)
	runInScope(r.baseScope, func() {
		pipe, err = r.dev.CreatePipeline(r.baseScope, desc)
		if err == nil {
			trackID = trackRawGPUPipeline(r.baseScope, pipeLabel, surfaceMapResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	if oldTID, ok := r.pipeTracks[key]; ok {
		untrackGPUResource(oldTID)
	}
	r.pipes[key] = pipe
	r.pipeTracks[key] = trackID
	return pipe, nil
}

func (r *SurfaceMapRenderer) pickTex(t, fallback *GPUTexture) *gpu.Texture {
	if t != nil && t.Valid() {
		return t.Texture()
	}
	return fallback.Texture()
}

func (r *SurfaceMapRenderer) pickSamp(s *GPUSampler) *gpu.Sampler {
	if s != nil && s.Valid() {
		return s.Sampler()
	}
	return r.defaults.Sampler().Sampler()
}

func (r *SurfaceMapRenderer) materialBindGroupFor(m Material) (*gpu.BindGroup, error) {
	key := surfaceMapMatBGKey{
		ringGen: r.ringGen,
		bcTex:   r.pickTex(m.BaseColorTexture, r.defaults.WhiteSRGB()),
		bcSamp:  r.pickSamp(m.BaseColorSampler),
		mrTex:   r.pickTex(m.MetallicRoughnessTexture, r.defaults.WhiteLinear()),
		mrSamp:  r.pickSamp(m.MetallicRoughnessSampler),
		nTex:    r.pickTex(m.NormalTexture, r.defaults.FlatNormal()),
		nSamp:   r.pickSamp(m.NormalSampler),
		oTex:    r.pickTex(m.OcclusionTexture, r.defaults.WhiteLinear()),
		oSamp:   r.pickSamp(m.OcclusionSampler),
		eTex:    r.pickTex(m.EmissiveTexture, r.defaults.Black()),
		eSamp:   r.pickSamp(m.EmissiveSampler),
	}
	if bg, ok := r.matBGs[key]; ok && bg != nil && bg.Valid() {
		return bg, nil
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(r.ringScope, func() {
		bg, err = r.dev.CreateBindGroupDesc(r.ringScope, gpu.BindGroupDesc{
			Label:  r.label + ".mat.bg",
			Layout: r.matLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: r.ringBuf, Size: SurfaceMapUniformSize},
				{Binding: 1, Texture: key.bcTex},
				{Binding: 2, Sampler: key.bcSamp},
				{Binding: 3, Texture: key.mrTex},
				{Binding: 4, Sampler: key.mrSamp},
				{Binding: 5, Texture: key.nTex},
				{Binding: 6, Sampler: key.nSamp},
				{Binding: 7, Texture: key.oTex},
				{Binding: 8, Sampler: key.oSamp},
				{Binding: 9, Texture: key.eTex},
				{Binding: 10, Sampler: key.eSamp},
			},
		})
	})
	if err != nil {
		return nil, err
	}
	r.matBGs[key] = bg
	return bg, nil
}

func (r *SurfaceMapRenderer) extraBindGroupFor(extraFlags SurfaceMapFeatureFlags, m Material) (*gpu.BindGroup, error) {
	extraFlags = extraFlags.ExtraGroupKey()
	if extraFlags == 0 {
		return nil, nil
	}
	layout, err := r.extraLayoutFor(extraFlags)
	if err != nil {
		return nil, err
	}
	key := surfaceMapExtraBGKey{extraFlags: extraFlags}
	var entries []gpu.BindGroupEntry
	bind := uint32(0)
	addPair := func(tex *gpu.Texture, samp *gpu.Sampler) {
		entries = append(entries,
			gpu.BindGroupEntry{Binding: bind, Texture: tex},
			gpu.BindGroupEntry{Binding: bind + 1, Sampler: samp},
		)
		bind += 2
	}
	if extraFlags&SurfaceMapFlagAlphaMap != 0 {
		key.alphaTex = r.pickTex(m.AlphaMap, r.defaults.WhiteLinear())
		key.alphaSamp = r.pickSamp(m.AlphaMapSampler)
		addPair(key.alphaTex, key.alphaSamp)
	}
	if extraFlags&SurfaceMapFlagBumpMap != 0 {
		key.bumpTex = r.pickTex(m.BumpMap, r.defaults.WhiteLinear())
		key.bumpSamp = r.pickSamp(m.BumpMapSampler)
		addPair(key.bumpTex, key.bumpSamp)
	}
	if extraFlags&SurfaceMapFlagDisplacement != 0 {
		key.dispTex = r.pickTex(m.DisplacementMap, r.defaults.WhiteLinear())
		key.dispSamp = r.pickSamp(m.DisplacementMapSampler)
		addPair(key.dispTex, key.dispSamp)
	}
	if extraFlags&SurfaceMapFlagDetail != 0 {
		var da, dn, dm *GPUTexture
		var das, dns, dms *GPUSampler
		if m.Features.Detail != nil {
			da, dn, dm = m.Features.Detail.Albedo, m.Features.Detail.Normal, m.Features.Detail.Mask
			das, dns, dms = m.Features.Detail.AlbedoSampler, m.Features.Detail.NormalSampler, m.Features.Detail.MaskSampler
		}
		key.dAlbTex = r.pickTex(da, r.defaults.WhiteSRGB())
		key.dAlbSamp = r.pickSamp(das)
		key.dNormTex = r.pickTex(dn, r.defaults.FlatNormal())
		key.dNormSamp = r.pickSamp(dns)
		key.dMaskTex = r.pickTex(dm, r.defaults.WhiteLinear())
		key.dMaskSamp = r.pickSamp(dms)
		addPair(key.dAlbTex, key.dAlbSamp)
		addPair(key.dNormTex, key.dNormSamp)
		addPair(key.dMaskTex, key.dMaskSamp)
	}
	if extraFlags&SurfaceMapFlagFlowMap != 0 {
		var ft *GPUTexture
		var fs *GPUSampler
		if m.Features.Anisotropy != nil {
			ft, fs = m.Features.Anisotropy.FlowMap, m.Features.Anisotropy.FlowSampler
		}
		key.flowTex = r.pickTex(ft, r.defaults.WhiteLinear())
		key.flowSamp = r.pickSamp(fs)
		addPair(key.flowTex, key.flowSamp)
	}
	if extraFlags&SurfaceMapFlagEnvMap != 0 {
		if m.EnvMap == nil || !m.EnvMap.Valid() {
			return nil, fmt.Errorf("%w: invalid EnvMap cubemap", ErrInvalidMaterial)
		}
		key.envTex = m.EnvMap.Texture()
		key.envSamp = m.EnvMap.Sampler()
		addPair(key.envTex, key.envSamp)
	}

	if bg, ok := r.extraBGs[key]; ok && bg != nil && bg.Valid() {
		return bg, nil
	}
	var bg *gpu.BindGroup
	runInScope(r.bgScope, func() {
		bg, err = r.dev.CreateBindGroupDesc(r.bgScope, gpu.BindGroupDesc{
			Label:   fmt.Sprintf("%s.extra.bg.%x", r.label, uint32(extraFlags)),
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		return nil, err
	}
	r.extraBGs[key] = bg
	return bg, nil
}

func (r *SurfaceMapRenderer) encodeDrawUniform(dst []byte, d SurfaceMapDraw) []byte {
	dst = dst[:SurfaceMapUniformSize]
	putF32 := func(off int, v float32) {
		if !finite(v) {
			v = 0
		}
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	putMat4 := func(off int, mat math3d.Mat4) {
		for i := range 16 {
			putF32(off+i*4, mat[i])
		}
	}
	boolF := func(b bool) float32 {
		if b {
			return 1
		}
		return 0
	}

	model := d.Model
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	normMat := normalMatrixFromModel(model)
	putMat4(0, model)
	putMat4(64, normMat)

	m := d.Material
	// base_color_factor (128)
	putF32(128, m.BaseColorFactor[0])
	putF32(132, m.BaseColorFactor[1])
	putF32(136, m.BaseColorFactor[2])
	putF32(140, m.BaseColorFactor[3])
	// emissive_factor (144): rgb + normal_scale
	putF32(144, m.EmissiveFactor[0])
	putF32(148, m.EmissiveFactor[1])
	putF32(152, m.EmissiveFactor[2])
	putF32(156, m.NormalScale)
	// params (160)
	putF32(160, m.MetallicFactor)
	putF32(164, m.RoughnessFactor)
	putF32(168, m.OcclusionStrength)
	putF32(172, m.AlphaCutoff)
	// flags (176)
	putF32(176, float32(m.AlphaMode))
	putF32(180, boolF(m.DoubleSided))
	putF32(184, boolF(m.NormalTexture != nil))
	putF32(188, boolF(m.EmissiveTexture != nil))
	// surface_params (192)
	putF32(192, m.BumpScale)
	putF32(196, m.DisplacementScale)
	putF32(200, m.DisplacementBias)
	putF32(204, m.EffectiveDetailNormalScale())

	// aniso_detail (208)
	var anisoStr, anisoRot, detailBlend float32
	if m.Features.Anisotropy != nil {
		anisoStr = sanitizeAnisoStrength(m.Features.Anisotropy.Strength)
		anisoRot = sanitizeAnisoRotation(m.Features.Anisotropy.Rotation)
	}
	if m.Features.Detail != nil {
		detailBlend = float32(m.Features.Detail.Blend)
	}
	putF32(208, anisoStr)
	putF32(212, anisoRot)
	putF32(216, detailBlend)
	putF32(220, m.EffectiveEnvMapIntensity())

	// env_rot_quat (224)
	eq := m.EffectiveEnvMapRotation()
	putF32(224, eq.X)
	putF32(228, eq.Y)
	putF32(232, eq.Z)
	putF32(236, eq.W)

	// env_params (240)
	var envMaxLOD float32
	if m.EnvMap != nil {
		envMaxLOD = m.EnvMap.MaxLOD()
	}
	putF32(240, envMaxLOD)
	putF32(244, r.outputMode)
	putF32(248, boolF(m.BumpMap != nil && finite(m.BumpScale) && m.BumpScale != 0))
	putF32(252, boolF(m.EnvMap != nil))

	light := d.Light
	if light == (MaterialLight{}) {
		light = DefaultMaterialLight()
	}
	lDir := light.Direction
	if lDir.LenSq() > 1e-12 {
		lDir = lDir.Norm()
	} else {
		lDir = DefaultMaterialLight().Direction
	}
	hasDetAlb := m.Features.Detail != nil && m.Features.Detail.Albedo != nil
	hasDetNorm := m.Features.Detail != nil && m.Features.Detail.Normal != nil
	hasDetMask := m.Features.Detail != nil && m.Features.Detail.Mask != nil
	hasFlow := m.Features.Anisotropy != nil && m.Features.Anisotropy.FlowMap != nil

	// light_dir (256), light_color (272), sky_color (288), ground_color (304)
	putF32(256, lDir.X)
	putF32(260, lDir.Y)
	putF32(264, lDir.Z)
	putF32(268, boolF(hasDetAlb))

	putF32(272, light.Color.X)
	putF32(276, light.Color.Y)
	putF32(280, light.Color.Z)
	putF32(284, boolF(hasDetNorm))

	putF32(288, light.SkyColor.X)
	putF32(292, light.SkyColor.Y)
	putF32(296, light.SkyColor.Z)
	putF32(300, boolF(hasDetMask))

	putF32(304, light.GroundColor.X)
	putF32(308, light.GroundColor.Y)
	putF32(312, light.GroundColor.Z)
	putF32(316, boolF(hasFlow))

	// uv_rows (320..639)
	slots := m.SlotUVs.Sanitized().allSlots()
	if m.EffectiveDetailUVSet() == 1 && slots[surfaceSlotDetail].UVSet == 0 {
		slots[surfaceSlotDetail].UVSet = 1
	}
	for i, slot := range slots {
		slot.EncodeRows(dst[320+i*32 : 320+(i+1)*32])
	}
	return dst
}

// Draw validates d, allocates a dynamic uniform slot, uploads uniforms, binds
// the matching lazy pipeline variant and bind groups, and records the draw into
// pass (caller must have already bound [CameraGroup]). Never calls dev.Submit.
func (r *SurfaceMapRenderer) Draw(pass *gpu.RenderPass, d SurfaceMapDraw) error {
	if !r.Valid() {
		return fmt.Errorf("%w: renderer is closed or device is lost", ErrInvalidSurfaceMaps)
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidSurfaceMaps)
	}
	if d.ColoredMesh == nil && d.Mesh == nil {
		return fmt.Errorf("%w: draw requires Mesh or ColoredMesh", ErrInvalidSurfaceMaps)
	}
	if d.ColoredMesh != nil && !d.ColoredMesh.Valid() {
		return fmt.Errorf("%w: ColoredMesh is not valid", ErrInvalidSurfaceMaps)
	}
	if d.ColoredMesh == nil && !d.Mesh.Valid() {
		return fmt.Errorf("%w: Mesh is not valid", ErrInvalidSurfaceMaps)
	}
	if err := d.Material.Validate(); err != nil {
		return err
	}
	if d.UV2Buffer != nil && !d.UV2Buffer.Valid() {
		return fmt.Errorf("%w: UV2Buffer is not valid", ErrInvalidSurfaceMaps)
	}
	if d.TangentBuffer != nil && !d.TangentBuffer.Valid() {
		return fmt.Errorf("%w: TangentBuffer is not valid", ErrInvalidSurfaceMaps)
	}
	hasUV2 := d.UV2Buffer != nil
	hasTangents := d.TangentBuffer != nil
	hasColors := d.ColoredMesh != nil
	flags := SurfaceMapFlagsForMaterial(d.Material, hasUV2, hasColors, hasTangents)

	// Resolve pipeline and extra bind group before allocating a ring slot so setup errors never burn slots.
	pipe, err := r.pipelineFor(surfaceMapPipeKey{
		flags:       flags,
		alphaMode:   d.Material.AlphaMode,
		doubleSided: d.Material.DoubleSided,
		mirrored:    d.Mirrored,
	})
	if err != nil {
		return err
	}
	var extraBG *gpu.BindGroup
	if flags.HasExtraGroup() {
		extraBG, err = r.extraBindGroupFor(flags, d.Material)
		if err != nil {
			return err
		}
	}

	if r.ringNext >= r.ringCap {
		if !r.frameStarted && r.ringCap >= surfaceMapMaxUnframedRingCap {
			r.ringNext = 0
			for len(r.retired) > surfaceMapMaxUnframedRetired {
				ret := &r.retired[0]
				untrackGPUResource(ret.trackID)
				for _, bg := range ret.bgs {
					if bg != nil {
						_ = bg.Close()
					}
				}
				if ret.buf != nil {
					_ = ret.buf.Close()
				}
				if ret.scope != nil {
					ret.scope.Dispose()
				}
				*ret = surfaceMapRetired{}
				r.retired = r.retired[1:]
			}
		} else {
			newCap := r.ringCap * 2
			if newCap < surfaceMapDefaultRingCap {
				newCap = surfaceMapDefaultRingCap
			}
			if err := r.allocRing(newCap); err != nil {
				return err
			}
		}
	}
	matBG, err := r.materialBindGroupFor(d.Material)
	if err != nil {
		return err
	}
	slot := r.ringNext
	r.ringNext++

	encoded := r.encodeDrawUniform(r.scratch[:], d)
	offset := uint64(slot) * r.stride
	r.dev.WriteBuffer(r.ringBuf, offset, encoded)

	pass.SetPipeline(pipe)
	pass.SetBindGroup(SurfaceMapMaterialGroup, matBG, uint32(offset))
	if extraBG != nil {
		pass.SetBindGroup(SurfaceMapExtraGroup, extraBG)
	}

	vbSlot := uint32(1)
	if flags&SurfaceMapFlagUV2 != 0 {
		pass.SetVertexBuffer(vbSlot, d.UV2Buffer, 0)
		vbSlot++
	}
	if flags&SurfaceMapFlagTangents != 0 {
		pass.SetVertexBuffer(vbSlot, d.TangentBuffer, 0)
	}
	if d.ColoredMesh != nil {
		d.ColoredMesh.Draw(pass)
	} else {
		d.Mesh.Draw(pass)
	}
	return nil
}

func normalMatrixFromModel(model math3d.Mat4) math3d.Mat4 {
	if inv, ok := model.Inverse(); ok {
		return inv.Transpose()
	}
	return math3d.Mat4Identity()
}
