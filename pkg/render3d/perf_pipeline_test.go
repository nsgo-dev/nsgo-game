package render3d

import (
	"bytes"
	"context"
	"image"
	"math"
	"math/rand/v2"
	"runtime/debug"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestQueueOptimizedParityAndLODEviction(t *testing.T) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 300).Mul(
		math3d.LookAt(math3d.Vec3{Y: 6, Z: 35}, math3d.Vec3Zero(), math3d.Vec3Up()),
	)
	camPos := math3d.Vec3{Y: 6, Z: 35}

	occ := NewOcclusionBuffer(64, 36)
	occ.Clear()
	occ.Rasterize(vp, NewBoxOccluder(math3d.AABB{
		Min: math3d.Vec3{X: -4, Y: -2, Z: 15},
		Max: math3d.Vec3{X: 4, Y: 4, Z: 18},
	}, math3d.Mat4Identity()))
	occ.BuildPyramid()

	lods := []LODLevel{
		{MeshID: 100, MaxDistance: 25, Triangles: 400, Vertices: 250},
		{MeshID: 101, MaxDistance: 60, Triangles: 160, Vertices: 100},
		{MeshID: 102, Triangles: 50, Vertices: 32},
	}

	rng := rand.New(rand.NewPCG(222, 1))
	items := make([]DrawItem, 420)
	for i := range items {
		x := (rng.Float32()*2 - 1) * 40
		y := (rng.Float32()*2 - 1) * 18
		z := 12 - rng.Float32()*90
		blend := BlendOpaque
		switch i % 7 {
		case 0:
			blend = BlendAlphaBlend
		case 1:
			blend = BlendAlphaMask
		}
		var vis VisibilityRange
		if i%5 == 0 {
			vis = VisibilityRange{Begin: 0, End: 80, EndMargin: 6, Fade: VisibilityFadeDisabled}
		} else if i%5 == 1 {
			vis = VisibilityRange{Begin: 5, BeginMargin: 4, End: 95, EndMargin: 8, Fade: VisibilityFadeSelf}
		}
		var itemLODs []LODLevel
		if i%3 == 0 {
			itemLODs = lods
		}
		items[i] = DrawItem{
			ID:              uint64(i + 1),
			MeshID:          uint32(i % 19),
			MaterialID:      uint32((i * 7) % 29),
			PipelineID:      uint32(i % 4),
			Blend:           blend,
			Shadow:          ShadowOn,
			NoReceiveShadow: i%11 == 0,
			Layer:           uint32(1 << (i % 3)),
			LightMask:       uint32(i%2) * scene3d.LayerDefault,
			RenderOrder:     (i % 3) - 1,
			Transform:       math3d.Translate(math3d.Vec3{X: x, Y: y, Z: z}),
			WorldBounds:     math3d.AABB{Min: math3d.Vec3{X: x - 0.8, Y: y - 0.8, Z: z - 0.8}, Max: math3d.Vec3{X: x + 0.8, Y: y + 0.8, Z: z + 0.8}},
			ExtraCullMargin: float32(i%2) * 0.25,
			Visibility:      vis,
			Triangles:       120,
			Vertices:        80,
			LODs:            itemLODs,
		}
	}

	var qFast, qRef Queue
	qFast.LODHysteresis = 0.1
	qFast.LODCrossFade = 0.15
	qRef.LODHysteresis = 0.1
	qRef.LODCrossFade = 0.15
	qRef.OpaqueSort = DefaultOpaqueSort
	qRef.TransparentSort = DefaultTransparentSort

	// Run 3 frames: full set, subset (triggers eviction), full set again.
	frames := [][]DrawItem{items, items[100:320], items}
	for fIdx, frameItems := range frames {
		got := qFast.BuildWithOcclusion(vp, camPos, frameItems, occ)
		want := qRef.BuildWithOcclusion(vp, camPos, frameItems, occ)

		if got.Stats.TotalItems != want.Stats.TotalItems ||
			got.Stats.CulledItems != want.Stats.CulledItems ||
			got.Stats.Occluded != want.Stats.Occluded ||
			got.Stats.VisibleItems != want.Stats.VisibleItems ||
			got.Stats.OpaqueDraws != want.Stats.OpaqueDraws ||
			got.Stats.TransparentDraws != want.Stats.TransparentDraws ||
			got.Stats.InstancedBatches != want.Stats.InstancedBatches ||
			got.Stats.TotalDrawCalls != want.Stats.TotalDrawCalls ||
			got.Stats.Triangles != want.Stats.Triangles ||
			got.Stats.Vertices != want.Stats.Vertices ||
			got.Stats.MaterialSwitches != want.Stats.MaterialSwitches ||
			got.Stats.PipelineSwitches != want.Stats.PipelineSwitches {
			t.Fatalf("frame %d stats mismatch: got %+v, want %+v", fIdx, got.Stats, want.Stats)
		}
		if !slices.Equal(got.Opaque, want.Opaque) {
			t.Fatalf("frame %d opaque draws mismatch (got %d, want %d)", fIdx, len(got.Opaque), len(want.Opaque))
		}
		if !slices.Equal(got.Transparent, want.Transparent) {
			t.Fatalf("frame %d transparent draws mismatch (got %d, want %d)", fIdx, len(got.Transparent), len(want.Transparent))
		}
		if len(got.Batches) != len(want.Batches) {
			t.Fatalf("frame %d batch count mismatch: got %d, want %d", fIdx, len(got.Batches), len(want.Batches))
		}
		for bi := range got.Batches {
			gb, wb := got.Batches[bi], want.Batches[bi]
			if gb.RenderOrder != wb.RenderOrder || gb.PipelineID != wb.PipelineID || gb.MaterialID != wb.MaterialID ||
				gb.MeshID != wb.MeshID || gb.Blend != wb.Blend || gb.Triangles != wb.Triangles || gb.Vertices != wb.Vertices ||
				!slices.Equal(gb.Transforms, wb.Transforms) {
				t.Fatalf("frame %d batch %d mismatch", fIdx, bi)
			}
		}
		if len(qFast.prevLOD) != len(qFast.lodSlots) {
			t.Fatalf("frame %d prevLOD/lodSlots desync: map=%d slots=%d", fIdx, len(qFast.prevLOD), len(qFast.lodSlots))
		}
		if len(qFast.prevRangeVisible) != len(qFast.rangeSlots) {
			t.Fatalf("frame %d prevRangeVisible/rangeSlots desync: map=%d slots=%d", fIdx, len(qFast.prevRangeVisible), len(qFast.rangeSlots))
		}
	}
}

