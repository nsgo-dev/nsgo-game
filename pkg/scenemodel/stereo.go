package scenemodel

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// StereoEye identifies an eye view during stereoscopic rendering.
type StereoEye uint8

const (
	// StereoEyeLeft identifies the left eye view.
	StereoEyeLeft StereoEye = iota
	// StereoEyeRight identifies the right eye view.
	StereoEyeRight
)

// String returns "left", "right", or "unknown".
func (e StereoEye) String() string {
	switch e {
	case StereoEyeLeft:
		return "left"
	case StereoEyeRight:
		return "right"
	default:
		return "unknown"
	}
}

// FramePrepStats reports view-independent preparation counters from [Renderer].
type FramePrepStats struct {
	// FrameSeq increments once for every view-independent frame preparation (PrepareFrame, PrepareSceneFrame, PrepareStereoFrame, Prepare, or PrepareScene).
	FrameSeq uint64
	// SkinPasses is the cumulative count of CPU skinning passes (poseSkinnedParts) executed by this renderer.
	SkinPasses uint64
	// MorphPasses is the cumulative count of morph-target sync passes (syncMorphMeshes) executed by this renderer.
	MorphPasses uint64
	// SkinnedParts is the number of parts skinned during the most recent frame preparation.
	SkinnedParts int
	// SkinCulledParts is the number of skinned parts culled during the most recent frame preparation.
	SkinCulledParts int
	// MorphedParts is the number of morph-target parts whose weights updated during the most recent frame preparation.
	MorphedParts int
	// CPUSkinnedParts is the number of skinned parts the most recent frame preparation kept on the CPU, which skins and uploads every vertex of one whenever its joints move. Culled parts are not counted.
	CPUSkinnedParts int
	// CPUSkinnedBy splits CPUSkinnedParts by the reason each part is not skinned on the GPU, indexed by [CPUSkinReason].
	CPUSkinnedBy [CPUSkinReasonCount]int
}

// StereoStats holds per-eye render statistics and shared frame preparation counters from [Renderer.PrepareStereo].
type StereoStats struct {
	Left  render3d.RenderStats
	Right render3d.RenderStats
	Frame FramePrepStats
}

// FramePrepStats returns the renderer's view-independent frame preparation counters.
func (r *Renderer) FramePrepStats() FramePrepStats {
	if r == nil {
		return FramePrepStats{}
	}
	return FramePrepStats{
		FrameSeq:        r.frameSeq,
		SkinPasses:      r.skinPasses,
		MorphPasses:     r.morphPasses,
		SkinnedParts:    r.skinnedParts,
		SkinCulledParts: r.skinCulledParts,
		MorphedParts:    r.morphedParts,
		CPUSkinnedParts: r.cpuSkinnedParts,
		CPUSkinnedBy:    r.cpuSkinnedBy,
	}
}

// PrepareFrame runs view-independent per-frame preparation once with explicit lights: morph-target evaluation, CPU skinning (culled against the union of eyes when provided, or unculled when eyes is empty), cloth vertex uploads, world-transform draw-item gathering, pipeline compilation, and decal projection. Follow it with one or more [Renderer.PrepareEye] calls (one per eye or split-screen camera) without repeating skinning or morph evaluation.
func (r *Renderer) PrepareFrame(lights render3d.LightRig, eyes ...*scene3d.Camera) error {
	return r.prepareFrame(lights, nil, false, true, true, eyes)
}

// PrepareSceneFrame runs view-independent per-frame preparation once using the built scene's lights, environment, and shadows (spot, point, directional, and union-frustum CSM fitted from eyes, plus shadow-casting terrain chunks, foliage instances, and fur ribbons). Call [Renderer.RecordShadows] once after PrepareSceneFrame when shadows are active, then call [Renderer.PrepareEye] and record each eye view in turn.
func (r *Renderer) PrepareSceneFrame(eyes ...*scene3d.Camera) error {
	if r == nil || r.built == nil {
		return errors.New("scenemodel: PrepareSceneFrame on a nil renderer")
	}
	skipStaticForDynamic := r.built.HasLightmaps() && r.built.HasBakedLightProbeGrid() && !r.opts.DisableProbes
	refPos := stereoReferencePos(eyes)
	rig, local, err := r.built.appendSceneLightsFilteredNear(r.clusterLights[:0], &r.lightScratch, skipStaticForDynamic, r.projectorTextures, refPos)
	r.clusterLights = local
	if err != nil {
		return fmt.Errorf("scenemodel: lights: %w", err)
	}
	return r.prepareFrame(rig, local, true, true, true, eyes)
}

// PrepareStereoFrame runs [Renderer.PrepareSceneFrame] for stereo's Left and Right eye cameras.
func (r *Renderer) PrepareStereoFrame(stereo *scene3d.StereoCamera) error {
	if stereo == nil || stereo.Left == nil || stereo.Right == nil {
		return errors.New("scenemodel: PrepareStereoFrame needs a StereoCamera with non-nil Left and Right cameras")
	}
	eyes := [2]*scene3d.Camera{stereo.Left, stereo.Right}
	return r.PrepareSceneFrame(eyes[:]...)
}

