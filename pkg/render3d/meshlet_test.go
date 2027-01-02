package render3d

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// makeHighPolyUVSphere builds a closed manifold UV sphere with 2*rings*(rings-1)
// triangles (e.g. rings=48 -> 4,512 tris; rings=64 -> 8,064 tris).
func makeHighPolyUVSphere(radius float32, rings, sectors int) Mesh {
	var pos []math3d.Vec3
	var norm []math3d.Vec3
	var uv []math3d.Vec2
	var idx []uint32

	// Closed manifold without UV-seam duplicate positions at poles/meridian so
	// topological edge-incidence == 2 holds on every triangle edge.
	pos = append(pos, math3d.Vec3{Y: radius})
	norm = append(norm, math3d.Vec3{Y: 1})
	uv = append(uv, math3d.Vec2{X: 0.5, Y: 0})

	for r := 1; r < rings; r++ {
		phi := math.Pi * float64(r) / float64(rings)
		sinP, cosP := math.Sin(phi), math.Cos(phi)
		for s := range sectors {
			theta := 2.0 * math.Pi * float64(s) / float64(sectors)
			nx := float32(sinP * math.Cos(theta))
			ny := float32(cosP)
			nz := float32(sinP * math.Sin(theta))
			n := math3d.Vec3{X: nx, Y: ny, Z: nz}
			pos = append(pos, n.Scale(radius))
			norm = append(norm, n)
			uv = append(uv, math3d.Vec2{X: float32(s) / float32(sectors), Y: float32(r) / float32(rings)})
		}
	}

	southID := uint32(len(pos))
	pos = append(pos, math3d.Vec3{Y: -radius})
	norm = append(norm, math3d.Vec3{Y: -1})
	uv = append(uv, math3d.Vec2{X: 0.5, Y: 1})

	ringVert := func(r, s int) uint32 {
		return uint32(1 + (r-1)*sectors + (s % sectors))
	}

	// North cap
	for s := range sectors {
		idx = append(idx, 0, ringVert(1, s+1), ringVert(1, s))
	}
	// Middle bands
	for r := 1; r < rings-1; r++ {
		for s := range sectors {
			a := ringVert(r, s)
			b := ringVert(r, s+1)
			c := ringVert(r+1, s)
			d := ringVert(r+1, s+1)
			idx = append(idx, a, b, d, a, d, c)
		}
	}
	// South cap
	for s := range sectors {
		idx = append(idx, ringVert(rings-1, s), ringVert(rings-1, s+1), southID)
	}
	return Mesh{Positions: pos, Normals: norm, UVs: uv, Indices: idx}
}

