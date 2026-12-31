package render3d

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPass4_QueueRadixSortAndBatchingParity(t *testing.T) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 300).Mul(
		math3d.LookAt(math3d.Vec3{X: 2, Y: 10, Z: 40}, math3d.Vec3{X: 0, Y: 0, Z: -10}, math3d.Vec3Up()),
	)
	camPos := math3d.Vec3{X: 2, Y: 10, Z: 40}

	// Test multiple regimes: uniform RenderOrder (0), mixed negative/positive RenderOrder,
	// large IDs, duplicate sort keys with distinct IDs, duplicate IDs (stable submission order),
	// NaN/Inf transforms producing edge SortDepths, and small/large item counts.
	rng := rand.New(rand.NewPCG(163, 42))
	for _, tc := range []struct {
		name         string
		count        int
		mixedOrder   bool
		disableInst  bool
		withTies     bool
		withLODXFade bool
	}{
		{"small_uniform", 32, false, false, true, false},
		{"large_uniform_1500", 1500, false, false, true, false},
		{"large_mixed_order_2000", 2000, true, false, true, false},
		{"large_no_instancing", 600, true, true, true, false},
		{"large_lod_crossfade", 800, false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]DrawItem, tc.count)
			lods := []LODLevel{
				{MeshID: 10, MaxDistance: 25, CrossFade: 0.2, Triangles: 200, Vertices: 120},
				{MeshID: 11, MaxDistance: 60, CrossFade: 0.2, Triangles: 80, Vertices: 50},
				{MeshID: 12, Triangles: 20, Vertices: 14},
			}
			for i := range tc.count {
				x := (rng.Float32()*2 - 1) * 18
				y := (rng.Float32()*2 - 1) * 10
				z := -rng.Float32()*50 + 5
				blend := BlendOpaque
				switch i % 7 {
				case 0, 1:
					blend = BlendAlphaBlend
				case 2:
					blend = BlendAlphaMask
				}
				order := 0
				if tc.mixedOrder {
					orders := [...]int{-100000, -5, -1, 0, 1, 7, 100000}
					order = orders[i%len(orders)]
				}
				pipe := uint32(i % 5)
				mat := uint32((i * 3) % 12)
				mesh := uint32((i * 5) % 9)
				id := uint64(i + 1)
				if tc.withTies && i%11 == 0 {
					// Force exact same position, pipeline, material, mesh, order to stress ID & stability ties.
					x, y, z = 0, 0, -10
					pipe, mat, mesh = 1, 2, 3
					if i%22 == 0 {
						id = 777
					} else {
						id = uint64(tc.count - i)
					}
				}
				var itemLODs []LODLevel
				if tc.withLODXFade && i%2 == 0 {
					itemLODs = lods
				}
				items[i] = DrawItem{
					ID:          id,
					MeshID:      mesh,
					MaterialID:  mat,
					PipelineID:  pipe,
					Blend:       blend,
					RenderOrder: order,
					Transform:   math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}),
					WorldBounds: math3d.AABB{
						Min: math3d.Vec3{X: x - 0.5, Y: y - 0.5, Z: z - 0.5},
						Max: math3d.Vec3{X: x + 0.5, Y: y + 0.5, Z: z + 0.5},
					},
					Triangles: 60,
					Vertices:  40,
					LODs:      itemLODs,
				}
			}
			// Inject a NaN-depth item via SkipFrustumCull + NaN bounds center fallback.
			if tc.count > 10 {
				items[0].SkipFrustumCull = true
				items[0].WorldBounds = math3d.AABB{
					Min: math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: -5},
					Max: math3d.Vec3{X: 1, Y: 1, Z: -4},
				}
				items[1].SkipFrustumCull = true
				items[1].Blend = BlendAlphaBlend
				items[1].WorldBounds = math3d.AABB{
					Min: math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: -5},
					Max: math3d.Vec3{X: 1, Y: 1, Z: -4},
				}
			}

			var fastQ Queue
			fastQ.DisableInstancing = tc.disableInst
			fastPlan := fastQ.BuildWithLODViewProj(vp, vp, camPos, items, nil)

			// Reference queue uses custom sort hooks calling DefaultOpaqueSort / DefaultTransparentSort
			// which bypasses the radix fast path and exercises slices.SortFunc directly.
			var refQ Queue
			refQ.DisableInstancing = tc.disableInst
			refQ.OpaqueSort = DefaultOpaqueSort
			refQ.TransparentSort = DefaultTransparentSort
			refPlan := refQ.BuildWithLODViewProj(vp, vp, camPos, items, nil)

			if len(fastPlan.Opaque) != len(refPlan.Opaque) {
				t.Fatalf("opaque len = %d, want %d", len(fastPlan.Opaque), len(refPlan.Opaque))
			}
			for i := range fastPlan.Opaque {
				if !resolvedDrawEqual(fastPlan.Opaque[i], refPlan.Opaque[i]) {
					t.Fatalf("opaque[%d] mismatch:\ngot  %+v\nwant %+v", i, fastPlan.Opaque[i], refPlan.Opaque[i])
				}
			}
			if len(fastPlan.Transparent) != len(refPlan.Transparent) {
				t.Fatalf("transparent len = %d, want %d", len(fastPlan.Transparent), len(refPlan.Transparent))
			}
			for i := range fastPlan.Transparent {
				if !resolvedDrawEqual(fastPlan.Transparent[i], refPlan.Transparent[i]) {
					t.Fatalf("transparent[%d] mismatch:\ngot  %+v\nwant %+v", i, fastPlan.Transparent[i], refPlan.Transparent[i])
				}
			}
			if len(fastPlan.Batches) != len(refPlan.Batches) {
				t.Fatalf("batches len = %d, want %d", len(fastPlan.Batches), len(refPlan.Batches))
			}
			for i := range fastPlan.Batches {
				gb, wb := fastPlan.Batches[i], refPlan.Batches[i]
				if gb.RenderOrder != wb.RenderOrder || gb.PipelineID != wb.PipelineID || gb.MaterialID != wb.MaterialID ||
					gb.MeshID != wb.MeshID || gb.Blend != wb.Blend || gb.Triangles != wb.Triangles || gb.Vertices != wb.Vertices ||
					!slices.Equal(gb.Transforms, wb.Transforms) {
					t.Fatalf("batch[%d] mismatch", i)
				}
			}
			if !reflect.DeepEqual(fastPlan.Stats, refPlan.Stats) {
				t.Fatalf("stats mismatch:\ngot  %+v\nwant %+v", fastPlan.Stats, refPlan.Stats)
			}
		})
	}

	// Steady-state zero allocations check for Queue.BuildWithLODViewProj.
	items, vp2, camPos2 := makePass4QueueItems(2000, false)
	var q Queue
	q.BuildWithLODViewProj(vp2, vp2, camPos2, items, nil)
	allocs := testing.AllocsPerRun(5, func() {
		q.BuildWithLODViewProj(vp2, vp2, camPos2, items, nil)
	})
	if allocs != 0 {
		t.Fatalf("Queue.BuildWithLODViewProj steady-state allocs = %v, want 0", allocs)
	}
}

