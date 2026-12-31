package render3d

import (
	"bytes"
	"fmt"
	"math"
	"runtime"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

func makeParallelTestUVSphere(segs, rings int, r float32) Mesh {
	var m Mesh
	stride := segs + 1
	radii := make([]float32, rings+1)
	for row := 0; row <= rings; row++ {
		phi := math.Pi * float64(row) / float64(rings)
		s, c := float32(math.Sin(phi)), float32(math.Cos(phi))
		rad := r * s
		if rad < 1e-6 {
			rad = 0
			s = 0
		}
		radii[row] = rad
		y := r * c
		v := float32(row) / float32(rings)
		for i := 0; i <= segs; i++ {
			a := 2 * math.Pi * float64(i) / float64(segs)
			sinA, cosA := float32(math.Sin(a)), float32(math.Cos(a))
			if i == segs {
				sinA, cosA = 0, 1
			}
			p := math3d.Vec3{X: rad * sinA, Y: y, Z: rad * cosA}
			n := math3d.Vec3{X: s * sinA, Y: c, Z: s * cosA}.Norm()
			m.Positions = append(m.Positions, p)
			m.Normals = append(m.Normals, n)
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(i) / float32(segs), Y: v})
		}
	}
	for row := 0; row < rings; row++ {
		for i := 0; i < segs; i++ {
			a := uint32(row*stride + i)
			d := uint32(row*stride + i + 1)
			c := uint32((row+1)*stride + i + 1)
			bl := uint32((row+1)*stride + i)
			if radii[row] != 0 {
				m.Indices = append(m.Indices, a, bl, d)
			}
			if radii[row+1] != 0 {
				m.Indices = append(m.Indices, d, bl, c)
			}
		}
	}
	return m
}

func makeParallelTestPlane(subdiv int) Mesh {
	var m Mesh
	stride := subdiv + 1
	up := math3d.Vec3{Y: 1}
	mask := VertexAttribute{Format: VertexAttributeFloat, Components: 2}
	for iz := 0; iz <= subdiv; iz++ {
		fz := float32(iz) / float32(subdiv)
		for ix := 0; ix <= subdiv; ix++ {
			fx := float32(ix) / float32(subdiv)
			m.Positions = append(m.Positions, math3d.Vec3{X: fx - 0.5, Z: fz - 0.5})
			m.Normals = append(m.Normals, up)
			m.UVs = append(m.UVs, math3d.Vec2{X: fx, Y: fz})
			m.LinearColors = append(m.LinearColors, math3d.Vec4{X: fx, Y: fz, Z: 0.5, W: 1})
			mask.Data = append(mask.Data, fx, 1-fz)
		}
	}
	m.Custom = map[string]VertexAttribute{"_MASK": mask}
	for iz := 0; iz < subdiv; iz++ {
		for ix := 0; ix < subdiv; ix++ {
			tl := uint32(iz*stride + ix)
			tr := uint32(iz*stride + ix + 1)
			bl := uint32((iz+1)*stride + ix)
			br := uint32((iz+1)*stride + ix + 1)
			m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
		}
	}
	return m
}

func makeParallelTestCubeWithSeams(subdiv int) Mesh {
	faces := [6]struct{ n, u, v math3d.Vec3 }{
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{X: -1}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Y: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}},
		{math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}},
		{math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Z: -1}, math3d.Vec3{X: -1}, math3d.Vec3{Y: -1}},
	}
	var m Mesh
	const pad = float32(0.04)
	for fi, f := range faces {
		col := float32(fi % 3)
		row := float32(fi / 3)
		u0 := col/3 + pad
		u1 := (col+1)/3 - pad
		v0 := row/2 + pad
		v1 := (row+1)/2 - pad

		base := uint32(len(m.Positions))
		center := f.n.Scale(0.5)
		stride := subdiv + 1
		for iy := 0; iy <= subdiv; iy++ {
			fv := float32(iy) / float32(subdiv)
			sv := fv*2 - 1
			for ix := 0; ix <= subdiv; ix++ {
				fu := float32(ix) / float32(subdiv)
				su := fu*2 - 1
				p := center.Add(f.u.Scale(su * 0.5)).Add(f.v.Scale(sv * 0.5))
				m.Positions = append(m.Positions, p)
				m.Normals = append(m.Normals, f.n)
				m.UVs = append(m.UVs, math3d.Vec2{X: u0 + fu*(u1-u0), Y: v0 + fv*(v1-v0)})
			}
		}
		for iy := 0; iy < subdiv; iy++ {
			for ix := 0; ix < subdiv; ix++ {
				tl := base + uint32(iy*stride+ix)
				tr := base + uint32(iy*stride+ix+1)
				bl := base + uint32((iy+1)*stride+ix)
				br := base + uint32((iy+1)*stride+ix+1)
				m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
			}
		}
	}
	return m
}

