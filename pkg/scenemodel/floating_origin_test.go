package scenemodel_test

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type testVoxelGridFO struct {
	size   float32
	blocks map[[3]int]bool
}

func (g *testVoxelGridFO) VoxelSize() float32 { return g.size }
func (g *testVoxelGridFO) IsSolid(x, y, z int) bool {
	return g.blocks[[3]int{x, y, z}]
}

func renderSceneToRGBA(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera, rig render3d.LightRig) *image.RGBA {
	t.Helper()
	if _, err := r.Prepare(cam, rig); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x6ea0d4),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	out := image.NewRGBA(sr.Image().Bounds())
	copy(out.Pix, sr.Image().Pix)
	return out
}

func TestRendererFloatingOriginAccessorsAndGuards(t *testing.T) {
	var nilR *scenemodel.Renderer
	nilR.SetFloatingOrigin(world3d.NewFloatingOrigin(512))
	if nilR.FloatingOrigin() != nil {
		t.Fatalf("nil renderer FloatingOrigin = %v, want nil", nilR.FloatingOrigin())
	}
	nilR.ShiftOrigin(math3d.Vec3{X: 10, Y: 20, Z: 30})
	nilR.RebaseOrigin(nil, math3d.Vec3{X: 10, Y: 20, Z: 30})

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)

	world := scene3d.NewScene()
	node := scene3d.NewNode("box")
	node.SetPosition(math3d.Vec3{X: 100_005, Y: 6, Z: -99_993})
	_ = world.Add(node)

	grid, err := render3d.NewLightProbeGrid(math3d.AABB{
		Min: math3d.Vec3{X: 100_000, Y: 0, Z: -100_000},
		Max: math3d.Vec3{X: 100_010, Y: 10, Z: -99_990},
	}, 2, 2, 2)
	if err != nil {
		t.Fatalf("NewLightProbeGrid: %v", err)
	}
	for i := range grid.Probes {
		grid.Probes[i].Coeff[0] = [3]float32{float32(i + 1), 0.5, 0.25}
	}

	built := &scenemodel.Built{
		LightProbeGrids: []*scenemodel.LightProbeGrid{{
			Node:   node,
			Object: "lpg",
			Grid:   grid,
		}},
	}
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:       "fo-guards",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	fo := world3d.NewFloatingOrigin(512)
	r.SetFloatingOrigin(fo)
	if r.FloatingOrigin() != fo {
		t.Fatalf("FloatingOrigin() = %p, want %p", r.FloatingOrigin(), fo)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	for _, d := range []math3d.Vec3{
		{},
		{X: nan},
		{Y: inf},
		{Z: ninf},
	} {
		r.RebaseOrigin(world, d)
		if node.Local.Pos != (math3d.Vec3{X: 100_005, Y: 6, Z: -99_993}) {
			t.Fatalf("delta %v mutated node pos to %v", d, node.Local.Pos)
		}
		if grid.Bounds.Min != (math3d.Vec3{X: 100_000, Y: 0, Z: -100_000}) || grid.Bounds.Max != (math3d.Vec3{X: 100_010, Y: 10, Z: -99_990}) {
			t.Fatalf("delta %v mutated LightProbeGrid bounds to %+v", d, grid.Bounds)
		}
	}

	// Valid RebaseOrigin shifts both scene node and LightProbeGrid bounds back to
	// near (0, 0, 0) so SampleLightProbes produces identical irradiance.
	sampleBefore := math3d.Vec3{X: 100_003.5, Y: 4.0, Z: -99_993.75}
	beforeSH, ok := built.SampleLightProbes(sampleBefore)
	if !ok {
		t.Fatalf("expected SampleLightProbes hit before shift")
	}
	shift := math3d.Vec3{X: -100_000, Y: 0, Z: 100_000}
	r.RebaseOrigin(world, shift)
	if node.Local.Pos != (math3d.Vec3{X: 5, Y: 6, Z: 7}) {
		t.Fatalf("shifted node pos = %v, want (5, 6, 7)", node.Local.Pos)
	}
	afterSH, ok := built.SampleLightProbes(sampleBefore.Add(shift))
	if !ok {
		t.Fatalf("expected SampleLightProbes hit after shift")
	}
	if math.Abs(float64(beforeSH.Coeff[0][0]-afterSH.Coeff[0][0])) > 1e-4 {
		t.Fatalf("SampleLightProbes drifted across shift: before=%v after=%v", beforeSH.Coeff[0], afterSH.Coeff[0])
	}

	r.SetFloatingOrigin(nil)
	if r.FloatingOrigin() != nil {
		t.Fatalf("SetFloatingOrigin(nil) did not clear origin")
	}
}

