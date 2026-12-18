package render3d_test

import (
	"errors"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func staticQuadXY(z, half float32) render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: -half, Z: z},
			{X: half, Y: -half, Z: z},
			{X: half, Y: half, Z: z},
			{X: -half, Y: half, Z: z},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 1, Y: 1},
			{X: 0, Y: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestStaticMegaBatchValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	validMesh := staticQuadXY(0, 1)

	if _, err := render3d.BuildStaticMegaBatch(nil, nil, []render3d.StaticBatchSource{{Mesh: validMesh}}, render3d.StaticMegaBatchOptions{}); err == nil {
		t.Fatal("expected error for nil device")
	}

	cases := []struct {
		name string
		src  render3d.StaticBatchSource
		opts render3d.StaticMegaBatchOptions
	}{
		{
			name: "invalid mesh",
			src:  render3d.StaticBatchSource{Mesh: render3d.Mesh{}},
		},
		{
			name: "palette slot out of range",
			src: render3d.StaticBatchSource{
				Mesh:         validMesh,
				MaterialSlot: render3d.MaxStaticPaletteSlots,
			},
		},
		{
			name: "non-finite cell offset",
			src:  render3d.StaticBatchSource{Mesh: validMesh},
			opts: render3d.StaticMegaBatchOptions{CellOffsetX: float32(math.NaN())},
		},
		{
			name: "pipeline out of range",
			src: render3d.StaticBatchSource{
				Mesh:     validMesh,
				Pipeline: render3d.StaticPipelineCount,
			},
		},
		{
			name: "non-finite world matrix",
			src: render3d.StaticBatchSource{
				Mesh:  validMesh,
				World: math3d.Mat4{float32(math.NaN())},
			},
		},
		{
			name: "page bytes too small",
			src:  render3d.StaticBatchSource{Mesh: validMesh},
			opts: render3d.StaticMegaBatchOptions{PageBytes: 128},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := render3d.BuildStaticMegaBatch(nil, dev, []render3d.StaticBatchSource{tc.src}, tc.opts)
			if !errors.Is(err, render3d.ErrInvalidStaticBatch) {
				t.Fatalf("got err=%v, want wrapping ErrInvalidStaticBatch", err)
			}
		})
	}

	// Empty sources succeed cleanly with zero pages and draws.
	empty, err := render3d.BuildStaticMegaBatch(nil, dev, nil, render3d.StaticMegaBatchOptions{})
	if err != nil {
		t.Fatalf("empty BuildStaticMegaBatch: %v", err)
	}
	if empty.PageCount() != 0 || empty.DrawCount() != 0 || empty.ByteSize() != 0 {
		t.Fatalf("unexpected non-empty counts on empty batch: pages=%d draws=%d bytes=%d", empty.PageCount(), empty.DrawCount(), empty.ByteSize())
	}
}

