package scene3d

import (
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Collider provides optional narrow-phase ray intersection for a Node after
// broad-phase world AABB testing succeeds.
type Collider interface {
	// LocalBounds returns the local-space AABB enclosing this collider.
	LocalBounds() math3d.AABB
	// IntersectRay tests a world-space ray against this collider transformed by
	// worldMat. On a hit, it returns ray parameter t >= 0 (with worldRay.At(t)
	// equal to the world hit point), unit world-space normal, triangle index
	// (-1 if not applicable), and true.
	IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (t float32, normal math3d.Vec3, triIndex int, hit bool)
}

// ColliderHit holds detailed narrow-phase ray intersection results returned by
// colliders implementing [DetailedCollider].
//
// Custom [DetailedCollider] implementations must set InstanceID to -1 for
// non-instanced hits, and TriangleIndex / ElementIndex to -1 when inapplicable.
type ColliderHit struct {
	T              float32
	Normal         math3d.Vec3
	TriangleIndex  int
	ElementIndex   int
	InstanceID     int
	Barycentric    math3d.Vec2
	HasBarycentric bool
	UV             math3d.Vec2
	HasUV          bool
}

// DetailedCollider is an optional extension of [Collider] returning exact
// barycentric coordinates, interpolated UVs, instance IDs, and element indices.
// [Scene.Raycast] and [Scene.RaycastFirst] automatically invoke it when present.
type DetailedCollider interface {
	Collider
	IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool)
}

// WorldBoundsCollider is an optional extension of [Collider] for colliders
// whose world-space picking volume depends directly on worldMat (for example,
// world-space distance thresholds or isotropic world-scaled point radii).
// [Node.WorldBounds] and [InstancedCollider] consult WorldBounds when present
// so broad-phase culling always encloses narrow-phase hits.
type WorldBoundsCollider interface {
	Collider
	WorldBounds(worldMat math3d.Mat4) math3d.AABB
}

// MeshCollider performs exact ray-triangle intersection against a triangle soup
// stored in node-local space, accelerated by a thread-safe lazy local triangle
// BVH. Every 3 consecutive vertices in Triangles form one triangle (v0, v1, v2).
//
// When UVs is populated with at least len(Triangles) entries (aligned 1:1 with
// Triangles), ray hits return barycentrically interpolated UV0 coordinates.
// When CullBackfaces is true, back-facing hits are rejected consistently across
// normal and mirrored (det < 0) world transforms.
//
// LocalBounds and the local triangle BVH are cached: replacing or resizing
// Triangles is detected automatically, and after editing vertices of the same
// slice in place call MarkDirty (or use SetTriangles / SetTrianglesWithUVs).
// Either way the owning node's world bounds and BVH entry refresh only when the
// node is marked dirty, so call the node's MarkDirty (or SetCollider) after
// changing Triangles.
type MeshCollider struct {
	Triangles     []math3d.Vec3
	UVs           []math3d.Vec2
	CullBackfaces bool

	mu         sync.RWMutex
	boundsData *math3d.Vec3
	boundsLen  int
	boundsGen  uint64
	bounds     math3d.AABB
	boundsOK   bool

	bvh      *staticBVH
	bvhBuilt bool
	bvhData  *math3d.Vec3
	bvhLen   int
	bvhGen   uint64
	dirty    uint64
}

// LocalBounds returns the tight local-space AABB containing all complete
// triangles in m.Triangles. The result is cached and thread-safe until
// Triangles is replaced or resized or MarkDirty / SetTriangles is called (#546).
func (m *MeshCollider) LocalBounds() math3d.AABB {
	if m == nil {
		return math3d.AABBEmpty()
	}
	m.mu.RLock()
	tris := m.Triangles
	n := len(tris) - len(tris)%3
	if n == 0 {
		m.mu.RUnlock()
		return math3d.AABBEmpty()
	}
	if m.boundsOK && m.boundsGen == m.dirty && m.boundsLen == len(tris) && m.boundsData == &tris[0] {
		b := m.bounds
		m.mu.RUnlock()
		return b
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	tris = m.Triangles
	n = len(tris) - len(tris)%3
	if n == 0 {
		m.bounds = math3d.AABBEmpty()
		m.boundsOK = false
		return math3d.AABBEmpty()
	}
	if m.boundsOK && m.boundsGen == m.dirty && m.boundsLen == len(tris) && m.boundsData == &tris[0] {
		return m.bounds
	}
	b := math3d.AABBEmpty()
	for i := range n {
		if tris[i].IsFinite() {
			b = b.ExpandPoint(tris[i])
		}
	}
	m.bounds = b
	m.boundsData = &tris[0]
	m.boundsLen = len(tris)
	m.boundsGen = m.dirty
	m.boundsOK = true
	return b
}

// MarkDirty invalidates cached LocalBounds and the local triangle BVH after
// vertices in Triangles were edited in place. Call the owning node's MarkDirty
// too so its world bounds and scene BVH entry refresh.
func (m *MeshCollider) MarkDirty() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.dirty++
	m.boundsOK = false
	m.bvh = nil
	m.bvhBuilt = false
	m.mu.Unlock()
}

