package voxel

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// MaxLODLevel is the highest supported chunk downsampling LOD level
// (0 = 1x full resolution, 1 = 2x, 2 = 4x, 3 = 8x).
const MaxLODLevel uint8 = 3

// LODStep returns the voxel stride (1, 2, 4, or 8) for the given LOD level.
// Levels above [MaxLODLevel] are clamped to [MaxLODLevel].
func LODStep(level uint8) int {
	if level > MaxLODLevel {
		level = MaxLODLevel
	}
	return 1 << level
}

// effectiveLODLevel returns the clamped LOD level and step for a given chunk size.
func effectiveLODLevel(level uint8, chunkSize int) (effLevel uint8, step int) {
	if level > MaxLODLevel {
		level = MaxLODLevel
	}
	step = 1 << level
	for step > chunkSize && level > 0 {
		level--
		step = 1 << level
	}
	return level, step
}

type blockVote struct {
	id    BlockID
	count uint16
}

// downsampleCell chooses the dominant non-air BlockID in the step^3 sub-volume
// starting at chunk-local (bx, by, bz). Opaque full-cube blocks take priority
// over transparent/non-cube blocks; ties break deterministically by lowest ID.
// Air is returned only when every voxel in the cell is Air.
func downsampleCell(ch *Chunk, reg *Registry, bx, by, bz, step int) BlockID {
	n := ch.size
	var opVotes [16]blockVote
	opLen := 0
	var opOverflow map[BlockID]uint16

	var trVotes [16]blockVote
	trLen := 0
	var trOverflow map[BlockID]uint16

	addVote := func(id BlockID, votes *[16]blockVote, vLen *int, overflow *map[BlockID]uint16) {
		for i := range *vLen {
			if votes[i].id == id {
				votes[i].count++
				return
			}
		}
		if *vLen < len(votes) {
			votes[*vLen] = blockVote{id: id, count: 1}
			*vLen++
			return
		}
		if *overflow == nil {
			*overflow = make(map[BlockID]uint16, 16)
		}
		(*overflow)[id]++
	}

	for dy := range step {
		yOff := (by + dy) * n * n
		for dz := range step {
			rowOff := yOff + (bz+dz)*n + bx
			for dx := range step {
				id := ch.blocks.get(rowOff + dx)
				if id == Air {
					continue
				}
				if reg.IsOpaque(id) {
					addVote(id, &opVotes, &opLen, &opOverflow)
				} else if opLen == 0 {
					addVote(id, &trVotes, &trLen, &trOverflow)
				}
			}
		}
	}

	pickBest := func(votes *[16]blockVote, vLen int, overflow map[BlockID]uint16) BlockID {
		var bestID BlockID
		var bestCount uint16
		for i := range vLen {
			v := votes[i]
			if v.count > bestCount || (v.count == bestCount && (bestID == Air || v.id < bestID)) {
				bestID = v.id
				bestCount = v.count
			}
		}
		for id, c := range overflow {
			if c > bestCount || (c == bestCount && (bestID == Air || id < bestID)) {
				bestID = id
				bestCount = c
			}
		}
		return bestID
	}

	if opLen > 0 {
		return pickBest(&opVotes, opLen, opOverflow)
	}
	if trLen > 0 {
		return pickBest(&trVotes, trLen, trOverflow)
	}
	return Air
}

