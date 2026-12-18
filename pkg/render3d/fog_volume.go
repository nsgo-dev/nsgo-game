package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// FogVolumeShape selects the analytic local fog volume primitive.
type FogVolumeShape uint8

const (
	// FogBox is a unit cube spanning [-0.5, 0.5]^3 in local space.
	FogBox FogVolumeShape = iota
	// FogEllipsoid is a unit-diameter sphere (radius 0.5) centered at the origin in local space.
	FogEllipsoid
	// FogCylinder is a Y-axis unit cylinder (radius 0.5, height 1 in [-0.5, 0.5]) in local space.
	FogCylinder
)

// String returns the shape's lowercase name ("box", "ellipsoid", "cylinder") or "unknown" for out-of-range values.
func (s FogVolumeShape) String() string {
	switch s {
	case FogBox:
		return "box"
	case FogEllipsoid:
		return "ellipsoid"
	case FogCylinder:
		return "cylinder"
	default:
		return "unknown"
	}
}

// FogVolume is an analytic local fog region composited over opaque scene depth.
//
// In local space every shape fits inside [-0.5, 0.5]^3 so Transform's scale reads directly as world-space meters (matching scenemodel primitives). Color and Emission are linear RGB. Density is the extinction coefficient in inverse world units. HeightFalloff is the vertical exponential decay rate above the volume's bottom (local y = -0.5, scaled by the local Y axis length). EdgeFade softens density smoothly over that fraction of the local half-extent inward from the shape boundary. Anisotropy sets the Henyey-Greenstein scattering phase asymmetry in [-1, 1] (0 is isotropic, positive favors forward scattering toward the directional light).
type FogVolume struct {
	Shape         FogVolumeShape
	Transform     math3d.Mat4
	Density       float32
	Color         [3]float32
	Emission      [3]float32
	HeightFalloff float32
	EdgeFade      float32
	Anisotropy    float32
	// DensityVolume, when non-nil, switches this volume from analytic constant-density integration
	// to fixed-step 3D density-texture ray marching (with optional fire emission).
	DensityVolume *FogVolumeDensity
}