func TestStaticMaterialPaletteAndMirroredSoftwareRender(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	pal, err := render3d.NewStaticMaterialPalette(nil, dev, []render3d.StaticPaletteSlot{
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 1, Y: 0, Z: 0}, Alpha: 1, Roughness: 0.5}},
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0, Y: 0, Z: 1}, Alpha: 1, Roughness: 0.5}},
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0, Y: 1, Z: 0}, Alpha: 1, Roughness: 0.5}, CustomTag: 1.0},
	}, false)
	if err != nil {
		t.Fatalf("NewStaticMaterialPalette: %v", err)
	}
	defer func() { _ = pal.Close() }()

	// Update slot 1 in place to verify partial uniform updates.
	if err := pal.UpdateSlot(dev, 1, render3d.StaticPaletteSlot{
		Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0, Y: 1, Z: 0}, Alpha: 1, Roughness: 0.4},
	}); err != nil {
		t.Fatalf("UpdateSlot: %v", err)
	}

	// Left quad in clip space uses slot 0 (red).
	leftWorld := math3d.TRS(
		math3d.Vec3{X: -0.5, Y: 0, Z: 0.5},
		math3d.QuatIdentity(),
		math3d.Vec3{X: 0.4, Y: 0.4, Z: 1},
	)
	// Right quad uses negative X scale (determinant < 0) and slot 1 (green):
	// BuildStaticMegaBatch must flip triangle winding so CullBack still renders it!
	rightMirroredWorld := math3d.TRS(
		math3d.Vec3{X: 0.5, Y: 0, Z: 0.5},
		math3d.QuatIdentity(),
		math3d.Vec3{X: -0.4, Y: 0.4, Z: 1},
	)

	quad := staticQuadXY(0, 1.0)
	texKey := render3d.UnboundStaticTextureKey()
	batch, err := render3d.BuildStaticMegaBatch(nil, dev, []render3d.StaticBatchSource{
		{Mesh: quad, World: leftWorld, MaterialSlot: 0, Textures: texKey},
		{Mesh: quad, World: rightMirroredWorld, MaterialSlot: 1, Textures: texKey},
	}, render3d.StaticMegaBatchOptions{CellX: 64, CellZ: 64, CellOffsetX: 32, CellOffsetZ: 32})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch: %v", err)
	}
	defer func() { _ = batch.Close() }()

	// Both quads fall in the same spatial cell and share Pipeline/Textures, merging into 1 draw call on 1 page!
	if batch.PageCount() != 1 || batch.DrawCount() != 1 || batch.TotalTriangles() != 4 {
		t.Fatalf("got pages=%d draws=%d tris=%d, want 1/1/4", batch.PageCount(), batch.DrawCount(), batch.TotalTriangles())
	}

	wgsl := render3d.StaticBatchVertexInWGSL() + render3d.StaticPaletteWGSLAt(0, 0) + `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) col: vec4<f32>,
}

@vertex
fn vs_main(in: StaticBatchVertexIn) -> VSOut {
	var out: VSOut;
	let mat = static_palette_entry(in.mat_slot);
	out.pos = vec4<f32>(in.world_pos, 1.0);
	// Encode normal.z > 0.9 into blue channel if normal transform failed; here red/green prove palette + normal.
	out.col = vec4<f32>(mat.base_color.rgb * clamp(in.world_normal.z, 0.0, 1.0), mat.base_color.a);
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return in.col;
}
`
	mod, err := gpu.CompileWGSL(wgsl)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}

	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "static_mega_test",
		Layouts:       []*gpu.BindGroupLayout{pal.Layout()},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.StaticBatchVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	pass.SetPipeline(pipe)
	pal.Bind(pass, 0)
	var lastVB, lastIB *gpu.Buffer
	draws := batch.Draws()
	for i := range draws {
		if !draws[i].Draw(pass, &lastVB, &lastIB) {
			t.Fatalf("draw %d returned false", i)
		}
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	wantPixel(t, img, size/4, size/2, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	wantPixel(t, img, (3*size)/4, size/2, color.RGBA{R: 0, G: 255, B: 0, A: 255})
}

func TestStaticMegaBatchPagingAndNoSplit(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	var sources []render3d.StaticBatchSource
	quad := staticQuadXY(0, 0.5)
	unsplitTex := render3d.StaticTextureKey{T0: 7, T1: -1, T2: -1, T3: -1}
	griddedTex := render3d.StaticTextureKey{T0: 8, T1: -1, T2: -1, T3: -1}

	// Two distant NoSplit meshes sharing unsplitTex -> merged into 1 draw regardless of XZ distance.
	sources = append(sources,
		render3d.StaticBatchSource{
			Mesh:     quad,
			World:    math3d.TRS(math3d.Vec3{X: -200, Y: 2, Z: -200}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1}),
			Textures: unsplitTex,
			NoSplit:  true,
		},
		render3d.StaticBatchSource{
			Mesh:     quad,
			World:    math3d.TRS(math3d.Vec3{X: 200, Y: 2, Z: 200}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1}),
			Textures: unsplitTex,
			NoSplit:  true,
		},
	)
	// Two distant default-gridded props sharing griddedTex -> split into 2 distinct spatial cells.
	sources = append(sources,
		render3d.StaticBatchSource{
			Mesh:     quad,
			World:    math3d.TRS(math3d.Vec3{X: -200, Y: 2, Z: -200}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1}),
			Textures: griddedTex,
		},
		render3d.StaticBatchSource{
			Mesh:     quad,
			World:    math3d.TRS(math3d.Vec3{X: 200, Y: 2, Z: 200}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1}),
			Textures: griddedTex,
		},
	)
	// Add 32 distinct cells of geometry (~4.6 KiB total vertices) to force >= 2 mega-pages at PageBytes=4096.
	wallTex := render3d.StaticTextureKey{T0: 1, T1: -1, T2: -1, T3: -1}
	for c := range 32 {
		sources = append(sources, render3d.StaticBatchSource{
			Mesh:     quad,
			World:    math3d.TRS(math3d.Vec3{X: float32(c) * 40.0, Y: 0, Z: 500}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1}),
			Textures: wallTex,
		})
	}

	batch, err := render3d.BuildStaticMegaBatch(nil, dev, sources, render3d.StaticMegaBatchOptions{
		PageBytes: render3d.MinStaticMegaPageBytes,
		CellX:     32,
		CellZ:     32,
	})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch: %v", err)
	}
	if batch.PageCount() < 2 {
		t.Fatalf("expected >= 2 mega-pages at 4 KiB budget, got %d", batch.PageCount())
	}

	var unsplitDraws, griddedDraws int
	for _, d := range batch.Draws() {
		if d.Textures == unsplitTex {
			unsplitDraws++
		}
		if d.Textures == griddedTex {
			griddedDraws++
		}
	}
	if unsplitDraws != 1 {
		t.Fatalf("expected NoSplit sources to merge into 1 unsplit draw, got %d", unsplitDraws)
	}
	if griddedDraws != 2 {
		t.Fatalf("expected gridded sources to remain split across 2 spatial cells, got %d", griddedDraws)
	}

	if !batch.Valid() {
		t.Fatal("expected batch to be Valid before Close")
	}
	if err := batch.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if batch.ByteSize() != 0 {
		t.Fatalf("expected ByteSize 0 after Close, got %d", batch.ByteSize())
	}
}