func vec2BitsEqual(a, b []math3d.Vec2) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Float32bits(a[i].X) != math.Float32bits(b[i].X) ||
			math.Float32bits(a[i].Y) != math.Float32bits(b[i].Y) {
			return false
		}
	}
	return true
}

func vec3BitsEqual(a, b []math3d.Vec3) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Float32bits(a[i].X) != math.Float32bits(b[i].X) ||
			math.Float32bits(a[i].Y) != math.Float32bits(b[i].Y) ||
			math.Float32bits(a[i].Z) != math.Float32bits(b[i].Z) {
			return false
		}
	}
	return true
}

func vec4BitsEqual(a, b []math3d.Vec4) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Float32bits(a[i].X) != math.Float32bits(b[i].X) ||
			math.Float32bits(a[i].Y) != math.Float32bits(b[i].Y) ||
			math.Float32bits(a[i].Z) != math.Float32bits(b[i].Z) ||
			math.Float32bits(a[i].W) != math.Float32bits(b[i].W) {
			return false
		}
	}
	return true
}

func customAttrsBitsEqual(a, b map[string]VertexAttribute) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va.Format != vb.Format || va.Components != vb.Components || len(va.Data) != len(vb.Data) {
			return false
		}
		for i := range va.Data {
			if math.Float32bits(va.Data[i]) != math.Float32bits(vb.Data[i]) {
				return false
			}
		}
	}
	return true
}

func assertSimplifyOutputsEqual(t *testing.T, label string, a, b simplifyOutput) {
	t.Helper()
	if !vec3BitsEqual(a.positions, b.positions) {
		t.Fatalf("%s: positions differ (%d vs %d)", label, len(a.positions), len(b.positions))
	}
	if !vec3BitsEqual(a.normals, b.normals) {
		t.Fatalf("%s: normals differ", label)
	}
	if !vec2BitsEqual(a.uvs, b.uvs) {
		t.Fatalf("%s: uvs differ", label)
	}
	if !vec2BitsEqual(a.uv2s, b.uv2s) {
		t.Fatalf("%s: uv2s differ", label)
	}
	if !slices.Equal(a.colors, b.colors) {
		t.Fatalf("%s: colors differ", label)
	}
	if !vec4BitsEqual(a.linearColors, b.linearColors) {
		t.Fatalf("%s: linearColors differ", label)
	}
	if !vec4BitsEqual(a.tangents, b.tangents) {
		t.Fatalf("%s: tangents differ", label)
	}
	if !slices.Equal(a.joints, b.joints) {
		t.Fatalf("%s: joints differ", label)
	}
	if !vec4BitsEqual(a.weights, b.weights) {
		t.Fatalf("%s: weights differ", label)
	}
	if !customAttrsBitsEqual(a.custom, b.custom) {
		t.Fatalf("%s: custom attributes differ", label)
	}
	if !slices.Equal(a.indices, b.indices) {
		t.Fatalf("%s: indices differ (%d vs %d)", label, len(a.indices), len(b.indices))
	}
}