// Validate checks the shape, the density, the finite color, emission and controls, and that the transform is finite and invertible.
func (v FogVolume) Validate() error {
	if v.Shape > FogCylinder {
		return fmt.Errorf("%w: invalid fog volume shape %d", ErrInvalidFog, v.Shape)
	}
	if !finite(v.Density) || v.Density < 0 {
		return fmt.Errorf("%w: fog volume density must be finite and non-negative", ErrInvalidFog)
	}
	if !finite(v.HeightFalloff) || v.HeightFalloff < 0 || !finite(v.EdgeFade) || v.EdgeFade < 0 || !finite(v.Anisotropy) || v.Anisotropy < -1 || v.Anisotropy > 1 {
		return fmt.Errorf("%w: invalid fog volume controls", ErrInvalidFog)
	}
	for _, c := range v.Color {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: fog volume color must be finite and non-negative", ErrInvalidFog)
		}
	}
	for _, c := range v.Emission {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: fog volume emission must be finite and non-negative", ErrInvalidFog)
		}
	}
	for _, m := range v.Transform {
		if !finite(m) {
			return fmt.Errorf("%w: fog volume transform must be finite", ErrInvalidFog)
		}
	}
	// A pass intersects the view ray with the shape in its local space, so the transform has to be finite and have a finite float32 inverse.
	if _, _, _, ok := fogVolumeNormalizedModel(v.Transform); !ok {
		return fmt.Errorf("%w: fog volume transform is not invertible", ErrInvalidFog)
	}
	if v.DensityVolume != nil {
		if err := v.DensityVolume.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Sanitized returns a copy of v with non-finite values replaced by safe defaults, negative magnitudes clamped to 0, Anisotropy clamped to [-1, 1], unknown shapes mapped to [FogBox], and non-finite or singular transforms replaced by [math3d.Mat4Identity].
func (v FogVolume) Sanitized() FogVolume {
	if v.Shape > FogCylinder {
		v.Shape = FogBox
	}
	if !finite(v.Density) || v.Density < 0 {
		v.Density = 0
	}
	if !finite(v.HeightFalloff) || v.HeightFalloff < 0 {
		v.HeightFalloff = 0
	}
	if !finite(v.EdgeFade) || v.EdgeFade < 0 {
		v.EdgeFade = 0
	}
	if !finite(v.Anisotropy) {
		v.Anisotropy = 0
	} else {
		v.Anisotropy = fogClamp(v.Anisotropy, -1, 1)
	}
	for i := range v.Color {
		if !finite(v.Color[i]) || v.Color[i] < 0 {
			v.Color[i] = 0
		}
	}
	for i := range v.Emission {
		if !finite(v.Emission[i]) || v.Emission[i] < 0 {
			v.Emission[i] = 0
		}
	}
	if _, _, _, ok := fogVolumeNormalizedModel(v.Transform); !ok {
		v.Transform = math3d.Mat4Identity()
	}
	return v
}

// WorldBounds returns the world-space AABB enclosing v's local [-0.5, 0.5]^3 volume. Non-finite transforms fall back to the unit cube at the origin.
func (v FogVolume) WorldBounds() math3d.AABB {
	s := v.Sanitized()
	local := math3d.AABB{
		Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	}
	return local.Transform(s.Transform)
}

// DrawItem builds a [BlendAlphaBlend] [DrawItem] for sorting v back-to-front alongside transparent draws through [Queue].
func (v FogVolume) DrawItem(id uint64, pipelineID uint32) DrawItem {
	s := v.Sanitized()
	return DrawItem{
		ID:          id,
		PipelineID:  pipelineID,
		Blend:       BlendAlphaBlend,
		Transform:   s.Transform,
		WorldBounds: s.WorldBounds(),
		Triangles:   12,
		Vertices:    8,
	}
}

// fogVolumeNormalizedModel returns a positive-determinant model matrix representing the same symmetric volume as m, its inverse, and the local Y height scale (length of column 1). Flipping column 0 when Det < 0 preserves all three symmetric shapes while keeping back-face culling (CullFront) consistent on mirrored transforms.
func fogVolumeNormalizedModel(m math3d.Mat4) (model, invModel math3d.Mat4, heightScale float32, ok bool) {
	for _, f := range m {
		if !finite(f) {
			return math3d.Mat4{}, math3d.Mat4{}, 0, false
		}
	}
	model = m
	if model.Det() < 0 {
		model[0] = -model[0]
		model[1] = -model[1]
		model[2] = -model[2]
		model[3] = -model[3]
	}
	invModel, ok = model.Inverse()
	if !ok {
		return math3d.Mat4{}, math3d.Mat4{}, 0, false
	}
	for _, f := range invModel {
		if !finite(f) {
			return math3d.Mat4{}, math3d.Mat4{}, 0, false
		}
	}
	heightScale = math3d.Vec3{X: model[4], Y: model[5], Z: model[6]}.Len()
	if !finite(heightScale) || heightScale < 0 {
		heightScale = 0
	}
	return model, invModel, heightScale, true
}

// FogVolumePhaseHG evaluates the isotropic-normalized Henyey-Greenstein phase function
// (1 - g^2) / (1 + g^2 - 2*g*cosTheta)^(3/2), where g is anisotropy clamped to [-0.95, 0.95]
// and cosTheta = dot(rayDir, toLight) is clamped to [-1, 1]. Isotropic scattering (anisotropy = 0)
// returns 1.0; positive anisotropy increases forward scattering when looking toward the light.
func FogVolumePhaseHG(cosTheta, anisotropy float32) float32 {
	if !finite(cosTheta) {
		cosTheta = 0
	}
	if !finite(anisotropy) {
		anisotropy = 0
	}
	g := fogClamp(anisotropy, -0.95, 0.95)
	ct := fogClamp(cosTheta, -1, 1)
	g2 := g * g
	denom := 1 + g2 - 2*g*ct
	if denom < 1e-4 {
		denom = 1e-4
	}
	return (1 - g2) / float32(math.Pow(float64(denom), 1.5))
}

// FogVolumeEval is the CPU reference result of integrating a [FogVolume] along a view ray, matching [FogVolumeWGSL].
type FogVolumeEval struct {
	// Radiance is the premultiplied linear RGB light added by the volume: (Color * light + Emission) * (1 - Transmittance).
	Radiance math3d.Vec3
	// Transmittance is exp(-OpticalDepth) in [0, 1].
	Transmittance float32
	// OpticalDepth is the integrated optical depth tau >= 0 along the clipped ray segment.
	OpticalDepth float32
	// TEnter and TExit are the clipped ray distances [t0, t1] in world units along the unit ray direction (TExit <= TEnter on miss).
	TEnter float32
	TExit  float32
}

// Composite blends the fog volume result over dstLinear using premultiplied alpha compositing:
// dstLinear * Transmittance + Radiance.
func (e FogVolumeEval) Composite(dstLinear math3d.Vec3) math3d.Vec3 {
	return dstLinear.Scale(e.Transmittance).Add(e.Radiance)
}

// IntersectRay analytically intersects the world-space ray rayOrigin + rayDir*t (rayDir need not be unit length,
// though t is measured in world units when rayDir is normalized) with v's shape in local space.
// Returns the unclipped interval [tEnter, tExit] where tEnter may be negative when rayOrigin lies inside v.
func (v FogVolume) IntersectRay(rayOrigin, rayDir math3d.Vec3) (tEnter, tExit float32, hit bool) {
	if !finite3(rayOrigin) || !finite3(rayDir) {
		return 0, 0, false
	}
	dirLen := rayDir.Len()
	if !finite(dirLen) || dirLen <= 1e-8 {
		return 0, 0, false
	}
	rd := rayDir.Scale(1 / dirLen)
	s := v.Sanitized()
	_, invModel, _, ok := fogVolumeNormalizedModel(s.Transform)
	if !ok {
		return 0, 0, false
	}
	o, d := fogVolumeLocalRay(invModel, rayOrigin, rd)
	return fogVolumeIntersectLocal(s.Shape, o, d)
}

func fogVolumeLocalRay(invModel math3d.Mat4, roWorld, rdWorld math3d.Vec3) (o, d math3d.Vec3) {
	// Normalized local coordinates [-1, 1] = 2 * [-0.5, 0.5].
	roLocal := invModel.TransformPoint(roWorld)
	rdLocal := invModel.TransformDir(rdWorld)
	return roLocal.Scale(2), rdLocal.Scale(2)
}

func fogVolumeIntersectLocal(shape FogVolumeShape, o, d math3d.Vec3) (tEnter, tExit float32, hit bool) {
	if !finite3(o) || !finite3(d) {
		return 0, 0, false
	}
	const big = float32(1e30)
	switch shape {
	case FogBox:
		tMin := -big
		tMax := big
		axes := [3][2]float32{{o.X, d.X}, {o.Y, d.Y}, {o.Z, d.Z}}
		for _, ax := range axes {
			oi, di := ax[0], ax[1]
			if float32(math.Abs(float64(di))) < 1e-8 {
				if float32(math.Abs(float64(oi))) > 1 {
					return 0, 0, false
				}
				continue
			}
			invD := 1 / di
			t0 := (-1 - oi) * invD
			t1 := (1 - oi) * invD
			if !finite(t0) || !finite(t1) {
				return 0, 0, false
			}
			if t0 > t1 {
				t0, t1 = t1, t0
			}
			if t0 > tMin {
				tMin = t0
			}
			if t1 < tMax {
				tMax = t1
			}
		}
		if !finite(tMin) || !finite(tMax) || !(tMax > tMin) {
			return 0, 0, false
		}
		return tMin, tMax, true

	case FogEllipsoid:
		a := d.Dot(d)
		if !finite(a) || a <= 1e-12 {
			return 0, 0, false
		}
		b := o.Dot(d)
		c := o.Dot(o) - 1
		disc := b*b - a*c
		if !finite(disc) || !(disc > 0) {
			return 0, 0, false
		}
		s := float32(math.Sqrt(float64(disc)))
		tMin := (-b - s) / a
		tMax := (-b + s) / a
		if !finite(tMin) || !finite(tMax) || !(tMax > tMin) {
			return 0, 0, false
		}
		return tMin, tMax, true

	case FogCylinder:
		a := d.X*d.X + d.Z*d.Z
		b := o.X*d.X + o.Z*d.Z
		c := o.X*o.X + o.Z*o.Z - 1
		tCylMin := -big
		tCylMax := big
		if !finite(a) || !finite(b) || !finite(c) {
			return 0, 0, false
		}
		if a <= 1e-12 {
			if c > 0 {
				return 0, 0, false
			}
		} else {
			disc := b*b - a*c
			if !finite(disc) || !(disc > 0) {
				return 0, 0, false
			}
			s := float32(math.Sqrt(float64(disc)))
			tCylMin = (-b - s) / a
			tCylMax = (-b + s) / a
		}
		tYMin := -big
		tYMax := big
		if float32(math.Abs(float64(d.Y))) < 1e-8 {
			if float32(math.Abs(float64(o.Y))) > 1 {
				return 0, 0, false
			}
		} else {
			invDY := 1 / d.Y
			ty0 := (-1 - o.Y) * invDY
			ty1 := (1 - o.Y) * invDY
			if !finite(ty0) || !finite(ty1) {
				return 0, 0, false
			}
			if ty0 > ty1 {
				ty0, ty1 = ty1, ty0
			}
			tYMin, tYMax = ty0, ty1
		}
		tMin := tCylMin
		if tYMin > tMin {
			tMin = tYMin
		}
		tMax := tCylMax
		if tYMax < tMax {
			tMax = tYMax
		}
		if !finite(tMin) || !finite(tMax) || !(tMax > tMin) {
			return 0, 0, false
		}
		return tMin, tMax, true

	default:
		return 0, 0, false
	}
}

func fogVolumeSmoothstep(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := fogClamp((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}

func fogVolumeSurfaceDist(shape FogVolumeShape, q math3d.Vec3) float32 {
	switch shape {
	case FogBox:
		ax := float32(math.Abs(float64(q.X)))
		ay := float32(math.Abs(float64(q.Y)))
		az := float32(math.Abs(float64(q.Z)))
		m := ax
		if ay > m {
			m = ay
		}
		if az > m {
			m = az
		}
		return fogClamp(1-m, 0, 1)
	case FogEllipsoid:
		return fogClamp(1-q.Len(), 0, 1)
	case FogCylinder:
		r := float32(math.Sqrt(float64(q.X*q.X + q.Z*q.Z)))
		ay := float32(math.Abs(float64(q.Y)))
		m := r
		if ay > m {
			m = ay
		}
		return fogClamp(1-m, 0, 1)
	default:
		return 0
	}
}

// 4-point Gauss-Legendre quadrature nodes and weights on [0, 1] for smooth edge-fade integration.
var (
	fogVolGLNodes   = [4]float32{0.069431844, 0.330009478, 0.669990522, 0.930568156}
	fogVolGLWeights = [4]float32{0.173927423, 0.326072577, 0.326072577, 0.173927423}
)

// EvaluateRay is the CPU reference evaluation of v along the world-space ray starting at rayOrigin in direction rayDir,
// clipped at maxDist (e.g. distance to opaque scene geometry, or math.Inf(1) for the sky), lit by lights.Ambient
// and lights.Directional[0] with Henyey-Greenstein phase and full shadow visibility (1.0).
func (v FogVolume) EvaluateRay(rayOrigin, rayDir math3d.Vec3, maxDist float32, lights LightRig) FogVolumeEval {
	return v.EvaluateRayShadowed(rayOrigin, rayDir, maxDist, lights, 1)
}

// EvaluateRayShadowed is [FogVolume.EvaluateRay] with an explicit directional light shadow visibility factor in [0, 1].
func (v FogVolume) EvaluateRayShadowed(rayOrigin, rayDir math3d.Vec3, maxDist float32, lights LightRig, shadowVis float32) FogVolumeEval {
	if isNaN32(shadowVis) {
		shadowVis = 1
	} else {
		shadowVis = fogClamp(shadowVis, 0, 1)
	}
	return v.evaluateRayCore(rayOrigin, rayDir, maxDist, lights, shadowVis, nil, ShadowUniforms{}, 0)
}

// EvaluateRayWithShadowGrid is [FogVolume.EvaluateRay] sampling shadowGrid at shadowSamples stratified points along
// the clipped segment [t0, t1] (clamped to [0, MaxFogVolumeShadowSamples]), matching [FogVolumeWGSL]'s light-shaft sampling.
func (v FogVolume) EvaluateRayWithShadowGrid(rayOrigin, rayDir math3d.Vec3, maxDist float32, lights LightRig, shadowGrid *ShadowDepthGrid, shadowUniforms ShadowUniforms, shadowSamples int) FogVolumeEval {
	if shadowGrid == nil || shadowSamples <= 0 {
		return v.EvaluateRay(rayOrigin, rayDir, maxDist, lights)
	}
	if shadowSamples > MaxFogVolumeShadowSamples {
		shadowSamples = MaxFogVolumeShadowSamples
	}
	return v.evaluateRayCore(rayOrigin, rayDir, maxDist, lights, 1, shadowGrid, shadowUniforms, shadowSamples)
}

func (v FogVolume) evaluateRayCore(rayOrigin, rayDir math3d.Vec3, maxDist float32, lights LightRig, constShadowVis float32, shadowGrid *ShadowDepthGrid, shadowU ShadowUniforms, shadowSamples int) FogVolumeEval {
	if v.DensityVolume != nil {
		return v.evaluateDensityRayCore(rayOrigin, rayDir, maxDist, lights, constShadowVis, shadowGrid, shadowU, shadowSamples)
	}
	miss := FogVolumeEval{Transmittance: 1}
	if !finite3(rayOrigin) || !finite3(rayDir) {
		return miss
	}
	dirLen := rayDir.Len()
	if !finite(dirLen) || dirLen <= 1e-8 {
		return miss
	}
	if isNaN32(maxDist) || maxDist <= 0 {
		return miss
	}
	rd := rayDir.Scale(1 / dirLen)
	s := v.Sanitized()
	if s.Density <= 0 {
		return miss
	}
	_, invModel, heightScale, ok := fogVolumeNormalizedModel(s.Transform)
	if !ok {
		return miss
	}
	o, d := fogVolumeLocalRay(invModel, rayOrigin, rd)
	tEnter, tExit, hit := fogVolumeIntersectLocal(s.Shape, o, d)
	if !hit {
		return miss
	}
	t0 := tEnter
	if t0 < 0 {
		t0 = 0
	}
	t1 := tExit
	if !isInf32(maxDist) && maxDist < t1 {
		t1 = maxDist
	}
	if t1 <= t0 {
		return miss
	}
	segLen := t1 - t0

	// Closed-form exponential height falloff integral along [t0, t1], matching FogWGSL.
	var heightIntegral float32 = 1
	if s.HeightFalloff > 0 && heightScale > 0 {
		q0y := fogClamp(o.Y+d.Y*t0, -1, 1)
		q1y := fogClamp(o.Y+d.Y*t1, -1, 1)
		h0 := (q0y + 1) * 0.5 * heightScale
		h1 := (q1y + 1) * 0.5 * heightScale
		hMin := h0
		if h1 < hMin {
			hMin = h1
		}
		delta := float32(math.Abs(float64(h1 - h0)))
		u := s.HeightFalloff * delta
		var avgExp float32 = 1
		if u < 0.05 {
			u2 := u * u
			avgExp = 1 - 0.5*u + u2/6 - (u2*u)/24
		} else {
			uClamped := u
			if !finite(uClamped) || uClamped > 80 {
				uClamped = 80
			}
			avgExp = (1 - float32(math.Exp(float64(-uClamped)))) / u
		}
		expArg := fogClamp(-s.HeightFalloff*hMin, -80, 0)
		heightIntegral = float32(math.Exp(float64(expArg))) * avgExp
	}

	// Smooth edge fade by distance to the shape boundary (4-point Gauss-Legendre along [t0, t1]).
	var edgeFactor float32 = 1
	if s.EdgeFade > 0 {
		var sum float32
		for i := range 4 {
			t := t0 + segLen*fogVolGLNodes[i]
			q := o.Add(d.Scale(t))
			dist := fogVolumeSurfaceDist(s.Shape, q)
			sum += fogVolGLWeights[i] * fogVolumeSmoothstep(0, s.EdgeFade, dist)
		}
		edgeFactor = fogClamp(sum, 0, 1)
	}

	tau := s.Density * segLen * heightIntegral * edgeFactor
	if !finite(tau) || tau < 0 {
		tau = 0
	} else if tau > 80 {
		tau = 80
	}
	transmittance := fogClamp(float32(math.Exp(float64(-tau))), 0, 1)
	alpha := fogClamp(1-transmittance, 0, 1)

	// Lighting: ambient + first directional light with Henyey-Greenstein phase and optional shadow visibility.
	lightRGB := fogVolumeExtractAmbient(lights)
	if dirToLight, dirCol, ok := fogVolumeExtractFirstDirectional(lights); ok {
		cosTheta := rd.Dot(dirToLight)
		phase := FogVolumePhaseHG(cosTheta, s.Anisotropy)
		shadowVis := constShadowVis
		if shadowGrid != nil && shadowSamples > 0 {
			shadowVis = fogVolumeSampleShadowGrid(rayOrigin, rd, t0, t1, shadowGrid, shadowU, shadowSamples)
		}
		lightRGB = lightRGB.Add(dirCol.Scale(phase * shadowVis))
	}

	rad := math3d.Vec3{
		X: (s.Color[0]*lightRGB.X + s.Emission[0]) * alpha,
		Y: (s.Color[1]*lightRGB.Y + s.Emission[1]) * alpha,
		Z: (s.Color[2]*lightRGB.Z + s.Emission[2]) * alpha,
	}
	return FogVolumeEval{
		Radiance:      rad,
		Transmittance: transmittance,
		OpticalDepth:  tau,
		TEnter:        t0,
		TExit:         t1,
	}
}

func fogVolumeExtractAmbient(lights LightRig) math3d.Vec3 {
	amb := lights.Ambient
	intensity := amb.Intensity
	if !finite(intensity) || intensity < 0 {
		intensity = 0
	}
	col := amb.Color
	for _, c := range [...]*float32{&col.X, &col.Y, &col.Z} {
		if !finite(*c) || *c < 0 {
			*c = 0
		}
	}
	return col.Scale(intensity)
}

func fogVolumeExtractFirstDirectional(lights LightRig) (toLight, color math3d.Vec3, ok bool) {
	if len(lights.Directional) == 0 {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	dl := lights.Directional[0]
	if !finite3(dl.Direction) || dl.Direction.LenSq() <= minLightDirLenSq {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	intensity := dl.Intensity
	if !finite(intensity) || intensity <= 0 {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	col := dl.Color
	for _, c := range [...]*float32{&col.X, &col.Y, &col.Z} {
		if !finite(*c) || *c < 0 {
			*c = 0
		}
	}
	// Direction travels from light toward scene; toLight points toward the light.
	return dl.Direction.Norm().Scale(-1), col.Scale(intensity), true
}

func fogVolumeSampleShadowGrid(ro, rd math3d.Vec3, t0, t1 float32, grid *ShadowDepthGrid, u ShadowUniforms, samples int) float32 {
	if grid == nil || samples <= 0 || grid.Width <= 0 || grid.Height <= 0 || len(grid.Depths) < grid.Width*grid.Height {
		return 1
	}
	u = sanitizeShadowUniforms(u)
	strength := u.Strength
	if strength <= 0 {
		return 1
	}
	var sum float32
	invN := 1 / float32(samples)
	for i := range samples {
		frac := (float32(i) + 0.5) * invN
		p := ro.Add(rd.Scale(t0 + (t1-t0)*frac))
		clip := u.LightViewProj.MulVec4(p.Vec4(1))
		if !finite(clip.W) || float32(math.Abs(float64(clip.W))) < 1e-8 {
			sum += 1
			continue
		}
		invW := 1 / clip.W
		ndcX, ndcY, ndcZ := clip.X*invW, clip.Y*invW, clip.Z*invW
		uvX := ndcX*0.5 + 0.5
		uvY := 0.5 - ndcY*0.5
		if uvX < 0 || uvX > 1 || uvY < 0 || uvY > 1 || ndcZ < 0 || ndcZ > 1 {
			sum += 1
			continue
		}
		ref := fogClamp(ndcZ-u.DepthBias, 0, 1)
		vis := sampleShadowGridCompareNearest(*grid, uvX, uvY, ref)
		sum += 1 + (vis-1)*strength
	}
	return sum * invN
}