func TestClusterGridSeparableMatchesGeneral(t *testing.T) {
	view := math3d.LookAt(math3d.Vec3{X: 2, Y: 5, Z: 24}, math3d.Vec3{Y: 1}, math3d.Vec3Up())
	projs := []struct {
		name string
		proj math3d.Mat4
		near float32
		far  float32
	}{
		{"perspective", math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.25, 160), 0.25, 160},
		{"ortho", math3d.Ortho(-20, 20, -12, 12, 0.5, 120), 0.5, 120},
	}

	rng := rand.New(rand.NewPCG(222, 2))
	lights := make([]ClusterLight, 160)
	for i := range lights {
		pos := math3d.Vec3{
			X: (rng.Float32()*2 - 1) * 28,
			Y: (rng.Float32()*2 - 1) * 14,
			Z: 18 - rng.Float32()*110,
		}
		col := math3d.Vec3{X: 0.5 + rng.Float32()*0.5, Y: 0.5 + rng.Float32()*0.5, Z: 0.5 + rng.Float32()*0.5}
		switch i % 3 {
		case 0:
			lights[i] = NewPointClusterLight(pos, col, 3+rng.Float32()*4, 4+rng.Float32()*10)
		case 1:
			dir := math3d.Vec3{X: rng.Float32()*2 - 1, Y: -0.4 - rng.Float32(), Z: rng.Float32()*2 - 1}.Norm()
			lights[i] = NewSpotClusterLight(pos, dir, col, 4+rng.Float32()*5, 6+rng.Float32()*14, 0.2, 0.55)
		default:
			lights[i] = NewAreaClusterLight(pos, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, col, 3, 7+rng.Float32()*8, 2, 1.5)
		}
	}

	cfg := DefaultClusterConfig()
	cfg.MaxLightsPerCluster = 16 // also exercise truncation counts

	for _, tc := range projs {
		t.Run(tc.name, func(t *testing.T) {
			gFast, err := NewClusterGrid(cfg)
			if err != nil {
				t.Fatal(err)
			}
			gGen, err := NewClusterGrid(cfg)
			if err != nil {
				t.Fatal(err)
			}

			gotStats := gFast.AssignLights(view, tc.proj, tc.near, tc.far, lights)
			if !gFast.separable {
				t.Fatalf("%s projection expected separable=true", tc.name)
			}

			// Build general grid, then force separable=false to verify exact bit-parity.
			if !gGen.BuildFrustum(tc.proj, tc.near, tc.far) {
				t.Fatal("BuildFrustum failed")
			}
			gGen.separable = false
			wantStats := gGen.AssignLights(view, tc.proj, tc.near, tc.far, lights)

			if gotStats != wantStats {
				t.Fatalf("stats mismatch: got %+v, want %+v", gotStats, wantStats)
			}
			if !slices.Equal(gFast.Offsets(), gGen.Offsets()) {
				t.Fatal("cluster offsets mismatch")
			}
			if !slices.Equal(gFast.LightIndices(), gGen.LightIndices()) {
				t.Fatal("cluster light indices mismatch")
			}
		})
	}
}

