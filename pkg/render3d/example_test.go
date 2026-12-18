package render3d_test

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// tree returns a draw item for a 2x2x2 tree mesh centered at x, z.
func tree(id uint64, x, z float32) render3d.DrawItem {
	center := math3d.Vec3{X: x, Y: 1, Z: z}
	return render3d.DrawItem{
		ID: id, MeshID: 1, MaterialID: 1, PipelineID: 1,
		Transform:   math3d.Translate(center),
		WorldBounds: math3d.AABB{Min: center.Sub(math3d.Vec3One()), Max: center.Add(math3d.Vec3One())},
		Triangles:   500, Vertices: 300,
	}
}

// A Queue culls draw items outside the camera's frustum, groups identical meshes into instanced batches and sorts the rest, giving a plan and its stats for the frame.
func ExampleQueue() {
	eye := math3d.Vec3{Y: 2, Z: 10}
	view := math3d.LookAt(eye, math3d.Vec3Zero(), math3d.Vec3Up())
	proj := math3d.Perspective(math3d.DegToRad(60), 16.0/9, 0.1, 100)
	viewProj := proj.Mul(view)

	items := []render3d.DrawItem{tree(1, -2, 0), tree(2, 0, 0), tree(3, 2, 0), tree(4, 0, 50)} // the last is behind the camera
	var q render3d.Queue
	plan := q.Build(viewProj, eye, items)
	fmt.Println(plan.Stats.TotalItems, plan.Stats.CulledItems, plan.Stats.InstancedBatches, plan.Stats.TotalDrawCalls, plan.Stats.Triangles)
	// Output:
	// 4 1 1 1 1500
}

// SelectLOD picks a coarser mesh as an object gets farther away.
func ExampleSelectLOD() {
	levels := []render3d.LODLevel{
		{MeshID: 10, MaxDistance: 20, Triangles: 5000},
		{MeshID: 11, MaxDistance: 60, Triangles: 1200},
		{MeshID: 12, Triangles: 200},
	}
	for _, d := range []float32{5, 40, 90} {
		fmt.Println(d, levels[render3d.SelectLOD(levels, d, -1, 0, -1)].MeshID)
	}
	// Output:
	// 5 10
	// 40 11
	// 90 12
}

// CheckBudget compares a frame's stats with a device budget and lists what went over.
func ExampleCheckBudget() {
	stats := render3d.RenderStats{TotalDrawCalls: 400, Triangles: 250_000}
	for _, v := range render3d.CheckBudget(stats, render3d.Budget{MaxDrawCalls: 200, MaxTriangles: 500_000}) {
		fmt.Println(v)
	}
	// Output:
	// draw_calls: 400 exceeds budget 200
}

// An Uploader decodes an asset on a background worker and spreads its GPU writes over frames, never writing more than BytesPerFrame in one Step. Here a quad's 128-byte vertex buffer and 12-byte index buffer stream at 64 bytes per frame; a game calls Step once per frame from OnFrame.
func ExampleUploader() {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 64, Workers: 1})
	defer func() { _ = u.Close() }()

	u.QueueMesh(context.Background(), render3d.PriorityHigh, func(context.Context) (render3d.Mesh, error) {
		// Read and parse the model file here, off the engine goroutine.
		return render3d.Mesh{
			Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		}, nil
	}, func(m *render3d.GPUMesh, err error) {
		fmt.Println("ready:", m.VertexCount(), "vertices,", m.IndexCount(), "indices, error:", err)
	}, render3d.MeshUpload{Label: "quad"})

	for u.Pending() > 0 {
		stats := u.Step()
		if stats.BytesUploaded == 0 {
			time.Sleep(time.Millisecond) // still decoding
			continue
		}
		fmt.Println("frame:", stats.BytesUploaded, "bytes")
	}
	// Output:
	// frame: 64 bytes
	// frame: 64 bytes
	// ready: 4 vertices, 6 indices, error: <nil>
	// frame: 12 bytes
}

// ExampleApplyToneMap compresses linear HDR radiance with the ACES curve and encodes it to sRGB, as ToneMapPass does on the GPU; exposure 0 fades to black.
func ExampleApplyToneMap() {
	hot := math3d.Vec3{X: 4, Y: 1, Z: 0.18}
	opts := render3d.DefaultToneMapOptions()
	c := render3d.ApplyToneMap(hot, opts)
	fmt.Printf("ACES: %.3f %.3f %.3f\n", c.X, c.Y, c.Z)
	opts.Exposure = render3d.ExposureFromEV(-1)
	c = render3d.ApplyToneMap(hot, opts)
	fmt.Printf("-1 EV: %.3f %.3f %.3f\n", c.X, c.Y, c.Z)
	opts.Exposure = 0
	c = render3d.ApplyToneMap(hot, opts)
	fmt.Printf("black: %.3f %.3f %.3f\n", c.X, c.Y, c.Z)
	// Output:
	// ACES: 0.988 0.908 0.553
	// -1 EV: 0.962 0.807 0.363
	// black: 0.000 0.000 0.000
}