// SetTriangles replaces m.Triangles and invalidates cached bounds and the local
// triangle BVH safely for concurrent readers.
func (m *MeshCollider) SetTriangles(triangles []math3d.Vec3) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.Triangles = triangles
	m.dirty++
	m.boundsOK = false
	m.bvh = nil
	m.bvhBuilt = false
	m.mu.Unlock()
}

// SetTrianglesWithUVs replaces both m.Triangles and m.UVs and invalidates cached
// bounds and the local triangle BVH safely for concurrent readers.
func (m *MeshCollider) SetTrianglesWithUVs(triangles []math3d.Vec3, uvs []math3d.Vec2) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.Triangles = triangles
	m.UVs = uvs
	m.dirty++
	m.boundsOK = false
	m.bvh = nil
	m.bvhBuilt = false
	m.mu.Unlock()
}

// snapshotForRay returns the current Triangles, UVs, CullBackfaces flag, and
// (when triangle count >= pickBVHBuildMin) the up-to-date immutable local
// triangle BVH. Concurrent raycasts share the built BVH without contention.
func (m *MeshCollider) snapshotForRay() (tris []math3d.Vec3, uvs []math3d.Vec2, cullBackfaces bool, bvh *staticBVH) {
	m.mu.RLock()
	tris = m.Triangles
	uvs = m.UVs
	cullBackfaces = m.CullBackfaces
	n := len(tris) - len(tris)%3
	triCount := n / 3
	if triCount < pickBVHBuildMin {
		m.mu.RUnlock()
		return tris, uvs, cullBackfaces, nil
	}
	if m.bvhBuilt && m.bvhGen == m.dirty && m.bvhLen == len(tris) && m.bvhData == &tris[0] {
		bvh = m.bvh
		m.mu.RUnlock()
		return tris, uvs, cullBackfaces, bvh
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	tris = m.Triangles
	uvs = m.UVs
	cullBackfaces = m.CullBackfaces
	n = len(tris) - len(tris)%3
	triCount = n / 3
	if triCount < pickBVHBuildMin {
		m.bvh = nil
		m.bvhBuilt = false
		return tris, uvs, cullBackfaces, nil
	}
	if m.bvhBuilt && m.bvhGen == m.dirty && m.bvhLen == len(tris) && m.bvhData == &tris[0] {
		return tris, uvs, cullBackfaces, m.bvh
	}
	prims := make([]staticBVHPrim, 0, triCount)
	for ti := range triCount {
		base := ti * 3
		v0, v1, v2 := tris[base], tris[base+1], tris[base+2]
		if !v0.IsFinite() || !v1.IsFinite() || !v2.IsFinite() {
			continue
		}
		minV := v0.Min(v1).Min(v2)
		maxV := v0.Max(v1).Max(v2)
		prims = append(prims, staticBVHPrim{
			index:    int32(ti),
			min:      minV,
			max:      maxV,
			centroid: minV.Add(maxV).Scale(0.5),
		})
	}
	m.bvh = buildStaticBVH(prims)
	m.bvhBuilt = true
	m.bvhData = &tris[0]
	m.bvhLen = len(tris)
	m.bvhGen = m.dirty
	return tris, uvs, cullBackfaces, m.bvh
}

// TriangleBVHNodeCount returns the number of nodes in m's local triangle BVH,
// building it lazily if m has enough triangles. Returns 0 for small meshes that
// use a direct linear scan.
func (m *MeshCollider) TriangleBVHNodeCount() int {
	if m == nil {
		return 0
	}
	_, _, _, bvh := m.snapshotForRay()
	if bvh == nil {
		return 0
	}
	return len(bvh.nodes)
}

// IntersectRay tests worldRay against m, returning the closest hit with t >= 0.
func (m *MeshCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	ch, hit := m.IntersectRayDetail(worldRay, worldMat)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return ch.T, ch.Normal, ch.TriangleIndex, true
}

// IntersectRayDetail tests worldRay against m using its lazy local triangle BVH
// and returns exact barycentric coordinates, interpolated UV0 (when m.UVs is
// populated), and outward world-space normal.
func (m *MeshCollider) IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool) {
	ch, _, hit := m.intersectRayDetailStats(worldRay, worldMat)
	return ch, hit
}