// TestSimplifyMeshParallelDeterminism verifies that dense meshes (above simplifyParallelMinTris)
// produce bit-identical output across worker counts 1, 2, 4, and 8, including meshes with UV seams,
// hard normals, open boundaries, MaxError bounds, custom attributes, and skinning.
func TestSimplifyMeshParallelDeterminism(t *testing.T) {
	sphere := makeParallelTestUVSphere(128, 128, 1.0)
	if len(sphere.Indices)/3 < simplifyParallelMinTris {
		t.Fatalf("sphere setup: %d tris < %d", len(sphere.Indices)/3, simplifyParallelMinTris)
	}
	plane := makeParallelTestPlane(100)       // 20,000 tris
	cube := makeParallelTestCubeWithSeams(40) // 19,200 tris

	cases := []struct {
		name string
		mesh Mesh
		opts SimplifyOptions
	}{
		{"uv_sphere_ratio_0.25", sphere, SimplifyOptions{Ratio: 0.25}},
		{"uv_sphere_max_error", sphere, SimplifyOptions{Ratio: 0.05, MaxError: 0.004}},
		{"open_plane_custom_linear", plane, SimplifyOptions{Ratio: 0.15}},
		{"cube_uv_normal_seams", cube, SimplifyOptions{Ratio: 0.1}},
	}

	workerCounts := []int{1, 2, 4, 8}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := simplifyInput{
				positions:    tc.mesh.Positions,
				normals:      tc.mesh.Normals,
				uvs:          tc.mesh.UVs,
				uv2s:         tc.mesh.UV2s,
				colors:       tc.mesh.Colors,
				linearColors: tc.mesh.LinearColors,
				tangents:     tc.mesh.Tangents,
				custom:       tc.mesh.Custom,
				indices:      tc.mesh.Indices,
			}
			ref, err := simplifyCoreWithWorkers(in, tc.opts, 1)
			if err != nil {
				t.Fatalf("workers=1: %v", err)
			}
			for _, w := range workerCounts[1:] {
				got, err := simplifyCoreWithWorkers(in, tc.opts, w)
				if err != nil {
					t.Fatalf("workers=%d: %v", w, err)
				}
				assertSimplifyOutputsEqual(t, tc.name, ref, got)
			}
		})
	}

	// Also verify end-to-end SimplifyMesh determinism across actual runtime.GOMAXPROCS values.
	t.Run("gomaxprocs_end_to_end", func(t *testing.T) {
		prev := runtime.GOMAXPROCS(0)
		defer runtime.GOMAXPROCS(prev)

		opts := SimplifyOptions{Ratio: 0.25}
		runtime.GOMAXPROCS(1)
		ref, err := SimplifyMesh(sphere, opts)
		if err != nil {
			t.Fatalf("GOMAXPROCS=1: %v", err)
		}
		refV := ref.AppendVertexData(nil)
		refI := ref.AppendIndexData(nil)

		for _, w := range []int{2, 4, 8} {
			runtime.GOMAXPROCS(w)
			got, err := SimplifyMesh(sphere, opts)
			if err != nil {
				t.Fatalf("GOMAXPROCS=%d: %v", w, err)
			}
			if !bytes.Equal(refV, got.AppendVertexData(nil)) {
				t.Fatalf("GOMAXPROCS=%d: vertex buffer differs from GOMAXPROCS=1", w)
			}
			if !bytes.Equal(refI, got.AppendIndexData(nil)) {
				t.Fatalf("GOMAXPROCS=%d: index buffer differs from GOMAXPROCS=1", w)
			}
		}
	})

	// Also verify dense SkinnedMesh determinism across worker counts.
	t.Run("skinned_dense_determinism", func(t *testing.T) {
		n := len(sphere.Positions)
		joints := make([][4]uint16, n)
		weights := make([]math3d.Vec4, n)
		colors := make([]core.Color, n)
		for i, p := range sphere.Positions {
			if p.Y >= 0 {
				joints[i] = [4]uint16{0, 1, 0, 0}
				weights[i] = math3d.Vec4{X: 0.7, Y: 0.3}
			} else {
				joints[i] = [4]uint16{2, 3, 0, 0}
				weights[i] = math3d.Vec4{X: 0.4, Y: 0.6}
			}
			colors[i] = core.Color(0x80a0c0ff)
		}
		in := simplifyInput{
			positions: sphere.Positions,
			normals:   sphere.Normals,
			uvs:       sphere.UVs,
			colors:    colors,
			joints:    joints,
			weights:   weights,
			indices:   sphere.Indices,
		}
		opts := SimplifyOptions{Ratio: 0.25}
		ref, err := simplifyCoreWithWorkers(in, opts, 1)
		if err != nil {
			t.Fatalf("skinned workers=1: %v", err)
		}
		for _, w := range []int{2, 4, 8} {
			got, err := simplifyCoreWithWorkers(in, opts, w)
			if err != nil {
				t.Fatalf("skinned workers=%d: %v", w, err)
			}
			assertSimplifyOutputsEqual(t, "skinned", ref, got)
		}
	})
}

// simplifySinglePassBaseline runs unclustered single-pass QEM decimation for quality parity testing.
func simplifySinglePassBaseline(m Mesh, opts SimplifyOptions) simplifyOutput {
	in := simplifyInput{
		positions: m.Positions,
		normals:   m.Normals,
		uvs:       m.UVs,
		indices:   m.Indices,
	}
	welder := newPositionWelder(in.positions)
	wedgeMap := make(map[wedgeKey]int32, len(in.positions))
	srcToWedge := make([]int32, len(in.positions))
	wedges := make([]simpWedge, 0, len(in.positions))
	positions := make([]vec3d, 0, len(in.positions))
	positions32 := make([]math3d.Vec3, 0, len(in.positions))
	minB := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxB := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}

	for i, p := range in.positions {
		pid := welder.find(p, positions)
		if int(pid) == len(positions) {
			pd := vec3ToD(p)
			positions = append(positions, pd)
			positions32 = append(positions32, pd.toVec3())
			minB.x, minB.y, minB.z = min(minB.x, pd.x), min(minB.y, pd.y), min(minB.z, pd.z)
			maxB.x, maxB.y, maxB.z = max(maxB.x, pd.x), max(maxB.y, pd.y), max(maxB.z, pd.z)
		}
		n := in.normals[i]
		u := in.uvs[i]
		wk := wedgeKey{
			posID: pid,
			nx:    normFloat32Bits(n.X), ny: normFloat32Bits(n.Y), nz: normFloat32Bits(n.Z),
			ux: normFloat32Bits(u.X), uy: normFloat32Bits(u.Y),
		}
		wid, ok := wedgeMap[wk]
		if !ok {
			wid = int32(len(wedges))
			wedgeMap[wk] = wid
			wedges = append(wedges, simpWedge{
				posID:  pid,
				normal: vec3ToD(n),
				uv:     [2]float64{float64(u.X), float64(u.Y)},
			})
		}
		srcToWedge[i] = wid
	}
	tris, _ := buildNonDegenerateTris(in, srcToWedge, wedges, positions, positions32, len(in.indices)/3, false, 1)
	targetTris := max(1, int(math.Round(float64(len(tris))*float64(opts.Ratio))))
	numPos := len(positions)
	state := &simplifyMeshState{
		flags:       simplifyAttrFlags{hasNormals: true, hasUVs: true},
		positions:   positions,
		positions32: positions32,
		wedges:      wedges,
		tris:        tris,
		liveTris:    len(tris),
		diagSq:      maxB.sub(minB).lenSq(),
		faceQ:       make([]symQuadric, numPos),
		faceArea:    make([]float64, numPos),
		borderQ:     make([]symQuadric, numPos),
		kinds:       make([]vtxKind, numPos),
		deadPos:     make([]bool, numPos),
		ver:         make([]uint32, numPos),
	}
	state.buildAdjacency()
	state.accumulateQuadricsAndClassify(1, true, true)
	state.strips = state.markStrips()
	state.accumulateSlides()
	h := state.populateInitialHeap(1)
	state.decimate(targetTris, h)
	return state.compactOutput(in, simplifyCustom{})
}