func TestStaticMegaBatchFilterVisibleMultiStage(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	quad := staticQuadXY(0, 1.0)
	tex := func(id int32) render3d.StaticTextureKey {
		return render3d.StaticTextureKey{T0: id, T1: -1, T2: -1, T3: -1}
	}
	at := func(x, y, z, s float32) math3d.Mat4 {
		return math3d.TRS(math3d.Vec3{X: x, Y: y, Z: z}, math3d.QuatIdentity(), math3d.Vec3{X: s, Y: s, Z: s})
	}

	sources := []render3d.StaticBatchSource{
		// 0: Behind camera (+Z = +30) -> FrustumCulled
		{Mesh: quad, World: at(0, 0, 30, 1), Category: 0, Textures: tex(0)},
		// 1: Core hull Category 0 (unlimited) at (-80, 0, -220), large scale=4, outside center wall -> visible!
		{Mesh: quad, World: at(-80, 0, -220, 4), Category: 0, Textures: tex(1)},
		// 2: Mid-range Category 1 (max 220m) at Z = -250 -> DistanceCulled!
		{Mesh: quad, World: at(18, 0, -250, 2), Category: 1, Textures: tex(2)},
		// 3: Detail prop Category 2 (max 95m) at Z = -120 -> DistanceCulled!
		{Mesh: quad, World: at(-12, 0, -120, 1), Category: 2, Textures: tex(3)},
		// 4: Detail Category 2 WITH StaticFlagPinned (landmark) at Z = -260 -> KEPT despite > 95m and small radius!
		{Mesh: quad, World: at(22, 0, -260, 0.2), Category: 2, Flags: render3d.StaticFlagPinned, Textures: tex(4)},
		// 5: Tiny Category 0 prop (scale=0.1, radius~0.14) at Z = -120 -> subtends < 0.01 screen ratio -> ScreenSizeCulled!
		{Mesh: quad, World: at(-18, 0, -120, 0.1), Category: 0, Textures: tex(5)},
		// 6: Occluded Category 0 target directly behind a large wall occluder at Z = -40 (wall at Z = -15) -> OcclusionCulled!
		{Mesh: quad, World: at(0, 0, -40, 1.0), Category: 0, Textures: tex(6)},
		// 7: Same Z = -40 behind wall occluder, but StaticFlagSkipOcclusion (wide ground receiver) -> KEPT!
		{Mesh: quad, World: at(0, -0.5, -40, 1.0), Category: 0, Flags: render3d.StaticFlagSkipOcclusion, Pipeline: render3d.StaticPipeCustom0, Textures: tex(7)},
	}

	batch, err := render3d.BuildStaticMegaBatch(nil, dev, sources, render3d.StaticMegaBatchOptions{
		CellX: 16,
		CellZ: 16,
	})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch: %v", err)
	}
	defer func() { _ = batch.Close() }()

	eye := math3d.Vec3{X: 0, Y: 0, Z: 0}
	view := math3d.LookAt(eye, math3d.Vec3{X: 0, Y: 0, Z: -1}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	proj := math3d.Perspective(60.0*math.Pi/180.0, 1.0, 0.5, 1000.0)
	vp := proj.Mul(view)

	occ := render3d.NewOcclusionBuffer(128, 72)
	wall := render3d.NewBoxOccluder(
		math3d.AABB{Min: math3d.Vec3{X: -2.5, Y: -2.5, Z: -16}, Max: math3d.Vec3{X: 2.5, Y: 2.5, Z: -14}},
		math3d.Mat4Identity(),
	)
	occ.Rasterize(vp, wall)
	occ.BuildPyramid()

	params := render3d.StaticCullParams{
		ViewProj:            vp,
		Eye:                 eye,
		CategoryMaxDist:     []float32{0, 220, 95},
		MinScreenRatio:      0.01,
		MinScreenDist:       20.0,
		MaxScreenCullRadius: 2.0,
		Occluder:            occ,
	}

	vis := batch.FilterVisible(params, nil)
	st := vis.Stats
	if st.TotalDraws != 8 {
		t.Fatalf("TotalDraws = %d, want 8", st.TotalDraws)
	}
	if st.FrustumCulled != 1 {
		t.Fatalf("FrustumCulled = %d, want 1", st.FrustumCulled)
	}
	if st.DistanceCulled != 2 {
		t.Fatalf("DistanceCulled = %d, want 2", st.DistanceCulled)
	}
	if st.ScreenSizeCulled != 1 {
		t.Fatalf("ScreenSizeCulled = %d, want 1", st.ScreenSizeCulled)
	}
	if st.OcclusionCulled != 1 || st.OcclusionCulledTris != 2 {
		t.Fatalf("OcclusionCulled = %d (%d tris), want 1 (2 tris)", st.OcclusionCulled, st.OcclusionCulledTris)
	}
	if st.VisibleDraws != 3 {
		t.Fatalf("VisibleDraws = %d, want 3 (core hull, Pinned landmark, SkipOcclusion receiver)", st.VisibleDraws)
	}
	if len(vis.DrawsFor(render3d.StaticPipeOpaque)) != 2 || len(vis.DrawsFor(render3d.StaticPipeCustom0)) != 1 {
		t.Fatalf("unexpected pipeline bucketing: opaque=%d custom0=%d",
			len(vis.DrawsFor(render3d.StaticPipeOpaque)), len(vis.DrawsFor(render3d.StaticPipeCustom0)))
	}

	// Reusing StaticVisibleSet should not allocate on steady-state frames.
	allocs := testing.AllocsPerRun(50, func() {
		batch.FilterVisible(params, vis)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations when reusing StaticVisibleSet, got %v", allocs)
	}
}
