package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// PixelatedUniformSize is the byte size of the uniform block read by [PixelatedWGSL]
	// (mat4x4<f32> + 5 * vec4<f32> = 144 bytes).
	PixelatedUniformSize = 144

	pixelatedDefaultPixelSize   = 4
	pixelatedMaxPixelSize       = 64
	pixelatedDefaultDepthThresh = 0.05
	pixelatedDefaultNormThresh  = 0.15
	pixelatedDefaultRingCap     = 16
	pixelatedMaxCachedBGs       = 8
	pixelatedMaxUnframedRet     = 32
)

// ============================================================================
// Camera Texel-Snapping Helpers (Eliminating Sub-Pixel Crawling)
// ============================================================================

func pixelatedDot64(a, b math3d.Vec3) float64 {
	return float64(a.X)*float64(b.X) + float64(a.Y)*float64(b.Y) + float64(a.Z)*float64(b.Z)
}

func pixelatedNorm64(v math3d.Vec3) (nx, ny, nz float64, ok bool) {
	if !finite3(v) {
		return 0, 0, 0, false
	}
	l2 := float64(v.X)*float64(v.X) + float64(v.Y)*float64(v.Y) + float64(v.Z)*float64(v.Z)
	if l2 <= 1e-12 || math.IsNaN(l2) || math.IsInf(l2, 0) {
		return 0, 0, 0, false
	}
	inv := 1.0 / math.Sqrt(l2)
	return float64(v.X) * inv, float64(v.Y) * inv, float64(v.Z) * inv, true
}

func snapBasisCoordsToTexels(
	camPos, right, up math3d.Vec3,
	texelW, texelH float64,
) (delta math3d.Vec3, subX, subY float32, ok bool) {
	if !finite3(camPos) || texelW <= 1e-9 || texelH <= 1e-9 ||
		math.IsNaN(texelW) || math.IsInf(texelW, 0) ||
		math.IsNaN(texelH) || math.IsInf(texelH, 0) {
		return math3d.Vec3{}, 0, 0, false
	}
	rx, ry, rz, okR := pixelatedNorm64(right)
	if !okR || !finite3(up) {
		return math3d.Vec3{}, 0, 0, false
	}
	// Gram-Schmidt orthogonalize up against normalized right and reject collinear bases.
	dotRU := float64(up.X)*rx + float64(up.Y)*ry + float64(up.Z)*rz
	ox := float64(up.X) - dotRU*rx
	oy := float64(up.Y) - dotRU*ry
	oz := float64(up.Z) - dotRU*rz
	uLenSq := ox*ox + oy*oy + oz*oz
	if uLenSq <= 1e-12 || math.IsNaN(uLenSq) || math.IsInf(uLenSq, 0) {
		return math3d.Vec3{}, 0, 0, false
	}
	invU := 1.0 / math.Sqrt(uLenSq)
	ux, uy, uz := ox*invU, oy*invU, oz*invU

	// Project camPos onto the camera (right, up) basis in double precision so large
	// world coordinates remain exact to sub-texel fractions.
	projR := float64(camPos.X)*rx + float64(camPos.Y)*ry + float64(camPos.Z)*rz
	projU := float64(camPos.X)*ux + float64(camPos.Y)*uy + float64(camPos.Z)*uz

	texX := projR / texelW
	texY := projU / texelH
	// Absorb float32 rounding (~1e-6 texels) from basis vector additions/rotations so
	// exact integer texel steps and pure forward motion never flip down by a whole texel.
	const snapEps = 1e-5
	snappedTexX := math.Floor(texX + snapEps)
	snappedTexY := math.Floor(texY + snapEps)

	fracX := texX - snappedTexX
	fracY := texY - snappedTexY
	if fracX < 0 {
		fracX = 0
	} else if float32(fracX) >= 1.0 {
		snappedTexX += 1.0
		fracX = 0
	}
	if fracY < 0 {
		fracY = 0
	} else if float32(fracY) >= 1.0 {
		snappedTexY += 1.0
		fracY = 0
	}

	dR := (snappedTexX - texX) * texelW
	dU := (snappedTexY - texY) * texelH
	delta = math3d.Vec3{
		X: float32(rx*dR + ux*dU),
		Y: float32(ry*dR + uy*dU),
		Z: float32(rz*dR + uz*dU),
	}
	return delta, float32(fracX), float32(fracY), true
}

// SnapOrthoCameraToTexels snaps camPos in the camera (right, up) plane to exact integer
// low-resolution texel increments (orthoWidth/lowW, orthoHeight/lowH), leaving movement
// along forward unchanged. Translating an orthographic camera using snappedPos eliminates
// sub-pixel edge crawling ("pixel swimming") on static 3D geometry.
//
// subTexelOffsetX and subTexelOffsetY return the discarded fractional texel offset in [0, 1)
// along +right and +up; pass them to [PixelatedPass.SetSubTexelOffset] to glide the upscaled
// display quad smoothly across low-resolution texels without shimmering.
func SnapOrthoCameraToTexels(
	camPos, right, up, forward math3d.Vec3,
	orthoWidth, orthoHeight float32,
	lowW, lowH uint32,
) (snappedPos math3d.Vec3, subTexelOffsetX, subTexelOffsetY float32) {
	_ = forward
	if lowW == 0 || lowH == 0 || !finite(orthoWidth) || !finite(orthoHeight) || orthoWidth <= 0 || orthoHeight <= 0 {
		return camPos, 0, 0
	}
	texelW := float64(orthoWidth) / float64(lowW)
	texelH := float64(orthoHeight) / float64(lowH)
	delta, subX, subY, ok := snapBasisCoordsToTexels(camPos, right, up, texelW, texelH)
	if !ok {
		return camPos, 0, 0
	}
	return camPos.Add(delta), subX, subY
}

// SnapPerspectiveCameraToTexels snaps camPos and target by the same world-space translation
// in the orthonormalized camera (right, up) plane to integer texel increments at the perpendicular
// focus-plane depth |dot(target - camPos, forward)| (falling back to |target - camPos|) for
// vertical field of view fovY (in radians) and low-res target lowW x lowH. Assumes square texels
// matching the low-res target aspect ratio lowW/lowH (use [TexelSnappedCameraAt] when the camera
// projection aspect differs from lowW/lowH). Applying the identical offset to both camPos and
// target preserves the view direction while stabilizing geometry near the focus plane against
// sub-pixel shimmer. Degenerate distances, FOVs, collinear/zero basis vectors, or zero dimensions
// return (camPos, target) unchanged.
func SnapPerspectiveCameraToTexels(
	camPos, target, right, up math3d.Vec3,
	fovY float32,
	lowW, lowH uint32,
) (snappedPos, snappedTarget math3d.Vec3) {
	if lowW == 0 || lowH == 0 || !finite3(camPos) || !finite3(target) ||
		!finite3(right) || !finite3(up) ||
		!finite(fovY) || fovY <= 1e-4 || fovY >= math.Pi-1e-4 {
		return camPos, target
	}
	rx, ry, rz, okR := pixelatedNorm64(right)
	if !okR {
		return camPos, target
	}
	dotRU := float64(up.X)*rx + float64(up.Y)*ry + float64(up.Z)*rz
	ox := float64(up.X) - dotRU*rx
	oy := float64(up.Y) - dotRU*ry
	oz := float64(up.Z) - dotRU*rz
	uLenSq := ox*ox + oy*oy + oz*oz
	if uLenSq <= 1e-12 || math.IsNaN(uLenSq) || math.IsInf(uLenSq, 0) {
		return camPos, target
	}
	invU := 1.0 / math.Sqrt(uLenSq)
	ux, uy, uz := ox*invU, oy*invU, oz*invU
	// Perpendicular camera axis (cross(right, up) = -forward in right-handed space).
	bx := ry*uz - rz*uy
	by := rz*ux - rx*uz
	bz := rx*uy - ry*ux

	diff := target.Sub(camPos)
	dist := math.Abs(float64(diff.X)*bx + float64(diff.Y)*by + float64(diff.Z)*bz)
	if dist <= 1e-6 || math.IsNaN(dist) || math.IsInf(dist, 0) {
		dist = math.Sqrt(pixelatedDot64(diff, diff))
	}
	if dist <= 1e-6 || math.IsNaN(dist) || math.IsInf(dist, 0) {
		return camPos, target
	}
	planeH := 2.0 * dist * math.Tan(float64(fovY)*0.5)
	if planeH <= 1e-9 || math.IsNaN(planeH) || math.IsInf(planeH, 0) {
		return camPos, target
	}
	aspect := float64(lowW) / float64(lowH)
	texelW := (planeH * aspect) / float64(lowW)
	texelH := planeH / float64(lowH)
	delta, _, _, ok := snapBasisCoordsToTexels(camPos, right, up, texelW, texelH)
	if !ok {
		return camPos, target
	}
	return camPos.Add(delta), target.Add(delta)
}