// TestSimplifyMeshParallelQualityParity verifies that clustered parallel decimation matches
// target triangle counts and achieves surface error comparable to the unclustered single-pass baseline.
func TestSimplifyMeshParallelQualityParity(t *testing.T) {
	sphere := makeParallelTestUVSphere(128, 128, 1.0)
	srcTris := len(sphere.Indices) / 3

	for _, ratio := range []float32{0.25, 0.1} {
		opts := SimplifyOptions{Ratio: ratio}
		par, err := SimplifyMesh(sphere, opts)
		if err != nil {
			t.Fatalf("SimplifyMesh(ratio=%v): %v", ratio, err)
		}
		base := simplifySinglePassBaseline(sphere, opts)

		wantTris := int(math.Round(float64(srcTris) * float64(ratio)))
		parTris := len(par.Indices) / 3
		baseTris := len(base.indices) / 3
		if !(math.Abs(float64(parTris-wantTris))/float64(wantTris) <= 0.01) {
			t.Errorf("ratio=%v: parallel tri count %d deviates >1%% from target %d (baseline=%d)", ratio, parTris, wantTris, baseTris)
		}

		radialStats := func(ps []math3d.Vec3) (maxErr, rmsErr float64) {
			var sumSq float64
			for _, p := range ps {
				r := math.Sqrt(float64(p.X)*float64(p.X) + float64(p.Y)*float64(p.Y) + float64(p.Z)*float64(p.Z))
				e := math.Abs(r - 1.0)
				maxErr = max(maxErr, e)
				sumSq += e * e
			}
			return maxErr, math.Sqrt(sumSq / float64(len(ps)))
		}

		parMax, parRMS := radialStats(par.Positions)
		baseMax, baseRMS := radialStats(base.positions)
		if !(parMax <= max(baseMax*2.5, 0.01)) {
			t.Errorf("ratio=%v: parallel max radial error %.6f too far above baseline %.6f", ratio, parMax, baseMax)
		}
		if !(parRMS <= max(baseRMS*2.5, 0.005)) {
			t.Errorf("ratio=%v: parallel RMS radial error %.6f too far above baseline %.6f", ratio, parRMS, baseRMS)
		}
		t.Logf("ratio=%v: tris par=%d base=%d; maxErr par=%.6f base=%.6f; rmsErr par=%.6f base=%.6f",
			ratio, parTris, baseTris, parMax, baseMax, parRMS, baseRMS)
	}
}