// intersectRayDetailStats performs the ray test and also reports how many local
// BVH nodes were visited (0 when linear scan or singular fallback ran).
func (m *MeshCollider) intersectRayDetailStats(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, int, bool) {
	if m == nil || !rayFinite(worldRay) || !mat4Finite(worldMat) {
		return ColliderHit{}, 0, false
	}
	tris, uvs, cullBackfaces, bvh := m.snapshotForRay()
	n := len(tris) - len(tris)%3
	if n == 0 {
		return ColliderHit{}, 0, false
	}

	if invWorld, ok := worldMat.Inverse(); ok && mat4Finite(invWorld) {
		localRay := math3d.Ray{
			Origin: invWorld.TransformPoint(worldRay.Origin),
			Dir:    invWorld.TransformDir(worldRay.Dir),
		}
		if !rayFinite(localRay) {
			return ColliderHit{}, 0, false
		}
		// Under any invertible worldMat (including mirrored det < 0), outward
		// normals transform by (M^-1)^T, so worldRay.Dir · worldNormal equals
		// localRay.Dir · localNormal = -det_MT_local. Testing det_MT_local > 0
		// therefore culls back faces consistently with glTF/renderer winding
		// reversal under negative-determinant transforms.
		bestT := float32(math.Inf(1))
		bestTri := -1
		var bestU, bestV float32
		var localNormal math3d.Vec3
		visited := 0

		if bvh != nil {
			visited = bvh.traverseRay(localRay.Origin, localRay.Dir, bestT, func(indices []int32, curBestT float32) float32 {
				for _, triIdx := range indices {
					base := int(triIdx) * 3
					v0, v1, v2 := tris[base], tris[base+1], tris[base+2]
					t, u, v, hit := intersectTriangleMT(localRay, v0, v1, v2, cullBackfaces)
					if hit && t < curBestT {
						curBestT = t
						bestT = t
						bestTri = int(triIdx)
						bestU = u
						bestV = v
						localNormal = v1.Sub(v0).Cross(v2.Sub(v0))
					}
				}
				return curBestT
			})
		} else {
			for i := 0; i < n; i += 3 {
				v0, v1, v2 := tris[i], tris[i+1], tris[i+2]
				t, u, v, hit := intersectTriangleMT(localRay, v0, v1, v2, cullBackfaces)
				if hit && t < bestT {
					bestT = t
					bestTri = i / 3
					bestU = u
					bestV = v
					localNormal = v1.Sub(v0).Cross(v2.Sub(v0))
				}
			}
		}

		if bestTri < 0 {
			return ColliderHit{}, visited, false
		}
		worldN, okN := transformNormalMat4(worldMat, localNormal)
		if !okN {
			worldN = worldMat.TransformDir(localNormal).Norm()
		}
		return buildTriangleHit(bestT, worldN, bestTri, bestU, bestV, uvs, n), visited, true
	}

	// Fallback for singular transforms (e.g., flat zero-scale plane): transform
	// triangles directly into world space.
	bestT := float32(math.Inf(1))
	bestTri := -1
	var bestU, bestV float32
	var worldNormal math3d.Vec3
	for i := 0; i < n; i += 3 {
		v0 := worldMat.TransformPoint(tris[i])
		v1 := worldMat.TransformPoint(tris[i+1])
		v2 := worldMat.TransformPoint(tris[i+2])
		if !v0.IsFinite() || !v1.IsFinite() || !v2.IsFinite() {
			continue
		}
		t, u, v, hit := intersectTriangleMT(worldRay, v0, v1, v2, cullBackfaces)
		if hit && t < bestT {
			bestT = t
			bestTri = i / 3
			bestU = u
			bestV = v
			worldNormal = v1.Sub(v0).Cross(v2.Sub(v0)).Norm()
		}
	}
	if bestTri < 0 {
		return ColliderHit{}, 0, false
	}
	return buildTriangleHit(bestT, worldNormal, bestTri, bestU, bestV, uvs, n), 0, true
}

