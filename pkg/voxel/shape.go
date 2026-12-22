package voxel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// BlockShape identifies the geometric model used to mesh a block.
type BlockShape string

const (
	// ShapeCube is the default full 1x1x1 voxel cube.
	ShapeCube BlockShape = "cube"
	// ShapeSlab is a half-height horizontal slab (bottom half by default; top
	// half when [BlockState.Half] is [HalfTop]).
	ShapeSlab BlockShape = "slab"
	// ShapeStair is an L-shaped stair block oriented by [BlockState.Facing] and
	// inverted when [BlockState.Half] is [HalfTop].
	ShapeStair BlockShape = "stair"
	// ShapeCross renders two intersecting double-sided diagonal quads (such as
	// tall grass, flowers, or saplings).
	ShapeCross BlockShape = "cross"
	// ShapeFluid renders a fractional-height fluid block whose top surface is
	// governed by [BlockState.FluidLevel] (0 = full height, 1..7 = (8-level)/8).
	ShapeFluid BlockShape = "fluid"
	// ShapeCustom renders user-defined [BlockDef.ShapeBoxes] and/or
	// [BlockDef.ShapeQuads], rotated around Y by [BlockState.Facing].
	ShapeCustom BlockShape = "custom"
)

// ValidBlockShape reports whether s is empty (defaulting to [ShapeCube]) or one
// of the supported [BlockShape] constants.
func ValidBlockShape(s BlockShape) bool {
	switch s {
	case "", ShapeCube, ShapeSlab, ShapeStair, ShapeCross, ShapeFluid, ShapeCustom:
		return true
	default:
		return false
	}
}

func (s BlockShape) effective() BlockShape {
	if s == "" {
		return ShapeCube
	}
	return s
}

// ShapeBox is an axis-aligned sub-voxel box in unit voxel coordinates [0, 1]^3.
type ShapeBox struct {
	Min math3d.Vec3
	Max math3d.Vec3
}

// ShapeQuad is an explicit oriented quad in unit voxel coordinates [0, 1]^3.
// Corners must be ordered counter-clockwise when viewed from the front face.
type ShapeQuad struct {
	Corners     [4]math3d.Vec3
	DoubleSided bool
}

func validateBlockShapeDef(shape BlockShape, boxes []ShapeBox, quads []ShapeQuad) error {
	if !ValidBlockShape(shape) {
		return fmt.Errorf("invalid block shape %q", shape)
	}
	eff := shape.effective()
	if eff != ShapeCustom {
		if len(boxes) > 0 || len(quads) > 0 {
			return fmt.Errorf("shapeBoxes/shapeQuads are only allowed when shape is %q", ShapeCustom)
		}
		return nil
	}
	if len(boxes) == 0 && len(quads) == 0 {
		return fmt.Errorf("custom shape must define at least one shapeBox or shapeQuad")
	}
	for i, b := range boxes {
		if !isFiniteVec3(b.Min) || !isFiniteVec3(b.Max) {
			return fmt.Errorf("shapeBoxes[%d] coordinates must be finite", i)
		}
		if b.Min.X < 0 || b.Min.Y < 0 || b.Min.Z < 0 ||
			b.Max.X > 1 || b.Max.Y > 1 || b.Max.Z > 1 ||
			b.Min.X >= b.Max.X || b.Min.Y >= b.Max.Y || b.Min.Z >= b.Max.Z {
			return fmt.Errorf("shapeBoxes[%d] must satisfy 0 <= min < max <= 1", i)
		}
	}
	for i, q := range quads {
		for j, c := range q.Corners {
			if !isFiniteVec3(c) || c.X < 0 || c.X > 1 || c.Y < 0 || c.Y > 1 || c.Z < 0 || c.Z > 1 {
				return fmt.Errorf("shapeQuads[%d].corners[%d] must be finite and within [0, 1]^3", i, j)
			}
		}
		n := q.Corners[1].Sub(q.Corners[0]).Cross(q.Corners[2].Sub(q.Corners[0]))
		if n.LenSq() < 1e-10 {
			return fmt.Errorf("shapeQuads[%d] is degenerate", i)
		}
		n2 := q.Corners[2].Sub(q.Corners[0]).Cross(q.Corners[3].Sub(q.Corners[0]))
		if n2.LenSq() < 1e-10 || n2.Dot(n) <= 0 {
			return fmt.Errorf("shapeQuads[%d] has degenerate or inverted second triangle", i)
		}
	}
	return nil
}

