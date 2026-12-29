package mesh3d

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// GenerateNormals replaces m.Normals with normals computed from triangle winding (counter-clockwise front faces).
//
// When smooth is false, m is unrolled to one unshared vertex per triangle corner (Indices becomes nil), each carrying its triangle's unit face normal (or +Y for a degenerate triangle) and all existing per-vertex attributes.
//
// When smooth is true, angle is the crease threshold in radians (must be finite and non-negative): positions are welded to compute area-weighted averages of incident face normals within angle radians of each triangle's face normal, splitting vertices at sharper creases while keeping UV seams and other per-vertex attributes intact. An angle of 0 or at least pi smooths across all incident faces at each position without crease splitting. The resulting mesh is indexed.
func (m *Mesh) GenerateNormals(smooth bool, angle float32) error {
	if m == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidMesh)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if !smooth {
		m.generateFlatNormals()
		return nil
	}
	if !finite(angle) || angle < 0 {
		return fmt.Errorf("%w: crease angle %v must be finite and non-negative", ErrInvalidMesh, angle)
	}
	m.generateSmoothNormals(angle)
	return nil
}

func (a vec3d) len() float64 { return math.Sqrt(a.lenSq()) }

func (a vec3d) toCleanVec3() math3d.Vec3 {
	return cleanMeshVec3(a.toVec3())
}

func cleanMeshFloat32(f float32) float32 {
	if f == 0 {
		return 0
	}
	return f
}

func cleanMeshVec2(v math3d.Vec2) math3d.Vec2 {
	return math3d.Vec2{X: cleanMeshFloat32(v.X), Y: cleanMeshFloat32(v.Y)}
}

func cleanMeshVec3(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: cleanMeshFloat32(v.X), Y: cleanMeshFloat32(v.Y), Z: cleanMeshFloat32(v.Z)}
}

func cleanMeshVec4(v math3d.Vec4) math3d.Vec4 {
	return math3d.Vec4{X: cleanMeshFloat32(v.X), Y: cleanMeshFloat32(v.Y), Z: cleanMeshFloat32(v.Z), W: cleanMeshFloat32(v.W)}
}

func faceNormal64(p0, p1, p2 math3d.Vec3) (cross vec3d, unit vec3d, ok bool) {
	a, b, c := vec3ToD(p0), vec3ToD(p1), vec3ToD(p2)
	cross = b.sub(a).cross(c.sub(a))
	l := cross.len()
	if l <= 1e-12 || math.IsNaN(l) || math.IsInf(l, 0) {
		return vec3d{}, vec3d{}, false
	}
	inv := 1.0 / l
	return cross, vec3d{x: cross.x * inv, y: cross.y * inv, z: cross.z * inv}, true
}