func buildTriangleHit(t float32, normal math3d.Vec3, triIdx int, u, v float32, uvs []math3d.Vec2, vertCount int) ColliderHit {
	ch := ColliderHit{
		T:              t,
		Normal:         normal,
		TriangleIndex:  triIdx,
		ElementIndex:   triIdx,
		InstanceID:     -1,
		Barycentric:    math3d.Vec2{X: u, Y: v},
		HasBarycentric: true,
	}
	base := triIdx * 3
	if len(uvs) >= vertCount && base+2 < len(uvs) {
		w0 := 1 - u - v
		uv0, uv1, uv2 := uvs[base], uvs[base+1], uvs[base+2]
		ch.UV = math3d.Vec2{
			X: w0*uv0.X + u*uv1.X + v*uv2.X,
			Y: w0*uv0.Y + u*uv1.Y + v*uv2.Y,
		}
		ch.HasUV = true
	}
	return ch
}

// SphereCollider performs exact ray-sphere intersection in node-local space.
type SphereCollider struct {
	Center math3d.Vec3
	Radius float32
}

// LocalBounds returns the tight local-space AABB enclosing s.
func (s *SphereCollider) LocalBounds() math3d.AABB {
	if s.Radius < 0 {
		return math3d.AABBEmpty()
	}
	ext := math3d.Vec3{X: s.Radius, Y: s.Radius, Z: s.Radius}
	return math3d.AABB{
		Min: s.Center.Sub(ext),
		Max: s.Center.Add(ext),
	}
}

// IntersectRay tests worldRay against s in local space (accurately supporting
// arbitrary rotation and non-uniform scale).
func (s *SphereCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	ch, hit := s.IntersectRayDetail(worldRay, worldMat)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return ch.T, ch.Normal, ch.TriangleIndex, true
}

// IntersectRayDetail implements [DetailedCollider] for SphereCollider.
func (s *SphereCollider) IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool) {
	if s == nil || s.Radius < 0 || !rayFinite(worldRay) || !mat4Finite(worldMat) {
		return ColliderHit{}, false
	}
	invWorld, ok := worldMat.Inverse()
	if !ok || !mat4Finite(invWorld) {
		return ColliderHit{}, false
	}
	localRay := math3d.Ray{
		Origin: invWorld.TransformPoint(worldRay.Origin),
		Dir:    invWorld.TransformDir(worldRay.Dir),
	}
	t, hit := localRay.IntersectSphere(math3d.Sphere{Center: s.Center, Radius: s.Radius})
	if !hit {
		return ColliderHit{}, false
	}
	localPt := localRay.At(t)
	localN := localPt.Sub(s.Center)
	if localN.LenSq() < 1e-12 {
		localN = localRay.Dir.Neg()
	}
	worldN, okN := transformNormalMat4(worldMat, localN)
	if !okN {
		worldN = worldMat.TransformDir(localN).Norm()
	}
	return ColliderHit{
		T:             t,
		Normal:        worldN,
		TriangleIndex: -1,
		ElementIndex:  -1,
		InstanceID:    -1,
	}, true
}

// Pick unprojects screen pixel coordinates (screenX, screenY) in a viewport of
// size (viewW, viewH) through cam and returns the closest hit visible node in
// scene matching layerMask.
func Pick(scene *Scene, cam *Camera, screenX, screenY, viewW, viewH float32, layerMask uint32) (RayHit, bool) {
	if scene == nil || cam == nil || viewW <= 0 || viewH <= 0 {
		return RayHit{}, false
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	return scene.RaycastFirst(ray, layerMask)
}

// PickAll unprojects screen pixel coordinates (screenX, screenY) in a viewport
// of size (viewW, viewH) through cam and returns all hit visible nodes in scene
// matching layerMask sorted by ascending distance from the ray origin.
func PickAll(scene *Scene, cam *Camera, screenX, screenY, viewW, viewH float32, layerMask uint32) []RayHit {
	if scene == nil || cam == nil || viewW <= 0 || viewH <= 0 {
		return nil
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	return scene.Raycast(ray, layerMask)
}