// makeHighPolyArchitecturalTower builds a faceted multi-story building with
// recessed window bays, protruding drip sills, and rooftop mechanical penthouses
// (~6,000+ triangles with hard-edged normals and disconnected details) to test
// real-world architectural high-poly -> automatic meshlet LOD reduction.
func makeHighPolyArchitecturalTower() Mesh {
	var pos []math3d.Vec3
	var norm []math3d.Vec3
	var uv []math3d.Vec2
	var idx []uint32

	addQuad := func(a, b, c, d, n math3d.Vec3) {
		base := uint32(len(pos))
		pos = append(pos, a, b, c, d)
		norm = append(norm, n, n, n, n)
		uv = append(uv,
			math3d.Vec2{X: 0, Y: 0},
			math3d.Vec2{X: 1, Y: 0},
			math3d.Vec2{X: 1, Y: 1},
			math3d.Vec2{X: 0, Y: 1},
		)
		idx = append(idx, base, base+1, base+2, base, base+2, base+3)
	}

	addBox := func(bmin, bmax math3d.Vec3) {
		x0, y0, z0 := bmin.X, bmin.Y, bmin.Z
		x1, y1, z1 := bmax.X, bmax.Y, bmax.Z
		// +Z
		addQuad(math3d.Vec3{X: x0, Y: y0, Z: z1}, math3d.Vec3{X: x1, Y: y0, Z: z1}, math3d.Vec3{X: x1, Y: y1, Z: z1}, math3d.Vec3{X: x0, Y: y1, Z: z1}, math3d.Vec3{Z: 1})
		// -Z
		addQuad(math3d.Vec3{X: x1, Y: y0, Z: z0}, math3d.Vec3{X: x0, Y: y0, Z: z0}, math3d.Vec3{X: x0, Y: y1, Z: z0}, math3d.Vec3{X: x1, Y: y1, Z: z0}, math3d.Vec3{Z: -1})
		// +X
		addQuad(math3d.Vec3{X: x1, Y: y0, Z: z1}, math3d.Vec3{X: x1, Y: y0, Z: z0}, math3d.Vec3{X: x1, Y: y1, Z: z0}, math3d.Vec3{X: x1, Y: y1, Z: z1}, math3d.Vec3{X: 1})
		// -X
		addQuad(math3d.Vec3{X: x0, Y: y0, Z: z0}, math3d.Vec3{X: x0, Y: y0, Z: z1}, math3d.Vec3{X: x0, Y: y1, Z: z1}, math3d.Vec3{X: x0, Y: y1, Z: z0}, math3d.Vec3{X: -1})
		// +Y
		addQuad(math3d.Vec3{X: x0, Y: y1, Z: z1}, math3d.Vec3{X: x1, Y: y1, Z: z1}, math3d.Vec3{X: x1, Y: y1, Z: z0}, math3d.Vec3{X: x0, Y: y1, Z: z0}, math3d.Vec3{Y: 1})
		// -Y
		addQuad(math3d.Vec3{X: x0, Y: y0, Z: z0}, math3d.Vec3{X: x1, Y: y0, Z: z0}, math3d.Vec3{X: x1, Y: y0, Z: z1}, math3d.Vec3{X: x0, Y: y0, Z: z1}, math3d.Vec3{Y: -1})
	}

	// Subdivided facade grid (12 floors x 8 bays x 4 sides) + protruding window sills & mullions
	const floors = 12
	const bays = 8
	const halfW = float32(8.0)
	const floorH = float32(3.2)

	for f := range floors {
		y0 := float32(f) * floorH
		y1 := y0 + floorH
		for b := range bays {
			t0 := float32(b) / float32(bays)
			t1 := float32(b+1) / float32(bays)
			x0 := -halfW + t0*2*halfW
			x1 := -halfW + t1*2*halfW
			xm := 0.5 * (x0 + x1)
			ym := 0.5 * (y0 + y1)
			// 4 subdivided wall panels per bay on front (+Z) and back (-Z)
			addQuad(math3d.Vec3{X: x0, Y: y0, Z: halfW}, math3d.Vec3{X: xm, Y: y0, Z: halfW}, math3d.Vec3{X: xm, Y: ym, Z: halfW}, math3d.Vec3{X: x0, Y: ym, Z: halfW}, math3d.Vec3{Z: 1})
			addQuad(math3d.Vec3{X: xm, Y: y0, Z: halfW}, math3d.Vec3{X: x1, Y: y0, Z: halfW}, math3d.Vec3{X: x1, Y: ym, Z: halfW}, math3d.Vec3{X: xm, Y: ym, Z: halfW}, math3d.Vec3{Z: 1})
			addQuad(math3d.Vec3{X: x0, Y: ym, Z: halfW}, math3d.Vec3{X: xm, Y: ym, Z: halfW}, math3d.Vec3{X: xm, Y: y1, Z: halfW}, math3d.Vec3{X: x0, Y: y1, Z: halfW}, math3d.Vec3{Z: 1})
			addQuad(math3d.Vec3{X: xm, Y: ym, Z: halfW}, math3d.Vec3{X: x1, Y: ym, Z: halfW}, math3d.Vec3{X: x1, Y: y1, Z: halfW}, math3d.Vec3{X: xm, Y: y1, Z: halfW}, math3d.Vec3{Z: 1})

			addQuad(math3d.Vec3{X: x1, Y: y0, Z: -halfW}, math3d.Vec3{X: x0, Y: y0, Z: -halfW}, math3d.Vec3{X: x0, Y: y1, Z: -halfW}, math3d.Vec3{X: x1, Y: y1, Z: -halfW}, math3d.Vec3{Z: -1})

			// Protruding 3D window drip sill + balcony rail box on every bay
			addBox(
				math3d.Vec3{X: x0 + 0.15, Y: y0 + 0.85, Z: halfW},
				math3d.Vec3{X: x1 - 0.15, Y: y0 + 1.05, Z: halfW + 0.35},
			)
			addBox(
				math3d.Vec3{X: x0 + 0.15, Y: y0 + 0.85, Z: -halfW - 0.35},
				math3d.Vec3{X: x1 - 0.15, Y: y0 + 1.05, Z: -halfW},
			)
		}
	}
	// Side walls, roof deck, and rooftop mechanical penthouses
	topY := float32(floors) * floorH
	addBox(math3d.Vec3{X: -halfW, Y: 0, Z: -halfW}, math3d.Vec3{X: halfW, Y: topY, Z: halfW})
	addBox(math3d.Vec3{X: -3.5, Y: topY, Z: -2.5}, math3d.Vec3{X: 3.5, Y: topY + 3.8, Z: 2.5})
	for k := range 6 {
		ox := -5.0 + float32(k)*2.0
		addBox(math3d.Vec3{X: ox - 0.4, Y: topY, Z: 4.0}, math3d.Vec3{X: ox + 0.4, Y: topY + 1.1, Z: 5.2})
	}

	return Mesh{Positions: pos, Normals: norm, UVs: uv, Indices: idx}
}