func (m *Mesh) generateFlatNormals() {
	nPos := len(m.Positions)
	indexed := len(m.Indices) > 0
	triCount := nPos / 3
	if indexed {
		triCount = len(m.Indices) / 3
	}
	cornerCount := triCount * 3
	outPos := make([]math3d.Vec3, cornerCount)
	outNrm := make([]math3d.Vec3, cornerCount)
	var outUV []math3d.Vec2
	if len(m.UVs) == nPos {
		outUV = make([]math3d.Vec2, cornerCount)
	}
	var outColors []core.Color
	if len(m.Colors) == nPos {
		outColors = make([]core.Color, cornerCount)
	}
	var outLinearColors []math3d.Vec4
	if len(m.LinearColors) == nPos {
		outLinearColors = make([]math3d.Vec4, cornerCount)
	}
	var outTangents []math3d.Vec4
	if len(m.Tangents) == nPos {
		outTangents = make([]math3d.Vec4, cornerCount)
	}
	var outUV2 []math3d.Vec2
	if len(m.UV2s) == nPos {
		outUV2 = make([]math3d.Vec2, cornerCount)
	}
	var src []uint32
	if len(m.Custom) > 0 || len(m.ExtraUVs) > 0 || len(m.ExtraColors) > 0 {
		src = make([]uint32, cornerCount)
	}
	positions := m.Positions
	indices := m.Indices
	for ti := range triCount {
		base := ti * 3
		var a, b, c uint32
		if indexed {
			a, b, c = indices[base], indices[base+1], indices[base+2]
		} else {
			a, b, c = uint32(base), uint32(base+1), uint32(base+2)
		}
		_, unit, ok := faceNormal64(positions[a], positions[b], positions[c])
		n := math3d.Vec3{Y: 1}
		if ok {
			n = unit.toCleanVec3()
		}
		outPos[base], outPos[base+1], outPos[base+2] = positions[a], positions[b], positions[c]
		outNrm[base], outNrm[base+1], outNrm[base+2] = n, n, n
		if outUV != nil {
			outUV[base], outUV[base+1], outUV[base+2] = m.UVs[a], m.UVs[b], m.UVs[c]
		}
		if outColors != nil {
			outColors[base], outColors[base+1], outColors[base+2] = m.Colors[a], m.Colors[b], m.Colors[c]
		}
		if outLinearColors != nil {
			outLinearColors[base], outLinearColors[base+1], outLinearColors[base+2] = m.LinearColors[a], m.LinearColors[b], m.LinearColors[c]
		}
		if outTangents != nil {
			outTangents[base], outTangents[base+1], outTangents[base+2] = m.Tangents[a], m.Tangents[b], m.Tangents[c]
		}
		if outUV2 != nil {
			outUV2[base], outUV2[base+1], outUV2[base+2] = m.UV2s[a], m.UV2s[b], m.UV2s[c]
		}
		if src != nil {
			src[base], src[base+1], src[base+2] = a, b, c
		}
	}
	if src != nil {
		m.Custom = gatherCustom(m.Custom, nPos, src)
		m.ExtraUVs = gatherExtraUVs(m.ExtraUVs, nPos, src)
		m.ExtraColors = gatherExtraColors(m.ExtraColors, nPos, src)
	}
	m.Positions = outPos
	m.Normals = outNrm
	m.UVs = outUV
	m.Colors = outColors
	m.LinearColors = outLinearColors
	m.Tangents = outTangents
	m.UV2s = outUV2
	m.Indices = nil
}

type smoothPosKey struct{ x, y, z int64 }

type smoothNormalsScratch struct {
	vertPosGroup []uint32
	posKeys      []smoothPosKey
	posSlots     []uint32
	groupSum     []vec3d
	unlimitedNrm []math3d.Vec3
	origToOut    []int32
	vertSlots    []uint32
	triCross     []vec3d
	triUnit      []vec3d
	triValid     []bool
	counts       []int32
	adjOffsets   []int32
	adjTris      []int32
	cursor       []int32
}

var smoothNormalsPool = sync.Pool{New: func() any { return new(smoothNormalsScratch) }}

func hashSmoothPosKey(k smoothPosKey) uint64 {
	const k1 = 0x9e3779b97f4a7c15
	const k2 = 0xbf58476d1ce4e5b9
	const k3 = 0x94d049bb133111eb
	h := (uint64(k.x) * k1) ^ (uint64(k.y) * k2) ^ (uint64(k.z) * k3)
	h ^= h >> 30
	h *= k2
	h ^= h >> 27
	return h
}

func hashCleanVertPNU(p, n math3d.Vec3, uv math3d.Vec2) uint64 {
	const k1 = 0x9e3779b97f4a7c15
	const k2 = 0xbf58476d1ce4e5b9
	const k3 = 0x94d049bb133111eb
	h := uint64(math.Float32bits(p.X)) | (uint64(math.Float32bits(p.Y)) << 32)
	h = (h ^ (uint64(math.Float32bits(p.Z)) | (uint64(math.Float32bits(n.X)) << 32))) * k1
	h = (h ^ (uint64(math.Float32bits(n.Y)) | (uint64(math.Float32bits(n.Z)) << 32))) * k2
	h = (h ^ (uint64(math.Float32bits(uv.X)) | (uint64(math.Float32bits(uv.Y)) << 32))) * k3
	h ^= h >> 30
	h *= k2
	h ^= h >> 27
	return h
}

