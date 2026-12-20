package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// smoothNormalsInPlace computes area-weighted smooth normals per vertex without welding or reordering vertices, matching [mesh3d.Mesh.GenerateNormals] with smooth true and angle 0 for every vertex at its quantized spatial position.
func smoothNormalsInPlace(positions []math3d.Vec3, indices []uint32) []math3d.Vec3 {
	const (
		posWeldScale    = 1e5
		posWeldMaxCoord = 1e12
	)
	quantizePos := true
	for _, p := range positions {
		if math.Abs(float64(p.X)) > posWeldMaxCoord || math.Abs(float64(p.Y)) > posWeldMaxCoord || math.Abs(float64(p.Z)) > posWeldMaxCoord {
			quantizePos = false
			break
		}
	}
	type posKey struct{ x, y, z int64 }
	posKeyOf := func(p math3d.Vec3) posKey {
		if quantizePos {
			return posKey{
				x: int64(math.Round(float64(p.X) * posWeldScale)),
				y: int64(math.Round(float64(p.Y) * posWeldScale)),
				z: int64(math.Round(float64(p.Z) * posWeldScale)),
			}
		}
		cp := cleanMeshVec3(p)
		return posKey{
			x: int64(math.Float32bits(cp.X)),
			y: int64(math.Float32bits(cp.Y)),
			z: int64(math.Float32bits(cp.Z)),
		}
	}

	vertPosKeys := make([]posKey, len(positions))
	for i, p := range positions {
		vertPosKeys[i] = posKeyOf(p)
	}

	sumByKey := make(map[posKey]vec3d, len(positions))
	fallback := make([]math3d.Vec3, len(positions))
	hasFallback := make([]bool, len(positions))

	accumTri := func(a, b, c uint32) {
		cross, unit, ok := faceNormal64(positions[a], positions[b], positions[c])
		if !ok {
			return
		}
		k0, k1, k2 := vertPosKeys[a], vertPosKeys[b], vertPosKeys[c]
		sumByKey[k0] = sumByKey[k0].add(cross)
		if k1 != k0 {
			sumByKey[k1] = sumByKey[k1].add(cross)
		}
		if k2 != k0 && k2 != k1 {
			sumByKey[k2] = sumByKey[k2].add(cross)
		}
		u := unit.toCleanVec3()
		for _, v := range [3]uint32{a, b, c} {
			if !hasFallback[v] {
				fallback[v] = u
				hasFallback[v] = true
			}
		}
	}
	if len(indices) > 0 {
		for i := 0; i+2 < len(indices); i += 3 {
			accumTri(indices[i], indices[i+1], indices[i+2])
		}
	} else {
		for i := 0; i+2 < len(positions); i += 3 {
			accumTri(uint32(i), uint32(i+1), uint32(i+2))
		}
	}

	normals := make([]math3d.Vec3, len(positions))
	for i := range positions {
		sum := sumByKey[vertPosKeys[i]]
		if l := sum.len(); l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
			inv := 1.0 / l
			normals[i] = vec3d{x: sum.x * inv, y: sum.y * inv, z: sum.z * inv}.toCleanVec3()
		} else if hasFallback[i] {
			normals[i] = fallback[i]
		} else {
			normals[i] = math3d.Vec3{Y: 1}
		}
	}
	return normals
}

// The helpers below are copies of pkg/mesh3d's, which smoothNormalsInPlace needs bit for bit to match [mesh3d.Mesh.GenerateNormals].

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

func cleanMeshVec3(v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: cleanMeshFloat32(v.X), Y: cleanMeshFloat32(v.Y), Z: cleanMeshFloat32(v.Z)}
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
