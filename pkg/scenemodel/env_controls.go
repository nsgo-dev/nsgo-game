package scenemodel

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// envControlsState holds runtime environment and skybox presentation controls on [Renderer].
type envControlsState struct {
	envRot          math3d.Quat
	skyRot          math3d.Quat
	hasCustomSkyRot bool
	bgBlurriness    float32
	bgIntensity     float32
	grounded        render3d.GroundedSkyboxParams

	cachedSHBase render3d.IrradianceSH
	cachedSHRot  math3d.Quat
	cachedSH     render3d.IrradianceSH
	hasCachedSH  bool
}

func sanitizeEnvQuat(q math3d.Quat) math3d.Quat {
	if math.IsNaN(float64(q.X)) || math.IsInf(float64(q.X), 0) ||
		math.IsNaN(float64(q.Y)) || math.IsInf(float64(q.Y), 0) ||
		math.IsNaN(float64(q.Z)) || math.IsInf(float64(q.Z), 0) ||
		math.IsNaN(float64(q.W)) || math.IsInf(float64(q.W), 0) {
		return math3d.QuatIdentity()
	}
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	l2 := x*x + y*y + z*z + w*w
	if l2 <= 1e-12 {
		return math3d.QuatIdentity()
	}
	inv := 1.0 / math.Sqrt(l2)
	return math3d.Quat{
		X: float32(x * inv),
		Y: float32(y * inv),
		Z: float32(z * inv),
		W: float32(w * inv),
	}
}