func rehashCleanVertSlots(slots []uint32, pos, nrm []math3d.Vec3, uv []math3d.Vec2, hasNrm, hasUV bool) []uint32 {
	next := make([]uint32, len(slots)*2)
	mask := uint64(len(next) - 1)
	for id := range pos {
		var n math3d.Vec3
		if hasNrm {
			n = nrm[id]
		}
		var u math3d.Vec2
		if hasUV {
			u = uv[id]
		}
		h := hashCleanVertPNU(pos[id], n, u) & mask
		for next[h] != 0 {
			h = (h + 1) & mask
		}
		next[h] = uint32(id) + 1
	}
	return next
}

func (m *Mesh) generateSmoothNormals(angle float32) {
	nPos := len(m.Positions)
	triCount := nPos / 3
	indexed := len(m.Indices) > 0
	if indexed {
		triCount = len(m.Indices) / 3
	}

	sc := smoothNormalsPool.Get().(*smoothNormalsScratch)
	defer func() {
		// Avoid retaining huge scratch buffers from outlier meshes in the pool.
		if cap(sc.vertPosGroup) <= 131072 && cap(sc.posSlots) <= 262144 && cap(sc.vertSlots) <= 262144 && cap(sc.adjTris) <= 524288 {
			smoothNormalsPool.Put(sc)
		}
	}()

	// Quantize positions at 1e-5 for welding unless a coordinate exceeds 1e12, in which case fall back to exact float32 bits.
	const (
		posWeldScale    = 1e5
		posWeldMaxCoord = 1e12
	)
	quantizePos := true
	for _, p := range m.Positions {
		if math.Abs(float64(p.X)) > posWeldMaxCoord || math.Abs(float64(p.Y)) > posWeldMaxCoord || math.Abs(float64(p.Z)) > posWeldMaxCoord {
			quantizePos = false
			break
		}
	}
	vertPosGroup := mikkResizeNoZero(&sc.vertPosGroup, nPos)
	posKeys := mikkResizeNoZero(&sc.posKeys, nPos)
	posSlots := mikkResize(&sc.posSlots, mikkNextPow2(nPos*2))
	posMask := uint64(len(posSlots) - 1)
	var numGroups uint32
	if quantizePos {
		for i, p := range m.Positions {
			pk := smoothPosKey{
				x: int64(math.Round(float64(p.X) * posWeldScale)),
				y: int64(math.Round(float64(p.Y) * posWeldScale)),
				z: int64(math.Round(float64(p.Z) * posWeldScale)),
			}
			h := hashSmoothPosKey(pk) & posMask
			for {
				entry := posSlots[h]
				if entry == 0 {
					gid := numGroups
					posKeys[gid] = pk
					posSlots[h] = gid + 1
					vertPosGroup[i] = gid
					numGroups++
					break
				}
				if posKeys[entry-1] == pk {
					vertPosGroup[i] = entry - 1
					break
				}
				h = (h + 1) & posMask
			}
		}
	} else {
		for i, p := range m.Positions {
			cp := cleanMeshVec3(p)
			pk := smoothPosKey{
				x: int64(math.Float32bits(cp.X)),
				y: int64(math.Float32bits(cp.Y)),
				z: int64(math.Float32bits(cp.Z)),
			}
			h := hashSmoothPosKey(pk) & posMask
			for {
				entry := posSlots[h]
				if entry == 0 {
					gid := numGroups
					posKeys[gid] = pk
					posSlots[h] = gid + 1
					vertPosGroup[i] = gid
					numGroups++
					break
				}
				if posKeys[entry-1] == pk {
					vertPosGroup[i] = entry - 1
					break
				}
				h = (h + 1) & posMask
			}
		}
	}

	unlimited := angle == 0 || float64(angle) >= math.Pi
	var (
		cosThresh    float64
		unlimitedNrm []math3d.Vec3
		triCross     []vec3d
		triUnit      []vec3d
		triValid     []bool
		adjOffsets   []int32
		adjTris      []int32
	)

	positions := m.Positions
	indices := m.Indices
	if unlimited {
		groupSum := mikkResize(&sc.groupSum, int(numGroups))
		if indexed {
			for ti := range triCount {
				a, b, c := indices[ti*3], indices[ti*3+1], indices[ti*3+2]
				cross, _, ok := faceNormal64(positions[a], positions[b], positions[c])
				if !ok {
					continue
				}
				g0, g1, g2 := vertPosGroup[a], vertPosGroup[b], vertPosGroup[c]
				groupSum[g0] = groupSum[g0].add(cross)
				if g1 != g0 {
					groupSum[g1] = groupSum[g1].add(cross)
				}
				if g2 != g0 && g2 != g1 {
					groupSum[g2] = groupSum[g2].add(cross)
				}
			}
		} else {
			for ti := range triCount {
				a, b, c := uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
				cross, _, ok := faceNormal64(positions[a], positions[b], positions[c])
				if !ok {
					continue
				}
				g0, g1, g2 := vertPosGroup[a], vertPosGroup[b], vertPosGroup[c]
				groupSum[g0] = groupSum[g0].add(cross)
				if g1 != g0 {
					groupSum[g1] = groupSum[g1].add(cross)
				}
				if g2 != g0 && g2 != g1 {
					groupSum[g2] = groupSum[g2].add(cross)
				}
			}
		}
		unlimitedNrm = mikkResize(&sc.unlimitedNrm, int(numGroups))
		for gid := range groupSum {
			sum := groupSum[gid]
			if l := sum.len(); l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
				inv := 1.0 / l
				unlimitedNrm[gid] = vec3d{x: sum.x * inv, y: sum.y * inv, z: sum.z * inv}.toCleanVec3()
			}
		}
	} else {
		// Small angular slack (1e-5 rad ≈ 0.00057°) absorbs float32 DegToRad rounding at exact boundary angles.
		cosThresh = math.Cos(min(float64(angle)+1e-5, math.Pi))
		triCross = mikkResize(&sc.triCross, triCount)
		triUnit = mikkResize(&sc.triUnit, triCount)
		triValid = mikkResize(&sc.triValid, triCount)
		counts := mikkResize(&sc.counts, int(numGroups))
		for ti := range triCount {
			var a, b, c uint32
			if indexed {
				a, b, c = indices[ti*3], indices[ti*3+1], indices[ti*3+2]
			} else {
				a, b, c = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
			}
			cross, unit, ok := faceNormal64(positions[a], positions[b], positions[c])
			if !ok {
				continue
			}
			triCross[ti] = cross
			triUnit[ti] = unit
			triValid[ti] = true
			g0, g1, g2 := vertPosGroup[a], vertPosGroup[b], vertPosGroup[c]
			counts[g0]++
			if g1 != g0 {
				counts[g1]++
			}
			if g2 != g0 && g2 != g1 {
				counts[g2]++
			}
		}
		adjOffsets = mikkResizeNoZero(&sc.adjOffsets, int(numGroups)+1)
		var totalAdj int32
		for gid, c := range counts {
			adjOffsets[gid] = totalAdj
			totalAdj += c
		}
		adjOffsets[numGroups] = totalAdj
		adjTris = mikkResizeNoZero(&sc.adjTris, int(totalAdj))
		cursor := mikkResizeNoZero(&sc.cursor, int(numGroups))
		copy(cursor, adjOffsets[:numGroups])
		for ti := range triCount {
			if !triValid[ti] {
				continue
			}
			var a, b, c uint32
			if indexed {
				a, b, c = indices[ti*3], indices[ti*3+1], indices[ti*3+2]
			} else {
				a, b, c = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
			}
			g0, g1, g2 := vertPosGroup[a], vertPosGroup[b], vertPosGroup[c]
			adjTris[cursor[g0]] = int32(ti)
			cursor[g0]++
			if g1 != g0 {
				adjTris[cursor[g1]] = int32(ti)
				cursor[g1]++
			}
			if g2 != g0 && g2 != g1 {
				adjTris[cursor[g2]] = int32(ti)
				cursor[g2]++
			}
		}
	}

	hasUV := len(m.UVs) == nPos
	hasColors := len(m.Colors) == nPos
	hasLinearColors := len(m.LinearColors) == nPos
	hasTangents := len(m.Tangents) == nPos
	hasUV2 := len(m.UV2s) == nPos
	customKeys := customVertexKeys(m.Custom, nPos)
	extraUVKeys := extraUVVertexKeys(m.ExtraUVs, nPos)
	extraColorKeys := extraColorVertexKeys(m.ExtraColors, nPos)

	simpleAttrs := !hasColors && !hasLinearColors && !hasTangents && !hasUV2 && customKeys == nil && extraUVKeys == nil && extraColorKeys == nil

	type vertKey struct {
		px, py, pz         uint32
		nx, ny, nz         uint32
		u, v               uint32
		color              core.Color
		lcr, lcg, lcb, lca uint32
		tx, ty, tz, tw     uint32
		u2, v2             uint32
		custom             uint32
		extraUV            uint32
		extraColor         uint32
	}

	outCap := nPos
	if !indexed && unlimited && int(numGroups) < outCap {
		outCap = max(int(numGroups), min(nPos, 64))
	}
	outPos := make([]math3d.Vec3, 0, outCap)
	outNrm := make([]math3d.Vec3, 0, outCap)
	var outUV []math3d.Vec2
	if hasUV {
		outUV = make([]math3d.Vec2, 0, outCap)
	}
	var outColors []core.Color
	if hasColors {
		outColors = make([]core.Color, 0, outCap)
	}
	var outLinearColors []math3d.Vec4
	if hasLinearColors {
		outLinearColors = make([]math3d.Vec4, 0, outCap)
	}
	var outTangents []math3d.Vec4
	if hasTangents {
		outTangents = make([]math3d.Vec4, 0, outCap)
	}
	var outUV2 []math3d.Vec2
	if hasUV2 {
		outUV2 = make([]math3d.Vec2, 0, outCap)
	}
	var src []uint32
	if customKeys != nil || extraUVKeys != nil || extraColorKeys != nil {
		src = make([]uint32, 0, outCap)
	}
	outIndices := make([]uint32, triCount*3)

	var vertSlots []uint32
	var vertMask uint64
	var vertMap map[vertKey]uint32
	if simpleAttrs {
		vertSlots = mikkResize(&sc.vertSlots, mikkNextPow2(outCap*2))
		vertMask = uint64(len(vertSlots) - 1)
	} else {
		vertMap = make(map[vertKey]uint32, outCap)
	}

	var origToOut []int32
	if unlimited {
		origToOut = mikkResizeNoZero(&sc.origToOut, nPos)
		for i := range origToOut {
			origToOut[i] = -1
		}
	}

	for ti := range triCount {
		base := ti * 3
		var tri [3]uint32
		if indexed {
			tri = [3]uint32{indices[base], indices[base+1], indices[base+2]}
		} else {
			tri = [3]uint32{uint32(base), uint32(base + 1), uint32(base + 2)}
		}
		for corner, origV := range tri {
			gid := vertPosGroup[origV]
			var nrm math3d.Vec3
			cacheable := false
			if unlimited {
				if cached := unlimitedNrm[gid]; cached != (math3d.Vec3{}) {
					if outID := origToOut[origV]; outID >= 0 {
						outIndices[base+corner] = uint32(outID)
						continue
					}
					nrm = cached
					cacheable = true
				} else if _, unit, ok := faceNormal64(positions[tri[0]], positions[tri[1]], positions[tri[2]]); ok {
					nrm = unit.toCleanVec3()
				} else {
					nrm = math3d.Vec3{Y: 1}
				}
			} else if !triValid[ti] {
				var sum vec3d
				for _, u := range adjTris[adjOffsets[gid]:adjOffsets[gid+1]] {
					sum = sum.add(triCross[u])
				}
				if l := sum.len(); l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
					inv := 1.0 / l
					nrm = vec3d{x: sum.x * inv, y: sum.y * inv, z: sum.z * inv}.toCleanVec3()
				} else {
					nrm = math3d.Vec3{Y: 1}
				}
			} else {
				ref := triUnit[ti]
				var sum vec3d
				for _, u := range adjTris[adjOffsets[gid]:adjOffsets[gid+1]] {
					if ref.dot(triUnit[u]) >= cosThresh {
						sum = sum.add(triCross[u])
					}
				}
				if l := sum.len(); l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
					inv := 1.0 / l
					nrm = vec3d{x: sum.x * inv, y: sum.y * inv, z: sum.z * inv}.toCleanVec3()
				} else {
					nrm = ref.toCleanVec3()
				}
			}

			pos := cleanMeshVec3(positions[origV])
			nrm = cleanMeshVec3(nrm)

			var id uint32
			if simpleAttrs {
				var uv math3d.Vec2
				if hasUV {
					uv = cleanMeshVec2(m.UVs[origV])
				}
				if len(outPos)*2 >= len(vertSlots) {
					vertSlots = rehashCleanVertSlots(vertSlots, outPos, outNrm, outUV, true, hasUV)
					sc.vertSlots = vertSlots
					vertMask = uint64(len(vertSlots) - 1)
				}
				h := hashCleanVertPNU(pos, nrm, uv) & vertMask
				for {
					entry := vertSlots[h]
					if entry == 0 {
						id = uint32(len(outPos))
						vertSlots[h] = id + 1
						outPos = append(outPos, pos)
						outNrm = append(outNrm, nrm)
						if hasUV {
							outUV = append(outUV, uv)
						}
						break
					}
					cand := entry - 1
					if outPos[cand] == pos && outNrm[cand] == nrm && (!hasUV || outUV[cand] == uv) {
						id = cand
						break
					}
					h = (h + 1) & vertMask
				}
			} else {
				key := vertKey{
					px: math.Float32bits(pos.X), py: math.Float32bits(pos.Y), pz: math.Float32bits(pos.Z),
					nx: math.Float32bits(nrm.X), ny: math.Float32bits(nrm.Y), nz: math.Float32bits(nrm.Z),
				}
				var uv math3d.Vec2
				if hasUV {
					uv = cleanMeshVec2(m.UVs[origV])
					key.u = math.Float32bits(uv.X)
					key.v = math.Float32bits(uv.Y)
				}
				var col core.Color
				if hasColors {
					col = m.Colors[origV]
					key.color = col
				}
				var linCol math3d.Vec4
				if hasLinearColors {
					linCol = cleanMeshVec4(m.LinearColors[origV])
					key.lcr = math.Float32bits(linCol.X)
					key.lcg = math.Float32bits(linCol.Y)
					key.lcb = math.Float32bits(linCol.Z)
					key.lca = math.Float32bits(linCol.W)
				}
				var tan math3d.Vec4
				if hasTangents {
					tan = cleanMeshVec4(m.Tangents[origV])
					key.tx = math.Float32bits(tan.X)
					key.ty = math.Float32bits(tan.Y)
					key.tz = math.Float32bits(tan.Z)
					key.tw = math.Float32bits(tan.W)
				}
				var uv2 math3d.Vec2
				if hasUV2 {
					uv2 = cleanMeshVec2(m.UV2s[origV])
					key.u2 = math.Float32bits(uv2.X)
					key.v2 = math.Float32bits(uv2.Y)
				}
				if customKeys != nil {
					key.custom = customKeys[origV]
				}
				if extraUVKeys != nil {
					key.extraUV = extraUVKeys[origV]
				}
				if extraColorKeys != nil {
					key.extraColor = extraColorKeys[origV]
				}

				var ok bool
				id, ok = vertMap[key]
				if !ok {
					id = uint32(len(outPos))
					vertMap[key] = id
					outPos = append(outPos, pos)
					outNrm = append(outNrm, nrm)
					if hasUV {
						outUV = append(outUV, uv)
					}
					if hasColors {
						outColors = append(outColors, col)
					}
					if hasLinearColors {
						outLinearColors = append(outLinearColors, linCol)
					}
					if hasTangents {
						outTangents = append(outTangents, tan)
					}
					if hasUV2 {
						outUV2 = append(outUV2, uv2)
					}
					if src != nil {
						src = append(src, origV)
					}
				}
			}
			if cacheable {
				origToOut[origV] = int32(id)
			}
			outIndices[base+corner] = id
		}
	}

	m.Custom = gatherCustom(m.Custom, nPos, src)
	m.ExtraUVs = gatherExtraUVs(m.ExtraUVs, nPos, src)
	m.ExtraColors = gatherExtraColors(m.ExtraColors, nPos, src)
	m.Positions = outPos
	m.Normals = outNrm
	m.UVs = outUV
	m.Colors = outColors
	m.LinearColors = outLinearColors
	m.Tangents = outTangents
	m.UV2s = outUV2
	m.Indices = outIndices
}