// Facing is the 4-way horizontal orientation of a voxel around the +Y axis.
type Facing uint8

const (
	// FacingNorth faces -Z (0 degrees, default).
	FacingNorth Facing = 0
	// FacingEast faces +X (90 degrees clockwise around +Y viewed from above).
	FacingEast Facing = 1
	// FacingSouth faces +Z (180 degrees).
	FacingSouth Facing = 2
	// FacingWest faces -X (270 degrees clockwise around +Y viewed from above).
	FacingWest Facing = 3
)

// BlockHalf selects the bottom or top half of a slab or upright/inverted stair.
type BlockHalf uint8

const (
	HalfBottom BlockHalf = 0
	HalfTop    BlockHalf = 1
)

// MaxFluidLevel is the highest fractional fluid level stored in [BlockState]
// (0 = full height 1.0, 7 = 1/8 voxel height).
const MaxFluidLevel uint8 = 7

// BlockState packs per-voxel orientation and shape metadata into one byte:
//   - bits 0..1: [Facing] (0=North/-Z, 1=East/+X, 2=South/+Z, 3=West/-X)
//   - bit 2:     [BlockHalf] (0=Bottom, 1=Top)
//   - bits 3..5: FluidLevel (0..7; 0=full, 1..7=(8-level)/8)
//   - bits 6..7: custom user bits (0..3)
type BlockState uint8

const (
	stateFacingMask BlockState = 0x03
	stateHalfBit    BlockState = 0x04
	stateFluidShift            = 3
	stateFluidMask  BlockState = 0x07 << stateFluidShift
)

// MakeBlockState packs facing, half, and fluidLevel (clamped to 0..7) into a [BlockState].
func MakeBlockState(facing Facing, half BlockHalf, fluidLevel uint8) BlockState {
	if fluidLevel > MaxFluidLevel {
		fluidLevel = MaxFluidLevel
	}
	var s BlockState
	s |= BlockState(facing) & stateFacingMask
	if half == HalfTop {
		s |= stateHalfBit
	}
	s |= BlockState(fluidLevel) << stateFluidShift
	return s
}

// Facing returns the 4-way horizontal facing stored in s.
func (s BlockState) Facing() Facing {
	return Facing(s & stateFacingMask)
}

// WithFacing returns a copy of s with its horizontal facing set to f.
func (s BlockState) WithFacing(f Facing) BlockState {
	return (s &^ stateFacingMask) | (BlockState(f) & stateFacingMask)
}

// Half returns whether s selects the bottom or top half.
func (s BlockState) Half() BlockHalf {
	if s&stateHalfBit != 0 {
		return HalfTop
	}
	return HalfBottom
}

// WithHalf returns a copy of s with its half bit set to h.
func (s BlockState) WithHalf(h BlockHalf) BlockState {
	if h == HalfTop {
		return s | stateHalfBit
	}
	return s &^ stateHalfBit
}

// FluidLevel returns the fractional fluid level in [0, 7] (0 = full height).
func (s BlockState) FluidLevel() uint8 {
	return uint8((s & stateFluidMask) >> stateFluidShift)
}

// WithFluidLevel returns a copy of s with its fluid level set to level (clamped to 0..7).
func (s BlockState) WithFluidLevel(level uint8) BlockState {
	if level > MaxFluidLevel {
		level = MaxFluidLevel
	}
	return (s &^ stateFluidMask) | (BlockState(level) << stateFluidShift)
}