func TestSelectFallbackLightsZeroAllocUpTo256(t *testing.T) {
	view := math3d.LookAt(math3d.Vec3{Y: 4, Z: 20}, math3d.Vec3Zero(), math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.1, 150)
	lights := make([]ClusterLight, 256)
	for i := range lights {
		lights[i] = NewPointClusterLight(
			math3d.Vec3{X: float32(i%16-8) * 1.5, Y: float32((i/16)%8 - 4), Z: -float32(i/32) * 3},
			math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
			float32(1+i%5),
			8,
		)
	}
	dst := make([]ClusterLight, 0, MaxFallbackLights)
	allocs := testing.AllocsPerRun(50, func() {
		dst = SelectFallbackLights(dst[:0], view, proj, lights, MaxFallbackLights)
	})
	if allocs != 0 {
		t.Fatalf("SelectFallbackLights allocated %v times for 256 lights, want 0", allocs)
	}
	if len(dst) != MaxFallbackLights {
		t.Fatalf("selected %d lights, want %d", len(dst), MaxFallbackLights)
	}
}

func TestMultiMeshCullFrustumAffineParity(t *testing.T) {
	vp := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.5, 120).Mul(
		math3d.LookAt(math3d.Vec3{X: 3, Y: 5, Z: 22}, math3d.Vec3Zero(), math3d.Vec3Up()),
	)
	frustum := math3d.FrustumFromMat4NO(vp)
	localBounds := math3d.AABB{
		Min: math3d.Vec3{X: -0.6, Y: -0.4, Z: -0.8},
		Max: math3d.Vec3{X: 0.9, Y: 1.1, Z: 0.5},
	}

	rng := rand.New(rand.NewPCG(222, 3))
	n := 512
	transforms := make([]math3d.Mat4, n)
	visible := make([]bool, n)
	for i := range n {
		visible[i] = i%9 != 0
		tx := (rng.Float32()*2 - 1) * 45
		ty := (rng.Float32()*2 - 1) * 20
		tz := 15 - rng.Float32()*120
		sx := (rng.Float32()*2 - 1) * 2.5
		if sx == 0 {
			sx = 1
		}
		sy := 0.5 + rng.Float32()*2
		sz := 0.5 + rng.Float32()*2
		rot := math3d.RotateY(rng.Float32() * 6.28).Mul(math3d.RotateX(rng.Float32() * 3.14))
		transforms[i] = math3d.Translate(math3d.Vec3{X: tx, Y: ty, Z: tz}).Mul(rot).Mul(math3d.Scale(math3d.Vec3{X: sx, Y: sy, Z: sz}))
	}
	// Edge cases: NaN, Inf, overflow, non-affine projective matrix.
	transforms[0][12] = float32(math.NaN())
	transforms[1][0] = float32(math.Inf(1))
	transforms[2][12] = math.MaxFloat32
	transforms[2][0] = math.MaxFloat32
	transforms[3][15] = 2.0 // non-affine

	mm := MultiMesh{Transforms: transforms, Visible: visible}
	got := mm.CullFrustum(frustum, localBounds, nil)

	// Reference using AABB.Transform directly.
	fc := newFrustumCullerFromFrustum(frustum)
	var want []int
	for i := range n {
		if !visible[i] || !mat4Finite(transforms[i]) {
			continue
		}
		wb := localBounds.Transform(transforms[i])
		if !aabbFinite(wb) {
			continue
		}
		if fc.intersectsAABB(wb) {
			want = append(want, i)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("MultiMesh.CullFrustum mismatch: got %d indices, want %d", len(got), len(want))
	}
}