// PrepareEye updates per-eye view state (camera uniforms, sky uniform, SSAO/SSR projection matrices, clustered light grid, frustum/occlusion culling, LOD selection, draw/probe uploads, and view-facing particles/billboards) after [Renderer.PrepareFrame], [Renderer.PrepareSceneFrame], or [Renderer.PrepareStereoFrame], without re-running CPU skinning, morph target evaluation, or shadow preparation.
//
// Because Renderer owns a single camera and clustered-light uniform buffer, record and submit the previous eye's GPU encoder before calling PrepareEye for the next eye so the second eye's buffer writes do not overwrite the first eye's uniforms prior to execution.
func (r *Renderer) PrepareEye(cam *scene3d.Camera) (render3d.RenderStats, error) {
	if r == nil || cam == nil {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareEye needs a renderer and a camera")
	}
	if r.cam == nil || r.clustered == nil || r.closed {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareEye on a closed renderer")
	}
	if !r.framePrepared {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareEye requires PrepareFrame, PrepareSceneFrame, or PrepareStereoFrame first")
	}
	return r.prepareView(cam, r.frameLights, r.frameLocalLights, true)
}

// PrepareStereo runs [Renderer.PrepareStereoFrame] once, invokes onShadows (when non-nil) once so the caller can record shared shadow maps, and then runs [Renderer.PrepareEye] followed by onEye for [StereoEyeLeft] and [StereoEyeRight] in order.
//
// Inside onEye, record and submit the eye's GPU commands before returning so the second eye's PrepareEye does not overwrite the first eye's camera and light cluster buffers before the GPU executes them.
func (r *Renderer) PrepareStereo(
	stereo *scene3d.StereoCamera,
	onShadows func() error,
	onEye func(eye StereoEye, cam *scene3d.Camera, stats render3d.RenderStats) error,
) (StereoStats, error) {
	if err := r.PrepareStereoFrame(stereo); err != nil {
		return StereoStats{}, err
	}
	if onShadows != nil {
		if err := onShadows(); err != nil {
			return StereoStats{}, err
		}
	}
	leftStats, err := r.PrepareEye(stereo.Left)
	if err != nil {
		return StereoStats{}, err
	}
	if onEye != nil {
		if err := onEye(StereoEyeLeft, stereo.Left, leftStats); err != nil {
			return StereoStats{Left: leftStats, Frame: r.FramePrepStats()}, err
		}
	}
	rightStats, err := r.PrepareEye(stereo.Right)
	if err != nil {
		return StereoStats{Left: leftStats, Frame: r.FramePrepStats()}, err
	}
	if onEye != nil {
		if err := onEye(StereoEyeRight, stereo.Right, rightStats); err != nil {
			return StereoStats{Left: leftStats, Right: rightStats, Frame: r.FramePrepStats()}, err
		}
	}
	return StereoStats{
		Left:  leftStats,
		Right: rightStats,
		Frame: r.FramePrepStats(),
	}, nil
}

func stereoReferencePos(eyes []*scene3d.Camera) math3d.Vec3 {
	var sum math3d.Vec3
	n := 0
	for _, cam := range eyes {
		if cam == nil {
			continue
		}
		sum = sum.Add(cam.Pos)
		n++
	}
	if n == 0 {
		return math3d.Vec3{}
	}
	return sum.Scale(1 / float32(n))
}

func projectionTangents(p scene3d.Projection) (tanL, tanR, tanB, tanT, near, far float32, ok bool) {
	if p.Kind != scene3d.ProjectionPerspective || p.HasCustomMatrix {
		return 0, 0, 0, 0, 0, 0, false
	}
	near = p.Near
	if math.IsNaN(float64(near)) || math.IsInf(float64(near), 0) || near <= 0 {
		near = 0.1
	}
	far = p.Far
	if !(p.ReversedZ && math.IsInf(float64(far), 1)) {
		if math.IsNaN(float64(far)) || math.IsInf(float64(far), 0) || far <= near {
			far = near + 1000
		}
	}
	if p.Asymmetric && !math.IsNaN(float64(p.TanLeft)) && !math.IsNaN(float64(p.TanRight)) &&
		!math.IsNaN(float64(p.TanBottom)) && !math.IsNaN(float64(p.TanTop)) &&
		!math.IsInf(float64(p.TanLeft), 0) && !math.IsInf(float64(p.TanRight), 0) &&
		!math.IsInf(float64(p.TanBottom), 0) && !math.IsInf(float64(p.TanTop), 0) &&
		p.TanLeft < p.TanRight && p.TanBottom < p.TanTop {
		tanL, tanR, tanB, tanT = p.TanLeft, p.TanRight, p.TanBottom, p.TanTop
	} else {
		fovY := p.FOVY
		if math.IsNaN(float64(fovY)) || math.IsInf(float64(fovY), 0) || fovY <= 0 {
			fovY = math3d.DegToRad(60)
		}
		aspect := p.Aspect
		if math.IsNaN(float64(aspect)) || math.IsInf(float64(aspect), 0) || aspect <= 0 {
			aspect = 1
		}
		tanHalfY := float32(math.Tan(float64(fovY) * 0.5))
		tanHalfX := tanHalfY * aspect
		tanL, tanR, tanB, tanT = -tanHalfX, tanHalfX, -tanHalfY, tanHalfY
	}
	sx, sy := p.ShiftX, p.ShiftY
	if math.IsNaN(float64(sx)) || math.IsInf(float64(sx), 0) {
		sx = 0
	}
	if math.IsNaN(float64(sy)) || math.IsInf(float64(sy), 0) {
		sy = 0
	}
	if sx != 0 || sy != 0 {
		s := max(tanR-tanL, tanT-tanB)
		tanL += sx * s
		tanR += sx * s
		tanB += sy * s
		tanT += sy * s
	}
	return tanL, tanR, tanB, tanT, near, far, true
}