// FluidHeight returns the normalized top-surface height in (0, 1] for s:
// 1.0 for level 0, down to 0.125 (1/8) for level 7.
func (s BlockState) FluidHeight() float32 {
	return float32(8-s.FluidLevel()) / 8.0
}

// rotatePointXZ rotates a unit-voxel point p in [0, 1]^3 clockwise around
// (0.5, y, 0.5) by f*90 degrees. Determinant is +1, preserving CCW winding.
func rotatePointXZ(p math3d.Vec3, f Facing) math3d.Vec3 {
	switch f & 3 {
	case FacingEast:
		return math3d.Vec3{X: 1 - p.Z, Y: p.Y, Z: p.X}
	case FacingSouth:
		return math3d.Vec3{X: 1 - p.X, Y: p.Y, Z: 1 - p.Z}
	case FacingWest:
		return math3d.Vec3{X: p.Z, Y: p.Y, Z: 1 - p.X}
	default:
		return p
	}
}

func rotateBoxXZ(b ShapeBox, f Facing) ShapeBox {
	a := rotatePointXZ(b.Min, f)
	c := rotatePointXZ(b.Max, f)
	return ShapeBox{
		Min: math3d.Vec3{X: min(a.X, c.X), Y: min(a.Y, c.Y), Z: min(a.Z, c.Z)},
		Max: math3d.Vec3{X: max(a.X, c.X), Y: max(a.Y, c.Y), Z: max(a.Z, c.Z)},
	}
}

func rotateFaceXZ(face Face, f Facing) Face {
	switch face {
	case FacePosY, FaceNegY:
		return face
	}
	// Order around Y clockwise looking down: NegZ(N) -> PosX(E) -> PosZ(S) -> NegX(W).
	var dir int
	switch face {
	case FaceNegZ:
		dir = 0
	case FacePosX:
		dir = 1
	case FacePosZ:
		dir = 2
	case FaceNegX:
		dir = 3
	}
	dir = (dir + int(f&3)) & 3
	switch dir {
	case 0:
		return FaceNegZ
	case 1:
		return FacePosX
	case 2:
		return FacePosZ
	default:
		return FaceNegX
	}
}