func TestSimplifyMeshLockBorderBitExact(t *testing.T) {
	// Build an 8x8 subdivided open grid (128 triangles) and verify every border
	// vertex remains bit-for-bit untouched under LockBorder: true.
	const n = 8
	var pos []math3d.Vec3
	var uvs []math3d.Vec2
	var idx []uint32
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			fx, fy := float32(x)/float32(n), float32(y)/float32(n)
			// Slight dome height so interior collapses incur non-zero 3D error.
			z := 0.25 * float32(math.Sin(float64(fx*math.Pi))*math.Sin(float64(fy*math.Pi)))
			pos = append(pos, math3d.Vec3{X: fx*4 - 2, Y: fy*4 - 2, Z: z})
			uvs = append(uvs, math3d.Vec2{X: fx, Y: fy})
		}
	}
	for y := range n {
		for x := range n {
			a := uint32(y*(n+1) + x)
			b := a + 1
			c := a + uint32(n+1)
			d := c + 1
			idx = append(idx, a, b, d, a, d, c)
		}
	}
	src := Mesh{Positions: pos, UVs: uvs, Indices: idx}

	out, err := SimplifyMesh(src, SimplifyOptions{Ratio: 0.35, LockBorder: true})
	if err != nil {
		t.Fatalf("SimplifyMesh(LockBorder): %v", err)
	}
	if len(out.Indices)/3 >= len(src.Indices)/3 {
		t.Fatalf("expected simplification, got %d tris from %d", len(out.Indices)/3, len(src.Indices)/3)
	}

	outVerts := make(map[posKey]math3d.Vec2, len(out.Positions))
	for i, p := range out.Positions {
		outVerts[makePosKey(p)] = out.UVs[i]
	}
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			if x != 0 && x != n && y != 0 && y != n {
				continue
			}
			i := y*(n+1) + x
			pk := makePosKey(pos[i])
			gotUV, ok := outVerts[pk]
			if !ok {
				t.Fatalf("locked border vertex (%d,%d) pos=%v missing from simplified output", x, y, pos[i])
			}
			if gotUV != uvs[i] {
				t.Fatalf("locked border vertex (%d,%d) UV changed: got %v, want %v", x, y, gotUV, uvs[i])
			}
		}
	}
}