func TestLightRigAndPBRDrawEncodeParity(t *testing.T) {
	rig := LightRig{
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.4}, Intensity: 0.75},
		Hemisphere: HemisphereLight{
			SkyColor:    math3d.Vec3{X: 0.5, Y: 0.7, Z: 1.0},
			GroundColor: math3d.Vec3{X: 0.2, Y: 0.15, Z: 0.1},
			Up:          math3d.Vec3{X: 0.1, Y: 1, Z: -0.2},
			Intensity:   0.6,
		},
		Directional: []DirectionalLight{
			{Direction: math3d.Vec3{X: -1, Y: -2, Z: -0.5}, Color: math3d.Vec3{X: 1, Y: 0.95, Z: 0.85}, Intensity: 3.2, LightMask: 0x3},
			{Direction: math3d.Vec3Zero(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1}, // degenerate
		},
		Point: []PointLight{
			{Position: math3d.Vec3{X: 2, Y: 3, Z: -4}, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.2}, Intensity: 5, Range: 12, LightMask: 0x5},
			{Position: math3d.Vec3{X: -1, Y: 1, Z: 2}, Color: math3d.Vec3{X: 0.2, Y: 0.8, Z: 1}, Intensity: 2, Range: 0},
		},
		Spot: []SpotLight{
			{Position: math3d.Vec3{X: 0, Y: 8, Z: 0}, Direction: math3d.Vec3{X: 0.2, Y: -1, Z: 0.1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 0.9}, Intensity: 8, Range: 20, InnerConeAngle: 0.2, OuterConeAngle: 0.6, LightMask: 0x7},
		},
		PointShadowTiles: []int32{0, -1, 2},
		SpotShadowTiles:  []int32{1, -1},
	}

	got := rig.AppendUniformData(nil)
	want := make([]byte, LightUniformSize)
	u := packLightUniforms(rig)
	u.Encode(want)
	if !bytes.Equal(got, want) {
		t.Fatal("LightRig.AppendUniformData differs from packLightUniforms().Encode()")
	}

	// Also verify zero Hemisphere intensity with explicit PointShadowTiles.
	rig.Hemisphere.Intensity = 0
	got = rig.AppendUniformData(got[:0])
	u = packLightUniforms(rig)
	u.Encode(want)
	if !bytes.Equal(got, want) {
		t.Fatal("LightRig.AppendUniformData (zero hemi + point shadow tiles) differs")
	}

	// Verify PBRDrawUniform.Encode fast paths (default UVTransform, Fade=0/1/0.5, DepthLayer=0/non-zero).
	var bufA, bufB [PBRDrawUniformSize]byte
	for _, tc := range []PBRDrawUniform{
		{Model: math3d.Mat4Identity(), NormalMatrix: math3d.Mat4Identity(), BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Fade: 1},
		{Model: math3d.Mat4Identity(), NormalMatrix: math3d.Mat4Identity(), Fade: 0, InvertDither: true, AlphaHash: true, FlatShading: true},
		{Model: math3d.Mat4Identity(), NormalMatrix: math3d.Mat4Identity(), Fade: 0.35, InvertDither: true, DepthLayer: 2, UVTransform: UVTransform{Scale: [2]float32{2, 3}, Offset: [2]float32{0.1, 0.2}}, UVRotation: 0.75},
	} {
		tc.Encode(bufA[:])
		// Re-encode with explicit identity UVTransform when zero to verify exact equality.
		if tc.UVTransform == (UVTransform{}) {
			explicit := tc
			explicit.UVTransform = UVTransform{Scale: [2]float32{1, 1}}
			explicit.Encode(bufB[:])
			if bufA != bufB {
				t.Fatal("PBRDrawUniform.Encode zero UVTransform fast path mismatch")
			}
		}
	}
}