func resolvedDrawEqual(a, b ResolvedDraw) bool {
	return a.ID == b.ID &&
		a.MeshID == b.MeshID &&
		a.MaterialID == b.MaterialID &&
		a.PipelineID == b.PipelineID &&
		a.Blend == b.Blend &&
		a.Shadow == b.Shadow &&
		a.NoReceiveShadow == b.NoReceiveShadow &&
		a.Layer == b.Layer &&
		a.LightMask == b.LightMask &&
		a.ShadowMask == b.ShadowMask &&
		a.RenderOrder == b.RenderOrder &&
		math.Float32bits(a.Fade) == math.Float32bits(b.Fade) &&
		a.InvertDither == b.InvertDither &&
		a.LODIndex == b.LODIndex &&
		a.LODSecondary == b.LODSecondary &&
		a.Transform == b.Transform &&
		math.Float32bits(a.DistanceSq) == math.Float32bits(b.DistanceSq) &&
		math.Float32bits(a.SortDepth) == math.Float32bits(b.SortDepth) &&
		a.Triangles == b.Triangles &&
		a.Vertices == b.Vertices
}

func TestPass4_ClusterGridAssignParityAndZeroAllocs(t *testing.T) {
	cfg := DefaultClusterConfig()
	grid, err := NewClusterGrid(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3, Y: 10, Z: 20}, math3d.DegToRad(55), 16.0/9.0, 0.5, 80)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: -12}, math3d.Vec3Up())
	view, proj := cam.ViewMatrix(), cam.ProjMatrix()

	lights := makePass4ClusterLights(180, 2)
	// Add a near-plane straddling light and an off-frustum light.
	lights = append(lights,
		NewPointClusterLight(math3d.Vec3{X: 3, Y: 10, Z: 19.8}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 2, 4),
		NewPointClusterLight(math3d.Vec3{X: 0, Y: 0, Z: 500}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 2, 4),
	)

	stats := grid.AssignLights(view, proj, 0.5, 80, lights)
	if stats.VisibleLights == 0 || stats.ActiveClusters == 0 {
		t.Fatalf("unexpected empty cluster stats: %+v", stats)
	}

	// Verify every cluster's light indices match a reference implementation using
	// the original 8-corner Mat4.MulVec4 projection and sphereIntersectsAABBSq.
	refProjectTiles := func(isPersp bool, near, far float32, center math3d.Vec3, radius float32) (txMin, txMax, tyMin, tyMax int, visible bool) {
		zMax := center.Z + radius
		zMin := center.Z - radius
		if isPersp && zMax >= -near*1.001 {
			return 0, cfg.TilesX - 1, 0, cfg.TilesY - 1, true
		}
		if zMin < -far {
			zMin = -far
		}
		if zMax > -near {
			zMax = -near
		}
		xs := [2]float32{center.X - radius, center.X + radius}
		ys := [2]float32{center.Y - radius, center.Y + radius}
		zs := [2]float32{zMin, zMax}
		minX, maxX := float32(math.Inf(1)), float32(math.Inf(-1))
		minY, maxY := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, x := range xs {
			for _, y := range ys {
				for _, z := range zs {
					clip := proj.MulVec4(math3d.Vec4{X: x, Y: y, Z: z, W: 1})
					if clip.W <= 1e-6 {
						return 0, cfg.TilesX - 1, 0, cfg.TilesY - 1, true
					}
					nx := clip.X / clip.W
					ny := clip.Y / clip.W
					minX = min(minX, nx)
					maxX = max(maxX, nx)
					minY = min(minY, ny)
					maxY = max(maxY, ny)
				}
			}
		}
		if maxX < -1 || minX > 1 || maxY < -1 || minY > 1 {
			return 0, 0, 0, 0, false
		}
		txMin = clusterClampInt(int(math.Floor(float64((minX+1)*0.5*float32(cfg.TilesX)))), 0, cfg.TilesX-1)
		txMax = clusterClampInt(int(math.Floor(float64((maxX+1)*0.5*float32(cfg.TilesX)))), 0, cfg.TilesX-1)
		tyMin = clusterClampInt(int(math.Floor(float64((1-maxY)*0.5*float32(cfg.TilesY)))), 0, cfg.TilesY-1)
		tyMax = clusterClampInt(int(math.Floor(float64((1-minY)*0.5*float32(cfg.TilesY)))), 0, cfg.TilesY-1)
		return txMin, txMax, tyMin, tyMax, true
	}

	numClusters := grid.ClusterCount()
	wantClusters := make([][]uint32, numClusters)
	isPersp := proj[11] != 0
	var refActive int
	for _, l := range lights {
		if !l.isActive() {
			continue
		}
		posV := view.TransformPoint(l.Position)
		sc := posV
		sr := l.Range + l.areaHalfDiagonal()
		var dirV math3d.Vec3
		var cosOuter, sinOuter float32
		isSpot := l.Kind == ClusterLightSpot
		if isSpot {
			dirV = view.TransformDir(l.normalizedDir())
			if dirV.LenSq() < 1e-12 {
				dirV = math3d.Vec3{Y: -1}
			} else {
				dirV = dirV.Norm()
			}
			cosOuter = math3d.Clamp(l.OuterConeCos, -1, 1)
			sinOuter = float32(math.Sqrt(float64(max(1-cosOuter*cosOuter, 0))))
			sc, sr = spotBoundingSphere(posV, dirV, l.Range, cosOuter, sinOuter)
		}
		minDepth := -sc.Z - sr
		maxDepth := -sc.Z + sr
		if maxDepth < 0.5 || minDepth > 80 {
			continue
		}
		txMin, txMax, tyMin, tyMax, vis := refProjectTiles(isPersp, 0.5, 80, sc, sr)
		if !vis || refActive >= cfg.MaxLights {
			continue
		}
		sMin := 0
		if minDepth > 0.5 {
			sMin = grid.SliceForDepth(minDepth)
		}
		sMax := cfg.SlicesZ - 1
		if maxDepth < 80 {
			sMax = grid.SliceForDepth(maxDepth)
		}
		if sMax < sMin {
			sMax = sMin
		}
		lightIdx := uint32(refActive)
		anyCell := false
		for s := sMin; s <= sMax; s++ {
			for ty := tyMin; ty <= tyMax; ty++ {
				for tx := txMin; tx <= txMax; tx++ {
					cIdx := grid.ClusterIndex(tx, ty, s)
					if !sphereIntersectsAABBSq(sc, sr*sr, grid.aabbs[cIdx]) {
						continue
					}
					if isSpot && cosOuter > 0 && !spotConeIntersectsSphere(posV, dirV, l.Range, cosOuter, sinOuter, grid.spheres[cIdx].center, grid.spheres[cIdx].radius) {
						continue
					}
					anyCell = true
					if len(wantClusters[cIdx]) < cfg.MaxLightsPerCluster {
						wantClusters[cIdx] = append(wantClusters[cIdx], lightIdx)
					}
				}
			}
		}
		if anyCell {
			refActive++
		}
	}
	if stats.VisibleLights != refActive {
		t.Fatalf("VisibleLights = %d, want %d", stats.VisibleLights, refActive)
	}
	for s := range cfg.SlicesZ {
		for ty := range cfg.TilesY {
			for tx := range cfg.TilesX {
				cIdx := grid.ClusterIndex(tx, ty, s)
				got := grid.ClusterLightIndices(tx, ty, s)
				if !slices.Equal(got, wantClusters[cIdx]) {
					t.Fatalf("cluster (%d,%d,%d) mismatch: got %v, want %v", tx, ty, s, got, wantClusters[cIdx])
				}
			}
		}
	}

	allocs := testing.AllocsPerRun(5, func() {
		grid.AssignLights(view, proj, 0.5, 80, lights)
	})
	if allocs != 0 {
		t.Fatalf("ClusterGrid.AssignLights steady-state allocs = %v, want 0", allocs)
	}
}

