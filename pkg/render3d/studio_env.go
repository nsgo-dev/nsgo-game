package render3d

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// studioSoftbox describes one rectangular emissive studio softbox panel on one
// interior wall of the procedural cyclorama room.
type studioSoftbox struct {
	axis     int        // 0 = X wall, 1 = Y wall, 2 = Z wall
	sign     float64    // +1 or -1 wall side
	uMin     float64    // panel min along first tangent axis
	uMax     float64    // panel max along first tangent axis
	vMin     float64    // panel min along second tangent axis
	vMax     float64    // panel max along second tangent axis
	feather  float64    // soft edge feather width in room units
	radiance [3]float64 // linear HDR RGB radiance added when ray hits panel
}

// Procedural studio room half-extents (width=10, height=6, depth=10) and
// camera/probe origin slightly below center so the floor bounce and overhead
// key softbox frame PBR subjects naturally (inspired by Three.js RoomEnvironment).
const (
	studioRoomHalfX = 5.0
	studioRoomMinY  = 0.0
	studioRoomMaxY  = 6.0
	studioRoomHalfZ = 5.0
	studioOriginY   = 2.2
)

var studioRoomSoftboxes = [...]studioSoftbox{
	// Large overhead key softbox (+Y ceiling, slightly warm studio white).
	{
		axis: 1, sign: 1,
		uMin: -2.4, uMax: 2.4,
		vMin: -2.2, vMax: 2.2,
		feather:  0.45,
		radiance: [3]float64{6.2, 6.05, 5.85},
	},
	// Primary 3/4 warm key softbox on +X wall (upper-front quadrant).
	{
		axis: 0, sign: 1,
		uMin: 2.2, uMax: 5.1,
		vMin: -1.6, vMax: 3.0,
		feather:  0.35,
		radiance: [3]float64{4.6, 4.35, 4.0},
	},
	// Broad cooler fill softbox on -X wall for subtle warm/cool metallic modeling.
	{
		axis: 0, sign: -1,
		uMin: 1.4, uMax: 4.8,
		vMin: -2.8, vMax: 2.4,
		feather:  0.40,
		radiance: [3]float64{2.1, 2.35, 2.65},
	},
	// Crisp back rim light strip on -Z wall.
	{
		axis: 2, sign: -1,
		uMin: -3.2, uMax: 3.2,
		vMin: 3.2, vMax: 5.0,
		feather:  0.30,
		radiance: [3]float64{3.6, 3.7, 3.85},
	},
	// Subtle front fill strip on +Z wall to lift front-facing chrome reflections.
	{
		axis: 2, sign: 1,
		uMin: -2.2, uMax: 2.2,
		vMin: 2.6, vMax: 4.6,
		feather:  0.40,
		radiance: [3]float64{1.9, 1.92, 1.96},
	},
}

// StudioEnvironmentHDRCubemap generates a deterministic, zero-asset procedural
// studio softbox [HDRCubemap] of resolution faceSize x faceSize per face,
// ready for both CPU ([PrefilterEnvironmentHDR], [ComputeIrradianceSHHDR]) and
// GPU ([GPUPMREMGenerator]) PBR image-based lighting.
//
// Inspired by Three.js RoomEnvironment, it ray-intersects an enclosed neutral
// cyclorama studio room with an overhead key softbox, warm side key panel,
// cool side fill panel, back rim strip, and softly graded neutral room bounce,
// preserving linear HDR highlights above 1.0 without requiring external .hdr
// assets. Returns an error wrapping [ErrInvalidCubemap] when faceSize <= 0.
func StudioEnvironmentHDRCubemap(faceSize int) (*HDRCubemap, error) {
	return studioEnvironmentHDRCubemap(faceSize, nil)
}

// StudioEnvironmentHDRCubemapRotated is [StudioEnvironmentHDRCubemap] with the
// studio rotated by rotation (a pure rotation without scale or translation).
// Each output texel direction d samples the room at rotation^-1 * d so the
// visible skybox and baked IBL rotate together.
func StudioEnvironmentHDRCubemapRotated(faceSize int, rotation math3d.Mat4) (*HDRCubemap, error) {
	inverse := rotation.Transpose()
	return studioEnvironmentHDRCubemap(faceSize, &inverse)
}

func studioEnvironmentHDRCubemap(faceSize int, inverse *math3d.Mat4) (*HDRCubemap, error) {
	if faceSize <= 0 {
		return nil, fmt.Errorf("%w: faceSize %d must be positive", ErrInvalidCubemap, faceSize)
	}
	cm, err := NewHDRCubemap(faceSize)
	if err != nil {
		return nil, err
	}
	invSize := 1.0 / float64(faceSize)
	runFace := func(face gpu.CubeFace) {
		dst := cm.Faces[face]
		for py := range faceSize {
			v := float32((float64(py) + 0.5) * invSize)
			row := dst[py*faceSize : (py+1)*faceSize]
			for px := range faceSize {
				u := float32((float64(px) + 0.5) * invSize)
				d := CubeFaceDirection(face, u, v)
				if inverse != nil {
					d = inverse.TransformDir(d)
				}
				row[px] = evaluateStudioDirection(d)
			}
		}
	}
	if faceSize >= 16 && runtime.GOMAXPROCS(0) > 1 {
		var wg sync.WaitGroup
		wg.Add(6)
		for f := range gpu.CubeFace(ProbeCubeFaceCount) {
			go func(face gpu.CubeFace) {
				defer wg.Done()
				runFace(face)
			}(f)
		}
		wg.Wait()
	} else {
		for f := range gpu.CubeFace(ProbeCubeFaceCount) {
			runFace(f)
		}
	}
	return cm, nil
}

