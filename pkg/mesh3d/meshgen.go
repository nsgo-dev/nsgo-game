package mesh3d

import (
	"fmt"
	"math"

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
	triCount := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		triCount = len(m.Indices) / 3
	}
	cornerCount := triCount * 3
	outPos := make([]math3d.Vec3, 0, cornerCount)
	outNrm := make([]math3d.Vec3, 0, cornerCount)
	var outUV []math3d.Vec2
	if len(m.UVs) == len(m.Positions) {
		outUV = make([]math3d.Vec2, 0, cornerCount)
	}
	var outColors []core.Color
	if len(m.Colors) == len(m.Positions) {
		outColors = make([]core.Color, 0, cornerCount)
	}
	var outLinearColors []math3d.Vec4
	if len(m.LinearColors) == len(m.Positions) {
		outLinearColors = make([]math3d.Vec4, 0, cornerCount)
	}
	var outTangents []math3d.Vec4
	if len(m.Tangents) == len(m.Positions) {
		outTangents = make([]math3d.Vec4, 0, cornerCount)
	}
	var outUV2 []math3d.Vec2
	if len(m.UV2s) == len(m.Positions) {
		outUV2 = make([]math3d.Vec2, 0, cornerCount)
	}
	var src []uint32
	if len(m.Custom) > 0 || len(m.ExtraUVs) > 0 || len(m.ExtraColors) > 0 {
		src = make([]uint32, 0, cornerCount)
	}
	m.eachTriangle(func(a, b, c uint32) {
		_, unit, ok := faceNormal64(m.Positions[a], m.Positions[b], m.Positions[c])
		n := math3d.Vec3{Y: 1}
		if ok {
			n = unit.toCleanVec3()
		}
		for _, idx := range [3]uint32{a, b, c} {
			outPos = append(outPos, m.Positions[idx])
			outNrm = append(outNrm, n)
			if outUV != nil {
				outUV = append(outUV, m.UVs[idx])
			}
			if outColors != nil {
				outColors = append(outColors, m.Colors[idx])
			}
			if outLinearColors != nil {
				outLinearColors = append(outLinearColors, m.LinearColors[idx])
			}
			if outTangents != nil {
				outTangents = append(outTangents, m.Tangents[idx])
			}
			if outUV2 != nil {
				outUV2 = append(outUV2, m.UV2s[idx])
			}
			if src != nil {
				src = append(src, idx)
			}
		}
	})
	if src != nil {
		m.Custom = gatherCustom(m.Custom, len(m.Positions), src)
		m.ExtraUVs = gatherExtraUVs(m.ExtraUVs, len(m.Positions), src)
		m.ExtraColors = gatherExtraColors(m.ExtraColors, len(m.Positions), src)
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

func (m *Mesh) generateSmoothNormals(angle float32) {
	triCount := len(m.Positions) / 3
	indexed := len(m.Indices) > 0
	if indexed {
		triCount = len(m.Indices) / 3
	}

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
	type posKey struct{ x, y, z int64 }
	vertPosGroup := make([]uint32, len(m.Positions))
	posGroupMap := make(map[posKey]uint32, len(m.Positions))
	var numGroups uint32
	if quantizePos {
		for i, p := range m.Positions {
			pk := posKey{
				x: int64(math.Round(float64(p.X) * posWeldScale)),
				y: int64(math.Round(float64(p.Y) * posWeldScale)),
				z: int64(math.Round(float64(p.Z) * posWeldScale)),
			}
			gid, ok := posGroupMap[pk]
			if !ok {
				gid = numGroups
				posGroupMap[pk] = gid
				numGroups++
			}
			vertPosGroup[i] = gid
		}
	} else {
		for i, p := range m.Positions {
			cp := cleanMeshVec3(p)
			pk := posKey{
				x: int64(math.Float32bits(cp.X)),
				y: int64(math.Float32bits(cp.Y)),
				z: int64(math.Float32bits(cp.Z)),
			}
			gid, ok := posGroupMap[pk]
			if !ok {
				gid = numGroups
				posGroupMap[pk] = gid
				numGroups++
			}
			vertPosGroup[i] = gid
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
		groupSum := make([]vec3d, numGroups)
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
		unlimitedNrm = make([]math3d.Vec3, numGroups)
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
		triCross = make([]vec3d, triCount)
		triUnit = make([]vec3d, triCount)
		triValid = make([]bool, triCount)
		counts := make([]int32, numGroups)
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
		adjOffsets = make([]int32, numGroups+1)
		var totalAdj int32
		for gid, c := range counts {
			adjOffsets[gid] = totalAdj
			totalAdj += c
		}
		adjOffsets[numGroups] = totalAdj
		adjTris = make([]int32, totalAdj)
		cursor := make([]int32, numGroups)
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

	hasUV := len(m.UVs) == len(m.Positions)
	hasColors := len(m.Colors) == len(m.Positions)
	hasLinearColors := len(m.LinearColors) == len(m.Positions)
	hasTangents := len(m.Tangents) == len(m.Positions)
	hasUV2 := len(m.UV2s) == len(m.Positions)
	customKeys := customVertexKeys(m.Custom, len(m.Positions))
	extraUVKeys := extraUVVertexKeys(m.ExtraUVs, len(m.Positions))
	extraColorKeys := extraColorVertexKeys(m.ExtraColors, len(m.Positions))

	simpleAttrs := !hasColors && !hasLinearColors && !hasTangents && !hasUV2 && customKeys == nil && extraUVKeys == nil && extraColorKeys == nil

	type simpleVertKey struct {
		px, py, pz uint32
		nx, ny, nz uint32
		u, v       uint32
	}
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

	outPos := make([]math3d.Vec3, 0, len(m.Positions))
	outNrm := make([]math3d.Vec3, 0, len(m.Positions))
	var outUV []math3d.Vec2
	if hasUV {
		outUV = make([]math3d.Vec2, 0, len(m.Positions))
	}
	var outColors []core.Color
	if hasColors {
		outColors = make([]core.Color, 0, len(m.Positions))
	}
	var outLinearColors []math3d.Vec4
	if hasLinearColors {
		outLinearColors = make([]math3d.Vec4, 0, len(m.Positions))
	}
	var outTangents []math3d.Vec4
	if hasTangents {
		outTangents = make([]math3d.Vec4, 0, len(m.Positions))
	}
	var outUV2 []math3d.Vec2
	if hasUV2 {
		outUV2 = make([]math3d.Vec2, 0, len(m.Positions))
	}
	var src []uint32
	if customKeys != nil || extraUVKeys != nil || extraColorKeys != nil {
		src = make([]uint32, 0, len(m.Positions))
	}
	outIndices := make([]uint32, 0, triCount*3)

	var simpleMap map[simpleVertKey]uint32
	var vertMap map[vertKey]uint32
	if simpleAttrs {
		simpleMap = make(map[simpleVertKey]uint32, len(m.Positions))
	} else {
		vertMap = make(map[vertKey]uint32, len(m.Positions))
	}

	var origToOut []int32
	if unlimited {
		origToOut = make([]int32, len(m.Positions))
		for i := range origToOut {
			origToOut[i] = -1
		}
	}

	for ti := range triCount {
		var tri [3]uint32
		if indexed {
			tri = [3]uint32{indices[ti*3], indices[ti*3+1], indices[ti*3+2]}
		} else {
			tri = [3]uint32{uint32(ti * 3), uint32(ti*3 + 1), uint32(ti*3 + 2)}
		}
		for _, origV := range tri {
			gid := vertPosGroup[origV]
			var nrm math3d.Vec3
			cacheable := false
			if unlimited {
				if cached := unlimitedNrm[gid]; cached != (math3d.Vec3{}) {
					if outID := origToOut[origV]; outID >= 0 {
						outIndices = append(outIndices, uint32(outID))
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

			pos := cleanMeshVec3(m.Positions[origV])
			nrm = cleanMeshVec3(nrm)

			var id uint32
			if simpleAttrs {
				key := simpleVertKey{
					px: math.Float32bits(pos.X), py: math.Float32bits(pos.Y), pz: math.Float32bits(pos.Z),
					nx: math.Float32bits(nrm.X), ny: math.Float32bits(nrm.Y), nz: math.Float32bits(nrm.Z),
				}
				var uv math3d.Vec2
				if hasUV {
					uv = cleanMeshVec2(m.UVs[origV])
					key.u = math.Float32bits(uv.X)
					key.v = math.Float32bits(uv.Y)
				}
				var ok bool
				id, ok = simpleMap[key]
				if !ok {
					id = uint32(len(outPos))
					simpleMap[key] = id
					outPos = append(outPos, pos)
					outNrm = append(outNrm, nrm)
					if hasUV {
						outUV = append(outUV, uv)
					}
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
			outIndices = append(outIndices, id)
		}
	}

	m.Custom = gatherCustom(m.Custom, len(m.Positions), src)
	m.ExtraUVs = gatherExtraUVs(m.ExtraUVs, len(m.Positions), src)
	m.ExtraColors = gatherExtraColors(m.ExtraColors, len(m.Positions), src)
	m.Positions = outPos
	m.Normals = outNrm
	m.UVs = outUV
	m.Colors = outColors
	m.LinearColors = outLinearColors
	m.Tangents = outTangents
	m.UV2s = outUV2
	m.Indices = outIndices
}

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
	tan := make([]math3d.Vec3, nVerts)
	bit := make([]math3d.Vec3, nVerts)
	pos := m.Positions
	uvs := m.UVs
	accumTri := func(a, b, c uint32) {
		pa, pb, pc := pos[a], pos[b], pos[c]
		e1x, e1y, e1z := pb.X-pa.X, pb.Y-pa.Y, pb.Z-pa.Z
		e2x, e2y, e2z := pc.X-pa.X, pc.Y-pa.Y, pc.Z-pa.Z
		uva, uvb, uvc := uvs[a], uvs[b], uvs[c]
		du1, dv1 := uvb.X-uva.X, uvb.Y-uva.Y
		du2, dv2 := uvc.X-uva.X, uvc.Y-uva.Y
		det := du1*dv2 - du2*dv1
		if det == 0 || !finite(det) {
			return
		}
		r := 1 / det
		dv2r, dv1r := dv2*r, dv1*r
		du1r, du2r := du1*r, du2*r
		tx, ty, tz := e1x*dv2r-e2x*dv1r, e1y*dv2r-e2y*dv1r, e1z*dv2r-e2z*dv1r
		bx, by, bz := e2x*du1r-e1x*du2r, e2y*du1r-e1y*du2r, e2z*du1r-e1z*du2r
		if !finite(tx) || !finite(ty) || !finite(tz) || !finite(bx) || !finite(by) || !finite(bz) {
			return
		}
		tan[a].X += tx
		tan[a].Y += ty
		tan[a].Z += tz
		tan[b].X += tx
		tan[b].Y += ty
		tan[b].Z += tz
		tan[c].X += tx
		tan[c].Y += ty
		tan[c].Z += tz
		bit[a].X += bx
		bit[a].Y += by
		bit[a].Z += bz
		bit[b].X += bx
		bit[b].Y += by
		bit[b].Z += bz
		bit[c].X += bx
		bit[c].Y += by
		bit[c].Z += bz
	}
	if len(m.Indices) > 0 {
		idx := m.Indices
		for i := 0; i+2 < len(idx); i += 3 {
			accumTri(idx[i], idx[i+1], idx[i+2])
		}
	} else {
		for i := 0; i+2 < nVerts; i += 3 {
			accumTri(uint32(i), uint32(i+1), uint32(i+2))
		}
	}
	m.Tangents = make([]math3d.Vec4, nVerts)
	nrms := m.Normals
	for i, n := range nrms {
		t := tan[i].Sub(n.Scale(n.Dot(tan[i]))).Norm()
		w := float32(1)
		if t == (math3d.Vec3{}) {
			t = orthogonalTangent(n)
		} else if n.Cross(t).Dot(bit[i]) < 0 {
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