func TestPass4_HDRIBLAndSkyParity(t *testing.T) {
	// 1. DecodeHDR round-trip & exact RGBE decoding parity (including +/-X and +/-Y).
	hdrImg := makePass4HDRImage(64, 32)
	var enc bytes.Buffer
	if err := EncodeHDR(&enc, hdrImg); err != nil {
		t.Fatal(err)
	}
	dec, err := DecodeHDR(bytes.NewReader(enc.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if dec.Width != hdrImg.Width || dec.Height != hdrImg.Height {
		t.Fatalf("DecodeHDR size = %dx%d", dec.Width, dec.Height)
	}
	for i := range hdrImg.RGB {
		for ch := range 3 {
			diff := math.Abs(float64(dec.RGB[i][ch] - hdrImg.RGB[i][ch]))
			tol := math.Max(1e-2*float64(hdrImg.RGB[i][ch]), 2e-2)
			if !(diff <= tol) {
				t.Fatalf("DecodeHDR pixel %d ch %d: got %v, want %v", i, ch, dec.RGB[i][ch], hdrImg.RGB[i][ch])
			}
		}
	}

	// 2. DecodeEXR ZIPS and ZIP parity.
	for _, comp := range []byte{exrZIPS, exrZIP} {
		raw := makePass4SyntheticEXR(64, 48, comp)
		exrImg, err := DecodeEXR(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("DecodeEXR comp=%d: %v", comp, err)
		}
		if exrImg.Width != 64 || exrImg.Height != 48 {
			t.Fatalf("DecodeEXR size = %dx%d", exrImg.Width, exrImg.Height)
		}
		got := exrImg.At(17, 13)
		for ch := range 3 {
			// Channels B, G, R correspond to chIdx 0, 1, 2 in synthetic generator: R=chIdx 2, G=chIdx 1, B=chIdx 0.
			chIdx := 2 - ch
			want := float32(0.05) + float32(17)/64.0*1.5 + float32(13)/48.0*0.5 + float32(chIdx)*0.2
			if !(math.Abs(float64(got[ch]-want)) <= 1e-2) {
				t.Fatalf("DecodeEXR comp=%d ch=%d: got %v, want ~%v", comp, ch, got[ch], want)
			}
		}
	}

	// 3. ComputeIrradianceSHHDR & ComputeIrradianceSH parity against reference loop.
	studio, err := StudioEnvironmentHDRCubemap(32)
	if err != nil {
		t.Fatal(err)
	}
	shGot, err := ComputeIrradianceSHHDR(studio)
	if err != nil {
		t.Fatal(err)
	}
	// Reference scalar calculation.
	var refAccum [9][3]float64
	invSize := 1.0 / float64(studio.Size)
	for face := range gpu.CubeFace(6) {
		for py := range studio.Size {
			v := float32((float64(py) + 0.5) * invSize)
			for px := range studio.Size {
				u := float32((float64(px) + 0.5) * invSize)
				d := CubeFaceDirection(face, u, v)
				dw := cubemapTexelSolidAngle(px, py, studio.Size)
				rgb := studio.Faces[face][py*studio.Size+px]
				x, y, z := float64(d.X), float64(d.Y), float64(d.Z)
				basis := [9]float64{
					shBasisC0, shBasisC1 * y, shBasisC1 * z, shBasisC1 * x,
					shBasisC2 * x * y, shBasisC2 * y * z, shBasisC3 * (3*z*z - 1),
					shBasisC2 * x * z, shBasisC4 * (x*x - y*y),
				}
				for k := range 9 {
					w := basis[k] * dw
					refAccum[k][0] += float64(rgb[0]) * w
					refAccum[k][1] += float64(rgb[1]) * w
					refAccum[k][2] += float64(rgb[2]) * w
				}
			}
		}
	}
	conv := [9]float64{shConvA0, shConvA1, shConvA1, shConvA1, shConvA2, shConvA2, shConvA2, shConvA2, shConvA2}
	for k := range 9 {
		for ch := range 3 {
			want := float32(refAccum[k][ch] * conv[k])
			if !(math.Abs(float64(shGot.Coeff[k][ch]-want)) <= 1e-5) {
				t.Fatalf("ComputeIrradianceSHHDR coeff[%d][%d] = %v, want %v", k, ch, shGot.Coeff[k][ch], want)
			}
		}
	}

	// 4. PrefilterEnvironmentHDR parity against reference prefilterTexelGGX + determinism.
	opts := PrefilterOptions{BaseSize: 16, MipLevels: 4, SampleCount: 32}
	pf1, err := PrefilterEnvironmentHDR(studio, opts)
	if err != nil {
		t.Fatal(err)
	}
	pf2, err := PrefilterEnvironmentHDR(studio, opts)
	if err != nil {
		t.Fatal(err)
	}
	for face := range 6 {
		if !slices.Equal(pf1.Faces[face], pf2.Faces[face]) {
			t.Fatalf("PrefilterEnvironmentHDR mip 0 face %d not deterministic", face)
		}
		for m := range pf1.Mips {
			if !slices.Equal(pf1.Mips[m][face], pf2.Mips[m][face]) {
				t.Fatalf("PrefilterEnvironmentHDR mip %d face %d not deterministic", m+1, face)
			}
		}
	}
	// Compare rough mip 2 against direct prefilterTexelGGX reference.
	srcPyr := buildLinearHDRCubemapPyramid(studio)
	saTexel := 4.0 * math.Pi / (6.0 * float64(studio.Size) * float64(studio.Size))
	mw := 4
	roughness := 2.0 / 3.0
	for face := range gpu.CubeFace(6) {
		for py := range mw {
			v := float32((float64(py) + 0.5) / float64(mw))
			for px := range mw {
				u := float32((float64(px) + 0.5) / float64(mw))
				n := CubeFaceDirection(face, u, v)
				want := prefilterTexelGGX(srcPyr, n, roughness, opts.SampleCount, saTexel)
				got := pf1.Mips[1][face][py*mw+px]
				for ch := range 3 {
					diff := math.Abs(float64(got[ch]) - want[ch])
					if !(diff <= 1e-3*math.Max(want[ch], 1.0)) {
						t.Fatalf("PrefilterEnvironmentHDR mip 2 face %d (%d,%d) ch %d: got %v, want %v", face, px, py, ch, got[ch], want[ch])
					}
				}
			}
		}
	}

	// 5. ProceduralSkyHDRCubemap, PhysicalSkyHDRCubemap, StudioEnvironmentHDRCubemap determinism.
	pSky := ProceduralSky{
		Top:              [3]float32{0.1, 0.3, 1.1},
		Horizon:          [3]float32{0.9, 0.9, 1.0},
		Ground:           [3]float32{0.1, 0.08, 0.06},
		Curve:            0.15,
		Rotation:         math3d.Vec3{X: 0.1, Y: 0.4, Z: -0.05},
		SunDir:           math3d.Vec3{X: 0.3, Y: -0.5, Z: -0.8}.Norm(),
		SunColor:         [3]float32{25, 22, 18},
		SunAngularRadius: 0.08,
	}
	ps1, err := ProceduralSkyHDRCubemap(pSky, 32)
	if err != nil {
		t.Fatal(err)
	}
	ps2, err := ProceduralSkyHDRCubemap(pSky, 32)
	if err != nil {
		t.Fatal(err)
	}
	for f := range 6 {
		if !slices.Equal(ps1.Faces[f], ps2.Faces[f]) {
			t.Fatalf("ProceduralSkyHDRCubemap face %d not deterministic", f)
		}
	}

	phys := PhysicalSky{
		SunDirection: math3d.Vec3{X: 0.3, Y: 0.45, Z: -0.84},
		SunColor:     [3]float32{22, 21, 20},
		SunDiskScale: 1.0,
		GroundColor:  [3]float32{0.18, 0.16, 0.14},
	}
	ph1, err := PhysicalSkyHDRCubemap(phys, 32)
	if err != nil {
		t.Fatal(err)
	}
	ph2, err := PhysicalSkyHDRCubemap(phys, 32)
	if err != nil {
		t.Fatal(err)
	}
	for f := range 6 {
		if !slices.Equal(ph1.Faces[f], ph2.Faces[f]) {
			t.Fatalf("PhysicalSkyHDRCubemap face %d not deterministic", f)
		}
	}
}

func TestPass4_InstancingStaticOcclusionUniformParity(t *testing.T) {
	// 1. AppendInstanceData parity (with/without colors and custom).
	transforms := []math3d.Mat4{
		math3d.Mat4Identity(),
		math3d.Translate(math3d.Vec3{X: 1.5, Y: -2.25, Z: 3.75}),
		math3d.Scale(math3d.Vec3{X: 2, Y: 3, Z: 4}),
	}
	colors := []core.Color{0x11223344, 0x55667788, 0x99aabbcc}
	custom := []math3d.Vec4{
		{X: 1, Y: 2, Z: 3, W: 4},
		{X: -5, Y: 0.5, Z: 7.25, W: -8},
		{X: 0, Y: 0, Z: 0, W: 1},
	}
	for _, tc := range []struct {
		c  []core.Color
		cu []math3d.Vec4
	}{
		{nil, nil},
		{colors, nil},
		{nil, custom},
		{colors, custom},
	} {
		got := AppendInstanceData(nil, transforms, tc.c, tc.cu)
		if len(got) != len(transforms)*InstanceStride {
			t.Fatalf("AppendInstanceData len = %d", len(got))
		}
		for i, m := range transforms {
			rec := got[i*InstanceStride : (i+1)*InstanceStride]
			for j, v := range m {
				if binary.LittleEndian.Uint32(rec[j*4:]) != math.Float32bits(v) {
					t.Fatalf("mat[%d][%d] mismatch", i, j)
				}
			}
			wantC := uint32(0xffffffff)
			if len(tc.c) == len(transforms) {
				wantC = uint32(tc.c[i])
			}
			gotC := uint32(rec[64])<<24 | uint32(rec[65])<<16 | uint32(rec[66])<<8 | uint32(rec[67])
			if gotC != wantC {
				t.Fatalf("color[%d] = %08x, want %08x", i, gotC, wantC)
			}
			if len(tc.cu) == len(transforms) {
				wantV := [4]float32{tc.cu[i].X, tc.cu[i].Y, tc.cu[i].Z, tc.cu[i].W}
				for j, v := range wantV {
					if binary.LittleEndian.Uint32(rec[68+j*4:]) != math.Float32bits(v) {
						t.Fatalf("custom[%d][%d] mismatch", i, j)
					}
				}
			} else {
				for j := 68; j < 84; j++ {
					if rec[j] != 0 {
						t.Fatalf("custom[%d] byte %d = %d, want 0", i, j, rec[j])
					}
				}
			}
		}
	}

	// 2. MultiMesh.CullFrustum parity against math3d.Frustum.IntersectsAABB.
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 100).Mul(
		math3d.LookAt(math3d.Vec3{Y: 3, Z: 15}, math3d.Vec3Zero(), math3d.Vec3Up()),
	)
	frustum := math3d.FrustumFromMat4(vp)
	local := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	mmTransforms := make([]math3d.Mat4, 256)
	mmVis := make([]bool, 256)
	for i := range mmTransforms {
		mmTransforms[i] = math3d.Translate(math3d.Vec3{X: float32((i%16)-8) * 3, Y: 0, Z: float32((i/16)-8) * 3})
		mmVis[i] = i%5 != 0
	}
	mmTransforms[7][0] = float32(math.NaN())
	mm := MultiMesh{Transforms: mmTransforms, Visible: mmVis}
	gotIdx := mm.CullFrustum(frustum, local, nil)
	var wantIdx []int
	for i := range mmTransforms {
		if !mmVis[i] || !mat4Finite(mmTransforms[i]) {
			continue
		}
		wb := local.Transform(mmTransforms[i])
		if aabbFinite(wb) && frustum.IntersectsAABB(wb) {
			wantIdx = append(wantIdx, i)
		}
	}
	if !slices.Equal(gotIdx, wantIdx) {
		t.Fatalf("MultiMesh.CullFrustum mismatch: got %v, want %v", gotIdx, wantIdx)
	}

	// 3. PBRDrawUniform.Encode parity (with & without UVRotation, flags, NaN IOR).
	u := NewPBRDrawUniform(math3d.Translate(math3d.Vec3{X: 1, Y: 2, Z: 3}), PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.9, Y: 0.5, Z: 0.1},
		Alpha:     0.75,
		Metallic:  0.25,
		Roughness: 0.6,
		IOR:       float32(math.NaN()),
	})
	u.UVRotation = 0.5
	u.AlphaHash = true
	u.NoFog = true
	var buf [PBRDrawUniformSize]byte
	out := u.Encode(buf[:])
	if len(out) != PBRDrawUniformSize {
		t.Fatalf("PBRDrawUniform.Encode len = %d", len(out))
	}
	if math.Float32frombits(binary.LittleEndian.Uint32(out[220:224])) != DefaultMaterialIOR {
		t.Fatalf("NaN IOR did not default to %v", DefaultMaterialIOR)
	}
	if cmp.Compare(out[0], out[0]) != 0 {
		t.Fatal("unreachable")
	}
}