// ExampleExtractEmissiveClusterLights merges co-located self-emissive sign panels into one outward-offset ClusterLight and selects active emitters within a frame budget.
func ExampleExtractEmissiveClusterLights() {
	panel := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: 0.5, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	place := func(x float32) math3d.Mat4 {
		return math3d.TRS(math3d.Vec3{X: x, Y: 2, Z: 0}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1})
	}
	clusters, _ := render3d.ExtractEmissiveClusterLights([]render3d.EmissiveMeshSource{
		{Mesh: panel, World: place(1), Radiance: math3d.Vec3{X: 4, Y: 2, Z: 1}},
		{Mesh: panel, World: place(3), Radiance: math3d.Vec3{X: 4, Y: 2, Z: 1}},
	}, render3d.EmissiveClusterOptions{CellSize: 8.0, NormalOffset: 0.25})

	active := render3d.SelectBudgetedClusterLights(nil, clusters, render3d.EmissiveBudgetParams{
		Eye:       math3d.Vec3{X: 2, Y: 2, Z: 3},
		MaxLights: 4,
	})
	p := active[0].Position
	col := active[0].Color
	fmt.Printf("clusters=%d tris=%d pos=(%.2f,%.2f,%.2f) color=(%.2f,%.2f,%.2f) active=%d\n",
		len(clusters), clusters[0].TriCount, p.X, p.Y, p.Z, col.X, col.Y, col.Z, len(active))
	// Output:
	// clusters=1 tris=4 pos=(2.00,2.00,0.25) color=(1.00,0.50,0.25) active=1
}

// ExampleBuildStaticMegaBatch merges two static meshes with different palette materials into a single spatial draw range and filters visible draws against a camera frustum.
func ExampleBuildStaticMegaBatch() {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	pal, _ := render3d.NewStaticMaterialPalette(nil, dev, []render3d.StaticPaletteSlot{
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.2, Z: 0.2}, Alpha: 1, Roughness: 0.6}},
		{Material: render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.2, Y: 0.6, Z: 0.9}, Alpha: 1, Roughness: 0.3}},
	}, false)
	defer func() { _ = pal.Close() }()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: 0.5, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	place := func(x, z float32) math3d.Mat4 {
		return math3d.TRS(math3d.Vec3{X: x, Y: 1, Z: z}, math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1})
	}
	tex := render3d.UnboundStaticTextureKey()
	batch, _ := render3d.BuildStaticMegaBatch(nil, dev, []render3d.StaticBatchSource{
		{Mesh: quad, World: place(2, -5), MaterialSlot: 0, Textures: tex},
		{Mesh: quad, World: place(6, -5), MaterialSlot: 1, Textures: tex},
	}, render3d.StaticMegaBatchOptions{CellX: 32, CellZ: 32})
	defer func() { _ = batch.Close() }()

	eye := math3d.Vec3{X: 4, Y: 1, Z: 2}
	vp := math3d.Perspective(math3d.DegToRad(60), 1.0, 0.5, 100).Mul(
		math3d.LookAt(eye, math3d.Vec3{X: 4, Y: 1, Z: -5}, math3d.Vec3Up()),
	)
	vis := batch.FilterVisible(render3d.StaticCullParams{ViewProj: vp, Eye: eye}, nil)
	fmt.Printf("slots=%d pages=%d draws=%d tris=%d visible=%d\n",
		pal.SlotCount(), batch.PageCount(), batch.DrawCount(), batch.TotalTriangles(), vis.Stats.VisibleDraws)
	// Output:
	// slots=2 pages=1 draws=1 tris=4 visible=1
}

// ExampleBuildStaticDepthGrid filters static batch sources and merges depth-only geometry into spatially culled XZ cells.
func ExampleBuildStaticDepthGrid() {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0},
			{X: 2, Y: 2, Z: 0},
			{X: 0, Y: 2, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	sources := []render3d.StaticBatchSource{
		{Mesh: quad, World: math3d.Translate(math3d.Vec3{Z: -5}), Pipeline: render3d.StaticPipeOpaque, Flags: render3d.StaticFlagCastShadow},
		{Mesh: quad, World: math3d.Translate(math3d.Vec3{Z: -5}), Pipeline: render3d.StaticPipeAlphaBlend, Flags: render3d.StaticFlagCastShadow},
	}
	depthSources := render3d.FilterStaticDepthSources(sources, render3d.StaticDepthFilter{
		RequireFlags:     render3d.StaticFlagCastShadow,
		ExcludePipelines: 1 << render3d.StaticPipeAlphaBlend,
	})
	grid, _ := render3d.BuildStaticDepthGrid(nil, dev, depthSources, render3d.StaticDepthGridOptions{
		CellSize:        32,
		MinTriangleArea: 0.1,
	})
	defer func() { _ = grid.Close() }()

	eye := math3d.Vec3{X: 1, Y: 1, Z: 2}
	vp := math3d.Perspective(math3d.DegToRad(60), 1.0, 0.5, 100).Mul(
		math3d.LookAt(eye, math3d.Vec3{X: 1, Y: 1, Z: -5}, math3d.Vec3Up()),
	)
	draws, tris := grid.ForEachVisible(vp, false, func(render3d.StaticDepthCell) bool { return true })
	fmt.Printf("filtered=%d cells=%d draws=%d tris=%d\n", len(depthSources), grid.CellCount(), draws, tris)
	// Output:
	// filtered=1 cells=1 draws=1 tris=2
}