// meshNonCubeBlocks emits geometry for every non-cube block in the chunk
// (slabs, stairs, cross-quad foliage, fractional fluids, and custom shapes).
func (m *Mesher) meshNonCubeBlocks(w *World, ch *Chunk, n int, vs float32, baseOffset math3d.Vec3, opts MeshOptions) {
	if m.yMax < m.yMin {
		return
	}
	reg := w.registry
	style := resolveLightStyle(opts.LightStyle)
	p := m.padSize
	strides := [3]int{1, p * p, p}

	for ly := m.yMin; ly <= m.yMax; ly++ {
		py := ly + 1
		for lz := range n {
			pz := lz + 1
			for lx := range n {
				px := lx + 1
				idx := (py*p+pz)*p + px
				id := m.padded[idx]
				if id == Air || reg.IsFullCube(id) {
					continue
				}
				shape := reg.Shape(id)
				state := ch.GetState(lx, ly, lz)
				voxOrigin := math3d.Vec3{
					X: baseOffset.X + float32(lx)*vs,
					Y: baseOffset.Y + float32(ly)*vs,
					Z: baseOffset.Z + float32(lz)*vs,
				}
				matID := reg.MaterialID(id)
				selfScalar := reg.scalarEmissive(id)
				selfRGB := reg.emissiveRGBPacked(id)
				firstColor := len(m.colBuf)

				switch shape {
				case ShapeSlab:
					m.emitSlab(w, ch, lx, ly, lz, idx, strides, id, state, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
				case ShapeStair:
					m.emitStair(idx, strides, state, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
				case ShapeCross:
					m.emitCross(idx, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
				case ShapeFluid:
					m.emitFluid(w, ch, lx, ly, lz, idx, strides, id, state, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
				case ShapeCustom:
					if cs, ok := reg.customShape(id); ok {
						m.emitCustomShape(idx, strides, cs, state, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
					}
				}
				if m.colored {
					bc := reg.Color(id)
					for i := firstColor; i < len(m.colBuf); i++ {
						m.colBuf[i] = tintVertex(m.colBuf[i], bc)
					}
				}
			}
		}
	}
}

func (m *Mesher) sampleSubVoxelLight(curIdx, sampleIdx int, selfScalar uint8, selfRGB uint16) (sky, scalar uint8, rgb uint16) {
	if sampleIdx < 0 || sampleIdx >= len(m.paddedLight) {
		sampleIdx = curIdx
	}
	lb := m.paddedLight[sampleIdx]
	sky = unpackSky(lb)
	scalar = unpackBlock(lb)
	if m.hasPaddedRGB {
		rgb = m.paddedRGB[sampleIdx]
	}
	if selfScalar > scalar {
		scalar = selfScalar
	}
	if selfRGB != 0 {
		rgb = maxRGBPackedPair(rgb, selfRGB)
	}
	return sky, scalar, rgb
}

func (m *Mesher) appendShapeQuad(
	v0, v1, v2, v3 math3d.Vec3,
	normal math3d.Vec3,
	u0, v0UV, u1, v1UV float32,
	matID uint32,
	sky, scalar uint8,
	rgb uint16,
	opts MeshOptions,
	style LightStyle,
) {
	baseVert := uint32(len(m.posBuf))
	m.posBuf = append(m.posBuf, v0, v1, v2, v3)
	m.normBuf = append(m.normBuf, normal, normal, normal, normal)
	if opts.UVMode == UVUnit {
		m.uvBuf = append(m.uvBuf,
			math3d.Vec2{X: 0, Y: 0},
			math3d.Vec2{X: 1, Y: 0},
			math3d.Vec2{X: 1, Y: 1},
			math3d.Vec2{X: 0, Y: 1},
		)
	} else {
		m.uvBuf = append(m.uvBuf,
			math3d.Vec2{X: u0, Y: v0UV},
			math3d.Vec2{X: u1, Y: v0UV},
			math3d.Vec2{X: u1, Y: v1UV},
			math3d.Vec2{X: u0, Y: v1UV},
		)
	}

	aoScale := float32(1)
	if opts.AmbientOcclusion {
		m.aoBuf = append(m.aoBuf, 3, 3, 3, 3)
	}
	if opts.Lighting {
		rgbArr := unpackRGB(rgb)
		effBlk := max(scalar, max(rgbArr[0], rgbArr[1], rgbArr[2]))
		col := CombineLightColorRGB(sky, scalar, rgbArr, aoScale, style)
		m.skyBuf = append(m.skyBuf, sky, sky, sky, sky)
		m.blkBuf = append(m.blkBuf, effBlk, effBlk, effBlk, effBlk)
		m.rgbBuf = append(m.rgbBuf, rgbArr, rgbArr, rgbArr, rgbArr)
		m.colBuf = append(m.colBuf, col, col, col, col)
	} else if m.colored {
		// meshNonCubeBlocks multiplies the block's color into these after the shape is emitted.
		m.colBuf = append(m.colBuf, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
	}

	bucket := m.getMatBucket(matID)
	if len(bucket) == 0 {
		m.matOrder = append(m.matOrder, matID)
	}
	bucket = append(bucket,
		baseVert+0, baseVert+1, baseVert+2,
		baseVert+0, baseVert+2, baseVert+3,
	)
	m.setMatBucket(matID, bucket)
}

func (m *Mesher) emitSubBoxFace(
	box ShapeBox,
	face Face,
	curIdx int,
	strides [3]int,
	voxOrigin math3d.Vec3,
	vs float32,
	matID uint32,
	selfScalar uint8,
	selfRGB uint16,
	opts MeshOptions,
	style LightStyle,
) {
	x0 := voxOrigin.X + box.Min.X*vs
	y0 := voxOrigin.Y + box.Min.Y*vs
	z0 := voxOrigin.Z + box.Min.Z*vs
	x1 := voxOrigin.X + box.Max.X*vs
	y1 := voxOrigin.Y + box.Max.Y*vs
	z1 := voxOrigin.Z + box.Max.Z*vs

	var v0, v1, v2, v3 math3d.Vec3
	var u0, vv0, u1, vv1 float32
	flush := false
	var stepOff int

	switch face {
	case FacePosX:
		v0 = math3d.Vec3{X: x1, Y: y0, Z: z1}
		v1 = math3d.Vec3{X: x1, Y: y0, Z: z0}
		v2 = math3d.Vec3{X: x1, Y: y1, Z: z0}
		v3 = math3d.Vec3{X: x1, Y: y1, Z: z1}
		u0, vv0, u1, vv1 = box.Min.Z, box.Min.Y, box.Max.Z, box.Max.Y
		flush = box.Max.X >= 1-1e-5
		stepOff = strides[0]
	case FaceNegX:
		v0 = math3d.Vec3{X: x0, Y: y0, Z: z0}
		v1 = math3d.Vec3{X: x0, Y: y0, Z: z1}
		v2 = math3d.Vec3{X: x0, Y: y1, Z: z1}
		v3 = math3d.Vec3{X: x0, Y: y1, Z: z0}
		u0, vv0, u1, vv1 = box.Min.Z, box.Min.Y, box.Max.Z, box.Max.Y
		flush = box.Min.X <= 1e-5
		stepOff = -strides[0]
	case FacePosY:
		v0 = math3d.Vec3{X: x0, Y: y1, Z: z1}
		v1 = math3d.Vec3{X: x1, Y: y1, Z: z1}
		v2 = math3d.Vec3{X: x1, Y: y1, Z: z0}
		v3 = math3d.Vec3{X: x0, Y: y1, Z: z0}
		u0, vv0, u1, vv1 = box.Min.X, box.Min.Z, box.Max.X, box.Max.Z
		flush = box.Max.Y >= 1-1e-5
		stepOff = strides[1]
	case FaceNegY:
		v0 = math3d.Vec3{X: x0, Y: y0, Z: z0}
		v1 = math3d.Vec3{X: x1, Y: y0, Z: z0}
		v2 = math3d.Vec3{X: x1, Y: y0, Z: z1}
		v3 = math3d.Vec3{X: x0, Y: y0, Z: z1}
		u0, vv0, u1, vv1 = box.Min.X, box.Min.Z, box.Max.X, box.Max.Z
		flush = box.Min.Y <= 1e-5
		stepOff = -strides[1]
	case FacePosZ:
		v0 = math3d.Vec3{X: x0, Y: y0, Z: z1}
		v1 = math3d.Vec3{X: x1, Y: y0, Z: z1}
		v2 = math3d.Vec3{X: x1, Y: y1, Z: z1}
		v3 = math3d.Vec3{X: x0, Y: y1, Z: z1}
		u0, vv0, u1, vv1 = box.Min.X, box.Min.Y, box.Max.X, box.Max.Y
		flush = box.Max.Z >= 1-1e-5
		stepOff = strides[2]
	case FaceNegZ:
		v0 = math3d.Vec3{X: x1, Y: y0, Z: z0}
		v1 = math3d.Vec3{X: x0, Y: y0, Z: z0}
		v2 = math3d.Vec3{X: x0, Y: y1, Z: z0}
		v3 = math3d.Vec3{X: x1, Y: y1, Z: z0}
		u0, vv0, u1, vv1 = box.Min.X, box.Min.Y, box.Max.X, box.Max.Y
		flush = box.Min.Z <= 1e-5
		stepOff = -strides[2]
	}

	sampleIdx := curIdx
	if flush {
		sampleIdx = curIdx + stepOff
	}
	var sky, scalar uint8
	var rgb uint16
	if opts.Lighting {
		sky, scalar, rgb = m.sampleSubVoxelLight(curIdx, sampleIdx, selfScalar, selfRGB)
	}
	m.appendShapeQuad(v0, v1, v2, v3, faceNormals[face], u0, vv0, u1, vv1, matID, sky, scalar, rgb, opts, style)
}

func (m *Mesher) neighborState(w *World, ch *Chunk, lx, ly, lz int, step BlockCoord, ignoreNeighbors bool) BlockState {
	nx, ny, nz := lx+step.X, ly+step.Y, lz+step.Z
	n := ch.size
	if nx >= 0 && nx < n && ny >= 0 && ny < n && nz >= 0 && nz < n {
		return ch.GetState(nx, ny, nz)
	}
	if ignoreNeighbors {
		return 0
	}
	origin := w.ChunkOrigin(ch.coord)
	return w.GetState(BlockCoord{X: origin.X + nx, Y: origin.Y + ny, Z: origin.Z + nz})
}

func (m *Mesher) emitSlab(
	w *World, ch *Chunk, lx, ly, lz, curIdx int, strides [3]int,
	id BlockID, state BlockState, voxOrigin math3d.Vec3, vs float32,
	matID uint32, selfScalar uint8, selfRGB uint16, opts MeshOptions, style LightStyle,
) {
	half := state.Half()
	box := ShapeBox{
		Min: math3d.Vec3{X: 0, Y: 0, Z: 0},
		Max: math3d.Vec3{X: 1, Y: 0.5, Z: 1},
	}
	if half == HalfTop {
		box.Min.Y = 0.5
		box.Max.Y = 1
	}

	for face := range Face(FaceCount) {
		step := faceSteps[face]
		nbIdx := curIdx + step.X*strides[0] + step.Y*strides[1] + step.Z*strides[2]
		switch face {
		case FaceNegY:
			if half == HalfBottom && m.opaque[nbIdx] {
				continue
			}
		case FacePosY:
			if half == HalfTop && m.opaque[nbIdx] {
				continue
			}
		default:
			// Side faces are culled by full-opaque neighbors or identical slabs on the same half.
			if m.opaque[nbIdx] {
				continue
			}
			if m.padded[nbIdx] == id {
				if m.neighborState(w, ch, lx, ly, lz, step, opts.IgnoreNeighbors).Half() == half {
					continue
				}
			}
		}
		m.emitSubBoxFace(box, face, curIdx, strides, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
	}
}

func (m *Mesher) emitStair(
	curIdx int, strides [3]int,
	state BlockState, voxOrigin math3d.Vec3, vs float32,
	matID uint32, selfScalar uint8, selfRGB uint16, opts MeshOptions, style LightStyle,
) {
	facing := state.Facing()
	half := state.Half()

	// Canonical FacingNorth (-Z): back half [0..1, 0..1, 0..0.5] + front half
	// [0..1, 0..0.5, 0.5..1] (or Y in [0.5..1] when inverted HalfTop).
	backBox := rotateBoxXZ(ShapeBox{
		Min: math3d.Vec3{X: 0, Y: 0, Z: 0},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 0.5},
	}, facing)
	frontMinY, frontMaxY := float32(0), float32(0.5)
	riserMinY, riserMaxY := float32(0.5), float32(1)
	if half == HalfTop {
		frontMinY, frontMaxY = 0.5, 1
		riserMinY, riserMaxY = 0, 0.5
	}
	frontBox := rotateBoxXZ(ShapeBox{
		Min: math3d.Vec3{X: 0, Y: frontMinY, Z: 0.5},
		Max: math3d.Vec3{X: 1, Y: frontMaxY, Z: 1},
	}, facing)
	riserBox := rotateBoxXZ(ShapeBox{
		Min: math3d.Vec3{X: 0, Y: riserMinY, Z: 0},
		Max: math3d.Vec3{X: 1, Y: riserMaxY, Z: 0.5},
	}, facing)

	innerFrontFace := rotateFaceXZ(FacePosZ, facing) // backBox's face touching frontBox
	innerBackFace := rotateFaceXZ(FaceNegZ, facing)  // frontBox's face touching backBox

	emitCull := func(box ShapeBox, face Face) {
		step := faceSteps[face]
		nbIdx := curIdx + step.X*strides[0] + step.Y*strides[1] + step.Z*strides[2]
		if m.opaque[nbIdx] && isBoxFaceFlush(box, face) {
			return
		}
		m.emitSubBoxFace(box, face, curIdx, strides, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
	}

	for face := range Face(FaceCount) {
		if face == innerFrontFace {
			// Emit only the exposed riser portion of the back box's inner face.
			m.emitSubBoxFace(riserBox, face, curIdx, strides, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
		} else {
			emitCull(backBox, face)
		}
		if face != innerBackFace {
			emitCull(frontBox, face)
		}
	}
}

func (m *Mesher) emitCross(
	curIdx int, voxOrigin math3d.Vec3, vs float32,
	matID uint32, selfScalar uint8, selfRGB uint16, opts MeshOptions, style LightStyle,
) {
	var sky, scalar uint8
	var rgb uint16
	if opts.Lighting {
		sky, scalar, rgb = m.sampleSubVoxelLight(curIdx, curIdx, selfScalar, selfRGB)
	}
	invSqrt2 := float32(1.0 / math.Sqrt2)

	// Diagonal 1: (0,0,0) -> (1,0,1) -> (1,1,1) -> (0,1,0).
	a0 := voxOrigin
	a1 := math3d.Vec3{X: voxOrigin.X + vs, Y: voxOrigin.Y, Z: voxOrigin.Z + vs}
	a2 := math3d.Vec3{X: voxOrigin.X + vs, Y: voxOrigin.Y + vs, Z: voxOrigin.Z + vs}
	a3 := math3d.Vec3{X: voxOrigin.X, Y: voxOrigin.Y + vs, Z: voxOrigin.Z}
	n1 := math3d.Vec3{X: -invSqrt2, Y: 0, Z: invSqrt2}
	m.appendShapeQuad(a0, a1, a2, a3, n1, 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)
	m.appendShapeQuad(a0, a3, a2, a1, n1.Neg(), 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)

	// Diagonal 2: (1,0,0) -> (0,0,1) -> (0,1,1) -> (1,1,0).
	b0 := math3d.Vec3{X: voxOrigin.X + vs, Y: voxOrigin.Y, Z: voxOrigin.Z}
	b1 := math3d.Vec3{X: voxOrigin.X, Y: voxOrigin.Y, Z: voxOrigin.Z + vs}
	b2 := math3d.Vec3{X: voxOrigin.X, Y: voxOrigin.Y + vs, Z: voxOrigin.Z + vs}
	b3 := math3d.Vec3{X: voxOrigin.X + vs, Y: voxOrigin.Y + vs, Z: voxOrigin.Z}
	n2 := math3d.Vec3{X: -invSqrt2, Y: 0, Z: -invSqrt2}
	m.appendShapeQuad(b0, b1, b2, b3, n2, 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)
	m.appendShapeQuad(b0, b3, b2, b1, n2.Neg(), 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)
}

func (m *Mesher) emitFluid(
	w *World, ch *Chunk, lx, ly, lz, curIdx int, strides [3]int,
	id BlockID, state BlockState, voxOrigin math3d.Vec3, vs float32,
	matID uint32, selfScalar uint8, selfRGB uint16, opts MeshOptions, style LightStyle,
) {
	h := state.FluidHeight()
	// If the same fluid sits directly above, fill to full height 1.0 for seamless waterfalls/columns.
	upIdx := curIdx + strides[1]
	hasSameAbove := m.padded[upIdx] == id
	if hasSameAbove {
		h = 1.0
	}
	box := ShapeBox{
		Min: math3d.Vec3{X: 0, Y: 0, Z: 0},
		Max: math3d.Vec3{X: 1, Y: h, Z: 1},
	}

	for face := range Face(FaceCount) {
		step := faceSteps[face]
		nbIdx := curIdx + step.X*strides[0] + step.Y*strides[1] + step.Z*strides[2]
		switch face {
		case FacePosY:
			if hasSameAbove || (h >= 1-1e-5 && m.opaque[nbIdx]) {
				continue
			}
		case FaceNegY:
			if m.opaque[nbIdx] || m.padded[nbIdx] == id {
				continue
			}
		default:
			if m.opaque[nbIdx] {
				continue
			}
			if m.padded[nbIdx] == id {
				nbH := m.neighborState(w, ch, lx, ly, lz, step, opts.IgnoreNeighbors).FluidHeight()
				if m.padded[nbIdx+strides[1]] == id {
					nbH = 1.0
				}
				if nbH >= h-1e-5 {
					continue
				}
			}
		}
		m.emitSubBoxFace(box, face, curIdx, strides, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
	}
}

func (m *Mesher) emitCustomShape(
	curIdx int, strides [3]int,
	cs customShapeData, state BlockState, voxOrigin math3d.Vec3, vs float32,
	matID uint32, selfScalar uint8, selfRGB uint16, opts MeshOptions, style LightStyle,
) {
	facing := state.Facing()
	for _, rawBox := range cs.boxes {
		box := rotateBoxXZ(rawBox, facing)
		for face := range Face(FaceCount) {
			step := faceSteps[face]
			nbIdx := curIdx + step.X*strides[0] + step.Y*strides[1] + step.Z*strides[2]
			if m.opaque[nbIdx] && isBoxFaceFlush(box, face) {
				continue
			}
			m.emitSubBoxFace(box, face, curIdx, strides, voxOrigin, vs, matID, selfScalar, selfRGB, opts, style)
		}
	}

	if len(cs.quads) == 0 {
		return
	}
	var sky, scalar uint8
	var rgb uint16
	if opts.Lighting {
		sky, scalar, rgb = m.sampleSubVoxelLight(curIdx, curIdx, selfScalar, selfRGB)
	}
	for _, q := range cs.quads {
		c0 := rotatePointXZ(q.Corners[0], facing)
		c1 := rotatePointXZ(q.Corners[1], facing)
		c2 := rotatePointXZ(q.Corners[2], facing)
		c3 := rotatePointXZ(q.Corners[3], facing)

		v0 := voxOrigin.Add(c0.Scale(vs))
		v1 := voxOrigin.Add(c1.Scale(vs))
		v2 := voxOrigin.Add(c2.Scale(vs))
		v3 := voxOrigin.Add(c3.Scale(vs))

		n := c1.Sub(c0).Cross(c2.Sub(c0)).Norm()
		m.appendShapeQuad(v0, v1, v2, v3, n, 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)
		if q.DoubleSided {
			m.appendShapeQuad(v0, v3, v2, v1, n.Neg(), 0, 0, 1, 1, matID, sky, scalar, rgb, opts, style)
		}
	}
}

func isBoxFaceFlush(b ShapeBox, face Face) bool {
	const eps = 1e-5
	switch face {
	case FacePosX:
		return b.Max.X >= 1-eps
	case FaceNegX:
		return b.Min.X <= eps
	case FacePosY:
		return b.Max.Y >= 1-eps
	case FaceNegY:
		return b.Min.Y <= eps
	case FacePosZ:
		return b.Max.Z >= 1-eps
	case FaceNegZ:
		return b.Min.Z <= eps
	default:
		return false
	}
}