func TestMeshletHierarchyWatertightMixedCutAndArchitecturalScaling(t *testing.T) {
	// 1. Closed manifold UV sphere (4,536 triangles -> ~72 level-0 clusters -> multi-level DAG):
	// Place camera very close to +Z surface so the front hemisphere cuts at
	// Level 0 (full detail) while the back hemisphere cuts at Level >= 1, and
	// prove the extracted mixed-LOD mesh has 0 boundary cracks (every undirected
	// spatial edge has incidence == 2!).
	sphere := makeHighPolyUVSphere(5.0, 48, 48)
	asset, err := BuildMeshlets(sphere, DefaultMeshletOptions())
	if err != nil {
		t.Fatalf("BuildMeshlets(sphere): %v", err)
	}
	if asset.MaxLevel < 2 {
		t.Fatalf("expected multi-level DAG (MaxLevel >= 2), got MaxLevel=%d", asset.MaxLevel)
	}
	if asset.CoarsestTriangles >= asset.FinestTriangles/4 {
		t.Fatalf("expected strong DAG coarsening, got finest=%d coarsest=%d", asset.FinestTriangles, asset.CoarsestTriangles)
	}

	camNearSurface := math3d.Vec3{X: 0, Y: 0, Z: 6.2}
	vp := math3d.PerspectiveZO(float32(60.0*math.Pi/180.0), 16.0/9.0, 0.1, 1000.0).
		Mul(math3d.LookAt(camNearSurface, math3d.Vec3{}, math3d.Vec3{Y: 1}))

	selOpts := MeshletCPUSelectOptions{
		ViewProj:           vp,
		CameraPos:          camNearSurface,
		ViewportHeight:     1080,
		LODThresholdPx:     3.5,
		DisableFrustumCull: true, // inspect full 360-degree surface for watertight stitching
	}
	selected := asset.SelectClustersCPU(selOpts)
	if len(selected) == 0 {
		t.Fatalf("SelectClustersCPU returned 0 clusters")
	}

	seenLevel0 := false
	seenCoarse := false
	for _, ci := range selected {
		lvl := asset.Clusters[ci].Level
		if lvl == 0 {
			seenLevel0 = true
		} else {
			seenCoarse = true
		}
	}
	if !seenLevel0 || !seenCoarse {
		t.Fatalf("expected mixed-LOD cut across sphere (seenLevel0=%v, seenCoarse=%v)", seenLevel0, seenCoarse)
	}

	mixedMesh := asset.ExtractLODMesh(selOpts)
	if err := mixedMesh.Validate(); err != nil {
		t.Fatalf("mixed LOD mesh failed Validate: %v", err)
	}

	type undirectedEdge struct {
		a, b posKey
	}
	edgeCounts := make(map[undirectedEdge]int, len(mixedMesh.Indices))
	for i := 0; i < len(mixedMesh.Indices); i += 3 {
		k0 := makePosKey(mixedMesh.Positions[mixedMesh.Indices[i]])
		k1 := makePosKey(mixedMesh.Positions[mixedMesh.Indices[i+1]])
		k2 := makePosKey(mixedMesh.Positions[mixedMesh.Indices[i+2]])
		for _, pair := range [3][2]posKey{{k0, k1}, {k1, k2}, {k2, k0}} {
			u, v := pair[0], pair[1]
			if u == v {
				continue
			}
			if lessPosKey(v, u) {
				u, v = v, u
			}
			edgeCounts[undirectedEdge{a: u, b: v}]++
		}
	}
	cracks := 0
	overlaps := 0
	for _, cnt := range edgeCounts {
		if cnt == 1 {
			cracks++
		} else if cnt > 2 {
			overlaps++
		}
	}
	if cracks != 0 || overlaps != 0 {
		t.Fatalf("mixed-LOD DAG cut is not watertight: cracks(deg=1)=%d, non-manifold(deg>2)=%d across %d edges",
			cracks, overlaps, len(edgeCounts))
	}

	// 2. High-poly faceted architectural building (~4,300+ triangles with hard edges
	// & disconnected window sills/rooftop units): verify monotonic triangle
	// drop from close-up street view to far skyline view without manual LODs.
	tower := makeHighPolyArchitecturalTower()
	towerAsset, err := BuildMeshlets(tower, DefaultMeshletOptions())
	if err != nil {
		t.Fatalf("BuildMeshlets(tower): %v", err)
	}

	countTrisAtDist := func(dist float32) uint32 {
		cam := math3d.Vec3{X: 0, Y: 18, Z: dist}
		viewProj := math3d.PerspectiveZO(float32(55.0*math.Pi/180.0), 16.0/9.0, 0.5, 10000.0).
			Mul(math3d.LookAt(cam, math3d.Vec3{Y: 18}, math3d.Vec3{Y: 1}))
		ids := towerAsset.SelectClustersCPU(MeshletCPUSelectOptions{
			ViewProj:           viewProj,
			CameraPos:          cam,
			ViewportHeight:     1080,
			LODThresholdPx:     1.5,
			DisableFrustumCull: true,
		})
		var tris uint32
		for _, id := range ids {
			tris += towerAsset.Clusters[id].TriangleCount
		}
		return tris
	}

	tStreet := countTrisAtDist(20)
	tMid := countTrisAtDist(95)
	tFar := countTrisAtDist(450)
	tSkyline := countTrisAtDist(6000)
	t.Logf("Architectural tower triangles (finest=%d, coarsest=%d, maxLevel=%d): 20m=%d -> 95m=%d -> 450m=%d -> 6000m=%d",
		towerAsset.FinestTriangles, towerAsset.CoarsestTriangles, towerAsset.MaxLevel, tStreet, tMid, tFar, tSkyline)

	if tStreet != towerAsset.FinestTriangles {
		t.Fatalf("expected full high-poly detail (%d tris) at 20m, got %d", towerAsset.FinestTriangles, tStreet)
	}
	if !(tSkyline < tFar && tFar < tMid && tMid < tStreet) {
		t.Fatalf("expected strictly decreasing triangle counts with distance, got 20m=%d, 95m=%d, 450m=%d, 6000m=%d",
			tStreet, tMid, tFar, tSkyline)
	}
	if tFar > towerAsset.FinestTriangles*2/5 || tSkyline != towerAsset.CoarsestTriangles {
		t.Fatalf("expected >=2.5x reduction at 450m and coarsest root (%d) at 6000m, got 450m=%d 6000m=%d",
			towerAsset.CoarsestTriangles, tFar, tSkyline)
	}
}