func assertClosedManifold(t *testing.T, label string, m Mesh) {
	t.Helper()
	posMap := make(map[posKey]int32, len(m.Positions))
	vertPos := make([]int32, len(m.Positions))
	for i, p := range m.Positions {
		pk := makePosKey(p)
		pid, ok := posMap[pk]
		if !ok {
			pid = int32(len(posMap))
			posMap[pk] = pid
		}
		vertPos[i] = pid
	}

	type edgeKey struct{ a, b int32 }
	type triKey struct{ a, b, c int32 }
	edgeCount := make(map[edgeKey]int, len(m.Indices))
	seenTris := make(map[triKey]struct{}, len(m.Indices)/3)

	for i := 0; i+2 < len(m.Indices); i += 3 {
		p0 := vertPos[m.Indices[i]]
		p1 := vertPos[m.Indices[i+1]]
		p2 := vertPos[m.Indices[i+2]]
		if p0 == p1 || p1 == p2 || p2 == p0 {
			t.Fatalf("%s: degenerate triangle %d with repeated spatial vertex (%d, %d, %d)", label, i/3, p0, p1, p2)
		}
		tk := [3]int32{p0, p1, p2}
		if tk[0] > tk[1] {
			tk[0], tk[1] = tk[1], tk[0]
		}
		if tk[1] > tk[2] {
			tk[1], tk[2] = tk[2], tk[1]
		}
		if tk[0] > tk[1] {
			tk[0], tk[1] = tk[1], tk[0]
		}
		key := triKey{tk[0], tk[1], tk[2]}
		if _, dup := seenTris[key]; dup {
			t.Fatalf("%s: duplicate triangle %v", label, key)
		}
		seenTris[key] = struct{}{}

		tri := [3]int32{p0, p1, p2}
		for k := range 3 {
			a, b := tri[k], tri[(k+1)%3]
			if a > b {
				a, b = b, a
			}
			edgeCount[edgeKey{a, b}]++
		}
	}

	for e, c := range edgeCount {
		if c != 2 {
			t.Fatalf("%s: non-manifold edge %v has incident triangle count %d (want 2)", label, e, c)
		}
	}
}

// TestSimplifyMeshParallelManifoldClosedSphere verifies that Pass 1's cross-cluster link-condition
// guard prevents non-manifold edges and duplicate triangles on dense closed manifold meshes.
func TestSimplifyMeshParallelManifoldClosedSphere(t *testing.T) {
	sphere := makeParallelTestUVSphere(128, 128, 1.0)
	for _, ratio := range []float32{0.5, 0.25, 0.05} {
		out, err := SimplifyMesh(sphere, SimplifyOptions{Ratio: ratio})
		if err != nil {
			t.Fatalf("SimplifyMesh(ratio=%v): %v", ratio, err)
		}
		assertClosedManifold(t, "uv_sphere", out)
	}
}