// TexelSnappedCameraAt returns a copy of cam whose Pos is snapped to lowW x lowH texel
// increments along the camera's (Right, Up) basis together with the fractional sub-texel
// offset in [0, 1). For orthographic cameras focusDist is ignored and exact orthographic
// world width/height are derived from ProjMatrix(); for perspective cameras texel dimensions
// are computed at perpendicular depth focusDist (> 0) using exact ProjMatrix() horizontal and
// vertical scales so non-square or non-integer-multiple low-res dimensions match the camera aspect.
func TexelSnappedCameraAt(cam *scene3d.Camera, focusDist float32, lowW, lowH uint32) (snapped scene3d.Camera, subTexelOffsetX, subTexelOffsetY float32) {
	if cam == nil {
		return scene3d.Camera{}, 0, 0
	}
	snapped = *cam
	if lowW == 0 || lowH == 0 {
		return snapped, 0, 0
	}
	right := cam.Right()
	up := cam.Up()
	forward := cam.Forward()
	proj := cam.ProjMatrix()
	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		var orthoW, orthoH float32
		if finite(proj[0]) && math.Abs(float64(proj[0])) > 1e-7 && finite(proj[5]) && math.Abs(float64(proj[5])) > 1e-7 {
			orthoW = float32(2.0 / math.Abs(float64(proj[0])))
			orthoH = float32(2.0 / math.Abs(float64(proj[5])))
		} else {
			orthoH = cam.Projection.OrthoHeight
			if !finite(orthoH) || orthoH <= 0 {
				orthoH = 2.0
			}
			aspect := cam.Projection.Aspect
			if !finite(aspect) || aspect <= 0 {
				aspect = float32(lowW) / float32(lowH)
			}
			orthoW = orthoH * aspect
		}
		snapped.Pos, subTexelOffsetX, subTexelOffsetY = SnapOrthoCameraToTexels(
			cam.Pos, right, up, forward, orthoW, orthoH, lowW, lowH,
		)
		return snapped, subTexelOffsetX, subTexelOffsetY
	}
	if !finite(focusDist) || focusDist <= 1e-6 {
		return snapped, 0, 0
	}
	dist := float64(focusDist)
	var planeW, planeH float64
	if finite(proj[0]) && math.Abs(float64(proj[0])) > 1e-7 && finite(proj[5]) && math.Abs(float64(proj[5])) > 1e-7 {
		planeW = 2.0 * dist / math.Abs(float64(proj[0]))
		planeH = 2.0 * dist / math.Abs(float64(proj[5]))
	} else {
		fovY := cam.Projection.FOVY
		if !finite(fovY) || fovY <= 1e-4 || fovY >= math.Pi-1e-4 {
			fovY = math3d.DegToRad(60)
		}
		aspect := cam.Projection.Aspect
		if !finite(aspect) || aspect <= 0 {
			aspect = float32(lowW) / float32(lowH)
		}
		planeH = 2.0 * dist * math.Tan(float64(fovY)*0.5)
		planeW = planeH * float64(aspect)
	}
	if planeW > 1e-9 && planeH > 1e-9 && !math.IsNaN(planeW) && !math.IsInf(planeW, 0) && !math.IsNaN(planeH) && !math.IsInf(planeH, 0) {
		delta, subX, subY, ok := snapBasisCoordsToTexels(cam.Pos, right, up, planeW/float64(lowW), planeH/float64(lowH))
		if ok {
			snapped.Pos = cam.Pos.Add(delta)
			return snapped, subX, subY
		}
	}
	return snapped, 0, 0
}

// TexelSnappedCamera returns a copy of cam whose Pos is snapped to lowW x lowH texel
// increments along the camera's (Right, Up) basis together with the fractional sub-texel
// offset in [0, 1). For orthographic cameras it uses the exact projection world width and
// height; for perspective cameras it uses the lateral-translation-invariant focus depth
// max(|dot(cam.Pos, cam.Forward())|, 1.0) (call [TexelSnappedCameraAt] to specify an explicit
// focus plane distance).
func TexelSnappedCamera(cam *scene3d.Camera, lowW, lowH uint32) (snapped scene3d.Camera, subTexelOffsetX, subTexelOffsetY float32) {
	if cam == nil {
		return scene3d.Camera{}, 0, 0
	}
	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		return TexelSnappedCameraAt(cam, 1.0, lowW, lowH)
	}
	dist := float32(math.Abs(pixelatedDot64(cam.Pos, cam.Forward())))
	if !finite(dist) || dist < 1.0 {
		dist = 1.0
	}
	return TexelSnappedCameraAt(cam, dist, lowW, lowH)
}

// TexelSnappedView computes the texel-snapped view matrix for cam at low-resolution target
// dimensions lowW x lowH along with the fractional sub-texel offset in [0, 1).
func TexelSnappedView(cam *scene3d.Camera, lowW, lowH uint32) (view math3d.Mat4, subTexelOffsetX, subTexelOffsetY float32) {
	if cam == nil {
		return math3d.Mat4Identity(), 0, 0
	}
	snapped, subX, subY := TexelSnappedCamera(cam, lowW, lowH)
	return snapped.ViewMatrix(), subX, subY
}

// ============================================================================
// PixelatedPass Configuration & WGSL Shader
// ============================================================================

// PixelatedConfig configures depth-silhouette darkening, convex normal-crease highlighting,
// sub-texel scrolling, and depth linearization for [PixelatedPass] ([RenderPixelatedPass]).
type PixelatedConfig struct {
	// DepthEdgeStrength darkens outer depth silhouettes where a foreground texel is closer
	// than a cardinal neighbor, in [0, 4]. Default: 0.3.
	DepthEdgeStrength float32
	// NormalEdgeStrength highlights convex normal creases where adjacent surfaces bend away
	// from each other, in [0, 4]. Default: 0.4.
	NormalEdgeStrength float32
	// DepthEdgeThreshold is the minimum relative view-depth discontinuity (0 defaults to 0.05).
	DepthEdgeThreshold float32
	// NormalEdgeThreshold is the minimum (1 - dot(n_center, n_neighbor)) threshold in [0, 2]
	// (0 defaults to 0.15).
	NormalEdgeThreshold float32
	// SubTexelOffset shifts sampling by a fractional low-res texel offset returned by
	// [SnapOrthoCameraToTexels] or [TexelSnappedView] (+X right, +Y up).
	SubTexelOffset math3d.Vec2
	// Near and Far are camera clip planes used to linearize [0, 1] depth when ProjMatrix is zero.
	Near float32
	Far  float32
	// ReversedZ selects reversed-Z [1, 0] depth interpretation and 0.0 depth clear.
	ReversedZ bool
	// Orthographic selects linear orthographic depth reconstruction when ProjMatrix is zero.
	Orthographic bool
	// ProjMatrix optionally supplies the camera projection matrix for automatic clip-plane,
	// orthographic, reversed-Z, and view-space position reconstruction.
	ProjMatrix math3d.Mat4
	// InvProjMatrix optionally supplies ProjMatrix.Inverse(); computed from ProjMatrix when zero.
	InvProjMatrix math3d.Mat4
}

// DefaultPixelatedConfig returns balanced 3D pixel-art silhouette and convex-crease settings.
func DefaultPixelatedConfig() PixelatedConfig {
	return PixelatedConfig{
		DepthEdgeStrength:   0.3,
		NormalEdgeStrength:  0.4,
		DepthEdgeThreshold:  pixelatedDefaultDepthThresh,
		NormalEdgeThreshold: pixelatedDefaultNormThresh,
		Near:                0.1,
		Far:                 1000.0,
	}
}

func pixelatedClipPlanes(m math3d.Mat4) (nearZ, farZ float32, ortho, revZ bool) {
	nearZ, farZ, ortho, revZ = postClipPlanes(m)
	if revZ && !ortho && math.Abs(float64(m[10])) <= 1e-7 && m[14] > 0 {
		farZ = float32(math.Inf(1))
	}
	return nearZ, farZ, ortho, revZ
}

func pixelatedFallbackInvProj(nearZ, farZ float32, ortho, revZ bool, lowW, lowH uint32) math3d.Mat4 {
	aspect := float32(max(lowW, 1)) / float32(max(lowH, 1))
	var proj math3d.Mat4
	if ortho {
		halfH := float32(1.0)
		halfW := aspect
		if revZ {
			proj = math3d.OrthoReversedZO(-halfW, halfW, -halfH, halfH, nearZ, farZ)
		} else {
			proj = math3d.Ortho(-halfW, halfW, -halfH, halfH, nearZ, farZ)
		}
	} else {
		n := nearZ
		if n <= 1e-5 {
			n = 0.1
		}
		f := farZ
		if !math.IsInf(float64(f), 1) && f <= n {
			f = max(n*1000.0, 1000.0)
		}
		if revZ {
			proj = math3d.PerspectiveReversedZO(math3d.DegToRad(60), aspect, n, f)
		} else {
			if math.IsInf(float64(f), 1) {
				f = max(n*1000.0, 1000.0)
			}
			proj = math3d.Perspective(math3d.DegToRad(60), aspect, n, f)
		}
	}
	if inv, ok := proj.Inverse(); ok {
		return inv
	}
	return math3d.Mat4Identity()
}

// PixelatedConfigFromCamera initializes a [PixelatedConfig] with cam's projection matrix
// and clip planes combined with [DefaultPixelatedConfig] edge strengths.
func PixelatedConfigFromCamera(cam *scene3d.Camera) PixelatedConfig {
	cfg := DefaultPixelatedConfig()
	if cam != nil {
		proj := cam.ProjMatrix()
		cfg.ProjMatrix = proj
		if inv, ok := proj.Inverse(); ok {
			cfg.InvProjMatrix = inv
		}
		cfg.Near, cfg.Far, cfg.Orthographic, cfg.ReversedZ = pixelatedClipPlanes(proj)
	}
	return cfg
}