// neighborBoundaryAllOpaque reports whether every fine voxel on the step x step
// boundary patch of neighbor chunk nb touching faceDir is opaque. Requiring
// complete coverage prevents LOD chunks from culling faces that border partial
// geometry in higher-detail LOD 0 neighbors.
func neighborBoundaryAllOpaque(nb *Chunk, reg *Registry, face Face, g1, g2, step int) (BlockID, bool) {
	if nb == nil || nb.nonAir == 0 {
		return Air, false
	}
	n := nb.size
	var rep BlockID
	switch face {
	case FaceNegX: // neighbor at -X touches our x=0 via its x=n-1
		bx := n - 1
		by, bz := g1*step, g2*step
		for dy := range step {
			for dz := range step {
				id := nb.getUnchecked(bx, by+dy, bz+dz)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	case FacePosX: // neighbor at +X touches our x=n-1 via its x=0
		by, bz := g1*step, g2*step
		for dy := range step {
			for dz := range step {
				id := nb.getUnchecked(0, by+dy, bz+dz)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	case FaceNegY: // neighbor at -Y touches our y=0 via its y=n-1
		by := n - 1
		bx, bz := g1*step, g2*step
		for dz := range step {
			for dx := range step {
				id := nb.getUnchecked(bx+dx, by, bz+dz)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	case FacePosY: // neighbor at +Y touches our y=n-1 via its y=0
		bx, bz := g1*step, g2*step
		for dz := range step {
			for dx := range step {
				id := nb.getUnchecked(bx+dx, 0, bz+dz)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	case FaceNegZ: // neighbor at -Z touches our z=0 via its z=n-1
		bz := n - 1
		bx, by := g1*step, g2*step
		for dy := range step {
			for dx := range step {
				id := nb.getUnchecked(bx+dx, by+dy, bz)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	case FacePosZ: // neighbor at +Z touches our z=n-1 via its z=0
		bx, by := g1*step, g2*step
		for dy := range step {
			for dx := range step {
				id := nb.getUnchecked(bx+dx, by+dy, 0)
				if !reg.IsOpaque(id) {
					return Air, false
				}
				if rep == Air || id < rep {
					rep = id
				}
			}
		}
	}
	return rep, rep != Air
}

func downsampleLightCell(ls []uint8, rgb []uint16, blocks *palettedBlocks, reg *Registry, n, bx, by, bz, step int) (uint8, uint16) {
	if ls == nil && rgb == nil {
		return defaultLightByte, 0
	}
	var maxSky, maxBlk uint8
	var maxRGB uint16
	var permSky, permBlk uint8
	var permRGB uint16
	hasPerm := false

	for dy := range step {
		yOff := (by + dy) * n * n
		for dz := range step {
			rowOff := yOff + (bz+dz)*n + bx
			for dx := range step {
				idx := rowOff + dx
				lb := defaultLightByte
				if ls != nil {
					lb = ls[idx]
				}
				s := unpackSky(lb)
				b := unpackBlock(lb)
				var rv uint16
				if rgb != nil {
					rv = rgb[idx]
				}
				if s > maxSky {
					maxSky = s
				}
				if b > maxBlk {
					maxBlk = b
				}
				maxRGB = maxRGBPackedPair(maxRGB, rv)

				isPerm := true
				if blocks != nil {
					id := blocks.get(idx)
					if id != Air && reg.LightOpacity(id) >= MaxLightLevel {
						isPerm = false
					}
				}
				if isPerm {
					hasPerm = true
					if s > permSky {
						permSky = s
					}
					if b > permBlk {
						permBlk = b
					}
					permRGB = maxRGBPackedPair(permRGB, rv)
				}
			}
		}
	}
	if hasPerm {
		return packLight(permSky, permBlk), permRGB
	}
	return packLight(maxSky, maxBlk), maxRGB
}

func (m *Mesher) fillPaddedLOD(w *World, ch *Chunk, gn, step int, opts MeshOptions) {
	n := w.chunkSize
	p := m.padSize
	reg := w.registry
	cc := ch.coord

	clear(m.padded)
	clear(m.opaque)
	m.hasNonCube = false
	m.hasPaddedRGB = false
	if opts.Lighting {
		for i := range m.paddedLight {
			m.paddedLight[i] = defaultLightByte
		}
		if len(m.paddedRGB) > 0 {
			clear(m.paddedRGB)
		}
	}

	yMin, yMax := gn, -1
	for gy := range gn {
		py := gy + 1
		layerNonAir := false
		for gz := range gn {
			pz := gz + 1
			for gx := range gn {
				px := gx + 1
				idx := (py*p+pz)*p + px
				id := downsampleCell(ch, reg, gx*step, gy*step, gz*step, step)
				if id != Air {
					layerNonAir = true
					m.padded[idx] = id
					if reg.IsOpaque(id) {
						m.opaque[idx] = true
					}
				}
				if opts.Lighting {
					lb, rv := downsampleLightCell(ch.light, ch.rgbLight, &ch.blocks, reg, n, gx*step, gy*step, gz*step, step)
					m.paddedLight[idx] = lb
					if rv != 0 {
						m.paddedRGB[idx] = rv
						m.hasPaddedRGB = true
					}
				}
			}
		}
		if layerNonAir {
			if gy < yMin {
				yMin = gy
			}
			yMax = gy
		}
	}
	m.yMin = yMin
	m.yMax = yMax

	if opts.IgnoreNeighbors {
		return
	}

	// Pad the 6 face-adjacent slabs: a neighbor cell is marked opaque only when
	// ALL step x step fine voxels on the touching face are opaque.
	if nb := w.chunks[cc.Add(ChunkCoord{X: -1})]; nb != nil && nb.nonAir > 0 {
		for gy := range gn {
			for gz := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FaceNegX, gy, gz, step); ok {
					idx := m.padIdx(0, gy+1, gz+1)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{X: 1})]; nb != nil && nb.nonAir > 0 {
		for gy := range gn {
			for gz := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FacePosX, gy, gz, step); ok {
					idx := m.padIdx(gn+1, gy+1, gz+1)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Y: -1})]; nb != nil && nb.nonAir > 0 {
		for gz := range gn {
			for gx := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FaceNegY, gx, gz, step); ok {
					idx := m.padIdx(gx+1, 0, gz+1)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Y: 1})]; nb != nil && nb.nonAir > 0 {
		for gz := range gn {
			for gx := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FacePosY, gx, gz, step); ok {
					idx := m.padIdx(gx+1, gn+1, gz+1)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Z: -1})]; nb != nil && nb.nonAir > 0 {
		for gy := range gn {
			for gx := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FaceNegZ, gx, gy, step); ok {
					idx := m.padIdx(gx+1, gy+1, 0)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}
	if nb := w.chunks[cc.Add(ChunkCoord{Z: 1})]; nb != nil && nb.nonAir > 0 {
		for gy := range gn {
			for gx := range gn {
				if id, ok := neighborBoundaryAllOpaque(nb, reg, FacePosZ, gx, gy, step); ok {
					idx := m.padIdx(gx+1, gy+1, gn+1)
					m.padded[idx] = id
					m.opaque[idx] = true
				}
			}
		}
	}

	if opts.Lighting {
		m.fillPaddedLightNeighborsLOD(w, cc, gn, step, opts.SmoothLighting)
	}

	if !opts.AmbientOcclusion && !(opts.Lighting && opts.SmoothLighting) {
		return
	}

	// Copy the 12 edge strips and 8 corners for seamless cross-chunk AO and smooth lighting.
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, gn)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, gn)
			if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Y: dy})]; nb != nil && nb.nonAir > 0 {
				for gz := range gn {
					m.setPad(px, py, gz+1, downsampleCell(nb, reg, nlx*step, nly*step, gz*step, step), reg)
				}
			}
		}
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, gn)
			if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Z: dz})]; nb != nil && nb.nonAir > 0 {
				for gy := range gn {
					m.setPad(px, gy+1, pz, downsampleCell(nb, reg, nlx*step, gy*step, nlz*step, step), reg)
				}
			}
		}
	}
	for _, dy := range [2]int{-1, 1} {
		py, nly := padSide(dy, gn)
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, gn)
			if nb := w.chunks[cc.Add(ChunkCoord{Y: dy, Z: dz})]; nb != nil && nb.nonAir > 0 {
				for gx := range gn {
					m.setPad(gx+1, py, pz, downsampleCell(nb, reg, gx*step, nly*step, nlz*step, step), reg)
				}
			}
		}
	}
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, gn)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, gn)
			for _, dz := range [2]int{-1, 1} {
				pz, nlz := padSide(dz, gn)
				if nb := w.chunks[cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz})]; nb != nil && nb.nonAir > 0 {
					m.setPad(px, py, pz, downsampleCell(nb, reg, nlx*step, nly*step, nlz*step, step), reg)
				}
			}
		}
	}
}