// TestSimplifyMeshParallelEdgeCasesAndAttributes verifies determinism and invariants for
// non-indexed dense meshes, UV2s + Tangents (with and without UVs), extreme TargetTriangles
// values, and dense meshes containing degenerate triangles where targetTris >= liveTris.
func TestSimplifyMeshParallelEdgeCasesAndAttributes(t *testing.T) {
	workerCounts := []int{1, 2, 4, 8}

	checkDet := func(t *testing.T, name string, in simplifyInput, opts SimplifyOptions) simplifyOutput {
		t.Helper()
		ref, err := simplifyCoreWithWorkers(in, opts, 1)
		if err != nil {
			t.Fatalf("%s workers=1: %v", name, err)
		}
		for _, w := range workerCounts[1:] {
			got, err := simplifyCoreWithWorkers(in, opts, w)
			if err != nil {
				t.Fatalf("%s workers=%d: %v", name, w, err)
			}
			assertSimplifyOutputsEqual(t, name, ref, got)
		}
		return ref
	}

	// 1. Non-indexed dense mesh (len(Indices) == 0).
	t.Run("non_indexed_dense", func(t *testing.T) {
		plane := makeParallelTestPlane(100) // 20,000 tris
		var nonIdx Mesh
		nonIdx.Positions = make([]math3d.Vec3, 0, len(plane.Indices))
		nonIdx.Normals = make([]math3d.Vec3, 0, len(plane.Indices))
		nonIdx.UVs = make([]math3d.Vec2, 0, len(plane.Indices))
		for _, idx := range plane.Indices {
			nonIdx.Positions = append(nonIdx.Positions, plane.Positions[idx])
			nonIdx.Normals = append(nonIdx.Normals, plane.Normals[idx])
			nonIdx.UVs = append(nonIdx.UVs, plane.UVs[idx])
		}
		in := simplifyInput{
			positions: nonIdx.Positions,
			normals:   nonIdx.Normals,
			uvs:       nonIdx.UVs,
		}
		res := checkDet(t, "non_indexed_dense", in, SimplifyOptions{Ratio: 0.2})
		if got := len(res.indices) / 3; got < 3800 || got > 4200 {
			t.Fatalf("non-indexed dense tri count = %d, want ~4000", got)
		}
	})

	// 2. Dense mesh with UV2s and Tangents (both with UVs and without UVs).
	t.Run("uv2_and_tangents_with_and_without_uvs", func(t *testing.T) {
		sphere := makeParallelTestUVSphere(128, 128, 1.0)
		n := len(sphere.Positions)
		sphere.UV2s = make([]math3d.Vec2, n)
		for i, uv := range sphere.UVs {
			sphere.UV2s[i] = math3d.Vec2{X: uv.X * 0.5, Y: 0.25 + uv.Y*0.5}
		}
		if err := sphere.GenerateTangents(); err != nil {
			t.Fatalf("GenerateTangents: %v", err)
		}

		// With UVs (tangents regenerated by SimplifyMesh).
		withUVs := simplifyInput{
			positions: sphere.Positions,
			normals:   sphere.Normals,
			uvs:       sphere.UVs,
			uv2s:      sphere.UV2s,
			tangents:  sphere.Tangents,
			indices:   sphere.Indices,
		}
		checkDet(t, "uv2_tangents_with_uvs", withUVs, SimplifyOptions{Ratio: 0.25})

		// Without UVs (tangents interpolated and renormalized, handedness W preserved).
		noUVs := simplifyInput{
			positions: sphere.Positions,
			normals:   sphere.Normals,
			uv2s:      sphere.UV2s,
			tangents:  sphere.Tangents,
			indices:   sphere.Indices,
		}
		resNoUV := checkDet(t, "uv2_tangents_without_uvs", noUVs, SimplifyOptions{Ratio: 0.25})
		if len(resNoUV.tangents) != len(resNoUV.positions) || len(resNoUV.uv2s) != len(resNoUV.positions) {
			t.Fatalf("without UVs: tangents=%d uv2s=%d positions=%d", len(resNoUV.tangents), len(resNoUV.uv2s), len(resNoUV.positions))
		}
		for i, tan := range resNoUV.tangents {
			if tan.W != 1 && tan.W != -1 {
				t.Fatalf("tangent %d handedness W=%v, want ±1", i, tan.W)
			}
		}
	})

	// 3. Explicit TargetTriangles edge cases on a dense mesh.
	t.Run("target_triangles_edge_cases", func(t *testing.T) {
		plane := makeParallelTestPlane(100) // 20,000 tris
		liveTris := len(plane.Indices) / 3
		in := simplifyInput{
			positions: plane.Positions,
			normals:   plane.Normals,
			uvs:       plane.UVs,
			indices:   plane.Indices,
		}

		// TargetTriangles: 1 (extreme decimation down to minimal border-preserving hull).
		resMin := checkDet(t, "target_1", in, SimplifyOptions{TargetTriangles: 1})
		if got := len(resMin.indices) / 3; got == 0 || got >= liveTris/10 {
			t.Fatalf("TargetTriangles=1 produced %d tris from %d", got, liveTris)
		}

		// TargetTriangles: liveTris - 1 (single-collapse edge case).
		resNear := checkDet(t, "target_live_minus_1", in, SimplifyOptions{TargetTriangles: liveTris - 1})
		if got := len(resNear.indices) / 3; got > liveTris-1 || got < liveTris-4 {
			t.Fatalf("TargetTriangles=%d produced %d tris", liveTris-1, got)
		}

		// Dense mesh with degenerate triangles where liveTris < rawTriCount and targetTris >= liveTris.
		degen := plane
		degen.Indices = append(slices.Clone(plane.Indices), 0, 0, 0, 1, 1, 2)
		inDegen := simplifyInput{
			positions: degen.Positions,
			normals:   degen.Normals,
			uvs:       degen.UVs,
			indices:   degen.Indices,
		}
		resDegen := checkDet(t, "degen_noop_target", inDegen, SimplifyOptions{TargetTriangles: liveTris + 10})
		if got := len(resDegen.indices) / 3; got != liveTris {
			t.Fatalf("degenerate strip noop: got %d tris, want %d", got, liveTris)
		}
	})
}

func collectParallelOpenBorders(positions []math3d.Vec3, indices []uint32) (map[posKey]struct{}, map[[2]posKey]struct{}) {
	type edge = [2]posKey
	canon := func(a, b posKey) edge {
		if a.x < b.x || (a.x == b.x && (a.y < b.y || (a.y == b.y && a.z < b.z))) {
			return edge{a, b}
		}
		return edge{b, a}
	}
	counts := make(map[edge]int, len(indices))
	for i := 0; i+2 < len(indices); i += 3 {
		tri := [3]posKey{
			makePosKey(positions[indices[i]]),
			makePosKey(positions[indices[i+1]]),
			makePosKey(positions[indices[i+2]]),
		}
		for k := range 3 {
			counts[canon(tri[k], tri[(k+1)%3])]++
		}
	}
	verts := make(map[posKey]struct{})
	edges := make(map[edge]struct{})
	for e, c := range counts {
		if c == 1 {
			edges[e] = struct{}{}
			verts[e[0]] = struct{}{}
			verts[e[1]] = struct{}{}
		}
	}
	return verts, edges
}