// Validate checks that every field of c is finite and within valid bounds.
// Negative finite Near is allowed for orthographic projections, and Far = +Inf is allowed
// for infinite reversed-Z perspective projections. Errors wrap [ErrInvalidPostProcess].
func (c PixelatedConfig) Validate() error {
	if !finite(c.DepthEdgeStrength) || c.DepthEdgeStrength < 0 || c.DepthEdgeStrength > 4 {
		return fmt.Errorf("%w: pixelated DepthEdgeStrength %v must be finite and in [0, 4]", ErrInvalidPostProcess, c.DepthEdgeStrength)
	}
	if !finite(c.NormalEdgeStrength) || c.NormalEdgeStrength < 0 || c.NormalEdgeStrength > 4 {
		return fmt.Errorf("%w: pixelated NormalEdgeStrength %v must be finite and in [0, 4]", ErrInvalidPostProcess, c.NormalEdgeStrength)
	}
	if !finite(c.DepthEdgeThreshold) || c.DepthEdgeThreshold < 0 {
		return fmt.Errorf("%w: pixelated DepthEdgeThreshold %v must be finite and >= 0", ErrInvalidPostProcess, c.DepthEdgeThreshold)
	}
	if !finite(c.NormalEdgeThreshold) || c.NormalEdgeThreshold < 0 || c.NormalEdgeThreshold > 2 {
		return fmt.Errorf("%w: pixelated NormalEdgeThreshold %v must be finite and in [0, 2]", ErrInvalidPostProcess, c.NormalEdgeThreshold)
	}
	if !finite(c.SubTexelOffset.X) || !finite(c.SubTexelOffset.Y) {
		return fmt.Errorf("%w: pixelated SubTexelOffset %v must be finite", ErrInvalidPostProcess, c.SubTexelOffset)
	}
	if !finiteMat4(c.ProjMatrix) {
		return fmt.Errorf("%w: pixelated ProjMatrix contains non-finite values", ErrInvalidPostProcess)
	}
	if !finiteMat4(c.InvProjMatrix) {
		return fmt.Errorf("%w: pixelated InvProjMatrix contains non-finite values", ErrInvalidPostProcess)
	}
	isOrtho := c.Orthographic
	isRevZ := c.ReversedZ
	if c.ProjMatrix != (math3d.Mat4{}) {
		if _, ok := c.ProjMatrix.Inverse(); !ok {
			return fmt.Errorf("%w: pixelated ProjMatrix is singular (not invertible)", ErrInvalidPostProcess)
		}
		_, _, isOrtho, isRevZ = pixelatedClipPlanes(c.ProjMatrix)
	}
	if !finite(c.Near) || (!isOrtho && c.Near < 0) {
		return fmt.Errorf("%w: pixelated Near %v must be finite (and >= 0 for perspective)", ErrInvalidPostProcess, c.Near)
	}
	allowInfFar := isRevZ && !isOrtho
	isPosInfFar := math.IsInf(float64(c.Far), 1)
	if !finite(c.Far) && !(allowInfFar && isPosInfFar) {
		return fmt.Errorf("%w: pixelated Far %v must be finite (or +Inf for reversed-Z perspective)", ErrInvalidPostProcess, c.Far)
	}
	if !isOrtho && !isPosInfFar && c.Far < 0 {
		return fmt.Errorf("%w: pixelated Far %v must be >= 0 for perspective", ErrInvalidPostProcess, c.Far)
	}
	if c.ProjMatrix == (math3d.Mat4{}) && !isPosInfFar {
		if isOrtho {
			if (c.Near != 0 || c.Far != 0) && c.Far <= c.Near {
				return fmt.Errorf("%w: pixelated Far %v must exceed Near %v", ErrInvalidPostProcess, c.Far, c.Near)
			}
		} else if c.Near > 0 && c.Far > 0 && c.Far <= c.Near {
			return fmt.Errorf("%w: pixelated Far %v must exceed Near %v", ErrInvalidPostProcess, c.Far, c.Near)
		}
	}
	return nil
}

func (c PixelatedConfig) normalized() PixelatedConfig {
	if c.DepthEdgeThreshold <= 0 {
		c.DepthEdgeThreshold = pixelatedDefaultDepthThresh
	}
	if c.NormalEdgeThreshold <= 0 {
		c.NormalEdgeThreshold = pixelatedDefaultNormThresh
	}
	if c.ProjMatrix != (math3d.Mat4{}) {
		nearZ, farZ, ortho, revZ := pixelatedClipPlanes(c.ProjMatrix)
		c.Near = nearZ
		c.Far = farZ
		c.Orthographic = ortho
		c.ReversedZ = revZ
		if c.InvProjMatrix == (math3d.Mat4{}) {
			if inv, ok := c.ProjMatrix.Inverse(); ok {
				c.InvProjMatrix = inv
			}
		}
		return c
	}
	if c.Orthographic {
		if c.Near == 0 && c.Far == 0 {
			c.Near = 0.1
			c.Far = 1000.0
		} else if !finite(c.Far) || c.Far <= c.Near {
			c.Far = c.Near + 1000.0
		}
	} else {
		if c.Near <= 0 {
			c.Near = 0.1
		}
		isPosInfFar := math.IsInf(float64(c.Far), 1)
		if isPosInfFar && !c.ReversedZ {
			c.Far = max(c.Near*1000.0, 1000.0)
		} else if !isPosInfFar && c.Far <= c.Near {
			c.Far = max(c.Near*1000.0, 1000.0)
		}
	}
	return c
}