func (m *Mesher) fillPaddedLightNeighborsLOD(w *World, cc ChunkCoord, gn, step int, smooth bool) {
	n := w.chunkSize
	reg := w.registry
	atBottom := w.hasMinChunkY && cc.Y == w.minChunkY

	sampleNb := func(ncc ChunkCoord, bx, by, bz int) (uint8, uint16) {
		nch := w.chunks[ncc]
		var blocks *palettedBlocks
		var ls []uint8
		var rgb []uint16
		if nch != nil {
			blocks = &nch.blocks
			ls = nch.light
			rgb = nch.rgbLight
		} else if al := w.airLight[ncc]; al != nil {
			ls = al.light
			rgb = al.rgbLight
		} else {
			return defaultLightByte, 0
		}
		return downsampleLightCell(ls, rgb, blocks, reg, n, bx, by, bz, step)
	}

	put := func(px, py, pz int, lb uint8, rv uint16) {
		idx := m.padIdx(px, py, pz)
		m.paddedLight[idx] = lb
		if rv != 0 {
			m.paddedRGB[idx] = rv
			m.hasPaddedRGB = true
		}
	}

	lastOff := (gn - 1) * step
	for gy := range gn {
		for gz := range gn {
			lb, rv := sampleNb(cc.Add(ChunkCoord{X: -1}), lastOff, gy*step, gz*step)
			put(0, gy+1, gz+1, lb, rv)
			lb, rv = sampleNb(cc.Add(ChunkCoord{X: 1}), 0, gy*step, gz*step)
			put(gn+1, gy+1, gz+1, lb, rv)
		}
	}
	for gz := range gn {
		for gx := range gn {
			if !atBottom {
				lb, rv := sampleNb(cc.Add(ChunkCoord{Y: -1}), gx*step, lastOff, gz*step)
				put(gx+1, 0, gz+1, lb, rv)
			} else {
				// Clamp sky light to bottom layer while preserving below-bottom scalar and RGB light.
				belowLB, belowRV := sampleNb(cc.Add(ChunkCoord{Y: -1}), gx*step, lastOff, gz*step)
				sky := unpackSky(m.paddedLight[m.padIdx(gx+1, 1, gz+1)])
				put(gx+1, 0, gz+1, packLight(sky, unpackBlock(belowLB)), belowRV)
			}
			lb, rv := sampleNb(cc.Add(ChunkCoord{Y: 1}), gx*step, 0, gz*step)
			put(gx+1, gn+1, gz+1, lb, rv)
		}
	}
	for gy := range gn {
		for gx := range gn {
			lb, rv := sampleNb(cc.Add(ChunkCoord{Z: -1}), gx*step, gy*step, lastOff)
			put(gx+1, gy+1, 0, lb, rv)
			lb, rv = sampleNb(cc.Add(ChunkCoord{Z: 1}), gx*step, gy*step, 0)
			put(gx+1, gy+1, gn+1, lb, rv)
		}
	}

	if !smooth {
		return
	}

	// 12 edge strips and 8 corners for seamless cross-chunk smooth lighting and cave isolation.
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, gn)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, gn)
			for gz := range gn {
				if dy < 0 && atBottom {
					belowLB, belowRV := sampleNb(cc.Add(ChunkCoord{X: dx, Y: -1}), nlx*step, lastOff, gz*step)
					sky := unpackSky(m.paddedLight[m.padIdx(px, 1, gz+1)])
					put(px, py, gz+1, packLight(sky, unpackBlock(belowLB)), belowRV)
				} else {
					lb, rv := sampleNb(cc.Add(ChunkCoord{X: dx, Y: dy}), nlx*step, nly*step, gz*step)
					put(px, py, gz+1, lb, rv)
				}
			}
		}
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, gn)
			for gy := range gn {
				lb, rv := sampleNb(cc.Add(ChunkCoord{X: dx, Z: dz}), nlx*step, gy*step, nlz*step)
				put(px, gy+1, pz, lb, rv)
			}
		}
	}
	for _, dy := range [2]int{-1, 1} {
		py, nly := padSide(dy, gn)
		for _, dz := range [2]int{-1, 1} {
			pz, nlz := padSide(dz, gn)
			for gx := range gn {
				if dy < 0 && atBottom {
					belowLB, belowRV := sampleNb(cc.Add(ChunkCoord{Y: -1, Z: dz}), gx*step, lastOff, nlz*step)
					sky := unpackSky(m.paddedLight[m.padIdx(gx+1, 1, pz)])
					put(gx+1, py, pz, packLight(sky, unpackBlock(belowLB)), belowRV)
				} else {
					lb, rv := sampleNb(cc.Add(ChunkCoord{Y: dy, Z: dz}), gx*step, nly*step, nlz*step)
					put(gx+1, py, pz, lb, rv)
				}
			}
		}
	}
	for _, dx := range [2]int{-1, 1} {
		px, nlx := padSide(dx, gn)
		for _, dy := range [2]int{-1, 1} {
			py, nly := padSide(dy, gn)
			for _, dz := range [2]int{-1, 1} {
				pz, nlz := padSide(dz, gn)
				if dy < 0 && atBottom {
					belowLB, belowRV := sampleNb(cc.Add(ChunkCoord{X: dx, Y: -1, Z: dz}), nlx*step, lastOff, nlz*step)
					sky := unpackSky(m.paddedLight[m.padIdx(px, 1, pz)])
					put(px, py, pz, packLight(sky, unpackBlock(belowLB)), belowRV)
				} else {
					lb, rv := sampleNb(cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz}), nlx*step, nly*step, nlz*step)
					put(px, py, pz, lb, rv)
				}
			}
		}
	}
}