func sanitizeBlurriness(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func sanitizeBGIntensity(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v <= 0 {
		return 0
	}
	return v
}

func envInvRotRows(q math3d.Quat) [3][3]float32 {
	qn := sanitizeEnvQuat(q)
	if qn.X == 0 && qn.Y == 0 && qn.Z == 0 && (qn.W == 1 || qn.W == -1) {
		return [3][3]float32{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	}
	qx, qy, qz, qw := float64(qn.X), float64(qn.Y), float64(qn.Z), float64(qn.W)
	xx, yy, zz := qx*qx, qy*qy, qz*qz
	xy, xz, yz := qx*qy, qx*qz, qy*qz
	wx, wy, wz := qw*qx, qw*qy, qw*qz

	r00 := float32(1 - 2*(yy+zz))
	r01 := float32(2 * (xy - wz))
	r02 := float32(2 * (xz + wy))
	r10 := float32(2 * (xy + wz))
	r11 := float32(1 - 2*(xx+zz))
	r12 := float32(2 * (yz - wx))
	r20 := float32(2 * (xz - wy))
	r21 := float32(2 * (yz + wx))
	r22 := float32(1 - 2*(xx+yy))
	return [3][3]float32{
		{r00, r10, r20},
		{r01, r11, r21},
		{r02, r12, r22},
	}
}

func (r *Renderer) initEnvControls() {
	if r == nil {
		return
	}
	bgIntensity := float32(1)
	var bgBlur float32
	var grounded render3d.GroundedSkyboxParams
	if r.built != nil {
		env := &r.built.Environment
		bgBlur = sanitizeBlurriness(env.BackgroundBlurriness)
		if env.hasBackgroundIntensity || env.BackgroundIntensity > 0 {
			bgIntensity = sanitizeBGIntensity(env.BackgroundIntensity)
		}
		grounded = env.GroundedSkybox.Sanitize()
	}
	r.envCtrl = envControlsState{
		envRot:       math3d.QuatIdentity(),
		skyRot:       math3d.QuatIdentity(),
		bgBlurriness: bgBlur,
		bgIntensity:  bgIntensity,
		grounded:     grounded,
	}
}

// SetBackgroundBlurriness sets the runtime skybox backdrop blur factor in [0, 1],
// sampling higher mip levels of the skybox cubemap smoothly without affecting PBR IBL lighting
// or allocating any GPU cubemaps. Values outside [0, 1] are clamped; non-finite values reset to 0.
func (r *Renderer) SetBackgroundBlurriness(blurriness float32) {
	if r == nil || r.closed {
		return
	}
	r.envCtrl.bgBlurriness = sanitizeBlurriness(blurriness)
}

// BackgroundBlurriness returns the current runtime skybox backdrop blur factor in [0, 1].
func (r *Renderer) BackgroundBlurriness() float32 {
	if r == nil || r.closed {
		return 0
	}
	return r.envCtrl.bgBlurriness
}

// SetBackgroundIntensity sets the independent radiance multiplier applied to the skybox
// backdrop without altering PBR IBL lighting or scene exposure. Negative or non-finite values clamp to 0.
func (r *Renderer) SetBackgroundIntensity(intensity float32) {
	if r == nil || r.closed {
		return
	}
	r.envCtrl.bgIntensity = sanitizeBGIntensity(intensity)
}

// BackgroundIntensity returns the current independent skybox backdrop radiance multiplier (default 1).
func (r *Renderer) BackgroundIntensity() float32 {
	if r == nil || r.closed {
		return 1
	}
	return r.envCtrl.bgIntensity
}

// SetEnvironmentRotation sets the runtime world-space rotation applied to both PBR IBL
// (L2 spherical harmonic diffuse irradiance via [render3d.IrradianceSH.Rotate] and GPU specular
// sky cubemap lookup) and the skybox backdrop (unless overridden via [Renderer.SetSkyboxRotation]),
// with zero cubemap allocations or rebuilds. Zero or non-finite quaternions reset to identity.
func (r *Renderer) SetEnvironmentRotation(q math3d.Quat) {
	if r == nil || r.closed {
		return
	}
	r.envCtrl.envRot = sanitizeEnvQuat(q)
}

// EnvironmentRotation returns the current runtime environment rotation quaternion (identity by default).
func (r *Renderer) EnvironmentRotation() math3d.Quat {
	if r == nil || r.closed {
		return math3d.QuatIdentity()
	}
	return sanitizeEnvQuat(r.envCtrl.envRot)
}

// SetSkyboxRotation sets an explicit runtime world-space rotation for the skybox backdrop
// independently of [Renderer.EnvironmentRotation]. Zero or non-finite quaternions reset to identity.
func (r *Renderer) SetSkyboxRotation(q math3d.Quat) {
	if r == nil || r.closed {
		return
	}
	r.envCtrl.skyRot = sanitizeEnvQuat(q)
	r.envCtrl.hasCustomSkyRot = true
}

// SkyboxRotation returns the active runtime rotation applied to the skybox backdrop:
// the rotation set by [Renderer.SetSkyboxRotation] when set, otherwise [Renderer.EnvironmentRotation].
func (r *Renderer) SkyboxRotation() math3d.Quat {
	if r == nil || r.closed {
		return math3d.QuatIdentity()
	}
	if r.envCtrl.hasCustomSkyRot {
		return sanitizeEnvQuat(r.envCtrl.skyRot)
	}
	return sanitizeEnvQuat(r.envCtrl.envRot)
}

// SetGroundedSkybox updates the runtime ground-projected skybox dome parameters without
// reallocating GPU resources. Pass a zero [render3d.GroundedSkyboxParams] (or Radius <= 0)
// to revert to an infinite skybox.
func (r *Renderer) SetGroundedSkybox(params render3d.GroundedSkyboxParams) {
	if r == nil || r.closed {
		return
	}
	r.envCtrl.grounded = params.Sanitize()
}

// GroundedSkybox returns the active ground-projected skybox dome parameters (zero when disabled).
func (r *Renderer) GroundedSkybox() render3d.GroundedSkyboxParams {
	if r == nil || r.closed {
		return render3d.GroundedSkyboxParams{}
	}
	return r.envCtrl.grounded
}

// rotatedEnvSH returns the scene environment's L2 diffuse irradiance SH rotated by the
// current runtime EnvironmentRotation and scaled by envIBL, caching the rotated base SH so
// multi-object frames pay the L2 Wigner-D rotation at most once per rotation/sky change.
func (r *Renderer) rotatedEnvSH(envIBL float32) render3d.IrradianceSH {
	if r == nil || r.built == nil || envIBL <= 0 {
		return render3d.IrradianceSH{}
	}
	base := r.built.Environment.IBLIrradiance
	rot := r.EnvironmentRotation()
	if !r.envCtrl.hasCachedSH || r.envCtrl.cachedSHBase != base || r.envCtrl.cachedSHRot != rot {
		r.envCtrl.cachedSHBase = base
		r.envCtrl.cachedSHRot = rot
		r.envCtrl.cachedSH = base.Rotate(rot)
		r.envCtrl.hasCachedSH = true
	}
	return r.envCtrl.cachedSH.Scale(envIBL)
}

// encodeSceneSkyUniform encodes the 160-byte sceneSkyboxHeadWGSL SkyboxParams block into dst.
func (r *Renderer) encodeSceneSkyUniform(dst []byte, cam *scene3d.Camera) {
	u := render3d.NewSkyboxUniform(cam)
	tm := r.built.Environment.ToneMap.Normalized()
	var lod float32
	if r.envCtrl.bgBlurriness > 0 && r.skyCube != nil && r.skyCube.Valid() {
		lod = r.envCtrl.bgBlurriness * r.skyCube.MaxLOD()
	}
	proj := cam.ProjMatrix()
	var orthoFlag float32
	if math.Abs(float64(proj[11])) < 1e-6 && math.Abs(float64(proj[15]-1)) < 1e-4 {
		if proj[10] > 0 {
			orthoFlag = -1
		} else {
			orthoFlag = 1
		}
	}
	invRot := envInvRotRows(r.SkyboxRotation())
	g := r.envCtrl.grounded.Sanitize()

	off := 0
	put := func(v float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
		off += 4
	}
	for _, f := range u.InvViewProj {
		put(f)
	}
	put(tm.Exposure)
	put(float32(tm.Operator))
	put(lod)
	put(r.envCtrl.bgIntensity)

	put(invRot[0][0])
	put(invRot[0][1])
	put(invRot[0][2])
	put(g.Height)

	put(invRot[1][0])
	put(invRot[1][1])
	put(invRot[1][2])
	put(g.Radius)

	put(invRot[2][0])
	put(invRot[2][1])
	put(invRot[2][2])
	put(orthoFlag)

	camPos := cam.Pos
	if math.IsNaN(float64(camPos.X)) || math.IsInf(float64(camPos.X), 0) ||
		math.IsNaN(float64(camPos.Y)) || math.IsInf(float64(camPos.Y), 0) ||
		math.IsNaN(float64(camPos.Z)) || math.IsInf(float64(camPos.Z), 0) {
		camPos = math3d.Vec3Zero()
	}

	put(camPos.X)
	put(camPos.Y)
	put(camPos.Z)
	put(0)

	put(g.Center.X)
	put(g.Center.Y)
	put(g.Center.Z)
	put(0)
}