func TestRendererFloatingOriginTerrainPixelExactAndZeroRebuilds(t *testing.T) {
	const w, h = 128, 96
	fsys, _, sceneYAML := buildFourLayerAlpineTerrainFS(t)
	doc, err := sceneformat.Parse(sceneYAML)
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}

	sunDir := math3d.Vec3{X: -0.60, Y: -0.82, Z: -0.35}.Norm()
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.22, Y: 0.25, Z: 0.30}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: sunDir, Color: math3d.Vec3{X: 1.0, Y: 0.96, Z: 0.88}, Intensity: 2.8},
			{Direction: math3d.Vec3{X: 0.5, Y: -0.7, Z: 0.5}.Norm(), Color: math3d.Vec3{X: 0.55, Y: 0.65, Z: 0.80}, Intensity: 0.45},
		},
	}

	// 1. Render baseline reference at origin (0, 0, 0).
	refCam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0.5, Y: 10.5, Z: 16.5},
		math3d.DegToRad(44),
		float32(w)/float32(h),
		0.2,
		80,
	)
	refCam.LookAt(math3d.Vec3{X: 0, Y: 2.0, Z: -1.5}, math3d.Vec3Up())

	refWorld := scene3d.NewScene()
	refBuilt, err := scenemodel.Build(doc, refWorld.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build ref: %v", err)
	}
	srRef := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(srRef.Close)
	rRef, err := scenemodel.NewRenderer(nil, srRef.Device(), refBuilt, scenemodel.RendererOptions{
		Label:       "fo-ref",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer ref: %v", err)
	}
	t.Cleanup(func() { _ = rRef.Close() })
	rRef.SetViewport(w, h)
	refImg := renderSceneToRGBA(t, srRef, rRef, refCam, rig)

	// 2. Build a second identical scene placed far away at (+100_000, 0, -100_000),
	// warm TerrainLOD chunks, then rebase in two cumulative steps back to (0, 0, 0)
	// via world3d.FloatingOrigin + Renderer.RebaseOrigin + Camera.ShiftOrigin.
	farWorld := scene3d.NewScene()
	farBuilt, err := scenemodel.Build(doc, farWorld.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build far: %v", err)
	}
	const farX float32 = 100_000
	const farZ float32 = -100_000
	farOffset := math3d.Vec3{X: farX, Y: 0, Z: farZ}
	farWorld.ShiftOrigin(farOffset)

	farCam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0.5, Y: 10.5, Z: 16.5}.Add(farOffset),
		math3d.DegToRad(44),
		float32(w)/float32(h),
		0.2,
		80,
	)
	farCam.LookAt(math3d.Vec3{X: 0, Y: 2.0, Z: -1.5}.Add(farOffset), math3d.Vec3Up())

	fo := world3d.NewFloatingOrigin(512)
	srFar := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(srFar.Close)
	rFar, err := scenemodel.NewRenderer(nil, srFar.Device(), farBuilt, scenemodel.RendererOptions{
		Label:       "fo-far",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer far: %v", err)
	}
	t.Cleanup(func() { _ = rFar.Close() })
	rFar.SetViewport(w, h)
	rFar.SetFloatingOrigin(fo)

	// Warm initial frame at far world coordinates (populates TerrainLOD cache).
	_ = renderSceneToRGBA(t, srFar, rFar, farCam, rig)
	lod := farBuilt.Terrains["ground"].LOD
	if lod.Stats().VisibleChunks == 0 {
		t.Fatalf("expected visible terrain chunks before rebase")
	}

	// Cumulative two-step rebase totalling (-100_000, 0, +100_000).
	steps := []math3d.Vec3{
		{X: 60_000, Y: 15, Z: -40_000},
		{X: 40_000, Y: -15, Z: -60_000},
	}
	for i, move := range steps {
		rebased, shift := fo.Update(move)
		if !rebased {
			t.Fatalf("step %d: expected FloatingOrigin.Update(%v) to rebase", i, move)
		}
		rFar.RebaseOrigin(farWorld, shift)
		farCam.ShiftOrigin(shift)
	}

	if fo.Origin != (world3d.WorldPos64{X: float64(farX), Y: 0, Z: float64(farZ)}) {
		t.Fatalf("fo.Origin = %+v, want (%v, 0, %v)", fo.Origin, farX, farZ)
	}

	rebasedImg := renderSceneToRGBA(t, srFar, rFar, farCam, rig)

	// TerrainLOD must NOT rebuild chunk meshes across floating-origin rebasing.
	if rebuilt := lod.Stats().RebuiltChunks; rebuilt != 0 {
		t.Fatalf("TerrainLOD rebuilt %d chunks across rebase, want 0", rebuilt)
	}

	// Pixel-for-pixel comparison against the (0, 0, 0) reference render.
	maxChannelDiff := 0
	diffPixels := 0
	for y := range h {
		for x := range w {
			a := refImg.RGBAAt(x, y)
			b := rebasedImg.RGBAAt(x, y)
			dr := absInt(int(a.R) - int(b.R))
			dg := absInt(int(a.G) - int(b.G))
			db := absInt(int(a.B) - int(b.B))
			da := absInt(int(a.A) - int(b.A))
			m := max(max(dr, dg), max(db, da))
			if m > maxChannelDiff {
				maxChannelDiff = m
			}
			if m > 0 {
				diffPixels++
			}
		}
	}
	if maxChannelDiff > 1 || diffPixels > 4 {
		t.Fatalf("rebased render diverged from origin reference: maxChannelDiff=%d diffPixels=%d/%d", maxChannelDiff, diffPixels, w*h)
	}
}