type tanBit struct {
	t, b math3d.Vec3
}

type tangentScratch struct {
	tb []tanBit
}

var tangentScratchPool = sync.Pool{New: func() any { return new(tangentScratch) }}

// GenerateTangents replaces m.Tangents with a tangent frame built from positions, normals and UVs, so a tangent-space normal map can be applied.
//
// Each tangent's XYZ points along increasing U, accumulated over the triangles sharing the vertex and made orthogonal to the vertex normal; W is +1 or -1, the handedness, so the bitangent is cross(normal, tangent) * W points along increasing V, the opposite of glTF's convention. A vertex whose triangles have degenerate UVs gets an arbitrary tangent orthogonal to its normal with W = +1. Smooth normals are generated first when m has none. Tangents require one UV per position.
//
// This is a fast path that is not MikkTSpace: a normal map baked by another tool shades with seams on it. Use [Mesh.GenerateMikkTSpaceTangents] for glTF primitives without a TANGENT attribute and for baked normal maps.
func (m *Mesh) GenerateTangents() error {
	if m == nil {
		return fmt.Errorf("%w: nil mesh", ErrInvalidMesh)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	if len(m.UVs) != len(m.Positions) {
		return fmt.Errorf("%w: tangents require one UV per position", ErrInvalidMesh)
	}
	if len(m.Normals) != len(m.Positions) {
		if err := m.GenerateNormals(true, 0); err != nil {
			return err
		}
	}
	nVerts := len(m.Positions)
	sc := tangentScratchPool.Get().(*tangentScratch)
	defer func() {
		if cap(sc.tb) <= 131072 {
			tangentScratchPool.Put(sc)
		}
	}()
	tb := mikkResize(&sc.tb, nVerts)
	pos := m.Positions
	uvs := m.UVs
	if len(m.Indices) > 0 {
		idx := m.Indices
		for i := 0; i+2 < len(idx); i += 3 {
			a, b, c := idx[i], idx[i+1], idx[i+2]
			pa, pb, pc := pos[a], pos[b], pos[c]
			e1x, e1y, e1z := pb.X-pa.X, pb.Y-pa.Y, pb.Z-pa.Z
			e2x, e2y, e2z := pc.X-pa.X, pc.Y-pa.Y, pc.Z-pa.Z
			uva, uvb, uvc := uvs[a], uvs[b], uvs[c]
			du1, dv1 := uvb.X-uva.X, uvb.Y-uva.Y
			du2, dv2 := uvc.X-uva.X, uvc.Y-uva.Y
			det := du1*dv2 - du2*dv1
			if det == 0 || !finite(det) {
				continue
			}
			r := 1 / det
			dv2r, dv1r := dv2*r, dv1*r
			du1r, du2r := du1*r, du2*r
			tx, ty, tz := e1x*dv2r-e2x*dv1r, e1y*dv2r-e2y*dv1r, e1z*dv2r-e2z*dv1r
			bx, by, bz := e2x*du1r-e1x*du2r, e2y*du1r-e1y*du2r, e2z*du1r-e1z*du2r
			if !finite(tx) || !finite(ty) || !finite(tz) || !finite(bx) || !finite(by) || !finite(bz) {
				continue
			}
			ta, tbb, tc := &tb[a], &tb[b], &tb[c]
			ta.t.X += tx
			ta.t.Y += ty
			ta.t.Z += tz
			ta.b.X += bx
			ta.b.Y += by
			ta.b.Z += bz
			tbb.t.X += tx
			tbb.t.Y += ty
			tbb.t.Z += tz
			tbb.b.X += bx
			tbb.b.Y += by
			tbb.b.Z += bz
			tc.t.X += tx
			tc.t.Y += ty
			tc.t.Z += tz
			tc.b.X += bx
			tc.b.Y += by
			tc.b.Z += bz
		}
	} else {
		for i := 0; i+2 < nVerts; i += 3 {
			pa, pb, pc := pos[i], pos[i+1], pos[i+2]
			e1x, e1y, e1z := pb.X-pa.X, pb.Y-pa.Y, pb.Z-pa.Z
			e2x, e2y, e2z := pc.X-pa.X, pc.Y-pa.Y, pc.Z-pa.Z
			uva, uvb, uvc := uvs[i], uvs[i+1], uvs[i+2]
			du1, dv1 := uvb.X-uva.X, uvb.Y-uva.Y
			du2, dv2 := uvc.X-uva.X, uvc.Y-uva.Y
			det := du1*dv2 - du2*dv1
			if det == 0 || !finite(det) {
				continue
			}
			r := 1 / det
			dv2r, dv1r := dv2*r, dv1*r
			du1r, du2r := du1*r, du2*r
			tx, ty, tz := e1x*dv2r-e2x*dv1r, e1y*dv2r-e2y*dv1r, e1z*dv2r-e2z*dv1r
			bx, by, bz := e2x*du1r-e1x*du2r, e2y*du1r-e1y*du2r, e2z*du1r-e1z*du2r
			if !finite(tx) || !finite(ty) || !finite(tz) || !finite(bx) || !finite(by) || !finite(bz) {
				continue
			}
			ta, tbb, tc := &tb[i], &tb[i+1], &tb[i+2]
			ta.t.X += tx
			ta.t.Y += ty
			ta.t.Z += tz
			ta.b.X += bx
			ta.b.Y += by
			ta.b.Z += bz
			tbb.t.X += tx
			tbb.t.Y += ty
			tbb.t.Z += tz
			tbb.b.X += bx
			tbb.b.Y += by
			tbb.b.Z += bz
			tc.t.X += tx
			tc.t.Y += ty
			tc.t.Z += tz
			tc.b.X += bx
			tc.b.Y += by
			tc.b.Z += bz
		}
	}
	m.Tangents = make([]math3d.Vec4, nVerts)
	nrms := m.Normals
	for i, n := range nrms {
		entry := tb[i]
		t := entry.t.Sub(n.Scale(n.Dot(entry.t))).Norm()
		w := float32(1)
		if t == (math3d.Vec3{}) {
			t = orthogonalTangent(n)
		} else if n.Cross(t).Dot(entry.b) < 0 {
			w = -1
		}
		m.Tangents[i] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: w}
	}
	return nil
}

// eachTriangle calls fn with the vertex indices of every triangle of a validated mesh.
func (m *Mesh) eachTriangle(fn func(a, b, c uint32)) {
	if len(m.Indices) > 0 {
		for i := 0; i+2 < len(m.Indices); i += 3 {
			fn(m.Indices[i], m.Indices[i+1], m.Indices[i+2])
		}
		return
	}
	for i := 0; i+2 < len(m.Positions); i += 3 {
		fn(uint32(i), uint32(i+1), uint32(i+2))
	}
}