func TestSmoothOutlineNormalsConcurrentAndParity(t *testing.T) {
	mWithNormals := makeBenchGridColoredMesh5244(24, 24).Mesh()
	mNoNormals := Mesh{
		Positions: slices.Clone(mWithNormals.Positions),
		UVs:       slices.Clone(mWithNormals.UVs),
		Indices:   slices.Clone(mWithNormals.Indices),
	}

	refWith, err := SmoothOutlineNormals(mWithNormals)
	if err != nil {
		t.Fatal(err)
	}
	refNo, err := SmoothOutlineNormals(mNoNormals)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 8 {
				if id%2 == 0 {
					got, err := SmoothOutlineNormals(mWithNormals)
					if err != nil {
						t.Errorf("with normals: %v", err)
						return
					}
					if !slices.Equal(got.Normals, refWith.Normals) {
						t.Errorf("with normals mismatch")
						return
					}
				} else {
					got, err := SmoothOutlineNormals(mNoNormals)
					if err != nil {
						t.Errorf("without normals: %v", err)
						return
					}
					if !slices.Equal(got.Normals, refNo.Normals) {
						t.Errorf("without normals mismatch")
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestUploaderStagingPoolGOGC30AndCloseDrain(t *testing.T) {
	prevGOGC := debug.SetGCPercent(30)
	defer debug.SetGCPercent(prevGOGC)

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	u := NewUploader(nil, dev, UploaderOptions{
		BytesPerFrame: 32 << 20,
		ChunkBytes:    2 << 20,
		Workers:       2,
	})

	cm := makeBenchGridColoredMesh5244(32, 32)
	mesh := cm.Mesh()
	img := makeBenchYCbCr(256, 256, image.YCbCrSubsampleRatio420)
	rawData := bytes.Repeat([]byte{0x42, 0x24, 0x11, 0x99}, 4096)

	for round := range 3 {
		var (
			gotMesh    *GPUMesh
			gotColored *GPUColoredMesh
			gotTex     *GPUTexture
			gotBuf     *gpu.Buffer
			gotRawTex  *gpu.Texture
		)
		u.QueueMesh(context.Background(), PriorityNormal,
			func(context.Context) (Mesh, error) { return mesh, nil },
			func(m *GPUMesh, err error) {
				if err != nil {
					t.Errorf("round %d mesh: %v", round, err)
				}
				gotMesh = m
			}, MeshUpload{Label: "stream.mesh"})
		u.QueueColoredMesh(context.Background(), PriorityNormal,
			func(context.Context) (ColoredMesh, error) { return cm, nil },
			func(m *GPUColoredMesh, err error) {
				if err != nil {
					t.Errorf("round %d colored mesh: %v", round, err)
				}
				gotColored = m
			}, MeshUpload{Label: "stream.colored"})
		u.QueueTexture(context.Background(), PriorityNormal,
			func(context.Context) (image.Image, error) { return img, nil },
			func(gt *GPUTexture, err error) {
				if err != nil {
					t.Errorf("round %d tex: %v", round, err)
				}
				gotTex = gt
			}, TextureUpload{SRGB: true, Mipmaps: true})
		u.QueueRawBuffer(context.Background(), PriorityNormal,
			func(context.Context) (RawBufferUpload, error) {
				return RawBufferUpload{Label: "stream.rawbuf", Usage: gpu.UsageVertex, Data: rawData}, nil
			},
			func(b *gpu.Buffer, err error) {
				if err != nil {
					t.Errorf("round %d rawbuf: %v", round, err)
				}
				gotBuf = b
			})
		u.QueueRawTexture(context.Background(), PriorityNormal,
			func(context.Context) (RawTextureUpload, error) {
				return RawTextureUpload{
					Desc: gpu.TextureDesc{
						Label:  "stream.rawtex",
						Width:  16,
						Height: 16,
						Format: gpu.FormatRGBA8Unorm,
					},
					Mips: []TextureMipData{{MipLevel: 0, Data: bytes.Repeat([]byte{0xaa}, 16*16*4)}},
				}, nil
			},
			func(tex *gpu.Texture, err error) {
				if err != nil {
					t.Errorf("round %d rawtex: %v", round, err)
				}
				gotRawTex = tex
			})

		for u.Pending() > 0 {
			u.Step()
		}
		if gotMesh == nil || gotColored == nil || gotTex == nil || gotBuf == nil || gotRawTex == nil {
			t.Fatalf("round %d missing uploaded resource", round)
		}
		_ = gotMesh.Close()
		_ = gotColored.Close()
		_ = gotTex.Close()
		_ = gotBuf.Close()
		_ = gotRawTex.Close()
	}

	u.staging.mu.Lock()
	cachedBeforeClose := u.staging.totalBytes
	u.staging.mu.Unlock()
	if cachedBeforeClose == 0 {
		t.Fatal("expected Uploader staging pool to retain reusable buffers before Close")
	}

	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	u.staging.mu.Lock()
	cachedAfterClose := u.staging.totalBytes
	u.staging.mu.Unlock()
	if cachedAfterClose != 0 {
		t.Fatalf("expected Uploader.Close to drain staging pool, got %d bytes", cachedAfterClose)
	}
}