// emitLODSkirts appends vertical boundary skirt quads along any outer horizontal
// chunk edges touched by a FacePosY or FaceNegY quad, eliminating T-junction
// cracks between adjacent LOD levels.
func (m *Mesher) emitLODSkirts(
	face Face,
	u, v, qw, qh, gn int,
	planePos, cellVS, skirtDepth, uvScale float32,
	baseOffset math3d.Vec3,
	matID uint32,
	opts MeshOptions,
	parentBaseVert uint32,
) {
	if face != FacePosY && face != FaceNegY {
		return
	}
	if !(skirtDepth > 0) || math.IsInf(float64(skirtDepth), 0) {
		return
	}

	x0 := float32(u)*cellVS + baseOffset.X
	x1 := float32(u+qw)*cellVS + baseOffset.X
	z0 := float32(v)*cellVS + baseOffset.Z
	z1 := float32(v+qh)*cellVS + baseOffset.Z
	yPlane := planePos + baseOffset.Y

	var yBot, yTop float32
	if face == FacePosY {
		yTop = yPlane
		yBot = yPlane - skirtDepth
	} else {
		yBot = yPlane
		yTop = yPlane + skirtDepth
	}

	uvH := float32(1)
	if opts.UVMode != UVUnit {
		uvH = skirtDepth / (cellVS / uvScale)
	}

	// Copy shading attributes from the matching parent quad corners (p0=(u0,v0), p1=(u1,v0), p2=(u1,v1), p3=(u0,v1)).
	emitSkirt := func(v0, v1, v2, v3 math3d.Vec3, normal math3d.Vec3, edgeW float32, cA, cB uint32) {
		bv := uint32(len(m.posBuf))
		m.posBuf = append(m.posBuf, v0, v1, v2, v3)
		m.normBuf = append(m.normBuf, normal, normal, normal, normal)
		uvW := float32(1)
		if opts.UVMode != UVUnit {
			uvW = edgeW
		}
		m.uvBuf = append(m.uvBuf,
			math3d.Vec2{X: 0, Y: 0},
			math3d.Vec2{X: uvW, Y: 0},
			math3d.Vec2{X: uvW, Y: uvH},
			math3d.Vec2{X: 0, Y: uvH},
		)
		if opts.AmbientOcclusion {
			aoA, aoB := m.aoBuf[cA], m.aoBuf[cB]
			m.aoBuf = append(m.aoBuf, aoA, aoB, aoB, aoA)
		}
		if opts.Lighting {
			sA, sB := m.skyBuf[cA], m.skyBuf[cB]
			bA, bB := m.blkBuf[cA], m.blkBuf[cB]
			rA, rB := m.rgbBuf[cA], m.rgbBuf[cB]
			m.skyBuf = append(m.skyBuf, sA, sB, sB, sA)
			m.blkBuf = append(m.blkBuf, bA, bB, bB, bA)
			m.rgbBuf = append(m.rgbBuf, rA, rB, rB, rA)
		}
		if opts.Lighting || m.colored {
			colA, colB := m.colBuf[cA], m.colBuf[cB]
			m.colBuf = append(m.colBuf, colA, colB, colB, colA)
		}

		bucket := m.getMatBucket(matID)
		if len(bucket) == 0 {
			m.matOrder = append(m.matOrder, matID)
		}
		bucket = append(bucket,
			bv+0, bv+1, bv+2,
			bv+0, bv+2, bv+3,
		)
		m.setMatBucket(matID, bucket)
	}

	p0 := parentBaseVert + 0 // (x0, z0)
	p1 := parentBaseVert + 1 // (x1, z0)
	p2 := parentBaseVert + 2 // (x1, z1)
	p3 := parentBaseVert + 3 // (x0, z1)

	if u == 0 {
		// -X chunk boundary skirt, normal (-1, 0, 0).
		emitSkirt(
			math3d.Vec3{X: x0, Y: yBot, Z: z0},
			math3d.Vec3{X: x0, Y: yBot, Z: z1},
			math3d.Vec3{X: x0, Y: yTop, Z: z1},
			math3d.Vec3{X: x0, Y: yTop, Z: z0},
			faceNormals[FaceNegX],
			float32(qh)*uvScale,
			p0, p3,
		)
	}
	if u+qw == gn {
		// +X chunk boundary skirt, normal (+1, 0, 0).
		emitSkirt(
			math3d.Vec3{X: x1, Y: yBot, Z: z1},
			math3d.Vec3{X: x1, Y: yBot, Z: z0},
			math3d.Vec3{X: x1, Y: yTop, Z: z0},
			math3d.Vec3{X: x1, Y: yTop, Z: z1},
			faceNormals[FacePosX],
			float32(qh)*uvScale,
			p2, p1,
		)
	}
	if v == 0 {
		// -Z chunk boundary skirt, normal (0, 0, -1).
		emitSkirt(
			math3d.Vec3{X: x1, Y: yBot, Z: z0},
			math3d.Vec3{X: x0, Y: yBot, Z: z0},
			math3d.Vec3{X: x0, Y: yTop, Z: z0},
			math3d.Vec3{X: x1, Y: yTop, Z: z0},
			faceNormals[FaceNegZ],
			float32(qw)*uvScale,
			p1, p0,
		)
	}
	if v+qh == gn {
		// +Z chunk boundary skirt, normal (0, 0, +1).
		emitSkirt(
			math3d.Vec3{X: x0, Y: yBot, Z: z1},
			math3d.Vec3{X: x1, Y: yBot, Z: z1},
			math3d.Vec3{X: x1, Y: yTop, Z: z1},
			math3d.Vec3{X: x0, Y: yTop, Z: z1},
			faceNormals[FacePosZ],
			float32(qw)*uvScale,
			p3, p2,
		)
	}
}