func makeParallelTestPlaneWithHole(subdiv, holeMin, holeMax int) Mesh {
	var m Mesh
	stride := subdiv + 1
	up := math3d.Vec3{Y: 1}
	for iz := 0; iz <= subdiv; iz++ {
		fz := float32(iz) / float32(subdiv)
		for ix := 0; ix <= subdiv; ix++ {
			fx := float32(ix) / float32(subdiv)
			m.Positions = append(m.Positions, math3d.Vec3{X: fx - 0.5, Z: fz - 0.5})
			m.Normals = append(m.Normals, up)
			m.UVs = append(m.UVs, math3d.Vec2{X: fx, Y: fz})
		}
	}
	for iz := 0; iz < subdiv; iz++ {
		for ix := 0; ix < subdiv; ix++ {
			if ix >= holeMin && ix < holeMax && iz >= holeMin && iz < holeMax {
				continue
			}
			tl := uint32(iz*stride + ix)
			tr := uint32(iz*stride + ix + 1)
			bl := uint32((iz+1)*stride + ix)
			br := uint32((iz+1)*stride + ix + 1)
			m.Indices = append(m.Indices, tl, bl, br, tl, br, tr)
		}
	}
	return m
}

// TestSimplifyMeshParallelLockBorder verifies that LockBorder: true keeps all open-border
// vertices and edges intact across both Pass 1 and Pass 2 of parallel clustered decimation,
// and produces bit-identical output across worker counts and GOMAXPROCS.
func TestSimplifyMeshParallelLockBorder(t *testing.T) {
	plane := makeParallelTestPlane(100)                     // 20,000 tris >= simplifyParallelMinTris
	holePlane := makeParallelTestPlaneWithHole(104, 42, 62) // 20,832 tris >= simplifyParallelMinTris
	if len(plane.Indices)/3 < simplifyParallelMinTris || len(holePlane.Indices)/3 < simplifyParallelMinTris {
		t.Fatalf("setup: dense meshes must exceed simplifyParallelMinTris=%d", simplifyParallelMinTris)
	}

	cases := []struct {
		name string
		mesh Mesh
		opts SimplifyOptions
	}{
		{"dense_plane_ratio_0.15", plane, SimplifyOptions{Ratio: 0.15, LockBorder: true}},
		{"dense_hole_ratio_0.15", holePlane, SimplifyOptions{Ratio: 0.15, LockBorder: true}},
	}

	workerCounts := []int{1, 2, 4, 8}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := simplifyInput{
				positions:    tc.mesh.Positions,
				normals:      tc.mesh.Normals,
				uvs:          tc.mesh.UVs,
				linearColors: tc.mesh.LinearColors,
				custom:       tc.mesh.Custom,
				indices:      tc.mesh.Indices,
			}
			ref, err := simplifyCoreWithWorkers(in, tc.opts, 1)
			if err != nil {
				t.Fatalf("workers=1: %v", err)
			}
			if len(ref.indices)/3 >= len(tc.mesh.Indices)/3/2 {
				t.Fatalf("expected significant interior simplification, got %d from %d", len(ref.indices)/3, len(tc.mesh.Indices)/3)
			}

			srcVerts, srcEdges := collectParallelOpenBorders(tc.mesh.Positions, tc.mesh.Indices)
			outVerts, outEdges := collectParallelOpenBorders(ref.positions, ref.indices)
			if len(outVerts) != len(srcVerts) || len(outEdges) != len(srcEdges) {
				t.Fatalf("open borders changed: verts %d->%d, edges %d->%d", len(srcVerts), len(outVerts), len(srcEdges), len(outEdges))
			}
			for v := range srcVerts {
				if _, ok := outVerts[v]; !ok {
					t.Fatalf("open-border vertex %v missing or moved", v)
				}
			}
			for e := range srcEdges {
				if _, ok := outEdges[e]; !ok {
					t.Fatalf("open-border edge %v missing or split", e)
				}
			}

			for _, w := range workerCounts[1:] {
				got, err := simplifyCoreWithWorkers(in, tc.opts, w)
				if err != nil {
					t.Fatalf("workers=%d: %v", w, err)
				}
				assertSimplifyOutputsEqual(t, tc.name, ref, got)
			}
		})
	}

	t.Run("gomaxprocs_end_to_end", func(t *testing.T) {
		prev := runtime.GOMAXPROCS(0)
		defer runtime.GOMAXPROCS(prev)

		opts := SimplifyOptions{Ratio: 0.15, LockBorder: true}
		runtime.GOMAXPROCS(1)
		ref, err := SimplifyMesh(plane, opts)
		if err != nil {
			t.Fatalf("GOMAXPROCS=1: %v", err)
		}
		refV := ref.AppendVertexData(nil)
		refI := ref.AppendIndexData(nil)

		for _, w := range []int{2, 4} {
			runtime.GOMAXPROCS(w)
			got, err := SimplifyMesh(plane, opts)
			if err != nil {
				t.Fatalf("GOMAXPROCS=%d: %v", w, err)
			}
			if !bytes.Equal(refV, got.AppendVertexData(nil)) || !bytes.Equal(refI, got.AppendIndexData(nil)) {
				t.Fatalf("GOMAXPROCS=%d output differs from GOMAXPROCS=1", w)
			}
		}
	})
}