// ExampleApplyDepthLayer separates two coplanar materials sharing the exact same world-space plane in [0, 1] clip depth without shifting screen-space XY coordinates.
func ExampleApplyDepthLayer() {
	proj := math3d.Perspective(math3d.DegToRad(60), 16.0/9.0, 0.5, 500.0)
	view := math3d.LookAt(math3d.Vec3{Z: 10}, math3d.Vec3{}, math3d.Vec3Up())
	baseClip := proj.Mul(view).MulVec4(math3d.Vec4{X: 1.5, Y: -0.5, Z: 0, W: 1})
	overlayClip := render3d.ApplyDepthLayer(baseClip, proj, 1)

	sameScreenXY := overlayClip.X == baseClip.X && overlayClip.Y == baseClip.Y && overlayClip.W == baseClip.W
	overlayCloser := overlayClip.Z < baseClip.Z
	fmt.Printf("same_xy=%v overlay_closer=%v\n", sameScreenXY, overlayCloser)
	// Output:
	// same_xy=true overlay_closer=true
}

// ExampleEvaluateAnimeSurface packs gouache background and cel foreground material tracks into CustomTag slots and evaluates the dual-track surface shader on the CPU.
func ExampleEvaluateAnimeSurface() {
	env := render3d.DefaultAnimeEnv()
	wallTag := render3d.PackAnimeCustomTag(render3d.AnimeKindGouacheArch, 1.0)
	celTag := render3d.PackAnimeCustomTag(render3d.AnimeKindCelSubject, 2.0)

	wall := render3d.EvaluateAnimeSurface(render3d.AnimeSurfaceInput{
		WorldPos:           math3d.Vec3{X: 2.0, Y: 1.5, Z: -6.0},
		GeomNormal:         math3d.Vec3{Z: 1},
		ViewDir:            math3d.Vec3{Z: 1},
		Dist:               12.0,
		BaseColor:          math3d.Vec3{X: 0.52, Y: 0.56, Z: 0.64},
		Roughness:          0.65,
		CustomTag:          wallTag,
		ShadowVis:          1.0,
		AmbientOcc:         0.95,
		WorldUVFilterWidth: 0.02,
		BandFilterWidth:    0.04,
	}, env)
	cel := render3d.EvaluateAnimeSurface(render3d.AnimeSurfaceInput{
		WorldPos:           math3d.Vec3{X: 0.0, Y: 1.2, Z: -3.0},
		GeomNormal:         env.SunDir,
		ViewDir:            env.SunDir,
		Dist:               6.0,
		BaseColor:          math3d.Vec3{X: 0.88, Y: 0.22, Z: 0.18},
		Roughness:          0.15,
		CustomTag:          celTag,
		ShadowVis:          1.0,
		AmbientOcc:         1.0,
		WorldUVFilterWidth: 0.02,
		BandFilterWidth:    0.04,
	}, env)

	k0, _ := render3d.UnpackAnimeCustomTag(wallTag)
	k1, _ := render3d.UnpackAnimeCustomTag(celTag)
	fmt.Printf("wall=%s(alpha=%.0f) cel=%s(brighter_red=%v)\n", k0, wall[3], k1, cel[0] > wall[0])
	// Output:
	// wall=gouache_arch(alpha=1) cel=cel_subject(brighter_red=true)
}

// A mesh carries an application-specific per-vertex mask, such as baked dirt, in Custom under a name starting with an underscore; GenerateNormals gives each vertex it makes its source vertex's values.
func ExampleVertexAttribute() {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 1, 2},
		Custom: map[string]render3d.VertexAttribute{
			"_DIRT": {Format: render3d.VertexAttributeUnorm8, Components: 1, Data: []float32{0, 0.5, 1}},
		},
	}
	if err := m.GenerateNormals(false, 0); err != nil {
		fmt.Println(err)
		return
	}
	dirt := m.Custom["_DIRT"]
	fmt.Println(dirt.Format, dirt.Data)
	// Output: unorm8 [0 0.5 1 0 0.5 1]
}