// TestFloatingOriginEndToEndIntegration exercises all four subsystems together:
// scene3d.Scene + physics3d.World (sleeping rigid-body stack, static/kinematic
// bodies, world-anchored joint, heightfield/trimesh/voxel colliders) +
// scenemodel.Renderer (TerrainLOD + LightProbeGrid) + sceneformat.Streamer
// (previously-committed and newly-streamed partition cells) across a
// (100_000, 0, -100_000) rebase and multi-step cumulative shifts.
func TestFloatingOriginEndToEndIntegration(t *testing.T) {
	const baseX float32 = 100_000
	const baseZ float32 = -100_000
	baseOffset := math3d.Vec3{X: baseX, Y: 0, Z: baseZ}

	fo := world3d.NewFloatingOrigin(512)

	// 1. Scene graph + TerrainLOD via scenemodel.Renderer.
	const w, h = 96, 64
	fsys, hm, sceneYAML := buildFourLayerAlpineTerrainFS(t)
	doc, err := sceneformat.Parse(sceneYAML)
	if err != nil {
		t.Fatalf("Parse terrain scene: %v", err)
	}
	scene := scene3d.NewScene()
	built, err := scenemodel.Build(doc, scene.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	// Place terrain scene at (+100_000, 0, -100_000) world coordinates.
	scene.ShiftOrigin(baseOffset)

	bvh := scene3d.NewBVH()
	monolithNode := built.Objects["monolith"]
	if monolithNode == nil {
		t.Fatalf("expected monolith node in built scene")
	}
	monolithAABB := math3d.AABB{
		Min: math3d.Vec3{X: -0.75, Y: -2.2, Z: -0.75},
		Max: math3d.Vec3{X: 0.75, Y: 2.2, Z: 0.75},
	}.Transform(monolithNode.WorldMatrix())
	monolithHandle := bvh.Insert(1, monolithAABB, monolithNode)

	cam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0.5, Y: 10.5, Z: 16.5}.Add(baseOffset),
		math3d.DegToRad(44),
		float32(w)/float32(h),
		0.2,
		80,
	)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2.0, Z: -1.5}.Add(baseOffset), math3d.Vec3Up())

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:       "fo-e2e",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	r.SetFloatingOrigin(fo)

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.3}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: -0.6, Y: -0.8, Z: -0.35}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.95, Z: 0.9}, Intensity: 2.5},
		},
	}
	_ = renderSceneToRGBA(t, sr, r, cam, rig)

	// 2. Physics world with sleeping dynamic stack, static/kinematic bodies,
	// world-anchored joint, heightfield, trimesh, and voxel colliders at (+100_000, 0, -100_000).
	pw := physics3d.NewWorld()
	pw.Gravity = physics3d.Vec3{Y: -9.81}

	floor := pw.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{X: baseX, Y: -0.5, Z: baseZ},
	))
	kin := pw.AddBody(physics3d.Body{
		Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 0.5, Z: 1}}),
		Pos:       physics3d.Vec3{X: baseX + 15, Y: 0.5, Z: baseZ},
		Rot:       physics3d.QuatIdentity(),
		Kinematic: true,
		Mass:      5,
	})
	stack := make([]*physics3d.Body, 3)
	for i := range stack {
		stack[i] = pw.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: baseX, Y: 0.5 + float32(i)*1.0, Z: baseZ},
			1,
		))
	}
	pendulum := pw.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}),
		physics3d.Vec3{X: baseX - 15, Y: 3, Z: baseZ},
		1,
	))
	dj := physics3d.NewDistanceJoint(nil, pendulum, physics3d.Vec3{X: baseX - 15, Y: 5, Z: baseZ}, physics3d.Vec3{}, 2, 2)
	pw.AddJoint(dj)

	hf := hm.Collider()
	hf.Origin = physics3d.Vec3{X: baseX + 40, Y: 0, Z: baseZ}
	pw.AddHeightfield(hf)

	tm := physics3d.NewTriMeshCollider([]physics3d.Vec3{
		{X: baseX - 40, Y: 0, Z: baseZ - 5},
		{X: baseX - 40, Y: 0, Z: baseZ + 5},
		{X: baseX - 30, Y: 0, Z: baseZ + 5},
		{X: baseX - 30, Y: 0, Z: baseZ - 5},
	}, []uint32{0, 1, 2, 0, 2, 3})
	pw.AddTriMesh(tm)

	vc := physics3d.NewVoxelCollider(&testVoxelGridFO{
		size:   1,
		blocks: map[[3]int]bool{{0, 0, 0}: true},
	})
	vc.Origin = physics3d.Vec3{X: baseX + 80, Y: 0, Z: baseZ}
	pw.AddVoxelCollider(vc)

	dt := time.Second / 60
	for step := range 240 {
		pw.Step(dt)
		allAsleep := true
		for _, b := range stack {
			if !b.Sleeping {
				allAsleep = false
				break
			}
		}
		if allAsleep && step >= 60 {
			break
		}
	}
	for i, b := range stack {
		if !b.Sleeping {
			t.Fatalf("stack box %d failed to sleep before rebase", i)
		}
	}
	preStackPos := make([]physics3d.Vec3, len(stack))
	for i, b := range stack {
		preStackPos[i] = b.Pos
	}

	// 3. Partitioned sceneformat.Streamer with FloatingOrigin.
	partDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "E2EWorld",
		Partition: &sceneformat.Partition{
			CellSize:     64,
			LoadRadius:   1,
			UnloadRadius: 2,
			Plane:        sceneformat.PartitionPlaneXZ,
		},
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{
					ID:           "always_monument",
					AlwaysLoaded: true,
					X:            baseX + 5,
					Y:            2,
					PosZ:         baseZ - 5,
				},
				{
					ID:   "near_cell_prop",
					X:    baseX + 12,
					Y:    3,
					PosZ: baseZ + 8,
				},
				{
					ID:   "later_cell_prop",
					X:    baseX + 320,
					Y:    4,
					PosZ: baseZ - 16,
				},
			},
		}},
	}
	partRes, err := sceneformat.PartitionScene(partDoc, sceneformat.PartitionOptions{Source: "e2e.scene.yaml"})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	streamer, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:         partRes,
		FloatingOrigin: fo,
	})
	if err != nil {
		t.Fatalf("NewStreamer: %v", err)
	}
	t.Cleanup(streamer.Close)

	// Stream the near cell BEFORE rebasing (player at world (100_000, 0, -100_000)).
	streamer.Update([]sceneformat.StreamingSource{{X: float64(baseX), Z: float64(baseZ), Wait: true}})
	if streamer.Scene().Objects["near_cell_prop"] == nil {
		t.Fatalf("expected near_cell_prop to load before rebase")
	}

	// 4. Perform coordinated rebase by (-100_000, 0, +100_000) via FloatingOrigin.Update.
	rebased, shift := fo.Update(baseOffset)
	if !rebased {
		t.Fatalf("expected FloatingOrigin.Update(%v) to trigger rebase", baseOffset)
	}
	pShift := physics3d.Vec3{X: shift.X, Y: shift.Y, Z: shift.Z}
	r.RebaseOrigin(scene, shift)
	bvh.ShiftOrigin(shift)
	cam.ShiftOrigin(shift)
	pw.ShiftOrigin(pShift)
	streamer.ShiftOrigin(shift)

	// Verify A: resting sleeping stack stays asleep across 30 subsequent steps.
	for step := range 30 {
		pw.Step(dt)
		for i, b := range stack {
			if !b.Sleeping {
				t.Fatalf("step %d: stack box %d woke after rebase", step, i)
			}
			want := preStackPos[i].Add(pShift)
			if math.Abs(float64(b.Pos.X-want.X)) > 1e-3 || math.Abs(float64(b.Pos.Y-want.Y)) > 1e-3 || math.Abs(float64(b.Pos.Z-want.Z)) > 1e-3 {
				t.Fatalf("step %d: stack box %d drifted: got %v, want %v", step, i, b.Pos, want)
			}
		}
	}
	if floor.Pos != (physics3d.Vec3{X: 0, Y: -0.5, Z: 0}) {
		t.Fatalf("rebased floor pos = %v", floor.Pos)
	}
	if kin.Pos != (physics3d.Vec3{X: 15, Y: 0.5, Z: 0}) {
		t.Fatalf("rebased kinematic pos = %v", kin.Pos)
	}
	if math.Abs(float64(pendulum.Pos.Dist(dj.LocalAnchorA)-2)) > 0.1 {
		t.Fatalf("rebased world-anchored distance joint drifted: dist=%v", pendulum.Pos.Dist(dj.LocalAnchorA))
	}

	// Verify B: physics raycasts hit rebased stack, heightfield, trimesh, and voxel.
	if hit, ok := pw.RaycastFirst(physics3d.Vec3{X: 0, Y: 10, Z: 0}, physics3d.Vec3{X: 0, Y: -5, Z: 0}); !ok || hit.Body != stack[len(stack)-1] {
		t.Fatalf("rebased stack raycast = (%v, %v), want top box", hit.Body, ok)
	}
	if hit, ok := pw.RaycastFirst(physics3d.Vec3{X: -35, Y: 5, Z: 0}, physics3d.Vec3{X: -35, Y: -5, Z: 0}); !ok || hit.TriMesh != tm {
		t.Fatalf("rebased trimesh raycast = (%+v, %v)", hit, ok)
	}
	if hit, ok := pw.RaycastFirst(physics3d.Vec3{X: 44, Y: 20, Z: 4}, physics3d.Vec3{X: 44, Y: -5, Z: 4}); !ok || hit.Heightfield != hf {
		t.Fatalf("rebased heightfield raycast = (%+v, %v)", hit, ok)
	}
	if hit, ok := pw.RaycastFirst(physics3d.Vec3{X: 80.5, Y: 5, Z: 0.5}, physics3d.Vec3{X: 80.5, Y: -5, Z: 0.5}); !ok || hit.Voxel != vc {
		t.Fatalf("rebased voxel raycast = (%+v, %v)", hit, ok)
	}

	// Verify C: scene3d BVH raycast hits rebased monolith and misses pre-rebase coordinates.
	monolithCenter := monolithNode.WorldTransform().Pos
	ray := math3d.Ray{
		Origin: monolithCenter.Add(math3d.Vec3{Z: 5}),
		Dir:    math3d.Vec3{Z: -1},
	}
	hits := bvh.RaycastAll(ray, 20, nil)
	if len(hits) != 1 || hits[0].Handle != monolithHandle {
		t.Fatalf("rebased BVH raycast = %+v, want handle %v", hits, monolithHandle)
	}
	oldRay := math3d.Ray{
		Origin: monolithCenter.Add(baseOffset).Add(math3d.Vec3{Z: 5}),
		Dir:    math3d.Vec3{Z: -1},
	}
	if oldHits := bvh.RaycastAll(oldRay, 20, nil); len(oldHits) != 0 {
		t.Fatalf("BVH raycast at stale pre-rebase coordinates unexpectedly hit: %+v", oldHits)
	}

	// Verify D: TerrainLOD renders cleanly with zero chunk rebuilds after rebase.
	_ = renderSceneToRGBA(t, sr, r, cam, rig)
	if rebuilt := built.Terrains["ground"].LOD.Stats().RebuiltChunks; rebuilt != 0 {
		t.Fatalf("TerrainLOD rebuilt %d chunks on rebase, want 0", rebuilt)
	}

	// Verify E: previously-committed cells shifted accurately, and newly-streamed
	// cell commits directly at exact rebased coordinates.
	nearObj := streamer.Scene().Objects["near_cell_prop"]
	if nearObj == nil || nearObj.Doc == nil || math.Abs(float64(nearObj.Doc.X-12)) > 1e-3 || math.Abs(float64(nearObj.Doc.Y-3)) > 1e-3 || math.Abs(float64(nearObj.Doc.PosZ-8)) > 1e-3 {
		t.Fatalf("previously-committed near_cell_prop = %+v, want (12, 3, 8)", nearObj)
	}
	alwaysObj := streamer.Scene().Objects["always_monument"]
	if alwaysObj == nil || alwaysObj.Doc == nil || math.Abs(float64(alwaysObj.Doc.X-5)) > 1e-3 || math.Abs(float64(alwaysObj.Doc.Y-2)) > 1e-3 || math.Abs(float64(alwaysObj.Doc.PosZ+5)) > 1e-3 {
		t.Fatalf("always_monument = %+v, want (5, 2, -5)", alwaysObj)
	}

	// Stream the distant cell AFTER rebasing.
	streamer.Update([]sceneformat.StreamingSource{
		{X: float64(baseX), Z: float64(baseZ)},
		{X: float64(baseX) + 320, Z: float64(baseZ), Wait: true},
	})
	laterObj := streamer.Scene().Objects["later_cell_prop"]
	if laterObj == nil || laterObj.Doc == nil {
		t.Fatalf("expected later_cell_prop to load after rebase")
	}
	if math.Abs(float64(laterObj.Doc.X-320)) > 1e-3 || math.Abs(float64(laterObj.Doc.Y-4)) > 1e-3 || math.Abs(float64(laterObj.Doc.PosZ+16)) > 1e-3 {
		t.Fatalf("newly-streamed later_cell_prop = (%v, %v, %v), want (320, 4, -16)", laterObj.Doc.X, laterObj.Doc.Y, laterObj.Doc.PosZ)
	}

	// Verify F: second cumulative rebase shifts both near/later/always streamed objects cleanly.
	secondMove := math3d.Vec3{X: 320, Y: 0, Z: 0}
	fo.Threshold = 100
	rebased2, shift2 := fo.Update(secondMove)
	if !rebased2 {
		t.Fatalf("expected second rebase")
	}
	streamer.ShiftOrigin(shift2)
	laterObj = streamer.Scene().Objects["later_cell_prop"]
	if laterObj == nil || laterObj.Doc == nil || math.Abs(float64(laterObj.Doc.X)) > 1e-3 || math.Abs(float64(laterObj.Doc.Y-4)) > 1e-3 || math.Abs(float64(laterObj.Doc.PosZ+16)) > 1e-3 {
		t.Fatalf("later_cell_prop after second rebase = (%v, %v, %v), want (0, 4, -16)", laterObj.Doc.X, laterObj.Doc.Y, laterObj.Doc.PosZ)
	}
}