func evaluateStudioDirection(dir math3d.Vec3) [3]float32 {
	dx, dy, dz := float64(dir.X), float64(dir.Y), float64(dir.Z)
	invLen := 1.0 / math.Sqrt(max(dx*dx+dy*dy+dz*dz, 1e-12))
	dx, dy, dz = dx*invLen, dy*invLen, dz*invLen

	// Ray-box intersection from (0, studioOriginY, 0) against
	// [-studioRoomHalfX, studioRoomHalfX] x [studioRoomMinY, studioRoomMaxY] x [-studioRoomHalfZ, studioRoomHalfZ].
	const inf = 1e30
	tBest := inf
	hitAxis := 1
	hitSign := 1.0

	if math.Abs(dx) > 1e-8 {
		var bound, sgn float64
		if dx > 0 {
			bound, sgn = studioRoomHalfX, 1
		} else {
			bound, sgn = -studioRoomHalfX, -1
		}
		if t := bound / dx; t > 0 && t < tBest {
			tBest, hitAxis, hitSign = t, 0, sgn
		}
	}
	if math.Abs(dy) > 1e-8 {
		var bound, sgn float64
		if dy > 0 {
			bound, sgn = studioRoomMaxY-studioOriginY, 1
		} else {
			bound, sgn = studioRoomMinY-studioOriginY, -1
		}
		if t := bound / dy; t > 0 && t < tBest {
			tBest, hitAxis, hitSign = t, 1, sgn
		}
	}
	if math.Abs(dz) > 1e-8 {
		var bound, sgn float64
		if dz > 0 {
			bound, sgn = studioRoomHalfZ, 1
		} else {
			bound, sgn = -studioRoomHalfZ, -1
		}
		if t := bound / dz; t > 0 && t < tBest {
			tBest, hitAxis, hitSign = t, 2, sgn
		}
	}

	hx := dx * tBest
	hy := studioOriginY + dy*tBest
	hz := dz * tBest

	// Neutral cyclorama room bounce with soft vertical height gradient and subtle
	// corner ambient occlusion so specular gradients stay smooth across faces.
	heightFrac := clamp64((hy-studioRoomMinY)/(studioRoomMaxY-studioRoomMinY), 0, 1)
	var col [3]float64
	if hitAxis == 1 && hitSign < 0 {
		// Floor: soft neutral cyclorama bounce brighter near center, darker toward walls.
		r2 := (hx*hx + hz*hz) / (studioRoomHalfX*studioRoomHalfX + studioRoomHalfZ*studioRoomHalfZ)
		floorBounce := 0.24 - 0.08*clamp64(r2, 0, 1)
		col = [3]float64{floorBounce, floorBounce, floorBounce * 1.02}
	} else if hitAxis == 1 && hitSign > 0 {
		// Ceiling base bounce around the overhead key softbox.
		col = [3]float64{0.34, 0.35, 0.37}
	} else {
		// Side walls: gentle vertical cyclorama ramp with subtle warm (+X) / cool (-X) balance.
		base := 0.20 + 0.16*heightFrac
		warmth := clamp64(hx/studioRoomHalfX, -1, 1) * 0.015
		col = [3]float64{base + warmth, base, base - warmth}
	}

	// Add emissive studio softbox panels on the hit wall.
	var uCoord, vCoord float64
	switch hitAxis {
	case 0: // X wall -> (Y, Z)
		uCoord, vCoord = hy, hz
	case 1: // Y wall -> (X, Z)
		uCoord, vCoord = hx, hz
	default: // Z wall -> (X, Y)
		uCoord, vCoord = hx, hy
	}

	for i := range studioRoomSoftboxes {
		p := &studioRoomSoftboxes[i]
		if p.axis != hitAxis || p.sign != hitSign {
			continue
		}
		w := studioPanelMask(uCoord, p.uMin, p.uMax, p.feather) *
			studioPanelMask(vCoord, p.vMin, p.vMax, p.feather)
		if w > 0 {
			col[0] += p.radiance[0] * w
			col[1] += p.radiance[1] * w
			col[2] += p.radiance[2] * w
		}
	}

	return [3]float32{
		float32(max(col[0], 0)),
		float32(max(col[1], 0)),
		float32(max(col[2], 0)),
	}
}

func studioPanelMask(coord, lo, hi, feather float64) float64 {
	if feather <= 0 {
		if coord >= lo && coord <= hi {
			return 1
		}
		return 0
	}
	inLo := studioSmoothstep(lo-feather, lo+feather, coord)
	inHi := 1.0 - studioSmoothstep(hi-feather, hi+feather, coord)
	return inLo * inHi
}

func studioSmoothstep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := clamp64((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3.0 - 2.0*t)
}