// PixelatedWGSL is the portable vertexless fullscreen WGSL shader used by [PixelatedPass].
// It evaluates 4-neighbor depth-silhouette darkening and convex view-normal crease highlighting
// (supporting both standard-Z and reversed-Z, with depth-only view-normal reconstruction when
// no normal target is bound) and upscales to the display target with crisp nearest-neighbor
// texel snapping and single-gamma sRGB swapchain handling.
const PixelatedWGSL = `struct PixelatedParams {
	inv_proj: mat4x4<f32>,
	texel_info: vec4<f32>, // x=lowW, y=lowH, z=1/lowW, w=1/lowH
	camera: vec4<f32>,     // x=near, y=far, z=reversed_z (0/1), w=ortho (0/1)
	edges: vec4<f32>,      // x=depth_edge_strength, y=normal_edge_strength, z=depth_thresh, w=normal_thresh
	flags: vec4<f32>,      // x=has_depth (0/1), y=has_normal (0/1), z=encode_linear_for_srgb (0/1), w=is_float_dst (0/1)
	sub_texel: vec4<f32>,  // x=sub_texel_x, y=sub_texel_y, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: PixelatedParams;
@group(0) @binding(1) var src_color: texture_2d<f32>;
@group(0) @binding(2) var depth_tex: texture_depth_2d;
@group(0) @binding(3) var normal_tex: texture_2d<f32>;
@group(0) @binding(4) var pt_samp: sampler;

struct PixelatedVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_pixelated(@builtin(vertex_index) vid: u32) -> PixelatedVertexOut {
	var out: PixelatedVertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

fn pix_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn pix_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-10) {
		return v * inverseSqrt(l2);
	}
	return fallback;
}

fn pix_is_sky(d: f32) -> bool {
	if (u.camera.z > 0.5) {
		return d <= 1e-6;
	}
	return d >= 0.999999;
}

fn pix_linear_depth(d: f32) -> f32 {
	let is_rev = u.camera.z > 0.5;
	if (u.camera.w > 0.5) {
		let near_o = u.camera.x;
		let far_o = u.camera.y;
		return select(near_o + d * (far_o - near_o), far_o - d * (far_o - near_o), is_rev);
	}
	let near_z = max(u.camera.x, 1e-5);
	// Infinite reversed-Z sentinel: u.camera.y <= 0.0 encodes far = +Inf (d = near / z).
	if (is_rev && u.camera.y <= 0.0) {
		return near_z / max(d, 1e-6);
	}
	let far_z = max(u.camera.y, near_z + 1e-4);
	let denom = select(far_z - d * (far_z - near_z), near_z + d * (far_z - near_z), is_rev);
	return (near_z * far_z) / max(denom, 1e-6);
}

fn pix_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.xyz / w;
}

fn pix_reconstruct_normal(uv: vec2<f32>, dc: f32, inv_low: vec2<f32>, uv_min: vec2<f32>, uv_max: vec2<f32>) -> vec3<f32> {
	let pc = pix_view_pos(uv, dc);
	let zc = pix_linear_depth(dc);

	let uvl = clamp(uv + vec2<f32>(-inv_low.x, 0.0), uv_min, uv_max);
	let uvr = clamp(uv + vec2<f32>( inv_low.x, 0.0), uv_min, uv_max);
	let uvu = clamp(uv + vec2<f32>(0.0, -inv_low.y), uv_min, uv_max);
	let uvd = clamp(uv + vec2<f32>(0.0,  inv_low.y), uv_min, uv_max);

	let dl = textureSampleLevel(depth_tex, pt_samp, uvl, 0);
	let dr = textureSampleLevel(depth_tex, pt_samp, uvr, 0);
	let du = textureSampleLevel(depth_tex, pt_samp, uvu, 0);
	let dd = textureSampleLevel(depth_tex, pt_samp, uvd, 0);

	let l_ok = !pix_is_sky(dl);
	let r_ok = !pix_is_sky(dr);
	let u_ok = !pix_is_sky(du);
	let d_ok = !pix_is_sky(dd);

	var dx = vec3<f32>(1.0, 0.0, 0.0);
	if (l_ok && r_ok) {
		let dz_l = abs(pix_linear_depth(dl) - zc);
		let dz_r = abs(pix_linear_depth(dr) - zc);
		if (dz_r <= dz_l) {
			dx = pix_view_pos(uvr, dr) - pc;
		} else {
			dx = pc - pix_view_pos(uvl, dl);
		}
	} else if (r_ok) {
		dx = pix_view_pos(uvr, dr) - pc;
	} else if (l_ok) {
		dx = pc - pix_view_pos(uvl, dl);
	}

	var dy = vec3<f32>(0.0, 1.0, 0.0);
	if (u_ok && d_ok) {
		let dz_u = abs(pix_linear_depth(du) - zc);
		let dz_d = abs(pix_linear_depth(dd) - zc);
		if (dz_u <= dz_d) {
			dy = pix_view_pos(uvu, du) - pc;
		} else {
			dy = pc - pix_view_pos(uvd, dd);
		}
	} else if (u_ok) {
		dy = pix_view_pos(uvu, du) - pc;
	} else if (d_ok) {
		dy = pc - pix_view_pos(uvd, dd);
	}

	var n = pix_safe_norm(cross(dx, dy), vec3<f32>(0.0, 0.0, 1.0));
	if (n.z < 0.0) {
		n = -n;
	}
	return n;
}

fn pix_eval_depth_neighbor(zc: f32, zn: f32, z_opp: f32, n_sky: bool, opp_sky: bool, thresh: f32) -> f32 {
	if (n_sky) {
		return 1.0;
	}
	let diff = zn - zc;
	if (diff <= 0.0) {
		return 0.0;
	}
	let rel = diff / max(abs(zc), 0.25);
	if (rel <= thresh) {
		return 0.0;
	}
	// Reject smooth tilted planes where the opposite side steps down at the same slope.
	if (!opp_sky) {
		let opp_step = max(zc - z_opp, 0.0);
		if (diff <= 2.5 * opp_step) {
			return 0.0;
		}
	}
	return smoothstep(thresh, max(thresh * 2.0, thresh + 0.001), rel);
}

fn pix_eval_normal_neighbor(
	nc: vec3<f32>,
	nn: vec3<f32>,
	pc: vec3<f32>,
	pn: vec3<f32>,
	has_depth: bool,
	n_valid: bool,
	thresh: f32,
) -> f32 {
	if (!n_valid) {
		return 0.0;
	}
	let nd = 1.0 - clamp(dot(nc, nn), -1.0, 1.0);
	if (nd <= thresh) {
		return 0.0;
	}
	// Geometric convexity check: on a convex ridge, neighbor bends away from center plane.
	if (has_depth) {
		let convex = dot(pn - pc, nc - nn);
		if (convex >= 0.0) {
			return 0.0;
		}
	}
	// Asymmetric top-right-front tie-breaker produces crisp 1-texel convex rim highlights.
	let bias = vec3<f32>(0.55, 0.75, 0.37);
	if (dot(nc - nn, bias) <= 0.0) {
		return 0.0;
	}
	return smoothstep(thresh, max(thresh * 1.8, thresh + 0.001), nd);
}

@fragment
fn fs_pixelated(in: PixelatedVertexOut) -> @location(0) vec4<f32> {
	let low_size = max(u.texel_info.xy, vec2<f32>(1.0, 1.0));
	let inv_low = u.texel_info.zw;
	let uv_min = inv_low * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;

	// Apply optional fractional sub-texel display scroll (+X right, +Y up -> -V)
	// and snap cleanly to low-res texel centers for crisp nearest-neighbor upscaling.
	let shifted = in.uv + vec2<f32>(u.sub_texel.x * inv_low.x, -u.sub_texel.y * inv_low.y);
	let cell = clamp(floor(shifted * low_size), vec2<f32>(0.0), low_size - vec2<f32>(1.0));
	let uv = clamp((cell + vec2<f32>(0.5, 0.5)) * inv_low, uv_min, uv_max);

	let src = textureSampleLevel(src_color, pt_samp, uv, 0.0);
	let depth_str = u.edges.x;
	let norm_str = u.edges.y;
	let has_depth = u.flags.x > 0.5;
	let has_normal = u.flags.y > 0.5;

	var depth_edge = 0.0;
	var normal_edge = 0.0;

	if ((depth_str > 0.0 && has_depth) || (norm_str > 0.0 && (has_normal || has_depth))) {
		let uvl = clamp(uv + vec2<f32>(-inv_low.x, 0.0), uv_min, uv_max);
		let uvr = clamp(uv + vec2<f32>( inv_low.x, 0.0), uv_min, uv_max);
		let uvu = clamp(uv + vec2<f32>(0.0, -inv_low.y), uv_min, uv_max);
		let uvd = clamp(uv + vec2<f32>(0.0,  inv_low.y), uv_min, uv_max);

		var dc = 0.5;
		var dl = 0.5;
		var dr = 0.5;
		var du = 0.5;
		var dd = 0.5;
		var c_sky = false;
		var l_sky = false;
		var r_sky = false;
		var u_sky = false;
		var d_sky = false;

		if (has_depth) {
			dc = textureSampleLevel(depth_tex, pt_samp, uv, 0);
			c_sky = pix_is_sky(dc);
			if (!c_sky) {
				dl = textureSampleLevel(depth_tex, pt_samp, uvl, 0);
				dr = textureSampleLevel(depth_tex, pt_samp, uvr, 0);
				du = textureSampleLevel(depth_tex, pt_samp, uvu, 0);
				dd = textureSampleLevel(depth_tex, pt_samp, uvd, 0);
				l_sky = pix_is_sky(dl);
				r_sky = pix_is_sky(dr);
				u_sky = pix_is_sky(du);
				d_sky = pix_is_sky(dd);
			}
		}

		if (!c_sky) {
			if (depth_str > 0.0 && has_depth) {
				let zc = pix_linear_depth(dc);
				let zl = pix_linear_depth(dl);
				let zr = pix_linear_depth(dr);
				let zu = pix_linear_depth(du);
				let zd = pix_linear_depth(dd);
				let dt = max(u.edges.z, 1e-4);
				depth_edge = max(depth_edge, pix_eval_depth_neighbor(zc, zl, zr, l_sky, r_sky, dt));
				depth_edge = max(depth_edge, pix_eval_depth_neighbor(zc, zr, zl, r_sky, l_sky, dt));
				depth_edge = max(depth_edge, pix_eval_depth_neighbor(zc, zu, zd, u_sky, d_sky, dt));
				depth_edge = max(depth_edge, pix_eval_depth_neighbor(zc, zd, zu, d_sky, u_sky, dt));
			}

			if (norm_str > 0.0 && depth_edge <= 0.0) {
				let nt = max(u.edges.w, 1e-4);
				var pc = vec3<f32>(0.0);
				var pl = vec3<f32>(0.0);
				var pr = vec3<f32>(0.0);
				var pu = vec3<f32>(0.0);
				var pd = vec3<f32>(0.0);
				if (has_depth) {
					pc = pix_view_pos(uv, dc);
					if (!l_sky) { pl = pix_view_pos(uvl, dl); }
					if (!r_sky) { pr = pix_view_pos(uvr, dr); }
					if (!u_sky) { pu = pix_view_pos(uvu, du); }
					if (!d_sky) { pd = pix_view_pos(uvd, dd); }
				}

				if (has_normal) {
					let gc = textureSampleLevel(normal_tex, pt_samp, uv, 0.0);
					// When depth is bound, sky is already rejected via depth so G-buffer roughness
					// stored in alpha (e.g. <= 0.05 for smooth metals) never drops convex creases.
					if (has_depth || gc.a > 0.05) {
						let nc = pix_safe_norm(gc.rgb * 2.0 - 1.0, vec3<f32>(0.0, 0.0, 1.0));
						let gl = textureSampleLevel(normal_tex, pt_samp, uvl, 0.0);
						let gr = textureSampleLevel(normal_tex, pt_samp, uvr, 0.0);
						let gu = textureSampleLevel(normal_tex, pt_samp, uvu, 0.0);
						let gd = textureSampleLevel(normal_tex, pt_samp, uvd, 0.0);
						let nl = pix_safe_norm(gl.rgb * 2.0 - 1.0, vec3<f32>(0.0, 0.0, 1.0));
						let nr = pix_safe_norm(gr.rgb * 2.0 - 1.0, vec3<f32>(0.0, 0.0, 1.0));
						let nu = pix_safe_norm(gu.rgb * 2.0 - 1.0, vec3<f32>(0.0, 0.0, 1.0));
						let nd_v = pix_safe_norm(gd.rgb * 2.0 - 1.0, vec3<f32>(0.0, 0.0, 1.0));
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nl, pc, pl, has_depth, !l_sky && (has_depth || gl.a > 0.05), nt));
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nr, pc, pr, has_depth, !r_sky && (has_depth || gr.a > 0.05), nt));
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nu, pc, pu, has_depth, !u_sky && (has_depth || gu.a > 0.05), nt));
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nd_v, pc, pd, has_depth, !d_sky && (has_depth || gd.a > 0.05), nt));
					}
				} else if (has_depth) {
					let nc = pix_reconstruct_normal(uv, dc, inv_low, uv_min, uv_max);
					if (!l_sky) {
						let nl = pix_reconstruct_normal(uvl, dl, inv_low, uv_min, uv_max);
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nl, pc, pl, true, true, nt));
					}
					if (!r_sky) {
						let nr = pix_reconstruct_normal(uvr, dr, inv_low, uv_min, uv_max);
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nr, pc, pr, true, true, nt));
					}
					if (!u_sky) {
						let nu = pix_reconstruct_normal(uvu, du, inv_low, uv_min, uv_max);
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nu, pc, pu, true, true, nt));
					}
					if (!d_sky) {
						let nd_v = pix_reconstruct_normal(uvd, dd, inv_low, uv_min, uv_max);
						normal_edge = max(normal_edge, pix_eval_normal_neighbor(nc, nd_v, pc, pd, true, true, nt));
					}
				}
			}
		}
	}

	var factor = 1.0;
	if (depth_edge > 0.0) {
		factor = max(1.0 - depth_str * depth_edge, 0.0);
	} else if (normal_edge > 0.0) {
		factor = 1.0 + norm_str * normal_edge;
	}

	var rgb = max(src.rgb * factor, vec3<f32>(0.0));
	if (u.flags.w < 0.5) {
		rgb = clamp(rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	}

	if (u.flags.z > 0.5) {
		if (src.a > 0.0) {
			let a = clamp(src.a, 0.0, 1.0);
			let straight = clamp(rgb / max(src.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
			let lin = vec3<f32>(
				pix_srgb_to_linear(straight.r),
				pix_srgb_to_linear(straight.g),
				pix_srgb_to_linear(straight.b),
			);
			return vec4<f32>(lin * a, a);
		}
		let lin = vec3<f32>(
			pix_srgb_to_linear(rgb.r),
			pix_srgb_to_linear(rgb.g),
			pix_srgb_to_linear(rgb.b),
		);
		return vec4<f32>(lin, 0.0);
	}
	return vec4<f32>(rgb, src.a);
}
`

// ============================================================================
// PixelatedPass / RenderPixelatedPass
// ============================================================================

// PixelatedPassOptions configures [NewPixelatedPass] ([NewRenderPixelatedPass]).
type PixelatedPassOptions struct {
	// Label names GPU resources and debug groups (defaults to "pixelated").
	Label string
	// Width and Height are the display viewport dimensions in physical pixels (> 0).
	Width  uint32
	Height uint32
	// PixelSize is the integer downscale factor (lowW = max(1, Width/PixelSize)).
	// 0 defaults to 4; valid range [1, 64].
	PixelSize uint32
	// ColorFormat sets the low-resolution color render target format (defaults to RGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// DepthFormat sets the low-resolution depth attachment format (defaults to Depth32Float).
	DepthFormat gpu.TextureFormat
	// TargetFormat optionally pre-warms the composite render pipeline for this output format.
	TargetFormat gpu.TextureFormat
	// EnableNormalTarget allocates an optional low-resolution RGBA8Unorm view-space normal + depth
	// render target exposed via [PixelatedPass.NormalTexture] and [PixelatedPass.BeginNormalPass].
	// When false, view-space normals are reconstructed from the depth buffer automatically.
	EnableNormalTarget bool
	// UseInternalTargets configures [PixelatedPass.Execute] (inside [PostComposer]) to composite
	// from the pass's own low-res ColorTexture/DepthTexture/NormalTexture instead of ctx.SrcColor.
	// Note: internal low-resolution targets are allocated regardless so callers can render with
	// [PixelatedPass.BeginColorPass]/[PixelatedPass.Composite] at any time.
	UseInternalTargets bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets the initial edge-shading and camera linearization settings.
	Config PixelatedConfig
}