func lessPosKey(a, b posKey) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	return a.z < b.z
}

func TestMeshletNormalConeBackfaceSafety(t *testing.T) {
	sphere := makeHighPolyUVSphere(4.0, 32, 32)
	asset, err := BuildMeshlets(sphere, MeshletOptions{MaxTriangles: 64, BuildHierarchy: false})
	if err != nil {
		t.Fatalf("BuildMeshlets: %v", err)
	}

	eye := math3d.Vec3{X: 3.0, Y: 4.0, Z: 11.0}
	culled := 0
	for ci, cl := range asset.Clusters {
		if !cl.Cone.Backfacing(eye, cl.BoundSphere) {
			continue
		}
		culled++
		// Verify zero front-facing triangles exist inside any cone-culled cluster.
		end := int(cl.PaddedIndexOffset + cl.TriangleCount*3)
		for k := int(cl.PaddedIndexOffset); k < end; k += 3 {
			p0 := asset.Positions[asset.PaddedIndices[k]]
			p1 := asset.Positions[asset.PaddedIndices[k+1]]
			p2 := asset.Positions[asset.PaddedIndices[k+2]]
			fn := p1.Sub(p0).Cross(p2.Sub(p0))
			if fn.LenSq() <= 1e-16 {
				continue
			}
			// Triangle is front-facing from eye if dot(p0 - eye, fn) < 0.
			if !(p0.Sub(eye).Dot(fn) >= -1e-4) {
				t.Fatalf("cluster %d falsely backface-culled a front-facing triangle (dot=%v)", ci, p0.Sub(eye).Dot(fn))
			}
		}
	}
	if culled < len(asset.Clusters)/4 {
		t.Fatalf("expected normal-cone backface culling to reject >=25%% of sphere clusters, culled %d / %d",
			culled, len(asset.Clusters))
	}
}