// stereoUnionCamera returns a camera suitable for fitting shared directional shadow cascades across eyes without heap allocation: eyes[0] directly when there is a single camera (exact single-camera parity), or a midpoint asymmetric perspective camera enclosing all eyes when they share parallel perspective orientations.
func (r *Renderer) stereoUnionCamera(eyes []*scene3d.Camera) *scene3d.Camera {
	var first *scene3d.Camera
	count := 0
	for _, cam := range eyes {
		if cam != nil {
			if first == nil {
				first = cam
			}
			count++
		}
	}
	if count == 0 {
		return nil
	}
	if count == 1 {
		return first
	}

	refRot := first.Rot.Norm()
	midPos := stereoReferencePos(eyes)
	right := refRot.RotateVec3(math3d.Vec3Right())
	up := refRot.RotateVec3(math3d.Vec3Up())
	forward := refRot.RotateVec3(math3d.Vec3Forward())

	// Place the union apex at or behind the rearmost eye along forward so every eye has non-negative forward offset dz >= 0.
	minDz := float32(0)
	for _, cam := range eyes {
		if cam == nil {
			continue
		}
		if dz := cam.Pos.Sub(midPos).Dot(forward); dz < minDz {
			minDz = dz
		}
	}
	apexPos := midPos.Add(forward.Scale(minDz))

	var (
		unionL       = float32(math.Inf(1))
		unionR       = float32(math.Inf(-1))
		unionB       = float32(math.Inf(1))
		unionT       = float32(math.Inf(-1))
		minNear      = float32(math.Inf(1))
		maxFar       = float32(0)
		maxFiniteFar = float32(0)
	)
	for _, cam := range eyes {
		if cam == nil {
			continue
		}
		q := cam.Rot.Norm()
		dot := q.X*refRot.X + q.Y*refRot.Y + q.Z*refRot.Z + q.W*refRot.W
		if math.Abs(float64(dot)) < 0.999 {
			return first
		}
		tL, tR, tB, tT, near, far, ok := projectionTangents(cam.Projection)
		if !ok {
			return first
		}
		delta := cam.Pos.Sub(apexPos)
		dx := delta.Dot(right)
		dy := delta.Dot(up)
		dz := max(delta.Dot(forward), 0)
		zNear := near + dz
		if zNear <= 0 {
			return first
		}
		// An eye offset by (dx, dy, dz) has edge x(z) = dx + t*(z - dz) in apex space, so x(z)/z = t + (dx - t*dz)/z,
		// which attains its extrema over [zNear, zFar] at the endpoints (approaching t as z -> +Inf).
		expandEdge := func(t, d float32, takeMin bool) float32 {
			atNear := t + (d-t*dz)/zNear
			var atFar float32
			if math.IsInf(float64(far), 1) {
				atFar = t
			} else {
				atFar = t + (d-t*dz)/(far+dz)
			}
			if takeMin {
				return min(atNear, atFar)
			}
			return max(atNear, atFar)
		}
		unionL = min(unionL, expandEdge(tL, dx, true))
		unionR = max(unionR, expandEdge(tR, dx, false))
		unionB = min(unionB, expandEdge(tB, dy, true))
		unionT = max(unionT, expandEdge(tT, dy, false))
		minNear = min(minNear, zNear)
		if math.IsInf(float64(far), 1) {
			maxFar = float32(math.Inf(1))
		} else {
			zFar := far + dz
			maxFar = max(maxFar, zFar)
			maxFiniteFar = max(maxFiniteFar, zFar)
		}
	}
	if !first.Projection.ReversedZ && math.IsInf(float64(maxFar), 1) {
		if maxFiniteFar > minNear {
			maxFar = maxFiniteFar
		} else {
			maxFar = minNear + 1000
		}
	}
	if unionL >= unionR || unionB >= unionT {
		return first
	}
	r.frameUnionCam = scene3d.Camera{
		Pos:        apexPos,
		Rot:        refRot,
		Projection: scene3d.AsymmetricPerspectiveProjection(unionL, unionR, unionB, unionT, minNear, maxFar).WithReversedZ(first.Projection.ReversedZ),
	}
	return &r.frameUnionCam
}