// RenderPixelatedPassOptions is an alias for [PixelatedPassOptions].
type RenderPixelatedPassOptions = PixelatedPassOptions

type pixelatedPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type pixelatedBGKey struct {
	src      *gpu.Texture
	srcEpoch uint32
	depth    *gpu.Texture
	depEpoch uint32
	normal   *gpu.Texture
	nrmEpoch uint32
	paramBuf *gpu.Buffer
}

type pixelatedBGEntry struct {
	key   pixelatedBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type pixelatedRetired struct {
	rt    *gpu.RenderTarget
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
	ids   [2]uint64
	bytes uint64
}

// PixelatedPass implements a Three.js-style 3D pixel-art pipeline: it manages integer-divided
// low-resolution color, depth, and optional view-space normal targets, pairs with
// [SnapOrthoCameraToTexels] / [SnapPerspectiveCameraToTexels] / [TexelSnappedView] to eliminate
// sub-pixel edge crawling, applies 4-neighbor depth-silhouette darkening and convex normal-crease
// highlighting, and upscales to the display target with crisp nearest-neighbor filtering.
//
// PixelatedPass can be used standalone (rendering 3D geometry via [PixelatedPass.BeginColorPass] /
// [PixelatedPass.BeginNormalPass] and finishing with [PixelatedPass.Composite]) or registered
// directly inside [PostComposer] as a [PostPass].
type PixelatedPass struct {
	cx                 *core.Scope
	baseScope          *core.Scope
	dev                *gpu.Device
	label              string
	debugLabel         string
	colorPassLbl       string
	normalPassLbl      string
	fallbackClearLbl   string
	retained           bool
	enabled            bool
	enableNormalTarget bool
	useInternalTargets bool

	width     uint32
	height    uint32
	pixelSize uint32
	lowW      uint32
	lowH      uint32

	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	cfg         PixelatedConfig

	shaderMod *gpu.ShaderModule
	sampler   *gpu.Sampler
	layout    *gpu.BindGroupLayout
	pipes     []pixelatedPipeEntry

	colorRT    *gpu.RenderTarget
	colorScope *core.Scope
	colorTrack [2]uint64

	normalRT    *gpu.RenderTarget
	normalScope *core.Scope
	normalTrack [2]uint64

	fallbackNorm      *gpu.Texture
	fallbackDepRT     *gpu.RenderTarget
	fallbackDep       *gpu.Texture
	fallbackDepInited bool
	fallbackDepEpoch  uint32
	fallbackColorAtt  [1]gpu.ColorAttachment
	fallbackDepthAtt  gpu.DepthStencilAttachment
	trackedBase       trackedResourceSet

	paramScope   *core.Scope
	paramBuf     *gpu.Buffer
	paramTrackID uint64
	paramAlign   uint64
	paramCap     int
	paramCursor  int
	frameStarted bool

	bgCache        []pixelatedBGEntry
	retired        []pixelatedRetired
	retiredBytes   uint64
	retiredTrackID uint64

	scratch      [PixelatedUniformSize]byte
	slot0Bytes   [PixelatedUniformSize]byte
	slot0Dev     *gpu.Device
	slot0Buf     *gpu.Buffer
	slot0Epoch   uint32
	slot0Valid   bool
	dynOff       [1]uint32
	colorAtt     [1]gpu.ColorAttachment
	depthAtt     gpu.DepthStencilAttachment
	normColorAtt [1]gpu.ColorAttachment
	normDepthAtt gpu.DepthStencilAttachment
	closed       bool
}

// RenderPixelatedPass is an alias for [PixelatedPass].
type RenderPixelatedPass = PixelatedPass

// NewRenderPixelatedPass creates a [RenderPixelatedPass] ([PixelatedPass]) on dev scoped to cx.
func NewRenderPixelatedPass(cx *core.Scope, dev *gpu.Device, opts RenderPixelatedPassOptions) (*RenderPixelatedPass, error) {
	return NewPixelatedPass(cx, dev, opts)
}

func pixelatedLowResDims(displayW, displayH, pixelSize uint32) (lowW, lowH uint32) {
	lowW = displayW / pixelSize
	if lowW < 1 {
		lowW = 1
	}
	lowH = displayH / pixelSize
	if lowH < 1 {
		lowH = 1
	}
	return lowW, lowH
}

func validatePixelSize(ps uint32) (uint32, error) {
	if ps == 0 {
		return pixelatedDefaultPixelSize, nil
	}
	if ps > pixelatedMaxPixelSize {
		return 0, fmt.Errorf("%w: pixelated PixelSize %d must be in [1, %d]", ErrInvalidPostProcess, ps, pixelatedMaxPixelSize)
	}
	return ps, nil
}

// NewPixelatedPass creates a scope-owned [PixelatedPass] on dev.
// Internal low-resolution color/depth (and optional normal) targets are allocated immediately
// so both standalone [BeginColorPass]/[Composite] and [PostComposer] workflows are ready to use.
func NewPixelatedPass(cx *core.Scope, dev *gpu.Device, opts PixelatedPassOptions) (*PixelatedPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is already disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	ps, err := validatePixelSize(opts.PixelSize)
	if err != nil {
		return nil, err
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	} else {
		if colorFmt, err = postResolveColorFormat(colorFmt); err != nil {
			return nil, err
		}
	}
	depthFmt, err := postResolveDepthFormat(opts.DepthFormat)
	if err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(PixelatedWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile pixelated shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "pixelated"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((PixelatedUniformSize + align - 1) / align) * align

	lowW, lowH := pixelatedLowResDims(opts.Width, opts.Height, ps)
	baseScope := postChildScope(cx)
	paramScope := postChildScope(baseScope)

	p := &PixelatedPass{
		cx:                 cx,
		baseScope:          baseScope,
		dev:                dev,
		label:              label,
		debugLabel:         "render3d.post." + label,
		colorPassLbl:       label + ".scene_color",
		normalPassLbl:      label + ".scene_normal",
		fallbackClearLbl:   label + ".fallback_depth_init",
		retained:           opts.Retained,
		enabled:            true,
		enableNormalTarget: opts.EnableNormalTarget,
		useInternalTargets: opts.UseInternalTargets,
		width:              opts.Width,
		height:             opts.Height,
		pixelSize:          ps,
		lowW:               lowW,
		lowH:               lowH,
		colorFormat:        colorFmt,
		depthFormat:        depthFmt,
		cfg:                opts.Config.normalized(),
		shaderMod:          mod,
		paramScope:         paramScope,
		paramAlign:         align,
		paramCap:           pixelatedDefaultRingCap,
	}

	postRunInScope(baseScope, func() {
		p.sampler, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     label + ".nearest",
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	postRunInScope(baseScope, func() {
		p.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	// 1x1 fallback neutral normal (0.5, 0.5, 1.0, 0.0) and 1x1 fallback depth target.
	postRunInScope(baseScope, func() {
		p.fallbackNorm, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".fallback_normal",
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  opts.Retained,
		})
		if err == nil {
			p.trackedBase.add(baseScope, GPUResource{
				Label:  label + ".fallback_normal",
				Kind:   GPUResourceTexture,
				Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  "post_pixelated",
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	neutralNorm := [4]byte{128, 128, 255, 0}
	dev.WriteTextureMip(p.fallbackNorm, 0, 0, neutralNorm[:], 4)

	postRunInScope(baseScope, func() {
		p.fallbackDepRT, err = dev.CreateRenderTarget(baseScope, gpu.RenderTargetDesc{
			Label:       label + ".fallback_depth",
			Width:       1,
			Height:      1,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			Retained:    opts.Retained,
		})
		if err == nil {
			p.trackedBase.addRenderTarget(baseScope, label+".fallback_depth", "post_pixelated", 1, 1, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, 1)
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	p.fallbackDep = p.fallbackDepRT.Depth

	paramBytes := uint64(p.paramCap) * p.paramAlign
	postRunInScope(paramScope, func() {
		p.paramBuf, err = dev.CreateBuffer(paramScope, gpu.BufferDesc{
			Label:    label + ".params",
			Size:     paramBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	postRunInScope(baseScope, func() {
		p.paramTrackID = trackGPUResource(baseScope, GPUResource{
			Label: label + ".params",
			Kind:  GPUResourceBuffer,
			Bytes: paramBytes,
			Owner: "post_pixelated",
		})
	})

	if err := p.allocLowResTargets(dev, lowW, lowH); err != nil {
		_ = p.Close()
		return nil, err
	}

	if opts.TargetFormat != gpu.FormatUndefined {
		if _, err := p.pipelineForFormat(dev, opts.TargetFormat); err != nil {
			_ = p.Close()
			return nil, err
		}
	}

	if baseScope != nil {
		postRunInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

// allocLowResTargets transactionally allocates new low-res color(+depth) and optional normal targets,
// retiring previous targets only after every new allocation succeeds.
func (p *PixelatedPass) allocLowResTargets(dev *gpu.Device, lowW, lowH uint32) error {
	var (
		nextColorScope  = postChildScope(p.baseScope)
		nextColorRT     *gpu.RenderTarget
		nextColorTrack  [2]uint64
		nextNormalScope *core.Scope
		nextNormalRT    *gpu.RenderTarget
		nextNormalTrack [2]uint64
		err             error
	)
	postRunInScope(nextColorScope, func() {
		nextColorRT, err = dev.CreateRenderTarget(nextColorScope, gpu.RenderTargetDesc{
			Label:       p.label + ".low_color",
			Width:       lowW,
			Height:      lowH,
			ColorFormat: p.colorFormat,
			DepthFormat: p.depthFormat,
			SampleCount: 1,
			Retained:    p.retained,
		})
		if err == nil {
			cID, dID := trackRenderTargetAttachments(nextColorScope, p.label+".low_color", "post_pixelated", lowW, lowH, p.colorFormat, p.depthFormat, 1)
			nextColorTrack = [2]uint64{cID, dID}
		}
	})
	if err != nil {
		disposeScope(nextColorScope)
		return err
	}

	if p.enableNormalTarget {
		nextNormalScope = postChildScope(p.baseScope)
		postRunInScope(nextNormalScope, func() {
			nextNormalRT, err = dev.CreateRenderTarget(nextNormalScope, gpu.RenderTargetDesc{
				Label:       p.label + ".low_normal",
				Width:       lowW,
				Height:      lowH,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: p.depthFormat,
				SampleCount: 1,
				Retained:    p.retained,
			})
			if err == nil {
				cID, dID := trackRenderTargetAttachments(nextNormalScope, p.label+".low_normal", "post_pixelated", lowW, lowH, gpu.FormatRGBA8Unorm, p.depthFormat, 1)
				nextNormalTrack = [2]uint64{cID, dID}
			}
		})
		if err != nil {
			disposeScope(nextNormalScope)
			untrackGPUResource(nextColorTrack[0])
			untrackGPUResource(nextColorTrack[1])
			_ = nextColorRT.Close()
			disposeScope(nextColorScope)
			return err
		}
	}

	// Commit transactionally: retire old targets and cached bind groups without closing mid-encoder.
	if p.colorRT != nil {
		p.retireResource(pixelatedRetired{rt: p.colorRT, scope: p.colorScope, ids: p.colorTrack})
	}
	if p.normalRT != nil {
		p.retireResource(pixelatedRetired{rt: p.normalRT, scope: p.normalScope, ids: p.normalTrack})
	}
	for i := range p.bgCache {
		p.retireResource(pixelatedRetired{group: p.bgCache[i].group, scope: p.bgCache[i].scope})
		p.bgCache[i] = pixelatedBGEntry{}
	}
	p.bgCache = p.bgCache[:0]

	p.colorRT = nextColorRT
	p.colorScope = nextColorScope
	p.colorTrack = nextColorTrack
	p.normalRT = nextNormalRT
	p.normalScope = nextNormalScope
	p.normalTrack = nextNormalTrack
	p.lowW = lowW
	p.lowH = lowH
	return nil
}

// Name implements [PostPass].
func (p *PixelatedPass) Name() string {
	if p == nil {
		return "pixelated"
	}
	return p.label
}

// Enabled implements [PostPass].
func (p *PixelatedPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *PixelatedPass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass]. When UseInternalTargets is false, PixelatedPass
// requests depth and optional normals from [PostContext].
func (p *PixelatedPass) RequiredInputs() PostInputMask {
	if p == nil || p.useInternalTargets {
		return PostInputNone
	}
	return PostInputDepth | PostInputNormals
}

// OutputColorSpace reports the output space of p inside [PostComposer]: when UseInternalTargets
// is true it matches p's internal ColorFormat (HDR for float formats, LDR otherwise); when false
// it preserves the incoming composer space.
func (p *PixelatedPass) OutputColorSpace() PostColorSpace {
	if p != nil && p.useInternalTargets {
		if p.colorFormat.IsFloat() {
			return PostColorSpaceHDR
		}
		return PostColorSpaceLDR
	}
	return PostColorSpaceInherit
}

// DisplaySize returns the display viewport dimensions in physical pixels.
func (p *PixelatedPass) DisplaySize() (w, h uint32) {
	if p == nil {
		return 0, 0
	}
	return p.width, p.height
}

// LowResSize returns the integer-divided low-resolution target dimensions.
func (p *PixelatedPass) LowResSize() (w, h uint32) {
	if p == nil {
		return 0, 0
	}
	return p.lowW, p.lowH
}

// PixelSize returns the integer pixelation divisor.
func (p *PixelatedPass) PixelSize() uint32 {
	if p == nil {
		return 0
	}
	return p.pixelSize
}

// SetPixelSize updates the integer pixelation divisor and transactionally reallocates
// the low-resolution render targets (retiring replaced targets until [BeginFrame] / [Close]).
func (p *PixelatedPass) SetPixelSize(pixelSize uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	ps, err := validatePixelSize(pixelSize)
	if err != nil {
		return err
	}
	if ps == p.pixelSize && p.colorRT.Valid() && (!p.enableNormalTarget || p.normalRT.Valid()) {
		return nil
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	newLowW, newLowH := pixelatedLowResDims(p.width, p.height, ps)
	if newLowW != p.lowW || newLowH != p.lowH || !p.colorRT.Valid() || (p.enableNormalTarget && !p.normalRT.Valid()) {
		if err := p.allocLowResTargets(p.dev, newLowW, newLowH); err != nil {
			return err
		}
	}
	p.pixelSize = ps
	return nil
}

// Resize implements [PostPass], updating display dimensions and transactionally reallocating
// low-resolution targets when the divided dimensions change.
func (p *PixelatedPass) Resize(dev *gpu.Device, w, h uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(w, h); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	newLowW, newLowH := pixelatedLowResDims(w, h, p.pixelSize)
	if newLowW != p.lowW || newLowH != p.lowH || !p.colorRT.Valid() || (p.enableNormalTarget && !p.normalRT.Valid()) {
		if err := p.allocLowResTargets(dev, newLowW, newLowH); err != nil {
			return err
		}
	}
	p.dev = dev
	p.width = w
	p.height = h
	return nil
}

// ColorRenderTarget returns the low-resolution color+depth [gpu.RenderTarget].
func (p *PixelatedPass) ColorRenderTarget() *gpu.RenderTarget {
	if p == nil || p.closed {
		return nil
	}
	return p.colorRT
}

// NormalRenderTarget returns the optional low-resolution view-normal [gpu.RenderTarget], or nil.
func (p *PixelatedPass) NormalRenderTarget() *gpu.RenderTarget {
	if p == nil || p.closed {
		return nil
	}
	return p.normalRT
}

// ColorTexture returns the low-resolution color attachment texture.
func (p *PixelatedPass) ColorTexture() *gpu.Texture {
	if p == nil || p.closed || p.colorRT == nil {
		return nil
	}
	return p.colorRT.Color
}

// DepthTexture returns the low-resolution depth attachment texture.
func (p *PixelatedPass) DepthTexture() *gpu.Texture {
	if p == nil || p.closed || p.colorRT == nil {
		return nil
	}
	return p.colorRT.Depth
}

// NormalTexture returns the optional low-resolution view-normal texture, or nil when
// EnableNormalTarget was false.
func (p *PixelatedPass) NormalTexture() *gpu.Texture {
	if p == nil || p.closed || p.normalRT == nil {
		return nil
	}
	return p.normalRT.Color
}

// ColorFormat returns the low-resolution color target format.
func (p *PixelatedPass) ColorFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.colorFormat
}

// DepthFormat returns the low-resolution depth target format.
func (p *PixelatedPass) DepthFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.depthFormat
}

// BeginColorPass starts a render pass writing into the low-resolution color and depth targets,
// clearing color to clearColor and depth to ClearDepth(cfg.ReversedZ).
func (p *PixelatedPass) BeginColorPass(rec RenderPassRecorder, clearColor core.Color) *gpu.RenderPass {
	if p == nil || p.closed || rec == nil || !p.colorRT.Valid() {
		return nil
	}
	p.colorAtt[0] = gpu.ColorAttachment{
		Texture:    p.colorRT.Color,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: clearColor,
	}
	p.depthAtt = gpu.DepthStencilAttachment{
		Texture:      p.colorRT.Depth,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   ClearDepth(p.cfg.ReversedZ),
	}
	return rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.colorPassLbl,
		ColorAttachments: p.colorAtt[:],
		DepthStencil:     &p.depthAtt,
	})
}

// BeginNormalPass starts a render pass writing view-space normals (encoded as normal*0.5+0.5 in
// RGB and 1.0 in alpha for geometry) into the optional low-resolution normal target, clearing RGB
// to neutral view normal (0.5, 0.5, 1.0), alpha to 0.0 (sky), and depth to ClearDepth(cfg.ReversedZ).
// Returns nil when EnableNormalTarget is false.
func (p *PixelatedPass) BeginNormalPass(rec RenderPassRecorder) *gpu.RenderPass {
	if p == nil || p.closed || rec == nil || !p.normalRT.Valid() {
		return nil
	}
	p.normColorAtt[0] = gpu.ColorAttachment{
		Texture:    p.normalRT.Color,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: core.RGBA(0x8080ff, 0),
	}
	p.normDepthAtt = gpu.DepthStencilAttachment{
		Texture:      p.normalRT.Depth,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   ClearDepth(p.cfg.ReversedZ),
	}
	return rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.normalPassLbl,
		ColorAttachments: p.normColorAtt[:],
		DepthStencil:     &p.normDepthAtt,
	})
}

// Config returns the active normalized [PixelatedConfig].
func (p *PixelatedPass) Config() PixelatedConfig {
	if p == nil {
		return PixelatedConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the edge-shading and camera parameters with zero allocations.
func (p *PixelatedPass) SetConfig(cfg PixelatedConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// SetSubTexelOffset updates the fractional low-res sub-texel display scroll offset
// returned by [SnapOrthoCameraToTexels] or [TexelSnappedView] with zero allocations.
func (p *PixelatedPass) SetSubTexelOffset(x, y float32) {
	if p == nil || p.closed {
		return
	}
	if !finite(x) {
		x = 0
	}
	if !finite(y) {
		y = 0
	}
	p.cfg.SubTexelOffset = math3d.Vec2{X: x, Y: y}
}

// ApplyCamera updates projection, inverse projection, clip planes, orthographic, and reversed-Z
// flags from cam (implementing [PostComposer.SetCamera] integration).
func (p *PixelatedPass) ApplyCamera(cam *scene3d.Camera) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidPostProcess)
	}
	proj := cam.ProjMatrix()
	if !finiteMat4(proj) {
		return fmt.Errorf("%w: camera projection contains non-finite values", ErrInvalidPostProcess)
	}
	p.cfg.ProjMatrix = proj
	if inv, ok := proj.Inverse(); ok {
		p.cfg.InvProjMatrix = inv
	} else {
		p.cfg.InvProjMatrix = math3d.Mat4{}
	}
	p.cfg.Near, p.cfg.Far, p.cfg.Orthographic, p.cfg.ReversedZ = pixelatedClipPlanes(proj)
	return nil
}

// Valid reports whether p's core GPU resources are open and live.
func (p *PixelatedPass) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if !p.sampler.Valid() || !p.layout.Valid() || !p.paramBuf.Valid() || !p.colorRT.Valid() {
		return false
	}
	if p.enableNormalTarget && !p.normalRT.Valid() {
		return false
	}
	return true
}

// BeginFrame resets the dynamic-offset uniform ring cursor and releases any targets,
// buffers, or bind groups retired during earlier frames.
func (p *PixelatedPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.paramCursor = 0
	_ = p.drainRetired()
}

func (p *PixelatedPass) pipelineForFormat(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = dev.SurfaceFormat()
		if dstFmt == gpu.FormatUndefined {
			dstFmt = gpu.FormatRGBA8Unorm
		}
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt && p.pipes[i].pipe.Valid() {
			return p.pipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".pipeline." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	postRunInScope(p.baseScope, func() {
		pipe, err = dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:       pipeLabel,
			Vertex:      gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "vs_pixelated"},
			Fragment:    gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "fs_pixelated"},
			Layouts:     []*gpu.BindGroupLayout{p.layout},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    p.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, "post_pixelated")
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt {
			untrackGPUResource(p.pipes[i].trackID)
			p.pipes[i] = pixelatedPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, pixelatedPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *PixelatedPass) allocUniformSlot(dev *gpu.Device) (uint32, error) {
	if p.paramCursor >= p.paramCap {
		if !p.frameStarted && p.paramCap >= 256 {
			p.paramCursor = 0
		} else {
			if err := p.growParamRing(dev); err != nil {
				return 0, err
			}
		}
	}
	off := uint32(uint64(p.paramCursor) * p.paramAlign)
	p.paramCursor++
	return off, nil
}

func (p *PixelatedPass) growParamRing(dev *gpu.Device) error {
	newCap := p.paramCap * 2
	if newCap < pixelatedDefaultRingCap {
		newCap = pixelatedDefaultRingCap
	}
	newBytes := uint64(newCap) * p.paramAlign
	nextScope := postChildScope(p.baseScope)
	var (
		nextBuf *gpu.Buffer
		err     error
	)
	postRunInScope(nextScope, func() {
		nextBuf, err = dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".params",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	oldBytes := uint64(p.paramCap) * p.paramAlign
	p.retireResource(pixelatedRetired{buf: p.paramBuf, scope: p.paramScope, bytes: oldBytes})
	for i := range p.bgCache {
		p.retireResource(pixelatedRetired{group: p.bgCache[i].group, scope: p.bgCache[i].scope})
		p.bgCache[i] = pixelatedBGEntry{}
	}
	p.bgCache = p.bgCache[:0]

	p.paramScope = nextScope
	p.paramBuf = nextBuf
	p.paramCap = newCap
	p.paramCursor = 0
	updateGPUResource(p.paramTrackID, GPUResource{
		Label: p.label + ".params",
		Kind:  GPUResourceBuffer,
		Bytes: newBytes,
		Owner: "post_pixelated",
	})
	return nil
}

func (p *PixelatedPass) bindGroupFor(dev *gpu.Device, src, depth, normal *gpu.Texture) (*gpu.BindGroup, error) {
	if !postTextureSampleableDepth(depth) {
		depth = p.fallbackDep
	}
	if !postTextureSampleableColor(normal) {
		normal = p.fallbackNorm
	}
	key := pixelatedBGKey{
		src:      src,
		srcEpoch: src.Epoch(),
		depth:    depth,
		depEpoch: depth.Epoch(),
		normal:   normal,
		nrmEpoch: normal.Epoch(),
		paramBuf: p.paramBuf,
	}
	for i := range p.bgCache {
		if p.bgCache[i].key == key && p.bgCache[i].group.Valid() {
			return p.bgCache[i].group, nil
		}
	}
	bgScope := postChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.label + ".bg",
			Layout: p.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.paramBuf, Size: PixelatedUniformSize},
				{Binding: 1, Texture: src},
				{Binding: 2, Texture: depth},
				{Binding: 3, Texture: normal},
				{Binding: 4, Sampler: p.sampler},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	for i := range p.bgCache {
		if p.bgCache[i].key.src == src && p.bgCache[i].key.depth == depth && p.bgCache[i].key.normal == normal {
			p.retireResource(pixelatedRetired{group: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = pixelatedBGEntry{key: key, group: bg, scope: bgScope}
			return bg, nil
		}
	}
	if len(p.bgCache) >= pixelatedMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = pixelatedBGEntry{key: key, group: bg, scope: bgScope}
		p.retireResource(pixelatedRetired{group: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, pixelatedBGEntry{key: key, group: bg, scope: bgScope})
	return bg, nil
}

func (p *PixelatedPass) retireResource(r pixelatedRetired) {
	if r.rt == nil && r.buf == nil && r.group == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if r.bytes > 0 {
		p.retiredBytes += r.bytes
		if p.retiredTrackID == 0 {
			postRunInScope(p.baseScope, func() {
				p.retiredTrackID = trackGPUResource(p.baseScope, GPUResource{
					Label: p.label + ".retired",
					Kind:  GPUResourceBuffer,
					Bytes: p.retiredBytes,
					Owner: "post_pixelated",
				})
			})
		} else {
			updateGPUResource(p.retiredTrackID, GPUResource{
				Label: p.label + ".retired",
				Kind:  GPUResourceBuffer,
				Bytes: p.retiredBytes,
				Owner: "post_pixelated",
			})
		}
	}
	if !p.frameStarted && len(p.retired) > pixelatedMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			p.closeRetiredEntry(p.retired[i])
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = pixelatedRetired{}
		}
		p.retired = p.retired[:rem]
		p.syncRetiredTracking()
	}
}

func (p *PixelatedPass) closeRetiredEntry(r pixelatedRetired) error {
	var err error
	for _, id := range r.ids {
		untrackGPUResource(id)
	}
	if r.group != nil {
		err = errors.Join(err, r.group.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	disposeScope(r.scope)
	if r.bytes > 0 {
		if r.bytes >= p.retiredBytes {
			p.retiredBytes = 0
		} else {
			p.retiredBytes -= r.bytes
		}
	}
	return err
}

func (p *PixelatedPass) syncRetiredTracking() {
	if p.retiredTrackID == 0 {
		return
	}
	if p.retiredBytes == 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
		return
	}
	updateGPUResource(p.retiredTrackID, GPUResource{
		Label: p.label + ".retired",
		Kind:  GPUResourceBuffer,
		Bytes: p.retiredBytes,
		Owner: "post_pixelated",
	})
}

func (p *PixelatedPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, p.closeRetiredEntry(p.retired[i]))
		p.retired[i] = pixelatedRetired{}
	}
	p.retired = p.retired[:0]
	p.retiredBytes = 0
	p.syncRetiredTracking()
	return err
}

func (p *PixelatedPass) encodeUniforms(
	lowW, lowH uint32,
	cam *PostCameraUniforms,
	hasDepth, hasNormal, encodeLinearForSRGB, isFloatDst bool,
) {
	c := p.cfg
	invProj := c.InvProjMatrix
	nearZ := c.Near
	farZ := c.Far
	revZ := c.ReversedZ
	ortho := c.Orthographic

	// When the pass does not have an explicit ProjMatrix configured, inherit camera metadata from PostContext.
	if c.ProjMatrix == (math3d.Mat4{}) && cam != nil && cam.Proj != (math3d.Mat4{}) {
		if cam.InvProj != (math3d.Mat4{}) {
			invProj = cam.InvProj
		} else if inv, ok := cam.Proj.Inverse(); ok {
			invProj = inv
		}
		pNear, pFar, pOrtho, pRevZ := pixelatedClipPlanes(cam.Proj)
		ortho = pOrtho
		revZ = pRevZ
		if ortho {
			if finite(cam.Near) && finite(cam.Far) && cam.Far > cam.Near {
				nearZ, farZ = cam.Near, cam.Far
			} else {
				nearZ, farZ = pNear, pFar
			}
		} else {
			if finite(cam.Near) && cam.Near > 0 {
				nearZ = cam.Near
			} else {
				nearZ = pNear
			}
			if (math.IsInf(float64(cam.Far), 1) && revZ) || (finite(cam.Far) && cam.Far > nearZ) {
				farZ = cam.Far
			} else {
				farZ = pFar
			}
		}
	}
	if invProj == (math3d.Mat4{}) {
		invProj = pixelatedFallbackInvProj(nearZ, farZ, ortho, revZ, lowW, lowH)
	}
	// Encode infinite reversed-Z far plane as 0.0 sentinel so WGSL never sees +Inf / NaN.
	farEnc := farZ
	if !ortho && revZ && math.IsInf(float64(farZ), 1) {
		farEnc = 0
	} else if !finite(farEnc) {
		if ortho {
			farEnc = nearZ + 1000.0
		} else {
			farEnc = max(nearZ*1000.0, 1000.0)
		}
	}

	lw := float32(max(lowW, 1))
	lh := float32(max(lowH, 1))

	var revF, orthoF, depthF, normF, srgbF, floatDstF float32
	if revZ {
		revF = 1
	}
	if ortho {
		orthoF = 1
	}
	if hasDepth {
		depthF = 1
	}
	if hasNormal {
		normF = 1
	}
	if encodeLinearForSRGB {
		srgbF = 1
	}
	if isFloatDst {
		floatDstF = 1
	}

	buf := p.scratch[:]
	postPutMat4(buf, 0, invProj)
	postPutFloat32(buf, 64, lw)
	postPutFloat32(buf, 68, lh)
	postPutFloat32(buf, 72, 1.0/lw)
	postPutFloat32(buf, 76, 1.0/lh)
	postPutFloat32(buf, 80, nearZ)
	postPutFloat32(buf, 84, farEnc)
	postPutFloat32(buf, 88, revF)
	postPutFloat32(buf, 92, orthoF)
	postPutFloat32(buf, 96, c.DepthEdgeStrength)
	postPutFloat32(buf, 100, c.NormalEdgeStrength)
	postPutFloat32(buf, 104, c.DepthEdgeThreshold)
	postPutFloat32(buf, 108, c.NormalEdgeThreshold)
	postPutFloat32(buf, 112, depthF)
	postPutFloat32(buf, 116, normF)
	postPutFloat32(buf, 120, srgbF)
	postPutFloat32(buf, 124, floatDstF)
	postPutFloat32(buf, 128, c.SubTexelOffset.X)
	postPutFloat32(buf, 132, c.SubTexelOffset.Y)
	postPutFloat32(buf, 136, 0)
	postPutFloat32(buf, 140, 0)
}

func validatePostColorInput(name string, tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s texture must be 2D (got %v)", ErrInvalidPostProcess, name, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d samples)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s texture lacks TextureSampled usage", ErrInvalidPostProcess, name)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s texture format %s must be a color format", ErrInvalidPostProcess, name, d.Format)
	}
	return nil
}

func validatePostDepthInput(name string, tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s texture must be 2D (got %v)", ErrInvalidPostProcess, name, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d samples)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s texture lacks TextureSampled usage", ErrInvalidPostProcess, name)
	}
	if !d.Format.IsDepth() {
		return fmt.Errorf("%w: %s texture format %s has no depth aspect", ErrInvalidPostProcess, name, d.Format)
	}
	return nil
}

func validatePostColorOutput(name string, tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Dimension != 0 && d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s texture must be 2D (got %v)", ErrInvalidPostProcess, name, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d samples)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	if d.Usage&gpu.TextureRenderAttachment == 0 {
		return fmt.Errorf("%w: %s texture lacks TextureRenderAttachment usage", ErrInvalidPostProcess, name)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s texture format %s must be a color format", ErrInvalidPostProcess, name, d.Format)
	}
	return nil
}

func (p *PixelatedPass) recordComposite(
	dev *gpu.Device,
	rec RenderPassRecorder,
	srcColor, depthTex, normalTex, dstColor *gpu.Texture,
	dstFmt gpu.TextureFormat,
	lowW, lowH uint32,
	cam *PostCameraUniforms,
) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is nil or lost"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := validatePostColorInput("source color", srcColor); err != nil {
		return err
	}
	if depthTex != nil {
		if err := validatePostDepthInput("depth", depthTex); err != nil {
			return err
		}
	}
	if normalTex != nil {
		if err := validatePostColorInput("normal", normalTex); err != nil {
			return err
		}
	}
	if err := validatePostColorOutput("destination", dstColor); err != nil {
		return err
	}
	if dstColor != nil && (dstColor == srcColor || dstColor == depthTex || dstColor == normalTex) {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: pixelated pass GPU resources are not valid"}
	}

	p.dev = dev
	if dstFmt == gpu.FormatUndefined {
		if dstColor != nil {
			dstFmt = dstColor.Desc().Format
		} else {
			dstFmt = dev.SurfaceFormat()
			if dstFmt == gpu.FormatUndefined {
				dstFmt = gpu.FormatRGBA8Unorm
			}
		}
	}
	pipe, err := p.pipelineForFormat(dev, dstFmt)
	if err != nil {
		return err
	}

	hasDepth := depthTex != nil
	hasNormal := normalTex != nil

	// Lazily clear 1x1 fallback depth once on the active encoder when no depth input is bound.
	if !hasDepth && p.fallbackDepRT != nil && p.fallbackDepRT.Valid() && p.fallbackDep != nil && p.fallbackDep.Valid() {
		depEpoch := p.fallbackDep.Epoch()
		if !p.fallbackDepInited || p.fallbackDepEpoch != depEpoch {
			p.fallbackColorAtt[0] = gpu.ColorAttachment{
				Texture:    p.fallbackDepRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0x000000, 0),
			}
			p.fallbackDepthAtt = gpu.DepthStencilAttachment{
				Texture:      p.fallbackDep,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			}
			clearPass := rec.BeginRenderPass(gpu.RenderPassDesc{
				Label:            p.fallbackClearLbl,
				ColorAttachments: p.fallbackColorAtt[:],
				DepthStencil:     &p.fallbackDepthAtt,
			})
			if clearPass != nil {
				clearPass.End()
				p.fallbackDepInited = true
				p.fallbackDepEpoch = depEpoch
			}
		}
	}

	off, err := p.allocUniformSlot(dev)
	if err != nil {
		return err
	}
	bg, err := p.bindGroupFor(dev, srcColor, depthTex, normalTex)
	if err != nil {
		return err
	}

	srcFmt := srcColor.Desc().Format
	encodeLinearForSRGB := dstFmt.IsSRGB() && !srcFmt.IsSRGB() && !srcFmt.IsFloat()
	p.encodeUniforms(lowW, lowH, cam, hasDepth, hasNormal, encodeLinearForSRGB, dstFmt.IsFloat())

	epoch := dev.Epoch()
	if off != 0 || !p.slot0Valid || p.slot0Dev != dev || p.slot0Buf != p.paramBuf || p.slot0Epoch != epoch || p.slot0Bytes != p.scratch {
		dev.WriteBuffer(p.paramBuf, uint64(off), p.scratch[:])
		if off == 0 {
			p.slot0Bytes = p.scratch
			p.slot0Dev = dev
			p.slot0Buf = p.paramBuf
			p.slot0Epoch = epoch
			p.slot0Valid = true
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.label,
		ColorAttachments: p.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin pixelated composite render pass", ErrInvalidPostProcess)
	}
	pushPassDebugGroup(pass, p.debugLabel)
	pass.SetPipeline(pipe)
	p.dynOff[0] = off
	pass.SetBindGroup(0, bg, p.dynOff[:]...)
	pass.Draw(3, 0)
	popPassDebugGroup(pass)
	pass.End()
	return nil
}

// Composite applies depth-silhouette darkening, convex normal-crease highlighting, and crisp
// nearest-neighbor upscaling from p's internal low-resolution ColorTexture / DepthTexture /
// NormalTexture into dstColor (or the swapchain when dstColor is nil).
func (p *PixelatedPass) Composite(dev *gpu.Device, rec RenderPassRecorder, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	var outFmt gpu.TextureFormat
	if dstColor != nil {
		outFmt = dstColor.Desc().Format
	} else if dev != nil {
		outFmt = dev.SurfaceFormat()
	}
	return p.recordComposite(dev, rec, p.ColorTexture(), p.DepthTexture(), p.NormalTexture(), dstColor, outFmt, p.lowW, p.lowH, nil)
}

// Apply runs [PixelatedPass] standalone reading external srcColor, optional depthTex, and optional
// normalTex and writing the edge-shaded pixelated result into dstColor (or swapchain when nil).
func (p *PixelatedPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, normalTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	var outFmt gpu.TextureFormat
	if dstColor != nil {
		outFmt = dstColor.Desc().Format
	} else if dev != nil {
		outFmt = dev.SurfaceFormat()
	}
	lowW, lowH := p.lowW, p.lowH
	if srcColor != nil {
		d := srcColor.Desc()
		if d.Width == p.lowW && d.Height == p.lowH {
			lowW, lowH = d.Width, d.Height
		} else {
			lowW, lowH = pixelatedLowResDims(d.Width, d.Height, p.pixelSize)
		}
	}
	return p.recordComposite(dev, rec, srcColor, depthTex, normalTex, dstColor, outFmt, lowW, lowH, nil)
}

// Execute implements [PostPass]. When UseInternalTargets is true it composites p's internal
// low-resolution render targets; otherwise it pixelates and edge-shades ctx.SrcColor using
// optional ctx.Depth and ctx.Normals at lowW x lowH grid resolution.
func (p *PixelatedPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: pixelated pass is not valid", ErrInvalidPostProcess)
	}
	if ctx == nil || ctx.Device == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if p.useInternalTargets {
		return p.recordComposite(
			ctx.Device,
			rec,
			p.ColorTexture(),
			p.DepthTexture(),
			p.NormalTexture(),
			ctx.DstColor,
			ctx.OutputFormat,
			p.lowW,
			p.lowH,
			&ctx.Camera,
		)
	}
	lowW, lowH := p.lowW, p.lowH
	if ctx.Width > 0 && ctx.Height > 0 {
		lowW, lowH = pixelatedLowResDims(ctx.Width, ctx.Height, p.pixelSize)
	}
	return p.recordComposite(
		ctx.Device,
		rec,
		ctx.SrcColor,
		ctx.Depth,
		ctx.Normals,
		ctx.DstColor,
		ctx.OutputFormat,
		lowW,
		lowH,
		&ctx.Camera,
	)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *PixelatedPass) Close() error {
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
		p.bgCache[i] = pixelatedBGEntry{}
	}
	p.bgCache = nil
	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
	}
	p.pipes = nil

	for _, id := range p.colorTrack {
		untrackGPUResource(id)
	}
	p.colorTrack = [2]uint64{}
	if p.colorRT != nil {
		err = errors.Join(err, p.colorRT.Close())
		p.colorRT = nil
	}
	disposeScope(p.colorScope)
	p.colorScope = nil

	for _, id := range p.normalTrack {
		untrackGPUResource(id)
	}
	p.normalTrack = [2]uint64{}
	if p.normalRT != nil {
		err = errors.Join(err, p.normalRT.Close())
		p.normalRT = nil
	}
	disposeScope(p.normalScope)
	p.normalScope = nil

	p.trackedBase.release()
	if p.fallbackDepRT != nil {
		err = errors.Join(err, p.fallbackDepRT.Close())
		p.fallbackDepRT = nil
	}
	p.fallbackDep = nil
	if p.fallbackNorm != nil {
		err = errors.Join(err, p.fallbackNorm.Close())
		p.fallbackNorm = nil
	}

	untrackGPUResource(p.paramTrackID)
	p.paramTrackID = 0
	if p.paramBuf != nil {
		err = errors.Join(err, p.paramBuf.Close())
		p.paramBuf = nil
	}
	disposeScope(p.paramScope)
	p.paramScope = nil

	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	if p.sampler != nil {
		err = errors.Join(err, p.sampler.Close())
		p.sampler = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