func TestMeshletGPUComputeDrawIndirectParityAndHiZ(t *testing.T) {
	const (
		rtW = 64
		rtH = 64
	)
	sr := gpu.NewSoftwareRenderer(rtW, rtH, gpu.FormatRGBA8Unorm)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseResources := len(Resources())

	cx := newCullTestScope(t)
	disposed := false
	t.Cleanup(func() {
		if !disposed {
			cx.Dispose()
		}
	})

	// Build a multi-level meshlet sphere and render 3 instances:
	// - Instance 0: near center in front of camera (Red, visible)
	// - Instance 1: far behind camera (Green, frustum-culled!)
	// - Instance 2: off-center right, later occluded by a foreground wall via Hi-Z (Blue)
	sphere := makeHighPolyUVSphere(1.2, 24, 24)
	cpuAsset, err := BuildMeshlets(sphere, DefaultMeshletOptions())
	if err != nil {
		t.Fatalf("BuildMeshlets: %v", err)
	}
	gpuAsset, err := UploadMeshletAsset(cx, dev, cpuAsset, MeshUpload{Label: "test_sphere"})
	if err != nil {
		t.Fatalf("UploadMeshletAsset: %v", err)
	}

	cullerGPU, err := NewMeshletCuller(cx, dev, MeshletCullerOptions{Label: "test_gpu_culler"})
	if err != nil {
		t.Fatalf("NewMeshletCuller(GPU): %v", err)
	}
	if !cullerGPU.UsesCompute() {
		t.Fatalf("expected SoftwareRenderer MeshletCuller to use GPU compute path")
	}

	cullerCPU, err := NewMeshletCuller(cx, dev, MeshletCullerOptions{
		Label:            "test_cpu_culler",
		ForceCPUFallback: true,
	})
	if err != nil {
		t.Fatalf("NewMeshletCuller(CPU): %v", err)
	}

	// Build vertex-pulling render pipeline using MeshletVertexPullWGSLForGroup(1) + MeshletDitherWGSL.
	camBGL, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "test_cam_bgl",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc(cam): %v", err)
	}
	drawBGL, err := CreateMeshletDrawBindGroupLayout(cx, dev, "test_meshlet_draw_bgl", false)
	if err != nil {
		t.Fatalf("CreateMeshletDrawBindGroupLayout: %v", err)
	}

	shaderSrc := fmt.Sprintf(`
struct Cam {
	view_proj: mat4x4<f32>,
}
@group(0) @binding(0) var<uniform> cam: Cam;

%s
%s

struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) color: vec4<f32>,
	@location(1) @interpolate(flat) bayer_interval: u32,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32, @builtin(instance_index) iid: u32) -> VSOut {
	let v = meshlet_pull_vertex(vid, iid);
	var out: VSOut;
	out.pos = cam.view_proj * vec4<f32>(v.world_pos, 1.0);
	let shade = 0.35 + 0.65 * max(v.world_normal.z, 0.0);
	out.color = vec4<f32>(v.color.rgb * shade, v.color.a);
	out.bayer_interval = v.bayer_interval;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	if (!meshlet_dither_passes(in.pos.xy, in.bayer_interval)) {
		discard;
	}
	return in.color;
}
`, MeshletVertexPullWGSLForGroup(1), MeshletDitherWGSL)

	mod, err := gpu.CompileWGSL(shaderSrc)
	if err != nil {
		t.Fatalf("CompileWGSL(meshlet draw): %v", err)
	}

	pipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:    "test_meshlet_pipe",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{camBGL, drawBGL},
		Targets: []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll},
		},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullBack,
		},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLessEqual,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}

	camPos := math3d.Vec3{X: 0, Y: 0, Z: 6.0}
	vp := math3d.PerspectiveZO(float32(55.0*math.Pi/180.0), 1.0, 0.2, 200.0).
		Mul(math3d.LookAt(camPos, math3d.Vec3{}, math3d.Vec3{Y: 1}))

	camBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  packMat4Bytes(vp),
	})
	if err != nil {
		t.Fatalf("CreateBuffer(cam): %v", err)
	}
	camBG, err := dev.CreateBindGroup(cx, camBGL, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: camBuf},
	})
	if err != nil {
		t.Fatalf("CreateBindGroup(cam): %v", err)
	}

	transforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -1.8, Y: 0, Z: 0}),   // left-center visible (Red)
		math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 25.0}),   // behind camera (Green, culled)
		math3d.Translate(math3d.Vec3{X: 1.6, Y: 0, Z: -1.0}), // right-center visible (Blue)
	}
	colors := []core.Color{
		core.Color(0xff2020ff), // Red
		core.Color(0x20ff20ff), // Green
		core.Color(0x2060ffff), // Blue
	}

	renderWithCuller := func(culler *MeshletCuller, transition float32, hiz *HiZPyramid) ([]byte, uint32) {
		colorTex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Dimension: gpu.Dim2D,
			Width:     rtW,
			Height:    rtH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture(color): %v", err)
		}
		depthTex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Dimension: gpu.Dim2D,
			Width:     rtW,
			Height:    rtH,
			MipLevels: 1,
			Format:    gpu.FormatDepth32Float,
			Usage:     gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture(depth): %v", err)
		}

		culler.BeginFrame()
		enc := dev.BeginEncoder()
		res, err := culler.CullMulti(enc, gpuAsset, transforms, colors, nil, MeshletCullOptions{
			ViewProj:       vp,
			CameraPos:      camPos,
			ViewportHeight: rtH,
			LODThresholdPx: 1.2,
			LODTransition:  transition,
			BackfaceCull:   true,
			HiZ:            hiz,
		})
		if err != nil {
			t.Fatalf("CullMulti: %v", err)
		}
		drawBG, err := culler.DrawBindGroup(gpuAsset, drawBGL)
		if err != nil {
			t.Fatalf("DrawBindGroup: %v", err)
		}

		rp := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{
				{
					Texture: colorTex,
					LoadOp:  gpu.LoadClear,
					StoreOp: gpu.StoreStore,
				},
			},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      depthTex,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		rp.SetViewport(0, 0, rtW, rtH, 0, 1)
		rp.SetPipeline(pipe)
		rp.SetBindGroup(0, camBG)
		rp.SetBindGroup(1, drawBG)
		if err := res.Draw(rp); err != nil {
			t.Fatalf("MeshletCullResult.Draw: %v", err)
		}
		rp.End()
		dev.Submit(enc.Finish())

		args := readUint32BufferSync(t, dev, res.IndirectBuffer, res.IndirectOffset, 4)
		pixels := readRGBA8TextureSync(t, dev, colorTex, rtW, rtH)
		return pixels, args[1]
	}

	// 1. Compare GPU Compute vs CPU Fallback: exact visible cluster count & pixel parity!
	gpuPixels, gpuVisClusters := renderWithCuller(cullerGPU, 0.25, nil)
	cpuPixels, cpuVisClusters := renderWithCuller(cullerCPU, 0.25, nil)

	if gpuVisClusters == 0 || gpuVisClusters != cpuVisClusters {
		t.Fatalf("visible cluster count mismatch: GPU=%d, CPU=%d", gpuVisClusters, cpuVisClusters)
	}

	var redPx, greenPx, bluePx, diffPx int
	for i := 0; i < len(gpuPixels); i += 4 {
		r, g, b := gpuPixels[i], gpuPixels[i+1], gpuPixels[i+2]
		if r > 80 && r > g*2 && r > b*2 {
			redPx++
		}
		if g > 80 && g > r*2 && g > b*2 {
			greenPx++
		}
		if b > 80 && b > r*2 {
			bluePx++
		}
		if gpuPixels[i] != cpuPixels[i] || gpuPixels[i+1] != cpuPixels[i+1] || gpuPixels[i+2] != cpuPixels[i+2] {
			diffPx++
		}
	}
	if redPx == 0 || bluePx == 0 {
		t.Fatalf("expected both visible instances to render pixels, got redPx=%d bluePx=%d", redPx, bluePx)
	}
	if greenPx != 0 {
		t.Fatalf("behind-camera instance was not frustum-culled (greenPx=%d)", greenPx)
	}
	if diffPx != 0 {
		t.Fatalf("GPU compute vs CPU fallback pixel mismatch on %d pixels", diffPx)
	}

	// Verify bit-for-bit deterministic work_queue compaction order between GPU
	// compute bitmask prefix-sum scan and CPU fallback (eliminating cross-workgroup
	// atomicAdd draw-order permutation flicker on coplanar far geometry).
	gpuQueue := readUint32BufferSync(t, dev, cullerGPU.queueBuf, 0, uint64(gpuVisClusters*4))
	cpuQueue := readUint32BufferSync(t, dev, cullerCPU.queueBuf, 0, uint64(cpuVisClusters*4))
	for i := range gpuQueue {
		if gpuQueue[i] != cpuQueue[i] {
			t.Fatalf("work_queue[%d] deterministic order mismatch: GPU=0x%08x CPU=0x%08x", i, gpuQueue[i], cpuQueue[i])
		}
	}

	// 2. Test Hi-Z Occlusion Culling: render an occluder quad blocking the right
	// half of the screen (x in [0, 4], z = 2.5 in front of Instance 2 at z = -1),
	// build HiZPyramid, and verify Instance 2 (Blue) is completely Hi-Z culled
	// while Instance 0 (Red) remains visible!
	occDepth, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Dimension: gpu.Dim2D,
		Width:     rtW,
		Height:    rtH,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture(occDepth): %v", err)
	}
	occMesh, err := UploadMesh(cx, dev, makeQuadMeshAt(-0.2, 4.5, -4.0, 4.0, 2.5), MeshUpload{Label: "occ_wall"})
	if err != nil {
		t.Fatalf("UploadMesh(occ_wall): %v", err)
	}
	depthMod, err := gpu.CompileWGSL(testDepthWriteWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL(depth): %v", err)
	}
	depthPipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_main"},
		Layouts:       []*gpu.BindGroupLayout{camBGL},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLessEqual,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline(depth): %v", err)
	}

	hiz, err := NewHiZPyramid(cx, dev, HiZPyramidOptions{Width: rtW, Height: rtH})
	if err != nil {
		t.Fatalf("NewHiZPyramid: %v", err)
	}
	encOcc := dev.BeginEncoder()
	rpOcc := encOcc.BeginRenderPass(gpu.RenderPassDesc{
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      occDepth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	rpOcc.SetViewport(0, 0, rtW, rtH, 0, 1)
	rpOcc.SetPipeline(depthPipe)
	rpOcc.SetBindGroup(0, camBG)
	occMesh.Draw(rpOcc)
	rpOcc.End()
	if err := hiz.Build(encOcc, occDepth); err != nil {
		t.Fatalf("hiz.Build: %v", err)
	}
	dev.Submit(encOcc.Finish())

	hizPixels, hizVisClusters := renderWithCuller(cullerGPU, 0.0, hiz)
	var hizRedPx, hizBluePx int
	for i := 0; i < len(hizPixels); i += 4 {
		r, g, b := hizPixels[i], hizPixels[i+1], hizPixels[i+2]
		if r > 80 && r > g*2 && r > b*2 {
			hizRedPx++
		}
		if b > 80 && b > r*2 {
			hizBluePx++
		}
	}
	if hizRedPx == 0 || hizBluePx != 0 || hizVisClusters >= gpuVisClusters {
		t.Fatalf("Hi-Z occlusion culling failed: hizRedPx=%d hizBluePx=%d (want 0), visClusters=%d (before=%d)",
			hizRedPx, hizBluePx, hizVisClusters, gpuVisClusters)
	}

	// 3. Verify zero tracked GPU resource leaks upon scope disposal.
	disposed = true
	cx.Dispose()
	if got := len(Resources()); got != baseResources {
		t.Fatalf("GPU resource leak after scope disposal: got %d resources, want %d", got, baseResources)
	}
}