// makeEaredBlob returns a closed body without hard edges or seams: a bumpy ball of 12*n*n triangles with two ears.
func makeEaredBlob(n int) Mesh {
	var m Mesh
	ids := make(map[[3]int]uint32)
	vertex := func(c [3]int) uint32 {
		if id, ok := ids[c]; ok {
			return id
		}
		id := uint32(len(m.Positions))
		ids[c] = id
		// Even angles along the cube's edges keep the triangles alike in size.
		at := func(i int) float64 { return math.Tan((float64(i)/float64(n) - 0.5) * math.Pi / 2) }
		d := vec3d{at(c[0]), at(c[1]), at(c[2])}
		d = d.scale(1 / math.Sqrt(d.lenSq()))
		r := 1 + 0.06*math.Sin(5*d.x)*math.Sin(4*d.y+1)*math.Sin(6*d.z+2)
		for _, side := range []float64{-0.8, 0.8} {
			r += 0.9 * math.Exp(-d.sub(vec3d{side, 0.6, 0}).lenSq()/0.03)
		}
		m.Positions = append(m.Positions, d.scale(r).toVec3())
		m.Normals = append(m.Normals, d.toVec3())
		m.UVs = append(m.UVs, math3d.Vec2{})
		return id
	}
	for axis := range 3 {
		for _, side := range []int{0, n} {
			for i := range n {
				for j := range n {
					var q [4]uint32
					for k, o := range [4][2]int{{0, 0}, {1, 0}, {1, 1}, {0, 1}} {
						var c [3]int
						c[axis], c[(axis+1)%3], c[(axis+2)%3] = side, i+o[0], j+o[1]
						q[k] = vertex(c)
					}
					if side == 0 {
						q[1], q[3] = q[3], q[1]
					}
					m.Indices = append(m.Indices, q[0], q[1], q[2], q[0], q[2], q[3])
				}
			}
		}
	}
	return m
}

// vertexDistances returns the largest and the root mean square distance of the vertices of a to the surface of b.
func vertexDistances(a, b Mesh) (worst, rms float64) {
	for _, p := range a.Positions {
		best := math.Inf(1)
		for j := 0; j+2 < len(b.Indices); j += 3 {
			best = min(best, pointTriangleDistSq(vec3ToD(p), vec3ToD(b.Positions[b.Indices[j]]), vec3ToD(b.Positions[b.Indices[j+1]]), vec3ToD(b.Positions[b.Indices[j+2]])))
		}
		worst = max(worst, best)
		rms += best
	}
	return math.Sqrt(worst), math.Sqrt(rms / float64(len(a.Positions)))
}

// TestSimplifyMeshParallelLowTargets checks that the clustered path keeps the shape of a dense mesh at targets so low that the vertices locked between its clusters outnumber the triangles asked for.
func TestSimplifyMeshParallelLowTargets(t *testing.T) {
	for _, tc := range []struct {
		n, target int
	}{{38, 200}, {38, 400}, {38, 1000}, {58, 1000}} {
		t.Run(fmt.Sprintf("%d to %d", 12*tc.n*tc.n, tc.target), func(t *testing.T) {
			src := makeEaredBlob(tc.n)
			srcTris := len(src.Indices) / 3
			if srcTris < simplifyParallelMinTris {
				t.Fatalf("setup: %d triangles stay on the single-pass path", srcTris)
			}
			in := simplifyInput{positions: src.Positions, normals: src.Normals, uvs: src.UVs, indices: src.Indices}
			opts := SimplifyOptions{TargetTriangles: tc.target}
			ref, err := simplifyCoreWithWorkers(in, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			got, err := simplifyCoreWithWorkers(in, opts, 8)
			if err != nil {
				t.Fatal(err)
			}
			assertSimplifyOutputsEqual(t, "workers=8", ref, got)
			out := Mesh{Positions: ref.positions, Normals: ref.normals, UVs: ref.uvs, Indices: ref.indices}
			if n := len(out.Indices) / 3; n > tc.target || n < tc.target-1 {
				t.Errorf("%d triangles, want %d", n, tc.target)
			}
			assertClosedManifold(t, "blob", out)
			assertConsistentWinding(t, out)
			base := simplifySinglePassBaseline(src, SimplifyOptions{Ratio: float32(tc.target) / float32(srcTris)})
			single := Mesh{Positions: base.positions, Indices: base.indices}
			worst, rms := vertexDistances(src, out)
			singleWorst, singleRMS := vertexDistances(src, single)
			t.Logf("distance of the source: max %.4f, rms %.5f; in a single pass: max %.4f, rms %.5f", worst, rms, singleWorst, singleRMS)
			if !(worst <= 2*singleWorst) || !(rms <= 1.5*singleRMS) {
				t.Errorf("the source is up to %.4f and rms %.5f away from the result, want at most twice and 1.5 times the %.4f and %.5f of a single pass", worst, rms, singleWorst, singleRMS)
			}
		})
	}
}
